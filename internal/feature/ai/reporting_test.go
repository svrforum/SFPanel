package ai

import (
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	osExec "os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/svrforum/SFPanel/internal/common/exec"
)

// claudeHost is a root panel whose binary everyone may run, on a host where
// every account's login shell finds Claude Code at the given version — already
// asked, as it is once the page has loaded. The panel binary is /bin/sh: a path
// that is there and open to everyone on any host these tests run on.
func claudeHost(t *testing.T, m *exec.MockCommander, version string) *Handler {
	t.Helper()
	h := newTestHandler(t, m)
	h.DB = openTestDB(t)
	h.exe = "/bin/sh"
	for _, a := range h.accounts() {
		h.toolMemo[a.Name+"\x00"+ToolClaude] = toolMemoEntry{installed: version != "", version: version, path: "/usr/bin/claude", at: testNow}
	}
	return h
}

func hooksPath(h *Handler) string { return filepath.Join(h.socketRoot, "claude-hooks.json") }

type hookFile struct {
	Hooks map[string][]struct {
		Matcher string           `json:"matcher"`
		Hooks   []map[string]any `json:"hooks"`
	} `json:"hooks"`
}

func readHookFile(t *testing.T, path string) hookFile {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var f hookFile
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatalf("%s: %v: %s", path, err, raw)
	}
	return f
}

// Claude Code opens a dialog and waits for a key when a settings file names an
// event it does not know, so what the file lists is a contract with the oldest
// version it is handed to: exactly these.
func TestClaudeHooks_AreTheEventsTheVersionKnows(t *testing.T) {
	want := map[string]string{ // event → matcher
		"SessionStart":      "startup|resume|clear|fork", // not compact: that one fires in the middle of a turn
		"UserPromptSubmit":  "",
		"Stop":              "",
		"StopFailure":       "",
		"Interrupt":         "",
		"PermissionRequest": "",
		"Notification":      "permission_prompt|elicitation_dialog|elicitation_url_dialog",
		"PreToolUse":        "AskUserQuestion",
		"PostToolUse":       "AskUserQuestion",
		"SessionEnd":        "",
	}
	for _, version := range []string{"2.1.335 (Claude Code)", "2.1.358 (Claude Code)", "2.2.0 (Claude Code)", "3.0.1"} {
		h := claudeHost(t, tmuxMock(""), version)
		alice, _ := h.resolveAccount("alice")
		if err := h.ensureSocketDir(alice); err != nil {
			t.Fatal(err)
		}
		path, err := h.claudeHooks(alice, LaunchOptions{})
		if err != nil {
			t.Fatalf("%s: left out: %v", version, err)
		}
		if path != hooksPath(h) {
			t.Errorf("%s: handed %s, want %s", version, path, hooksPath(h))
		}
		events := map[string]string{}
		for name, groups := range readHookFile(t, path).Hooks {
			if len(groups) != 1 || len(groups[0].Hooks) != 1 {
				t.Fatalf("%s: %s runs %d groups, want one hook", version, name, len(groups))
			}
			events[name] = groups[0].Matcher
			hook := groups[0].Hooks[0]
			if hook["type"] != "command" || hook["timeout"] != float64(5) || len(hook) != 3 {
				t.Errorf("%s: %s = %v, want a command with a 5 s timeout and nothing else — two async hooks may land in either order", version, name, hook)
			}
			if got, want := hook["command"], "SFPANEL_PORT=0 '/bin/sh' session-event "+name+" >/dev/null 2>&1 || :"; got != want {
				t.Errorf("%s: %s runs %q, want %q", version, name, got, want)
			}
		}
		if !maps.Equal(events, want) {
			t.Errorf("%s: events %v, want exactly %v", version, events, want)
		}
	}
}

