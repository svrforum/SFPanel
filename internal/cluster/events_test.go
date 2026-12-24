package cluster

import (
	"fmt"
	"slices"
	"testing"
	"time"
)

// told is what the event bus of m has, oldest first, as "type name".
func told(m *Manager) []string {
	out := []string{}
	for _, e := range slices.Backward(m.events.Recent(0)) {
		out = append(out, fmt.Sprintf("%s %s", e.Type, e.NodeName))
	}
	return out
}

func wantTold(t *testing.T, m *Manager, want ...string) {
	t.Helper()
	if got := told(m); !slices.Equal(got, append([]string{}, want...)) {
		t.Errorf("the events are %q, want %q", got, want)
	}
}

// A minute after the leader's panel was started again, every server was said to
// have come online, though none had been away.
func TestWhatTheClusterKnowsIsNoEvent(t *testing.T) {
	m := soleLeader(t, "m2")
	m.events = NewEventBus()
	addTestNode(t, m.raft.GetFSM(), Node{ID: "a1", Name: "agent-1", Kind: KindAgent, Status: StatusOnline})
	m.onNodeStatusChange("a1", StatusOnline)
	m.onNodeStatusChange("gone", StatusOffline) // removed meanwhile
	wantTold(t, m)

	m.onNodeStatusChange("a1", StatusSuspect)
	m.onNodeStatusChange("a1", StatusOffline)
	m.onNodeStatusChange("a1", StatusOnline)
	wantTold(t, m, "node_suspect agent-1", "node_offline agent-1", "node_online agent-1")
	if s := m.raft.GetFSM().GetNode("a1").Status; s != StatusOnline {
		t.Errorf("and is recorded as %s", s)
	}
}

func TestARemovedServerAndANewAddressAreCalledWhatTheyAre(t *testing.T) {
	m := soleLeader(t, "m2")
	m.events = NewEventBus()
	addTestNode(t, m.raft.GetFSM(), Node{ID: "a1", Name: "agent-1", Kind: KindAgent, Status: StatusOnline})
	m.connPool = NewConnPool(nil)
	t.Cleanup(m.connPool.Close)
	if err := m.UpdateNodeAddress("a1", "192.0.2.9:3628", "192.0.2.9:3629"); err != nil {
		t.Fatal(err)
	}
	if err := m.RemoveNode("a1"); err != nil {
		t.Fatal(err)
	}
	wantTold(t, m, "node_address_updated agent-1", "node_left agent-1")
}

// An agent on the machine of the leader goes away with it. The next leader never
// heard it, and its monitor, which goes by the last ping, had no word on it:
// the agent stayed "online" in every record.
func TestAServerTheNewLeaderNeverHeardIsMarkedOffline(t *testing.T) {
	now := time.Now()
	m := silentManager(t, now)
	m.events = NewEventBus()
	addTestNode(t, m.raft.GetFSM(), Node{ID: "never", Name: "never", Kind: KindAgent, Status: StatusOnline})
	addTestNode(t, m.raft.GetFSM(), Node{ID: "there", Name: "there", Kind: KindAgent, Status: StatusOnline})
	status := func(id string) NodeStatus { return m.raft.GetFSM().GetNode(id).Status }

	heard(m, "there", now.Add(2*SilentAfter-time.Second))
	m.settleSilent(now.Add(2*SilentAfter - time.Second))
	if status("never") != StatusOnline {
		t.Error("marked before the monitor would mark one it knows")
	}
	m.settleSilent(now.Add(2 * SilentAfter))
	if status("never") != StatusOffline || status("there") != StatusOnline {
		t.Errorf("never heard: %s, heard: %s; want offline and online", status("never"), status("there"))
	}
	before := len(told(m))
	m.settleSilent(now.Add(3 * SilentAfter))
	if after := len(told(m)); after != before {
		t.Errorf("%d events more for the same silence", after-before)
	}
}
