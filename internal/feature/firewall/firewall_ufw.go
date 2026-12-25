package firewall

import (
	"fmt"
	"log/slog"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/labstack/echo/v4"
	"github.com/svrforum/SFPanel/internal/api/response"
	"github.com/svrforum/SFPanel/internal/common/platform"
)

// ---------- UFW Handlers ----------

// GetUFWStatus returns the current UFW status including active state and
// default policies, which firewall manages the host, and on a Proxmox VE host
// pve-firewall's status.
// GET /firewall/status
func (h *Handler) GetUFWStatus(c echo.Context) error {
	status := UFWStatus{}
	if h.Cmd.Exists("ufw") {
		output, err := h.Cmd.RunWithEnv([]string{"LANG=C"}, "ufw", "status", "verbose")
		if err != nil {
			return response.Fail(c, http.StatusInternalServerError, response.ErrUFWError,
				"Failed to get UFW status: "+response.SanitizeOutput(err.Error()))
		}
		status = parseUFWStatus(output)
		status.Installed = true
		if !status.Active {
			// ufw prints no policy while it is off, and none is applied.
			status.DefaultIncoming, status.DefaultOutgoing = "", ""
		}
	}

	pve := platform.Get().PVE
	switch {
	case status.Active, status.Installed && !pve:
		status.Manager = managerUFW
	case pve:
		status.Manager = managerPVE
	default:
		status.Manager = managerNone
	}
	if pve {
		status.PVE = h.pveFirewallStatus()
	}

	return response.OK(c, status)
}

// pveFirewallStatus asks pve-firewall how it stands. It takes a lock and
// reads the cluster file system, so it gets a timeout; when it fails, Raw
// says what it said.
func (h *Handler) pveFirewallStatus() *PVEFirewallStatus {
	out, err := h.Cmd.RunWithTimeout(15*time.Second, "pve-firewall", "status")
	if err != nil {
		return &PVEFirewallStatus{Raw: response.SanitizeOutput(strings.TrimSpace(out + "\n" + err.Error()))}
	}
	st := parsePVEFirewallStatus(out)
	return &st
}

// parsePVEFirewallStatus reads `pve-firewall status`, which prints
// "Status: enabled/running": the datacenter firewall's option, then the
// daemon's state, with " (pending changes)" after it while a change to the
// rules waits to be applied.
func parsePVEFirewallStatus(out string) PVEFirewallStatus {
	st := PVEFirewallStatus{Raw: strings.TrimSpace(out)}
	for _, line := range strings.Split(out, "\n") {
		v, ok := strings.CutPrefix(strings.TrimSpace(line), "Status:")
		if !ok {
			continue
		}
		state, _, _ := strings.Cut(strings.TrimSpace(v), " ")
		enabled, running, _ := strings.Cut(state, "/")
		st.Enabled = enabled == "enabled"
		st.Running = running == "running"
		break
	}
	return st
}

// refuseOnPVE answers a ufw change on a Proxmox VE host, whose firewall is
// pve-firewall: ufw's default deny there cuts the web UI on 8006, the
// cluster's traffic and the guests' consoles, in the chains pve-firewall
// writes too. A host whose operator already runs ufw keeps it, with 8006
// guarded like SSH and the panel's port. refused is true when it answered.
func (h *Handler) refuseOnPVE(c echo.Context) (refused bool, err error) {
	if !platform.Get().PVE || h.ufwActive() {
		return false, nil
	}
	return true, response.Fail(c, http.StatusConflict, response.ErrFirewallManagedByPVE,
		"This host's firewall is managed by Proxmox VE (pve-firewall). Change it in the Proxmox web UI under Datacenter → Firewall.")
}

// ufwActive reports whether ufw is installed and enabled.
func (h *Handler) ufwActive() bool {
	if !h.Cmd.Exists("ufw") {
		return false
	}
	out, err := h.Cmd.RunWithEnv([]string{"LANG=C"}, "ufw", "status")
	return err == nil && parseUFWStatus(out).Active
}

