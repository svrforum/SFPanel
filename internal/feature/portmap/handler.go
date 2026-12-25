package portmap

import (
	"context"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/labstack/echo/v4"

	"github.com/svrforum/SFPanel/internal/api/response"
	"github.com/svrforum/SFPanel/internal/common/exec"
	"github.com/svrforum/SFPanel/internal/common/platform"
	"github.com/svrforum/SFPanel/internal/docker"
	"github.com/svrforum/SFPanel/internal/feature/firewall"
)

// Handler exposes the unified port map endpoint.
type Handler struct {
	Cmd exec.Commander
	// Docker returns the node's client, nil while Docker cannot be reached
	// (docker.Lazy.Client); a nil func or a nil client leave the Docker
	// source empty.
	Docker func() *docker.Client
	// ContainerRules are the rules over published ports: Docker forwards those
	// before ufw sees them. Nil is none.
	ContainerRules func() ([]firewall.DockerUserRule, error)
}

const portmapCmdTimeout = 5 * time.Second

// GetPortMap aggregates UFW + Docker DNAT + ss listening into a single response.
//
//	GET /api/v1/system/portmap
func (h *Handler) GetPortMap(c echo.Context) error {
	ctx := c.Request().Context()

	var (
		mu sync.Mutex
		wg sync.WaitGroup

		ufwRules  []UFWPortRule
		dnat      []PortBinding
		listeners []SsEntry
		ssErr     error
		fw        firewallState
	)

	wg.Add(4)

	// ss (tcp + udp).
	go func() {
		defer wg.Done()
		out, err := h.Cmd.RunWithTimeout(portmapCmdTimeout, "ss", "-tlnp", "-H")
		var entries []SsEntry
		if err != nil {
			slog.Warn("portmap: ss tcp failed", "error", err)
		} else {
			entries = ParseSs(out, "tcp")
		}
		out2, err2 := h.Cmd.RunWithTimeout(portmapCmdTimeout, "ss", "-ulnp", "-H")
		if err2 != nil {
			slog.Warn("portmap: ss udp failed", "error", err2)
		} else {
			entries = append(entries, ParseSs(out2, "udp")...)
		}
		mu.Lock()
		listeners = entries
		if err != nil {
			ssErr = err
		}
		mu.Unlock()
	}()

	// UFW.
	go func() {
		defer wg.Done()
		rules, state := h.readUFW()
		mu.Lock()
		ufwRules = rules
		fw.host, fw.allowByDefault = state.host, state.allowByDefault
		mu.Unlock()
	}()

	// The rules over containers' ports.
	go func() {
		defer wg.Done()
		if h.ContainerRules == nil {
			return
		}
		rules, err := h.ContainerRules()
		if err != nil {
			slog.Warn("portmap: container rules failed", "error", err)
		}
		mu.Lock()
		fw.container, fw.containerUnread = rules, err != nil
		mu.Unlock()
	}()

	// Docker DNAT.
	go func() {
		defer wg.Done()
		if h.Docker == nil {
			return
		}
		dc := h.Docker()
		if dc == nil {
			return
		}
		bindings, err := collectDockerBindings(ctx, dc)
		if err != nil {
			slog.Warn("portmap: docker bindings failed", "error", err)
			mu.Lock()
			fw.dockerUnread = true
			mu.Unlock()
			return
		}
		mu.Lock()
		dnat = bindings
		mu.Unlock()
	}()

	wg.Wait()

	if ssErr != nil && h.Cmd.Exists("ss") {
		// Without ss only the containers' ports are known, and a list of those
		// alone read as if nothing else were open.
		return response.Fail(c, http.StatusInternalServerError, response.ErrSSError,
			"Failed to list the open ports: "+response.SanitizeOutput(ssErr.Error()))
	}
	rows := Aggregate(ufwRules, dnat, listeners)
	for i := range rows {
		rows[i].Reach, rows[i].ReachFrom = judge(rows[i], ufwRules, fw)
	}
	return response.OK(c, rows)
}

