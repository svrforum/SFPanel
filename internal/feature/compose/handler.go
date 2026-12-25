package compose

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/docker/docker/api/types/container"
	"github.com/labstack/echo/v4"
	"github.com/svrforum/SFPanel/internal/api/response"
	"github.com/svrforum/SFPanel/internal/cluster"
	"github.com/svrforum/SFPanel/internal/composex"
	"github.com/svrforum/SFPanel/internal/docker"
	"github.com/svrforum/SFPanel/internal/feature/attention"
	"github.com/svrforum/SFPanel/internal/githubapi"
	"github.com/svrforum/SFPanel/internal/monitor"
	"gopkg.in/yaml.v3"
)

const healthcheckBackupKeep = 5

// pruneHealthcheckBackups deletes oldest .bak.healthcheck.* files in dir,
// keeping at most `keep` most-recent (by mtime). Best-effort — errors
// are logged but never propagated; the freshest backup (the one we just
// wrote) is always preserved by the sort.
//
// We glob on the prefix "<file>.bak.healthcheck." rather than just
// "*.bak*" so we never touch backups created by other tools (e.g. an
// editor's swap files).
func pruneHealthcheckBackups(yamlPath string, keep int) {
	pattern := yamlPath + ".bak.healthcheck.*"
	entries, err := filepath.Glob(pattern)
	if err != nil || len(entries) <= keep {
		return
	}
	type entry struct {
		path  string
		mtime time.Time
	}
	rows := make([]entry, 0, len(entries))
	for _, p := range entries {
		info, err := os.Stat(p)
		if err != nil {
			continue
		}
		rows = append(rows, entry{p, info.ModTime()})
	}
	sort.Slice(rows, func(i, j int) bool {
		return rows[i].mtime.After(rows[j].mtime)
	})
	for _, r := range rows[keep:] {
		if err := os.Remove(r.path); err != nil {
			slog.Warn("failed to prune healthcheck backup", "component", "compose", "path", r.path, "error", err)
		}
	}
}

// Handler exposes REST handlers for Docker Compose project management.
type Handler struct {
	Compose     *docker.ComposeManager
	DB          *sql.DB
	ComposePath string // stacks root (cfg.Server.StacksPath); restore target for migrations

	// clusterMgr is resolved dynamically: set at boot and again when the cluster
	// activates at runtime (live init/join), so migration works without a
	// restart. Guarded because SetClusterMgr races request handlers. Mirrors the
	// auth handler's SetClusterMgr pattern. nil when the panel is standalone.
	clusterMu  sync.RWMutex
	clusterMgr *cluster.Manager

	// migInFlight serializes migrations/imports per stack id so two concurrent
	// runs for the same stack can't interleave destructively (one's cleanup
	// wiping the other's healthy stack). Zero-value ready.
	migInFlight sync.Map

	// volInFlight serializes restores that touch the SAME docker volume. The
	// stack-keyed migInFlight does not cover this: two DISTINCT stacks can share
	// a named/external volume, acquire different stack locks, and race
	// clearVolume + tar-extract on the one shared volume. Keyed by docker volume
	// name; held only for the target import's restore window. Zero-value ready.
	volInFlight sync.Map

	// NodeID is this node's cluster ID, which a migration names as its
	// source: a manager's from its live cluster manager, an agent's the ID it
	// registered under — an agent runs no cluster manager to ask. A handler
	// built without it asks the cluster manager (localNodeID).
	NodeID func() string

	// sessions are the migrations of this node's stacks that a manager is
	// carrying, by session ID (migration_source.go).
	sessions sync.Map
}

// tryAcquireVolumes marks a set of docker volume names as in-flight for a
// restore. All-or-nothing: on success returns the acquired names (release them
// with releaseVolumes); if ANY name is already held it grabs none, returns the
// first contended name, and the caller should 409. Acquired in sorted order for
// deterministic reporting — it is try-only (never blocks), so ordering is not
// needed for deadlock-avoidance.
func (h *Handler) tryAcquireVolumes(names []string) ([]string, string) {
	sorted := append([]string(nil), names...)
	sort.Strings(sorted)
	got := make([]string, 0, len(sorted))
	for _, n := range sorted {
		if _, loaded := h.volInFlight.LoadOrStore(n, true); loaded {
			for _, g := range got {
				h.volInFlight.Delete(g)
			}
			return nil, n
		}
		got = append(got, n)
	}
	return got, ""
}