// The account opens the file, so it is 0644 whatever the panel's umask, and
// Claude Code will not start on a file that is missing or cut short: it is put
// right before each use, and never written in place.
func TestClaudeHooks_FileIsReadableAndPutRightBeforeEachUse(t *testing.T) {
	h := claudeHost(t, tmuxMock(""), "2.1.340 (Claude Code)")
	alice, _ := h.resolveAccount("alice")
	if err := h.ensureSocketDir(alice); err != nil {
		t.Fatal(err)
	}
	use := func(what string) os.FileInfo {
		t.Helper()
		path, err := h.claudeHooks(alice, LaunchOptions{})
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		if len(readHookFile(t, path).Hooks) != 10 {
			t.Errorf("%s: the file does not hold the hooks", what)
		}
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o644 {
			t.Errorf("%s: mode %v, want 0644", what, info.Mode().Perm())
		}
		return info
	}
	first := use("the first use")
	if again := use("a second use"); !os.SameFile(first, again) {
		t.Error("a file that is as it should be was replaced: a tool that starts right then reads it")
	}
	path := hooksPath(h)
	for what, spoil := range map[string]func() error{
		"a file that is gone":      func() error { return os.Remove(path) },
		"a file that is cut short": func() error { return os.WriteFile(path, []byte(`{"hooks":`), 0o644) },
		"a file nobody can read":   func() error { return os.Chmod(path, 0o600) },
	} {
		if err := spoil(); err != nil {
			t.Fatal(err)
		}
		use(what)
	}
	left, _ := os.ReadDir(h.socketRoot)
	for _, e := range left {
		if e.Name() != "claude-hooks.json" && e.Name() != "1000" {
			t.Errorf("%s was left beside the sockets", e.Name())
		}
	}
	// It is no account's: the list of accounts with sockets is unchanged.
	if got := h.socketAccounts(); len(got) != 1 || got[0].Name != "alice" {
		t.Errorf("accounts with a socket directory = %+v, want alice alone", got)
	}
}

// The hook command as Claude Code runs it, through sh: the guard for a panel
// binary that does not know the word yet is in its environment, the event is
// its argument, and whatever it does — refuse, print, exit 2, not exist — is
// exit 0 and silence to Claude Code, which reads exit 2 as "do not stop".
func TestClaudeHooks_TheCommandNeverReachesTheSession(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "it's a panel")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	bin, seen := filepath.Join(dir, "sfpanel"), filepath.Join(dir, "seen")
	h := claudeHost(t, tmuxMock(""), "2.1.340 (Claude Code)")
	h.exe = bin
	if err := h.ensureSocketDir(h.panel); err != nil {
		t.Fatal(err)
	}
	path, err := h.claudeHooks(h.panel, LaunchOptions{})
	if err != nil {
		t.Fatal(err)
	}
	command := readHookFile(t, path).Hooks["Stop"][0].Hooks[0]["command"].(string)
	run := func(what string) {
		t.Helper()
		out, err := osExec.Command("sh", "-c", command).CombinedOutput()
		if err != nil || len(out) > 0 {
			t.Errorf("%s: %v, output %q; want exit 0 and nothing", what, err, out)
		}
	}
	run("a binary that is not there")
	script := "#!/bin/sh\nprintf '%s|%s' \"$SFPANEL_PORT\" \"$*\" > \"$(dirname \"$0\")/seen\"\necho loud; echo louder >&2; exit 2\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	run("a binary that prints and exits 2")
	if got, _ := os.ReadFile(seen); string(got) != "0|session-event Stop" {
		t.Errorf("the binary saw %q, want SFPANEL_PORT=0 and the event", got)
	}
}

