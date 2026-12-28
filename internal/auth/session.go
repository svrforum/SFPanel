package auth

import (
	"context"
	"errors"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
)

// ErrSessionEnded is ParseToken's refusal of a token whose login was signed
// out from the list of signed-in devices.
var ErrSessionEnded = errors.New("the session was ended")

type sessionHooks struct {
	ended func(session string) bool
	seen  func(session, ip string)
}

var hooks atomic.Pointer[sessionHooks]

// SetSessionHooks tells the token code which logins were ended, and who to
// tell that one was used. This node's logins only: each manager keeps its own.
func SetSessionHooks(ended func(session string) bool, seen func(session, ip string)) {
	hooks.Store(&sessionHooks{ended, seen})
}

// SessionEnded reports whether session was signed out. A token without one
// belongs to no login and is not ended this way.
func SessionEnded(session string) bool {
	h := hooks.Load()
	return session != "" && h != nil && h.ended != nil && h.ended(session)
}

// SessionSeen notes that session made a request from ip.
func SessionSeen(session, ip string) {
	if h := hooks.Load(); session != "" && h != nil && h.seen != nil {
		h.seen(session, ip)
	}
}

// Socket is a WebSocket a browser holds open. A token is checked once, before
// the upgrade: without this a terminal stayed open, a root shell in it, after
// the login it was opened with had been signed out or the password changed.
type Socket struct {
	username, session string
	conn              net.Conn
	ended             bool
}

var (
	socketsMu sync.Mutex
	sockets   = map[*Socket]struct{}{}
)

type socketKey struct{}

// WithSocket carries s to AuthenticateWSRequest, which says whose it is.
func WithSocket(ctx context.Context, s *Socket) context.Context {
	return context.WithValue(ctx, socketKey{}, s)
}

// noteSocket records whose socket r opens. One another node relays here is
// not recorded: the manager the browser is connected to closes it.
func noteSocket(r *http.Request, username, session string) {
	s, _ := r.Context().Value(socketKey{}).(*Socket)
	if s == nil {
		return
	}
	socketsMu.Lock()
	defer socketsMu.Unlock()
	s.username, s.session = username, session
	sockets[s] = struct{}{}
}

// Opened gives s its connection, and closes it at once when its login ended
// while the upgrade was under way.
func (s *Socket) Opened(conn net.Conn) {
	socketsMu.Lock()
	defer socketsMu.Unlock()
	s.conn = conn
	if s.ended {
		_ = conn.Close()
	}
}

// Done forgets s.
func (s *Socket) Done() {
	socketsMu.Lock()
	defer socketsMu.Unlock()
	delete(sockets, s)
}

// EndLive closes the open sockets, and drops the unused WebSocket tickets, of
// every login match names.
func EndLive(match func(username, session string) bool) {
	wsTicketsMu.Lock()
	for t, e := range wsTickets {
		if match(e.username, e.session) {
			delete(wsTickets, t)
		}
	}
	wsTicketsMu.Unlock()

	socketsMu.Lock()
	defer socketsMu.Unlock()
	for s := range sockets {
		if !match(s.username, s.session) {
			continue
		}
		s.ended = true
		if s.conn != nil {
			_ = s.conn.Close()
		}
	}
}
