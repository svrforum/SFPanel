package ai

import (
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/labstack/echo/v4"

	"github.com/svrforum/SFPanel/internal/api/response"
	"github.com/svrforum/SFPanel/internal/common/safe"
)

var versionRe = regexp.MustCompile(`\d+\.\d+\.\d+`)

// versionNumber pulls the x.y.z out of "2.1.92 (Claude Code)" or "codex-cli 0.154.0".
func versionNumber(s string) string { return versionRe.FindString(s) }

// compareVersions is -1/0/1 on three numeric parts; 0 when either side is
// empty or malformed, so an unknown latest never claims an update.
func compareVersions(a, b string) int {
	if a == "" || b == "" {
		return 0
	}
	pa, pb := strings.Split(a, "."), strings.Split(b, ".")
	if len(pa) != 3 || len(pb) != 3 {
		return 0
	}
	for i := 0; i < 3; i++ {
		x, err1 := strconv.Atoi(pa[i])
		y, err2 := strconv.Atoi(pb[i])
		if err1 != nil || err2 != nil {
			return 0
		}
		if x < y {
			return -1
		}
		if x > y {
			return 1
		}
	}
	return 0
}

type ToolStatus struct {
	Installed       bool   `json:"installed"`
	Version         string `json:"version"`
	Path            string `json:"path"`
	Latest          string `json:"latest"`
	UpdateAvailable bool   `json:"update_available"`
	LoggedIn        bool   `json:"logged_in"`
}

type toolMemoEntry struct {
	installed     bool
	version, path string
	at            time.Time
}

const toolTTL = 10 * time.Minute

// loginFiles are the credential files each CLI writes after its OAuth flow —
// a hint for the UI ("첫 실행 시 로그인 필요"), never a gate. This is the
// default profile's credential file, i.e. the tool's own directory under the
// account's home; non-default profiles use profileLoginFile under their own
// directory (see profiles.go), so the two are expressed through the same
// constants and cannot drift. Gemini keeps a literal path — it has no
// verified config-directory override and therefore no profiles.
var loginFiles = map[string]string{
	ToolClaude: ".claude/" + profileLoginFile[ToolClaude],
	ToolCodex:  ".codex/" + profileLoginFile[ToolCodex],
	ToolGemini: ".gemini/oauth_creds.json",
}

// probeScript runs inside the account's login shell so PATH is theirs (nvm,
// whatever their .bashrc adds), with ~/.local/bin put first by localBinPath —
// the same line the session wrapper runs (sessionCommands), so the card and the
// session resolve the same binary. $0 is the tool name. Exit 3 = not
// installed. The SFP-prefixed line survives whatever the account's profile
// prints.
//
// `type -P`, not `command -v`: the shell is *interactive* (see shellAs), which
// is the only way the account's .bashrc is read and therefore the only way
// what it adds reaches PATH — but it also puts the account's aliases in scope,
// and `command -v claude` then answers `alias claude='claude --verbose'`
// instead of a path. That string is what the tool chip shows as the tool's
// path. `type -P` forces a PATH search and ignores aliases, functions and
// builtins, which is what this probe means. The version is then read from the
// resolved path, so the version reported always belongs to the path reported.
const probeScript = localBinPath + `; p=$(type -P "$0") || exit 3; v=$("$p" --version 2>/dev/null | head -n1); printf "SFP\t%s\t%s\n" "$p" "$v"`

func parseProbe(out string) (string, string, bool) {
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "SFP\t") {
			f := strings.Split(line, "\t")
			if len(f) >= 3 {
				return f[1], strings.TrimSpace(f[2]), true
			}
		}
	}
	return "", "", false
}

