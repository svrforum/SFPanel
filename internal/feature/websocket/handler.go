package websocket

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"

	"github.com/docker/docker/pkg/stdcopy"
	"github.com/gorilla/websocket"
	"github.com/labstack/echo/v4"
	"github.com/svrforum/SFPanel/internal/api/response"
	"github.com/svrforum/SFPanel/internal/auth"
	commonExec "github.com/svrforum/SFPanel/internal/common/exec"
	"github.com/svrforum/SFPanel/internal/common/wsorigin"
	sfdb "github.com/svrforum/SFPanel/internal/db"
	"github.com/svrforum/SFPanel/internal/docker"
	"github.com/svrforum/SFPanel/internal/feature/audit"
	"github.com/svrforum/SFPanel/internal/monitor"
)

// sameOriginOrEmpty is the shared CSWSH origin check (see common/wsorigin),
// aliased here so the Upgrader and the package test refer to it by name.
var sameOriginOrEmpty = wsorigin.CheckOrigin

var Upgrader = websocket.Upgrader{
	CheckOrigin: sameOriginOrEmpty,
}

// safeWSWriter wraps websocket.Conn with a mutex for concurrent write safety.
type safeWSWriter struct {
	conn *websocket.Conn
	mu   sync.Mutex
}

func (w *safeWSWriter) WriteMessage(messageType int, data []byte) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	// A stalled client (TCP RWIN exhausted, flaky link) must not be able to
	// pin the writer goroutine forever. The 10s deadline matches WriteJSON.
	w.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	return w.conn.WriteMessage(messageType, data)
}

func (w *safeWSWriter) WriteJSON(v interface{}) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	return w.conn.WriteJSON(v)
}

const (
	// wsReadDeadline gives the client wsPingInterval + slack to send a pong.
	// If we don't see one within this window the read goroutine errors,
	// which is what we want — it propagates to ctx.Cancel and tears the
	// session down. Without this, a half-open WS (router/NAT timeout, lid
	// closed) leaves the docker exec session and its goroutines alive.
	wsReadDeadline = 60 * time.Second
	wsPingInterval = 25 * time.Second
)

// startWSKeepalive arms a read deadline + pong handler on the WS and starts
// a goroutine that pings the client every wsPingInterval. The ping goroutine
// exits when ctx is cancelled (parent handler tearing down). Returns a
// no-op cleanup function for symmetry with defer patterns.
//
// The pattern is the standard gorilla/websocket keepalive recipe. We need
// it on every long-lived WS handler — without it, a half-open connection
// (browser tab crashes mid-flight, NAT entry expires) leaves the read
// goroutine parked indefinitely on ReadMessage and the entire session tree
// alive: docker exec process, log scanner, bridge goroutines.
func startWSKeepalive(ctx context.Context, ws *websocket.Conn, writer *safeWSWriter) {
	_ = ws.SetReadDeadline(time.Now().Add(wsReadDeadline))
	ws.SetPongHandler(func(string) error {
		_ = ws.SetReadDeadline(time.Now().Add(wsReadDeadline))
		return nil
	})
	go func() {
		ticker := time.NewTicker(wsPingInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if err := writer.WriteMessage(websocket.PingMessage, nil); err != nil {
					return
				}
			}
		}
	}()
}

// AuthenticateWS validates a WebSocket request via a single-use ticket
// (preferred — JWT never lands in the URL/access log) or, for back-compat
// with older JS clients, via the ?token= JWT path. Internal cluster proxy
// requests authenticated by mTLS bypass both. Returns the authenticated
// username on success so the caller can attribute/audit the session. A
// refusal writes the 401 and returns auth.ErrUnauthenticatedWS, which the
// caller returns before it upgrades.
func AuthenticateWS(c echo.Context, jwtSecret string) (string, error) {
	if auth.IsInternalProxyRequest(c.Request()) {
		// Internal cluster forward: the originating node authenticated the
		// operator and the proxy middleware re-stamped the verified user into
		// X-SFPanel-Original-User, so it is authoritative for attribution here.
		return c.Request().Header.Get("X-SFPanel-Original-User"), nil
	}
	if user := auth.AuthenticateWSRequest(c.Request(), jwtSecret); user != "" {
		return user, nil
	}
	// c.JSON's error is nil once the 401 is written: returned as the refusal,
	// it let every caller upgrade behind it.
	if err := c.JSON(http.StatusUnauthorized, map[string]string{"error": "unauthorized"}); err != nil {
		return "", err
	}
	return "", auth.ErrUnauthenticatedWS
}

