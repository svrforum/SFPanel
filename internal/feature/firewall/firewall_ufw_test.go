package firewall

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/labstack/echo/v4"

	"github.com/svrforum/SFPanel/internal/common/platform"
)

// Real captured output from `ufw status numbered` covering IPv4, IPv6, comments,
// LIMIT, REJECT, ports, ranges, and the "(v6)" duplication that ufw emits
// alongside its dual-stack rules.
const ufwStatusNumberedFixture = `Status: active

     To                         Action      From
     --                         ------      ----
[ 1] 22/tcp                     ALLOW IN    Anywhere                   # SSH
[ 2] 80/tcp                     ALLOW IN    Anywhere
[ 3] 443                        ALLOW IN    192.168.1.0/24             # admin LAN only
[ 4] 5432/tcp                   DENY IN     Anywhere
[ 5] 22/tcp                     LIMIT IN    Anywhere
[ 6] 8080/tcp                   REJECT IN   Anywhere
[ 7] 22/tcp (v6)                ALLOW IN    Anywhere (v6)              # SSH
[ 8] 80/tcp (v6)                ALLOW IN    Anywhere (v6)
[ 9] 9000:9100/tcp              ALLOW IN    Anywhere
`

func TestParseUFWRules(t *testing.T) {
	got := parseUFWRules(ufwStatusNumberedFixture)
	if len(got) != 9 {
		t.Fatalf("expected 9 rules, got %d", len(got))
	}

	wantSelected := map[int]UFWRule{
		1: {Number: 1, To: "22/tcp", Action: "ALLOW IN", From: "Anywhere", Comment: "SSH", V6: false},
		3: {Number: 3, To: "443", Action: "ALLOW IN", From: "192.168.1.0/24", Comment: "admin LAN only", V6: false},
		5: {Number: 5, To: "22/tcp", Action: "LIMIT IN", From: "Anywhere", V6: false},
		6: {Number: 6, To: "8080/tcp", Action: "REJECT IN", From: "Anywhere", V6: false},
		7: {Number: 7, To: "22/tcp", Action: "ALLOW IN", From: "Anywhere", Comment: "SSH", V6: true},
		9: {Number: 9, To: "9000:9100/tcp", Action: "ALLOW IN", From: "Anywhere", V6: false},
	}
	for _, rule := range got {
		want, ok := wantSelected[rule.Number]
		if !ok {
			continue
		}
		if !reflect.DeepEqual(rule, want) {
			t.Errorf("rule %d: got %+v, want %+v", rule.Number, rule, want)
		}
	}
}

func TestParseUFWRules_Empty(t *testing.T) {
	got := parseUFWRules("Status: inactive\n")
	if len(got) != 0 {
		t.Errorf("expected 0 rules from inactive output, got %d", len(got))
	}
}

func TestParseUFWRules_GarbledLineSkipped(t *testing.T) {
	// A line that doesn't match `[ N] …` should be silently skipped, not
	// crash the parser.
	got := parseUFWRules(`[ 1] 22/tcp ALLOW IN Anywhere
not-a-rule line
[ 2] 80/tcp ALLOW IN Anywhere`)
	if len(got) != 2 {
		t.Errorf("expected 2 rules, got %d", len(got))
	}
}

const ssTcpFixture = `State   Recv-Q  Send-Q   Local Address:Port    Peer Address:Port  Process
LISTEN  0       128      0.0.0.0:22            0.0.0.0:*          users:(("sshd",pid=1234,fd=3))
LISTEN  0       4096     127.0.0.1:9443        0.0.0.0:*          users:(("sfpanel",pid=3361,fd=16))
LISTEN  0       128      [::]:22               [::]:*             users:(("sshd",pid=1234,fd=4))
LISTEN  0       128      [::1]:6443            [::]:*             users:(("kube-apiserver",pid=5555,fd=12))
`

