package ai

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	osExec "os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/creack/pty"
)

// attachClient attaches a tmux client the way the panel does, on a PTY of its
// own, for as long as the test runs.
func attachClient(t *testing.T, h *Handler, id string) {
	t.Helper()
	name, argv := h.attachArgv(h.panel, id)
	c := osExec.Command(name, argv...)
	c.Env = append(os.Environ(), "TERM=xterm-256color")
	ptmx, err := pty.StartWithSize(c, &pty.Winsize{Cols: 80, Rows: 24})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ptmx.Close(); _ = c.Process.Kill(); _ = c.Wait() })
	go func() { _, _ = io.Copy(io.Discard, ptmx) }()
}

// ago is a moment before testNow, in tmux's whole seconds.
func ago(d time.Duration) time.Time { return testNow.Add(-d) }

// The order the rules are read in is the table: what the shell says, what the
// tool wrote, the bell, and only then the guess.
func TestDeriveState(t *testing.T) {
	const s, m = time.Second, time.Minute
	mark := func(word string, at time.Duration) string { return word + " " + strconv.FormatInt(ago(at).Unix(), 10) }
	for _, tc := range []struct {
		name   string
		w      liveWindow
		state  string
		reason string
		since  time.Duration // before now; -1 is none
		worked time.Duration
	}{
		// 1. The tool is gone, whatever it left behind.
		{"a shell wins over a finished turn", liveWindow{Command: "bash", Mark: mark("done", m), Activity: ago(m)}, StateShell, "", -1, 0},
		{"a shell wins over a question", liveWindow{Command: "zsh", Mark: mark("question", m), Activity: ago(0)}, StateShell, "", -1, 0},
		{"a shell is never waiting, even with a bell", liveWindow{Command: "bash", Activity: ago(time.Hour), BellAt: ago(m), Bell: true}, StateShell, "", -1, 0},

		// 2. What the tool wrote.
		{"at work", liveWindow{Command: "claude", Mark: mark("working", 3*m), Turn: ago(3 * m), Activity: ago(s)}, StateWorking, "", 3 * m, 0},
		{"at work and quiet for 29 s", liveWindow{Command: "claude", Mark: mark("working", 3*m), Activity: ago(29 * s)}, StateWorking, "", 3 * m, 0},
		{"working silent for 31 s is a word that was never taken back", liveWindow{Command: "claude", Mark: mark("working", 3*m), Activity: ago(31 * s)}, StateWaiting, ReasonQuiet, 31 * s, 0},
		{"a turn that began before anything was drawn", liveWindow{Command: "claude", Mark: mark("working", 2*s), Activity: ago(10 * m)}, StateWorking, "", 2 * s, 0},
		{"just started, nothing asked yet", liveWindow{Command: "claude", Mark: mark("ready", m), Activity: ago(0)}, StateWaiting, ReasonQuiet, m, 0},
		{"a finished turn, and how long it worked", liveWindow{Command: "claude", Mark: mark("done", m), Turn: ago(10 * m), Activity: ago(m)}, StateWaiting, ReasonDone, m, 9 * m},
		{"finished, while the next prompt is typed", liveWindow{Command: "claude", Mark: mark("done", m), Turn: ago(3 * m), Touched: ago(0), Activity: ago(0)}, StateWaiting, ReasonDone, m, 2 * m},
		{"stopped by an error", liveWindow{Command: "claude", Mark: mark("error", m), Turn: ago(2 * m), Activity: ago(m)}, StateWaiting, ReasonError, m, m},
		{"a turn whose start nobody wrote down", liveWindow{Command: "claude", Mark: mark("done", m), Activity: ago(m)}, StateWaiting, ReasonDone, m, 0},
		{"a turn that starts after it ended is no length", liveWindow{Command: "claude", Mark: mark("done", m), Turn: ago(s), Activity: ago(m)}, StateWaiting, ReasonDone, m, 0},

		// A pane has one clock for all it draws: a subagent's approval is asked
		// while other work goes on drawing. Only a key can have answered it.
		{"an approval, drawn over and never touched", liveWindow{Command: "claude", Mark: mark("permission", m), Touched: ago(2 * m), Activity: ago(0)}, StateWaiting, ReasonPermission, m, 0},
		{"an approval given: a key since, and output now", liveWindow{Command: "claude", Mark: mark("permission", m), Touched: ago(30 * s), Activity: ago(s)}, StateWorking, "", 30 * s, 0},
		{"a key since, and nothing came of it", liveWindow{Command: "claude", Mark: mark("permission", m), Touched: ago(30 * s), Activity: ago(6 * s)}, StateWaiting, ReasonPermission, m, 0},
		{"the key that sent the prompt is not the answer", liveWindow{Command: "claude", Mark: mark("permission", m), Touched: ago(m), Activity: ago(0)}, StateWaiting, ReasonPermission, m, 0},
		{"a question answered", liveWindow{Command: "claude", Mark: mark("question", m), Touched: ago(5 * s), Activity: ago(0)}, StateWorking, "", 5 * s, 0},
		{"a question asked, and how long it had worked", liveWindow{Command: "claude", Mark: mark("question", m), Turn: ago(4 * m), Activity: ago(m)}, StateWaiting, ReasonQuestion, m, 3 * m},

		{"work in the background for 29 minutes", liveWindow{Command: "claude", Mark: mark("background", 29*m), Turn: ago(39 * m), Activity: ago(29 * m)}, StateWorking, ReasonBackground, 29 * m, 10 * m},
		{"and for 31: it stalled at thirty", liveWindow{Command: "claude", Mark: mark("background", 31*m), Turn: ago(41 * m), Activity: ago(31 * m)}, StateWaiting, ReasonStalled, m, 10 * m},

		// 3. The bell, where the tool writes nothing (Codex).
		{"a bell nobody answered, though the screen is redrawn", liveWindow{Command: "codex", BellAt: ago(m), Touched: ago(4 * m), Activity: ago(0)}, StateWaiting, ReasonAttention, m, 3 * m},
		{"a bell and a key since: at work again", liveWindow{Command: "codex", BellAt: ago(m), Touched: ago(30 * s), Activity: ago(0)}, StateWorking, "", -1, 0},
		{"a bell and a key since, then silence", liveWindow{Command: "codex", BellAt: ago(m), Touched: ago(30 * s), Activity: ago(20 * s)}, StateWaiting, ReasonQuiet, 20 * s, 0},
		{"Claude rings its own bell: what it wrote counts", liveWindow{Command: "claude", Mark: mark("working", m), BellAt: ago(s), Bell: true, Activity: ago(0)}, StateWorking, "", m, 0},
		{"and it does not turn an approval into something vaguer", liveWindow{Command: "claude", Mark: mark("permission", m), BellAt: ago(s), Activity: ago(s)}, StateWaiting, ReasonPermission, m, 0},
		// A server from before the hook has only tmux's flag for it, raised when
		// nobody was attached and lowered by the next attach.
		{"a bell on a server that writes none down", liveWindow{Command: "codex", Bell: true, Activity: ago(20 * s), Touched: ago(5 * m)}, StateWaiting, ReasonAttention, 20 * s, 5*m - 20*s},

		{"the flag of the run before, on a pane that has been started again", liveWindow{Command: "node", Bell: true, BellKept: true, Activity: ago(s), Touched: ago(5 * m)}, StateWorking, "", -1, 0},

		// 4. The guess.
		{"output 4 s ago", liveWindow{Command: "claude", Activity: ago(4 * s)}, StateWorking, "", -1, 0},
		{"silent for 6 s", liveWindow{Command: "claude", Activity: ago(6 * s)}, StateWaiting, ReasonQuiet, 6 * s, 0},
		{"an npm wrapper counts as a tool", liveWindow{Command: "node", Activity: ago(0)}, StateWorking, "", -1, 0},

		// The account owns the tmux server, and with it every word read here.
		{"a word nobody writes is no state", liveWindow{Command: "claude", Mark: mark("celebrating", m), Activity: ago(6 * s)}, StateWaiting, ReasonQuiet, 6 * s, 0},
		{"a word without a time is no state", liveWindow{Command: "claude", Mark: "done", Activity: ago(0)}, StateWorking, "", -1, 0},
		{"a time that is no number is no state", liveWindow{Command: "claude", Mark: "done soon", Activity: ago(0)}, StateWorking, "", -1, 0},
		{"a state with something after it is no state", liveWindow{Command: "claude", Mark: mark("done", m) + " x", Activity: ago(0)}, StateWorking, "", -1, 0},
		{"a time before the epoch is no state", liveWindow{Command: "claude", Mark: "done -5", Activity: ago(0)}, StateWorking, "", -1, 0},
		{"a time to come is now", liveWindow{Command: "claude", Mark: mark("done", -time.Hour), Turn: ago(2 * m), Activity: ago(m)}, StateWaiting, ReasonDone, 0, 2 * m},
		{"a bell to come is now", liveWindow{Command: "codex", BellAt: ago(-time.Hour), Activity: ago(0)}, StateWaiting, ReasonAttention, 0, 0},
		{"output to come is now", liveWindow{Command: "claude", Activity: ago(-time.Hour)}, StateWorking, "", -1, 0},
	} {
		got := deriveState(tc.w, testNow)
		if got.State != tc.state || got.Reason != tc.reason {
			t.Errorf("%s: %s/%q, want %s/%q", tc.name, got.State, got.Reason, tc.state, tc.reason)
			continue
		}
		if tc.since < 0 != got.Since.IsZero() || tc.since >= 0 && !got.Since.Equal(ago(tc.since)) {
			t.Errorf("%s: since %v, want %v before %v", tc.name, got.Since, tc.since, testNow)
		}
		if got.Worked != tc.worked {
			t.Errorf("%s: worked %v, want %v", tc.name, got.Worked, tc.worked)
		}
	}
}

