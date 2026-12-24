package cluster

import (
	"net"
	"slices"
	"time"
)

// NodeRole defines the Raft role of a node.
type NodeRole string

const (
	RoleVoter    NodeRole = "voter"
	RoleNonVoter NodeRole = "nonvoter"
)

// NodeKind is what a node is to the cluster: a manager runs Raft and the
// panel, an agent runs only the node-local handlers (2026-10-19 manager/agent
// design). Empty is a manager — every node written before agents existed was
// one.
type NodeKind string

const (
	KindManager NodeKind = "manager"
	KindAgent   NodeKind = "agent"
)

// NodeStatus tracks the health state of a node.
type NodeStatus string

const (
	StatusOnline  NodeStatus = "online"
	StatusSuspect NodeStatus = "suspect"
	StatusOffline NodeStatus = "offline"
	StatusJoining NodeStatus = "joining"
)

// Node represents a cluster member.
type Node struct {
	ID          string            `json:"id"`
	Name        string            `json:"name"`
	APIAddress  string            `json:"api_address"`
	GRPCAddress string            `json:"grpc_address"`
	Addresses   []string          `json:"addresses,omitempty"` // every IP it is reached at; see AllAddresses
	Role        NodeRole          `json:"role"`
	Kind        NodeKind          `json:"kind,omitempty"`
	Status      NodeStatus        `json:"status"`
	Labels      map[string]string `json:"labels,omitempty"`
	JoinedAt    time.Time         `json:"joined_at"`
	LastSeen    time.Time         `json:"last_seen"`
}

// IsManager reports whether n is a manager. A record from before Kind
// existed carries none and is one.
func (n *Node) IsManager() bool { return n.Kind == "" || n.Kind == KindManager }

// AllAddresses returns every IP the node can be reached at (LAN, Tailscale):
// the host of its gRPC address first, then the rest of its recorded
// Addresses; a record from before the field has only the first. The gRPC
// host leads even while Addresses still starts where the node moved from —
// verifySelfAddress and UpdateNodeAddress change only the gRPC address —
// until the leader's next tick rewrites the list. The slice is the caller's
// own; the FSM's record shares nothing with it.
func (n *Node) AllAddresses() []string {
	var out []string
	if host, _, err := net.SplitHostPort(n.GRPCAddress); err == nil && host != "" {
		if ip := net.ParseIP(host); ip != nil {
			host = ip.String()
		}
		out = append(out, host)
	}
	for _, a := range n.Addresses {
		if !slices.Contains(out, a) {
			out = append(out, a)
		}
	}
	return out
}

// AgentAt is the node of nodes that is no manager and holds ip, if there is
// one: how an agent install finds the agent its install.sh registered, by
// the address the join token was bound to. Node addresses are unique, so
// there is at most one.
func AgentAt(nodes []Node, ip net.IP) (Node, bool) {
	if ip == nil {
		return Node{}, false
	}
	for _, n := range nodes {
		if n.IsManager() {
			continue
		}
		for _, a := range n.AllAddresses() {
			if p := net.ParseIP(a); p != nil && p.Equal(ip) {
				return n, true
			}
		}
	}
	return Node{}, false
}

// ClusterState holds the full cluster state managed by Raft FSM.
type ClusterState struct {
	Name     string                   `json:"name"`
	Nodes    map[string]*Node         `json:"nodes"`
	Config   map[string]string        `json:"config"`
	Accounts map[string]*AdminAccount `json:"accounts,omitempty"`
	// RecoveryCodes maps username -> list of 2FA recovery-code hashes (unused
	// codes only; consumed ones are removed). Kept separate from AdminAccount
	// so a password/TOTP update doesn't clobber it.
	RecoveryCodes map[string][]string `json:"recovery_codes,omitempty"`
}

// JoinToken is a time-limited, single-use token for node joining.
type JoinToken struct {
	Token     string    `json:"token"`
	ExpiresAt time.Time `json:"expires_at"`
	Used      bool      `json:"used"`
	CreatedBy string    `json:"created_by"`
	// Kind is the kind of node the token admits. It stays on the leader that
	// minted it; the token string does not carry it.
	Kind NodeKind `json:"kind,omitempty"`
	// NodeID and IP bind the token to one node: it admits that node ID only,
	// with its addresses on that IP (CreateBoundJoinToken, admits). Empty,
	// the token is bound to nothing — as it is on a leader from before them,
	// which drops both when it loads the token.
	NodeID string `json:"node_id,omitempty"`
	IP     string `json:"ip,omitempty"`
}

// EffectiveKind is the kind a token was minted for; tokens saved before
// kinds existed carry none and were all manager tokens.
func (jt *JoinToken) EffectiveKind() NodeKind {
	if jt.Kind == "" {
		return KindManager
	}
	return jt.Kind
}

