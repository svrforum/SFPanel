package cron

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/labstack/echo/v4"

	"github.com/svrforum/SFPanel/internal/api/response"
)

// Run is when cron last started a command of root's crontab.
type Run struct {
	Command string    `json:"command"`
	At      time.Time `json:"at"`
}

// Timer is a systemd timer somebody made on this server: its file is in
// /etc/systemd/system. Those a package brings are the distribution's own work.
type Timer struct {
	Unit        string     `json:"unit"`
	Service     string     `json:"service"`
	Description string     `json:"description"`
	Last        *time.Time `json:"last,omitempty"`
	Next        *time.Time `json:"next,omitempty"`
	// Result is what became of the last run: "success", "failed" or "running";
	// "" before there was one.
	Result   string `json:"result"`
	ExitCode int    `json:"exit_code,omitempty"`
}

type runsResponse struct {
	// Readable is false where the server keeps no record of cron's runs.
	Readable bool    `json:"readable"`
	Runs     []Run   `json:"runs"`
	Timers   []Timer `json:"timers"`
}

const runsBack = 8 * 24 * time.Hour

var (
	syslogFile   = "/var/log/syslog"
	ownUnitsPath = "/etc/systemd/system"
)

// GetRuns answers when each command of root's crontab was last started, and
// how the timers made on this server last ended. cron records that it started
// a command and not how it went, so nothing here says that one succeeded.
// GET /cron/runs
func (h *Handler) GetRuns(c echo.Context) error {
	ctx, cancel := context.WithTimeout(c.Request().Context(), 20*time.Second)
	defer cancel()
	readable, log := h.cronLog(ctx)
	return response.OK(c, runsResponse{Readable: readable, Runs: lastRuns(log), Timers: h.ownTimers(ctx)})
}

// cronLog is cron's part of the journal, or of syslog where there is none.
func (h *Handler) cronLog(ctx context.Context) (bool, string) {
	if h.Cmd.Exists("journalctl") {
		out, err := h.Cmd.RunCtx(ctx, "journalctl", "SYSLOG_IDENTIFIER=CRON", "SYSLOG_IDENTIFIER=CROND",
			"--since", time.Now().Add(-runsBack).Format(time.DateTime), "-o", "short-iso", "--no-pager", "-q")
		if err == nil && strings.TrimSpace(out) != "" {
			return true, out
		}
		if err == nil {
			// Nothing of cron's: the journal answers all the same.
			if _, statErr := os.Stat(syslogFile); statErr != nil {
				return true, ""
			}
		}
	}
	out, err := h.Cmd.RunCtx(ctx, "grep", "-a", "CRON", syslogFile)
	return err == nil, out
}

// cronLine is one start of a command of root's: "<time> host CRON[123]: (root) CMD (the command)".
var cronLine = regexp.MustCompile(`^(\S+(?:\s+\d+ \d\d:\d\d:\d\d)?) .*?: \(root\) CMD \((.*)\)$`)

func lastRuns(log string) []Run {
	at := map[string]time.Time{}
	for _, line := range strings.Split(log, "\n") {
		m := cronLine.FindStringSubmatch(strings.TrimRight(line, "\r "))
		if m == nil {
			continue
		}
		when, ok := parseLogTime(m[1], time.Now())
		command := strings.TrimSpace(m[2])
		if ok && when.After(at[command]) {
			at[command] = when
		}
	}
	runs := make([]Run, 0, len(at))
	for command, when := range at {
		runs = append(runs, Run{Command: command, At: when})
	}
	slices.SortFunc(runs, func(a, b Run) int { return strings.Compare(a.Command, b.Command) })
	return runs
}

// parseLogTime reads the journal's and newer syslog's ISO time, and the old
// syslog's "Dec  6 03:00:01", which names no year.
func parseLogTime(s string, now time.Time) (time.Time, bool) {
	for _, layout := range []string{time.RFC3339, "2006-01-02T15:04:05-0700", time.RFC3339Nano} {
		if t, err := time.Parse(layout, s); err == nil {
			return t, true
		}
	}
	t, err := time.ParseInLocation("Jan 2 15:04:05", strings.Join(strings.Fields(s), " "), now.Location())
	if err != nil {
		return time.Time{}, false
	}
	t = t.AddDate(now.Year(), 0, 0)
	if t.After(now.Add(24 * time.Hour)) {
		t = t.AddDate(-1, 0, 0)
	}
	return t, true
}

