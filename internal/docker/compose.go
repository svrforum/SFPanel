package docker

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/docker/docker/api/types/container"

	"github.com/svrforum/SFPanel/internal/composex"
)

var validProjectName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]*$`)

// validImageID matches Docker image IDs (with optional sha256: prefix).
var validImageID = regexp.MustCompile(`^(sha256:)?[a-f0-9]{12,64}$`)

// validImageRef matches Docker image references including registry:port/name:tag format.
var validImageRef = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._/-]*(:[0-9]+)?(/[a-zA-Z0-9._/-]+)*(:[a-zA-Z0-9._-]+)?$`)

// validServiceName matches valid Docker Compose service names.
var validServiceName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]*$`)

// Supported compose file names in priority order.
var composeFileNames = []string{
	"docker-compose.yml",
	"docker-compose.yaml",
	"compose.yml",
	"compose.yaml",
}

// ComposeProject represents a Docker Compose project discovered from the filesystem.
type ComposeProject struct {
	Name        string `json:"name"`
	ComposeFile string `json:"compose_file"` // filename found (e.g., "docker-compose.yml")
	HasEnv      bool   `json:"has_env"`
	Path        string `json:"path"` // full directory path
}

// ComposeService represents a single service within a compose project with its runtime state.
type ComposeService struct {
	Name           string `json:"name"`
	ContainerID    string `json:"container_id"`
	Image          string `json:"image"`
	State          string `json:"state"`
	Status         string `json:"status"`
	Ports          string `json:"ports"`
	HasHealthcheck bool   `json:"has_healthcheck"`
	// ImageID is the image the container runs, which is not always the one
	// Image names now.
	ImageID string `json:"-"`
	// StopRequested: it ended with a code other than 0 because someone stopped
	// it. The handler fills it in, from events this package does not read.
	StopRequested bool `json:"stop_requested,omitempty"`
	// StartFailed: it could not be started. The handler fills this in too.
	StartFailed bool `json:"start_failed,omitempty"`
	// ContainerName is what the handler looks up Dismissed by: what is wrong
	// with it has been put aside on Home.
	ContainerName string `json:"-"`
	Dismissed     bool   `json:"dismissed,omitempty"`
}

// ComposeProjectWithStatus extends ComposeProject with runtime service counts.
type ComposeProjectWithStatus struct {
	ComposeProject
	ServiceCount int    `json:"service_count"`
	RunningCount int    `json:"running_count"`
	RealStatus   string `json:"real_status"` // running, partial, stopped, unknown
}

// ComposeManager manages Docker Compose projects by scanning a base directory
// and executing docker compose commands via os/exec.
type ComposeManager struct {
	baseDir string // e.g., /opt/stacks
	// dockerClient is set when Docker is reached, which can be after boot
	// (Lazy, SetDockerClient). It only ever goes from nil to a client, so a
	// read that found it set never finds it nil again.
	dockerClient atomic.Pointer[Client]
	// trash moves a path into the file manager's trash instead of deleting
	// it. Injected rather than imported so this package keeps no dependency
	// on a feature module; nil falls back to os.RemoveAll.
	trash func(string) (bool, error)
	// resolveConfig returns the project's env-interpolated compose YAML. It is
	// a field so guardResolvedCompose can be tested without a docker daemon.
	resolveConfig func(ctx context.Context, name string) (string, error)
}

// SetTrash wires the deleter used when a project directory is removed.
//
// A stack directory is not just its compose file. The /opt/stacks layout puts
// relative bind mounts inside it, so `./data:/var/lib/postgresql/data` — the
// most ordinary way to persist a database — lives there too. Deleting a stack
// was an os.RemoveAll over all of it, gigabytes included, while the dialog's
// only data checkbox spoke about named volumes: an operator who left it
// unchecked to keep their data lost it anyway, with no undo. Routed through
// the trash it is recoverable for a week, which is the decision this product
// already made for the file manager.
func (m *ComposeManager) SetTrash(fn func(string) (bool, error)) {
	m.trash = fn
}

// removeProjectDir deletes a project directory, preferring the trash.
//
// A false from the trash means it could not be moved there — a different
// filesystem, typically — and the caller asked for a delete, so it proceeds.
// The distinction is reported to the operator by the files module and is not
// worth failing a stack deletion over.
func (m *ComposeManager) removeProjectDir(dir string) error {
	if m.trash != nil {
		// Only when it says it moved: "false, nil" is a trash on another file
		// system, and taken for done, the folder stayed behind "deleted".
		if moved, err := m.trash(dir); err == nil && moved {
			return nil
		}
	}
	return os.RemoveAll(dir)
}

// RemoveProjectFiles deletes a project's directory as DeleteProject does, for a
// caller that has taken its containers down itself.
func (m *ComposeManager) RemoveProjectFiles(ctx context.Context, name string) error {
	if err := m.validateProjectName(name); err != nil {
		return err
	}
	if err := m.folderShared(ctx, name); err != nil {
		return err
	}
	return m.removeProjectDir(filepath.Join(m.baseDir, name))
}

// ExtraComposeFiles are the project's compose files after the main one (its
// override), relative to its directory.
func (m *ComposeManager) ExtraComposeFiles(ctx context.Context, name string) []string {
	files, dir := m.resolveComposeFiles(ctx, name)
	var extra []string
	for _, f := range files[min(1, len(files)):] {
		if rel, err := filepath.Rel(dir, f); err == nil && filepath.IsLocal(rel) {
			extra = append(extra, rel)
		}
	}
	return extra
}

// ValidateProjectName is the stack-name rule every project call applies,
// without the check against the stacks directory: a task job's stack step
// refuses a name for the reason CreateProject would.
func ValidateProjectName(name string) error {
	if name == "" || !validProjectName.MatchString(name) {
		return fmt.Errorf("invalid project name %q", name)
	}
	// Reserve the migration scratch namespace: a stack named "<x>.migbak" or a
	// dot-prefixed name would collide with an overwrite backup / staging dir that
	// the boot sweep treats specially (it can rename a stray "<x>.migbak" back to
	// "<x>"). Refusing them at the door keeps that namespace unambiguous.
	if strings.HasPrefix(name, ".") || strings.HasSuffix(name, ".migbak") {
		return fmt.Errorf("invalid project name %q: reserved", name)
	}
	return nil
}

func (m *ComposeManager) validateProjectName(name string) error {
	if err := ValidateProjectName(name); err != nil {
		return err
	}
	resolved := filepath.Clean(filepath.Join(m.baseDir, name))
	if !strings.HasPrefix(resolved, filepath.Clean(m.baseDir)+string(filepath.Separator)) {
		return fmt.Errorf("invalid project name %q: path traversal", name)
	}
	return nil
}

// NewComposeManager creates a new ComposeManager, ensuring the base directory exists.
func NewComposeManager(baseDir string, dockerClient *Client) *ComposeManager {
	os.MkdirAll(baseDir, 0755)
	m := &ComposeManager{baseDir: baseDir}
	m.dockerClient.Store(dockerClient)
	m.resolveConfig = m.GetResolvedConfigYAML
	return m
}

// DockerClient returns the underlying docker client (read-only access).
// Used by feature handlers that need to invoke docker SDK helpers
// directly (e.g. healthcheck Test now → RunOneShotExec).
func (m *ComposeManager) DockerClient() *Client {
	return m.dockerClient.Load()
}

// SetDockerClient hands the manager the client once Docker is reached.
func (m *ComposeManager) SetDockerClient(c *Client) {
	m.dockerClient.Store(c)
}

// writeFileAtomic writes data via a temp file in the same directory plus
// rename, fsyncing first, so a crash or full disk mid-write can't leave a
// truncated compose/.env file behind. An existing file keeps its mode;
// new files get defaultMode (0600 — compose files and .env can carry
// inline secrets, matching what the appstore installer writes).
func writeFileAtomic(path string, data []byte, defaultMode os.FileMode) error {
	mode := defaultMode
	if info, err := os.Stat(path); err == nil {
		mode = info.Mode().Perm()
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName) // no-op after successful rename
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}

// findComposeFile returns the compose filename found in the given directory, or empty string if none.
func findComposeFile(dir string) string {
	for _, name := range composeFileNames {
		if _, err := os.Stat(filepath.Join(dir, name)); err == nil {
			return name
		}
	}
	return ""
}

// resolveComposeFilePath returns the actual compose file path for a project.
// It first checks running containers' config_files label (which points to the
// real compose file used during deployment), then falls back to findComposeFile.
func (m *ComposeManager) resolveComposeFilePath(ctx context.Context, name string) (yamlPath string, dir string) {
	files, dir := m.resolveComposeFiles(ctx, name)
	if len(files) == 0 {
		return "", dir
	}
	return files[0], dir
}

// composeOverrideNames are the files compose adds to the main one by itself,
// in its own order; it takes the first there is.
var composeOverrideNames = []string{
	"compose.override.yml",
	"compose.override.yaml",
	"docker-compose.override.yml",
	"docker-compose.override.yaml",
}

// withOverrides is the list of files a compose command has to name: naming one
// (-f) turns off compose's own search for the override beside it, and a stack
// deployed from the panel came up without its override's ports, volumes and
// passwords. also holds the files the running containers were made from.
func withOverrides(primary string, also []string) []string {
	files := []string{primary}
	add := func(path string) {
		if info, err := os.Stat(path); err == nil && !info.IsDir() && !slices.Contains(files, path) {
			files = append(files, path)
		}
	}
	for _, f := range also {
		add(f)
	}
	for _, name := range composeOverrideNames {
		path := filepath.Join(filepath.Dir(primary), name)
		if _, err := os.Stat(path); err == nil {
			add(path)
			break
		}
	}
	return files
}

// composeCommand is the argument list of a compose command over files.
func composeCommand(files []string, args ...string) []string {
	out := []string{"compose"}
	for _, f := range files {
		out = append(out, "-f", f)
	}
	return append(out, args...)
}

// What compose writes on a container it starts.
const (
	labelProject     = "com.docker.compose.project"
	labelWorkingDir  = "com.docker.compose.project.working_dir"
	labelConfigFiles = "com.docker.compose.project.config_files"
)

// stackContainers picks out of all containers the ones that are the stack in
// dir, whose own compose file is ownFile, and names the other compose projects
// started from the same folder.
//
// A folder can hold more than one project: a test or staging file beside the
// stack's own, under a name of its own. Taken together they were one stack,
// counted as one, and stopped, updated and deployed with the file of whichever
// container Docker lists first, which is the newest: stopping the stack
// stopped the test and left the stack running. The stack is the project run
// from the folder's own compose file, else the one compose would name after
// the folder, else the one that has been there longest. The web's twin is
// stackMembers in lib/running.ts; both are held to testdata/stack_projects.json.
func stackContainers(all []container.Summary, dir, ownFile string) (mine []container.Summary, others []string) {
	type group struct {
		project    string
		own, named bool
		created    int64
		containers []container.Summary
	}
	byProject := map[string]*group{}
	for _, c := range all {
		if at := c.Labels[labelWorkingDir]; at != dir && !strings.HasPrefix(at, dir+string(filepath.Separator)) {
			continue
		}
		project := c.Labels[labelProject]
		g := byProject[project]
		if g == nil {
			g = &group{project: project, named: project == composeProjectName(filepath.Base(dir)), created: c.Created}
			byProject[project] = g
		}
		main, _, _ := strings.Cut(c.Labels[labelConfigFiles], ",")
		g.own = g.own || ownFile != "" && main == filepath.Join(dir, ownFile)
		g.created = min(g.created, c.Created)
		g.containers = append(g.containers, c)
	}
	if len(byProject) == 0 {
		return nil, nil
	}
	first := func(yes bool) int {
		if yes {
			return 0
		}
		return 1
	}
	groups := slices.SortedFunc(maps.Values(byProject), func(a, b *group) int {
		return cmp.Or(
			cmp.Compare(first(a.own), first(b.own)),
			cmp.Compare(first(a.named), first(b.named)),
			cmp.Compare(a.created, b.created),
			cmp.Compare(a.project, b.project),
		)
	})
	for _, g := range groups[1:] {
		others = append(others, g.project)
	}
	return groups[0].containers, others
}

// composeProjectName is the name compose gives a project in a folder called
// name when nothing else names it.
func composeProjectName(name string) string {
	kept := strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '_' {
			return r
		}
		return -1
	}, strings.ToLower(name))
	return strings.TrimLeft(kept, "_-")
}

// stackIn is stackContainers for the stack called name.
func (m *ComposeManager) stackIn(all []container.Summary, name string) (mine []container.Summary, others []string) {
	dir := filepath.Join(m.baseDir, name)
	return stackContainers(all, dir, findComposeFile(dir))
}

// StackContainers lists the containers that are the stack called name.
func (m *ComposeManager) StackContainers(ctx context.Context, name string) ([]container.Summary, error) {
	c := m.DockerClient()
	if c == nil {
		return nil, fmt.Errorf("docker client not available")
	}
	all, err := c.ListContainers(ctx)
	if err != nil {
		return nil, err
	}
	mine, _ := m.stackIn(all, name)
	return mine, nil
}

// FolderSharedError refuses to remove a stack's folder: other compose projects
// were started from it, and their files would go with it.
type FolderSharedError struct{ Projects []string }

func (e *FolderSharedError) Error() string {
	return fmt.Sprintf("another compose project was started from this folder: %s. Remove its containers first, its files would go with the folder", strings.Join(e.Projects, ", "))
}

// folderShared is a FolderSharedError when other projects have containers from
// the stack's folder.
func (m *ComposeManager) folderShared(ctx context.Context, name string) error {
	c := m.DockerClient()
	if c == nil {
		return nil
	}
	all, err := c.ListContainers(ctx)
	if err != nil {
		return nil // the teardown fails on the same Docker, and keeps the folder
	}
	if _, others := m.stackIn(all, name); len(others) > 0 {
		return &FolderSharedError{Projects: others}
	}
	return nil
}

// resolveComposeFiles returns every compose file of a project, the main one
// first, and the directory they are in.
func (m *ComposeManager) resolveComposeFiles(ctx context.Context, name string) (files []string, dir string) {
	if err := m.validateProjectName(name); err != nil {
		return nil, ""
	}
	projectDir := filepath.Join(m.baseDir, name)

	// Try to find the actual config file from running containers
	if m.DockerClient() != nil {
		allContainers, err := m.DockerClient().ListContainersCached(ctx)
		if err == nil {
			mine, _ := m.stackIn(allContainers, name)
			for _, c := range mine {
				configFiles := c.Labels[labelConfigFiles]
				if configFiles == "" {
					continue
				}
				// Comma-separated, the main file first. Only what lies in the
				// project's own directory is the panel's to run.
				var own []string
				for _, f := range strings.Split(configFiles, ",") {
					if strings.HasPrefix(f, projectDir+string(filepath.Separator)) {
						own = append(own, f)
					}
				}
				if len(own) == 0 || own[0] != strings.SplitN(configFiles, ",", 2)[0] {
					continue
				}
				if _, err := os.Stat(own[0]); err == nil {
					return withOverrides(own[0], own[1:]), filepath.Dir(own[0])
				}
			}
		}
	}

	// Fallback: find compose file in project root directory
	composeFile := findComposeFile(projectDir)
	if composeFile != "" {
		return withOverrides(filepath.Join(projectDir, composeFile), nil), projectDir
	}
	return nil, projectDir
}

// ResolveComposeFile is the public entry to find the compose YAML file
// for a project. Returns ("", "") if the project name is invalid or
// the project directory contains no recognizable compose file. Used by
// feature handlers that need to read+write compose YAML directly
// (Theme D Phase 2 healthcheck composer). The project-name validation
// matches the gate used by every other public method on
// ComposeManager — a traversal-bearing :project URL parameter
// (e.g. "../etc") yields the empty sentinel that handlers already
// treat as 404.
func (m *ComposeManager) ResolveComposeFile(ctx context.Context, name string) (yamlPath string, dir string) {
	if err := m.validateProjectName(name); err != nil {
		return "", ""
	}
	return m.resolveComposeFilePath(ctx, name)
}

// ListProjects scans the base directory for subdirectories containing a compose file.
func (m *ComposeManager) ListProjects(_ context.Context) ([]ComposeProject, error) {
	entries, err := os.ReadDir(m.baseDir)
	if err != nil {
		return nil, fmt.Errorf("read stacks directory: %w", err)
	}

	var projects []ComposeProject
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		// Skip migration scratch: dot-prefixed staging (.mig-pkg-*/.migrate-stage-*)
		// and *.migbak overwrite backups. The latter holds a real compose file, so
		// without this it would surface as a phantom "<id>.migbak" project. Stack
		// ids are leading-alphanumeric, so a legit stack never starts with "." —
		// and ".migbak" is reserved for migration backups.
		if strings.HasPrefix(entry.Name(), ".") || strings.HasSuffix(entry.Name(), ".migbak") {
			continue
		}
		dir := filepath.Join(m.baseDir, entry.Name())
		composeFile := findComposeFile(dir)
		if composeFile == "" {
			continue
		}

		_, envErr := os.Stat(filepath.Join(dir, ".env"))
		projects = append(projects, ComposeProject{
			Name:        entry.Name(),
			ComposeFile: composeFile,
			HasEnv:      envErr == nil,
			Path:        dir,
		})
	}

	sort.Slice(projects, func(i, j int) bool {
		return projects[i].Name < projects[j].Name
	})
	return projects, nil
}

// GetProject returns a single compose project by name.
func (m *ComposeManager) GetProject(_ context.Context, name string) (*ComposeProject, error) {
	if err := m.validateProjectName(name); err != nil {
		return nil, err
	}
	dir := filepath.Join(m.baseDir, name)
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		return nil, fmt.Errorf("project %q not found", name)
	}

	composeFile := findComposeFile(dir)
	if composeFile == "" {
		return nil, fmt.Errorf("no compose file found in %q", name)
	}

	_, envErr := os.Stat(filepath.Join(dir, ".env"))
	return &ComposeProject{
		Name:        name,
		ComposeFile: composeFile,
		HasEnv:      envErr == nil,
		Path:        dir,
	}, nil
}

// GetProjectYAML reads the compose file content for a project: the file its
// commands run. A stack started from docker-compose.dev.yml opened
// docker-compose.yml here, and saving and deploying changed one and ran the
// other.
func (m *ComposeManager) GetProjectYAML(ctx context.Context, name string) (string, string, error) {
	if err := m.validateProjectName(name); err != nil {
		return "", "", err
	}
	path, _ := m.resolveComposeFilePath(ctx, name)
	if path == "" {
		return "", "", fmt.Errorf("no compose file found in %q", name)
	}

	content, err := os.ReadFile(path)
	if err != nil {
		return "", "", fmt.Errorf("read compose file: %w", err)
	}
	return string(content), filepath.Base(path), nil
}

// GetProjectEnv reads the .env file content for a project. Returns empty string if no .env exists.
func (m *ComposeManager) GetProjectEnv(_ context.Context, name string) (string, error) {
	if err := m.validateProjectName(name); err != nil {
		return "", err
	}
	envPath := filepath.Join(m.baseDir, name, ".env")
	content, err := os.ReadFile(envPath)
	if err != nil {
		if os.IsNotExist(err) {
			return "", nil
		}
		return "", fmt.Errorf("read .env: %w", err)
	}
	return string(content), nil
}

// UpdateProjectEnv writes the .env file for a project.
func (m *ComposeManager) UpdateProjectEnv(_ context.Context, name, content string) error {
	if err := m.validateProjectName(name); err != nil {
		return err
	}
	dir := filepath.Join(m.baseDir, name)
	if _, err := os.Stat(dir); err != nil {
		return fmt.Errorf("project %q not found", name)
	}
	return writeFileAtomic(filepath.Join(dir, ".env"), []byte(content), 0600)
}

// ErrProjectExists is CreateProject finding a stack of that name already
// there: the caller's conflict, not a failure. Its error reads
// `project "<name>" already exists`.
var ErrProjectExists = errors.New("already exists")

// CreateProject creates a new compose project directory with a docker-compose.yml.
func (m *ComposeManager) CreateProject(_ context.Context, name, yamlContent string) (*ComposeProject, error) {
	if err := m.validateProjectName(name); err != nil {
		return nil, err
	}
	projectDir := filepath.Join(m.baseDir, name)

	// Check if directory already exists with a compose file
	if composeFile := findComposeFile(projectDir); composeFile != "" {
		return nil, fmt.Errorf("project %q %w", name, ErrProjectExists)
	}

	if err := os.MkdirAll(projectDir, 0755); err != nil {
		return nil, fmt.Errorf("create project directory: %w", err)
	}

	yamlPath := filepath.Join(projectDir, "docker-compose.yml")
	if err := writeFileAtomic(yamlPath, []byte(yamlContent), 0600); err != nil {
		return nil, fmt.Errorf("write docker-compose.yml: %w", err)
	}

	return &ComposeProject{
		Name:        name,
		ComposeFile: "docker-compose.yml",
		HasEnv:      false,
		Path:        projectDir,
	}, nil
}

// UpdateProject updates the compose file of an existing project, the one
// GetProjectYAML reads.
func (m *ComposeManager) UpdateProject(ctx context.Context, name, yamlContent string) error {
	if err := m.validateProjectName(name); err != nil {
		return err
	}
	path, _ := m.resolveComposeFilePath(ctx, name)
	if path == "" {
		return fmt.Errorf("no compose file found in %q", name)
	}
	return writeFileAtomic(path, []byte(yamlContent), 0600)
}

// DeleteProject tears down a compose project and removes its directory.
// If removeImages is true, also removes the images used by the project.
// If removeVolumes is true, also removes named volumes.
func (m *ComposeManager) DeleteProject(ctx context.Context, name string, removeImages, removeVolumes bool) error {
	if err := m.validateProjectName(name); err != nil {
		return err
	}

	if err := m.folderShared(ctx, name); err != nil {
		return err
	}

	// A service taken out of the file leaves its container running, and with
	// the stack gone there was nothing left to stop it from.
	args := append([]string{"down"}, m.orphanFlag(ctx, name)...)
	if removeImages {
		args = append(args, "--rmi", "all")
	}
	if removeVolumes {
		args = append(args, "-v")
	}
	// A failed teardown used to be ignored, and the directory removed anyway.
	// The handler then answered "deleted": the containers stayed up — past the
	// next daemon restart, with `restart: always` — the stack vanished from
	// the list, and the only copy of the compose file and its .env was gone,
	// os.RemoveAll being outside the files module's trash.
	//
	// A non-zero exit is not proof that anything survived, though: with
	// --rmi all, compose can remove every container and still fail on an image
	// another project shares. So ask what is actually left, and refuse only
	// when something is. The appstore's uninstall already works this way and
	// keeps the directory "so the operator can inspect/retry".
	if out, err := m.runCompose(ctx, name, args...); err != nil {
		remaining, psErr := m.runCompose(ctx, name, "ps", "-q")
		if psErr != nil || strings.TrimSpace(remaining) != "" {
			return fmt.Errorf("teardown failed, leaving the project in place: %s",
				strings.TrimSpace(out))
		}
	}

	return m.removeProjectDir(filepath.Join(m.baseDir, name))
}

// orphanFlag is --remove-orphans when every container of the compose project
// is this directory's. Compose tells projects apart by name alone, and another
// directory of the same name elsewhere on the host is the same project to it:
// its containers would be the "orphans".
func (m *ComposeManager) orphanFlag(ctx context.Context, name string) []string {
	if m.DockerClient() == nil {
		return nil
	}
	containers, err := m.DockerClient().ListContainers(ctx)
	if err != nil {
		return nil
	}
	mine, _ := m.stackIn(containers, name)
	if len(mine) > 0 {
		project, named := mine[0].Labels[labelProject], 0
		for _, c := range containers {
			if c.Labels[labelProject] == project {
				named++
			}
		}
		if named > len(mine) {
			return nil
		}
	}
	return []string{"--remove-orphans"}
}

// Up starts a compose project in detached mode.
func (m *ComposeManager) Up(ctx context.Context, name string) (string, error) {
	return m.runCompose(ctx, name, "up", "-d")
}

// Down stops a compose project.
func (m *ComposeManager) Down(ctx context.Context, name string) (string, error) {
	return m.runCompose(ctx, name, append([]string{"down"}, m.orphanFlag(ctx, name)...)...)
}

// DownWithVolumes runs `docker compose down -v` and RETURNS the error, unlike
// DeleteProject which swallows it. Used by migration's delete disposition so a
// failed teardown (containers left running) is not mistaken for a clean removal.
func (m *ComposeManager) DownWithVolumes(ctx context.Context, name string) (string, error) {
	return m.runCompose(ctx, name, "down", "-v")
}

// Stop halts a project's containers without removing them (cold-migration quiesce).
func (m *ComposeManager) Stop(ctx context.Context, name string) (string, error) {
	return m.runCompose(ctx, name, "stop")
}

// Start re-launches previously-stopped containers (rollback / clone restart).
func (m *ComposeManager) Start(ctx context.Context, name string) (string, error) {
	return m.runCompose(ctx, name, "start")
}

// ValidateConfig validates the docker-compose.yml of a project.
func (m *ComposeManager) ValidateConfig(ctx context.Context, name string) (string, error) {
	return m.runCompose(ctx, name, "config", "--quiet")
}

// ValidateDraft checks the editor buffer without changing the project's files.
// stdin keeps includes and relative paths rooted in the original project directory.
func (m *ComposeManager) ValidateDraft(ctx context.Context, name, yaml string) (string, error) {
	if err := m.validateProjectName(name); err != nil {
		return err.Error(), err
	}
	ctx, cancel := context.WithTimeout(ctx, resolveConfigTimeout)
	defer cancel()
	files, dir := m.resolveComposeFiles(ctx, name)
	if len(files) == 0 {
		return "Compose file not found", fmt.Errorf("compose file not found")
	}
	// No -p: compose makes the project's name out of the directory's, as it
	// does for a deploy. Given as it stands, a name with a capital or a dot in
	// it is refused, and such a stack could not be deployed from the editor.
	args := append([]string{"compose", "--project-directory", dir}, composeCommand(append([]string{"-"}, files[1:]...), "config", "--quiet")[1:]...)
	cmd := exec.CommandContext(ctx, "docker", args...)
	cmd.Dir = dir
	cmd.Stdin = strings.NewReader(yaml)
	out, err := cmd.CombinedOutput()
	if err != nil && len(out) == 0 {
		return err.Error(), err
	}
	return string(out), err
}

// GetResolvedConfig returns `docker compose config --format json` for the
// project — the fully-resolved compose spec (env-interpolated, defaults
// applied). Used by stack migration to enumerate ports/volumes/binds/devices.
func (m *ComposeManager) GetResolvedConfig(ctx context.Context, name string) ([]byte, error) {
	out, err := m.runComposeStdout(ctx, name, "config", "--format", "json")
	if err != nil {
		return nil, fmt.Errorf("compose config: %w", err)
	}
	return []byte(out), nil
}

// GetResolvedConfigYAML returns `docker compose config` as resolved YAML
// (env-interpolated, defaults applied, normalized long form). Stack-migration
// import re-validates this on the target so an edited/hostile .env can't smuggle
// privileged/host-mode/device directives past the raw-text safety check (the
// target's `up` re-resolves with that .env).
func (m *ComposeManager) GetResolvedConfigYAML(ctx context.Context, name string) (string, error) {
	out, err := m.runComposeStdout(ctx, name, "config")
	if err != nil {
		return "", fmt.Errorf("compose config: %w", err)
	}
	return out, nil
}

// resolveConfigTimeout bounds the pre-deploy `docker compose config`. It is a
// read of files already on disk, so a minute is generous; the point is that a
// wedged resolver costs the deploy a minute, not compose's five.
const resolveConfigTimeout = 60 * time.Second

// guardResolvedCompose refuses to bring a project up when its RESOLVED
// configuration binds one of the panel's own secrets. The checks at write
// time see `${VAR}`; only `docker compose config` knows what the .env expands
// it to, and `up` resolves that same .env — so this is the one point where
// the forbidden tier holds against interpolation, and it covers every path
// that deploys through this manager (UpdateEnv writes the file with no compose
// check of its own). The App Store runs its own `docker compose up` and
// carries the same check itself, in appstore.guardResolvedInstall.
// Forbidden tier only: risky content was acknowledged when it was saved.
// A project whose config will not resolve, or resolves to something
// unreadable, is refused too: what it binds is unknown, and letting it
// through made the boundary a matter of making `config` fail or time out
// while `up` did not. A config that cannot resolve does not come up either.
// Only `up` is held here, so stop, down and remove still work on a broken
// project.
func (m *ComposeManager) guardResolvedCompose(ctx context.Context, name string, args []string) error {
	if len(args) == 0 || args[0] != "up" {
		// `up` is the only verb that deploys the resolved document; nothing
		// else here can put a host path inside a container. `config` in
		// particular never reaches this function at all — the resolver runs
		// it through runComposeStdout, which is not a deploy path.
		return nil
	}
	if m.resolveConfig == nil {
		return nil
	}
	// The resolver gets its own, much shorter budget. runComposeStdout caps
	// itself at the 5 minutes a deploy is allowed, which is the wrong cap for
	// a pre-flight read: a `config` that hangs would otherwise add those five
	// minutes to every deploy before the guard gave up and let it through.
	resolveCtx, cancel := context.WithTimeout(ctx, resolveConfigTimeout)
	defer cancel()
	resolved, err := m.resolveConfig(resolveCtx, name)
	if err != nil {
		return fmt.Errorf("could not resolve the compose file to check what it binds: %w", err)
	}
	report, err := composex.Analyze(resolved)
	if err != nil {
		return fmt.Errorf("could not read the resolved compose file to check what it binds: %w", err)
	}
	return report.Error(true)
}

// runComposeStdout executes a docker compose command and returns ONLY its
// stdout. `docker compose config` writes its interpolation warnings to stderr
// — `time="…" level=warning msg="The \"TZ\" variable is not set…"` — and still
// exits 0, so reading the two streams together prepends log lines to the
// resolved document and every parser downstream (the deploy guard, migration's
// re-validation and its JSON enumeration) then rejects a stack that is in fact
// fine. stderr is kept for the error message only.
//
// This is the resolver's runner, not a deploy path: it does not run
// guardResolvedCompose, so never route `up` through it.
func (m *ComposeManager) runComposeStdout(ctx context.Context, name string, args ...string) (string, error) {
	if err := m.validateProjectName(name); err != nil {
		return "", err
	}

	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()

	files, dir := m.resolveComposeFiles(ctx, name)
	if len(files) == 0 {
		return "", fmt.Errorf("no compose file found in %q", name)
	}

	cmdArgs := composeCommand(files, args...)
	cmd := exec.CommandContext(ctx, "docker", cmdArgs...)
	cmd.Dir = dir // Set working directory so .env is picked up
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return "", fmt.Errorf("%w: %s", err, msg)
		}
		return "", err
	}
	return string(out), nil
}

// runCompose executes a docker compose command for the given project.
func (m *ComposeManager) runCompose(ctx context.Context, name string, args ...string) (string, error) {
	if err := m.validateProjectName(name); err != nil {
		return "", err
	}
	if err := m.guardResolvedCompose(ctx, name, args); err != nil {
		// The string is what the handlers put in front of the operator —
		// ProjectUp and UpdateStack report the output, not the error — so a
		// refusal returning "" would reach them as a blank failure.
		return err.Error(), err
	}

	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()

	files, dir := m.resolveComposeFiles(ctx, name)
	if len(files) == 0 {
		return "", fmt.Errorf("no compose file found in %q", name)
	}

	cmdArgs := composeCommand(files, args...)
	defer m.forgetLists()
	cmd := exec.CommandContext(ctx, "docker", cmdArgs...)
	cmd.Dir = dir // Set working directory so .env is picked up
	output, err := cmd.CombinedOutput()
	return string(output), err
}

// forgetLists drops the cached container and image lists, which a compose
// command has just made out of date: a stack stopped a moment ago went on
// reading "running" until they ran out.
func (m *ComposeManager) forgetLists() {
	if c := m.DockerClient(); c != nil {
		c.ForgetLists()
	}
}

// runComposeStream executes a docker compose command and streams output line by line.
func (m *ComposeManager) runComposeStream(ctx context.Context, name string, onLine func(string), args ...string) error {
	if err := m.validateProjectName(name); err != nil {
		return err
	}
	if err := m.guardResolvedCompose(ctx, name, args); err != nil {
		return err
	}

	// Hard cap at 30 minutes, so a hung `docker compose pull` (registry outage,
	// stalled mirror) ends some time: the handlers do not end the command with
	// the request that started it.
	ctx, cancel := context.WithTimeout(ctx, 30*time.Minute)
	defer cancel()

	files, dir := m.resolveComposeFiles(ctx, name)
	if len(files) == 0 {
		return fmt.Errorf("no compose file found in %q", name)
	}
	defer m.forgetLists()

	cmdArgs := composeCommand(files, args...)
	cmd := exec.CommandContext(ctx, "docker", cmdArgs...)
	cmd.Dir = dir

	// Merge stdout and stderr into one pipe
	pr, pw := io.Pipe()
	defer pr.Close()
	cmd.Stdout = pw
	cmd.Stderr = pw

	if err := cmd.Start(); err != nil {
		pw.Close()
		return err
	}

	// Close pipe writer when process exits so scanner stops
	waitDone := make(chan error, 1)
	go func() {
		waitDone <- cmd.Wait()
		pw.Close()
	}()

	scanner := bufio.NewScanner(pr)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024) // up to 1MB per line
	for scanner.Scan() {
		onLine(scanner.Text())
	}
	if err := scanner.Err(); err != nil {
		onLine("error: log scan failed: " + err.Error())
	}

	return <-waitDone
}

// UpStream starts a compose project with streaming output.
func (m *ComposeManager) UpStream(ctx context.Context, name string, onLine func(string)) error {
	return m.runComposeStream(ctx, name, onLine, "up", "-d")
}

// UpdateStackStream pulls latest images and recreates containers with streaming output.
func (m *ComposeManager) UpdateStackStream(ctx context.Context, name string, onLine func(string)) error {
	if m.DockerClient() == nil {
		return fmt.Errorf("docker client not available")
	}

	if err := m.writeRollbackManifest(ctx, name); err != nil {
		return err
	}

	onLine("[pull] Pulling latest images...")
	if err := m.runComposeStream(ctx, name, func(line string) {
		onLine("[pull] " + line)
	}, "pull"); err != nil {
		return fmt.Errorf("pull failed: %w", err)
	}

	onLine("[recreate] Recreating containers...")
	if err := m.runComposeStream(ctx, name, func(line string) {
		onLine("[recreate] " + line)
	}, "up", "-d", "--force-recreate"); err != nil {
		return fmt.Errorf("recreate failed: %w", err)
	}

	return nil
}

// GetProjectServices returns the runtime state of each service in a compose project.
func (m *ComposeManager) GetProjectServices(ctx context.Context, name string) ([]ComposeService, error) {
	if err := m.validateProjectName(name); err != nil {
		return nil, err
	}
	if m.DockerClient() == nil {
		return nil, fmt.Errorf("docker client not available")
	}

	allContainers, err := m.DockerClient().ListContainersCached(ctx)
	if err != nil {
		return nil, fmt.Errorf("list containers: %w", err)
	}
	containers, _ := m.stackIn(allContainers, name)

	// Fallback: match by project name (for containers without working_dir label)
	if len(containers) == 0 {
		containers, err = m.DockerClient().ListContainersByComposeProject(ctx, strings.ToLower(name))
		if err != nil {
			return nil, fmt.Errorf("list containers for project %q: %w", name, err)
		}
	}

	var services []ComposeService
	for _, c := range containers {
		svcName := c.Labels["com.docker.compose.service"]
		if svcName == "" {
			continue
		}

		ports := ""
		for _, p := range c.Ports {
			if p.PublicPort > 0 {
				if ports != "" {
					ports += ", "
				}
				ports += fmt.Sprintf("%s:%d->%d/%s", p.IP, p.PublicPort, p.PrivatePort, p.Type)
			}
		}

		services = append(services, ComposeService{
			Name:          svcName,
			ContainerID:   c.ID,
			ContainerName: containerName(c.Names),
			Image:         m.DockerClient().imageRef(ctx, c),
			ImageID:       c.ImageID,
			State:         c.State,
			Status:        c.Status,
			Ports:         ports,
		})
	}

	// Theme D Phase 2.1: stamp HasHealthcheck so the UI can show a
	// per-service indicator without each row making its own round-trip.
	if yamlPath, _ := m.resolveComposeFilePath(ctx, name); yamlPath != "" {
		if data, err := os.ReadFile(yamlPath); err == nil {
			yamlStr := string(data)
			for i := range services {
				if hasComposeHealthcheck(yamlStr, services[i].Name) {
					services[i].HasHealthcheck = true
				}
			}
		}
	}

	return services, nil
}

// hasComposeHealthcheck reports whether services.<name>.healthcheck is present
// in the compose YAML. It parses the document rather than scanning indented
// lines: the old line scanner missed quoted service names ("web":), flow-style
// blocks (healthcheck: {test: …}), and — most importantly — healthchecks pulled
// in via YAML anchors and the `<<` merge key, which yaml.v3 resolves during
// decode. (Compose-spec `extends:` is still invisible here; that's a compose
// feature, not a YAML one, and would need full compose resolution to detect.)
func hasComposeHealthcheck(yamlStr, service string) bool {
	var doc struct {
		Services map[string]struct {
			Healthcheck *struct {
				Disable bool `yaml:"disable"`
			} `yaml:"healthcheck"`
		} `yaml:"services"`
	}
	if err := yaml.Unmarshal([]byte(yamlStr), &doc); err != nil {
		return false
	}
	svc, ok := doc.Services[service]
	if !ok || svc.Healthcheck == nil {
		return false
	}
	// `healthcheck: {disable: true}` is the documented way to turn an
	// image's built-in healthcheck OFF — don't light up the indicator for it.
	return !svc.Healthcheck.Disable
}

// ListProjectsWithStatus returns all compose projects with real-time service status.
// Optimized: fetches all containers in a single Docker API call instead of per-project.
func (m *ComposeManager) ListProjectsWithStatus(ctx context.Context) ([]ComposeProjectWithStatus, error) {
	projects, err := m.ListProjects(ctx)
	if err != nil {
		return nil, err
	}

	// Containers of a project started outside the stacks directory, by its
	// name: a stack none was started from takes the ones named after it.
	byName := make(map[string][]container.Summary)
	var all []container.Summary

	// Not "stopped 0/0": what is running is not known.
	unread := m.DockerClient() == nil
	if m.DockerClient() != nil {
		containers, cErr := m.DockerClient().ListContainersCached(ctx)
		if cErr != nil {
			unread = true
			slog.Warn("stack list: containers could not be read", "component", "docker", "error", cErr)
		} else {
			all = containers
			for _, c := range containers {
				project := c.Labels[labelProject]
				if project != "" && !strings.HasPrefix(c.Labels[labelWorkingDir], m.baseDir+string(filepath.Separator)) {
					byName[project] = append(byName[project], c)
				}
			}
		}
	}

	result := make([]ComposeProjectWithStatus, len(projects))
	for i, p := range projects {
		pwStatus := ComposeProjectWithStatus{
			ComposeProject: p,
		}
		mine, _ := stackContainers(all, p.Path, p.ComposeFile)
		if len(mine) == 0 {
			mine = byName[strings.ToLower(p.Name)]
		}
		pwStatus.ServiceCount = len(mine)
		for _, c := range mine {
			if c.State == "running" {
				pwStatus.RunningCount++
			}
		}
		// The file it runs from, which is the one the editor opens.
		if files, _ := m.resolveComposeFiles(ctx, p.Name); len(files) > 0 {
			if rel, err := filepath.Rel(p.Path, files[0]); err == nil {
				pwStatus.ComposeFile = rel
			}
		}

		if unread {
			pwStatus.RealStatus = "unknown"
		} else if pwStatus.ServiceCount == 0 {
			pwStatus.RealStatus = "stopped"
		} else if pwStatus.RunningCount == pwStatus.ServiceCount {
			pwStatus.RealStatus = "running"
		} else if pwStatus.RunningCount > 0 {
			pwStatus.RealStatus = "partial"
		} else {
			pwStatus.RealStatus = "stopped"
		}

		result[i] = pwStatus
	}
	return result, nil
}

// validateServiceName checks that a compose service name is safe.
func validateServiceName(service string) error {
	if service == "" {
		return fmt.Errorf("service name is required")
	}
	if !validServiceName.MatchString(service) {
		return fmt.Errorf("invalid service name %q (allowed: alphanumeric, underscore, dot, hyphen)", service)
	}
	return nil
}

// RestartService restarts a single service within a compose project.
func (m *ComposeManager) RestartService(ctx context.Context, project, service string) (string, error) {
	if err := validateServiceName(service); err != nil {
		return "", err
	}
	return m.runCompose(ctx, project, "restart", service)
}

// StopService stops a single service within a compose project.
func (m *ComposeManager) StopService(ctx context.Context, project, service string) (string, error) {
	if err := validateServiceName(service); err != nil {
		return "", err
	}
	return m.runCompose(ctx, project, "stop", service)
}

// StartService starts a single service within a compose project.
func (m *ComposeManager) StartService(ctx context.Context, project, service string) (string, error) {
	if err := validateServiceName(service); err != nil {
		return "", err
	}
	return m.runCompose(ctx, project, "start", service)
}

// ServiceLogs returns the last N lines of logs for a service.
func (m *ComposeManager) ServiceLogs(ctx context.Context, project, service string, tail int) (string, error) {
	if err := validateServiceName(service); err != nil {
		return "", err
	}
	if tail <= 0 {
		tail = 100
	}
	return m.runCompose(ctx, project, "logs", "--tail", fmt.Sprintf("%d", tail), "--no-color", service)
}

// StreamLogs streams compose project logs via a callback function.
// If service is empty, logs from all services are streamed.
func (m *ComposeManager) StreamLogs(ctx context.Context, project string, tail int, service string, onLine func(string)) error {
	if err := m.validateProjectName(project); err != nil {
		return err
	}
	if tail <= 0 {
		tail = 100
	}
	args := []string{"logs", "-f", "--tail", fmt.Sprintf("%d", tail), "--no-color"}
	if service != "" {
		if err := validateServiceName(service); err != nil {
			return err
		}
		args = append(args, service)
	}
	return m.runComposeStream(ctx, project, onLine, args...)
}

// StackUpdateCheck holds the update status for an entire stack.
type StackUpdateCheck struct {
	Project    string              `json:"project"`
	Images     []ImageUpdateStatus `json:"images"`
	HasUpdates bool                `json:"has_updates"`
}

// rollbackEntry stores image info for rollback purposes.
type rollbackEntry struct {
	Service string `json:"service"`
	Image   string `json:"image"`
	ImageID string `json:"image_id"`
}

// writeRollbackManifest records what each service runs now, before an update
// replaces it: the image behind the container, not the one its tag names. With
// a newer image pulled and not yet applied the two differ, and going back
// brought back the new one. It is an error when the manifest cannot be written
// (a full disk): updating without a way back silently loses that option.
func (m *ComposeManager) writeRollbackManifest(ctx context.Context, name string) error {
	services, err := m.GetProjectServices(ctx, name)
	if err != nil {
		return fmt.Errorf("get services: %w", err)
	}
	var entries []rollbackEntry
	seen := map[string]bool{}
	for _, svc := range services {
		// An image pinned by digest is the same one after any pull, and a
		// digest cannot be tagged: one in the manifest failed the whole
		// rollback, with the services before it already moved back.
		if seen[svc.Name] || svc.ImageID == "" || !namedImage(svc.Image) {
			continue
		}
		seen[svc.Name] = true
		entries = append(entries, rollbackEntry{Service: svc.Name, Image: svc.Image, ImageID: svc.ImageID})
	}
	if len(entries) == 0 {
		return nil
	}
	data, err := json.Marshal(entries)
	if err != nil {
		return err
	}
	if err := writeFileAtomic(filepath.Join(m.baseDir, name, ".sfpanel-rollback.json"), data, 0600); err != nil {
		return fmt.Errorf("write rollback manifest: %w", err)
	}
	return nil
}

// CheckStackUpdates checks each unique image in a compose project for available updates.
func (m *ComposeManager) CheckStackUpdates(ctx context.Context, name string) (*StackUpdateCheck, error) {
	if m.DockerClient() == nil {
		return nil, fmt.Errorf("docker client not available")
	}

	services, err := m.GetProjectServices(ctx, name)
	if err != nil {
		return nil, err
	}

	result := &StackUpdateCheck{Project: name, Images: []ImageUpdateStatus{}}
	running := make(map[string][]string) // reference -> the images its containers run
	refs := []string{}
	for _, svc := range services {
		if svc.Image == "" || strings.HasPrefix(svc.Image, "sha256:") {
			continue // made from an image's bare ID: there is nothing to ask for
		}
		if _, ok := running[svc.Image]; !ok {
			refs = append(refs, svc.Image)
		}
		running[svc.Image] = append(running[svc.Image], svc.ImageID)
	}

	for _, img := range refs {
		status, err := m.DockerClient().CheckImageUpdate(ctx, img)
		if err != nil {
			result.Images = append(result.Images, ImageUpdateStatus{
				Image: img,
				Error: err.Error(),
			})
			continue
		}
		// What the name stands for here is not what a container runs: the
		// newer image has been pulled, and `up` is all that is missing.
		if local, err := m.DockerClient().InspectImage(ctx, img); err == nil && !strings.Contains(img, "@") {
			for _, id := range running[img] {
				if id != "" && id != local.ID {
					status.Pulled, status.HasUpdate = true, true
				}
			}
		}
		result.Images = append(result.Images, *status)
		if status.HasUpdate {
			result.HasUpdates = true
		}
	}

	return result, nil
}

// UpdateStack pulls latest images and recreates containers.
// Saves current image IDs for rollback before pulling.
func (m *ComposeManager) UpdateStack(ctx context.Context, name string) (string, error) {
	if m.DockerClient() == nil {
		return "", fmt.Errorf("docker client not available")
	}

	if err := m.writeRollbackManifest(ctx, name); err != nil {
		return "", err
	}

	// Pull latest images
	pullOutput, pullErr := m.runCompose(ctx, name, "pull")
	if pullErr != nil {
		return pullOutput, fmt.Errorf("pull failed: %w", pullErr)
	}

	// Recreate containers with new images
	upOutput, upErr := m.runCompose(ctx, name, "up", "-d", "--force-recreate")
	output := pullOutput + "\n" + upOutput
	if upErr != nil {
		return output, fmt.Errorf("recreate failed: %w", upErr)
	}

	return output, nil
}

// RollbackStack restores previous image versions and recreates containers.
func (m *ComposeManager) RollbackStack(ctx context.Context, name string) (string, error) {
	if err := m.validateProjectName(name); err != nil {
		return "", err
	}

	rbPath := filepath.Join(m.baseDir, name, ".sfpanel-rollback.json")
	rbData, err := os.ReadFile(rbPath)
	if err != nil {
		return "", fmt.Errorf("no rollback data available (update first)")
	}

	var entries []rollbackEntry
	if err := json.Unmarshal(rbData, &entries); err != nil {
		return "", fmt.Errorf("invalid rollback data: %w", err)
	}

	// Re-tag old images. Any failure aborts the rollback rather than
	// continuing: a partial rollback followed by `up -d --force-recreate`
	// would produce a mixed-version stack, which is worse than leaving
	// the current (already-working) images in place.
	//
	// All of them are checked before the first is touched, for the same reason.
	kept := entries[:0]
	for _, e := range entries {
		if strings.Contains(e.Image, "@") {
			continue // from a manifest written before these were left out
		}
		if !validImageID.MatchString(e.ImageID) {
			return "", fmt.Errorf("rollback aborted: invalid image ID %q in rollback manifest", e.ImageID)
		}
		if !validImageRef.MatchString(e.Image) {
			return "", fmt.Errorf("rollback aborted: invalid image reference %q in rollback manifest", e.Image)
		}
		if c := m.DockerClient(); c != nil {
			if _, err := c.InspectImage(ctx, e.ImageID); err != nil {
				return "", fmt.Errorf("rollback aborted: the previous image of %s is no longer on this server", e.Service)
			}
		}
		kept = append(kept, e)
	}
	if len(kept) == 0 {
		return "", fmt.Errorf("nothing to roll back: every image is pinned by digest")
	}
	for _, e := range kept {
		cmd := exec.CommandContext(ctx, "docker", "tag", e.ImageID, e.Image)
		if out, tagErr := cmd.CombinedOutput(); tagErr != nil {
			return string(out), fmt.Errorf("tag %s → %s failed: %w", e.ImageID, e.Image, tagErr)
		}
	}

	// Recreate containers with restored images
	output, upErr := m.runCompose(ctx, name, "up", "-d", "--force-recreate")
	if upErr != nil {
		return output, fmt.Errorf("recreate failed: %w", upErr)
	}

	// Remove rollback file after successful rollback
	os.Remove(rbPath)

	return output, nil
}

// RollbackDetail holds previous and current image info for a service.
type RollbackDetail struct {
	Service     string `json:"service"`
	PrevImage   string `json:"prev_image"`
	PrevImageID string `json:"prev_image_id"`
	CurrImageID string `json:"curr_image_id,omitempty"`
}

// RollbackInfo holds rollback availability and details for a project.
type RollbackInfo struct {
	HasRollback bool             `json:"has_rollback"`
	Details     []RollbackDetail `json:"details,omitempty"`
}

// GetRollbackInfo returns rollback availability and image details for a project.
// Includes current image IDs for comparison when Docker client is available.
func (m *ComposeManager) GetRollbackInfo(ctx context.Context, name string) RollbackInfo {
	if err := m.validateProjectName(name); err != nil {
		return RollbackInfo{}
	}
	rbPath := filepath.Join(m.baseDir, name, ".sfpanel-rollback.json")
	rbData, err := os.ReadFile(rbPath)
	if err != nil {
		return RollbackInfo{}
	}
	var entries []rollbackEntry
	if err := json.Unmarshal(rbData, &entries); err != nil {
		return RollbackInfo{}
	}

	// Build current image ID map from running containers
	currImageMap := make(map[string]string) // image name → current image ID
	if m.DockerClient() != nil {
		services, sErr := m.GetProjectServices(ctx, name)
		if sErr == nil {
			for _, svc := range services {
				if svc.Image != "" && svc.ImageID != "" {
					currImageMap[svc.Image] = svc.ImageID
				}
			}
		}
	}

	details := make([]RollbackDetail, len(entries))
	for i, e := range entries {
		details[i] = RollbackDetail{
			Service:     e.Service,
			PrevImage:   e.Image,
			PrevImageID: e.ImageID,
			CurrImageID: currImageMap[e.Image],
		}
	}
	return RollbackInfo{HasRollback: true, Details: details}
}

func containerName(names []string) string {
	if len(names) == 0 {
		return ""
	}
	return strings.TrimPrefix(names[0], "/")
}
