package ai

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"os"
	osExec "os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/creack/pty"
	"github.com/gorilla/websocket"
	"github.com/labstack/echo/v4"

	"github.com/svrforum/SFPanel/internal/api/response"
	"github.com/svrforum/SFPanel/internal/auth"
	"github.com/svrforum/SFPanel/internal/common/safe"
	"github.com/svrforum/SFPanel/internal/common/wsorigin"
	sfdb "github.com/svrforum/SFPanel/internal/db"
	"github.com/svrforum/SFPanel/internal/feature/audit"
)

var attachUpgrader = websocket.Upgrader{CheckOrigin: wsorigin.CheckOrigin}

// Same half-open detection as the terminal: ping every 30 s, give up on a
// client that has not ponged for 70 s.
const (
	attachPingInterval = 30 * time.Second
	attachReadDeadline = 70 * time.Second
	attachWriteTimeout = 10 * time.Second
)

// replayHistory turns capture-pane output (LF-separated, ANSI kept by -e)
// into terminal bytes with CR LF line ends, so xterm lays the lines out
// exactly as tmux did.
func replayHistory(out string) []byte {
	out = strings.TrimRight(out, "\n")
	if out == "" {
		return nil
	}
	return []byte(strings.ReplaceAll(out, "\n", "\r\n") + "\r\n")
}

// sessionAccount is the account a session runs as: its row's, or, for a live
// session without one, the account whose socket the list found it on
// (rowlessAccount). Not simply the panel account's: the sockets are per uid,
// and a row-less session of another account, looked for on the panel's
// socket, answered [session ended] while the list, which had found it on its
// own, kept it live — the page reconnected to it until it gave up (#134). A
// session on no socket at all is left to the panel account, which is only
// asked whether it is there: the attach answers [session ended], as it does
// for a row whose session is gone.
//
// "Without a row" only when the table really has none for it. A read error is
// not a not-found: silently switching the account would reach the wrong
// session. When failed is true, err is the response to return.
func (h *Handler) sessionAccount(c echo.Context, id string) (acct Account, failed bool, err error) {
	row, found, rerr := getSessionRow(h.DB, id)
	if rerr != nil {
		return h.panel, true, response.Fail(c, http.StatusInternalServerError, response.ErrInternalError, "could not read the session")
	}
	if !found {
		a, live, lerr := h.rowlessAccount(id)
		if lerr != nil {
			return h.panel, true, response.Fail(c, http.StatusInternalServerError, response.ErrInternalError, "could not list sessions")
		}
		if !live {
			return h.panel, false, nil
		}
		return a, false, nil
	}
	a, ok := h.resolveAccount(row.RunAs)
	if !ok {
		return h.panel, true, response.Fail(c, http.StatusBadRequest, response.ErrInvalidAccount, "the session's account no longer exists")
	}
	return a, false, nil
}

// SessionText — GET /ai/sessions/:id/text: the session's history and screen as
// plain text, for the terminal page's text view. tmux draws into the
// terminal's alternate buffer, so the browser only ever holds one screen of a
// session; the rest lives here. -J joins the lines tmux wrapped at the pane's
// width, so a copied command or path comes out whole.
func (h *Handler) SessionText(c echo.Context) error {
	id := c.Param("id")
	if !validSessionID(id) {
		return response.Fail(c, http.StatusNotFound, response.ErrAISessionNotFound, "no such session")
	}
	acct, failed, err := h.sessionAccount(c, id)
	if failed {
		return err
	}
	out, err := h.tmux(acct, "capture-pane", "-p", "-J", "-t", id, "-S", "-"+strconv.Itoa(historyLines))
	if err != nil {
		return response.Fail(c, http.StatusNotFound, response.ErrAISessionNotFound, "no such session")
	}
	return response.OK(c, map[string]string{"text": paneText(out)})
}

