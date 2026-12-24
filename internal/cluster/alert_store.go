package cluster

import (
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"net/url"
	"slices"

	"github.com/svrforum/SFPanel/internal/notify"
)

// The cluster's alert connection and what was sent over it (internal/notify),
// in the replicated config map under two keys, written with CmdSetConfig and
// CmdDeleteConfig only so that a manager of any version applies them. The
// connection holds the bot token, or a webhook's address, in plaintext, as a
// saved login's secrets are (install_logins.go): in every manager's Raft log
// and snapshots, which only root reads. No agent has either.
//
// Only the leader sends, so only the leader writes; the other managers' copies
// are what the settings page reads, and what each has at hand once it leads.
const (
	configKeyAlertConnection = "alerts/connection"
	configKeyAlertState      = "alerts/state"
)

// AlertConnection is the cluster's alert connection, from this manager's own
// replicated state; nil when there is none, and ErrNotInitialized on a node
// with no Raft. One that does not decode is an error, not nil, which would say
// that nobody connected one.
func (m *Manager) AlertConnection() (*notify.Connection, error) {
	c, err := m.storedAlertConnection()
	if err != nil || c.Kind == "" {
		return nil, err
	}
	return &c, nil
}

// storedAlertConnection is the connection as it is stored: without a Kind it
// is what a cut one left, or nothing at all.
func (m *Manager) storedAlertConnection() (notify.Connection, error) {
	fsm, err := m.taskFSM()
	if err != nil {
		return notify.Connection{}, err
	}
	v, ok := fsm.GetConfigValue(configKeyAlertConnection)
	if !ok {
		return notify.Connection{}, nil
	}
	c, err := notify.DecodeConnection(v)
	if err != nil {
		slog.Warn("unreadable alert connection in replicated state", "component", "cluster", "key", configKeyAlertConnection)
	}
	return c, err
}

// PutAlertConnection makes c the cluster's alert connection, new or changed
// (leader only). An unreadable one is replaced like any other.
func (m *Manager) PutAlertConnection(c notify.Connection) error {
	if !m.taskLeader() {
		return ErrNotLeader
	}
	m.alertMu.Lock()
	defer m.alertMu.Unlock()
	old, err := m.storedAlertConnection()
	if err != nil && !errors.Is(err, notify.ErrUnreadable) {
		return err
	}
	return m.putAlertValue(configKeyAlertConnection, c.Replacing(old))
}

// DeleteAlertConnection cuts the connection (leader only): its secret and what
// was sent over it leave the replicated state, and only when the cluster was
// first connected stays. The managers' Raft logs keep the old entries until
// they are compacted.
func (m *Manager) DeleteAlertConnection() error {
	if !m.taskLeader() {
		return ErrNotLeader
	}
	m.alertMu.Lock()
	defer m.alertMu.Unlock()
	old, err := m.storedAlertConnection()
	switch {
	case errors.Is(err, notify.ErrUnreadable):
		err = m.deleteTaskValue(configKeyAlertConnection)
	case err == nil && old.Kind != "":
		err = m.putAlertValue(configKeyAlertConnection, old.Cut())
	}
	if err != nil {
		return err
	}
	if _, ok := m.raft.GetFSM().GetConfigValue(configKeyAlertState); !ok {
		return nil
	}
	return m.deleteTaskValue(configKeyAlertState)
}

// AlertState is what was sent over the cluster's connection, from this
// manager's own replicated state. What is stored of the connection before it
// is not it.
func (m *Manager) AlertState() (notify.State, error) {
	c, err := m.storedAlertConnection()
	if err != nil || c.Kind == "" {
		return notify.State{}, err
	}
	v, _ := m.raft.GetFSM().GetConfigValue(configKeyAlertState)
	return notify.DecodeState(v, c), nil
}

