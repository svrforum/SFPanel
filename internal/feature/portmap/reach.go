package portmap

import (
	"net"
	"slices"
	"strings"

	"github.com/svrforum/SFPanel/internal/feature/firewall"
)

// Who can connect to a port, as PortMapRow.Reach says it.
const (
	reachAnyone  = "anyone"
	reachOnly    = "only"
	reachBlocked = "blocked"
	reachLocal   = "local"
	reachUnknown = "unknown"
)

// What stands between the network and the host's own programs.
type hostFirewall int

const (
	hostUnknown  hostFirewall = iota // not read, or Proxmox VE's
	hostOpen                         // none, or one that is off
	hostFiltered                     // ufw's rules
)

type firewallState struct {
	host           hostFirewall
	allowByDefault bool
	container      []firewall.DockerUserRule
	// The rules over containers' ports, or the containers themselves, could
	// not be read.
	containerUnread, dockerUnread bool
}

// judge says who can connect to a port, and from where when it is only some.
// It knows this server's rules: a router or a cloud's own firewall in front,
// and rules written straight into iptables, are not looked at. What it could
// not read it calls unknown rather than open or closed.
func judge(row PortMapRow, rules []UFWPortRule, fw firewallState) (string, []string) {
	if len(row.Addresses) > 0 && !slices.ContainsFunc(row.Addresses, func(a string) bool {
		ip := net.ParseIP(a)
		return ip == nil || !ip.IsLoopback()
	}) {
		return reachLocal, nil
	}
	if len(row.Containers) > 0 {
		if fw.containerUnread {
			return reachUnknown, nil
		}
		return containerReach(row, fw.container)
	}
	if fw.dockerUnread && row.Process != nil && row.Process.Name == "docker-proxy" {
		return reachUnknown, nil
	}
	switch fw.host {
	case hostOpen:
		return reachAnyone, nil
	case hostUnknown:
		return reachUnknown, nil
	}
	// ufw keeps a list for each family, and most who connect do so over IPv4.
	reach, from := hostReach(row, rules, false, fw.allowByDefault)
	if reach == reachBlocked {
		return hostReach(row, rules, true, fw.allowByDefault)
	}
	return reach, from
}

// hostReach walks the rules over a port in ufw's order. A rule for one source
// or one interface settles nothing for the others: an allow adds to who can
// connect, a deny is an exception that is not told.
func hostReach(row PortMapRow, rules []UFWPortRule, v6, allowByDefault bool) (string, []string) {
	var from []string
	open := allowByDefault
	for _, r := range rules {
		if r.V6 != v6 || !r.covers(row.Port, row.Proto) {
			continue
		}
		allow := r.Info.Action == "ALLOW" || r.Info.Action == "LIMIT"
		source := strings.TrimSpace(strings.Replace(strings.TrimSuffix(r.Info.Scope, " on "+r.Iface), "(v6)", "", 1))
		if source == "Anywhere" && r.Iface == "" {
			open = allow
			break
		}
		if !allow {
			continue
		}
		if source == "Anywhere" {
			source = r.Iface
		}
		if !slices.Contains(from, source) {
			from = append(from, source)
		}
	}
	return settle(open, from)
}

func containerReach(row PortMapRow, rules []firewall.DockerUserRule) (string, []string) {
	var from []string
	open := true
	for _, r := range rules {
		if r.Stale || r.Port != row.Port || r.Protocol != row.Proto {
			continue
		}
		if r.Source == "" {
			open = r.Action == "accept"
			break
		}
		if r.Action == "accept" && !slices.Contains(from, r.Source) {
			from = append(from, r.Source)
		}
	}
	return settle(open, from)
}

func settle(open bool, from []string) (string, []string) {
	switch {
	case open:
		return reachAnyone, nil
	case len(from) > 0:
		return reachOnly, from
	}
	return reachBlocked, nil
}