// SessionScrollback — GET /ai/sessions/:id/scrollback: the history a phone's
// history view scrolls. tmux keeps a session's history and the browser holds
// one screen of it, so scrolling it through tmux moved a line per round trip;
// the page scrolls this copy itself instead, a pixel at a time. Colours (-e)
// and wrapped lines joined (-J) as in the attach's replay, from historyLines
// back down to the screen's last row, blank rows included: the copy's bottom
// is the screen the page shows, row for row — when the pane is the page's
// size (cols, rows: another client may be tmux's latest) and not scrolled
// back in copy mode.
//
// No copy, and the page scrolls through tmux, when either side is elsewhere:
// a program in the alternate screen keeps its own history out of tmux's reach
// (capture-pane would answer with the history from before it started and its
// screen); copy mode shows a view of the history the copy's bottom is not.
func (h *Handler) SessionScrollback(c echo.Context) error {
	id := c.Param("id")
	if !validSessionID(id) {
		return response.Fail(c, http.StatusNotFound, response.ErrAISessionNotFound, "no such session")
	}
	acct, failed, err := h.sessionAccount(c, id)
	if failed {
		return err
	}
	state, err := h.tmux(acct, "display-message", "-p", "-t", id, "#{alternate_on} #{pane_in_mode} #{pane_width} #{pane_height}")
	if err != nil {
		return response.Fail(c, http.StatusNotFound, response.ErrAISessionNotFound, "no such session")
	}
	f := strings.Fields(state)
	for len(f) < 4 {
		f = append(f, "")
	}
	cols, _ := strconv.Atoi(f[2])
	rows, _ := strconv.Atoi(f[3])
	answer := map[string]any{"alternate": f[0] == "1", "copy_mode": f[1] == "1", "cols": cols, "rows": rows, "text": ""}
	if f[0] == "1" || f[1] == "1" {
		return response.OK(c, answer)
	}
	out, err := h.tmux(acct, "capture-pane", "-p", "-e", "-J", "-t", id, "-S", "-"+strconv.Itoa(historyLines))
	if err != nil {
		return response.Fail(c, http.StatusNotFound, response.ErrAISessionNotFound, "no such session")
	}
	answer["text"] = strings.TrimSuffix(out, "\n")
	return response.OK(c, answer)
}

// paneText drops what capture-pane -J keeps but a copy does not want: the
// blanks at the end of every line and the empty rows below the last output.
func paneText(out string) string {
	lines := strings.Split(out, "\n")
	for i, l := range lines {
		lines[i] = strings.TrimRight(l, " ")
	}
	for len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return strings.Join(lines, "\n")
}

// Enable wheel reporting on every attach, including sessions created by older
// panels with mouse off. tmux uses the terminal's alternate buffer: its history
// lives in tmux, not in xterm's scrollback. Mouse input reaches copy mode or the
// active CLI according to tmux's native bindings. Touch scrolling is bound here
// too, for the same reason: the server may have been started by an older panel.
// One chain, so a tmux that refused a binding would refuse the attach as well;
// every version from the 3.2 floor takes them (checked on 3.2a, 3.4 and 3.6).
func (h *Handler) attachArgv(acct Account, id string) (string, []string) {
	name, argv := h.tmuxBase(acct)
	argv = append(argv, "set-option", "-t", id, "mouse", "on", ";")
	for _, cmd := range touchScrollCommands() {
		argv = append(append(argv, cmd...), ";")
	}
	return name, append(argv, "attach-session", "-t", id)
}

// touchScrollCommands bind the page's touch scrolling (GET /ai/tools
// touch_scroll). A finger has to move the view by the lines it travelled, and
// one wheel report is five lines to tmux's copy mode but one row to Codex, so no
// count of plain reports suits both — and changing copy mode's notch would
// change every desktop mouse wheel with it. The page therefore sends each line
// as a pair: a wheel report with Shift held, which xterm.js never sends for a
// mouse, then a plain one.
//
// In copy mode, or in a pane with nothing that takes the wheel itself, the
// Shift report moves copy mode one line, entering it first as the root
// binding's copy-mode -e does, and the plain report after it is spent on a
// table that only selects the pane. A program that takes the wheel — tmux's own
// test: alternate screen or mouse mode — gets nothing from the Shift report and
// the plain one as from a mouse: one report per line, which the program scales
// as it likes (Codex one row, vim three lines).
//
// Mouse events, not keys, on purpose: tmux takes a quick run of keys for a paste
// and skips the bindings, and the pairs of a drag arrive in runs. Turning that
// detection off instead (assume-paste-time 0) put pastes into a scrolled-back
// pane through copy mode's bindings, where Space pages down and leaves at the
// bottom, so the rest of the paste ran in the shell.
//
// The page sends each pair in one write: tmux drops a key after a table switch
// when the table does not bind it, so a lone Shift report would swallow the
// next keystroke.
func touchScrollCommands() [][]string {
	const program = "#{||:#{alternate_on},#{mouse_any_flag}}"
	return [][]string{
		{"bind-key", "-n", "S-WheelUpPane", "if-shell", "-F", "#{pane_in_mode}",
			"send-keys -X scroll-up ; switch-client -T sfpanel-touch",
			"if-shell -F '#{?" + program + ",0,1}' 'copy-mode -e ; send-keys -X scroll-up ; switch-client -T sfpanel-touch'"},
		{"bind-key", "-n", "S-WheelDownPane", "if-shell", "-F", "#{pane_in_mode}",
			"send-keys -X scroll-down ; switch-client -T sfpanel-touch"},
		{"bind-key", "-T", "sfpanel-touch", "WheelUpPane", "select-pane"},
		{"bind-key", "-T", "sfpanel-touch", "WheelDownPane", "select-pane"},
	}
}

