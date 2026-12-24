package cluster

import (
	"context"
	"crypto/sha256"
	"crypto/x509"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/hashicorp/raft"
	pb "github.com/svrforum/SFPanel/internal/cluster/proto"
	"github.com/svrforum/SFPanel/internal/common/safe"
	"github.com/svrforum/SFPanel/internal/config"
	"google.golang.org/protobuf/proto"
)

// Replicated FSM config keys for the cluster CA. The CA private key is stored
// alongside jwt_secret in the FSM Config map (never dumped wholesale; read only
// by key) so any node that becomes leader can materialize it and sign joining
// nodes' certs — fixing the single-homed-CA join failure (issue #5).
const (
	configKeyCACert = "cluster_ca_cert"
	configKeyCAKey  = "cluster_ca_key"
)

// Manager is the central coordinator for all cluster operations.
type Manager struct {
	config    *config.ClusterConfig
	raft      *RaftNode
	tls       *TLSManager
	tokens    *TokenManager
	heartbeat *HeartbeatManager
	events    *EventBus
	connPool  *ConnPool
	nodeID    string
	nodeName  string
	version   string

	// promoteAttempts records the last attempted ConfirmJoin per node so
	// PromoteOnHeartbeatIfPending can rate-limit. Guarded by promoteMu.
	promoteMu       sync.Mutex
	promoteAttempts map[string]time.Time

	// registerAgentMu runs agent registrations one at a time: the agent cap
	// and the name and address checks hold only if no other registration
	// commits between them and the write (HandleRegisterAgent).
	registerAgentMu sync.Mutex
	// panelCAChangedAt is when each node's reported panel CA last changed on
	// this leader (SetReportedPanelCA).
	panelCAReportMu  sync.Mutex
	panelCAChangedAt map[string]time.Time
	// toldRemoved is when this leader told each removed node so, for a
	// disband waiting until its agents know (RemoveAgentsForDisband).
	toldMu      sync.Mutex
	toldRemoved map[string]time.Time
	// skewWarned is when this node last warned of each node's clock
	// (noteClockSkew).
	skewMu     sync.Mutex
	skewWarned map[string]time.Time

	// proxySecretCache caches the sha256(CA cert) derivation. Derived once
	// per process. A CA rotation rewrites ca.crt, which changes the derived
	// value from the next start — harmless once the replicated secret has
	// taken over (ProxyRotationSettled, which a CA rotation waits for).
	proxySecretMu    sync.RWMutex
	proxySecretCache string

	// roleCertDone is set once EnsureRoleCert has succeeded; watchLeader
	// stops trying after that.
	roleCertDone atomic.Bool
	// addressCertWaiting is set while EnsureAddressCert has a reissue
	// waiting for a CA rotation to finish, so that is logged once, not on
	// every tick.
	addressCertWaiting atomic.Bool

	// updatingTo is the release a cluster update led from here is at: see
	// SetUpdating.
	updatingTo atomic.Value
	// listenMu guards since when, and in which of Raft's terms, this manager
	// has led (listeningSince). silenceMu makes the changes to the silences
	// put aside one at a time.
	listenMu    sync.Mutex
	listenTerm  uint64
	listenSince time.Time
	silenceMu   sync.Mutex

	// Internal proxy secrets as last applied (ApplyProxySecrets) — the
	// replicated one among them, if any, and the floor file's contents — and
	// which replicated secret this node, as leader, first saw and when
	// (MaybeRotateProxySecret).
	appliedSecretsMu  sync.Mutex
	appliedSign       string
	appliedAccept     []string
	appliedReplicated string
	floorLoaded       bool
	floor             proxySecretFloor
	proxySecretSeen   string
	proxySecretSeenAt time.Time
	// appliedProxyGen is the generation of the managers' secret this node
	// accepts (ApplyProxySecrets), read by the heartbeat without the lock.
	appliedProxyGen atomic.Int64
	// proxyRotateMu runs the leader's re-rotation writes one at a time — a
	// start, the steps of the watchLeader tick (proxy_rotation.go) — and
	// guards proxyWaiting, whom the re-rotation last said it waits for.
	proxyRotateMu sync.Mutex
	proxyWaiting  string

	// The cluster JWT key as this manager runs it (jwt_rotation.go). jwtMu
	// orders the applies and guards jwtApply; whether an applier is wired and
	// the generation this node runs are read without it — by the heartbeat,
	// while an apply that ends sessions holds it. jwtRotateMu runs the
	// leader's rotations one at a time.
	jwtMu         sync.Mutex
	jwtApply      func(JWTKey) error
	jwtApplierSet atomic.Bool
	jwtRunning    atomic.Int64
	jwtRotateMu   sync.Mutex

	// The cluster CA as this manager follows a rotation of it (ca_apply.go).
	// caApplyMu runs ApplyClusterCA one call at a time — the FSM's callbacks
	// come in goroutines of their own, in no order — and ensureCAKey's write
	// with it; it guards the floor, the seq of the last record applied as
	// caRotationFloorFile keeps it, and the last reason given for applying
	// nothing (noteCAApply).
	caApplyMu     sync.Mutex
	caFloorLoaded bool
	caFloorSeq    uint64
	caApplyNote   string
	// caRotateMu runs the leader's CA rotation writes one at a time — a
	// start, a stop, the steps of the watchLeader tick (ca_rotation_leader.go)
	// — and guards caWaiting, whom the rotation last said it waits for.
	caRotateMu sync.Mutex
	caWaiting  string
	// renewMu runs agents' certificate renewals one at a time and guards
	// renewedAt, when this leader last renewed each agent's certificate
	// (HandleRenewCertificate).
	renewMu   sync.Mutex
	renewedAt map[string]time.Time
	// agentKeyRotateMu orders an agent key rotation's start and its steps
	// (agent_key_rotation.go), and the removal of an agent's keys.
	agentKeyRotateMu sync.Mutex
	// hbReconnect asks the heartbeat for a new connection
	// (reconnectHeartbeat): one signal waits, and a second is the same one.
	hbReconnect chan struct{}
	// listIfaceAddrs lists this host's interface addresses for selfAddresses;
	// NewManager sets localIfaceAddrs. A field, not a package variable, so a
	// test running two managers in one process gives each its own host.
	listIfaceAddrs func() ([]IfaceAddr, error)
	// nodeAddrChangedAt is when each node's addresses last changed on this
	// leader (SetNodeAddresses); nodeAddrMu guards it and orders the check
	// against the write.
	nodeAddrMu        sync.Mutex
	nodeAddrChangedAt map[string]time.Time
	// reach is this manager's last probe of the agents (probeAgents), and
	// reachDial how it dials one; nil is a TCP connect with reachDialTimeout.
	// reachWG is the probe goroutine, which shutdown waits for, and
	// reachSetForTest whether SetReachForTest has waited out its first probe.
	reach           atomic.Pointer[reachResult]
	reachDial       func(ctx context.Context, network, addr string) (net.Conn, error)
	reachWG         sync.WaitGroup
	reachSetForTest atomic.Bool
	// preferMu guards when this manager last became leader, its own last
	// automatic hand-over, and what holds the leader role where it is
	// (MaybePreferLeader).
	preferMu       sync.Mutex
	leaderSince    time.Time
	lastTransfer   time.Time
	leadershipHold func() string
	// taskMu orders the task store's checks against its writes on this
	// leader: a task's name against another being saved, a pruning against a
	// revision being written. taskRevWritten is when this leader last wrote
	// or reused each revision, which a pruning leaves alone for a while
	// (tasks_store.go).
	taskMu         sync.Mutex
	taskRevWritten map[string]time.Time
	// installLoginMu orders the saved logins' checks against their writes on
	// this leader: a name against another login being saved, the last free
	// place against two creates (install_logins.go).
	installLoginMu sync.Mutex
	// alertMu orders what this leader reads, changes and writes back of the
	// alert connection and of what was sent over it (alert_store.go).
	alertMu sync.Mutex
}

// SetVersion sets the panel version for heartbeat reporting.
func (m *Manager) SetVersion(v string) { m.version = v }

// NewManager creates a Manager but does not start any services.
//
// Join tokens persist under cfg.DataDir so a leader restart doesn't silently
// invalidate every operator-issued invite. If persistence fails (disk full,
// bad permissions) we fall back to a memory-only manager and log a warning —
// degraded but functional, matching the prior behavior.
func NewManager(cfg *config.ClusterConfig) *Manager {
	tlsMgr := NewTLSManager(cfg.CertDir)

	var tokens *TokenManager
	if cfg.DataDir != "" {
		tokenPath := filepath.Join(cfg.DataDir, "tokens.json")
		if pt, err := NewPersistedTokenManager(tokenPath); err == nil {
			tokens = pt
		} else {
			slog.Warn("falling back to memory-only join tokens",
				"component", "cluster", "path", tokenPath, "error", err)
			tokens = NewTokenManager()
		}
	} else {
		tokens = NewTokenManager()
	}

	return &Manager{
		config:    cfg,
		tls:       tlsMgr,
		tokens:    tokens,
		heartbeat: NewHeartbeatManager(DefaultHeartbeatInterval, DefaultHeartbeatTimeout),
		events:    NewEventBus(),
		connPool:  NewConnPool(tlsMgr),
		nodeID:    cfg.NodeID,
		nodeName:  cfg.NodeName,

		hbReconnect: make(chan struct{}, 1),

		listIfaceAddrs: localIfaceAddrs,
	}
}

// maxSelfAddresses caps how many addresses a manager registers for itself.
const maxSelfAddresses = 8

// selfAddresses is every IP this manager can be reached at, once each and at
// most maxSelfAddresses: first the address it advertises
// (cluster.advertise_address, or else the host of its recorded gRPC
// address), then its Tailscale addresses, so a server reachable only over
// Tailscale can still reach a manager that advertises its LAN address.
// Interfaces that cannot be listed leave the advertise address alone.
func (m *Manager) selfAddresses() []string {
	var out []string
	add := func(a string) {
		if ip := net.ParseIP(a); ip != nil {
			a = ip.String()
		}
		if a != "" && len(out) < maxSelfAddresses && !slices.Contains(out, a) {
			out = append(out, a)
		}
	}

	advertise := m.config.AdvertiseAddress
	if advertise == "" && m.raft != nil {
		if n := m.raft.GetFSM().GetNode(m.nodeID); n != nil {
			advertise, _, _ = net.SplitHostPort(n.GRPCAddress)
		}
	}
	add(advertise)

	list := m.listIfaceAddrs
	if list == nil {
		list = localIfaceAddrs
	}
	ifaces, err := list()
	if err != nil {
		slog.Warn("cannot list interfaces for this manager's Tailscale addresses",
			"component", "cluster", "error", err)
	}
	for _, a := range TailscaleAddresses(ifaces) {
		add(a)
	}
	return out
}

// MergeAddresses lists every address in lists once, in the order first seen:
// an IP in its canonical form, whatever form it came in, so two spellings of
// one address count once, and a host name as it is. Empty entries are
// dropped.
func MergeAddresses(lists ...[]string) []string {
	var out []string
	for _, list := range lists {
		for _, a := range list {
			if ip := net.ParseIP(a); ip != nil {
				a = ip.String()
			}
			if a != "" && !slices.Contains(out, a) {
				out = append(out, a)
			}
		}
	}
	return out
}

// GetConnPool returns the gRPC connection pool for proxy middleware.
func (m *Manager) GetConnPool() *ConnPool {
	return m.connPool
}

// ProxyToNode issues a gRPC ProxyRequest to another node's local HTTP handler
// and returns the status + body. The call is authenticated by mTLS; the
// receiving gRPC server signs its own loopback hop, and `username` rides along
// as the already-authenticated operator identity for audit attribution. For
// small requests/responses only — the gRPC unary path caps the response near
// 4 MB; large transfers must use the HTTP relay path instead.
func (m *Manager) ProxyToNode(ctx context.Context, nodeID, method, path string, body []byte, username string) (int, []byte, error) {
	node := m.GetNode(nodeID)
	if node == nil {
		return 0, nil, fmt.Errorf("unknown node %q", nodeID)
	}
	req := &pb.APIRequest{Method: method, Path: path, Body: body, Headers: proxyToNodeHeaders(username, body)}

	resp, err := m.GetConnPool().Proxy(ctx, node.GRPCAddress, req)
	if err != nil {
		return 0, nil, fmt.Errorf("proxy to node %q: %w", nodeID, err)
	}
	return int(resp.StatusCode), resp.Body, nil
}

