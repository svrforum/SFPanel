package middleware

import (
	"bufio"
	"net"
	"net/http"
	"strings"

	"github.com/labstack/echo/v4"
	"github.com/svrforum/SFPanel/internal/auth"
)

// SessionSockets keeps hold of each WebSocket's connection while it is open,
// so that signing a device out closes the ones it holds (auth.EndLive).
func SessionSockets() echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c echo.Context) error {
			if !strings.HasPrefix(c.Request().URL.Path, "/ws/") {
				return next(c)
			}
			s := &auth.Socket{}
			defer s.Done()
			c.SetRequest(c.Request().WithContext(auth.WithSocket(c.Request().Context(), s)))
			c.Response().Writer = &socketWriter{c.Response().Writer, s}
			return next(c)
		}
	}
}

type socketWriter struct {
	http.ResponseWriter
	socket *auth.Socket
}

func (w *socketWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *socketWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	conn, rw, err := http.NewResponseController(w.ResponseWriter).Hijack()
	if err == nil {
		w.socket.Opened(conn)
	}
	return conn, rw, err
}
