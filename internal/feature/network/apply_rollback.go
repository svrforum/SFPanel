package network

import (
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/svrforum/SFPanel/internal/common/exec"
)

// netplanRollbackTimeout is how long an applied network change has to be
// confirmed before it is undone.
//
// Sixty seconds, matching the tuning module. Long enough for a page to reload
// over the new configuration and send one request; short enough that an
// operator who has just cut themselves off is not waiting on it.
const netplanRollbackTimeout = 60 * time.Second

// netplanRollback holds the files to put back if a confirmation never comes.
//
// ApplyNetplan's own comment has always named this risk — "remote admins who
// misconfigure their primary interface shouldn't be able to brick the server
// with one click" — and settled for `generate` catching syntax errors, because
// `netplan try` needs an interactive terminal an HTTP handler does not have.
// That covers a malformed file. It does not cover a perfectly valid one that
// happens to move the host off the address the operator is reaching it on,
// which is the way this actually goes wrong.
//
// The tuning module answered the same problem years ago: apply, arm a timer,
// revert unless someone confirms from a connection that still works. If the
// network came back, the confirmation arrives. If it did not, nothing can
// arrive, and that silence is the signal.
var netplanRollback = struct {
	sync.Mutex
	timer    *time.Timer
	files    map[string][]byte // path -> contents before the apply
	applied  map[string][]byte // path -> contents the apply put into effect
	cmd      exec.Commander
	deadline time.Time
}{}

// netplanBaselinePath keeps the netplan files as they stood before the panel
// first rewrote them after the last confirmed apply: the configuration the
// host last ran on. A var so tests can move it.
//
// Save writes /etc/netplan and Apply only puts it into effect, so by the time
// Apply runs the files are already the new ones. A snapshot taken there
// "restored" the change it was meant to undo (#114). The baseline is on disk
// so that a panel restart between Save and Apply, an update for one, does
// not lose the way back, and 0600 because netplan files can hold Wi-Fi keys.
var netplanBaselinePath = "/var/lib/sfpanel/netplan-baseline.json"

// bootIDPath tells one boot from the next. A var so tests can move it.
var bootIDPath = "/proc/sys/kernel/random/boot_id"

type netplanBaseline struct {
	BootID string            `json:"boot_id"`
	Files  map[string][]byte `json:"files"`
	// Applied is set while an apply waits to be confirmed: the files it put
	// into effect. The countdown itself is in memory, and a panel that stopped
	// in that minute, or a host that rebooted, stayed on an address nobody
	// could reach. The next start takes the countdown up again from this.
	Applied map[string][]byte `json:"applied,omitempty"`
}