// proxyToNodeHeaders is what ProxyToNode sends: the operator's name and the
// body's type, and no internal-proxy header. The receiver drops one and signs
// its own loopback hop, so a header signed here bought nothing and handed the
// target a credential every manager accepts once — to an agent too.
func proxyToNodeHeaders(username string, body []byte) map[string]string {
	headers := map[string]string{}
	if username != "" {
		headers["X-SFPanel-Original-User"] = username
	}
	if len(body) > 0 {
		// Echo's c.Bind() refuses a body with no Content-Type (415), which the
		// receiving handler surfaces as a 400. Every caller before the panel-CA
		// publish used GET with a nil body, so the omission stayed latent until
		// the first JSON POST went through here. Set it at the transport rather
		// than in each caller: the gRPC path carries only what this map puts on
		// the request, and the next caller would hit the same wall.
		headers["Content-Type"] = "application/json"
	}
	return headers
}

// Init bootstraps a new cluster (first node, becomes leader).
func (m *Manager) Init(clusterName string) error {
	if m.config.Enabled {
		return ErrAlreadyInitialized
	}

	if m.nodeID == "" {
		m.nodeID = uuid.New().String()
	}
	if m.nodeName == "" {
		hostname, _ := os.Hostname()
		m.nodeName = hostname
	}

	if err := m.tls.InitCA(clusterName); err != nil {
		return fmt.Errorf("init CA: %w", err)
	}

	advertise := m.config.AdvertiseAddress
	if advertise == "" {
		advertise = DetectFallbackIP()
		if advertise == "" {
			return fmt.Errorf("cannot detect advertise address: no non-loopback IPv4 found")
		}
		slog.Info("auto-detected advertise address", "component", "cluster", "address", advertise)
	}

	// The advertise address may have been detected just now, which
	// selfAddresses does not know; it adds the Tailscale addresses.
	certAddrs := MergeAddresses([]string{advertise}, m.selfAddresses())
	certPEM, keyPEM, err := m.tls.IssueNodeCert(m.nodeID, certAddrs, CertRoleManager)
	if err != nil {
		return fmt.Errorf("issue node cert: %w", err)
	}
	if err := m.tls.SaveNodeCert(certPEM, keyPEM); err != nil {
		return fmt.Errorf("save node cert: %w", err)
	}

	// Enable Raft TLS for new clusters
	m.config.RaftTLS = true

	raftAddr := fmt.Sprintf("%s:%d", advertise, m.config.GRPCPort+1)
	raftNode, err := NewRaftNode(RaftConfig{
		NodeID:    m.nodeID,
		BindAddr:  raftAddr,
		DataDir:   m.config.DataDir,
		Bootstrap: true,
		TLS:       m.tls,
		RaftTLS:   m.config.RaftTLS,
	})
	if err != nil {
		return fmt.Errorf("start raft: %w", err)
	}
	m.raft = raftNode
	m.raft.GetFSM().SetOnConfigChange(m.onConfigChange)

	// Wait for Raft leader election (up to 10 seconds)
	for i := 0; i < 20; i++ {
		if m.raft.IsLeader() {
			break
		}
		time.Sleep(500 * time.Millisecond)
	}
	if !m.raft.IsLeader() {
		return fmt.Errorf("timed out waiting for leader election")
	}

	apiAddr := fmt.Sprintf("%s:%d", advertise, m.config.APIPort)
	grpcAddr := fmt.Sprintf("%s:%d", advertise, m.config.GRPCPort)

	selfNode := Node{
		ID:          m.nodeID,
		Name:        m.nodeName,
		APIAddress:  apiAddr,
		GRPCAddress: grpcAddr,
		Role:        RoleVoter,
		Kind:        KindManager,
		Status:      StatusOnline,
		JoinedAt:    time.Now(),
		LastSeen:    time.Now(),
	}

	nodeJSON, _ := json.Marshal(selfNode)
	if err := m.raft.Apply(Command{
		Type:  CmdAddNode,
		Value: nodeJSON,
	}, 5*time.Second); err != nil {
		return fmt.Errorf("register self: %w", err)
	}

	nameJSON, _ := json.Marshal(clusterName)
	if err := m.raft.Apply(Command{
		Type:  CmdSetConfig,
		Key:   "cluster_name",
		Value: nameJSON,
	}, 5*time.Second); err != nil {
		return fmt.Errorf("set cluster name: %w", err)
	}

	// Replicate the freshly-generated CA into the FSM so every future member —
	// and any node that later becomes leader — can sign joins. Best-effort: the
	// boot-time syncBootstrapState seeds again as a backstop, so a transient
	// failure here doesn't abort init.
	if err := m.SeedClusterCA(); err != nil {
		slog.Warn("failed to seed cluster CA into FSM (boot sync will retry)", "component", "cluster", "error", err)
	}

	m.heartbeat.StartMonitor(m.onNodeStatusChange)
	go m.watchLeader()
	m.startReachProbes()
	m.events.Emit(EventNodeJoined, m.nodeID, m.nodeName, "cluster initialized as leader")

	slog.Info("cluster initialized", "component", "cluster", "name", clusterName, "node_id", m.nodeID)
	return nil
}

// Start resumes an already-initialized cluster node.
func (m *Manager) Start() error {
	if !m.config.Enabled {
		return ErrNotInitialized
	}

	advertise := m.config.AdvertiseAddress
	if advertise == "" {
		advertise = DetectFallbackIP()
		if advertise == "" {
			return fmt.Errorf("cannot detect advertise address: no non-loopback IPv4 found")
		}
		slog.Info("auto-detected advertise address", "component", "cluster", "address", advertise)
	}

	raftAddr := fmt.Sprintf("%s:%d", advertise, m.config.GRPCPort+1)
	raftNode, err := NewRaftNode(RaftConfig{
		NodeID:    m.nodeID,
		BindAddr:  raftAddr,
		DataDir:   m.config.DataDir,
		Bootstrap: false,
		TLS:       m.tls,
		RaftTLS:   m.config.RaftTLS,
	})
	if err != nil {
		return fmt.Errorf("start raft: %w", err)
	}
	m.raft = raftNode
	m.raft.GetFSM().SetOnConfigChange(m.onConfigChange)

	m.heartbeat.StartMonitor(m.onNodeStatusChange)
	go m.watchLeader()
	m.startReachProbes()

	// Auto-fix own node address if it doesn't match config
	safe.Go("cluster-verify-self-address", m.verifySelfAddress)

	slog.Info("cluster node started", "component", "cluster", "node_id", m.nodeID)
	return nil
}

// leaderTick is how often a manager looks whether it leads, and does what falls
// to the leader. A variable so a test can shorten it.
var leaderTick = 15 * time.Second

// watchLeader emits ERROR-level logs when the cluster has been without a
// leader long enough to indicate quorum loss (default 60 s, repeating every
// 5 min while the condition persists). External monitoring can hook these
// to page when raft is wedged — the underlying raft library only emits
// WARN/DEBUG for the per-election failures, so a higher-level summary is
// the only signal an operator can sensibly alarm on. See LeaderWatcher for
// the threshold logic and the cluster CLAUDE.md "Deadlock recovery" section
// for the recovery procedure operators reach for after such an alert.
func (m *Manager) watchLeader() {
	w := &LeaderWatcher{}
	wasLeader := false
	ticker := time.NewTicker(leaderTick)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			if m.raft == nil {
				continue
			}
			isLeader := m.raft.IsLeader()
			if !m.roleCertDone.Load() {
				if err := m.EnsureRoleCert(); err != nil {
					slog.Warn("could not give the node certificate its role yet", "component", "cluster", "error", err)
				} else {
					m.roleCertDone.Store(true)
				}
			}
			m.ApplyProxySecrets()
			m.ApplyJWTKey()
			m.ApplyClusterCA()
			if _, err := m.EnsureAddressCert(); err != nil {
				slog.Warn("could not reissue the node certificate for this manager's addresses", "component", "cluster", "error", err)
			}
			// Whoever asks which servers are off, hours from now, is told from
			// here on.
			m.listeningSince(time.Now())
			// When this node became leader, for MaybePreferLeader's wait
			// after an election.
			if isLeader && !wasLeader {
				m.preferMu.Lock()
				m.leaderSince = time.Now()
				m.preferMu.Unlock()
				// A leader that was elected because the one before it went away
				// is told of like one that was handed the role. A manager on
				// its own only ever follows itself.
				if voters, err := m.raft.Voters(); err == nil && len(voters) > 1 {
					m.events.Emit(EventLeaderChanged, m.nodeID, m.nodeName, "began to lead")
				}
			}
			if isLeader {
				if err := m.MaybeRotateProxySecret(); err != nil && !errors.Is(err, ErrNotLeader) {
					slog.Warn("internal proxy secret rotation step failed", "component", "cluster", "error", err)
				}
				if err := m.MaybeAdvanceProxyRotation(); err != nil && !errors.Is(err, ErrNotLeader) {
					slog.Warn("internal proxy secret rotation step failed", "component", "cluster", "error", err)
				}
				m.repairJWTMirror()
				if err := m.MaybeAdvanceCARotation(); err != nil && !errors.Is(err, ErrNotLeader) {
					slog.Warn("CA rotation step failed", "component", "cluster", "error", err)
				}
				m.syncNodeAddresses()
				m.settleSilent(time.Now())
				if err := m.dropSilencesHeard(time.Now()); err != nil && !errors.Is(err, ErrNotLeader) {
					slog.Warn("could not forget the silence of a node that is heard again", "component", "cluster", "error", err)
				}
				m.MaybePreferLeader()
			}
			// Rising edge → (re)seed the CA into the replicated FSM. This is the
			// self-healing migration path for existing clusters: seeding requires
			// leadership (a Raft Apply), and the one-shot boot poll in
			// syncBootstrapState only fires if the key-holder wins election inside
			// its 30s window. Doing it on every false→true transition guarantees
			// the founder seeds the moment it ever leads, whenever that happens.
			// SeedClusterCA is idempotent and early-returns once the FSM carries
			// the key or this node has no key on disk, so this is cheap.
			if isLeader && !wasLeader {
				safe.Go("cluster-ca-seed-on-lead", func() {
					if err := m.SeedClusterCA(); err != nil && err != ErrNotLeader {
						slog.Warn("CA seed on leadership acquire failed",
							"component", "cluster", "error", err)
					}
				})
			}
			wasLeader = isLeader
			if alert, since := w.Tick(time.Now(), isLeader, m.raft.LeaderID()); alert {
				slog.Error("cluster has no leader",
					"component", "cluster",
					"seconds_without_leader", since,
					"recovery", "see internal/cluster/CLAUDE.md § Deadlock recovery",
				)
			}
		case <-m.heartbeat.Done():
			return
		}
	}
}

// verifySelfAddress checks if this node's registered addresses in the FSM
// match its current config, and auto-corrects if not. This prevents stale
// gRPC addresses from causing heartbeat/metrics collection failures.
func (m *Manager) verifySelfAddress() {
	// Wait for Raft to stabilize and leader to be elected, but bail immediately
	// if the manager is shutting down within that window.
	select {
	case <-time.After(10 * time.Second):
	case <-m.heartbeat.Done():
		return
	}

	advertise := m.config.AdvertiseAddress
	if advertise == "" {
		advertise = DetectFallbackIP()
		if advertise == "" {
			return
		}
	}
	expectedAPI := fmt.Sprintf("%s:%d", advertise, m.config.APIPort)
	expectedGRPC := fmt.Sprintf("%s:%d", advertise, m.config.GRPCPort)

	node := m.raft.GetFSM().GetNode(m.nodeID)
	if node == nil {
		return
	}

	if node.APIAddress == expectedAPI && node.GRPCAddress == expectedGRPC {
		return // All good
	}

	slog.Warn("node address mismatch detected, auto-correcting",
		"component", "cluster",
		"node_id", m.nodeID,
		"fsm_api", node.APIAddress, "expected_api", expectedAPI,
		"fsm_grpc", node.GRPCAddress, "expected_grpc", expectedGRPC,
	)

	update := Node{
		ID:          m.nodeID,
		APIAddress:  expectedAPI,
		GRPCAddress: expectedGRPC,
	}
	updateJSON, _ := json.Marshal(update)
	if err := m.raft.Apply(Command{
		Type:  CmdUpdateNode,
		Key:   m.nodeID,
		Value: updateJSON,
	}, 5*time.Second); err != nil {
		slog.Warn("failed to auto-correct node address (not leader?)", "component", "cluster", "error", err)
	} else {
		slog.Info("auto-corrected node address in FSM", "component", "cluster",
			"api", expectedAPI, "grpc", expectedGRPC)
	}
}

