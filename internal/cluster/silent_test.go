package cluster

import (
	"errors"
	"testing"
	"time"
)

// silentManager leads, from now on, a cluster of itself, a manager m2 and an
// agent a1, none of which it has heard.
func silentManager(t *testing.T, now time.Time) *Manager {
	t.Helper()
	m := probeManager(t, Node{ID: "a1"})
	for _, id := range []string{"m1", "m2"} {
		if err := m.raft.Apply(Command{Type: CmdAddNode, Value: mustJSON(Node{ID: id, Kind: KindManager})}, 5*time.Second); err != nil {
			t.Fatal(err)
		}
	}
	m.Signals(now)
	return m
}

func heard(m *Manager, id string, at time.Time) { m.heartbeat.lastSeen[id] = at }

func TestANewLeaderDoesNotCallEveryServerOffline(t *testing.T) {
	now := time.Now()
	m := silentManager(t, now)
	// What it remembers of m2 is from when it led before.
	heard(m, "m2", now.Add(-5*time.Hour))
	for _, after := range []time.Duration{0, time.Minute, SilentAfter - time.Second} {
		for id, s := range m.Signals(now.Add(after)) {
			if id != "m1" && (s.Heard || !s.Silent.IsZero()) {
				t.Errorf("%v into its leadership it says of %s: %+v, want that it does not know", after, id, s)
			}
		}
	}
	for _, id := range []string{"m2", "a1"} {
		if s := m.Signals(now.Add(SilentAfter))[id]; !s.Silent.Equal(now) {
			t.Errorf("%s has given no sign since this leader began: %+v, want silent since then", id, s)
		}
	}
	// Leadership lost and won again between two looks is another term.
	m.listenTerm = 1 << 40
	if s := m.Signals(now.Add(time.Hour))["m2"]; !s.Silent.IsZero() {
		t.Errorf("a second leadership counts on from the first: %+v", s)
	}
}

func TestSignals_ByTheLastSign(t *testing.T) {
	now := time.Now()
	m := silentManager(t, now.Add(-time.Hour))
	for _, tc := range []struct {
		ago    time.Duration
		heard  bool
		silent bool
	}{{0, true, false}, {89 * time.Second, true, false}, {91 * time.Second, false, false}, {SilentAfter - time.Second, false, false}, {SilentAfter, false, true}, {40 * time.Minute, false, true}} {
		last := now.Add(-tc.ago)
		heard(m, "m2", last)
		s := m.Signals(now)["m2"]
		if s.Heard != tc.heard || !s.Silent.IsZero() != tc.silent || tc.silent && !s.Silent.Equal(last) {
			t.Errorf("last heard %v ago: %+v, want heard %v, silent %v since then", tc.ago, s, tc.heard, tc.silent)
		}
	}
	if s := m.Signals(now)["m1"]; !s.Heard {
		t.Error("the leader does not hear itself")
	}
}

// An agent on a network that only another manager is on sends this leader no
// heartbeat, and is there all the same.
func TestSignals_AnAgentAnotherManagerReachesIsThere(t *testing.T) {
	now := time.Now()
	m := silentManager(t, now.Add(-time.Hour))
	if s := m.Signals(now)["a1"]; s.Silent.IsZero() {
		t.Fatalf("nobody has seen it: %+v", s)
	}
	m.heartbeat.metrics["m2"] = &NodeMetrics{NodeID: "m2", ReachableAgents: []string{"a1"}}
	heard(m, "m2", now.Add(-20*time.Second))
	if s := m.Signals(now)["a1"]; !s.Heard {
		t.Errorf("m2 reached it twenty seconds ago: %+v", s)
	}
	// What a manager said that is itself long gone is as old as its last word.
	heard(m, "m2", now.Add(-20*time.Minute))
	if s := m.Signals(now)["a1"]; s.Heard || !s.Silent.Equal(now.Add(-20*time.Minute)) {
		t.Errorf("the word of a manager that is off since twenty minutes: %+v", s)
	}
	m.reach.Store(&reachResult{Agents: map[string]bool{"a1": true}, At: now.Add(-time.Minute)})
	if s := m.Signals(now)["a1"]; !s.Heard {
		t.Errorf("this leader's own probe reached it a minute ago: %+v", s)
	}
	m.reach.Store(&reachResult{Agents: map[string]bool{"a1": false}, At: now})
	if s := m.Signals(now)["a1"]; s.Heard {
		t.Errorf("a probe that did not reach it counts as a sign: %+v", s)
	}
}