// Everything after session_activity is an option, and options are the
// account's to write: whatever one holds, it moves no other session's fields
// and no field tmux itself fills in. An older fixture has none of them.
func TestParseListWindows_ReadsTheMarks(t *testing.T) {
	line := strings.Join([]string{"aaaaaaaaaaaa", "1", "codex", "1", "1789348400", "1", "1789348300", "1", "1789348390", "1789348000", "1789348350", "done 1789348380"}, "\t")
	w := parseListWindows(line)["aaaaaaaaaaaa"]
	if w.Command != "codex" || !w.Attached || !w.Bell || w.Activity.Unix() != 1789348400 || w.Touched.Unix() != 1789348300 || !w.Rings ||
		w.Seen.Unix() != 1789348390 || w.Turn.Unix() != 1789348000 || w.BellAt.Unix() != 1789348350 || !w.BellKept || w.Mark != "done 1789348380" {
		t.Errorf("window = %+v", w)
	}

	w = parseListWindows("aaaaaaaaaaaa\t1\tclaude\t0\t1789348400\t0")["aaaaaaaaaaaa"]
	if w.Command != "claude" || !w.Touched.IsZero() || !w.Seen.IsZero() || !w.Turn.IsZero() || !w.BellAt.IsZero() || w.BellKept || w.Rings || w.Mark != "" {
		t.Errorf("a line with tmux's own six fields = %+v, want no marks", w)
	}

	// A tab in the state, the last field, goes nowhere; one in an earlier mark
	// spoils the marks after it and nothing before.
	for _, marks := range []string{"\t\t\tdone 5\tbbbb\t1\t2\t3", "x\ty\tz\t\tw\tdone 5"} {
		w = parseListWindows("aaaaaaaaaaaa\t1\tclaude\t0\t1789348400\t0\t1789348300\t0\t" + marks)["aaaaaaaaaaaa"]
		if w.Command != "claude" || w.Activity.Unix() != 1789348400 || w.Touched.Unix() != 1789348300 {
			t.Errorf("%q moved tmux's own fields: %+v", marks, w)
		}
		if st := deriveState(w, time.Unix(1789348401, 0)); st.State != StateWorking || st.Reason != "" {
			t.Errorf("%q was read as %+v, want the guess", marks, st)
		}
	}
	// "0" is a bell field that is kept and has nothing in it yet (rerun).
	w = parseListWindows("aaaaaaaaaaaa\t1\tcodex\t0\t1789348400\t0\t1789348300\t0\t\t\t0\t")["aaaaaaaaaaaa"]
	if !w.BellKept || !w.BellAt.IsZero() {
		t.Errorf("a bell field of 0 = %+v, want kept and no bell", w)
	}
}

