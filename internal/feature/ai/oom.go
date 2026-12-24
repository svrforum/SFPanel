package ai

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/svrforum/SFPanel/internal/common/exec"
)

// A program that uses up the memory is killed by the kernel. systemd then ends
// the whole unit the program was in, unless the unit says otherwise
// (OOMPolicy=stop is its default), and all of an account's terminal sessions
// are one unit: a browser test running away in one of them closed every other.
// spawnArgv sets this policy for the servers it starts.
const oomPolicy = "OOMPolicy=continue"

// oomDropInDir holds settings for every sfpanel-ai-<uid>.service: systemd reads
// a unit's drop-ins from the folder of each dash-cut prefix of its name too. It
// is under /run because only a server started before this policy existed needs
// it, and none of those outlives a reboot.
var oomDropInDir = "/run/systemd/system/sfpanel-ai-.service.d"

// KeepRunningSessions applies the policy to the servers an earlier version of
// the panel started. They live on across the update, for weeks on a host that
// is rarely rebooted.
func KeepRunningSessions(cmd exec.Commander) {
	log := slog.With("component", "terminal")
	if !cmd.Exists("systemctl") {
		return
	}
	// Units not in memory match nothing, which is an empty answer and no error.
	out, err := cmd.RunWithTimeout(10*time.Second, "systemctl", "show", "--property=OOMPolicy", "sfpanel-ai-*.service")
	if err != nil {
		log.Warn("could not read how the terminal sessions take running out of memory", "error", err)
		return
	}
	if !strings.Contains(out, "OOMPolicy=stop") && !strings.Contains(out, "OOMPolicy=kill") {
		return
	}
	if err := writeOOMDropIn(); err != nil {
		log.Warn("the running terminal sessions still end together when one program runs out of memory", "error", err)
		return
	}
	if out, err := cmd.RunWithTimeout(30*time.Second, "systemctl", "daemon-reload"); err != nil {
		log.Warn("the running terminal sessions still end together when one program runs out of memory", "error", err, "output", strings.TrimSpace(out))
		return
	}
	log.Info("terminal sessions now outlive a program in them that runs out of memory")
}

func writeOOMDropIn() error {
	if err := os.MkdirAll(oomDropInDir, 0o755); err != nil {
		return fmt.Errorf("create %s: %w", oomDropInDir, err)
	}
	path := filepath.Join(oomDropInDir, "10-sfpanel.conf")
	if err := os.WriteFile(path, []byte("[Service]\n"+oomPolicy+"\n"), 0o644); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}
