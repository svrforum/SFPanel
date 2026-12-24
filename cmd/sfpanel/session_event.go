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
	left := "#{||:" + featureAI.StateIs(featureAI.ReasonBackground) + "," + featureAI.StateIs(featureAI.SaidShells) + "}"
	untouched := "#{e|<|:#{session_activity}," + strconv.FormatInt(now.Add(-typedWithin).Unix(), 10) + "}"
	return "#{?#{||:" + featureAI.StateIs(featureAI.SaidWorking) + ",#{&&:" + left + "," + untouched + "}},0,1}"
}

// sessionEventInput is all that is looked at of a hook's input, which also
// holds the prompt, the answer or the command.
type sessionEventInput struct {
	Tool       string `json:"tool_name"`
	Notice     string `json:"notification_type"`
	Background []struct {
		Type string `json:"type"`
	} `json:"background_tasks"`
	Scheduled []json.RawMessage `json:"session_crons"`
}

// left is the state a turn leaves behind that has ended. Only shells are known
// to run for ever; whatever else there is goes on with the work and starts a
// turn when it is done, and so does what is scheduled.
func (in sessionEventInput) left() string {
	switch {
	case len(in.Scheduled) > 0:
		return featureAI.ReasonBackground
	case len(in.Background) == 0:
		return featureAI.ReasonDone
	}
	for _, task := range in.Background {
		if task.Type != "shell" && task.Type != "monitor" {
			return featureAI.ReasonBackground
		}
	}
	return featureAI.SaidShells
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
// decoded only for the events whose meaning is in it.
func sessionEventCommand(args []string, stdin io.Reader) {
	var input sessionEventInput
	i := -1
	if len(args) > 0 {
		i = slices.IndexFunc(featureAI.ClaudeEvents, func(ev featureAI.ClaudeEvent) bool { return ev.Name == args[0] })
		if slices.Contains([]string{"Stop", "PermissionRequest", "Notification"}, args[0]) {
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
	// client is killed, and Commander gives that two seconds more, which is all
	// that is left of the hook's five.
	_ = exec.CommandContext(ctx, "tmux", argv...).Run()
}

// sessionEventMarks is what tmux is told for an event of tool's, one command
// line for all of it: nil for one that changes nothing.
func sessionEventMarks(ev featureAI.ClaudeEvent, input sessionEventInput, pane, tool string, now time.Time) []string {
	if ev.State == "" {
		return featureAI.ClearMarks(pane)
	}
	// unless is a tmux condition under which the pane keeps the state it has. A
	// session that waits for an answer goes on waiting when the turn around it
	// ends, or when the next of its subagents asks: that is no new wait, and
	// nobody is told of it once more.
	state, unless := ev.State, ""
	switch ev.Name {
	case "Stop":
		if state = input.left(); state != featureAI.ReasonDone {
			unless = featureAI.Unanswered
		}
	case "PermissionRequest":
		// Comes for the question tool as well, right after the PreToolUse that
		// wrote the question down. It is not an approval.
		if input.Tool == featureAI.AskTool {
			return nil
		}
		unless = featureAI.Unanswered
	case "Notification":
		switch input.Notice {
		case featureAI.NoticePermission:
			// Nor is this one, which does not say what for.
			unless = "#{||:" + featureAI.Unanswered + "," + featureAI.StateIs(featureAI.ReasonQuestion) + "}"
		case featureAI.NoticeForm, featureAI.NoticeURL:
			state = featureAI.ReasonQuestion
		default:
			return nil
		}
	}
	at := strconv.FormatInt(now.Unix(), 10)
	if unless != "" {
		return []string{"if-shell", "-F", "-t", pane, "#{?" + unless + ",0,1}",
			"set-option -p -t " + pane + " " + featureAI.MarkPID + " '" + tool + "' ; set-option -p -t " + pane + " " + featureAI.MarkState + " '" + state + " " + at + "'"}
	}
	var argv []string
	if ev.Name == "UserPromptSubmit" {
		argv = append(argv, "if-shell", "-F", "-t", pane, newWork(now), "set-option -p -t "+pane+" "+featureAI.MarkTurn+" "+at, ";")
	}
	return append(argv,
		"set-option", "-p", "-t", pane, featureAI.MarkPID, tool, ";",
		"set-option", "-p", "-t", pane, featureAI.MarkState, state+" "+at)
}
