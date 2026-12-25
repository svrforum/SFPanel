package main

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"sort"
	"strings"
	"sync/atomic"

	"syscall"
	"time"

	"github.com/labstack/echo/v4"

	sfpanel "github.com/svrforum/SFPanel"
	"github.com/svrforum/SFPanel/internal/api"
	"github.com/svrforum/SFPanel/internal/api/middleware"
	"github.com/svrforum/SFPanel/internal/cluster"
	commonExec "github.com/svrforum/SFPanel/internal/common/exec"
	"github.com/svrforum/SFPanel/internal/common/lifecycle"
	"github.com/svrforum/SFPanel/internal/common/logging"
	"github.com/svrforum/SFPanel/internal/common/safe"
	"github.com/svrforum/SFPanel/internal/config"
	"github.com/svrforum/SFPanel/internal/db"
	"github.com/svrforum/SFPanel/internal/docker"
	featureAI "github.com/svrforum/SFPanel/internal/feature/ai"
	featureAlert "github.com/svrforum/SFPanel/internal/feature/alert"
	featureauth "github.com/svrforum/SFPanel/internal/feature/auth"
	featureCompose "github.com/svrforum/SFPanel/internal/feature/compose"
	featureFiles "github.com/svrforum/SFPanel/internal/feature/files"
	featureFirewall "github.com/svrforum/SFPanel/internal/feature/firewall"
	featureLanScan "github.com/svrforum/SFPanel/internal/feature/lanscan"
	featureSystem "github.com/svrforum/SFPanel/internal/feature/system"
	featureTerminal "github.com/svrforum/SFPanel/internal/feature/terminal"
	"github.com/svrforum/SFPanel/internal/monitor"
	"github.com/svrforum/SFPanel/internal/paneltls"
	"github.com/svrforum/SFPanel/internal/release"
)

var (
	// Overridden via ldflags in the Makefile; "dev" marks a build that
	// bypassed it. GetUpdateInfo treats unparseable versions as
	// not-updatable, so a "dev" binary never nags about releases.
	version = "dev"
	commit  = "none"
	date    = "unknown"
)

