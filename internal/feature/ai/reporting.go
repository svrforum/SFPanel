package ai

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/svrforum/SFPanel/internal/tasks"
)

// How a tool tells the panel what its session is doing. Claude Code runs the
// panel's binary as a hook on each event, and that writes the state onto the
// tmux pane the tool runs in (cmd/sfpanel/session_event.go). Codex has no such
// events: it rings the bell, and tmux itself writes down when (recordBells).
// deriveState reads both.

// ClaudeEvent is one hook event the panel registers with Claude Code.
type ClaudeEvent struct {
	Name    string
	Matcher string // which occurrences of the event; "" is all of them
	State   string // the word MarkState gets; "" takes the marks away
}

// AskTool is the tool Claude asks the operator with.
const AskTool = "AskUserQuestion"

// The types of a Notification that say that the session waits. The first comes
// some seconds after a PermissionRequest, and without one where a sandboxed
// command asks for the network. The others are an MCP server's, which wants a
// form filled in or a page opened.
const (
	NoticePermission = "permission_prompt"
	NoticeForm       = "elicitation_dialog"
	NoticeURL        = "elicitation_url_dialog"
)

// ClaudeEvents is every event the panel registers, and the word each one
// writes. SubagentStop is left out on purpose: one follows a second or two
// after every Stop.
var ClaudeEvents = []ClaudeEvent{
	// Without "compact": a compaction starts a session in the middle of a turn.
	{Name: "SessionStart", Matcher: "startup|resume|clear|fork", State: SaidReady},
	{Name: "UserPromptSubmit", State: SaidWorking},
	{Name: "Stop", State: ReasonDone}, // SaidShells or ReasonBackground when something still runs
	{Name: "StopFailure", State: ReasonError},
	{Name: "Interrupt", State: SaidReady},
	{Name: "PermissionRequest", State: ReasonPermission},
	{Name: "Notification", Matcher: NoticePermission + "|" + NoticeForm + "|" + NoticeURL, State: ReasonPermission}, // ReasonQuestion for the last two
	{Name: "PreToolUse", Matcher: AskTool, State: ReasonQuestion},
	{Name: "PostToolUse", Matcher: AskTool, State: SaidWorking},
	{Name: "SessionEnd"},
}

// claudeHooksSince is the first version of Claude Code that has every one of
// the events. An older one opens a dialog about a name it does not know and
// waits for a key, so it is handed none of them. The last to come was
// Interrupt; without it an approval declined with Esc would wait for ever.
const claudeHooksSince = "2.1.335"

// hookTimeout, in seconds, is above the three that `sfpanel session-event`
// gives tmux: a session waits for its hook.
const hookTimeout = 5

// hooksFile holds claudeSettings, beside the accounts' sockets.
const hooksFile = "claude-hooks.json"

// reportArgv is what a tool is started with so that it reports: --settings and
// the hook file for Claude Code, or nothing where that cannot be had
// (claudeHooks says why), and the session starts all the same. Codex's words
// need nothing of the host and are toolArgv's own (codexBells).
//
// Not part of toolArgv: the row keeps what the operator chose, and this
// depends on the panel's binary and the tool's version of the day.
func (h *Handler) reportArgv(acct Account, tool string, launch LaunchOptions) []string {
	if tool != ToolClaude {
		return nil
	}
	path, err := h.claudeHooks(acct, launch)
	if err != nil {
		slog.Info("ai session starts without its hooks; its state will be a guess", "component", "ai", "account", acct.Name, "reason", err)
		return nil
	}
	return []string{"--settings", path}
}

// claudeHooks is the hook file for a session of the account's, written and
// ready. The error says why the session has to start without one.
func (h *Handler) claudeHooks(acct Account, launch LaunchOptions) (string, error) {
	if err := h.mayHook(acct, launch); err != nil {
		return "", err
	}
	if err := knowsHooks(h.toolProbe(acct, ToolClaude).version); err != nil {
		return "", err
	}
	path := filepath.Join(h.socketRoot, hooksFile)
	if err := h.writeHooks(path, claudeSettings(h.exe)); err != nil {
		return "", fmt.Errorf("the hook file could not be written: %w", err)
	}
	return path, nil
}