// ownTimers reads the timers whose own file stands in /etc/systemd/system.
func (h *Handler) ownTimers(ctx context.Context) []Timer {
	timers := []Timer{}
	files, _ := filepath.Glob(filepath.Join(ownUnitsPath, "*.timer"))
	names := []string{}
	for _, f := range files {
		// A link leads to a package's file, or to /dev/null for a masked one.
		if fi, err := os.Lstat(f); err == nil && fi.Mode().IsRegular() {
			names = append(names, filepath.Base(f))
		}
	}
	if len(names) == 0 || !h.Cmd.Exists("systemctl") {
		return timers
	}
	out, err := h.Cmd.RunCtx(ctx, "systemctl", append([]string{"show", "--timestamp=unix", "-p", "Id,Unit,Description,LastTriggerUSec,NextElapseUSecRealtime", "--"}, names...)...)
	if err != nil {
		return timers
	}
	services := []string{}
	for _, p := range showBlocks(out) {
		t := Timer{Unit: p["Id"], Service: p["Unit"], Description: p["Description"], Last: unixTime(p["LastTriggerUSec"]), Next: unixTime(p["NextElapseUSecRealtime"])}
		if t.Unit == "" {
			continue
		}
		timers = append(timers, t)
		if t.Service != "" {
			services = append(services, t.Service)
		}
	}
	if len(services) == 0 {
		return timers
	}
	out, err = h.Cmd.RunCtx(ctx, "systemctl", append([]string{"show", "-p", "Id,Description,Result,ExecMainStatus,ActiveState", "--"}, services...)...)
	if err != nil {
		return timers
	}
	state := map[string]map[string]string{}
	for _, p := range showBlocks(out) {
		state[p["Id"]] = p
	}
	for i := range timers {
		p, ok := state[timers[i].Service]
		if !ok {
			continue
		}
		if p["Description"] != "" && p["Description"] != timers[i].Service {
			timers[i].Description = p["Description"]
		}
		switch {
		case timers[i].Last == nil:
		case p["ActiveState"] == "activating" || p["ActiveState"] == "active":
			timers[i].Result = "running"
		case p["Result"] == "success":
			timers[i].Result = "success"
		default:
			timers[i].Result = "failed"
			timers[i].ExitCode, _ = strconv.Atoi(p["ExecMainStatus"])
		}
	}
	return timers
}

// showBlocks reads what systemctl show answers for several units: a block of
// Name=value lines for each, with an empty line between.
func showBlocks(out string) []map[string]string {
	blocks := []map[string]string{}
	for _, block := range strings.Split(strings.TrimSpace(out), "\n\n") {
		p := map[string]string{}
		for _, line := range strings.Split(block, "\n") {
			if name, value, ok := strings.Cut(line, "="); ok {
				p[name] = value
			}
		}
		blocks = append(blocks, p)
	}
	return blocks
}

// unixTime reads "@1766703600", nil for a timer that never went off.
func unixTime(s string) *time.Time {
	n, err := strconv.ParseInt(strings.TrimPrefix(s, "@"), 10, 64)
	if err != nil || n <= 0 {
		return nil
	}
	t := time.Unix(n, 0)
	return &t
}

// asCron splits a command as cron does: the first % that is not written \% ends
// it, and the rest, a line for each further %, is what it reads. "Run now"
// handed the whole text to the shell, so a command that cron breaks off at
// $(date +%F) worked there and failed at night.
func asCron(command string) (run, stdin string) {
	var parts []string
	var cur strings.Builder
	for i := 0; i < len(command); i++ {
		switch {
		case command[i] == '\\' && i+1 < len(command) && command[i+1] == '%':
			cur.WriteByte('%')
			i++
		case command[i] == '%':
			parts = append(parts, cur.String())
			cur.Reset()
		default:
			cur.WriteByte(command[i])
		}
	}
	parts = append(parts, cur.String())
	if len(parts) == 1 {
		return parts[0], ""
	}
	return parts[0], strings.Join(parts[1:], "\n") + "\n"
}