// shellAs runs script in an *interactive* login shell as the account, behind
// the same explicit environment every session gets (accounts.go): runuser only
// when the account is not the panel's own, and the env prefix in both cases —
// without a HOME the profile's `$HOME/.local/bin` expands to `/.local/bin` and
// the probe reports a tool the account can actually run as "not installed".
//
// -lic, not -lc, for the same reason one level down: what an account adds to
// PATH in its .bashrc — nvm's installer appends its lines there, and so does an
// operator extending PATH by hand — sits below the early return both
// Debian/Ubuntu .bashrc files open with (`[ -z "$PS1" ] && return` for root,
// `case $-` in /etc/skel), so a *non*-interactive shell returns before it.
// Only -i makes the shell read .bashrc at all, and the session the operator
// gets is interactive — so without it the card contradicts the session. What
// no stock dotfile adds for root, ~/.local/bin itself, probeScript adds
// (localBinPath, #115).
//
// There is no tty here, so bash now writes "cannot set terminal process group"
// and "no job control in this shell" to stderr. Neither reaches stdout and
// neither changes the exit status; parseProbe picks its answer out by the
// SFP\t marker line regardless.
func (h *Handler) shellAs(acct Account, script, arg string) (string, error) {
	argv := h.envArgv(acct)
	if acct.Name != h.panel.Name {
		argv = append(argv, "runuser", "-u", acct.Name, "--")
	}
	argv = append(argv, findShell(), "-lic", script, arg)
	return h.Cmd.RunWithTimeout(20*time.Second, argv[0], argv[1:]...)
}

// toolProbe is what the account's login shell finds for the tool, remembered
// for toolTTL. It never goes to the network: a session that is about to start
// asks it for the version (claudeHooks), and may not wait for a download server
// the way the tool's card can (toolStatus).
func (h *Handler) toolProbe(acct Account, tool string) toolMemoEntry {
	key := acct.Name + "\x00" + tool
	h.memoMu.Lock()
	e, ok := h.toolMemo[key]
	h.memoMu.Unlock()
	if ok && h.now().Sub(e.at) < toolTTL {
		return e
	}
	out, err := h.shellAs(acct, probeScript, tool)
	e = toolMemoEntry{at: h.now()}
	if err == nil {
		if p, v, ok := parseProbe(out); ok {
			e.installed, e.path, e.version = true, p, v
		}
	}
	h.memoMu.Lock()
	h.toolMemo[key] = e
	h.memoMu.Unlock()
	return e
}

// knownVersion is the tool's version as it was last found, however long ago, ""
// where nobody has looked yet. It does not wait. With lookUp it has one that is
// missing, or older than toolTTL, looked up in the background: once in that time,
// also where the login shell finds nothing.
func (h *Handler) knownVersion(acct Account, tool string, lookUp bool) string {
	key := acct.Name + "\x00" + tool
	h.memoMu.Lock()
	defer h.memoMu.Unlock()
	e, known := h.toolMemo[key]
	fresh := known && h.now().Sub(e.at) < toolTTL
	if lookUp && !fresh && !h.probing[key] {
		if h.probing == nil {
			h.probing = map[string]bool{}
		}
		h.probing[key] = true
		safe.Go("ai-version", func() {
			defer func() {
				h.memoMu.Lock()
				defer h.memoMu.Unlock()
				delete(h.probing, key)
			}()
			h.toolProbe(acct, tool)
		})
	}
	return e.version
}

func (h *Handler) toolStatus(acct Account, tool string) ToolStatus {
	e := h.toolProbe(acct, tool)
	st := ToolStatus{Installed: e.installed, Version: e.version, Path: e.path}
	if rel, ok := loginFiles[tool]; ok && acct.Home != "" {
		if _, err := os.Stat(filepath.Join(acct.Home, rel)); err == nil {
			st.LoggedIn = true
		}
	}
	st.Latest = h.latestVersion(tool)
	st.UpdateAvailable = st.Installed && compareVersions(versionNumber(st.Version), st.Latest) < 0
	return st
}

func (h *Handler) invalidateTool(account, tool string) {
	h.memoMu.Lock()
	delete(h.toolMemo, account+"\x00"+tool)
	h.memoMu.Unlock()
}