// Each reason a session starts without the hooks, by the reason: started
// anyway, and guessed at as before.
func TestHooksAreLeftOut(t *testing.T) {
	const current = "2.1.358 (Claude Code)"
	for name, tc := range map[string]struct {
		version string
		launch  LaunchOptions
		change  func(h *Handler)
		reason  string
	}{
		// From 2.1.335 there is an event for Esc: before it an approval that was
		// declined with Esc would wait for ever.
		"BeforeTheEventsWereThere": {version: "2.1.334 (Claude Code)", reason: "2.1.334"},
		"WithoutAVersion":          {version: "", reason: "version"},
		"WithAVersionThatIsNone":   {version: "unknown", reason: "version"},
		"WhenTheOptionsBringSettings": {version: current, launch: LaunchOptions{Extra: []string{"--verbose", "--settings", "/etc/mine.json"}},
			reason: "--settings"},
		"WhenTheOptionsBringSettingsInOneWord": {version: current, launch: LaunchOptions{Extra: []string{"--settings=/etc/mine.json"}},
			reason: "--settings"},
		"WhenThePanelDoesNotKnowItsOwnPath": {version: current, change: func(h *Handler) { h.exe = "" }, reason: "path"},
		"WhenTheBinaryIsNotTheAccountsToRun": {version: current, change: func(h *Handler) {
			h.exe = filepath.Join(t.TempDir(), "sfpanel")
			_ = os.WriteFile(h.exe, nil, 0o700)
			_ = os.Chmod(filepath.Dir(h.exe), 0o755)
		}, reason: "may not run"},
		"WhenTheFileCannotBeWritten": {version: current, change: func(h *Handler) { h.socketRoot = filepath.Join(h.socketRoot, "nowhere") }, reason: "nowhere"},
	} {
		t.Run(name, func(t *testing.T) {
			h := claudeHost(t, tmuxMock(""), tc.version)
			alice, _ := h.resolveAccount("alice")
			if err := h.ensureSocketDir(alice); err != nil {
				t.Fatal(err)
			}
			if tc.change != nil {
				tc.change(h)
			}
			path, err := h.claudeHooks(alice, tc.launch)
			if err == nil {
				t.Fatalf("handed %s", path)
			}
			if !strings.Contains(err.Error(), tc.reason) {
				t.Errorf("left out because %q, want the reason to name %q", err, tc.reason)
			}
			if got := h.reportArgv(alice, ToolClaude, tc.launch); len(got) != 0 {
				t.Errorf("the tool still gets %q", got)
			}
		})
	}
}