// MetricsWS handles WebSocket connections for real-time metrics streaming.
func MetricsWS(jwtSecret func() string) echo.HandlerFunc {
	return func(c echo.Context) error {
		if _, err := AuthenticateWS(c, jwtSecret()); err != nil {
			return err
		}

		ws, err := Upgrader.Upgrade(c.Response(), c.Request(), nil)
		if err != nil {
			return err
		}
		defer ws.Close()

		ctx, cancel := context.WithCancel(c.Request().Context())
		defer cancel()

		writer := &safeWSWriter{conn: ws}
		// Without keepalive a half-open WS (laptop lid closed, NAT entry
		// expired) leaves the reader goroutine parked on ReadMessage and
		// this loop pushing 2-second JSON payloads into a socket that
		// never drains until the TCP RTO catches up — minutes, not
		// seconds. The pong-driven read deadline kicks the reader so the
		// done channel closes and we tear down promptly.
		startWSKeepalive(ctx, ws, writer)

		done := make(chan struct{})
		go func() {
			defer close(done)
			for {
				if _, _, err := ws.ReadMessage(); err != nil {
					return
				}
			}
		}()

		// Subscribe to the shared sampler instead of polling GetMetrics on a
		// per-client ticker: every dashboard viewer now shares ONE 2s sampler
		// rather than each running their own (≈5 syscalls/tick/viewer).
		samples, unsubscribe := monitor.SubscribeMetrics()
		defer unsubscribe()

		for {
			select {
			case <-done:
				return nil
			case <-ctx.Done():
				return nil
			case metrics, ok := <-samples:
				if !ok {
					return nil
				}
				if err := writer.WriteJSON(metrics); err != nil {
					return nil
				}
			}
		}
	}
}

// Frame coalescing for log streams.
//
// A log stream used to send one WebSocket frame per line: 5000 lines of
// initial tail was 5000 frames, each a write deadline, a syscall and a TLS
// record here and a message event in the browser. Docker hands over those
// 5000 lines in 50 ms; delivered a frame at a time they took two to three
// seconds to land in the page. Lines are gathered into a frame of up to
// frameBatchBytes, flushed when it fills or frameBatchDelay after the first
// line went in — 25 ms is below what a reader can notice on a live tail and
// turns a 5000-line burst into a few dozen frames. Frames may now carry many
// lines, each still newline-terminated; the log viewers split on it.
const (
	frameBatchBytes = 16 * 1024
	frameBatchDelay = 25 * time.Millisecond
)

// validText is frame as a text frame may carry it: a browser has to close the
// socket on one that is not UTF-8.
func validText(frame []byte) []byte {
	return bytes.ToValidUTF8(frame, []byte("\uFFFD"))
}

// demuxLogs takes Docker's framing off the logs of a container without a TTY.
// Each write comes behind an 8-byte header whose length is binary: read line by
// line, a write of 2,688 bytes held a newline in its header and one of a blank
// line was all header, and what was left of them reached the page as junk.
func demuxLogs(framed io.Reader) io.Reader {
	pr, pw := io.Pipe()
	go func() {
		_, err := stdcopy.StdCopy(pw, pw, framed)
		_ = pw.CloseWithError(err)
	}()
	return pr
}

// batchFrames drains lines into write until lines closes or ctx ends. Every
// line must already end with its newline. write returns false to stop.
func batchFrames(ctx context.Context, lines <-chan []byte, write func([]byte) bool) {
	buf := make([]byte, 0, frameBatchBytes)
	timer := time.NewTimer(frameBatchDelay)
	if !timer.Stop() {
		<-timer.C
	}
	armed := false
	flush := func() bool {
		if len(buf) == 0 {
			return true
		}
		ok := write(buf)
		buf = buf[:0]
		return ok
	}
	for {
		select {
		case <-ctx.Done():
			return
		case line, ok := <-lines:
			if !ok {
				flush()
				return
			}
			buf = append(buf, line...)
			if len(buf) >= frameBatchBytes {
				if !flush() {
					return
				}
				if armed && !timer.Stop() {
					<-timer.C
				}
				armed = false
			} else if !armed {
				timer.Reset(frameBatchDelay)
				armed = true
			}
		case <-timer.C:
			armed = false
			if !flush() {
				return
			}
		}
	}
}

// dockerUnavailable answers a Docker stream on a node where Docker cannot be
// reached (yet), before the upgrade, with the code the REST routes use.
func dockerUnavailable(c echo.Context) error {
	return response.Fail(c, http.StatusServiceUnavailable, response.ErrDockerUnavailable,
		"Docker is not available on this node. Install it from Packages, or check that the daemon is running.")
}