func main() {
	// Optimize Go runtime for low resource usage. The defaults (2 cores,
	// GOGC=50) are tuned for a small homeserver — operators running
	// cluster fanout on 8+ core hosts can override via stock Go env vars
	// (GOMAXPROCS, GOGC) without rebuilding.
	if os.Getenv("GOMAXPROCS") == "" {
		runtime.GOMAXPROCS(2)
	}
	if os.Getenv("GOGC") == "" {
		debug.SetGCPercent(50)
	}

	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "version":
			fmt.Printf("SFPanel %s (commit: %s, built: %s)\n", version, commit, date)
			os.Exit(0)
		case "reset":
			resetPanel()
			return
		case "reset-password":
			resetPasswordCommand(os.Args[2:])
			return
		case "update":
			updatePanel()
			return
		case "watchdog-update":
			// Used by RunUpdate to monitor a fresh swap and roll back if the
			// new binary never comes up. Args: <bak_path> <binary_path> <check_url> <grace_seconds>
			watchdogUpdate(os.Args[2:])
			return
		case "session-event":
			// A hook of the Claude Code sessions the panel starts, run by the
			// account they run as: ahead of the root check below.
			sessionEventCommand(os.Args[2:], os.Stdin)
			return
		case "cluster":
			clusterCommand(os.Args[2:])
			return
		case "agent":
			agentCommand(os.Args[2:])
			return
		case "help":
			printHelp()
			return
		}
	}

	cfgPath, err := configPathArg(os.Args[1:])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}

	// SFPanel requires root privileges for system management operations
	// (apt, disk, swap, Docker socket, etc.)
	if os.Getuid() != 0 {
		log.Fatal("SFPanel must be run as root. Use: sudo ./sfpanel")
	}

	cfg, err := config.Load(cfgPath)
	if err != nil {
		log.Fatalf("Failed to load config: %v", err)
	}

	// The SFPanel log source path moved onto the logs.Handler instance
	// (see internal/feature/logs/handler.go). Router wires it in NewRouter
	// when it constructs the handler, so there's nothing to do here.

	// Set up structured logging with slog
	if cfg.Log.File != "" {
		if err := os.MkdirAll(filepath.Dir(cfg.Log.File), 0755); err != nil {
			slog.Warn("failed to create log directory", "error", err)
		}
	}
	logging.SetupFromConfig(cfg.Log.Level, cfg.Log.File)
	slog.Info("SFPanel starting", "version", version, "port", cfg.Server.Port)
	if w := jwtOverrideWarning(cfg, os.Getenv("SFPANEL_JWT_SECRET") != ""); w != "" {
		slog.Warn(w, "component", "cluster")
	}

	// Sweep orphaned update staging files (<exe>.new/.rollback) left by a killed
	// update or watchdog so they don't accumulate. <exe>.bak is intentionally
	// kept — it's a valid rollback copy.
	cleanupUpdateTempFiles()

	// install.sh wrote PrivateTmp=true up to v0.78.11, which kept the panel's
	// disk and share mounts from the host. Dropping it takes effect at the
	// next restart; the disk handlers mount in PID 1's namespace until then.
	if migrated, err := lifecycle.MigratePrivateTmp(); err != nil {
		slog.Warn("could not drop PrivateTmp from the systemd unit", "error", err)
	} else if migrated {
		slog.Info("dropped PrivateTmp from the systemd unit; it takes effect at the next restart")
	}

	// install.sh wrote RestrictSUIDSGID=true from v0.13.1, and every apt run
	// the panel starts inherits it: dpkg could not unpack a setuid file, so
	// upgrades carrying passwd, sudo or openssh failed. Dropping it takes
	// effect at the next restart; the Packages page's upgrade and install run
	// apt in a transient unit until then.
	if migrated, err := lifecycle.MigrateRestrictSUIDSGID(); err != nil {
		slog.Warn("could not drop RestrictSUIDSGID from the systemd unit", "error", err)
	} else if migrated {
		slog.Info("dropped RestrictSUIDSGID from the systemd unit; it takes effect at the next restart")
	}

	// Sweep migration scratch (.mig-pkg-*/.migrate-stage-*) and recover a prior
	// stack from a leftover overwrite backup (.migbak) if a crashed import left
	// no live copy — so a mid-migration crash doesn't strand staging dirs under
	// /opt/stacks or surface a phantom ".migbak" stack.
	featureCompose.CleanupOrphanMigrationStaging(cfg.Server.StacksPath)
	sweepCtx, sweepCancel := context.WithTimeout(context.Background(), 30*time.Second)
	featureCompose.SweepMigrationHelperContainers(sweepCtx)
	sweepCancel()

	database, err := db.Open(cfg.Database.Path)
	if err != nil {
		slog.Error("failed to open database", "error", err)
		os.Exit(1)
	}
	defer func() {
		monitor.FlushPending()
		database.Close()
	}()
	slog.Info("database ready", "path", cfg.Database.Path)

	// Context for long-lived background goroutines. Cancelled on SIGTERM
	// below so they stop cleanly before the DB closes. Declared before the
	// activation callback so the goroutines it starts — the bootstrap sync and
	// the panel-CA publisher — can bind to it.
	bgCtx, bgCancel := context.WithCancel(context.Background())
	defer bgCancel()

	// The node's Docker client, connected whenever Docker is there: at boot,
	// or as soon as Packages installs it, without a restart. The router, the
	// cluster metrics and the Docker collectors below all go through it.
	dockerConn := docker.NewLazy(cfg.Docker.Socket)

	// Define LiveActivate callback for dynamic cluster activation
	liveActivate := cluster.LiveActivateFunc(func(activeCfg *config.Config, activeCfgPath string, existingMgr *cluster.Manager) (*cluster.Manager, error) {
		var mgr *cluster.Manager
		if existingMgr != nil {
			mgr = existingMgr
			mgr.SetVersion(version)
		} else {
			activeCfg.Cluster.APIPort = activeCfg.Server.Port
			mgr = cluster.NewManager(&activeCfg.Cluster)
			mgr.SetVersion(version)
			if err := mgr.Start(); err != nil {
				return nil, fmt.Errorf("cluster start: %w", err)
			}
		}

		// Start metrics collection
		mgr.StartLocalMetrics(localMetricsCollector(dockerConn))

		// Start gRPC server
		grpcServer, grpcErr := cluster.NewGRPCServer(mgr, activeCfg.Server.Port, selfPanel(activeCfg))
		if grpcErr != nil {
			if existingMgr == nil {
				mgr.Shutdown()
			}
			return nil, fmt.Errorf("gRPC server: %w", grpcErr)
		}
		grpcAddr := fmt.Sprintf("0.0.0.0:%d", activeCfg.Cluster.GRPCPort)
		if startErr := grpcServer.Start(grpcAddr); startErr != nil {
			if existingMgr == nil {
				mgr.Shutdown()
			}
			return nil, fmt.Errorf("gRPC listen %s: %w", grpcAddr, startErr)
		}
		// Installs the CA-derived secret until the replicated one takes over,
		// and the step of a CA rotation the FSM shows: the snapshot a boot
		// restores reaches no FSM callback. watchLeader keeps both current
		// from then on.
		mgr.ApplyProxySecrets()
		mgr.ApplyClusterCA()

		// Stop gRPC server when manager shuts down
		go func() {
			<-mgr.GetHeartbeat().Done()
			grpcServer.Stop()
		}()

		// Keep this node's panel CA in replicated state so peers know to reach
		// it over HTTPS and which authority to trust. Started here rather than
		// on the boot path alone: init and join activate a running panel
		// without a restart, and a node that never published was relayed to
		// over ws:// and http:// — which an HTTPS-only listener refuses, so
		// its terminal, logs and streams failed from every peer. The
		// certificate is read fresh on each tick, so a re-issue (address
		// change, renewal) propagates without a restart.
		if activeCfg.Server.TLS.Enabled && activeCfg.Server.TLS.Managed() {
			readCA := panelCAReader(activeCfg)
			mgr.StartPanelCAPublisher(bgCtx, func() (string, error) {
				pem, err := readCA()
				return string(pem), err
			})
		}

		return mgr, nil
	})

	// Start the cluster side of this node's role: an agent's runtime, or the
	// cluster manager when the cluster is enabled.
	var clusterMgr *cluster.Manager
	var agentRT *agentRuntime
	switch {
	case cfg.Cluster.IsAgent():
		rt, err := startAgent(cfg, version, database, localMetricsCollector(dockerConn), panelCAReader(cfg))
		if err != nil {
			// Unlike a manager, never standalone: that panel opens a login
			// and a setup screen on a server whose operators sign in on its
			// managers.
			slog.Error("agent start failed", "component", "agent", "error", err)
			os.Exit(1)
		}
		defer rt.Stop()
		agentRT = rt
		slog.Info("agent mode active", "component", "agent", "node_id", cfg.Cluster.NodeID)
	case cfg.Cluster.Enabled:
		// The cluster binds the advertise address and is started once: on a
		// boot where the interface has no address yet, wait for it (see
		// waitForAddress). After the bound the start goes ahead and fails as
		// it did, so the panel still comes up.
		started := time.Now()
		switch waitForAddress(bgCtx, cfg.Cluster.AdvertiseAddress, bootAddressWait, bootAddressPoll, net.InterfaceAddrs) {
		case addressPresent:
			if waited := time.Since(started); waited >= bootAddressPoll {
				slog.Info("cluster address came up after the panel started", "component", "cluster", "address", cfg.Cluster.AdvertiseAddress, "waited_ms", waited.Milliseconds())
			}
		case addressAbsent:
			slog.Warn("cluster address is on no interface; starting the cluster anyway", "component", "cluster", "address", cfg.Cluster.AdvertiseAddress, "waited_ms", time.Since(started).Milliseconds())
		}
		var err error
		clusterMgr, err = liveActivate(cfg, cfgPath, nil)
		if err != nil {
			// ERROR (not WARN): the panel still comes up standalone so it stays
			// reachable, but a node silently dropping out of the cluster after a
			// restart — e.g. a transient gRPC port conflict on a fast restart — is
			// operationally significant and worth alarming on.
			slog.Error("cluster start failed; node is running WITHOUT cluster membership", "component", "cluster", "error", err)
		} else {
			defer clusterMgr.Shutdown()
			slog.Info("cluster mode active", "component", "cluster", "name", cfg.Cluster.Name, "node_id", cfg.Cluster.NodeID)

			// Leader-only: seed the FSM with the JWT secret and admin account
			// when it does not hold them yet (see syncBootstrapState). The previous
			// implementation slept 5s blindly, which is both too long on a fresh
			// single-node cluster (leader is elected in <1s) and too short on a
			// loaded host. Poll IsLeader() instead and bail after 30s — followers
			// don't need to sync because the leader's FSM state replicates back.
			// Bound to bgCtx so a SIGTERM during the poll stops it promptly
			// rather than outliving the DB it reads. The key is read here: the
			// router's JWT key applier writes a rotated one into cfg.
			jwtSecret := cfg.Auth.JWTSecret
			safe.Go("cluster-bootstrap-sync", func() {
				syncBootstrapState(bgCtx, clusterMgr, database, jwtSecret, 30*time.Second)
			})
		}

	}

	// Start background metrics history collector (60s interval, 24h rolling window)
	monitor.StartHistoryCollector(bgCtx, database)

	// Start the scheduled-backup loop (no-op until an operator enables it).
	featureSystem.StartBackupScheduler(bgCtx, database, cfg.Database.Path, cfgPath, cfg.Server.StacksPath)

	// Deleted files wait in the trash for a week. Without a sweeper that is not
	// a safety net but a slow leak on the filesystem the operator was clearing.
	featureFiles.StartTrashSweeper(bgCtx)

	safe.Go("terminal-sessions", func() { featureAI.KeepRunningSessions(commonExec.NewCommander()) })

	// Single drain for all audit_logs INSERTs (request middleware + auth
	// security events). Per-request goroutines used to fan out unbounded
	// under burst traffic; the bounded queue caps concurrent writers and
	// the shared drain ordering keeps row ids monotonic with arrival.
	auditWriter := db.NewAsyncWriter(bgCtx, database, "audit", 256)

	// Background retention pruners — previously rode on inserts via a CAS,
	// which left tables growing unbounded during idle periods. Now both run
	// on independent tickers so a panel that's quiet for hours still trims.
	middleware.StartAuditRetention(bgCtx, database)
	featureAlert.StartHistoryRetention(bgCtx, database)
	featureauth.StartRefreshTokenRetention(bgCtx, database)
	featureauth.StartLoginAttemptRetention(bgCtx)

	// Alert manager owns rule evaluation + Fire-side dispatch. Lifted out of
	// NewRouter so the docker observability container dispatcher (below) can
	// share the same instance via featureAlert.NewContainerDispatcher.
	//
	// Cluster identity is threaded through so rules tagged with
	// `node_scope="specific"` only fire on the nodes listed in `node_ids`.
	// In single-node mode (clusterMgr==nil) every rule applies. nil is a
	// valid NodeIdentity here because the interface is satisfied implicitly
	// only when the underlying *cluster.Manager is non-nil; passing a typed
	// nil would defeat the interface-nil check, so guard explicitly. An agent
	// has no manager; its node ID is fixed in its config. A live init or join
	// sets the identity later (onManagerActivated, and the router for the
	// alert manager).
	var alertIdentity featureAlert.NodeIdentity
	if clusterMgr != nil {
		alertIdentity = clusterMgr
	} else if agentRT != nil {
		alertIdentity = staticNodeIdentity(cfg.Cluster.NodeID)
	}
	alertManager := featureAlert.NewManagerWithIdentity(database, alertIdentity)
	// safe.Go (not bare go) so a panic in rule evaluation — e.g. a malformed
	// condition pulled from the DB — is recovered and logged instead of taking
	// down the whole process. Mirrors every other background worker below.
	safe.Go("alert-manager", func() { alertManager.Start(bgCtx) })

	// Docker observability: per-container metrics history, daemon events
	// listener, and retention pruners. Default-on; opt-out via config.
	// They start when Docker is reached, which may be long after boot.
	var containerDisp *featureAlert.ContainerDispatcher
	if cfg.Docker.Observability.IsEnabled() {
		containerDisp = featureAlert.NewContainerDispatcherWithIdentity(database, alertManager, alertIdentity)
		metricsRet, _ := parseObservabilityRetention(cfg.Docker.Observability.MetricsRetention)
		eventsRet, _ := parseObservabilityRetention(cfg.Docker.Observability.EventsRetention)
		dockerConn.OnConnect(func(dockerCli *docker.Client) {
			monitor.StartDockerHistoryCollector(bgCtx, database, dockerCli)
			monitor.StartDockerEventsListener(bgCtx, database, dockerCli, &dispShim{c: containerDisp})
			monitor.StartDockerMetricsRetention(bgCtx, database, metricsRet)
			monitor.StartDockerEventsRetention(bgCtx, database, eventsRet)
		})
	}

	// Docker volume usage cache (Theme B Phase 1) — independent of the
	// observability flag. Measured on demand from the Volumes page, at most
	// once per five minutes; nothing runs while nobody is looking.
	dockerConn.OnConnect(func(dockerCli *docker.Client) {
		monitor.StartVolumeUsageCollector(bgCtx, database, dockerCli)
	})
	// Without a request asking for Docker, this is what connects it, and so
	// starts the collectors above, once Docker is installed.
	safe.Go("docker-connect", func() { dockerConn.Watch(bgCtx, 30*time.Second) })

	// Scheduled LAN scans. The handler is the one the router serves
	// /network/scan with, so a scheduled scan and one the operator starts
	// wait for each other: a node runs one at a time. Each stored scan,
	// scheduled or not, is put before the LAN alert rules.
	lanDisp := featureAlert.NewLanDispatcherWithIdentity(database, alertManager, alertIdentity)
	lanScanHandler := &featureLanScan.Handler{DB: database, Cmd: commonExec.NewCommander(),
		Notify: func(ev featureLanScan.ScanEvent) { lanDisp.Dispatch(bgCtx, lanAlertEvent(ev)) }}
	lanScanHandler.StartScheduler(bgCtx)

	// Start terminal session cleanup (timeout from settings, 0 = never)
	featureTerminal.CleanupTerminalSessions(bgCtx, database)

	// Restore DOCKER-USER firewall rules if previously saved
	featureFirewall.RestoreDockerUserRules(commonExec.NewCommander())

	// Start background update checker (polls GitHub every hour).
	// In cluster mode only the leader polls so an N-node cluster doesn't
	// fan out N concurrent requests against api.github.com on every tick;
	// standalone deployments (nil manager) check unconditionally. An agent
	// never polls: it is never the leader, and a hundred of them would be a
	// hundred requests an hour.
	//
	// liveMgr is this node's cluster manager: the one it booted with, or the
	// one a live init or join made it (onManagerActivated).
	var liveMgr atomic.Pointer[cluster.Manager]
	if clusterMgr != nil {
		liveMgr.Store(clusterMgr)
	}
	isLeaderFn := func() bool {
		if m := liveMgr.Load(); m != nil {
			return m.IsLeader()
		}
		return agentRT == nil // standalone polls; an agent never does
	}
	monitor.StartUpdateChecker(version, isLeaderFn)

	// What main built before the router and holds itself follows a live init
	// or join here; the router updates its own handlers and the alert manager.
	onManagerActivated := func(m *cluster.Manager) {
		liveMgr.Store(m)
		// m != nil: a nil *Manager would be a typed nil identity.
		if containerDisp != nil && m != nil {
			containerDisp.SetIdentity(m)
		}
		if m != nil {
			lanDisp.SetIdentity(m)
		}
	}

	// An agent's panel answers loopback and the addresses AllowsSource names.
	var agentSources func(net.IP) bool
	if agentRT != nil {
		agentSources = agentRT.AllowsSource
	}
	e, routerCleanup := api.NewRouter(database, auditWriter, alertManager, lanScanHandler, cfg, sfpanel.WebDistFS, version, clusterMgr, cfgPath, liveActivate, dockerConn, agentSources, onManagerActivated)
	e.Logger.SetOutput(log.Writer())

	// The panel's own alerts: what needs the operator on every server, sent by
	// the leader over the alert connection.
	if watch := alertManager.Watch(); watch != nil {
		safe.Go("alert-watch", func() { watch.Run(bgCtx) })
	}

	addr := fmt.Sprintf("%s:%d", cfg.Server.Host, cfg.Server.Port)

	certFile, keyFile, tlsErr := prepareTLS(cfg)
	if tlsErr != nil {
		slog.Error("TLS is enabled but no usable certificate could be prepared", "error", tlsErr)
		os.Exit(1)
	}

	scheme := "http"
	if certFile != "" {
		scheme = "https"
	}
	if agentRT != nil {
		// Not Echo's Start: an agent serves e on two listeners of e.Server
		// (servePanel), so Handler and ErrorLog are set here as Start would
		// set them. shutdownServer closes both.
		e.Server.Handler, e.Server.ErrorLog = e, e.StdLogger
		if err := agentRT.servePanel(e.Server, cfg, certFile, keyFile); err != nil {
			slog.Error("server failed", "component", "agent", "error", err)
			os.Exit(1)
		}
		// Only now: the link must not learn of a removal before the hook
		// that closes the listeners is set.
		agentRT.StartLink(bgCtx)
	} else {
		slog.Info("server listening", "addr", addr, "scheme", scheme)

		// Start server in goroutine
		go func() {
			var err error
			tlsCfg := managedTLSConfig(cfg)
			if tlsCfg != nil {
				go refreshLeafAfterBoot(bgCtx, paneltls.New(cfg.Server.TLS.Dir).Ensure, bootAddressWait, bootLeafPoll)
			} else if certFile != "" {
				tlsCfg, err = ownTLSConfig(certFile, keyFile)
			}
			switch {
			case err != nil:
			case tlsCfg == nil:
				err = e.Start(addr)
			default:
				var l net.Listener
				if l, err = net.Listen("tcp", addr); err == nil {
					err = serveTLS(e, l, tlsCfg)
				}
			}
			if err != nil && err != http.ErrServerClosed {
				slog.Error("server failed", "error", err)
				os.Exit(1)
			}
		}()
	}

	// Wait for interrupt signal
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit

	slog.Info("shutting down server")
	shutdownServer(e, 10*time.Second)
	// Stop the alert manager (and any other background work registered in
	// NewRouter) *after* the HTTP server has drained so no request can race
	// with goroutine shutdown, but *before* the DB closes.
	routerCleanup()
	// Cancel long-running background collectors (metrics history, terminal
	// cleanup) so they exit before main returns and the process dies.
	bgCancel()
	// Drain the async-audit queue. The writer's run loop already exits
	// when bgCtx cancels — Wait() blocks here until the in-flight INSERTs
	// hit disk so an audit row written one ms before SIGTERM is not lost.
	auditWriter.Wait()
	// PRAGMA optimize lets SQLite persist learned index-usage stats so
	// the next process boot reads them back and skips warm-up cost on
	// the audit_logs / alert_history append-only tables.
	db.OptimizeOnShutdown(database)
	slog.Info("server stopped")
}

