package disk

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A swap file made here still took its room after a reboot and was not in use.
func TestSwapIsKeptInFstabAndTakenOutAgain(t *testing.T) {
	old := fstabPath
	t.Cleanup(func() { fstabPath = old })
	fstabPath = filepath.Join(t.TempDir(), "fstab")
	const theirs = "UUID=1-2 / ext4 defaults 0 1\n/swap.img none swap sw 0 0\n"
	if err := os.WriteFile(fstabPath, []byte(theirs), 0o644); err != nil {
		t.Fatal(err)
	}
	read := func() string {
		raw, err := os.ReadFile(fstabPath)
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}

	for range 2 { // the second time there is nothing to add
		if err := persistSwap("/srv/my swap"); err != nil {
			t.Fatal(err)
		}
	}
	if want := theirs + netShareMarker + "\n/srv/my\\040swap none swap sw,nofail 0 0\n"; read() != want {
		t.Fatalf("fstab is\n%s\nwant\n%s", read(), want)
	}
	// One that a person wrote is neither written twice nor taken out.
	if err := persistSwap("/swap.img"); err != nil || strings.Count(read(), "/swap.img") != 1 {
		t.Errorf("%v\n%s", err, read())
	}
	if kept, err := forgetSwap("/swap.img"); err != nil || !kept {
		t.Errorf("kept %v, %v: a line written by hand stays, and is said to", kept, err)
	}
	if kept, err := forgetSwap("/dev/sdz", "/srv/my swap"); err != nil || kept || read() != theirs {
		t.Errorf("kept %v, %v\n%s", kept, err, read())
	}
}