// pveUILockout is the lockout refusal for the Proxmox UI's port. Its details
// name the port, so the page can say that this, not SSH or the panel, is what
// the change would cut.
func pveUILockout(c echo.Context, message string, needed ...int) error {
	return lockout(c, message, map[string]string{"port": strconv.Itoa(PVEUIPort)}, needed)
}

// lockout answers a refusal. needed is every port that has to be allowed before
// the firewall can go on, over all the reasons at once: allowing the one named
// only led to the next refusal.
func lockout(c echo.Context, message string, details map[string]string, needed []int) error {
	if len(needed) > 0 {
		details["ports"] = portList(needed)
	}
	return response.FailWith(c, http.StatusConflict, response.ErrUFWLockout, message, details)
}

// clusterPortLockout is the lockout refusal for ports the rest of the cluster
// reaches this node on. Its details name them, so a client can tell it from
// the SSH and panel refusal, which has the same code.
func clusterPortLockout(c echo.Context, message string, ports []int, needed ...int) error {
	return lockout(c, message, map[string]string{"cluster_ports": portList(ports)}, needed)
}

// accessLockout is the lockout refusal for the ways in to this node. Its
// details name the ports that would close and the panel's among them.
func (h *Handler) accessLockout(c echo.Context, message string, ports []int, needed ...int) error {
	return lockout(c, message, map[string]string{"access_ports": portList(ports), "panel_port": strconv.Itoa(h.PanelPort)}, needed)
}

// portList writes ports as the refusals name them: "3629, 3630".
func portList(ports []int) string {
	s := make([]string, len(ports))
	for i, p := range ports {
		s[i] = strconv.Itoa(p)
	}
	return strings.Join(s, ", ")
}

// parseUFWStatus parses the output of `ufw status verbose`.
// Example output:
//
//	Status: active
//	Default: deny (incoming), allow (outgoing), disabled (routed)
func parseUFWStatus(output string) UFWStatus {
	status := UFWStatus{
		DefaultIncoming: "deny",
		DefaultOutgoing: "allow",
	}

	lines := strings.Split(output, "\n")
	for _, line := range lines {
		line = strings.TrimSpace(line)

		if strings.HasPrefix(line, "Status:") {
			val := strings.TrimSpace(strings.TrimPrefix(line, "Status:"))
			status.Active = val == "active"
		}

		if strings.HasPrefix(line, "Default:") {
			val := strings.TrimSpace(strings.TrimPrefix(line, "Default:"))
			// Parse "deny (incoming), allow (outgoing), disabled (routed)"
			parts := strings.Split(val, ",")
			for _, part := range parts {
				part = strings.TrimSpace(part)
				if strings.Contains(part, "(incoming)") {
					status.DefaultIncoming = strings.TrimSpace(strings.Split(part, "(")[0])
				} else if strings.Contains(part, "(outgoing)") {
					status.DefaultOutgoing = strings.TrimSpace(strings.Split(part, "(")[0])
				}
			}
		}
	}

	return status
}

