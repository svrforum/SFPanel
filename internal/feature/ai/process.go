package ai

import (
	"bytes"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/svrforum/SFPanel/internal/common/safe"
)

// A tool that is killed takes no mark off its pane, and the next one started
// there by hand has no hooks that would write over them. So the tool's process
// is written down beside what it says (MarkPID), and what it said is read only
// while it is the one the pane shows. Where a shell is all that is left of it,
// what it said last is that it was killed (shellState).

// writer is what has become of the tool that wrote a pane's marks.
type writer int

const (
	writerThere writer = iota // it has the pane's terminal; or nobody can tell
	writerAside               // it is suspended, and the terminal is another's
	writerGone                // it has ended and took nothing back: it was killed
)

// process is what is asked of /proc about one.
type process struct {
	parent int
	start  string // in clock ticks since the boot: with the number, no other process since then has it
	job    bool   // what somebody started at a terminal: it has one, and leads its process group
	aside  bool   // it has a terminal, and what is typed there goes to another group
}

func readProcess(pid int) (process, error) {
	path := "/proc/" + strconv.Itoa(pid) + "/stat"
	b, err := os.ReadFile(path)
	if err != nil {
		return process{}, err
	}
	// "<number> (<name>) <state> <parent> <group> <session> <terminal> <group in
	// front there> …", and the start is the 22nd of them. The name is the
	// program's to choose, brackets and blanks included, but nothing after it is.
	f := strings.Fields(string(b[bytes.LastIndexByte(b, ')')+1:]))
	if len(f) < 20 {
		return process{}, fmt.Errorf("ai: %s has %d fields after the name", path, len(f))
	}
	parent, err := strconv.Atoi(f[1])
	if err != nil {
		return process{}, fmt.Errorf("ai: %s: %w", path, err)
	}
	group, terminal, front := f[2], f[4] != "0", f[5]
	return process{parent: parent, start: f[19], job: terminal && group == strconv.Itoa(pid), aside: terminal && group != front}, nil
}

// ToolPID is the tool this process is a hook of, as MarkPID has it: "<number>
// <start>", or "" where none is found. Claude Code runs a hook by a shell, in a
// session of its own without a terminal. So the tool is the nearest of the
// processes above that is a job somebody started at one.
func ToolPID() string {
	for pid := os.Getppid(); pid > 1; {
		p, err := readProcess(pid)
		if err != nil {
			return ""
		}
		if p.job {
			return strconv.Itoa(pid) + " " + p.start
		}
		pid = p.parent
	}
	return ""
}

// pidMark is a MarkPID as a hook writes it. The account can write anything else
// there, and what passes here goes into a command that tmux parses.
var pidMark = regexp.MustCompile(`^[1-9][0-9]* [0-9]+$`)

// writerOf is what has become of the tool that a MarkPID names. A mark that
// names none, or a process that cannot be looked at, leaves what it says to be
// read as if nobody had asked.
func writerOf(mark string) writer {
	if !pidMark.MatchString(mark) {
		return writerThere
	}
	number, start, _ := strings.Cut(mark, " ")
	pid, err := strconv.Atoi(number)
	if err != nil {
		return writerThere
	}
	p, err := readProcess(pid)
	switch {
	case errors.Is(err, os.ErrNotExist), errors.Is(err, syscall.ESRCH):
		return writerGone
	case err != nil:
		return writerThere
	case p.start != start:
		return writerGone // the number is another's by now
	case p.aside:
		return writerAside
	}
	return writerThere
}

// putRight has tmux correct the marks of a tool that is not there any more. The
// state the pane was just read in is right already; this is for the next time,
// when somebody has typed at the shell or started something else there.
func (h *Handler) putRight(acct Account, id string, w liveWindow, st sessionState) {
	if w.Writer != writerGone || w.Mark == "" {
		return
	}
	var argv []string
	switch {
	case !w.atShell():
		argv = takeOffKilled(id, w.PID)
	case st.Reason == ReasonError && !strings.HasPrefix(w.Mark, ReasonError+" "):
		argv = markKilled(id, w.PID, st.Since)
	default:
		return
	}
	if _, at := h.righting.LoadOrStore(id, true); at {
		return
	}
	safe.Go("ai-marks", func() {
		defer h.righting.Delete(id)
		if _, err := h.tmux(acct, argv...); err != nil {
			slog.Debug("tmux put a pane's marks right", "component", "ai", "session", id, "err", err)
		}
	})
}

// atShellNow is atShell as a tmux condition.
var atShellNow = "#{m/r:^(" + strings.Join(slices.Sorted(maps.Keys(shellNames)), "|") + ")$,#{pane_current_command}}"

// markKilled writes down when a tool was found to have been killed, in the place
// of what it was at. That time would otherwise be the last thing the shell has
// drawn, and move with every prompt.
func markKilled(id, pid string, at time.Time) []string {
	return []string{"if-shell", "-F", "-t", id, "#{==:#{" + MarkPID + "}," + pid + "}",
		"set-option -p -t " + id + " " + MarkState + " '" + ReasonError + " " + unix(at) + "'"}
}

// takeOffKilled takes the marks of a tool that was killed off its pane, once
// something else runs there: the shell that is there after that is no longer the
// one the kill has left. Between the list that was read and this the pane goes
// on, so tmux looks again. Another tool may have written its own marks; and with
// a shell in front it was only now that the tool was killed, which the next list
// is to find.
func takeOffKilled(id, pid string) []string {
	return []string{"if-shell", "-F", "-t", id, "#{?" + atShellNow + ",0,#{==:#{" + MarkPID + "}," + pid + "}}",
		"set-option -p -u -t " + id + " " + MarkState + " ; set-option -p -u -t " + id + " " + MarkTurn + " ; set-option -p -u -t " + id + " " + MarkPID}
}
