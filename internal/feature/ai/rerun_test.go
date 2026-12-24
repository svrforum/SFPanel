package ai

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/svrforum/SFPanel/internal/api/response"
	"github.com/svrforum/SFPanel/internal/common/exec"
)

// slowShell is a real host whose login shells say which version of a tool there
// is only when the test lets them: every request that has to wait for one says
// so on asked first.
type slowShell struct {
	exec.Commander
	asked  chan struct{}
	answer chan struct{} // close to let them all go on
}

const probedClaude = "SFP\t/usr/bin/claude\t2.1.358 (Claude Code)\n"

func (s *slowShell) RunWithTimeout(d time.Duration, name string, args ...string) (string, error) {
	if !slices.Contains(args, probeScript) {
		return s.Commander.RunWithTimeout(d, name, args...)
	}
	s.asked <- struct{}{}
	<-s.answer
	return probedClaude, nil
}

const rerunID = "aaaaaaaaaaaa"

// rerunHost is a Claude session on a real tmux, back at its shell, on a host
// with a slowShell. `claude` there is a program that keeps what it is typed,
// which prompts returns once the tool has read everything it was sent. The pane's
// shell takes a second to start it, and is what tmux names until then: that is
// milliseconds as a rule, too short to test in.
func rerunHost(t *testing.T) (h *Handler, window func(string) liveWindow, shell *slowShell, prompts func() string) {
	t.Helper()
	h, window = realTmux(t)
	h.now = time.Now
	h.DB = openTestDB(t)
	h.exe = "/bin/sh"
	shell = &slowShell{Commander: exec.NewCommander(), asked: make(chan struct{}, 8), answer: make(chan struct{})}
	h.Cmd = shell
	if err := h.ensureSocketDir(h.panel); err != nil {
		t.Fatal(err)
	}
	if err := insertSession(h.DB, sessionRow{ID: rerunID, Tool: ToolClaude, Title: "a", RunAs: "root", CWD: "/"}); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	kept, never, rc := filepath.Join(dir, "kept"), filepath.Join(dir, "never"), filepath.Join(dir, "rc")
	if err := syscall.Mkfifo(never, 0o600); err != nil {
		t.Fatal(err)
	}
	for path, text := range map[string]string{
		filepath.Join(dir, "claude"): "#!/bin/sh\nexec tee -a '" + kept + "'\n",
		// A wait inside the shell itself: nobody writes to never.
		rc: "PATH='" + dir + "':/usr/bin:/bin\nclaude() { read -rt 1 _ <>'" + never + "'; command claude \"$@\"; }\n",
	} {
		if err := os.WriteFile(path, []byte(text), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	mustTmux(t, h, "new-session", "-d", "-s", rerunID, "-x", "200", "-y", "24", "--", "bash", "--rcfile", rc, "-i")
	waitFor(t, func() bool { return window(rerunID).Command == "bash" }, "the session is not at a shell")
	return h, window, shell, func() string {
		t.Helper()
		waitFor(t, func() bool { return window(rerunID).Command == "tee" }, "the tool was not started")
		mustTmux(t, h, "send-keys", "-t", rerunID, "the last", "Enter")
		text := ""
		waitFor(t, func() bool {
			b, _ := os.ReadFile(kept)
			text = string(b)
			return len(text) >= len("the last\n") && text[len(text)-len("the last\n"):] == "the last\n"
		}, "the tool does not read what it is sent")
		return text[:len(text)-len("the last\n")]
	}
}

// startAgain sends a request for the session and hands out its answer.
func startAgain(t *testing.T, fn func() *httptest.ResponseRecorder) chan *httptest.ResponseRecorder {
	t.Helper()
	rec := make(chan *httptest.ResponseRecorder, 1)
	go func() { rec <- fn() }()
	return rec
}

func wantState(t *testing.T, what string, rec *httptest.ResponseRecorder) {
	t.Helper()
	if rec.Code == http.StatusOK {
		t.Errorf("%s: answered 200, want AI_SESSION_STATE", what)
	} else if code, msg := failCode(t, rec); code != response.ErrAISessionState || rec.Code != http.StatusConflict {
		t.Errorf("%s: got %s/%d %q, want AI_SESSION_STATE/409", what, code, rec.Code, msg)
	}
}

// 다시 실행 that is asked for more than once types once. The page shows nothing
// while the login shell looks for the version, so it is picked again, and every
// line after the first would be a prompt to the tool the first one starts. That
// holds until the shell has started it: until then the pane looks as if nothing
// had been typed.
func TestRerun_AskedForAgainTypesOnce(t *testing.T) {
	h, _, shell, prompts := rerunHost(t)
	rerun := func() *httptest.ResponseRecorder { return call(t, h.RerunSession, http.MethodPost, "", rerunID, "") }
	first := startAgain(t, rerun)
	<-shell.asked
	second := startAgain(t, rerun)
	select {
	case rec := <-second:
		second <- rec
	case <-shell.asked: // waiting beside the first
	}
	close(shell.answer)
	if rec := <-first; rec.Code != http.StatusOK {
		t.Fatalf("the first: %d %s", rec.Code, rec.Body.String())
	}
	third := rerun()
	wantState(t, "while the first was at it", <-second)
	wantState(t, "before the shell had started the tool", third)
	if got := prompts(); got != "" {
		t.Errorf("the running tool was sent %q", got)
	}
	mustTmux(t, h, "send-keys", "-t", rerunID, "C-c")
	waitFor(t, func() bool { return rerun().Code == http.StatusOK }, "the tool has ended, and the session cannot be run again")
}

// Until its shell has started the tool, a pane that was typed into looks like one
// whose tool has ended before it said anything. The list is read in that moment
// too, and must not take what the panel has just written there for left over.
func TestRerun_WhatItWroteIsKeptUntilTheToolIsThere(t *testing.T) {
	h, window, shell, prompts := rerunHost(t)
	close(shell.answer)
	if rec := call(t, h.RerunSession, http.MethodPost, "", rerunID, ""); rec.Code != http.StatusOK {
		t.Fatalf("rerun: %d %s", rec.Code, rec.Body.String())
	}
	listSessions(t, h)
	if w := window(rerunID); !w.atShell() {
		t.Fatalf("fixture: %q runs already, and the list was to be read before", w.Command)
	}
	prompts()
	if s := listSessions(t, h)[rerunID]; !s.Reports {
		t.Errorf("run again with the hooks, it is listed as %+v, want that it reports", s)
	}
}

// Finding the version takes seconds, and the pane is the operator's meanwhile:
// it is looked at when that is done, not before. A tool started by hand in
// between is sent nothing, and keeps what it said of itself.
func TestRerun_LooksAtThePaneRightBeforeItTypes(t *testing.T) {
	h, window, shell, prompts := rerunHost(t)
	rerun := startAgain(t, func() *httptest.ResponseRecorder { return call(t, h.RerunSession, http.MethodPost, "", rerunID, "") })
	<-shell.asked
	mustTmux(t, h, "send-keys", "-t", rerunID, "claude", "Enter")
	waitFor(t, func() bool { return window(rerunID).Command == "tee" }, "the tool was not started by hand")
	said := SaidWorking + " " + strconv.FormatInt(time.Now().Unix(), 10)
	mustTmux(t, h, "set-option", "-p", "-t", rerunID, MarkState, said)
	close(shell.answer)
	wantState(t, "with the tool running", <-rerun)
	if got := prompts(); got != "" {
		t.Errorf("the running tool was sent %q", got)
	}
	if got := window(rerunID).Mark; got != said {
		t.Errorf("the running tool said %q, and now it reads %q", said, got)
	}
}

// 다시 시작 waits for the version as well. A second one is told that the session
// is not ended any more, not what tmux says of a name that is taken.
func TestRestart_AskedForAgainStartsOnce(t *testing.T) {
	m := tmuxMock("")
	h := newTestHandler(t, m)
	h.DB = openTestDB(t)
	h.exe = "/bin/sh"
	asked, answer := make(chan struct{}, 8), make(chan struct{})
	var mu sync.Mutex
	started := 0
	h.Cmd = &argvCommander{MockCommander: m, answer: func(_ string, args []string) *exec.MockResult {
		if slices.Contains(args, probeScript) {
			asked <- struct{}{}
			<-answer
			return &exec.MockResult{Output: probedClaude}
		}
		mu.Lock()
		defer mu.Unlock()
		switch {
		case slices.Contains(args, "new-session"):
			if started++; started > 1 {
				return &exec.MockResult{Output: "duplicate session: " + rerunID, Err: errTest}
			}
		case slices.Contains(args, "list-windows") && started > 0:
			return &exec.MockResult{Output: rerunID + "\t1\tclaude\t0\t1789348400\t0"}
		}
		return nil
	}}
	if err := insertSession(h.DB, sessionRow{ID: rerunID, Tool: ToolClaude, Title: "a", RunAs: "root", CWD: "/"}); err != nil {
		t.Fatal(err)
	}
	restart := func() *httptest.ResponseRecorder { return call(t, h.RestartSession, http.MethodPost, "", rerunID, "") }
	first := startAgain(t, restart)
	<-asked
	second := startAgain(t, restart)
	select {
	case rec := <-second:
		second <- rec
	case <-asked: // waiting beside the first
	}
	close(answer)
	if rec := <-first; rec.Code != http.StatusOK {
		t.Errorf("the first: %d %s", rec.Code, rec.Body.String())
	}
	wantState(t, "while the first was at it", <-second)
	wantState(t, "after it", restart())
	if started != 1 {
		t.Errorf("tmux was asked for the session %d times, want once", started)
	}
	// And it is the request that was held, not the session: one that has ended
	// again is started again.
	mu.Lock()
	started = 0
	mu.Unlock()
	if rec := restart(); rec.Code != http.StatusOK {
		t.Errorf("ended once more: %d %s, want it started", rec.Code, rec.Body.String())
	}
}

// slowRestart is a host with one ended Claude session on it, whose login shell
// says which version there is only when the test lets it: a restart waits for
// that, and says so on asked. spawned counts what it has started.
func slowRestart(t *testing.T) (h *Handler, cmd *argvCommander, asked, answer chan struct{}, spawned func() int) {
	t.Helper()
	m := tmuxMock("")
	h = newTestHandler(t, m)
	h.DB, h.exe = openTestDB(t), "/bin/sh"
	asked, answer = make(chan struct{}, 8), make(chan struct{})
	var mu sync.Mutex
	started := 0
	cmd = &argvCommander{MockCommander: m, answer: func(_ string, args []string) *exec.MockResult {
		if slices.Contains(args, probeScript) {
			asked <- struct{}{}
			<-answer
			return &exec.MockResult{Output: probedClaude}
		}
		mu.Lock()
		defer mu.Unlock()
		switch {
		case slices.Contains(args, "new-session"):
			started++
		case slices.Contains(args, "kill-session"):
			started = 0
		case slices.Contains(args, "list-windows") && started > 0:
			return &exec.MockResult{Output: rerunID + "\t1\tclaude\t0\t1789348400\t0"}
		}
		return nil
	}}
	h.Cmd = cmd
	if err := insertSession(h.DB, sessionRow{ID: rerunID, Tool: ToolClaude, Title: "a", RunAs: "root", CWD: "/"}); err != nil {
		t.Fatal(err)
	}
	return h, cmd, asked, answer, func() int { mu.Lock(); defer mu.Unlock(); return started }
}

// A session that is removed while it is being started again was found ended, its
// row forgotten, and then it started: a tool at work that no row knows about. So
// it cannot be removed in that moment, and can be a moment later.
func TestDelete_WaitsForWhoeverIsStartingItAgain(t *testing.T) {
	h, _, asked, answer, spawned := slowRestart(t)
	restart := startAgain(t, func() *httptest.ResponseRecorder { return call(t, h.RestartSession, http.MethodPost, "", rerunID, "") })
	<-asked
	wantState(t, "removed in the middle of a restart", call(t, h.DeleteSession, http.MethodDelete, "", rerunID, ""))
	close(answer)
	if rec := <-restart; rec.Code != http.StatusOK || spawned() != 1 {
		t.Fatalf("the restart: %d %s, %d started", rec.Code, rec.Body.String(), spawned())
	}
	if _, found, _ := getSessionRow(h.DB, rerunID); !found {
		t.Error("the session runs, and its row is gone")
	}
	if rec := call(t, h.DeleteSession, http.MethodDelete, "", rerunID, ""); rec.Code != http.StatusOK || spawned() != 0 {
		t.Errorf("removed afterwards: %d %s, %d still there", rec.Code, rec.Body.String(), spawned())
	}
}

// And the other way round: what is being removed is not started again, by a
// restart that comes in the middle or by one that comes after.
func TestRestart_IsNotOfASessionThatIsBeingRemoved(t *testing.T) {
	h, cmd, _, answer, spawned := slowRestart(t)
	close(answer)
	if rec := call(t, h.RestartSession, http.MethodPost, "", rerunID, ""); rec.Code != http.StatusOK || spawned() != 1 {
		t.Fatalf("fixture: %d %s", rec.Code, rec.Body.String())
	}
	killing, killed := make(chan struct{}), make(chan struct{})
	answers := cmd.answer
	cmd.answer = func(name string, args []string) *exec.MockResult {
		r := answers(name, args)
		if slices.Contains(args, "kill-session") {
			close(killing)
			<-killed
		}
		return r
	}
	remove := startAgain(t, func() *httptest.ResponseRecorder { return call(t, h.DeleteSession, http.MethodDelete, "", rerunID, "") })
	<-killing // the session has ended, and its row is still there
	wantState(t, "started again while it is being removed", call(t, h.RestartSession, http.MethodPost, "", rerunID, ""))
	wantState(t, "typed into while it is being removed", call(t, h.RerunSession, http.MethodPost, "", rerunID, ""))
	close(killed)
	if rec := <-remove; rec.Code != http.StatusOK {
		t.Fatalf("the removal: %d %s", rec.Code, rec.Body.String())
	}
	if code, _ := failCode(t, call(t, h.RestartSession, http.MethodPost, "", rerunID, "")); code != response.ErrAISessionNotFound {
		t.Errorf("started again once it is gone: %s, want AI_SESSION_NOT_FOUND", code)
	}
	if spawned() != 0 {
		t.Error("a session runs that no row knows about")
	}
}
