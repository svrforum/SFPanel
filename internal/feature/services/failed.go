package services

import (
	"context"
	"fmt"
	"maps"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"

	"github.com/svrforum/SFPanel/internal/common/exec"
	"github.com/svrforum/SFPanel/internal/monitor"
)

// Failed is a service that is down, or that keeps dying.
type Failed struct {
	Unit    string
	Code    int // what its process ended with, 128 and the signal for one that was killed
	Since   time.Time
	Looping bool
}

// Watch tells which services have failed. systemd says how often it has
// restarted one, not when, so the watch remembers when that number grew.
type Watch struct {
	Cmd exec.Commander
	Now func() time.Time // nil for the clock

	mu    sync.Mutex
	units map[string]*restarts
}

type restarts struct {
	count int
	at    []time.Time
}

// systemdDir is there on a host that systemd runs. A var for the tests.
var systemdDir = "/run/systemd/system"

var showProperties = "Id,ActiveState,UnitFileState,FragmentPath,ExecMainCode,ExecMainStatus,NRestarts,StateChangeTimestampMonotonic"

// Failed reads every service once. None on a host without systemd.
func (w *Watch) Failed(ctx context.Context) ([]Failed, error) {
	if _, err := os.Stat(systemdDir); err != nil || !w.Cmd.Exists("systemctl") {
		return nil, nil
	}
	out, err := w.Cmd.RunCtx(ctx, "systemctl", "show", "-p", showProperties, "*.service")
	if err != nil {
		return nil, fmt.Errorf("systemctl show: %w", err)
	}
	now := time.Now()
	if w.Now != nil {
		now = w.Now()
	}
	var mono unix.Timespec
	_ = unix.ClockGettime(unix.CLOCK_MONOTONIC, &mono)

	w.mu.Lock()
	defer w.mu.Unlock()
	if w.units == nil {
		w.units = map[string]*restarts{}
	}
	var failed []Failed
	seen := map[string]bool{}
	for _, block := range strings.Split(strings.TrimSpace(out), "\n\n") {
		p := map[string]string{}
		for _, line := range strings.Split(block, "\n") {
			key, value, _ := strings.Cut(line, "=")
			p[key] = value
		}
		unit := p["Id"]
		// A distribution's one-off jobs fail on nearly every host and mean
		// nothing; what starts at boot, or was put there by hand, does.
		if unit == "" || !strings.HasPrefix(p["UnitFileState"], "enabled") && !strings.HasPrefix(p["FragmentPath"], "/etc/systemd/system/") {
			continue
		}
		seen[unit] = true
		loop := w.restarted(unit, p["NRestarts"], now)
		if since, ok := monitor.LoopSince(loop, now); ok {
			failed = append(failed, Failed{Unit: unit, Code: exitCode(p), Since: since, Looping: true})
			continue
		}
		if p["ActiveState"] != "failed" {
			continue
		}
		f := Failed{Unit: unit, Code: exitCode(p)}
		if us, err := strconv.ParseInt(p["StateChangeTimestampMonotonic"], 10, 64); err == nil && us > 0 {
			f.Since = now.Add(-max(0, time.Duration(mono.Nano())-time.Duration(us)*time.Microsecond)).Truncate(time.Second)
		}
		failed = append(failed, f)
	}
	maps.DeleteFunc(w.units, func(unit string, _ *restarts) bool { return !seen[unit] })
	return failed, nil
}

// Run reads the services once a minute, for a restart to be noticed in the
// minute it happened in, whoever asks and when.
func (w *Watch) Run(ctx context.Context) {
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			reading, cancel := context.WithTimeout(ctx, 10*time.Second)
			_, _ = w.Failed(reading)
			cancel()
		}
	}
}

// restarted notes what is new in systemd's count and is when it grew. A count
// that falls begins anew: somebody started the service.
func (w *Watch) restarted(unit, count string, now time.Time) []time.Time {
	n, err := strconv.Atoi(count)
	if err != nil {
		return nil
	}
	r := w.units[unit]
	if r == nil || n < r.count {
		w.units[unit] = &restarts{count: n}
		return nil
	}
	for range min(n-r.count, 10) {
		r.at = append(r.at, now)
	}
	r.count = n
	for len(r.at) > 0 && now.Sub(r.at[0]) > monitor.LoopMemory {
		r.at = r.at[1:]
	}
	return r.at
}

func exitCode(p map[string]string) int {
	status, _ := strconv.Atoi(p["ExecMainStatus"])
	if code := p["ExecMainCode"]; code == "2" || code == "3" { // CLD_KILLED, CLD_DUMPED
		return 128 + status
	}
	return status
}
