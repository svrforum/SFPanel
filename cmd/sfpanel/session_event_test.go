package main

import (
	"bytes"
	"fmt"
	"math"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	featureAI "github.com/svrforum/SFPanel/internal/feature/ai"
)

// TestSessionEventHelper is not a test of its own: hookEnv.run runs the test
// binary again as `sfpanel session-event <event>`, through main, so the tests
// below see what Claude Code sees of its hook: the dispatch ahead of the root
// check, the exit status, and whatever is printed.
func TestSessionEventHelper(t *testing.T) {
	if os.Getenv("SFPANEL_TEST_AS_COMMAND") == "" {
		return
	}
	os.Args = append([]string{"sfpanel"}, os.Args[slices.Index(os.Args, "--")+1:]...)
	main()
	os.Exit(0)
}

// hookPane is a pane on a tmux server of the test's own, standing in for the
// one a session's tool runs in.
type hookPane struct {
	t              *testing.T
	sock, id, tmux string // tmux is what tmux puts in $TMUX there
}

func needTmux(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux required")
	}
}

func newHookPane(t *testing.T) hookPane {
	t.Helper()
	return startPane(t, filepath.Join(t.TempDir(), "s"), "cat")
}

func startPane(t *testing.T, sock string, tool ...string) hookPane {
	t.Helper()
	needTmux(t)
	p := hookPane{t: t, sock: sock}
	p.run(append([]string{"new-session", "-d", "-x", "80", "-y", "24", "--"}, tool...)...)
	t.Cleanup(func() { _ = exec.Command("tmux", "-f", "/dev/null", "-S", p.sock, "kill-server").Run() })
	p.id = p.run("display-message", "-p", "#{pane_id}")
	p.tmux = p.sock + "," + p.run("display-message", "-p", "#{pid}") + ",0"
	return p
}