// mayHook says why a session of the account's cannot have the hooks, whatever
// its Claude Code is.
func (h *Handler) mayHook(acct Account, launch LaunchOptions) error {
	for _, arg := range launch.Extra {
		if arg == "--settings" || strings.HasPrefix(arg, "--settings=") {
			return errors.New("the launch options bring a --settings of their own")
		}
	}
	if h.exe == "" {
		return errors.New("the panel does not know its own path")
	}
	if acct.Name != h.panel.Name && !openToEveryone(h.exe) {
		return fmt.Errorf("%s may not run %s", acct.Name, h.exe)
	}
	return nil
}

// knowsHooks says why a Claude Code of that version cannot have them.
func knowsHooks(version string) error {
	number := versionNumber(version)
	if number == "" {
		return errors.New("the version of claude is unknown")
	}
	if compareVersions(number, claudeHooksSince) < 0 {
		return fmt.Errorf("claude %s is older than %s", number, claudeHooksSince)
	}
	return nil
}

// wouldReport is whether the tool would tell its state if it were started again
// now. Nobody waits for that: the version of the account's Claude Code is looked
// up in the background where the answer is needed, and until it is known the
// answer is no.
func (h *Handler) wouldReport(acct Account, tool string, launch LaunchOptions, needed bool) bool {
	switch tool {
	case ToolCodex:
		return !silencesBells(launch)
	case ToolClaude:
		return h.mayHook(acct, launch) == nil && knowsHooks(h.knownVersion(acct, tool, needed)) == nil
	}
	return false
}

// silencesBells is whether the operator's own options set one of the keys that
// codexBells does. They come later on Codex's command line, and win.
func silencesBells(launch LaunchOptions) bool {
	return slices.ContainsFunc(launch.Extra, func(arg string) bool { return strings.Contains(arg, "tui.notification") })
}

// claudeSettings is the settings file Claude Code is handed: a hook on each of
// ClaudeEvents, and nothing else — no secret, so any account may read it. A
// file and not JSON on the command line: 다시 실행 types the command into the
// pane's shell, which would take the quotes off.
//
// The hooks are synchronous. Two asynchronous ones are two processes, and the
// one that lands last wins: "done" after the "working" of a prompt that was
// already queued.
func claudeSettings(exe string) []byte {
	type hook struct {
		Type    string `json:"type"`
		Command string `json:"command"`
		Timeout int    `json:"timeout"`
	}
	type group struct {
		Matcher string `json:"matcher,omitempty"`
		Hooks   []hook `json:"hooks"`
	}
	events := map[string][]group{}
	for _, ev := range ClaudeEvents {
		// SFPANEL_PORT=0 is for a binary from before the subcommand, which a
		// rollback puts under this path while the session lives: up to 0.107.1
		// it took an unknown word for a config file and started a panel on it,
		// and no panel starts on port 0. The rest keeps whatever the command
		// does from Claude Code, which shows a hook's output and reads exit 2
		// as "do not stop" or "do not send this prompt".
		events[ev.Name] = []group{{Matcher: ev.Matcher, Hooks: []hook{{
			Type:    "command",
			Command: "SFPANEL_PORT=0 " + tasks.ShellQuote(exe) + " session-event " + ev.Name + " >/dev/null 2>&1 || :",
			Timeout: hookTimeout,
		}}}}
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false) // ">" and "&" as themselves: an operator may open the file
	enc.SetIndent("", "  ")
	_ = enc.Encode(map[string]any{"hooks": events}) // strings and numbers: it cannot fail
	return b.Bytes()
}

