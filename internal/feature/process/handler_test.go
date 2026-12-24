package process

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/labstack/echo/v4"
	"github.com/shirou/gopsutil/v4/process"
	"github.com/svrforum/SFPanel/internal/api/response"
	"github.com/svrforum/SFPanel/internal/common/platform"
)

func TestKillProcess_PIDValidation(t *testing.T) {
	cases := []struct {
		pid     string
		valid   bool
		comment string
	}{
		{"", false, "empty"},
		{"abc", false, "non-numeric"},
		{"-5", false, "negative"},
		{"0", false, "init parent"},
		{"1", false, "init"},
		{"2", false, "kthreadd"},
		{"3", true, "first usermode candidate"},
		{"12345", true, "typical PID"},
		{"9999999999", false, "too large for int32"},
	}
	for _, tc := range cases {
		p, err := strconv.ParseInt(tc.pid, 10, 32)
		parsed := err == nil
		valid := parsed && p > 2
		if valid != tc.valid {
			t.Errorf("PID %q (%s): parsed=%v p=%d valid=%v, want %v",
				tc.pid, tc.comment, parsed, p, valid, tc.valid)
		}
	}
}

// TestKillProcess_RefusesOwnPgidSibling locks in the Task 3.4 guard: any
// subprocess sfpanel spawned (apt, docker compose, terminal PTYs, …) shares
// the panel's process group, and KillProcess must refuse them via the
// sysguard.IsPanelChildPID check. We spawn a `sleep` from the test process
// — it inherits our pgid, so the handler should return 403 with the
// "panel-spawned subprocess" body, not actually deliver the signal.
func TestKillProcess_RefusesOwnPgidSibling(t *testing.T) {
	// Spawn a child that shares the test process's pgid. We don't call
	// Setpgid, so the child stays in our group — same situation as any
	// real sfpanel-spawned subprocess.
	cmd := exec.Command("sleep", "30")
	if err := cmd.Start(); err != nil {
		t.Skipf("could not spawn sleep child (sandboxed env?): %v", err)
	}
	defer func() {
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
	}()

	// Give the child a moment to be schedulable so /proc reflects it.
	time.Sleep(20 * time.Millisecond)

	childPID := cmd.Process.Pid
	// Sanity check: child really is in our pgid. If this fails the test
	// environment has unusual scheduler/namespace behavior and the rest
	// of the assertion would be misleading.
	if gotPgid, err := syscall.Getpgid(childPID); err != nil {
		t.Fatalf("getpgid(child=%d): %v", childPID, err)
	} else if gotPgid != syscall.Getpgrp() {
		t.Skipf("child pgid=%d != self pgid=%d — test environment isolates child pgid", gotPgid, syscall.Getpgrp())
	}

	h := &Handler{}
	body := strings.NewReader(`{"signal":"TERM"}`)

	e := echo.New()
	req := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/system/processes/%d/kill", childPID), body)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)
	c.SetParamNames("pid")
	c.SetParamValues(strconv.Itoa(childPID))

	if err := h.KillProcess(c); err != nil {
		t.Fatalf("KillProcess returned err: %v", err)
	}
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403 — body=%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "Refusing to kill panel-spawned subprocess") {
		t.Errorf("body does not mention panel-spawned subprocess: %s", rec.Body.String())
	}

	// Confirm the child was NOT actually signalled — it should still be
	// alive. We verify with kill(0) which only reports liveness.
	if err := syscall.Kill(childPID, 0); err != nil {
		t.Errorf("child PID %d looks dead after refused kill: %v", childPID, err)
	}
}

func TestSignalMap_KnownSignals(t *testing.T) {
	// The signal switch in KillProcess covers TERM/KILL/HUP/INT/STOP/CONT plus
	// numeric aliases 15/9/1/2/19/18. Anything else should be rejected.
	accepts := []string{"TERM", "term", "KILL", "kill", "HUP", "INT", "STOP", "stop", "CONT", "9", "15", "1", "2", "19", "18"}
	rejects := []string{"USR1", "QUIT", "", "asdf", "16", "20"}

	accepted := func(s string) bool {
		switch strings.ToUpper(s) {
		case "KILL", "9", "TERM", "15", "HUP", "1", "INT", "2", "STOP", "19", "CONT", "18":
			return true
		}
		return false
	}
	for _, s := range accepts {
		if !accepted(s) {
			t.Errorf("signal %q should be accepted", s)
		}
	}
	for _, s := range rejects {
		if accepted(s) {
			t.Errorf("signal %q should be rejected", s)
		}
	}
}