// CreateJoinToken generates a time-limited token for a new node of kind
// (empty is a manager). Managers and agents have separate caps, each counting
// only its own kind: managers MaxNodes, agents cluster.max_agents.
func (m *Manager) CreateJoinToken(ttl time.Duration, kind NodeKind) (*JoinToken, error) {
	kind, err := m.roomFor(kind)
	if err != nil {
		return nil, err
	}
	return m.tokens.Create(ttl, m.nodeID, kind)
}

// CreateBoundJoinToken mints a token as CreateJoinToken does that admits one
// node only: nodeID, with its addresses on ip. A conversion or a promotion
// hands it to that node to come back under its own ID. Whoever else holds it
// can join neither as another node nor from elsewhere — where, under that ID,
// the managers would send the node's terminals.
func (m *Manager) CreateBoundJoinToken(ttl time.Duration, kind NodeKind, nodeID, ip string) (*JoinToken, error) {
	kind, err := m.roomFor(kind)
	if err != nil {
		return nil, err
	}
	if nodeID == "" || net.ParseIP(ip) == nil {
		return nil, fmt.Errorf("a join token for one node needs its ID and an IP address, got %q and %q", nodeID, ip)
	}
	return m.tokens.CreateFor(ttl, m.nodeID, kind, nodeID, ip)
}

// AgentInstallTokenTTL is how long the token an agent install hands one
// server lives: the server spends it minutes after it gets it, once the
// install script has put SFPanel in place, and the install revokes it when
// the server's row ends; after a restart of the leader that made it, it
// expires within the TTL.
const AgentInstallTokenTTL = 30 * time.Minute

// CreateAgentTokenFor mints an agent token as CreateJoinToken does that
// admits a new agent registering at ip and nothing else: not an agent at
// another address, not one asking for an ID, not a manager. An agent install
// hands it to the one server it installs, which registers at that IP.
func (m *Manager) CreateAgentTokenFor(ip net.IP, ttl time.Duration) (*JoinToken, error) {
	kind, err := m.roomFor(KindAgent)
	if err != nil {
		return nil, err
	}
	if ip == nil {
		return nil, errors.New("an agent token for one server needs its IP address")
	}
	return m.tokens.CreateFor(ttl, m.nodeID, kind, "", ip.String())
}

// RevokeJoinTokenValue revokes the token whose value is token, for a caller
// that holds the token itself rather than its fingerprint, as an install
// does. It revokes from this node's own token store whether or not this node
// leads: the install's token was made here, and tokens.json is per node, so a
// leader that lost its role while the install ran still takes it back. A
// token already spent, expired or revoked is no error: a caller revokes it
// when it is done with it, whatever became of it.
func (m *Manager) RevokeJoinTokenValue(token string) error {
	if err := m.tokens.Revoke(tokenFingerprint(token)); err != nil && !errors.Is(err, ErrTokenNotFound) {
		return err
	}
	return nil
}

// roomFor is kind, empty being a manager, when this node leads and the
// cluster has room for another node of that kind.
func (m *Manager) roomFor(kind NodeKind) (NodeKind, error) {
	if m.raft == nil || !m.raft.IsLeader() {
		return "", ErrNotLeader
	}
	if kind == "" {
		kind = KindManager
	}

	state := m.raft.GetFSM().GetState()
	switch kind {
	case KindManager:
		if countKind(state, KindManager) >= MaxNodes {
			return "", ErrMaxNodesReached
		}
	case KindAgent:
		if countKind(state, KindAgent) >= m.agentCap() {
			return "", ErrMaxAgentsReached
		}
	default:
		return "", fmt.Errorf("unknown node kind %q", kind)
	}
	return kind, nil
}

// countKind counts the nodes of one kind; a node recorded before kinds
// existed is a manager.
func countKind(state ClusterState, kind NodeKind) int {
	managers := kind != KindAgent
	n := 0
	for _, node := range state.Nodes {
		if node.IsManager() == managers {
			n++
		}
	}
	return n
}

// agentCap is how many agents the leader registers.
func (m *Manager) agentCap() int {
	if m.config == nil {
		return config.DefaultMaxAgents
	}
	return m.config.MaxAgentsOrDefault()
}

// ListJoinTokens returns redacted info for all currently-valid join tokens.
// Leader-only: tokens are minted and persisted on the leader's local disk.
func (m *Manager) ListJoinTokens() ([]TokenInfo, error) {
	if m.raft == nil || !m.raft.IsLeader() {
		return nil, ErrNotLeader
	}
	return m.tokens.List(), nil
}

// RevokeJoinToken deletes the token identified by its fingerprint id so a
// mistakenly-minted invite can be invalidated before it's used.
func (m *Manager) RevokeJoinToken(id string) error {
	if m.raft == nil || !m.raft.IsLeader() {
		return ErrNotLeader
	}
	return m.tokens.Revoke(id)
}

// HandleJoin processes a join request from a new node (leader-only). An
// agent joins here as a manager under its own ID with a token made for it
// (CreateBoundJoinToken): its record becomes a manager's and keeps its name,
// labels and join time.
func (m *Manager) HandleJoin(nodeID, nodeName, apiAddr, grpcAddr, token string, caps []string) (caCert, nodeCert, nodeKey []byte, peers []Node, err error) {
	if m.raft == nil || !m.raft.IsLeader() {
		return nil, nil, nil, nil, ErrNotLeader
	}

	// Every refusal comes before the token is spent. Consuming it first meant
	// a join refused for a full cluster or a taken ID burned the token, and
	// the operator had to mint a new one to retry. The token is also checked
	// before the barrier: Join is open to callers without a certificate, and
	// a barrier is a Raft entry every voter writes.
	jt, err := m.tokens.Peek(token)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	if jt.EffectiveKind() != KindManager {
		return nil, nil, nil, nil, ErrTokenKind
	}
	// A token made for one node admits it alone, at its address: the managers
	// reach a node at the addresses its record names, its panel's included.
	if !jt.admits(nodeID, apiAddr, grpcAddr) {
		return nil, nil, nil, nil, ErrTokenBinding
	}

	// Barrier: confirm we still have quorum before issuing certs and
	// committing config changes. Without this, a stale-leader call to
	// HandleJoin during a partition would issue a cert that the rejoining
	// majority's leader has no record of.
	if err := m.raft.Barrier(2 * time.Second); err != nil {
		return nil, nil, nil, nil, fmt.Errorf("leader barrier failed: %w", err)
	}
	// Nothing joins while the CA rotates: the joiner would come in on one
	// step's CA and certificate, which the steps already past never counted.
	if m.CARotationActive() {
		return nil, nil, nil, nil, ErrCARotationInProgress
	}

	state := m.raft.GetFSM().GetState()
	// A manager from before agents forwards operators' credentials to an
	// agent and makes it a Raft voter: once agents exist, a joiner must say
	// its code knows them. Without agents an older one is taken as before.
	if hasAgentNodes(state) && !slices.Contains(caps, CapAgents) {
		return nil, nil, nil, nil, ErrJoinerPredatesAgents
	}
	if countKind(state, KindManager) >= MaxNodes {
		return nil, nil, nil, nil, ErrMaxNodesReached
	}
	// An agent's ID is taken, as any node's, unless the token was made for
	// that agent: then this is its promotion. A token made for a node that is
	// not an agent admits no join.
	existing, exists := state.Nodes[nodeID]
	promoting := jt.NodeID != "" && exists && !existing.IsManager()
	switch {
	case promoting:
	case exists:
		return nil, nil, nil, nil, ErrNodeAlreadyExists
	case jt.NodeID != "":
		return nil, nil, nil, nil, fmt.Errorf("%w: the agent this join token was made for is no longer in the cluster", ErrNodeNotFound)
	}

	host, grpcPortStr, _ := net.SplitHostPort(grpcAddr)
	grpcPort, _ := strconv.Atoi(grpcPortStr)
	if promoting {
		// An agent needs no Raft port, and its firewall may close it. Admitted
		// with the port closed, the node's Raft would never hear from the
		// leader, so it would send no manager heartbeat, and every agent
		// registration would wait for it (managersNotReadyForAgents). The
		// agent holds the port open while it joins (BecomeManager), so a dial
		// that fails here fails for Raft too.
		raftPort := net.JoinHostPort(host, strconv.Itoa(grpcPort+1))
		conn, derr := net.DialTimeout("tcp", raftPort, 3*time.Second)
		if derr != nil {
			slog.Warn("a promotion to a manager was refused: the leader cannot reach the node's Raft port",
				"component", "cluster", "node_id", nodeID, "raft_addr", raftPort, "error", derr)
			return nil, nil, nil, nil, fmt.Errorf("%w (%v)", ErrRaftPortUnreachable, derr)
		}
		_ = conn.Close()
	}

	// Ensure the CA private key is on disk before signing. On a leader that
	// joined the cluster (rather than founding the CA) the key lives only in
	// replicated FSM state until first use; materialize it now. If it's nowhere
	// to be found, fail with the actionable ErrCAKeyUnavailable instead of the
	// raw ENOENT from deep inside loadCA that broke issue #5.
	if caKeyErr := m.ensureCAKey(); caKeyErr != nil {
		return nil, nil, nil, nil, caKeyErr
	}

	certPEM, keyPEM, tlsErr := m.tls.IssueNodeCert(nodeID, []string{host}, CertRoleManager)
	if tlsErr != nil {
		return nil, nil, nil, nil, fmt.Errorf("issue cert: %w", tlsErr)
	}

	caCertPEM, caErr := m.tls.LoadCACert()
	if caErr != nil {
		return nil, nil, nil, nil, fmt.Errorf("load CA: %w", caErr)
	}

	// Spend the token only now, with nothing left but the commit. The CA steps
	// above can fail for a reason the operator is told to fix and then retry
	// (ErrCAKeyUnavailable), and doing them first costs a retry nothing: the
	// certificate they make exists only in this response.
	used, err := m.tokens.Validate(token, KindManager)
	if err != nil {
		return nil, nil, nil, nil, err
	}

	newNode := Node{
		ID:          nodeID,
		Name:        nodeName,
		APIAddress:  apiAddr,
		GRPCAddress: grpcAddr,
		// New nodes start as non-voters and are promoted by ConfirmJoin once
		// the joining side reports it's caught up. This keeps quorum stable
		// across a mid-join crash on, e.g., a 2 → 3 voter growth.
		Role:     RoleNonVoter,
		Kind:     KindManager,
		Status:   StatusOnline,
		JoinedAt: time.Now(),
		LastSeen: time.Now(),
	}
	var agentKey string
	if promoting {
		// The node is one the cluster knows: what it is known by stays.
		newNode.Name, newNode.Labels, newNode.JoinedAt = existing.Name, existing.Labels, existing.JoinedAt
		agentKey = state.Config[AgentKeyConfigKey(nodeID)]
	}
	nodeJSON, _ := json.Marshal(newNode)
	if applyErr := m.raft.Apply(Command{
		Type:  CmdAddNode,
		Value: nodeJSON,
	}, 5*time.Second); applyErr != nil {
		if promoting {
			m.undoPromotion(existing, agentKey, used)
		} else {
			m.tokens.Restore(used) // allow retry
		}
		return nil, nil, nil, nil, fmt.Errorf("register node: %w", applyErr)
	}
	if promoting {
		// The managers sign for a manager with their own secret, so the
		// agent's key is used no more; kept, it would stay in replicated state
		// for good, as removing a manager takes no agent key with it. Its
		// panel CA stays: the managers reach a manager's panel by it as well.
		// The key a rotation issued it goes too; left, it is a record no one
		// reads. Both under the rotation's lock: a confirm that read the
		// node as an agent must not put the key back after.
		m.agentKeyRotateMu.Lock()
		err := m.raft.Apply(Command{Type: CmdDeleteConfig, Key: AgentKeyConfigKey(nodeID)}, 5*time.Second)
		var nextErr error
		if err == nil {
			nextErr = m.raft.Apply(Command{Type: CmdDeleteConfig, Key: AgentKeyNextConfigKey(nodeID)}, 5*time.Second)
		}
		m.agentKeyRotateMu.Unlock()
		if err != nil {
			m.undoPromotion(existing, agentKey, used)
			return nil, nil, nil, nil, fmt.Errorf("remove the agent key: %w", err)
		}
		if nextErr != nil {
			slog.Warn("the key a rotation issued the agent was not removed", "component", "cluster", "node_id", nodeID, "error", nextErr)
		}
	}

	// Derive Raft port from joining node's gRPC port (+1), not leader's config
	raftAddr := fmt.Sprintf("%s:%d", host, grpcPort+1)
	if addErr := m.raft.AddNonvoter(nodeID, raftAddr); addErr != nil {
		// Rollback: AddNonvoter can return an error after its config-change
		// log entry has already committed (e.g. timeout during replication
		// to the new node). RemoveServer first to guarantee the Raft
		// configuration does not keep a node that never fully materialized;
		// FSM remove + token restore follow. All three are idempotent.
		if rmErr := m.raft.RemoveServer(nodeID); rmErr != nil {
			slog.Debug("rollback RemoveServer ignored", "component", "cluster", "node_id", nodeID, "error", rmErr)
		}
		if promoting {
			// The agent goes back to what it was rather than out.
			m.undoPromotion(existing, agentKey, used)
			return nil, nil, nil, nil, fmt.Errorf("add nonvoter: %w", addErr)
		}
		if rmFsmErr := m.raft.Apply(Command{Type: CmdRemoveNode, Key: nodeID}, 5*time.Second); rmFsmErr != nil {
			slog.Warn("rollback FSM remove failed (stale-leader suspect)",
				"component", "cluster", "node_id", nodeID, "error", rmFsmErr)
		}
		m.tokens.Restore(used)
		return nil, nil, nil, nil, fmt.Errorf("add nonvoter: %w", addErr)
	}

	updatedState := m.raft.GetFSM().GetState()
	peerList := make([]Node, 0, len(updatedState.Nodes))
	for _, n := range updatedState.Nodes {
		peerList = append(peerList, *n)
	}

	detail := fmt.Sprintf("joined at %s", grpcAddr)
	if promoting {
		detail = fmt.Sprintf("joined at %s as a manager, from an agent", grpcAddr)
	}
	m.events.Emit(EventNodeJoined, nodeID, newNode.Name, detail)

	slog.Info("node joined", "component", "cluster", "name", newNode.Name, "node_id", nodeID, "grpc_addr", grpcAddr, "from_agent", promoting)
	return caCertPEM, certPEM, keyPEM, peerList, nil
}

