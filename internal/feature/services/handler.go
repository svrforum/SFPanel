package services

import (
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/labstack/echo/v4"
	"github.com/svrforum/SFPanel/internal/api/response"
	"github.com/svrforum/SFPanel/internal/common/exec"
	"github.com/svrforum/SFPanel/internal/common/platform"
	"github.com/svrforum/SFPanel/internal/common/sysguard"
)

var validServiceName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9@._:-]*\.service$`)

// isProtectedServiceUnit delegates to sysguard so the deny-list lives in
// one place. The local function name is kept so existing call sites stay
// untouched; new modules should call sysguard.IsProtectedSystemdUnit
// directly. See internal/common/sysguard/sysguard.go for the canonical
// list (currently sfpanel/dbus/systemd-journald).
func isProtectedServiceUnit(name string) bool {
	return sysguard.IsProtectedSystemdUnit(name)
}

// Refusal is a unit action turned down before systemctl ran, worded as the
// endpoints answer it: the HTTP status, the error code and its details.
type Refusal struct {
	Status  int
	Code    string
	Message string
	Details map[string]string
}

func (r *Refusal) Error() string { return r.Message }

// UnitGuard says whether action ("start", "stop", "restart", "enable" or
// "disable") may run on the unit name on the host info describes; nil when it
// may. It is the Services page's guard, and a task job's service step calls it
// too, so both refuse the same units for the same reasons:
//
//   - a name that is not a .service unit (400 INVALID_NAME);
//   - stop, restart or disable of the panel's own units (403
//     PERMISSION_DENIED);
//   - stop, restart or disable the platform's policy (sysguard.UnitPolicy)
//     refuses (403 SERVICE_PROTECTED), or holds until the operator has
//     confirmed by typing the unit's name (409 SERVICE_CONFIRM_REQUIRED
//     unless confirmed).
//
// start and enable are guarded by the name alone.
func UnitGuard(info platform.Info, name, action string, confirmed bool) *Refusal {
	if !validServiceName.MatchString(name) {
		return &Refusal{Status: http.StatusBadRequest, Code: response.ErrInvalidName, Message: "Invalid service name"}
	}
	switch action {
	case "start", "enable":
		return nil
	case sysguard.ActionStop, sysguard.ActionRestart, sysguard.ActionDisable:
	default:
		return &Refusal{Status: http.StatusBadRequest, Code: response.ErrInvalidRequest,
			Message: fmt.Sprintf("Unknown service action %q", action)}
	}
	if isProtectedServiceUnit(name) {
		return &Refusal{Status: http.StatusForbidden, Code: response.ErrServiceProtected,
			Message: fmt.Sprintf("Refusing to %s protected unit %q via the panel API", action, name),
			Details: map[string]string{"unit": name, "hint": ""}}
	}
	if sysguard.HoldsTerminalSessions(name) {
		return &Refusal{Status: http.StatusForbidden, Code: response.ErrServiceHoldsSessions,
			Message: fmt.Sprintf("Refusing to %s %s: every terminal session of its account runs in it. End them one by one in the terminal", action, name)}
	}
	switch tier, hint := sysguard.UnitPolicy(info, name, action); tier {
	case sysguard.TierRefuse:
		msg := fmt.Sprintf("Refusing to %s %s: the host, its cluster or its guests depend on it", action, name)
		if hint != "" {
			msg += fmt.Sprintf(". To apply network changes, run '%s' instead", hint)
		}
		return &Refusal{Status: http.StatusForbidden, Code: response.ErrServiceProtected, Message: msg,
			Details: map[string]string{"unit": name, "hint": hint}}
	case sysguard.TierConfirm:
		if !confirmed {
			return &Refusal{Status: http.StatusConflict, Code: response.ErrServiceConfirmRequired,
				Message: fmt.Sprintf("Type %s to confirm: it is needed to manage this host or run its guests", name),
				Details: map[string]string{"unit": name}}
		}
	}
	return nil
}

// guardUnitAction answers the request itself, and reports true, when op on
// the unit must not run (UnitGuard). The page confirms a unit that needs it
// by sending its name back as ?confirm=<unit>.
//
// It reports refusal with a bool, not through the error: response.Fail
// returns nil once the 403 is written, and the "if err != nil" this replaced
// therefore never fired — the refusal went out and the unit was stopped anyway.
func guardUnitAction(c echo.Context, name, op string) (bool, error) {
	if r := UnitGuard(platform.Get(), name, op, c.QueryParam("confirm") == name); r != nil {
		return true, response.FailWith(c, r.Status, r.Code, r.Message, r.Details)
	}
	return false, nil
}

type Handler struct {
	Cmd exec.Commander
	// cache holds the per-Handler service list. Per-Handler (not package
	// global) so parallel tests and two router instances don't share state —
	// mirrors the process module's cache placement.
	cache serviceCacheData
}

type ServiceInfo struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	LoadState   string `json:"load_state"`
	ActiveState string `json:"active_state"`
	SubState    string `json:"sub_state"`
	Enabled     string `json:"enabled"`
	// Protection is how the panel treats stop, restart and disable of this
	// unit on this host, so the page can ask for the typed name up front:
	// "refuse" or "confirm" per action, absent for an ordinary unit.
	Protection map[string]string `json:"protection,omitempty"`
}

type ServiceDeps struct {
	Requires   []string `json:"requires,omitempty"`
	RequiredBy []string `json:"required_by,omitempty"`
	WantedBy   []string `json:"wanted_by,omitempty"`
}

type serviceCacheData struct {
	sync.RWMutex
	services []ServiceInfo
	fetched  time.Time
	// enabled is the unit-file map, cached on its own clock. `systemctl
	// list-unit-files` costs PID 1 the better part of a second — measured
	// 830 ms here against 14 ms for list-units — and it answers a question
	// whose answer changes only when someone runs enable or disable, which
	// this handler is the one doing. So it lives for minutes, and the two
	// mutation handlers drop it. The 3-second cache below is for list-units,
	// which is cheap and does change on its own.
	enabled        map[string]string
	enabledFetched time.Time
}

