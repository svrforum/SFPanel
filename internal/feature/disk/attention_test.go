package disk

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/labstack/echo/v4"
	"github.com/svrforum/SFPanel/internal/common/exec"
)

func TestLocalFilesystemsAreTheOnesThatFillUp(t *testing.T) {
	cmd := exec.NewMockCommander()
	// df ends with an error when one mount refuses, and has printed the others.
	cmd.SetOutput("df", `Filesystem Type 1B-blocks Used Avail Use% Mounted on
/dev/sda2 ext4 1000 850 150 85% /
/dev/sda2 ext4 1000 850 150 85% /var/lib/docker
/dev/loop3 squashfs 100 100 0 100% /snap/core/1
/dev/sr0 iso9660 100 100 0 100% /media/cd
rpool/data zfs 1000 250 750 25% /rpool/data
tmpfs tmpfs 100 99 1 99% /run
`, errors.New("exit status 1"))
	got, err := LocalFilesystems(context.Background(), cmd)
	if err != nil || len(got) != 1 || got[0].MountPoint != "/" || got[0].UsePercent != 85 {
		t.Fatalf("got %+v, %v; want / alone", got, err)
	}
	cmd.SetOutput("df", "", errors.New("exit status 1"))
	if _, err := LocalFilesystems(context.Background(), cmd); err == nil {
		t.Error("df that said nothing passes for a server without disks")
	}
}

func TestPools(t *testing.T) {
	cmd := exec.NewMockCommander()
	cmd.SetOutput("exists:zpool", "", nil)
	cmd.SetOutput("zpool", "rpool\t97\tONLINE\ntank\t40\tDEGRADED\ngone\t-\tUNAVAIL\n", nil)
	got, err := Pools(context.Background(), cmd)
	want := []Pool{{"rpool", 97, "ONLINE"}, {"tank", 40, "DEGRADED"}, {"gone", 0, "UNAVAIL"}}
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("got %+v, %v", got, err)
	}
}

func TestBrokenArrays(t *testing.T) {
	old := mdstatPath
	t.Cleanup(func() { mdstatPath = old })
	mdstatPath = filepath.Join(t.TempDir(), "mdstat")
	if got, err := BrokenArrays(); err != nil || got != nil {
		t.Errorf("no md: %v, %v", got, err)
	}
	if err := os.WriteFile(mdstatPath, []byte(`Personalities : [raid1] [raid5]
md0 : active raid5 sdc1[2] sdb1[1]
      2096128 blocks super 1.2 level 5, 512k chunk, algorithm 2 [3/2] [UU_]

md1 : active raid1 sde1[1] sdd1[0]
      1046528 blocks super 1.2 [2/2] [UU]
      [==>..................]  resync = 12.6% (132096/1046528) finish=0.1min

md2 : inactive sdf1[0](S)
      1046528 blocks super 1.2

unused devices: <none>
`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := BrokenArrays(); err != nil || !slices.Equal(got, []string{"md0", "md2"}) {
		t.Errorf("got %v, %v", got, err)
	}
}

func TestShares(t *testing.T) {
	oldTab, oldMounts := fstabPath, readMountTable
	t.Cleanup(func() { fstabPath, readMountTable = oldTab, oldMounts })
	fstabPath = filepath.Join(t.TempDir(), "fstab")
	if err := os.WriteFile(fstabPath, []byte(`/dev/sda2 / ext4 defaults 0 1
//nas.example.com/a /mnt/gone cifs nofail,_netdev 0 0
//nas.example.com/b /mnt/later cifs noauto 0 0
//nas.example.com/c /mnt/on\040demand cifs x-systemd.automount 0 0
nas.example.com:/d /mnt/quiet nfs4 _netdev 0 0
nas.example.com:/e /mnt/well nfs4 _netdev 0 0
`), 0o600); err != nil {
		t.Fatal(err)
	}
	readMountTable = func() ([]mountEntry, error) {
		return []mountEntry{{"nas.example.com:/d", "/mnt/quiet", "nfs4"}, {"nas.example.com:/e", "/mnt/well", "nfs4"}}, nil
	}
	cmd := &quietMount{MockCommander: exec.NewMockCommander()}
	got, err := Shares(context.Background(), cmd)
	want := []ShareState{{"/mnt/gone", "unmounted"}, {"/mnt/quiet", "silent"}}
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("got %+v, %v\nwant %+v", got, err, want)
	}
}

// quietMount is a df that gets no answer from /mnt/quiet.
type quietMount struct{ *exec.MockCommander }

func (q *quietMount) RunCtx(_ context.Context, _ string, args ...string) (string, error) {
	if args[len(args)-1] == "/mnt/quiet" {
		return "", context.DeadlineExceeded
	}
	return "Filesystem Type 1B-blocks Used Avail Use% Mounted on\nnas.example.com:/e nfs4 100 10 90 10% /mnt/well\n", nil
}

// With a NAS switched off the page of the network drives waited as long as the
// browser did, and then said that there were none.
func TestListNetSharesSaysWhichDoesNotAnswer(t *testing.T) {
	oldTab, oldMounts := fstabPath, readMountTable
	t.Cleanup(func() { fstabPath, readMountTable = oldTab, oldMounts })
	fstabPath = filepath.Join(t.TempDir(), "fstab")
	if err := os.WriteFile(fstabPath, []byte("nas.example.com:/d /mnt/quiet nfs4 _netdev 0 0\nnas.example.com:/e /mnt/well nfs4 _netdev 0 0\nnas.example.com:/f /mnt/off nfs4 _netdev 0 0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	readMountTable = func() ([]mountEntry, error) {
		return []mountEntry{{"nas.example.com:/d", "/mnt/quiet", "nfs4"}, {"nas.example.com:/e", "/mnt/well", "nfs4"}}, nil
	}
	h := &Handler{Cmd: &quietMount{MockCommander: exec.NewMockCommander()}}
	rec := httptest.NewRecorder()
	if err := h.ListNetShares(echo.New().NewContext(httptest.NewRequest(http.MethodGet, "/", nil), rec)); err != nil {
		t.Fatal(err)
	}
	var got struct{ Data struct{ Shares []NetShare } }
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || len(got.Data.Shares) != 3 {
		t.Fatalf("%v: %s", err, rec.Body)
	}
	quiet, well, off := got.Data.Shares[0], got.Data.Shares[1], got.Data.Shares[2]
	if !quiet.Mounted || !quiet.Unresponsive || !well.Mounted || well.Unresponsive || well.TotalBytes != 100 || off.Mounted {
		t.Errorf("quiet %+v\nwell %+v\noff %+v", quiet, well, off)
	}
}
