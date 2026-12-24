package docker

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/docker/docker/api/types"
	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/events"
	"github.com/docker/docker/api/types/filters"
	"github.com/docker/docker/api/types/image"
	"github.com/docker/docker/api/types/network"
	"github.com/docker/docker/api/types/registry"
	"github.com/docker/docker/api/types/volume"
	"github.com/docker/docker/client"
	"github.com/docker/docker/pkg/stdcopy"
	"github.com/docker/go-connections/nat"
)

// cache holds a generic cached result with expiration.
type cache[T any] struct {
	mu      sync.Mutex
	data    T
	expires time.Time
}

// get returns cached data if still valid. ok is false on miss/expired.
func (c *cache[T]) get() (T, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if time.Now().Before(c.expires) {
		return c.data, true
	}
	var zero T
	return zero, false
}

// set stores data with the given TTL.
func (c *cache[T]) set(data T, ttl time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.data = data
	c.expires = time.Now().Add(ttl)
}

// invalidate clears the cache so the next get() misses. Use after a
// mutating op that changed the underlying state — without this, the UI
// shows a stale list for up to TTL after the operator clicked Start/Stop.
func (c *cache[T]) invalidate() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.expires = time.Time{}
}

// Client wraps the Docker SDK client with convenience methods for
// container, image, volume, and network management.
type Client struct {
	cli *client.Client

	containersCache cache[[]container.Summary]
	imagesCache     cache[[]ImageWithUsage]

	cpu cpuBaselines
}

// NewClient creates a new Docker client connected to the given host
// (e.g. "unix:///var/run/docker.sock").
//
// On the common Docker-less homeserver the unix socket file is simply
// absent; we gate on its existence so callers (router, observability,
// volume collector) treat that as "Docker not installed" and skip the
// /docker routes entirely instead of serving endpoints that 500 on every
// call. We deliberately do NOT gate on a live Ping: a present socket whose
// daemon is merely down — transiently, or because dockerd starts after the
// panel — still yields a client. The SDK redials per request (API version
// negotiation is deferred), so Docker features recover on their own when
// the daemon returns, without a panel restart. A non-unix host (tcp://)
// implies Docker is intended, so it is never gated here.
func NewClient(host string) (*Client, error) {
	if sock, ok := strings.CutPrefix(host, "unix://"); ok {
		if _, err := os.Stat(sock); err != nil {
			return nil, fmt.Errorf("docker socket not present at %s: %w", sock, err)
		}
	}
	cli, err := client.NewClientWithOpts(
		client.WithHost(host),
		client.WithAPIVersionNegotiation(),
	)
	if err != nil {
		return nil, err
	}
	return &Client{cli: cli}, nil
}

// ---------- Containers ----------

// ListContainers returns all containers (running and stopped).
func (c *Client) ListContainers(ctx context.Context) ([]container.Summary, error) {
	return c.cli.ContainerList(ctx, container.ListOptions{All: true})
}

const containersCacheTTL = 5 * time.Second

// ListContainersCached returns containers from cache or fetches fresh data.
func (c *Client) ListContainersCached(ctx context.Context) ([]container.Summary, error) {
	if data, ok := c.containersCache.get(); ok {
		return data, nil
	}
	containers, err := c.ListContainers(ctx)
	if err != nil {
		return nil, err
	}
	c.containersCache.set(containers, containersCacheTTL)
	return containers, nil
}

// GetContainer inspects a single container by ID or name.
func (c *Client) GetContainer(ctx context.Context, id string) (container.InspectResponse, error) {
	return c.cli.ContainerInspect(ctx, id)
}

// StartContainer starts a stopped container.
func (c *Client) StartContainer(ctx context.Context, id string) error {
	defer c.containersCache.invalidate()
	return c.cli.ContainerStart(ctx, id, container.StartOptions{})
}

// StopContainer gracefully stops a container with a 10-second timeout.
func (c *Client) StopContainer(ctx context.Context, id string) error {
	defer c.containersCache.invalidate()
	timeout := 10
	return c.cli.ContainerStop(ctx, id, container.StopOptions{Timeout: &timeout})
}

// RestartContainer restarts a container with a 10-second timeout.
func (c *Client) RestartContainer(ctx context.Context, id string) error {
	defer c.containersCache.invalidate()
	timeout := 10
	return c.cli.ContainerRestart(ctx, id, container.StopOptions{Timeout: &timeout})
}

