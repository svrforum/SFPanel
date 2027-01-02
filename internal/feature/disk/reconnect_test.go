package disk

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/svrforum/SFPanel/internal/common/exec"
)

// mountHost is a host with one network drive: the state systemd gives its mount
// unit, and a server that answers or does not.
type mountHost struct {
	*exec.MockCommander
	state   string
	up      bool
	mounted bool
	mounts  int
}

func (m *mountHost) RunCtx(_ context.Context, name string, args ...string) (string, error) {
	switch {
	case name == "systemd-escape":
		return "the-drive.mount\n", nil
	case name == "systemctl" && args[len(args)-1] == "the-drive.mount":
		return m.state + "\n", nil
	case name == "mount" || name == "nsenter":
		m.mounts++
		if m.up {
			m.mounted = true
		}
		return "", nil // nofail: no error either way
	}
	return "", errors.New("unexpected " + name)
}

func reconnectorFor(t *testing.T, options string) (*shareReconnector, *mountHost, string) {
	t.Helper()
	oldTab, oldMounts := fstabPath, readMountTable
	t.Cleanup(func() { fstabPath, readMountTable = oldTab, oldMounts })
	mp := filepath.Join(t.TempDir(), "nas")
	fstabPath = filepath.Join(t.TempDir(), "fstab")
	if err := os.WriteFile(fstabPath, []byte("//nas.example.com/a "+mp+" cifs "+options+" 0 0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	host := &mountHost{MockCommander: exec.NewMockCommander(), state: "failed"}
	readMountTable = func() ([]mountEntry, error) {
		if host.mounted {
			return []mountEntry{{"//nas.example.com/a", mp, "cifs"}}, nil
		}
		return nil, nil
	}
	return &shareReconnector{h: &Handler{Cmd: host}, tries: map[string]*shareTry{}}, host, mp
}

// The server of a home NAS came up 23 seconds after the mount was tried, and
// the drive was away for three weeks.
func TestAFailedDriveIsMountedOnceItsServerAnswers(t *testing.T) {
	r, host, _ := reconnectorFor(t, "nofail,_netdev")
	now := time.Now()
	var at []int
	for minute := range 60 {
		before := host.mounts
		r.sweep(context.Background(), now.Add(time.Duration(minute)*time.Minute))
		if host.mounts > before {
			at = append(at, minute)
		}
	}
	if want := []int{0, 1, 3, 7, 15, 30, 45}; !slices.Equal(at, want) {
		t.Errorf("tried at minutes %v, want %v", at, want)
	}
	host.up = true
	r.sweep(context.Background(), now.Add(2*time.Hour))
	if !host.mounted || len(r.tries) != 0 {
		t.Errorf("mounted %v, still to try %v", host.mounted, r.tries)
	}
	before := host.mounts
	r.sweep(context.Background(), now.Add(3*time.Hour))
	if host.mounts != before {
		t.Error("a drive that is there was mounted again")
	}
}

func TestADriveUnmountedOnPurposeStaysSo(t *testing.T) {
	for _, state := range []string{"inactive", "activating", ""} {
		r, host, _ := reconnectorFor(t, "nofail,_netdev")
		host.up, host.state = true, state
		r.sweep(context.Background(), time.Now())
		if host.mounts != 0 {
			t.Errorf("state %q: mounted", state)
		}
	}
	r, host, _ := reconnectorFor(t, "noauto")
	host.up = true
	r.sweep(context.Background(), time.Now())
	if host.mounts != 0 {
		t.Error("noauto: mounted")
	}
}

func TestADriveIsNotMountedOverFiles(t *testing.T) {
	r, host, mp := reconnectorFor(t, "nofail,_netdev")
	host.up = true
	if err := os.MkdirAll(mp, 0o755); err != nil {
		t.Fatal(err)
	}
	note := filepath.Join(mp, "written-meanwhile")
	if err := os.WriteFile(note, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	r.sweep(context.Background(), now)
	if host.mounts != 0 {
		t.Fatal("mounted over a file")
	}
	if err := os.Remove(note); err != nil {
		t.Fatal(err)
	}
	r.sweep(context.Background(), now.Add(time.Minute))
	if !host.mounted {
		t.Error("not mounted once the folder was empty")
	}
}
