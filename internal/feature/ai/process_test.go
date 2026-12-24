package ai

import (
	"context"
	"fmt"
	"os"
	osExec "os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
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

// asksByHook is a tool that says through a hook that it asks something, and
// then waits. It runs the hook as Claude Code runs one: by a shell, in a session
// of its own that has no terminal.
const asksByHook = `#!/bin/sh
setsid -w sh -c 'pid=$(SFPANEL_TEST_TOOL_PID=1 "$1" "-test.run=^TestToolPIDHelper$")
	tmux set-option -p -t "$TMUX_PANE" @sfpanel_turn 1789348000 \; \
		set-option -p -t "$TMUX_PANE" @sfpanel_pid "$pid" \; \
		set-option -p -t "$TMUX_PANE" @sfpanel_state "question $(date +%s)" || :' hook '`

// A tool that is killed takes nothing back, and one that is suspended has not
// ended. What is started on its pane next, by hand and so without hooks, is
// neither: the question is not the state of it, and it does not tell its state
// at all. Brought back, the one that asked still asks.
func TestAToolsWordIsNotTheNextOnes(t *testing.T) {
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
	mustTmux(t, h, "new-session", "-d", "-s", id, "-x", "200", "-y", "24", "--", "env", "PATH="+dir+":"+os.Getenv("PATH"), "bash", "--norc", "--noprofile", "-i")
	// until types at the pane and waits for what it shows then.
	until := func(command string, keys ...string) {
		t.Helper()
		mustTmux(t, h, append([]string{"send-keys", "-t", id}, keys...)...)
		waitFor(t, func() bool { return window(id).Command == command }, "the pane does not come to "+command)
	}
	asks := func(when string) {
		t.Helper()
		saw, err := h.AttentionSessions(context.Background())
		items := saw.Items
		if s := listSessions(t, h)[id]; s.State != StateWaiting || s.Reason != ReasonQuestion || !s.Reports {
			t.Fatalf("%s: %+v, want waiting, question, and that it reports", when, s)
		}
		if err != nil || len(items) != 1 || items[0].Reason != ReasonQuestion {
			t.Fatalf("%s: %+v waits (%v), want the question", when, items, err)
		}
	}
	nextByHand := func(when string) {
		t.Helper()
		if window(id).Mark == "" {
			t.Fatalf("fixture: %s, it took its word back", when)
		}
		until("cat", "cat", "Enter")
		saw, err := h.AttentionSessions(context.Background())
		items := saw.Items
		if s := listSessions(t, h)[id]; s.Reason == ReasonQuestion || s.Reports {
			t.Errorf("the next one, %s: %+v, want the guess, and no claim that it reports", when, s)
		}
		if err != nil || len(items) != 0 {
			t.Errorf("the next one, %s: %+v waits (%v), want nothing", when, items, err)
		}
		until("bash", "C-c")
	}

	until("sleep", "claude", "Enter")
	asks("running")
	until("bash", "C-z")
	nextByHand("with the first suspended")
	until("sleep", "fg", "Enter")
	asks("brought back")

	number, _, _ := strings.Cut(strings.TrimSpace(paneOption(t, h, id, MarkPID)), " ")
	pid, err := strconv.Atoi(number)
	if err != nil {
		t.Fatalf("the hook did not write whose word it is: %v", err)
	}
	if err := syscall.Kill(pid, syscall.SIGKILL); err != nil {
		t.Fatalf("%d is not the tool: %v", pid, err)
	}
	waitFor(t, func() bool { return window(id).Command == "bash" }, "the one the hook named was not the tool: it is still there")
	nextByHand("with the first killed")
}

// paneOption is an option of the session's pane, "" when it is not set.
func paneOption(t *testing.T, h *Handler, id, option string) string {
	t.Helper()
	out, err := h.tmux(h.panel, "show-options", "-pqv", "-t", id, option)
	if err != nil {
		t.Fatalf("%s: %v: %s", option, err, out)
	}
	return out
}
