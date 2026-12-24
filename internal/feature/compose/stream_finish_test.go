package compose

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/labstack/echo/v4"
	"github.com/svrforum/SFPanel/internal/docker"
)

// A deploy or an update followed on a phone was killed when the phone locked:
// the old containers were gone and the new ones not yet started. Closing the
// page now ends the page's view of it and nothing else.
func TestAStreamedDeployOutlivesThePageThatStartedIt(t *testing.T) {
	stacks, bin := t.TempDir(), t.TempDir()
	dir := filepath.Join(stacks, "app")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "docker-compose.yml"), []byte("services: {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(bin, "done")
	script := "#!/bin/sh\ncase \"$*\" in\n*' config'*) echo 'services: {}' ;;\n*' up '*) echo recreating; sleep 0.6; echo done > " + marker + " ;;\nesac\n"
	if err := os.WriteFile(filepath.Join(bin, "docker"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	engine := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("[]")) }))
	defer engine.Close()
	client, err := docker.NewClient("tcp://" + strings.TrimPrefix(engine.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	h := &Handler{Compose: docker.NewComposeManager(stacks, client), ComposePath: stacks}

	for name, run := range map[string]echo.HandlerFunc{"deploy": h.ProjectUpStream, "update": h.UpdateStackStream} {
		_ = os.Remove(marker)
		ctx, leave := context.WithCancel(context.Background())
		req := httptest.NewRequest(http.MethodPost, "/", nil).WithContext(ctx)
		rec := httptest.NewRecorder()
		c := echo.New().NewContext(req, rec)
		c.SetParamNames("project")
		c.SetParamValues("app")
		time.AfterFunc(200*time.Millisecond, leave)
		if err := run(c); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(marker); err != nil {
			t.Errorf("%s: compose was killed when the page left: %s", name, rec.Body.String())
		}
		if !strings.Contains(rec.Body.String(), `"phase":"complete"`) {
			t.Errorf("%s: %s", name, rec.Body.String())
		}
	}
}