// releaseVolumes clears in-flight markers for the given docker volume names.
func (h *Handler) releaseVolumes(names []string) {
	for _, n := range names {
		h.volInFlight.Delete(n)
	}
}

// tryAcquireMigration marks a stack id as migrating/importing. Returns false if
// one is already in flight for that id (caller should 409).
func (h *Handler) tryAcquireMigration(id string) bool {
	_, loaded := h.migInFlight.LoadOrStore(id, true)
	return !loaded
}

// releaseMigration clears the in-flight marker for a stack id.
func (h *Handler) releaseMigration(id string) { h.migInFlight.Delete(id) }

// SetClusterMgr updates the live cluster manager. Called at boot with the
// boot-time manager (nil if cluster disabled) and again from the
// OnManagerActivated callback when the cluster comes up at runtime.
func (h *Handler) SetClusterMgr(m *cluster.Manager) {
	h.clusterMu.Lock()
	h.clusterMgr = m
	h.clusterMu.Unlock()
}

// clusterManager returns the live cluster manager, or nil when standalone.
func (h *Handler) clusterManager() *cluster.Manager {
	h.clusterMu.RLock()
	defer h.clusterMu.RUnlock()
	return h.clusterMgr
}

// localNodeID is this node's cluster ID: NodeID as the router wired it, or,
// for a handler built without it, the cluster manager's; "" when standalone.
func (h *Handler) localNodeID() string {
	if h.NodeID != nil {
		return h.NodeID()
	}
	if mgr := h.clusterManager(); mgr != nil {
		return mgr.LocalNodeID()
	}
	return ""
}

// ListProjectsWithStatus returns all compose projects with real-time service status.
func (h *Handler) ListProjectsWithStatus(c echo.Context) error {
	ctx := c.Request().Context()
	projects, err := h.Compose.ListProjectsWithStatus(ctx)
	if err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrComposeError, response.SanitizeOutput(err.Error()))
	}
	if projects == nil {
		projects = []docker.ComposeProjectWithStatus{}
	}
	return response.OK(c, projects)
}

// CreateProject creates a new compose project.
// Accepts JSON body: {"name": "...", "yaml": "..."}.
func (h *Handler) CreateProject(c echo.Context) error {
	var req struct {
		Name string `json:"name"`
		YAML string `json:"yaml"`
		// AcknowledgeRisks lifts the risky tier (docker.sock, privileged, host
		// namespaces, …) after the operator has been shown what the stack asks
		// for. It never lifts the forbidden tier.
		AcknowledgeRisks bool `json:"acknowledge_risks"`
	}
	if err := c.Bind(&req); err != nil {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidRequest, "Invalid request body")
	}
	if req.Name == "" || req.YAML == "" {
		return response.Fail(c, http.StatusBadRequest, response.ErrMissingFields, "Name and yaml are required")
	}
	// Same compose-safety gate the App Store one-click installer uses. Two
	// tiers: the panel's own secrets are refused whatever the caller says,
	// everything else (privileged, host namespaces, docker.sock, devices, …)
	// is refused until the operator has seen the findings and acknowledged
	// them — the App Store's own catalog is full of stacks that need them.
	report, err := composex.Analyze(req.YAML)
	if err != nil {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidYAML, err.Error())
	}
	if verr := report.Error(req.AcknowledgeRisks); verr != nil {
		code := response.ErrComposeRisky
		if len(report.Forbidden) > 0 {
			code = response.ErrComposeForbidden
		}
		return response.Fail(c, http.StatusBadRequest, code, verr.Error())
	}

	ctx := c.Request().Context()
	project, err := h.Compose.CreateProject(ctx, req.Name, req.YAML)
	if errors.Is(err, docker.ErrProjectExists) {
		// The name is taken: the operator's conflict, answered as the Git
		// import answers it. It used to be a 500 COMPOSE_ERROR.
		return response.Fail(c, http.StatusConflict, response.ErrStackAlreadyExists, response.SanitizeOutput(err.Error()))
	}
	if err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrComposeError, response.SanitizeOutput(err.Error()))
	}
	return response.OK(c, project)
}

