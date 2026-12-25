package logs

import (
	"bufio"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/gorilla/websocket"
	"github.com/labstack/echo/v4"
	"github.com/svrforum/SFPanel/internal/api/response"
	"github.com/svrforum/SFPanel/internal/auth"
	commonExec "github.com/svrforum/SFPanel/internal/common/exec"
	"github.com/svrforum/SFPanel/internal/common/platform"
	"github.com/svrforum/SFPanel/internal/common/wsorigin"
)

// logSourceInfo holds metadata about a known log source.
type logSourceInfo struct {
	Name   string
	Path   string
	Filter string // optional grep filter pattern applied when reading
	// FromJournal marks a source the journal also holds, read from there
	// when Path does not exist: Debian 12 and later — Proxmox VE with them —
	// install no rsyslog, so syslog, auth.log and kern.log are never written.
	// Journal is the journalctl match for its messages; empty is everything.
	FromJournal bool
	Journal     []string
}

// validateCustomSourcePath enforces the absolute-path + traversal-free +
// allowlist rules on a candidate log source path. After the literal-path
// check, the path is EvalSymlinks'd (if the target exists) and the resolved
// target is re-validated against the same allowlist — this closes the
// symlink bypass where an attacker places a symlink inside an allowlisted
// dir pointing at /etc/shadow.
func validateCustomSourcePath(p string, allowedPrefixes []string) error {
	if p == "" {
		return fmt.Errorf("path is required")
	}
	if !filepath.IsAbs(p) {
		return fmt.Errorf("path must be absolute")
	}
	// filepath.Clean collapses any ".." segments; a path that escapes the
	// allowlist that way no longer matches a prefix below and is rejected.
	// We deliberately do not reject a literal ".." substring — that wrongly
	// blocks legitimate filenames like "app..2026.log".
	clean := filepath.Clean(p)
	if !hasAllowedPrefix(clean, allowedPrefixes) {
		return fmt.Errorf("custom log path is not in the allowlist")
	}
	if _, err := os.Lstat(clean); err == nil {
		resolved, rerr := filepath.EvalSymlinks(clean)
		if rerr != nil {
			return fmt.Errorf("cannot resolve symlink: %w", rerr)
		}
		if !hasAllowedPrefix(resolved, allowedPrefixes) {
			return fmt.Errorf("path resolves outside the allowlist via symlink")
		}
	}
	return nil
}

// hasAllowedPrefix reports whether cleaned path p sits at or below one of the
// allowed directory prefixes. Matching is on path-segment boundaries so a
// sibling directory that merely shares a textual prefix ("/var/log-evil" vs
// "/var/log") is rejected. It is robust whether or not the caller includes a
// trailing slash on the prefix, so correctness no longer depends on that.
func hasAllowedPrefix(p string, prefixes []string) bool {
	for _, prefix := range prefixes {
		dir := strings.TrimRight(prefix, "/")
		if dir == "" {
			continue
		}
		if p == dir || strings.HasPrefix(p, dir+"/") {
			return true
		}
	}
	return false
}

// builtinLogSources is the template for the per-Handler built-in log source
// map. Each Handler clones this at construction and then optionally points
// the "sfpanel" entry at the configured log path via SetSFPanelLogPath.
// Keeping the template immutable and the per-Handler copy unexported means
// there is no package-level mutable state for tests or parallel Handlers
// to trip over (R0 S-03 cleanup).
var builtinLogSources = map[string]logSourceInfo{
	"syslog": {Name: "System Log", Path: "/var/log/syslog", FromJournal: true},
	// auth and authpriv, the two facilities rsyslog writes to auth.log.
	"auth": {Name: "Auth Log", Path: "/var/log/auth.log", FromJournal: true, Journal: []string{"SYSLOG_FACILITY=4", "SYSLOG_FACILITY=10"}},
	// _TRANSPORT=kernel rather than -k, which also means "this boot only".
	"kern":     {Name: "Kernel Log", Path: "/var/log/kern.log", FromJournal: true, Journal: []string{"_TRANSPORT=kernel"}},
	"sfpanel":  {Name: "SFPanel", Path: "/var/log/sfpanel/sfpanel.log"},
	"dpkg":     {Name: "Package Manager", Path: "/var/log/dpkg.log"},
	"firewall": {Name: "Firewall", Path: "/var/log/kern.log", Filter: "UFW|DOCKER-USER", FromJournal: true, Journal: []string{"_TRANSPORT=kernel"}},
	"fail2ban": {Name: "Fail2ban", Path: "/var/log/fail2ban.log"},
}