// PutAlertState replaces what was sent (leader only). Every call is an entry
// in every manager's Raft log: for when something was sent or is over, or the
// reason of a failure changed, not for every look. A state of a connection
// that has been cut or replaced since is dropped.
func (m *Manager) PutAlertState(st notify.State) error {
	if !m.taskLeader() {
		return ErrNotLeader
	}
	m.alertMu.Lock()
	defer m.alertMu.Unlock()
	c, err := m.storedAlertConnection()
	if err != nil || !st.About(c) {
		return err
	}
	return m.putAlertValue(configKeyAlertState, st)
}

// UpdateAlertState changes what was sent (leader only), with nothing written
// in between. Without a connection there is nothing to change.
func (m *Manager) UpdateAlertState(change func(*notify.State)) error {
	if !m.taskLeader() {
		return ErrNotLeader
	}
	m.alertMu.Lock()
	defer m.alertMu.Unlock()
	st, err := m.AlertState()
	if err != nil || st.Connection == "" {
		return err
	}
	change(&st)
	return m.putAlertValue(configKeyAlertState, st)
}

func (m *Manager) putAlertValue(key string, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return m.putTaskValue(key, string(data))
}

// AlertSender is who is to send the cluster's alerts, the leader, or ""
// while there is none, and how many managers there are, most of which it takes
// to have one.
func (m *Manager) AlertSender() (id, name string, managers int) {
	if m.raft == nil {
		return "", "", 0
	}
	leader := m.raft.LeaderID()
	for _, n := range m.raft.GetFSM().GetState().Nodes {
		if !n.IsManager() {
			continue
		}
		managers++
		if n.ID == leader {
			id = n.ID
			if name = n.Name; name == "" {
				name = n.ID
			}
		}
	}
	return id, name, managers
}

// SeedAlertsFromDB gives a new cluster the alert connection of the panel it is
// made from, with what that has sent; of one that was cut, when it was first
// made (leader only). For that one moment: at a later boot the panel's row, if
// one is left, is older than the cluster's word, and would bring back a
// connection the operator has cut. The row stays: the caller drops it
// (notify.DropLocal) once the cluster is certain.
func (m *Manager) SeedAlertsFromDB(db *sql.DB) error {
	if db == nil {
		return nil
	}
	c, st, err := notify.StoredLocal(db)
	if err != nil || (c.Kind == "" && c.FirstAt.IsZero()) {
		return err
	}
	if err := m.PutAlertConnection(c); err != nil {
		return err
	}
	return m.PutAlertState(st.Moved("", m.nodeID, m.nodeName))
}

// KeepAlertsInDB leaves the cluster's alert connection to this server, which
// is about to be on its own, with what was sent about it; of one that was cut,
// when it was first made; the cluster having had none, the server has none
// either. panelURL is the address of its own panel, for the links, unless they
// lead to it already: the operator chose which of a server's addresses is the
// one to use.
func (m *Manager) KeepAlertsInDB(db *sql.DB, panelURL string) error {
	if db == nil {
		return nil
	}
	c, err := m.storedAlertConnection()
	if err != nil {
		return err
	}
	if c.Kind == "" {
		if err := notify.DropLocal(db); err != nil || c.FirstAt.IsZero() {
			return err
		}
		return notify.SaveLocal(db, c)
	}
	st, err := m.AlertState()
	if err != nil {
		return err
	}
	if c.BaseURL != "" && !m.servesAt(c.BaseURL) {
		c.BaseURL = panelURL
	}
	if err := notify.SaveLocal(db, c); err != nil {
		return err
	}
	return notify.SaveLocalState(db, st.Moved(m.nodeID, "", ""))
}

// servesAt reports whether address is on this server.
func (m *Manager) servesAt(address string) bool {
	u, err := url.Parse(address)
	if err != nil {
		return false
	}
	self := m.raft.GetFSM().GetNode(m.nodeID)
	return self != nil && slices.Contains(self.AllAddresses(), u.Hostname())
}