// undoPromotion puts back the agent a failed promotion had begun to turn into
// a manager — its key, then its record as it was — and the token for a
// retry. The key goes first, as in a registration: the managers never see the
// agent without the key they sign for it with. Best-effort, as
// undoRegisterAgent: a write fails most often because this node lost
// leadership, and then these fail too.
func (m *Manager) undoPromotion(agent *Node, agentKey string, used *JoinToken) {
	if agentKey != "" {
		if err := m.SetConfig(AgentKeyConfigKey(agent.ID), agentKey); err != nil {
			slog.Warn("promotion rollback: the agent's key was not put back", "component", "cluster", "node_id", agent.ID, "error", err)
		}
	}
	if err := m.raft.Apply(Command{Type: CmdAddNode, Value: mustJSON(*agent)}, 5*time.Second); err != nil {
		slog.Warn("promotion rollback: the agent's record was not put back", "component", "cluster", "node_id", agent.ID, "error", err)
	}
	m.tokens.Restore(used)
}

// ConfirmJoin promotes a previously-added non-voter to voter. The leader
// calls it once a heartbeat of the joining node shows its Raft has caught up
// (PromoteOnHeartbeatIfPending): by then the node has its certs on disk,
// gRPC up, and Raft following. An agent is refused with ErrNotManager.
// Idempotent: calling it on a node that's already a voter is a no-op,
// so a network blip causing a retry doesn't break anything.
//
// A node the FSM lists and Raft does not is refused with ErrNotRaftNonvoter.
// Such a record is left by a removal whose FSM write failed, or by a
// peers.json recovery; AddVoter would put the node back as a voter, undoing
// the removal, and a voter that is gone costs the cluster its quorum.
func (m *Manager) ConfirmJoin(nodeID string) error {
	if m.raft == nil || !m.raft.IsLeader() {
		return ErrNotLeader
	}

	state := m.raft.GetFSM().GetState()
	node, exists := state.Nodes[nodeID]
	if !exists {
		return fmt.Errorf("node %s not found in FSM", nodeID)
	}
	// Agents are outside Raft; as a voter, an agent is a vote that never comes.
	if !node.IsManager() {
		return ErrNotManager
	}

	host, grpcPortStr, _ := net.SplitHostPort(node.GRPCAddress)
	grpcPort, _ := strconv.Atoi(grpcPortStr)
	raftAddr := fmt.Sprintf("%s:%d", host, grpcPort+1)

	suffrage, listed, err := m.raft.Suffrage(nodeID)
	if err != nil {
		return fmt.Errorf("read the Raft configuration: %w", err)
	}
	switch {
	case !listed:
		return ErrNotRaftNonvoter
	case suffrage == raft.Voter:
		// Promoted on an earlier heartbeat; only the FSM role write below
		// failed then.
	default:
		if err := m.raft.PromoteToVoter(nodeID, raftAddr); err != nil {
			return fmt.Errorf("promote to voter: %w", err)
		}
	}

	// Mark the FSM role as voter so cluster status reflects the promotion.
	updated := *node
	updated.Role = RoleVoter
	updatedJSON, _ := json.Marshal(updated)
	if err := m.raft.Apply(Command{
		Type:  CmdAddNode,
		Value: updatedJSON,
	}, 5*time.Second); err != nil {
		// Raft already shows voter; FSM update failed. Don't undo Raft —
		// the promotion itself succeeded and reverting it would be worse than
		// a stale role label.
		//
		// It heals itself: the FSM still says non-voter, so the next heartbeat
		// brings the node back here, where Raft already lists it as a voter
		// and only the role is written.
		slog.Warn("FSM voter-role update failed after promotion",
			"component", "cluster", "node_id", nodeID, "error", err)
	}

	slog.Info("node promoted to voter", "component", "cluster", "node_id", nodeID)
	return nil
}

// PromoteOnHeartbeatIfPending promotes a non-voter node to voter once a
// heartbeat shows its Raft has caught up: applied is the ping's Raft applied
// index, nil from a node older than the field (promotionReady). Called from
// the leader's heartbeat handler. No-op when not leader, when the node is
// already a voter or is an agent, or when the node isn't in the FSM. Errors
// are logged but never bubbled — heartbeats must keep flowing even if the FSM
// is mid-migration.
//
// Rate-limited per nodeID: at most one promotion attempt every 5 s for any
// given node. A misbehaving (or malicious) heartbeat flood with a forged
// nodeID can no longer churn Raft config-change entries on the leader.
func (m *Manager) PromoteOnHeartbeatIfPending(nodeID string, applied *uint64) {
	if m.raft == nil || !m.raft.IsLeader() {
		return
	}
	state := m.raft.GetFSM().GetState()
	node, ok := state.Nodes[nodeID]
	// Agents are outside Raft; an agent's heartbeat is liveness, not
	// readiness to vote.
	if !ok || node.Role == RoleVoter || !node.IsManager() {
		return
	}
	if !m.promoteRateLimit(nodeID) {
		return
	}
	// A node the leader cannot reach on its Raft port heartbeats over gRPC
	// all the same; as a voter it would take the leader's majority with it.
	if leaderApplied := m.raft.AppliedIndex(); !promotionReady(applied, leaderApplied) {
		slog.Info("joining manager not promoted yet: its Raft has not caught up — is the leader able to reach its Raft port (the gRPC port + 1)?",
			"component", "cluster", "node_id", nodeID, "applied", *applied, "leader_applied", leaderApplied)
		return
	}
	if err := m.ConfirmJoin(nodeID); err != nil {
		slog.Warn("non-voter promotion deferred", "component", "cluster", "node_id", nodeID, "error", err)
	}
}

// promoteMaxLag is how far behind the leader's FSM a joining manager's may be
// and still be promoted.
const promoteMaxLag = 64

// promotionReady reports whether a joining manager's Raft has caught up
// enough to vote. A sender from before raft_applied_index (nil) is promoted
// as joiners always were; one whose Raft never applied an entry (0) never is.
func promotionReady(applied *uint64, leaderApplied uint64) bool {
	if applied == nil {
		return true
	}
	return *applied > 0 && *applied+promoteMaxLag >= leaderApplied
}

// promoteRateLimit returns true if promotion for nodeID is allowed now;
// false if the previous attempt was within the cooldown.
func (m *Manager) promoteRateLimit(nodeID string) bool {
	const cooldown = 5 * time.Second
	m.promoteMu.Lock()
	defer m.promoteMu.Unlock()
	if m.promoteAttempts == nil {
		m.promoteAttempts = make(map[string]time.Time)
	}
	now := time.Now()
	last, seen := m.promoteAttempts[nodeID]
	if seen && now.Sub(last) < cooldown {
		return false
	}
	m.promoteAttempts[nodeID] = now
	// Best-effort GC: drop entries older than 1m so the map can't grow
	// unbounded if a partition flips many distinct nodeIDs.
	for k, t := range m.promoteAttempts {
		if now.Sub(t) > 1*time.Minute {
			delete(m.promoteAttempts, k)
		}
	}
	return true
}

// HandlePreFlight validates a token without consuming it (for pre-flight
// checks). The node count and cap are those of the token's kind.
func (m *Manager) HandlePreFlight(token string) (clusterName string, nodeCount, maxNodes int, err error) {
	if m.raft == nil || !m.raft.IsLeader() {
		return "", 0, 0, ErrNotLeader
	}

	jt, err := m.tokens.Peek(token)
	if err != nil {
		return "", 0, 0, err
	}

	state := m.raft.GetFSM().GetState()
	kind := jt.EffectiveKind()
	maxNodes = MaxNodes
	if kind == KindAgent {
		maxNodes = m.agentCap()
	}
	return state.Config["cluster_name"], countKind(state, kind), maxNodes, nil
}

// GetJWTAndAdmin returns the leader's JWT secret and primary admin account
// for inclusion in join responses.
func (m *Manager) GetJWTAndAdmin() (jwtSecret, adminUser, adminPassHash string) {
	js, u, p, _ := m.GetJWTAndAdminFull()
	return js, u, p
}

// GetJWTAndAdminFull is like GetJWTAndAdmin but also returns the TOTP secret
// so a joining node can populate its local DB with the same 2FA state the
// leader has. Without this, the follower's fallback-to-local-DB login path
// would let an attacker bypass 2FA in the window before Raft replication
// lands the admin account on the new node.
func (m *Manager) GetJWTAndAdminFull() (jwtSecret, adminUser, adminPassHash, adminTOTPSecret string) {
	if m.raft == nil {
		return "", "", "", ""
	}
	state := m.raft.GetFSM().GetState()
	k, _ := clusterJWTKey(state)
	jwtSecret = k.Secret

	// Return the first (primary) admin account
	for _, acct := range state.Accounts {
		return jwtSecret, acct.Username, acct.Password, acct.TOTPSecret
	}
	return jwtSecret, "", "", ""
}

// RemoveNode removes a node from the cluster (leader-only). An agent, never
// in Raft, loses its key first and then its record.
func (m *Manager) RemoveNode(nodeID string) error {
	if m.raft == nil || !m.raft.IsLeader() {
		return ErrNotLeader
	}
	if nodeID == m.nodeID {
		return ErrSelfRemove
	}

	// Read the node before removal (it will be deleted from FSM by CmdRemoveNode)
	node := m.raft.GetFSM().GetNode(nodeID)
	var removedGRPCAddr, removedName string
	if node != nil {
		removedGRPCAddr, removedName = node.GRPCAddress, node.Name
	}

	if node != nil && !node.IsManager() {
		// With the key, and the key a rotation issued it, gone no manager can
		// sign for the agent. If this fails the record stays and the removal
		// can be retried; in the other order a failure could leave the key
		// replicated with no record to remove it by. Under the rotation's
		// lock: a confirm between the two writes would put the issued key
		// back as the agent's.
		m.agentKeyRotateMu.Lock()
		err := m.raft.Apply(Command{Type: CmdDeleteConfig, Key: AgentKeyConfigKey(nodeID)}, 5*time.Second)
		if err == nil {
			err = m.raft.Apply(Command{Type: CmdDeleteConfig, Key: AgentKeyNextConfigKey(nodeID)}, 5*time.Second)
		}
		m.agentKeyRotateMu.Unlock()
		if err != nil {
			return fmt.Errorf("remove agent key: %w", err)
		}
	} else if err := m.raft.RemoveServer(nodeID); err != nil {
		return fmt.Errorf("remove from raft: %w", err)
	}

	if err := m.raft.Apply(Command{
		Type: CmdRemoveNode,
		Key:  nodeID,
	}, 5*time.Second); err != nil {
		return fmt.Errorf("remove from state: %w", err)
	}

	// CmdRemoveNode only deletes the Nodes entry, so a decommissioned node's
	// panel CA would otherwise remain a trust anchor for the rest of the
	// cluster indefinitely.
	m.forgetPanelCA(nodeID)

	// Clean up connection pool using pre-removal address
	if removedGRPCAddr != "" {
		m.connPool.Remove(removedGRPCAddr)
	}
	m.heartbeat.RemoveNode(nodeID)
	m.events.Emit(EventNodeLeft, nodeID, removedName, "removed from cluster")
	slog.Info("node removed", "component", "cluster", "node_id", nodeID)
	return nil
}

