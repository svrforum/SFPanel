package ai

import (
	"encoding/json"
	"net/http"
	"os"
	osExec "os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/svrforum/SFPanel/internal/api/response"
	"github.com/svrforum/SFPanel/internal/common/exec"
)

func TestVersionHelpers(t *testing.T) {
	if versionNumber("2.1.92 (Claude Code)") != "2.1.92" || versionNumber("codex-cli 0.154.0") != "0.154.0" || versionNumber("") != "" {
		t.Error("versionNumber")
	}
	cases := []struct {
		a, b string
		want int
	}{{"2.1.92", "2.1.270", -1}, {"0.154.0", "0.154.0", 0}, {"1.0.0", "0.9.9", 1}, {"", "1.0.0", 0}, {"1.0.0", "", 0}}
	for _, c := range cases {
		if got := compareVersions(c.a, c.b); got != c.want {
			t.Errorf("compare(%q,%q) = %d, want %d", c.a, c.b, got, c.want)
		}
	}
}

func TestParseProbe(t *testing.T) {
	out := "Welcome banner from .bashrc\nSFP\t/home/alice/.local/bin/claude\t2.1.92 (Claude Code)\n"
	p, v, ok := parseProbe(out)
	if !ok || p != "/home/alice/.local/bin/claude" || v != "2.1.92 (Claude Code)" {
		t.Errorf("got %q %q %v", p, v, ok)
	}
	if _, _, ok := parseProbe("bash: claude: not found\n"); ok {
		t.Error("no SFP line must mean not installed")
	}
}

// The version shown must be the one the account's own login shell resolves
// — the old resolver picked the newest binary across every home and showed
// a user's 2.1.265 for a root terminal that ran 2.1.92.
//
// And it must be an *interactive* login shell. What an account's .bashrc adds
// to PATH sits below the `[ -z "$PS1" ] && return` root's .bashrc opens with
// (and the `case $-` of /etc/skel's), so a non-interactive `-lc` probe returns
// before it and reports a tool the session runs as not installed. ~/.local/bin
// is not among what root's dotfiles add at all; probeScript adds it itself —
// see TestProbeScript_FindsLocalBinOnAStockRootAccount.
func TestToolStatus_ProbesInTheAccountsLoginShell(t *testing.T) {
	stubLatest(t, ToolClaude, "2.1.270", http.StatusOK) // every toolStatus ends in a latest lookup; keep it local
	m := exec.NewMockCommander()
	m.SetOutput("env", "SFP\t/home/alice/.local/bin/claude\t2.1.92 (Claude Code)\n", nil)
	h := newTestHandler(t, m)
	alice := Account{Name: "alice", UID: 1000, GID: 1000, Home: t.TempDir(), Shell: "/bin/bash"}

	st := h.toolStatus(alice, ToolClaude)
	if !st.Installed || st.Path != "/home/alice/.local/bin/claude" || st.Version != "2.1.92 (Claude Code)" {
		t.Errorf("status = %+v", st)
	}
	c := m.Calls[0]
	want := append(h.envArgv(alice)[1:], "runuser", "-u", "alice", "--", findShell(), "-lic", probeScript, "claude")
	if c.Name != "env" || strings.Join(c.Args, "\x00") != strings.Join(want, "\x00") {
		t.Errorf("probe = %s %q\nwant env %q\n(-lic, not -lc: only an interactive login shell reads the account's .bashrc)", c.Name, c.Args, want)
	}

	// The panel's own account probes in a plain login shell — but not with the
	// panel's environment: a systemd system unit has no HOME, so without an
	// explicit one the profile's $HOME/.local/bin becomes /.local/bin and
	// root's own Claude reads as "not installed".
	m2 := exec.NewMockCommander()
	m2.SetOutput("env", "SFP\t/root/.local/bin/claude\t2.1.92 (Claude Code)\n", nil)
	h2 := newTestHandler(t, m2)
	_ = h2.toolStatus(h2.panel, ToolClaude)
	want2 := append(h2.envArgv(h2.panel)[1:], findShell(), "-lic", probeScript, "claude")
	if m2.Calls[0].Name != "env" || strings.Join(m2.Calls[0].Args, "\x00") != strings.Join(want2, "\x00") {
		t.Errorf("panel probe = %s %q\nwant env %q\n(-lic, not -lc: only an interactive login shell reads root's .bashrc)", m2.Calls[0].Name, m2.Calls[0].Args, want2)
	}
	if lastEnv(h2.envArgv(h2.panel), "HOME") != "/root" {
		t.Errorf("the panel probe must name its HOME: %q", h2.envArgv(h2.panel))
	}
}

