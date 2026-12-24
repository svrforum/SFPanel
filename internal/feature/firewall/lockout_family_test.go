package firewall

import (
	"slices"
	"testing"
)

// Deleting the IPv4 SSH allow with only its IPv6 twin left was let through.
func TestDeleteGuardDoesNotCountTheIPv6TwinForAnIPv4Rule(t *testing.T) {
	rules := parseUFWRules(`Status: active

     To                         Action      From
     --                         ------      ----
[ 1] 22/tcp                     ALLOW IN    Anywhere
[ 2] 22/tcp (v6)                ALLOW IN    Anywhere (v6)
`)
	if len(rules) != 2 || rules[0].V6 || !rules[1].V6 {
		t.Fatalf("fixture parsed as %+v", rules)
	}
	missingSSH := func(rules []UFWRule) bool { return slices.Contains(portsMissing(rules, []int{SSHPort}), SSHPort) }
	if !missingSSH(sameFamilyAs(rules[0], rules[1:])) {
		t.Error("the IPv6 twin was counted as what keeps an IPv4 operator in")
	}
	more := parseUFWRules(`Status: active

     To                         Action      From
     --                         ------      ----
[ 1] 22/tcp                     ALLOW IN    Anywhere
[ 2] 22/tcp                     ALLOW IN    192.0.2.0/24
[ 3] 22/tcp (v6)                ALLOW IN    Anywhere (v6)
`)
	if missingSSH(sameFamilyAs(more[0], more[1:])) {
		t.Error("a second IPv4 allow was not counted")
	}
	if missingSSH(sameFamilyAs(rules[1], rules[:1])) {
		t.Error("deleting the IPv6 rule with the IPv4 one left was refused")
	}
}