// RemoveContainer forcefully removes a container.
func (c *Client) RemoveContainer(ctx context.Context, id string) error {
	defer c.containersCache.invalidate()
	return c.cli.ContainerRemove(ctx, id, container.RemoveOptions{Force: true})
}

// PortBindingSpec is one published port for a created container.
type PortBindingSpec struct {
	HostIP        string `json:"host_ip"`
	HostPort      string `json:"host_port"`
	ContainerPort string `json:"container_port"`
	Protocol      string `json:"protocol"` // tcp (default) or udp
}

// CreateContainerSpec describes a standalone container to create. It's the
// panel's small, explicit subset of the Docker create API — enough to launch a
// service without a compose file, not a full passthrough of every HostConfig
// knob (which would be a footgun surface).
type CreateContainerSpec struct {
	Name          string            `json:"name"`
	Image         string            `json:"image"`
	Command       []string          `json:"command"`
	Env           []string          `json:"env"` // ["KEY=VALUE"]
	Ports         []PortBindingSpec `json:"ports"`
	Volumes       []string          `json:"volumes"`        // ["/host:/container[:ro]"]
	RestartPolicy string            `json:"restart_policy"` // no|always|unless-stopped|on-failure
	Network       string            `json:"network"`        // optional network name/mode
	AutoStart     bool              `json:"auto_start"`
}

// CreateContainer creates (and optionally starts) a standalone container,
// pulling the image first when it isn't present locally so create doesn't fail
// on a fresh host. Returns the new container ID.
func (c *Client) CreateContainer(ctx context.Context, spec CreateContainerSpec) (string, error) {
	defer c.containersCache.invalidate()

	if _, err := c.cli.ImageInspect(ctx, spec.Image); err != nil {
		rc, perr := c.PullImage(ctx, spec.Image)
		if perr != nil {
			return "", fmt.Errorf("pull image: %w", perr)
		}
		// Drain the pull stream to completion (the pull only finishes once the
		// reader is fully consumed) before attempting create.
		_, _ = io.Copy(io.Discard, rc)
		rc.Close()
	}

	exposed := nat.PortSet{}
	bindings := nat.PortMap{}
	for _, p := range spec.Ports {
		proto := p.Protocol
		if proto == "" {
			proto = "tcp"
		}
		port, err := nat.NewPort(proto, p.ContainerPort)
		if err != nil {
			return "", fmt.Errorf("invalid port %q/%s: %w", p.ContainerPort, proto, err)
		}
		exposed[port] = struct{}{}
		if p.HostPort != "" {
			bindings[port] = append(bindings[port], nat.PortBinding{HostIP: p.HostIP, HostPort: p.HostPort})
		}
	}

	cfg := &container.Config{
		Image:        spec.Image,
		Env:          spec.Env,
		ExposedPorts: exposed,
	}
	if len(spec.Command) > 0 {
		cfg.Cmd = spec.Command
	}

	hostCfg := &container.HostConfig{
		PortBindings: bindings,
		Binds:        spec.Volumes,
	}
	if spec.RestartPolicy != "" && spec.RestartPolicy != "no" {
		hostCfg.RestartPolicy = container.RestartPolicy{Name: container.RestartPolicyMode(spec.RestartPolicy)}
	}
	if spec.Network != "" {
		hostCfg.NetworkMode = container.NetworkMode(spec.Network)
	}

	resp, err := c.cli.ContainerCreate(ctx, cfg, hostCfg, nil, nil, spec.Name)
	if err != nil {
		return "", err
	}
	if spec.AutoStart {
		if err := c.cli.ContainerStart(ctx, resp.ID, container.StartOptions{}); err != nil {
			return resp.ID, fmt.Errorf("container created (%s) but failed to start: %w", resp.ID[:12], err)
		}
	}
	return resp.ID, nil
}

// PauseContainer pauses a running container.
func (c *Client) PauseContainer(ctx context.Context, id string) error {
	defer c.containersCache.invalidate()
	return c.cli.ContainerPause(ctx, id)
}

// UnpauseContainer unpauses a paused container.
func (c *Client) UnpauseContainer(ctx context.Context, id string) error {
	defer c.containersCache.invalidate()
	return c.cli.ContainerUnpause(ctx, id)
}

// LogOptions configures container log retrieval.
type LogOptions struct {
	Tail       string // "100", "500", "1000", "all"
	Timestamps bool
	Stream     string // "all", "stdout", "stderr"
	Since      string // "", "1h", "6h", "24h"
}