// A binary the account cannot reach, by where the way is shut: the file, or
// any directory above it. The panel's own account runs it whatever its mode.
func TestHooksAreLeftOut_WhenAnyDirectoryOnTheWayIsShut(t *testing.T) {
	root := t.TempDir()
	// The testing package shuts the directory above to other accounts. What is
	// above that is not the test's to open, and a case refused for it would say
	// nothing.
	if err := os.Chmod(filepath.Dir(root), 0o755); err != nil {
		t.Fatal(err)
	}
	for p := root; p != "/"; p = filepath.Dir(p) {
		if info, err := os.Stat(p); err != nil || info.Mode().Perm()&0o001 == 0 {
			t.Skipf("%s is not open to other accounts here", p)
		}
	}
	bin := filepath.Join(root, "opt", "bin", "sfpanel")
	if err := os.MkdirAll(filepath.Dir(bin), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bin, nil, 0o755); err != nil {
		t.Fatal(err)
	}
	if !openToEveryone(bin) {
		t.Fatalf("%s: every step is open and it is refused", bin)
	}
	for _, shut := range []string{bin, filepath.Dir(bin), filepath.Dir(filepath.Dir(bin))} {
		if err := os.Chmod(shut, 0o750); err != nil {
			t.Fatal(err)
		}
		if openToEveryone(bin) {
			t.Errorf("%s is shut to other accounts and the binary passed", shut)
		}
		h := claudeHost(t, tmuxMock(""), "2.1.358 (Claude Code)")
		h.exe = bin
		if err := h.ensureSocketDir(h.panel); err != nil {
			t.Fatal(err)
		}
		if _, err := h.claudeHooks(h.panel, LaunchOptions{}); err != nil {
			t.Errorf("%s shut: the panel's own account was refused its own binary: %v", shut, err)
		}
		if err := os.Chmod(shut, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if openToEveryone(filepath.Join(root, "none")) || openToEveryone("sfpanel") {
		t.Error("a file that is not there, or has no full path, passed")
	}
}

// Create and restart both go through spawn; the hooks are two words of the
// tool's own, ahead of the operator's, and only Claude gets them.
func TestSpawn_CarriesTheHooks(t *testing.T) {
	m := noServerMock()
	h := claudeHost(t, m, "2.1.358 (Claude Code)")
	rec := call(t, h.CreateSession, http.MethodPost, `{"tool":"claude","cwd":"`+t.TempDir()+`","run_as":"alice","launch":{"continue":"last"}}`, "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("create: %s", rec.Body.String())
	}
	assertSpawnCarries(t, m, ToolClaude, []string{"--settings", hooksPath(h), "--continue"})
	if len(readHookFile(t, hooksPath(h)).Hooks) != 10 {
		t.Error("the file the tool was handed does not hold the hooks")
	}
	// The row keeps what the operator chose, never the panel's own words: they
	// belong to the binary and the version of the day it starts.
	rows, err := listSessionRows(h.DB)
	if err != nil || len(rows) != 1 || rows[0].Launch != `{"continue":"last"}` {
		t.Errorf("rows = %+v (%v), want the operator's choice alone", rows, err)
	}

	m = noServerMock()
	h.Cmd = m
	_ = setSessionEnded(h.DB, rows[0].ID, true)
	if rec := call(t, h.RestartSession, http.MethodPost, "", rows[0].ID, ""); rec.Code != http.StatusOK {
		t.Fatalf("restart: %s", rec.Body.String())
	}
	assertSpawnCarries(t, m, ToolClaude, []string{"--settings", hooksPath(h), "--continue"})

	for _, tool := range []string{ToolCodex, ToolGemini, ToolShell} {
		m = noServerMock()
		h.Cmd = m
		if rec := call(t, h.CreateSession, http.MethodPost, `{"tool":"`+tool+`","cwd":"`+t.TempDir()+`"}`, "", ""); rec.Code != http.StatusOK {
			t.Fatalf("%s: %s", tool, rec.Body.String())
		}
		for _, c := range m.Calls {
			if slices.Contains(c.Args, "--settings") {
				t.Errorf("%s was handed Claude's hooks: %q", tool, c.Args)
			}
		}
	}
}

// 다시 실행 types the same words into the pane's shell — the way out of
// "guessed" for a session from before the hooks. What the last run left on the
// pane is not the next one's, and a tmux server an older panel started records
// no bells yet: both are put right first, in one call.
func TestRerun_TypesTheHooksAndClearsTheMarks(t *testing.T) {
	for _, tc := range []struct{ tool, typed string }{
		{ToolClaude, "claude --settings %s"},
		{ToolCodex, "codex -c tui.alternate_screen=never -c tui.notifications=true -c tui.notification_method=bel -c tui.notification_condition=always"},
		{ToolGemini, "gemini"},
	} {
		m := tmuxMock("aaaaaaaaaaaa\t1\tbash\t0\t1789348400\t0")
		h := claudeHost(t, m, "2.1.358 (Claude Code)")
		if err := h.ensureSocketDir(h.panel); err != nil {
			t.Fatal(err)
		}
		_ = insertSession(h.DB, sessionRow{ID: "aaaaaaaaaaaa", Tool: tc.tool, Title: "a", RunAs: "root", CWD: "/"})
		if rec := call(t, h.RerunSession, http.MethodPost, "", "aaaaaaaaaaaa", ""); rec.Code != http.StatusOK {
			t.Fatalf("%s: rerun: %s", tc.tool, rec.Body.String())
		}
		last := m.Calls[len(m.Calls)-1]
		i := slices.Index(last.Args, "send-keys")
		if want := strings.Replace(tc.typed, "%s", hooksPath(h), 1); i < 0 || len(last.Args) != i+5 || last.Args[i+3] != want {
			t.Fatalf("%s: typed %q, want %q as one argument", tc.tool, last.Args, want)
		}
		before := strings.Join(m.Calls[len(m.Calls)-2].Args, " ")
		for _, want := range []string{
			"set-option -p -u -t aaaaaaaaaaaa @sfpanel_state",
			"set-option -p -u -t aaaaaaaaaaaa @sfpanel_turn",
			"set-option -p -u -t aaaaaaaaaaaa @sfpanel_pid",
			"set-option -p -u -t aaaaaaaaaaaa @sfpanel_bell",
			// Kept from here on, and empty: the old run's bell is not this one's.
			"set-option -p -t aaaaaaaaaaaa @sfpanel_bell 0",
			"set-option -u -t aaaaaaaaaaaa @sfpanel_seen",
			"set-hook -g alert-bell set-option -pF @sfpanel_bell '#{window_activity}'",
		} {
			if !strings.Contains(before, want) {
				t.Errorf("%s: before typing tmux was told %q, want %q in the one call", tc.tool, before, want)
			}
		}
	}
}

// The line is read by the pane's shell. The default path needs no quoting; a
// panel that is not root keeps the file under its state directory, and that is
// wherever its operator put it.
func TestRerun_QuotesAPathAShellWouldSplit(t *testing.T) {
	m := tmuxMock("aaaaaaaaaaaa\t1\tbash\t0\t1789348400\t0")
	h := claudeHost(t, m, "2.1.358 (Claude Code)")
	h.socketRoot = filepath.Join(t.TempDir(), "panel state; it's here")
	if err := h.ensureSocketDir(h.panel); err != nil {
		t.Fatal(err)
	}
	_ = insertSession(h.DB, sessionRow{ID: "aaaaaaaaaaaa", Tool: ToolClaude, Title: "a", RunAs: "root", CWD: "/"})
	if rec := call(t, h.RerunSession, http.MethodPost, "", "aaaaaaaaaaaa", ""); rec.Code != http.StatusOK {
		t.Fatalf("rerun: %s", rec.Body.String())
	}
	last := m.Calls[len(m.Calls)-1]
	line := last.Args[slices.Index(last.Args, "send-keys")+3]
	words, err := osExec.Command("sh", "-c", `claude() { printf '%s\n' "$@"; }; `+line).Output()
	if err != nil || string(words) != "--settings\n"+hooksPath(h)+"\n" {
		t.Errorf("a shell reads %q as the arguments %q (%v), want --settings and the path", line, words, err)
	}
}

// The version decides which file is safe to hand over, and it may have to be
// asked for: a restart after the panel's own restart, a session of an account
// the page never loaded. The account's login shell is asked, once; the network
// is not — a session may not wait for a download server.
func TestSpawn_FindsTheVersionItselfAndOffTheNetwork(t *testing.T) {
	asked := false
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { asked = true }))
	defer srv.Close()
	old := latestSources[ToolClaude]
	latestSources[ToolClaude] = srv.URL
	defer func() { latestSources[ToolClaude] = old }()

	m := noServerMock()
	probes := 0
	h := newTestHandler(t, m)
	h.DB = openTestDB(t)
	h.exe = "/bin/sh"
	h.Cmd = &argvCommander{MockCommander: m, answer: func(name string, args []string) *exec.MockResult {
		if name != "env" || !slices.Contains(args, probeScript) {
			return nil
		}
		probes++
		return &exec.MockResult{Output: "SFP\t/home/alice/.local/bin/claude\t2.1.340 (Claude Code)\n"}
	}}
	for i := 0; i < 2; i++ {
		if rec := call(t, h.CreateSession, http.MethodPost, `{"tool":"claude","cwd":"`+t.TempDir()+`","run_as":"alice"}`, "", ""); rec.Code != http.StatusOK {
			t.Fatalf("create: %s", rec.Body.String())
		}
	}
	assertSpawnCarries(t, m, ToolClaude, []string{"--settings", hooksPath(h)})
	if probes != 1 {
		t.Errorf("the login shell was asked %d times for two sessions, want once", probes)
	}
	if asked {
		t.Error("starting a session asked the download server for the latest version")
	}
	// The probe is the page's as well: the card needs no second one.
	stubLatest(t, ToolClaude, "2.1.270", http.StatusOK)
	alice, _ := h.resolveAccount("alice")
	if st := h.toolStatus(alice, ToolClaude); st.Version != "2.1.340 (Claude Code)" || probes != 1 {
		t.Errorf("status %+v after %d probes, want the answer the spawn already had", st, probes)
	}
}