// writeHooks puts the file at path right, and leaves one that already is
// alone. Claude Code does not start on a file that is missing or cut short, so
// it is checked before every use — /run is empty after a boot — and replaced by
// a rename, never written in place while a tool may be reading it.
func (h *Handler) writeHooks(path string, want []byte) error {
	h.hooksMu.Lock()
	defer h.hooksMu.Unlock()
	if info, err := os.Stat(path); err == nil && info.Mode().Perm() == 0o644 {
		if have, err := os.ReadFile(path); err == nil && bytes.Equal(have, want) {
			return nil
		}
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }() // nothing left of it once renamed
	_, err = tmp.Write(want)
	if err == nil {
		err = tmp.Chmod(0o644) // CreateTemp makes it 0600, and the account has to read it
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// openToEveryone is whether an account the panel is not may run the file: it
// and every directory above it, by the bits everyone gets. An account let in by
// its group alone is taken for one that is not; it loses the hooks, not the
// session.
func openToEveryone(path string) bool {
	if !filepath.IsAbs(path) {
		return false
	}
	for p := path; ; p = filepath.Dir(p) {
		info, err := os.Stat(p)
		if err != nil || info.Mode().Perm()&0o001 == 0 {
			return false
		}
		if p == filepath.Dir(p) {
			return true
		}
	}
}

// StateIs is a tmux condition: MarkState holds the word.
func StateIs(word string) string { return "#{m:" + word + " *,#{" + MarkState + "}}" }

// Unanswered is a tmux condition: the tool has asked for something, and nobody
// has typed since, as far as MarkKey says. By the fractions of a second too:
// somebody at the page answers within one. The "0" is for the answer to be a 0,
// where tmux would write 0.00, and take that for true.
var Unanswered = "#{&&:#{||:" + StateIs(ReasonPermission) + "," + StateIs(ReasonQuestion) + "},#{e|<=|f|0:#{" + MarkKey + "},#{s/^[a-z]+ //:" + MarkState + "}}}"

// Who has asked, in MarkAsker.
const (
	// AskerMain is the conversation itself. That holds it up: when it goes on, it
	// has been answered, whether or not anybody saw how.
	AskerMain = "main"
	// AskerAgent is a subagent, or a teammate in the same process. The
	// conversation goes on beside it, and ends its turns.
	AskerAgent = "agent"
)

// AskedBy is a tmux condition: who has asked is that one; "" is that nobody said.
func AskedBy(who string) string { return "#{==:#{" + MarkAsker + "}," + who + "}" }

// recordBells has tmux write down when a pane rings the bell. window_bell_flag,
// the only sign there was, is not raised while anybody is attached. The time is
// the window's activity: the output that carries the bell has just moved it.
// The hook holds for the account's whole server, Claude Code's sessions
// included, and Claude rings a bell of its own: so it writes a mark of its own,
// which deriveState reads only where the tool says nothing.
var recordBells = []string{"set-hook", "-g", "alert-bell", "set-option -pF " + MarkBell + " '#{window_activity}'"}

// freshMarks is what tmux is told before a tool is started again in a pane: an
// option outlives the program that set it, and a server an older panel started
// has no recordBells yet. From here on the pane's bells are written down, and
// the 0 says so while none has rung: that tmux's flag may still be up from the
// run before counts for nothing, and that a Codex in it rings — the start
// command, which says so otherwise, is the first run's (liveWindow.reports).
// saidStarted says the same of a Claude Code that is handed the hooks.
func freshMarks(id string, hooked bool, now time.Time) []string {
	argv := append(ClearMarks(id), ";", "set-option", "-p", "-t", id, MarkBell, "0", ";")
	if hooked {
		argv = append(argv, "set-option", "-p", "-t", id, MarkState, saidStarted+" "+Stamp(now), ";")
	}
	return append(argv, recordBells...)
}

// ClearMarks is the tmux command line that takes every mark off a pane and its
// session. Taking off one that is not there is no error to tmux.
func ClearMarks(target string) []string {
	return []string{
		"set-option", "-p", "-u", "-t", target, MarkState, ";",
		"set-option", "-p", "-u", "-t", target, MarkTurn, ";",
		"set-option", "-p", "-u", "-t", target, MarkPID, ";",
		"set-option", "-p", "-u", "-t", target, MarkAsker, ";",
		"set-option", "-p", "-u", "-t", target, MarkBell, ";",
		"set-option", "-u", "-t", target, MarkSeen, ";",
		"set-option", "-u", "-t", target, MarkKey,
	}
}

// plainWord is what a shell reads as one word, unchanged.
var plainWord = regexp.MustCompile(`^[A-Za-z0-9/._-]+$`)

// typedWord is an argument as 다시 실행 types it. The hook file's usual path
// needs no quotes, and none are shown; a panel that is not root keeps it under
// a state directory of the operator's naming.
func typedWord(s string) string {
	if plainWord.MatchString(s) {
		return s
	}
	return tasks.ShellQuote(s)
}