// ContainerLogsWS streams container logs over a WebSocket connection.
func ContainerLogsWS(dockerFn func() *docker.Client, jwtSecret func() string) echo.HandlerFunc {
	return func(c echo.Context) error {
		if _, err := AuthenticateWS(c, jwtSecret()); err != nil {
			return err
		}
		dockerClient := dockerFn()
		if dockerClient == nil {
			return dockerUnavailable(c)
		}

		containerID := c.Param("id")

		tail := c.QueryParam("tail")
		// Cap tail at 10000 lines so a misbehaving client (or an XSS
		// payload riding the operator's session) can't ask for "all"
		// against a container with weeks of logs and force the docker
		// daemon to read megabytes off disk into a single WS write.
		if n, err := parseInt(tail); tail == "all" || (err == nil && n > 10000) {
			tail = "10000"
		}
		timestamps := c.QueryParam("timestamps") == "true"
		stream := c.QueryParam("stream")
		since := c.QueryParam("since")

		opts := docker.LogOptions{
			Tail:       tail,
			Timestamps: timestamps,
			Stream:     stream,
			Since:      since,
		}

		ws, err := Upgrader.Upgrade(c.Response(), c.Request(), nil)
		if err != nil {
			return fmt.Errorf("ws upgrade for container %s logs: %w", containerID, err)
		}
		defer ws.Close()

		ctx, cancel := context.WithCancel(c.Request().Context())
		defer cancel()

		logReader, err := dockerClient.ContainerLogs(ctx, containerID, opts)
		if err != nil {
			_ = ws.WriteMessage(websocket.TextMessage, []byte("error: "+response.SanitizeOutput(err.Error())))
			return nil
		}
		defer logReader.Close()

		done := make(chan struct{})
		go func() {
			defer close(done)
			for {
				if _, _, err := ws.ReadMessage(); err != nil {
					cancel()
					return
				}
			}
		}()

		writer := &safeWSWriter{conn: ws}
		startWSKeepalive(ctx, ws, writer)

		plain := io.Reader(logReader)
		if info, err := dockerClient.GetContainer(ctx, containerID); err == nil && info.Config != nil && !info.Config.Tty {
			plain = demuxLogs(logReader)
		}

		lines := make(chan []byte, 256)
		go func() {
			defer close(lines)
			scanner := bufio.NewScanner(plain)
			commonExec.PrepareScanner(scanner)
			for scanner.Scan() {
				line := scanner.Bytes()
				// Copied: the scanner reuses its buffer and the batcher
				// holds lines past the next Scan.
				out := make([]byte, 0, len(line)+1)
				out = append(append(out, line...), '\n')
				select {
				case lines <- out:
				case <-ctx.Done():
					return
				}
			}
		}()

		scanDone := make(chan struct{})
		go func() {
			defer close(scanDone)
			batchFrames(ctx, lines, func(frame []byte) bool {
				return writer.WriteMessage(websocket.TextMessage, validText(frame)) == nil
			})
		}()

		select {
		case <-done:
		case <-scanDone:
		}
		cancel()
		return nil
	}
}

// ComposeLogsWS streams compose project logs over a WebSocket connection.
func ComposeLogsWS(composeManager *docker.ComposeManager, jwtSecret func() string) echo.HandlerFunc {
	return func(c echo.Context) error {
		if _, err := AuthenticateWS(c, jwtSecret()); err != nil {
			return err
		}
		if composeManager.DockerClient() == nil {
			return dockerUnavailable(c)
		}

		project := c.Param("project")
		tail := 100
		if t := c.QueryParam("tail"); t != "" {
			if v, err := parseInt(t); err == nil && v > 0 {
				tail = v
			}
		}
		// Same upper bound as ContainerLogsWS — see comment there.
		if tail > 10000 {
			tail = 10000
		}
		service := c.QueryParam("service")

		ws, err := Upgrader.Upgrade(c.Response(), c.Request(), nil)
		if err != nil {
			return err
		}
		defer ws.Close()

		ctx, cancel := context.WithCancel(c.Request().Context())
		defer cancel()

		done := make(chan struct{})
		go func() {
			defer close(done)
			for {
				if _, _, err := ws.ReadMessage(); err != nil {
					cancel()
					return
				}
			}
		}()

		writer := &safeWSWriter{conn: ws}

		lines := make(chan []byte, 256)
		streamDone := make(chan struct{})
		go func() {
			defer close(streamDone)
			batchFrames(ctx, lines, func(frame []byte) bool {
				if writeErr := writer.WriteMessage(websocket.TextMessage, validText(frame)); writeErr != nil {
					cancel()
					return false
				}
				return true
			})
		}()
		go func() {
			defer close(lines)
			err := composeManager.StreamLogs(ctx, project, tail, service, func(line string) {
				select {
				case lines <- []byte(line + "\n"):
				case <-ctx.Done():
				}
			})
			if err != nil {
				select {
				case lines <- []byte("error: " + response.SanitizeOutput(err.Error()) + "\n"):
				case <-ctx.Done():
				}
			}
		}()

		select {
		case <-done:
		case <-streamDone:
		}
		cancel()
		return nil
	}
}