// GetProject returns a single compose project by name, including the YAML content.
func (h *Handler) GetProject(c echo.Context) error {
	name := c.Param("project")
	ctx := c.Request().Context()

	project, err := h.Compose.GetProject(ctx, name)
	if err != nil {
		return response.Fail(c, http.StatusNotFound, response.ErrNotFound, response.SanitizeOutput(err.Error()))
	}

	yaml, _, err := h.Compose.GetProjectYAML(ctx, name)
	if err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrComposeError, response.SanitizeOutput(err.Error()))
	}

	return response.OK(c, map[string]interface{}{
		"project": project,
		"yaml":    yaml,
	})
}

// UpdateProject updates the YAML content of an existing compose project.
// Accepts JSON body: {"yaml": "..."}.
func (h *Handler) UpdateProject(c echo.Context) error {
	name := c.Param("project")
	var req struct {
		YAML string `json:"yaml"`
		// AcknowledgeRisks: see CreateProject.
		AcknowledgeRisks bool `json:"acknowledge_risks"`
	}
	if err := c.Bind(&req); err != nil {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidRequest, "Invalid request body")
	}
	if req.YAML == "" {
		return response.Fail(c, http.StatusBadRequest, response.ErrMissingFields, "YAML content is required")
	}
	report, err := composex.Analyze(req.YAML)
	if err != nil {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidYAML, err.Error())
	}
	if verr := report.Error(req.AcknowledgeRisks); verr != nil {
		code := response.ErrComposeRisky
		if len(report.Forbidden) > 0 {
			code = response.ErrComposeForbidden
		}
		return response.Fail(c, http.StatusBadRequest, code, verr.Error())
	}

	ctx := c.Request().Context()
	if err := h.Compose.UpdateProject(ctx, name, req.YAML); err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrComposeError, response.SanitizeOutput(err.Error()))
	}
	return response.OK(c, map[string]string{"message": "project updated"})
}

// DeleteProject deletes a compose project by name.
// Query params: removeImages=true, removeVolumes=true
func (h *Handler) DeleteProject(c echo.Context) error {
	name := c.Param("project")
	ctx := finish(c)
	removeImages := c.QueryParam("removeImages") == "true"
	removeVolumes := c.QueryParam("removeVolumes") == "true"

	if err := h.Compose.DeleteProject(ctx, name, removeImages, removeVolumes); err != nil {
		var shared *docker.FolderSharedError
		if errors.As(err, &shared) {
			return response.FailWith(c, http.StatusConflict, response.ErrComposeFolderShared, err.Error(), map[string]string{"projects": strings.Join(shared.Projects, ", ")})
		}
		return response.Fail(c, http.StatusInternalServerError, response.ErrComposeError, response.SanitizeOutput(err.Error()))
	}

	// Clean up appstore install record if exists
	if h.DB != nil {
		_, _ = h.DB.Exec("DELETE FROM settings WHERE key = ?", "appstore_installed_"+name)
	}

	return response.OK(c, map[string]string{"message": "project deleted"})
}

// ProjectUp starts a compose project (docker compose up -d).
func (h *Handler) ProjectUp(c echo.Context) error {
	name := c.Param("project")
	ctx := finish(c)

	output, err := h.Compose.Up(ctx, name)
	if err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrComposeError, response.SanitizeOutput(output))
	}
	return response.OK(c, map[string]string{"output": output})
}

// ProjectDown stops a compose project (docker compose down).
func (h *Handler) ProjectDown(c echo.Context) error {
	name := c.Param("project")
	ctx := finish(c)

	output, err := h.Compose.Down(ctx, name)
	if err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrComposeError, response.SanitizeOutput(output))
	}
	return response.OK(c, map[string]string{"output": output})
}

// ProjectStop preserves containers and networks while stopping their processes.
func (h *Handler) ProjectStop(c echo.Context) error {
	output, err := h.Compose.Stop(finish(c), c.Param("project"))
	if err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrComposeError, response.SanitizeOutput(output))
	}
	return response.OK(c, map[string]string{"output": output})
}