// EnableUFW enables the UFW firewall.
// POST /firewall/enable
// Lockout guard: refuses to enable when the current rule set has no ALLOW
// for SSH and one for the panel port, because UFW's default-incoming-deny flip
// closes whichever has none.
// Pass ?force=true to override. On Proxmox VE the rules must also allow
// the web UI's port, and the enable is refused unless ufw already runs. On a
// cluster node they must also allow every one of its ClusterPorts.
func (h *Handler) EnableUFW(c echo.Context) error {
	if refused, err := h.refuseOnPVE(c); refused {
		return err
	}
	if ok, err := requireTool(c, h.Cmd, "ufw"); !ok {
		return err
	}
	if c.QueryParam("force") != "true" {
		// Best-effort precheck — if ufw status itself fails (e.g. not
		// installed) we let the enable attempt surface the real error.
		// When UFW is inactive, loadUFWRulesForLockoutCheck falls back to
		// `ufw show added` so pre-staged rules (the typical "I ran
		// `ufw allow 22` before flipping enable" workflow) satisfy the
		// guard instead of triggering a false-positive 409.
		if rules, err := h.loadUFWRulesForLockoutCheck(); err == nil {
			needed := h.waysIn()
			if platform.Get().PVE {
				needed = append(needed, PVEUIPort)
			}
			needed = portsMissing(rules, append(needed, h.clusterPorts()...))
			if missing := portsMissing(rules, h.waysIn()); len(missing) > 0 {
				return h.accessLockout(c, "Enabling UFW with no ALLOW rule for port "+portList(missing)+" would close it: SSH is port 22, this panel is port "+strconv.Itoa(h.PanelPort)+". "+
					"Add an allow rule first, or pass ?force=true to confirm.", missing, needed...)
			}
			if platform.Get().PVE && !anyRuleAllowsPort(rules, PVEUIPort) {
				return pveUILockout(c, "Enabling UFW with no ALLOW rule for the Proxmox web UI (port 8006) would cut this node's management. "+
					"Add an allow rule first, or pass ?force=true to confirm.", needed...)
			}
			if missing := portsMissing(rules, h.clusterPorts()); len(missing) > 0 {
				return clusterPortLockout(c, "Enabling UFW with no ALLOW rule for cluster port(s) "+portList(missing)+
					" would cut this node off from the rest of its cluster. Add an allow rule first, or pass ?force=true to confirm.", missing, needed...)
			}
		}
	}
	output, err := h.Cmd.RunWithEnv([]string{"LANG=C"}, "ufw", "--force", "enable")
	if err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrUFWEnableError,
			"Failed to enable UFW: "+response.SanitizeOutput(err.Error()))
	}

	return response.OK(c, map[string]interface{}{
		"message": "UFW enabled successfully",
		"output":  strings.TrimSpace(output),
	})
}

// DisableUFW disables the UFW firewall.
// POST /firewall/disable
func (h *Handler) DisableUFW(c echo.Context) error {
	if ok, err := requireTool(c, h.Cmd, "ufw"); !ok {
		return err
	}
	output, err := h.Cmd.RunWithEnv([]string{"LANG=C"}, "ufw", "disable")
	if err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrUFWDisableError,
			"Failed to disable UFW: "+response.SanitizeOutput(err.Error()))
	}

	return response.OK(c, map[string]interface{}{
		"message": "UFW disabled successfully",
		"output":  strings.TrimSpace(output),
	})
}

// ListRules returns all current UFW rules with their numbers.
// GET /firewall/rules
func (h *Handler) ListRules(c echo.Context) error {
	if !h.Cmd.Exists("ufw") {
		return response.OK(c, map[string]interface{}{
			"rules": []UFWRule{},
			"total": 0,
		})
	}
	output, err := h.Cmd.RunWithEnv([]string{"LANG=C"}, "ufw", "status", "numbered")
	if err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrUFWError,
			"Failed to list UFW rules: "+response.SanitizeOutput(err.Error()))
	}

	rules := parseUFWRules(output)
	answer := map[string]interface{}{
		"rules": rules,
		"total": len(rules),
	}
	if strings.Contains(strings.ToLower(output), "status: inactive") {
		// ufw lists no rules while it is off, and one added then seemed to
		// have gone nowhere. These are what turning it on applies.
		answer["pending"] = h.stagedRules()
	}
	return response.OK(c, answer)
}

// stagedRules is `ufw show added` a line to a rule, without the "ufw " each
// begins with: "allow 22/tcp comment 'SSH'".
func (h *Handler) stagedRules() []string {
	staged := []string{}
	out, err := h.Cmd.RunWithEnv([]string{"LANG=C"}, "ufw", "show", "added")
	if err != nil {
		slog.Warn("could not read the rules ufw holds while it is off", "component", "firewall", "error", err)
		return staged
	}
	for _, line := range strings.Split(out, "\n") {
		if rule, ok := strings.CutPrefix(strings.TrimSpace(line), "ufw "); ok {
			staged = append(staged, rule)
		}
	}
	return staged
}

