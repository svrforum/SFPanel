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

	"golang.org/x/sys/unix"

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

// stillRuns is whether the process still has the word on its command line. That
// of a pane is the tool's wrapper until the tool has ended, and then, under the
// same number, a plain shell (toolWrapper). One that cannot be looked at is taken
// for what it was.
func stillRuns(number, word string) bool {
	pid, err := strconv.Atoi(number)
	if err != nil || pid <= 0 {
		return true
	}
	line, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/cmdline")
	return err != nil || bytes.Contains(line, []byte(word))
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

// clockTicks is how many of its ticks /proc has to a second, on every kind of
// machine there is a Go for.
const clockTicks = 100

// StartedAt is when this process was started, which for a hook is when Claude
// Code ran it. Its own clock reads later: on a busy machine it is a quarter of a
// second until its first line runs, and half a second at times. Somebody who
// saw the question it is about to write down can have answered it by then, and
// the answer would count as before.
func StartedAt() time.Time {
	p, err := readProcess(os.Getpid())
	var boot unix.Timespec
	now, cerr := time.Now(), unix.ClockGettime(unix.CLOCK_BOOTTIME, &boot)
	ticks, terr := strconv.ParseInt(p.start, 10, 64)
	age := time.Duration(boot.Nano()) - time.Duration(ticks)*(time.Second/clockTicks)
	if err != nil || cerr != nil || terr != nil || age < 0 || age > hookTimeout*time.Second { // no hook gets older
		return now
	}
	return now.Add(-age)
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
func (h *Handler) putRight(acct Account, id, tool string, w liveWindow, st sessionState) {
	var argv []string
	word, stamp, _ := strings.Cut(w.Mark, " ")
	switch killed := w.Writer == writerGone && w.Mark != ""; {
	case killed && !w.atShell():
		argv = takeOffKilled(id, w.PID)
	case killed && st.Reason == ReasonError && word != ReasonError:
		argv = markKilled(id, w.PID, st.Since)
	case !w.atShell():
	case word == saidStarted:
		argv = takeOffEnded(id, MarkState, word+" "+Stamp(epoch(stamp)))
	case tool == ToolCodex && w.BellKept:
		argv = takeOffEnded(id, MarkBell, Stamp(w.BellAt))
	}
	if _, held := h.held.Load(id); held || argv == nil {
		return // held: 다시 실행 has typed the next tool there, and the shell has not started it yet
	}
	// One at a time to an account, and the next one at the next read: each is a few
	// processes, and how many sessions there are to put right is the account's to
	// say.
	if _, at := h.righting.LoadOrStore(acct.Name, true); at {
		return
	}
	safe.Go("ai-marks", func() {
		defer h.righting.Delete(acct.Name)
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
		"set-option -p -t " + id + " " + MarkState + " '" + ReasonError + " " + Stamp(at) + "'"}
}

// takeOffKilled takes the marks of a tool that was killed off its pane, once
// something else runs there: the shell that is there after that is no longer the
// one the kill has left. Between the list that was read and this the pane goes
// on, so tmux looks again. Another tool may have written its own marks; and with
// a shell in front it was only now that the tool was killed, which the next list
// is to find.
func takeOffKilled(id, pid string) []string {
	return []string{"if-shell", "-F", "-t", id, "#{?" + atShellNow + ",0,#{==:#{" + MarkPID + "}," + pid + "}}",
		"set-option -p -u -t " + id + " " + MarkState + " ; set-option -p -u -t " + id + " " + MarkTurn + " ; set-option -p -u -t " + id + " " + MarkPID + " ; set-option -p -u -t " + id + " " + MarkAsker}
}

// takeOffEnded takes off the pane what said that the tool there tells its state
// (liveWindow.reports), once that has ended: what somebody starts there next, by
// hand, does not.
func takeOffEnded(id, mark, value string) []string {
	return []string{"if-shell", "-F", "-t", id, "#{&&:" + atShellNow + ",#{==:#{" + mark + "}," + value + "}}",
		"set-option -p -u -t " + id + " " + mark}
}
