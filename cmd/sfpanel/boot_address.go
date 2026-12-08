package main

import (
	"context"
	"net"
	"time"
)

// How long a boot waits for the cluster's address before it starts the
// cluster anyway, and how often it looks. A link that negotiates slowly has
// been seen to come up over a minute after the kernel found the card, with
// network-online.target reached long before.
const (
	bootAddressWait = 3 * time.Minute
	bootAddressPoll = time.Second
	// bootLeafPoll is how often the first minutes re-check the panel
	// certificate against the addresses the host has by then.
	bootLeafPoll = 5 * time.Second
)

type addressWait int

const (
	// The address is on an interface.
	addressPresent addressWait = iota
	// It was not there when the bound ran out, or the context ended.
	addressAbsent
	// Nothing to wait for: no address, every address, loopback, or a name.
	addressNotWaitedFor
)

// waitForAddress waits until addr is on one of this host's interfaces.
//
// The cluster binds its Raft transport to the advertise address, and it is
// started once. At boot that address may not exist yet: systemd orders the
// panel after network.target, which says the network stack is up, not that
// an interface has its address. The bind then failed with "cannot assign
// requested address" and the node ran outside its cluster — every peer saw
// it offline, and its own panel drew a single server — until it was
// restarted by hand.
//
// An address no interface carries as such is not waited for: empty, the
// unspecified address, loopback (always there), or a host name.
func waitForAddress(ctx context.Context, addr string, bound, poll time.Duration, list func() ([]net.Addr, error)) addressWait {
	want := net.ParseIP(addr)
	if want == nil || want.IsUnspecified() || want.IsLoopback() {
		return addressNotWaitedFor
	}
	deadline := time.NewTimer(bound)
	defer deadline.Stop()
	tick := time.NewTicker(poll)
	defer tick.Stop()
	for {
		if ctx.Err() != nil {
			return addressAbsent
		}
		if hasAddress(want, list) {
			return addressPresent
		}
		select {
		case <-ctx.Done():
			return addressAbsent
		case <-deadline.C:
			return addressAbsent
		case <-tick.C:
		}
	}
}

func hasAddress(want net.IP, list func() ([]net.Addr, error)) bool {
	addrs, err := list()
	if err != nil {
		return false
	}
	for _, a := range addrs {
		var ip net.IP
		switch v := a.(type) {
		case *net.IPNet:
			ip = v.IP
		case *net.IPAddr:
			ip = v.IP
		}
		if ip != nil && ip.Equal(want) {
			return true
		}
	}
	return false
}
