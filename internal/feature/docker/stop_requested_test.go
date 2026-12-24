package featuredocker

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

// A container stopped on request often ends with 137 or 143, and the list, the
// running board and the dashboard counted it as one that failed. One that could
// not be started, its port being taken, they took for one that waits to be:
// Docker lists it as created. The row says either, and only where it is so: a
// client reads its absence as not known.
func TestListContainers_SaysWhichStopsWereAskedForAndWhichStartsFailed(t *testing.T) {
	finished := time.Now().Add(-time.Hour)
	engine := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/containers/json"):
			_ = json.NewEncoder(w).Encode([]container.Summary{
				{ID: "stopped", Names: []string{"/stopped"}, State: "exited", Status: "Exited (137) About an hour ago"},
				{ID: "crashed", Names: []string{"/crashed"}, State: "exited", Status: "Exited (137) About an hour ago"},
				{ID: "up", Names: []string{"/up"}, State: "running", Status: "Up 2 hours"},
				{ID: "unstarted", Names: []string{"/unstarted"}, State: "created", Status: "Created"},
			})
		case strings.HasSuffix(r.URL.Path, "/unstarted/json"):
			_, _ = w.Write([]byte(`{"State":{"Status":"created","ExitCode":128,"Error":"failed to set up container networking: port is already allocated","StartedAt":"0001-01-01T00:00:00Z","FinishedAt":"0001-01-01T00:00:00Z"}}`))
		case strings.HasSuffix(r.URL.Path, "/json"):
			_, _ = w.Write([]byte(`{"State":{"Status":"exited","ExitCode":137,"StartedAt":"` + finished.Add(-time.Hour).UTC().Format(time.RFC3339Nano) + `","FinishedAt":"` + finished.UTC().Format(time.RFC3339Nano) + `"}}`))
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

	rows := func(h *Handler) []map[string]any {
		t.Helper()
		rec := httptest.NewRecorder()
		if err := h.ListContainers(echo.New().NewContext(httptest.NewRequest(http.MethodGet, "/", nil), rec)); err != nil {
			t.Fatal(err)
		}
		var body struct {
			Data []map[string]any `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || len(body.Data) != 4 {
			t.Fatalf("%v: %s", err, rec.Body.String())
		}
		return body.Data
	}
	for i, row := range rows(&Handler{Docker: client, DB: db}) {
		for field, want := range map[string]any{"stop_requested": []any{true, nil, nil, nil}[i], "start_failed": []any{nil, nil, nil, true}[i]} {
			if got, there := row[field]; got != want || there != (want != nil) {
				t.Errorf("%v: %s %v (there: %v), want %v", row["Id"], field, got, there, want)
			}
		}
	}

	// The list does not depend on it.
	db.Close()
	for _, h := range []*Handler{{Docker: client, DB: db}, {Docker: client}} {
		for _, row := range rows(h) {
			for _, field := range []string{"stop_requested", "start_failed"} {
				if _, there := row[field]; there {
					t.Errorf("%v: %s with no record to go by", row["Id"], field)
				}
			}
		}
	}
}