// TestReniceProcess_Validation locks the renice guards: protected PIDs are
// refused (403) and out-of-range nice values are rejected (400) before any
// Setpriority call touches the process.
func TestReniceProcess_Validation(t *testing.T) {
	h := &Handler{}
	e := echo.New()

	call := func(pid, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/system/processes/"+pid+"/renice", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		c := e.NewContext(req, rec)
		c.SetParamNames("pid")
		c.SetParamValues(pid)
		if err := h.ReniceProcess(c); err != nil {
			t.Fatalf("ReniceProcess err: %v", err)
		}
		return rec
	}

	// PID 1 (init) is protected → 403, regardless of a valid body.
	if rec := call("1", `{"nice":5}`); rec.Code != http.StatusForbidden {
		t.Errorf("renice init: status = %d, want 403 — body=%s", rec.Code, rec.Body.String())
	}
	// Out-of-range nice on a non-protected PID → 400 before Setpriority runs.
	if rec := call("12345", `{"nice":50}`); rec.Code != http.StatusBadRequest {
		t.Errorf("renice nice=50: status = %d, want 400 — body=%s", rec.Code, rec.Body.String())
	}
	if rec := call("12345", `{"nice":-30}`); rec.Code != http.StatusBadRequest {
		t.Errorf("renice nice=-30: status = %d, want 400 — body=%s", rec.Code, rec.Body.String())
	}
	// Missing nice field → 400.
	if rec := call("12345", `{}`); rec.Code != http.StatusBadRequest {
		t.Errorf("renice no nice: status = %d, want 400 — body=%s", rec.Code, rec.Body.String())
	}
}

// The CPU column used to answer "who happened to run during those 200 ms":
// collectProcesses primed Percent(0) for every process, slept 200 ms and read
// again, so a process awake for nine of those milliseconds reported 4.5% and
// the panel — walking 514 processes twice — was always the top row of its own
// list (reported 42%, measured 0.4% over fifteen seconds). cpuRate measures
// over the interval between collections instead, which is what the pages poll
// at. These tests pin the arithmetic without needing a host.
func TestCPURateUsesTheIntervalBetweenCollections(t *testing.T) {
	prev := cpuSnapshot{
		at:    time.Unix(1000, 0),
		times: map[int32]float64{100: 10.0, 200: 5.0},
	}
	now := time.Unix(1015, 0) // fifteen seconds later, the poll interval
	// 1.5 CPU-seconds in 15 s of wall clock is 10% of one core.
	if got := cpuRate(prev, now, 100, 11.5); math.Abs(got-10) > 0.01 {
		t.Errorf("cpuRate = %v, want 10", got)
	}
	// A process that did nothing reports nothing, not its lifetime average.
	if got := cpuRate(prev, now, 200, 5.0); got != 0 {
		t.Errorf("idle process reported %v, want 0", got)
	}
}

func TestCPURateIsZeroWithoutAComparableBaseline(t *testing.T) {
	prev := cpuSnapshot{at: time.Unix(1000, 0), times: map[int32]float64{100: 10.0}}
	now := time.Unix(1015, 0)
	// A pid the previous snapshot never saw: no window, no rate. Reporting
	// total/age here is what made an idle process that burned an hour last
	// night outrank one spiking now.
	if got := cpuRate(prev, now, 999, 42.0); got != 0 {
		t.Errorf("unseen pid reported %v, want 0", got)
	}
	// A pid whose CPU time went backwards is a reused pid, not a negative rate.
	if got := cpuRate(prev, now, 100, 1.0); got != 0 {
		t.Errorf("reused pid reported %v, want 0", got)
	}
	// A zero-length window cannot produce a rate.
	if got := cpuRate(prev, time.Unix(1000, 0), 100, 11.5); got != 0 {
		t.Errorf("zero window reported %v, want 0", got)
	}
}

func TestSnapshotIsStaleAfterTheMaximumWindow(t *testing.T) {
	prev := cpuSnapshot{at: time.Unix(1000, 0), times: map[int32]float64{100: 10.0}}
	// Within the window the cached baseline is used...
	if !prev.usable(time.Unix(1060, 0)) {
		t.Error("a 60 s baseline should still be usable")
	}
	// ...beyond it the average would smear a spike across minutes, so the
	// collection samples fresh instead.
	if prev.usable(time.Unix(1400, 0)) {
		t.Error("a 400 s baseline should not be used")
	}
	// A baseline younger than the minimum window is no window either: a
	// collection right after a kill invalidated the result cache would
	// otherwise measure over milliseconds — the accident this replaces.
	if prev.usable(time.Unix(1000, 0).Add(100 * time.Millisecond)) {
		t.Error("a 100 ms baseline should not be used")
	}
	// A snapshot holding no readings is not a baseline however fresh it is:
	// every rate would come back 0 because no pid is in it.
	if (cpuSnapshot{at: time.Unix(1000, 0)}).usable(time.Unix(1015, 0)) {
		t.Error("a baseline with no readings should not be used")
	}
	if (cpuSnapshot{}).usable(time.Unix(1, 0)) {
		t.Error("an empty baseline is never usable")
	}
}

