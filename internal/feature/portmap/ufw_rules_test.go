package portmap

import (
	"maps"
	"os"
	"path/filepath"
	"testing"
)

const ufwNumbered = `Status: active

     To                         Action      From
     --                         ------      ----
[ 1] 8080/tcp                   ALLOW IN    Anywhere
[ 2] 80,443/tcp                 ALLOW IN    Anywhere
[ 3] 6000:6010/tcp              ALLOW IN    192.0.2.0/24
[ 4] 53                         ALLOW OUT   Anywhere                   (out)
[ 5] 8080/tcp (v6)              ALLOW IN    Anywhere (v6)
[ 6] 80,443/tcp (v6)            ALLOW IN    Anywhere (v6)
`

func firewallOf(rows []PortMapRow, port int, proto string) *FirewallInfo {
	for _, r := range rows {
		if r.Port == port && r.Proto == proto {
			return r.Firewall
		}
	}
	return nil
}

// Each of these was wrong while the rules were kept by port number alone.
func TestUFWRulesAreMatchedBySpanProtocolAndDirection(t *testing.T) {
	ss := []SsEntry{
		{Port: 8080, Proto: "tcp"}, {Port: 80, Proto: "tcp"}, {Port: 443, Proto: "tcp"},
		{Port: 443, Proto: "udp"}, {Port: 6005, Proto: "tcp"}, {Port: 53, Proto: "udp"}, {Port: 9000, Proto: "tcp"},
	}
	rows := Aggregate(parseUFWForPortMap(ufwNumbered, nil), nil, ss)

	if fw := firewallOf(rows, 8080, "tcp"); fw == nil || fw.Scope != "Anywhere" || fw.RuleID != 1 {
		t.Errorf("8080/tcp shows %+v, want the IPv4 rule with scope Anywhere, not its IPv6 twin", fw)
	}
	if fw := firewallOf(rows, 80, "tcp"); fw == nil || fw.RuleID != 2 {
		t.Errorf("80/tcp under a rule for 80,443 shows %+v", fw)
	}
	if fw := firewallOf(rows, 6005, "tcp"); fw == nil || fw.RuleID != 3 {
		t.Errorf("6005/tcp under a rule for 6000:6010 shows %+v", fw)
	}
	if fw := firewallOf(rows, 443, "udp"); fw != nil {
		t.Errorf("443/udp is shown under a tcp rule: %+v", fw)
	}
	if fw := firewallOf(rows, 53, "udp"); fw != nil {
		t.Errorf("53/udp is shown as let in by an outbound rule: %+v", fw)
	}
	if fw := firewallOf(rows, 9000, "tcp"); fw != nil {
		t.Errorf("9000/tcp has no rule and shows %+v", fw)
	}
}

func TestRulesByProfileAddressAndAnyPort(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "openssh-server"), []byte("[OpenSSH]\ntitle=x\nports=22/tcp\n\n[Nginx Full]\nports=80,443/tcp|443/udp\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	const numbered = `Status: active

[ 1] OpenSSH                    ALLOW IN    Anywhere
[ 2] Nginx Full                 ALLOW IN    Anywhere
[ 3] 192.0.2.5 5432/tcp         ALLOW IN    192.0.2.9
[ 4] Anywhere                   DENY IN     203.0.113.9
[ 5] 9100/tcp on eth0           ALLOW IN    192.0.2.0/24
[ 6] OpenSSH (v6)               ALLOW IN    Anywhere (v6)
`
	ss := []SsEntry{}
	for _, p := range []int{22, 443, 5432, 9100, 8081} {
		ss = append(ss, SsEntry{Port: p, Proto: "tcp", Addr: "0.0.0.0", Name: "x"})
	}
	got := map[int]int{}
	for _, r := range Aggregate(parseUFWForPortMap(numbered, readUFWProfiles(dir)), nil, ss) {
		if r.Firewall != nil {
			got[r.Port] = r.Firewall.RuleID
		}
	}
	if want := map[int]int{22: 1, 443: 2, 5432: 3, 9100: 5}; !maps.Equal(got, want) {
		t.Errorf("port -> rule: %v, want %v", got, want)
	}
	// A rule that lets a network reach every port is over the rest too.
	any := parseUFWForPortMap("[ 1] Anywhere    ALLOW IN    192.0.2.0/24\n", nil)
	if len(any) != 1 || !any[0].covers(8081, "tcp") || !any[0].covers(53, "udp") {
		t.Errorf("an any-port rule was read as %+v", any)
	}
}
