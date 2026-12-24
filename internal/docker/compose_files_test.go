package docker

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/docker/docker/api/types/container"
	dockerclient "github.com/docker/docker/client"
)

// engine is a Docker API that lists the given containers, or fails to.
func engine(t *testing.T, containers []container.Summary, broken bool) *Client {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case broken:
			http.Error(w, `{"message":"daemon is away"}`, http.StatusInternalServerError)
		case strings.HasSuffix(r.URL.Path, "/containers/json"):
			_ = json.NewEncoder(w).Encode(containers)
		case strings.Contains(r.URL.Path, "/images/") && strings.Contains(r.URL.Path, "aaaaaaaaaaaa"):
			_, _ = w.Write([]byte(`{"Id":"sha256:aaaaaaaaaaaa"}`))
		default:
			http.Error(w, `{"message":"no such thing"}`, http.StatusNotFound)
		}
	}))
	t.Cleanup(server.Close)
	cli, err := dockerclient.NewClientWithOpts(dockerclient.WithHost(server.URL), dockerclient.WithVersion("1.43"), dockerclient.WithHTTPClient(server.Client()))
	if err != nil {
		t.Fatal(err)
	}
	return &Client{cli: cli}
}

func composeContainer(project, dir, files, state string) container.Summary {
	return container.Summary{State: state, Image: "nginx:1", Labels: map[string]string{
		"com.docker.compose.project":              project,
		"com.docker.compose.project.working_dir":  dir,
		"com.docker.compose.project.config_files": files,
		"com.docker.compose.service":              "web",
	}}
}

