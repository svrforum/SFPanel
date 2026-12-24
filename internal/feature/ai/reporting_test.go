package ai

import (
	"os"
	osExec "os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/svrforum/SFPanel/internal/common/exec"
)

// realTmux is a handler on a tmux server of the test's own, and its windows as
// the list reads them.
func realTmux(t *testing.T) (h *Handler, window func(id string) liveWindow) {
	t.Helper()
	if _, err := osExec.LookPath("tmux"); err != nil {
		t.Skip("tmux required")
	}
	h = newTestHandler(t, nil)
	h.Cmd = exec.NewCommander()
	if err := os.MkdirAll(filepath.Dir(h.socketPath(h.panel)), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = h.tmux(h.panel, "kill-server") })
	return h, func(id string) liveWindow {
		t.Helper()
		out, err := h.tmux(h.panel, "list-windows", "-a", "-F", listWindowsFormat)
		if err != nil {
			t.Fatalf("list-windows: %v: %s", err, out)
		}
		w, ok := parseListWindows(out)[id]
		if !ok {
			t.Fatalf("no window for %s in %q", id, out)
		}
		return w
	}
}

func mustTmux(t *testing.T, h *Handler, args ...string) {
	t.Helper()
	if out, err := h.tmux(h.panel, args...); err != nil {
		t.Fatalf("tmux %q: %v: %s", args, err, out)
	}
}

// ringer is a program that rings the bell for every line it is sent. It ends
// as sed, since a pane whose command is a shell is one whose tool is gone.
const ringer = `stty -echo; exec sed -u 's/.*/\x07/'`

// ring has the session's program ring, and waits for tmux to have written it
// down. Its clock is in seconds.
func ring(t *testing.T, h *Handler, window func(string) liveWindow, id, what string) liveWindow {
	t.Helper()
	before := window(id).BellAt
	time.Sleep(1100 * time.Millisecond)
	mustTmux(t, h, "send-keys", "-t", id, "x", "Enter")
	waitFor(t, func() bool { return window(id).BellAt.After(before) }, what+": the bell was not recorded")
	w := window(id)
	if d := time.Since(w.BellAt); d < 0 || d > 5*time.Second {
		t.Errorf("%s: recorded at %v, want now", what, w.BellAt)
	}
	return w
}

// A real tmux takes the bell hook in the panel's own options, and records the
// bell on the pane that rang whether or not somebody is attached — which
// window_bell_flag, the only sign before, does not.
func TestTheBellIsRecordedAttachedAndDetached(t *testing.T) {
	h, window := realTmux(t)
	h.panel.Home = t.TempDir()
	const id = "aaaaaaaaaaaa"
	// The panel's chain up to new-session, with a program that rings on demand.
	argv := sessionCommands("screen-256color", id, "/", ToolShell, "", h.panel, nil)
	mustTmux(t, h, append(argv[:slices.Index(argv, "--")+1], "sh", "-c", ringer)...)
	if w := window(id); !w.BellAt.IsZero() || w.BellKept {
		t.Fatalf("a bell at %v before any rang", w.BellAt)
	}
	if w := ring(t, h, window, id, "detached"); w.Attached {
		t.Fatal("fixture: nobody was to be attached")
	}
	attachClient(t, h, id)
	waitFor(t, func() bool { return window(id).Attached }, "the client did not attach")
	ring(t, h, window, id, "attached")
}