func TestToolStatus_MemoisedUntilInstall(t *testing.T) {
	stubLatest(t, ToolCodex, "", http.StatusOK) // no assertion reads Latest; the stub only keeps the test off the network
	m := exec.NewMockCommander()
	m.SetOutput("env", "", errTest) // exit 3: not installed
	h := newTestHandler(t, m)
	_ = h.toolStatus(h.panel, ToolCodex)
	st := h.toolStatus(h.panel, ToolCodex)
	if st.Installed || len(m.Calls) != 1 {
		t.Errorf("installed=%v after %d probes, want false after 1", st.Installed, len(m.Calls))
	}
	// A tool that is not there cannot have an update: the badge would offer
	// "update" for something the account has never installed.
	if st.UpdateAvailable {
		t.Error("a tool that is not installed must never report an update")
	}
	h.invalidateTool(h.panel.Name, ToolCodex)
	_ = h.toolStatus(h.panel, ToolCodex)
	if len(m.Calls) != 2 {
		t.Errorf("an install must drop the memo; probes = %d", len(m.Calls))
	}
}

func TestToolStatus_UpdateAvailableAndLogin(t *testing.T) {
	stubLatest(t, ToolClaude, "2.1.270", http.StatusOK)
	m := exec.NewMockCommander()
	m.SetOutput("env", "SFP\t/root/.local/bin/claude\t2.1.92 (Claude Code)\n", nil)
	h := newTestHandler(t, m)
	h.panel.Home = t.TempDir()

	st := h.toolStatus(h.panel, ToolClaude)
	if st.Latest != "2.1.270" || !st.UpdateAvailable || st.LoggedIn {
		t.Errorf("status = %+v, want latest 2.1.270, update available, not logged in", st)
	}
	_ = os.MkdirAll(filepath.Join(h.panel.Home, ".claude"), 0o700)
	_ = os.WriteFile(filepath.Join(h.panel.Home, ".claude", ".credentials.json"), []byte("{}"), 0o600)
	if st := h.toolStatus(h.panel, ToolClaude); !st.LoggedIn {
		t.Error("credentials file must read as logged in")
	}
}

