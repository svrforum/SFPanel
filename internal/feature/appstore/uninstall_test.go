package appstore

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestComposeDownArgs(t *testing.T) {
	withVol := strings.Join(composeDownArgs("/x/docker-compose.yml", false), " ")
	if !strings.Contains(withVol, " -v") {
		t.Errorf("default uninstall must remove volumes: %q", withVol)
	}
	keep := strings.Join(composeDownArgs("/x/docker-compose.yml", true), " ")
	if strings.Contains(keep, " -v") {
		t.Errorf("keep_data uninstall must NOT remove volumes: %q", keep)
	}
	if !strings.Contains(keep, "--remove-orphans") {
		t.Errorf("uninstall must always remove orphans: %q", keep)
	}
}

// An app whose folder holds a stack made elsewhere was offered for install,
// which can only end in "directory already exists".
func TestStackExists_ReadsTheFolderAnInstallWouldMake(t *testing.T) {
	root := t.TempDir()
	h := &Handler{ComposePath: root}
	for _, dir := range []string{"mine", "empty"} {
		if err := os.Mkdir(filepath.Join(root, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "mine", "compose.yaml"), []byte("services: {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for app, want := range map[string]bool{"mine": true, "empty": false, "missing": false} {
		if got := h.stackExists(app); got != want {
			t.Errorf("stackExists(%q) = %v, want %v", app, got, want)
		}
	}
}
