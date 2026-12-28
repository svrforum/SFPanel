package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/svrforum/SFPanel/internal/config"
)

// scripts/install.sh is what puts this binary on a host. Its closing advice
// is where a Proxmox VE host differs: it must never send the operator to ufw
// there, which beside pve-firewall cuts the web UI on 8006 and the cluster,
// and with the Proxmox firewall on it has to name the rule that lets the
// panel's port through. Each case runs print_success with only the commands
// the case gives it on PATH, so whatever the machine running the test has
// installed (sudo, ufw, dpkg) cannot leak in.

const installScript = "../../scripts/install.sh"

// installHarness runs install.sh's functions in a tree of its own: the script
// without its closing main "$@", a config dir holding a config.yaml, install,
// data and log dirs, and a PATH with only the tools the functions use and the
// stubs a test gives. What it runs never reaches the real /etc/sfpanel or
// /usr/local/bin.
type installHarness struct {
	t                                 *testing.T
	bash, dir, lib, bin               string
	cfgDir, installDir, dataDir, logs string
}

func newInstallHarness(t *testing.T, stubs map[string]string) *installHarness {
	t.Helper()
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash is not installed")
	}
	script, err := os.ReadFile(installScript)
	if err != nil {
		t.Fatal(err)
	}
	// Everything but the closing `main "$@"`, so sourcing it runs nothing.
	lib, found := strings.CutSuffix(string(script), "\nmain \"$@\"\n")
	if !found {
		t.Fatal(`install.sh no longer ends with main "$@"; this test sources everything before it`)
	}
	dir := t.TempDir()
	h := &installHarness{t: t, bash: bash, dir: dir,
		lib: filepath.Join(dir, "install-lib.sh"), bin: filepath.Join(dir, "bin"),
		cfgDir: filepath.Join(dir, "etc"), installDir: filepath.Join(dir, "usr-local-bin"),
		dataDir: filepath.Join(dir, "var-lib"), logs: filepath.Join(dir, "var-log")}
	if err := os.WriteFile(h.lib, []byte(lib+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{h.cfgDir, h.installDir, h.dataDir, h.logs, h.bin} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	h.writeConfig([]byte("server:\n  port: 3628\n  tls:\n    enabled: true\n"))

	for _, tool := range []string{"awk", "grep", "sed", "cat", "head"} {
		p, err := exec.LookPath(tool)
		if err != nil {
			t.Skipf("%s is not installed", tool)
		}
		if err := os.Symlink(p, filepath.Join(h.bin, tool)); err != nil {
			t.Fatal(err)
		}
	}
	if _, ok := stubs["systemctl"]; !ok {
		stubs["systemctl"] = "exit 0" // is-active: the service is up
	}
	for name, body := range stubs {
		h.stub(filepath.Join(h.bin, name), body)
	}
	return h
}

func (h *installHarness) stub(path, body string) {
	h.t.Helper()
	if err := os.WriteFile(path, []byte("#!"+h.bash+"\n"+body+"\n"), 0o755); err != nil {
		h.t.Fatal(err)
	}
}

// writeConfig replaces the harness's config.yaml.
func (h *installHarness) writeConfig(data []byte) {
	h.t.Helper()
	if err := os.WriteFile(h.configPath(), data, 0o600); err != nil {
		h.t.Fatal(err)
	}
}

func (h *installHarness) configPath() string { return filepath.Join(h.cfgDir, "config.yaml") }

// stubSfpanel installs an sfpanel that records its arguments as a call, then
// runs body.
func (h *installHarness) stubSfpanel(body string) {
	h.stub(filepath.Join(h.installDir, "sfpanel"), `echo "sfpanel $*" >> "$HOME/calls"`+"\n"+body)
}

// calls are what the recording stubs were run with, in order.
func (h *installHarness) calls() []string {
	h.t.Helper()
	data, err := os.ReadFile(filepath.Join(h.dir, "calls"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		h.t.Fatal(err)
	}
	return strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
}

// run sources install.sh with its directories pointed into the harness, runs
// script with args as its "$@", and returns the output and the exit code.
func (h *installHarness) run(script string, args ...string) (string, int) {
	h.t.Helper()
	argv := append([]string{"-c", `source "$1"
CONFIG_DIR="$2"; INSTALL_DIR="$3"; DATA_DIR="$4"; LOG_DIR="$5"
shift 5
RED=''; GREEN=''; YELLOW=''; CYAN=''; NC=''
check_systemd() { return 0; }
` + script, "install.sh", h.lib, h.cfgDir, h.installDir, h.dataDir, h.logs}, args...)
	cmd := exec.Command(h.bash, argv...)
	cmd.Env = []string{"PATH=" + h.bin, "HOME=" + h.dir, "LC_ALL=C.UTF-8"}
	out, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	switch {
	case err == nil:
		return string(out), 0
	case errors.As(err, &exit):
		return string(out), exit.ExitCode()
	}
	h.t.Fatalf("run bash: %v", err)
	return "", 0
}

func runInstallSummary(t *testing.T, stubs map[string]string) string {
	t.Helper()
	out, code := newInstallHarness(t, stubs).run("print_success 1.2.3 install")
	if code != 0 {
		t.Fatalf("print_success: exit %d\n%s", code, out)
	}
	return out
}

// runInstallFunc runs script after sourcing install.sh, on a host that is not
// Proxmox VE and has no ufw, with the service running.
func runInstallFunc(t *testing.T, script string) (string, int) {
	t.Helper()
	return newInstallHarness(t, map[string]string{"dpkg-query": pveNeverThere}).run(script)
}

// dpkg-query as it answers for pve-manager: ii installed, rc removed with its
// configuration left, nothing at all (exit 1) on a host that never had it.
const (
	pveInstalled  = `echo "ii "`
	pveRemoved    = `echo "rc "`
	pveNeverThere = `echo "dpkg-query: no packages found matching pve-manager" >&2; exit 1`
)

// addresses is what ip prints for a server on a LAN, with Docker and Tailscale
// beside: neither is an address the first setup may be made from.
const lanAddresses = `cat <<'EOF'
2: eth0    inet 192.0.2.10/24 brd 192.0.2.255 scope global eth0\       valid_lft forever
2: eth0    inet 10.0.0.5/24 brd 10.0.0.255 scope global eth0\       valid_lft forever
4: docker0    inet 172.17.0.1/16 brd 172.17.255.255 scope global docker0\       valid_lft forever
5: tailscale0    inet 100.64.0.7/32 scope global tailscale0\       valid_lft forever
EOF`

func TestInstallSummaryOnProxmoxWithFirewallOn(t *testing.T) {
	out := runInstallSummary(t, map[string]string{
		"dpkg-query":   pveInstalled,
		"pve-firewall": `echo "Status: enabled/running"`,
	})
	for _, want := range []string{
		"The Proxmox VE firewall is on",
		"/etc/pve/firewall/cluster.fw",
		"IN ACCEPT -source <trusted-cidr> -p tcp -dport 3628",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("summary is missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(strings.ToLower(out), "ufw") {
		t.Errorf("summary on Proxmox VE mentions ufw:\n%s", out)
	}
}

func TestInstallSummaryOnProxmoxWithFirewallOff(t *testing.T) {
	out := runInstallSummary(t, map[string]string{
		"dpkg-query":   pveInstalled,
		"pve-firewall": `echo "Status: disabled/running"`,
		"ufw":          `echo "Status: active"`,
	})
	if strings.Contains(out, "IN ACCEPT") {
		t.Errorf("summary prints a rule for a firewall that is off:\n%s", out)
	}
	if strings.Contains(strings.ToLower(out), "ufw") {
		t.Errorf("summary on Proxmox VE advises ufw:\n%s", out)
	}
}

// The way in comes first, by the addresses this server has; the address used to
// be a placeholder, seven lines down.
func TestInstallSummaryGivesTheAddressesToOpen(t *testing.T) {
	out := runInstallSummary(t, map[string]string{"dpkg-query": pveNeverThere, "ip": lanAddresses})
	for _, want := range []string{"://10.0.0.5:3628", "ssh -L 3628:127.0.0.1:3628 <user>@192.0.2.10", "Create the admin account now"} {
		if !strings.Contains(out, want) {
			t.Errorf("summary is missing %q:\n%s", want, out)
		}
	}
	for _, not := range []string{"://192.0.2.10", "172.17.0.1", "100.64.0.7", "<server-ip>", "ufw"} {
		if strings.Contains(out, not) {
			t.Errorf("summary has %q:\n%s", not, out)
		}
	}

	public := runInstallSummary(t, map[string]string{"dpkg-query": pveNeverThere, "ip": `echo "2: eth0 inet 192.0.2.10/24 scope global eth0"`})
	if !strings.Contains(public, "public address") || !strings.Contains(public, "<user>@192.0.2.10") || strings.Contains(public, "same network, open") {
		t.Errorf("a server with a public address only:\n%s", public)
	}

	bare := runInstallSummary(t, map[string]string{"dpkg-query": pveRemoved, "pve-firewall": `echo "Status: enabled/running"`})
	if !strings.Contains(bare, "://<server-ip>:3628") || strings.Contains(bare, "Proxmox") {
		t.Errorf("without ip, on a host that is no Proxmox VE any more:\n%s", bare)
	}
}

func TestInstallSummarySaysWhenUfwClosesThePort(t *testing.T) {
	const active = "echo 'Status: active'; echo; echo 'To  Action  From'; "
	sum := func(ufw string) string {
		return runInstallSummary(t, map[string]string{"dpkg-query": pveNeverThere, "ufw": ufw, "sudo": "exit 0", "ip": `echo "2: eth0 inet 10.0.0.5/24 scope global eth0"`})
	}
	if out := sum(active + "echo '22/tcp  ALLOW  Anywhere'"); !strings.Contains(out, "sudo ufw allow from 10.0.0.0/24 to any port 3628 proto tcp") {
		t.Errorf("ufw closes the port and the summary does not say so:\n%s", out)
	}
	for _, open := range []string{active + "echo '3628/tcp  ALLOW  10.0.0.0/24'", active + "echo 'Anywhere  ALLOW  10.0.0.0/24'", "echo 'Status: inactive'"} {
		if out := sum(open); strings.Contains(out, "ufw") {
			t.Errorf("nothing is closed (%s), and the summary speaks of ufw:\n%s", open, out)
		}
	}
}

// RestrictSUIDSGID makes every chmod that sets a setuid or setgid bit fail
// with EPERM, in the panel and every child: apt and dpkg installing sudo,
// mount.nfs or postfix's postdrop then fail mid-transaction.
func TestInstallScriptUnitLetsDpkgSetSetuidBits(t *testing.T) {
	script, err := os.ReadFile(installScript)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(script), "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "RestrictSUIDSGID=") {
			t.Errorf("the unit template sets %q", line)
		}
	}
}

// agentArgs are what the installer is handed by the command 'sfpanel cluster
// token --agent' prints.
var agentArgs = []string{"--agent", "192.0.2.1:3629", "tok", "--ca", "sha256:abc"}

// agentCluster is an agent's cluster block as 'sfpanel agent join' saves it.
var agentCluster = config.ClusterConfig{Enabled: true, Role: config.ClusterRoleAgent, Name: "c", NodeID: "a1", GRPCPort: 3629,
	AdvertiseAddress: "192.0.2.10", Managers: []config.ManagerRef{{ID: "m1", GRPCAddress: "192.0.2.1:3629"}}}

// installConfig is config.yaml as the panel writes it (yaml.v3, four-space
// indent) for a panel on port with this cluster block.
func installConfig(t *testing.T, port int, c config.ClusterConfig) []byte {
	t.Helper()
	cfg := &config.Config{}
	cfg.Server.Port = port
	cfg.Server.TLS.Enabled = true
	cfg.Cluster = c
	data, err := yaml.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestInstallParsesAgentArgs(t *testing.T) {
	out, code := runInstallFunc(t, `parse_agent_args --agent 192.0.2.1:3629 tok --ca sha256:abc --advertise 192.0.2.10; echo "$AGENT_MANAGER|$AGENT_TOKEN|$AGENT_CA|$AGENT_ADVERTISE"`)
	if code != 0 || !strings.Contains(out, "192.0.2.1:3629|tok|sha256:abc|192.0.2.10") {
		t.Fatalf("exit %d: %s", code, out)
	}
	// In any order, and --advertise may be left out.
	out, code = runInstallFunc(t, `parse_agent_args --ca sha256:abc --agent 192.0.2.1:3629 tok; echo "$AGENT_MANAGER|$AGENT_TOKEN|$AGENT_CA|$AGENT_ADVERTISE|"`)
	if code != 0 || !strings.Contains(out, "192.0.2.1:3629|tok|sha256:abc||") {
		t.Fatalf("exit %d: %s", code, out)
	}
	// What it can tell is wrong stops the installer with the reason, before
	// anything is downloaded. An argument it does not know is not skipped: a
	// misspelt --advertise would have the agent registered at another address.
	for _, tc := range []struct{ args, reason string }{
		{"--agent 192.0.2.1:3629 tok", "--ca is missing"},
		{"--agent 192.0.2.1:3629 --ca sha256:abc", "--agent needs the manager's address and the join token"},
		{"--agent 192.0.2.1:3629", "--agent needs the manager's address and the join token"},
		{"--ca sha256:abc", "--agent <manager>:3629 <token> is missing"},
		{"--agent 192.0.2.1 tok --ca sha256:abc", "needs a port"},
		{"--agent 192.0.2.1:http tok --ca sha256:abc", "needs a port"},
		{"--agent 192.0.2.1:65536 tok --ca sha256:abc", "needs a port"},
		{"--agent :3629 tok --ca sha256:abc", "needs a port"},
		{"--agent 192.0.2.1:3629 tok --ca", "--ca needs a value"},
		{"--agent 192.0.2.1:3629 tok --ca sha256:abc --advertise", "--advertise needs a value"},
		{"--agent 192.0.2.1:3629 tok --ca sha256:abc --name", "--name needs a value"},
		{"--agent 192.0.2.1:3629 tok --ca sha256:abc --advertize 192.0.2.10", "Unknown argument: --advertize"},
		{"--agent 192.0.2.1:3629 tok extra --ca sha256:abc", "Unknown argument: extra"},
	} {
		out, code := runInstallFunc(t, "parse_agent_args "+tc.args+"; echo parsed")
		if code != 1 || !strings.Contains(out, tc.reason) || strings.Contains(out, "parsed") {
			t.Errorf("parse_agent_args %s: exit %d, want 1 saying %q:\n%s", tc.args, code, tc.reason, out)
		}
	}

	// --name reaches 'sfpanel agent join' when it is given, and only then:
	// this script is fetched from main, and a release from before --name
	// refuses an option it does not know.
	for _, tc := range []struct{ args, want string }{
		{"--agent 192.0.2.1:3629 tok --name web-7 --ca sha256:abc", "sfpanel agent join 192.0.2.1:3629 tok --ca sha256:abc --name web-7 --config "},
		{"--agent 192.0.2.1:3629 tok --ca sha256:abc", "sfpanel agent join 192.0.2.1:3629 tok --ca sha256:abc --config "},
	} {
		h := newInstallHarness(t, map[string]string{})
		h.stubSfpanel("exit 0")
		if out, code := h.run("parse_agent_args " + tc.args + "; run_agent_join no-restart"); code != 0 {
			t.Fatalf("%s: exit %d:\n%s", tc.args, code, out)
		}
		calls := h.calls()
		if len(calls) != 1 || !strings.HasPrefix(calls[0], tc.want) || strings.Count(calls[0], "--name") != strings.Count(tc.want, "--name") {
			t.Fatalf("%s: ran %q, want %q…", tc.args, calls, tc.want)
		}
	}
}

// An agent's closing summary has no admin-setup step and no browser URL —
// nobody signs in to an agent — and says which ports its managers need.
func TestInstallSummaryForAnAgent(t *testing.T) {
	out, code := runInstallFunc(t, `AGENT_MANAGER=192.0.2.1:3629; print_success 0.0.0 install`)
	if code != 0 {
		t.Fatalf("exit %d:\n%s", code, out)
	}
	if strings.Contains(out, "set up") || strings.Contains(out, "First visit") {
		t.Fatalf("agent summary offers admin setup:\n%s", out)
	}
	for _, want := range []string{"agent", "3628", "3629"} {
		if !strings.Contains(out, want) {
			t.Fatalf("agent summary lacks %q:\n%s", want, out)
		}
	}
	// "Set up the admin account" is capitalised, and the setup line is not
	// the only one that sends a browser to the panel.
	lower := strings.ToLower(out)
	for _, reject := range []string{"set up", "setup", "access:", "<server-ip>", "2fa"} {
		if strings.Contains(lower, reject) {
			t.Errorf("agent summary says %q:\n%s", reject, out)
		}
	}
	for _, want := range []string{
		"joined the cluster at 192.0.2.1:3629 as an agent; manage it from a manager's panel",
		"Its managers reach this server on TCP 3628 (panel) and 3629 (cluster gRPC)",
		"no Raft port (3630)",
		"sfpanel agent status",
		"sfpanel agent reset --yes",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("agent summary lacks %q:\n%s", want, out)
		}
	}
	// Without systemd nothing was started: it says how, and still no URL.
	out, code = runInstallFunc(t, `check_systemd() { return 1; }; AGENT_MANAGER=192.0.2.1:3629; print_success 0.0.0 install`)
	if code != 0 || !strings.Contains(out, "Launch it manually") || strings.Contains(out, "Then open") || strings.Contains(out, "<server-ip>") {
		t.Fatalf("exit %d:\n%s", code, out)
	}
	// A gRPC port the shell would read as octal is not one: after a join that
	// worked, the summary must not end the installer with an error.
	h := newInstallHarness(t, map[string]string{"dpkg-query": pveNeverThere})
	h.writeConfig([]byte("server:\n  port: 3628\ncluster:\n  role: agent\n  grpc_port: 03629\n"))
	if out, code := h.run(`AGENT_MANAGER=192.0.2.1:3629; print_success 0.0.0 install`); code != 0 || !strings.Contains(out, "3628 (panel) and 3629 (cluster gRPC)") {
		t.Fatalf("exit %d:\n%s", code, out)
	}
}

// read_cluster_value reads config.yaml as the panel writes it (yaml.v3, four
// spaces) and as an operator may (two spaces, quotes, comments), and only
// the keys directly under cluster: — a nested key of the same name, or one
// under another block, is not the cluster's.
func TestInstallReadsTheClusterBlock(t *testing.T) {
	const handWritten = "server:\n  port: 3628\n  role: manager\ncluster:\n  # joined by hand\n\n  enabled: true\n" +
		"  role: \"agent\"   # set by the join\n  grpc_port: '4000'\n  managers:\n    - id: m1\n      role: manager\nlog:\n  level: info\n"
	const nestedOnly = "cluster:\n  enabled: true\n  raft:\n    role: agent\n"
	for _, tc := range []struct {
		name   string
		config []byte // nil: no config.yaml at all
		key    string
		want   string
	}{
		{"as the panel writes it", installConfig(t, 3628, agentCluster), "role", "agent"},
		{"as the panel writes it", installConfig(t, 3628, agentCluster), "grpc_port", "3629"},
		{"as the panel writes it", installConfig(t, 3628, agentCluster), "node_id", "a1"},
		{"by hand", []byte(handWritten), "role", "agent"},
		{"by hand", []byte(handWritten), "grpc_port", "4000"},
		{"by hand", []byte(handWritten), "enabled", "true"},
		{"nested only", []byte(nestedOnly), "role", ""},
		{"no cluster block", []byte("server:\n  role: agent\n"), "role", ""},
		{"no config", nil, "role", ""},
	} {
		h := newInstallHarness(t, map[string]string{})
		if tc.config == nil {
			if err := os.Remove(h.configPath()); err != nil {
				t.Fatal(err)
			}
		} else {
			h.writeConfig(tc.config)
		}
		out, code := h.run(`echo "[$(read_cluster_value ` + tc.key + `)]"`)
		if code != 0 || strings.TrimSpace(out) != "["+tc.want+"]" {
			t.Errorf("%s, %s: exit %d, %q, want [%s]", tc.name, tc.key, code, out, tc.want)
		}
	}
}

// The ports an agent's managers have to get through to are the agent's own:
// the panel port and the cluster gRPC port of its config.yaml, as the panel
// writes it. The firewall named is the host's — never ufw on Proxmox VE.
func TestInstallAgentFirewallAdvice(t *testing.T) {
	cluster := agentCluster
	cluster.GRPCPort = 4000
	for _, tc := range []struct {
		name         string
		stubs        map[string]string
		want, reject []string
	}{
		{"no firewall", map[string]string{"dpkg-query": pveNeverThere},
			[]string{"No active ufw firewall detected — 8443 and 4000 may be reachable from anywhere"},
			[]string{"Proxmox", "ufw allow"}},
		{"ufw on", map[string]string{"dpkg-query": pveNeverThere, "ufw": `echo "Status: active"`, "sudo": "exit 0"},
			[]string{"sudo ufw allow from <manager-ip> to any port 8443,4000 proto tcp"},
			[]string{"Proxmox", "No active ufw"}},
		{"Proxmox, firewall on", map[string]string{"dpkg-query": pveInstalled, "pve-firewall": `echo "Status: enabled/running"`},
			[]string{"The Proxmox VE firewall is on", "IN ACCEPT -source <manager-ips> -p tcp -dport 8443,4000"},
			[]string{"ufw"}},
		{"Proxmox, firewall off", map[string]string{"dpkg-query": pveInstalled, "pve-firewall": `echo "Status: disabled/running"`},
			[]string{"The Proxmox VE firewall is off — 8443 and 4000 may be reachable from anywhere"},
			[]string{"IN ACCEPT", "No active ufw", "ufw allow"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newInstallHarness(t, tc.stubs)
			h.writeConfig(installConfig(t, 8443, cluster))
			out, code := h.run(`AGENT_MANAGER=192.0.2.1:3629; print_success 1.2.3 install`)
			if code != 0 {
				t.Fatalf("exit %d:\n%s", code, out)
			}
			for _, want := range append(tc.want, "TCP 8443 (panel) and 4000 (cluster gRPC)", "no Raft port (4001)") {
				if !strings.Contains(out, want) {
					t.Errorf("summary is missing %q:\n%s", want, out)
				}
			}
			for _, reject := range tc.reject {
				if strings.Contains(out, reject) {
					t.Errorf("summary says %q:\n%s", reject, out)
				}
			}
		})
	}
}

// An agent upgraded by the plain installer is told what it is, not handed a
// browser URL its panel would refuse. The firewall advice was its join's.
func TestInstallSummaryForAnUpgradedAgent(t *testing.T) {
	h := newInstallHarness(t, map[string]string{"dpkg-query": pveNeverThere})
	h.writeConfig(installConfig(t, 3628, agentCluster))
	out, code := h.run(`print_success 1.2.3 upgrade`)
	if code != 0 || !strings.Contains(out, "SFPanel upgraded to v1.2.3") || !strings.Contains(out, "an agent of a cluster; manage it from a manager's panel") {
		t.Fatalf("exit %d:\n%s", code, out)
	}
	for _, reject := range []string{"Access:", "<server-ip>", "Its managers reach"} {
		if strings.Contains(out, reject) {
			t.Errorf("summary says %q:\n%s", reject, out)
		}
	}
}

// run_agent_join hands 'sfpanel agent join' what parse_agent_args read and
// the installer's config, with --no-restart while the service is stopped or
// not set up yet. A join that fails stops the installer, saying how to run it
// again — with no token in it: the one used may be spent. Once the config is
// an agent's, a new binary that fails to start is not swapped back for the
// old one, which may predate agents and would come up open as a manager.
func TestInstallRunsTheAgentJoin(t *testing.T) {
	const set = `AGENT_MANAGER=192.0.2.1:3629; AGENT_TOKEN=0123abcd.4567ef; AGENT_CA=sha256:abc; `
	h := newInstallHarness(t, map[string]string{})
	h.stubSfpanel("exit 0")
	if out, code := h.run(set + `AGENT_ADVERTISE=192.0.2.10; BINARY_BACKED_UP=1; run_agent_join no-restart; echo "backed up: $BINARY_BACKED_UP"`); code != 0 || !strings.Contains(out, "backed up: 0") {
		t.Fatalf("exit %d:\n%s", code, out)
	}
	if out, code := h.run(set + `run_agent_join restart`); code != 0 {
		t.Fatalf("exit %d:\n%s", code, out)
	}
	want := []string{
		"sfpanel agent join 192.0.2.1:3629 0123abcd.4567ef --ca sha256:abc --advertise 192.0.2.10 --config " + h.configPath() + " --no-restart",
		"sfpanel agent join 192.0.2.1:3629 0123abcd.4567ef --ca sha256:abc --config " + h.configPath(),
	}
	if got := h.calls(); !slices.Equal(got, want) {
		t.Fatalf("calls:\n%q\nwant:\n%q", got, want)
	}

	// And they are what 'sfpanel agent join' takes: its parser is the other
	// half of this command line.
	pin := "sha256:" + strings.Repeat("ab", 32)
	c := newInstallHarness(t, map[string]string{})
	c.stub(filepath.Join(c.installDir, "sfpanel"), `printf '%s\n' "$@" > "$HOME/args"`)
	if out, code := c.run(`AGENT_MANAGER=192.0.2.1:3629; AGENT_TOKEN=tok; AGENT_CA=` + pin + `; AGENT_ADVERTISE=192.0.2.10; AGENT_NAME=web-7; run_agent_join no-restart`); code != 0 {
		t.Fatalf("exit %d:\n%s", code, out)
	}
	data, err := os.ReadFile(filepath.Join(c.dir, "args"))
	if err != nil {
		t.Fatal(err)
	}
	args := strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
	if len(args) < 2 || args[0] != "agent" || args[1] != "join" {
		t.Fatalf("ran sfpanel %q", args)
	}
	if a, err := parseAgentJoinArgs(args[2:]); err != nil || a.Manager != "192.0.2.1:3629" || a.Token != "tok" || a.Pin != pin ||
		a.Advertise != "192.0.2.10" || a.Name != "web-7" || a.ConfigPath != c.configPath() || !a.NoRestart {
		t.Fatalf("parseAgentJoinArgs(%q) = %+v, %v", args[2:], a, err)
	}

	failing := newInstallHarness(t, map[string]string{})
	failing.stubSfpanel(`echo "Agent join failed: join token already used" >&2; exit 1`)
	out, code := failing.run(set + `AGENT_NAME=web-7; run_agent_join no-restart; echo "went on"`)
	if code != 1 || strings.Contains(out, "went on") {
		t.Fatalf("exit %d, want 1 and a stop:\n%s", code, out)
	}
	for _, want := range []string{
		"Agent join failed: join token already used",
		"sfpanel was not started",
		"bash -s -- --agent 192.0.2.1:3629 <token> --ca sha256:abc --name web-7",
		"sfpanel cluster token --agent",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("failure says nothing of %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "0123abcd.4567ef") {
		t.Errorf("failure prints the token:\n%s", out)
	}
}

// installSteps is a script that runs main with every step that touches the
// host replaced by a line naming it, on a host with the installed version
// given (none: a fresh install) and latest the newest release.
func installSteps(installed, latest string) string {
	return `check_root() { :; }
check_os() { :; }
check_commands() { :; }
detect_arch() { echo amd64; }
get_current_version() { echo "` + installed + `"; }
get_latest_version() { echo "` + latest + `"; }
download_binary() { echo "STEP download_binary"; }
setup_dirs() { echo "STEP setup_dirs"; }
generate_config() { echo "STEP generate_config"; }
setup_logrotate() { echo "STEP setup_logrotate"; }
setup_systemd() { echo "STEP setup_systemd"; }
print_success() { echo "STEP print_success $*"; }
run_agent_join() { echo "STEP run_agent_join $*"; }
main "$@"`
}

// stepsRun are the steps an installSteps script ran, in order.
func stepsRun(out string) []string {
	var steps []string
	for _, line := range strings.Split(out, "\n") {
		if step, ok := strings.CutPrefix(line, "STEP "); ok {
			steps = append(steps, strings.TrimSpace(step))
		}
	}
	return steps
}

// setup_systemd starts the service. The join runs before it, so the first
// start is already an agent's: a standalone panel's setup screen, open to
// the LAN until someone claims it, never comes up. On an upgrade
// download_binary has stopped the service; at the same version — the way
// back after a join that failed — a running panel is restarted by the join.
func TestInstallJoinsBeforeTheServiceStarts(t *testing.T) {
	joined := []string{"download_binary", "setup_dirs", "generate_config", "run_agent_join no-restart", "setup_logrotate", "setup_systemd"}
	for _, tc := range []struct {
		name, installed string
		args            []string
		want            []string
	}{
		{"fresh install", "", agentArgs, append(slices.Clone(joined), "print_success 1.2.3 install")},
		{"upgrade", "1.2.2", agentArgs, append(slices.Clone(joined), "print_success 1.2.3 upgrade")},
		{"same version", "1.2.3", agentArgs, []string{"setup_dirs", "setup_logrotate", "run_agent_join restart", "setup_systemd", "print_success 1.2.3 install"}},
		{"fresh install, no agent", "", nil, []string{"download_binary", "setup_dirs", "generate_config", "setup_logrotate", "setup_systemd", "print_success 1.2.3 install"}},
		{"same version, no agent", "1.2.3", nil, []string{"setup_dirs", "setup_logrotate", "setup_systemd", "print_success 1.2.3 current"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, code := newInstallHarness(t, map[string]string{}).run(installSteps(tc.installed, "1.2.3"), tc.args...)
			if got := stepsRun(out); code != 0 || !slices.Equal(got, tc.want) {
				t.Fatalf("exit %d, steps:\n%q\nwant:\n%q\n%s", code, got, tc.want, out)
			}
		})
	}
}

// --agent on a server in a cluster already is refused before anything is
// downloaded or stopped. 'sfpanel agent join' refuses it as well, but only
// once download_binary has stopped the service, which would leave a manager
// — a voter — or a running agent down.
func TestInstallRefusesAnAgentJoinOnAClusterMember(t *testing.T) {
	for _, tc := range []struct {
		name    string
		cluster config.ClusterConfig
		reason  string
	}{
		{"manager", config.ClusterConfig{Enabled: true, NodeID: "m1"}, "This server is a cluster manager"},
		{"agent", agentCluster, "This server is an agent already"},
		// An agent config boots as an agent whatever cluster.enabled says.
		{"agent, enabled off", config.ClusterConfig{Role: config.ClusterRoleAgent, NodeID: "a1"}, "This server is an agent already"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newInstallHarness(t, map[string]string{})
			h.writeConfig(installConfig(t, 3628, tc.cluster))
			out, code := h.run(installSteps("1.2.2", "1.2.3"), agentArgs...)
			if code != 1 || !strings.Contains(out, tc.reason) {
				t.Fatalf("exit %d, want 1 saying %q:\n%s", code, tc.reason, out)
			}
			if steps := stepsRun(out); len(steps) != 0 {
				t.Fatalf("ran %q before refusing", steps)
			}
		})
	}
}

// An upgrade by script stops the service for its whole length, so a manager
// — a voter — is told to upgrade one node at a time. An agent does not vote.
func TestInstallUpgradeWarnsManagersOnly(t *testing.T) {
	const warning = "This node is part of a cluster"
	for _, tc := range []struct {
		name    string
		cluster config.ClusterConfig
		warned  bool
	}{
		{"manager", config.ClusterConfig{Enabled: true, NodeID: "m1"}, true},
		{"agent", agentCluster, false},
		{"standalone", config.ClusterConfig{}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newInstallHarness(t, map[string]string{})
			h.writeConfig(installConfig(t, 3628, tc.cluster))
			out, code := h.run(installSteps("1.2.2", "1.2.3"))
			if code != 0 || strings.Contains(out, warning) != tc.warned {
				t.Fatalf("exit %d, warned %v, want %v:\n%s", code, !tc.warned, tc.warned, out)
			}
		})
	}
}