func TestTools_BundleAndAccountGuard(t *testing.T) {
	for _, tool := range cliTools { // the bundle looks all three up; none of them upstream
		stubLatest(t, tool, "", http.StatusOK)
	}
	m := &exec.MockCommander{Outputs: map[string]exec.MockResult{
		"exists:tmux": {}, "exists:systemd-run": {}, "tmux": {Output: "tmux 3.6a\n"},
	}}
	m.SetOutput("env", "", errTest)
	h := newTestHandler(t, m)

	rec := call(t, h.Tools, http.MethodGet, "", "", "?user=alice")
	var env struct {
		Data struct {
			Tmux struct {
				Installed  bool
				Version    string
				Supported  bool
				MinVersion string `json:"min_version"`
			} `json:"tmux"`
			SystemdRun bool                  `json:"systemd_run"`
			Accounts   []string              `json:"accounts"`
			Account    string                `json:"account"`
			Tools      map[string]ToolStatus `json:"tools"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatal(err)
	}
	d := env.Data
	if !d.Tmux.Installed || d.Tmux.Version != "3.6a" || !d.SystemdRun || d.Account != "alice" || strings.Join(d.Accounts, " ") != "root alice dave" || len(d.Tools) != 3 {
		t.Errorf("bundle = %+v", d)
	}
	// The page needs both halves to tell "install it" from "upgrade it".
	if !d.Tmux.Supported || d.Tmux.MinVersion != tmuxMinVersion {
		t.Errorf("tmux support = %+v, want supported with min_version %s", d.Tmux, tmuxMinVersion)
	}

	old := &exec.MockCommander{Outputs: map[string]exec.MockResult{
		"exists:tmux": {}, "exists:systemd-run": {}, "tmux": {Output: "tmux 3.0a\n"},
	}}
	old.SetOutput("env", "", errTest)
	ho := newTestHandler(t, old)
	rec = call(t, ho.Tools, http.MethodGet, "", "", "?user=alice")
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatal(err)
	}
	if !env.Data.Tmux.Installed || env.Data.Tmux.Supported {
		t.Errorf("3.0a = %+v, want installed but not supported — the banner says upgrade, not install", env.Data.Tmux)
	}

	rec = call(t, h.Tools, http.MethodGet, "", "", "?user=bob")
	if code, _ := failCode(t, rec); code != response.ErrInvalidAccount {
		t.Errorf("bob: %s, want INVALID_ACCOUNT", code)
	}
}

// systemd_run is "the service form is available", not "the binary is on the
// host". A non-root panel cannot ask PID 1 to run a unit as anyone, so every
// tab it creates carries the "process" marker — and while the bundle reported
// the binary alone, the page suppressed the one line that explains the marker
// and the operator was left with an unexplained warning on every tab.
func TestTools_SystemdRunMeansTheServiceFormIsAvailable(t *testing.T) {
	for _, tool := range cliTools {
		stubLatest(t, tool, "", http.StatusOK)
	}
	m := &exec.MockCommander{Outputs: map[string]exec.MockResult{
		"exists:tmux": {}, "exists:systemd-run": {}, "tmux": {Output: "tmux 3.6a\n"},
	}}
	m.SetOutput("env", "", errTest)
	h := newTestHandler(t, m)
	h.isRoot = func() bool { return false }

	rec := call(t, h.Tools, http.MethodGet, "", "", "?user=root")
	var env struct {
		Data struct {
			SystemdRun bool `json:"systemd_run"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatal(err)
	}
	// The fixture has systemd-run, so only the root half can produce false.
	if !h.haveSystemdRun() {
		t.Fatal("fixture: systemd-run must be present, or this test proves nothing")
	}
	if env.Data.SystemdRun {
		t.Error("systemd_run must be false for a non-root panel: the page reads it to explain the per-tab process marker, which persistence() already sets")
	}
	if got := h.persistence(); got != "process" {
		t.Errorf("persistence = %q, want process — systemd_run and the marker must come from one predicate", got)
	}
}

// The probe must answer with a path, never an alias. The shell is interactive
// (that is what reads .bashrc, where an account extends PATH beyond its
// .profile), so the account's aliases are in scope and `command -v claude`
// answers with the alias definition — which the tool chip then shows the
// operator as the tool's "path". This runs the real probeScript through a real
// bash against a fixture HOME that both defines such an alias and extends PATH.
func TestProbeScript_ResolvesAPathNotAnAlias(t *testing.T) {
	shell := findShell()
	if filepath.Base(shell) != "bash" {
		t.Skip("bash not available; the probe's resolution semantics are bash's")
	}
	home := t.TempDir()
	bin := filepath.Join(home, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	tool := filepath.Join(bin, "sfpfaketool")
	if err := os.WriteFile(tool, []byte("#!/bin/sh\necho '9.9.9 (fake)'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	// The Debian/Ubuntu skeleton: a login shell reads .profile, and .profile
	// sources .bashrc — which is where both the PATH line and the alias live.
	if err := os.WriteFile(filepath.Join(home, ".profile"),
		[]byte("if [ -n \"$BASH_VERSION\" ] && [ -f \"$HOME/.bashrc\" ]; then . \"$HOME/.bashrc\"; fi\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".bashrc"),
		[]byte("PATH=\"$HOME/bin:$PATH\"\nalias sfpfaketool='sfpfaketool --verbose'\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	acct := Account{Name: "probe", Home: home, Shell: shell}
	probe := func(arg string) (string, error) {
		cmd := osExec.Command(shell, "-lic", probeScript, arg)
		cmd.Env = accountEnv(acct) // same environment shellAs builds
		// CombinedOutput like RunWithTimeout: with no tty bash writes its
		// job-control warnings to stderr, and parseProbe picks the SFP line
		// out of the noise — exactly as it does in production.
		out, err := cmd.CombinedOutput()
		return string(out), err
	}

	out, err := probe("sfpfaketool")
	if err != nil {
		t.Fatalf("probe failed: %v (output: %q)", err, out)
	}
	p, v, ok := parseProbe(out)
	if !ok {
		t.Fatalf("probe produced no SFP line: %q", out)
	}
	if p != tool {
		t.Errorf("probe resolved %q, want the executable's path %q\n(an alias is in scope in the interactive shell; the resolved value is shown to the operator as the tool's path)", p, tool)
	}
	if !strings.Contains(v, "9.9.9") {
		t.Errorf("version = %q, want the version of the resolved binary (9.9.9)", v)
	}

	// exit 3 stays the not-installed signal: toolStatus reads any error as
	// "not installed", so a name that is nowhere on PATH must not print SFP.
	out, err = probe("sfpnosuchtool")
	if err == nil {
		t.Errorf("a missing tool must fail the probe; got %q", out)
	}
	if _, _, ok := parseProbe(out); ok {
		t.Errorf("a missing tool must not print an SFP line: %q", out)
	}
}

// stockRootHome is a HOME laid out the way base-files lays out /root on Debian
// and Ubuntu, with a tool in .local/bin — where Claude's native installer puts
// claude. Root's home is not made from /etc/skel, so its .profile only sources
// .bashrc, and its .bashrc returns at once in a non-interactive shell and puts
// nothing on PATH in an interactive one: neither file mentions ~/.local/bin.
// The tool's name is one no host has, so nothing real can run in its place.
func stockRootHome(t *testing.T) (Account, string) {
	t.Helper()
	shell := findShell()
	if filepath.Base(shell) != "bash" {
		t.Skip("bash not available; the probe's resolution semantics are bash's")
	}
	home := t.TempDir()
	bin := filepath.Join(home, ".local", "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	tool := filepath.Join(bin, "sfpfaketool")
	if err := os.WriteFile(tool, []byte("#!/bin/sh\necho '9.9.9 (fake)'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{
		".profile": "if [ \"$BASH\" ]; then\n  if [ -f ~/.bashrc ]; then\n    . ~/.bashrc\n  fi\nfi\n",
		".bashrc":  "[ -z \"$PS1\" ] && return\nexport LS_OPTIONS='--color=auto'\n",
	} {
		if err := os.WriteFile(filepath.Join(home, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	acct := Account{Name: "root", Home: home, Shell: shell}

	// The host's own startup files run too (/etc/profile, /etc/profile.d). If
	// one of them already puts ~/.local/bin on PATH, this host cannot show the
	// stock root environment, and a test built on it would pass for that
	// reason alone.
	cmd := osExec.Command(shell, "-lic", `printf 'SFPPATH\t%s\n' "$PATH"`)
	cmd.Env = accountEnv(acct)
	out, _ := cmd.CombinedOutput()
	for _, line := range strings.Split(string(out), "\n") {
		if p, ok := strings.CutPrefix(line, "SFPPATH\t"); ok && slices.Contains(filepath.SplitList(p), bin) {
			t.Skipf("this host's startup files put ~/.local/bin on PATH themselves (%s); a stock root account cannot be reproduced here", p)
		}
	}
	return acct, tool
}

// Issue #115: Claude installed for root — into /root/.local/bin, as the
// installer reports — and the card still said "not installed", so the dialog
// refused a Claude session for root. Only /etc/skel/.profile puts ~/.local/bin
// on PATH, and root's dotfiles do not come from it; -lic reads them all and
// still finds nothing. The panel puts the directory on PATH itself
// (localBinPath) instead of editing the operator's dotfiles. This runs the real
// probeScript in the same shell and environment shellAs builds.
func TestProbeScript_FindsLocalBinOnAStockRootAccount(t *testing.T) {
	acct, tool := stockRootHome(t)
	probe := func() (string, error) {
		cmd := osExec.Command(acct.Shell, "-lic", probeScript, "sfpfaketool")
		cmd.Env = accountEnv(acct)
		out, err := cmd.CombinedOutput()
		return string(out), err
	}

	out, err := probe()
	p, v, ok := parseProbe(out)
	if err != nil || !ok {
		t.Fatalf("probe found nothing (err %v; output %q)\n(root's .profile and .bashrc never put ~/.local/bin on PATH, so the probe has to: without it the Claude the panel just installed reads as not installed)", err, out)
	}
	if p != tool || !strings.Contains(v, "9.9.9") {
		t.Errorf("probe = %q %q, want %q at 9.9.9", p, v, tool)
	}

	// First, not merely present: the card has to describe the copy the panel's
	// own installer writes and updates. An account that appends ~/.local/bin
	// behind another copy would otherwise keep showing the other one — and an
	// "update available" that no update clears.
	other := filepath.Join(acct.Home, "bin")
	if err := os.MkdirAll(other, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(other, "sfpfaketool"), []byte("#!/bin/sh\necho '1.0.0 (other)'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(filepath.Join(acct.Home, ".bashrc"), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString("PATH=\"$HOME/bin:$PATH:$HOME/.local/bin\"\n"); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	out, err = probe()
	if p, v, ok := parseProbe(out); err != nil || !ok || p != tool || !strings.Contains(v, "9.9.9") {
		t.Errorf("probe = %q %q (err %v), want %q at 9.9.9 — ~/.local/bin has to come first, not just appear somewhere on PATH", p, v, err, tool)
	}
}

// The page sends its Shift wheel pairs only when the bundle says the attach
// binds them: to a panel that does not, a program gets two wheel reports per
// line. So the flag and the bindings have to go together. The history view's
// copy has its own flag: a page asks for it only from a panel that serves it.
func TestTools_TouchScrollSaysTheAttachBindsIt(t *testing.T) {
	for _, tool := range cliTools {
		stubLatest(t, tool, "", http.StatusOK)
	}
	m := &exec.MockCommander{Outputs: map[string]exec.MockResult{
		"exists:tmux": {}, "exists:systemd-run": {}, "tmux": {Output: "tmux 3.6a\n"},
	}}
	m.SetOutput("env", "", errTest)
	h := newTestHandler(t, m)

	rec := call(t, h.Tools, http.MethodGet, "", "", "?user=root")
	var env struct {
		Data struct {
			TouchScroll    bool `json:"touch_scroll"`
			TouchHistory   bool `json:"touch_history"`
			AttachLatest   bool `json:"attach_latest"`
			AttachVisible  bool `json:"attach_visible"`
			SessionUploads bool `json:"session_uploads"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatal(err)
	}
	bound := map[string]bool{}
	for _, cmd := range touchScrollCommands() {
		if len(cmd) > 2 && cmd[0] == "bind-key" && cmd[1] == "-n" {
			bound[cmd[2]] = true
		}
	}
	if !bound["S-WheelUpPane"] || !bound["S-WheelDownPane"] {
		t.Fatalf("the attach binds no Shift wheel: %q", touchScrollCommands())
	}
	if !env.Data.TouchScroll {
		t.Error("touch_scroll must be true while the attach binds touch scrolling")
	}
	if !env.Data.TouchHistory {
		t.Error("touch_history must be true: the page asks this panel for the scrollback copy only then")
	}
	if !env.Data.AttachLatest {
		t.Error("attach_latest must be true: the page sends the latest frame to this panel only then")
	}
	if !env.Data.AttachVisible {
		t.Error("attach_visible must be true: the page says that it is looked at to this panel only then")
	}
	if !env.Data.SessionUploads {
		t.Error("session_uploads must be true: the composer offers attachments to this panel only then")
	}
}
