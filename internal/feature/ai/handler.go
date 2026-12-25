// Package ai runs Claude Code, Codex and Gemini CLI inside panel-managed tmux
// sessions and reports their install state per OS account. Sessions are
// per-node processes; nothing here replicates through the cluster FSM, and
// every handler is local-only — ?node= is the proxy middleware's job.
// The 터미널 page (web/src/pages/Terminal.tsx) is the only consumer; shell
// sessions go through the same routes.
package ai

import (
	"database/sql"
	"log/slog"
	"os"
	"sync"
	"time"

	"github.com/svrforum/SFPanel/internal/common/exec"
)

const (
	ToolClaude = "claude"
	ToolCodex  = "codex"
	ToolGemini = "gemini"
	ToolShell  = "shell"
)

// cliTools are the tools that have an install state; shell is always there.
var cliTools = []string{ToolClaude, ToolCodex, ToolGemini}

func validTool(t string) bool {
	switch t {
	case ToolClaude, ToolCodex, ToolGemini, ToolShell:
		return true
	}
	return false
}

// Session states, derived from tmux (deriveState). Why a session is in one is
// its reason (state.go).
const (
	StateWorking = "working"
	StateWaiting = "waiting"
	StateShell   = "shell"
	StateEnded   = "ended"
)

const maxSessions = 20

type Handler struct {
	DB         *sql.DB
	Cmd        exec.Commander
	StacksPath string

	panel      Account     // the account the panel process runs as
	passwdPath string      // /etc/passwd; tests point it at a fixture
	isRoot     func() bool // os.Geteuid() == 0; tests override

	socketRoot string                       // where the tmux sockets live; tests use a temp dir
	chown      func(string, int, int) error // os.Chown; a test binary is not root
	// fchown is (*os.File).Chown: ownership given through an open descriptor,
	// which stays on the file or directory it was opened on whatever its name
	// points at by then. Everything handed to an account inside its own home
	// goes through it (ownProfileDir, SessionUpload). Injected for the same
	// reason chown is.
	fchown func(*os.File, int, int) error

	// spawnLocks serialises session creation per account; spawnMu guards the
	// map, not the spawns. The server form claims one fixed unit name per
	// account, so the "is there a server yet" check and the spawn that acts
	// on it have to be one step — but only for that account. The step is held
	// across up to three 15 s command runs, so a process-wide lock let one
	// account whose systemd-run hung stall creates for every other account
	// for as long as 45 s. Created lazily in spawnLock.
	spawnMu    sync.Mutex
	spawnLocks map[string]*sync.Mutex

	held sync.Map // ids of the sessions a request is starting again or removing: see hold

	termOnce sync.Once
	term     string // default-terminal chosen once per process

	memoMu     sync.Mutex
	toolMemo   map[string]toolMemoEntry   // "<account>\x00<tool>"
	probing    map[string]bool            // the keys of toolMemo that are being looked up: see knownVersion
	latestMemo map[string]latestMemoEntry // "<tool>"
	tmuxVer    string                     // `tmux -V` minus its prefix
	tmuxVerAt  time.Time                  // when tmuxVer was probed; zero = never

	// exe is the path of this binary, which Claude Code runs as its hooks
	// (reporting.go). An update puts the new one in the same place, so the hooks
	// of a session outlive it. "" when the panel could not find out.
	exe     string
	hooksMu sync.Mutex // one writer of the hook files at a time

	askMu  sync.Mutex
	asking map[string]*windowsQuestion // by account: see askWindows

	viewMu sync.Mutex
	views  map[string]*view // by session id: see look and typedInto

	righting sync.Map // the accounts on whose server a session's marks are being corrected: see putRight

	now func() time.Time
}

// NewHandler wires the module. stateDir is the panel's state directory (the
// directory holding the SQLite database); it is where the tmux sockets go when
// the panel is not root and /run/sfpanel is out of reach.
func NewHandler(db *sql.DB, cmd exec.Commander, stacksPath, stateDir string) *Handler {
	isRoot := func() bool { return os.Geteuid() == 0 }
	exe, err := os.Executable()
	if err != nil {
		slog.Warn("ai does not know the panel's own path; sessions start without their hooks", "component", "ai", "err", err)
	}
	return &Handler{
		DB:         db,
		Cmd:        cmd,
		StacksPath: stacksPath,
		panel:      panelAccount(),
		passwdPath: "/etc/passwd",
		isRoot:     isRoot,
		socketRoot: socketRoot(stateDir, isRoot()),
		chown:      os.Chown,
		fchown:     func(f *os.File, uid, gid int) error { return f.Chown(uid, gid) },
		toolMemo:   map[string]toolMemoEntry{},
		latestMemo: map[string]latestMemoEntry{},
		exe:        exe,
		now:        time.Now,
	}
}

// findShell mirrors the terminal module: bash when present, else sh.
func findShell() string {
	for _, sh := range []string{"/bin/bash", "/bin/sh"} {
		if _, err := os.Stat(sh); err == nil {
			return sh
		}
	}
	return "/bin/sh"
}