// What the attach client runs with.
const (
	attachTerm = "TERM=xterm-256color"
	attachPath = "PATH=/usr/local/bin:/usr/bin:/bin"
	attachLang = "LANG=C.UTF-8"
)

// attachEnv is the environment of the tmux client. The panel's own account
// gets the panel's environment — same account, same privileges, nothing to
// cross. Any other account gets these four variables and nothing else: the
// client is exec'd through runuser and then runs as *them*, and after that
// exec its /proc/self/environ is readable by them, so the panel's environment
// would be theirs to read. `SFPANEL_JWT_SECRET` is a supported config
// override (internal/config/config.go), i.e. the ability to mint admin
// tokens; systemd's `NOTIFY_SOCKET` is a smaller instance of the same leak.
// A tmux client needs no more than this: -f /dev/null leaves no config to
// find and the socket is named absolutely with -S, so neither HOME nor
// TMUX_TMPDIR decides where it looks.
//
// The session's profile is deliberately not among them. The variable belongs
// to the process running the tool, and that process's environment was fixed
// when the session was spawned (spec §4); this client only draws the pane it
// attaches to, so setting it here would change nothing and could only
// disagree with what the pane actually runs on.
func attachEnv(base []string, acct, panel Account) []string {
	if acct.Name == panel.Name {
		return append(base, attachTerm)
	}
	return []string{attachTerm, attachPath, attachLang, "HOME=" + acct.Home}
}

// controlMsg is a text frame that is not input (input comes as binary):
// "resize" with the page's grid, "latest" (see leaveCopyMode), or "visible",
// by which the page says whether somebody is looking at it (see look).
// Anything else in a text frame is written to the session, as it always was —
// so a page sends the last two only to a panel whose GET /ai/tools says
// attach_latest and attach_visible.
type controlMsg struct {
	Type string `json:"type"`
	Cols uint16 `json:"cols"`
	Rows uint16 `json:"rows"`
	On   bool   `json:"on"`
}

// leaveCopyMode puts a pane that is scrolled back in tmux's copy mode on its
// live screen again: what "latest output" means to a session whose history
// lives in tmux, where the page's own scrolling has nothing to move. One tmux
// command, so the check and the cancel cannot straddle a change of mode — and
// a pane that is not in copy mode is sent nothing: a blind `q` or Escape there
// is a key to the program, and Escape stops an AI CLI mid-answer.
//
// Not an HTTP route: it would add a row to the audit log for every tap of a
// scroll button.
func (h *Handler) leaveCopyMode(acct Account, id string) {
	if _, err := h.tmux(acct, "if-shell", "-F", "-t", id, "#{pane_in_mode}", "send-keys -X -t "+id+" cancel"); err != nil {
		slog.Debug("tmux leave copy mode", "component", "ai", "session", id, "err", err)
	}
}

const (
	// viewerTTL is how long a page's word that it is being looked at holds. It
	// repeats it every 20 s; one that has gone quiet is taken for gone, though
	// its socket is open: a phone that froze the page still answers pings.
	viewerTTL = 60 * time.Second
	// seenEvery is how often one session's look is written down while it lasts.
	seenEvery = 10 * time.Second
)

