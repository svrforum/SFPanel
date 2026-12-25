package services

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/svrforum/SFPanel/internal/common/exec"
)

func unitBlock(id, active, file, path string, code, status, restarts int) string {
	return fmt.Sprintf("Id=%s\nActiveState=%s\nUnitFileState=%s\nFragmentPath=%s\nExecMainCode=%d\nExecMainStatus=%d\nNRestarts=%d\nStateChangeTimestampMonotonic=1000000\n\n",
		id, active, file, path, code, status, restarts)
}

func TestFailedServices(t *testing.T) {
	old := systemdDir
	t.Cleanup(func() { systemdDir = old })
	systemdDir = t.TempDir()
	cmd := exec.NewMockCommander()
	cmd.SetOutput("exists:systemctl", "", nil)
	cmd.SetOutput("systemctl", unitBlock("own.service", "failed", "disabled", "/etc/systemd/system/own.service", 1, 3, 0)+
		unitBlock("boot.service", "failed", "enabled", "/usr/lib/systemd/system/boot.service", 2, 9, 0)+
		unitBlock("motd.service", "failed", "static", "/usr/lib/systemd/system/motd.service", 1, 1, 0)+
		unitBlock("well.service", "active", "enabled", "/usr/lib/systemd/system/well.service", 0, 0, 0), nil)
	w := &Watch{Cmd: cmd}
	got, err := w.Failed(context.Background())
	if err != nil || len(got) != 2 || got[0].Unit != "own.service" || got[0].Code != 3 || got[1].Unit != "boot.service" || got[1].Code != 137 {
		t.Fatalf("got %+v, %v; want own.service with 3 and boot.service with 137", got, err)
	}
	if got[0].Since.IsZero() || got[0].Since.After(time.Now()) {
		t.Errorf("since %v", got[0].Since)
	}
	systemdDir = "/nonexistent"
	if got, err := w.Failed(context.Background()); got != nil || err != nil {
		t.Errorf("without systemd: %v, %v; that is not a failure", got, err)
	}
}

// systemd shows a service that dies every half minute as "activating" or
// "active" nearly whenever it is asked: only the count of its restarts tells.
func TestAServiceThatKeepsDying(t *testing.T) {
	old := systemdDir
	t.Cleanup(func() { systemdDir = old })
	systemdDir = t.TempDir()
	cmd := exec.NewMockCommander()
	cmd.SetOutput("exists:systemctl", "", nil)
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	w := &Watch{Cmd: cmd, Now: func() time.Time { return now }}
	look := func(restarts int) []Failed {
		t.Helper()
		now = now.Add(time.Minute)
		cmd.SetOutput("systemctl", unitBlock("x.service", "activating", "enabled", "/usr/lib/systemd/system/x.service", 1, 1, restarts), nil)
		got, err := w.Failed(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	if got := look(400); got != nil {
		t.Fatalf("the panel has just started and does not know when those were: %+v", got)
	}
	began := now
	var got []Failed
	for i := range 10 {
		got = look(402 + 2*i)
	}
	if len(got) != 1 || !got[0].Looping || got[0].Since.Before(began) || got[0].Since.After(began.Add(2*time.Minute)) {
		t.Fatalf("got %+v; want a loop since %v", got, began)
	}
	for range 60 {
		got = look(420)
	}
	if got != nil {
		t.Errorf("it has been up for an hour, and still loops: %+v", got)
	}
}
