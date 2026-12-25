package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/svrforum/SFPanel/internal/api/response"
)

// Home and the leader ask every server, so both roles have the routes, behind
// the sign-in like any other.
func TestEveryServerSaysWhatNeedsTheOperator(t *testing.T) {
	for _, role := range []string{"manager", "agent"} {
		e := buildRouter(t, role)
		have := map[string]bool{}
		for _, r := range e.Routes() {
			have[r.Method+" "+r.Path] = true
		}
		for _, want := range []string{"GET /api/v1/system/attention", "POST /api/v1/system/attention/dismiss", "POST /api/v1/system/attention/restore"} {
			if !have[want] {
				t.Errorf("%s: no %s", role, want)
				continue
			}
			method, path, _ := strings.Cut(want, " ")
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(method, path, strings.NewReader("{}"))
			req.RemoteAddr = "203.0.113.5:1000"
			e.ServeHTTP(rec, req)
			if rec.Code != http.StatusUnauthorized || strings.Contains(rec.Body.String(), response.ErrAttentionItemGone) {
				t.Errorf("%s: %s without a sign-in: %d %s", role, want, rec.Code, rec.Body)
			}
		}
	}
}