// parseUFWRules parses the output of `ufw status numbered`.
// Example output:
//
//	Status: active
//
//	     To                         Action      From
//	     --                         ------      ----
//	[ 1] 22/tcp                     ALLOW IN    Anywhere                   # SSH
//	[ 2] 80/tcp                     ALLOW IN    Anywhere
//	[ 3] 22/tcp (v6)                ALLOW IN    Anywhere (v6)              # SSH
//
// UFW status-output parsing patterns, compiled once at package init rather
// than per parse call / per line. ufwRuleRe matches the bracketed rule number
// + details; ufwActionRe/ufwSimpleActionRe split To/Action/From.
var (
	ufwRuleRe         = regexp.MustCompile(`\[\s*(\d+)\]\s+(.+)`)
	ufwActionRe       = regexp.MustCompile(`\s+(ALLOW|DENY|REJECT|LIMIT)\s+(IN|OUT|FWD)\s+`)
	ufwSimpleActionRe = regexp.MustCompile(`\s+(ALLOW|DENY|REJECT|LIMIT)\s+`)
)

func parseUFWRules(output string) []UFWRule {
	rules := make([]UFWRule, 0)

	lines := strings.Split(output, "\n")
	for _, line := range lines {
		line = strings.TrimSpace(line)
		matches := ufwRuleRe.FindStringSubmatch(line)
		if matches == nil {
			continue
		}

		number, _ := strconv.Atoi(matches[1])
		rest := matches[2]

		rule := UFWRule{Number: number}

		// Extract comment. UFW formats the comment as " # text" — split on
		// that exact "space-hash-space" sequence rather than the last '#'.
		// LastIndex on '#' would mis-split rules like 'ALLOW IN' from
		// '203.0.113.5 # comment with # in it', and was also fragile if a
		// non-panel actor inserted a UFW rule with no space before '#'.
		if commentIdx := strings.Index(rest, " # "); commentIdx >= 0 {
			rule.Comment = strings.TrimSpace(rest[commentIdx+3:])
			rest = strings.TrimSpace(rest[:commentIdx])
		}

		// Check for (v6) marker
		if strings.Contains(rest, "(v6)") {
			rule.V6 = true
		}

		// Parse: To   Action   From
		// Action keywords: ALLOW IN, DENY IN, REJECT IN, LIMIT IN, ALLOW OUT, etc.
		actionMatches := ufwActionRe.FindStringSubmatchIndex(rest)

		if actionMatches != nil {
			rule.To = strings.TrimSpace(rest[:actionMatches[0]])
			rule.Action = strings.TrimSpace(rest[actionMatches[2]:actionMatches[5]])
			rule.From = strings.TrimSpace(rest[actionMatches[1]:])
		} else {
			// Fallback: try simpler pattern without direction
			simpleMatches := ufwSimpleActionRe.FindStringSubmatchIndex(rest)
			if simpleMatches != nil {
				rule.To = strings.TrimSpace(rest[:simpleMatches[0]])
				rule.Action = strings.TrimSpace(rest[simpleMatches[2]:simpleMatches[3]])
				rule.From = strings.TrimSpace(rest[simpleMatches[1]:])
			} else {
				// Cannot parse, store the whole line in To
				rule.To = rest
				rule.Action = "UNKNOWN"
				rule.From = ""
			}
		}

		// Clean up (v6) from To and From fields
		rule.To = strings.TrimSpace(strings.ReplaceAll(rule.To, "(v6)", ""))
		rule.From = strings.TrimSpace(strings.ReplaceAll(rule.From, "(v6)", ""))

		rules = append(rules, rule)
	}

	return rules
}

