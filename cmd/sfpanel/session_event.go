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

// typedWithin is how long ago somebody has touched the session, at the most,
// when a prompt is one they typed. Their Enter is a fraction of a second old by
// the time the hook runs; the rest is for a machine that swaps.
const typedWithin = 10 * time.Second

// newWork is a tmux condition: "1" where the prompt that has just come starts
// work of its own, "0" where it goes on with what the pane is at. That is one
// that comes while Claude Code works, and one that it sends itself when what ran
// in the background has ended: its beginning stays the beginning. The event does
// not say which prompts those are. But whoever types one has touched the session
// just now, and tmux knows: session_activity is the last key, click or attach of
// a client, and nothing a program does.
func newWork(now time.Time) string {
	at := func(word string) string { return "#{m:" + word + " *,#{" + featureAI.MarkState + "}}" }
	untouched := "#{e|<|:#{session_activity}," + strconv.FormatInt(now.Add(-typedWithin).Unix(), 10) + "}"
	return "#{?#{||:" + at(featureAI.SaidWorking) + ",#{&&:" + at(featureAI.ReasonBackground) + "," + untouched + "}},0,1}"
}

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
	argv := sessionEventMarks(featureAI.ClaudeEvents[i], input, pane, featureAI.ToolPID(), time.Now())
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
func sessionEventMarks(ev featureAI.ClaudeEvent, input sessionEventInput, pane, tool string, now time.Time) []string {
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
	at := strconv.FormatInt(now.Unix(), 10)
	var argv []string
	if ev.Name == "UserPromptSubmit" {
		argv = append(argv, "if-shell", "-F", "-t", pane, newWork(now), "set-option -p -t "+pane+" "+featureAI.MarkTurn+" "+at, ";")
	}
	return append(argv,
		"set-option", "-p", "-t", pane, featureAI.MarkPID, tool, ";",
		"set-option", "-p", "-t", pane, featureAI.MarkState, state+" "+at)
}