// Leave gracefully leaves the cluster by notifying the leader to remove this node.
// It stops this node's Raft either way, and returns ErrLeaveUnacknowledged
// when no leader took the node out.
func (m *Manager) Leave() error {
	if m.raft == nil {
		return ErrNotInitialized
	}
	acked := false
	m.heartbeat.Stop()

	// L-05: If we're the leader AND there's a healthy peer, transfer
	// leadership first. Calling RemoveServer on ourselves without a
	// handoff forces an immediate step-down; if the sole remaining voter
	// is unreachable, the config change never replicates and the peer is
	// orphaned in a permanent candidate loop. Transferring first lets the
	// new leader apply the RemoveServer change and propagate it.
	if m.raft.IsLeader() {
		if target := m.pickTransferTarget(); target != "" {
			slog.Info("leave: transferring leadership before self-remove", "component", "cluster", "target", target)
			if err := m.raft.TransferLeadership(target); err != nil {
				slog.Warn("leave: leadership transfer failed, falling back to self-remove", "component", "cluster", "error", err)
			} else {
				// Wait briefly for step-down to register. TransferLeadership's
				// future resolves once the target is elected, but IsLeader
				// may lag a raft tick.
				for i := 0; i < 20; i++ {
					if !m.raft.IsLeader() {
						break
					}
					time.Sleep(100 * time.Millisecond)
				}
			}
		}
	}

	if m.raft.IsLeader() {
		// Still leader (no transfer target or transfer failed): remove self.
		if err := m.raft.RemoveServer(m.nodeID); err != nil {
			slog.Error("failed to remove self from Raft", "component", "cluster", "error", err)
		} else {
			acked = true
		}
	} else {
		// Follower (original, or post-transfer): ask the leader to drop us.
		// gRPC Leave is the only path — there is no HTTP fallback, so a
		// broken mTLS handshake or unreachable leader leaves this node
		// stranded in the cluster's view (its raft config entry survives).
		// Operator-facing diagnostics matter here because Leave is a
		// one-shot user-initiated action; silent failure used to require
		// digging through journald to learn why the unit didn't drop out.
		leaderAddr := m.awaitLeaderAddress(5 * time.Second)
		switch {
		case leaderAddr == "":
			slog.Warn("cluster leave: no leader known — local Raft shutdown only; leader will need `sfpanel cluster remove` to evict this node",
				"component", "cluster", "node_id", m.nodeID)
		case m.connPool == nil:
			slog.Warn("cluster leave: no connection pool — local Raft shutdown only",
				"component", "cluster", "node_id", m.nodeID, "leader_addr", leaderAddr)
		default:
			client, err := m.connPool.Get(leaderAddr)
			if err != nil {
				slog.Warn("cluster leave: gRPC dial to leader failed — local Raft shutdown only; leader will need `sfpanel cluster remove` to evict this node",
					"component", "cluster", "node_id", m.nodeID, "leader_addr", leaderAddr, "error", err)
			} else {
				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				resp, leaveErr := client.client.Leave(ctx, &pb.LeaveRequest{NodeId: m.nodeID})
				cancel()
				// A node that answers but cannot remove us — it is no longer
				// the leader, or its Raft has stopped — says so in the reply,
				// not as an RPC error.
				if leaveErr == nil && !resp.Success {
					leaveErr = errors.New(resp.Error)
				}
				if leaveErr != nil {
					slog.Warn("cluster leave: leader rejected/dropped Leave RPC — local Raft shutdown only; verify with `sfpanel cluster list` on the leader",
						"component", "cluster", "node_id", m.nodeID, "leader_addr", leaderAddr, "error", leaveErr)
				} else {
					acked = true
				}
			}
		}
	}

	if err := m.raft.Shutdown(); err != nil {
		return err
	}
	if !acked {
		return ErrLeaveUnacknowledged
	}
	return nil
}

// awaitLeaderAddress waits up to limit for this node to know the leader's
// gRPC address. Right after it hands leadership over, a node learns its
// successor some milliseconds later; asking at once found none.
func (m *Manager) awaitLeaderAddress(limit time.Duration) string {
	for deadline := time.Now().Add(limit); ; time.Sleep(50 * time.Millisecond) {
		if addr := m.raft.LeaderGRPCAddress(); addr != "" || !time.Now().Before(deadline) {
			return addr
		}
	}
}

// pickTransferTarget returns a manager voter node ID other than self that is
// online by LiveHealth, or "" if none is suitable for handoff. Raft refuses a
// non-voter, and an agent is never a member. Of several, it takes the one
// that reaches the most agents (ReachCount), so the agents keep a leader they
// can dial; ties go by name, then ID, and an unknown reach comes last.
func (m *Manager) pickTransferTarget() string {
	if m.raft == nil {
		return ""
	}
	state := m.raft.GetFSM().GetState()
	health := m.heartbeat.LiveHealth()
	type candidate struct {
		id, name string
		reach    int
	}
	var cands []candidate
	for id, node := range state.Nodes {
		if id == m.nodeID {
			continue
		}
		if node.Role != RoleVoter || !node.IsManager() {
			continue
		}
		if health[id] != StatusOnline {
			continue
		}
		name := node.Name
		if name == "" {
			name = id
		}
		cands = append(cands, candidate{id: id, name: name, reach: m.ReachCount(id)})
	}
	if len(cands) == 0 {
		return ""
	}
	sort.Slice(cands, func(i, j int) bool {
		a, b := cands[i], cands[j]
		if a.reach != b.reach {
			return a.reach > b.reach
		}
		if a.name != b.name {
			return a.name < b.name
		}
		return a.id < b.id
	})
	return cands[0].id
}

// PickTransferTarget is pickTransferTarget for a caller outside the package:
// the manager voter a task run's leader hands over to when its own turn
// comes, or "" when there is none.
func (m *Manager) PickTransferTarget() string { return m.pickTransferTarget() }

// CaughtUpLeader reports whether this node leads with an FSM that holds every
// committed entry (caughtUpLeader): what a task run's supervisor waits for
// before it takes the runs in progress over. A node with no Raft is not the
// leader.
func (m *Manager) CaughtUpLeader(timeout time.Duration) bool {
	return m.raft != nil && m.raft.caughtUpLeader(timeout)
}

// ReachCount is how many agents manager nodeID reaches: this manager's own
// fresh probe, another's last ping. It is -1 when that is unknown — no fresh
// probe here, no ping there, or a ping that named none: an empty list and an
// absent one are the same on the wire, so a manager that reaches no agent
// reads -1. That puts it after one that reached none here, which reorders
// only managers that reach nothing.
func (m *Manager) ReachCount(nodeID string) int {
	if nodeID == m.nodeID {
		if own := m.reachableAgents(); own != nil {
			return len(own)
		}
		return -1
	}
	if m.heartbeat == nil {
		return -1
	}
	if met := m.heartbeat.GetMetrics(nodeID); met != nil && met.ReachableAgents != nil {
		return len(met.ReachableAgents)
	}
	return -1
}

// LocalNodeID returns this node's ID.
func (m *Manager) LocalNodeID() string {
	return m.nodeID
}

// IsLeader returns true if this node is the current Raft leader.
func (m *Manager) IsLeader() bool {
	if m.raft == nil {
		return false
	}
	return m.raft.IsLeader()
}

// GetNodes returns all known cluster nodes with real-time health status.
func (m *Manager) GetNodes() []*Node {
	if m.raft == nil {
		return nil
	}
	state := m.raft.GetFSM().GetState()
	health := m.heartbeat.CheckHealth()
	lastSeenMap := m.heartbeat.GetLastSeen()

	nodes := make([]*Node, 0, len(state.Nodes))
	for _, n := range state.Nodes {
		cp := *n
		// Override with real-time heartbeat data
		if ls, ok := lastSeenMap[n.ID]; ok {
			cp.LastSeen = ls
		}
		if status, ok := health[n.ID]; ok {
			cp.Status = status
		} else {
			// No heartbeat ever recorded since this leader booted —
			// treat as offline. Without this we'd show the stale
			// FSM-persisted Status (typically "online" from the join
			// moment), which misrepresents a node that's been silent
			// across leader restarts.
			cp.Status = StatusOffline
		}
		// What other nodes dial, the registered address first: the record
		// of a node moved while offline still starts where it was.
		cp.Addresses = cp.AllAddresses()
		nodes = append(nodes, &cp)
	}
	return nodes
}

// GetNode returns a single node by ID, or nil if not found.
func (m *Manager) GetNode(nodeID string) *Node {
	if m.raft == nil {
		return nil
	}
	state := m.raft.GetFSM().GetState()
	n := state.Nodes[nodeID]
	if n == nil {
		return nil
	}
	cp := *n
	if ls, ok := m.heartbeat.GetLastSeen()[cp.ID]; ok {
		cp.LastSeen = ls
	}
	health := m.heartbeat.CheckHealth()
	if status, ok := health[cp.ID]; ok {
		cp.Status = status
	} else {
		cp.Status = StatusOffline
	}
	cp.Addresses = cp.AllAddresses()
	return &cp
}

// GetOverview returns the cluster overview with metrics.
func (m *Manager) GetOverview() *ClusterOverview {
	if m.raft == nil {
		return nil
	}
	state := m.raft.GetFSM().GetState()
	health := m.heartbeat.CheckHealth()
	lastSeenMap := m.heartbeat.GetLastSeen()

	nodes := make([]*Node, 0, len(state.Nodes))
	for _, n := range state.Nodes {
		cp := *n
		if ls, ok := lastSeenMap[n.ID]; ok {
			cp.LastSeen = ls
		}
		if status, ok := health[n.ID]; ok {
			cp.Status = status
		} else {
			cp.Status = StatusOffline
		}
		cp.Addresses = cp.AllAddresses()
		nodes = append(nodes, &cp)
	}
	return &ClusterOverview{
		Name:      state.Config["cluster_name"],
		NodeCount: len(nodes),
		LeaderID:  m.raft.LeaderID(),
		Nodes:     nodes,
		Metrics:   m.heartbeat.GetAllMetrics(),
		Updating:  m.updating(),
	}
}

// SetUpdating says which release this manager is bringing the cluster to, ""
// once it has ended. The overview carries it to every page.
func (m *Manager) SetUpdating(version string) { m.updatingTo.Store(version) }

func (m *Manager) updating() string {
	v, _ := m.updatingTo.Load().(string)
	return v
}

// GetLeaderGRPCAddress returns the gRPC address of the current Raft leader.
func (m *Manager) GetLeaderGRPCAddress() string {
	if m.raft == nil {
		return ""
	}
	return m.raft.LeaderGRPCAddress()
}

// LeaderNode returns the cluster node currently serving as Raft leader, or
// nil if the local node is the leader, the cluster has no leader, or the
// leader is not registered in the cluster_node table. Use this to decide
// whether to auto-forward an FSM-write request to the leader instead of
// returning ErrNotLeader to the caller.
func (m *Manager) LeaderNode() *Node {
	if m.raft == nil {
		return nil
	}
	if m.IsLeader() {
		return nil
	}
	leaderID := m.raft.LeaderID()
	if leaderID == "" {
		return nil
	}
	// Defense against a step-down race where IsLeader() flipped to false a
	// few ms ago but LeaderID() still points at us. Returning the local node
	// would cause ProxyToLeader to gRPC-self-call — the request would loop
	// back through the loopback HTTP hop, hit IsInternalProxyRequest, skip
	// the re-forward and proceed locally, eventually surfacing ErrNotLeader.
	// Functionally safe but wastes a round-trip and obscures logs.
	if leaderID == m.LocalNodeID() {
		return nil
	}
	for _, n := range m.GetNodes() {
		if n.ID == leaderID {
			return n
		}
	}
	return nil
}

// GetTLS returns the TLS manager (for gRPC server setup).
func (m *Manager) GetTLS() *TLSManager {
	return m.tls
}