// builtinSourceOrder is the order the built-in sources are listed in. The
// page opens the first one that exists, so the system log comes first: it is
// there on every host, where the firewall's is empty on one with no firewall.
var builtinSourceOrder = []string{"syslog", "auth", "kern", "sfpanel", "dpkg", "firewall", "pve-firewall", "fail2ban"}

// orderedSourceIDs is the ids of sources in builtinSourceOrder, then any not
// named there by id. A map's own order changes from one request to the next,
// which is how the list used to be sent.
func orderedSourceIDs(sources map[string]logSourceInfo) []string {
	ids := make([]string, 0, len(sources))
	listed := make(map[string]bool, len(builtinSourceOrder))
	for _, id := range builtinSourceOrder {
		listed[id] = true
		if _, ok := sources[id]; ok {
			ids = append(ids, id)
		}
	}
	var rest []string
	for id := range sources {
		if !listed[id] {
			rest = append(rest, id)
		}
	}
	sort.Strings(rest)
	return append(ids, rest...)
}

// pveFirewallSource is the guests' firewall log pvefw-logger writes on a
// Proxmox VE host, a built-in source there and nowhere else.
var pveFirewallSource = logSourceInfo{Name: "Proxmox Firewall", Path: "/var/log/pve-firewall.log"}

// journalArgs is the journalctl command line for a journal-backed source:
// its last n entries, or with follow, the stream from now on. The
// output format is the one rsyslog writes on Debian, which the page parses.
func journalArgs(info logSourceInfo, n int, follow bool) []string {
	return journalQuery(info, n, follow, lineQuery{})
}

// journalQuery is journalArgs for the entries q asks for. journalctl takes one
// pattern and one priority, so a search in a source that is a pattern itself
// matches both, in either order.
func journalQuery(info logSourceInfo, n int, follow bool, q lineQuery) []string {
	args := []string{"--no-pager", "-q", "-o", "short-iso-precise"}
	if follow {
		args = append(args, "-n", "0", "-f")
	} else {
		args = append(args, "-n", strconv.Itoa(n))
	}
	args = append(args, info.Journal...)
	pattern := info.Filter
	if q.Text != "" {
		text := regexp.QuoteMeta(q.Text)
		if pattern != "" {
			pattern = "(?=.*(" + pattern + "))(?=.*" + text + ")"
		} else {
			pattern = text
		}
		args = append(args, "--case-sensitive=no")
	}
	if pattern != "" {
		args = append(args, "--grep", pattern)
	}
	if q.Errors {
		args = append(args, "-p", "err")
	}
	return args
}

// journalLabel is what the page shows where a file source shows its path.
func journalLabel(info logSourceInfo) string {
	label := strings.Join(append([]string{"journalctl"}, info.Journal...), " ")
	if info.Filter != "" {
		label += " --grep '" + info.Filter + "'"
	}
	return label
}

// cloneBuiltinSources returns a fresh copy of the built-in source map so
// each Handler has an independent, mutable view.
func cloneBuiltinSources() map[string]logSourceInfo {
	out := make(map[string]logSourceInfo, len(builtinLogSources))
	for k, v := range builtinLogSources {
		out[k] = v
	}
	return out
}

// LogSource represents a single log source returned by ListSources.
type LogSource struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Path     string `json:"path"`
	Size     int64  `json:"size"`
	Exists   bool   `json:"exists"`
	Custom   bool   `json:"custom"`
	CustomID int64  `json:"custom_id,omitempty"`
	// Journal is set when the source is read from the journal because its
	// file is absent; Path is then the journalctl selection.
	Journal bool `json:"journal,omitempty"`
}