// readUFW reads ufw's rules and whether they are what stands between the
// network and this host.
func (h *Handler) readUFW() ([]UFWPortRule, firewallState) {
	pve := platform.Get().PVE
	none := firewallState{host: hostOpen}
	if pve {
		// pve-firewall's to say, and it is not read here.
		none.host = hostUnknown
	}
	if !h.Cmd.Exists("ufw") {
		return nil, none
	}
	out, err := h.Cmd.RunWithEnvCtx(context.Background(), []string{"LANG=C"}, "ufw", "status", "verbose")
	if err != nil {
		slog.Warn("portmap: ufw status failed", "error", err)
		return nil, firewallState{host: hostUnknown}
	}
	if !strings.Contains(out, "Status: active") {
		return nil, none
	}
	numbered, err := h.Cmd.RunWithEnvCtx(context.Background(), []string{"LANG=C"}, "ufw", "status", "numbered")
	if err != nil {
		slog.Warn("portmap: ufw rules failed", "error", err)
		return nil, firewallState{host: hostUnknown}
	}
	return parseUFWForPortMap(numbered, readUFWProfiles(ufwProfilesDir)),
		firewallState{host: hostFiltered, allowByDefault: strings.Contains(out, "allow (incoming)")}
}

// UFWPortRule is one inbound ufw rule over a span of ports. Proto is "" for a
// rule that names none, which covers both.
type UFWPortRule struct {
	Lo, Hi int
	Proto  string
	V6     bool
	// Iface is the one interface the rule is for; "" for all.
	Iface string
	Info  FirewallInfo
}

// covers reports whether the rule is over this port and protocol.
func (r UFWPortRule) covers(port int, proto string) bool {
	return port >= r.Lo && port <= r.Hi && (r.Proto == "" || r.Proto == proto)
}

// parseUFWForPortMap reads `ufw status numbered` into the inbound rules that
// name ports. A rule over several ("80,443/tcp") or over a range
// ("6000:6010/tcp") yields one entry per part, each over its whole span.
//
// The rules used to be kept in a map by port alone, and that lost most of
// what a rule says: the IPv6 twin overwrote its IPv4 rule, so the scope read
// "Anywhere (v6)" and the open-to-anywhere warning never showed; a list was
// dropped and a range kept only its first port, so a listener they covered was
// marked as having no rule; a tcp rule was shown on the udp listener of the
// same number; and an outbound rule was shown as letting connections in.
//
// A rule may also name an application profile ("OpenSSH", "Nginx Full"), whose
// ports are in profiles; an address of this host before the port; or no port
// at all ("Anywhere"). All three were skipped, and port 22 of a server that
// lets OpenSSH in was marked as having no rule.
func parseUFWForPortMap(output string, profiles map[string][]string) []UFWPortRule {
	var out []UFWPortRule
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "[") {
			continue
		}
		closeIdx := strings.Index(line, "]")
		if closeIdx < 0 {
			continue
		}
		ruleNumStr := strings.TrimSpace(strings.Trim(line[1:closeIdx], " "))
		ruleID, _ := strconv.Atoi(ruleNumStr)
		body := strings.TrimSpace(line[closeIdx+1:])
		// Strip the trailing " # comment". Split on the exact " # " sequence
		// (matching firewall_ufw.go's parser) rather than the last '#', which
		// mis-splits rules whose address or comment legitimately contains '#'.
		if hashIdx := strings.Index(body, " # "); hashIdx >= 0 {
			body = strings.TrimSpace(body[:hashIdx])
		}
		fields := strings.Fields(body)
		if len(fields) < 2 {
			continue
		}
		var action, scope string
		actionIdx := -1
		for i, f := range fields {
			switch f {
			case "ALLOW", "DENY", "REJECT", "LIMIT":
				actionIdx = i
				action = f
			}
			if actionIdx >= 0 {
				break
			}
		}
		if actionIdx < 0 {
			continue
		}
		scopeStart := actionIdx + 1
		if scopeStart < len(fields) {
			switch fields[scopeStart] {
			case "OUT", "FWD":
				// Not a rule about what may connect to this host.
				continue
			case "IN":
				scopeStart++
			}
		}
		if scopeStart < len(fields) {
			scope = strings.Join(fields[scopeStart:], " ")
		}
		v6 := strings.Contains(body, "(v6)")
		iface := ""
		if i := slices.Index(fields[:actionIdx], "on"); i > 0 && i+1 < actionIdx {
			iface = fields[i+1]
			// A rule for one interface read as letting everybody in.
			scope += " on " + iface
		}
		info := FirewallInfo{Action: action, Scope: scope, RuleID: ruleID, Source: "ufw"}
		for _, spec := range targetPorts(fields[:actionIdx], profiles) {
			for _, r := range parsePortSpec(spec) {
				// "Deny everything from 203.0.113.9" is over every port, and
				// about none of them.
				if spec == anyPort && (action == "DENY" || action == "REJECT") && !strings.HasPrefix(scope, "Anywhere") {
					continue
				}
				r.V6, r.Iface, r.Info = v6, iface, info
				out = append(out, r)
			}
		}
	}
	return out
}