// NodeMetrics holds the latest metrics from a heartbeat.
type NodeMetrics struct {
	NodeID         string  `json:"node_id"`
	CPUPercent     float64 `json:"cpu_percent"`
	MemoryPercent  float64 `json:"memory_percent"`
	DiskPercent    float64 `json:"disk_percent"`
	ContainerCount int     `json:"container_count"`
	UptimeSeconds  int64   `json:"uptime_seconds"`
	Version        string  `json:"version"`
	Timestamp      int64   `json:"timestamp"`
	// Capabilities the node reported on its heartbeat (CapProxySecret).
	Capabilities []string `json:"capabilities,omitempty"`
	// What a rotation goes by, kept for its steps and its status and not
	// shown with the metrics: the JWT generation a manager runs (nil: not
	// reported — a release from before rotations), the CAs the node says it
	// trusts, the CA behind the certificate its heartbeat connection
	// presented, which the leader saw itself, and the newest generation of
	// the managers' internal proxy secret a manager accepts (nil: not
	// reported).
	JWTGeneration   *int64   `json:"-"`
	CATrustPins     []string `json:"-"`
	CertCAPin       string   `json:"-"`
	ProxyGeneration *int64   `json:"-"`
	// Every IP the node reported it can be reached at (selfAddresses), which
	// the leader writes into its node record (syncNodeAddresses); nil from an
	// agent or an older manager.
	Addresses []string `json:"-"`
	// The agents a manager's fresh probe reached (reachableAgents), which the
	// leader weighs when it hands its role over (MaybePreferLeader). nil is
	// unknown: an agent, an older manager, a stale probe — or, on the wire,
	// one that reached none, which never decides a hand-over either way.
	ReachableAgents []string `json:"-"`
}

// ClusterOverview aggregates metrics from all nodes.
type ClusterOverview struct {
	Name      string         `json:"name"`
	NodeCount int            `json:"node_count"`
	LeaderID  string         `json:"leader_id"`
	Nodes     []*Node        `json:"nodes"`
	Metrics   []*NodeMetrics `json:"metrics,omitempty"`
	// Updating is the release this manager is bringing the cluster to now, ""
	// while it is not.
	Updating string `json:"updating,omitempty"`
}

// Default ports and timeouts.
//
// DefaultGRPCPort is informational — config.go is the authoritative source
// for the default (3629), and `Load()` in that package fills the field on
// fresh configs. Raft transport binds to GRPCPort+1.
const (
	DefaultGRPCPort          = 3629
	DefaultHeartbeatInterval = 60 * time.Second
	DefaultHeartbeatTimeout  = 180 * time.Second
	// metricsStreamSendInterval is how often a follower pushes its metrics to
	// the leader over the gRPC Heartbeat stream (StartLocalMetrics). The leader
	// closes a Heartbeat stream idle for metricsStreamIdleTimeout, resetting
	// that timer on each ping RECEIVED while the follower sends on its own fixed
	// schedule — so the timeout MUST stay a comfortable multiple of the send
	// interval. When they were equal (both 30s) any positive latency jitter let
	// the idle timer fire just before the next ping arrived, killing the stream
	// and producing an endless reconnect/EOF loop (~1/min per follower). These
	// two are kept coupled here so they can't silently drift back into a race.
	metricsStreamSendInterval = 30 * time.Second
	metricsStreamIdleTimeout  = 3 * metricsStreamSendInterval
	// leaderFollowCheck is how often a follower looks for a new leader to
	// stream to between sends (StartLocalMetrics).
	leaderFollowCheck = time.Second
	// HTTP/2 keepalive on the cluster gRPC connections: a connection killed
	// while the process couldn't observe it (an unclean peer death, a
	// NAT/conntrack entry expiring on an idle path) otherwise stays "open" to
	// the sender until the kernel's own retransmit timeout gives up. The
	// pings fail such a connection in bounded time so the redial path in
	// StartLocalMetrics (send error → closeStream → dial next tick) runs.
	// Same reasoning the WS handler already applies
	// (internal/feature/websocket/handler.go).
	//
	// This is defence in depth, NOT the fix for the heartbeat wedge that
	// prompted it — that one was an unread pong stream filling the HTTP/2
	// flow-control window, which PING frames sail straight past because they
	// are not flow controlled and the transport ACKs them regardless of what
	// the application is doing. See the drain goroutine in StartLocalMetrics.
	//
	// clusterKeepaliveTime is the idle interval before a ping; the peer must
	// ack within clusterKeepaliveTimeout or the transport fails the
	// connection. Detection therefore takes at most Time+Timeout (30s) — well
	// inside DefaultHeartbeatTimeout, so such a connection no longer costs a
	// node its membership. clusterKeepaliveMinTime is the server's tolerance
	// for client ping frequency and MUST stay <= clusterKeepaliveTime, or the
	// server answers pings with GOAWAY/ENHANCE_YOUR_CALM and kills the very
	// connection keepalive exists to preserve.
	clusterKeepaliveTime    = 20 * time.Second
	clusterKeepaliveTimeout = 10 * time.Second
	clusterKeepaliveMinTime = 10 * time.Second

	DefaultTokenTTL = 24 * time.Hour
	// MaxTokenTTL caps user-requested join token lifetimes. A join token is
	// a bearer credential that grants membership in the cluster; an unbounded
	// TTL means a leaked token from a year ago is still usable. 30 days
	// covers any reasonable operator workflow without leaving long-lived
	// credentials lying around indefinitely.
	MaxTokenTTL    = 30 * 24 * time.Hour
	DefaultCertDir = "/etc/sfpanel/cluster"
	MaxNodes       = 32
)
