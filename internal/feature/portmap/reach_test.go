package portmap

import (
	"slices"
	"testing"

	"github.com/svrforum/SFPanel/internal/feature/firewall"
)

const reachRules = `Status: active

     To                         Action      From
     --                         ------      ----
[ 1] 22/tcp                     ALLOW IN    Anywhere
[ 2] 3628/tcp                   ALLOW IN    192.0.2.0/24
[ 3] 3628/tcp                   ALLOW IN    198.51.100.7
[ 4] Anywhere on tailscale0     ALLOW IN    Anywhere
[ 5] 8080/tcp                   DENY IN     Anywhere
[ 6] 9000/tcp                   DENY IN     203.0.113.5
[ 7] 9000/tcp                   ALLOW IN    Anywhere
[ 8] 22/tcp (v6)                ALLOW IN    Anywhere (v6)
[ 9] 5000/tcp (v6)              ALLOW IN    Anywhere (v6)
`

func TestJudge(t *testing.T) {
	rules := parseUFWForPortMap(reachRules, nil)
	filtered := firewallState{host: hostFiltered, container: []firewall.DockerUserRule{
		{Port: 81, Protocol: "tcp", Action: "drop"},
		{Port: 82, Protocol: "tcp", Action: "accept", Source: "192.0.2.0/24"},
		{Port: 82, Protocol: "tcp", Action: "drop"},
		{Port: 83, Protocol: "tcp", Action: "drop", Source: "203.0.113.5"},
		{Port: 84, Protocol: "tcp", Action: "drop", Stale: true},
	}}
	noTail := slices.DeleteFunc(slices.Clone(rules), func(r UFWPortRule) bool { return r.Iface != "" })
	all := []string{"0.0.0.0", "::"}
	host := func(port int, addrs ...string) PortMapRow {
		return PortMapRow{Port: port, Proto: "tcp", Addresses: addrs, Process: &ProcessInfo{Name: "x"}}
	}
	box := func(port int) PortMapRow {
		return PortMapRow{Port: port, Proto: "tcp", Addresses: all, Containers: []ContainerInfo{{Name: "c"}}}
	}
	proxy := PortMapRow{Port: 85, Proto: "tcp", Addresses: all, Process: &ProcessInfo{Name: "docker-proxy"}}
	for _, tc := range []struct {
		name  string
		row   PortMapRow
		rules []UFWPortRule
		fw    firewallState
		reach string
		from  []string
	}{
		{"an allow for everybody", host(22, all...), rules, filtered, reachAnyone, nil},
		{"allows for some", host(3628, all...), noTail, filtered, reachOnly, []string{"192.0.2.0/24", "198.51.100.7"}},
		{"one interface is not everybody", host(3000, all...), rules, filtered, reachOnly, []string{"tailscale0"}},
		{"no rule, closed by default", host(3000, all...), noTail, filtered, reachBlocked, nil},
		{"no rule, open by default", host(3000, all...), noTail, firewallState{host: hostFiltered, allowByDefault: true}, reachAnyone, nil},
		{"a deny", host(8080, all...), noTail, filtered, reachBlocked, nil},
		{"a deny for one address leaves the rest", host(9000, all...), noTail, filtered, reachAnyone, nil},
		{"open over IPv6 alone is open", host(5000, all...), noTail, filtered, reachAnyone, nil},
		{"loopback", host(22, "127.0.0.53", "::1"), rules, filtered, reachLocal, nil},
		{"the firewall is off", host(3000, all...), nil, firewallState{host: hostOpen}, reachAnyone, nil},
		{"nobody could say", host(3000, all...), nil, firewallState{}, reachUnknown, nil},
		// ufw never sees a published port.
		{"a container, whatever ufw says", box(8080), rules, filtered, reachAnyone, nil},
		{"a container blocked", box(81), rules, filtered, reachBlocked, nil},
		{"a container for some", box(82), rules, filtered, reachOnly, []string{"192.0.2.0/24"}},
		{"a container closed to one address", box(83), rules, filtered, reachAnyone, nil},
		{"a rule that matches nothing any more", box(84), rules, filtered, reachAnyone, nil},
		{"container rules unread", box(81), rules, firewallState{host: hostFiltered, containerUnread: true}, reachUnknown, nil},
		{"Docker did not answer", proxy, rules, firewallState{host: hostFiltered, dockerUnread: true}, reachUnknown, nil},
	} {
		if reach, from := judge(tc.row, tc.rules, tc.fw); reach != tc.reach || !slices.Equal(from, tc.from) {
			t.Errorf("%s: %s %v, want %s %v", tc.name, reach, from, tc.reach, tc.from)
		}
	}
}