func TestOnlyTheLeaderJudgesSilence(t *testing.T) {
	nodes, _ := inmemRaft(t, "m1", "m2")
	m := &Manager{raft: nodes[1], nodeID: "m2", heartbeat: NewHeartbeatManager(time.Second, time.Minute)}
	if got := m.Signals(time.Now()); got != nil {
		t.Errorf("a manager that does not lead says %+v", got)
	}
	if err := m.PutSilenceAside("m1", time.Now()); !errors.Is(err, ErrNotLeader) {
		t.Errorf("PutSilenceAside: %v, want ErrNotLeader", err)
	}
	if got := m.Listed([]*Node{{ID: "m1"}}, time.Now()); len(got) != 1 || got[0].SilentSince != nil {
		t.Errorf("Listed: %+v", got)
	}
}

// For the seconds after every change of leader, an update's included, the lists
// called each server offline that had not reported to the new one yet.
func TestTheListsSayWhatWasLastKnownUntilTheLeaderCanTell(t *testing.T) {
	now := time.Now()
	m := silentManager(t, now)
	for id, status := range map[string]NodeStatus{"m2": StatusOnline, "a1": StatusOffline} {
		if err := m.raft.Apply(Command{Type: CmdUpdateNode, Value: mustJSON(Node{ID: id, Status: status})}, 5*time.Second); err != nil {
			t.Fatal(err)
		}
	}
	listed := func(now time.Time) map[string]ListedNode {
		out := map[string]ListedNode{}
		for _, n := range m.Listed(m.GetNodes(), now) {
			out[n.ID] = n
		}
		return out
	}
	if got := listed(now); got["m2"].Status != StatusOnline || got["a1"].Status != StatusOffline {
		t.Errorf("just begun: m2 %s, a1 %s; want online and offline, as recorded", got["m2"].Status, got["a1"].Status)
	}
	// Its own word, once it has one.
	heard(m, "a1", now.Add(time.Second))
	if got := listed(now.Add(2 * time.Second)); got["a1"].Status != StatusOnline {
		t.Errorf("heard a second ago, a1 is listed %s", got["a1"].Status)
	}
	if got := listed(now.Add(SilentAfter)); got["m2"].SilentSince == nil {
		t.Error("never heard, and not said to be off after three minutes")
	}
}

func TestASilencePutAsideStaysSoUntilTheServerIsHeard(t *testing.T) {
	begin := time.Now().Add(-time.Hour).Truncate(time.Second)
	m := silentManager(t, begin)
	now := begin.Add(30 * time.Minute)
	heard(m, "m2", now)

	for id, want := range map[string]error{"m2": ErrNotSilent, "m1": ErrNotSilent, "nobody": ErrNodeNotFound} {
		if err := m.PutSilenceAside(id, now); !errors.Is(err, want) {
			t.Errorf("putting %s aside: %v, want %v", id, err, want)
		}
	}
	if err := m.PutSilenceAside("a1", now); err != nil {
		t.Fatal(err)
	}
	listed := func(now time.Time) ListedNode { return m.Listed([]*Node{{ID: "a1"}}, now)[0] }
	if n := listed(now); n.SilentSince == nil || !n.SilentSince.Equal(begin) || !n.SilentDismissed {
		t.Fatalf("it is listed as %+v, want off since the beginning and put aside", n)
	}
	// Another leader reads the same.
	m.listenTerm = 0
	m.Signals(now)
	if n := listed(now.Add(SilentAfter)); !n.SilentDismissed {
		t.Error("under a new leader it is back")
	}
	if err := m.dropSilencesHeard(now.Add(SilentAfter)); err != nil || len(m.silenceAside()) != 1 {
		t.Fatalf("nothing was heard of it, and it is forgotten: %v", err)
	}

	back := now.Add(10 * time.Minute)
	heard(m, "a1", back)
	if err := m.dropSilencesHeard(back.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if n := listed(back.Add(SilentAfter)); n.SilentSince == nil || n.SilentDismissed {
		t.Errorf("heard again and lost again: %+v, want off and not put aside", n)
	}

	// And taken back by hand.
	if err := m.PutSilenceAside("a1", back.Add(SilentAfter)); err != nil {
		t.Fatal(err)
	}
	if err := m.TakeSilenceBack("a1"); err != nil || listed(back.Add(SilentAfter)).SilentDismissed {
		t.Errorf("taken back: %v, and still put aside", err)
	}
}

// The lists of servers are asked for when somebody opens a page. What the
// leader says then goes back to when it began to lead, not to the first
// question.
func TestTheLeaderListensBeforeAnybodyAsks(t *testing.T) {
	was := leaderTick
	leaderTick = 20 * time.Millisecond
	t.Cleanup(func() { leaderTick = was })
	m, _, _, _ := realLeader(t)
	waitFor(t, "the leader's tick", func() bool {
		m.listenMu.Lock()
		defer m.listenMu.Unlock()
		return !m.listenSince.IsZero()
	})
}