// view is who is looking at one session. The pages are in memory only, as their
// sockets are; when it was last looked at goes to tmux (MarkSeen), where it
// lives as long as the session does.
type view struct {
	pages   map[any]time.Time // attach socket → its last word that it is looked at
	last    time.Time         // the last look; tmux gets it a moment later
	next    time.Time         // the look to write next, zero for none
	wrote   time.Time         // the last one that was given to the writer
	writing bool
}

// look takes one page's word for whether somebody is looking at the session:
// on again and again while it is so, off when it stops being so or the socket
// ends. A moment that ends is always written, however short after the last
// write: a turn that finished while it was watched has been seen, and what was
// written before it ended does not say so.
//
// The write is a tmux command, and this runs in the attach's read loop, which
// carries the operator's keys: it goes to a goroutine, one to a session, so
// that a tmux that takes its time holds up neither the typing nor a queue.
func (h *Handler) look(acct Account, id string, page any, on bool) {
	now := h.now()
	h.viewMu.Lock()
	defer h.viewMu.Unlock()
	v := h.views[id]
	if v == nil {
		if !on {
			return
		}
		if h.views == nil {
			h.views = map[string]*view{}
		}
		// Sessions come and go: one nobody has looked at for an hour is
		// forgotten here, and tmux has had the time long since.
		for old, o := range h.views {
			if len(o.pages) == 0 && !o.writing && now.Sub(o.last) > time.Hour {
				delete(h.views, old)
			}
		}
		v = &view{pages: map[any]time.Time{}}
		h.views[id] = v
	}
	said, looking := v.pages[page]
	switch {
	case on:
		v.pages[page], v.last = now, now
		if now.Sub(v.wrote) < seenEvery {
			return
		}
	case looking:
		delete(v.pages, page)
		if now.Sub(said) >= viewerTTL {
			return // it stopped long ago, without a word
		}
		v.last = now
	default:
		return
	}
	v.next, v.wrote = now, now
	if !v.writing {
		v.writing = true
		safe.Go("ai-seen", func() { h.writeSeen(acct, id, v) })
	}
}

// writeSeen writes the session's looks until there is none left to write.
func (h *Handler) writeSeen(acct Account, id string, v *view) {
	for {
		h.viewMu.Lock()
		at := v.next
		v.next = time.Time{}
		v.writing = !at.IsZero()
		h.viewMu.Unlock()
		if at.IsZero() {
			return
		}
		if _, err := h.tmux(acct, "set-option", "-t", id, MarkSeen, strconv.FormatInt(at.Unix(), 10)); err != nil {
			slog.Debug("tmux set the session's last look", "component", "ai", "session", id, "err", err)
		}
	}
}

// viewedAt is when somebody last looked at the session: now, while a page says
// so, or the later of what this panel remembers and what tmux holds (seen).
// Zero is never.
func (h *Handler) viewedAt(id string, seen, now time.Time) time.Time {
	seen = notAfter(seen, now)
	h.viewMu.Lock()
	defer h.viewMu.Unlock()
	v := h.views[id]
	if v == nil {
		return seen
	}
	for _, said := range v.pages {
		if now.Sub(said) < viewerTTL {
			return now
		}
	}
	return latest(seen, v.last)
}

