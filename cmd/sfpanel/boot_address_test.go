package main

import (
	"context"
	"net"
	"testing"
	"time"

	"github.com/svrforum/SFPanel/internal/paneltls"
)

func ipNets(cidrs ...string) []net.Addr {
	out := make([]net.Addr, 0, len(cidrs))
	for _, c := range cidrs {
		ip, n, err := net.ParseCIDR(c)
		if err != nil {
			panic(err)
		}
		n.IP = ip
		out = append(out, n)
	}
	return out
}

// The cable's link came up 23 seconds after the panel started: the address
// the cluster binds was not there yet, the one attempt failed, and the node
// ran outside its cluster until someone restarted it.
func TestWaitForAddressReturnsWhenTheAddressArrives(t *testing.T) {
	reads := 0
	list := func() ([]net.Addr, error) {
		reads++
		if reads < 4 {
			return ipNets("127.0.0.1/8", "172.17.0.1/16"), nil
		}
		return ipNets("127.0.0.1/8", "172.17.0.1/16", "192.0.2.10/24"), nil
	}
	got := waitForAddress(context.Background(), "192.0.2.10", time.Second, time.Millisecond, list)
	if got != addressPresent {
		t.Fatalf("got %v, want addressPresent", got)
	}
	if reads != 4 {
		t.Errorf("the interfaces were read %d times, want 4: it returns as soon as the address is there", reads)
	}
}

func TestWaitForAddressGivesUpAfterTheBound(t *testing.T) {
	list := func() ([]net.Addr, error) { return ipNets("127.0.0.1/8"), nil }
	start := time.Now()
	got := waitForAddress(context.Background(), "192.0.2.10", 30*time.Millisecond, 5*time.Millisecond, list)
	if got != addressAbsent {
		t.Fatalf("got %v, want addressAbsent", got)
	}
	if time.Since(start) > time.Second {
		t.Errorf("waited %v past a 30ms bound", time.Since(start))
	}
}

func TestWaitForAddressStopsWhenTheContextEnds(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	list := func() ([]net.Addr, error) { return nil, nil }
	if got := waitForAddress(ctx, "192.0.2.10", time.Minute, time.Millisecond, list); got != addressAbsent {
		t.Fatalf("got %v, want addressAbsent", got)
	}
}

// An address no interface has to carry is not waited for: one read would
// never find it, and the boot would sit out the whole bound for nothing.
func TestWaitForAddressDoesNotWaitForWhatNoInterfaceCarries(t *testing.T) {
	for _, addr := range []string{"", "0.0.0.0", "::", "127.0.0.1", "panel.example.com"} {
		reads := 0
		list := func() ([]net.Addr, error) { reads++; return nil, nil }
		if got := waitForAddress(context.Background(), addr, time.Minute, time.Millisecond, list); got != addressNotWaitedFor {
			t.Errorf("%q: got %v, want addressNotWaitedFor", addr, got)
		}
		if reads != 0 {
			t.Errorf("%q: the interfaces were read %d times", addr, reads)
		}
	}
}

func TestWaitForAddressMatchesIPv6InAnySpelling(t *testing.T) {
	list := func() ([]net.Addr, error) { return ipNets("2001:db8::1/64"), nil }
	if got := waitForAddress(context.Background(), "2001:0db8:0000:0000:0000:0000:0000:0001", time.Second, time.Millisecond, list); got != addressPresent {
		t.Fatalf("got %v, want addressPresent", got)
	}
}

func TestRefreshLeafAfterBootChecksUntilTheBoundAndThenStops(t *testing.T) {
	calls := make(chan struct{}, 64)
	ensure := func() (*paneltls.Result, error) {
		calls <- struct{}{}
		return &paneltls.Result{}, nil
	}
	done := make(chan struct{})
	go func() {
		refreshLeafAfterBoot(context.Background(), ensure, 120*time.Millisecond, 20*time.Millisecond)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("still checking long after the bound")
	}
	if len(calls) == 0 {
		t.Error("never checked the certificate inside the bound")
	}
	n := len(calls)
	time.Sleep(80 * time.Millisecond)
	if len(calls) != n {
		t.Error("checked the certificate again after the bound")
	}
}