// GetProjectServices returns the runtime state of each service in a compose project.
func (h *Handler) GetProjectServices(c echo.Context) error {
	name := c.Param("project")
	ctx := c.Request().Context()

	services, err := h.Compose.GetProjectServices(ctx, name)
	if err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrComposeError, response.SanitizeOutput(err.Error()))
	}
	if services == nil {
		services = []docker.ComposeService{}
	}
	containers := make([]container.Summary, 0, len(services))
	for _, s := range services {
		containers = append(containers, container.Summary{ID: s.ContainerID, State: s.State, Status: s.Status})
	}
	stopped, startFailed := monitor.RequestedStops(ctx, h.DB, h.Compose.DockerClient(), containers)
	aside := attention.PutAside(ctx, h.DB)
	for i := range services {
		services[i].Dismissed = aside[services[i].ContainerName]
		services[i].StopRequested = stopped[services[i].ContainerID]
		services[i].StartFailed = startFailed[services[i].ContainerID]
	}
	return response.OK(c, services)
}

// GetEnv returns the .env file content for a compose project.
func (h *Handler) GetEnv(c echo.Context) error {
	name := c.Param("project")
	ctx := c.Request().Context()

	content, err := h.Compose.GetProjectEnv(ctx, name)
	if err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrComposeError, response.SanitizeOutput(err.Error()))
	}
	return response.OK(c, map[string]string{"content": content})
}

// UpdateEnv updates the .env file content for a compose project.
// Accepts JSON body: {"content": "..."}.
func (h *Handler) UpdateEnv(c echo.Context) error {
	name := c.Param("project")
	var req struct {
		Content string `json:"content"`
	}
	if err := c.Bind(&req); err != nil {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidRequest, "Invalid request body")
	}

	ctx := c.Request().Context()
	if err := h.Compose.UpdateProjectEnv(ctx, name, req.Content); err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrComposeError, response.SanitizeOutput(err.Error()))
	}
	return response.OK(c, map[string]string{"message": "env updated"})
}

// RestartService restarts a single service in a compose project.
func (h *Handler) RestartService(c echo.Context) error {
	project := c.Param("project")
	service := c.Param("service")
	ctx := finish(c)

	output, err := h.Compose.RestartService(ctx, project, service)
	if err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrComposeError, response.SanitizeOutput(output))
	}
	return response.OK(c, map[string]string{"output": output})
}

// StopService stops a single service in a compose project.
func (h *Handler) StopService(c echo.Context) error {
	project := c.Param("project")
	service := c.Param("service")
	ctx := finish(c)

	output, err := h.Compose.StopService(ctx, project, service)
	if err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrComposeError, response.SanitizeOutput(output))
	}
	return response.OK(c, map[string]string{"output": output})
}

// StartService starts a single service in a compose project.
func (h *Handler) StartService(c echo.Context) error {
	project := c.Param("project")
	service := c.Param("service")
	ctx := finish(c)

	output, err := h.Compose.StartService(ctx, project, service)
	if err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrComposeError, response.SanitizeOutput(output))
	}
	return response.OK(c, map[string]string{"output": output})
}

// ValidateProject validates the docker-compose.yml of a project using `docker compose config`.
func (h *Handler) ValidateProject(c echo.Context) error {
	name := c.Param("project")
	ctx := c.Request().Context()

	var body struct {
		YAML *string `json:"yaml"`
	}
	var output string
	var err error
	if c.Request().ContentLength != 0 {
		if err := c.Bind(&body); err != nil {
			return response.Fail(c, http.StatusBadRequest, response.ErrComposeError, "Invalid validation request")
		}
	}
	if body.YAML != nil {
		output, err = h.Compose.ValidateDraft(ctx, name, *body.YAML)
	} else {
		output, err = h.Compose.ValidateConfig(ctx, name)
	}
	if err != nil {
		return response.OK(c, map[string]interface{}{
			"valid":   false,
			"message": output,
		})
	}
	return response.OK(c, map[string]interface{}{
		"valid":   true,
		"message": "Configuration is valid",
	})
}

// failureText is what compose printed, or the error where it never ran: an
// update or rollback refused before that answered with an empty message.
func failureText(output string, err error) string {
	if strings.TrimSpace(output) == "" {
		output = err.Error()
	}
	return response.SanitizeOutput(output)
}

