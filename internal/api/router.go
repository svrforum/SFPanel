package api

import (
	"context"
	"database/sql"
	"embed"
	"log/slog"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"github.com/labstack/echo/v4"
	echoMw "github.com/labstack/echo/v4/middleware"
	mw "github.com/svrforum/SFPanel/internal/api/middleware"
	"github.com/svrforum/SFPanel/internal/api/response"
	"github.com/svrforum/SFPanel/internal/auth"
	"github.com/svrforum/SFPanel/internal/cluster"
	commonExec "github.com/svrforum/SFPanel/internal/common/exec"
	"github.com/svrforum/SFPanel/internal/common/platform"
	"github.com/svrforum/SFPanel/internal/common/safe"
	"github.com/svrforum/SFPanel/internal/config"
	sfdb "github.com/svrforum/SFPanel/internal/db"
	"github.com/svrforum/SFPanel/internal/docker"
	featureAgentInstall "github.com/svrforum/SFPanel/internal/feature/agentinstall"
	featureAI "github.com/svrforum/SFPanel/internal/feature/ai"
	featureAlert "github.com/svrforum/SFPanel/internal/feature/alert"
	featureAppstore "github.com/svrforum/SFPanel/internal/feature/appstore"
	"github.com/svrforum/SFPanel/internal/feature/attention"
	featureAudit "github.com/svrforum/SFPanel/internal/feature/audit"
	featureAuth "github.com/svrforum/SFPanel/internal/feature/auth"
	featureCluster "github.com/svrforum/SFPanel/internal/feature/cluster"
	featureCompose "github.com/svrforum/SFPanel/internal/feature/compose"
	featureCron "github.com/svrforum/SFPanel/internal/feature/cron"
	featureDisk "github.com/svrforum/SFPanel/internal/feature/disk"
	featureDocker "github.com/svrforum/SFPanel/internal/feature/docker"
	featureFiles "github.com/svrforum/SFPanel/internal/feature/files"
	featureFirewall "github.com/svrforum/SFPanel/internal/feature/firewall"
	featureLanScan "github.com/svrforum/SFPanel/internal/feature/lanscan"
	featureLogs "github.com/svrforum/SFPanel/internal/feature/logs"
	featureMonitor "github.com/svrforum/SFPanel/internal/feature/monitor"
	featureNetwork "github.com/svrforum/SFPanel/internal/feature/network"
	featurePackages "github.com/svrforum/SFPanel/internal/feature/packages"
	"github.com/svrforum/SFPanel/internal/feature/portmap"
	featureProcess "github.com/svrforum/SFPanel/internal/feature/process"
	featureServerAgents "github.com/svrforum/SFPanel/internal/feature/serveragents"
	featureServices "github.com/svrforum/SFPanel/internal/feature/services"
	featureSettings "github.com/svrforum/SFPanel/internal/feature/settings"
	featureSystem "github.com/svrforum/SFPanel/internal/feature/system"
	featureTaskJob "github.com/svrforum/SFPanel/internal/feature/taskjob"
	featureTasks "github.com/svrforum/SFPanel/internal/feature/tasks"
	featureTerminal "github.com/svrforum/SFPanel/internal/feature/terminal"
	featureWS "github.com/svrforum/SFPanel/internal/feature/websocket"
	"github.com/svrforum/SFPanel/internal/monitor"
	"github.com/svrforum/SFPanel/internal/paneltls"
	"github.com/svrforum/SFPanel/internal/tasks"
)

// healthHandler reports readiness (not just liveness): 200 when the SQLite
// store is reachable, 503 when a ping fails (locked / unwritable / corrupt DB),
// so a reverse proxy / load balancer / uptime monitor sees the panel as
// unhealthy even though the process is alive. Bounded so a stuck DB can't hang
// the probe. Stays public (no auth) — it's consumed by infra, not the SPA.
func healthHandler(db *sql.DB, version string) echo.HandlerFunc {
	return func(c echo.Context) error {
		ctx, cancel := context.WithTimeout(c.Request().Context(), 2*time.Second)
		defer cancel()
		if err := db.PingContext(ctx); err != nil {
			return Fail(c, http.StatusServiceUnavailable, response.ErrInternalError, "database unreachable")
		}
		return OK(c, map[string]string{"status": "ok", "version": version})
	}
}

