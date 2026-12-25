package firewall

import (
	"net"
	"os"
	"path/filepath"
	"testing"

	"github.com/svrforum/SFPanel/internal/common/exec"
)

func TestOffInPublic(t *testing.T) {
	oldConf, oldIPs := ufwConfPath, hostIPs
	t.Cleanup(func() { ufwConfPath, hostIPs = oldConf, oldIPs })
	ufwConfPath = filepath.Join(t.TempDir(), "ufw.conf")
	for name, tc := range map[string]struct {
		conf, ip string
		want     bool
	}{
		"off, in public":    {"# x\nENABLED=no\n", "203.0.113.9", true},
		"on, in public":     {"ENABLED=yes\n", "203.0.113.9", false},
		"off, at home":      {"ENABLED=no\n", "192.168.0.9", false},
		"off, shared":       {"ENABLED=no\n", "100.64.0.9", false},
		"off, link local":   {"ENABLED=no\n", "169.254.0.9", false},
		"off, only an IPv6": {"ENABLED=no\n", "2001:db8::9", false},
	} {
		t.Run(name, func(t *testing.T) {
			if err := os.WriteFile(ufwConfPath, []byte(tc.conf), 0o600); err != nil {
				t.Fatal(err)
			}
			hostIPs = func() ([]net.IP, error) { return []net.IP{net.ParseIP(tc.ip)}, nil }
			cmd := exec.NewMockCommander()
			cmd.SetOutput("exists:ufw", "", nil)
			if got := OffInPublic(cmd); got != tc.want {
				t.Errorf("got %v", got)
			}
		})
	}
}
