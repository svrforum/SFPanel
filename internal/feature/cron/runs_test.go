package cron

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/svrforum/SFPanel/internal/common/exec"
)

func TestLastRunsReadsBothKindsOfTime(t *testing.T) {
	runs := lastRuns(`2025-12-24T03:00:01+0900 host CRON[11]: (root) CMD (/usr/local/bin/backup.sh >> /var/log/b.log 2>&1)
2025-12-25T03:00:01+0900 host CRON[12]: (root) CMD (/usr/local/bin/backup.sh >> /var/log/b.log 2>&1)
2025-12-25T03:00:01+0900 host CRON[13]: pam_unix(cron:session): session opened for user root(uid=0)
2025-12-25T04:00:01+0900 host CRON[14]: (www-data) CMD (/bin/other)
Dec  6 07:05:01 host CRON[15]: (root) CMD (echo (hi))`)
	if len(runs) != 2 || runs[0].Command != "/usr/local/bin/backup.sh >> /var/log/b.log 2>&1" || runs[1].Command != "echo (hi)" {
		t.Fatalf("%+v", runs)
	}
	if runs[0].At.UTC().Format(time.RFC3339) != "2025-12-24T18:00:01Z" {
		t.Errorf("the later one: %v", runs[0].At)
	}
	if at, ok := parseLogTime("Dec 31 23:59:00", time.Date(2026, 1, 1, 8, 0, 0, 0, time.UTC)); !ok || at.Year() != 2025 {
		t.Errorf("last year's: %v %v", at, ok)
	}
}

// timers answers systemctl show for the timers and then for their services.
type timers struct{ *exec.MockCommander }

func (m timers) RunCtx(_ context.Context, _ string, args ...string) (string, error) {
	for _, a := range args {
		if a == "--timestamp=unix" {
			return "Id=backup.timer\nUnit=backup.service\nDescription=backup.timer\nLastTriggerUSec=@1766600000\nNextElapseUSecRealtime=@1766690000\n\nId=new.timer\nUnit=new.service\nDescription=New\nLastTriggerUSec=\nNextElapseUSecRealtime=@1766690000\n", nil
		}
	}
	return "Id=backup.service\nDescription=Nightly backup\nResult=exit-code\nExecMainStatus=2\nActiveState=failed\n\nId=new.service\nDescription=new.service\nResult=success\nExecMainStatus=0\nActiveState=inactive\n", nil
}

func TestOwnTimers(t *testing.T) {
	old := ownUnitsPath
	t.Cleanup(func() { ownUnitsPath = old })
	ownUnitsPath = t.TempDir()
	cmd := timers{exec.NewMockCommander()}
	cmd.SetOutput("exists:systemctl", "", nil)
	h := &Handler{Cmd: cmd}
	// One a package brought is a link here, and is not the operator's.
	if err := os.Symlink("/usr/lib/systemd/system/apt-daily.timer", filepath.Join(ownUnitsPath, "apt-daily.timer")); err != nil {
		t.Fatal(err)
	}
	if got := h.ownTimers(context.Background()); len(got) != 0 {
		t.Errorf("a package's timer: %+v", got)
	}
	if err := os.WriteFile(filepath.Join(ownUnitsPath, "backup.timer"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	got := h.ownTimers(context.Background())
	if len(got) != 2 || got[0].Description != "Nightly backup" || got[0].Result != "failed" || got[0].ExitCode != 2 || got[0].Last == nil || got[0].Next == nil {
		t.Fatalf("%+v", got)
	}
	// One that has not gone off yet did not succeed, whatever systemd says.
	if got[1].Result != "" || got[1].Last != nil || got[1].Description != "New" {
		t.Errorf("%+v", got[1])
	}
}

func TestAsCron(t *testing.T) {
	for _, tc := range []struct{ in, run, stdin string }{
		{"echo hi", "echo hi", ""},
		{"tar czf b-$(date +%F).tgz /d", "tar czf b-$(date +", "F).tgz /d\n"},
		{`tar czf b-$(date +\%F).tgz /d`, "tar czf b-$(date +%F).tgz /d", ""},
		{"mail me%one%two", "mail me", "one\ntwo\n"},
	} {
		if run, stdin := asCron(tc.in); run != tc.run || stdin != tc.stdin {
			t.Errorf("%q: %q %q", tc.in, run, stdin)
		}
	}
}
