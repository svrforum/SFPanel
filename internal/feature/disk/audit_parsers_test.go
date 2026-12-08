package disk

import (
	"context"
	"testing"

	"github.com/svrforum/SFPanel/internal/common/exec"
)

func TestUnescapeMountDecodesWhitespace(t *testing.T) {
	if got := unescapeMount(`/mnt/NAS\040Share`); got != "/mnt/NAS Share" {
		t.Errorf("got %q", got)
	}
	if got := unescapeMount(`/mnt/a\134b`); got != `/mnt/a\b` {
		t.Errorf("got %q", got)
	}
}

// A share name with a space moved every column one to the right.
func TestParseDfOutputWithASpaceInTheSource(t *testing.T) {
	out := "Filesystem Type 1B-blocks Used Avail Use% Mounted on\n" +
		"//nas/Public Share cifs 999292186624 449681483776 549610702848 46% /mnt/nas\n" +
		"/dev/sda2 ext4 1000 400 600 40% /mnt/my data\n"
	got, err := parseDfOutput(out)
	if err != nil || len(got) != 2 {
		t.Fatalf("got %v, %v", got, err)
	}
	a := got[0]
	if a.Source != "//nas/Public Share" || a.FsType != "cifs" || a.Size != 999292186624 || a.UsePercent != 46 || a.MountPoint != "/mnt/nas" {
		t.Errorf("share row read as %+v", a)
	}
	b := got[1]
	if b.Source != "/dev/sda2" || b.FsType != "ext4" || b.Size != 1000 || b.MountPoint != "/mnt/my data" {
		t.Errorf("plain row read as %+v", b)
	}
}

// A failed member and a spare have "-" for their slot and one word of state:
// six fields. They were dropped, and the page could not show or remove them.
func TestMdadmDetailKeepsMembersWithNoSlot(t *testing.T) {
	cmd := exec.NewMockCommander()
	cmd.SetOutput("mdadm", `/dev/md0:
     Raid Level : raid1
          State : clean, degraded

    Number   Major   Minor   RaidDevice State
       0       8       17        0      active sync   /dev/sdb1
       1       8       33        -      faulty   /dev/sdc1
       2       8       49        -      spare   /dev/sdd1
`, nil)
	h := &Handler{Cmd: cmd}
	a, err := h.getMdadmDetail(context.Background(), "md0")
	if err != nil {
		t.Fatal(err)
	}
	states := map[string]string{}
	for _, d := range a.Devices {
		states[d.Device] = d.State
	}
	if states["sdb1"] != "active" || states["sdc1"] != "faulty" || states["sdd1"] != "spare" || len(states) != 3 {
		t.Errorf("members read as %v", states)
	}
}
