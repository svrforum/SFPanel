package docker

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/network"
	dockerclient "github.com/docker/docker/client"
)

// daemon is a Docker API answered by handle; what it does not answer is 404.
func daemon(t *testing.T, handle func(w http.ResponseWriter, r *http.Request, path string) bool) *Client {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if !handle(w, r, strings.TrimPrefix(r.URL.Path, "/v1.43")) {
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

// A newer image was pulled and the stack not brought up again. Docker then
// lists the container by the old image's ID, since its tag names the new one:
// the panel asked the registry for "sha256:…", said it could not be reached,
// offered no update, and an update made anyway wrote a manifest no rollback
// could use — of the new image at that.
func TestAnImagePulledAndNotApplied(t *testing.T) {
	const oldID, newID = "sha256:0ld0000000000000000000000000000000000000000000000000000000000000", "sha256:4e30000000000000000000000000000000000000000000000000000000000000"
	base := t.TempDir()
	dir := stackDir(t, base, "app", "compose.yaml")
	c := composeContainer("app", dir, filepath.Join(dir, "compose.yaml"), "running")
	c.ID, c.Image, c.ImageID = "c1", oldID, oldID
	cli := daemon(t, func(w http.ResponseWriter, r *http.Request, path string) bool {
		switch path {
		case "/containers/json":
			_ = json.NewEncoder(w).Encode([]container.Summary{c})
		case "/containers/c1/json":
			_, _ = w.Write([]byte(`{"Id":"c1","Image":"` + oldID + `","Config":{"Image":"example/app:1"}}`))
		case "/images/example/app:1/json":
			_, _ = w.Write([]byte(`{"Id":"` + newID + `","RepoDigests":["example/app@sha256:aa"]}`))
		default:
			return false // the registry included
		}
		return true
	})
	m := NewComposeManager(base, cli)

	services, err := m.GetProjectServices(context.Background(), "app")
	if err != nil || len(services) != 1 || services[0].Image != "example/app:1" {
		t.Fatalf("services = %+v, %v; want the reference the container was made from", services, err)
	}

	check, err := m.CheckStackUpdates(context.Background(), "app")
	if err != nil {
		t.Fatal(err)
	}
	if !check.HasUpdates || len(check.Images) != 1 || check.Images[0].Image != "example/app:1" || !check.Images[0].Pulled {
		t.Errorf("check = %+v, want an update that is here already", check)
	}

	if err := m.writeRollbackManifest(context.Background(), "app"); err != nil {
		t.Fatal(err)
	}
	var entries []rollbackEntry
	data, err := os.ReadFile(filepath.Join(dir, ".sfpanel-rollback.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &entries); err != nil {
		t.Fatal(err)
	}
	if want := []rollbackEntry{{Service: "web", Image: "example/app:1", ImageID: oldID}}; !slices.Equal(entries, want) {
		t.Errorf("manifest = %+v, want what the container runs: %+v", entries, want)
	}
}

// Docker's prune takes the network of a stopped stack, and its containers then
// cannot be started: "network … not found". Only what no container is on goes.
func TestCleaningNetworksLeavesAStoppedStacksOwn(t *testing.T) {
	on := func(state, name, id string) container.Summary {
		return container.Summary{ID: state + name, Names: []string{"/" + state + "-" + name}, State: state,
			NetworkSettings: &container.NetworkSettingsSummary{Networks: map[string]*network.EndpointSettings{name: {NetworkID: id}}}}
	}
	var removed []string
	cli := daemon(t, func(w http.ResponseWriter, r *http.Request, path string) bool {
		switch {
		case path == "/containers/json":
			if r.URL.Query().Get("all") != "1" {
				t.Error("asked for running containers only")
			}
			// Made and never started: Docker gives its network by name alone.
			_ = json.NewEncoder(w).Encode([]container.Summary{on("running", "web_default", "n-web"), on("exited", "stopped_default", "n-stopped"), on("created", "made_default", "")})
		case path == "/networks":
			_ = json.NewEncoder(w).Encode([]network.Summary{
				{Name: "bridge", ID: "n-bridge", Scope: "local"}, {Name: "host", ID: "n-host", Scope: "local"}, {Name: "none", ID: "n-none", Scope: "local"},
				{Name: "web_default", ID: "n-web", Scope: "local"}, {Name: "stopped_default", ID: "n-stopped", Scope: "local"},
				{Name: "made_default", ID: "n-made", Scope: "local"}, {Name: "swarm", ID: "n-swarm", Scope: "swarm"},
				{Name: "leftover", ID: "n-leftover", Scope: "local"}, {Name: "taken", ID: "n-taken", Scope: "local"},
			})
		case r.Method == http.MethodDelete && path == "/networks/n-taken":
			http.Error(w, `{"message":"network taken has active endpoints"}`, http.StatusForbidden)
		case r.Method == http.MethodDelete:
			removed = append(removed, strings.TrimPrefix(path, "/networks/"))
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Errorf("asked for %s %s", r.Method, path)
		}
		return true
	})
	report, err := cli.PruneNetworks(context.Background())
	if err != nil {
		t.Fatalf("one that was put to use meanwhile is no failure: %v", err)
	}
	if !slices.Equal(removed, []string{"n-leftover"}) || !slices.Equal(report.NetworksDeleted, []string{"leftover"}) {
		t.Errorf("removed %v, reported %v; want the leftover alone", removed, report.NetworksDeleted)
	}
}
