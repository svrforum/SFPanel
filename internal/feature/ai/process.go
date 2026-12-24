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
// is written down beside what it says (MarkPID), and the word of one that is no
// more is not read.

// process is what is asked of /proc about one.
type process struct {
	parent int
	start  string // in clock ticks since the boot: with the number, no other process since then has it
	job    bool   // what somebody started at a terminal: it has one, and leads its process group
}

func readProcess(pid int) (process, error) {
	path := "/proc/" + strconv.Itoa(pid) + "/stat"
	b, err := os.ReadFile(path)
	if err != nil {
		return process{}, err
	}
	// "<number> (<name>) <state> <parent> <group> <session> <terminal> …", and
	// the start is the 22nd of them. The name is the program's to choose, brackets
	// and blanks included, but nothing after it is.
	f := strings.Fields(string(b[bytes.LastIndexByte(b, ')')+1:]))
	if len(f) < 20 {
		return process{}, fmt.Errorf("ai: %s has %d fields after the name", path, len(f))
	}
	parent, err := strconv.Atoi(f[1])
	if err != nil {
		return process{}, fmt.Errorf("ai: %s: %w", path, err)
	}
	return process{parent: parent, start: f[19], job: f[4] != "0" && f[2] == strconv.Itoa(pid)}, nil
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

// gone is whether the process that a MarkPID names has ended. Not for a mark
// that names none, nor for a process that cannot be looked at: what it says is
// read as if nobody had asked.
func gone(mark string) bool {
	number, start, _ := strings.Cut(mark, " ")
	pid, err := strconv.Atoi(number)
	if err != nil || pid <= 0 {
		return false
	}
	p, err := readProcess(pid)
	if err != nil {
		return errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ESRCH)
	}
	return p.start != start
}