// NewRouter wires the HTTP server and returns both the Echo instance and a
// cleanup function. The cleanup function is currently a no-op (see
// noopCleanup): all background workers are owned and torn down by
// cmd/sfpanel via the shared bgCtx, not by the router. It is still returned
// and called during graceful shutdown so the sequence stays stable if
// router-owned teardown is ever reintroduced.
//
// auditWriter is the shared *db.AsyncWriter used by the audit middleware and
// auth security-events to serialise INSERTs onto one background drain.
//
// An agent (cluster.role: agent) serves the node routes only, to requests one
// of its managers signed with the agent's key, from loopback and the addresses
// agentSources allows (nil: loopback alone). It has no login, accounts,
// cluster management or SPA: operators reach it through a manager.
//
// onManagerActivated (may be nil) is called with the manager a live init or
// join activates, for what main built before the router and holds itself.
//
// lanScan is the LAN scan handler main built and runs the scan scheduler
// on, so a scheduled scan and one the operator starts share one lock; nil
// builds one without a scheduler.
func NewRouter(database *sql.DB, auditWriter *sfdb.AsyncWriter, alertManager *featureAlert.Manager, lanScan *featureLanScan.Handler, cfg *config.Config, webFS embed.FS, version string, clusterMgr *cluster.Manager, cfgPath string, liveActivate cluster.LiveActivateFunc, dockerConn *docker.Lazy, agentSources func(net.IP) bool, onManagerActivated func(*cluster.Manager)) (*echo.Echo, func()) {
	// Every signer and verifier reads the token key from auth.JWTSecret at the
	// moment of use, so a cluster join can swap it without a restart. Seed it
	// here, where all of them are wired.
	auth.SetJWTSecret(cfg.Auth.JWTSecret)
	agent := cfg.Cluster.IsAgent()

	e := echo.New()
	e.HideBanner = true

	// Docker is optional, and when its socket is unreachable none of the
	// /api/v1/docker or compose routes are registered at all. Echo then
	// answers them with its own {"message":"Not Found"}, which is not the
	// envelope the client parses — so every Docker page on a host without
	// Docker reported "Unknown error" instead of saying Docker is missing.
	// Unmatched API paths get the standard envelope, and the docker prefix
	// gets a reason.
	defaultErrorHandler := e.HTTPErrorHandler
	e.HTTPErrorHandler = func(err error, c echo.Context) {
		he, ok := err.(*echo.HTTPError)
		if !ok || he.Code != http.StatusNotFound || c.Response().Committed ||
			!strings.HasPrefix(c.Request().URL.Path, "/api/") {
			defaultErrorHandler(err, c)
			return
		}
		path := c.Request().URL.Path
		// Only when Docker really is missing. On a host that has it, an
		// unmatched /docker path is an ordinary typo and saying "Docker is
		// not available" would send the operator to fix the wrong thing.
		if dockerConn.Client() == nil && (strings.Contains(path, "/docker/") || strings.Contains(path, "/compose/")) {
			_ = response.Fail(c, http.StatusServiceUnavailable, response.ErrDockerUnavailable,
				"Docker is not available on this node. Install it from Packages, or check that the daemon is running.")
			return
		}
		_ = response.Fail(c, http.StatusNotFound, response.ErrNotFound, "No such endpoint")
	}

	// Source-IP extraction: trust X-Forwarded-For / X-Real-IP only when the
	// request arrives from an allowlisted upstream. Without this, a client
	// can set X-Forwarded-For: <victim-IP> on /auth/login and bypass the
	// per-IP rate limiter. Defaults to localhost-only so the same-host
	// reverse-proxy case keeps working out of the box.
	trusted := cfg.Server.TrustedProxies
	if len(trusted) == 0 {
		trusted = []string{"127.0.0.0/8", "::1/128"}
	}
	trustOpts := []echo.TrustOption{}
	for _, cidr := range trusted {
		// echo.TrustIPRange accepts a *net.IPNet; parse defensively so a
		// malformed entry doesn't take the panel down.
		if _, ipnet, err := parseCIDROrIP(cidr); err == nil {
			trustOpts = append(trustOpts, echo.TrustIPRange(ipnet))
		} else {
			// A silently dropped entry shrinks the trust list: requests via
			// that proxy then rate-limit on the proxy's own IP instead of
			// the real client's. Make the misconfiguration diagnosable.
			slog.Warn("ignoring unparseable trusted_proxies entry", "entry", cidr, "error", err)
		}
	}
	e.IPExtractor = echo.ExtractIPFromXFFHeader(trustOpts...)

	e.Use(echoMw.Recover())
	// Right inside Recover, which lets the abort of a stream ended by Shutdown
	// through to net/http.
	streams := mw.NewStreams()
	streams.EndOnShutdown(e.Server, e.TLSServer)
	e.Use(streams.Middleware())
	e.Use(mw.SessionSockets())
	// The inline theme script in index.html is allowed by hash, computed from
	// the embedded file so it can never drift out of sync with the policy.
	e.Use(mw.SecurityHeaders(mw.InlineScriptHashes(webFS)...))
	e.Use(echoMw.GzipWithConfig(echoMw.GzipConfig{
		Level:     5,
		MinLength: 1024,
	}))
	e.Use(mw.RequestLogger())
	// After the logger, so a manager refused for its address shows up, and
	// before CORS, which answers every OPTIONS itself.
	if agent {
		e.Use(mw.AgentSourceCheck(agentSources))
	}
	corsOrigins := []string{
		"http://localhost:5173",
		"tauri://localhost",
		"http://tauri.localhost",
		"https://tauri.localhost",
	}
	corsOrigins = append(corsOrigins, cfg.Server.AllowedOrigins...)
	e.Use(echoMw.CORSWithConfig(echoMw.CORSConfig{
		AllowOrigins: corsOrigins,
		AllowMethods: []string{"GET", "POST", "PUT", "DELETE", "PATCH"},
		AllowHeaders: []string{"Authorization", "Content-Type", "X-CSRF-Token"},
	}))

	cmd := commonExec.NewCommander()

	authHandler := &featureAuth.Handler{DB: database, Config: cfg, ClusterMgr: clusterMgr, AuditWriter: auditWriter}
	clusterMgr.SetOnCredentialChange(authHandler.CredentialChanged)
	auth.SetCredentialEpoch(authHandler.CredentialEpoch)
	auth.SetSessionHooks(authHandler.SessionEnded, authHandler.SessionSeen)
	dashboardHandler := &featureMonitor.Handler{Version: version, DB: database, StacksPath: cfg.Server.StacksPath, Cmd: cmd, Platform: platform.Get}

	systemHandler := &featureSystem.Handler{
		Version:     version,
		DB:          database,
		DBPath:      cfg.Database.Path,
		ConfigPath:  cfgPath,
		ComposePath: cfg.Server.StacksPath,
		// Port lets the update flow point its rollback watchdog at the
		// local health endpoint after a binary swap.
		Port:       cfg.Server.Port,
		TLSEnabled: cfg.Server.TLS.Enabled,
		TLSDir:     cfg.Server.TLS.Dir,
		TLSManaged: cfg.Server.TLS.Managed(),
		Cmd:        cmd,
		AgentMode:  agent,
	}
	systemHandler.SetClusterMgr(clusterMgr) // boot-time manager (nil if cluster disabled); updated on runtime activation below

	// Docker is connected whenever it is there: at boot if it already is, and
	// on the first request after Packages installs it, without a restart
	// (docker.Lazy). Until then the Docker routes answer DOCKER_UNAVAILABLE
	// (requireDocker below); the handlers get the client when it connects.
	dockerHandler := &featureDocker.Handler{DB: database}

	// Initialize Compose manager — scans cfg.Server.StacksPath for compose projects
	composeManager := docker.NewComposeManager(cfg.Server.StacksPath, nil)
	dockerConn.OnConnect(func(c *docker.Client) {
		dockerHandler.Docker = c
		composeManager.SetDockerClient(c)
	})
	if dockerConn.Client() == nil {
		slog.Warn("Docker not available", "error", dockerConn.Err())
	}

	// Unified port map handler — Cmd for ufw/ss, Docker (nil-safe) for DNAT.
	portmapHandler := &portmap.Handler{Cmd: cmd, Docker: dockerConn.Client,
		ContainerRules: (&featureFirewall.Handler{Cmd: cmd}).ContainerRules}
	// Stack directories hold relative bind-mount data, so their removal goes
	// through the same trash the file manager uses rather than an
	// unrecoverable RemoveAll.
	composeManager.SetTrash(featureFiles.MoveToTrash)
	composeHandler := &featureCompose.Handler{Compose: composeManager, DB: database, ComposePath: cfg.Server.StacksPath}
	composeHandler.SetClusterMgr(clusterMgr) // boot-time manager (nil if cluster disabled); updated on runtime activation below

	v1 := e.Group("/api/v1")

	// Public routes
	v1.GET("/health", healthHandler(database, version))
	// An agent has no accounts to log in to: its managers authenticate the
	// operator and sign each request with the agent's key.
	if !agent {
		v1.POST("/auth/login", authHandler.Login)
		v1.GET("/auth/setup-status", authHandler.GetSetupStatus)
		v1.POST("/auth/setup", authHandler.SetupAdmin)
		// Refresh is public (consumed by clients holding a refresh token, not
		// an access JWT). The token itself is the credential; auth is the
		// presence of a matching DB row.
		v1.POST("/auth/refresh", authHandler.Refresh)
	}

	// Cluster handler — created here so it can be referenced by the proxy
	// middleware's getter below. Route registration happens further down.
	// An agent has none: it is outside Raft, and getMgr returns nil there,
	// which also keeps every WebSocket below on this node.
	getMgr := func() *cluster.Manager { return nil }
	var clusterHandler *featureCluster.Handler
	// tasksHandler serves group tasks and runs the runs this manager leads;
	// set right below the cluster handler, which activates managers.
	var tasksHandler *featureTasks.Handler
	// installHandler starts agent installs over SSH; set with tasksHandler.
	var installHandler *featureAgentInstall.Handler
	if !agent {
		clusterHandler = &featureCluster.Handler{
			Manager:      clusterMgr,
			Config:       cfg,
			ConfigPath:   cfgPath,
			DB:           database,
			LiveActivate: liveActivate,
			Version:      version,
			// A rotated JWT key ends every session on this manager.
			EndSessions: authHandler.EndSessions,
			OnManagerActivated: func(m *cluster.Manager) {
				authHandler.SetClusterMgr(m)
				composeHandler.SetClusterMgr(m)
				// Otherwise a node that init or join makes a member without a
				// restart keeps no update quorum guard and fires every alert
				// rule, whatever node it is scoped to.
				systemHandler.SetClusterMgr(m)
				// m != nil: a nil *Manager would be a typed nil identity.
				if alertManager != nil && m != nil {
					alertManager.SetIdentity(m)
				}
				if onManagerActivated != nil {
					onManagerActivated(m)
				}
				// The task run supervisor follows a manager made at runtime;
				// the boot manager's starts below.
				if tasksHandler != nil && m != nil {
					tasksHandler.Start(context.Background())
				}
			},
		}
		// Boot path wires Manager via the struct literal above, bypassing
		// setManager — so register the manager-dependent callbacks (disband
		// self-clean) explicitly. Without this a node that booted into an existing
		// cluster never honors a replicated CmdDisband. The FSM's replay-index
		// guard makes this safe even though it runs after Raft replay has begun.
		clusterHandler.ActivateBootManager()
		getMgr = clusterHandler.GetManager

		tasksHandler = featureTasks.New(clusterHandler.GetManager, clusterHandler, auditWriter, paneltls.Self{
			TLSEnabled: cfg.Server.TLS.Enabled,
			Dir:        cfg.Server.TLS.Dir,
			CertFile:   cfg.Server.TLS.CertFile,
			CAFile:     cfg.Server.TLS.CAFile,
			Port:       cfg.Server.Port,
		})
		// A cluster update, a CA rotation, a conversion and a promotion wait
		// for a task run under way, read from this node's replicated state.
		clusterHandler.SetTaskRunsActive(tasksHandler.ActiveRun)
		// The agent installer, whose sessions and credentials live in the
		// memory of the leader that started them. It reads the manager per
		// use, so a manager made at runtime needs nothing more. An install's
		// record is a task run, which the task engine leaves to it; while one
		// is under way a task run waits, and the leader keeps its role.
		installer := featureAgentInstall.New(featureAgentInstall.NewClusterEnv(clusterHandler.GetManager, version, auditWriter, cmd))
		tasksHandler.SetInstallRuns(installer)
		clusterHandler.SetAgentInstallActive(installer.Active)
		installHandler = featureAgentInstall.NewHandler(installer, clusterHandler.GetManager, clusterHandler)
		// The boot manager, if any: ActivateBootManager does not call
		// OnManagerActivated. Outside a cluster it returns at once.
		tasksHandler.Start(context.Background())
	}

	// Protected routes
	authorized := v1.Group("")
	var localNodeIDFn func() string
	if agent {
		// The signature is all there is. No JWT: an agent has no accounts and
		// holds no cluster JWT key. No CSRF: no cookie authenticates anything
		// here. No ClusterProxy: it forwards nowhere.
		authorized.Use(mw.InternalProxyOnly())
		// The ID the leader gave it at registration; no manager to ask.
		localNodeIDFn = func() string { return cfg.Cluster.NodeID }
	} else {
		authorized.Use(mw.JWTMiddleware(auth.JWTSecret))
		authorized.Use(mw.CSRFProtect())
		// Resolve the cluster manager dynamically so init-at-runtime becomes
		// effective without a service restart. The clusterHandler keeps the
		// authoritative live pointer; we route all middleware reads through it.
		authorized.Use(mw.ClusterProxyMiddleware(func() *cluster.Manager {
			return clusterHandler.GetManager()
		}, authHandler.VerifyStepUp))
		// Resolve the local node ID lazily so a node that joined a cluster mid-
		// process (after the middleware chain was built) starts stamping
		// audit rows correctly without a restart. Mirrors the same dynamic-
		// resolution pattern as ClusterProxyMiddleware above.
		localNodeIDFn = func() string {
			if m := clusterHandler.GetManager(); m != nil {
				return m.LocalNodeID()
			}
			return ""
		}
	}
	authorized.Use(mw.AuditMiddleware(auditWriter, localNodeIDFn))
	// A migration names this node as its source by the ID its audit rows
	// carry: the live manager's, or the one an agent registered under.
	composeHandler.NodeID = localNodeIDFn
	// Settings
	settingsHandler := &featureSettings.Handler{DB: database}
	authorized.GET("/settings", settingsHandler.GetSettings)
	authorized.PUT("/settings", settingsHandler.UpdateSettings)

	if !agent {
		authorized.GET("/auth/2fa/status", authHandler.Get2FAStatus)
		authorized.POST("/auth/2fa/setup", authHandler.Setup2FA)
		authorized.POST("/auth/2fa/verify", authHandler.Verify2FA)
		authorized.DELETE("/auth/2fa", authHandler.Disable2FA)
		authorized.POST("/auth/2fa/recovery", authHandler.RegenerateRecoveryCodes)
		authorized.POST("/auth/2fa/recovery/take", authHandler.TakeRecoveryCode)
		authorized.GET("/auth/2fa/recovery/status", authHandler.GetRecoveryStatus)
		authorized.POST("/auth/change-password", authHandler.ChangePassword)
		authorized.POST("/auth/reset-password", authHandler.ResetPassword)
		authorized.POST("/auth/ws-ticket", authHandler.MintWSTicket)
		authorized.POST("/auth/logout", authHandler.Logout)
		authorized.GET("/auth/sessions", authHandler.ListDevices)
		authorized.DELETE("/auth/sessions", authHandler.EndOtherDevices)
		authorized.DELETE("/auth/sessions/:id", authHandler.EndDevice)
	}
	authorized.GET("/system/info", dashboardHandler.GetSystemInfo)
	authorized.GET("/system/metrics-history", dashboardHandler.GetMetricsHistory)
	authorized.GET("/system/overview", dashboardHandler.GetOverview)
	authorized.GET("/system/guests", dashboardHandler.ListGuests)

	// System management (update, backup, restore)
	// System tuning
	tuningHandler := &featureSystem.TuningHandler{Cmd: cmd}
	authorized.GET("/system/tuning", tuningHandler.GetTuningStatus)
	authorized.POST("/system/tuning/apply", tuningHandler.ApplyTuning)
	authorized.POST("/system/tuning/confirm", tuningHandler.ConfirmTuning)
	authorized.POST("/system/tuning/reset", tuningHandler.ResetTuning)

	// App Store. An agent has no accounts to check an advanced install's
	// password against: its manager checks it and sends its word.
	appStoreHandler := &featureAppstore.Handler{
		DB:          database,
		ComposePath: cfg.Server.StacksPath,
		Cmd:         cmd,
		AgentMode:   agent,
	}
	if !agent {
		appStoreHandler.StepUp = authHandler.VerifyStepUp
	}
	appStore := authorized.Group("/appstore")
	appStore.GET("/categories", appStoreHandler.GetCategories)
	appStore.GET("/apps", appStoreHandler.ListApps)
	appStore.GET("/apps/:id", appStoreHandler.GetApp)
	appStore.POST("/apps/:id/install", appStoreHandler.InstallApp)
	appStore.DELETE("/apps/:id", appStoreHandler.UninstallApp)
	appStore.GET("/installed", appStoreHandler.GetInstalled)
	appStore.POST("/refresh", appStoreHandler.RefreshCache)
	appStore.GET("/status", appStoreHandler.GetStatus)

	authorized.GET("/system/update-check", systemHandler.CheckUpdate)
	authorized.POST("/system/update", systemHandler.RunUpdate)
	authorized.POST("/system/backup", systemHandler.CreateBackup)
	authorized.GET("/system/tls", systemHandler.GetTLSStatus)
	authorized.GET("/system/tls/ca.crt", systemHandler.DownloadCACert)
	authorized.POST("/system/restore", systemHandler.RestoreBackup)
	// Restore from an archive already on disk, so recovering from a scheduled
	// backup does not mean downloading it out and posting it back in.
	authorized.POST("/system/restore/file", systemHandler.RestoreBackupFile)
	authorized.GET("/system/backup/schedule", systemHandler.GetBackupSchedule)
	authorized.PUT("/system/backup/schedule", systemHandler.UpdateBackupSchedule)
	authorized.POST("/system/backup/schedule/run", systemHandler.RunBackupNow)
	authorized.GET("/system/backup/files/download", systemHandler.DownloadBackupFile)
	authorized.DELETE("/system/backup/files", systemHandler.DeleteBackupFile)
	authorized.GET("/system/portmap", portmapHandler.GetPortMap)

	// What this server has to say needs the operator. Home asks every server,
	// and the leader sends what is new. Its sources are filled in below, where
	// each of them is made; an agent has no accounts and no alerts to speak of.
	evaluator := &attention.Evaluator{DB: database}
	serviceWatch := &featureServices.Watch{Cmd: cmd}
	attentionSources := attention.Sources{
		DB: database,
		Docker: func() monitor.ContainerStateClient {
			if c := dockerConn.Client(); c != nil { // a nil *Client would not be a nil interface
				return c
			}
			return nil
		},
		Services: serviceWatch.Failed,
		Filesystems: func(ctx context.Context) ([]featureDisk.Filesystem, error) {
			return featureDisk.LocalFilesystems(ctx, cmd)
		},
		Pools:       func(ctx context.Context) ([]featureDisk.Pool, error) { return featureDisk.Pools(ctx, cmd) },
		Shares:      func(ctx context.Context) ([]featureDisk.ShareState, error) { return featureDisk.Shares(ctx, cmd) },
		Arrays:      featureDisk.BrokenArrays,
		Backup:      func() (enabled, failed bool, err error) { return featureSystem.BackupState(database) },
		Certificate: paneltls.Self{TLSEnabled: cfg.Server.TLS.Enabled, Dir: cfg.Server.TLS.Dir, CertFile: cfg.Server.TLS.CertFile, Port: cfg.Server.Port}.ServedExpiry,
		Updates:     (&featurePackages.PendingWatch{Cmd: cmd}).Latest,
		FirewallOff: func() bool { return featureFirewall.OffInPublic(cmd) },
	}
	attentionHandler := &attention.Handler{Evaluator: evaluator}
	authorized.GET("/system/attention", attentionHandler.GetAttention)
	authorized.POST("/system/attention/dismiss", attentionHandler.DismissItem)
	authorized.POST("/system/attention/restore", attentionHandler.RestoreItem)

	// Cluster management (handler already created above so the proxy
	// middleware can reference it for dynamic manager resolution)
	if !agent {
		clusterGroup := authorized.Group("/cluster")
		clusterGroup.GET("/status", clusterHandler.GetStatus)
		clusterGroup.GET("/overview", clusterHandler.GetOverview)
		clusterGroup.GET("/nodes", clusterHandler.GetNodes)
		clusterGroup.POST("/token", clusterHandler.CreateToken)
		clusterGroup.GET("/tokens", clusterHandler.ListTokens)
		clusterGroup.DELETE("/tokens/:id", clusterHandler.RevokeToken)
		clusterGroup.DELETE("/nodes/:id", clusterHandler.RemoveNode)
		// A manager becomes an agent under its own ID: the leader's gates and
		// token (convert), then the node's own half, which only the leader's
		// signed call reaches (become-agent).
		clusterGroup.POST("/nodes/:id/convert", clusterHandler.ConvertNode)
		clusterGroup.POST("/become-agent", clusterHandler.BecomeAgent)
		// An agent becomes a manager under its own ID: the leader's gates and
		// token here, then the agent's own half (system/become-manager).
		clusterGroup.POST("/nodes/:id/promote", clusterHandler.PromoteNode)
		clusterGroup.PATCH("/nodes/:id/labels", clusterHandler.UpdateNodeLabels)
		clusterGroup.POST("/nodes/:id/dismiss-offline", clusterHandler.DismissOffline)
		clusterGroup.DELETE("/nodes/:id/dismiss-offline", clusterHandler.RestoreOffline)
		clusterGroup.PUT("/name", clusterHandler.RenameCluster)
		clusterGroup.PATCH("/nodes/:id/address", clusterHandler.UpdateNodeAddress)
		clusterGroup.POST("/panel-ca", clusterHandler.PublishPanelCA)
		clusterGroup.GET("/events", clusterHandler.GetEvents)
		clusterGroup.POST("/leader-transfer", clusterHandler.TransferLeadership)
		clusterGroup.POST("/init", clusterHandler.InitCluster)
		clusterGroup.POST("/join", clusterHandler.JoinCluster)
		clusterGroup.POST("/leave", clusterHandler.LeaveCluster)
		clusterGroup.POST("/disband", clusterHandler.DisbandCluster)
		clusterGroup.GET("/interfaces", clusterHandler.GetNetworkInterfaces)
		clusterGroup.POST("/update", clusterHandler.ClusterUpdate)
		// Secret rotations, driven by the leader: the JWT key (everyone signs
		// in again), the managers' internal proxy secret, the agents' keys,
		// the cluster CA (followed with GET /rotation), and its stop.
		clusterGroup.POST("/rotate/jwt", clusterHandler.RotateJWT)
		clusterGroup.POST("/rotate/proxy", clusterHandler.RotateProxy)
		clusterGroup.POST("/rotate/agent-keys", clusterHandler.RotateAgentKeys)
		clusterGroup.POST("/rotate/ca", clusterHandler.RotateCA)
		clusterGroup.POST("/rotate/ca/abort", clusterHandler.AbortCARotation)
		clusterGroup.GET("/rotation", clusterHandler.GetRotation)
		// Group tasks: definitions, and runs the leader carries out over the
		// nodes. Writes and the plan go to the leader; reads, the stream and a
		// step's output answer from this manager's replicated state, and
		// validate and format, which turn a document into its model and back,
		// answer here with no state at all. A body is
		// capped at 1 MiB: a document is at most 64 KiB, a run's inputs as
		// much together, and both are kept in every manager's state.
		taskBody := echoMw.BodyLimit("1MiB")
		clusterGroup.GET("/tasks", tasksHandler.ListTasks)
		clusterGroup.POST("/tasks", tasksHandler.CreateTask, taskBody)
		clusterGroup.POST("/tasks/validate", tasksHandler.ValidateTask, taskBody)
		clusterGroup.POST("/tasks/format", tasksHandler.FormatTask, taskBody)
		// Importing from a GitHub folder: a preview that writes nothing, and
		// the import. Both are the leader's, which calls GitHub.
		clusterGroup.POST("/tasks/import/preview", tasksHandler.PreviewImport, taskBody)
		clusterGroup.POST("/tasks/import", tasksHandler.Import, taskBody)
		clusterGroup.GET("/tasks/:id", tasksHandler.GetTask)
		clusterGroup.PUT("/tasks/:id", tasksHandler.UpdateTask, taskBody)
		clusterGroup.DELETE("/tasks/:id", tasksHandler.DeleteTask)
		clusterGroup.POST("/task-runs/plan", tasksHandler.PlanRun, taskBody)
		clusterGroup.POST("/task-runs", tasksHandler.StartRun, taskBody)
		clusterGroup.GET("/task-runs", tasksHandler.ListRuns)
		clusterGroup.GET("/task-runs/:id", tasksHandler.GetRun)
		clusterGroup.GET("/task-runs/:id/stream", tasksHandler.StreamRun)
		clusterGroup.POST("/task-runs/:id/stop", tasksHandler.StopRun, taskBody)
		clusterGroup.POST("/task-runs/:id/rerun", tasksHandler.RerunRun, taskBody)
		clusterGroup.GET("/task-runs/:id/nodes/:node/steps/:n/output", tasksHandler.StepOutput)
		// Agent installs over SSH: the start and the answers to the questions
		// its servers ask, all the leader's, as its memory holds the session.
		// Progress, history, a phase's output and stopping are the task-run
		// routes above. A body is capped at 1 MiB: a start's carries the
		// credentials, a private key among them, and up to 50 servers.
		installBody := echoMw.BodyLimit("1MiB")
		// The leader's tailnet, the devices the install form picks from.
		clusterGroup.GET("/agent-installs/tailnet", installHandler.Tailnet)
		// Saved logins the install form picks from, kept by the cluster:
		// the leader's too, so a page reads its own write. No answer holds
		// a saved secret. A login is replicated to every manager and kept up
		// to 32 times, so its body is capped at 64 KiB, which still holds
		// the largest private key with room to spare.
		loginBody := echoMw.BodyLimit("64KiB")
		clusterGroup.GET("/agent-installs/logins", installHandler.ListLogins)
		clusterGroup.POST("/agent-installs/logins", installHandler.CreateLogin, loginBody)
		clusterGroup.PUT("/agent-installs/logins/:id", installHandler.UpdateLogin, loginBody)
		clusterGroup.DELETE("/agent-installs/logins/:id", installHandler.DeleteLogin)
		clusterGroup.POST("/agent-installs", installHandler.Start, installBody)
		clusterGroup.POST("/agent-installs/:id/servers/:key/host-key", installHandler.ApproveHostKey, installBody)
		clusterGroup.POST("/agent-installs/:id/servers/:key/standalone", installHandler.ConfirmStandalone, installBody)
		clusterGroup.POST("/agent-installs/:id/proceed", installHandler.Proceed, installBody)
		clusterGroup.POST("/agent-installs/:id/servers/:key/recheck", installHandler.Recheck, installBody)
		clusterGroup.POST("/agent-installs/:id/servers/:key/revert", installHandler.Revert, installBody)
	} else {
		// An agent's half of its promotion to a manager, which the leader
		// calls (POST /cluster/nodes/:id/promote): under /system, as an agent
		// serves no /cluster route.
		promotion := &featureSystem.BecomeManagerHandler{Config: cfg, ConfigPath: cfgPath, DB: database}
		authorized.POST("/system/become-manager", promotion.BecomeManager)
	}

	// Terminal: list the caller's live PTY sessions so the UI can reattach to a
	// preserved shell (scrollback included) instead of always opening a new one.
	authorized.GET("/terminal/sessions", featureTerminal.ListSessions)
	authorized.GET("/terminal/info", featureTerminal.GetInfo)

	// Audit logs
	auditHandler := &featureAudit.Handler{DB: database, LocalNodeIDFn: localNodeIDFn}
	authorized.GET("/audit/logs", auditHandler.ListAuditLogs)
	authorized.DELETE("/audit/logs", auditHandler.ClearAuditLogs)

	// Alert system. The manager owns a background goroutine that periodically
	// evaluates rules; it's owned by main.go (started/stopped there) so the
	// docker observability dispatcher can share the same instance.
	alertHandler := &featureAlert.Handler{DB: database, Manager: alertManager}
	alerts := authorized.Group("/alerts")
	alerts.GET("/channels", alertHandler.ListChannels)
	alerts.POST("/channels", alertHandler.CreateChannel)
	alerts.PUT("/channels/:id", alertHandler.UpdateChannel)
	alerts.DELETE("/channels/:id", alertHandler.DeleteChannel)
	alerts.POST("/channels/:id/test", alertHandler.TestChannel)
	alerts.GET("/rules", alertHandler.ListRules)
	alerts.POST("/rules", alertHandler.CreateRule)
	alerts.PUT("/rules/:id", alertHandler.UpdateRule)
	alerts.DELETE("/rules/:id", alertHandler.DeleteRule)
	alerts.GET("/history", alertHandler.ListHistory)
	alerts.DELETE("/history", alertHandler.ClearHistory)
	if !agent {
		// Where the panel's own alerts go: one connection for the cluster, or
		// for this server alone, and none on an agent, which holds no bot
		// token. The managers read their own copy and the leader does the rest.
		// The bodies carry the secret and are replicated, so they are capped at
		// 64 KiB.
		connection := featureAlert.NewConnectionHandler(database, getMgr, clusterHandler.MemberNotRunning)
		connectionBody := echoMw.BodyLimit("64KiB")
		alerts.GET("/connection", connection.Get)
		alerts.PUT("/connection", connection.Put, connectionBody)
		alerts.PATCH("/connection", connection.Patch, connectionBody)
		alerts.DELETE("/connection", connection.Delete)
		alerts.POST("/connection/test", connection.Test)
		alerts.POST("/connection/telegram", connection.FindChats, connectionBody)
		attentionSources.Without2FA = authHandler.AccountsWithout2FA
		attentionSources.Connected = connection.Connected
		attentionSources.AlertsFailing = connection.Failing
		if alertManager != nil {
			alertManager.SetWatch(featureAlert.NewWatch(database, getMgr, connection, evaluator.Report))
		}
	}

	// Processes
	processesHandler := &featureProcess.Handler{}
	authorized.GET("/system/processes", processesHandler.TopProcesses)
	authorized.GET("/system/processes/list", processesHandler.ListProcesses)
	authorized.POST("/system/processes/:pid/kill", processesHandler.KillProcess)
	authorized.POST("/system/processes/:pid/renice", processesHandler.ReniceProcess)

	// Systemd services
	servicesHandler := &featureServices.Handler{Cmd: cmd}
	authorized.GET("/system/services", servicesHandler.ListServices)
	authorized.POST("/system/services/:name/start", servicesHandler.StartService)
	authorized.POST("/system/services/:name/stop", servicesHandler.StopService)
	authorized.POST("/system/services/:name/restart", servicesHandler.RestartService)
	authorized.POST("/system/services/:name/enable", servicesHandler.EnableService)
	authorized.POST("/system/services/:name/disable", servicesHandler.DisableService)
	authorized.GET("/system/services/:name/logs", servicesHandler.ServiceLogs)
	authorized.GET("/system/services/:name/deps", servicesHandler.GetServiceDeps)
	authorized.GET("/system/services/:name/cat", servicesHandler.GetServiceUnit)

	// File manager routes
	filesHandler := &featureFiles.Handler{DB: database}
	files := authorized.Group("/files")
	files.GET("", filesHandler.ListDir)
	files.GET("/read", filesHandler.ReadFile)
	files.POST("/write", filesHandler.WriteFile)
	files.POST("/mkdir", filesHandler.MkDir)
	files.DELETE("", filesHandler.DeletePath)
	files.POST("/rename", filesHandler.RenamePath)
	files.POST("/copy", filesHandler.CopyPath)
	files.GET("/search", filesHandler.SearchFiles)
	files.GET("/download", filesHandler.DownloadFile)
	files.POST("/upload", filesHandler.UploadFile)
	files.POST("/chmod", filesHandler.ChangeMode)
	files.POST("/chown", filesHandler.ChangeOwner)
	files.POST("/archive", filesHandler.CreateArchive)
	files.POST("/extract", filesHandler.ExtractArchive)
	files.GET("/thumbnail", filesHandler.Thumbnail)
	files.GET("/trash", filesHandler.ListTrash)
	files.POST("/trash/restore", filesHandler.RestoreFromTrash)
	files.DELETE("/trash", filesHandler.PurgeTrash)

	// Cron job management routes
	cronHandler := &featureCron.Handler{Cmd: cmd}
	cron := authorized.Group("/cron")
	cron.GET("", cronHandler.ListJobs)
	cron.POST("", cronHandler.CreateJob)
	cron.PUT("/:id", cronHandler.UpdateJob)
	cron.DELETE("/:id", cronHandler.DeleteJob)
	cron.POST("/:id/run", cronHandler.RunJob)
	cron.GET("/logs", cronHandler.GetLogs)
	cron.GET("/runs", cronHandler.GetRuns)

	// Log viewer routes
	logsHandler := &featureLogs.Handler{DB: database, Cmd: cmd}
	logsHandler.SetSFPanelLogPath(cfg.Log.File)
	logs := authorized.Group("/logs")
	logs.GET("/sources", logsHandler.ListSources)
	logs.GET("/read", logsHandler.ReadLog)
	logs.POST("/custom-sources", logsHandler.AddCustomSource)
	logs.DELETE("/custom-sources/:id", logsHandler.DeleteCustomSource)

	// Network
	networkHandler := &featureNetwork.Handler{Cmd: cmd}
	net := authorized.Group("/network")
	net.GET("/status", networkHandler.GetNetworkStatus)
	net.GET("/capabilities", networkHandler.GetCapabilities)
	net.GET("/interfaces", networkHandler.ListInterfaces)
	net.GET("/interfaces/:name", networkHandler.GetInterface)
	net.PUT("/interfaces/:name", networkHandler.ConfigureInterface)
	net.POST("/apply", networkHandler.ApplyNetplan)
	// Confirm-or-revert, the same shape /system/tuning/apply uses: reaching
	// the confirm endpoint proves the network still works.
	net.POST("/apply/confirm", networkHandler.ConfirmNetplan)
	net.GET("/apply/status", networkHandler.GetNetplanApplyStatus)
	net.GET("/dns", networkHandler.GetDNS)
	net.PUT("/dns", networkHandler.ConfigureDNS)
	net.GET("/routes", networkHandler.GetRoutes)
	net.GET("/bonds", networkHandler.ListBonds)
	net.POST("/bonds", networkHandler.CreateBond)
	net.DELETE("/bonds/:name", networkHandler.DeleteBond)
	// LAN scan with nmap: per node, the scan runs on after POST answers.
	lanScanHandler := lanScan
	if lanScanHandler == nil {
		lanScanHandler = &featureLanScan.Handler{DB: database, Cmd: cmd}
	}
	net.GET("/scan", lanScanHandler.GetScan)
	net.POST("/scan", lanScanHandler.StartScan)
	net.DELETE("/scan", lanScanHandler.CancelScan)
	// Each network's scheduled scan, run by main's scheduler.
	net.PUT("/scan/schedule", lanScanHandler.PutSchedule)
	// The device registry this node's scans keep: a label, an
	// acknowledgement and forgetting, by MAC.
	net.PUT("/devices/:mac", lanScanHandler.PutDevice)
	net.POST("/devices/:mac/ack", lanScanHandler.AckDevice)
	net.DELETE("/devices/:mac", lanScanHandler.DeleteDevice)
	// Wake-on-LAN for a device of the registry, on one of the node's
	// scannable networks.
	net.POST("/devices/:mac/wake", lanScanHandler.WakeDevice)
	// The racks the operator drew: which device sits at which height.
	net.GET("/racks", lanScanHandler.GetRacks)
	net.PUT("/racks/:id", lanScanHandler.PutRack)

	// WireGuard VPN
	wireguardHandler := &featureNetwork.WireGuardHandler{Cmd: cmd}
	wg := authorized.Group("/network/wireguard")
	wg.GET("/status", wireguardHandler.GetStatus)
	wg.POST("/install", wireguardHandler.Install)
	wg.GET("/interfaces", wireguardHandler.ListInterfaces)
	wg.GET("/interfaces/:name", wireguardHandler.GetInterface)
	wg.POST("/interfaces/:name/up", wireguardHandler.InterfaceUp)
	wg.POST("/interfaces/:name/down", wireguardHandler.InterfaceDown)
	wg.POST("/configs", wireguardHandler.CreateConfig)
	wg.GET("/configs/:name", wireguardHandler.GetConfig)
	wg.PUT("/configs/:name", wireguardHandler.UpdateConfig)
	wg.DELETE("/configs/:name", wireguardHandler.DeleteConfig)
	wg.POST("/keypair", wireguardHandler.GenerateKeypair)
	wg.POST("/configs/:name/peers", wireguardHandler.AddPeer)
	wg.DELETE("/configs/:name/peers", wireguardHandler.RemovePeer)
	wg.POST("/configs/:name/autostart", wireguardHandler.SetAutostart)

	// Tailscale VPN
	tailscaleHandler := &featureNetwork.TailscaleHandler{Cmd: cmd}
	ts := authorized.Group("/network/tailscale")
	ts.GET("/status", tailscaleHandler.GetStatus)
	ts.POST("/install", tailscaleHandler.Install)
	ts.POST("/up", tailscaleHandler.Up)
	ts.POST("/down", tailscaleHandler.Down)
	ts.POST("/logout", tailscaleHandler.Logout)
	ts.GET("/peers", tailscaleHandler.ListPeers)
	ts.PUT("/preferences", tailscaleHandler.SetPreferences)

	// Disk management
	diskHandler := &featureDisk.Handler{Cmd: cmd}
	disks := authorized.Group("/disks")
	disks.GET("/overview", diskHandler.ListDisks)
	disks.GET("/iostat", diskHandler.GetIOStats)
	disks.POST("/usage", diskHandler.GetDiskUsage)
	disks.GET("/smartmontools-status", diskHandler.CheckSmartmontools)
	disks.POST("/install-smartmontools", diskHandler.InstallSmartmontools)
	disks.GET("/:device/smart", diskHandler.GetSmartInfo)
	disks.POST("/:device/smart/test", diskHandler.RunSmartTest)
	disks.GET("/:device/partitions", diskHandler.ListPartitions)
	disks.POST("/:device/partitions", diskHandler.CreatePartition)
	disks.DELETE("/:device/partitions/:number", diskHandler.DeletePartition)
	disks.POST("/:device/partition-table", diskHandler.CreatePartitionTable)

	// Filesystems
	fsGroup := authorized.Group("/filesystems")
	fsGroup.GET("", diskHandler.ListFilesystems)
	fsGroup.POST("/format", diskHandler.FormatPartition)
	fsGroup.POST("/mount", diskHandler.MountFilesystem)
	fsGroup.POST("/unmount", diskHandler.UnmountFilesystem)
	fsGroup.POST("/resize", diskHandler.ResizeFilesystem)
	fsGroup.GET("/expand-check", diskHandler.CheckExpandable)
	fsGroup.POST("/expand", diskHandler.ExpandFilesystem)

	// Network shares (SMB/NFS). Per-node like every other mount: reached with
	// ?node= in a cluster, never replicated. Mutations take the mount point in
	// the body rather than the path so a filesystem path needs no URL escaping
	// — same shape as /fs/mount and /fs/unmount above.
	shares := authorized.Group("/disks/network-shares")
	shares.GET("", diskHandler.ListNetShares)
	shares.POST("", diskHandler.AddNetShare)
	shares.POST("/remove", diskHandler.RemoveNetShare)
	shares.POST("/mount", diskHandler.MountNetShare)
	shares.POST("/unmount", diskHandler.UnmountNetShare)
	shares.POST("/test", diskHandler.TestNetShare)
	shares.GET("/discover", diskHandler.DiscoverNetShares)
	shares.GET("/tools", diskHandler.CheckNetShareTools)
	shares.POST("/tools/install", diskHandler.InstallNetShareTools)

	// LVM
	lvm := authorized.Group("/lvm")
	lvm.GET("/pvs", diskHandler.ListPVs)
	lvm.GET("/vgs", diskHandler.ListVGs)
	lvm.GET("/lvs", diskHandler.ListLVs)
	lvm.POST("/pvs", diskHandler.CreatePV)
	lvm.POST("/vgs", diskHandler.CreateVG)
	lvm.POST("/lvs", diskHandler.CreateLV)
	lvm.DELETE("/pvs/:name", diskHandler.RemovePV)
	lvm.DELETE("/vgs/:name", diskHandler.RemoveVG)
	lvm.DELETE("/lvs/:vg/:name", diskHandler.RemoveLV)
	lvm.POST("/lvs/resize", diskHandler.ResizeLV)

	// RAID
	raid := authorized.Group("/raid")
	raid.GET("", diskHandler.ListRAID)
	raid.GET("/:name", diskHandler.GetRAIDDetail)
	raid.POST("", diskHandler.CreateRAID)
	raid.DELETE("/:name", diskHandler.DeleteRAID)
	raid.POST("/:name/add", diskHandler.AddRAIDDisk)
	raid.POST("/:name/remove", diskHandler.RemoveRAIDDisk)

	// Swap
	swap := authorized.Group("/swap")
	swap.GET("", diskHandler.GetSwapInfo)
	swap.POST("", diskHandler.CreateSwap)
	swap.DELETE("", diskHandler.RemoveSwap)
	swap.PUT("/swappiness", diskHandler.SetSwappiness)
	swap.GET("/resize-check", diskHandler.CheckSwapResize)
	swap.PUT("/resize", diskHandler.ResizeSwap)

	// Firewall management (UFW)
	firewallHandler := &featureFirewall.Handler{Cmd: cmd, PanelPort: cfg.Server.Port,
		ClusterPorts: firewallClusterPorts(cfg, func() bool { return getMgr() != nil })}
	fw := authorized.Group("/firewall")
	fw.GET("/status", firewallHandler.GetUFWStatus)
	fw.POST("/enable", firewallHandler.EnableUFW)
	fw.POST("/disable", firewallHandler.DisableUFW)
	fw.GET("/rules", firewallHandler.ListRules)
	fw.POST("/rules", firewallHandler.AddRule)
	fw.DELETE("/rules/:number", firewallHandler.DeleteRule)
	fw.GET("/ports", firewallHandler.ListPorts)
	fw.GET("/docker", firewallHandler.GetDockerFirewall)
	fw.POST("/docker/rules", firewallHandler.AddDockerUserRule)
	fw.DELETE("/docker/rules/:number", firewallHandler.DeleteDockerUserRule)

	// Fail2ban
	f2b := authorized.Group("/fail2ban")
	f2b.GET("/status", firewallHandler.GetFail2banStatus)
	f2b.POST("/install", firewallHandler.InstallFail2ban)
	f2b.GET("/templates", firewallHandler.GetJailTemplates)
	f2b.GET("/jails", firewallHandler.ListJails)
	f2b.POST("/jails", firewallHandler.CreateJail)
	f2b.DELETE("/jails/:name", firewallHandler.DeleteJail)
	f2b.GET("/jails/:name", firewallHandler.GetJailDetail)
	f2b.POST("/jails/:name/enable", firewallHandler.EnableJail)
	f2b.POST("/jails/:name/disable", firewallHandler.DisableJail)
	f2b.PUT("/jails/:name/config", firewallHandler.UpdateJailConfig)
	f2b.POST("/jails/:name/unban", firewallHandler.UnbanIP)

	// Package management routes
	packagesHandler := &featurePackages.Handler{Cmd: cmd}
	packages := authorized.Group("/packages")
	packages.GET("/updates", packagesHandler.CheckUpdates)
	packages.GET("/pending", packagesHandler.PendingUpdates)
	packages.POST("/upgrade", packagesHandler.UpgradePackages)
	packages.POST("/install", packagesHandler.InstallPackage)
	packages.POST("/install-stream", packagesHandler.InstallPackageStream)
	packages.GET("/transaction", packagesHandler.GetTransaction)
	packages.GET("/transaction/stream", packagesHandler.FollowTransaction)
	packages.POST("/remove", packagesHandler.RemovePackage)
	packages.GET("/search", packagesHandler.SearchPackages)
	packages.GET("/docker-status", packagesHandler.GetDockerStatus)
	packages.POST("/install-docker", packagesHandler.InstallDocker)
	packages.GET("/node-status", packagesHandler.GetNodeStatus)
	packages.POST("/install-node", packagesHandler.InstallNode)
	packages.GET("/node-versions", packagesHandler.GetNodeVersions)
	packages.POST("/node-switch", packagesHandler.SwitchNodeVersion)
	packages.POST("/node-install-version", packagesHandler.InstallNodeVersion)
	packages.POST("/node-uninstall-version", packagesHandler.UninstallNodeVersion)

	// Server agents (Zabbix, Wazuh): every node answers for itself, read only;
	// the connection values are the cluster's, a manager's routes below.
	agentsHost := featureServerAgents.NewHost(cmd)
	agentsHandler := featureServerAgents.NewHandler(agentsHost, getMgr)
	authorized.GET("/agents/status", agentsHandler.Status)
	if !agent {
		// Read from the manager asked; a write is checked there and stored
		// by the leader. The values are replicated to every manager, so the
		// body is capped at 64 KiB.
		authorized.GET("/agents/settings", agentsHandler.GetSettings)
		authorized.PUT("/agents/settings", agentsHandler.PutSettings, echoMw.BodyLimit("64KiB"))
	}

	// A node's half of a group task: the leader's engine starts each step
	// here as a job. Managers and agents both serve it, to signed cluster
	// calls only (the handlers check), and no manager relays it for ?node=
	// (ClusterProxyMiddleware). Command and packages steps run in units of
	// their own; service, file and stack steps go through the guards of the
	// Services page, the file manager and the compose endpoints; a reboot
	// waits for the next boot; an agent step deploys Zabbix Agent 2 or the
	// Wazuh agent, its apt through the Packages page's transactions. The jobs
	// the last process left running are taken back, or settled, once the
	// runners are registered.
	taskJobHandler := featureTaskJob.New(database, cmd, featureTaskJob.DefaultLogDir, platform.Get)
	taskJobHandler.Compose = composeManager
	taskJobHandler.Register(tasks.StepCommand, featureTaskJob.NewCommandRunner(cmd))
	taskJobHandler.Register(tasks.StepPackages, featureTaskJob.NewPackageRunner(packagesHandler))
	taskJobHandler.Register(tasks.StepService, featureTaskJob.NewServiceRunner(cmd, platform.Get))
	taskJobHandler.Register(tasks.StepFile, featureTaskJob.FileRunner{})
	taskJobHandler.Register(tasks.StepStack, featureTaskJob.StackStepRunner{})
	taskJobHandler.Register(tasks.StepReboot, featureTaskJob.NewRebootRunner(cmd, platform.Get))
	taskJobHandler.Register(tasks.StepAgent, featureTaskJob.NewAgentRunner(featureServerAgents.NewDeployer(agentsHost), packagesHandler))
	taskJobHandler.Recover()
	taskJobs := authorized.Group("/task-jobs")
	taskJobs.POST("", taskJobHandler.StartJob)
	taskJobs.POST("/check", taskJobHandler.CheckJobs)
	taskJobs.GET("/:id", taskJobHandler.GetJob)
	taskJobs.POST("/:id/cancel", taskJobHandler.CancelJob)

	// AI workspace: tmux-backed Claude/Codex/Gemini sessions and per-account
	// CLI status. Per-node, local-only handlers; ?node= is the proxy's job.
	aiHandler := featureAI.NewHandler(database, cmd, cfg.Server.StacksPath, filepath.Dir(cfg.Database.Path))
	// The one handler there is: who has looked at a session, and who has typed
	// into it, is remembered there.
	evaluator.Sessions = aiHandler.AttentionSessions
	evaluator.Probes = attentionSources.Probes()
	looks, stopLooks := context.WithCancel(context.Background())
	e.Server.RegisterOnShutdown(stopLooks)
	e.TLSServer.RegisterOnShutdown(stopLooks)
	safe.Go("attention-looks", func() { evaluator.Run(looks) })
	safe.Go("service-restarts", func() { serviceWatch.Run(looks) })
	ai := authorized.Group("/ai")
	ai.GET("/sessions", aiHandler.ListSessions)
	ai.POST("/sessions", aiHandler.CreateSession)
	ai.PATCH("/sessions/:id", aiHandler.RenameSession)
	ai.POST("/sessions/:id/rerun", aiHandler.RerunSession)
	ai.POST("/sessions/:id/restart", aiHandler.RestartSession)
	ai.DELETE("/sessions/:id", aiHandler.DeleteSession)
	ai.GET("/sessions/:id/text", aiHandler.SessionText)
	ai.GET("/sessions/:id/scrollback", aiHandler.SessionScrollback)
	ai.POST("/sessions/:id/upload", aiHandler.SessionUpload)
	// The terminal page's snippets and key rows. A full list is hundreds of KB
	// (100 snippets of 2000 characters), never more.
	prefsBody := echoMw.BodyLimit("1MiB")
	ai.GET("/prefs", aiHandler.Prefs)
	ai.PUT("/prefs/snippets", aiHandler.PutSnippets, prefsBody)
	ai.PUT("/prefs/keysets", aiHandler.PutKeysets, prefsBody)
	ai.GET("/profiles", aiHandler.Profiles)
	ai.POST("/profiles", aiHandler.CreateProfile)
	ai.DELETE("/profiles/:tool/:name", aiHandler.DeleteProfile)
	ai.GET("/dirs", aiHandler.Dirs)
	ai.GET("/tools", aiHandler.Tools)
	ai.POST("/tools/:tool/install-stream", aiHandler.InstallStream)
	ai.POST("/tools/:tool/update-stream", aiHandler.UpdateStream)

	// Docker routes
	// Registered on every node: until Docker answers they say why, and a
	// Docker installed later serves them without a restart.
	requireDocker := func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c echo.Context) error {
			// A migration this manager carries for a stack on an agent runs
			// no docker here: the source's and the target's do the work.
			if src, _ := c.Get(featureCompose.MigrateSourceKey).(string); src != "" {
				return next(c)
			}
			if dockerConn.Client() == nil {
				return response.Fail(c, http.StatusServiceUnavailable, response.ErrDockerUnavailable,
					"Docker is not available on this node. Install it from Packages, or check that the daemon is running.")
			}
			return next(c)
		}
	}
	dk := authorized.Group("/docker", requireDocker)

	// Containers (static routes before :id to avoid shadowing)
	dk.GET("/containers", dockerHandler.ListContainers)
	dk.POST("/containers", dockerHandler.CreateContainer)
	dk.GET("/containers/stats/batch", dockerHandler.ContainerStatsBatch)
	dk.GET("/containers/:id/inspect", dockerHandler.InspectContainer)
	dk.GET("/containers/:id/stats", dockerHandler.ContainerStats)
	dk.POST("/containers/:id/start", dockerHandler.StartContainer)
	dk.POST("/containers/:id/stop", dockerHandler.StopContainer)
	dk.POST("/containers/:id/restart", dockerHandler.RestartContainer)
	dk.POST("/containers/:id/pause", dockerHandler.PauseContainer)
	dk.POST("/containers/:id/unpause", dockerHandler.UnpauseContainer)
	dk.DELETE("/containers/:id", dockerHandler.RemoveContainer)

	// Observability (theme F — metrics history + events timeline)
	obs := &featureDocker.ObservabilityHandler{
		DB:                   database,
		ObservabilityEnabled: cfg.Docker.Observability.IsEnabled(),
	}
	dk.GET("/containers/:id/metrics", obs.GetMetrics)
	dk.GET("/containers/:id/events", obs.GetEvents)
	dk.GET("/events/recent", obs.GetRecentEvents)

	// Images
	dk.GET("/images", dockerHandler.ListImages)
	dk.POST("/images/pull", dockerHandler.PullImage)
	dk.GET("/images/updates", dockerHandler.CheckImageUpdates)
	dk.DELETE("/images/:id", dockerHandler.RemoveImage)

	// Volumes
	dk.GET("/volumes", dockerHandler.ListVolumes)
	dk.POST("/volumes", dockerHandler.CreateVolume)
	dk.DELETE("/volumes/:name", dockerHandler.RemoveVolume)

	// Networks
	dk.GET("/networks", dockerHandler.ListNetworks)
	dk.POST("/networks", dockerHandler.CreateNetwork)
	dk.DELETE("/networks/:id", dockerHandler.RemoveNetwork)
	dk.GET("/networks/:id/inspect", dockerHandler.InspectNetwork)
	dk.POST("/networks/:id/:operation", dockerHandler.ChangeNetworkConnection)

	// Prune
	dk.POST("/prune/containers", dockerHandler.PruneContainers)
	dk.POST("/prune/images", dockerHandler.PruneImages)
	dk.POST("/prune/volumes", dockerHandler.PruneVolumes)
	dk.POST("/prune/networks", dockerHandler.PruneNetworks)
	dk.POST("/prune/all", dockerHandler.PruneAll)

	// Docker Hub search
	dk.GET("/images/search", dockerHandler.SearchImages)

	// Docker Compose
	compose := dk.Group("/compose")
	compose.GET("", composeHandler.ListProjectsWithStatus)
	if !agent {
		compose.GET("/cluster-stacks", composeHandler.ClusterStacks) // cluster-wide aggregation (static before :project)
	}
	compose.POST("", composeHandler.CreateProject)
	compose.GET("/:project", composeHandler.GetProject)
	compose.PUT("/:project", composeHandler.UpdateProject)
	compose.POST("/:project/diff", composeHandler.DiffStack)
	compose.PUT("/:project/healthcheck/:service", composeHandler.ApplyHealthcheck)
	compose.DELETE("/:project/healthcheck/:service", composeHandler.RemoveHealthcheck)
	compose.POST("/:project/healthcheck/:service/test", composeHandler.TestHealthcheck)
	compose.POST("/import", composeHandler.ImportFromGit)
	compose.POST("/migrate-import", composeHandler.MigrateImport)
	// An agent does not run a migration itself: these send to the target,
	// which needs this node's cluster manager, and an agent runs none.
	if !agent {
		compose.POST("/:project/migrate/preflight", composeHandler.MigratePreflight)
		compose.POST("/:project/migrate", composeHandler.Migrate)
	}
	compose.GET("/migrate/target-info", composeHandler.MigrateTargetInfo)
	// Every node, an agent too, serves a migration of its own stacks as a
	// session a manager drives: the manager pulls the bundle and carries it
	// to the target. Node to node only; the handlers check the signature.
	compose.GET("/:project/migrate-source/info", composeHandler.MigrateSourceInfo)
	compose.POST("/:project/migrate-source", composeHandler.MigrateSource)
	compose.GET("/:project/migrate-source/bundle", composeHandler.MigrateSourceBundle)
	compose.POST("/:project/migrate-source/outcome", composeHandler.MigrateSourceOutcome)
	compose.DELETE("/:project", composeHandler.DeleteProject)
	compose.POST("/:project/up", composeHandler.ProjectUp)
	compose.POST("/:project/up-stream", composeHandler.ProjectUpStream)
	compose.POST("/:project/down", composeHandler.ProjectDown)
	compose.POST("/:project/stop", composeHandler.ProjectStop)
	compose.GET("/:project/env", composeHandler.GetEnv)
	compose.PUT("/:project/env", composeHandler.UpdateEnv)
	compose.GET("/:project/services", composeHandler.GetProjectServices)
	compose.POST("/:project/services/:service/restart", composeHandler.RestartService)
	compose.POST("/:project/services/:service/stop", composeHandler.StopService)
	compose.POST("/:project/services/:service/start", composeHandler.StartService)
	compose.GET("/:project/services/:service/logs", composeHandler.ServiceLogs)
	compose.POST("/:project/validate", composeHandler.ValidateProject)
	compose.POST("/:project/check-updates", composeHandler.CheckStackUpdates)
	compose.POST("/:project/update", composeHandler.UpdateStack)
	compose.POST("/:project/update-stream", composeHandler.UpdateStackStream)
	compose.POST("/:project/rollback", composeHandler.RollbackStack)
	compose.GET("/:project/has-rollback", composeHandler.HasRollback)

	// Docker WebSocket routes (auth via query param token, cluster relay support).
	// Use a dynamic getter so runtime cluster init takes effect without a
	// process restart — see the same pattern on ClusterProxyMiddleware above.
	e.GET("/ws/docker/containers/:id/logs", cluster.WrapEchoWSHandler(getMgr, featureWS.ContainerLogsWS(dockerConn.Client, auth.JWTSecret)))
	e.GET("/ws/docker/containers/:id/exec", cluster.WrapEchoWSHandler(getMgr, featureWS.ContainerExecWS(dockerConn.Client, auth.JWTSecret, auditWriter, localNodeIDFn)))
	e.GET("/ws/docker/compose/:project/logs", cluster.WrapEchoWSHandler(getMgr, featureWS.ComposeLogsWS(composeManager, auth.JWTSecret)))

	// WebSocket routes (auth via query param token, cluster relay support)
	e.GET("/ws/metrics", cluster.WrapEchoWSHandler(getMgr, featureWS.MetricsWS(auth.JWTSecret)))
	// Cluster overview push: one shared sampler per node fans the combined
	// status+overview+events snapshot out to all dashboards, replacing the
	// per-tab 15s HTTP triple-poll. Served from the local FSM (no leader RPC).
	if !agent {
		e.GET("/ws/cluster/overview", featureWS.ClusterOverviewWS(clusterHandler.GetManager, auth.JWTSecret))
	}
	e.GET("/ws/logs", cluster.WrapEchoWSHandler(getMgr, featureLogs.LogStreamWS(auth.JWTSecret, database)))
	e.GET("/ws/terminal", cluster.WrapEchoWSHandler(getMgr, featureTerminal.TerminalWS(auth.JWTSecret, auditWriter, localNodeIDFn)))
	e.GET("/ws/ai/attach", cluster.WrapEchoWSHandler(getMgr, aiHandler.AttachWS(auth.JWTSecret, auditWriter, localNodeIDFn)))

	// SPA static file serving — catch-all AFTER all API and WS routes. An
	// agent serves no UI; its pages are a manager's, with ?node= set to it.
	if !agent {
		e.GET("/*", spaHandler(webFS))
	}

	return e, noopCleanup
}