// finish is the context of a command that has to see itself through once
// begun. Tied to the request, a stop or a down that outlived the browser's
// patience (or its tab) was killed with half the stack still up; and a deploy
// or an update followed on a phone was killed when the phone locked, after it
// had removed the old containers and before it had started the new ones.
func finish(c echo.Context) context.Context {
	return context.WithoutCancel(c.Request().Context())
}

// CheckStackUpdates checks for image updates in a compose project.
func (h *Handler) CheckStackUpdates(c echo.Context) error {
	name := c.Param("project")
	ctx := c.Request().Context()

	result, err := h.Compose.CheckStackUpdates(ctx, name)
	if err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrComposeError, response.SanitizeOutput(err.Error()))
	}
	return response.OK(c, result)
}

// UpdateStack pulls latest images and recreates containers.
func (h *Handler) UpdateStack(c echo.Context) error {
	name := c.Param("project")
	ctx := finish(c)

	output, err := h.Compose.UpdateStack(ctx, name)
	if err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrComposeError, failureText(output, err))
	}
	return response.OK(c, map[string]string{"output": output})
}

// RollbackStack restores previous image versions.
func (h *Handler) RollbackStack(c echo.Context) error {
	name := c.Param("project")
	ctx := finish(c)

	output, err := h.Compose.RollbackStack(ctx, name)
	if err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrComposeError, failureText(output, err))
	}
	return response.OK(c, map[string]string{"output": output})
}

// HasRollback returns rollback availability and image details for a project.
func (h *Handler) HasRollback(c echo.Context) error {
	name := c.Param("project")
	ctx := c.Request().Context()
	return response.OK(c, h.Compose.GetRollbackInfo(ctx, name))
}

// ProjectUpStream starts a compose project with SSE streaming output.
func (h *Handler) ProjectUpStream(c echo.Context) error {
	name := c.Param("project")
	ctx := finish(c)

	c.Response().Header().Set("Content-Type", "text/event-stream")
	c.Response().Header().Set("Cache-Control", "no-cache")
	c.Response().Header().Set("Connection", "keep-alive")
	c.Response().WriteHeader(http.StatusOK)

	flusher := c.Response()
	sendEvent := func(phase, line string) {
		data, _ := json.Marshal(map[string]string{"phase": phase, "line": line})
		fmt.Fprintf(flusher, "data: %s\n\n", data)
		flusher.Flush()
	}

	sendEvent("deploy", "Starting deployment...")

	err := h.Compose.UpStream(ctx, name, func(line string) {
		sendEvent("deploy", line)
	})

	if err != nil {
		sendEvent("error", response.SanitizeOutput(err.Error()))
	} else {
		sendEvent("complete", "Deployment completed successfully")
	}

	return nil
}

// UpdateStackStream pulls latest images and recreates containers with SSE streaming.
func (h *Handler) UpdateStackStream(c echo.Context) error {
	name := c.Param("project")
	ctx := finish(c)

	c.Response().Header().Set("Content-Type", "text/event-stream")
	c.Response().Header().Set("Cache-Control", "no-cache")
	c.Response().Header().Set("Connection", "keep-alive")
	c.Response().WriteHeader(http.StatusOK)

	flusher := c.Response()
	sendEvent := func(phase, line string) {
		data, _ := json.Marshal(map[string]string{"phase": phase, "line": line})
		fmt.Fprintf(flusher, "data: %s\n\n", data)
		flusher.Flush()
	}

	sendEvent("pull", "Starting update...")

	err := h.Compose.UpdateStackStream(ctx, name, func(line string) {
		sendEvent("update", line)
	})

	if err != nil {
		sendEvent("error", response.SanitizeOutput(err.Error()))
	} else {
		sendEvent("complete", "Update completed successfully")
	}

	return nil
}