// LogOutput represents the response payload from ReadLog.
type LogOutput struct {
	Source     string   `json:"source"`
	Lines      []string `json:"lines"`
	TotalLines int      `json:"total_lines"`
	// Searched: the lines are the ones that were asked for, out of the whole log.
	Searched bool `json:"searched,omitempty"`
}

// Handler exposes REST handlers for viewing system and application logs.
type Handler struct {
	DB *sql.DB
	// Cmd reads the journal for a source whose file is absent.
	Cmd commonExec.Commander
	// sources is the per-Handler view of built-in log sources. The
	// "sfpanel" entry is overridden via SetSFPanelLogPath at startup
	// (from cfg.Log.File). Initialized lazily in builtinSources().
	sources map[string]logSourceInfo
}

// builtinSources returns this Handler's built-in source map, cloning the
// package-level template on first access.
func (h *Handler) builtinSources() map[string]logSourceInfo {
	if h.sources == nil {
		h.sources = cloneBuiltinSources()
		if platform.Get().PVE {
			h.sources["pve-firewall"] = pveFirewallSource
		}
	}
	return h.sources
}

// useJournal reports whether info is read from the journal: its file is
// absent and journalctl is there to read.
func (h *Handler) useJournal(info logSourceInfo) bool {
	if !info.FromJournal || h.Cmd == nil {
		return false
	}
	if _, err := os.Stat(info.Path); !os.IsNotExist(err) {
		return false
	}
	return h.Cmd.Exists("journalctl")
}

// SetSFPanelLogPath overrides the "sfpanel" built-in source's path for this
// Handler. Call once at startup from cfg.Log.File; not safe for concurrent
// mutation with in-flight requests.
func (h *Handler) SetSFPanelLogPath(path string) {
	if path == "" {
		return
	}
	srcs := h.builtinSources()
	srcs["sfpanel"] = logSourceInfo{Name: "SFPanel", Path: path}
}

// sameOriginOrEmpty is the shared CSWSH origin check (see common/wsorigin),
// aliased here so the Upgrader and the package test refer to it by name.
var sameOriginOrEmpty = wsorigin.CheckOrigin

var Upgrader = websocket.Upgrader{
	CheckOrigin: sameOriginOrEmpty,
}

// authenticateWS checks a log stream's upgrade. A refusal writes the 401 and
// returns auth.ErrUnauthenticatedWS, which the caller returns before it reads
// the source or upgrades: c.JSON's own error is nil once it has written.
func authenticateWS(c echo.Context, jwtSecret string) error {
	if auth.IsInternalProxyRequest(c.Request()) {
		return nil
	}
	if user := auth.AuthenticateWSRequest(c.Request(), jwtSecret); user != "" {
		return nil
	}
	if err := c.JSON(http.StatusUnauthorized, map[string]string{"error": "unauthorized"}); err != nil {
		return err
	}
	return auth.ErrUnauthenticatedWS
}

// countFileLines returns the total number of lines in a log file.
// When filter is non-empty, only matching lines are counted.
func countFileLines(ctx context.Context, path string, filter string) int {
	if filter != "" {
		cmd := exec.CommandContext(ctx, "grep", "-c", "-E", filter, path)
		out, err := cmd.Output()
		if err != nil {
			return 0
		}
		n, _ := strconv.Atoi(strings.TrimSpace(string(out)))
		return n
	}
	cmd := exec.CommandContext(ctx, "wc", "-l", path)
	out, err := cmd.Output()
	if err != nil {
		return 0
	}
	fields := strings.Fields(string(out))
	if len(fields) > 0 {
		n, _ := strconv.Atoi(fields[0])
		return n
	}
	return 0
}

