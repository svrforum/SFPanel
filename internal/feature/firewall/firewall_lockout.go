package firewall

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// SSHPort is the standard ssh port. Hardcoded because the lockout guard's
// whole point is preventing an operator from losing the well-known remote
// admin channel; if they're running sshd elsewhere they can pass force=true.
const SSHPort = 22

// PVEUIPort is Proxmox VE's web UI and API. On a Proxmox host whose operator
// already runs ufw, the guard keeps it reachable as it keeps SSH and the
// panel: without it the node cannot be managed, by its operator or by the
// rest of its cluster, and no guest console opens.
const PVEUIPort = 8006

// ruleAllowsPort reports whether the rule is an ALLOW that grants access
// to the given numeric port. UFW's "To" field can be:
//   - a bare port ("22")
//   - port/proto ("22/tcp")
//   - a port range ("20:25/tcp")
//   - an app profile name ("OpenSSH", "Nginx Full") that resolves to ports
//
// We handle numbers and ranges directly, plus a small set of well-known app
// profiles. Unknown app profiles fall through to "doesn't match" — operators
// using app profiles can still pass force=true.
//
// Only an inbound allow counts: `ufw status numbered` lists an outgoing one
// as "ALLOW OUT" and a route rule as "ALLOW FWD", and neither lets anyone in
// to this host's port.
func ruleAllowsPort(rule UFWRule, port int) bool {
	switch strings.Join(strings.Fields(strings.ToUpper(rule.Action)), " ") {
	case "ALLOW", "ALLOW IN":
	default:
		return false
	}
	to := strings.TrimSpace(rule.To)
	if to == "" {
		return false
	}
	// Strip optional /proto.
	if i := strings.Index(to, "/"); i >= 0 {
		to = to[:i]
	}
	// App profile names map to one or more ports.
	switch to {
	case "OpenSSH", "SSH":
		return port == SSHPort
	}
	return portSpecCovers(to, port)
}

// portSpecCovers reports whether a ufw port spec — a number, a range
// ("20:25") or a list of those ("22,80,8000:8080") — includes port. Lists
// read as no port at all before the form accepted them, so a deny list with
// 22 in it passed the lockout guard.
func portSpecCovers(spec string, port int) bool {
	for _, part := range strings.Split(spec, ",") {
		first, last, isRange := strings.Cut(part, ":")
		lo, err := strconv.Atoi(first)
		if err != nil {
			continue
		}
		hi := lo
		if isRange {
			if hi, err = strconv.Atoi(last); err != nil {
				continue
			}
		}
		if port >= lo && port <= hi {
			return true
		}
	}
	return false
}

// waysIn is the ports an operator reaches this node on: SSH and the panel. One
// used to stand for the other: with 22 allowed the firewall went on without a
// word, and new connections to the panel were dropped — the page the operator
// was on, the phone and the app. For somebody who has only a browser, SSH is
// no way in; for somebody at a shell, neither is the panel. An agent's panel
// is its managers' to reach, so there it is one of the cluster's ports.
func (h *Handler) waysIn() []int {
	if slices.Contains(h.clusterPorts(), h.PanelPort) {
		return []int{SSHPort}
	}
	return []int{SSHPort, h.PanelPort}
}

// sameFamilyAs is the rules that can stand in for target once it is gone. ufw
// writes an "Anywhere" allow as two rules, IPv4 and IPv6, and the IPv6 twin
// was counted as what remains when the IPv4 one was deleted: an operator who
// connects over IPv4, which is most of them, lost SSH with no warning. An IPv4
// rule is replaced only by another IPv4 one. An IPv6 rule keeps the old
// reading, since its operator is far more likely to be on IPv4 anyway.
func sameFamilyAs(target UFWRule, rules []UFWRule) []UFWRule {
	if target.V6 {
		return rules
	}
	out := make([]UFWRule, 0, len(rules))
	for _, r := range rules {
		if !r.V6 {
			out = append(out, r)
		}
	}
	return out
}

// anyRuleAllowsPort reports whether some rule allows port.
func anyRuleAllowsPort(rules []UFWRule, port int) bool {
	for _, r := range rules {
		if ruleAllowsPort(r, port) {
			return true
		}
	}
	return false
}

// wouldLockOutOnAdd reports whether adding the proposed rule would block
// remote admin access to SSH (port 22) or the panel port. Mirrors
// ruleAllowsPort's reverse: if the rule is deny/reject/limit AND its
// destination port matches SSH or panelPort, the answer is yes.
//
// Used by AddRule with the same ?force=true override pattern as
// EnableUFW and DeleteRule — the guard is opt-out, not absolute.
func wouldLockOutOnAdd(req AddRuleRequest, panelPort int) bool {
	action := strings.ToLower(strings.TrimSpace(req.Action))
	switch action {
	case "deny", "reject", "limit":
	default:
		return false
	}
	port := strings.TrimSpace(req.Port)
	if port == "" {
		return false
	}
	// Strip optional /proto (UFW accepts both "22" and "22/tcp" here, but
	// our request model splits port and protocol — defensive trim only).
	if i := strings.Index(port, "/"); i >= 0 {
		port = port[:i]
	}
	// App profile names that map to SSH.
	switch port {
	case "OpenSSH", "SSH":
		return true
	}
	return portSpecCovers(port, SSHPort) || portSpecCovers(port, panelPort)
}