func TestParseSSOutput(t *testing.T) {
	got := parseSSOutput(ssTcpFixture, "tcp")
	if len(got) != 4 {
		t.Fatalf("expected 4 listening ports, got %d", len(got))
	}

	want := []ListeningPort{
		{Protocol: "tcp", Address: "0.0.0.0", Port: 22, PID: 1234, Process: "sshd"},
		{Protocol: "tcp", Address: "127.0.0.1", Port: 9443, PID: 3361, Process: "sfpanel"},
		{Protocol: "tcp", Address: "::", Port: 22, PID: 1234, Process: "sshd"},
		{Protocol: "tcp", Address: "::1", Port: 6443, PID: 5555, Process: "kube-apiserver"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v\nwant %+v", got, want)
	}
}

func TestParseSSOutput_HeaderAndEmptyLines(t *testing.T) {
	got := parseSSOutput(`State Recv-Q Send-Q Local Address:Port Peer Address:Port Process
Netid State Recv-Q ...

`, "tcp")
	if len(got) != 0 {
		t.Errorf("expected 0 ports from header-only output, got %d", len(got))
	}
}

func TestParseSSOutput_MissingProcessIsAccepted(t *testing.T) {
	// ss without `-p` (or running as non-root) emits no users:((..)) section.
	// We still want the listening port recorded; PID/Process stay zero.
	got := parseSSOutput(`LISTEN 0 128 0.0.0.0:80 0.0.0.0:*
`, "tcp")
	if len(got) != 1 {
		t.Fatalf("expected 1 port, got %d", len(got))
	}
	if got[0].PID != 0 || got[0].Process != "" {
		t.Errorf("expected empty PID/Process, got pid=%d process=%q", got[0].PID, got[0].Process)
	}
	if got[0].Port != 80 {
		t.Errorf("port mismatch, got %d", got[0].Port)
	}
}

func TestParseAddressPort_IPv4(t *testing.T) {
	addr, port := parseAddressPort("127.0.0.1:9443")
	if addr != "127.0.0.1" || port != 9443 {
		t.Errorf("got (%q,%d); want (\"127.0.0.1\",9443)", addr, port)
	}
}

func TestParseAddressPort_IPv6(t *testing.T) {
	addr, port := parseAddressPort("[::1]:6443")
	if addr != "::1" || port != 6443 {
		t.Errorf("got (%q,%d); want (\"::1\",6443)", addr, port)
	}
}

func TestParseAddressPort_Wildcard(t *testing.T) {
	addr, port := parseAddressPort("*:22")
	if addr != "*" || port != 22 {
		t.Errorf("got (%q,%d); want (\"*\",22)", addr, port)
	}
}

// ---- args-aware Commander for EnableUFW tests ----
//
// MockCommander keys outputs only on the binary name, so `ufw status
// numbered` and `ufw show added` collide. For the EnableUFW lockout
// precheck we need to return different output per sub-command — hence
// this small test-local Commander that dispatches on the joined args.

type ufwArgsCommander struct {
	mu      sync.Mutex
	outputs map[string]string // key: name + " " + args
	errs    map[string]error
	exists  map[string]bool
	calls   []string
}

func newUFWArgsCommander() *ufwArgsCommander {
	return &ufwArgsCommander{
		outputs: make(map[string]string),
		errs:    make(map[string]error),
		exists:  make(map[string]bool),
	}
}

func (m *ufwArgsCommander) set(cmdline, out string, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.outputs[cmdline] = out
	if err != nil {
		m.errs[cmdline] = err
	}
}

func (m *ufwArgsCommander) setExists(name string, ok bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.exists[name] = ok
}

func (m *ufwArgsCommander) record(name string, args ...string) (string, error) {
	key := strings.TrimSpace(name + " " + strings.Join(args, " "))
	m.mu.Lock()
	defer m.mu.Unlock()
	m.calls = append(m.calls, key)
	return m.outputs[key], m.errs[key]
}

func (m *ufwArgsCommander) Run(name string, args ...string) (string, error) {
	return m.record(name, args...)
}
func (m *ufwArgsCommander) RunWithTimeout(_ time.Duration, name string, args ...string) (string, error) {
	return m.record(name, args...)
}
func (m *ufwArgsCommander) RunWithEnv(_ []string, name string, args ...string) (string, error) {
	return m.record(name, args...)
}
func (m *ufwArgsCommander) RunWithInput(_ string, name string, args ...string) (string, error) {
	return m.record(name, args...)
}
func (m *ufwArgsCommander) RunWithEnvCtx(ctx context.Context, _ []string, name string, args ...string) (string, error) {
	return m.RunCtx(ctx, name, args...)
}

func (m *ufwArgsCommander) RunCtx(_ context.Context, name string, args ...string) (string, error) {
	return m.record(name, args...)
}
func (m *ufwArgsCommander) Exists(name string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.exists[name]
}

// `ufw status` says inactive but `ufw show added` lists the allows — the
// precheck must consult the staged-rules list and let enable proceed.
func TestEnableUFW_AllowsWhenStagedRulesCoverBothWaysIn(t *testing.T) {
	platform.SetForTest(t, platform.Info{})
	m := newUFWArgsCommander()
	m.setExists("ufw", true)
	m.set("ufw status numbered", "Status: inactive\n", nil)
	m.set("ufw show added", "Added user rules (see 'ufw status' for running firewall):\nufw allow 22/tcp\nufw allow 9443/tcp\n", nil)
	m.set("ufw --force enable", "Firewall is active and enabled on system startup\n", nil)

	h := &Handler{Cmd: m, PanelPort: 9443}

	e := echo.New()
	req := httptest.NewRequest(http.MethodPost, "/firewall/enable", nil)
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)

	if err := h.EnableUFW(c); err != nil {
		t.Fatalf("EnableUFW: %v", err)
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	// Confirm `ufw --force enable` was actually invoked — proves the
	// precheck saw the staged allow and let enable proceed.
	calledEnable := false
	for _, c := range m.calls {
		if c == "ufw --force enable" {
			calledEnable = true
			break
		}
	}
	if !calledEnable {
		t.Errorf("expected `ufw --force enable` to be called; got %v", m.calls)
	}
}

// Turning the firewall on closes every port no staged rule allows. The refusal
// names which of the two ways in that is, so that the page can say it, and
// nothing is turned on. With SSH allowed it used to go on in silence, and the
// panel could not be opened again.
func TestEnableUFW_RefusesToCloseAWayIn(t *testing.T) {
	platform.SetForTest(t, platform.Info{})
	for _, tc := range []struct{ label, staged, ports string }{
		{"nothing allowed", "", "22, 9443"},
		{"only SSH allowed", "ufw allow 22/tcp\n", "9443"},
		{"only the panel allowed", "ufw allow 9443/tcp\n", "22"},
	} {
		t.Run(tc.label, func(t *testing.T) {
			m := newUFWArgsCommander()
			m.setExists("ufw", true)
			m.set("ufw status numbered", "Status: inactive\n", nil)
			m.set("ufw show added", "Added user rules (see 'ufw status' for running firewall):\n"+tc.staged, nil)
			h := &Handler{Cmd: m, PanelPort: 9443}

			rec := httptest.NewRecorder()
			if err := h.EnableUFW(echo.New().NewContext(httptest.NewRequest(http.MethodPost, "/firewall/enable", nil), rec)); err != nil {
				t.Fatal(err)
			}
			var resp struct {
				Error struct {
					Code    string            `json:"code"`
					Details map[string]string `json:"details"`
				} `json:"error"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
				t.Fatalf("unmarshal: %v — body=%s", err, rec.Body.String())
			}
			// Its own code, so the page can say it in the panel's language
			// rather than show this English message (#110).
			if rec.Code != http.StatusConflict || resp.Error.Code != "UFW_LOCKOUT" {
				t.Fatalf("answered %d %s, want 409 UFW_LOCKOUT", rec.Code, resp.Error.Code)
			}
			if resp.Error.Details["access_ports"] != tc.ports || resp.Error.Details["panel_port"] != "9443" {
				t.Errorf("details = %v, want access_ports %q and panel_port 9443", resp.Error.Details, tc.ports)
			}
			if slices.Contains(m.calls, "ufw --force enable") {
				t.Errorf("enabled despite the refusal: %v", m.calls)
			}

			// Told to go on, it goes on.
			m.set("ufw --force enable", "Firewall is active\n", nil)
			rec = httptest.NewRecorder()
			if err := h.EnableUFW(echo.New().NewContext(httptest.NewRequest(http.MethodPost, "/firewall/enable?force=true", nil), rec)); err != nil {
				t.Fatal(err)
			}
			if rec.Code != http.StatusOK || !slices.Contains(m.calls, "ufw --force enable") {
				t.Errorf("forced: %d, calls %v", rec.Code, m.calls)
			}
		})
	}
}

// ufw binds "port" to the address clause before it. A rule with only a source
// was built as "from X proto tcp port N", which ufw stores as X's source port
// N, so a rule meant to let a subnet reach the panel let none of it in, and
// enabling UFW then cut the panel off. ufw --dry-run turns the expected forms
// below into --dport rules.
func TestBuildUFWAddArgs(t *testing.T) {
	for _, tc := range []struct {
		name string
		req  AddRuleRequest
		want string
	}{
		{"port only", AddRuleRequest{Action: "allow", Port: "3628", Protocol: "any"}, "allow 3628"},
		{"port and protocol", AddRuleRequest{Action: "allow", Port: "3628", Protocol: "tcp"}, "allow proto tcp to any port 3628"},
		{"source only", AddRuleRequest{Action: "allow", Port: "3628", Protocol: "tcp", From: "198.51.100.0/24"}, "allow from 198.51.100.0/24 to any proto tcp port 3628"},
		{"source only, any protocol", AddRuleRequest{Action: "allow", Port: "3628", Protocol: "any", From: "198.51.100.0/24"}, "allow from 198.51.100.0/24 to any port 3628"},
		{"destination only", AddRuleRequest{Action: "allow", Port: "3628", Protocol: "tcp", To: "192.0.2.10"}, "allow to 192.0.2.10 proto tcp port 3628"},
		{"source and destination", AddRuleRequest{Action: "allow", Port: "3628", Protocol: "tcp", From: "198.51.100.0/24", To: "192.0.2.10"}, "allow from 198.51.100.0/24 to 192.0.2.10 proto tcp port 3628"},
		{"any source is no source", AddRuleRequest{Action: "deny", Port: "23", Protocol: "tcp", From: "any"}, "deny proto tcp to any port 23"},
	} {
		if got := strings.Join(buildUFWAddArgs(tc.req), " "); got != tc.want {
			t.Errorf("%s: ufw %s, want ufw %s", tc.name, got, tc.want)
		}
	}
}

// The form showed "80, 443, 8000:8080" as its example and refused a list.
// ufw takes a list of numbers and ranges, but only with tcp or udp.
func TestValidPort(t *testing.T) {
	for port, want := range map[string]bool{
		"22": true, "8000:8080": true, "ssh": true,
		"80,443": true, "80,443,8000:8080": true,
		"ssh,http": false, "80,,443": false, "80,": false, "80, 443": false,
		"22;id": false, "$(id)": false,
	} {
		if got := validPort.MatchString(port); got != want {
			t.Errorf("validPort(%q) = %v, want %v", port, got, want)
		}
	}
}

func TestAddRuleRangeOrListNeedsAProtocol(t *testing.T) {
	for _, port := range []string{"80,443", "8000:8080"} {
		m := newUFWArgsCommander()
		m.setExists("ufw", true)
		h := &Handler{Cmd: m, PanelPort: 9443}
		body := `{"action":"allow","port":"` + port + `","protocol":"any"}`
		req := httptest.NewRequest(http.MethodPost, "/firewall/rules", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		if err := h.AddRule(echo.New().NewContext(req, rec)); err != nil {
			t.Fatal(err)
		}
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "needs tcp or udp") {
			t.Errorf("%s with any protocol: %d %s", port, rec.Code, rec.Body.String())
		}
	}
}

// A deny list with 22 in it is refused like a deny on 22, with the lockout
// code the page translates.
func TestAddRuleRefusesADenyListWithSSH(t *testing.T) {
	platform.SetForTest(t, platform.Info{})
	m := newUFWArgsCommander()
	m.setExists("ufw", true)
	h := &Handler{Cmd: m, PanelPort: 9443}
	req := httptest.NewRequest(http.MethodPost, "/firewall/rules", strings.NewReader(`{"action":"deny","port":"80,22","protocol":"tcp"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	if err := h.AddRule(echo.New().NewContext(req, rec)); err != nil {
		t.Fatal(err)
	}
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), `"UFW_LOCKOUT"`) {
		t.Errorf("got %d %s, want 409 UFW_LOCKOUT", rec.Code, rec.Body.String())
	}
	for _, c := range m.calls {
		if strings.HasPrefix(c, "ufw deny") {
			t.Errorf("ran %q", c)
		}
	}
}

// An outgoing or routed allow for a port lets nothing in to it, and the
// guard counted one as the access that remains: deleting the last inbound
// SSH allow beside `ufw allow out 22/tcp`, or a node's last inbound allow for
// a cluster port beside an outgoing one, went through.
func TestOnlyAnInboundAllowKeepsAPortOpen(t *testing.T) {
	const numbered = `Status: active

     To                         Action      From
     --                         ------      ----
[ 1] 22/tcp                     ALLOW IN    Anywhere
[ 2] 22/tcp                     ALLOW OUT   Anywhere                   (out)
[ 3] 3629/tcp                   ALLOW IN    198.51.100.0/24
[ 4] 3629/tcp                   ALLOW OUT   Anywhere                   (out)
[ 5] 3629/tcp                   ALLOW FWD   Anywhere
[ 6] 3630/tcp                   ALLOW IN    198.51.100.0/24
`
	for _, tc := range []struct {
		name, number, port string // port: the cluster port the refusal names, "" for the SSH refusal
	}{
		{"the last inbound SSH allow", "1", ""},
		{"the last inbound allow for gRPC", "3", "3629"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			platform.SetForTest(t, platform.Info{})
			m := newUFWArgsCommander()
			m.setExists("ufw", true)
			m.set("ufw status numbered", numbered, nil)
			h := &Handler{Cmd: m, PanelPort: 3628, ClusterPorts: func() []int { return []int{3629, 3630} }}
			rec := call(t, h.DeleteRule, http.MethodDelete, "/firewall/rules/"+tc.number, "", "number", tc.number)
			e := decode(t, rec)
			if rec.Code != http.StatusConflict || e.Error.Code != "UFW_LOCKOUT" || e.Error.Details["cluster_ports"] != tc.port {
				t.Errorf("got %d %s, want 409 UFW_LOCKOUT (cluster ports %q)", rec.Code, rec.Body.String(), tc.port)
			}
			for _, c := range m.calls {
				if strings.HasPrefix(c, "ufw --force delete") {
					t.Errorf("ran %q", c)
				}
			}
		})
	}
}

// With ufw off, the guard reads the staged rules from `ufw show added`, which
// writes an allow with a source in full ("from X to any port N"); the guard
// skipped every such line, so a rule set that opened SSH or a node's cluster
// ports to the right addresses alone was refused as a lockout.
func TestEnableUFWCountsAStagedAllowWithASource(t *testing.T) {
	for _, tc := range []struct {
		name   string
		ports  func() []int
		staged string
	}{
		{"SSH and the panel from the admin network", nil, "ufw allow from 198.51.100.0/24 to any port 22,3628 proto tcp\n"},
		{"an agent's ports from its manager", func() []int { return []int{3629, 3628} },
			"ufw allow 22/tcp\nufw allow from 198.51.100.10 to any port 3628,3629 proto tcp\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			platform.SetForTest(t, platform.Info{})
			m := newUFWArgsCommander()
			m.setExists("ufw", true)
			m.set("ufw status numbered", "Status: inactive\n", nil)
			m.set("ufw show added", "Added user rules (see 'ufw status' for running firewall):\n"+tc.staged, nil)
			h := &Handler{Cmd: m, PanelPort: 3628, ClusterPorts: tc.ports}
			rec := call(t, h.EnableUFW, http.MethodPost, "/firewall/enable", "")
			if rec.Code != http.StatusOK || !slices.Contains(m.calls, "ufw --force enable") {
				t.Errorf("got %d %s, ran %q; want the enable to run", rec.Code, rec.Body.String(), m.calls)
			}
		})
	}
}