const serviceCacheTTL = 3 * time.Second

// enabledCacheTTL bounds how stale the unit-file map may be when nothing in
// the panel changed it — an operator running `systemctl enable` in a shell
// is the only way it drifts.
const enabledCacheTTL = 5 * time.Minute

// ListServices returns all systemd services.
// GET /system/services
//
// Returns an empty list (not 500) when systemctl is missing — common on
// minimal container hosts and on cluster follower nodes the operator
// reaches via ?node=. The frontend renders "no services found" rather
// than a stack trace.
func (h *Handler) ListServices(c echo.Context) error {
	if !h.Cmd.Exists("systemctl") {
		return response.OK(c, map[string]interface{}{
			"services": []interface{}{},
			"total":    0,
		})
	}
	services, err := h.getCachedServices()
	if err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrServiceError, "Failed to list services")
	}

	return response.OK(c, map[string]interface{}{
		"services": services,
		"total":    len(services),
	})
}

// settleAfter is how long a unit gets before its state is read after an action:
// systemctl start answers as soon as the process is made, and one that ends at
// once was reported as started.
var settleAfter = 1500 * time.Millisecond

// Settled is what became of a unit after it was started, restarted or stopped.
type Settled struct {
	Message     string `json:"message"`
	ActiveState string `json:"active_state,omitempty"`
	SubState    string `json:"sub_state,omitempty"`
	// TriggeredBy are the sockets, timers and paths that are still active and
	// start a stopped unit again.
	TriggeredBy []string `json:"triggered_by,omitempty"`
}

func (h *Handler) settled(c echo.Context, name, message string) Settled {
	ctx := c.Request().Context()
	select {
	case <-ctx.Done():
	case <-time.After(settleAfter):
	}
	out := Settled{Message: message}
	shown, err := h.Cmd.RunCtx(ctx, "systemctl", "show", "-p", "ActiveState,SubState,TriggeredBy", "--", name)
	if err != nil {
		return out
	}
	var triggers []string
	for _, line := range strings.Split(shown, "\n") {
		switch key, value, _ := strings.Cut(strings.TrimSpace(line), "="); key {
		case "ActiveState":
			out.ActiveState = value
		case "SubState":
			out.SubState = value
		case "TriggeredBy":
			triggers = strings.Fields(value)
		}
	}
	for _, t := range triggers {
		if state, _ := h.Cmd.RunCtx(ctx, "systemctl", "is-active", "--", t); strings.TrimSpace(state) == "active" {
			out.TriggeredBy = append(out.TriggeredBy, t)
		}
	}
	return out
}

// StartService starts a systemd service.
// POST /system/services/:name/start
func (h *Handler) StartService(c echo.Context) error {
	name := c.Param("name")
	if !validServiceName.MatchString(name) {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidName, "Invalid service name")
	}

	if out, err := h.Cmd.Run("systemctl", "start", name); err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrStartFailed,
			fmt.Sprintf("Failed to start %s: %s", name, response.SanitizeOutput(strings.TrimSpace(out))))
	}

	h.invalidateServiceCache()
	return response.OK(c, h.settled(c, name, "Service "+name+" started"))
}

// StopService stops a systemd service.
// POST /system/services/:name/stop
func (h *Handler) StopService(c echo.Context) error {
	name := c.Param("name")
	if !validServiceName.MatchString(name) {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidName, "Invalid service name")
	}
	if refused, err := guardUnitAction(c, name, sysguard.ActionStop); refused {
		return err
	}

	if out, err := h.Cmd.Run("systemctl", "stop", name); err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrStopFailed,
			fmt.Sprintf("Failed to stop %s: %s", name, response.SanitizeOutput(strings.TrimSpace(out))))
	}

	h.invalidateServiceCache()
	return response.OK(c, h.settled(c, name, "Service "+name+" stopped"))
}