func resetPanel() {
	if os.Getuid() != 0 {
		log.Fatal("SFPanel must be run as root. Use: sudo ./sfpanel reset")
	}

	cfgPath := "config.yaml"
	if len(os.Args) > 2 {
		cfgPath = os.Args[2]
	}
	cfg, err := config.Load(cfgPath)
	if err != nil {
		log.Fatalf("Failed to load config: %v", err)
	}

	dbPath := cfg.Database.Path
	if _, err := os.Stat(dbPath); os.IsNotExist(err) {
		fmt.Println("Nothing to reset: database not found at", dbPath)
		return
	}

	fmt.Printf("This will delete the database at %s and reset all settings.\n", dbPath)
	fmt.Print("Are you sure? (y/N): ")

	reader := bufio.NewReader(os.Stdin)
	answer, _ := reader.ReadString('\n')
	answer = strings.TrimSpace(strings.ToLower(answer))

	if answer != "y" && answer != "yes" {
		fmt.Println("Cancelled.")
		return
	}

	if err := os.Remove(dbPath); err != nil {
		log.Fatalf("Failed to delete database: %v", err)
	}
	fmt.Println("Database deleted. Run SFPanel again to start the setup wizard.")
}

func updatePanel() {
	if os.Getuid() != 0 {
		log.Fatal("SFPanel must be run as root. Use: sudo ./sfpanel update")
	}

	fmt.Println("Checking for latest version...")

	client := &http.Client{Timeout: 15 * time.Second}
	resp, err := client.Get("https://api.github.com/repos/svrforum/SFPanel/releases/latest")
	if err != nil {
		log.Fatalf("Failed to check for updates: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != 200 {
		log.Fatalf("Failed to fetch release info (HTTP %d)", resp.StatusCode)
	}

	var ghRelease struct {
		TagName string          `json:"tag_name"`
		Assets  []release.Asset `json:"assets"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&ghRelease); err != nil {
		log.Fatalf("Failed to parse release info: %v", err)
	}

	latest := strings.TrimPrefix(ghRelease.TagName, "v")
	if latest == version {
		fmt.Printf("Already up to date (v%s).\n", version)
		return
	}
	if forward, vErr := release.IsForwardUpdate(version, latest); vErr != nil {
		log.Fatalf("Cannot compare versions: %v", vErr)
	} else if !forward {
		log.Fatalf("Refusing to downgrade %s → %s", version, latest)
	}

	fmt.Printf("Current: v%s → Latest: v%s\n", version, latest)
	fmt.Print("Update now? (y/N): ")

	reader := bufio.NewReader(os.Stdin)
	answer, _ := reader.ReadString('\n')
	answer = strings.TrimSpace(strings.ToLower(answer))
	if answer != "y" && answer != "yes" {
		fmt.Println("Cancelled.")
		return
	}

	arch := runtime.GOARCH
	archiveName := fmt.Sprintf("sfpanel_%s_linux_%s.tar.gz", latest, arch)
	archiveURL := release.FindAssetURL(ghRelease.Assets, archiveName)
	checksumsURL := release.FindAssetURL(ghRelease.Assets, "checksums.txt")
	if archiveURL == "" || checksumsURL == "" {
		log.Fatal("Required release assets not found (archive or checksums.txt)")
	}
	fmt.Printf("Downloading SFPanel v%s (%s)...\n", latest, arch)

	dlClient := &http.Client{Timeout: 5 * time.Minute}
	dlResp, err := dlClient.Get(archiveURL)
	if err != nil {
		log.Fatalf("Download failed: %v", err)
	}
	defer dlResp.Body.Close()

	if dlResp.StatusCode != 200 {
		log.Fatalf("Download failed (HTTP %d)", dlResp.StatusCode)
	}

	checksumResp, err := dlClient.Get(checksumsURL)
	if err != nil {
		log.Fatalf("Checksum download failed: %v", err)
	}
	defer checksumResp.Body.Close()
	if checksumResp.StatusCode != 200 {
		log.Fatalf("Checksum download failed (HTTP %d)", checksumResp.StatusCode)
	}
	checksumBody, err := io.ReadAll(checksumResp.Body)
	if err != nil {
		log.Fatalf("Checksum read failed: %v", err)
	}

	// Mirror the HTTP handler's Sigstore verification: trust checksums.txt
	// only after the cert chain + identity check pass. Bundle-first — when a
	// release publishes checksums.txt.sigstore.json (v0.56+) it is the only
	// accepted proof (no fallback to .sig/.pem on a bad bundle). Older
	// releases that lack .sig/.pem fall through to SHA-256-only.
	bundleURL := release.FindAssetURL(ghRelease.Assets, "checksums.txt.sigstore.json")
	sigURL := release.FindAssetURL(ghRelease.Assets, "checksums.txt.sig")
	certURL := release.FindAssetURL(ghRelease.Assets, "checksums.txt.pem")
	if bundleURL != "" {
		fmt.Println("Verifying release signature (Sigstore bundle)...")
		bundleResp, bErr := dlClient.Get(bundleURL)
		if bErr != nil {
			log.Fatalf("Signature bundle download failed: %v", bErr)
		}
		bundleBody, _ := io.ReadAll(io.LimitReader(bundleResp.Body, 256*1024))
		bundleResp.Body.Close()
		if vErr := release.VerifyCosignBundle(checksumBody, bundleBody, release.SFPanelReleaseIdentity()); vErr != nil {
			log.Fatalf("Signature verification failed: %v", vErr)
		}
	} else if sigURL != "" && certURL != "" {
		fmt.Println("Verifying release signature (Sigstore keyless)...")
		sigResp, sigErr := dlClient.Get(sigURL)
		if sigErr != nil {
			log.Fatalf("Signature download failed: %v", sigErr)
		}
		sigBody, _ := io.ReadAll(sigResp.Body)
		sigResp.Body.Close()
		certResp, certErr := dlClient.Get(certURL)
		if certErr != nil {
			log.Fatalf("Cert download failed: %v", certErr)
		}
		certBody, _ := io.ReadAll(certResp.Body)
		certResp.Body.Close()
		if vErr := release.VerifyCosignBlob(checksumBody, sigBody, certBody, release.SFPanelReleaseIdentity()); vErr != nil {
			log.Fatalf("Signature verification failed: %v", vErr)
		}
	} else if release.SignatureRequiredForUpdate(version, latest) {
		// A node at/after the signing cutoff must never accept an unsigned
		// release, regardless of the advertised target version.
		log.Fatalf("Signature required: release v%s is missing checksums.txt.sig/.pem (refusing update to prevent supply-chain downgrade)", latest)
	} else {
		fmt.Println("Release predates Sigstore signing; using SHA-256 only.")
	}

	expectedSHA256, err := release.ParseExpectedSHA256(checksumBody, archiveName)
	if err != nil {
		log.Fatalf("Checksum verification failed: %v", err)
	}

	archiveData, err := io.ReadAll(dlResp.Body)
	if err != nil {
		log.Fatalf("Failed to read archive: %v", err)
	}
	actualSHA256 := fmt.Sprintf("%x", sha256.Sum256(archiveData))
	if actualSHA256 != expectedSHA256 {
		log.Fatal("Checksum verification failed")
	}

	gzr, err := gzip.NewReader(bytes.NewReader(archiveData))
	if err != nil {
		log.Fatalf("Failed to decompress: %v", err)
	}
	defer gzr.Close()

	tr := tar.NewReader(gzr)
	var binaryData []byte
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			log.Fatalf("Failed to read archive: %v", err)
		}
		if hdr.Name == "sfpanel" {
			binaryData, err = io.ReadAll(tr)
			if err != nil {
				log.Fatalf("Failed to read binary: %v", err)
			}
			break
		}
	}
	if binaryData == nil {
		log.Fatal("Binary not found in archive")
	}

	execPath, err := os.Executable()
	if err != nil {
		log.Fatalf("Failed to find current binary path: %v", err)
	}

	tmpPath := execPath + ".new"
	if err := os.WriteFile(tmpPath, binaryData, 0755); err != nil {
		log.Fatalf("Failed to write new binary: %v", err)
	}

	// Back up the current binary so the rollback watchdog (and the operator)
	// can revert if the new binary fails to come up. Without this the CLI
	// update had no binary rollback at all — a crash-on-boot would loop
	// forever under Restart=always.
	bakBin := execPath + ".bak"
	if cur, rErr := os.ReadFile(execPath); rErr != nil {
		log.Fatalf("Failed to read current binary for backup: %v", rErr)
	} else if wErr := os.WriteFile(bakBin, cur, 0755); wErr != nil {
		log.Fatalf("Failed to back up current binary: %v", wErr)
	}

	// Snapshot the DB before the point-of-no-return rename. If a new
	// migration corrupts the schema, the operator can stop sfpanel and
	// `cp <bak> sfpanel.db` to roll back without re-installing the old
	// binary.
	if err := snapshotDBForUpgrade(); err != nil {
		log.Printf("DB snapshot skipped: %v (continuing — upgrade not blocked)", err)
	}

	if err := os.Rename(tmpPath, execPath); err != nil {
		os.Remove(tmpPath)
		log.Fatalf("Failed to replace binary: %v", err)
	}

	fmt.Printf("Updated to v%s.\n", latest)

	// Bring any pre-existing systemd unit up to date before the restart
	// so operators who installed under the old Restart=on-failure policy
	// inherit Restart=always without having to re-run install.sh.
	if migrated, err := lifecycle.MigrateRestartPolicy(); err != nil {
		log.Printf("Failed to migrate systemd unit: %v", err)
	} else if migrated {
		fmt.Println("Migrated systemd unit: Restart=on-failure → Restart=always")
	}

	// Arm the same rollback watchdog the web update uses, spawned from the
	// backup binary so the restart below can't kill it. It polls the health
	// endpoint and restores bakBin if the new binary doesn't come up within the
	// grace window (binary-only rollback; the DB snapshot above is for manual
	// recovery).
	if cfg := loadCLIConfig(); cfg != nil && cfg.Server.Port > 0 {
		checkURL := selfPanel(cfg).URL("/api/v1/system/info")
		wd := exec.Command(bakBin, "watchdog-update", bakBin, execPath, checkURL, "90")
		// Detach into its own session so the systemctl restart below can't kill it.
		wd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		if err := wd.Start(); err != nil {
			log.Printf("Rollback watchdog failed to start: %v (no auto-rollback — manual restore: cp %s %s)", err, bakBin, execPath)
		} else {
			fmt.Println("Rollback watchdog armed (auto-restores the previous binary if the update fails to come up).")
		}
	}

	// Restart systemd service if active. Use Run() (not Start()) here because
	// the CLI is short-lived — we want the restart to complete and surface
	// errors before the binary exits.
	if err := exec.Command("systemctl", "is-active", "--quiet", "sfpanel").Run(); err == nil {
		fmt.Println("Restarting sfpanel service...")
		if err := exec.Command("systemctl", "restart", "sfpanel").Run(); err != nil {
			log.Printf("Failed to restart service: %v (restart manually with: systemctl restart sfpanel)", err)
		} else {
			fmt.Println("Service restarted.")
		}
	}
}

// cleanupUpdateTempFiles removes orphaned update staging files (<exe>.new and
// <exe>.rollback) left behind by a killed update handler or watchdog. It does
// NOT touch <exe>.bak — that's a valid rollback copy we keep. Best-effort.
func cleanupUpdateTempFiles() {
	exe, err := os.Executable()
	if err != nil {
		return
	}
	for _, sfx := range []string{".new", ".rollback"} {
		if removeErr := os.Remove(exe + sfx); removeErr == nil {
			slog.Info("removed orphaned update temp file", "path", exe+sfx)
		}
	}
}

// jwtOverrideWarning is what a manager says at boot when SFPANEL_JWT_SECRET
// replaces config.yaml's key: the cluster's key, which a rotation changes,
// lives in config.yaml, and the variable puts this manager back on a key of
// its own at every start — tokens it issues are refused on the others, and it
// goes on taking the retired key until the next rotation.
func jwtOverrideWarning(cfg *config.Config, overridden bool) string {
	if !overridden || !cfg.Cluster.Enabled || cfg.Cluster.IsAgent() {
		return ""
	}
	return "SFPANEL_JWT_SECRET replaces the cluster's JWT key on this manager at every start: unset it, or every rotation is undone here at the next restart"
}

// loadCLIConfig reads the panel config the way every CLI subcommand does.
// Returns nil when it cannot be read, so callers degrade instead of failing.
func loadCLIConfig() *config.Config {
	cfgPath := defaultCfgPath
	if envPath := os.Getenv("SFPANEL_CONFIG"); envPath != "" {
		cfgPath = envPath
	}
	cfg, err := config.Load(cfgPath)
	if err != nil {
		return nil
	}
	return cfg
}

// snapshotDBForUpgrade copies the live SQLite DB to a timestamped backup so a
// bad migration in the new binary doesn't strand the operator. The service is
// still running here, so it's a hot copy — the WAL keeps it recoverable.
// We retain the 3 most recent snapshots and prune older ones.
func snapshotDBForUpgrade() error {
	cfgPath := defaultCfgPath
	if envPath := os.Getenv("SFPANEL_CONFIG"); envPath != "" {
		cfgPath = envPath
	}
	cfg, err := config.Load(cfgPath)
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	dbPath := cfg.Database.Path
	if dbPath == "" {
		return fmt.Errorf("database.path empty in config")
	}
	if _, err := os.Stat(dbPath); os.IsNotExist(err) {
		return nil // fresh install, nothing to snapshot
	} else if err != nil {
		return fmt.Errorf("stat db: %w", err)
	}

	ts := time.Now().Format("20060102-150405")
	bakPath := fmt.Sprintf("%s.bak-%s", dbPath, ts)
	if err := copyFileMode(dbPath, bakPath, 0600); err != nil {
		return fmt.Errorf("copy db: %w", err)
	}
	// Copy the WAL/SHM sidecars so the hot snapshot is a consistent set — the
	// live process may hold uncheckpointed pages in the WAL that a .db-only copy
	// would drop on restore.
	for _, sfx := range []string{"-wal", "-shm"} {
		if _, statErr := os.Stat(dbPath + sfx); statErr == nil {
			_ = copyFileMode(dbPath+sfx, bakPath+sfx, 0600)
		}
	}
	fmt.Printf("DB snapshot saved: %s\n", bakPath)

	// Prune all but the 3 newest snapshots. Count only the main .bak files
	// (skip -wal/-shm sidecars) and remove each pruned snapshot's sidecars too.
	entries, err := filepath.Glob(dbPath + ".bak-*")
	if err != nil {
		return nil
	}
	type entryInfo struct {
		path string
		mod  time.Time
	}
	infos := make([]entryInfo, 0, len(entries))
	for _, p := range entries {
		if strings.HasSuffix(p, "-wal") || strings.HasSuffix(p, "-shm") {
			continue
		}
		st, statErr := os.Stat(p)
		if statErr != nil {
			continue
		}
		infos = append(infos, entryInfo{path: p, mod: st.ModTime()})
	}
	if len(infos) <= 3 {
		return nil
	}
	sort.Slice(infos, func(i, j int) bool { return infos[i].mod.After(infos[j].mod) })
	for _, old := range infos[3:] {
		_ = os.Remove(old.path)
		_ = os.Remove(old.path + "-wal")
		_ = os.Remove(old.path + "-shm")
	}
	return nil
}

func copyFileMode(src, dst string, perm os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, perm)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		os.Remove(dst)
		return err
	}
	return out.Close()
}

// configPathArg is the config file the panel starts with: the first argument,
// or config.yaml without one.
//
// Only an argument that can be meant as a file is one. Any other word used to
// be taken for a config path too, and a config that is not there is made: so
// "sudo sfpanel stauts" wrote a config and an empty database into the current
// directory and, where the default port was free, served a second panel on it
// whose setup screen let whoever came first create the admin.
func configPathArg(args []string) (string, error) {
	if len(args) == 0 {
		return "config.yaml", nil
	}
	arg := args[0]
	if ext := strings.ToLower(filepath.Ext(arg)); ext == ".yaml" || ext == ".yml" || strings.ContainsRune(arg, os.PathSeparator) {
		return arg, nil
	}
	if info, err := os.Stat(arg); err == nil && info.Mode().IsRegular() {
		return arg, nil
	}
	return "", fmt.Errorf("sfpanel: unknown command %q (see: sfpanel help). A config file is given as a path or a .yaml name", arg)
}

func printHelp() {
	fmt.Printf("SFPanel %s - Server Management Panel\n\n", version)
	fmt.Println("Usage:")
	fmt.Println("  sfpanel [config.yaml]    Start the panel")
	fmt.Println("  sfpanel version          Show version info")
	fmt.Println("  sfpanel update           Download and install latest version")
	fmt.Println("  sfpanel reset            Delete database and reset to setup wizard")
	fmt.Println("  sfpanel reset-password   Set a new password for an account without the old one")
	fmt.Println("                           (--user NAME when there is more than one; runs on a manager)")
	fmt.Println("  sfpanel cluster <cmd>    Cluster management (init/join/leave/status/token/remove)")
	fmt.Println("  sfpanel agent join ADDR:PORT TOKEN --ca FINGERPRINT")
	fmt.Println("                           Join a cluster as an agent ('sfpanel cluster token --agent' prints the command)")
	fmt.Println("  sfpanel agent status     Show this agent's managers, certificate and panel")
	fmt.Println("  sfpanel agent reset      Make this agent a standalone panel again (--yes to go ahead)")
	fmt.Println("  sfpanel help             Show this help")
}

// dispShim adapts featureAlert.ContainerDispatcher to monitor.EventDispatcher,
// translating the monitor.ContainerEvent shape to the alert package's
// AlertContainerEvent without coupling the two packages.
type dispShim struct {
	c *featureAlert.ContainerDispatcher
}

func (s *dispShim) Dispatch(ctx context.Context, ev *monitor.ContainerEvent) {
	s.c.Dispatch(ctx, &featureAlert.AlertContainerEvent{
		ID:       ev.ContainerID,
		Name:     ev.ContainerName,
		Type:     ev.EventType,
		TS:       ev.TS,
		ExitCode: ev.ExitCode,
	})
}

// lanAlertEvent is lanscan's ScanEvent as the alert package's
// AlertLanEvent, without coupling the two packages.
func lanAlertEvent(ev featureLanScan.ScanEvent) *featureAlert.AlertLanEvent {
	out := &featureAlert.AlertLanEvent{Network: ev.Network, FinishedAt: ev.FinishedAt, Scheduled: ev.Scheduled}
	for _, d := range ev.New {
		out.New = append(out.New, featureAlert.LanSeenDevice{IP: d.IP, MAC: d.MAC, Vendor: d.Vendor, Hostname: d.Hostname})
	}
	known := func(list []featureLanScan.KnownDevice) []featureAlert.LanKnownDevice {
		var out []featureAlert.LanKnownDevice
		for _, d := range list {
			out = append(out, featureAlert.LanKnownDevice{MAC: d.MAC, Name: d.Name, IP: d.IP, Vendor: d.Vendor, Hostname: d.Hostname, LastSeen: d.LastSeen})
		}
		return out
	}
	out.Down, out.Back = known(ev.Down), known(ev.Back)
	for _, c := range ev.Conflicts {
		out.Conflicts = append(out.Conflicts, featureAlert.LanAddressConflict{IP: c.IP, MACs: c.MACs, Vendor: c.Vendor, Certain: c.Certain})
	}
	return out
}

// parseObservabilityRetention maps the small set of allowed retention strings
// to durations. Validation already happens in config.Load; this is a
// best-effort fallback that uses 24h on unrecognized values.
func parseObservabilityRetention(s string) (time.Duration, error) {
	switch s {
	case "6h":
		return 6 * time.Hour, nil
	case "24h":
		return 24 * time.Hour, nil
	case "72h":
		return 72 * time.Hour, nil
	case "7d":
		return 7 * 24 * time.Hour, nil
	case "30d":
		return 30 * 24 * time.Hour, nil
	case "90d":
		return 90 * 24 * time.Hour, nil
	}
	return 24 * time.Hour, nil
}

// localMetricsCollector reads the figures a node's heartbeat carries: a
// manager's to the leader (StartLocalMetrics), an agent's on its link.
func localMetricsCollector(dockerConn *docker.Lazy) func() (cpu, mem, disk float64, containers int) {
	return func() (float64, float64, float64, int) {
		m, mErr := monitor.GetCoreMetrics()
		if mErr != nil {
			return 0, 0, 0, 0
		}
		diskPercent := 0.0
		if d, dErr := monitor.GetDiskPercent(); dErr == nil {
			diskPercent = d
		}
		containers := 0
		if metricsDocker := dockerConn.Client(); metricsDocker != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			if list, lErr := metricsDocker.ListContainers(ctx); lErr == nil {
				for _, c := range list {
					if c.State == "running" {
						containers++
					}
				}
			}
			cancel()
		}
		return m.CPU, m.MemPercent, diskPercent, containers
	}
}

// panelCAReader reads the CA behind the panel's certificate — the managed CA,
// or the operator's ca_file — afresh on each call: a manager's publisher polls
// it, so a re-issue spreads without a restart, and an agent's link reports it
// at boot. nil when there is none to read: plain HTTP, or an operator
// certificate with no ca_file.
func panelCAReader(cfg *config.Config) func() ([]byte, error) {
	tlsCfg := cfg.Server.TLS
	switch {
	case !tlsCfg.Enabled:
		return nil
	case tlsCfg.Managed():
		dir := tlsCfg.Dir
		return func() ([]byte, error) { return paneltls.New(dir).CACertPEM() }
	case tlsCfg.CAFile != "":
		path := tlsCfg.CAFile
		return func() ([]byte, error) { return os.ReadFile(path) }
	default:
		return nil
	}
}

// shutdownServer stops e. Its Shutdown ends the event streams first (see
// middleware.Streams), and the ordinary requests still running get grace to
// finish before their connections are closed. It returns either way: the
// steps after it drain the audit queue and close the database, and exiting
// on a request that outlasted the grace lost the audit rows still queued.
func shutdownServer(e *echo.Echo, grace time.Duration) {
	ctx, cancel := context.WithTimeout(context.Background(), grace)
	defer cancel()
	if err := e.Shutdown(ctx); err != nil {
		slog.Warn("requests still running after the shutdown grace period; closing their connections", "error", err)
		_ = e.Close()
	}
}