func listSessions(t *testing.T, h *Handler) map[string]Session {
	t.Helper()
	rec := call(t, h.ListSessions, http.MethodGet, "", "", "")
	var env struct {
		Data []Session `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("%v: %s", err, rec.Body.String())
	}
	got := map[string]Session{}
	for _, s := range env.Data {
		got[s.ID] = s
	}
	return got
}

// markedLine is a list-windows line for a pane carrying marks; testNow's clock.
func markedLine(id, command string, activity, touched time.Duration, rings, seen, turn, bell, state string) string {
	at := func(d time.Duration) string { return strconv.FormatInt(ago(d).Unix(), 10) }
	return strings.Join([]string{id, "1", command, "0", at(activity), "0", at(touched), rings, seen, turn, bell, state}, "\t")
}

func epochAgo(d time.Duration) string { return strconv.FormatInt(ago(d).Unix(), 10) }

// GET /ai/sessions: the four states stay what they were, so an older page
// works; what is new sits beside them. A plain "working", a shell and an ended
// session have no reason, and a guessed silence says it is one.
func TestListSessions_SaysWhyAndSinceWhen(t *testing.T) {
	h := newTestHandler(t, nil)
	h.DB = openTestDB(t)
	rows := []sessionRow{
		{ID: "a00000000000", Tool: ToolClaude}, {ID: "b00000000000", Tool: ToolClaude}, {ID: "c00000000000", Tool: ToolCodex}, {ID: "d00000000000", Tool: ToolGemini},
		{ID: "e00000000000", Tool: ToolClaude}, {ID: "f00000000000", Tool: ToolCodex}, {ID: "a10000000000", Tool: ToolCodex},
	}
	for _, r := range rows {
		r.Title, r.RunAs, r.CWD = r.ID, "root", "/"
		if err := insertSession(h.DB, r); err != nil {
			t.Fatal(err)
		}
	}
	const m = time.Minute
	h.Cmd = tmuxMock(strings.Join([]string{
		markedLine("a00000000000", "claude", m, 2*m, "0", epochAgo(2*m), epochAgo(9*m), "", "permission "+epochAgo(m)),
		markedLine("b00000000000", "claude", m, 2*m, "0", epochAgo(30*time.Second), epochAgo(9*m), "", "done "+epochAgo(m)),
		markedLine("c00000000000", "codex", 0, 2*m, "1", "", "", "", ""),
		markedLine("d00000000000", "node", m, 2*m, "0", "", "", "", ""),
		markedLine("e00000000000", "bash", m, 2*m, "0", "", "", "", ""),
		markedLine("a10000000000", "codex", 0, 2*m, "0", "", "", "0", ""), // run again by 다시 실행
	}, "\n"))
	got := listSessions(t, h)
	for id, want := range map[string]struct {
		state, reason string
		since         time.Duration
		seen, reports bool
	}{
		"a00000000000": {StateWaiting, ReasonPermission, m, false, true},
		"b00000000000": {StateWaiting, ReasonDone, m, true, true},
		"c00000000000": {StateWorking, "", -1, false, true},
		"d00000000000": {StateWaiting, ReasonQuiet, m, false, false},
		"e00000000000": {StateShell, "", -1, false, false},
		"f00000000000": {StateEnded, "", -1, false, false},
		"a10000000000": {StateWorking, "", -1, false, true},
	} {
		s := got[id]
		since := ""
		if want.since >= 0 {
			since = ago(want.since).UTC().Format(time.RFC3339)
		}
		if s.State != want.state || s.Reason != want.reason || s.Since != since || s.Seen != want.seen || s.Reports != want.reports {
			t.Errorf("%s = %+v, want %+v", id, s, want)
		}
	}

	// On the wire: no reason is no key, and the two flags are always there — a
	// page tells "not seen" from "a server that does not say" by them.
	rec := call(t, h.ListSessions, http.MethodGet, "", "", "")
	var env struct {
		Data []map[string]any `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatal(err)
	}
	for _, s := range env.Data {
		_, hasReason := s["reason"]
		_, hasSeen := s["seen"]
		_, hasReports := s["reports"]
		if hasReason != (s["state"] == StateWaiting) || !hasSeen || !hasReports {
			t.Errorf("wire = %v", s)
		}
	}
}