// ContainerLogs returns a log stream for the given container. The stream
// follows new output and applies the provided LogOptions.
func (c *Client) ContainerLogs(ctx context.Context, id string, opts LogOptions) (io.ReadCloser, error) {
	tail := opts.Tail
	if tail == "" {
		tail = "100"
	}
	if tail == "all" {
		tail = "" // Docker API: empty string means all
	}

	showStdout := opts.Stream != "stderr"
	showStderr := opts.Stream != "stdout"

	var since string
	if opts.Since != "" && opts.Since != "all" {
		// Convert "1h", "6h", "24h" to RFC3339
		dur, err := time.ParseDuration(opts.Since)
		if err == nil {
			since = time.Now().Add(-dur).Format(time.RFC3339)
		}
	}

	return c.cli.ContainerLogs(ctx, id, container.LogsOptions{
		ShowStdout: showStdout,
		ShowStderr: showStderr,
		Follow:     true,
		Tail:       tail,
		Timestamps: opts.Timestamps,
		Since:      since,
	})
}

// ContainerExec creates and attaches to an exec instance in the given
// container. The default command is /bin/sh. It returns the hijacked
// connection for bidirectional I/O and the exec ID.
func (c *Client) ContainerExec(ctx context.Context, id string, cmd []string) (types.HijackedResponse, string, error) {
	if len(cmd) == 0 {
		cmd = []string{"/bin/sh"}
	}

	execConfig := container.ExecOptions{
		Cmd:          cmd,
		AttachStdin:  true,
		AttachStdout: true,
		AttachStderr: true,
		Tty:          true,
	}

	exec, err := c.cli.ContainerExecCreate(ctx, id, execConfig)
	if err != nil {
		return types.HijackedResponse{}, "", err
	}

	resp, err := c.cli.ContainerExecAttach(ctx, exec.ID, container.ExecAttachOptions{Tty: true})
	if err != nil {
		return types.HijackedResponse{}, "", err
	}

	return resp, exec.ID, nil
}

// ExecResult captures the outcome of a one-shot exec inside a container.
// Used by feature handlers (e.g. healthcheck Test now) to validate
// commands without modifying container state.
type ExecResult struct {
	ExitCode   int
	Stdout     string
	Stderr     string
	DurationMS int64
}

// RunOneShotExec executes cmd in container id, captures stdout+stderr
// (demuxed via stdcopy because Docker's exec stream is multiplexed when
// TTY is false), and returns the exit code.
//
// 30-second timeout matches healthcheck conventions; long-hanging
// healthchecks are themselves bugs.
func (c *Client) RunOneShotExec(ctx context.Context, id string, cmd []string) (ExecResult, error) {
	if len(cmd) == 0 {
		return ExecResult{}, fmt.Errorf("empty command")
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	start := time.Now()
	exec, err := c.cli.ContainerExecCreate(ctx, id, container.ExecOptions{
		Cmd:          cmd,
		AttachStdout: true,
		AttachStderr: true,
		Tty:          false, // multiplexed stream → stdcopy
	})
	if err != nil {
		return ExecResult{}, fmt.Errorf("exec create: %w", err)
	}
	resp, err := c.cli.ContainerExecAttach(ctx, exec.ID, container.ExecAttachOptions{Tty: false})
	if err != nil {
		return ExecResult{}, fmt.Errorf("exec attach: %w", err)
	}
	defer resp.Close()

	var stdout, stderr bytes.Buffer
	if _, err := stdcopy.StdCopy(&stdout, &stderr, resp.Reader); err != nil {
		return ExecResult{}, fmt.Errorf("read stream: %w", err)
	}

	inspect, err := c.cli.ContainerExecInspect(ctx, exec.ID)
	if err != nil {
		return ExecResult{}, fmt.Errorf("exec inspect: %w", err)
	}
	return ExecResult{
		ExitCode:   inspect.ExitCode,
		Stdout:     stdout.String(),
		Stderr:     stderr.String(),
		DurationMS: time.Since(start).Milliseconds(),
	}, nil
}

// ExecResize resizes the TTY of a running exec instance.
func (c *Client) ExecResize(ctx context.Context, execID string, cols, rows int) error {
	return c.cli.ContainerExecResize(ctx, execID, container.ResizeOptions{
		Width:  uint(cols),
		Height: uint(rows),
	})
}

// Events streams Docker daemon events. Thin wrapper exposing cli.Events for
// the monitor package's events listener, mirroring ContainerStats.
func (c *Client) Events(ctx context.Context, opts events.ListOptions) (<-chan events.Message, <-chan error) {
	return c.cli.Events(ctx, opts)
}

// ContainerStats returns a stats snapshot for the given container, with the
// previous CPU sample in it (see cpuBaselines). The first reading of a
// container takes one more, a window later, to be measured against.
func (c *Client) ContainerStats(ctx context.Context, id string) (*container.StatsResponse, error) {
	stats, err := c.oneShotStats(ctx, id)
	if err != nil || c.cpu.fill(id, stats, time.Now()) {
		return stats, err
	}
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-time.After(cpuMinWindow):
	}
	if stats, err = c.oneShotStats(ctx, id); err != nil {
		return nil, err
	}
	if !c.cpu.fill(id, stats, time.Now()) {
		// Restarted in between: nothing to compare, so no rate rather than the
		// average since boot.
		stats.PreCPUStats = stats.CPUStats
	}
	return stats, nil
}

