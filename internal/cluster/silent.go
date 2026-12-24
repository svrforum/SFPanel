package cluster

import (
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"time"
)

// Which servers are off, as the leader judges it by their signals alone. The
// lists of servers say it (silent_since) and the alerts go by it, so that a
// page and a message never disagree. The statuses of the nodes are older, and
// call a healthy node offline while it moves to a new leader (GetNodes).

const (
	// SilentAfter is how long a node gives no sign before it counts as off.
	// A panel that is updated is gone for a minute and a half at the most.
	SilentAfter = 3 * time.Minute
	// heardWithin is how recent a sign is for the node to be there now: three
	// heartbeats.
	heardWithin = 3 * metricsStreamSendInterval

	// configKeySilenceAside holds the nodes whose silence the operator put
	// aside, {node id: when}. In replicated state, as the node itself cannot
	// be told, and another leader is not to bring it up again.
	configKeySilenceAside = "attention/offline"
)

// ErrNotSilent is a node whose silence cannot be put aside: it is heard, or
// nobody knows yet.
var ErrNotSilent = errors.New("the node is not silent")

// Signal is what the leader knows of a node by its signs.
type Signal struct {
	Heard bool // there was one just now
	// Silent is since when there has been none, once that is SilentAfter ago.
	// With neither, it is not known: the leader has only begun to listen, or
	// the last sign is a minute or two old.
	Silent time.Time
	// Aside: the operator put that aside.
	Aside bool
}

// Signals is what this manager knows of every node as the leader, nil while it
// is not: no other manager hears them.
//
// Silence is counted from the last sign or from when this manager began to
// lead, whichever is later. Before that the node spoke to another, and what
// this one remembers of it can be hours old.
func (m *Manager) Signals(now time.Time) map[string]Signal {
	since := m.listeningSince(now)
	if since.IsZero() {
		return nil
	}
	signs, aside := m.signs(), m.silenceAside()
	out := map[string]Signal{}
	for id, n := range m.raft.GetFSM().GetState().Nodes {
		switch {
		case id == m.nodeID:
			out[id] = Signal{Heard: true}
			continue
		case n.Status == StatusJoining:
			continue
		}
		last := signs[id]
		s := Signal{Heard: last.After(since) && now.Sub(last) < heardWithin}
		if last.Before(since) {
			last = since
		}
		if now.Sub(last) >= SilentAfter {
			s.Silent = last
			_, s.Aside = aside[id]
		}
		out[id] = s
	}
	return out
}

// listeningSince is when this manager began to lead, zero while it does not. By
// Raft's term, of which every leadership has its own: whoever asks once a
// minute does not see a leadership lost and won again in between.
func (m *Manager) listeningSince(now time.Time) time.Time {
	m.listenMu.Lock()
	defer m.listenMu.Unlock()
	if m.raft == nil || !m.raft.IsLeader() {
		m.listenTerm = 0
		return time.Time{}
	}
	if term := m.raft.raft.CurrentTerm(); term != m.listenTerm {
		m.listenTerm, m.listenSince = term, now
	}
	return m.listenSince
}

// signs is when each node last gave one. An agent that a manager's probe
// reaches is there, though its heartbeat goes to another manager than this one:
// a manager has only its own networks (reach.go).
func (m *Manager) signs() map[string]time.Time {
	out := m.heartbeat.GetLastSeen()
	reached := func(agents []string, at time.Time) {
		for _, id := range agents {
			if at.After(out[id]) {
				out[id] = at
			}
		}
	}
	pings := maps.Clone(out)
	for _, metrics := range m.heartbeat.GetAllMetrics() {
		reached(metrics.ReachableAgents, pings[metrics.NodeID])
	}
	if own := m.reach.Load(); own != nil {
		reached(reachedBy(own, own.At), own.At)
	}
	return out
}

// settleSilent marks nodes offline that the heartbeat monitor cannot (leader
// only). The monitor goes by the last ping this process had, so a node that
// went away together with the leader before this one, an agent on the same
// machine say, was never heard here and stayed "online" in every record for as
// long as it was gone. The monitor's own judgement takes twice SilentAfter:
// this waits for that, so that it only ever fills the gap.
func (m *Manager) settleSilent(now time.Time) {
	nodes := m.raft.GetFSM().GetState().Nodes
	for id, s := range m.Signals(now) {
		if s.Silent.IsZero() || now.Sub(s.Silent) < 2*SilentAfter {
			continue
		}
		if n := nodes[id]; n != nil && n.Status == StatusOnline {
			m.onNodeStatusChange(id, StatusOffline)
		}
	}
}