// portsMissing returns the ports, in the order given, that no rule allows: of
// the ways in (waysIn), and of the ports the rest of the cluster
// reaches this node on, every one of which it needs.
func portsMissing(rules []UFWRule, ports []int) []int {
	var missing []int
	for _, p := range ports {
		if !anyRuleAllowsPort(rules, p) {
			missing = append(missing, p)
		}
	}
	return missing
}

// wouldCloseClusterPort is wouldLockOutOnAdd for the ports the rest of the
// cluster reaches this node on: it returns the first of ports the proposed
// deny, reject or limit covers.
func wouldCloseClusterPort(req AddRuleRequest, ports []int) (int, bool) {
	switch strings.ToLower(strings.TrimSpace(req.Action)) {
	case "deny", "reject", "limit":
	default:
		return 0, false
	}
	spec, _, _ := strings.Cut(strings.TrimSpace(req.Port), "/")
	for _, p := range ports {
		if portSpecCovers(spec, p) {
			return p, true
		}
	}
	return 0, false
}

// loadUFWRulesForLockoutCheck returns the rule set that would apply if UFW
// were enabled. `ufw status numbered` only lists the live ruleset; when UFW
// is inactive that output is empty even if the operator has pre-staged
// `ufw allow 22` (those rules live in /etc/ufw/user.rules regardless of
// UFW's enabled state). For the lockout precheck on EnableUFW we need to
// see those staged rules, so we fall back to `ufw show added` — which
// lists pre-staged ALLOW/DENY rules as `ufw allow …` lines — and parse
// that instead.
func (h *Handler) loadUFWRulesForLockoutCheck() ([]UFWRule, error) {
	out, err := h.Cmd.RunWithEnv([]string{"LANG=C"}, "ufw", "status", "numbered")
	if err != nil {
		return nil, err
	}
	if !strings.Contains(strings.ToLower(out), "status: inactive") {
		return parseUFWRules(out), nil
	}
	// Inactive: try `ufw show added` for pre-staged rules. If it fails for
	// any reason, fall back to the (empty) parsed status output — the
	// caller will refuse to enable, which is the safer default; the
	// operator can still pass force=true.
	addedOut, addedErr := h.Cmd.RunWithEnv([]string{"LANG=C"}, "ufw", "show", "added")
	if addedErr != nil {
		return parseUFWRules(out), nil
	}
	return parseUFWAddedOutput(addedOut), nil
}

// ufwAddedLineRe matches lines like "ufw allow 22/tcp" or
// "ufw allow from 192.168.1.0/24" emitted by `ufw show added`.
var ufwAddedLineRe = regexp.MustCompile(`^ufw allow\s+(.+)$`)

// ufwAddedPortRe matches a bare port token, optionally suffixed with
// /tcp or /udp — the only forms the lockout check needs to recognize.
var ufwAddedPortRe = regexp.MustCompile(`^(\d+)(?:/(?:tcp|udp))?$`)

// parseUFWAddedOutput parses `ufw show added` into UFWRule entries
// sufficient for the lockout checks. Only ALLOW rules with a numeric port are
// returned — DENY rules don't help against lockout, and rules without a
// port (e.g. "allow from <CIDR>") are skipped because the checks
// match on the .To port. App-profile names like "OpenSSH" are also
// preserved verbatim in .To so ruleAllowsPort's profile branch fires.
func parseUFWAddedOutput(out string) []UFWRule {
	rules := make([]UFWRule, 0)
	for _, raw := range strings.Split(out, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "Added user rules") {
			continue
		}
		m := ufwAddedLineRe.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		spec := strings.TrimSpace(m[1])
		tokens := strings.Fields(spec)
		if len(tokens) == 0 {
			continue
		}
		first := tokens[0]
		// An allow with a source is written in full, `from <addr> to any
		// port <spec> …` (or `app <name>`): what the rule form writes when
		// it is given a source, and how a cluster node's ports are best
		// opened, to its managers alone. Once ufw runs, `ufw status` lists
		// it with <spec> or <name> as its To, which ruleAllowsPort counts,
		// so it counts here too. One bound to a destination address, with
		// no destination port or with a source port, is skipped.
		if first == "from" {
			if len(tokens) >= 6 && tokens[2] == "to" && tokens[3] == "any" && (tokens[4] == "port" || tokens[4] == "app") {
				rules = append(rules, UFWRule{Action: "ALLOW", To: tokens[5], From: tokens[1]})
			}
			continue
		}
		// Skip the other clauses that don't lead with a port — `to <addr>`,
		// `in on <iface>`, `out`, etc.
		if first == "to" || first == "in" || first == "out" || first == "on" {
			continue
		}
		// App-profile name (e.g. "OpenSSH") — pass through so
		// ruleAllowsPort's profile mapping handles it.
		if portMatch := ufwAddedPortRe.FindStringSubmatch(first); portMatch != nil {
			port, err := strconv.Atoi(portMatch[1])
			if err != nil {
				continue
			}
			rules = append(rules, UFWRule{
				Action: "ALLOW",
				To:     strconv.Itoa(port),
			})
			continue
		}
		// Non-numeric leading token: treat as an app-profile name and
		// hand it to ruleAllowsPort verbatim.
		rules = append(rules, UFWRule{
			Action: "ALLOW",
			To:     first,
		})
	}
	return rules
}