func parseInt(s string) (int, error) {
	var n int
	for _, c := range s {
		if c < '0' || c > '9' {
			return 0, fmt.Errorf("non-digit character in integer: %c", c)
		}
		n = n*10 + int(c-'0')
		if n > 1000000 {
			return 0, fmt.Errorf("value too large")
		}
	}
	return n, nil
}

// ContainerExecWS creates an exec session in a container and bridges
// it over a WebSocket for interactive terminal access.
func ContainerExecWS(dockerFn func() *docker.Client, jwtSecret func() string, auditWriter *sfdb.AsyncWriter, localNodeIDFn func() string) echo.HandlerFunc {
	return func(c echo.Context) error {
		username, err := AuthenticateWS(c, jwtSecret())
		if err != nil {
			return err
		}
		dockerClient := dockerFn()
		if dockerClient == nil {
			return dockerUnavailable(c)
		}

		containerID := c.Param("id")

		ws, err := Upgrader.Upgrade(c.Response(), c.Request(), nil)
		if err != nil {
			return err
		}
		defer ws.Close()

		// Audit the exec session open: /ws/* bypasses AuditMiddleware (WS
		// upgrades are GET, registered on the root echo), so without this the
		// operator's container-shell opens leave no queryable trail. The path
		// already carries the container id.
		nodeID := ""
		if localNodeIDFn != nil {
			nodeID = localNodeIDFn()
		}
		audit.RecordWSSession(auditWriter, username, c.Request().URL.Path, c.RealIP(), nodeID)

		ctx, cancel := context.WithCancel(c.Request().Context())
		defer cancel()

		hijacked, execID, err := dockerClient.ContainerExec(ctx, containerID, []string{"/bin/sh"})
		if err != nil {
			_ = ws.WriteMessage(websocket.TextMessage, []byte("error: "+response.SanitizeOutput(err.Error())))
			return nil
		}
		defer hijacked.Close()

		writer := &safeWSWriter{conn: ws}
		startWSKeepalive(ctx, ws, writer)

		// Close hijacked connection when context is cancelled (from either goroutine)
		// This unblocks hijacked.Reader.Read() in the Docker reader goroutine
		go func() {
			<-ctx.Done()
			hijacked.Close()
		}()

		// Docker -> WS: read from exec session and forward to WebSocket
		done := make(chan struct{})
		go func() {
			defer close(done)
			defer cancel() // signal the writer goroutine to stop
			buf := make([]byte, 4096)
			for {
				n, err := hijacked.Reader.Read(buf)
				if err != nil {
					return
				}
				// Binary: a read ends wherever it ends, in the middle of a
				// letter too, and a browser closes the socket on a text frame
				// that is not whole UTF-8. A few KB of Korean did it.
				if err := writer.WriteMessage(websocket.BinaryMessage, buf[:n]); err != nil {
					return
				}
			}
		}()

		// WS -> Docker: read from WebSocket and forward to exec session
		wsReadDone := make(chan struct{})
		go func() {
			defer close(wsReadDone)
			defer cancel() // ensure ctx is cancelled if WS read errors, mirroring the reader goroutine
			for {
				_, msg, err := ws.ReadMessage()
				if err != nil {
					return
				}
				var resizeMsg struct {
					Type string `json:"type"`
					Cols int    `json:"cols"`
					Rows int    `json:"rows"`
				}
				if json.Unmarshal(msg, &resizeMsg) == nil && resizeMsg.Type == "resize" {
					// Defensive bounds check: negative values wrap to huge uint
					// in ExecResize; >65535 is larger than any real terminal.
					if resizeMsg.Cols > 0 && resizeMsg.Rows > 0 &&
						resizeMsg.Cols <= 65535 && resizeMsg.Rows <= 65535 {
						_ = dockerClient.ExecResize(ctx, execID, resizeMsg.Cols, resizeMsg.Rows)
					}
					continue
				}
				select {
				case <-ctx.Done():
					return
				default:
				}
				if _, err := hijacked.Conn.Write(msg); err != nil {
					return
				}
			}
		}()

		// Wait for both goroutines to finish before returning. ws.Close() and
		// hijacked.Close() (deferred above) tear down the connections, which
		// unblocks both goroutines' Read calls.
		<-done
		<-wsReadDone
		return nil
	}
}