func (c *Client) oneShotStats(ctx context.Context, id string) (*container.StatsResponse, error) {
	resp, err := c.cli.ContainerStatsOneShot(ctx, id)
	if err != nil {
		return nil, err
	}
	return decodeStats(resp)
}

func decodeStats(resp container.StatsResponseReader) (*container.StatsResponse, error) {
	defer resp.Body.Close()
	var stats container.StatsResponse
	if err := json.NewDecoder(resp.Body).Decode(&stats); err != nil {
		return nil, err
	}
	return &stats, nil
}

// ContainerStatsResult holds calculated CPU/memory stats for a single container.
type ContainerStatsResult struct {
	ID         string  `json:"id"`
	CPUPercent float64 `json:"cpu_percent"`
	MemPercent float64 `json:"mem_percent"`
	MemUsage   uint64  `json:"mem_usage"`
	MemLimit   uint64  `json:"mem_limit"`
}

// MemUsage returns the actual memory usage by subtracting cache.
// cgroups v1 uses stats["cache"], cgroups v2 uses stats["inactive_file"].
func MemUsage(stats *container.StatsResponse) uint64 {
	usage := stats.MemoryStats.Usage
	if cache, ok := stats.MemoryStats.Stats["inactive_file"]; ok && cache > 0 {
		// cgroups v2
		if usage > cache {
			return usage - cache
		}
	} else if cache, ok := stats.MemoryStats.Stats["cache"]; ok && cache > 0 {
		// cgroups v1
		if usage > cache {
			return usage - cache
		}
	}
	return usage
}

// CalcContainerStats returns calculated CPU/memory stats for a single container.
func (c *Client) CalcContainerStats(ctx context.Context, id string) (*ContainerStatsResult, error) {
	stats, err := c.ContainerStats(ctx, id)
	if err != nil {
		return nil, err
	}

	cpuDelta := float64(stats.CPUStats.CPUUsage.TotalUsage - stats.PreCPUStats.CPUUsage.TotalUsage)
	systemDelta := float64(stats.CPUStats.SystemUsage - stats.PreCPUStats.SystemUsage)
	cpuPercent := 0.0
	if systemDelta > 0 && cpuDelta > 0 {
		cpuPercent = (cpuDelta / systemDelta) * float64(stats.CPUStats.OnlineCPUs) * 100.0
	}

	memUsage := MemUsage(stats)
	memLimit := stats.MemoryStats.Limit
	memPercent := 0.0
	if memLimit > 0 {
		memPercent = float64(memUsage) / float64(memLimit) * 100.0
	}

	return &ContainerStatsResult{
		ID:         id,
		CPUPercent: cpuPercent,
		MemPercent: memPercent,
		MemUsage:   memUsage,
		MemLimit:   memLimit,
	}, nil
}

// statsBatchConcurrency limits parallel Docker stats API calls.
const statsBatchConcurrency = 5