// SeedClusterCA copies this node's on-disk CA cert+key into the replicated FSM
// config so any node that later becomes leader can materialize the key and sign
// joining nodes' certs. Leader-only (the writes are Raft Applies). Only once this
// leader's FSM has caught up in its term (caughtUpLeader). No-op when the
// FSM already carries the key, or when this node has no CA key on disk (e.g. a
// leader that itself never founded the CA — nothing to seed).
//
// New clusters seed at Init; existing clusters seed at the next leader boot via
// syncBootstrapState, which is the migration path for panels upgrading into this
// fix. Idempotent, so both callers are safe.
func (m *Manager) SeedClusterCA() error {
	if m.raft == nil || !m.raft.IsLeader() {
		return ErrNotLeader
	}
	// As in MaybeRotateProxySecret: a leader that has not caught up may see
	// no CA in the FSM and seed the one on its disk over a rotated one.
	// caughtUpLeader waits for the replay; false means leadership was lost,
	// or the barrier could not even be queued within the timeout.
	if !m.raft.caughtUpLeader(2 * time.Second) {
		return ErrNotLeader
	}
	// Guard on BOTH keys. Guarding on the key alone meant a cluster whose key
	// had replicated but whose cert had not could never repair the cert: this
	// returned early every time, and ensureCAKey's opportunistic cert restore
	// then has nothing to read.
	replicated := m.raft.GetFSM().GetState().Config
	if replicated[configKeyCAKey] != "" && replicated[configKeyCACert] != "" {
		return nil // already replicated
	}
	if !m.tls.HasCAKey() {
		return nil // this node has no key to seed; a peer holding it will seed on its turn
	}
	caCert, err := m.tls.LoadCACert()
	if err != nil {
		return fmt.Errorf("read CA cert: %w", err)
	}
	caKey, err := m.tls.LoadCAKey()
	if err != nil {
		return fmt.Errorf("read CA key: %w", err)
	}
	if err := m.SetConfig(configKeyCACert, string(caCert)); err != nil {
		return fmt.Errorf("replicate CA cert: %w", err)
	}
	if err := m.SetConfig(configKeyCAKey, string(caKey)); err != nil {
		return fmt.Errorf("replicate CA key: %w", err)
	}
	slog.Info("seeded cluster CA into replicated state", "component", "cluster")
	return nil
}

// CAPublicKey returns the cluster CA's public key (DER SubjectPublicKeyInfo),
// what a joining node pins.
func (m *Manager) CAPublicKey() ([]byte, error) {
	caPEM, err := m.tls.LoadCACert()
	if err != nil {
		return nil, err
	}
	block, _ := pem.Decode(caPEM)
	if block == nil {
		return nil, errors.New("cluster CA certificate is not PEM")
	}
	ca, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return nil, err
	}
	return ca.RawSubjectPublicKeyInfo, nil
}

// EnsureRoleCert reissues this manager's node certificate with the manager
// role when the one on disk predates roles. An agent tells a manager from an
// agent by the certificate alone, so a manager certificate without the role
// would be refused by agents. Signed with the cluster CA key, which every
// manager holds (ensureCAKey materializes it from the replicated state),
// keeping the node ID, the addresses the current certificate is valid for,
// and the key (ReissueNodeCert). TLSManager picks the new file up within a
// minute (getNodeCert).
func (m *Manager) EnsureRoleCert() error {
	leaf, err := m.tls.NodeCertLeaf()
	if err != nil {
		return err
	}
	if CertRole(leaf) != "" {
		return nil
	}
	if err := m.ensureCAKey(); err != nil {
		return err
	}
	var addrs []string
	for _, ip := range leaf.IPAddresses {
		addrs = append(addrs, ip.String())
	}
	addrs = append(addrs, leaf.DNSNames...)
	if err := m.tls.ReissueNodeCert(m.nodeID, addrs, CertRoleManager); err != nil {
		return fmt.Errorf("reissue node cert with the manager role: %w", err)
	}
	slog.Info("node certificate reissued with the manager role", "component", "cluster", "node_id", m.nodeID)
	return nil
}

// EnsureAddressCert reissues this manager's node certificate when it does not
// name every IP the manager can be reached at — the ones it finds itself
// (selfAddresses) and the ones the cluster records for it, which other nodes
// dial — and reports whether it did. Only IPs count: a host name a manager is
// registered at is named, as a DNS SAN, from its first certificate on, and
// counting it would reissue on every tick. The new certificate keeps every
// name the old one had, so a node still dialling an address this manager no
// longer finds is not cut off, and keeps the key, node ID and manager role
// (ReissueNodeCert); it is presented at once (ReloadNodeCert). True with an
// error means it is on disk and is presented at the next reload.
//
// Nothing is done while a CA rotation is under way — the rotation moves
// every certificate itself, and this would sign with whichever CA ca.crt
// starts with — nor to a certificate in the agent role, which a manager
// converting to an agent puts in place while its ticks may still run.
func (m *Manager) EnsureAddressCert() (bool, error) {
	leaf, err := m.tls.NodeCertLeaf()
	if err != nil {
		return false, err
	}
	if CertRole(leaf) == CertRoleAgent {
		return false, nil
	}
	want := m.selfAddresses()
	if m.raft != nil {
		if n := m.raft.GetFSM().GetNode(m.nodeID); n != nil {
			want = append(want, n.AllAddresses()...)
		}
	}
	var missing []string
	for _, a := range want {
		ip := net.ParseIP(a)
		if ip == nil || slices.ContainsFunc(leaf.IPAddresses, ip.Equal) {
			continue
		}
		missing = MergeAddresses(missing, []string{ip.String()})
	}
	if len(missing) == 0 {
		m.addressCertWaiting.Store(false)
		return false, nil
	}
	if m.CARotationActive() {
		if !m.addressCertWaiting.Swap(true) {
			slog.Info("the node certificate lacks addresses this manager is reached at; the reissue waits for the CA rotation to finish",
				"component", "cluster", "node_id", m.nodeID, "missing", missing)
		}
		return false, nil
	}
	m.addressCertWaiting.Store(false)
	if err := m.ensureCAKey(); err != nil {
		return false, err
	}
	// A rotation's moves run under caApplyMu (ApplyClusterCA): one that
	// started since the check above is seen here, and one that starts now
	// waits, then moves the certificate written here.
	m.caApplyMu.Lock()
	defer m.caApplyMu.Unlock()
	if m.CARotationActive() {
		return false, nil
	}
	if err := m.tls.ReissueNodeCert(m.nodeID, MergeAddresses(CertAddresses(leaf), missing), CertRoleManager); err != nil {
		return false, fmt.Errorf("reissue node cert for this manager's addresses: %w", err)
	}
	slog.Info("node certificate reissued for this manager's addresses", "component", "cluster", "node_id", m.nodeID, "added", missing)
	if err := m.tls.ReloadNodeCert(); err != nil {
		return true, fmt.Errorf("present the reissued node cert: %w", err)
	}
	return true, nil
}

// ensureCAKey guarantees this node has the CA private key on disk so it can sign
// node certs: as leader, for joins, and on any manager once, to give its own
// certificate the manager role (EnsureRoleCert). If the key lives only in
// replicated FSM state (this node joined the cluster rather than founding the
// CA), it is materialized to disk on demand — so followers don't carry a loose
// ca.key file until they actually need to sign. The key materialized is the key
// of the CA ca.crt starts with: in a CA rotation replicated state holds two
// pairs, and from promote on names the next one as the cluster's only after the
// record. Returns ErrCAKeyUnavailable when the key exists neither on disk nor in
// the FSM, which is genuinely unrecoverable without operator action.
func (m *Manager) ensureCAKey() error {
	if m.tls.HasCAKey() {
		return nil
	}
	if m.raft == nil {
		return ErrCAKeyUnavailable
	}
	// ApplyClusterCA rewrites ca.crt under this lock: the key written here
	// pairs with the ca.crt read here.
	m.caApplyMu.Lock()
	defer m.caApplyMu.Unlock()
	state := m.raft.GetFSM().GetState()
	mat, matErr := caMaterialOf(state)
	// A node missing ca.key can also be missing ca.crt (never happens for a
	// joined node, but cheap insurance): restore it as the rotation's phase
	// has it.
	if matErr == nil && !m.tls.HasCA() {
		if err := m.tls.SaveCACert(mat.TrustPEM()); err != nil {
			return fmt.Errorf("materialize CA cert: %w", err)
		}
	}
	crt, _ := m.tls.LoadCACert()
	certs := pemCertificates(crt)
	if len(certs) == 0 {
		return ErrCAKeyUnavailable
	}
	first := CAPin(certs[0].RawSubjectPublicKeyInfo)
	var pairs []*CAPair
	if matErr == nil {
		pairs = append(pairs, mat.Disk, mat.Sign)
	}
	if next, err := ParseCAPair([]byte(state.Config[configKeyCANextCert]), []byte(state.Config[configKeyCANextKey])); err == nil {
		pairs = append(pairs, next)
	}
	for _, ca := range pairs {
		if ca.Pin() != first {
			continue
		}
		if err := m.tls.SaveCAKey(ca.KeyPEM); err != nil {
			return fmt.Errorf("materialize CA key: %w", err)
		}
		slog.Info("materialized cluster CA key from replicated state", "component", "cluster")
		return nil
	}
	return ErrCAKeyUnavailable
}

// ProxySecret returns the CA-derived internal proxy secret, sha256(ca.crt):
// what nodes sign with until the replicated secret takes over, accepted for
// legacyProxyGrace after (ApplyProxySecrets). Returns empty if TLS is not
// configured. Its only reader is ApplyProxySecrets.
//
// Cached after the first successful derivation (proxySecretCache), from when
// the proxy middleware read it on every cross-node request — the previous
// implementation read the CA cert off disk and SHA256'd it on every call,
// adding two allocations and one syscall per proxied request. The CA changes
// only on operator-initiated rotation (10-year default; see TLSManager), and
// a rotation does not clear the cache.
func (m *Manager) ProxySecret() string {
	if m.tls == nil {
		return ""
	}
	m.proxySecretMu.RLock()
	cached := m.proxySecretCache
	m.proxySecretMu.RUnlock()
	if cached != "" {
		return cached
	}
	caCert, err := m.tls.LoadCACert()
	if err != nil {
		return ""
	}
	hash := sha256.Sum256(caCert)
	derived := hex.EncodeToString(hash[:])
	m.proxySecretMu.Lock()
	m.proxySecretCache = derived
	m.proxySecretMu.Unlock()
	return derived
}

// SetConfig stores a key-value pair in the Raft FSM config.
func (m *Manager) SetConfig(key, value string) error {
	if m.raft == nil {
		return fmt.Errorf("raft not initialized")
	}
	return m.raft.Apply(Command{
		Type:  CmdSetConfig,
		Key:   key,
		Value: mustJSON(value),
	}, 5*time.Second)
}

func (m *Manager) noteToldRemoved(id string) {
	m.toldMu.Lock()
	defer m.toldMu.Unlock()
	if m.toldRemoved == nil {
		m.toldRemoved = map[string]time.Time{}
	}
	m.toldRemoved[id] = time.Now()
}

func (m *Manager) wasToldRemoved(id string) bool {
	m.toldMu.Lock()
	defer m.toldMu.Unlock()
	_, ok := m.toldRemoved[id]
	return ok
}

// clockSkewWarn is how far a node's ping time may be off the clock of the
// manager it pings — the leader, for a manager; every manager, for an agent —
// before that manager says so: the internal-proxy window is thirty seconds,
// and past it every streamed relay to the node is refused.
const clockSkewWarn = 20 * time.Second

// noteClockSkew warns, at most every ten minutes per node, of a node whose
// ping carries a time far from this node's clock.
func (m *Manager) noteClockSkew(nodeID string, pingUnix int64) {
	if pingUnix <= 0 {
		return
	}
	skew := time.Since(time.Unix(pingUnix, 0))
	if skew < 0 {
		skew = -skew
	}
	if skew < clockSkewWarn {
		return
	}
	m.skewMu.Lock()
	defer m.skewMu.Unlock()
	if last, ok := m.skewWarned[nodeID]; ok && time.Since(last) < 10*time.Minute {
		return
	}
	if m.skewWarned == nil {
		m.skewWarned = map[string]time.Time{}
	}
	m.skewWarned[nodeID] = time.Now()
	slog.Warn("a node's clock is far from this one's: relays to it are refused past thirty seconds — check NTP on both",
		"component", "cluster", "node_id", nodeID, "skew", skew.Round(time.Second).String())
}

