package ai

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"syscall"
)

// A tool that is killed takes no mark off its pane, and the next one started
// there by hand has no hooks that would write over them. So the tool's process
// is written down beside what it says (MarkPID), and what it said is read only
// while it is the one the pane shows.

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

// writerOf is what has become of the tool that a MarkPID names. A mark that
// names none, or a process that cannot be looked at, leaves what it says to be
// read as if nobody had asked.
func writerOf(mark string) writer {
	number, start, _ := strings.Cut(mark, " ")
	pid, err := strconv.Atoi(number)
	if err != nil || pid <= 0 {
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