// ContainerStatsBatch returns CPU/memory stats for all running containers in parallel.
func (c *Client) ContainerStatsBatch(ctx context.Context) ([]ContainerStatsResult, error) {
	containers, err := c.ListContainersCached(ctx)
	if err != nil {
		return nil, err
	}

	// Filter running containers.
	var running []container.Summary
	for _, ct := range containers {
		if ct.State == "running" {
			running = append(running, ct)
		}
	}
	if len(running) == 0 {
		return []ContainerStatsResult{}, nil
	}

	type indexedResult struct {
		index  int
		result ContainerStatsResult
		ok     bool
	}

	resultsCh := make(chan indexedResult, len(running))
	sem := make(chan struct{}, statsBatchConcurrency)
	var wg sync.WaitGroup

	for i, ct := range running {
		wg.Add(1)
		go func(idx int, id string) {
			defer wg.Done()
			sem <- struct{}{}        // acquire
			defer func() { <-sem }() // release

			stats, err := c.ContainerStats(ctx, id)
			if err != nil {
				resultsCh <- indexedResult{index: idx, ok: false}
				return
			}

			cpuDelta := float64(stats.CPUStats.CPUUsage.TotalUsage - stats.PreCPUStats.CPUUsage.TotalUsage)
			systemDelta := float64(stats.CPUStats.SystemUsage - stats.PreCPUStats.SystemUsage)
			cpuPercent := 0.0
			if systemDelta > 0 && cpuDelta > 0 {
				cpuPercent = (cpuDelta / systemDelta) * float64(stats.CPUStats.OnlineCPUs) * 100.0
			}

			memUsage := MemUsage(stats)
			memLimit := stats.MemoryStats.Limit
			memPercent := 0.0
			if memLimit > 0 {
				memPercent = float64(memUsage) / float64(memLimit) * 100.0
			}

			resultsCh <- indexedResult{
				index: idx,
				ok:    true,
				result: ContainerStatsResult{
					ID:         id,
					CPUPercent: cpuPercent,
					MemPercent: memPercent,
					MemUsage:   memUsage,
					MemLimit:   memLimit,
				},
			}
		}(i, ct.ID)
	}

	wg.Wait()
	close(resultsCh)

	results := make([]ContainerStatsResult, 0, len(running))
	for ir := range resultsCh {
		if ir.ok {
			results = append(results, ir.result)
		}
	}
	return results, nil
}

// ---------- Images ----------

// ListImages returns all local images.
func (c *Client) ListImages(ctx context.Context) ([]image.Summary, error) {
	return c.cli.ImageList(ctx, image.ListOptions{})
}

// PullImage pulls an image by reference (e.g. "nginx:latest") and
// returns a progress reader.
func (c *Client) PullImage(ctx context.Context, ref string) (io.ReadCloser, error) {
	return c.cli.ImagePull(ctx, ref, image.PullOptions{})
}

// RemoveImage removes an image by ID or reference.
func (c *Client) RemoveImage(ctx context.Context, id string) error {
	defer c.imagesCache.invalidate()
	_, err := c.cli.ImageRemove(ctx, id, image.RemoveOptions{Force: true, PruneChildren: true})
	return err
}

// ForgetLists drops the cached lists after something outside this client (a
// compose command, a finished pull) changed what they hold.
func (c *Client) ForgetLists() {
	c.containersCache.invalidate()
	c.imagesCache.invalidate()
}

// InspectImage returns detailed information about an image.
func (c *Client) InspectImage(ctx context.Context, id string) (image.InspectResponse, error) {
	return c.cli.ImageInspect(ctx, id)
}

// ImageUpdateStatus holds update check result for a single image.
type ImageUpdateStatus struct {
	Image          string `json:"image"`
	Tag            string `json:"tag,omitempty"`
	CurrentID      string `json:"current_id"`
	CurrentDigest  string `json:"current_digest,omitempty"`
	RemoteDigest   string `json:"remote_digest,omitempty"`
	CurrentCreated string `json:"current_created,omitempty"`
	HasUpdate      bool   `json:"has_update"`
	// Pulled: a newer image than the container runs is on this server already.
	// HasUpdate is true with it, whatever the registry said.
	Pulled bool   `json:"pulled,omitempty"`
	Error  string `json:"error,omitempty"`
}

// imageRef is the reference ctr was made from. Docker lists a container by its
// image's bare ID once the tag has moved on to another image, which is what a
// pull without a new `up` leaves behind. Read as a name, that ID was asked of
// the registry ("registry unavailable"), hid the update that was already on
// the disk, and went into the rollback manifest, where no tag can be made of it.
func (c *Client) imageRef(ctx context.Context, ctr container.Summary) string {
	if !strings.HasPrefix(ctr.Image, "sha256:") {
		return ctr.Image
	}
	inspect, err := c.cli.ContainerInspect(ctx, ctr.ID)
	if err != nil || inspect.Config == nil || inspect.Config.Image == "" {
		return ctr.Image
	}
	return inspect.Config.Image
}