// RestartService restarts a systemd service.
// POST /system/services/:name/restart
func (h *Handler) RestartService(c echo.Context) error {
	name := c.Param("name")
	if !validServiceName.MatchString(name) {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidName, "Invalid service name")
	}
	if refused, err := guardUnitAction(c, name, sysguard.ActionRestart); refused {
		return err
	}

	if out, err := h.Cmd.Run("systemctl", "restart", name); err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrRestartFailed,
			fmt.Sprintf("Failed to restart %s: %s", name, response.SanitizeOutput(strings.TrimSpace(out))))
	}

	h.invalidateServiceCache()
	return response.OK(c, h.settled(c, name, "Service "+name+" restarted"))
}

// EnableService enables a systemd service to start at boot.
// POST /system/services/:name/enable
func (h *Handler) EnableService(c echo.Context) error {
	name := c.Param("name")
	if !validServiceName.MatchString(name) {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidName, "Invalid service name")
	}

	if out, err := h.Cmd.Run("systemctl", "enable", name); err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrEnableFailed,
			fmt.Sprintf("Failed to enable %s: %s", name, response.SanitizeOutput(strings.TrimSpace(out))))
	}

	h.invalidateEnabledCache()
	h.invalidateServiceCache()
	return response.OK(c, map[string]string{"message": fmt.Sprintf("Service %s enabled", name)})
}

// DisableService disables a systemd service from starting at boot.
// POST /system/services/:name/disable
func (h *Handler) DisableService(c echo.Context) error {
	name := c.Param("name")
	if !validServiceName.MatchString(name) {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidName, "Invalid service name")
	}
	if refused, err := guardUnitAction(c, name, sysguard.ActionDisable); refused {
		return err
	}

	if out, err := h.Cmd.Run("systemctl", "disable", name); err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrDisableFailed,
			fmt.Sprintf("Failed to disable %s: %s", name, response.SanitizeOutput(strings.TrimSpace(out))))
	}

	h.invalidateEnabledCache()
	h.invalidateServiceCache()
	return response.OK(c, map[string]string{"message": fmt.Sprintf("Service %s disabled", name)})
}

// ServiceLogs returns journalctl logs for a service.
// GET /system/services/:name/logs?lines=100
func (h *Handler) ServiceLogs(c echo.Context) error {
	name := c.Param("name")
	if !validServiceName.MatchString(name) {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidName, "Invalid service name")
	}

	lines := 100
	if l := c.QueryParam("lines"); l != "" {
		if n, err := strconv.Atoi(l); err == nil && n > 0 {
			if n > 500 {
				n = 500
			}
			lines = n
		}
	}

	out, err := h.Cmd.Run("journalctl", "-u", name, "--no-pager", "-n", strconv.Itoa(lines), "--output=short-iso")
	if err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrLogError,
			fmt.Sprintf("Failed to read logs for %s", name))
	}

	return response.OK(c, map[string]string{"logs": out})
}

// GetServiceUnit returns the rendered unit file (`systemctl cat`) so operators
// can inspect ExecStart/Restart/Environment without shelling in. Read-only.
func (h *Handler) GetServiceUnit(c echo.Context) error {
	name := c.Param("name")
	if !validServiceName.MatchString(name) {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidName, "Invalid service name")
	}

	out, err := h.Cmd.Run("systemctl", "cat", name)
	if err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrServiceError,
			fmt.Sprintf("Failed to read unit file for %s", name))
	}

	return response.OK(c, map[string]string{"unit": out})
}

// GetServiceDeps returns dependency information for a systemd service.
// GET /system/services/:name/deps
func (h *Handler) GetServiceDeps(c echo.Context) error {
	name := c.Param("name")
	if !validServiceName.MatchString(name) {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidName, "Invalid service name")
	}

	out, err := h.Cmd.Run("systemctl", "show", name, "--property=Requires,RequiredBy,WantedBy")
	if err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrServiceError,
			fmt.Sprintf("Failed to get dependencies for %s", name))
	}

	deps := ServiceDeps{}
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		parts := strings.SplitN(line, "=", 2)
		if len(parts) != 2 {
			continue
		}
		key := strings.TrimSpace(parts[0])
		val := strings.TrimSpace(parts[1])
		if val == "" {
			continue
		}
		items := filterDeps(strings.Fields(val))
		if len(items) == 0 {
			continue
		}
		switch key {
		case "Requires":
			deps.Requires = items
		case "RequiredBy":
			deps.RequiredBy = items
		case "WantedBy":
			deps.WantedBy = items
		}
	}

	return response.OK(c, deps)
}