// invalidateToolEveryAccount drops one tool's memo for every account. Codex
// and Gemini are installed with `npm install -g`, i.e. system-wide: the
// install changes what every account resolves, not just the one that asked.
func (h *Handler) invalidateToolEveryAccount(tool string) {
	h.memoMu.Lock()
	defer h.memoMu.Unlock()
	for key := range h.toolMemo {
		if strings.HasSuffix(key, "\x00"+tool) {
			delete(h.toolMemo, key)
		}
	}
}

type toolsResponse struct {
	Tmux struct {
		Installed bool   `json:"installed"`
		Version   string `json:"version"`
		// Supported is false only for a tmux we could read and that is below
		// tmuxMinVersion; the page then says upgrade instead of install.
		Supported  bool   `json:"supported"`
		MinVersion string `json:"min_version"`
	} `json:"tmux"`
	// SystemdRun is serviceFormAvailable(), not merely "systemd-run is on the
	// host": it is what the page's banner reads to explain the per-tab
	// "process" marker, and the marker is set by the same predicate.
	SystemdRun   bool                  `json:"systemd_run"`
	Accounts     []string              `json:"accounts"`
	PanelAccount string                `json:"panel_account"`
	Account      string                `json:"account"`
	Tools        map[string]ToolStatus `json:"tools"`
	// TouchScroll: the attach binds touch scrolling (touchScrollCommands). A
	// page only sends its Shift wheel pairs when this says so; to a panel that
	// binds nothing they reach a program as two wheel reports per line.
	TouchScroll bool `json:"touch_scroll"`
	// TouchHistory: GET /ai/sessions/:id/scrollback exists, for the page's
	// history view. A panel from before it reports touch_scroll alone, and its
	// sessions keep scrolling through tmux rather than asking every gesture
	// for a copy that 404s.
	TouchHistory bool `json:"touch_history"`
	// AttachLatest: the attach takes {"type":"latest"} and leaves tmux's copy
	// mode. A panel from before it writes that frame into the session as
	// text, so the page sends it only when this says so.
	AttachLatest bool `json:"attach_latest"`
	// AttachVisible: the attach takes {"type":"visible","on":…}, by which a page
	// says that somebody is looking at the session. As with AttachLatest, a
	// panel from before it writes the frame into the session as text.
	AttachVisible bool `json:"attach_visible"`
	// SessionUploads: POST /ai/sessions/:id/upload exists, for the composer's
	// attachments. The page offers none to a panel without it.
	SessionUploads bool `json:"session_uploads"`
}

// Tools — GET /ai/tools?user=<account>. The three probes run concurrently
// so a cold, offline host answers in one 10 s lookup timeout, not three.
func (h *Handler) Tools(c echo.Context) error {
	acct, ok := h.resolveAccount(c.QueryParam("user"))
	if !ok {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidAccount, "user is not a login account on this node")
	}
	var resp toolsResponse
	resp.Tmux.Installed = h.Cmd.Exists("tmux")
	if resp.Tmux.Installed {
		resp.Tmux.Version = h.tmuxVersion()
	}
	resp.Tmux.Supported = tmuxVersionSupported(resp.Tmux.Version)
	resp.Tmux.MinVersion = tmuxMinVersion
	resp.SystemdRun = h.serviceFormAvailable()
	resp.Accounts = []string{}
	for _, a := range h.accounts() {
		resp.Accounts = append(resp.Accounts, a.Name)
	}
	resp.PanelAccount = h.panel.Name
	resp.Account = acct.Name
	resp.TouchScroll = true
	resp.TouchHistory = true
	resp.AttachLatest = true
	resp.AttachVisible = true
	resp.SessionUploads = true
	resp.Tools = map[string]ToolStatus{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, tool := range cliTools {
		wg.Add(1)
		go func(tool string) {
			defer wg.Done()
			st := h.toolStatus(acct, tool)
			mu.Lock()
			resp.Tools[tool] = st
			mu.Unlock()
		}(tool)
	}
	wg.Wait()
	return response.OK(c, resp)
}
