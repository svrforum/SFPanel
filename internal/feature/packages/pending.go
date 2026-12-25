package packages

import (
	"context"
	"net/http"
	"os"
	"sync"
	"time"

	"github.com/labstack/echo/v4"
	"github.com/svrforum/SFPanel/internal/api/response"
	"github.com/svrforum/SFPanel/internal/common/exec"
	"github.com/svrforum/SFPanel/internal/common/safe"
)

// Pending is what apt has ready for this host by the lists it has.
type Pending struct{ Total, Security int }

// ReadPending counts the packages that can be updated, without fetching new
// lists: that is the operator's to do, or unattended-upgrades'.
func ReadPending(ctx context.Context, cmd exec.Commander) (Pending, error) {
	list, err := listPending(ctx, cmd)
	if err != nil {
		return Pending{}, err
	}
	return count(list), nil
}

func listPending(ctx context.Context, cmd exec.Commander) ([]PackageInfo, error) {
	out, err := cmd.RunWithEnvCtx(ctx, exec.AptParseEnv(), "apt", "list", "--upgradable")
	if err != nil {
		return nil, err
	}
	return parseUpgradablePackages(out), nil
}

func count(list []PackageInfo) Pending {
	p := Pending{Total: len(list)}
	for _, pkg := range list {
		if pkg.Security {
			p.Security++
		}
	}
	return p
}

const aptLists = "/var/lib/apt/lists"

var rebootRequiredFile = "/var/run/reboot-required"

// PendingUpdates answers what can be updated by the lists the host already
// has, when those are from, and whether a restart is still owed for updates
// that were installed. It fetches nothing, so the page can ask on opening.
// GET /packages/pending
func (h *Handler) PendingUpdates(c echo.Context) error {
	list, err := listPending(c.Request().Context(), h.Cmd)
	if err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrAPTError,
			"Failed to list updates: "+response.SanitizeOutput(err.Error()))
	}
	p := count(list)
	data := map[string]interface{}{"updates": list, "total": p.Total, "security": p.Security}
	if fi, err := os.Stat(aptLists); err == nil {
		data["lists_at"] = fi.ModTime().UTC().Format(time.RFC3339)
	}
	if fi, err := os.Stat(rebootRequiredFile); err == nil {
		data["reboot_required_since"] = fi.ModTime().UTC().Format(time.RFC3339)
	}
	return response.OK(c, data)
}

// What apt answers from. It is asked again when one of them has changed.
var aptStamps = []string{aptLists, "/var/lib/dpkg/status"}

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
