package portmap

import "testing"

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
	rows := Aggregate(parseUFWForPortMap(ufwNumbered), nil, ss)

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