// DiffStack returns a categorized diff between the deployed compose YAML
// for :project and the YAML supplied in the request body.
// POST /api/v1/docker/compose/:project/diff   {"yaml": "..."}
func (h *Handler) DiffStack(c echo.Context) error {
	name := c.Param("project")
	if name == "" {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidRequest, "project name required")
	}
	var req struct {
		YAML string `json:"yaml"`
	}
	if err := c.Bind(&req); err != nil {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidRequest, "invalid request body")
	}
	if req.YAML == "" {
		return response.Fail(c, http.StatusBadRequest, response.ErrMissingFields, "yaml required")
	}

	ctx := c.Request().Context()
	deployedYAML, _, err := h.Compose.GetProjectYAML(ctx, name)
	if err != nil {
		return response.Fail(c, http.StatusNotFound, response.ErrNotFound, response.SanitizeOutput(err.Error()))
	}

	res, err := ComputeDiff(deployedYAML, req.YAML)
	if err != nil {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidYAML, response.SanitizeOutput(err.Error()))
	}
	return response.OK(c, res)
}

// ImportFromGit reads one compose file from a GitHub repo through the Contents
// API (one-shot, no persistent link) and creates a stack from it.
// POST /api/v1/docker/compose/import
func (h *Handler) ImportFromGit(c echo.Context) error {
	var req ImportRequest
	if err := c.Bind(&req); err != nil {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidRequest, "invalid request body")
	}
	if req.Branch == "" {
		req.Branch = "main"
	}
	if req.Path == "" {
		req.Path = "docker-compose.yml"
	}
	if err := validateImportRequest(req); err != nil {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidRequest, err.Error())
	}

	ctx, cancel := context.WithTimeout(c.Request().Context(), importFetchTimeout)
	defer cancel()

	yamlBody, err := fetchComposeFile(ctx, req)
	if err != nil {
		status, code, msg, details := githubapi.Refusal(err)
		return response.FailWith(c, status, code, msg, details)
	}

	report, aerr := composex.Analyze(yamlBody)
	if aerr != nil {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidYAML, aerr.Error())
	}
	if verr := report.Error(req.AcknowledgeRisks); verr != nil {
		code := response.ErrComposeRisky
		if len(report.Forbidden) > 0 {
			code = response.ErrComposeForbidden
		}
		return response.Fail(c, http.StatusBadRequest, code, verr.Error())
	}

	project, err := h.Compose.CreateProject(ctx, req.Name, yamlBody)
	if err != nil {
		if errors.Is(err, docker.ErrProjectExists) {
			return response.Fail(c, http.StatusConflict, response.ErrStackAlreadyExists,
				"이미 존재하는 스택 이름입니다.")
		}
		return response.Fail(c, http.StatusInternalServerError, response.ErrComposeError,
			response.SanitizeOutput(err.Error()))
	}

	return response.OK(c, map[string]string{"project_name": project.Name})
}

// ServiceLogs returns the last N lines of logs for a service.
func (h *Handler) ServiceLogs(c echo.Context) error {
	project := c.Param("project")
	service := c.Param("service")

	tail := 100
	if t := c.QueryParam("tail"); t != "" {
		if parsed, err := strconv.Atoi(t); err == nil && parsed > 0 {
			tail = parsed
		}
	}

	ctx := c.Request().Context()
	output, err := h.Compose.ServiceLogs(ctx, project, service, tail)
	if err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrComposeError, response.SanitizeOutput(output))
	}
	return response.OK(c, map[string]string{"logs": output})
}