// firewallClusterPorts answers which ports the rest of the cluster reaches
// this node on, for the firewall's lockout guard: an agent's managers come in
// on its gRPC port and its panel's, and managers reach each other on gRPC and
// Raft (gRPC+1). It is asked on every check because a standalone panel becomes
// a manager at runtime (a cluster init or join from the UI) without a
// restart; cluster.enabled also counts a manager whose start failed, which
// needs the same ports to rejoin on its next start. Everything from cfg is
// read here, once, not on each check: a runtime init or join rewrites the
// config while requests are being served.
func firewallClusterPorts(cfg *config.Config, liveManager func() bool) func() []int {
	grpcPort, panelPort := cfg.Cluster.GRPCPort, cfg.Server.Port
	agent, member := cfg.Cluster.IsAgent(), cfg.Cluster.Enabled
	return func() []int {
		switch {
		case agent:
			return []int{grpcPort, panelPort}
		case member || liveManager():
			return []int{grpcPort, grpcPort + 1}
		}
		return nil
	}
}

// noopCleanup is returned by NewRouter as its cleanup func. It currently does
// nothing: every background worker (alert manager, metrics/audit drains,
// retention pruners) is owned by cmd/sfpanel and stopped via the shared
// bgCtx cancel during shutdown, not here. It is kept so the call site's
// shutdown sequence stays stable if router-owned teardown is ever needed
// again — add it here rather than reintroducing a new return value.
func noopCleanup() {}