func currentBootID() string {
	data, err := os.ReadFile(bootIDPath)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

// recordNetplanBaseline keeps the files as they are now, before a save
// changes them, unless an earlier save since the last confirmed apply
// already did: two saves and then an apply go back to before the first.
func recordNetplanBaseline() error {
	if b, err := loadNetplanBaseline(); err == nil && b != nil {
		return nil
	}
	files, err := snapshotNetplan()
	if err != nil {
		return err
	}
	return writeNetplanBaseline(netplanBaseline{BootID: currentBootID(), Files: files})
}

func writeNetplanBaseline(b netplanBaseline) error {
	data, err := json.Marshal(b)
	if err != nil {
		return err
	}
	dir := filepath.Dir(netplanBaselinePath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".netplan-baseline-")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if err := os.Rename(tmpPath, netplanBaselinePath); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}

// loadNetplanBaseline returns what the first save since the last confirmed
// apply recorded, or nil when there is none. One recorded before the last boot
// is none either: netplan applies /etc/netplan at boot, so after a reboot the
// files on disk are the ones the host is running — unless they were still
// waiting to be confirmed when it went down.
func loadNetplanBaseline() (*netplanBaseline, error) {
	data, err := os.ReadFile(netplanBaselinePath)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var b netplanBaseline
	if err := json.Unmarshal(data, &b); err != nil {
		return nil, err
	}
	if b.BootID != currentBootID() && b.Applied == nil {
		clearNetplanBaseline()
		return nil, nil
	}
	if b.Files == nil {
		b.Files = map[string][]byte{}
	}
	return &b, nil
}

// clearNetplanBaseline drops the baseline once the configuration it guarded
// has been confirmed or rolled back.
func clearNetplanBaseline() {
	if err := os.Remove(netplanBaselinePath); err != nil && !os.IsNotExist(err) {
		slog.Warn("netplan: could not remove the rollback baseline",
			"component", "network", "path", netplanBaselinePath, "error", err)
	}
}

// snapshotNetplan reads every netplan file so they can be restored verbatim.
func snapshotNetplan() (map[string][]byte, error) {
	paths, err := findNetplanFiles()
	if err != nil {
		return nil, err
	}
	out := make(map[string][]byte, len(paths))
	for _, p := range paths {
		data, err := os.ReadFile(p)
		if err != nil {
			return nil, err
		}
		out[p] = data
	}
	return out, nil
}

// netplanApply puts the files on disk into effect. running is what the host ran
// on until now: netplan does not take down a bond its files no longer have
// unless it is told what they had before (--state), so a deleted bond kept its
// cards until the next reboot. A netplan older than the option does without.
func netplanApply(cmd exec.Commander, running map[string][]byte) (string, error) {
	if len(running) == 0 {
		return cmd.Run("netplan", "apply")
	}
	if help, _ := cmd.Run("netplan", "apply", "--help"); !strings.Contains(help, "--state") {
		return cmd.Run("netplan", "apply")
	}
	root, err := os.MkdirTemp("", "sfpanel-netplan-")
	if err != nil {
		slog.Warn("netplan apply: could not write down the previous config, a removed bond may stay until a reboot", "component", "network", "error", err)
		return cmd.Run("netplan", "apply")
	}
	defer func() { _ = os.RemoveAll(root) }()
	dir := filepath.Join(root, "etc", "netplan")
	err = os.MkdirAll(dir, 0o700)
	for path, data := range running {
		if err == nil {
			err = os.WriteFile(filepath.Join(dir, filepath.Base(path)), data, 0o600)
		}
	}
	if err != nil {
		slog.Warn("netplan apply: could not write down the previous config, a removed bond may stay until a reboot", "component", "network", "error", err)
		return cmd.Run("netplan", "apply")
	}
	return cmd.Run("netplan", "apply", "--state", root)
}

// ResumeNetplanRollback takes up the countdown of an apply that was still
// waiting to be confirmed when the panel stopped. The operator gets the whole
// minute again: the page shows it as soon as it can be reached.
func ResumeNetplanRollback(cmd exec.Commander) {
	b, err := loadNetplanBaseline()
	if err != nil {
		slog.Error("could not read whether a network change was still unconfirmed", "component", "network", "error", err)
		return
	}
	if b == nil || b.Applied == nil {
		return
	}
	slog.Warn("a network change was never confirmed before the panel stopped: it is undone in a minute unless it is now",
		"component", "network")
	armNetplanRollback(b.Files, b.Applied, cmd)
}

// armNetplanRollback starts the countdown after an apply.
func armNetplanRollback(files, applied map[string][]byte, cmd exec.Commander) time.Time {
	netplanRollback.Lock()
	defer netplanRollback.Unlock()

	if netplanRollback.timer != nil {
		netplanRollback.timer.Stop()
	}
	netplanRollback.files = files
	netplanRollback.applied = applied
	netplanRollback.cmd = cmd
	netplanRollback.deadline = time.Now().Add(netplanRollbackTimeout)
	netplanRollback.timer = time.AfterFunc(netplanRollbackTimeout, performNetplanRollback)
	return netplanRollback.deadline
}

// pauseNetplanRollback stops the countdown of an earlier apply while the next
// one runs: it would put files back underneath it. armNetplanRollback starts
// the new one.
func pauseNetplanRollback() {
	netplanRollback.Lock()
	defer netplanRollback.Unlock()
	if netplanRollback.timer != nil {
		netplanRollback.timer.Stop()
	}
}

// confirmNetplan cancels the countdown. Reports whether one was pending.
func confirmNetplan() bool {
	netplanRollback.Lock()
	defer netplanRollback.Unlock()

	if netplanRollback.timer == nil {
		return false
	}
	netplanRollback.timer.Stop()
	clearNetplanRollbackLocked()
	clearNetplanBaseline()
	return true
}

func clearNetplanRollbackLocked() {
	netplanRollback.timer = nil
	netplanRollback.files = nil
	netplanRollback.applied = nil
	netplanRollback.cmd = nil
	netplanRollback.deadline = time.Time{}
}

// performNetplanRollback restores the snapshot and re-applies it.
func performNetplanRollback() {
	netplanRollback.Lock()
	defer netplanRollback.Unlock()

	if netplanRollback.files == nil {
		return
	}
	slog.Warn("netplan auto-rollback: no confirmation received, restoring the previous configuration",
		"component", "network", "files", len(netplanRollback.files))

	// Files the apply introduced are removed, not left behind: a new
	// 99-sfpanel.yaml that overrode the old one would keep overriding it
	// after the originals were put back.
	if paths, err := findNetplanFiles(); err == nil {
		for _, p := range paths {
			if _, existed := netplanRollback.files[p]; !existed {
				if err := os.Remove(p); err != nil {
					slog.Error("netplan auto-rollback: could not remove a file the apply added",
						"component", "network", "path", p, "error", err)
				}
			}
		}
	}

	for path, data := range netplanRollback.files {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			slog.Error("netplan auto-rollback: could not recreate directory",
				"component", "network", "path", path, "error", err)
			continue
		}
		if err := os.WriteFile(path, data, 0o600); err != nil {
			slog.Error("netplan auto-rollback: could not restore file",
				"component", "network", "path", path, "error", err)
		}
	}

	if netplanRollback.cmd != nil {
		if out, err := netplanApply(netplanRollback.cmd, netplanRollback.applied); err != nil {
			slog.Error("netplan auto-rollback: re-apply failed", "component", "network",
				"error", err, "output", out)
		}
	}
	invalidateNetworkCache()
	clearNetplanRollbackLocked()
	clearNetplanBaseline()
	slog.Info("netplan auto-rollback completed", "component", "network")
}

// pendingNetplanRollback reports the deadline of an unconfirmed apply.
func pendingNetplanRollback() (time.Time, bool) {
	netplanRollback.Lock()
	defer netplanRollback.Unlock()
	if netplanRollback.timer == nil {
		return time.Time{}, false
	}
	return netplanRollback.deadline, true
}
