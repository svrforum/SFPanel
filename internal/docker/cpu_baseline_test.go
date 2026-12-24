package docker

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/docker/docker/api/types/container"
	dockerclient "github.com/docker/docker/client"
)

func reading(total, system uint64) *container.StatsResponse {
	s := &container.StatsResponse{}
	s.CPUStats.CPUUsage.TotalUsage = total
	s.CPUStats.SystemUsage = system
	s.CPUStats.OnlineCPUs = 4
	return s
}

func TestCPUBaselines(t *testing.T) {
	var b cpuBaselines
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

	if b.fill("a", reading(1000, 100000), at) {
		t.Fatal("a first reading has nothing to be measured against")
	}
	s := reading(1500, 102000)
	if !b.fill("a", s, at.Add(5*time.Second)) || s.PreCPUStats.CPUUsage.TotalUsage != 1000 {
		t.Fatalf("second reading measured against %d, want 1000", s.PreCPUStats.CPUUsage.TotalUsage)
	}
	// Another page, 20 ms later: against the same baseline, not the last 20 ms.
	s = reading(1502, 102010)
	if !b.fill("a", s, at.Add(5*time.Second+20*time.Millisecond)) || s.PreCPUStats.CPUUsage.TotalUsage != 1000 {
		t.Fatalf("a reading right after another measured against %d, want 1000", s.PreCPUStats.CPUUsage.TotalUsage)
	}
	// The container restarted: its counter is behind the one kept.
	if b.fill("a", reading(10, 104000), at.Add(10*time.Second)) {
		t.Fatal("a counter that went back was measured against the old one")
	}
	b.fill("b", reading(1, 1), at.Add(time.Hour))
	if _, kept := b.byID["a"]; kept {
		t.Error("a container not read for an hour is still remembered")
	}
}

// The engine answers one-shot without a previous sample, as dockerd does. A
// container that uses one whole core of four over the window reads 100%.
func TestContainerStatsMeasuresNowNotSinceBoot(t *testing.T) {
	const day = uint64(24 * time.Hour)
	var total, system atomic.Uint64
	total.Store(uint64(time.Minute)) // one minute of CPU in thirty days
	system.Store(4 * 30 * day)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/stats") {
			http.NotFound(w, r)
			return
		}
		system.Add(1000)
		_ = json.NewEncoder(w).Encode(reading(total.Load(), system.Load()))
	}))
	defer server.Close()
	cli, err := dockerclient.NewClientWithOpts(dockerclient.WithHost(server.URL), dockerclient.WithVersion("1.43"), dockerclient.WithHTTPClient(server.Client()))
	if err != nil {
		t.Fatal(err)
	}
	c := &Client{cli: cli}

	first, err := c.CalcContainerStats(context.Background(), "x")
	if err != nil || first.CPUPercent != 0 {
		t.Fatalf("idle container read %v (%v)", first, err)
	}
	time.Sleep(cpuMinWindow + 50*time.Millisecond)
	total.Add(uint64(time.Second))
	system.Add(4 * uint64(time.Second))
	busy, err := c.CalcContainerStats(context.Background(), "x")
	if err != nil {
		t.Fatal(err)
	}
	if busy.CPUPercent < 99 || busy.CPUPercent > 101 {
		t.Errorf("a full core read as %.3f%%, want 100%%", busy.CPUPercent)
	}
}
