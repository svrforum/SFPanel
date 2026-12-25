package middleware

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"testing"

	"github.com/labstack/echo/v4"

	"github.com/svrforum/SFPanel/internal/api/response"
	sfdb "github.com/svrforum/SFPanel/internal/db"
)

// While an operator connects the alerts, the page looks for their chat every
// few seconds. What that finds is no change; what is refused, and every change
// of the connection, is in the log as before.
func TestAuditLeavesOutTheSearchForTheAlertsChat(t *testing.T) {
	database, err := sfdb.Open(filepath.Join(t.TempDir(), "sfpanel.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	rows := sfdb.NewAsyncWriter(ctx, database, "audit", 16)
	audited := AuditMiddleware(rows, nil)

	found := func(c echo.Context) error { return response.OK(c, "") }
	refused := func(c echo.Context) error {
		return response.Fail(c, http.StatusBadRequest, response.ErrAlertConnectionRefused, "")
	}
	tooLarge := func(echo.Context) error { return echo.ErrStatusRequestEntityTooLarge }
	const connection = "/api/v1/alerts/connection"
	for _, r := range []struct {
		method, path string
		answer       echo.HandlerFunc
	}{
		{http.MethodPost, connection + "/telegram", found},
		{http.MethodPost, connection + "/telegram", found},
		{http.MethodPost, connection + "/telegram", refused},
		{http.MethodPost, connection + "/telegram", tooLarge},
		{http.MethodPut, connection, found},
		{http.MethodPatch, connection, found},
		{http.MethodPost, connection + "/test", found},
		{http.MethodDelete, connection, found},
		{http.MethodPost, "/api/v1/auth/ws-ticket", found},
		{http.MethodPost, "/api/v1/auth/ws-ticket", refused},
	} {
		c := echo.New().NewContext(httptest.NewRequest(r.method, r.path, nil), httptest.NewRecorder())
		_ = audited(r.answer)(c)
	}
	stop()
	rows.Wait()

	var got []string
	logged, err := database.Query(`SELECT method, path, status FROM audit_logs ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer logged.Close()
	for logged.Next() {
		var method, path string
		var status int
		if err := logged.Scan(&method, &path, &status); err != nil {
			t.Fatal(err)
		}
		got = append(got, fmt.Sprintf("%s %s %d", method, path, status))
	}
	want := []string{
		"POST " + connection + "/telegram 400",
		"POST " + connection + "/telegram 413",
		"PUT " + connection + " 200",
		"PATCH " + connection + " 200",
		"POST " + connection + "/test 200",
		"DELETE " + connection + " 200",
		"POST /api/v1/auth/ws-ticket 400",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("the log has %q, want %q", got, want)
	}
}

// A handler may leave its answer to Echo by returning an error, and Echo writes
// it after the row and the log line are made: a body over its limit was logged
// as taken.
func TestAnAnswerLeftToEchoIsLoggedWithItsStatus(t *testing.T) {
	for _, tc := range []struct {
		name   string
		answer echo.HandlerFunc
		want   int
	}{
		{"written", func(c echo.Context) error { return c.NoContent(http.StatusCreated) }, http.StatusCreated},
		{"an error with a status", func(echo.Context) error { return echo.ErrStatusRequestEntityTooLarge }, http.StatusRequestEntityTooLarge},
		{"the same, wrapped", func(echo.Context) error { return fmt.Errorf("upload: %w", echo.ErrStatusRequestEntityTooLarge) }, http.StatusRequestEntityTooLarge},
		{"any other error", func(echo.Context) error { return errors.New("broken") }, http.StatusInternalServerError},
		{"written, and then an error", func(c echo.Context) error {
			_ = c.NoContent(http.StatusAccepted)
			return errors.New("the client went away")
		}, http.StatusAccepted},
	} {
		c := echo.New().NewContext(httptest.NewRequest(http.MethodPost, "/", nil), httptest.NewRecorder())
		if got := answeredStatus(c, tc.answer(c)); got != tc.want {
			t.Errorf("%s: %d, want %d", tc.name, got, tc.want)
		}
	}
}
