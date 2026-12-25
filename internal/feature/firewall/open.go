package firewall

import (
	"net"
	"os"
	"strings"

	"github.com/svrforum/SFPanel/internal/common/exec"
	"github.com/svrforum/SFPanel/internal/common/platform"
	"github.com/svrforum/SFPanel/internal/paneltls"
)

// Vars so tests can stand in for the host.
var (
	ufwConfPath = "/etc/ufw/ufw.conf"
	hostIPs     = paneltls.LocalIPs
)

var sharedRange = net.IPNet{IP: net.IPv4(100, 64, 0, 0).To4(), Mask: net.CIDRMask(10, 32)}

// OffInPublic reports whether ufw is installed and off on a host that has a
// public address of its own. At home, behind a router, it is off on nearly
// every host, and there is nothing to say about that. Nor on Proxmox VE, whose
// firewall is another.
func OffInPublic(cmd exec.Commander) bool {
	if platform.Get().PVE || !cmd.Exists("ufw") {
		return false
	}
	conf, err := os.ReadFile(ufwConfPath)
	if err != nil {
		return false
	}
	on := false
	for _, line := range strings.Split(string(conf), "\n") {
		if value, ok := strings.CutPrefix(strings.TrimSpace(line), "ENABLED="); ok {
			on = strings.EqualFold(strings.Trim(value, `"' `), "yes")
		}
	}
	if on {
		return false
	}
	ips, err := hostIPs()
	if err != nil {
		return false
	}
	for _, ip := range ips {
		if v4 := ip.To4(); v4 != nil && v4.IsGlobalUnicast() && !v4.IsPrivate() && !sharedRange.Contains(v4) {
			return true
		}
	}
	return false
}