// ListSources returns the list of known log sources along with their
// availability and file size on disk. Custom sources from the database
// are merged with the built-in system sources.
func (h *Handler) ListSources(c echo.Context) error {
	sources := make([]LogSource, 0, len(h.builtinSources()))

	builtin := h.builtinSources()
	for _, id := range orderedSourceIDs(builtin) {
		info := builtin[id]
		src := LogSource{
			ID:   id,
			Name: info.Name,
			Path: info.Path,
		}

		fi, err := os.Stat(info.Path)
		if err == nil {
			src.Exists = true
			src.Size = fi.Size()
		} else if h.useJournal(info) {
			src.Exists = true
			src.Journal = true
			src.Path = journalLabel(info)
		}

		sources = append(sources, src)
	}

	// Merge custom sources from DB
	if h.DB != nil {
		rows, err := h.DB.Query("SELECT id, source_id, name, path FROM custom_log_sources ORDER BY created_at ASC")
		if err == nil {
			defer rows.Close()
			for rows.Next() {
				var dbID int64
				var sourceID, name, path string
				if err := rows.Scan(&dbID, &sourceID, &name, &path); err != nil {
					continue
				}
				src := LogSource{
					ID:       sourceID,
					Name:     name,
					Path:     path,
					Custom:   true,
					CustomID: dbID,
				}
				fi, err := os.Stat(path)
				if err == nil {
					src.Exists = true
					src.Size = fi.Size()
				}
				sources = append(sources, src)
			}
		}
	}

	return response.OK(c, sources)
}

// allSources returns a merged map of built-in and custom sources.
func (h *Handler) allSources() map[string]logSourceInfo {
	merged := make(map[string]logSourceInfo, len(h.builtinSources()))
	for k, v := range h.builtinSources() {
		merged[k] = v
	}
	if h.DB != nil {
		rows, err := h.DB.Query("SELECT source_id, name, path FROM custom_log_sources")
		if err == nil {
			defer rows.Close()
			for rows.Next() {
				var id, name, path string
				if err := rows.Scan(&id, &name, &path); err != nil {
					continue
				}
				merged[id] = logSourceInfo{Name: name, Path: path}
			}
		}
	}
	return merged
}

// filteredTail runs grep -E filter over path and returns the last n matching
// lines plus the match count, streaming so memory is bounded by n.
func filteredTail(ctx context.Context, filter, path string, n int) ([]byte, int) {
	// #nosec G204 — filter and path come from the hardcoded source table.
	cmd := exec.CommandContext(ctx, "grep", "-E", filter, path)
	stdout, err := cmd.StdoutPipe()
	if err != nil || cmd.Start() != nil {
		return nil, 0
	}
	out, total := tailOfStream(stdout, n)
	_ = cmd.Wait() // grep exits 1 on no matches — that is fine
	return out, total
}

// tailOfStream reads lines from r, returning the last n joined with newlines
// and the total number of lines seen. Memory is bounded by n lines, not by
// the stream.
func tailOfStream(r io.Reader, n int) ([]byte, int) {
	tail := newLineTail(n)
	tail.read(r, nil)
	return tail.bytes(), tail.total
}

// lineTail keeps the last lines of what is read into it, and counts them all.
type lineTail struct {
	ring  []string
	total int
}

func newLineTail(n int) *lineTail {
	return &lineTail{ring: make([]string, max(n, 1))}
}

// read takes the lines of r that keep says yes to; all of them without one.
func (t *lineTail) read(r io.Reader, keep func(string) bool) {
	sc := bufio.NewScanner(r)
	// A kernel log line can run long; the default 64 KB token limit would
	// stop the scan at the first oversize line and silently truncate the tail.
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for sc.Scan() {
		if line := sc.Text(); keep == nil || keep(line) {
			t.ring[t.total%len(t.ring)] = line
			t.total++
		}
	}
}

func (t *lineTail) lines() []string {
	count := min(t.total, len(t.ring))
	out := make([]string, 0, count)
	for i := t.total - count; i < t.total; i++ {
		out = append(out, t.ring[i%len(t.ring)])
	}
	return out
}

func (t *lineTail) bytes() []byte {
	if t.total == 0 {
		return nil
	}
	return []byte(strings.Join(t.lines(), "\n") + "\n")
}

