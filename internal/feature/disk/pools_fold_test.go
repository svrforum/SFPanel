package disk

import (
	"context"
	"testing"

	"github.com/svrforum/SFPanel/internal/common/exec"
)

// df says 25 % of a dataset on a pool that is nearly full, and lists a line
// for every dataset of it.
func TestAPoolIsOneLineWithItsOwnNumbers(t *testing.T) {
	list := []Filesystem{
		{Source: "rpool/data", FsType: "zfs", Size: 200, Used: 50, Available: 150, UsePercent: 25, MountPoint: "/rpool/data"},
		{Source: "/dev/sda1", FsType: "ext4", Size: 10, Used: 1, Available: 9, UsePercent: 10, MountPoint: "/srv"},
		{Source: "rpool/ROOT/pve-1", FsType: "zfs", Size: 160, Used: 10, Available: 150, UsePercent: 7, MountPoint: "/"},
		{Source: "tank", FsType: "zfs", Size: 5, Used: 1, Available: 4, UsePercent: 20, MountPoint: "/tank"},
	}
	cmd := exec.NewMockCommander()
	cmd.SetOutput("exists:zfs", "", nil)
	cmd.SetOutput("zfs", "rpool\t850\t150\n", nil)
	got := foldPools(context.Background(), cmd, list)
	if len(got) != 3 {
		t.Fatalf("%+v", got)
	}
	if p := got[0]; p.Source != "rpool" || p.MountPoint != "/" || p.UsePercent != 85 || p.Size != 1000 || p.Available != 150 {
		t.Errorf("the pool: %+v", p)
	}
	// One that zfs did not name keeps what df said of it.
	if got[1].Source != "/dev/sda1" || got[2].Source != "tank" || got[2].UsePercent != 20 {
		t.Errorf("the others: %+v", got[1:])
	}
}
