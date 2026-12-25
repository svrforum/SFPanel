package packages

import (
	"context"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/svrforum/SFPanel/internal/common/exec"
	"github.com/svrforum/SFPanel/internal/common/safe"
)

// Pending is what apt has ready for this host by the lists it has.
type Pending struct{ Total, Security int }

// ReadPending counts the packages that can be updated, without fetching new
// lists: that is the operator's to do, or unattended-upgrades'.
func ReadPending(ctx context.Context, cmd exec.Commander) (Pending, error) {
	out, err := cmd.RunWithEnvCtx(ctx, exec.AptParseEnv(), "apt", "list", "--upgradable")
	if err != nil {
		return Pending{}, err
	}
	var p Pending
	for _, line := range strings.Split(out, "\n") {
		if parseUpgradableLine(strings.TrimSpace(line)) == nil {
			continue
		}
		p.Total++
		_, rest, _ := strings.Cut(line, "/")
		if suites, _, _ := strings.Cut(rest, " "); strings.Contains(suites, "-security") {
			p.Security++
		}
	}
	return p, nil
}

// What apt answers from. It is asked again when one of them has changed.
var aptStamps = []string{"/var/lib/apt/lists", "/var/lib/dpkg/status"}

// PendingWatch keeps the count: apt takes a second or more to work it out, too
// long for whoever asks what needs attention.
type PendingWatch struct {
	Cmd exec.Commander

	mu      sync.Mutex
	last    Pending
	known   bool
	stamp   time.Time
	reading bool
}

// Latest is the last count, unknown until there is one, and has it taken anew
// in the background where apt's own files say that it is out of date.
func (w *PendingWatch) Latest() (p Pending, known bool) {
	if !w.Cmd.Exists("apt") {
		return Pending{}, true
	}
	var stamp time.Time
	for _, path := range aptStamps {
		if fi, err := os.Stat(path); err == nil && fi.ModTime().After(stamp) {
			stamp = fi.ModTime()
		}
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.reading && (!w.known || !stamp.Equal(w.stamp)) {
		w.reading = true
		safe.Go("packages-pending", func() {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()
			p, err := ReadPending(ctx, w.Cmd)
			w.mu.Lock()
			defer w.mu.Unlock()
			w.reading = false
			if err == nil {
				w.last, w.known, w.stamp = p, true, stamp
			}
		})
	}
	return w.last, w.known
}
