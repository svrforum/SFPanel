package ai

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"os"
	osExec "os/exec"
	"regexp"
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
	// keyPause and textPause are how long after one question to tmux about a key
	// the next may come: about a key that can be an answer by itself, and about
	// text, which is typed ten keys a second and answers nothing. For an account
	// that is not the panel's each question leaves two lines in the login log
	// (runuser). A letter is part of a text within keyPause of the one before it;
	// where the session asks something, the last one may be the answer all the
	// same, and is asked about when nothing has followed it for keyPause.
	keyPause  = time.Second
	textPause = 10 * time.Second
	// enterEvery is how often an Enter is written down for its own sake.
	enterEvery = 10 * time.Second
)

// view is who is at one session: the pages on which somebody looks at it, and
// the last key. It is in memory, as the pages' sockets are, and answers for as
// long as the panel runs.
//
// tmux gets only what a hook, or a panel that starts later, needs of it
// (MarkSeen, MarkKey). For every option that is set, on any session, tmux draws
// every page of the account anew: a few KB each, and a screen reader starts
// reading from the top.
type view struct {
	pages map[any]time.Time // attach socket → its last word that it is looked at
	// In whole seconds, as tmux's times are.
	last  time.Time // the last look
	next  time.Time // the look to write next, zero for none
	wrote time.Time // the last one that was given to the writer
	// In milliseconds, as a Stamp is.
	typed    time.Time // the last key, and the last click that the tool took
	clicked  time.Time // the last click, taken or not: tmux says which (heard)
	pressed  string    // where the button of the mouse has gone down
	keyDue   bool      // tmux has not been told of the key
	clickDue bool      // nor of the click
	enter    bool      // one of the keys it has not been told of was an Enter
	answer   bool      // and one of them can be an answer by itself
	asks     bool      // the tool waited for one, when tmux was last asked
	writing  bool

	letter time.Time   // the last letter typed, by the clock of this process
	asked  time.Time   // when tmux was last asked about a key, by the same
	later  *time.Timer // for a key that has to wait for the next question
}

// looking is whether a page says that somebody looks at the session.
func (v *view) looking(now time.Time) bool {
	for _, said := range v.pages {
		if now.Sub(said) < viewerTTL {
			return true
		}
	}
	return false
}

// viewOf is the session's view, made if there is none. viewMu is held.
func (h *Handler) viewOf(id string, now time.Time) *view {
	v := h.views[id]
	if v == nil {
		if h.views == nil {
			h.views = map[string]*view{}
		}
		// Sessions come and go: one nobody has been at for an hour is forgotten
		// here. tmux was told long ago.
		for old, o := range h.views {
			if len(o.pages) == 0 && !o.writing && now.Sub(latest(o.last, o.typed)) > time.Hour {
				delete(h.views, old)
			}
		}
		v = &view{pages: map[any]time.Time{}}
		h.views[id] = v
	}
	return v
}

// look takes one page's word for whether somebody is looking at the session:
// on again and again while it is so, off when it stops being so or the socket
// ends. Written down is when a look begins, and when the last page's ends: a
// turn that finished while it was watched has been seen, and the beginning of
// the look does not say so.
func (h *Handler) look(acct Account, id string, page any, on bool) {
	now := h.now()
	h.viewMu.Lock()
	defer h.viewMu.Unlock()
	if h.views[id] == nil && !on {
		return
	}
	v := h.viewOf(id, now)
	said, known := v.pages[page]
	switch {
	case on:
		goesOn := v.looking(now)
		v.pages[page], v.last = now, now.Truncate(time.Second)
		if goesOn {
			return
		}
	case known:
		delete(v.pages, page)
		if now.Sub(said) < viewerTTL { // or it stopped long ago, without a word
			v.last = now.Truncate(time.Second)
		}
		if v.looking(now) {
			return
		}
	default:
		return
	}
	h.writeLook(acct, id, v, v.last)
}

// keepLook is called with the state each time the session is read, and writes
// down two things look cannot know. A state that came up while somebody looks is
// seen: the panel may be restarted before that page is closed. And a look can
// end without a word, on a phone that froze the page.
func (h *Handler) keepLook(acct Account, id string, st sessionState, now time.Time) {
	h.viewMu.Lock()
	defer h.viewMu.Unlock()
	switch v := h.views[id]; {
	case v == nil:
	case !v.looking(now):
		h.writeLook(acct, id, v, v.last)
	case st.State == StateWaiting && st.Reason != ReasonQuiet && !v.wrote.After(st.Since):
		h.writeLook(acct, id, v, now.Truncate(time.Second))
	}
}

// writeLook has tmux told that the session was looked at. viewMu is held.
func (h *Handler) writeLook(acct Account, id string, v *view, at time.Time) {
	if at.Equal(v.wrote) {
		return
	}
	v.next, v.wrote = at, at
	h.writeView(acct, id, v)
}

