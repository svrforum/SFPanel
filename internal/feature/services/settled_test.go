package services

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/labstack/echo/v4"

	"github.com/svrforum/SFPanel/internal/common/exec"
)

func init() { settleAfter = 0 }

// dockerd answers for a docker.service whose socket is still listening.
type dockerd struct{ *exec.MockCommander }

func (d dockerd) RunCtx(_ context.Context, _ string, args ...string) (string, error) {
	switch args[0] {
	case "show":
		return "ActiveState=inactive\nSubState=dead\nTriggeredBy=docker.socket docker.timer\n", nil
	case "is-active":
		if args[len(args)-1] == "docker.socket" {
			return "active\n", nil
		}
		return "inactive\n", context.DeadlineExceeded // is-active ends with an error for it
	}
	return "", nil
}

// Stopping docker.service said "stopped", and the next program that opened the
// socket started it again.
func TestStoppingNamesWhatStartsItAgain(t *testing.T) {
	h := &Handler{Cmd: dockerd{exec.NewMockCommander()}}
	rec := httptest.NewRecorder()
	c := echo.New().NewContext(httptest.NewRequest(http.MethodPost, "/", nil), rec)
	c.SetParamNames("name")
	c.SetParamValues("docker.service")
	if err := h.StopService(c); err != nil {
		t.Fatal(err)
	}
	if got := rec.Body.String(); !strings.Contains(got, `"active_state":"inactive"`) || !strings.Contains(got, `"triggered_by":["docker.socket"]`) {
		t.Errorf("%d %s", rec.Code, got)
	}
}