// namedImage reports whether ref names an image that a pull can bring a newer
// one of: not one pinned by digest, and not an image's bare ID.
func namedImage(ref string) bool {
	return ref != "" && !strings.Contains(ref, "@") && !strings.HasPrefix(ref, "sha256:")
}

func parseImageTag(ref string) string {
	name := ref
	if i := strings.LastIndex(name, "/"); i >= 0 {
		name = name[i+1:]
	}
	if i := strings.LastIndex(name, ":"); i >= 0 {
		return name[i+1:]
	}
	return "latest"
}

func shortSha(d string) string {
	d = strings.TrimPrefix(d, "sha256:")
	if len(d) > 12 {
		return d[:12]
	}
	return d
}

func shortRepoDigest(repoDigests []string) string {
	for _, rd := range repoDigests {
		if i := strings.Index(rd, "@sha256:"); i >= 0 {
			return shortSha(rd[i+1:])
		}
	}
	return ""
}

// CheckImageUpdate checks if a newer version exists by comparing digests.
func (c *Client) CheckImageUpdate(ctx context.Context, imageRef string) (*ImageUpdateStatus, error) {
	status := &ImageUpdateStatus{Image: imageRef}

	localInspect, err := c.cli.ImageInspect(ctx, imageRef)
	if err != nil {
		status.Error = fmt.Sprintf("inspect: %v", err)
		return status, nil
	}
	id := strings.TrimPrefix(localInspect.ID, "sha256:")
	if len(id) > 12 {
		id = id[:12]
	}
	status.CurrentID = id
	status.Tag = parseImageTag(imageRef)
	status.CurrentDigest = shortRepoDigest(localInspect.RepoDigests)
	status.CurrentCreated = localInspect.Created

	// Use DistributionInspect to get remote digest without pulling
	distInspect, err := c.cli.DistributionInspect(ctx, imageRef, "")
	if err != nil {
		// If distribution inspect fails (auth, private registry), skip
		status.Error = fmt.Sprintf("registry: %v", err)
		return status, nil
	}

	remoteDigest := string(distInspect.Descriptor.Digest)
	status.RemoteDigest = shortSha(remoteDigest)
	hasMatch := false
	for _, d := range localInspect.RepoDigests {
		if strings.Contains(d, remoteDigest) {
			hasMatch = true
			break
		}
	}
	status.HasUpdate = !hasMatch
	return status, nil
}

// ---------- Volumes ----------

// ListVolumes returns all Docker volumes.
func (c *Client) ListVolumes(ctx context.Context) ([]*volume.Volume, error) {
	resp, err := c.cli.VolumeList(ctx, volume.ListOptions{})
	if err != nil {
		return nil, err
	}
	return resp.Volumes, nil
}

// CreateVolume creates a volume with the given name.
func (c *Client) CreateVolume(ctx context.Context, name string) (*volume.Volume, error) {
	vol, err := c.cli.VolumeCreate(ctx, volume.CreateOptions{Name: name})
	if err != nil {
		return nil, err
	}
	return &vol, nil
}

// RemoveVolume removes a volume by name.
func (c *Client) RemoveVolume(ctx context.Context, name string, force bool) error {
	return c.cli.VolumeRemove(ctx, name, force)
}

// ---------- Networks ----------

// ListNetworks returns all Docker networks.
func (c *Client) ListNetworks(ctx context.Context) ([]network.Summary, error) {
	return c.cli.NetworkList(ctx, network.ListOptions{})
}

// CreateNetwork creates a network with the given name and driver.
func (c *Client) CreateNetwork(ctx context.Context, name, driver string) (*network.CreateResponse, error) {
	resp, err := c.cli.NetworkCreate(ctx, name, network.CreateOptions{Driver: driver})
	if err != nil {
		return nil, err
	}
	return &resp, nil
}

// RemoveNetwork removes a network by ID.
func (c *Client) RemoveNetwork(ctx context.Context, id string) error {
	return c.cli.NetworkRemove(ctx, id)
}

// InspectNetwork returns detailed information about a network.
func (c *Client) InspectNetwork(ctx context.Context, id string) (network.Inspect, error) {
	return c.cli.NetworkInspect(ctx, id, network.InspectOptions{})
}

// ConnectNetwork attaches an existing container to a user-defined network.
func (c *Client) ConnectNetwork(ctx context.Context, id, containerID string) error {
	return c.cli.NetworkConnect(ctx, id, containerID, nil)
}

