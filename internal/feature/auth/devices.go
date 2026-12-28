package featureauth

import (
	"database/sql"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/labstack/echo/v4"

	"github.com/svrforum/SFPanel/internal/api/response"
	"github.com/svrforum/SFPanel/internal/auth"
	"github.com/svrforum/SFPanel/internal/common/safe"
)

// The devices signed in to this manager. A login is one family of refresh
// tokens (refresh.go); login_sessions says which device it is, and that it was
// signed out from here. Every manager keeps its own, as it does the tokens: a
// browser talks to the manager it signed in to, and is signed out there.

// seenEvery is how often a login's last use is written down.
const seenEvery = 5 * time.Minute

// endedKept is how long an ended login is remembered: past the life of any
// access token issued to it.
const endedKept = 31 * 24 * time.Hour

func stamp(t time.Time) string { return t.UTC().Format(time.RFC3339) }

// userAgent is what the browser calls itself, cut to a length worth storing.
func userAgent(r *http.Request) string {
	ua := strings.Map(func(c rune) rune {
		if c < 0x20 || c > 0x7e {
			return -1
		}
		return c
	}, r.UserAgent())
	return ua[:min(len(ua), 300)]
}

// startSession signs a device in: its refresh token, and the login both that
// and its access token belong to. A browser that signs in over a login it
// still holds takes that one's place.
func (h *Handler) startSession(c echo.Context, username string) (refreshTok, session string, err error) {
	before := h.presentedFamily(c, username)
	refreshTok, session, err = issueRefreshToken(h.DB, username)
	if err != nil {
		return "", "", err
	}
	now := stamp(time.Now())
	if _, dbErr := h.DB.Exec(`INSERT INTO login_sessions (family_id, username, user_agent, ip, signed_in_at, last_seen_at) VALUES (?, ?, ?, ?, ?, ?)`,
		session, username, userAgent(c.Request()), c.RealIP(), now, now); dbErr != nil {
		slog.Warn("could not record which device signed in", "component", "auth", "username", username, "error", dbErr)
	}
	if before != "" {
		if _, endErr := h.endSessions(username, []string{before}); endErr != nil {
			slog.Warn("could not end the login this one replaces", "component", "auth", "username", username, "error", endErr)
		}
	}
	return refreshTok, session, nil
}

// sessionRefreshed writes down that a login was renewed, and by what: a login
// from before the table gets its row here.
func (h *Handler) sessionRefreshed(c echo.Context, username, session string) {
	if _, err := h.DB.Exec(`INSERT INTO login_sessions (family_id, username, user_agent, ip, last_seen_at) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(family_id) DO UPDATE SET user_agent = excluded.user_agent, ip = excluded.ip, last_seen_at = excluded.last_seen_at`,
		session, username, userAgent(c.Request()), c.RealIP(), stamp(time.Now())); err != nil {
		slog.Warn("could not record the use of a login", "component", "auth", "username", username, "error", err)
	}
}

// SessionSeen is auth.SetSessionHooks's seen.
func (h *Handler) SessionSeen(session, ip string) {
	now := time.Now()
	if last, ok := h.seen.Load(session); ok && now.Sub(last.(time.Time)) < seenEvery {
		return
	}
	h.seen.Store(session, now)
	// Off the request: a busy database is no reason for it to wait.
	safe.Go("auth-session-seen", func() {
		if _, err := h.DB.Exec(`UPDATE login_sessions SET last_seen_at = ?, ip = ? WHERE family_id = ?`, stamp(now), ip, session); err != nil {
			slog.Debug("could not record the use of a login", "component", "auth", "error", err)
		}
	})
}

// SessionEnded is auth.SetSessionHooks's ended. Every request asks, so the
// answers are held in memory; the table is read once, for the ones ended
// before a restart.
func (h *Handler) SessionEnded(session string) bool {
	h.endedOnce.Do(func() {
		if h.DB == nil {
			return
		}
		rows, err := h.DB.Query(`SELECT family_id FROM login_sessions WHERE ended_at IS NOT NULL`)
		if err != nil {
			slog.Error("could not read the ended logins: one ended before this start works until its token expires", "component", "auth", "error", err)
			return
		}
		defer rows.Close()
		for rows.Next() {
			var id string
			if rows.Scan(&id) == nil {
				h.ended.Store(id, true)
			}
		}
	})
	_, ended := h.ended.Load(session)
	return ended
}

