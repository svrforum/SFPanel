package featureauth

import (
	"crypto/sha256"
	"encoding/hex"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/labstack/echo/v4"

	"github.com/svrforum/SFPanel/internal/api/middleware"
	"github.com/svrforum/SFPanel/internal/auth"
)

// A credential change that is served by the leader for a browser signed in
// here ends every session here but that browser's: the page that has just said
// "password changed" went to the login screen without a word, and the one that
// had turned two-factor on, before it could show the recovery codes.
//
// The change reaches this node through replication, before the leader's answer
// or after it, and says nothing about who asked. So the session that is asking
// is set aside while the request is on its way, kept only if the leader said
// yes, and ended with the others if it said no: a stolen session cannot buy
// itself time by asking with a wrong password.
type askingSession struct {
	family  string
	granted time.Time // zero while the request is on its way
	changed bool      // a change came in while it was
}

type askingSessions struct {
	mu   sync.Mutex
	list map[string][]*askingSession // by username
}

// grantedFor is how long a granted session waits for the change it asked for.
// The leader applied it before it answered, so what is left is replication.
const grantedFor = time.Minute

// changeOnLeader hands a credential change to the leader when this node is not
// it, and keeps the session that asked. handled is false on the leader, and
// where there is no cluster: the caller then does the work itself.
func (h *Handler) changeOnLeader(c echo.Context) (handled bool, err error) {
	username, _ := c.Get("username").(string)
	ask := h.beginAsking(username, h.presentedFamily(c, username))
	forward := h.toLeader
	if forward == nil {
		forward = func(c echo.Context) (bool, error) { return middleware.ProxyToLeader(c, h.getClusterMgr()) }
	}
	handled, err = forward(c)
	h.endAsking(username, ask, handled && err == nil && c.Response().Status < http.StatusMultipleChoices)
	return handled, err
}

// presentedFamily is the rotation family of the refresh token this request
// carries, "" when it carries none this node knows.
func (h *Handler) presentedFamily(c echo.Context, username string) string {
	cookie, err := c.Request().Cookie(auth.RefreshCookieName)
	if err != nil || cookie.Value == "" || h.DB == nil {
		return ""
	}
	sum := sha256.Sum256([]byte(cookie.Value))
	var family string
	if err := h.DB.QueryRow(`SELECT family_id FROM refresh_tokens WHERE token_hash = ? AND username = ?`,
		hex.EncodeToString(sum[:]), username).Scan(&family); err != nil {
		return ""
	}
	return family
}

func (h *Handler) beginAsking(username, family string) *askingSession {
	if family == "" {
		return nil
	}
	ask := &askingSession{family: family}
	h.asking.mu.Lock()
	defer h.asking.mu.Unlock()
	if h.asking.list == nil {
		h.asking.list = map[string][]*askingSession{}
	}
	h.asking.list[username] = append(h.asking.list[username], ask)
	return ask
}

func (h *Handler) endAsking(username string, ask *askingSession, granted bool) {
	if ask == nil {
		return
	}
	h.asking.mu.Lock()
	changed := ask.changed
	if granted && !changed {
		// The change is still on its way here.
		ask.granted = time.Now()
	} else {
		h.asking.drop(username, ask)
	}
	h.asking.mu.Unlock()

	if !granted && changed {
		h.refreshMu.Lock()
		defer h.refreshMu.Unlock()
		if _, err := h.DB.Exec(`DELETE FROM refresh_tokens WHERE username = ? AND family_id = ?`, username, ask.family); err != nil {
			slog.Error("a session that asked for a refused credential change could not be ended",
				"component", "auth", "username", username, "error", err)
		}
	}
}

// keep returns the families a change that has just arrived leaves alone.
func (a *askingSessions) keep(username string, now time.Time) []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	var families []string
	for _, ask := range append([]*askingSession(nil), a.list[username]...) {
		switch {
		case ask.granted.IsZero():
			ask.changed = true
			families = append(families, ask.family)
		case now.Sub(ask.granted) < grantedFor:
			// The change it asked for. The next one is somebody else's.
			families = append(families, ask.family)
			a.drop(username, ask)
		default:
			a.drop(username, ask)
		}
	}
	return families
}

// drop forgets ask; the caller holds the lock.
func (a *askingSessions) drop(username string, ask *askingSession) {
	list := a.list[username]
	for i, other := range list {
		if other == ask {
			list = append(list[:i:i], list[i+1:]...)
			break
		}
	}
	if len(list) == 0 {
		delete(a.list, username)
		return
	}
	a.list[username] = list
}

// notIn is the SQL that leaves these families out, with its arguments.
func notIn(families []string) (string, []any) {
	if len(families) == 0 {
		return "", nil
	}
	args := make([]any, len(families))
	for i, f := range families {
		args[i] = f
	}
	return " AND family_id NOT IN (?" + strings.Repeat(", ?", len(families)-1) + ")", args
}