// ReadLog reads the last N lines from the requested log source.
// Query parameters:
//   - source (required): one of the keys in logSources or a custom source
//   - lines  (optional): number of lines to return (default 100, max 5000)
//   - q      (optional): only the lines that hold this text, case ignored
//   - errors (optional, 1): only the lines that report an error
//
// With q or errors the whole log is read, the file rotated away before it
// included, and total_lines is how many lines matched. Older servers know
// neither and answer the last lines: an answer that searched says so.
func (h *Handler) ReadLog(c echo.Context) error {
	sourceKey := c.QueryParam("source")
	if sourceKey == "" {
		return response.Fail(c, http.StatusBadRequest, response.ErrMissingSource, "Query parameter 'source' is required")
	}

	all := h.allSources()
	info, ok := all[sourceKey]
	if !ok {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidSource, fmt.Sprintf("Unknown log source: %s", sourceKey))
	}

	// Parse requested line count with sensible defaults.
	lines := 100
	if raw := c.QueryParam("lines"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 {
			return response.Fail(c, http.StatusBadRequest, response.ErrInvalidLines, "Parameter 'lines' must be a positive integer")
		}
		if n > 5000 {
			n = 5000
		}
		lines = n
	}

	query := lineQuery{Text: strings.TrimSpace(c.QueryParam("q")), Errors: c.QueryParam("errors") == "1"}
	if utf8.RuneCountInString(query.Text) > maxQueryRunes {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidRequest, fmt.Sprintf("Parameter 'q' takes %d characters at most", maxQueryRunes))
	}

	if h.useJournal(info) {
		return h.readJournal(c, sourceKey, info, lines, query)
	}

	// If log file does not exist, return empty result instead of 404
	if _, err := os.Stat(info.Path); os.IsNotExist(err) {
		return response.OK(c, map[string]interface{}{
			"source":    sourceKey,
			"lines":     []string{},
			"available": false,
			"searched":  query.asked(),
		})
	}

	if query.asked() {
		found, total, err := searchLog(c.Request().Context(), info, lines, query)
		if err != nil {
			return response.Fail(c, http.StatusInternalServerError, response.ErrReadError, "Failed to read log: "+response.SanitizeOutput(err.Error()))
		}
		return response.OK(c, LogOutput{Source: sourceKey, Lines: found, TotalLines: total, Searched: true})
	}

	// Use tail (optionally piped through grep) to read the last N lines.
	// #nosec G204 — info.Path is validated against the allowlist above.
	var output []byte
	totalLines := 0
	if info.Filter != "" {
		// grep filter + tail: grep first to filter, then tail for line count
		// #nosec G204 — info.Filter is from the hardcoded allowlist, not user input.
		// Stream grep's output through a ring of the last N lines rather than
		// holding every match. The full match set used to be read into the
		// heap and then piped into a tail process: on a host with UFW logging
		// on, the firewall filter over kern.log matches hundreds of megabytes,
		// all of it resident for the length of the request, for a page that
		// shows a hundred lines. Counting and keeping the tail as the lines
		// go by is O(N returned), needs no second process, and yields the same
		// bytes tail would have.
		output, totalLines = filteredTail(c.Request().Context(), info.Filter, info.Path, lines)
	} else {
		cmd := exec.CommandContext(c.Request().Context(), "tail", "-n", strconv.Itoa(lines), info.Path)
		var err2 error
		output, err2 = cmd.Output()
		if err2 != nil {
			return response.Fail(c, http.StatusInternalServerError, response.ErrReadError, "Failed to read log: "+response.SanitizeOutput(err2.Error()))
		}
		// tail only returns the last N lines; wc -l the file for the true total.
		totalLines = countFileLines(c.Request().Context(), info.Path, "")
	}

	// Split output into individual lines, trimming the trailing empty entry
	// that results from a final newline.
	raw := strings.TrimRight(string(output), "\n")
	var logLines []string
	if raw == "" {
		logLines = []string{}
	} else {
		logLines = strings.Split(raw, "\n")
	}

	// totalLines (computed per-branch above) tells the UI how much of the log
	// is being displayed; never report fewer than what we're returning.
	if totalLines < len(logLines) {
		totalLines = len(logLines)
	}

	return response.OK(c, LogOutput{
		Source:     sourceKey,
		Lines:      logLines,
		TotalLines: totalLines,
	})
}

