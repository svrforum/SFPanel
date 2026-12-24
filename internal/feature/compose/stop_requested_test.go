package compose

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/docker/docker/api/types/container"
	"github.com/labstack/echo/v4"
	sfdb "github.com/svrforum/SFPanel/internal/db"
	"github.com/svrforum/SFPanel/internal/docker"
)

// A stack's services wear the same badge as the container list's rows, so they
// say the same of a container somebody stopped, and of one that could not be
// started.
func TestGetProjectServices_SaysWhichStopsWereAskedForAndWhichStartsFailed(t *testing.T) {
	stacks := t.TempDir()
	finished := time.Now().Add(-time.Hour)
	service := func(name, state, status string) container.Summary {
		return container.Summary{ID: name, State: state, Status: status, Labels: map[string]string{
			"com.docker.compose.project": "app", "com.docker.compose.project.working_dir": filepath.Join(stacks, "app"), "com.docker.compose.service": name,
		}}
	}
	engine := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/containers/json"):
			_ = json.NewEncoder(w).Encode([]container.Summary{
				service("stopped", "exited", "Exited (143) About an hour ago"), service("crashed", "exited", "Exited (143) About an hour ago"), service("unstarted", "created", "Created"),
			})
		case strings.HasSuffix(r.URL.Path, "/unstarted/json"):
			_, _ = w.Write([]byte(`{"State":{"Status":"created","ExitCode":128,"Error":"failed to set up container networking: port is already allocated","StartedAt":"0001-01-01T00:00:00Z","FinishedAt":"0001-01-01T00:00:00Z"}}`))
		case strings.HasSuffix(r.URL.Path, "/json"):
			_, _ = w.Write([]byte(`{"State":{"Status":"exited","ExitCode":143,"StartedAt":"` + finished.Add(-time.Hour).UTC().Format(time.RFC3339Nano) + `","FinishedAt":"` + finished.UTC().Format(time.RFC3339Nano) + `"}}`))
		default:
			w.Header().Set("Api-Version", "1.47")
		}
	}))
	defer engine.Close()
	client, err := docker.NewClient("tcp://" + strings.TrimPrefix(engine.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	db, err := sfdb.Open(filepath.Join(t.TempDir(), "sfpanel.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`INSERT INTO container_events (container_id, container_name, ts, event_type) VALUES
		('stopped', 'stopped', ?, 'kill'), ('stopped', 'stopped', ?, 'die'), ('crashed', 'crashed', ?, 'die')`,
		finished.Add(-time.Second).UnixMilli(), finished.UnixMilli()+20, finished.UnixMilli()+20); err != nil {
		t.Fatal(err)
	}

	h := &Handler{Compose: docker.NewComposeManager(stacks, client), DB: db, ComposePath: stacks}
	rec := httptest.NewRecorder()
	c := echo.New().NewContext(httptest.NewRequest(http.MethodGet, "/", nil), rec)
	c.SetParamNames("project")
	c.SetParamValues("app")
	if err := h.GetProjectServices(c); err != nil {
		t.Fatal(err)
	}
	var body struct {
		Data []map[string]any `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || len(body.Data) != 3 {
		t.Fatalf("%v: %s", err, rec.Body.String())
	}
	for i, row := range body.Data {
		for field, want := range map[string]any{"stop_requested": []any{true, nil, nil}[i], "start_failed": []any{nil, nil, true}[i]} {
			if got, there := row[field]; got != want || there != (want != nil) {
				t.Errorf("%v: %s %v (there: %v), want %v", row["name"], field, got, there, want)
			}
		}
	}
}
