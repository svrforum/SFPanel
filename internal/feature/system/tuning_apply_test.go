package system

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/labstack/echo/v4"

	"github.com/svrforum/SFPanel/internal/api/response"
	commonExec "github.com/svrforum/SFPanel/internal/common/exec"
)

// tuningIn runs the handlers against a temporary sysctl.d and a commander that
// runs nothing.
func tuningIn(t *testing.T) (*TuningHandler, *commonExec.MockCommander) {
	t.Helper()
	dir := t.TempDir()
	conf, operator, etc := sysctlConfPath, operatorSysctlDir, etcSysctlConf
	sysctlConfPath = filepath.Join(dir, "99-sfpanel-tuning.conf")
	operatorSysctlDir, etcSysctlConf = dir, filepath.Join(dir, "none.conf")
	t.Cleanup(func() {
		rollbackMu.Lock()
		if rollbackTimer != nil {
			rollbackTimer.Stop()
		}
		rollbackTimer, rollbackValues = nil, nil
		rollbackMu.Unlock()
		sysctlConfPath, operatorSysctlDir, etcSysctlConf = conf, operator, etc
	})
	m := commonExec.NewMockCommander()
	return &TuningHandler{Cmd: m}, m
}

func post(t *testing.T, f echo.HandlerFunc, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	if err := f(echo.New().NewContext(req, rec)); err != nil {
		t.Fatal(err)
	}
	return rec
}

func written(m *commonExec.MockCommander, prefix string) (n int) {
	for _, c := range m.Calls {
		if c.Name == "sysctl" && len(c.Args) == 2 && c.Args[0] == "-w" && strings.HasPrefix(c.Args[1], prefix) {
			n++
		}
	}
	return n
}

func TestResetPutsBackEveryCategoryNotTheLastAlone(t *testing.T) {
	h, m := tuningIn(t)
	for _, category := range []string{"filesystem", "memory", "memory"} {
		if rec := post(t, h.ApplyTuning, `{"categories":["`+category+`"]}`); rec.Code != http.StatusOK {
			t.Fatalf("apply %s: %d %s", category, rec.Code, rec.Body)
		}
		if rec := post(t, h.ConfirmTuning, `{}`); rec.Code != http.StatusOK {
			t.Fatalf("confirm %s: %d %s", category, rec.Code, rec.Body)
		}
	}
	m.Calls = nil
	post(t, h.ResetTuning, `{}`)
	if fs, vm := written(m, "fs."), written(m, "vm."); fs == 0 || vm == 0 {
		t.Errorf("put back %d fs.* and %d vm.* values, want some of each", fs, vm)
	}
}

// The panel's own values must not become the "original" of the second apply.
func TestASecondApplyKeepsTheFirstOriginals(t *testing.T) {
	h, _ := tuningIn(t)
	if err := os.WriteFile(sysctlConfPath, []byte(previousMarker+"vm.dirty_ratio = 77\nvm.dirty_ratio = 10\nvm.max_map_count = 262144\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if rec := post(t, h.ApplyTuning, `{"categories":["memory"]}`); rec.Code != http.StatusOK {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	raw, _ := os.ReadFile(sysctlConfPath)
	kept := parsePreviousValues(string(raw))
	if kept["vm.dirty_ratio"] != "77" {
		t.Errorf("vm.dirty_ratio's original is now %q, want the recorded 77", kept["vm.dirty_ratio"])
	}
	if v, ok := kept["vm.max_map_count"]; ok {
		t.Errorf("vm.max_map_count was the panel's already and got an original of %q", v)
	}
}

func TestKeepingChangesAfterTheRollbackIsRefused(t *testing.T) {
	h, _ := tuningIn(t)
	post(t, h.ApplyTuning, `{"categories":["memory"]}`)
	performRollback() // what the timer runs at sixty seconds
	rec := post(t, h.ConfirmTuning, `{}`)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), response.ErrTuningNotPending) {
		t.Errorf("answered %d %s", rec.Code, rec.Body)
	}
}

func TestAnApplyThatFailsPutsTheValuesBack(t *testing.T) {
	h, m := tuningIn(t)
	m.SetOutput("sysctl", "", errors.New("cannot stat /proc/sys/net/ipv6"))
	if rec := post(t, h.ApplyTuning, `{"categories":["memory"]}`); rec.Code != http.StatusInternalServerError {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if written(m, "vm.") == 0 {
		t.Error("nothing was put back after a failed apply")
	}
}