// ApplyHealthcheck inserts or replaces the healthcheck block on a
// service of the named compose project. Implements the five stability
// guarantees per docs/superpowers/specs/2026-05-06-healthcheck-composer-design.md:
//
//  1. yaml.v3 Node-API round-trip preservation (in ApplyHealthcheck pure func)
//  2. Backup-before-write to docker-compose.yml.bak.healthcheck.<unix-ms>
//  3. Pre-flight re-parse of the new YAML before writing to disk
//  4. base_yaml_sha256 concurrent-edit precondition
//  5. No automatic deploy — returns the new YAML and lets the editor flow
//     ship it on the operator's explicit Save & Deploy.
func (h *Handler) ApplyHealthcheck(c echo.Context) error {
	project := c.Param("project")
	service := c.Param("service")
	if project == "" || service == "" {
		return response.Fail(c, http.StatusBadRequest, response.ErrMissingFields, "project and service required")
	}

	var req struct {
		HealthcheckSpec
		Replace        bool   `json:"replace"`
		BaseYAMLSHA256 string `json:"base_yaml_sha256"`
	}
	if err := c.Bind(&req); err != nil {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidBody, "invalid request body")
	}
	if err := req.validate(); err != nil {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidValue, err.Error())
	}

	if h.Compose == nil {
		return response.Fail(c, http.StatusServiceUnavailable, response.ErrInternalError, "compose manager not configured")
	}

	yamlPath, _ := h.Compose.ResolveComposeFile(c.Request().Context(), project)
	if yamlPath == "" {
		return response.Fail(c, http.StatusNotFound, response.ErrNotFound, "compose file not found for project")
	}
	original, err := os.ReadFile(yamlPath)
	if err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrReadError, response.SanitizeOutput(err.Error()))
	}

	if req.BaseYAMLSHA256 != "" {
		sum := sha256.Sum256(original)
		if hex.EncodeToString(sum[:]) != req.BaseYAMLSHA256 {
			return response.Fail(c, http.StatusConflict, response.ErrAlreadyExists,
				"compose file changed externally — reload before applying healthcheck")
		}
	}

	newYAML, err := ApplyHealthcheck(string(original), service, req.HealthcheckSpec, req.Replace)
	switch {
	case errors.Is(err, ErrServiceNotFound):
		return response.Fail(c, http.StatusNotFound, response.ErrNotFound, err.Error())
	case errors.Is(err, ErrHealthcheckExists):
		return response.Fail(c, http.StatusConflict, response.ErrAlreadyExists, err.Error())
	case err != nil:
		return response.Fail(c, http.StatusInternalServerError, response.ErrInternalError, response.SanitizeOutput(err.Error()))
	}

	var sanity yaml.Node
	if err := yaml.Unmarshal([]byte(newYAML), &sanity); err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrInternalError,
			"healthcheck transform produced unparseable YAML: "+response.SanitizeOutput(err.Error()))
	}

	backupPath := yamlPath + ".bak.healthcheck." + strconv.FormatInt(time.Now().UnixMilli(), 10)
	if err := os.WriteFile(backupPath, original, 0o600); err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrWriteError,
			"backup failed: "+response.SanitizeOutput(err.Error()))
	}

	tmp := yamlPath + ".tmp"
	if err := os.WriteFile(tmp, []byte(newYAML), 0o600); err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrWriteError,
			response.SanitizeOutput(err.Error()))
	}
	if err := os.Rename(tmp, yamlPath); err != nil {
		_ = os.Remove(tmp)
		return response.Fail(c, http.StatusInternalServerError, response.ErrWriteError,
			response.SanitizeOutput(err.Error()))
	}

	pruneHealthcheckBackups(yamlPath, healthcheckBackupKeep)

	return response.OK(c, map[string]any{
		"yaml":        newYAML,
		"backup_path": backupPath,
	})
}

// TestHealthcheck runs the supplied healthcheck command inside the
// running container for a service and returns the exit code, stdout,
// stderr, and duration. Read-only — never writes to disk, never
// modifies the container.
func (h *Handler) TestHealthcheck(c echo.Context) error {
	project := c.Param("project")
	service := c.Param("service")
	if project == "" || service == "" {
		return response.Fail(c, http.StatusBadRequest, response.ErrMissingFields, "project and service required")
	}

	var spec HealthcheckSpec
	if err := c.Bind(&spec); err != nil {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidBody, "invalid request body")
	}
	if spec.TestType == "NONE" {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidValue, "NONE has no command to test")
	}
	if err := spec.validate(); err != nil {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidValue, err.Error())
	}

	if h.Compose == nil {
		return response.Fail(c, http.StatusServiceUnavailable, response.ErrInternalError, "compose manager not configured")
	}

	services, err := h.Compose.GetProjectServices(c.Request().Context(), project)
	if err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrInternalError, response.SanitizeOutput(err.Error()))
	}
	var containerID string
	for _, svc := range services {
		if svc.Name == service && svc.State == "running" {
			containerID = svc.ContainerID
			break
		}
	}
	if containerID == "" {
		return response.Fail(c, http.StatusServiceUnavailable, response.ErrInternalError,
			"service not running — start it first to test the healthcheck")
	}

	var cmd []string
	switch spec.TestType {
	case "CMD-SHELL":
		cmd = []string{"sh", "-c", spec.TestValue}
	case "CMD":
		cmd = strings.Split(spec.TestValue, "|")
	default:
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidValue, "unsupported test_type for testing")
	}

	docker := h.Compose.DockerClient()
	if docker == nil {
		return response.Fail(c, http.StatusServiceUnavailable, response.ErrInternalError, "docker client not available")
	}
	res, err := docker.RunOneShotExec(c.Request().Context(), containerID, cmd)
	if err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrInternalError, response.SanitizeOutput(err.Error()))
	}

	return response.OK(c, map[string]any{
		"exit_code":   res.ExitCode,
		"stdout":      response.SanitizeOutput(res.Stdout),
		"stderr":      response.SanitizeOutput(res.Stderr),
		"duration_ms": res.DurationMS,
	})
}

