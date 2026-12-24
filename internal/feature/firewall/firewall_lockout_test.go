package firewall

import (
	"reflect"
	"slices"
	"testing"
)

func TestRuleAllowsPort(t *testing.T) {
	cases := []struct {
		name string
		rule UFWRule
		port int
		want bool
	}{
		{"allow 22 tcp", UFWRule{Action: "ALLOW", To: "22/tcp"}, 22, true},
		{"allow 22 (no proto)", UFWRule{Action: "ALLOW", To: "22"}, 22, true},
		{"allow 3628 tcp", UFWRule{Action: "ALLOW", To: "3628/tcp"}, 3628, true},
		{"allow IN port", UFWRule{Action: "ALLOW IN", To: "22/tcp"}, 22, true},
		{"deny 22", UFWRule{Action: "DENY", To: "22/tcp"}, 22, false},
		{"allow different port", UFWRule{Action: "ALLOW", To: "80/tcp"}, 22, false},
		{"allow service name openssh", UFWRule{Action: "ALLOW", To: "OpenSSH"}, 22, true}, // 'OpenSSH' app profile maps to 22
		{"empty to", UFWRule{Action: "ALLOW", To: ""}, 22, false},
		{"port range covers", UFWRule{Action: "ALLOW", To: "20:25/tcp"}, 22, true},
		{"port range outside", UFWRule{Action: "ALLOW", To: "100:200/tcp"}, 22, false},
		// ufw lists a multiport rule as "22,80/tcp".
		{"port list with 22", UFWRule{Action: "ALLOW", To: "22,80/tcp"}, 22, true},
		{"port list with a range covering 22", UFWRule{Action: "ALLOW", To: "80,20:25/tcp"}, 22, true},
		{"port list without 22", UFWRule{Action: "ALLOW", To: "80,443/tcp"}, 22, false},
		// `ufw allow out 22/tcp` lets this host reach other hosts' SSH, and a
		// route rule lets traffic through to a guest; neither lets anyone in.
		{"allow out 22", UFWRule{Action: "ALLOW OUT", To: "22/tcp", From: "Anywhere                   (out)"}, 22, false},
		{"allow fwd 22", UFWRule{Action: "ALLOW FWD", To: "22/tcp"}, 22, false},
	}
	for _, c := range cases {
		got := ruleAllowsPort(c.rule, c.port)
		if got != c.want {
			t.Errorf("%s: got %v want %v", c.name, got, c.want)
		}
	}
}

// SSH and the panel are two ways in, and one does not stand for the other:
// with 22 allowed the firewall went on without a word and the panel was gone.
func TestWaysInThatWouldClose(t *testing.T) {
	ssh, panel := UFWRule{Action: "ALLOW", To: "22/tcp"}, UFWRule{Action: "ALLOW", To: "3628/tcp"}
	for _, tc := range []struct {
		label string
		rules []UFWRule
		want  []int
	}{
		{"both allowed", []UFWRule{ssh, panel}, nil},
		{"only SSH", []UFWRule{ssh}, []int{3628}},
		{"only the panel", []UFWRule{panel}, []int{22}},
		{"neither", []UFWRule{{Action: "ALLOW", To: "80/tcp"}, {Action: "DENY", To: "22/tcp"}}, []int{22, 3628}},
	} {
		if got := portsMissing(tc.rules, (&Handler{PanelPort: 3628}).waysIn()); !slices.Equal(got, tc.want) {
			t.Errorf("%s: missing %v, want %v", tc.label, got, tc.want)
		}
	}
	// An agent's panel is one of the ports its managers need, and named so.
	agent := &Handler{PanelPort: 3628, ClusterPorts: func() []int { return []int{3629, 3628} }}
	if got := portsMissing(nil, agent.waysIn()); !slices.Equal(got, []int{22}) {
		t.Errorf("an agent: missing %v, want SSH alone", got)
	}
}

func TestWouldLockOutOnAdd(t *testing.T) {
	const panelPort = 9443
	cases := []struct {
		name string
		req  AddRuleRequest
		want bool
	}{
		{"allow ssh", AddRuleRequest{Action: "allow", Port: "22"}, false},
		{"deny ssh", AddRuleRequest{Action: "deny", Port: "22"}, true},
		{"reject ssh", AddRuleRequest{Action: "reject", Port: "22"}, true},
		{"limit ssh", AddRuleRequest{Action: "limit", Port: "22"}, true},
		{"deny ssh with tcp proto in port", AddRuleRequest{Action: "deny", Port: "22/tcp"}, true},
		{"deny panel port", AddRuleRequest{Action: "deny", Port: "9443"}, true},
		{"deny other port", AddRuleRequest{Action: "deny", Port: "8080"}, false},
		{"deny range covering 22", AddRuleRequest{Action: "deny", Port: "20:30"}, true},
		// The form takes lists now; one with 22 in it read as no port at all.
		{"deny list with 22", AddRuleRequest{Action: "deny", Port: "80,22,443"}, true},
		{"deny list with the panel port in a range", AddRuleRequest{Action: "deny", Port: "80,9000:9500"}, true},
		{"deny list of other ports", AddRuleRequest{Action: "deny", Port: "80,443"}, false},
		{"deny range covering panel", AddRuleRequest{Action: "deny", Port: "9000:9500"}, true},
		{"deny range missing both", AddRuleRequest{Action: "deny", Port: "8000:8080"}, false},
		{"deny OpenSSH app profile", AddRuleRequest{Action: "deny", Port: "OpenSSH"}, true},
		{"allow with range", AddRuleRequest{Action: "allow", Port: "20:30"}, false},
		{"empty action benign", AddRuleRequest{Port: "22"}, false},
		{"deny empty port", AddRuleRequest{Action: "deny", Port: ""}, false},
		{"deny garbage port", AddRuleRequest{Action: "deny", Port: "abc"}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := wouldLockOutOnAdd(tc.req, panelPort)
			if got != tc.want {
				t.Errorf("wouldLockOutOnAdd(%+v) = %v, want %v", tc.req, got, tc.want)
			}
		})
	}
}

