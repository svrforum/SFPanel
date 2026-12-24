package ai

import (
	"context"
	"fmt"
	"net/http"
	"os"
	osExec "os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/svrforum/SFPanel/internal/notify"
)

// aProcess is MarkPID of one that is there for as long as the test runs, at no
// terminal: whoever runs the tests may have put them in the background of theirs.
func aProcess(t *testing.T) string {
	t.Helper()
	mark, _ := startProcess(t)
	return mark
}

// anotherProcess is MarkPID of one that has ended, and whose number has been
// given out again.
func anotherProcess() string { return strconv.Itoa(os.Getpid()) + " 1" }

func startProcess(t *testing.T) (mark string, end func()) {
	t.Helper()
	c := osExec.Command("sleep", "600")
	c.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	end = sync.OnceFunc(func() { _ = c.Process.Kill(); _ = c.Wait() })
	t.Cleanup(end)
	p, err := readProcess(c.Process.Pid)
	if err != nil {
		t.Fatal(err)
	}
	return strconv.Itoa(c.Process.Pid) + " " + p.start, end
}

// A process is told from every other since the boot by its number and its start
// together: the number is given out again. What is no process at all is not one
// that has ended — the account can write anything into the mark, and a panel
// that cannot tell reads the word as it always did.
func TestWriterOf(t *testing.T) {
	mark, end := startProcess(t)
	number, start, _ := strings.Cut(mark, " ")
	for mark, want := range map[string]writer{
		mark:                            writerThere,
		anotherProcess():                writerGone,
		"":                              writerThere,
		"claude":                        writerThere,
		"-1 " + start:                   writerThere,
		"0 " + start:                    writerThere,
		number + " " + start + " x":     writerThere, // what no hook writes
		number + " #{pane_id}":          writerThere,
		"../" + number + " " + start:    writerThere,
		number + "/task/1 " + start:     writerThere,
		"99999999999999999999 " + start: writerThere,
	} {
		if got := writerOf(mark); got != want {
			t.Errorf("writerOf(%q) = %v, want %v", mark, got, want)
		}
	}
	end()
	if got := writerOf(mark); got != writerGone {
		t.Errorf("writerOf(%q) = %v after it was killed, want %v", mark, got, writerGone)
	}
}

// The name in /proc is the program's to choose, brackets and blanks included.
func TestReadProcess_WhateverItIsCalled(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "a) S 1 (b")
	sleep, err := osExec.LookPath("sleep")
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(sleep)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bin, b, 0o755); err != nil {
		t.Fatal(err)
	}
	// Under the name `sleep` as well: a busybox or a coreutils in one binary goes
	// by what it is called.
	c := &osExec.Cmd{Path: bin, Args: []string{"sleep", "60"}, SysProcAttr: &syscall.SysProcAttr{Setpgid: true}}
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Process.Kill(); _ = c.Wait() }()
	p, err := readProcess(c.Process.Pid)
	if err != nil || p.parent != os.Getpid() || p.start == "" || strings.Trim(p.start, "0123456789") != "" {
		t.Errorf("read as %+v (%v), want this test as its parent and the ticks it started at", p, err)
	}
}

// TestToolPIDHelper is not a test of its own: it is what the tool below runs as
// its hook.
func TestToolPIDHelper(t *testing.T) {
	if os.Getenv("SFPANEL_TEST_TOOL_PID") == "" {
		return
	}
	fmt.Print(ToolPID())
	os.Exit(0)
}

// saysByHook is a tool that says through a hook what it is at, and then waits.
// It runs the hook as Claude Code runs one: by a shell, in a session of its own
// that has no terminal. Its last words are what it says and when its turn began.
const saysByHook = `
setsid -w sh -c 'pid=$(SFPANEL_TEST_TOOL_PID=1 "$1" "-test.run=^TestToolPIDHelper$")
	tmux set-option -p -t "$TMUX_PANE" @sfpanel_turn "$3" \; \
		set-option -p -t "$TMUX_PANE" @sfpanel_pid "$pid" \; \
		set-option -p -t "$TMUX_PANE" @sfpanel_state "$2 $(date +%s)" || :' hook '@BIN' '@WORD' '@TURN' </dev/null
exec sleep 600`

