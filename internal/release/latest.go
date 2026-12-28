package release

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"runtime"
	"time"
)

// LatestURL is GitHub's latest-release endpoint for this project; tests point
// it elsewhere.
var LatestURL = "https://api.github.com/repos/svrforum/SFPanel/releases/latest"

// LatestPage is the release page that redirects to the newest tag's. It is
// not counted in the API's hourly allowance.
var LatestPage = "https://github.com/svrforum/SFPanel/releases/latest"

// Release is a GitHub release as the update path reads it — also what a
// cluster update sends each node to install.
type Release struct {
	TagName string `json:"tag_name"`
	// What the update card shows. Empty when the page answered for the API.
	Body        string  `json:"body,omitempty"`
	PublishedAt string  `json:"published_at,omitempty"`
	Assets      []Asset `json:"assets"`
}

// FetchLatest looks the latest release up. A cluster update calls it once
// and hands the answer to every node: the API allows sixty unauthenticated
// requests an hour per address, everyone behind one public address together.
// With those used up it answers from the release page instead, with the
// files this panel installs; their signature is checked either way.
func FetchLatest(ctx context.Context) (*Release, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, LatestURL, nil)
	if err != nil {
		return nil, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("ask GitHub for the latest release: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusTooManyRequests {
		rel, pageErr := latestFromPage(ctx)
		if pageErr != nil {
			return nil, fmt.Errorf("GitHub answered HTTP %d for the latest release — it allows sixty unauthenticated requests an hour per address; try again later (its release page: %w)", resp.StatusCode, pageErr)
		}
		return rel, nil
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GitHub answered HTTP %d for the latest release", resp.StatusCode)
	}
	var rel Release
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&rel); err != nil {
		return nil, fmt.Errorf("read the latest release: %w", err)
	}
	if rel.TagName == "" {
		return nil, errors.New("GitHub's latest release has no tag")
	}
	return &rel, nil
}

var releaseTagRe = regexp.MustCompile(`/releases/tag/v([0-9]+\.[0-9]+\.[0-9]+)$`)

// latestFromPage reads the newest version off where LatestPage redirects to.
func latestFromPage(ctx context.Context) (*Release, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, LatestPage, nil)
	if err != nil {
		return nil, err
	}
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	m := releaseTagRe.FindStringSubmatch(resp.Header.Get("Location"))
	if m == nil {
		return nil, fmt.Errorf("HTTP %d names no release", resp.StatusCode)
	}
	return TaggedRelease(m[1], runtime.GOARCH), nil
}