// readJournal answers ReadLog from the journal. There is no cheap total to
// report — counting means reading every entry — so the total is what came
// back.
func (h *Handler) readJournal(c echo.Context, sourceKey string, info logSourceInfo, lines int, query lineQuery) error {
	out, err := h.Cmd.RunCtx(c.Request().Context(), "journalctl", journalQuery(info, lines, false, query)...)
	out = strings.TrimRight(out, "\n")
	if err != nil {
		// --grep exits 1 when nothing matches, saying nothing.
		if (info.Filter != "" || query.Text != "") && strings.TrimSpace(out) == "" {
			out = ""
		} else {
			return response.Fail(c, http.StatusInternalServerError, response.ErrReadError, "Failed to read the journal: "+response.SanitizeOutput(strings.TrimSpace(out)))
		}
	}
	logLines := []string{}
	if out != "" {
		logLines = strings.Split(out, "\n")
	}
	return response.OK(c, LogOutput{
		Source:     sourceKey,
		Lines:      logLines,
		TotalLines: len(logLines),
		Searched:   query.asked(),
	})
}

// LogStreamWS returns an echo.HandlerFunc that upgrades the connection to a
// WebSocket and streams new log lines in real-time using tail -F.
// Authentication is performed via a "token" query parameter containing a JWT.
//
// Query parameters:
//   - source (required): one of the keys in logSources or a custom source
//   - token  (required): valid JWT
func LogStreamWS(jwtSecret func() string, database *sql.DB) echo.HandlerFunc {
	helper := &Handler{DB: database, Cmd: commonExec.NewCommander()}
	return func(c echo.Context) error {
		if err := authenticateWS(c, jwtSecret()); err != nil {
			return err
		}

		// Validate the requested log source.
		sourceKey := c.QueryParam("source")
		if sourceKey == "" {
			return c.String(http.StatusBadRequest, "missing source parameter")
		}
		all := helper.allSources()
		info, ok := all[sourceKey]
		if !ok {
			return c.String(http.StatusBadRequest, fmt.Sprintf("unknown log source: %s", sourceKey))
		}
		fromJournal := helper.useJournal(info)
		if _, err := os.Stat(info.Path); os.IsNotExist(err) && !fromJournal {
			// This is a WebSocket endpoint: a 200 here is read by the browser as
			// a failed handshake (it expected 101) with no usable payload. Return
			// a real error status — consistent with the 400s above — so the client
			// sees "unavailable" rather than a generic socket failure.
			return c.JSON(http.StatusNotFound, map[string]interface{}{
				"source":    sourceKey,
				"lines":     []string{},
				"available": false,
			})
		}

		// Upgrade to WebSocket.
		ws, err := Upgrader.Upgrade(c.Response(), c.Request(), nil)
		if err != nil {
			return err
		}
		defer ws.Close()

		// Start tail -F to follow the log file, optionally piped through grep.
		// -F (uppercase) follows the filename, so logrotate is handled automatically.
		// #nosec G204 — info.Path and info.Filter are from the hardcoded allowlist.
		// Streaming command — cannot use Commander (needs live stdout pipe)
		// -n 0: from now on. The page reads what is already there itself, and
		// tail's own ten lines came on top of that at every start and every
		// reconnect, so one failed login read as two.
		tailCmd := exec.Command("tail", "-n", "0", "-F", info.Path)
		filter := info.Filter
		if fromJournal {
			// The journal's tail -F, and for the same reason not the
			// Commander: a stream to the client. It is tied to the request so
			// it ends with the handler, and --grep filters inside it, so there
			// is no grep stage.
			// #nosec G204 — the arguments come from the built-in source table.
			tailCmd = exec.CommandContext(c.Request().Context(), "journalctl", journalArgs(info, 0, true)...)
			filter = ""
		}

		var cmd *exec.Cmd
		var stdout *bufio.Reader

		if filter != "" {
			// Pipe tail -F through grep --line-buffered for filtered streaming
			grepCmd := exec.Command("grep", "-E", "--line-buffered", filter)
			tailOut, err := tailCmd.StdoutPipe()
			if err != nil {
				ws.WriteMessage(websocket.TextMessage, []byte("error: "+err.Error()))
				return nil
			}
			grepCmd.Stdin = tailOut

			grepOut, err := grepCmd.StdoutPipe()
			if err != nil {
				ws.WriteMessage(websocket.TextMessage, []byte("error: "+err.Error()))
				return nil
			}

			if err := tailCmd.Start(); err != nil {
				ws.WriteMessage(websocket.TextMessage, []byte("error: "+err.Error()))
				return nil
			}
			if err := grepCmd.Start(); err != nil {
				_ = tailCmd.Process.Kill()
				_ = tailCmd.Wait()
				ws.WriteMessage(websocket.TextMessage, []byte("error: "+err.Error()))
				return nil
			}

			stdout = bufio.NewReader(grepOut)
			cmd = grepCmd

			defer func() {
				_ = tailCmd.Process.Kill()
				_ = tailCmd.Wait()
			}()
		} else {
			pipeOut, err := tailCmd.StdoutPipe()
			if err != nil {
				ws.WriteMessage(websocket.TextMessage, []byte("error: "+err.Error()))
				return nil
			}
			if err := tailCmd.Start(); err != nil {
				ws.WriteMessage(websocket.TextMessage, []byte("error: "+err.Error()))
				return nil
			}
			stdout = bufio.NewReader(pipeOut)
			cmd = tailCmd
		}

		// Ensure the process is killed when the handler exits.
		defer func() {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}()

		// Serialize writes to the WS connection. ws.Close() in the outer
		// handler's defer also writes a close frame, so without this lock
		// the scanner goroutine's WriteMessage can race it.
		var writeMu sync.Mutex
		writeMsg := func(data []byte) error {
			writeMu.Lock()
			defer writeMu.Unlock()
			_ = ws.SetWriteDeadline(time.Now().Add(10 * time.Second))
			return ws.WriteMessage(websocket.TextMessage, data)
		}

		// Read goroutine to detect client disconnect.
		done := make(chan struct{})
		go func() {
			defer close(done)
			for {
				if _, _, err := ws.ReadMessage(); err != nil {
					return
				}
			}
		}()

		// Stream new log lines to the WebSocket client. Block the outer
		// handler return until the scanner is fully drained so the
		// subsequent `defer ws.Close()` can't race an in-flight write.
		scanDone := make(chan struct{})
		go func() {
			defer close(scanDone)
			scanner := bufio.NewScanner(stdout)
			// Lines longer than 64KB (long stack traces, hex dumps) would
			// otherwise make the scanner return an error and silently stop.
			scanner.Buffer(make([]byte, 256*1024), 1024*1024)
			for scanner.Scan() {
				if err := writeMsg(validText(scanner.Bytes())); err != nil {
					return
				}
			}
		}()

		// Block until the client disconnects.
		<-done
		// Kill the subprocess(es) FIRST so their stdout pipe closes — this
		// unblocks scanner.Scan() in the goroutine below. Without this kick,
		// `tail -F` never returns EOF on its own and the goroutine (plus the
		// whole subprocess tree) leaks for the lifetime of the panel on every
		// client disconnect. The deferred Process.Kill+Wait at the top of the
		// handler still runs and reaps the zombie cleanly.
		_ = cmd.Process.Kill()
		if tailCmd != nil && tailCmd != cmd {
			// Filtered path: also stop the upstream tail so grep's stdin EOFs.
			_ = tailCmd.Process.Kill()
		}
		// Now wait for the scanner goroutine to drain, so the handler's
		// outer ws.Close() can't race an in-flight write. Bounded by a 2s
		// deadline so a wedged scanner (SIGKILL race, non-cancellable syscall)
		// can't keep the WS open indefinitely. The goroutine will eventually
		// exit when its read errors out; we just don't block on it.
		select {
		case <-scanDone:
		case <-time.After(2 * time.Second):
			slog.Warn("logs: scanner drain timeout, abandoning goroutine",
				"component", "logs")
		}
		return nil
	}
}