// recordingDocker puts a `docker` on the PATH that writes down how it was
// called, one command a line, and succeeds.
func recordingDocker(t *testing.T) func() []string {
	t.Helper()
	bin := t.TempDir()
	calls := filepath.Join(bin, "calls")
	if err := os.WriteFile(filepath.Join(bin, "docker"), []byte("#!/bin/sh\necho \"$*\" >> "+calls+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	return func() []string {
		raw, _ := os.ReadFile(calls)
		return strings.Split(strings.TrimSpace(string(raw)), "\n")
	}
}

func stackDir(t *testing.T, base, name string, files ...string) string {
	t.Helper()
	dir := filepath.Join(base, name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if err := os.WriteFile(filepath.Join(dir, f), []byte("services: {}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// Naming the main file with -f turns off compose's own search for the override
// beside it: a stack redeployed from the panel lost the override's ports,
// volumes and passwords.
func TestAStacksOverrideIsNamedToo(t *testing.T) {
	base := t.TempDir()
	dir := stackDir(t, base, "shop", "docker-compose.yml", "docker-compose.override.yml", "extra.yml")
	main, override, extra := filepath.Join(dir, "docker-compose.yml"), filepath.Join(dir, "docker-compose.override.yml"), filepath.Join(dir, "extra.yml")

	calls := recordingDocker(t)
	if _, err := NewComposeManager(base, nil).Stop(context.Background(), "shop"); err != nil {
		t.Fatal(err)
	}
	if got := calls(); got[len(got)-1] != "compose -f "+main+" -f "+override+" stop" {
		t.Errorf("ran %q", got[len(got)-1])
	}

	// Containers made from more files: those, and the override.
	m := NewComposeManager(base, engine(t, []container.Summary{composeContainer("shop", dir, main+","+extra, "running")}, false))
	if files, _ := m.resolveComposeFiles(context.Background(), "shop"); !slices.Equal(files, []string{main, extra, override}) {
		t.Errorf("files = %v", files)
	}
}

func TestDeletingAStackTakesTheOrphansOnlyWhenTheyAreItsOwn(t *testing.T) {
	base := t.TempDir()
	dir := stackDir(t, base, "app", "docker-compose.yml")
	mine := composeContainer("app", dir, filepath.Join(dir, "docker-compose.yml"), "running")
	elsewhere := composeContainer("app", "/srv/app", "/srv/app/docker-compose.yml", "running")

	if got := NewComposeManager(base, engine(t, []container.Summary{mine}, false)).orphanFlag(context.Background(), "app"); len(got) != 1 {
		t.Errorf("own containers only: %v, want --remove-orphans", got)
	}
	// Another directory called "app" is the same project to compose.
	if got := NewComposeManager(base, engine(t, []container.Summary{mine, elsewhere}, false)).orphanFlag(context.Background(), "app"); len(got) != 0 {
		t.Errorf("%v would remove the containers of /srv/app", got)
	}

	calls := recordingDocker(t)
	m := NewComposeManager(base, engine(t, []container.Summary{mine}, false))
	if err := m.DeleteProject(context.Background(), "app", false, false); err != nil {
		t.Fatal(err)
	}
	if got := calls(); !strings.HasSuffix(got[0], "down --remove-orphans") {
		t.Errorf("deleted with %q", got[0])
	}
}

func TestAStackListDockerCouldNotFillSaysUnknown(t *testing.T) {
	base := t.TempDir()
	stackDir(t, base, "app", "docker-compose.yml")
	for name, c := range map[string]*Client{"docker away": engine(t, nil, true), "no docker": nil} {
		list, err := NewComposeManager(base, c).ListProjectsWithStatus(context.Background())
		if err != nil || len(list) != 1 || list[0].RealStatus != "unknown" {
			t.Errorf("%s: %+v (%v)", name, list, err)
		}
	}
	if list, _ := NewComposeManager(base, engine(t, nil, false)).ListProjectsWithStatus(context.Background()); list[0].RealStatus != "stopped" {
		t.Errorf("no containers: %+v", list)
	}
}

func TestRollbackLeavesDigestsAloneAndChecksBeforeItTags(t *testing.T) {
	base := t.TempDir()
	dir := stackDir(t, base, "app", "docker-compose.yml")
	manifest := filepath.Join(dir, ".sfpanel-rollback.json")
	write := func(entries ...rollbackEntry) {
		raw, _ := json.Marshal(entries)
		if err := os.WriteFile(manifest, raw, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	calls := recordingDocker(t)
	m := NewComposeManager(base, engine(t, nil, false))
	m.resolveConfig = nil
	pinned := rollbackEntry{Service: "db", Image: "postgres@sha256:" + strings.Repeat("b", 64), ImageID: "sha256:bbbbbbbbbbbb"}
	web := rollbackEntry{Service: "web", Image: "nginx:1", ImageID: "sha256:aaaaaaaaaaaa"}
	gone := rollbackEntry{Service: "old", Image: "redis:7", ImageID: "sha256:cccccccccccc"}

	write(web, pinned, gone)
	if _, err := m.RollbackStack(context.Background(), "app"); err == nil || !strings.Contains(err.Error(), "previous image of old") {
		t.Fatalf("err = %v", err)
	}
	if got := calls(); got[0] != "" {
		t.Errorf("tagged before every image was known to be there: %v", got)
	}

	write(web, pinned)
	if _, err := m.RollbackStack(context.Background(), "app"); err != nil {
		t.Fatal(err)
	}
	if got := calls(); got[0] != "tag sha256:aaaaaaaaaaaa nginx:1" || len(got) != 2 {
		t.Errorf("ran %v", got)
	}
}

func TestAStackWithNoContainersAnswersAnEmptyUpdateList(t *testing.T) {
	base := t.TempDir()
	stackDir(t, base, "app", "docker-compose.yml")
	got, err := NewComposeManager(base, engine(t, nil, false)).CheckStackUpdates(context.Background(), "app")
	if err != nil || got.Images == nil {
		t.Errorf("%+v (%v): the page maps over images", got, err)
	}
}

// A trash on another file system answers "not moved" without an error. Taken
// for done, the folder of a stack reported as deleted stayed where it was.
func TestAFolderTheTrashCannotTakeIsRemoved(t *testing.T) {
	base := t.TempDir()
	dir := stackDir(t, base, "app", "docker-compose.yml")
	m := NewComposeManager(base, nil)
	m.SetTrash(func(string) (bool, error) { return false, nil })
	if err := m.RemoveProjectFiles(context.Background(), "app"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Errorf("the folder is still there (%v)", err)
	}
}

// The case table the web's stackMembers is held to as well.
func TestStackContainersPicksTheStackOutOfASharedFolder(t *testing.T) {
	raw, err := os.ReadFile("testdata/stack_projects.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Name        string `json:"name"`
		Folder      string `json:"folder"`
		ComposeFile string `json:"compose_file"`
		Containers  []struct {
			Project string `json:"project"`
			Dir     string `json:"dir"`
			Files   string `json:"files"`
			Created int64  `json:"created"`
		} `json:"containers"`
		Stack  string   `json:"stack"`
		Others []string `json:"others"`
	}
	if err := json.Unmarshal(raw, &cases); err != nil || len(cases) == 0 {
		t.Fatalf("%d cases, %v", len(cases), err)
	}
	for _, c := range cases {
		var all []container.Summary
		want := 0
		for _, in := range c.Containers {
			ct := composeContainer(in.Project, in.Dir, in.Files, "running")
			ct.Created = in.Created
			all = append(all, ct)
			if in.Project == c.Stack {
				want++
			}
		}
		mine, others := stackContainers(all, c.Folder, c.ComposeFile)
		if len(mine) != want || !slices.Equal(others, c.Others) && len(c.Others)+len(others) > 0 {
			t.Errorf("%s: %d containers and %v, want %d of %q and %v", c.Name, len(mine), others, want, c.Stack, c.Others)
		}
		for _, ct := range mine {
			if got := ct.Labels[labelProject]; got != c.Stack {
				t.Errorf("%s: took a container of %q", c.Name, got)
			}
		}
	}
}

// Docker lists the newest container first. Stopping the stack ran the command
// with the file of a test project started later from the same folder.
func TestAStackSharingItsFolderIsTheOneActedOn(t *testing.T) {
	base := t.TempDir()
	dir := stackDir(t, base, "demo", "docker-compose.yml", "docker-compose.dev.yml", "docker-compose.test.yml")
	dev, test := filepath.Join(dir, "docker-compose.dev.yml"), filepath.Join(dir, "docker-compose.test.yml")
	if err := os.WriteFile(dev, []byte("services: {dev: {}}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	stack, other := composeContainer("demo", dir, dev, "running"), composeContainer("demo-test", dir, test, "exited")
	stack.Created, other.Created = 100, 900
	ctx := context.Background()
	calls := recordingDocker(t)
	m := NewComposeManager(base, engine(t, []container.Summary{other, other, stack}, false))

	if _, err := m.Stop(ctx, "demo"); err != nil {
		t.Fatal(err)
	}
	if got := calls(); got[len(got)-1] != "compose -f "+dev+" stop" {
		t.Errorf("stopped with %q", got[len(got)-1])
	}
	if services, err := m.GetProjectServices(ctx, "demo"); err != nil || len(services) != 1 {
		t.Errorf("services: %+v (%v)", services, err)
	}
	list, err := m.ListProjectsWithStatus(ctx)
	if err != nil || list[0].ServiceCount != 1 || list[0].RealStatus != "running" || list[0].ComposeFile != "docker-compose.dev.yml" {
		t.Errorf("list: %+v (%v)", list, err)
	}

	// The editor opens and saves what is run.
	if yaml, file, err := m.GetProjectYAML(ctx, "demo"); err != nil || file != "docker-compose.dev.yml" || !strings.Contains(yaml, "dev") {
		t.Errorf("editor: %q %q (%v)", yaml, file, err)
	}
	if err := m.UpdateProject(ctx, "demo", "services: {new: {}}\n"); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(dev); !strings.Contains(string(got), "new") {
		t.Errorf("saved elsewhere; the file run holds %q", got)
	}

	// Its folder is the other project's too: nothing is torn down.
	before := len(calls())
	var shared *FolderSharedError
	if err := m.DeleteProject(ctx, "demo", false, false); !errors.As(err, &shared) || !slices.Equal(shared.Projects, []string{"demo-test"}) {
		t.Errorf("deleting: %v", err)
	}
	if err := m.RemoveProjectFiles(ctx, "demo"); !errors.As(err, &shared) {
		t.Errorf("removing the files: %v", err)
	}
	if got := calls(); len(got) != before {
		t.Errorf("ran %v before refusing", got[before:])
	}
	if _, err := os.Stat(dev); err != nil {
		t.Errorf("the folder is gone: %v", err)
	}
}