// AddRule adds a new UFW firewall rule.
// POST /firewall/rules
// JSON body: { "action": "allow", "port": "22", "protocol": "tcp", "from": "any", "to": "", "comment": "SSH" }
func (h *Handler) AddRule(c echo.Context) error {
	var req AddRuleRequest
	if err := c.Bind(&req); err != nil {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidRequest, "Invalid request body")
	}

	// Validate action
	if req.Action == "" {
		req.Action = "allow"
	}
	req.Action = strings.ToLower(req.Action)
	if !validAction.MatchString(req.Action) {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidAction,
			"Action must be one of: allow, deny, reject, limit")
	}

	// Validate port (required)
	if req.Port == "" {
		return response.Fail(c, http.StatusBadRequest, response.ErrMissingFields, "Port is required")
	}
	if !validPort.MatchString(req.Port) {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidPort,
			"Port must be a number, range (e.g., 8000:8080), list (e.g., 80,443), or service name")
	}

	// Validate protocol
	if req.Protocol == "" {
		req.Protocol = "any"
	}
	req.Protocol = strings.ToLower(req.Protocol)
	if !validProtocol.MatchString(req.Protocol) {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidProtocol,
			"Protocol must be one of: tcp, udp, any")
	}
	// ufw refuses a range or a list without one ("Must specify 'tcp' or 'udp'
	// with multiple ports").
	if strings.ContainsAny(req.Port, ",:") && req.Protocol == "any" {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidProtocol,
			"A port range or list needs tcp or udp")
	}

	// Validate from address if provided
	if req.From != "" && req.From != "any" {
		if !validIP.MatchString(req.From) {
			return response.Fail(c, http.StatusBadRequest, response.ErrInvalidFromAddress,
				"From address must be a valid IP or CIDR notation")
		}
	}

	// Validate to address if provided
	if req.To != "" && req.To != "any" {
		if !validIP.MatchString(req.To) {
			return response.Fail(c, http.StatusBadRequest, response.ErrInvalidToAddress,
				"To address must be a valid IP or CIDR notation")
		}
	}

	// Validate comment if provided
	if req.Comment != "" && !validComment.MatchString(req.Comment) {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidComment,
			"Comment contains invalid characters")
	}

	if refused, err := h.refuseOnPVE(c); refused {
		return err
	}
	if ok, err := requireTool(c, h.Cmd, "ufw"); !ok {
		return err
	}

	// Lockout preflight: a deny/reject/limit on SSH or the panel port can
	// self-lock the operator — ufw appends a new rule after the existing
	// ones, but puts one that differs from an existing allow only in its
	// action in that allow's place. EnableUFW and DeleteRule already
	// enforce the inverse — keep AddRule consistent.
	if c.QueryParam("force") != "true" && wouldLockOutOnAdd(req, h.PanelPort) {
		return response.Fail(c, http.StatusConflict, response.ErrUFWLockout,
			fmt.Sprintf("Refusing to %s port %s — this would block remote admin access (SSH 22 or panel %d). Pass ?force=true to confirm.", req.Action, req.Port, h.PanelPort))
	}
	// SSH was checked just above; on Proxmox VE the web UI is kept as well.
	if c.QueryParam("force") != "true" && platform.Get().PVE && wouldLockOutOnAdd(req, PVEUIPort) {
		return pveUILockout(c, fmt.Sprintf("Refusing to %s port %s — this would block the Proxmox web UI (8006). Pass ?force=true to confirm.", req.Action, req.Port))
	}
	// And the ports the rest of the cluster reaches this node on.
	if port, closes := wouldCloseClusterPort(req, h.clusterPorts()); c.QueryParam("force") != "true" && closes {
		return clusterPortLockout(c, fmt.Sprintf("Refusing to %s port %s — this would close cluster port %d, which the rest of the cluster reaches this node on. Pass ?force=true to confirm.", req.Action, req.Port, port), []int{port})
	}

	// Build the UFW command
	args := buildUFWAddArgs(req)

	output, err := h.Cmd.RunWithEnv([]string{"LANG=C"}, "ufw", args...)
	if err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrUFWAddRuleError,
			"Failed to add rule: "+response.SanitizeOutput(err.Error()))
	}

	return response.OK(c, map[string]interface{}{
		"message": "Rule added successfully",
		"output":  strings.TrimSpace(output),
	})
}