// AddCustomSource adds a new custom log source.
// POST /api/v1/logs/custom-sources
func (h *Handler) AddCustomSource(c echo.Context) error {
	var req struct {
		Name string `json:"name"`
		Path string `json:"path"`
	}
	if err := c.Bind(&req); err != nil {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidBody, "Invalid request body")
	}

	req.Name = strings.TrimSpace(req.Name)
	req.Path = strings.TrimSpace(req.Path)

	if req.Name == "" || req.Path == "" {
		return response.Fail(c, http.StatusBadRequest, response.ErrMissingFields, "Both 'name' and 'path' are required")
	}

	// Restricted to /var/log and /opt. /home and /tmp were previously permitted
	// but contained user-private material (SSH keys, .env, .bash_history) and
	// tmpfs indirection that made path canonicalization unreliable.
	allowedPrefixes := []string{"/var/log/", "/opt/"}
	if err := validateCustomSourcePath(req.Path, allowedPrefixes); err != nil {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidPath, err.Error())
	}
	cleanPath := filepath.Clean(req.Path)

	// Generate source_id from name: lowercase, replace spaces with hyphens
	sourceID := customSourceID(req.Name)

	// Check for collision with built-in sources
	if _, ok := h.builtinSources()[sourceID]; ok {
		return response.Fail(c, http.StatusConflict, response.ErrSourceExists, "A built-in source with this ID already exists")
	}

	res, err := h.DB.Exec(
		"INSERT INTO custom_log_sources (source_id, name, path) VALUES (?, ?, ?)",
		sourceID, req.Name, cleanPath,
	)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return response.Fail(c, http.StatusConflict, response.ErrSourceExists, "A custom source with this name already exists")
		}
		return response.Fail(c, http.StatusInternalServerError, response.ErrDBError, fmt.Sprintf("Failed to add source: %v", err))
	}

	id, _ := res.LastInsertId()

	src := LogSource{
		ID:     sourceID,
		Name:   req.Name,
		Path:   req.Path,
		Custom: true,
	}
	fi, statErr := os.Stat(req.Path)
	if statErr == nil {
		src.Exists = true
		src.Size = fi.Size()
	}

	return response.OK(c, map[string]interface{}{
		"id":     id,
		"source": src,
	})
}

