package appstore

import (
	"strings"
	"testing"
)

// A failed reinstall cleaned up with `down -v` and took the volumes an earlier
// uninstall had been told to keep.
func TestFailedInstallCleanupKeepsVolumesThatWereThereBefore(t *testing.T) {
	if got := strings.Join(cleanupDownArgs("/s/demo/docker-compose.yml", true), " "); strings.Contains(got, "-v") {
		t.Errorf("volumes were there before the install and the cleanup is %q", got)
	}
	if got := strings.Join(cleanupDownArgs("/s/demo/docker-compose.yml", false), " "); got != "compose -f /s/demo/docker-compose.yml down -v --remove-orphans" {
		t.Errorf("a first install's cleanup is %q", got)
	}
}

func TestEnvFromText(t *testing.T) {
	got := envFromText("# ports\nHTTP_PORT=8080\nexport NAME=\"my app\"\n\nBROKEN\n")
	if got["HTTP_PORT"] != "8080" || got["NAME"] != "my app" || len(got) != 2 {
		t.Errorf("read %v", got)
	}
}