// reportingSession is a session as the panel starts it, with a tool in it that
// has said the word, and what types at its pane.
func reportingSession(t *testing.T, word string) (h *Handler, window func(string) liveWindow, id string, until func(command string, keys ...string)) {
	t.Helper()
	h, window = realTmux(t)
	h.now, h.DB, h.exe, id = time.Now, openTestDB(t), "/bin/sh", "aaaaaaaaaaaa"
	if err := insertSession(h.DB, sessionRow{ID: id, Tool: ToolClaude, Title: "a", RunAs: "root", CWD: "/"}); err != nil {
		t.Fatal(err)
	}
	h.toolMemo[h.panel.Name+"\x00"+ToolClaude] = toolMemoEntry{installed: true, version: "2.1.358 (Claude Code)", at: time.Now()}
	turn := strconv.FormatInt(time.Now().Unix()-600, 10)
	startTool(t, h, id, ToolClaude, strings.NewReplacer("@BIN", os.Args[0], "@WORD", word, "@TURN", turn).Replace(saysByHook), "--settings", hooksPath(h))
	waitFor(t, func() bool { return window(id).Mark != "" }, "the tool said nothing")
	return h, window, id, func(command string, keys ...string) {
		t.Helper()
		mustTmux(t, h, append([]string{"send-keys", "-t", id}, keys...)...)
		waitFor(t, func() bool { return window(id).Command == command }, "the pane does not come to "+command)
	}
}

// killTool kills the tool the pane's marks are of, as the kernel does when the
// memory runs out, and waits for the shell it leaves behind.
func killTool(t *testing.T, h *Handler, window func(string) liveWindow, id string) {
	t.Helper()
	number, _, _ := strings.Cut(window(id).PID, " ")
	pid, err := strconv.Atoi(number)
	if err != nil {
		t.Fatalf("the hook did not write whose word it is: %v", err)
	}
	if err := syscall.Kill(pid, syscall.SIGKILL); err != nil {
		t.Fatalf("%d is not the tool: %v", pid, err)
	}
	waitFor(t, func() bool { return window(id).atShell() }, "the one the hook named was not the tool: it is still there")
}

