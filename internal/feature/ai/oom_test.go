package ai

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/svrforum/SFPanel/internal/common/exec"
)

func reloaded(m *exec.MockCommander) bool {
	for _, c := range m.Calls {
		if c.Name == "systemctl" && len(c.Args) > 0 && c.Args[0] == "daemon-reload" {
			return true
		}
	}
	return false
}

// A server started before the policy existed is given it; one that has it, or
// a host with none running, is left alone: reloading systemd on every start of
// the panel is not free on a host with many units.
func TestKeepRunningSessionsOnlyTouchesAServerThatNeedsIt(t *testing.T) {
	for _, tc := range []struct {
		label, show string
		want        bool
	}{
		{"two servers, one from an earlier version", "OOMPolicy=continue\n\nOOMPolicy=stop\n", true},
		{"a host that ends the unit by force", "OOMPolicy=kill\n", true},
		{"a server that has it", "OOMPolicy=continue\n", false},
		{"no server running", "", false},
	} {
		t.Run(tc.label, func(t *testing.T) {
			prev := oomDropInDir
			oomDropInDir = filepath.Join(t.TempDir(), "sfpanel-ai-.service.d")
			t.Cleanup(func() { oomDropInDir = prev })
			m := &exec.MockCommander{Outputs: map[string]exec.MockResult{
				"exists:systemctl": {}, "systemctl": {Output: tc.show},
			}}

			KeepRunningSessions(m)

			data, err := os.ReadFile(filepath.Join(oomDropInDir, "10-sfpanel.conf"))
			if wrote := err == nil; wrote != tc.want {
				t.Errorf("drop-in written = %v, want %v", wrote, tc.want)
			}
			if tc.want && string(data) != "[Service]\nOOMPolicy=continue\n" {
				t.Errorf("drop-in = %q", data)
			}
			if got := reloaded(m); got != tc.want {
				t.Errorf("daemon-reload = %v, want %v", got, tc.want)
			}
		})
	}
}
