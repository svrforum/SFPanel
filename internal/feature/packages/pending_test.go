package packages

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/svrforum/SFPanel/internal/common/exec"
)

func TestPendingUpdates(t *testing.T) {
	cmd := exec.NewMockCommander()
	cmd.SetOutput("exists:apt", "", nil)
	cmd.SetOutput("apt", `Listing...
curl/noble-updates,noble-security 8.5.0-2ubuntu10.7 amd64 [upgradable from: 8.5.0-2ubuntu10.6]
vim/noble-updates 2:9.1.0016-1ubuntu7.9 amd64 [upgradable from: 2:9.1.0016-1ubuntu7.8]
`, nil)
	got, err := ReadPending(context.Background(), cmd)
	if err != nil || got != (Pending{Total: 2, Security: 1}) {
		t.Fatalf("got %+v, %v", got, err)
	}

	w := &PendingWatch{Cmd: cmd}
	if _, known := w.Latest(); known {
		t.Error("nothing has been counted yet, and it says so many")
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		if p, known := w.Latest(); known {
			if p != got {
				t.Errorf("counted %+v", p)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("never counted")
		}
		time.Sleep(10 * time.Millisecond)
	}

	broken := exec.NewMockCommander()
	broken.SetOutput("apt", "", errors.New("exit status 100"))
	if _, err := ReadPending(context.Background(), broken); err == nil {
		t.Error("apt failed, and there are no updates")
	}
}
