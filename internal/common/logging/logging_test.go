package logging

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
)

// The journal, and the system log behind it, held a line for every request
// the panel answered, and little else could be found in it.
func TestSplitHandlerKeepsOrdinaryRequestsOutOfStdout(t *testing.T) {
	var file, stdout bytes.Buffer
	log := slog.New(splitHandler{newHandler("info", &file), newHandler("info", &stdout)}).With("component", "http")
	log.Info(RequestMessage, "path", "/ordinary")
	log.Warn(RequestMessage, "path", "/failed")
	log.Info("cluster started")
	log.Debug("unseen")

	for _, want := range []string{"/ordinary", "/failed", "cluster started"} {
		if !strings.Contains(file.String(), want) {
			t.Errorf("the file lacks %q: %s", want, file.String())
		}
	}
	if strings.Contains(stdout.String(), "/ordinary") {
		t.Errorf("stdout has an ordinary request: %s", stdout.String())
	}
	for _, want := range []string{"/failed", "cluster started", `"component":"http"`} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("stdout lacks %q: %s", want, stdout.String())
		}
	}
	if strings.Contains(file.String()+stdout.String(), "unseen") {
		t.Error("a level below the one set was written")
	}
}
