package middleware

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/labstack/echo/v4"
	"github.com/svrforum/SFPanel/internal/api/response"
	"github.com/svrforum/SFPanel/internal/auth"
	"github.com/svrforum/SFPanel/internal/cluster"
	"github.com/svrforum/SFPanel/internal/config"
)

// The connection to another server breaks while it works on a request: the
// operator is told that it may have been done, by a code the page has words
// for, and the server is not given the work a second time.
func TestARequestCutOffFromItsAnswerSaysItMayHaveBeenDone(t *testing.T) {
	t.Cleanup(func() { auth.SetProxySecrets("", nil) })
	raftPort := freePort(t)
	dir := t.TempDir()
	mgr := cluster.NewManager(&config.ClusterConfig{
		DataDir: filepath.Join(dir, "raft"), CertDir: filepath.Join(dir, "certs"),
		AdvertiseAddress: "127.0.0.1", GRPCPort: raftPort - 1, APIPort: 1,
	})
	if err := mgr.Init("once"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(mgr.Shutdown)
	auth.SetProxySecrets("managers-secret", []string{"managers-secret"})

	var hits atomic.Int32
	arrived := make(chan struct{}, 8)
	panel := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		arrived <- struct{}{}
		<-r.Context().Done()
	}))
	defer panel.Close()
	srv, err := cluster.NewGRPCServer(mgr, 0, loopbackAt(panel.URL))
	if err != nil {
		t.Fatal(err)
	}
	grpcAddr := fmt.Sprintf("127.0.0.1:%d", freePort(t))
	if err := srv.Start(grpcAddr); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(srv.Stop)

	// The network between the two, which cut pulls the plug of.
	wire, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer wire.Close()
	var mu sync.Mutex
	var ends []net.Conn
	go func() {
		for {
			near, err := wire.Accept()
			if err != nil {
				return
			}
			far, err := net.Dial("tcp", grpcAddr)
			if err != nil {
				near.Close()
				continue
			}
			mu.Lock()
			ends = append(ends, near, far)
			mu.Unlock()
			go func() { _, _ = io.Copy(far, near) }()
			go func() { _, _ = io.Copy(near, far) }()
		}
	}()
	cut := func() {
		mu.Lock()
		defer mu.Unlock()
		for _, c := range ends {
			c.Close()
		}
	}
	v, _ := json.Marshal(cluster.Node{ID: "far", Name: "far-server", Kind: cluster.KindManager, APIAddress: "127.0.0.1:1", GRPCAddress: wire.Addr().String()})
	if err := mgr.GetRaft().Apply(cluster.Command{Type: cluster.CmdAddNode, Value: v}, 5*time.Second); err != nil {
		t.Fatal(err)
	}

	h := ClusterProxyMiddleware(func() *cluster.Manager { return mgr }, nil)(func(c echo.Context) error {
		t.Error("ran on the manager")
		return c.NoContent(http.StatusTeapot)
	})
	rec := httptest.NewRecorder()
	c := echo.New().NewContext(httptest.NewRequest(http.MethodPost, "/api/v1/docker/networks?node=far", nil), rec)
	c.Set("username", "alice")
	done := make(chan error, 1)
	go func() { done <- h(c) }()
	select {
	case <-arrived:
	case <-time.After(10 * time.Second):
		t.Fatal("the request did not reach the server")
	}
	cut()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	var body struct {
		Error struct {
			Code    string            `json:"code"`
			Details map[string]string `json:"details"`
		} `json:"error"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	if rec.Code != http.StatusGatewayTimeout || body.Error.Code != response.ErrClusterAnswerLost || body.Error.Details["name"] != "far-server" {
		t.Fatalf("%d %s, want 504 %s naming far-server", rec.Code, rec.Body, response.ErrClusterAnswerLost)
	}
	if n := hits.Load(); n != 1 {
		t.Fatalf("the server was given the work %d times", n)
	}
}