// startOwnGroupSleep starts a sleep outside the test's process group, so the
// panel-child guard does not catch it first and a signal would really land.
func startOwnGroupSleep(t *testing.T) int {
	t.Helper()
	cmd := exec.Command("sleep", "30")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Skipf("could not spawn sleep: %v", err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
	})
	time.Sleep(20 * time.Millisecond)
	return cmd.Process.Pid
}

// startNamed starts a program outside the test's process group whose kernel
// name is name, as a script's is the script's own file name. It waits on its
// stdin, so it needs no other program and ends with the test.
func startNamed(t *testing.T, name string) int {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte("#!/bin/sh\nread -r _\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(path)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Skipf("could not run a script from the test's folder: %v", err)
	}
	t.Cleanup(func() {
		_ = stdin.Close()
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
	})
	time.Sleep(20 * time.Millisecond)
	return cmd.Process.Pid
}

// fakeCgroup makes the guard read path for pid, and pid only.
func fakeCgroup(t *testing.T, pid int, path string) {
	t.Helper()
	prev := processCgroup
	processCgroup = func(p int) (string, error) {
		if p == pid {
			return path, nil
		}
		return prev(p)
	}
	t.Cleanup(func() { processCgroup = prev })
}

type killResult struct {
	status  int
	code    string
	details map[string]string
	body    string
}