func (p hookPane) run(args ...string) string {
	p.t.Helper()
	out, err := exec.Command("tmux", append([]string{"-f", "/dev/null", "-S", p.sock}, args...)...).CombinedOutput()
	if err != nil {
		p.t.Fatalf("tmux %v: %v: %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// mark is a pane option, "" when it is not set.
func (p hookPane) mark(option string) string {
	return p.run("show-options", "-pqv", "-t", p.id, option)
}

func (p hookPane) set(option, value string) { p.run("set-option", "-p", "-t", p.id, option, value) }

// typed is when somebody last typed into the session, "" for never.
func (p hookPane) typed(at string) {
	if at == "" {
		p.run("set-option", "-u", "-t", p.id, featureAI.MarkKey)
		return
	}
	p.run("set-option", "-t", p.id, featureAI.MarkKey, at)
}

// hookEnv is what tmux gives a program in a pane, and with it the hook. own is
// where the account's default server has its socket: a directory of the test's,
// always, so that a hook which should have left that server alone does not find
// the one of whoever runs the tests.
type hookEnv struct{ tmux, pane, own string }

// run runs the command the way a hook is run and insists on what every hook
// owes Claude Code: exit 0 and not a byte of output. Exit 2 would block the
// prompt or keep Claude from stopping, and output is shown to the operator.
func (e hookEnv) run(t *testing.T, stdin []byte, args ...string) {
	t.Helper()
	if e.own == "" {
		e.own = t.TempDir()
	}
	cmd := e.command(args...)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	// Written by hand: os/exec hides a broken pipe, which is what a hook that
	// exits before it has read everything gives Claude Code.
	if _, err := in.Write(stdin); err != nil {
		t.Errorf("session-event %v stopped reading: %v", args, err)
	}
	_ = in.Close()
	if err := cmd.Wait(); err != nil {
		t.Errorf("session-event %v: %v, want exit 0", args, err)
	}
	if out.Len() > 0 {
		t.Errorf("session-event %v printed %q, want nothing", args, out.String())
	}
}

func (e hookEnv) command(args ...string) *exec.Cmd {
	cmd := exec.Command(os.Args[0], append([]string{"-test.run=^TestSessionEventHelper$", "--", "session-event"}, args...)...)
	cmd.Env = append(os.Environ(), "SFPANEL_TEST_AS_COMMAND=1", "SFPANEL_PORT=0", "TMUX="+e.tmux, "TMUX_PANE="+e.pane, "TMUX_TMPDIR="+e.own)
	return cmd
}

func (p hookPane) event(name, stdin string) {
	p.t.Helper()
	hookEnv{tmux: p.tmux, pane: p.id}.run(p.t, []byte(stdin), name)
}

// state is the word and the time on the pane.
func (p hookPane) state() (word string, at time.Time) {
	p.t.Helper()
	word, stamp, _ := strings.Cut(p.mark(featureAI.MarkState), " ")
	seconds, err := strconv.ParseFloat(stamp, 64)
	if err != nil {
		p.t.Errorf("the state is %q: %v", p.mark(featureAI.MarkState), err)
	}
	return word, time.UnixMilli(int64(math.Round(seconds * 1000)))
}

// tick is how exactly the kernel says when a process was started, twice over.
const tick = 20 * time.Millisecond

// Every event the panel registers writes the word its session is in, and when.
func TestSessionEvent(t *testing.T) {
	p := newHookPane(t)
	const question = `{"tool_name":"AskUserQuestion","tool_input":{"questions":[]}}`
	for _, tc := range []struct{ event, stdin, want string }{
		{"SessionStart", `{"source":"startup"}`, "ready"},
		{"UserPromptSubmit", `{"prompt":"hello"}`, "working"},
		{"Stop", `{"last_assistant_message":"done","background_tasks":[],"session_crons":[]}`, "done"},
		// What is left behind: a shell may be a dev server that nobody waits for,
		// and anything else goes on with the work and says so when it is done.
		{"Stop", `{"background_tasks":[{"type":"shell","status":"running"}],"session_crons":[]}`, "shells"},
		{"Stop", `{"background_tasks":[{"type":"monitor"},{"type":"shell"}]}`, "shells"},
		{"Stop", `{"background_tasks":[{"type":"subagent"}]}`, "background"},
		{"Stop", `{"background_tasks":[{"type":"shell"},{"type":"workflow"}]}`, "background"},
		{"Stop", `{"background_tasks":[{"type":"a kind to come"}]}`, "background"},
		{"Stop", `{"background_tasks":[{"status":"running"}]}`, "background"},
		{"Stop", `{"background_tasks":["shell"]}`, "background"},
		{"Stop", `{"background_tasks":[],"session_crons":[{"id":"cron-001","schedule":"0 9 * * 1-5"}]}`, "background"},
		{"Stop", `{"background_tasks":[{"type":"shell"}],"session_crons":[{"id":"cron-001"}]}`, "background"},
		// A Stop that says nothing of either is still the end of a turn.
		{"Stop", `{}`, "done"},
		{"Stop", `{"background_tasks":null,"session_crons":null}`, "done"},
		{"StopFailure", `{"error":"rate_limit"}`, "error"},
		{"Interrupt", `{"source":"user","reason":"stop"}`, "ready"},
		{"PermissionRequest", `{"tool_name":"Bash","tool_input":{"command":"true"}}`, "permission"},
		// Asked without a PermissionRequest: a sandboxed command's way to the
		// network, and what a server of MCP wants filled in or opened.
		{"Notification", `{"notification_type":"permission_prompt","message":"Claude needs your permission"}`, "permission"},
		{"Notification", `{"notification_type":"elicitation_dialog"}`, "question"},
		{"Notification", `{"notification_type":"elicitation_url_dialog"}`, "question"},
		{"PreToolUse", question, "question"},
		{"PostToolUse", question, "working"},
	} {
		p.set(featureAI.MarkState, "before 1")
		from := time.Now()
		p.event(tc.event, tc.stdin)
		if word, at := p.state(); word != tc.want || at.Before(from.Add(-tick)) || at.After(time.Now()) {
			t.Errorf("%s %s: state is %q since %v, want %q since it ran at %v", tc.event, tc.stdin, word, at, tc.want, from)
		}
	}
}

// Claude Code asks a permission hook about AskUserQuestion as well, and six
// seconds later says that a permission is wanted. The question is already
// written down (PreToolUse), and it is not an approval — not even once somebody
// has moved about in it.
func TestSessionEvent_AQuestionIsNotAPermission(t *testing.T) {
	p := newHookPane(t)
	for _, key := range []string{"", "105"} {
		p.set(featureAI.MarkState, "question 100")
		p.typed(key)
		p.event("PermissionRequest", `{"tool_name":"AskUserQuestion","tool_input":{}}`)
		p.event("Notification", `{"notification_type":"permission_prompt"}`)
		if got := p.mark(featureAI.MarkState); got != "question 100" {
			t.Errorf("state is %q with a key at %q, want the question left as it was", got, key)
		}
	}
}

// What else Claude Code sends a notification about is no state of the session's:
// a minute without a prompt least of all, which comes after every turn.
func TestSessionEvent_OtherNotificationsSayNothing(t *testing.T) {
	p := newHookPane(t)
	for _, stdin := range []string{`{"notification_type":"idle_prompt"}`, `{"notification_type":"auth_success"}`, `{"notification_type":"agent_completed"}`, `{}`, `{"notification_type":7}`, `not json`} {
		p.set(featureAI.MarkState, "done 100")
		p.event("Notification", stdin)
		if got := p.mark(featureAI.MarkState); got != "done 100" {
			t.Errorf("%s: state is %q, want it left as it was", stdin, got)
		}
	}
}

// A dialog is on the screen before the hook that writes it down has got to its
// first line, and whoever waits for it answers within the second. By the time the
// hook has read its input, or on a busy machine has only started, that is over;
// so what it writes is when Claude Code ran it.
func TestSessionEvent_TheTimeIsWhenItWasStarted(t *testing.T) {
	p := newHookPane(t)
	hook := hookEnv{tmux: p.tmux, pane: p.id, own: t.TempDir()}.command("PermissionRequest")
	in, err := hook.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	before := time.Now()
	if err := hook.Start(); err != nil {
		t.Fatal(err)
	}
	after := time.Now()
	time.Sleep(1200 * time.Millisecond)
	if _, err := in.Write([]byte(`{"tool_name":"Bash"}`)); err != nil {
		t.Fatal(err)
	}
	_ = in.Close()
	if err := hook.Wait(); err != nil {
		t.Fatal(err)
	}
	if word, at := p.state(); word != "permission" || at.Before(before.Add(-tick)) || at.After(after.Add(tick)) {
		t.Errorf("%s since %v, want a permission since it was started, between %v and %v", word, at, before, after)
	}
}

const (
	asks      = `{"tool_name":"Bash"}`
	agentAsks = `{"tool_name":"Bash","agent_id":"a1b2c3"}`
	formAsks  = `{"notification_type":"elicitation_dialog"}`
	reminder  = `{"notification_type":"permission_prompt"}`

	withAgent = `{"background_tasks":[{"type":"subagent","status":"running"}]}`
	withShell = `{"background_tasks":[{"type":"shell","status":"running"}]}`
)

// Subagents ask one after the other, and the turn may end while they do, or
// another begin by itself. As long as nobody has answered the first, it is one
// wait: not a new one with each of them, which would be a message each, and not
// "at work", which would be none. Somebody who has typed since has answered; what
// comes then is new.
func TestTheNextRequestOfASubagentIsTheSameWait(t *testing.T) {
	p := newHookPane(t)
	for _, asker := range []string{featureAI.AskerAgent, ""} { // "" is that nobody said who asked
		for _, state := range []string{"permission 100.5", "question 100.5"} {
			for _, tc := range []struct{ key, event, stdin, want string }{
				{"", "PermissionRequest", agentAsks, ""}, // "" is the state as it was
				{"", "PermissionRequest", asks, ""},
				{"", "Notification", reminder, ""},
				{"", "Stop", withAgent, ""},
				{"", "UserPromptSubmit", `{}`, ""},
				{"99", "PermissionRequest", agentAsks, ""},
				{"100.499", "PermissionRequest", agentAsks, ""}, // the key that brought it about
				{"100.501", "PermissionRequest", agentAsks, "permission"},
				{"101", "PermissionRequest", asks, "permission"},
				{"101", "Stop", withAgent, "background"},
				{"101", "Stop", withShell, "shells"},
				{"101", "UserPromptSubmit", `{}`, "working"},
				// The end of everything is no wait any more, whoever ended it.
				{"", "Stop", `{"background_tasks":[]}`, "done"},
				{"", "StopFailure", `{}`, "error"},
				{"", "Interrupt", `{}`, "ready"},
				{"", "PreToolUse", `{"tool_name":"AskUserQuestion"}`, "question"},
				{"", "PostToolUse", `{"tool_name":"AskUserQuestion"}`, "working"},
			} {
				p.set(featureAI.MarkState, state)
				p.set(featureAI.MarkAsker, asker)
				p.set(featureAI.MarkTurn, "80")
				p.typed(tc.key)
				p.event(tc.event, tc.stdin)
				got, turn := p.mark(featureAI.MarkState), p.mark(featureAI.MarkTurn)
				if tc.want == "" && (got != state || turn != "80") {
					t.Errorf("%s by %q, a key at %q, then %s %s: %q and a turn since %s, want both left as they were", state, asker, tc.key, tc.event, tc.stdin, got, turn)
				}
				if word, _, _ := strings.Cut(got, " "); tc.want != "" && (word != tc.want || got == state) {
					t.Errorf("%s by %q, a key at %q, then %s %s: %q, want %s, and since now", state, asker, tc.key, tc.event, tc.stdin, got, tc.want)
				}
			}
		}
	}
}

// What the conversation itself asks holds it up. So when it goes on, that has
// been answered: by a tap on the screen, in another app, or by a key that the
// panel took for part of a text. Its next question is a new one, and somebody is
// told of it; and with its turn over it does not wait for an approval any more,
// whatever still runs behind it.
func TestWhatTheConversationAsksIsAnsweredWhenItGoesOn(t *testing.T) {
	p := newHookPane(t)
	for _, tc := range []struct{ asked, stdin, event, then, want string }{
		{"PermissionRequest", asks, "PermissionRequest", asks, "permission"},
		{"PermissionRequest", asks, "Stop", withShell, "shells"},
		{"PermissionRequest", asks, "Stop", withAgent, "background"},
		{"PermissionRequest", asks, "UserPromptSubmit", `{}`, "working"},
		{"PreToolUse", `{"tool_name":"AskUserQuestion"}`, "PermissionRequest", asks, "permission"},
		{"PreToolUse", `{"tool_name":"AskUserQuestion"}`, "Stop", withAgent, "background"},
	} {
		p.event(tc.asked, tc.stdin)
		before := p.mark(featureAI.MarkState)
		p.event(tc.event, tc.then)
		if got := p.mark(featureAI.MarkState); got == before || !strings.HasPrefix(got, tc.want+" ") {
			t.Errorf("%s, then %s %s: %q after %q, want %s, and since now", tc.asked, tc.event, tc.then, got, before, tc.want)
		}
	}
}

// Who has asked, as the events say it, and what that makes of the end of a turn.
func TestSessionEvent_WhoAsked(t *testing.T) {
	type step struct{ event, stdin, key string }
	p := newHookPane(t)
	for _, tc := range []struct {
		what  string
		steps []step
		end   string // the Stop
		want  string // "" is the first wait there was
	}{
		{"a subagent, which waits on", []step{{"PermissionRequest", agentAsks, ""}}, withAgent, ""},
		{"a subagent that is not there any more", []step{{"PermissionRequest", agentAsks, ""}}, withShell, "shells"},
		// A dialog holds the conversation up, and nothing its subagents do.
		{"a subagent, on top of the conversation", []step{{"PermissionRequest", asks, ""}, {"PermissionRequest", agentAsks, ""}}, withAgent, ""},
		{"the conversation, on top of a subagent", []step{{"PermissionRequest", agentAsks, ""}, {"PermissionRequest", asks, ""}}, withAgent, ""},
		{"a subagent that is a copy of the conversation", []step{{"PreToolUse", `{"tool_name":"AskUserQuestion","agent_id":"a1"}`, ""}}, withAgent, ""},
		// A command in the sandbox that asks for the network, or a form: it does not
		// say whose it is, and a shell left behind may well be the one that waits.
		{"nobody knows who, with a shell", []step{{"Notification", reminder, ""}}, withShell, ""},
		{"nobody knows who, with a subagent", []step{{"Notification", reminder, ""}}, withAgent, ""},
		{"a form, on top of an approval that was given", []step{{"PermissionRequest", asks, ""}, {"Notification", formAsks, "+"}}, withAgent, ""},
		// Somebody has moved about in the conversation's own dialog and left it.
		{"the conversation, reminded of", []step{{"PermissionRequest", asks, ""}, {"Notification", reminder, "+"}}, withShell, "shells"},
	} {
		p.run("set-option", "-p", "-u", "-t", p.id, featureAI.MarkState)
		p.typed("")
		wait := ""
		for _, st := range tc.steps {
			if st.key != "" { // after the wait there is
				p.typed(featureAI.Stamp(time.Now()))
				time.Sleep(20 * time.Millisecond) // a hook knows when it was started to a hundredth of a second, rounded down
				wait = ""
			}
			p.event(st.event, st.stdin)
			if wait == "" {
				wait = p.mark(featureAI.MarkState)
			}
		}
		p.event("Stop", tc.end)
		got := p.mark(featureAI.MarkState)
		if tc.want == "" && got != wait {
			t.Errorf("%s: %q after the end of the turn, want it to wait on: %q", tc.what, got, wait)
		}
		if tc.want != "" && !strings.HasPrefix(got, tc.want+" ") {
			t.Errorf("%s: %q after the end of the turn, want %s", tc.what, got, tc.want)
		}
	}
}

// Two subagents work behind a session. One asks for an approval, and somebody
// opens the session, looks at it and leaves. The other is done and reports back,
// for which Claude Code sends itself a prompt, and that turn ends: the first still
// waits, since when it did, and that is what the list and the messages say. Once
// it has been answered, a prompt of that kind goes on with the same work, and one
// that somebody types is new.
func TestASubagentsApprovalOutlastsTheOthersReport(t *testing.T) {
	p := newHookPane(t)
	p.event("UserPromptSubmit", `{"prompt":"a morning's work"}`)
	turn := p.mark(featureAI.MarkTurn)
	p.event("Stop", withAgent)
	p.event("PermissionRequest", agentAsks)
	p.event("Notification", reminder)
	asked := p.mark(featureAI.MarkState)
	if !strings.HasPrefix(asked, "permission ") {
		t.Fatalf("a subagent asks, and the state is %q", asked)
	}
	looks := startPane(t, filepath.Join(t.TempDir(), "s"), "tmux", "-f", "/dev/null", "-S", p.sock, "attach-session")
	waitUntil(t, "nobody attached", func() bool { return p.run("list-clients") != "" })
	looks.run("kill-server")
	if ago := time.Since(p.touched()); ago > typedWithin {
		t.Fatalf("fixture: to tmux the session was last touched %v ago, want just now", ago)
	}
	for _, ev := range []struct{ name, stdin string }{{"UserPromptSubmit", `{"prompt":"<task-notification>"}`}, {"Stop", withAgent}} {
		p.event(ev.name, ev.stdin)
		if state, since := p.mark(featureAI.MarkState), p.mark(featureAI.MarkTurn); state != asked || since != turn {
			t.Errorf("after %s of the other's report: %q and work since %s, want %q and %s", ev.name, state, since, asked, turn)
		}
	}

	p.typed(featureAI.Stamp(time.Now()))
	if since := p.promptAt(p.touched().Add(typedWithin + time.Second)); since != "80" {
		t.Errorf("answered, and then the next report: work since %s, want the 80 it had: the same goes on", since)
	}
}

// touched is when tmux last saw anybody at the pane's session.
func (p hookPane) touched() time.Time {
	p.t.Helper()
	at, err := strconv.ParseInt(p.run("display-message", "-p", "-t", p.id, "#{session_activity}"), 10, 64)
	if err != nil {
		p.t.Fatal(err)
	}
	return time.Unix(at, 0)
}

// promptAt is what a prompt that comes at the given time makes of the marks:
// the turn it finds is one from before.
func (p hookPane) promptAt(now time.Time) (turn string) {
	p.t.Helper()
	i := slices.IndexFunc(featureAI.ClaudeEvents, func(ev featureAI.ClaudeEvent) bool { return ev.Name == "UserPromptSubmit" })
	p.set(featureAI.MarkTurn, "80")
	p.run(sessionEventMarks(featureAI.ClaudeEvents[i], sessionEventInput{}, p.id, "", now)...)
	if got, want := p.mark(featureAI.MarkState), "working "+featureAI.Stamp(now); got != want {
		p.t.Errorf("a prompt at %d: state is %q, want %q", now.Unix(), got, want)
	}
	return p.mark(featureAI.MarkTurn)
}

// The turn starts with the prompt and lasts until the work does. A prompt that
// comes while Claude Code is still at work goes on with it, and so does the one
// it sends itself when what it left running has ended. What somebody types
// while a dev server runs behind the session is new work, or every small thing
// asked for in the afternoon would have worked since the morning.
func TestSessionEvent_ATurnStartsOnceForOneStretchOfWork(t *testing.T) {
	p := newHookPane(t)
	for _, tc := range []struct {
		before    string
		untouched time.Duration // when the prompt came, nobody had touched the session for this long
		fresh     bool
	}{
		{"", time.Hour, true},
		{"ready 90", time.Hour, true},
		{"done 90", time.Hour, true},
		{"error 90", time.Hour, true},
		// A subagent's, which has been answered: it is one with what is behind it.
		{"permission 90", typedWithin + time.Second, false},
		{"permission 90", typedWithin, true},
		{"question 90", typedWithin + time.Second, false},
		{"working 90", time.Hour, false},
		{"working 90", 0, false},
		{"background 90", time.Hour, false},
		{"background 90", typedWithin + time.Second, false},
		{"background 90", typedWithin, true},
		{"background 90", 0, true},
		{"shells 90", typedWithin + time.Second, false},
		{"shells 90", typedWithin, true},
	} {
		p.run("set-option", "-p", "-u", "-t", p.id, featureAI.MarkState)
		if tc.before != "" {
			p.set(featureAI.MarkState, tc.before)
		}
		p.typed("95")
		now := p.touched().Add(tc.untouched)
		turn := p.promptAt(now)
		if want := strconv.FormatInt(now.Unix(), 10); tc.fresh && turn != want {
			t.Errorf("after %q, untouched for %v: the turn started at %q, want when the prompt came (%s)", tc.before, tc.untouched, turn, want)
		}
		if !tc.fresh && turn != "80" {
			t.Errorf("after %q, untouched for %v: the turn started at %q, want the 80 it had: the same work goes on", tc.before, tc.untouched, turn)
		}
	}
}

// Who has touched the session is tmux's to say: somebody who types does, and
// neither what a program sends to the pane nor what is drawn there.
func TestSessionEvent_OnlySomebodyWhoTypesStartsNewWork(t *testing.T) {
	p := newHookPane(t)
	// Another tmux plays the terminal: what is sent to it arrives here as keys.
	somebody := startPane(t, filepath.Join(t.TempDir(), "s"), "tmux", "-f", "/dev/null", "-S", p.sock, "attach-session")
	screen := func() string { return p.run("capture-pane", "-p", "-t", p.id) }
	waitUntil(t, "nobody attached", func() bool { return p.run("list-clients") != "" })
	time.Sleep(500 * time.Millisecond) // the terminal answers what tmux asks of a new one
	before := p.touched()
	later := before.Add(typedWithin + time.Second) // of a session nobody touches from here on

	time.Sleep(1100 * time.Millisecond) // tmux's clock is in seconds
	p.run("send-keys", "-t", p.id, "sent by a program", "Enter")
	waitUntil(t, "the pane draws nothing", func() bool { return strings.Contains(screen(), "sent by a program") })
	p.set(featureAI.MarkState, "background 90")
	if turn := p.promptAt(later); turn != "80" {
		t.Errorf("nobody typed: the turn started at %q, want the 80 it had", turn)
	}

	somebody.run("send-keys", "-t", somebody.id, "typed", "Enter")
	waitUntil(t, "the keys did not arrive", func() bool { return strings.Contains(screen(), "typed") })
	p.set(featureAI.MarkState, "background 90")
	if turn := p.promptAt(later); turn == "80" {
		t.Error("somebody typed the prompt, and it still counts from before")
	}

	// The same through the command, as Claude Code runs it.
	p.set(featureAI.MarkState, "background 90")
	p.set(featureAI.MarkTurn, "80")
	p.event("UserPromptSubmit", `{"prompt":"a small thing"}`)
	if state, turn := p.mark(featureAI.MarkState), p.mark(featureAI.MarkTurn); state != "working "+turn {
		t.Errorf("state %q, turn %q: want both from when the prompt came", state, turn)
	}
}

// A tool that is killed takes nothing back, so whose word it is goes with the
// word: the program in the pane, not the shell between it and its hook, nor the
// hook. Claude Code runs one in a session of its own, without a terminal, and
// before 2.1.139 did so in the one it is in itself.
func TestSessionEvent_SaysWhoseWordItIs(t *testing.T) {
	hook := "SFPANEL_TEST_AS_COMMAND=1 SFPANEL_PORT=0 '" + os.Args[0] + "' '-test.run=^TestSessionEventHelper$' -- session-event Stop >/dev/null 2>&1 || :"
	for what, run := range map[string]string{
		"a hook in a session of its own": `setsid -w sh -c "$1" </dev/null; exec cat`,
		"a hook in the tool's session":   `sh -c "$1" </dev/null; exec cat`,
	} {
		p := startPane(t, filepath.Join(t.TempDir(), "s"), "sh", "-c", run, "tool", hook)
		for deadline := time.Now().Add(20 * time.Second); p.mark(featureAI.MarkState) == ""; time.Sleep(50 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("%s wrote nothing", what)
			}
		}
		tool := p.run("display-message", "-p", "-t", p.id, "#{pane_pid}")
		number, start, _ := strings.Cut(p.mark(featureAI.MarkPID), " ")
		if ticks, err := strconv.ParseInt(start, 10, 64); number != tool || err != nil || ticks <= 0 {
			t.Errorf("%s: %s is %q, want %s, which is the tool, and when it started", what, featureAI.MarkPID, number+" "+start, tool)
		}
	}
}

// The tool is gone: what it said last must not be read as the state of the
// shell it leaves behind, or of a run started there by hand.
func TestSessionEvent_SessionEndTakesTheMarksAway(t *testing.T) {
	p := newHookPane(t)
	onThePane := []string{featureAI.MarkState, featureAI.MarkTurn, featureAI.MarkPID, featureAI.MarkAsker, featureAI.MarkBell}
	for _, option := range onThePane {
		p.set(option, "1")
	}
	p.run("set-option", "-t", p.id, featureAI.MarkSeen, "1")
	p.typed("1")
	p.event("SessionEnd", `{"reason":"prompt_input_exit"}`)
	for _, option := range onThePane {
		if got := p.mark(option); got != "" {
			t.Errorf("%s is still %q", option, got)
		}
	}
	for _, option := range []string{featureAI.MarkSeen, featureAI.MarkKey} {
		if got := p.run("show-options", "-qv", "-t", p.id, option); got != "" {
			t.Errorf("%s is still %q", option, got)
		}
	}
}

// Nothing that goes wrong may reach the session: no output, exit 0, and
// everything Claude Code writes is read (hookEnv.run asserts all three).
func TestSessionEvent_FailsInSilence(t *testing.T) {
	p := newHookPane(t)
	garbage := bytes.Repeat([]byte("{not json\x00\xff"), 5<<20/11)

	p.set(featureAI.MarkState, "before 1")
	hookEnv{}.run(t, garbage, "Stop") // outside tmux
	hookEnv{tmux: p.tmux}.run(t, garbage, "Stop")
	hookEnv{tmux: p.tmux, pane: p.id + "; kill-server"}.run(t, garbage, "UserPromptSubmit")
	hookEnv{tmux: filepath.Join(t.TempDir(), "gone") + ",1,0", pane: "%0"}.run(t, garbage, "Stop")
	left := newHookPane(t)
	left.run("kill-server") // the socket stays behind
	hookEnv{tmux: left.tmux, pane: left.id}.run(t, garbage, "Stop")
	hookEnv{tmux: p.tmux, pane: p.id}.run(t, garbage, "NoSuchEvent")
	hookEnv{tmux: p.tmux, pane: p.id}.run(t, garbage)
	if got := p.mark(featureAI.MarkState); got != "before 1" {
		t.Errorf("state is %q: a hook that could not know wrote something", got)
	}
	// The event itself is known from its name, whatever came with it.
	hookEnv{tmux: p.tmux, pane: p.id}.run(t, garbage, "Stop")
	if got := p.mark(featureAI.MarkState); !strings.HasPrefix(got, "done ") {
		t.Errorf("state is %q after a Stop with unreadable input, want done", got)
	}
}

// A pane id without a server is not a pane of the panel's: tmux would take it
// for one on the account's own default server, where %0 is the operator's shell.
func TestSessionEvent_LeavesTheAccountsOwnTmuxAlone(t *testing.T) {
	own := t.TempDir()
	sock := filepath.Join(own, "tmux-"+strconv.Itoa(os.Getuid()), "default")
	if err := os.Mkdir(filepath.Dir(sock), 0o700); err != nil {
		t.Fatal(err)
	}
	p := startPane(t, sock, "cat")
	reach := exec.Command("tmux", "has-session")
	reach.Env = append(os.Environ(), "TMUX=", "TMUX_TMPDIR="+own)
	if out, err := reach.CombinedOutput(); err != nil {
		t.Fatalf("fixture: this is not where tmux looks for its default server: %v: %s", err, out)
	}
	hookEnv{pane: p.id, own: own}.run(t, []byte(`{}`), "Stop")
	if got := p.mark(featureAI.MarkState); got != "" {
		t.Errorf("the hook wrote %q into a tmux that is not the panel's", got)
	}
}

// Claude Code waits for the hook. A tmux server that takes the connection and
// never answers — an old one, after tmux was upgraded under it — may hold a
// session up for the hook's own three seconds, not for as long as it hangs.
func TestSessionEvent_AServerThatDoesNotAnswerIsLeftAlone(t *testing.T) {
	needTmux(t)
	sock := filepath.Join(t.TempDir(), "mute")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	start := time.Now()
	hookEnv{tmux: sock + ",1,0", pane: "%0"}.run(t, []byte(`{}`), "Stop")
	// The rest is for a loaded machine to start the test binary in.
	if took := time.Since(start); took < 2*time.Second || took > 8*time.Second {
		t.Errorf("took %v, want the hook's own limit of 3 s", took)
	}
}

// What the operator asked and what Claude answered pass through the hook's
// input. None of it may stay anywhere the panel — or another program of the
// account — could read it back.
func TestSessionEvent_NothingOfTheConversationIsKept(t *testing.T) {
	p := newHookPane(t)
	const canary = "canary-7f3a"
	for _, ev := range featureAI.ClaudeEvents {
		p.event(ev.Name, fmt.Sprintf(`{"prompt":%q,"last_assistant_message":%q,"error_details":%q,"message":%q,"title":%q,"notification_type":"permission_prompt",
			"tool_name":"Bash","tool_input":{"command":%q},"background_tasks":[{"type":"shell","command":%q,"description":%q}],"session_crons":[{"prompt":%q}]}`,
			canary, canary, canary, canary, canary, canary, canary, canary, canary))
		for _, scope := range [][]string{{"-s"}, {"-g"}, {"-gw"}, {"-t", p.id}, {"-w", "-t", p.id}, {"-p", "-t", p.id}} {
			if got := p.run(append([]string{"show-options"}, scope...)...); strings.Contains(got, canary) {
				t.Errorf("%s left the conversation in tmux's options %v: %s", ev.Name, scope, got)
			}
		}
		for _, scope := range []string{"-g", "-t"} {
			args := []string{"show-environment", scope}
			if scope == "-t" {
				args = append(args, p.id)
			}
			if got := p.run(args...); strings.Contains(got, canary) {
				t.Errorf("%s left the conversation in tmux's environment: %s", ev.Name, got)
			}
		}
	}
}