// buildUFWAddArgs constructs the argument list for a ufw add rule command.
func buildUFWAddArgs(req AddRuleRequest) []string {
	var args []string

	// ufw [action] [from <addr>] [to <addr>] [port <port>[/<proto>]] [comment <comment>]
	args = append(args, req.Action)

	from := req.From != "" && req.From != "any"
	to := req.To != "" && req.To != "any"

	// Add from clause
	if from {
		args = append(args, "from", req.From)
	}

	// Add to clause. ufw binds "port" to the address clause before it, so a
	// rule with only a source needs "to any": "from X port N" is X's *source*
	// port N, and a rule meant to let a subnet reach the panel let none of it
	// in.
	if to {
		args = append(args, "to", req.To)
	} else if from {
		args = append(args, "to", "any")
	}

	// Add port with optional protocol
	if req.Protocol != "any" {
		args = append(args, "proto", req.Protocol)
	}

	// Determine if we need 'to any port' or just the port
	if from || to {
		args = append(args, "port", req.Port)
	} else if req.Protocol != "any" {
		args = append(args, "to", "any", "port", req.Port)
	} else {
		args = append(args, req.Port)
	}

	// Add comment if provided
	if req.Comment != "" {
		args = append(args, "comment", req.Comment)
	}

	return args
}

// DeleteRule deletes a UFW rule by its number.
// DELETE /firewall/rules/:number
// Lockout guard: refuses to delete the last ALLOW rule for SSH (22), for the
// panel port, or for one of the node's ClusterPorts. Pass ?force=true to override.
func (h *Handler) DeleteRule(c echo.Context) error {
	numberStr := c.Param("number")
	number, err := strconv.Atoi(numberStr)
	if err != nil || number < 1 {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidRuleNumber,
			"Rule number must be a positive integer")
	}

	if refused, err := h.refuseOnPVE(c); refused {
		return err
	}
	if ok, err := requireTool(c, h.Cmd, "ufw"); !ok {
		return err
	}

	if c.QueryParam("force") != "true" {
		if out, listErr := h.Cmd.RunWithEnv([]string{"LANG=C"}, "ufw", "status", "numbered"); listErr == nil {
			rules := parseUFWRules(out)
			// Find the target rule. Build the "what remains if we delete this"
			// list and re-check access — that way deleting one of two
			// redundant SSH allows is fine, but deleting the only one isn't.
			var target *UFWRule
			remaining := make([]UFWRule, 0, len(rules))
			for i := range rules {
				if rules[i].Number == number {
					target = &rules[i]
					continue
				}
				remaining = append(remaining, rules[i])
			}
			if target != nil {
				// Only what this delete closes, as for the cluster's ports below.
				var cut []int
				for _, p := range portsMissing(sameFamilyAs(*target, remaining), h.waysIn()) {
					if ruleAllowsPort(*target, p) {
						cut = append(cut, p)
					}
				}
				if len(cut) > 0 {
					return h.accessLockout(c, "Deleting this rule would leave no ALLOW for port "+portList(cut)+": SSH is port 22, this panel is port "+strconv.Itoa(h.PanelPort)+". "+
						"Pass ?force=true to confirm.", cut)
				}
			}
			if target != nil && platform.Get().PVE &&
				ruleAllowsPort(*target, PVEUIPort) && !anyRuleAllowsPort(remaining, PVEUIPort) {
				return pveUILockout(c, "Deleting this rule would leave no ALLOW for the Proxmox web UI (port 8006). "+
					"Pass ?force=true to confirm.")
			}
			if target != nil {
				// Only what this delete closes: a cluster port no rule
				// allowed before is not this rule's to keep.
				var cut []int
				for _, p := range portsMissing(remaining, h.clusterPorts()) {
					if ruleAllowsPort(*target, p) {
						cut = append(cut, p)
					}
				}
				if len(cut) > 0 {
					return clusterPortLockout(c, "Deleting this rule would leave no ALLOW for cluster port(s) "+portList(cut)+
						", which the rest of the cluster reaches this node on. Pass ?force=true to confirm.", cut)
				}
			}
		}
	}

	output, err := h.Cmd.RunWithEnv([]string{"LANG=C"}, "ufw", "--force", "delete", strconv.Itoa(number))
	if err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrUFWDeleteError,
			"Failed to delete rule: "+response.SanitizeOutput(err.Error()))
	}

	return response.OK(c, map[string]interface{}{
		"message": fmt.Sprintf("Rule %d deleted successfully", number),
		"output":  strings.TrimSpace(output),
	})
}