// viewedAt is when somebody last looked at the session: now, while a page says
// so, or the later of what this panel remembers and what tmux holds (seen).
// Zero is never.
func (h *Handler) viewedAt(id string, seen, now time.Time) time.Time {
	seen = notAfter(seen, now)
	h.viewMu.Lock()
	defer h.viewMu.Unlock()
	v := h.views[id]
	switch {
	case v == nil:
		return seen
	case v.looking(now):
		return now
	}
	return latest(seen, v.last)
}

// unasked is what a terminal sends by itself, in the same stream as the keys:
// reports of the mouse and of the focus, and its answers to what tmux asks of
// every terminal that attaches (what it is, its colours, its size). The last two
// kinds begin like Alt+P and Alt+], which end there.
var unasked = regexp.MustCompile(`^(?s:\x1b\[(?:<[0-9;]*[Mm]|[IO]|[?>=][0-9;]*[ -/]*[@-~]|[0-9;]*(?:\$y|[Rnt]))|\x1b[P\]].+?(?:\x1b\\|\x07|$))`)

// typing is the part of a page's input that somebody has typed: an arrow key or
// Esc is, a mouse that passes over the page is not.
func typing(input []byte) []byte {
	for len(input) > 0 {
		at := unasked.FindIndex(input)
		if at == nil {
			return input
		}
		input = input[at[1]:]
	}
	return nil
}

// leftButton is a report of the mouse's first button, pressed (M) or let go (m),
// and where. A finger on a phone's screen is one too.
var leftButton = regexp.MustCompile(`\x1b\[<0;([0-9]+;[0-9]+)([Mm])`)

// clicks takes in what the button does and is whether that was a click: down and
// up in one place. One that was moved in between has marked text. viewMu is held.
func (v *view) clicks(input []byte) (clicked bool) {
	for _, m := range leftButton.FindAllSubmatch(input, -1) {
		if at := string(m[1]); m[2][0] == 'M' {
			v.pressed = at
		} else {
			clicked, v.pressed = clicked || at == v.pressed, ""
		}
	}
	return clicked
}

// typedInto notes when somebody types into the session, from what its page
// sends: a key after a question or a bell is the answer to it. So is a click, if
// the program there takes the mouse, as Claude Code does in its fullscreen
// rendering: "1. Yes" can be tapped.
func (h *Handler) typedInto(acct Account, id string, input []byte) {
	keys := typing(input)
	if len(keys) == 0 && !leftButton.Match(input) {
		return
	}
	now := h.now().Truncate(time.Millisecond)
	h.viewMu.Lock()
	defer h.viewMu.Unlock()
	v := h.viewOf(id, now)
	if len(keys) == 0 {
		if !v.clicks(input) {
			return
		}
		v.clicked, v.clickDue, v.answer = now, true, true
		h.tellKey(acct, id, v)
		return
	}
	v.typed, v.keyDue = now, true
	v.enter = v.enter || bytes.IndexByte(keys, '\r') >= 0
	// What a dialog takes for an answer: Enter, Esc, an arrow. And a digit or a
	// letter, y as much as any, unless it goes on with a text.
	answer := bytes.ContainsFunc(keys, func(r rune) bool { return r < ' ' })
	if !answer {
		answer = len(keys) == 1 && time.Since(v.letter) >= keyPause
		v.letter = time.Now()
	}
	v.answer = v.answer || answer
	h.tellKey(acct, id, v)
}

// tellKey has tmux told of what is due, now or as soon as it may be. viewMu is
// held.
func (h *Handler) tellKey(acct Account, id string, v *view) {
	if v.later != nil {
		v.later.Stop()
	}
	wait := v.keyWaits()
	if wait <= 0 {
		h.writeView(acct, id, v)
		return
	}
	v.later = time.AfterFunc(wait, func() {
		h.viewMu.Lock()
		defer h.viewMu.Unlock()
		if v.keyDue || v.clickDue {
			h.tellKey(acct, id, v)
		}
	})
}

// keyWaits is how long it is until tmux may be asked about a key. viewMu is held.
func (v *view) keyWaits() time.Duration {
	if v.answer {
		return time.Until(v.asked.Add(keyPause))
	}
	wait := time.Until(v.asked.Add(textPause))
	if v.asks {
		wait = min(wait, time.Until(v.letter.Add(keyPause)))
	}
	return wait
}

// keepKey is called with the session each time it is read, as keepLook is, and
// has tmux told of an answer it does not have. A hook takes its time to write
// down that the tool asks, and whoever is at the page may answer sooner: tmux,
// asked about the key then, found nothing that it would have answered. The hooks
// after that go by what tmux has.
func (h *Handler) keepKey(acct Account, id string, w liveWindow, now time.Time) {
	word, at, ok := w.said(now)
	if !ok || !asks(word) || w.Typed.After(at) {
		return
	}
	h.viewMu.Lock()
	defer h.viewMu.Unlock()
	if v := h.views[id]; v != nil && v.typed.After(at) {
		v.keyDue, v.answer = true, true
		h.tellKey(acct, id, v)
	}
}