// AttachWS — GET /ws/ai/attach?session_id=. One tmux client per socket; the
// client dies with the socket and the session does not notice.
func (h *Handler) AttachWS(jwtSecret func() string, auditWriter *sfdb.AsyncWriter, localNodeIDFn func() string) echo.HandlerFunc {
	return func(c echo.Context) error {
		username, err := auth.AuthenticateWSUpgrade(c.Response(), c.Request(), jwtSecret())
		if err != nil {
			return err
		}
		id := c.QueryParam("session_id")
		if !validSessionID(id) {
			return response.Fail(c, http.StatusNotFound, response.ErrAISessionNotFound, "no such session")
		}
		acct, failed, err := h.sessionAccount(c, id)
		if failed {
			return err
		}

		ws, err := attachUpgrader.Upgrade(c.Response(), c.Request(), nil)
		if err != nil {
			return err
		}
		defer ws.Close()

		nodeID := ""
		if localNodeIDFn != nil {
			nodeID = localNodeIDFn()
		}
		// /ws/* bypasses AuditMiddleware; this is a host shell, so leave a row.
		audit.RecordWSSession(auditWriter, username, c.Request().URL.Path, c.RealIP(), nodeID)
		slog.Info("ai session attach", "component", "ai", "user", username, "id", id, "account", acct.Name)

		var writeMu sync.Mutex
		send := func(mt int, b []byte) error {
			writeMu.Lock()
			defer writeMu.Unlock()
			_ = ws.SetWriteDeadline(time.Now().Add(attachWriteTimeout))
			return ws.WriteMessage(mt, b)
		}

		// 1. Gone? One notice, then close — the page refreshes its list.
		if _, err := h.tmux(acct, "has-session", "-t", id); err != nil {
			_ = send(websocket.TextMessage, []byte("\r\n[session ended]\r\n"))
			return nil
		}

		// 2. Replay history into the normal buffer before attach switches to
		// tmux's alternate screen. Live history navigation is handled by tmux.
		if out, err := h.tmux(acct, "capture-pane", "-p", "-e", "-J", "-t", id, "-S", "-"+strconv.Itoa(historyLines), "-E", "-1"); err == nil {
			if b := replayHistory(out); len(b) > 0 {
				if err := send(websocket.BinaryMessage, b); err != nil {
					return nil
				}
			}
		}

		// 3. The attach client. os/exec directly: pty.Start needs the raw
		// *exec.Cmd, and the process lives exactly as long as this socket.
		name, argv := h.attachArgv(acct, id)
		cmd := osExec.Command(name, argv...)
		cmd.Env = attachEnv(os.Environ(), acct, h.panel)
		ptmx, err := pty.Start(cmd)
		if err != nil {
			_ = send(websocket.TextMessage, []byte("Failed to attach: "+response.SanitizeOutput(err.Error())))
			return nil
		}
		defer func() {
			ptmx.Close()
			if cmd.Process != nil {
				_ = cmd.Process.Kill()
			}
			_ = cmd.Wait()
		}()
		_ = touchSessionAttached(h.DB, id)

		// PTY → WS. When the client exits (session killed elsewhere) the
		// read ends and the socket is closed, which unblocks the loop below.
		done := make(chan struct{})
		go func() {
			defer close(done)
			buf := make([]byte, 8192)
			for {
				n, err := ptmx.Read(buf)
				if n > 0 {
					if werr := send(websocket.BinaryMessage, buf[:n]); werr != nil {
						return
					}
				}
				if err != nil {
					return
				}
			}
		}()
		go func() {
			<-done
			_ = send(websocket.TextMessage, []byte("\r\n[detached]\r\n"))
			_ = ws.Close()
		}()
		go func() {
			t := time.NewTicker(attachPingInterval)
			defer t.Stop()
			for {
				select {
				case <-done:
					return
				case <-t.C:
					if err := send(websocket.PingMessage, nil); err != nil {
						return
					}
				}
			}
		}()
		_ = ws.SetReadDeadline(time.Now().Add(attachReadDeadline))
		ws.SetPongHandler(func(string) error {
			_ = ws.SetReadDeadline(time.Now().Add(attachReadDeadline))
			return nil
		})

		// Whatever ends the socket ends the look: a page that moves on to another
		// session closes this one and says nothing.
		defer h.look(acct, id, ws, false)

		// WS → PTY (runs until the socket closes).
		for {
			mt, msg, err := ws.ReadMessage()
			if err != nil {
				return nil
			}
			if mt == websocket.TextMessage {
				var r controlMsg
				if json.Unmarshal(msg, &r) == nil {
					switch r.Type {
					case "resize":
						if r.Cols == 0 || r.Rows == 0 {
							continue // a 0×0 winsize wedges full-screen TUIs
						}
						_ = pty.Setsize(ptmx, &pty.Winsize{Cols: r.Cols, Rows: r.Rows})
						continue
					case "latest":
						h.leaveCopyMode(acct, id)
						continue
					case "visible":
						h.look(acct, id, ws, r.On)
						continue
					}
				}
			}
			if _, err := ptmx.Write(msg); err != nil {
				return nil
			}
		}
	}
}
