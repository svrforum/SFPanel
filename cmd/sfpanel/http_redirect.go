package main

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"
)

// An address typed without https:// reached Go's own answer, a white page with
// "Client sent an HTTP request to an HTTPS server." — the first thing a new
// operator met, and every bookmark from before HTTPS was turned on. A plain GET
// on the panel's port is now sent to the same address over HTTPS. Nothing of
// the panel is served without TLS: the answer is a redirect and no more, and
// not a permanent one, so that turning HTTPS off later is not undone by a
// browser that remembers.

const (
	plainHeadLimit = 8 << 10
	plainHeadWait  = 5 * time.Second
)

// redirectListener hands on connections whose first bytes, when they are not
// TLS, are looked at as an HTTP request. Looked at in the connection's first
// Read, which is the server's goroutine for it: Accept never waits for a client.
type redirectListener struct{ net.Listener }

func (l redirectListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	return &redirectConn{Conn: c}, nil
}

type redirectConn struct {
	net.Conn
	known bool
	// back is what was read while looking and is still the server's to read.
	back []byte
}

const tlsHandshakeRecord = 0x16

func (c *redirectConn) Read(p []byte) (int, error) {
	if len(c.back) > 0 {
		n := copy(p, c.back)
		c.back = c.back[n:]
		return n, nil
	}
	n, err := c.Conn.Read(p)
	if c.known || n == 0 {
		return n, err
	}
	c.known = true
	if p[0] == tlsHandshakeRecord {
		return n, err
	}
	head := append([]byte(nil), p[:n]...)
	if to, all := c.redirect(head); to != "" {
		_, _ = fmt.Fprintf(c.Conn, "HTTP/1.1 307 Temporary Redirect\r\nLocation: %s\r\nContent-Length: 0\r\nConnection: close\r\n\r\n", to)
		return 0, io.EOF
	} else {
		// Not one to send on: the server reads it as it came and refuses it.
		c.back = all[n:]
	}
	return n, err
}

// redirect reads the request that begins with head and answers where it goes,
// "" for anything but a GET or HEAD of a path, with every byte it read.
func (c *redirectConn) redirect(head []byte) (string, []byte) {
	_ = c.SetReadDeadline(time.Now().Add(plainHeadWait))
	defer func() { _ = c.SetReadDeadline(time.Time{}) }()
	read := bytes.NewBuffer(append([]byte(nil), head...))
	rest := io.TeeReader(io.LimitReader(c.Conn, plainHeadLimit), read)
	req, err := http.ReadRequest(bufio.NewReader(io.MultiReader(bytes.NewReader(head), rest)))
	if err != nil || req.Host == "" || (req.Method != http.MethodGet && req.Method != http.MethodHead) {
		return "", read.Bytes()
	}
	path := req.URL.RequestURI()
	if !strings.HasPrefix(path, "/") {
		return "", read.Bytes()
	}
	return "https://" + req.Host + path, read.Bytes()
}