func (m *Manager) silenceAside() map[string]time.Time {
	aside := map[string]time.Time{}
	if m.raft == nil {
		return aside
	}
	v, ok := m.raft.GetFSM().GetConfigValue(configKeySilenceAside)
	if !ok {
		return aside
	}
	if err := json.Unmarshal([]byte(v), &aside); err != nil {
		slog.Warn("unreadable list of silences put aside in replicated state", "component", "cluster", "key", configKeySilenceAside, "error", err)
		return map[string]time.Time{}
	}
	return aside
}

// PutSilenceAside keeps the lists and the alerts from bringing up that a node is
// off, which it is on purpose, until it is heard again (leader only).
func (m *Manager) PutSilenceAside(nodeID string, now time.Time) error {
	if !m.taskLeader() {
		return ErrNotLeader
	}
	s, known := m.Signals(now)[nodeID]
	switch {
	case m.GetNode(nodeID) == nil:
		return ErrNodeNotFound
	case !known || s.Silent.IsZero():
		return ErrNotSilent
	}
	return m.changeSilenceAside(func(aside map[string]time.Time) { aside[nodeID] = now.UTC().Truncate(time.Second) })
}

// TakeSilenceBack undoes PutSilenceAside (leader only).
func (m *Manager) TakeSilenceBack(nodeID string) error {
	if !m.taskLeader() {
		return ErrNotLeader
	}
	return m.changeSilenceAside(func(aside map[string]time.Time) { delete(aside, nodeID) })
}

// dropSilencesHeard forgets what was put aside of the nodes that are heard
// again, and of those that have left the cluster: the next silence is another.
// On the leader's tick.
func (m *Manager) dropSilencesHeard(now time.Time) error {
	aside := m.silenceAside()
	if len(aside) == 0 {
		return nil
	}
	signals := m.Signals(now)
	if signals == nil {
		return nil
	}
	over := func(id string) bool {
		s, member := signals[id]
		return !member || s.Heard
	}
	n := 0
	for id := range aside {
		if over(id) {
			n++
		}
	}
	if n == 0 {
		return nil
	}
	return m.changeSilenceAside(func(aside map[string]time.Time) {
		maps.DeleteFunc(aside, func(id string, _ time.Time) bool { return over(id) })
	})
}

func (m *Manager) changeSilenceAside(change func(map[string]time.Time)) error {
	m.silenceMu.Lock()
	defer m.silenceMu.Unlock()
	aside := m.silenceAside()
	was := len(aside)
	change(aside)
	if len(aside) == 0 {
		if was == 0 {
			return nil
		}
		return m.deleteTaskValue(configKeySilenceAside)
	}
	data, err := json.Marshal(aside)
	if err != nil {
		return err
	}
	return m.putTaskValue(configKeySilenceAside, string(data))
}

// ListedNode is a node as the lists of servers answer with it.
type ListedNode struct {
	*Node
	// SilentSince is there while the leader counts the node as off, and
	// SilentDismissed when the operator put that aside.
	SilentSince     *time.Time `json:"silent_since,omitempty"`
	SilentDismissed bool       `json:"silent_dismissed,omitempty"`
}

// Listed adds to nodes what their signs say of them. On a manager that does not
// lead that is nothing.
func (m *Manager) Listed(nodes []*Node, now time.Time) []ListedNode {
	signals := m.Signals(now)
	var recorded map[string]*Node
	if m.raft != nil {
		recorded = m.raft.GetFSM().GetState().Nodes
	}
	out := make([]ListedNode, len(nodes))
	for i, n := range nodes {
		out[i].Node = n
		s, known := signals[n.ID], recorded[n.ID]
		switch {
		case !s.Silent.IsZero():
			since := s.Silent.UTC()
			out[i].SilentSince, out[i].SilentDismissed = &since, s.Aside
		case !s.Heard && known != nil && known.Status != "":
			// This manager cannot tell: it has led for a few seconds, or does
			// not lead. GetNodes calls every such server offline; what the
			// leader before wrote down is nearer the truth.
			as := *n
			as.Status = known.Status
			out[i].Node = &as
		}
	}
	return out
}