func kill(t *testing.T, pid int, signal string) killResult {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/system/processes/%d/kill", pid), strings.NewReader(`{"signal":"`+signal+`"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	c := echo.New().NewContext(req, rec)
	c.SetParamNames("pid")
	c.SetParamValues(strconv.Itoa(pid))
	if err := (&Handler{}).KillProcess(c); err != nil {
		t.Fatalf("KillProcess: %v", err)
	}
	var got struct {
		Error *struct {
			Code    string            `json:"code"`
			Details map[string]string `json:"details"`
		} `json:"error"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &got)
	r := killResult{status: rec.Code, body: rec.Body.String()}
	if got.Error != nil {
		r.code, r.details = got.Error.Code, got.Error.Details
	}
	return r
}

func alive(pid int) bool {
	// A refused signal leaves the child running and not stopped.
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return false
	}
	fields := strings.Fields(string(data))
	return len(fields) > 2 && fields[2] != "Z" && fields[2] != "T"
}

// TERM to a VM's QEMU process is a power cut for the guest; STOP freezes it.
// Only CONT may be sent, and the refusal names the VM.
func TestKillRefusesAVirtualMachine(t *testing.T) {
	platform.SetForTest(t, platform.Info{PVE: true, NetworkStack: platform.StackIfupdown2})
	pid := startOwnGroupSleep(t)
	fakeCgroup(t, pid, "/qemu.slice/100.scope")

	for _, sig := range []string{"TERM", "KILL", "STOP", "INT", "HUP"} {
		r := kill(t, pid, sig)
		if r.status != http.StatusConflict || r.code != response.ErrProcessIsGuest || r.details["vmid"] != "100" {
			t.Errorf("%s to VM 100: status=%d code=%q details=%v, want 409 %s vmid=100 — body=%s", sig, r.status, r.code, r.details, response.ErrProcessIsGuest, r.body)
		}
		if !alive(pid) {
			t.Fatalf("%s reached the VM's process", sig)
		}
	}
	if r := kill(t, pid, "CONT"); r.status != http.StatusOK {
		t.Errorf("CONT to VM 100: status=%d, want 200 — body=%s", r.status, r.body)
	}
}

// watchdog-mux, corosync, pmxcfs and the HA managers: killing or stopping
// one resets the node or takes it out of its cluster.
func TestKillRefusesANodeCriticalProcess(t *testing.T) {
	platform.SetForTest(t, platform.Info{PVE: true, NetworkStack: platform.StackIfupdown2})
	pid := startOwnGroupSleep(t)
	fakeCgroup(t, pid, "/system.slice/watchdog-mux.service")

	for _, sig := range []string{"KILL", "STOP", "TERM"} {
		r := kill(t, pid, sig)
		if r.status != http.StatusForbidden || r.code != response.ErrProcessProtected || r.details["name"] != "sleep" {
			t.Errorf("%s to watchdog-mux's process: status=%d code=%q details=%v, want 403 %s name=sleep — body=%s", sig, r.status, r.code, r.details, response.ErrProcessProtected, r.body)
		}
		if !alive(pid) {
			t.Fatalf("%s reached the protected process", sig)
		}
	}
}

// Every terminal session of an account hangs off one tmux server. A signal to
// it ends them all; a signal to what runs inside one of them is ordinary.
func TestKillRefusesTheServerOfTheTerminalSessions(t *testing.T) {
	platform.SetForTest(t, platform.Info{NetworkStack: platform.StackNetplan})
	const unit = "/system.slice/sfpanel-ai-1000.service"

	server := startNamed(t, "tmux: server")
	fakeCgroup(t, server, unit)
	for _, sig := range []string{"TERM", "KILL", "STOP", "HUP"} {
		r := kill(t, server, sig)
		if r.status != http.StatusForbidden || r.code != response.ErrProcessHoldsSessions {
			t.Errorf("%s to the tmux server: status=%d code=%q, want 403 %s — body=%s", sig, r.status, r.code, response.ErrProcessHoldsSessions, r.body)
		}
		if !alive(server) {
			t.Fatalf("%s reached the tmux server", sig)
		}
	}

	// What runs in a session is the operator's to end, a tmux client included.
	for _, name := range []string{"node", "tmux: client"} {
		inside := startNamed(t, name)
		fakeCgroup(t, inside, unit)
		if r := kill(t, inside, "TERM"); r.status != http.StatusOK {
			t.Errorf("TERM to %q in a session: status=%d, want 200 — body=%s", name, r.status, r.body)
		}
	}

	// A tmux the operator started by hand is theirs to end.
	own := startNamed(t, "tmux: server")
	fakeCgroup(t, own, "/user.slice/user-1000.slice/session-3.scope")
	if r := kill(t, own, "TERM"); r.status != http.StatusOK {
		t.Errorf("TERM to a tmux outside the panel's sessions: status=%d, want 200 — body=%s", r.status, r.body)
	}
}

// The unit list is Proxmox's: off Proxmox, the same cgroup is no reason.
func TestKillAllowsTheSameUnitOffProxmox(t *testing.T) {
	platform.SetForTest(t, platform.Info{NetworkStack: platform.StackNetplan})
	pid := startOwnGroupSleep(t)
	fakeCgroup(t, pid, "/system.slice/watchdog-mux.service")
	if r := kill(t, pid, "TERM"); r.status != http.StatusOK {
		t.Errorf("TERM off Proxmox: status=%d, want 200 — body=%s", r.status, r.body)
	}
}

// The nice column showed 20 for an ordinary process and 24 for one at nice -4,
// and the renice dialog started from that number. gopsutil's Nice() on Linux
// is the getpriority system call's own answer, which the kernel biases to
// 20 - nice so that it is never negative (glibc undoes the bias; the raw call
// does not). A child reniced to 7 must read back as 7, not 13.
func TestProcessNiceIsTheNiceValue(t *testing.T) {
	pid := startOwnGroupSleep(t)
	// Raising a child's nice needs no privilege.
	if err := syscall.Setpriority(syscall.PRIO_PROCESS, pid, 7); err != nil {
		t.Skipf("cannot renice the child: %v", err)
	}
	p, err := process.NewProcess(int32(pid))
	if err != nil {
		t.Fatalf("NewProcess(%d): %v", pid, err)
	}
	if got := processNice(p); got != 7 {
		t.Errorf("processNice of a child at nice 7 = %d, want 7", got)
	}
}

func TestNiceFromPriority(t *testing.T) {
	cases := []struct {
		raw, want int32
		why       string
	}{
		{40, -20, "highest priority"},
		{24, -4, "the row that showed 24"},
		{20, 0, "the default, which showed 20"},
		{1, 19, "lowest priority"},
		// A process that exited between the listing and the call: the error is
		// dropped inside gopsutil and the raw value is 0, which no live process
		// has. Report the default rather than 20.
		{0, 0, "failed call"},
	}
	for _, c := range cases {
		if got := niceFromPriority(c.raw); got != c.want {
			t.Errorf("niceFromPriority(%d) (%s) = %d, want %d", c.raw, c.why, got, c.want)
		}
	}
}

func TestTrimTitle(t *testing.T) {
	for in, want := range map[string]string{
		"chrome-headless-shell --type=renderer --lang=ko --field-trial-handle=3": "chrome-headless-shell",
		"some-long-program-name -c 1":                                            "some-long-program-name",
		"nginx: worker process":                                                  "nginx: worker process",
		"Isolated Web Content":                                                   "Isolated Web Content",
		"backup-runner - nightly full backup":                                    "backup-runner - nightly full backup",
		"systemd-timesyncd":                                                      "systemd-timesyncd",
		" --odd":                                                                 " --odd",
	} {
		if got := trimTitle(in); got != want {
			t.Errorf("trimTitle(%q) = %q, want %q", in, got, want)
		}
	}
}