// DeleteCustomSource deletes a custom log source by its database ID.
// DELETE /api/v1/logs/custom-sources/:id
func (h *Handler) DeleteCustomSource(c echo.Context) error {
	idStr := c.Param("id")
	id, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidID, "Invalid source ID")
	}

	res, err := h.DB.Exec("DELETE FROM custom_log_sources WHERE id = ?", id)
	if err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrDBError, fmt.Sprintf("Failed to delete source: %v", err))
	}

	affected, _ := res.RowsAffected()
	if affected == 0 {
		return response.Fail(c, http.StatusNotFound, response.ErrNotFound, "Custom source not found")
	}

	return response.OK(c, map[string]string{"message": "Custom source deleted"})
}

// validText is a line as a text frame can carry it. A browser has to close the
// socket on a frame that is not UTF-8, and the page then reconnected every
// three seconds for as long as it was open. Each stray byte becomes one U+FFFD,
// as it does in the JSON of a read, so that the page can match the two.
func validText(line []byte) []byte {
	if utf8.Valid(line) {
		return line
	}
	return []byte(string([]rune(string(line))))
}

// customSourceID makes a source's id out of its name: lower case, spaces as
// hyphens, and a custom- prefix to stay clear of the built-in ones. What the id
// cannot hold is told apart by a hash: Korean names lost every letter, so one
// was refused as empty and any two others "already existed".
func customSourceID(name string) string {
	id := strings.ToLower(strings.ReplaceAll(name, " ", "-"))
	slug := regexp.MustCompile(`[^a-z0-9_-]`).ReplaceAllString(id, "")
	if slug != id {
		sum := sha256.Sum256([]byte(name))
		slug = strings.Trim(slug, "-") + "-" + hex.EncodeToString(sum[:4])
	}
	return "custom-" + strings.TrimPrefix(slug, "-")
}