// realTmux is a handler on a tmux server of the test's own, and its windows as
// the list reads them.
func realTmux(t *testing.T) (h *Handler, window func(id string) liveWindow) {
	t.Helper()
	if _, err := osExec.LookPath("tmux"); err != nil {
		t.Skip("tmux required")
	}
	h = newTestHandler(t, nil)
	h.Cmd = exec.NewCommander()
	// The home every shell on the server has, as the skeleton makes one: Debian's
	// /etc/profile resets PATH. A history would be written while it is cleaned up.
	h.panel.Home = t.TempDir()
	if err := os.WriteFile(filepath.Join(h.panel.Home, ".profile"), []byte("PATH=\"$HOME/.local/bin:$PATH\"\nunset HISTFILE\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(h.socketPath(h.panel)), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = h.tmux(h.panel, "kill-server") })
	return h, func(id string) liveWindow {
		t.Helper()
		out, err := h.tmux(h.panel, "list-windows", "-a", "-F", listWindowsFormat)
		if err != nil {
			t.Fatalf("list-windows: %v: %s", err, out)
		}
		w, ok := parseListWindows(out)[id]
		if !ok {
			t.Fatalf("no window for %s in %q", id, out)
		}
		return w
	}
}

func mustTmux(t *testing.T, h *Handler, args ...string) {
	t.Helper()
	if out, err := h.tmux(h.panel, args...); err != nil {
		t.Fatalf("tmux %q: %v: %s", args, err, out)
	}
}

// ringer is a program that rings the bell for every line it is sent. It ends
// as sed, since a pane whose command is a shell is one whose tool is gone.
const ringer = `stty -echo; exec sed -u 's/.*/\x07/'`

// startTool has the panel's own command start a session on the real tmux, with
// a script in the place of the tool.
func startTool(t *testing.T, h *Handler, id, tool, script string, launchArgv ...string) {
	t.Helper()
	bin := filepath.Join(h.panel.Home, ".local", "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, tool), []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	mustTmux(t, h, sessionCommands("screen-256color", id, "/", tool, "", h.panel, launchArgv)...)
}

// ring has the session's program ring, and waits for tmux to have written it
// down. Its clock is in seconds.
func ring(t *testing.T, h *Handler, window func(string) liveWindow, id, what string) liveWindow {
	t.Helper()
	before := window(id).BellAt
	time.Sleep(1100 * time.Millisecond)
	mustTmux(t, h, "send-keys", "-t", id, "x", "Enter")
	waitFor(t, func() bool { return window(id).BellAt.After(before) }, what+": the bell was not recorded")
	w := window(id)
	if d := time.Since(w.BellAt); d < 0 || d > 5*time.Second {
		t.Errorf("%s: recorded at %v, want now", what, w.BellAt)
	}
	return w
}

// A real tmux takes the bell hook in the panel's own options, and records the
// bell on the pane that rang whether or not somebody is attached — which
// window_bell_flag, the only sign before, does not.
func TestTheBellIsRecordedAttachedAndDetached(t *testing.T) {
	h, window := realTmux(t)
	const id = "aaaaaaaaaaaa"
	// The panel's chain up to new-session, with a program that rings on demand.
	argv := sessionCommands("screen-256color", id, "/", ToolShell, "", h.panel, nil)
	mustTmux(t, h, append(argv[:slices.Index(argv, "--")+1], "sh", "-c", ringer)...)
	if w := window(id); !w.BellAt.IsZero() || w.BellKept {
		t.Fatalf("a bell at %v before any rang", w.BellAt)
	}
	if w := ring(t, h, window, id, "detached"); w.Attached {
		t.Fatal("fixture: nobody was to be attached")
	}
	attachClient(t, h, id)
	waitFor(t, func() bool { return window(id).Attached }, "the client did not attach")
	ring(t, h, window, id, "attached")
}

// Whether a session tells its state is about what runs on its pane now: Claude
// Code that was handed the hooks does before its first event, a Codex that
// rings does, and so does one that 다시 실행 has typed there — not what somebody
// starts by hand when that has ended, whatever the pane was started with and
// whatever has rung there.
func TestReports_IsAboutWhatRunsThereNow(t *testing.T) {
	h, window := realTmux(t)
	h.now, h.DB, h.exe = time.Now, openTestDB(t), "/bin/sh"
	h.toolMemo[h.panel.Name+"\x00"+ToolClaude] = toolMemoEntry{installed: true, version: "2.1.358 (Claude Code)", at: time.Now()}
	if err := h.ensureSocketDir(h.panel); err != nil {
		t.Fatal(err)
	}
	row := func(id, tool string, launch LaunchOptions) {
		t.Helper()
		l, err := launch.Encode()
		if err != nil {
			t.Fatal(err)
		}
		if err := insertSession(h.DB, sessionRow{ID: id, Tool: tool, Title: id, RunAs: "root", CWD: "/", Launch: l}); err != nil {
			t.Fatal(err)
		}
	}
	reports := func(when, id string, want bool) {
		t.Helper()
		if s := listSessions(t, h)[id]; s.Reports != want {
			t.Errorf("%s: %+v, want reports %v", when, s, want)
		}
	}
	comesTo := func(id, command string) {
		t.Helper()
		waitFor(t, func() bool { return window(id).Command == command }, id+": the pane does not come to "+command)
	}
	types := func(id, command string, keys ...string) {
		t.Helper()
		mustTmux(t, h, append([]string{"send-keys", "-t", id}, keys...)...)
		comesTo(id, command)
	}
	const claude, codex, old, quiet = "aaaaaaaaaaaa", "bbbbbbbbbbbb", "cccccccccccc", "dddddddddddd"

	row(claude, ToolClaude, LaunchOptions{})
	startTool(t, h, claude, ToolClaude, "exec sed -u d", "--settings", hooksPath(h))
	comesTo(claude, "sed")
	reports("Claude Code before its first event", claude, true)
	types(claude, "bash", "C-d")
	reports("ended", claude, false)
	types(claude, "cat", "cat", "Enter")
	reports("the next one, by hand", claude, false)
	types(claude, "bash", "C-c")
	if rec := call(t, h.RerunSession, http.MethodPost, "", claude, ""); rec.Code != http.StatusOK {
		t.Fatalf("rerun: %s", rec.Body.String())
	}
	comesTo(claude, "sed")
	reports("run again, before its first event", claude, true)
	if s := listSessions(t, h)[claude]; s.State != StateWorking || s.Reason != "" {
		t.Errorf("run again, before its first event: %+v, want the guess for its state", s)
	}
	types(claude, "bash", "C-d") // before it has said a word
	h.held.Delete(claude)        // the seconds that 다시 실행 leaves the shell to start it are over
	waitFor(t, func() bool { listSessions(t, h); return window(claude).Mark == "" }, "the pane still says that the tool there has the hooks")
	types(claude, "cat", "cat", "Enter")
	reports("the next one after that, by hand", claude, false)

	row(codex, ToolCodex, LaunchOptions{})
	startTool(t, h, codex, ToolCodex, ringer, codexRoot...)
	comesTo(codex, "sed")
	reports("Codex before it rings", codex, true)
	ring(t, h, window, codex, "Codex")
	reports("Codex that has rung", codex, true)
	types(codex, "bash", "C-d")
	reports("ended", codex, false)
	waitFor(t, func() bool { return !window(codex).BellKept }, "the bell of the one that has ended is still written there")
	types(codex, "cat", "cat", "Enter")
	reports("the next one, by hand", codex, false)

	// Started by an older panel, without the words.
	row(old, ToolCodex, LaunchOptions{})
	startTool(t, h, old, ToolCodex, ringer, codexInline...)
	comesTo(old, "sed")
	reports("a Codex that was not told to ring", old, false)

	// The operator's own words come last and win.
	own := LaunchOptions{Extra: []string{"-c", "tui.notification_method=osc9"}}
	row(quiet, ToolCodex, own)
	words, err := toolArgv(ToolCodex, own)
	if err != nil {
		t.Fatal(err)
	}
	startTool(t, h, quiet, ToolCodex, ringer, words...)
	comesTo(quiet, "sed")
	reports("a Codex whose operator has it do something else", quiet, false)
}

// Which words of a row's take the bell from Codex: any of the three keys, however
// the option is written.
func TestSilencesBells(t *testing.T) {
	for want, rows := range map[bool][][]string{
		true: {{"-c", "tui.notifications=false"}, {"-c", "tui.notification_method=osc9"}, {"-c", "tui.notification_condition=unfocused"},
			{"--config=tui.notification_method=auto"}, {"--config", "tui.notifications=false"}, {"-m", "x", "-ctui.notifications=false"}},
		false: {nil, {"-c", "tui.alternate_screen=always"}, {"--search"}, {"-c", "model=x"}},
	} {
		for _, extra := range rows {
			if got := silencesBells(LaunchOptions{Extra: extra}); got != want {
				t.Errorf("%q: %v, want %v", extra, got, want)
			}
		}
	}
}

// What a rerun tells tmux first, on a server an older panel started: no bell
// hook, and the marks and the flag of the run before. A tmux that refused one
// command of the chain would leave all of them.
func TestFreshMarks_PutAnOlderServerRight(t *testing.T) {
	h, window := realTmux(t)
	const old = "bbbbbbbbbbbb"
	mustTmux(t, h, "set", "-g", "monitor-bell", "on", ";", "set", "-g", "bell-action", "any", ";",
		"new-session", "-d", "-s", old, "--", "sh", "-c", ringer, ToolCodex, "-c", "tui.alternate_screen=never")

	mustTmux(t, h, "send-keys", "-t", old, "x", "Enter")
	waitFor(t, func() bool { return window(old).Bell }, "tmux never raised its flag")
	if w := window(old); w.BellKept || deriveState(w, time.Now()).Reason != ReasonAttention || w.reports(ToolCodex, LaunchOptions{}, time.Now()) {
		t.Errorf("before: %+v, want a bell known by the flag alone", w)
	}
	for _, option := range []string{MarkState, MarkTurn} {
		mustTmux(t, h, "set-option", "-p", "-t", old, option, "done 1789348400")
	}
	mustTmux(t, h, "set-option", "-p", "-t", old, MarkPID, anotherProcess())
	if window(old).Writer != writerGone {
		t.Error("the marks of a process that is no more are taken for a living one's")
	}
	mustTmux(t, h, "set-option", "-t", old, MarkSeen, "1789348400")

	mustTmux(t, h, freshMarks(old, false, time.Now())...)
	w := window(old)
	if w.Mark != "" || w.Writer != writerThere || !w.Turn.IsZero() || !w.Seen.IsZero() || !w.BellAt.IsZero() || !w.BellKept {
		t.Errorf("after: %+v, want no marks, and a bell field that is kept", w)
	}
	if st := deriveState(w, time.Now()); st.Reason == ReasonAttention || !w.reports(ToolCodex, LaunchOptions{}, time.Now()) {
		t.Errorf("after: %+v, want the old run's bell forgotten and the new run known to ring", st)
	}
	ring(t, h, window, old, "after")
	// And again, on a server that has the hook by now: twice is once.
	mustTmux(t, h, freshMarks(old, false, time.Now())...)
	ring(t, h, window, old, "after a second time")
}