// typedAt is when somebody last typed into the session: the later of what this
// panel remembers and what tmux holds (mark). Zero is never.
func (h *Handler) typedAt(id string, mark, now time.Time) time.Time {
	mark = notAfter(mark, now)
	h.viewMu.Lock()
	defer h.viewMu.Unlock()
	if v := h.views[id]; v != nil {
		return latest(mark, v.typed)
	}
	return mark
}

// keyCommand has tmux write down a key where that says something new, and set
// nothing where it does not. The condition is tmux's to check: what the tool asks
// is written by its hooks, and the panel does not hear of it.
func keyCommand(id string, at time.Time, enter bool) []string {
	return []string{"if-shell", "-F", "-t", id, newKey(at, enter), "set-option -t " + id + " " + MarkKey + " " + Stamp(at)}
}

// clickCommand is the same for a click, which has to have reached the program: one
// that does not take the mouse leaves it to tmux, and it answers nothing.
func clickCommand(id string, at time.Time) []string {
	return []string{"if-shell", "-F", "-t", id, "#{&&:#{mouse_any_flag}," + newKey(at, false) + "}", "set-option -t " + id + " " + MarkKey + " " + Stamp(at)}
}

// newKey is a tmux condition: a key at that time says something new. That is the
// first one after the tool has asked for something, and on a pane whose tool says
// nothing the first one after a bell. There an Enter counts as well, once in
// enterEvery: it is when the work before the next bell began. A bell's time is in
// whole seconds, and so these two compare.
func newKey(at time.Time, enter bool) string {
	rang := "#{&&:#{e|>|:#{" + MarkBell + "},0},#{e|<=|:#{" + MarkKey + "},#{" + MarkBell + "}}}"
	if enter {
		rang = "#{||:" + rang + ",#{e|<=|:#{" + MarkKey + "}," + Stamp(at.Add(-enterEvery)) + "}}"
	}
	return "#{?#{" + MarkState + "}," + Unanswered + "," + rang + "}"
}

// standsCommand goes with either, and has tmux answer how things stand at the
// session: whether the program there takes the mouse, and what the tool has said.
func standsCommand(id string) []string {
	return []string{"display-message", "-p", "-t", id, "#{mouse_any_flag} " + tidy(MarkState)}
}

// heard takes in what tmux has printed: nothing, unless it was asked how things
// stand. clicked is the click it was asked about with that. viewMu is held.
func (v *view) heard(out string, clicked time.Time) {
	mouse, state, ok := strings.Cut(out, " ")
	if !ok {
		return
	}
	word, _, _ := strings.Cut(state, " ")
	v.asks = asks(word)
	if mouse == "1" {
		v.typed = latest(v.typed, clicked)
	}
}

// writeView has tmux told of the view by a goroutine, one to a session. It is
// called from the attach's read loop, which carries the operator's keys: a tmux
// that takes its time must neither hold those up nor gather a queue. viewMu is
// held.
func (h *Handler) writeView(acct Account, id string, v *view) {
	if v.writing {
		return
	}
	v.writing = true
	safe.Go("ai-view", func() {
		for {
			h.viewMu.Lock()
			argv, clicked := v.untold(id), v.clicked
			v.writing = argv != nil
			h.viewMu.Unlock()
			if argv == nil {
				return
			}
			out, err := h.tmux(acct, argv...)
			if err != nil {
				slog.Debug("tmux note who is at the session", "component", "ai", "session", id, "err", err)
				continue
			}
			h.viewMu.Lock()
			if v.heard(out, clicked); v.keyDue || v.clickDue {
				h.tellKey(acct, id, v) // a key that has come since need not wait as long, by what was heard
			}
			h.viewMu.Unlock()
		}
	})
}

// untold is what tmux has not been told yet and may be told now, as one command
// line; nil for nothing. viewMu is held.
func (v *view) untold(id string) []string {
	var cmds [][]string
	if !v.next.IsZero() {
		cmds = append(cmds, []string{"set-option", "-t", id, MarkSeen, Stamp(v.next)})
		v.next = time.Time{}
	}
	if (v.keyDue || v.clickDue) && v.keyWaits() <= 0 {
		if v.keyDue {
			cmds = append(cmds, keyCommand(id, v.typed, v.enter))
		}
		if v.clickDue {
			cmds = append(cmds, clickCommand(id, v.clicked))
		}
		cmds = append(cmds, standsCommand(id))
		v.keyDue, v.clickDue, v.enter, v.answer, v.asked = false, false, false, false, time.Now()
	}
	return chain(cmds...)
}

// chain is several tmux commands as one command line, nil for none.
func chain(cmds ...[]string) (argv []string) {
	for i, cmd := range cmds {
		if i > 0 {
			argv = append(argv, ";")
		}
		argv = append(argv, cmd...)
	}
	return argv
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
		if r, ok, err := getSessionRow(h.DB, id); ok && err == nil {
			noteDir(h.DB, r.CWD)
		}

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
			h.typedInto(acct, id, msg)
			if _, err := ptmx.Write(msg); err != nil {
				return nil
			}
		}
	}
}