// An agent is outside Raft and cannot take itself out of the cluster, and
// 'cluster leave' is a manager's: uninstalling an agent resets it instead —
// once the service is stopped, which the reset would otherwise restart as a
// standalone panel moments before it goes — and says where its record is
// removed. A manager still leaves.
func TestInstallUninstallResetsAnAgent(t *testing.T) {
	const record = `echo "systemctl $*" >> "$HOME/calls"`
	// rm only says what it would remove: uninstall names /etc paths outright.
	const uninstall = `rm() { echo "rm $*"; }; uninstall`

	h := newInstallHarness(t, map[string]string{"systemctl": record})
	h.writeConfig(installConfig(t, 3628, agentCluster))
	h.stubSfpanel("exit 0")
	out, code := h.run(uninstall)
	if code != 0 || !strings.Contains(out, "rm -f /etc/logrotate.d/sfpanel") {
		t.Fatalf("exit %d:\n%s", code, out)
	}
	calls := h.calls()
	stop, reset := slices.Index(calls, "systemctl stop sfpanel"), slices.Index(calls, "sfpanel agent reset --yes --config "+h.configPath())
	if reset < 0 || stop < 0 || stop > reset {
		t.Fatalf("calls %q: want the service stopped, then the agent reset", calls)
	}
	if slices.ContainsFunc(calls, func(c string) bool { return strings.Contains(c, "cluster leave") }) {
		t.Fatalf("calls %q: an agent ran 'cluster leave'", calls)
	}
	if !strings.Contains(out, "sfpanel cluster remove a1") {
		t.Errorf("uninstall does not say where the agent's record is removed:\n%s", out)
	}

	m := newInstallHarness(t, map[string]string{"systemctl": record})
	m.writeConfig(installConfig(t, 3628, config.ClusterConfig{Enabled: true, NodeID: "m1"}))
	m.stubSfpanel("exit 0")
	if out, code := m.run(uninstall); code != 0 {
		t.Fatalf("exit %d:\n%s", code, out)
	}
	if calls := m.calls(); !slices.Contains(calls, "sfpanel cluster leave --config "+m.configPath()) ||
		slices.ContainsFunc(calls, func(c string) bool { return strings.Contains(c, "agent reset") }) {
		t.Fatalf("calls %q: want a manager to leave the cluster", calls)
	}
}