func (c *Client) DisconnectNetwork(ctx context.Context, id, containerID string) error {
	return c.cli.NetworkDisconnect(ctx, id, containerID, false)
}

// ---------- Prune ----------

// PruneContainers removes all stopped containers.
func (c *Client) PruneContainers(ctx context.Context) (container.PruneReport, error) {
	return c.cli.ContainersPrune(ctx, filters.Args{})
}

// PruneImages removes dangling images.
func (c *Client) PruneImages(ctx context.Context) (image.PruneReport, error) {
	defer c.imagesCache.invalidate()
	return c.cli.ImagesPrune(ctx, filters.Args{})
}

// PruneVolumes removes unused volumes.
func (c *Client) PruneVolumes(ctx context.Context) (volume.PruneReport, error) {
	return c.cli.VolumesPrune(ctx, filters.Args{})
}

// PruneNetworks removes the networks no container is on, running or not: the
// ones the networks page marks unused. Docker's own prune takes every network
// without a running container, those of a stopped stack among them, and its
// containers then cannot be started again: they look for the network by an ID
// that is gone.
func (c *Client) PruneNetworks(ctx context.Context) (network.PruneReport, error) {
	report := network.PruneReport{NetworksDeleted: []string{}}
	// Read now, not from the cache: what was started a moment ago counts.
	containers, err := c.cli.ContainerList(ctx, container.ListOptions{All: true})
	if err != nil {
		return report, err
	}
	networks, err := c.listNetworksWithContainers(ctx, containers)
	if err != nil {
		return report, err
	}
	var failed []error
	for _, n := range networks {
		// Docker's own three, and what a swarm shares between its nodes.
		if n.InUse || n.Scope != "local" || n.Name == "bridge" || n.Name == "host" || n.Name == "none" {
			continue
		}
		if err := c.cli.NetworkRemove(ctx, n.Id); err != nil {
			// Put to use since, or removed by somebody else: neither is a fault.
			if !cerrdefs.IsPermissionDenied(err) && !cerrdefs.IsConflict(err) && !cerrdefs.IsNotFound(err) {
				failed = append(failed, fmt.Errorf("%s: %w", n.Name, err))
			}
			continue
		}
		report.NetworksDeleted = append(report.NetworksDeleted, n.Name)
	}
	return report, errors.Join(failed...)
}

// ---------- Docker Hub Search ----------

// SearchImages searches Docker Hub for images matching the given term.
func (c *Client) SearchImages(ctx context.Context, term string, limit int) ([]registry.SearchResult, error) {
	if limit <= 0 {
		limit = 25
	}
	results, err := c.cli.ImageSearch(ctx, term, registry.SearchOptions{Limit: limit})
	if err != nil {
		return nil, fmt.Errorf("search images: %w", err)
	}
	return results, nil
}

// ---------- Enriched List with Usage Info ----------

// ImageWithUsage wraps image data with container usage information.
type ImageWithUsage struct {
	image.Summary
	InUse  bool     `json:"in_use"`
	UsedBy []string `json:"used_by"`
}

const imagesCacheTTL = 10 * time.Second

// ListImagesWithUsage returns all images with container usage information.
// Results are cached for 10 seconds.
func (c *Client) ListImagesWithUsage(ctx context.Context) ([]ImageWithUsage, error) {
	if data, ok := c.imagesCache.get(); ok {
		return data, nil
	}
	containers, err := c.ListContainersCached(ctx)
	if err != nil {
		return nil, err
	}
	result, err := c.listImagesWithContainers(ctx, containers)
	if err != nil {
		return nil, err
	}
	c.imagesCache.set(result, imagesCacheTTL)
	return result, nil
}

// listImagesWithContainers returns all images with usage info derived from the provided containers.
func (c *Client) listImagesWithContainers(ctx context.Context, containers []container.Summary) ([]ImageWithUsage, error) {
	images, err := c.ListImages(ctx)
	if err != nil {
		return nil, err
	}

	usageMap := make(map[string][]string)
	for _, ctr := range containers {
		name := ""
		if len(ctr.Names) > 0 {
			name = strings.TrimPrefix(ctr.Names[0], "/")
		}
		usageMap[ctr.ImageID] = append(usageMap[ctr.ImageID], name)
	}

	result := make([]ImageWithUsage, len(images))
	for i, img := range images {
		usedBy := usageMap[img.ID]
		if usedBy == nil {
			usedBy = []string{}
		}
		result[i] = ImageWithUsage{
			Summary: img,
			InUse:   len(usedBy) > 0,
			UsedBy:  usedBy,
		}
	}
	return result, nil
}