// RemoveAgentsForDisband removes every agent, then waits up to wait for each
// that was online to be told — removal is the one word an agent understands,
// and a disbanded cluster has no leader left to say it. It returns the names
// of the agents not told: offline ones, and any whose stream did not end in
// time. Leader only.
func (m *Manager) RemoveAgentsForDisband(wait time.Duration) ([]string, error) {
	if m.raft == nil || !m.raft.IsLeader() {
		return nil, ErrNotLeader
	}
	type agent struct {
		id, name string
		online   bool
	}
	// Read before the removals: RemoveNode drops each agent's heartbeat.
	health := m.heartbeat.CheckHealth()
	var agents []agent
	for id, n := range m.raft.GetFSM().GetState().Nodes {
		if !n.IsManager() {
			name := n.Name
			if name == "" {
				name = id
			}
			agents = append(agents, agent{id, name, health[id] == StatusOnline})
		}
	}
	for _, a := range agents {
		if err := m.RemoveNode(a.id); err != nil {
			return nil, fmt.Errorf("remove agent %s: %w", a.name, err)
		}
	}
	for deadline := time.Now().Add(wait); time.Now().Before(deadline); time.Sleep(200 * time.Millisecond) {
		waiting := false
		for _, a := range agents {
			if a.online && !m.wasToldRemoved(a.id) {
				waiting = true
			}
		}
		if !waiting {
			break
		}
	}
	var notTold []string
	for _, a := range agents {
		if !a.online || !m.wasToldRemoved(a.id) {
			notTold = append(notTold, a.name)
		}
	}
	sort.Strings(notTold)
	return notTold, nil
}

// Disband is invoked by the leader to dissolve the cluster. It applies a
// replicated CmdDisband log entry; every node's FSM.Apply then fires the
// registered onDisband callback to perform local cleanup and exit. Returns
// an error if this node isn't the leader or if replication times out.
func (m *Manager) Disband(timeout time.Duration) error {
	if m.raft == nil {
		return fmt.Errorf("raft not initialized")
	}
	if !m.raft.IsLeader() {
		return fmt.Errorf("disband must be initiated on the leader")
	}
	return m.raft.Apply(Command{
		Type: CmdDisband,
		Key:  m.nodeID,
	}, timeout)
}

// SetOnDisband wires a callback that fires on every node when a CmdDisband
// log entry is applied to the local FSM. Call immediately after Init/Start
// so it's in place before any replayed log entries reach this node.
func (m *Manager) SetOnDisband(cb func(fromNodeID string)) {
	if m.raft == nil {
		return
	}
	m.raft.GetFSM().SetOnDisband(cb)
}

// SetOnCredentialChange wires a callback that fires on every node when an
// account's password or 2FA secret changes in the FSM.
func (m *Manager) SetOnCredentialChange(cb func(acct AdminAccount)) {
	if m == nil || m.raft == nil {
		return
	}
	m.raft.GetFSM().SetOnCredentialChange(cb)
}

// SetAccount proposes an account upsert to the Raft cluster.
// Only the leader can apply this; returns ErrNotLeader on followers.
func (m *Manager) SetAccount(acct AdminAccount) error {
	if m.raft == nil {
		return fmt.Errorf("raft not initialized")
	}
	acct.UpdatedAt = time.Now().Unix()
	return m.raft.Apply(Command{
		Type:  CmdSetAccount,
		Key:   acct.Username,
		Value: mustJSON(acct),
	}, 5*time.Second)
}

// DeleteAccount proposes an account deletion to the Raft cluster.
func (m *Manager) DeleteAccount(username string) error {
	if m.raft == nil {
		return fmt.Errorf("raft not initialized")
	}
	return m.raft.Apply(Command{
		Type: CmdDeleteAccount,
		Key:  username,
	}, 5*time.Second)
}

// GetAccount returns an account from the FSM state, or nil.
func (m *Manager) GetAccount(username string) *AdminAccount {
	if m.raft == nil {
		return nil
	}
	return m.raft.GetFSM().GetAccount(username)
}

// SetRecoveryCodes replicates a user's 2FA recovery-code hash list through Raft
// (leader-only; followers get ErrNotLeader). An empty slice clears them.
func (m *Manager) SetRecoveryCodes(username string, hashes []string) error {
	if m.raft == nil {
		return fmt.Errorf("raft not initialized")
	}
	return m.raft.Apply(Command{
		Type:  CmdSetRecoveryCodes,
		Key:   username,
		Value: mustJSON(hashes),
	}, 5*time.Second)
}

// GetRecoveryCodes returns a user's recovery-code hashes from the FSM, or nil.
func (m *Manager) GetRecoveryCodes(username string) []string {
	if m.raft == nil {
		return nil
	}
	return m.raft.GetFSM().GetRecoveryCodes(username)
}

// GetAccounts returns all accounts from the FSM state.
func (m *Manager) GetAccounts() map[string]*AdminAccount {
	if m.raft == nil {
		return nil
	}
	return m.raft.GetFSM().GetState().Accounts
}

// SeedAdminFromDB copies the local admin row — account and 2FA recovery codes —
// into the FSM. It is for the one moment the local row is authoritative: a
// cluster being created from this node. Recovery codes used to be left behind,
// and once the account lived in the FSM, login read the FSM's empty list, so
// every code the operator had saved stopped working. Returns false with a nil
// error when there is no local admin to copy.
func (m *Manager) SeedAdminFromDB(db *sql.DB) (bool, error) {
	var username, passwordHash string
	var totpSecret, recoveryCodes sql.NullString
	var credentialsAt int64
	err := db.QueryRow("SELECT username, password, totp_secret, recovery_codes, credentials_at FROM admin ORDER BY id LIMIT 1").
		Scan(&username, &passwordHash, &totpSecret, &recoveryCodes, &credentialsAt)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("read local admin: %w", err)
	}
	// With its credential epoch: the tokens the standalone panel refused
	// must not start working again because the account moved here.
	if err := m.SetAccount(AdminAccount{Username: username, Password: passwordHash, TOTPSecret: totpSecret.String, CredentialsAt: credentialsAt}); err != nil {
		return false, err
	}
	var hashes []string
	if recoveryCodes.Valid && recoveryCodes.String != "" {
		if err := json.Unmarshal([]byte(recoveryCodes.String), &hashes); err != nil {
			return true, fmt.Errorf("read local recovery codes: %w", err)
		}
	}
	if len(hashes) > 0 {
		if err := m.SetRecoveryCodes(username, hashes); err != nil {
			return true, fmt.Errorf("seed recovery codes: %w", err)
		}
	}
	return true, nil
}

// SyncAccountFromDB imports a local DB account into Raft (used on init/join).
func (m *Manager) SyncAccountFromDB(username, passwordHash, totpSecret string) error {
	return m.SetAccount(AdminAccount{
		Username:   username,
		Password:   passwordHash,
		TOTPSecret: totpSecret,
	})
}

// mustJSON encodes a Raft command payload.
//
// The error used to be discarded outright, which is the worst option available:
// a failed marshal yields a nil Value, the command is still applied, and the
// FSM records an empty entry for a key that looked like it was written. Every
// value passed today (strings, Node, AdminAccount) is marshalable, so this
// should never fire — but if it ever does, a log line is what turns silent
// state corruption into something an operator can see.
func mustJSON(v interface{}) json.RawMessage {
	data, err := json.Marshal(v)
	if err != nil {
		slog.Error("failed to encode raft command payload — the FSM entry will be empty",
			"component", "cluster", "type", fmt.Sprintf("%T", v), "error", err)
		return nil
	}
	return data
}

// GetRaft returns the Raft node (for gRPC server to read FSM).
func (m *Manager) GetRaft() *RaftNode {
	return m.raft
}

// GetHeartbeat returns the heartbeat manager.
func (m *Manager) GetHeartbeat() *HeartbeatManager {
	return m.heartbeat
}

// GetEvents returns the event bus.
func (m *Manager) GetEvents() *EventBus {
	return m.events
}

// UpdateNodeLabels sets labels on a node (leader-only).
func (m *Manager) UpdateNodeLabels(nodeID string, labels map[string]string) error {
	if m.raft == nil || !m.raft.IsLeader() {
		return ErrNotLeader
	}
	// Verify node exists
	state := m.raft.GetFSM().GetState()
	node, exists := state.Nodes[nodeID]
	if !exists {
		return ErrNodeNotFound
	}
	nodeName := node.Name

	// Send only ID and Labels to avoid overwriting concurrent changes to other fields.
	// The FSM's applyUpdateNode merges non-zero fields only.
	update := Node{ID: nodeID, Labels: labels}
	data, _ := json.Marshal(update)
	if err := m.raft.Apply(Command{
		Type:  CmdUpdateNode,
		Value: data,
	}, 5*time.Second); err != nil {
		return fmt.Errorf("update labels: %w", err)
	}

	m.events.Emit(EventNodeLabelsUpdate, nodeID, nodeName, fmt.Sprintf("labels updated: %v", labels))
	return nil
}

// TransferLeadership transfers Raft leadership to the specified node.
func (m *Manager) TransferLeadership(targetNodeID string) error {
	if m.raft == nil || !m.raft.IsLeader() {
		return ErrNotLeader
	}
	if targetNodeID == m.nodeID {
		return fmt.Errorf("already the leader")
	}

	state := m.raft.GetFSM().GetState()
	target, exists := state.Nodes[targetNodeID]
	if !exists {
		return ErrNodeNotFound
	}
	if target.Status != StatusOnline {
		return fmt.Errorf("target node is not online")
	}

	if err := m.raft.TransferLeadership(targetNodeID); err != nil {
		return fmt.Errorf("transfer leadership: %w", err)
	}

	m.events.Emit(EventLeaderChanged, targetNodeID, target.Name, fmt.Sprintf("leadership transferred from %s", m.nodeName))
	return nil
}

// RenameCluster sets the cluster's display name. The name is FSM config
// ("cluster_name"): status, the join response and the CLI all read it from
// there, while config.yaml keeps the name a node joined with. CmdSetConfig is
// a command every version applies, so a cluster mid rolling update takes it.
func (m *Manager) RenameCluster(name string) error {
	if m.raft == nil || !m.raft.IsLeader() {
		return ErrNotLeader
	}
	nameJSON, err := json.Marshal(name)
	if err != nil {
		return err
	}
	if err := m.raft.Apply(Command{
		Type:  CmdSetConfig,
		Key:   "cluster_name",
		Value: nameJSON,
	}, 5*time.Second); err != nil {
		return fmt.Errorf("set cluster name: %w", err)
	}
	return nil
}

// MetricsCollector is a function that collects local system metrics.
type MetricsCollector func() (cpuPercent, memPercent, diskPercent float64, containerCount int)