// pinFP is a CA fingerprint in the form 'sfpanel agent join' takes.
var pinFP = "sha256:" + strings.Repeat("ab", 32)

// link puts the host's own tools on the harness's PATH, for the steps a test
// runs for real; a host without one skips the test.
func (h *installHarness) link(tools ...string) {
	h.t.Helper()
	for _, tool := range tools {
		dst := filepath.Join(h.bin, tool)
		if _, err := os.Lstat(dst); err == nil {
			continue
		}
		p, err := exec.LookPath(tool)
		if err != nil {
			h.t.Skipf("%s is not installed", tool)
		}
		if err := os.Symlink(p, dst); err != nil {
			h.t.Fatal(err)
		}
	}
}

// archiveTools are what download_binary runs once the archive is on disk.
var archiveTools = []string{"mktemp", "cp", "tar", "gzip", "sha256sum", "rm", "install", "date", "chmod", "ls", "tail"}

// releaseFixture writes a release archive as GoReleaser builds one, with an
// sfpanel at its root, and returns its path, its SHA-256 and the binary.
func releaseFixture(t *testing.T, dir string) (string, string, []byte) {
	t.Helper()
	binary := []byte("#!/bin/sh\necho fake sfpanel 0.81.0\n")
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	if err := tw.WriteHeader(&tar.Header{Name: "sfpanel", Mode: 0o755, Size: int64(len(binary))}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(binary); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "sfpanel_0.81.0_linux_amd64.tar.gz")
	if err := os.WriteFile(p, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(buf.Bytes())
	return p, hex.EncodeToString(sum[:]), binary
}

// writeChecksums writes a checksums.txt that lists sum for the 0.81.0 amd64
// archive, and returns its path.
func writeChecksums(t *testing.T, dir, name, sum string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	content := sum + "  sfpanel_0.81.0_linux_arm64.tar.gz\n" + sum + "  sfpanel_0.81.0_linux_amd64.tar.gz\n"
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

// recordCurl is a curl that records its arguments as a call and serves only
// the release archive, from $HOME/fixture.tar.gz, and checksums.txt, from
// $HOME/served-checksums.txt.
const recordCurl = `echo "curl $*" >> "$HOME/calls"
url="" out=""
while [ "$#" -gt 0 ]; do
  case "$1" in
    -o) out="$2"; shift 2 ;;
    -*) shift ;;
    *) url="$1"; shift ;;
  esac
done
case "$url" in
  */sfpanel_0.81.0_linux_amd64.tar.gz) cat "$HOME/fixture.tar.gz" > "$out" ;;
  */checksums.txt) cat "$HOME/served-checksums.txt" > "$out" ;;
  *) exit 22 ;;
esac`

// The SSH installer hands the join token over in a file: on a command line it
// would be in /proc/<pid>/cmdline, which anyone on the server reads, and in
// sudo's log. install.sh then takes --agent ADDR alone and passes the file —
// never what is in it — to 'sfpanel agent join', whose parser reads it.
func TestInstallReadsTheTokenFromAFile(t *testing.T) {
	const token = "0123abcd.4567ef"
	h := newInstallHarness(t, map[string]string{})
	tokenFile := filepath.Join(h.dir, "t")
	if err := os.WriteFile(tokenFile, []byte(token+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	h.stubSfpanel(`printf '%s\n' "$@" > "$HOME/args"`)
	out, code := h.run(`parse_agent_args --agent 192.0.2.10:3629 --token-file "$1" --ca `+pinFP+` --name web-7
echo "parsed [$AGENT_MANAGER|$AGENT_TOKEN|$AGENT_TOKEN_FILE]"
run_agent_join no-restart`, tokenFile)
	if code != 0 || !strings.Contains(out, "parsed [192.0.2.10:3629||"+tokenFile+"]") {
		t.Fatalf("exit %d:\n%s", code, out)
	}
	want := []string{"sfpanel agent join 192.0.2.10:3629 --token-file " + tokenFile + " --ca " + pinFP + " --name web-7 --config " + h.configPath() + " --no-restart"}
	if got := h.calls(); !slices.Equal(got, want) {
		t.Fatalf("calls:\n%q\nwant:\n%q", got, want)
	}
	for _, c := range h.calls() {
		if strings.Contains(c, token) {
			t.Fatalf("the token is on a command line: %q", c)
		}
	}
	// What install.sh passes is what 'sfpanel agent join' reads the token from.
	data, err := os.ReadFile(filepath.Join(h.dir, "args"))
	if err != nil {
		t.Fatal(err)
	}
	args := strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
	if a, err := parseAgentJoinArgs(args[2:]); err != nil || a.Token != token || a.Manager != "192.0.2.10:3629" || a.Name != "web-7" || !a.NoRestart {
		t.Fatalf("parseAgentJoinArgs(%q) = %+v, %v", args[2:], a, err)
	}

	// A join that fails says how to run it again with a file, and still
	// prints no token.
	failing := newInstallHarness(t, map[string]string{})
	failing.stubSfpanel(`echo "Agent join failed: join token already used" >&2; exit 1`)
	out, code = failing.run(`parse_agent_args --agent 192.0.2.10:3629 --token-file "$1" --ca sha256:abc; run_agent_join no-restart`, tokenFile)
	if code != 1 || !strings.Contains(out, "--agent 192.0.2.10:3629 --token-file <token-file> --ca sha256:abc") || strings.Contains(out, token) {
		t.Fatalf("exit %d:\n%s", code, out)
	}

	for _, tc := range []struct{ args, reason string }{
		{"--agent 192.0.2.10:3629 tok --token-file " + tokenFile + " --ca sha256:abc", "The join token is given twice"},
		{"--token-file " + tokenFile + " --agent 192.0.2.10:3629 tok --ca sha256:abc", "The join token is given twice"},
		{"--agent 192.0.2.10:3629 --token-file " + filepath.Join(h.dir, "missing") + " --ca sha256:abc", "cannot be read"},
		{"--agent 192.0.2.10:3629 --ca sha256:abc --token-file", "--token-file needs a value"},
	} {
		out, code := runInstallFunc(t, "parse_agent_args "+tc.args+"; echo parsed")
		if code != 1 || !strings.Contains(out, tc.reason) || strings.Contains(out, "parsed") {
			t.Errorf("parse_agent_args %s: exit %d, want 1 saying %q:\n%s", tc.args, code, tc.reason, out)
		}
	}
}

// sudo's env_reset drops SFPANEL_VERSION, and the latest release would be
// installed in the version's place: --version pins it on the command line,
// ahead of the variable, and with it no release API is asked.
func TestInstallPinsTheVersionByFlag(t *testing.T) {
	h := newInstallHarness(t, map[string]string{"curl": `echo "curl $*" >> "$HOME/calls"; echo '  "tag_name": "v9.9.9",'`})
	for _, tc := range []struct{ script, want string }{
		{`SFPANEL_VERSION=0.70.0; parse_agent_args --agent 192.0.2.1:3629 tok --ca sha256:abc --version 0.81.0`, "0.81.0"},
		{`parse_agent_args --version v0.81.0 --agent 192.0.2.1:3629 tok --ca sha256:abc`, "0.81.0"},
	} {
		out, code := h.run(tc.script + `; echo "[$(get_latest_version)]"`)
		if code != 0 || !strings.Contains(out, "["+tc.want+"]") {
			t.Fatalf("%s: exit %d, want [%s]:\n%s", tc.script, code, tc.want, out)
		}
		if calls := h.calls(); len(calls) != 0 {
			t.Fatalf("%s: asked the release API with a version pinned: %q", tc.script, calls)
		}
	}
	// Without the flag the variable still pins, and without either the latest
	// release is asked for.
	if out, code := h.run(`SFPANEL_VERSION=0.70.0; echo "[$(get_latest_version)]"`); code != 0 || !strings.Contains(out, "[0.70.0]") || len(h.calls()) != 0 {
		t.Fatalf("exit %d, calls %q:\n%s", code, h.calls(), out)
	}
	if out, code := h.run(`echo "[$(get_latest_version)]"`); code != 0 || !strings.Contains(out, "[9.9.9]") || len(h.calls()) != 1 {
		t.Fatalf("exit %d, calls %q:\n%s", code, h.calls(), out)
	}
	for _, tc := range []struct{ args, reason string }{
		{"--agent 192.0.2.1:3629 tok --ca sha256:abc --version", "--version needs a value"},
		{"--agent 192.0.2.1:3629 tok --ca sha256:abc --version 0.81.0/../x", "--version 0.81.0/../x is not a version"},
	} {
		out, code := runInstallFunc(t, "parse_agent_args "+tc.args+"; echo parsed")
		if code != 1 || !strings.Contains(out, tc.reason) || strings.Contains(out, "parsed") {
			t.Errorf("parse_agent_args %s: exit %d, want 1 saying %q:\n%s", tc.args, code, tc.reason, out)
		}
	}
}

// A server that cannot reach GitHub is given the archive and the checksums
// the leader fetched and verified: install.sh installs that archive once its
// SHA-256 matches the line for this version and CPU, and needs no curl, asks
// no API and runs no cosign — the cosign check needs the internet, and the
// checksums were verified before they were handed over. A hash that does not
// match stops the installer before the service is touched.
func TestInstallChecksAnArchiveAgainstTheGivenChecksums(t *testing.T) {
	const record = `echo "$(basename "$0") $*" >> "$HOME/calls"`
	h := newInstallHarness(t, map[string]string{"cosign": record, "systemctl": record})
	h.link(append(archiveTools, "basename")...)
	archive, sum, binary := releaseFixture(t, h.dir)
	good := writeChecksums(t, h.dir, "checksums.txt", sum)
	bad := writeChecksums(t, h.dir, "bad.txt", strings.Repeat("0", 64))
	const offline = `export TMPDIR="$HOME"
parse_agent_args --agent 192.0.2.1:3629 tok --ca sha256:abc --version 0.81.0 --archive "$1" --checksums "$2"
check_commands
download_binary "$(get_latest_version)" amd64
echo installed`

	// There is no curl on this PATH at all.
	out, code := h.run(offline, archive, good)
	if code != 0 || !strings.Contains(out, "installed") {
		t.Fatalf("exit %d:\n%s", code, out)
	}
	if got, err := os.ReadFile(filepath.Join(h.installDir, "sfpanel")); err != nil || !bytes.Equal(got, binary) {
		t.Fatalf("installed %q, %v; want the archive's binary", got, err)
	}
	if calls := h.calls(); slices.ContainsFunc(calls, func(c string) bool { return strings.HasPrefix(c, "cosign") }) {
		t.Fatalf("ran cosign offline: %q", calls)
	}

	m := newInstallHarness(t, map[string]string{"cosign": record, "systemctl": record})
	m.link(append(archiveTools, "basename")...)
	out, code = m.run(offline, archive, bad)
	if code != 1 || !strings.Contains(out, "Checksum verification failed") || strings.Contains(out, "installed") {
		t.Fatalf("exit %d, want 1 saying Checksum verification failed:\n%s", code, out)
	}
	if _, err := os.Stat(filepath.Join(m.installDir, "sfpanel")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a binary was installed from an archive that failed its check: %v", err)
	}
	if calls := m.calls(); slices.Contains(calls, "systemctl stop sfpanel") {
		t.Fatalf("stopped the service before the archive was checked: %q", calls)
	}

	// The installer as a whole, as the SSH installer runs it: no curl on
	// PATH, the version from the flag, and the join with the token file.
	tokenFile := filepath.Join(h.dir, "token")
	if err := os.WriteFile(tokenFile, []byte("tok\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	steps := installSteps("", "9.9.9")
	for _, real := range []string{"check_commands() { :; }\n", `get_latest_version() { echo "9.9.9"; }` + "\n"} {
		if !strings.Contains(steps, real) {
			t.Fatalf("installSteps no longer stubs %q", real)
		}
		steps = strings.Replace(steps, real, "", 1)
	}
	steps = strings.Replace(steps, `download_binary() { echo "STEP download_binary"; }`, `download_binary() { echo "STEP download_binary $*"; }`, 1)
	whole := newInstallHarness(t, map[string]string{})
	whole.link("tar", "sha256sum")
	out, code = whole.run(steps, "--agent", "192.0.2.1:3629", "--token-file", tokenFile, "--ca", "sha256:abc",
		"--version", "0.81.0", "--archive", archive, "--checksums", good)
	want := []string{"download_binary 0.81.0 amd64", "setup_dirs", "generate_config", "run_agent_join no-restart", "setup_logrotate", "setup_systemd", "print_success 0.81.0 install"}
	if got := stepsRun(out); code != 0 || !slices.Equal(got, want) {
		t.Fatalf("exit %d, steps:\n%q\nwant:\n%q\n%s", code, got, want, out)
	}

	// Without --archive, curl is required as before.
	if out, code := h.run(`parse_agent_args --agent 192.0.2.1:3629 tok --ca sha256:abc; check_commands; echo checked`); code != 1 || !strings.Contains(out, "Required command not found: curl") {
		t.Fatalf("exit %d:\n%s", code, out)
	}

	// An archive alone says nothing of what it should hash to or which
	// release it is: refused before anything is touched.
	for _, tc := range []struct{ args, reason string }{
		{"--archive " + archive, "--archive needs --checksums and --version"},
		{"--archive " + archive + " --checksums " + good, "--archive needs --checksums and --version"},
		{"--archive " + archive + " --version 0.81.0", "--archive needs --checksums and --version"},
		{"--archive " + filepath.Join(h.dir, "missing") + " --checksums " + good + " --version 0.81.0", "cannot be read"},
		{"--checksums " + filepath.Join(h.dir, "missing") + " --version 0.81.0", "cannot be read"},
		{"--archive", "--archive needs a value"},
	} {
		out, code := runInstallFunc(t, "parse_agent_args --agent 192.0.2.1:3629 tok --ca sha256:abc "+tc.args+"; echo parsed")
		if code != 1 || !strings.Contains(out, tc.reason) || strings.Contains(out, "parsed") {
			t.Errorf("parse_agent_args %s: exit %d, want 1 saying %q:\n%s", tc.args, code, tc.reason, out)
		}
	}
}

// A server that reaches GitHub downloads the archive itself, but checks it
// against the checksums it was given — which the leader verified — and not a
// checksums.txt fetched beside the archive, and so runs no cosign either.
func TestInstallUsesTheGivenChecksumsOnline(t *testing.T) {
	const record = `echo "$(basename "$0") $*" >> "$HOME/calls"`
	h := newInstallHarness(t, map[string]string{"curl": recordCurl, "cosign": record, "systemctl": record})
	h.link(append(archiveTools, "basename")...)
	archive, sum, binary := releaseFixture(t, h.dir)
	given := writeChecksums(t, h.dir, "given.txt", sum)
	if err := os.Rename(archive, filepath.Join(h.dir, "fixture.tar.gz")); err != nil {
		t.Fatal(err)
	}
	// What GitHub would serve lists another hash: were it read, the check
	// would fail.
	writeChecksums(t, h.dir, "served-checksums.txt", strings.Repeat("0", 64))
	const online = `export TMPDIR="$HOME"
parse_agent_args --agent 192.0.2.1:3629 tok --ca sha256:abc --version 0.81.0 --checksums "$1"
download_binary "$(get_latest_version)" amd64
echo installed`
	out, code := h.run(online, given)
	if code != 0 || !strings.Contains(out, "installed") {
		t.Fatalf("exit %d:\n%s", code, out)
	}
	if got, err := os.ReadFile(filepath.Join(h.installDir, "sfpanel")); err != nil || !bytes.Equal(got, binary) {
		t.Fatalf("installed %q, %v; want the archive's binary", got, err)
	}
	var curls []string
	for _, c := range h.calls() {
		if strings.HasPrefix(c, "cosign") {
			t.Fatalf("ran cosign with the checksums given: %q", h.calls())
		}
		if strings.HasPrefix(c, "curl") {
			curls = append(curls, c)
		}
	}
	if len(curls) != 1 || !strings.Contains(curls[0], "https://github.com/svrforum/SFPanel/releases/download/v0.81.0/sfpanel_0.81.0_linux_amd64.tar.gz") {
		t.Fatalf("curl ran %q; want the archive only", curls)
	}

	// The given file is what decides: one that lists another hash fails.
	m := newInstallHarness(t, map[string]string{"curl": recordCurl, "cosign": record, "systemctl": record})
	m.link(append(archiveTools, "basename")...)
	if err := os.WriteFile(filepath.Join(m.dir, "fixture.tar.gz"), mustRead(t, filepath.Join(h.dir, "fixture.tar.gz")), 0o644); err != nil {
		t.Fatal(err)
	}
	writeChecksums(t, m.dir, "served-checksums.txt", sum)
	wrong := writeChecksums(t, m.dir, "given.txt", strings.Repeat("0", 64))
	if out, code := m.run(online, wrong); code != 1 || !strings.Contains(out, "Checksum verification failed") {
		t.Fatalf("exit %d, want 1 saying Checksum verification failed:\n%s", code, out)
	}
}

func mustRead(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// GitHub's API answers 403 once the address has used its sixty requests an
// hour. Under set -e and pipefail that ended the script on the spot, with
// curl's line and nothing else. The release page names the version then, and
// where it does not either the script says what to do.
func TestInstallPastTheReleaseAPILimit(t *testing.T) {
	page := `case "$*" in *api.github.com*) echo "curl: (22) 403" >&2; exit 22;; *) printf 'HTTP/2 302 \r\nlocation: https://github.com/svrforum/SFPanel/releases/tag/v9.9.8\r\n\r\n';; esac`
	h := newInstallHarness(t, map[string]string{"curl": page})
	if out, code := h.run(`set -euo pipefail; v=$(get_latest_version); echo "[$v]"`); code != 0 || !strings.Contains(out, "[9.9.8]") {
		t.Fatalf("exit %d:\n%s", code, out)
	}
	h = newInstallHarness(t, map[string]string{"curl": `exit 22`})
	if out, code := h.run(`set -euo pipefail; v=$(get_latest_version); echo "[$v]"`); code == 0 || !strings.Contains(out, "Pin a known version") {
		t.Fatalf("exit %d:\n%s", code, out)
	}
}