// VolumeWithUsage wraps volume data with container usage information.
type VolumeWithUsage struct {
	Name       string   `json:"Name"`
	Driver     string   `json:"Driver"`
	Mountpoint string   `json:"Mountpoint"`
	CreatedAt  string   `json:"CreatedAt"`
	InUse      bool     `json:"in_use"`
	UsedBy     []string `json:"used_by"`
}

// ListVolumesWithUsage returns all volumes with container usage information.
func (c *Client) ListVolumesWithUsage(ctx context.Context) ([]VolumeWithUsage, error) {
	containers, err := c.ListContainersCached(ctx)
	if err != nil {
		return nil, err
	}
	return c.listVolumesWithContainers(ctx, containers)
}

// listVolumesWithContainers returns all volumes with usage info derived from the provided containers.
func (c *Client) listVolumesWithContainers(ctx context.Context, containers []container.Summary) ([]VolumeWithUsage, error) {
	volumes, err := c.ListVolumes(ctx)
	if err != nil {
		return nil, err
	}

	usageMap := make(map[string][]string)
	for _, ctr := range containers {
		name := ""
		if len(ctr.Names) > 0 {
			name = strings.TrimPrefix(ctr.Names[0], "/")
		}
		for _, m := range ctr.Mounts {
			if m.Type == "volume" {
				usageMap[m.Name] = append(usageMap[m.Name], name)
			}
		}
	}

	result := make([]VolumeWithUsage, len(volumes))
	for i, vol := range volumes {
		usedBy := usageMap[vol.Name]
		if usedBy == nil {
			usedBy = []string{}
		}
		result[i] = VolumeWithUsage{
			Name:       vol.Name,
			Driver:     vol.Driver,
			Mountpoint: vol.Mountpoint,
			CreatedAt:  vol.CreatedAt,
			InUse:      len(usedBy) > 0,
			UsedBy:     usedBy,
		}
	}
	return result, nil
}

// NetworkWithUsage wraps network data with container usage information.
type NetworkWithUsage struct {
	Id     string   `json:"Id"`
	Name   string   `json:"Name"`
	Driver string   `json:"Driver"`
	Scope  string   `json:"Scope"`
	InUse  bool     `json:"in_use"`
	UsedBy []string `json:"used_by"`
}

// ListNetworksWithUsage returns all networks with container usage information.
func (c *Client) ListNetworksWithUsage(ctx context.Context) ([]NetworkWithUsage, error) {
	containers, err := c.ListContainersCached(ctx)
	if err != nil {
		return nil, err
	}
	return c.listNetworksWithContainers(ctx, containers)
}

// listNetworksWithContainers returns all networks with usage info derived from the provided containers.
func (c *Client) listNetworksWithContainers(ctx context.Context, containers []container.Summary) ([]NetworkWithUsage, error) {
	networks, err := c.ListNetworks(ctx)
	if err != nil {
		return nil, err
	}

	usageMap := make(map[string][]string)
	for _, ctr := range containers {
		name := ""
		if len(ctr.Names) > 0 {
			name = strings.TrimPrefix(ctr.Names[0], "/")
		}
		if ctr.NetworkSettings != nil {
			for netName, net := range ctr.NetworkSettings.Networks {
				// A container that was made and never started has its networks by
				// name only.
				key := netName
				if net != nil && net.NetworkID != "" {
					key = net.NetworkID
				}
				usageMap[key] = append(usageMap[key], name)
			}
		}
	}

	result := make([]NetworkWithUsage, len(networks))
	for i, net := range networks {
		usedBy := append(append([]string{}, usageMap[net.ID]...), usageMap[net.Name]...)
		result[i] = NetworkWithUsage{
			Id:     net.ID,
			Name:   net.Name,
			Driver: net.Driver,
			Scope:  net.Scope,
			InUse:  len(usedBy) > 0,
			UsedBy: usedBy,
		}
	}
	return result, nil
}

// ---------- Compose Project Containers ----------

// ListContainersByComposeProject returns containers belonging to a specific compose project.
func (c *Client) ListContainersByComposeProject(ctx context.Context, project string) ([]container.Summary, error) {
	f := filters.NewArgs()
	f.Add("label", fmt.Sprintf("com.docker.compose.project=%s", project))
	return c.cli.ContainerList(ctx, container.ListOptions{All: true, Filters: f})
}