// endSessions signs the given logins of username out, at once: no refresh, no
// request with an access token already issued, no open terminal. It answers
// how many of them were signed in.
func (h *Handler) endSessions(username string, sessions []string) (int, error) {
	h.refreshMu.Lock()
	defer h.refreshMu.Unlock()
	n := 0
	for _, id := range sessions {
		tx, err := h.DB.Begin()
		if err != nil {
			return n, err
		}
		res, err := tx.Exec(`DELETE FROM refresh_tokens WHERE family_id = ? AND username = ?`, id, username)
		if err == nil {
			if gone, _ := res.RowsAffected(); gone == 0 {
				_ = tx.Rollback()
				continue
			}
			now := stamp(time.Now())
			_, err = tx.Exec(`INSERT INTO login_sessions (family_id, username, last_seen_at, ended_at) VALUES (?, ?, ?, ?)
				ON CONFLICT(family_id) DO UPDATE SET ended_at = excluded.ended_at`, id, username, now, now)
		}
		if err == nil {
			err = tx.Commit()
		}
		if err != nil {
			_ = tx.Rollback()
			return n, err
		}
		h.SessionEnded(id) // the table is read before the map is added to
		h.ended.Store(id, true)
		h.seen.Delete(id)
		n++
	}
	auth.EndLive(func(user, session string) bool {
		_, ended := h.ended.Load(session)
		return user == username && session != "" && ended
	})
	return n, nil
}

type device struct {
	ID         string `json:"id"`
	UserAgent  string `json:"user_agent"`
	IP         string `json:"ip"`
	SignedInAt string `json:"signed_in_at,omitempty"`
	LastSeenAt string `json:"last_seen_at"`
	Current    bool   `json:"current"`
}

// currentSession is the login this request comes from: its access token says,
// and for one issued before tokens said so, the refresh cookie.
func (h *Handler) currentSession(c echo.Context, username string) string {
	if s, _ := c.Get("session").(string); s != "" {
		return s
	}
	return h.presentedFamily(c, username)
}

func (h *Handler) devices(username, current string) ([]device, error) {
	rows, err := h.DB.Query(`SELECT t.family_id, t.created_at, s.user_agent, s.ip, s.signed_in_at, s.last_seen_at
		FROM refresh_tokens t LEFT JOIN login_sessions s ON s.family_id = t.family_id
		WHERE t.username = ? AND t.family_id != '' AND t.consumed_at IS NULL AND t.expires_at > ?`, username, stamp(time.Now()))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []device{}
	for rows.Next() {
		var d device
		var issued time.Time
		var ua, ip, in, seen sql.NullString
		if err := rows.Scan(&d.ID, &issued, &ua, &ip, &in, &seen); err != nil {
			return nil, err
		}
		d.UserAgent, d.IP, d.SignedInAt, d.LastSeenAt = ua.String, ip.String, in.String, seen.String
		if d.LastSeenAt == "" {
			d.LastSeenAt = stamp(issued)
		}
		d.Current = d.ID == current
		list = append(list, d)
	}
	return list, rows.Err()
}

// ListDevices answers the logins of the account on this manager.
// GET /auth/sessions
func (h *Handler) ListDevices(c echo.Context) error {
	username, _ := c.Get("username").(string)
	list, err := h.devices(username, h.currentSession(c, username))
	if err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrDBError, "Database error")
	}
	return response.OK(c, list)
}

// EndDevice signs one login out.
// DELETE /auth/sessions/:id
func (h *Handler) EndDevice(c echo.Context) error {
	username, _ := c.Get("username").(string)
	n, err := h.endSessions(username, []string{c.Param("id")})
	if err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrDBError, "Database error")
	}
	if n == 0 {
		return response.Fail(c, http.StatusNotFound, response.ErrNotFound, "No such login: it may have ended already")
	}
	h.recordSecurityEvent(c, "session_end", "one", http.StatusOK)
	return response.OK(c, map[string]int{"ended": n})
}

// EndOtherDevices signs every login out but the one asking.
// DELETE /auth/sessions
func (h *Handler) EndOtherDevices(c echo.Context) error {
	username, _ := c.Get("username").(string)
	current := h.currentSession(c, username)
	if current == "" {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidRequest, "Cannot tell which login is asking; sign in again first")
	}
	list, err := h.devices(username, current)
	if err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrDBError, "Database error")
	}
	var others []string
	for _, d := range list {
		if !d.Current {
			others = append(others, d.ID)
		}
	}
	n, err := h.endSessions(username, others)
	if err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrDBError, "Database error")
	}
	h.recordSecurityEvent(c, "session_end", "others", http.StatusOK)
	return response.OK(c, map[string]int{"ended": n})
}

// endLiveExcept closes what username holds open on this node after the
// account's credentials changed, but for the logins kept. The change itself
// refuses the tokens.
func endLiveExcept(username string, keep ...string) {
	auth.EndLive(func(user, session string) bool {
		if user != username {
			return false
		}
		for _, k := range keep {
			if k != "" && k == session {
				return false
			}
		}
		return true
	})
}
