package ai

import (
	"context"
	"fmt"
	"os"
	osExec "os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// pidMark is MarkPID for a process that is there.
func pidMark(t *testing.T, pid int) string {
	t.Helper()
	p, err := readProcess(pid)
	if err != nil {
		t.Fatal(err)
	}
	return strconv.Itoa(pid) + " " + p.start
}

// A process is told from every other since the boot by its number and its start
// together: the number is given out again. What is no process at all is not one
// that has gone — the account can write anything into the mark, and a panel
// that cannot tell reads the word as it always did.
func TestGone(t *testing.T) {
	c := osExec.Command("sleep", "60")
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	mark := pidMark(t, c.Process.Pid)
	if gone(mark) {
		t.Errorf("%q is running and taken to be gone", mark)
	}
	_ = c.Process.Kill()
	_ = c.Wait()
	if !gone(mark) {
		t.Errorf("%q was killed and taken to be there", mark)
	}
	mine := pidMark(t, os.Getpid())
	number, start, _ := strings.Cut(mine, " ")
	for mark, want := range map[string]bool{
		mine:                         false,
		number + " 1":                true, // the number of one that has gone, given out again
		"":                           false,
		"claude":                     false,
		"-1 " + start:                false,
		"0 " + start:                 false,
		"../" + number + " " + start: false,
	} {
		if got := gone(mark); got != want {
			t.Errorf("gone(%q) = %v, want %v", mark, got, want)
		}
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

// asksByHook is a tool that says through a hook that it asks something, and
// then waits. It runs the hook as Claude Code runs one: by a shell, in a session
// of its own that has no terminal.
const asksByHook = `#!/bin/sh
setsid -w sh -c 'pid=$(SFPANEL_TEST_TOOL_PID=1 "$1" "-test.run=^TestToolPIDHelper$")
	tmux set-option -p -t "$TMUX_PANE" @sfpanel_turn 1789348000 \; \
		set-option -p -t "$TMUX_PANE" @sfpanel_pid "$pid" \; \
		set-option -p -t "$TMUX_PANE" @sfpanel_state "question $(date +%s)" || :' hook '`

// A tool that is killed takes nothing back. What is started on its pane next,
// by hand and so without hooks, is not the one that asked: neither is its
// question the state of it, nor does it tell its state at all.
func TestAKilledToolsWordIsNotTheNextOnes(t *testing.T) {
	h, window := realTmux(t)
	h.now, h.DB = time.Now, openTestDB(t)
	const id = "aaaaaaaaaaaa"
	if err := insertSession(h.DB, sessionRow{ID: id, Tool: ToolClaude, Title: "a", RunAs: "root", CWD: "/"}); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "claude"), []byte(asksByHook+os.Args[0]+"' </dev/null\nexec sleep 600\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	mustTmux(t, h, "new-session", "-d", "-s", id, "-x", "200", "-y", "24", "--", "env", "PATH="+dir+":/usr/bin:/bin", "bash", "--norc", "--noprofile", "-i")
	waitFor(t, func() bool { return window(id).Command == "bash" }, "the session is not at a shell")
	waits := func() []string {
		items, _, err := h.AttentionSessions(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		reasons := []string{}
		for _, it := range items {
			reasons = append(reasons, it.Reason)
		}
		return reasons
	}

	mustTmux(t, h, "send-keys", "-t", id, "claude", "Enter")
	waitFor(t, func() bool { return window(id).Command == "sleep" }, "the tool did not start")
	if s := listSessions(t, h)[id]; s.State != StateWaiting || s.Reason != ReasonQuestion || !s.Reports {
		t.Fatalf("while it asks: %+v, want waiting, question, and that it reports", s)
	}
	if got := waits(); len(got) != 1 || got[0] != ReasonQuestion {
		t.Fatalf("while it asks: %q waits, want the question", got)
	}

	out, err := h.tmux(h.panel, "show-options", "-pqv", "-t", id, MarkPID)
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	number, _, _ := strings.Cut(out, " ")
	pid, err := strconv.Atoi(number)
	if err != nil {
		t.Fatalf("the hook did not write whose word it is: %q", out)
	}
	if err := syscall.Kill(pid, syscall.SIGKILL); err != nil {
		t.Fatalf("%d is not the tool: %v", pid, err)
	}
	waitFor(t, func() bool { return window(id).Command == "bash" }, "the one the hook named was not the tool: it is still there")
	if window(id).Mark == "" {
		t.Fatal("fixture: the killed tool took its word back")
	}

	mustTmux(t, h, "send-keys", "-t", id, "cat", "Enter")
	waitFor(t, func() bool { return window(id).Command == "cat" }, "the next one did not start")
	if s := listSessions(t, h)[id]; s.Reason == ReasonQuestion || s.Reports {
		t.Errorf("the next one, started by hand: %+v, want the guess, and no claim that it reports", s)
	}
	if got := waits(); len(got) != 0 {
		t.Errorf("the next one, started by hand: %q waits, want nothing", got)
	}
}
