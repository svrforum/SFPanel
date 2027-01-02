package disk

import (
	"context"
	"log/slog"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/svrforum/SFPanel/internal/common/exec"
	"github.com/svrforum/SFPanel/internal/common/safe"
)

// systemd tries the network drives of /etc/fstab once, at boot. When the
// network or the NAS comes up later than that, the drive stays away until
// somebody notices. These are tried again until they are there.
//
// Only a drive whose mount unit is "failed" is: that is one systemd could not
// mount. One that was unmounted on purpose is "inactive" and is left alone.

const (
	reconnectEvery = time.Minute
	// A NAS that stays off is asked ever less often, up to this.
	reconnectAtMost = 15 * time.Minute
)

type shareReconnector struct {
	h     *Handler
	tries map[string]*shareTry // by mount point
}

type shareTry struct {
	next time.Time
	wait time.Duration
	told bool // the folder that is not empty was logged
}

// StartShareReconnector keeps trying the network drives that failed to mount.
func StartShareReconnector(ctx context.Context, cmd exec.Commander) {
	if !cmd.Exists("systemctl") || !cmd.Exists("systemd-escape") {
		return
	}
	r := &shareReconnector{h: &Handler{Cmd: cmd}, tries: map[string]*shareTry{}}
	safe.Go("disk-share-reconnector", func() {
		ticker := time.NewTicker(reconnectEvery)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-ticker.C:
				r.sweep(ctx, now)
			}
		}
	})
}

// missingShares are the mount points of the wanted drives with nothing mounted.
func missingShares() ([]string, error) {
	want, err := wantedShares()
	if err != nil || len(want) == 0 {
		return nil, err
	}
	mounts, err := readMountTable()
	if err != nil {
		return nil, err
	}
	var missing []string
	for _, w := range want {
		if !slices.ContainsFunc(mounts, func(m mountEntry) bool { return m.mountPoint == w.mountPoint }) {
			missing = append(missing, w.mountPoint)
		}
	}
	return missing, nil
}

func (r *shareReconnector) sweep(ctx context.Context, now time.Time) {
	missing, err := missingShares()
	if err != nil {
		slog.Warn("could not read which network drives are missing", "component", "disk", "error", err)
		return
	}
	for mp := range r.tries {
		if !slices.Contains(missing, mp) {
			delete(r.tries, mp)
		}
	}
	for _, mp := range missing {
		try := r.tries[mp]
		if try != nil && now.Before(try.next) {
			continue
		}
		if !r.failedToMount(ctx, mp) {
			delete(r.tries, mp)
			continue
		}
		if try == nil {
			try = &shareTry{wait: reconnectEvery}
			r.tries[mp] = try
		}
		// Something wrote into the folder while the drive was away. Mounting
		// over it would hide those files, so that is left to the operator.
		if files, err := os.ReadDir(mp); err == nil && len(files) > 0 {
			if !try.told {
				slog.Warn("network drive not reconnected: its folder is not empty", "component", "disk", "mount_point", mp)
				try.told = true
			}
			continue
		}
		r.reconnect(ctx, mp, try, now)
	}
}

// failedToMount tells whether systemd tried to mount the drive and could not.
func (r *shareReconnector) failedToMount(ctx context.Context, mp string) bool {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	unit, err := r.h.Cmd.RunCtx(ctx, "systemd-escape", "-p", "--suffix=mount", mp)
	if err != nil {
		return false
	}
	state, err := r.h.Cmd.RunCtx(ctx, "systemctl", "show", "-p", "ActiveState", "--value", strings.TrimSpace(unit))
	return err == nil && strings.TrimSpace(state) == "failed"
}

func (r *shareReconnector) reconnect(ctx context.Context, mp string, try *shareTry, now time.Time) {
	// Held while mounting, so that a drive being removed is not mounted again
	// behind its removal. Whether it is still wanted is asked under the lock.
	fstabMu.Lock()
	defer fstabMu.Unlock()
	if missing, err := missingShares(); err != nil || !slices.Contains(missing, mp) {
		return
	}
	err := os.MkdirAll(mp, 0o755)
	out := ""
	if err == nil {
		name, args := inHostMountNS("mount", mp)
		out, err = r.h.runBoundedCtx(ctx, name, args...)
	}
	// With nofail, mount(8) says all is well when the server is not there.
	if err == nil && isMountedAt(mp) {
		delete(r.tries, mp)
		slog.Info("network drive reconnected", "component", "disk", "mount_point", mp)
		return
	}
	if try.wait == reconnectEvery {
		slog.Warn("network drive still cannot be mounted, trying again later", "component", "disk",
			"mount_point", mp, "error", err, "output", strings.TrimSpace(out))
	}
	try.next = now.Add(try.wait)
	try.wait = min(2*try.wait, reconnectAtMost)
}
