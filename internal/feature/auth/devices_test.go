package featureauth

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/labstack/echo/v4"

	"github.com/svrforum/SFPanel/internal/api/middleware"
	"github.com/svrforum/SFPanel/internal/auth"
	"github.com/svrforum/SFPanel/internal/config"
)

const devicesKey = "devices-test-secret-with-some-length"

type testLogin struct{ token, refresh, session string }

// devicePanel is a panel with one account and the routes a browser uses.
func devicePanel(t *testing.T) (*Handler, *echo.Echo, func(ua string) testLogin) {
	t.Helper()
	auth.SetJWTSecret(devicesKey)
	h := &Handler{DB: openTestDB(t), Config: &config.Config{Auth: config.AuthConfig{TokenExpiry: "24h"}}}
	auth.SetSessionHooks(h.SessionEnded, h.SessionSeen)
	t.Cleanup(func() { auth.SetSessionHooks(nil, nil); auth.SetJWTSecret("") })
	if _, err := h.DB.Exec(`INSERT INTO admin (username, password) VALUES ('alice', 'x')`); err != nil {
		t.Fatal(err)
	}
	e := echo.New()
	e.Use(middleware.SessionSockets())
	g := e.Group("/api/v1", middleware.JWTMiddleware(auth.JWTSecret))
	g.GET("/auth/sessions", h.ListDevices)
	g.DELETE("/auth/sessions", h.EndOtherDevices)
	g.DELETE("/auth/sessions/:id", h.EndDevice)
	g.POST("/auth/logout", h.Logout)
	g.POST("/auth/ws-ticket", h.MintWSTicket)
	e.POST("/api/v1/auth/refresh", h.Refresh)
	e.GET("/ws/terminal", func(c echo.Context) error {
		if _, err := auth.AuthenticateWSUpgrade(c.Response(), c.Request(), devicesKey); err != nil {
			return nil
		}
		conn, _, err := c.Response().Hijack()
		if err != nil {
			return err
		}
		defer conn.Close()
		_, _ = conn.Write([]byte("open\n"))
		_, _ = conn.Read(make([]byte, 1)) // until either side closes
		return nil
	})
	signIn := func(ua string) testLogin {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "/", nil)
		req.Header.Set("User-Agent", ua)
		refresh, session, err := h.startSession(e.NewContext(req, httptest.NewRecorder()), "alice")
		if err != nil {
			t.Fatal(err)
		}
		token, err := auth.GenerateSessionToken("alice", session, devicesKey, time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		return testLogin{token, refresh, session}
	}
	return h, e, signIn
}

func (s testLogin) do(e *echo.Echo, method, path string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "/api/v1"+path, nil)
	if path == "/auth/refresh" {
		req.AddCookie(&http.Cookie{Name: auth.RefreshCookieName, Value: s.refresh})
	} else {
		req.Header.Set("Authorization", "Bearer "+s.token)
	}
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	return rec
}

func (s testLogin) list(t *testing.T, e *echo.Echo) map[string]device {
	t.Helper()
	rec := s.do(e, http.MethodGet, "/auth/sessions")
	var body struct{ Data []device }
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	out := map[string]device{}
	for _, d := range body.Data {
		out[d.ID] = d
	}
	return out
}