// RemoveHealthcheck deletes the healthcheck block from the named
// service. Implements the same five stability guarantees as
// ApplyHealthcheck (sha256 precondition, backup, pre-flight re-parse,
// atomic write, no auto-deploy) plus backup retention.
func (h *Handler) RemoveHealthcheck(c echo.Context) error {
	project := c.Param("project")
	service := c.Param("service")
	if project == "" || service == "" {
		return response.Fail(c, http.StatusBadRequest, response.ErrMissingFields, "project and service required")
	}

	var req struct {
		BaseYAMLSHA256 string `json:"base_yaml_sha256"`
	}
	if err := c.Bind(&req); err != nil {
		return response.Fail(c, http.StatusBadRequest, response.ErrInvalidBody, "invalid request body")
	}

	if h.Compose == nil {
		return response.Fail(c, http.StatusServiceUnavailable, response.ErrInternalError, "compose manager not configured")
	}

	yamlPath, _ := h.Compose.ResolveComposeFile(c.Request().Context(), project)
	if yamlPath == "" {
		return response.Fail(c, http.StatusNotFound, response.ErrNotFound, "compose file not found for project")
	}
	original, err := os.ReadFile(yamlPath)
	if err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrReadError, response.SanitizeOutput(err.Error()))
	}

	if req.BaseYAMLSHA256 != "" {
		sum := sha256.Sum256(original)
		if hex.EncodeToString(sum[:]) != req.BaseYAMLSHA256 {
			return response.Fail(c, http.StatusConflict, response.ErrAlreadyExists,
				"compose file changed externally — reload before removing healthcheck")
		}
	}

	newYAML, err := RemoveHealthcheck(string(original), service)
	switch {
	case errors.Is(err, ErrServiceNotFound):
		return response.Fail(c, http.StatusNotFound, response.ErrNotFound, err.Error())
	case err != nil:
		return response.Fail(c, http.StatusInternalServerError, response.ErrInternalError, response.SanitizeOutput(err.Error()))
	}

	var sanity yaml.Node
	if err := yaml.Unmarshal([]byte(newYAML), &sanity); err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrInternalError,
			"healthcheck removal produced unparseable YAML: "+response.SanitizeOutput(err.Error()))
	}

	backupPath := yamlPath + ".bak.healthcheck." + strconv.FormatInt(time.Now().UnixMilli(), 10)
	if err := os.WriteFile(backupPath, original, 0o600); err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrWriteError,
			"backup failed: "+response.SanitizeOutput(err.Error()))
	}

	tmp := yamlPath + ".tmp"
	if err := os.WriteFile(tmp, []byte(newYAML), 0o600); err != nil {
		return response.Fail(c, http.StatusInternalServerError, response.ErrWriteError,
			response.SanitizeOutput(err.Error()))
	}
	if err := os.Rename(tmp, yamlPath); err != nil {
		_ = os.Remove(tmp)
		return response.Fail(c, http.StatusInternalServerError, response.ErrWriteError,
			response.SanitizeOutput(err.Error()))
	}

	pruneHealthcheckBackups(yamlPath, healthcheckBackupKeep)

	return response.OK(c, map[string]any{
		"yaml":        newYAML,
		"backup_path": backupPath,
	})
}
