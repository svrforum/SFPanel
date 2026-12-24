package ai

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	osExec "os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/creack/pty"

	"github.com/svrforum/SFPanel/internal/common/exec"
	"github.com/svrforum/SFPanel/internal/notify"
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
		reason string        // and " trailing"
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
		{"finished, while the next prompt is typed", liveWindow{Command: "claude", Mark: mark("done", m), Turn: ago(3 * m), Typed: ago(0), Activity: ago(0)}, StateWaiting, ReasonDone, m, 2 * m},
		{"stopped by an error", liveWindow{Command: "claude", Mark: mark("error", m), Turn: ago(2 * m), Activity: ago(m)}, StateWaiting, ReasonError, m, m},
		{"a turn whose start nobody wrote down", liveWindow{Command: "claude", Mark: mark("done", m), Activity: ago(m)}, StateWaiting, ReasonDone, m, 0},
		{"a turn that starts after it ended is no length", liveWindow{Command: "claude", Mark: mark("done", m), Turn: ago(s), Activity: ago(m)}, StateWaiting, ReasonDone, m, 0},

		// The word of another tool, under one that was started by hand and says
		// nothing.
		{"a question of one that was killed", liveWindow{Command: "claude", Mark: mark("question", m), Turn: ago(4 * m), Writer: writerGone, Activity: ago(6 * s)}, StateWaiting, ReasonQuiet, 6 * s, 0},
		{"a finished turn of one that was killed", liveWindow{Command: "claude", Mark: mark("done", m), Turn: ago(4 * m), Writer: writerGone, Activity: ago(s)}, StateWorking, "", -1, 0},
		{"a question of one that is suspended", liveWindow{Command: "claude", Mark: mark("question", m), Writer: writerAside, Activity: ago(6 * s)}, StateWaiting, ReasonQuiet, 6 * s, 0},

		// A tool that ends takes its marks away, so what is left at a shell is of
		// one that was killed at what it did: since the shell has said so.
		{"a shell where the tool was killed at work", liveWindow{Command: "bash", Mark: mark("working", 5*m), Turn: ago(6 * m), Writer: writerGone, Activity: ago(m)}, StateWaiting, ReasonError, m, 5 * m},
		{"with work in the background", liveWindow{Command: "bash", Mark: mark("background", 5*m), Turn: ago(6 * m), Writer: writerGone, Activity: ago(m)}, StateWaiting, ReasonError, m, 5 * m},
		{"with a shell behind it", liveWindow{Command: "zsh", Mark: mark("shells", 50*m), Turn: ago(60 * m), Writer: writerGone, Activity: ago(m)}, StateWaiting, ReasonError, m, 59 * m},
		{"waiting for an approval", liveWindow{Command: "bash", Mark: mark("permission", 5*m), Writer: writerGone, Activity: ago(m)}, StateWaiting, ReasonError, m, 0},
		{"waiting for an answer", liveWindow{Command: "bash", Mark: mark("question", 5*m), Writer: writerGone, Activity: ago(m)}, StateWaiting, ReasonError, m, 0},
		{"and since then, once that is written down", liveWindow{Command: "bash", Mark: mark("error", 5*m), Turn: ago(6 * m), Writer: writerGone, Activity: ago(s)}, StateWaiting, ReasonError, 5 * m, m},
		{"killed when its turn was over", liveWindow{Command: "bash", Mark: mark("done", 5*m), Writer: writerGone, Activity: ago(m)}, StateShell, "", -1, 0},
		{"killed before it was asked anything", liveWindow{Command: "bash", Mark: mark("ready", 5*m), Writer: writerGone, Activity: ago(m)}, StateShell, "", -1, 0},
		{"the shell in front of one that is suspended", liveWindow{Command: "bash", Mark: mark("working", m), Writer: writerAside, Activity: ago(m)}, StateShell, "", -1, 0},
		{"a shell in front of a word that is nobody's", liveWindow{Command: "bash", Mark: mark("working", m), Activity: ago(m)}, StateShell, "", -1, 0},

		// A pane has one clock for all it draws: a subagent's approval is asked
		// while other work goes on drawing. Only a key can have answered it.
		{"an approval, drawn over and never touched", liveWindow{Command: "claude", Mark: mark("permission", m), Typed: ago(2 * m), Activity: ago(0)}, StateWaiting, ReasonPermission, m, 0},
		{"an approval given: a key since, and output now", liveWindow{Command: "claude", Mark: mark("permission", m), Typed: ago(30 * s), Activity: ago(s)}, StateWorking, "", 30 * s, 0},
		// An arrow key in the dialog redraws the pane once, and answers nothing.
		{"an arrow key in the dialog", liveWindow{Command: "claude", Mark: mark("question", m), Typed: ago(s), Activity: ago(s)}, StateWaiting, ReasonQuestion, m, 0},
		{"a key since, and nothing came of it", liveWindow{Command: "claude", Mark: mark("permission", m), Typed: ago(30 * s), Activity: ago(6 * s)}, StateWaiting, ReasonPermission, m, 0},
		{"the key that sent the prompt is not the answer", liveWindow{Command: "claude", Mark: mark("permission", m), Typed: ago(m), Activity: ago(0)}, StateWaiting, ReasonPermission, m, 0},
		{"a question answered", liveWindow{Command: "claude", Mark: mark("question", m), Typed: ago(5 * s), Activity: ago(0)}, StateWorking, "", 5 * s, 0},
		{"a question asked, and how long it had worked", liveWindow{Command: "claude", Mark: mark("question", m), Turn: ago(4 * m), Activity: ago(m)}, StateWaiting, ReasonQuestion, m, 3 * m},

		{"work in the background for 29 minutes", liveWindow{Command: "claude", Mark: mark("background", 29*m), Turn: ago(39 * m), Activity: ago(29 * m)}, StateWorking, ReasonBackground, 29 * m, 10 * m},
		// Nobody can tell a workflow that hangs from one that takes the night: it
		// is at work until it says otherwise.
		{"and for a night", liveWindow{Command: "claude", Mark: mark("background", 9*time.Hour), Turn: ago(10 * time.Hour), Activity: ago(9 * time.Hour)}, StateWorking, ReasonBackground, 9 * time.Hour, time.Hour},
		// A shell left behind may be a build, or the dev server of a whole day.
		{"a shell behind it for 29 minutes", liveWindow{Command: "claude", Mark: mark("shells", 29*m), Turn: ago(39 * m), Activity: ago(29 * m)}, StateWorking, ReasonBackground, 29 * m, 10 * m},
		{"and for thirty: the turn has ended when it ended, with a shell behind it", liveWindow{Command: "claude", Mark: mark("shells", 30*m), Turn: ago(40 * m), Activity: ago(s)}, StateWaiting, "done trailing", 30 * m, 10 * m},

		// 3. The bell, where the tool writes nothing (Codex).
		{"a bell nobody answered, though the screen is redrawn", liveWindow{Command: "codex", BellAt: ago(m), Typed: ago(4 * m), Activity: ago(0)}, StateWaiting, ReasonAttention, m, 3 * m},
		{"a bell and a key since: at work again", liveWindow{Command: "codex", BellAt: ago(m), Typed: ago(30 * s), Activity: ago(0)}, StateWorking, "", -1, 0},
		{"a bell and a key since, then silence", liveWindow{Command: "codex", BellAt: ago(m), Typed: ago(30 * s), Activity: ago(20 * s)}, StateWaiting, ReasonQuiet, 20 * s, 0},
		{"Claude rings its own bell: what it wrote counts", liveWindow{Command: "claude", Mark: mark("working", m), BellAt: ago(s), Bell: true, Activity: ago(0)}, StateWorking, "", m, 0},
		{"and it does not turn an approval into something vaguer", liveWindow{Command: "claude", Mark: mark("permission", m), BellAt: ago(s), Activity: ago(s)}, StateWaiting, ReasonPermission, m, 0},
		// A server from before the hook has only tmux's flag for it, raised when
		// nobody was attached and lowered by the next attach.
		{"a bell on a server that writes none down", liveWindow{Command: "codex", Bell: true, Activity: ago(20 * s), Typed: ago(5 * m)}, StateWaiting, ReasonAttention, 20 * s, 5*m - 20*s},

		{"the flag of the run before, on a pane that has been started again", liveWindow{Command: "node", Bell: true, BellKept: true, Activity: ago(s), Typed: ago(5 * m)}, StateWorking, "", -1, 0},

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
		// Past the last year a time has no form an answer can carry.
		{"the last second an integer holds is now", liveWindow{Command: "claude", Mark: "done 9223372036854775807", Turn: ago(2 * m), Activity: ago(m)}, StateWaiting, ReasonDone, 0, 2 * m},
		{"a time to come is now", liveWindow{Command: "claude", Mark: mark("done", -time.Hour), Turn: ago(2 * m), Activity: ago(m)}, StateWaiting, ReasonDone, 0, 2 * m},
		{"a bell to come is now", liveWindow{Command: "codex", BellAt: ago(-time.Hour), Activity: ago(0)}, StateWaiting, ReasonAttention, 0, 0},
		{"output to come is now", liveWindow{Command: "claude", Activity: ago(-time.Hour)}, StateWorking, "", -1, 0},
	} {
		got := deriveState(tc.w, testNow)
		reason := got.Reason
		if got.Trailing {
			reason += " trailing"
		}
		if got.State != tc.state || reason != tc.reason {
			t.Errorf("%s: %s/%q, want %s/%q", tc.name, got.State, reason, tc.state, tc.reason)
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

// tmux's own fields come first and the marks last, and marks are options, the
// account's to write: whatever one holds, it moves no other session's fields
// and no field tmux itself fills in. An older fixture has none of them.
func TestParseListWindows_ReadsTheMarks(t *testing.T) {
	line := strings.Join([]string{"aaaaaaaaaaaa", "1", "codex", "1", "1789348400", "1", "1", "0", "", "1789348390", "1789348300", "1789348000", "1789348350", aProcess(t), "done 1789348380"}, "\t")
	w := parseListWindows(line)["aaaaaaaaaaaa"]
	if w.Command != "codex" || !w.Attached || !w.Bell || w.Activity.Unix() != 1789348400 || !w.Rings || w.Hooked ||
		w.Seen.Unix() != 1789348390 || w.Typed.Unix() != 1789348300 || w.Turn.Unix() != 1789348000 || w.BellAt.Unix() != 1789348350 || !w.BellKept || w.Writer != writerThere || w.Mark != "done 1789348380" {
		t.Errorf("window = %+v", w)
	}

	w = parseListWindows("aaaaaaaaaaaa\t1\tclaude\t0\t1789348400\t0")["aaaaaaaaaaaa"]
	if w.Command != "claude" || !w.Typed.IsZero() || !w.Seen.IsZero() || !w.Turn.IsZero() || !w.BellAt.IsZero() || w.BellKept || w.Rings || w.Hooked || w.Writer != writerThere || w.Mark != "" {
		t.Errorf("a line with tmux's own six fields = %+v, want no marks", w)
	}

	// A tab in the state, the last field, goes nowhere; one in an earlier mark
	// spoils the marks after it and nothing before.
	for _, marks := range []string{"\t\t\t\t\tdone 5\tbbbb\t1\t2\t3", "x\ty\tz\t\t\tw\tdone 5"} {
		w = parseListWindows("aaaaaaaaaaaa\t1\tclaude\t0\t1789348400\t0\t0\t1\t\t" + marks)["aaaaaaaaaaaa"]
		if w.Command != "claude" || w.Activity.Unix() != 1789348400 || w.Rings || !w.Hooked {
			t.Errorf("%q moved tmux's own fields: %+v", marks, w)
		}
		if st := deriveState(w, time.Unix(1789348401, 0)); st.State != StateWorking || st.Reason != "" {
			t.Errorf("%q was read as %+v, want the guess", marks, st)
		}
	}
	// "0" is a bell field that is kept and has nothing in it yet (rerun).
	w = parseListWindows("aaaaaaaaaaaa\t1\tcodex\t0\t1789348400\t0\t0\t0\t\t\t\t\t0\t\t")["aaaaaaaaaaaa"]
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
func markedLine(id, command string, activity, typed time.Duration, rings, seen, turn, bell, state string) string {
	return strings.Join([]string{id, "1", command, "0", epochAgo(activity), "0", rings, "0", "", seen, epochAgo(typed), turn, bell, "", state}, "\t")
}

// saidBy is the line with whose word the state is (MarkPID).
func saidBy(line, pid string) string {
	i := strings.LastIndex(line, "\t")
	return line[:i] + pid + line[i:]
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
		{ID: "a20000000000", Tool: ToolClaude}, {ID: "a30000000000", Tool: ToolClaude},
		{ID: "a40000000000", Tool: ToolClaude}, {ID: "a50000000000", Tool: ToolCodex},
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
		saidBy(markedLine("a20000000000", "claude", m, 2*m, "0", "", "", "", "question "+epochAgo(5*m)), aProcess(t)),
		saidBy(markedLine("a30000000000", "claude", m, 2*m, "0", "", "", "", "question "+epochAgo(5*m)), anotherProcess()),
		markedLine("a40000000000", "claude", m, 50*m, "0", "", "", "", "shells "+epochAgo(40*m)),
		markedLine("a50000000000", "codex", m, 2*m, "0", "", "", "", ""), // started by an older panel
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
		"a20000000000": {StateWaiting, ReasonQuestion, 5 * m, false, true},
		"a30000000000": {StateWaiting, ReasonQuiet, m, false, false}, // whoever asked was killed; this one was started by hand
		"a40000000000": {StateWaiting, ReasonDone, 40 * m, false, true},
		"a50000000000": {StateWaiting, ReasonQuiet, m, false, false},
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
	// page tells "not seen" from "a server that does not say" by them. The other
	// two are there only where they are true.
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
		trailing, hasTrailing := s["trailing"]
		would, hasWould := s["would_report"]
		if ends := s["id"] == "a40000000000"; hasTrailing != ends || ends && trailing != true {
			t.Errorf("wire = %v, want trailing on the one with a shell behind it", s)
		}
		if codex := s["tool"] == ToolCodex && s["state"] != StateEnded; hasWould != codex || codex && would != true {
			t.Errorf("wire = %v, want would_report on Codex, which needs nothing for it", s)
		}
	}
}

// attentionHost is a root panel whose accounts' servers answer with the given
// windows; an account without an entry has no server.
func attentionHost(t *testing.T, windows map[string]string) (*Handler, *argvCommander) {
	t.Helper()
	h := newTestHandler(t, nil)
	h.DB = openTestDB(t)
	sockets := map[string]string{}
	for name, out := range windows {
		acct, ok := h.resolveAccount(name)
		if !ok {
			t.Fatalf("no account %s in the fixture", name)
		}
		if err := h.ensureSocketDir(acct); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(h.socketPath(acct), nil, 0o600); err != nil {
			t.Fatal(err)
		}
		sockets[h.socketPath(acct)] = out
	}
	m := socketsCommander(sockets, "")
	h.Cmd = m
	return h, m
}

// What Home and the message ask of a server: the sessions that wait and nobody
// has looked at since, and how many are at work. An approval and a question
// stay until they are answered, however often they were looked at.
func TestAttentionSessions(t *testing.T) {
	const s, m = time.Second, time.Minute
	seen, unseen := epochAgo(10*s), epochAgo(2*m)
	id := func(n int) string { return "a0000000000" + strconv.Itoa(n) }
	h, _ := attentionHost(t, map[string]string{
		"root": strings.Join([]string{
			markedLine(id(0), "claude", m, 2*m, "0", unseen, epochAgo(10*m), "", "done "+epochAgo(m)),
			markedLine(id(1), "claude", m, 2*m, "0", seen, epochAgo(10*m), "", "done "+epochAgo(m)),
			markedLine(id(2), "claude", m, 2*m, "0", seen, epochAgo(3*m), "", "permission "+epochAgo(m)),
			markedLine(id(3), "claude", m, 2*m, "0", "", epochAgo(3*m), "", "question "+epochAgo(m)),
			markedLine(id(4), "claude", m, 2*m, "0", seen, "", "", "error "+epochAgo(m)),
			markedLine(id(5), "claude", 40*m, 45*m, "0", epochAgo(45*m), epochAgo(50*m), "", "shells "+epochAgo(40*m)),
			markedLine(id(6), "claude", m, 2*m, "0", "", "", "", "ready "+epochAgo(m)),
			markedLine(id(7), "bash", m, 2*m, "0", "", "", "", ""),
			markedLine(id(8), "claude", s, 2*m, "0", "", "", "", "working "+epochAgo(m)),
			markedLine(id(9), "claude", 5*m, 9*m, "0", "", "", "", "background "+epochAgo(5*m)),
		}, "\n"),
		"alice": strings.Join([]string{
			markedLine("b00000000000", "codex", 0, 4*m, "1", "", "", epochAgo(m), ""),
			markedLine("b00000000001", "codex", 0, 4*m, "1", seen, "", epochAgo(m), ""),
			markedLine("b00000000002", "codex", 0, s, "1", "", "", epochAgo(m), ""),
			markedLine("b00000000003", "top", 0, 4*m, "0", "", "", "", ""),
			markedLine("b00000000004", "node", 0, 4*m, "0", "", "", "", ""),
			markedLine("b00000000005", "claude", 0, 4*m, "0", "", "", "", "working "+epochAgo(m)),
			markedLine("b00000000006", "claude", m, 4*m, "0", "", "", "", "done "+epochAgo(m)),
			markedLine(id(3), "claude", m, 2*m, "0", "", "", "", "done "+epochAgo(m)), // root's session by its row: not alice's to answer for
			saidBy(markedLine("b00000000007", "claude", m, 4*m, "0", "", "", "", "permission "+epochAgo(m)), anotherProcess()),
			saidBy(markedLine("b00000000008", "claude", 0, 4*m, "0", "", "", "", "working "+epochAgo(m)), anotherProcess()), // and no row: draws like anything does
			// Looked at five minutes after its turn ended, while a shell still ran
			// behind it: that somebody has seen.
			markedLine("b00000000009", "claude", 40*m, 45*m, "0", epochAgo(35*m), epochAgo(50*m), "", "shells "+epochAgo(40*m)),
			strings.Replace(markedLine("c00000000000", "claude", m, 4*m, "0", "", "", "", "done "+epochAgo(m)), "c00000000000", "work", 1), // not the panel's session
		}, "\n"),
	})
	for i := 0; i < 10; i++ {
		if err := insertSession(h.DB, sessionRow{ID: id(i), Tool: ToolClaude, Title: "t" + strconv.Itoa(i), RunAs: "root", CWD: "/"}); err != nil {
			t.Fatal(err)
		}
	}
	for i, tool := range []string{ToolCodex, ToolCodex, ToolCodex, ToolShell, ToolGemini} { // 5 and 6 lost their rows
		if err := insertSession(h.DB, sessionRow{ID: "b0000000000" + strconv.Itoa(i), Tool: tool, Title: "c" + strconv.Itoa(i), RunAs: "alice", CWD: "/"}); err != nil {
			t.Fatal(err)
		}
	}

	saw, err := h.AttentionSessions(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	items := saw.Items
	at := func(d time.Duration) *time.Time { v := ago(d).UTC(); return &v }
	want := map[string]notify.SessionItem{
		id(0):          {Title: "t0", Tool: ToolClaude, Reason: ReasonDone, Since: ago(m), WorkedS: 540, ViewedAt: at(2 * m)},
		id(2):          {Title: "t2", Tool: ToolClaude, Reason: ReasonPermission, Since: ago(m), WorkedS: 120, ViewedAt: at(10 * s)},
		id(3):          {Title: "t3", Tool: ToolClaude, Reason: ReasonQuestion, Since: ago(m), WorkedS: 120},
		id(5):          {Title: "t5", Tool: ToolClaude, Reason: ReasonDone, Trailing: true, Since: ago(40 * m), WorkedS: 600, ViewedAt: at(45 * m)},
		"b00000000000": {Title: "c0", Tool: ToolCodex, Reason: ReasonAttention, Since: ago(m), WorkedS: 180},
		"b00000000006": {Title: "b00000000006", Tool: ToolShell, Reason: ReasonDone, Since: ago(m)},
	}
	got := map[string]notify.SessionItem{}
	for _, it := range items {
		got[it.ID] = it
	}
	if len(items) != len(want) {
		t.Errorf("%d sessions %+v, want %d", len(items), items, len(want))
	}
	for id, w := range want {
		g, ok := got[id]
		if !ok {
			t.Errorf("%s (%s) is missing", id, w.Reason)
			continue
		}
		if g.Title != w.Title || g.Tool != w.Tool || g.Reason != w.Reason || g.Trailing != w.Trailing || !g.Since.Equal(w.Since) || g.WorkedS != w.WorkedS ||
			(g.ViewedAt == nil) != (w.ViewedAt == nil) || g.ViewedAt != nil && !g.ViewedAt.Equal(*w.ViewedAt) {
			t.Errorf("%s = %+v, want %+v", id, g, w)
		}
	}
	// At work: 8 and 9 (in the background), Codex with its key since, Gemini by
	// its output, and the row-less Claude that says so. Not top, which draws
	// for ever.
	if saw.Working != 5 {
		t.Errorf("%d at work, want 5", saw.Working)
	}
	// Reading is all it does: a row whose session is gone is the list's to
	// stamp, and this answer may be a partial one.
	if err := insertSession(h.DB, sessionRow{ID: "c00000000000", Tool: ToolClaude, Title: "gone", RunAs: "root", CWD: "/"}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.AttentionSessions(context.Background()); err != nil {
		t.Fatal(err)
	}
	if r, _, _ := getSessionRow(h.DB, "c00000000000"); r.EndedAt.Valid {
		t.Error("a row was stamped as ended")
	}
}

// probing answers the login shells of attentionHost's accounts with the version
// of Claude Code each finds, and counts who was asked.
func probing(m *argvCommander, versions map[string]string) (asked func(account string) int) {
	var mu sync.Mutex
	times := map[string]int{}
	answer := m.answer
	m.answer = func(name string, args []string) *exec.MockResult {
		if !slices.Contains(args, probeScript) {
			return answer(name, args)
		}
		account := "root"
		if i := slices.Index(args, "-u"); i >= 0 {
			account = args[i+1]
		}
		mu.Lock()
		times[account]++
		mu.Unlock()
		if v, ok := versions[account]; ok {
			return &exec.MockResult{Output: "SFP\t/usr/bin/claude\t" + v + "\n"}
		}
		return &exec.MockResult{Err: errTest}
	}
	return func(account string) int { mu.Lock(); defer mu.Unlock(); return times[account] }
}

// How many sessions the panel only guesses at, and would not if their tool were
// started again: that is what the operator is told to do about it. One that it
// would not help is not counted, and neither is one that has no tool running.
func TestGuessing_CountsWhatStartingAgainWouldHelp(t *testing.T) {
	const m = time.Minute
	extra := func(words ...string) string {
		l, err := LaunchOptions{Extra: words}.Encode()
		if err != nil {
			t.Fatal(err)
		}
		return l
	}
	windows, rows := map[string]string{}, []sessionRow{}
	want := map[string]bool{}
	add := func(id, account, tool, launch, line string, counted bool) {
		windows[account] += line + "\n"
		rows = append(rows, sessionRow{ID: id, Tool: tool, Title: id, RunAs: account, CWD: "/", Launch: launch})
		want[id] = counted
	}
	add("a00000000000", "alice", ToolClaude, "", markedLine("a00000000000", "claude", m, m, "0", "", "", "", ""), true)
	add("a00000000001", "alice", ToolClaude, extra("--settings", "/etc/mine.json"), markedLine("a00000000001", "claude", m, m, "0", "", "", "", ""), false)
	add("a00000000002", "alice", ToolClaude, "", markedLine("a00000000002", "claude", m, m, "0", "", "", "", "done "+epochAgo(m)), false) // it says so itself
	add("a00000000003", "alice", ToolClaude, "", markedLine("a00000000003", "bash", m, m, "0", "", "", "", ""), false)                    // ended
	add("a00000000004", "alice", ToolClaude, "", saidBy(markedLine("a00000000004", "bash", m, m, "0", "", "", "", "working "+epochAgo(m)), anotherProcess()), false)
	add("a00000000005", "alice", ToolCodex, "", markedLine("a00000000005", "codex", m, m, "0", "", "", "", ""), true)
	add("a00000000006", "alice", ToolCodex, extra("-c", "tui.notifications=false"), markedLine("a00000000006", "codex", m, m, "1", "", "", "", ""), false)
	add("a00000000007", "alice", ToolCodex, "", markedLine("a00000000007", "codex", m, m, "1", "", "", "", ""), false) // rings
	add("a00000000008", "alice", ToolGemini, "", markedLine("a00000000008", "node", m, m, "0", "", "", "", ""), false)
	add("a00000000009", "alice", ToolShell, "", markedLine("a00000000009", "top", 0, m, "0", "", "", "", ""), false)
	add("b00000000000", "dave", ToolClaude, "", markedLine("b00000000000", "claude", m, m, "0", "", "", "", ""), false) // too old
	windows["alice"] += markedLine("c00000000000", "claude", m, m, "0", "", "", "", "")                                 // no row: nothing says what it is
	h, cmd := attentionHost(t, windows)
	h.exe = "/bin/sh"
	for _, r := range rows {
		if err := insertSession(h.DB, r); err != nil {
			t.Fatal(err)
		}
	}
	asked := probing(cmd, map[string]string{"alice": "2.1.335 (Claude Code)", "dave": "2.1.334 (Claude Code)"})
	guessing := func() int {
		t.Helper()
		saw, err := h.AttentionSessions(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		return saw.Guessing
	}
	// The version is not known yet, and nobody waits for a login shell to say it:
	// Codex needs none.
	if got := guessing(); got != 1 {
		t.Errorf("%d guessed at before any version is known, want the Codex alone", got)
	}
	waitFor(t, func() bool { return guessing() == 2 }, "the session was not counted once the version was known")

	for id, s := range listSessions(t, h) {
		if got := s.WouldReport && !s.Reports; got != want[id] {
			t.Errorf("%s = %+v: starting it again would help: %v, want %v", id, s, got, want[id])
		}
	}
	if got := guessing(); got != 2 {
		t.Errorf("%d guessed at, want 2: %v", got, want)
	}
	// A panel whose binary the account may not run has no hooks for it.
	h.exe = filepath.Join(t.TempDir(), "sfpanel")
	if err := os.WriteFile(h.exe, nil, 0o700); err != nil {
		t.Fatal(err)
	}
	if got := guessing(); got != 1 {
		t.Errorf("%d guessed at with a binary the account may not run, want the Codex alone", got)
	}
	h.exe = "/bin/sh"
	if a, d := asked("alice"), asked("dave"); a != 1 || d != 1 {
		t.Errorf("the login shells were asked %d and %d times, want once each", a, d)
	}

	// It is asked again after ten minutes, and counted by what was known until
	// the new answer is there.
	now := testNow.Add(toolTTL)
	h.now = func() time.Time { return now }
	if got := guessing(); got != 2 {
		t.Errorf("%d guessed at while the version is looked up again, want 2 all the same", got)
	}
	waitFor(t, func() bool { return asked("alice") == 2 }, "the version was never looked up again")
}

// A session that tells its state needs no version, and its account's login shell
// is not started every ten minutes for one.
func TestGuessing_LooksUpNothingForWhatReports(t *testing.T) {
	h, cmd := attentionHost(t, map[string]string{"alice": markedLine("a00000000000", "claude", time.Minute, time.Minute, "0", "", "", "", "done "+epochAgo(time.Minute))})
	h.exe = "/bin/sh"
	if err := insertSession(h.DB, sessionRow{ID: "a00000000000", Tool: ToolClaude, Title: "a", RunAs: "alice", CWD: "/"}); err != nil {
		t.Fatal(err)
	}
	asked := probing(cmd, map[string]string{"alice": "2.1.358 (Claude Code)"})
	if _, err := h.AttentionSessions(context.Background()); err != nil {
		t.Fatal(err)
	}
	if s := listSessions(t, h)["a00000000000"]; !s.Reports || s.WouldReport {
		t.Errorf("listed as %+v, want that it reports, and nothing about a version nobody looked up", s)
	}
	time.Sleep(200 * time.Millisecond) // it would be looked up in the background
	if n := asked("alice"); n != 0 {
		t.Errorf("the login shell was asked %d times", n)
	}
}

// A login shell that finds nothing, or hangs, is asked once in ten minutes and
// not by everybody who reads the sessions meanwhile, and none of those waits.
func TestGuessing_AsksForAVersionOnceInTenMinutes(t *testing.T) {
	h, cmd := attentionHost(t, map[string]string{"alice": markedLine("a00000000000", "claude", time.Minute, time.Minute, "0", "", "", "", "")})
	h.exe = "/bin/sh"
	if err := insertSession(h.DB, sessionRow{ID: "a00000000000", Tool: ToolClaude, Title: "a", RunAs: "alice", CWD: "/"}); err != nil {
		t.Fatal(err)
	}
	var now atomic.Int64
	now.Store(testNow.UnixNano())
	h.now = func() time.Time { return time.Unix(0, now.Load()).UTC() }
	asked := probing(cmd, nil)
	answer, hang := cmd.answer, make(chan struct{})
	cmd.answer = func(name string, args []string) *exec.MockResult {
		r := answer(name, args)
		if slices.Contains(args, probeScript) {
			<-hang
		}
		return r
	}
	read := func() {
		t.Helper()
		done := make(chan int, 1)
		go func() { saw, _ := h.AttentionSessions(context.Background()); listSessions(t, h); done <- saw.Guessing }()
		select {
		case n := <-done:
			if n != 0 {
				t.Errorf("%d guessed at, want none while the version is unknown", n)
			}
		case <-time.After(10 * time.Second):
			t.Fatal("the read waits for the login shell")
		}
	}
	for i := 0; i < 5; i++ {
		read()
	}
	waitFor(t, func() bool { return asked("alice") == 1 }, "the login shell was never asked")
	close(hang)
	waitFor(t, func() bool {
		h.memoMu.Lock()
		defer h.memoMu.Unlock()
		_, known := h.toolMemo["alice\x00"+ToolClaude]
		return known
	}, "the answer was not kept")
	now.Add(int64(toolTTL - time.Second))
	read()
	if n := asked("alice"); n != 1 {
		t.Errorf("asked %d times in ten minutes, want once", n)
	}
	now.Add(int64(2 * time.Second))
	read()
	waitFor(t, func() bool { return asked("alice") == 2 }, "not asked again after ten minutes")
}

// What was seen a moment ago stands only in the panel's memory until it is
// written: whoever asks in between is answered from there, and so for as long as
// the page is open.
func TestSeen_IsWhatThePanelRemembersToo(t *testing.T) {
	const id = "aaaaaaaaaaaa"
	h, _ := attentionHost(t, map[string]string{"root": markedLine(id, "claude", time.Minute, time.Hour, "0", "", "", "", "done "+epochAgo(time.Minute))})
	seen := func() (list, waits bool) {
		t.Helper()
		saw, err := h.AttentionSessions(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		return listSessions(t, h)[id].Seen, len(saw.Items) > 0
	}
	if list, waits := seen(); list || !waits {
		t.Fatalf("before anybody looked: seen %v, waits %v", list, waits)
	}
	page := new(int)
	h.look(h.panel, id, page, true)
	if list, waits := seen(); !list || waits {
		t.Errorf("while somebody looks: seen %v and waits %v, and tmux has not been told", list, waits)
	}
	h.look(h.panel, id, page, false)
	if list, waits := seen(); !list || waits {
		t.Errorf("after somebody looked: seen %v and waits %v, and tmux has not been told", list, waits)
	}
}

// The account can write any time into its own marks, and a clock that was wrong
// can: none leaves in an answer as a time to come, which would silence the
// session until then, and none makes the answer one that cannot be written.
func TestTimesOfTheMarks_AreNeverToCome(t *testing.T) {
	const past, max = "253402300799", "9223372036854775807" // the end of the year 9999, and of the integers
	const asks, ended = "aaaaaaaaaaaa", "bbbbbbbbbbbb"
	h, _ := attentionHost(t, map[string]string{"root": strings.Join([]string{
		markedLine(asks, "claude", time.Minute, time.Hour, "0", past, "", "", "permission "+epochAgo(time.Minute)),
		markedLine(ended, "claude", time.Minute, time.Hour, "0", "", max, "", "done "+max),
	}, "\n")})
	saw, err := h.AttentionSessions(context.Background())
	if err != nil || len(saw.Items) != 2 {
		t.Fatalf("%+v (%v), want both sessions", saw.Items, err)
	}
	for _, it := range saw.Items {
		if it.ID == asks && (it.ViewedAt == nil || !it.ViewedAt.Equal(testNow)) {
			t.Errorf("looked at in the year 9999 reads %v, want now", it.ViewedAt)
		}
		if it.ID == ended && !it.Since.Equal(testNow) {
			t.Errorf("a turn that ended after all time reads %v, want now", it.Since)
		}
	}
	if _, err := json.Marshal(saw.Items); err != nil {
		t.Errorf("the answer cannot be written: %v", err)
	}
	if s := listSessions(t, h)[ended]; s.Since != testNow.Format(time.RFC3339) {
		t.Errorf("listed as %+v, want since now", s)
	}
}

// ctxCommander is an argvCommander whose clients end when their context does.
type ctxCommander struct {
	*argvCommander
	run func(ctx context.Context, args []string) (string, error)
}

func (c *ctxCommander) RunCtx(ctx context.Context, _ string, args ...string) (string, error) {
	return c.run(ctx, args)
}

// Home and the leader's round ask for the same sessions and wait on one
// question. The one who asked first may leave — a browser that is closed — and
// the answer is still the other's.
func TestAttentionSessions_TheFirstToAskMayLeave(t *testing.T) {
	line := markedLine("aaaaaaaaaaaa", "claude", time.Minute, time.Minute, "0", "", "", "", "done "+epochAgo(time.Minute))
	h, m := attentionHost(t, map[string]string{"root": ""})
	asked, answer := make(chan struct{}, 4), make(chan struct{})
	h.Cmd = &ctxCommander{m, func(ctx context.Context, _ []string) (string, error) {
		asked <- struct{}{}
		select {
		case <-answer:
			return line, nil
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}}
	leaves, leave := context.WithCancel(context.Background())
	first, second := make(chan error, 1), make(chan error, 1)
	items := 0
	go func() { _, err := h.AttentionSessions(leaves); first <- err }()
	<-asked
	go func() {
		saw, err := h.AttentionSessions(context.Background())
		items = len(saw.Items)
		second <- err
	}()
	time.Sleep(100 * time.Millisecond) // for the second to join; if it comes later it asks for itself, and says nothing here
	leave()
	if err := <-first; err == nil {
		t.Error("the one that left was answered")
	}
	time.Sleep(100 * time.Millisecond)
	close(answer)
	if err := <-second; err != nil || items != 1 {
		t.Errorf("the one that stayed: %d sessions (%v), want the one there is", items, err)
	}
	if n := len(asked); n != 0 {
		t.Errorf("tmux was asked %d times more: this has not shown what becomes of a shared question", n)
	}
}

// Every account has a tmux server of its own, and one that does not answer takes
// its whole limit. The others are asked beside it, not after it.
func TestAttentionSessions_AMuteAccountTakesNobodysTime(t *testing.T) {
	windows := map[string]string{
		"root":  "",
		"alice": markedLine("aaaaaaaaaaaa", "claude", time.Minute, time.Minute, "0", "", "", "", "done "+epochAgo(time.Minute)),
		"dave":  markedLine("bbbbbbbbbbbb", "claude", time.Second, time.Minute, "0", "", "", "", "working "+epochAgo(time.Minute)),
	}
	h, m := attentionHost(t, windows)
	h.Cmd = &ctxCommander{m, func(ctx context.Context, args []string) (string, error) {
		if slices.Contains(args, h.socketPath(h.panel)) {
			<-ctx.Done()
			return "", ctx.Err()
		}
		return m.RunCtx(ctx, "env", args...)
	}}
	start := time.Now()
	saw, err := h.AttentionSessions(context.Background())
	if took := time.Since(start); took > 2*attentionLimit {
		t.Errorf("took %v, want one account's limit of %v", took, attentionLimit)
	}
	if err == nil || !strings.Contains(err.Error(), "root") || strings.Contains(err.Error(), "alice") || strings.Contains(err.Error(), "dave") {
		t.Errorf("err = %v, want it to name root alone", err)
	}
	if len(saw.Items) != 1 || saw.Items[0].ID != "aaaaaaaaaaaa" || saw.Working != 1 {
		t.Errorf("%+v, want what alice's and dave's servers said", saw)
	}
}

// The order is the same on every read, whatever order the servers answer in.
func TestAttentionSessions_OrderIsTotal(t *testing.T) {
	line := func(id string, d time.Duration) string {
		return markedLine(id, "claude", d, d, "0", "", "", "", "done "+epochAgo(d))
	}
	h, _ := attentionHost(t, map[string]string{
		"root":  line("bbbbbbbbbbbb", time.Minute) + "\n" + line("aaaaaaaaaaaa", time.Minute) + "\n" + line("cccccccccccc", time.Hour),
		"alice": line("dddddddddddd", time.Minute),
		"dave":  line("eeeeeeeeeeee", time.Second),
	})
	// Several at once: Home in two browsers and the leader's round. They share
	// a question that is on its way, and each gets the whole answer.
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			saw, err := h.AttentionSessions(context.Background())
			ids := ""
			for _, it := range saw.Items {
				ids += it.ID[:1]
			}
			if err != nil || ids != "cabde" {
				t.Errorf("read %d: order %q (%v), want cabde: the longest waiting first, then by id", i, ids, err)
			}
		}()
	}
	wg.Wait()
}

// No tmux, no server yet, or one that has gone and left its socket are all "no
// sessions": the ordinary state of a server nobody opened a terminal on, which
// must not read as something that could not be checked.
func TestAttentionSessions_NoServerIsNoSessions(t *testing.T) {
	none := func(t *testing.T, h *Handler) {
		t.Helper()
		saw, err := h.AttentionSessions(context.Background())
		if err != nil || saw.Items == nil || len(saw.Items) != 0 || saw.Working != 0 {
			t.Errorf("got %+v, %v; want an empty list and no error", saw, err)
		}
	}
	t.Run("no tmux", func(t *testing.T) {
		h, m := attentionHost(t, map[string]string{"root": ""})
		delete(m.Outputs, "exists:tmux")
		m.answer = func(string, []string) *exec.MockResult { return &exec.MockResult{Err: errTest} }
		none(t, h)
	})
	t.Run("no socket", func(t *testing.T) {
		h, m := attentionHost(t, map[string]string{"root": "", "alice": ""})
		for _, name := range []string{"root", "alice"} {
			acct, _ := h.resolveAccount(name)
			if err := os.Remove(h.socketPath(acct)); err != nil {
				t.Fatal(err)
			}
		}
		m.Calls = nil
		none(t, h)
		for _, c := range m.Calls {
			if c.Name == "env" {
				t.Errorf("tmux was run for an account with no socket: %q", c.Args)
			}
		}
	})
	for name, out := range map[string]string{
		"a server that is gone": "no server running on /run/sfpanel/ai/0/sfpanel\n",
		"a socket that is gone": "error connecting to /run/sfpanel/ai/0/sfpanel (No such file or directory)\n",
	} {
		t.Run(name, func(t *testing.T) {
			h, m := attentionHost(t, map[string]string{"root": ""})
			m.answer = func(string, []string) *exec.MockResult { return &exec.MockResult{Output: out, Err: errTest} }
			none(t, h)
		})
	}
}

// An account whose server could not be asked is not an account without
// sessions: Home says it could not check, and what was sent stays as it is.
// The others are still answered for.
func TestAttentionSessions_AnAccountThatDoesNotAnswerIsAnError(t *testing.T) {
	h, m := attentionHost(t, map[string]string{
		"root":  markedLine("aaaaaaaaaaaa", "claude", time.Minute, time.Minute, "0", "", "", "", "done "+epochAgo(time.Minute)),
		"alice": "",
	})
	alice, _ := h.resolveAccount("alice")
	answer := m.answer
	m.answer = func(name string, args []string) *exec.MockResult {
		if strings.Contains(strings.Join(args, " "), h.socketPath(alice)) {
			return &exec.MockResult{Output: "server exited unexpectedly: canary", Err: errTest}
		}
		return answer(name, args)
	}
	saw, err := h.AttentionSessions(context.Background())
	items := saw.Items
	if err == nil || !strings.Contains(err.Error(), "alice") {
		t.Errorf("err = %v, want it to name alice", err)
	}
	if err != nil && strings.Contains(err.Error(), "canary") {
		t.Errorf("err = %v: what a command printed must not travel in it", err)
	}
	if len(items) != 1 || items[0].ID != "aaaaaaaaaaaa" {
		t.Errorf("items = %+v, want root's session all the same", items)
	}
}

// A server leaves with its last session, and for a few milliseconds hangs up on
// whoever asks (measured on 3.2a to 3.8a) — as one that cannot talk to a newer
// client does every time. A second look tells the two apart.
func TestAttentionSessions_AServerThatIsJustLeaving(t *testing.T) {
	line := markedLine("aaaaaaaaaaaa", "claude", time.Minute, time.Minute, "0", "", "", "", "done "+epochAgo(time.Minute))
	for name, tc := range map[string]struct {
		then  exec.MockResult
		items int
		fails bool
	}{
		"and is gone":              {exec.MockResult{Output: "no server running on /run/sfpanel/ai/0/sfpanel\n", Err: errTest}, 0, false},
		"and another has come":     {exec.MockResult{Output: line}, 1, false},
		"and says so again, twice": {exec.MockResult{Output: "server exited unexpectedly\n", Err: errTest}, 0, true},
	} {
		h, m := attentionHost(t, map[string]string{"root": ""})
		asked := 0
		m.answer = func(string, []string) *exec.MockResult {
			if asked++; asked == 1 {
				return &exec.MockResult{Output: "server exited unexpectedly\n", Err: errTest}
			}
			return &tc.then
		}
		saw, err := h.AttentionSessions(context.Background())
		if len(saw.Items) != tc.items || (err != nil) != tc.fails {
			t.Errorf("a server that hangs up, %s: %+v (%v), want %d sessions, an error: %v", name, saw.Items, err, tc.items, tc.fails)
		}
		if asked != 2 {
			t.Errorf("a server that hangs up, %s: asked %d times, want a second look and no third", name, asked)
		}
	}
}

// The leader asks every thirty seconds, for ever. A tmux server that takes the
// connection and never answers holds the client's output open even when the
// client has been killed, as the descriptor went to the server. The answer
// comes without it after 3 s, whoever asks meanwhile waits on the same
// question, and in the end no client is left behind.
func TestAttentionSessions_AMuteServer(t *testing.T) {
	if _, err := osExec.LookPath("tmux"); err != nil {
		t.Skip("tmux required")
	}
	h := newTestHandler(t, nil)
	h.DB = openTestDB(t)
	h.Cmd = exec.NewCommander()
	h.isRoot = func() bool { return false } // the panel's own account is the only one a test can run tmux as
	if err := h.ensureSocketDir(h.panel); err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("unix", h.socketPath(h.panel))
	if err != nil {
		t.Fatal(err)
	}
	conns := make(chan net.Conn, 8) // kept, and never read
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			conns <- c
		}
	}()
	t.Cleanup(func() { l.Close() })
	ask := func(what string, limit, least, most time.Duration) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), limit)
		defer cancel()
		start, done := time.Now(), make(chan error, 1)
		go func() { _, err := h.AttentionSessions(ctx); done <- err }()
		select {
		case err := <-done:
			if took := time.Since(start); err == nil || !strings.Contains(err.Error(), "did not answer") || took < least || took > most {
				t.Errorf("%s: %v after %v, want no answer, said between %v and %v", what, err, took, least, most)
			}
		case <-time.After(15 * time.Second):
			t.Fatalf("%s: still waiting after 15 s", what)
		}
	}
	first := make(chan struct{})
	go func() { ask("the first question", time.Minute, 2500*time.Millisecond, 8*time.Second); close(first) }()
	one := <-conns
	defer one.Close()
	ask("one that comes meanwhile, with a limit of its own", 300*time.Millisecond, 200*time.Millisecond, 2500*time.Millisecond)
	<-first
	if n := len(conns); n != 0 {
		t.Errorf("%d more clients were started while the first question was on its way", n)
	}
	// The client that hung there is gone: all it had sent, and then the end.
	_ = one.SetReadDeadline(time.Now().Add(10 * time.Second))
	if _, err := io.Copy(io.Discard, one); err != nil {
		t.Errorf("the client is still there: %v", err)
	}
	ask("the next", time.Minute, 0, 8*time.Second)
}
