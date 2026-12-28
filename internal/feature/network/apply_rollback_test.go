package network

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/labstack/echo/v4"

	"github.com/svrforum/SFPanel/internal/common/exec"
)

func writeFile(t *testing.T, dir, name, body string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func resetRollback(t *testing.T) {
	t.Helper()
	t.Cleanup(func() {
		netplanRollback.Lock()
		if netplanRollback.timer != nil {
			netplanRollback.timer.Stop()
		}
		clearNetplanRollbackLocked()
		netplanRollback.Unlock()
	})
}

// The scenario the whole thing exists for: an apply that takes the host off
// the network. No confirmation can arrive, because arriving requires the
// network. The previous files must come back.
func TestRollbackRestoresTheFilesWhenNobodyConfirms(t *testing.T) {
	dir := withNetplanDir(t)
	resetRollback(t)
	path := writeFile(t, dir, "01-netcfg.yaml", "network:\n  version: 2\n  ethernets:\n    eth0:\n      dhcp4: true\n")

	before, err := snapshotNetplan()
	if err != nil {
		t.Fatal(err)
	}

	// The apply lands, changing the file.
	writeFile(t, dir, "01-netcfg.yaml", "network:\n  version: 2\n  ethernets:\n    eth0:\n      addresses: [10.9.9.9/24]\n")

	cmd := &exec.MockCommander{}
	armNetplanRollback(before, nil, cmd)
	performNetplanRollback()

	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(before[path]) {
		t.Errorf("file was not restored:\ngot  %q\nwant %q", got, before[path])
	}
	// And the restored config has to be put into effect, not just written.
	var applied bool
	for _, call := range cmd.Calls {
		if call.Name == "netplan" && len(call.Args) > 0 && call.Args[0] == "apply" {
			applied = true
		}
	}
	if !applied {
		t.Error("the snapshot was restored on disk but never applied")
	}
}

// A file the apply introduced has to go, or it keeps overriding the
// restored ones by netplan's lexical ordering.
func TestRollbackRemovesFilesTheApplyAdded(t *testing.T) {
	dir := withNetplanDir(t)
	resetRollback(t)
	writeFile(t, dir, "01-netcfg.yaml", "network:\n  version: 2\n")

	before, err := snapshotNetplan()
	if err != nil {
		t.Fatal(err)
	}
	added := writeFile(t, dir, "99-sfpanel.yaml", "network:\n  version: 2\n  ethernets:\n    eth0:\n      dhcp4: false\n")

	armNetplanRollback(before, nil, &exec.MockCommander{})
	performNetplanRollback()

	if _, err := os.Stat(added); !os.IsNotExist(err) {
		t.Errorf("%s survived the rollback and would keep overriding the restored config", added)
	}
}

// Confirming cancels it. The file the operator applied stays.
func TestConfirmKeepsTheAppliedConfig(t *testing.T) {
	dir := withNetplanDir(t)
	resetRollback(t)
	path := writeFile(t, dir, "01-netcfg.yaml", "network:\n  version: 2\n  ethernets:\n    eth0:\n      dhcp4: true\n")

	before, _ := snapshotNetplan()
	applied := "network:\n  version: 2\n  ethernets:\n    eth0:\n      addresses: [10.9.9.9/24]\n"
	writeFile(t, dir, "01-netcfg.yaml", applied)

	armNetplanRollback(before, nil, &exec.MockCommander{})
	if !confirmNetplan() {
		t.Fatal("confirm reported nothing pending, but an apply was armed")
	}
	if _, pending := pendingNetplanRollback(); pending {
		t.Error("still pending after a confirmation")
	}

	// The timer must be genuinely dead, not merely marked confirmed.
	performNetplanRollback()
	got, _ := os.ReadFile(path)
	if string(got) != applied {
		t.Errorf("the confirmed configuration was reverted anyway:\ngot %q", got)
	}
}

func TestConfirmWithNothingPending(t *testing.T) {
	resetRollback(t)
	if confirmNetplan() {
		t.Error("reported a pending rollback when none was armed")
	}
}

func TestPendingReportsADeadlineInTheFuture(t *testing.T) {
	dir := withNetplanDir(t)
	resetRollback(t)
	writeFile(t, dir, "01-netcfg.yaml", "network:\n  version: 2\n")
	before, _ := snapshotNetplan()

	armNetplanRollback(before, nil, &exec.MockCommander{})
	deadline, pending := pendingNetplanRollback()
	if !pending {
		t.Fatal("nothing pending right after arming")
	}
	if remaining := time.Until(deadline); remaining <= 0 || remaining > netplanRollbackTimeout {
		t.Errorf("deadline is %v away, want between 0 and %v", remaining, netplanRollbackTimeout)
	}
}

func doApplyNetplan(t *testing.T, cmd exec.Commander) *httptest.ResponseRecorder {
	t.Helper()
	h := &Handler{Cmd: cmd}
	rec := httptest.NewRecorder()
	c := echo.New().NewContext(httptest.NewRequest(http.MethodPost, "/network/apply", nil), rec)
	if err := h.ApplyNetplan(c); err != nil {
		t.Fatalf("ApplyNetplan: %v", err)
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("ApplyNetplan: %d %s", rec.Code, rec.Body)
	}
	return rec
}

func saveInterface(t *testing.T, iface, body string) {
	t.Helper()
	if rec := doConfigureInterface(t, iface, body); rec.Code != http.StatusOK {
		t.Fatalf("save %s: %d %s", body, rec.Code, rec.Body)
	}
}

func readString(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

const dhcpConfig = "network:\n  version: 2\n  ethernets:\n    eth0:\n      dhcp4: true\n"

// The page saves first and applies second, and Save is what rewrites the
// file. Apply used to snapshot the files as they stood when it ran — the ones
// Save had just written — so an unconfirmed change "rolled back" to itself,
// and an address that cut the operator off stayed in place. (#114)
func TestRollbackAfterSaveThenApplyRestoresTheConfigFromBeforeTheSave(t *testing.T) {
	dir := withNetplanDir(t)
	resetRollback(t)
	path := writeFile(t, dir, "50-cloud-init.yaml", dhcpConfig)

	saveInterface(t, "eth0", `{"dhcp4":false,"addresses":["192.0.2.10/24"]}`)
	if readString(t, path) == dhcpConfig {
		t.Fatal("the save did not change the file, so this test would prove nothing")
	}
	doApplyNetplan(t, exec.NewMockCommander())
	performNetplanRollback()

	if got := readString(t, path); got != dhcpConfig {
		t.Errorf("rollback left\n%s\nwant the config from before the save\n%s", got, dhcpConfig)
	}
	if b, _ := loadNetplanBaseline(); b != nil {
		t.Error("the baseline outlived the rollback")
	}
}

// Once a change is confirmed it is the configuration to go back to, not the
// one before it.
func TestRollbackGoesBackToTheLastConfirmedConfig(t *testing.T) {
	dir := withNetplanDir(t)
	resetRollback(t)
	path := writeFile(t, dir, "50-cloud-init.yaml", dhcpConfig)

	saveInterface(t, "eth0", `{"dhcp4":false,"addresses":["192.0.2.10/24"]}`)
	doApplyNetplan(t, exec.NewMockCommander())
	if !confirmNetplan() {
		t.Fatal("the apply left nothing to confirm")
	}
	confirmed := readString(t, path)

	saveInterface(t, "eth0", `{"addresses":["192.0.2.20/24"]}`)
	doApplyNetplan(t, exec.NewMockCommander())
	performNetplanRollback()

	if got := readString(t, path); got != confirmed {
		t.Errorf("rollback left\n%s\nwant the confirmed config\n%s", got, confirmed)
	}
}

// Two saves and then one apply: the way back is from before the first.
func TestRollbackAfterTwoSavesGoesBackToBeforeTheFirst(t *testing.T) {
	dir := withNetplanDir(t)
	resetRollback(t)
	path := writeFile(t, dir, "50-cloud-init.yaml", dhcpConfig)

	saveInterface(t, "eth0", `{"dhcp4":false,"addresses":["192.0.2.10/24"]}`)
	saveInterface(t, "eth0", `{"mtu":1400}`)
	doApplyNetplan(t, exec.NewMockCommander())
	performNetplanRollback()

	if got := readString(t, path); got != dhcpConfig {
		t.Errorf("rollback left\n%s\nwant the config from before the first save\n%s", got, dhcpConfig)
	}
}

// netplan applies /etc/netplan at boot, so a saved change the host rebooted
// onto is the configuration it runs. A baseline from before that boot must
// not take it back.
func TestABaselineFromBeforeARebootIsNotTheWayBack(t *testing.T) {
	dir := withNetplanDir(t)
	resetRollback(t)
	path := writeFile(t, dir, "50-cloud-init.yaml", dhcpConfig)

	saveInterface(t, "eth0", `{"dhcp4":false,"addresses":["192.0.2.10/24"]}`)
	booted := readString(t, path)
	if err := os.WriteFile(bootIDPath, []byte("boot-2\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	saveInterface(t, "eth0", `{"addresses":["192.0.2.20/24"]}`)
	doApplyNetplan(t, exec.NewMockCommander())
	performNetplanRollback()

	if got := readString(t, path); got != booted {
		t.Errorf("rollback left\n%s\nwant the config the host booted with\n%s", got, booted)
	}
}

// The baseline is a copy of netplan files, which can hold Wi-Fi keys.
func TestTheBaselineIsReadableByItsOwnerOnly(t *testing.T) {
	dir := withNetplanDir(t)
	writeFile(t, dir, "50-cloud-init.yaml", dhcpConfig)

	saveInterface(t, "eth0", `{"mtu":1400}`)

	info, err := os.Stat(netplanBaselinePath)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Errorf("baseline mode %o, want 600", perm)
	}
}

// stopPanel forgets what is only in memory, as a panel that stops does.
func stopPanel() {
	netplanRollback.Lock()
	defer netplanRollback.Unlock()
	if netplanRollback.timer != nil {
		netplanRollback.timer.Stop()
	}
	clearNetplanRollbackLocked()
}

// The countdown was in memory only: a panel that stopped in that minute, or a
// host that rebooted, left the host on an address nobody had confirmed.
func TestAnUnconfirmedApplyIsStillUndoneAfterARestart(t *testing.T) {
	for _, boot := range []string{"boot-1", "boot-2"} {
		dir := withNetplanDir(t)
		resetRollback(t)
		path := writeFile(t, dir, "50-cloud-init.yaml", dhcpConfig)
		saveInterface(t, "eth0", `{"dhcp4":false,"addresses":["192.0.2.10/24"]}`)
		doApplyNetplan(t, exec.NewMockCommander())
		stopPanel()
		if err := os.WriteFile(bootIDPath, []byte(boot+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}

		cmd := exec.NewMockCommander()
		ResumeNetplanRollback(cmd)
		if _, pending := pendingNetplanRollback(); !pending {
			t.Fatalf("%s: nothing counts down after the restart", boot)
		}
		performNetplanRollback()
		if got := readString(t, path); got != dhcpConfig {
			t.Errorf("%s: left\n%s\nwant the config from before the change", boot, got)
		}
		if len(cmd.Calls) == 0 {
			t.Errorf("%s: put back on disk and not applied", boot)
		}
	}
}

// A saved change nobody applied, and one that was confirmed, are not undone.
func TestARestartUndoesNothingElse(t *testing.T) {
	dir := withNetplanDir(t)
	resetRollback(t)
	writeFile(t, dir, "50-cloud-init.yaml", dhcpConfig)
	saveInterface(t, "eth0", `{"mtu":1400}`)
	ResumeNetplanRollback(exec.NewMockCommander())
	if _, pending := pendingNetplanRollback(); pending {
		t.Error("a save that was never applied is counted down")
	}
	doApplyNetplan(t, exec.NewMockCommander())
	confirmNetplan()
	stopPanel()
	ResumeNetplanRollback(exec.NewMockCommander())
	if _, pending := pendingNetplanRollback(); pending {
		t.Error("a confirmed apply is counted down")
	}
}

// stateCommander is a netplan with --state that notes the files it was given.
type stateCommander struct {
	*exec.MockCommander
	given []string
}

func (s *stateCommander) Run(name string, args ...string) (string, error) {
	if len(args) == 2 && args[1] == "--help" {
		return "usage: /usr/sbin/netplan apply [-h] [--state STATE]", nil
	}
	if len(args) == 3 && args[1] == "--state" {
		data, _ := os.ReadFile(filepath.Join(args[2], "etc", "netplan", "50-cloud-init.yaml"))
		s.given = append(s.given, string(data))
	}
	return s.MockCommander.Run(name, args...)
}

// netplan takes a bond down only when it is told the config that had it.
func TestApplyTellsNetplanWhatTheHostRanOn(t *testing.T) {
	dir := withNetplanDir(t)
	resetRollback(t)
	path := writeFile(t, dir, "50-cloud-init.yaml", dhcpConfig)
	cmd := &stateCommander{MockCommander: exec.NewMockCommander()}

	saveInterface(t, "eth0", `{"mtu":1400}`)
	first := readString(t, path)
	doApplyNetplan(t, cmd)
	saveInterface(t, "eth0", `{"mtu":1300}`)
	second := readString(t, path)
	doApplyNetplan(t, cmd)
	performNetplanRollback()

	if want := []string{dhcpConfig, first, second}; len(cmd.given) != 3 || cmd.given[0] != want[0] || cmd.given[1] != want[1] || cmd.given[2] != want[2] {
		t.Errorf("netplan was told %q\nwant %q", cmd.given, want)
	}
	if got := readString(t, path); got != dhcpConfig {
		t.Errorf("left %q", got)
	}
}

// An apply that fails may have moved the address before it did.
func TestAFailedApplyIsUndoneToo(t *testing.T) {
	dir := withNetplanDir(t)
	resetRollback(t)
	path := writeFile(t, dir, "50-cloud-init.yaml", dhcpConfig)
	saveInterface(t, "eth0", `{"dhcp4":false,"addresses":["192.0.2.10/24"]}`)
	rec := doApplyNetplan(t, &failingApply{exec.NewMockCommander()})
	if body := rec.Body.String(); !strings.Contains(body, `"rollback_pending":true`) || !strings.Contains(body, `"apply_error":"networkd did not start"`) {
		t.Errorf("answer = %s", body)
	}
	performNetplanRollback()
	if got := readString(t, path); got != dhcpConfig {
		t.Errorf("left %q", got)
	}
}

type failingApply struct{ *exec.MockCommander }

func (f *failingApply) Run(name string, args ...string) (string, error) {
	if len(args) == 1 && args[0] == "apply" {
		return "networkd did not start", errors.New("exit status 1")
	}
	return f.MockCommander.Run(name, args...)
}
