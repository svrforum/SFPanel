package featuremonitor

import (
	"database/sql"
	"log/slog"
	"net/http"
	"path/filepath"
	"strings"
	"sync"

	"github.com/labstack/echo/v4"
	"github.com/svrforum/SFPanel/internal/api/response"
	"github.com/svrforum/SFPanel/internal/common/exec"
	"github.com/svrforum/SFPanel/internal/common/lastupdate"
	"github.com/svrforum/SFPanel/internal/common/platform"
	"github.com/svrforum/SFPanel/internal/monitor"
)

type Handler struct {
	Version string
	// DB holds what the last update meant to bring; nil in tests.
	DB *sql.DB
	// StacksPath is server.stacks_path, the folder compose stacks and App
	// Store installs go in, named on the pages that create them.
	StacksPath string

	Cmd exec.Commander
	// Platform says what kind of host this is: only a Proxmox VE host has
	// guests to list.
	Platform func() platform.Info
	// PVEDir is where the Proxmox cluster file system is mounted, /etc/pve
	// when empty.
	PVEDir string
}

func (h *Handler) GetSystemInfo(c echo.Context) error {
	hostInfo, err := monitor.GetHostInfo()
	if err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrHostInfoError, "Failed to get host info")
	}

	metrics, err := monitor.GetMetrics()
	if err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrMetricsError, "Failed to get system metrics")
	}

	return response.OK(c, map[string]interface{}{
		"host":    hostInfo,
		"metrics": metrics,
		// Strip the "v" prefix that ldflags injects so the frontend can prefix
		// it once at render. Without this, every consumer that wraps this in
		// `v${version}` produces "vv0.13.0".
		"version": strings.TrimPrefix(h.Version, "v"),
		// From and to of the last update, for a page to say that one did not
		// take: the watchdog then put the old version back and told only the
		// journal.
		"last_update": lastupdate.Read(h.DB),
	})
}

// GetMetricsHistory returns the metrics history collected in memory.
// Optional query param: range=1h|4h|12h|24h (default 24h)
func (h *Handler) GetMetricsHistory(c echo.Context) error {
	rangeStr := c.QueryParam("range")
	history := monitor.GetHistoryRange(rangeStr)
	return response.OK(c, history)
}

// DashboardOverview combines system info and metrics history into a single response.
type DashboardOverview struct {
	Host           *monitor.HostInfo      `json:"host"`
	Metrics        *monitor.Metrics       `json:"metrics"`
	Version        string                 `json:"version"`
	MetricsHistory []monitor.MetricsPoint `json:"metrics_history"`
	UpdateInfo     *monitor.UpdateInfo    `json:"update_info,omitempty"`
	// StacksPath rides on the overview because Layout fetches it for every
	// node and shares it with the pages, so naming the folder costs no request.
	StacksPath string `json:"stacks_path,omitempty"`
}

// GetOverview returns combined system info and metrics history in a single call
// to reduce the number of API requests on dashboard initial load.
func (h *Handler) GetOverview(c echo.Context) error {
	var (
		hostInfo       *monitor.HostInfo
		metrics        *monitor.Metrics
		metricsHistory []monitor.MetricsPoint
		hostErr        error
		metricsErr     error
	)

	var wg sync.WaitGroup
	wg.Add(2)

	go func() {
		defer wg.Done()
		hostInfo, hostErr = monitor.GetHostInfo()
		if hostErr == nil {
			metrics, metricsErr = monitor.GetMetrics()
		}
	}()

	rangeStr := c.QueryParam("range")
	go func() {
		defer wg.Done()
		metricsHistory = monitor.GetHistoryRange(rangeStr)
	}()

	wg.Wait()

	// Don't return 500 when ONE of the three sources fails — the dashboard
	// is the operator's first hint that something is wrong, so partial
	// data + null fields beats a blank page with a 500. The UI already
	// guards against null fields. Errors get logged at WARN so they're
	// still discoverable.
	if hostErr != nil {
		slog.Warn("dashboard overview: host info unavailable", "component", "monitor", "error", hostErr)
	}
	if metricsErr != nil {
		slog.Warn("dashboard overview: metrics unavailable", "component", "monitor", "error", metricsErr)
	}

	updateInfo := monitor.GetUpdateInfo(h.Version)

	overview := DashboardOverview{
		Host:           hostInfo,
		Metrics:        metrics,
		Version:        strings.TrimPrefix(h.Version, "v"),
		MetricsHistory: metricsHistory,
		UpdateInfo:     &updateInfo,
	}
	if h.StacksPath != "" {
		overview.StacksPath = filepath.Clean(h.StacksPath)
	}
	return response.OK(c, overview)
}