func filterDeps(items []string) []string {
	noise := map[string]bool{
		"-.mount":      true,
		"init.scope":   true,
		"system.slice": true,
	}
	var result []string
	for _, item := range items {
		if item != "" && !noise[item] {
			result = append(result, item)
		}
	}
	return result
}

func (h *Handler) getCachedServices() ([]ServiceInfo, error) {
	h.cache.RLock()
	if time.Since(h.cache.fetched) < serviceCacheTTL && h.cache.services != nil {
		result := make([]ServiceInfo, len(h.cache.services))
		copy(result, h.cache.services)
		h.cache.RUnlock()
		return result, nil
	}
	h.cache.RUnlock()

	// Cache miss — fetch WITHOUT holding the lock. fetchAllServices runs two
	// systemctl execs; holding the write lock across them would serialize every
	// concurrent list caller behind that multi-hundred-ms pair. Concurrent
	// misses may each fetch (bounded by the 3s TTL); we lock only to publish.
	svcs, err := fetchAllServices(h.Cmd, h.cachedEnabledStates())
	if err != nil {
		return nil, err
	}

	h.cache.Lock()
	h.cache.services = svcs
	h.cache.fetched = time.Now()
	h.cache.Unlock()

	result := make([]ServiceInfo, len(svcs))
	copy(result, svcs)
	return result, nil
}

func (h *Handler) invalidateServiceCache() {
	h.cache.Lock()
	h.cache.fetched = time.Time{}
	h.cache.Unlock()
}

// cachedEnabledStates serves the unit-file map from cache while it is fresh.
// Fetched outside the lock for the same reason the unit list is.
func (h *Handler) cachedEnabledStates() map[string]string {
	h.cache.RLock()
	if h.cache.enabled != nil && time.Since(h.cache.enabledFetched) < enabledCacheTTL {
		m := h.cache.enabled
		h.cache.RUnlock()
		return m
	}
	h.cache.RUnlock()

	m := getEnabledStates(h.Cmd)

	h.cache.Lock()
	h.cache.enabled = m
	h.cache.enabledFetched = time.Now()
	h.cache.Unlock()
	return m
}

// invalidateEnabledCache is for enable and disable only: start, stop and
// restart change a unit's active state, not whether it is enabled.
func (h *Handler) invalidateEnabledCache() {
	h.cache.Lock()
	h.cache.enabled = nil
	h.cache.Unlock()
}

func fetchAllServices(cmd exec.Commander, enabledMap map[string]string) ([]ServiceInfo, error) {
	out, err := cmd.Run("systemctl", "list-units", "--type=service", "--all", "--no-pager", "--plain", "--no-legend")
	if err != nil {
		return nil, err
	}

	info := platform.Get()
	svcs := make([]ServiceInfo, 0)
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		if line == "" {
			continue
		}

		fields := strings.Fields(line)
		if len(fields) < 4 {
			continue
		}

		name := fields[0]
		loadState := fields[1]
		activeState := fields[2]
		subState := fields[3]
		description := ""
		if len(fields) > 4 {
			description = strings.Join(fields[4:], " ")
		}

		enabled := enabledMap[name]
		if enabled == "" {
			enabled = "unknown"
		}

		svcs = append(svcs, ServiceInfo{
			Name:        name,
			Description: description,
			LoadState:   loadState,
			ActiveState: activeState,
			SubState:    subState,
			Enabled:     enabled,
			Protection:  sysguard.UnitProtection(info, name),
		})
	}

	return append(svcs, unloadedServices(info, svcs, enabledMap)...), nil
}

// unloadedServices are the services systemd does not hold in memory, which
// list-units leaves out: installed, not running, and nothing else asks for
// them. One stopped and disabled from the page dropped off the list there and
// then, with no way left to start it again. Static units and templates stay
// out: neither is a thing to switch on.
func unloadedServices(info platform.Info, loaded []ServiceInfo, enabledMap map[string]string) []ServiceInfo {
	have := make(map[string]bool, len(loaded))
	for _, s := range loaded {
		have[s.Name] = true
	}
	var out []ServiceInfo
	for name, state := range enabledMap {
		if have[name] || (state != "enabled" && state != "disabled") || strings.Contains(name, "@.") {
			continue
		}
		out = append(out, ServiceInfo{
			Name: name, LoadState: "not-loaded", ActiveState: "inactive", SubState: "dead",
			Enabled: state, Protection: sysguard.UnitProtection(info, name),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func getEnabledStates(cmd exec.Commander) map[string]string {
	out, err := cmd.Run("systemctl", "list-unit-files", "--type=service", "--no-pager", "--no-legend")
	if err != nil {
		return nil
	}

	result := make(map[string]string)
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) >= 2 {
			result[fields[0]] = fields[1]
		}
	}
	return result
}
