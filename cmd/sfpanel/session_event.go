package main

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"time"

	featureAI "github.com/svrforum/SFPanel/internal/feature/ai"
)

// sessionEventLimit is what tmux gets to take the state. Claude Code waits for
// its hooks, and gives this one five seconds in all.
const sessionEventLimit = 3 * time.Second

// tmuxPane is the form of $TMUX_PANE. It goes into a command tmux parses.
var tmuxPane = regexp.MustCompile(`^%[0-9]+$`)

// newWork is a tmux condition: "1" where the prompt that has just come starts
// work of its own, "0" where the pane is still at some. Claude Code sends one
// itself when what ran in the background has ended, and that goes on with what
// was asked for: its beginning stays the beginning.
const newWork = "#{?#{||:#{m:" + featureAI.SaidWorking + " *,#{" + featureAI.MarkState + "}}," +
	"#{m:" + featureAI.ReasonBackground + " *,#{" + featureAI.MarkState + "}}},0,1}"

// sessionEventInput is all that is looked at of a hook's input, which also
// holds the prompt, the answer or the command.
type sessionEventInput struct {
	Tool       string            `json:"tool_name"`
	Background []json.RawMessage `json:"background_tasks"`
	Scheduled  []json.RawMessage `json:"session_crons"`
}

// sessionEventCommand is `sfpanel session-event <event>`, the hook of a Claude
// Code the panel started (internal/feature/ai/reporting.go). It writes what the
// session is doing onto the tmux pane it runs in, where the session list reads
// it.
//
// It runs as the session's account on every event, and Claude Code waits for
// it, so nothing that goes wrong may show: it prints nothing and exits 0
// whatever happens, and reads its input to the end, since whoever writes that
// would see a closed pipe. The event's name is an argument; the input is
// decoded only for the two events whose meaning is in it.
func sessionEventCommand(args []string, stdin io.Reader) {
	var input sessionEventInput
	i := -1
	if len(args) > 0 {
		i = slices.IndexFunc(featureAI.ClaudeEvents, func(ev featureAI.ClaudeEvent) bool { return ev.Name == args[0] })
		if args[0] == "Stop" || args[0] == "PermissionRequest" {
			// An input that cannot be read is one that says nothing: the turn is
			// over all the same.
			_ = json.NewDecoder(stdin).Decode(&input)
		}
	}
	_, _ = io.Copy(io.Discard, stdin)

	pane := os.Getenv("TMUX_PANE")
	// Without $TMUX the tmux command would go to the account's default server,
	// where a pane of that number is somebody else's.
	if i < 0 || os.Getenv("TMUX") == "" || !tmuxPane.MatchString(pane) {
		return
	}
	argv := sessionEventMarks(featureAI.ClaudeEvents[i], input, pane, featureAI.ToolPID(), strconv.FormatInt(time.Now().Unix(), 10))
	if argv == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), sessionEventLimit)
	defer cancel()
	// os/exec directly, with no output to collect: a tmux server that takes the
	// connection and answers nothing keeps the client's output open after the
	// client is killed, and Commander waits for the end of it.
	_ = exec.CommandContext(ctx, "tmux", argv...).Run()
}

// sessionEventMarks is what tmux is told for an event of tool's, one command
// line for all of it: nil for one that changes nothing.
func sessionEventMarks(ev featureAI.ClaudeEvent, input sessionEventInput, pane, tool, now string) []string {
	if ev.State == "" {
		return featureAI.ClearMarks(pane)
	}
	state := ev.State
	switch ev.Name {
	case "Stop":
		if len(input.Background) > 0 || len(input.Scheduled) > 0 {
			state = featureAI.ReasonBackground
		}
	case "PermissionRequest":
		// Comes for the question tool as well, right after the PreToolUse that
		// wrote the question down. It is not an approval.
		if input.Tool == featureAI.AskTool {
			return nil
		}
	}
	var argv []string
	if ev.Name == "UserPromptSubmit" {
		argv = append(argv, "if-shell", "-F", "-t", pane, newWork, "set-option -p -t "+pane+" "+featureAI.MarkTurn+" "+now, ";")
	}
	return append(argv,
		"set-option", "-p", "-t", pane, featureAI.MarkPID, tool, ";",
		"set-option", "-p", "-t", pane, featureAI.MarkState, state+" "+now)
}