// ---------- Listening Ports ----------

// ListPorts returns all listening TCP and UDP ports on the system.
// GET /firewall/ports
func (h *Handler) ListPorts(c echo.Context) error {
	if ok, err := requireTool(c, h.Cmd, "ss"); !ok {
		return err
	}
	// Get TCP listening ports
	tcpOutput, err := h.Cmd.Run("ss", "-tlnp")
	if err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrSSError,
			"Failed to list TCP ports: "+response.SanitizeOutput(err.Error()))
	}

	// Get UDP listening ports
	udpOutput, err := h.Cmd.Run("ss", "-ulnp")
	if err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrSSError,
			"Failed to list UDP ports: "+response.SanitizeOutput(err.Error()))
	}

	ports := parseSSOutput(tcpOutput, "tcp")
	ports = append(ports, parseSSOutput(udpOutput, "udp")...)

	return response.OK(c, map[string]interface{}{
		"ports": ports,
		"total": len(ports),
	})
}

// parseSSOutput parses the output of `ss -tlnp` or `ss -ulnp`.
// Example output:
//
//	State   Recv-Q  Send-Q   Local Address:Port    Peer Address:Port  Process
//	LISTEN  0       128      0.0.0.0:22            0.0.0.0:*          users:(("sshd",pid=1234,fd=3))
//	LISTEN  0       128      [::]:22               [::]:*             users:(("sshd",pid=1234,fd=4))
func parseSSOutput(output string, protocol string) []ListeningPort {
	ports := make([]ListeningPort, 0)

	// Regex to extract PID and process name from users:(("name",pid=123,fd=4))
	processRe := regexp.MustCompile(`"([^"]+)",pid=(\d+)`)

	lines := strings.Split(output, "\n")
	for _, line := range lines {
		line = strings.TrimSpace(line)
		// Skip header and empty lines
		if line == "" || strings.HasPrefix(line, "State") || strings.HasPrefix(line, "Netid") {
			continue
		}

		fields := strings.Fields(line)
		if len(fields) < 5 {
			continue
		}

		// Local Address:Port is typically the 4th field (index 3) for ss -tlnp
		// but can vary. Find the field containing the local address.
		localAddr := fields[3]
		if len(fields) > 4 && !strings.Contains(fields[3], ":") {
			localAddr = fields[4]
		}

		address, port := parseAddressPort(localAddr)

		lp := ListeningPort{
			Protocol: protocol,
			Address:  address,
			Port:     port,
		}

		// Extract process info from the line
		processMatches := processRe.FindStringSubmatch(line)
		if len(processMatches) >= 3 {
			lp.Process = processMatches[1]
			lp.PID, _ = strconv.Atoi(processMatches[2])
		}

		// Skip entries where port couldn't be parsed
		if lp.Port > 0 {
			ports = append(ports, lp)
		}
	}

	return ports
}

// parseAddressPort splits a "address:port" string, handling IPv6 bracket notation.
func parseAddressPort(addrPort string) (string, int) {
	// Handle IPv6 format: [::]:22 or [::1]:22
	if strings.HasPrefix(addrPort, "[") {
		closeBracket := strings.LastIndex(addrPort, "]")
		if closeBracket >= 0 {
			addr := addrPort[1:closeBracket]
			portStr := ""
			if closeBracket+2 < len(addrPort) {
				portStr = addrPort[closeBracket+2:]
			}
			port, _ := strconv.Atoi(portStr)
			return addr, port
		}
	}

	// Handle IPv4 format: 0.0.0.0:22 or *:22
	lastColon := strings.LastIndex(addrPort, ":")
	if lastColon >= 0 {
		addr := addrPort[:lastColon]
		portStr := addrPort[lastColon+1:]
		port, _ := strconv.Atoi(portStr)
		return addr, port
	}

	return addrPort, 0
}