// waits is what the leader is told of the session, nil for nothing.
func waits(t *testing.T, h *Handler, id string) *notify.SessionItem {
	t.Helper()
	saw, err := h.AttentionSessions(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range saw.Items {
		if it.ID == id {
			return &it
		}
	}
	return nil
}

// A tool that is killed takes nothing back, and one that is suspended has not
// ended. What is started on its pane next, by hand and so without hooks, is
// neither: the question is not the state of it, and it does not tell its state
// at all, although the pane was started with a tool that does. Brought back, the
// one that asked still asks.
func TestAToolsWordIsNotTheNextOnes(t *testing.T) {
	h, window, id, until := reportingSession(t, ReasonQuestion)
	asks := func(when string) {
		t.Helper()
		if s := listSessions(t, h)[id]; s.State != StateWaiting || s.Reason != ReasonQuestion || !s.Reports {
			t.Fatalf("%s: %+v, want waiting, question, and that it reports", when, s)
		}
		if it := waits(t, h, id); it == nil || it.Reason != ReasonQuestion {
			t.Fatalf("%s: %+v waits, want the question", when, it)
		}
	}
	nextByHand := func(when string) {
		t.Helper()
		until("cat", "cat", "Enter")
		if s := listSessions(t, h)[id]; s.Reason == ReasonQuestion || s.Reason == ReasonError || s.Reports {
			t.Errorf("the next one, %s: %+v, want the guess, and no claim that it reports", when, s)
		}
		if it := waits(t, h, id); it != nil {
			t.Errorf("the next one, %s: %+v waits, want nothing", when, it)
		}
	}

	asks("running")
	until("bash", "C-z")
	if s := listSessions(t, h)[id]; s.State != StateShell || s.Reports {
		t.Errorf("suspended: %+v, want the shell", s)
	}
	nextByHand("with the first suspended")
	until("bash", "C-c")
	if window(id).Mark == "" {
		t.Fatal("the marks of one that is only suspended were taken off")
	}
	until("sleep", "fg", "Enter")
	asks("brought back")

	killTool(t, h, window, id)
	if s := listSessions(t, h)[id]; s.Reason != ReasonError {
		t.Errorf("killed: %+v, want an error", s)
	}
	nextByHand("with the first killed")
	// That one ends well, and what became of the first is over with it.
	waitFor(t, func() bool { w := window(id); return w.Mark == "" && w.PID == "" && w.Turn.IsZero() }, "the marks of the one that was killed are still there")
	until("bash", "C-c")
	if s := listSessions(t, h)[id]; s.State != StateShell {
		t.Errorf("after the next one ended: %+v, want the shell", s)
	}
}

// Somebody has given it two hours of work and left, and the kernel kills it. The
// session is not a shell that has nothing to say: it stopped, and since when
// does not move with what the shell draws after that, for this panel or for one
// that is started later — it would be a message each time. And it can be run
// again from there.
func TestAToolThatIsKilledAtWorkIsAnError(t *testing.T) {
	h, window, id, _ := reportingSession(t, SaidWorking)
	if s := listSessions(t, h)[id]; s.State != StateWorking || !s.Reports {
		t.Fatalf("at work: %+v, want that, and that it reports", s)
	}
	time.Sleep(1100 * time.Millisecond) // tmux's clock is in seconds
	killed := time.Now()
	killTool(t, h, window, id)
	first := listSessions(t, h)[id]
	since, err := time.Parse(time.RFC3339, first.Since)
	if first.State != StateWaiting || first.Reason != ReasonError || first.Seen || first.Reports || err != nil || since.Before(killed.Truncate(time.Second)) || since.After(time.Now()) {
		t.Fatalf("killed: %+v (%v), want an error since %v that nobody has seen, of a tool that says nothing any more", first, err, killed)
	}
	if it := waits(t, h, id); it == nil || it.Reason != ReasonError || !it.Since.Equal(since) || it.WorkedS < 600 || it.WorkedS > 630 {
		t.Errorf("the leader is told %+v, want the error, since %v and after ten minutes of work", it, since)
	}

	waitFor(t, func() bool { return strings.HasPrefix(window(id).Mark, "error ") }, "it was not written down")
	drawn := window(id).Activity
	waitFor(t, func() bool { // tmux's clock is in seconds
		mustTmux(t, h, "send-keys", "-t", id, "Enter")
		time.Sleep(300 * time.Millisecond)
		return window(id).Activity.After(drawn)
	}, "fixture: the shell draws nothing")
	for what, panel := range map[string]*Handler{"the panel": h, "a panel started since": restarted(t, h)} {
		if s := listSessions(t, panel)[id]; s.Reason != ReasonError || s.Since != first.Since {
			t.Errorf("%s, when the shell has drawn once more: %+v, want the same error since %s", what, s, first.Since)
		}
	}
	// Once somebody has looked it is seen, and nobody is told any more.
	page := new(int)
	h.look(h.panel, id, page, true)
	h.look(h.panel, id, page, false)
	if s := listSessions(t, h)[id]; !s.Seen || s.Reason != ReasonError {
		t.Errorf("looked at: %+v, want the error, seen", s)
	}
	if it := waits(t, h, id); it != nil {
		t.Errorf("looked at: the leader is still told %+v", it)
	}

	if err := h.ensureSocketDir(h.panel); err != nil {
		t.Fatal(err)
	}
	if rec := call(t, h.RerunSession, http.MethodPost, "", id, ""); rec.Code != http.StatusOK {
		t.Errorf("run again: %d %s, want it typed at the shell", rec.Code, rec.Body.String())
	}
}

// Between the list that was read and what is made of it the pane goes on: the
// tool may have been killed only then, and what stands on the pane is the news
// of it. And another may have been started, with a word of its own.
func TestMarksAreTakenOffOnlyWhereTheyAreStillTheOnesThatWereRead(t *testing.T) {
	h, window, id, until := reportingSession(t, SaidWorking)
	mark, pid := window(id).Mark, window(id).PID
	killTool(t, h, window, id)
	mustTmux(t, h, takeOffKilled(id, pid)...)
	if got := window(id).Mark; got != mark {
		t.Errorf("the marks of a tool that has just been killed read %q, want them left for the next list", got)
	}
	until("cat", "cat", "Enter")
	mustTmux(t, h, takeOffKilled(id, "1 1")...)
	mustTmux(t, h, markKilled(id, "1 1", time.Now())...)
	if got := window(id).Mark; got != mark {
		t.Errorf("the word of another tool reads %q, want it left as it was", got)
	}
	mustTmux(t, h, takeOffKilled(id, pid)...)
	if w := window(id); w.Mark != "" || w.PID != "" || !w.Turn.IsZero() {
		t.Errorf("something else is in front, and the marks read %+v, want none", w)
	}
}
