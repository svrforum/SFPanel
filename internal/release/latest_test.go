package release

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"testing"
)

func withLatestURL(t *testing.T, u string) {
	t.Helper()
	prev, page := LatestURL, LatestPage
	LatestURL, LatestPage = u, u
	t.Cleanup(func() { LatestURL, LatestPage = prev, page })
}

func TestFetchLatest(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"tag_name": "v0.81.0", "assets": []Asset{{Name: "checksums.txt", BrowserDownloadURL: "https://github.com/x/checksums.txt"}}})
	}))
	defer srv.Close()
	withLatestURL(t, srv.URL)
	rel, err := FetchLatest(context.Background())
	if err != nil || rel.TagName != "v0.81.0" || len(rel.Assets) != 1 || rel.Assets[0].Name != "checksums.txt" {
		t.Fatalf("%+v %v", rel, err)
	}
}

// GitHub refuses with 403 once the address has used its sixty requests an
// hour; the bare "GitHub API error" said nothing about why.
func TestFetchLatestNamesTheRateLimit(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusForbidden) }))
	defer srv.Close()
	withLatestURL(t, srv.URL)
	if _, err := FetchLatest(context.Background()); err == nil || !strings.Contains(err.Error(), "sixty") {
		t.Fatalf("got %v", err)
	}
}

// 429 is GitHub's other rate-limit answer; any other status is not the rate
// limit, and waiting an hour would not fix it. A release without a tag would
// send every node an update it refuses. The answer is read up to 1 MiB; the
// real one, with twenty assets, is under 40 KB.
func TestFetchLatestRefuses(t *testing.T) {
	for _, tc := range []struct {
		name, body, want, notWant string
		status                    int
	}{
		{name: "rate limited", status: http.StatusTooManyRequests, want: "sixty"},
		{name: "server error", status: http.StatusBadGateway, want: "HTTP 502", notWant: "sixty"},
		{name: "no tag", status: http.StatusOK, body: `{"assets":[]}`, want: "no tag"},
		{name: "too large", status: http.StatusOK, body: `{"tag_name":"v0.81.0","body":"` + strings.Repeat("x", 2<<20) + `"}`, want: "read the latest release"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			}))
			defer srv.Close()
			withLatestURL(t, srv.URL)
			_, err := FetchLatest(context.Background())
			if err == nil || !strings.Contains(err.Error(), tc.want) || (tc.notWant != "" && strings.Contains(err.Error(), tc.notWant)) {
				t.Fatalf("got %v; want %q, not %q", err, tc.want, tc.notWant)
			}
		})
	}
}

// With the hour's requests used up the release page still names the newest
// version, and its files are at known addresses.
func TestFetchLatestPastTheRateLimit(t *testing.T) {
	for location, want := range map[string]string{
		"https://github.com/svrforum/SFPanel/releases/tag/v0.113.1": "v0.113.1",
		"https://github.com/svrforum/SFPanel/releases":              "", // none published
		"https://github.com/login?x=/releases/tag/v1":               "",
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api" {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			w.Header().Set("Location", location)
			w.WriteHeader(http.StatusFound)
		}))
		withLatestURL(t, srv.URL+"/api")
		LatestPage = srv.URL + "/page"
		rel, err := FetchLatest(context.Background())
		srv.Close()
		if want == "" {
			if err == nil || !strings.Contains(err.Error(), "sixty") {
				t.Errorf("%s: %+v %v", location, rel, err)
			}
			continue
		}
		if err != nil || rel.TagName != want || !strings.HasSuffix(FindAssetURL(rel.Assets, ArchiveName("0.113.1", runtime.GOARCH)), "/download/v0.113.1/"+ArchiveName("0.113.1", runtime.GOARCH)) ||
			FindAssetURL(rel.Assets, "checksums.txt.sigstore.json") == "" {
			t.Errorf("%s: %+v %v", location, rel, err)
		}
	}
}
