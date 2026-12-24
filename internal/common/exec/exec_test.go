package exec

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestMockCommander_Run(t *testing.T) {
	m := NewMockCommander()
	m.SetOutput("echo", "hello\n", nil)
	out, err := m.Run("echo", "hello")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if out != "hello\n" {
		t.Fatalf("expected 'hello\\n', got %q", out)
	}
	if len(m.Calls) != 1 || m.Calls[0].Name != "echo" {
		t.Fatalf("expected 1 call to echo, got %v", m.Calls)
	}
}

func TestMockCommander_Exists(t *testing.T) {
	m := NewMockCommander()
	m.SetOutput("exists:ufw", "", nil)
	if !m.Exists("ufw") {
		t.Fatal("expected ufw to exist")
	}
	if m.Exists("nonexistent") {
		t.Fatal("expected nonexistent to not exist")
	}
}

func TestSystemCommander_Exists(t *testing.T) {
	cmd := NewCommander()
	if !cmd.Exists("ls") {
		t.Fatal("expected ls to exist")
	}
	if cmd.Exists("nonexistent_command_xyz") {
		t.Fatal("expected fake command to not exist")
	}
}

func TestSystemCommander_Run(t *testing.T) {
	cmd := NewCommander()
	out, err := cmd.Run("echo", "test")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if out != "test\n" {
		t.Fatalf("expected 'test\\n', got %q", out)
	}
}

func TestSystemCommander_Timeout(t *testing.T) {
	cmd := NewCommander()
	_, err := cmd.RunWithTimeout(1*time.Millisecond, "sleep", "10")
	if err == nil {
		t.Fatal("expected timeout error")
	}
}

func TestSystemCommander_RunWithTimeout_ZeroOrNegativeUsesDefault(t *testing.T) {
	// timeout=0 must NOT instantly time out — it must run the command and succeed.
	// Same for negative timeouts (defensive).
	cmd := NewCommander()

	for _, tc := range []time.Duration{0, -1 * time.Second} {
		out, err := cmd.RunWithTimeout(tc, "echo", "hi")
		if err != nil {
			t.Fatalf("timeout=%v: unexpected error: %v", tc, err)
		}
		if out != "hi\n" {
			t.Fatalf("timeout=%v: expected 'hi\\n', got %q", tc, out)
		}
	}
}

func TestRunCtx_HonorsCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cmd := NewCommander()

	done := make(chan error, 1)
	go func() {
		_, err := cmd.RunCtx(ctx, "sleep", "10")
		done <- err
	}()

	time.Sleep(50 * time.Millisecond)
	cancel()

	select {
	case err := <-done:
		if err == nil {
			t.Fatal("RunCtx should have returned an error after cancel")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("RunCtx did not return within 2s after cancel — context not propagated")
	}
}

func TestRunCtx_DefaultsTimeoutWhenNoDeadline(t *testing.T) {
	// No deadline on ctx → DefaultTimeout (5 min) applies; we just verify
	// a short successful command runs through without error.
	cmd := NewCommander()
	out, err := cmd.RunCtx(context.Background(), "echo", "hi")
	if err != nil {
		t.Fatalf("RunCtx echo: %v", err)
	}
	if !strings.HasPrefix(out, "hi") {
		t.Errorf("unexpected output: %q", out)
	}
}

// A caller's own deadline is what cut the command short, and the error has to
// say so: a guest list given ten seconds was reported as having timed out
// after the five-minute default, on a host an operator was trying to diagnose.
func TestRunWithEnvCtx_TimeoutNamesTheCallersLimit(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	_, err := NewCommander().RunWithEnvCtx(ctx, nil, "sleep", "10")
	if err == nil {
		t.Fatal("expected a timeout error")
	}
	if strings.Contains(err.Error(), DefaultTimeout.String()) {
		t.Fatalf("a command cut short after 200ms is said to have had %s: %v", DefaultTimeout, err)
	}
	if !strings.Contains(err.Error(), "200ms") {
		t.Fatalf("error = %q, want it to name the 200ms it was given", err)
	}
}

// With no deadline of the caller's, the default is the limit and is named.
func TestRunWithEnvCtx_NoDeadlineKeepsTheDefault(t *testing.T) {
	out, err := NewCommander().RunWithEnvCtx(context.Background(), []string{"SFPANEL_TEST=1"}, "sh", "-c", "printf %s \"$SFPANEL_TEST\"")
	if err != nil || out != "1" {
		t.Fatalf("RunWithEnvCtx = %q, %v", out, err)
	}
}

// A process that a command leaves behind keeps the pipe its output is read
// from, and used to keep the caller for as long as it lived: a limit of a
// quarter of a second lasted the twenty of the sleep.
func TestSystemCommander_AProcessLeftBehindHoldsNobody(t *testing.T) {
	const limit, left = 250 * time.Millisecond, "sleep 20"
	cmd := NewCommander()
	background := func() (context.Context, context.CancelFunc) { return context.WithTimeout(context.Background(), limit) }
	for _, tc := range []struct {
		name string
		run  func() (string, error)
		out  string
		err  string // "" for none
	}{
		{"killed at its limit", func() (string, error) {
			return cmd.RunWithTimeout(limit, "sh", "-c", "echo begun; "+left+" & "+left)
		}, "begun\n", "timed out"},
		{"killed at the caller's", func() (string, error) {
			ctx, cancel := background()
			defer cancel()
			return cmd.RunCtx(ctx, "sh", "-c", "echo begun; "+left+" & "+left)
		}, "begun\n", "timed out"},
		{"killed at the caller's, with an environment", func() (string, error) {
			ctx, cancel := background()
			defer cancel()
			return cmd.RunWithEnvCtx(ctx, []string{"SAID=begun"}, "sh", "-c", "echo $SAID; "+left+" & "+left)
		}, "begun\n", "timed out"},
		{"ended well", func() (string, error) { return cmd.Run("sh", "-c", "echo done; "+left+" &") }, "done\n", ""},
		{"ended well, with input", func() (string, error) { return cmd.RunWithInput("done\n", "sh", "-c", "cat; "+left+" &") }, "done\n", ""},
		{"ended badly", func() (string, error) {
			return cmd.RunWithEnv([]string{"SAID=no"}, "sh", "-c", "echo $SAID; "+left+" & exit 3")
		}, "no\n", "exit status 3"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			start := time.Now()
			out, err := tc.run()
			if took := time.Since(start); took > 15*time.Second {
				t.Errorf("took %v: it waited for the process that was left behind", took)
			}
			if out != tc.out {
				t.Errorf("output = %q, want %q", out, tc.out)
			}
			if tc.err == "" && err != nil || tc.err != "" && (err == nil || !strings.Contains(err.Error(), tc.err)) {
				t.Errorf("error = %v, want %q", err, tc.err)
			}
		})
	}
}
