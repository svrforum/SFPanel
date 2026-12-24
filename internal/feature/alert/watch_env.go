package alert

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"time"

	"github.com/svrforum/SFPanel/internal/cluster"
	"github.com/svrforum/SFPanel/internal/notify"
)

// attentionPath is what every server is asked, as Home asks it.
const attentionPath = "/api/v1/system/attention"

// saidAloneKey is where a manager that has lost the others keeps that it said
// so. In its own database: the cluster's state cannot be written then.
const saidAloneKey = "alerts_said_alone"

// panelEnv is the watch's panel: the cluster manager while there is one, or
// this server on its own.
type panelEnv struct {
	db     *sql.DB
	getMgr func() *cluster.Manager
	stand  func() (connectionStore, place)
	report func(ctx context.Context) notify.Report
}

// NewWatch returns the watch over the connection h serves, and has h count what
// needs the operator by it. report is this server's own answer to
// GET /system/attention: a panel on its own has no key to ask itself over HTTP
// with.
func NewWatch(db *sql.DB, getMgr func() *cluster.Manager, h *ConnectionHandler, report func(ctx context.Context) notify.Report) *Watch {
	w := &Watch{env: &panelEnv{db: db, getMgr: getMgr, stand: h.where, report: report}, send: deliver, now: time.Now}
	h.Problems = w.Problems
	return w
}

func (e *panelEnv) Stand() (connectionStore, place) { return e.stand() }

func (e *panelEnv) ID() string {
	if m := e.getMgr(); m != nil {
		return m.LocalNodeID()
	}
	return ""
}

func (e *panelEnv) Leads() bool {
	m := e.getMgr()
	return m == nil || m.GetRaft().VerifyLeader(2*time.Second) == nil
}

func (e *panelEnv) Leaderless() bool {
	m := e.getMgr()
	return m != nil && m.GetRaft() != nil && !m.IsLeader() && m.GetRaft().LeaderID() == ""
}

func (e *panelEnv) Name() string {
	if m := e.getMgr(); m != nil {
		if n := m.GetNode(m.LocalNodeID()); n != nil && n.Name != "" {
			return n.Name
		}
	}
	host, _ := os.Hostname()
	return host
}

func (e *panelEnv) Servers(now time.Time) []watched {
	m := e.getMgr()
	if m == nil {
		return []watched{{Server: notify.Server{Heard: true}}}
	}
	signals := m.Signals(now)
	var out []watched
	for _, n := range m.GetNodes() {
		s, known := signals[n.ID]
		if !known {
			continue // it is joining, or this manager leads no longer
		}
		name := n.Name
		if name == "" {
			name = n.ID
		}
		w := watched{Server: notify.Server{ID: n.ID, Name: name, Heard: s.Heard, Aside: s.Aside}, Hosts: n.AllAddresses()}
		if !s.Silent.IsZero() {
			w.Silent = &s.Silent
		}
		out = append(out, w)
	}
	return out
}

func (e *panelEnv) Ask(ctx context.Context, id string) (*notify.Report, bool, error) {
	m := e.getMgr()
	if m == nil || id == m.LocalNodeID() {
		rep := e.report(ctx)
		return &rep, false, nil
	}
	status, body, err := m.ProxyToNode(ctx, id, http.MethodGet, attentionPath, nil, "")
	switch {
	case err != nil:
		return nil, false, err
	case status == http.StatusNotFound:
		return nil, true, nil
	case status != http.StatusOK:
		return nil, false, fmt.Errorf("the server answered %d", status)
	}
	var out struct {
		Success bool           `json:"success"`
		Data    *notify.Report `json:"data"`
	}
	if err := json.Unmarshal(body, &out); err != nil || !out.Success || out.Data == nil {
		return nil, false, errors.New("the server's answer is not a report")
	}
	return out.Data, false, nil
}

func (e *panelEnv) SaidAlone() bool {
	var v string
	return e.db.QueryRow(`SELECT value FROM settings WHERE key = ?`, saidAloneKey).Scan(&v) == nil
}

func (e *panelEnv) SetSaidAlone(said bool) error {
	if !said {
		_, err := e.db.Exec(`DELETE FROM settings WHERE key = ?`, saidAloneKey)
		return err
	}
	_, err := e.db.Exec(`INSERT INTO settings (key, value) VALUES (?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`,
		saidAloneKey, time.Now().UTC().Format(time.RFC3339))
	return err
}