const anyPort = "1:65535"

// targetPorts reads a rule's "To" column into port specs ("80,443/tcp").
func targetPorts(to []string, profiles map[string][]string) []string {
	var words []string
	for i, w := range to {
		if w == "on" && i > 0 { // "on eth0"
			break
		}
		if w != "(v6)" {
			words = append(words, w)
		}
	}
	if len(words) == 0 {
		return nil
	}
	name := strings.Join(words, " ")
	if ports, ok := profiles[name]; ok {
		return ports
	}
	if name == "Anywhere" {
		return []string{anyPort}
	}
	// An address of this host, alone or with a port after it.
	if net.ParseIP(strings.SplitN(words[0], "/", 2)[0]) != nil {
		if len(words) == 1 {
			return []string{anyPort}
		}
		if ports, ok := profiles[strings.Join(words[1:], " ")]; ok {
			return ports
		}
		return words[1:2]
	}
	return words[:1]
}

func parsePortSpec(spec string) []UFWPortRule {
	proto := ""
	if slash := strings.Index(spec, "/"); slash >= 0 {
		spec, proto = spec[:slash], spec[slash+1:]
	}
	var out []UFWPortRule
	for _, part := range strings.Split(spec, ",") {
		first, last, isRange := strings.Cut(part, ":")
		lo, err := strconv.Atoi(first)
		if err != nil || lo == 0 {
			continue
		}
		hi := lo
		if isRange {
			if hi, err = strconv.Atoi(last); err != nil {
				continue
			}
		}
		out = append(out, UFWPortRule{Lo: lo, Hi: hi, Proto: proto})
	}
	return out
}

const ufwProfilesDir = "/etc/ufw/applications.d"

// readUFWProfiles reads ufw's application profiles: sections named after the
// profile, with a line such as "ports=80,443/tcp|443/udp".
func readUFWProfiles(dir string) map[string][]string {
	profiles := map[string][]string{}
	files, _ := filepath.Glob(filepath.Join(dir, "*"))
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		name := ""
		for _, line := range strings.Split(string(raw), "\n") {
			line = strings.TrimSpace(line)
			if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
				name = line[1 : len(line)-1]
			} else if ports, ok := strings.CutPrefix(line, "ports="); ok && name != "" {
				profiles[name] = strings.Split(ports, "|")
			}
		}
	}
	return profiles
}

// collectDockerBindings flattens container port bindings into PortBinding slice.
func collectDockerBindings(ctx context.Context, dc *docker.Client) ([]PortBinding, error) {
	containers, err := dc.ListContainers(ctx)
	if err != nil {
		return nil, err
	}
	out := []PortBinding{}
	for _, c := range containers {
		name := ""
		if len(c.Names) > 0 {
			name = strings.TrimPrefix(c.Names[0], "/")
		}
		stack := c.Labels["com.docker.compose.project"]
		for _, p := range c.Ports {
			if p.PublicPort == 0 {
				continue
			}
			proto := strings.ToLower(p.Type)
			if proto == "" {
				proto = "tcp"
			}
			out = append(out, PortBinding{
				HostPort:      int(p.PublicPort),
				Proto:         proto,
				HostIP:        p.IP,
				ContainerID:   c.ID,
				ContainerName: name,
				Stack:         stack,
			})
		}
	}
	return out, nil
}