// StartLocalMetrics starts a goroutine that periodically collects local metrics.
// On the leader, metrics are recorded locally. On followers, metrics are sent
// to the leader via gRPC heartbeat streaming.
func (m *Manager) StartLocalMetrics(collector MetricsCollector) {
	safe.Go("cluster-local-metrics", func() {
		ticker := time.NewTicker(metricsStreamSendInterval)
		defer ticker.Stop()

		var grpcStream pb.ClusterService_HeartbeatClient
		var grpcClient *GRPCClient
		var streamCancel context.CancelFunc
		var connectedLeaderAddr string
		var dialFailures int
		var dialSkipCount int

		closeStream := func() {
			if streamCancel != nil {
				streamCancel()
			}
			if grpcClient != nil {
				grpcClient.Close()
			}
			grpcStream = nil
			grpcClient = nil
			streamCancel = nil
			connectedLeaderAddr = ""
			dialFailures = 0
		}

		collect := func() {
			cpu, mem, disk, containers := collector()
			metrics := &NodeMetrics{
				NodeID:         m.nodeID,
				CPUPercent:     cpu,
				MemoryPercent:  mem,
				DiskPercent:    disk,
				ContainerCount: containers,
				Version:        m.version,
				Timestamp:      time.Now().Unix(),
			}

			// Always record locally
			m.heartbeat.RecordHeartbeat(metrics)

			// If follower, also send to leader via gRPC
			if m.raft != nil && !m.raft.IsLeader() {
				// A certificate moved to another CA is shown on a new
				// connection: the leader goes by the CA behind the one its
				// heartbeat stream came in on (ApplyClusterCA).
				select {
				case <-m.hbReconnect:
					if grpcStream != nil {
						closeStream()
					}
				default:
				}

				leaderAddr := m.raft.LeaderGRPCAddress()

				// If leader changed, close old stream
				if grpcStream != nil && leaderAddr != connectedLeaderAddr {
					slog.Info("leader changed, reconnecting heartbeat", "component", "cluster", "old_leader", connectedLeaderAddr, "new_leader", leaderAddr)
					closeStream()
				}

				if grpcStream == nil && leaderAddr != "" {
					// Skip dial attempts during backoff (non-blocking)
					if dialFailures > 0 {
						backoffTicks := 1 << min(dialFailures, 5)
						dialSkipCount++
						if dialSkipCount < backoffTicks {
							return // skip this tick
						}
						dialSkipCount = 0
					}

					client, err := DialNode(leaderAddr, m.tls)
					if err != nil {
						dialFailures++
						slog.Warn("heartbeat dial failed", "component", "cluster", "error", err)
						return
					}
					ctx, cancel := context.WithCancel(context.Background())
					stream, err := client.client.Heartbeat(ctx)
					if err != nil {
						cancel()
						client.Close()
						dialFailures++
						slog.Warn("heartbeat stream failed", "component", "cluster", "error", err)
						return
					}
					// Drain the leader's pongs. Heartbeat is a BIDIRECTIONAL
					// stream and the leader answers every ping
					// (grpc_server.go), but nothing here ever reads the
					// replies — and HTTP/2 only returns stream-level flow
					// control credit when the application actually reads. So
					// the unread pongs fill the follower's receive window and
					// the leader's Send() eventually blocks forever, inside
					// the branch that handles a received ping, which means the
					// leader's own idle timeout and context checks never get
					// evaluated again. Both ends then wedge with nothing
					// logged: the follower's Send() blocks too once the
					// leader stops reading, its collect() loop stops, and it
					// marks ITSELF offline. Restarting was the only recovery.
					//
					// This goroutine only ever cancels the stream context —
					// grpcStream/grpcClient stay owned by this collect()
					// goroutine, which is what keeps them lock-free.
					//
					// Reading also recovers the stream's real termination
					// status. The Send path can only ever report "EOF" — gRPC
					// collapses a broken client-stream write to io.EOF and
					// expects the receive side to supply the reason — so
					// without this the log never says *why* a heartbeat
					// stream died (idle timeout? leader stepping down?).
					safe.Go("cluster-heartbeat-drain", func() {
						for {
							if _, rerr := stream.Recv(); rerr != nil {
								// ctx.Err() != nil means closeStream cancelled
								// us — a leader change or shutdown, not a
								// failure. Only a peer-side termination earns
								// a line, or this warns on every normal
								// reconnect.
								if ctx.Err() == nil && !errors.Is(rerr, io.EOF) {
									slog.Warn("heartbeat stream closed", "component", "cluster", "error", rerr)
								}
								// Cancelling surfaces as a Send error on the
								// next tick, and the existing path redials.
								cancel()
								return
							}
						}
					})

					grpcClient = client
					grpcStream = stream
					streamCancel = cancel
					connectedLeaderAddr = leaderAddr
					dialFailures = 0
				}

				if grpcStream != nil {
					ping := &pb.HeartbeatPing{
						NodeId:         m.nodeID,
						CpuPercent:     cpu,
						MemoryPercent:  mem,
						ContainerCount: int32(containers),
						DiskPercent:    disk,
						Version:        m.version,
						Timestamp:      metrics.Timestamp,
						Capabilities:   m.heartbeatCapabilities(),
						// The leader promotes this node only once it shows
						// its Raft has caught up (promotionReady).
						RaftAppliedIndex: proto.Uint64(m.raft.AppliedIndex()),
						// The CAs this node trusts, which a CA rotation's
						// steps wait on.
						CaTrustPins: m.tls.TrustPins(),
						// The newest generation of the managers' secret
						// this node accepts, which a re-rotation's switch
						// waits on.
						ProxyGeneration: proto.Int64(m.ProxyGeneration()),
						// Every address this manager is reached at, on
						// every ping: the leader writes a change into this
						// node's record (syncNodeAddresses).
						Addresses: m.selfAddresses(),
						// The agents this manager reaches, which the
						// leader weighs to hand its role over
						// (MaybePreferLeader).
						ReachableAgents: m.reachableAgents(),
					}
					// The JWT key generation this manager runs, reported
					// only once something applies a new one.
					if m.jwtApplierSet.Load() {
						ping.JwtGeneration = proto.Int64(m.jwtRunning.Load())
					}
					err := grpcStream.Send(ping)
					if err != nil {
						slog.Warn("heartbeat send failed", "component", "cluster", "error", err)
						closeStream()
					}
				}
			} else if grpcStream != nil {
				// Became leader, close follower stream
				closeStream()
			}
		}

		collect() // immediate first collection
		// A follower streams to a new leader once it learns of it, not at its
		// next send: until it pings, that leader lists it offline (GetNodes)
		// and holds a task run back for it (TasksReady). A manager that just
		// joined starts the same way, once it knows its leader. Only a change
		// of leader acts; a stream failing to the same one keeps the send
		// schedule and its backoff.
		follow := time.NewTicker(leaderFollowCheck)
		defer follow.Stop()
		var seenLeader string
		for {
			select {
			case <-ticker.C:
				collect()
			case <-follow.C:
				if m.raft == nil {
					continue
				}
				if m.raft.IsLeader() {
					seenLeader = ""
					continue
				}
				id := m.raft.LeaderID()
				if id == "" || id == seenLeader {
					continue
				}
				// A manager catching up may know its leader's ID before its
				// FSM has the leader's record: looked at again next time.
				addr := m.raft.LeaderGRPCAddress()
				if addr == "" {
					continue
				}
				seenLeader = id
				if addr != connectedLeaderAddr {
					// A new leader is a new target: nothing to back off from.
					dialFailures, dialSkipCount = 0, 0
					collect()
				}
			case <-m.heartbeat.Done():
				closeStream()
				return
			}
		}
	})
}

// Shutdown gracefully stops all cluster services.
func (m *Manager) Shutdown() {
	m.shutdown(true)
}

// ShutdownForDisband stops this manager once a disband has committed. The
// leader first makes the other managers learn that it committed: a follower
// applies an entry only when an AppendEntries carries the commit index past
// it, and Raft sends one with the next entry or after CommitTimeout (a second
// here), never with a heartbeat. A leader that stopped at once left them
// holding a disband they never applied: of two managers, the one left could
// not commit alone and stayed in a cluster of one, and of more, a follower
// made leader stopped as fast in its turn. A barrier is that next entry.
// It commits on a majority, so it proves only that a majority took the
// disband in; the leader then gives the rest up to disbandStreamWait (see
// awaitManagersStopped) and names any that did not. One left behind needs
// 'sfpanel cluster leave' (forced) or a forced disband on its own server.
// Nobody is handed leadership either: every manager is leaving.
func (m *Manager) ShutdownForDisband() {
	if m.raft != nil && m.raft.IsLeader() {
		if err := m.raft.Barrier(5 * time.Second); err != nil {
			slog.Warn("could not confirm that the other managers learned of the disband", "component", "cluster", "error", err)
		} else {
			m.awaitManagersStopped(disbandStreamWait)
		}
	}
	m.shutdown(false)
}

// disbandStreamWait bounds how long a disband's leader waits for the other
// managers to stop. A variable so that a test can shorten it.
var disbandStreamWait = 5 * time.Second

// awaitManagersStopped waits, up to bound, until no other manager voter has a
// heartbeat stream open to this leader. Each closes its stream as it applies
// the disband and stops; one still running meanwhile receives this leader's
// entries, so one that lagged can catch up. Those still streaming at the
// bound are logged by name.
func (m *Manager) awaitManagersStopped(bound time.Duration) {
	var others []string
	for id, n := range m.raft.GetFSM().GetState().Nodes {
		if id != m.nodeID && n.IsManager() && n.Role == RoleVoter {
			others = append(others, id)
		}
	}
	streaming := func() []string {
		var open []string
		for _, id := range others {
			if m.heartbeat.Streaming(id) {
				open = append(open, id)
			}
		}
		return open
	}
	deadline := time.Now().Add(bound)
	for {
		open := streaming()
		if len(open) == 0 {
			return
		}
		if !time.Now().Before(deadline) {
			sort.Strings(open)
			slog.Warn("disband: these managers had not stopped when the leader did; each needs a forced leave or a forced disband on its own server",
				"component", "cluster", "managers", open)
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func (m *Manager) shutdown(transferLeadership bool) {
	if m.heartbeat != nil {
		m.heartbeat.Stop()
	}
	// The stop ends the agent probe; it is gone before the manager is.
	m.reachWG.Wait()

	// If we're the leader, try to transfer leadership before shutting down.
	// The target comes from live heartbeat health, not the FSM's stale status,
	// and must be a manager voter: the first online node used to be taken,
	// and a transfer to a non-voter fails with no second try.
	if transferLeadership && m.raft != nil && m.raft.IsLeader() {
		if target := m.pickTransferTarget(); target != "" {
			slog.Info("transferring leadership before shutdown", "component", "cluster", "target", target)
			if err := m.raft.TransferLeadership(target); err != nil {
				slog.Error("leadership transfer failed", "component", "cluster", "error", err)
			} else {
				slog.Info("leadership transferred", "component", "cluster", "target", target)
			}
		}
	}

	if m.connPool != nil {
		m.connPool.Close()
	}
	if m.raft != nil {
		m.raft.Shutdown()
	}
	slog.Info("cluster manager stopped", "component", "cluster")
}

// GetConfig returns the current cluster config for writing to YAML.
func (m *Manager) GetConfig() *config.ClusterConfig {
	clusterName := ""
	if m.raft != nil {
		state := m.raft.GetFSM().GetState()
		clusterName = state.Config["cluster_name"]
	}
	// Start from the live in-memory config so fields like RaftTLS + APIPort
	// set during Init (e.g. manager.go:93 sets RaftTLS=true) round-trip back
	// to the handler and get persisted. Previously this returned a
	// hand-assembled struct missing those fields, which silently clobbered
	// raft_tls=false on the leader's config.yaml and broke Raft handshakes
	// after a restart.
	out := *m.config
	out.Enabled = true
	out.Name = clusterName
	out.NodeID = m.nodeID
	out.NodeName = m.nodeName
	return &out
}

func (m *Manager) onNodeStatusChange(nodeID string, status NodeStatus) {
	if m.raft == nil || !m.raft.IsLeader() {
		return
	}
	// The monitor tells what is new to this process. A panel that has just
	// started hears every node for the first time, and a manager that leads
	// again had all of them for gone: what the cluster knows already is no
	// change, and a list of recent events is not to say that it was.
	if node := m.raft.GetFSM().GetNode(nodeID); node == nil || node.Status == status {
		return
	}

	update := Node{ID: nodeID, Status: status}
	data, _ := json.Marshal(update)
	if applyErr := m.raft.Apply(Command{
		Type:  CmdUpdateNode,
		Value: data,
	}, 5*time.Second); applyErr != nil {
		// Lost leadership during the apply, or FSM rejected. Either way the
		// status update never replicated — log loudly so an operator can
		// reconcile manually if needed (the heartbeat manager will retry
		// next time the same node flips state).
		slog.Warn("status-change apply failed (stale-leader suspect)",
			"component", "cluster", "node_id", nodeID, "status", status, "error", applyErr)
	}

	// Emit event for status transitions
	nodeName := ""
	if state := m.raft.GetFSM().GetState(); state.Nodes[nodeID] != nil {
		nodeName = state.Nodes[nodeID].Name
	}
	switch status {
	case StatusOnline:
		m.events.Emit(EventNodeOnline, nodeID, nodeName, "node is online")
	case StatusSuspect:
		m.events.Emit(EventNodeSuspect, nodeID, nodeName, "node is suspect (heartbeat delayed)")
	case StatusOffline:
		m.events.Emit(EventNodeOffline, nodeID, nodeName, "node is offline (heartbeat timeout)")
	}
}

// UpdateNodeAddress updates the API and gRPC addresses of a node (leader-only).
func (m *Manager) UpdateNodeAddress(nodeID, apiAddr, grpcAddr string) error {
	if m.raft == nil || !m.raft.IsLeader() {
		return ErrNotLeader
	}
	// Verify node exists
	state := m.raft.GetFSM().GetState()
	node, exists := state.Nodes[nodeID]
	if !exists {
		return ErrNodeNotFound
	}
	nodeName := node.Name

	// Send only ID and address fields to avoid overwriting concurrent changes.
	// The FSM's applyUpdateNode merges non-zero fields only.
	update := Node{ID: nodeID, APIAddress: apiAddr, GRPCAddress: grpcAddr}
	data, _ := json.Marshal(update)
	if err := m.raft.Apply(Command{
		Type:  CmdUpdateNode,
		Value: data,
	}, 5*time.Second); err != nil {
		return fmt.Errorf("update address: %w", err)
	}

	m.events.Emit(EventNodeAddress, nodeID, nodeName, fmt.Sprintf("address updated: api=%s grpc=%s", apiAddr, grpcAddr))
	return nil
}