func openTerminal(t *testing.T, srv *httptest.Server, e *echo.Echo, s testLogin) net.Conn {
	t.Helper()
	var body struct{ Data struct{ Ticket string } }
	_ = json.Unmarshal(s.do(e, http.MethodPost, "/auth/ws-ticket").Body.Bytes(), &body)
	conn, err := net.Dial("tcp", srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	_, _ = conn.Write([]byte("GET /ws/terminal?ticket=" + body.Data.Ticket + " HTTP/1.1\r\nHost: x\r\n\r\n"))
	buf := make([]byte, 5)
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	if n, _ := conn.Read(buf); string(buf[:n]) != "open\n" {
		t.Fatalf("the terminal did not open: %q", buf[:n])
	}
	return conn
}

// closed reports whether the server hung up; an open one times out instead.
func closed(conn net.Conn, wait time.Duration) bool {
	_ = conn.SetReadDeadline(time.Now().Add(wait))
	_, err := conn.Read(make([]byte, 1))
	var ne net.Error
	return err != nil && (!errors.As(err, &ne) || !ne.Timeout())
}

// Signing a device out ends all three things it holds: the refresh token, the
// access token, good for a day more until now, and the terminal it has open.
// The one asking keeps all of its own.
func TestEndingADeviceEndsAllItHolds(t *testing.T) {
	h, e, signIn := devicePanel(t)
	srv := httptest.NewServer(e)
	defer srv.Close()
	mine, phone := signIn("laptop"), signIn("phone")
	myTerm, phoneTerm := openTerminal(t, srv, e, mine), openTerminal(t, srv, e, phone)

	list := mine.list(t, e)
	if len(list) != 2 || !list[mine.session].Current || list[phone.session].Current || list[phone.session].UserAgent != "phone" || list[phone.session].SignedInAt == "" {
		t.Fatalf("%+v", list)
	}
	if rec := mine.do(e, http.MethodDelete, "/auth/sessions/"+phone.session); rec.Code != http.StatusOK {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	if _, err := auth.ParseToken(phone.token, devicesKey); !errors.Is(err, auth.ErrSessionEnded) {
		t.Errorf("the phone's access token: %v, want ErrSessionEnded", err)
	}
	if rec := phone.do(e, http.MethodPost, "/auth/refresh"); rec.Code != http.StatusUnauthorized {
		t.Errorf("the phone refreshed: %d", rec.Code)
	}
	if !closed(phoneTerm, 5*time.Second) {
		t.Error("the phone's terminal is still open")
	}
	if closed(myTerm, 100*time.Millisecond) {
		t.Error("the terminal of the device asking was closed")
	}
	if list := mine.list(t, e); len(list) != 1 || !list[mine.session].Current {
		t.Errorf("after: %+v", list)
	}
	if rec := mine.do(e, http.MethodDelete, "/auth/sessions/"+phone.session); rec.Code != http.StatusNotFound {
		t.Errorf("ending it twice: %d %s", rec.Code, rec.Body.String())
	}
	// And across a restart.
	again := &Handler{DB: h.DB}
	if !again.SessionEnded(phone.session) || again.SessionEnded(mine.session) {
		t.Error("a restart forgot which login was ended")
	}
}

func TestEndingTheOtherDevicesKeepsThisOne(t *testing.T) {
	h, e, signIn := devicePanel(t)
	mine, a, b := signIn("laptop"), signIn("phone"), signIn("tablet")
	if _, err := h.DB.Exec(`INSERT INTO admin (username, password) VALUES ('bob', 'x')`); err != nil {
		t.Fatal(err)
	}
	_, bobs, err := issueRefreshToken(h.DB, "bob")
	if err != nil {
		t.Fatal(err)
	}
	if rec := mine.do(e, http.MethodDelete, "/auth/sessions/"+bobs); rec.Code != http.StatusNotFound {
		t.Errorf("another account's login: %d", rec.Code)
	}
	if rec := mine.do(e, http.MethodDelete, "/auth/sessions"); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"ended":2`) {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	for _, s := range []testLogin{a, b} {
		if rec := s.do(e, http.MethodGet, "/auth/sessions"); rec.Code != http.StatusUnauthorized {
			t.Errorf("another device still works: %d", rec.Code)
		}
	}
	if rec := mine.do(e, http.MethodPost, "/auth/refresh"); rec.Code != http.StatusOK {
		t.Errorf("this one cannot refresh: %d", rec.Code)
	}
	if h.SessionEnded(bobs) {
		t.Error("another account's login was ended")
	}
	// A token from before logins had one cannot say which to keep.
	old, _ := auth.GenerateToken("alice", devicesKey, time.Hour)
	if rec := (testLogin{token: old}).do(e, http.MethodDelete, "/auth/sessions"); rec.Code != http.StatusBadRequest {
		t.Errorf("a token of no login ended them all: %d", rec.Code)
	}
}

// A renewed login stays one device, signing out ends its access token too, and
// one from before the table is listed and can be ended.
func TestDevicesAcrossRefreshLogoutAndUpgrade(t *testing.T) {
	h, e, signIn := devicePanel(t)
	mine := signIn("laptop")
	rec := mine.do(e, http.MethodPost, "/auth/refresh")
	var body struct {
		Data struct {
			Token string `json:"token"`
		}
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	claims, err := auth.ParseToken(body.Data.Token, devicesKey)
	if err != nil || claims.SessionID != mine.session {
		t.Fatalf("the renewed token: %+v %v", claims, err)
	}
	if _, old, err := issueRefreshToken(h.DB, "alice"); err != nil {
		t.Fatal(err)
	} else if list := mine.list(t, e); len(list) != 2 || list[old].UserAgent != "" || list[old].LastSeenAt == "" || list[mine.session].SignedInAt == "" {
		t.Errorf("%+v", list)
	}
	if rec := mine.do(e, http.MethodPost, "/auth/logout"); rec.Code != http.StatusOK {
		t.Fatal(rec.Code)
	}
	if _, err := auth.ParseToken(mine.token, devicesKey); !errors.Is(err, auth.ErrSessionEnded) {
		t.Errorf("signed out, the access token: %v", err)
	}
}

// A password change shut out the tokens and left the terminals open: whoever
// it was changed against kept a root shell.
func TestAPasswordChangeClosesOtherTerminals(t *testing.T) {
	h, e, signIn := devicePanel(t)
	srv := httptest.NewServer(e)
	defer srv.Close()
	mine, other := signIn("laptop"), signIn("phone")
	myTerm, otherTerm := openTerminal(t, srv, e, mine), openTerminal(t, srv, e, other)
	req := httptest.NewRequest(http.MethodPost, "/", nil)
	req.AddCookie(&http.Cookie{Name: auth.RefreshCookieName, Value: mine.refresh})
	revokeOtherSessions(e.NewContext(req, httptest.NewRecorder()), h.DB, "alice")
	if !closed(otherTerm, 5*time.Second) {
		t.Error("the other device's terminal is still open")
	}
	if closed(myTerm, 100*time.Millisecond) {
		t.Error("the terminal of the device that changed it was closed")
	}
}

func TestEndedLoginsArePruned(t *testing.T) {
	db := openTestDB(t)
	old, recent := stamp(time.Now().Add(-endedKept-time.Hour)), stamp(time.Now().Add(-time.Hour))
	for id, at := range map[string]string{"old": old, "recent": recent} {
		if _, err := db.Exec(`INSERT INTO login_sessions (family_id, username, last_seen_at, ended_at) VALUES (?, 'alice', ?, ?)`, id, at, at); err != nil {
			t.Fatal(err)
		}
	}
	pruneRefreshTokens(db)
	var left sql.NullString
	if err := db.QueryRow(`SELECT group_concat(family_id) FROM login_sessions`).Scan(&left); err != nil || left.String != "recent" {
		t.Errorf("left %q, %v", left.String, err)
	}
}