// TestParseUFWAddedOutput_ExtractsAllowPorts: the lockout precheck on an
// inactive UFW falls back to `ufw show added`, so we need to parse its
// output well enough to feed hasAccessRule. Verifies port + port/proto
// extraction, and that `allow from <CIDR>` (no port) is skipped — it
// wouldn't help against lockout, and feeding the CIDR text to
// ruleAllowsPort would be misleading.
func TestParseUFWAddedOutput_ExtractsAllowPorts(t *testing.T) {
	sample := `Added user rules (see 'ufw status' for running firewall):
ufw allow 22/tcp
ufw allow 8443/tcp
ufw allow from 192.168.1.0/24
`
	rules := parseUFWAddedOutput(sample)
	if len(rules) != 2 {
		t.Fatalf("expected 2 rules, got %d: %+v", len(rules), rules)
	}
	havePort := func(p string) bool {
		for _, r := range rules {
			if r.To == p && r.Action == "ALLOW" {
				return true
			}
		}
		return false
	}
	if !havePort("22") {
		t.Errorf("missing port 22 in %+v", rules)
	}
	if !havePort("8443") {
		t.Errorf("missing port 8443 in %+v", rules)
	}
}

// TestParseUFWAddedOutput_AppProfile: `ufw allow OpenSSH` must yield a
// rule whose .To is the profile name so ruleAllowsPort's profile branch
// can match it against SSHPort.
func TestParseUFWAddedOutput_AppProfile(t *testing.T) {
	sample := `Added user rules (see 'ufw status' for running firewall):
ufw allow OpenSSH
`
	rules := parseUFWAddedOutput(sample)
	if len(rules) != 1 {
		t.Fatalf("expected 1 rule, got %d: %+v", len(rules), rules)
	}
	if rules[0].To != "OpenSSH" || rules[0].Action != "ALLOW" {
		t.Errorf("got %+v, want ALLOW/OpenSSH", rules[0])
	}
	if !ruleAllowsPort(rules[0], SSHPort) {
		t.Errorf("ruleAllowsPort should match OpenSSH profile to port 22")
	}
}

// TestParseUFWAddedOutput_Empty: an inactive UFW with no staged rules
// emits just the header line. We must return an empty slice, never nil
// in a way that crashes the caller.
func TestParseUFWAddedOutput_Empty(t *testing.T) {
	rules := parseUFWAddedOutput("Added user rules (see 'ufw status' for running firewall):\n")
	if len(rules) != 0 {
		t.Errorf("expected 0 rules, got %d: %+v", len(rules), rules)
	}
}

// TestParseUFWAddedOutput_SourceRestricted: an allow with a source is listed
// in ufw's full form — what the rule form writes when it is given a source,
// and how a cluster node's ports are best opened, to its managers alone. The
// lines are ufw 0.36's own rendering of those rules. Its address-, interface-
// and direction-bound forms stay out.
func TestParseUFWAddedOutput_SourceRestricted(t *testing.T) {
	sample := `Added user rules (see 'ufw status' for running firewall):
ufw allow from 198.51.100.10 to any port 3628,3629 proto tcp
ufw allow from 198.51.100.0/24 to any port 22 proto tcp comment 'admin'
ufw allow from 198.51.100.0/24 to any app OpenSSH
ufw allow from 198.51.100.0/24 port 5353 to any port 3630 proto udp
ufw allow from 198.51.100.10 to 192.0.2.10 port 3629 proto tcp
ufw allow to 192.0.2.10 port 3629 proto tcp
ufw allow in on eth0 to any port 22 proto tcp
ufw allow out 3629/tcp
`
	got := parseUFWAddedOutput(sample)
	want := []UFWRule{
		{Action: "ALLOW", To: "3628,3629", From: "198.51.100.10"},
		{Action: "ALLOW", To: "22", From: "198.51.100.0/24"},
		{Action: "ALLOW", To: "OpenSSH", From: "198.51.100.0/24"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
}
