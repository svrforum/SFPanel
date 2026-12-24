package cluster

import (
	"context"
	"errors"
	"net"
	"net/http"
	"sync"
	"testing"
	"time"

	pb "github.com/svrforum/SFPanel/internal/cluster/proto"
	"google.golang.org/grpc"
	"google.golang.org/grpc/connectivity"
	"google.golang.org/grpc/credentials"
)

// cutNode is a node whose connections can be cut under a request. It says what
// has arrived and answers when it is told to.
type cutNode struct {
	pb.UnimplementedClusterServiceServer
	addr    string
	arrived chan string
	answer  chan struct{}

	mu    sync.Mutex
	conns []net.Conn
}

func (n *cutNode) ProxyRequest(ctx context.Context, req *pb.APIRequest) (*pb.APIResponse, error) {
	n.arrived <- req.Method + " " + req.Path
	select {
	case <-n.answer:
	case <-ctx.Done():
	}
	return &pb.APIResponse{StatusCode: http.StatusOK}, nil
}

// Accept keeps what it accepts, for cut.
type keptListener struct {
	net.Listener
	n *cutNode
}

func (l keptListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err == nil {
		l.n.mu.Lock()
		l.n.conns = append(l.n.conns, c)
		l.n.mu.Unlock()
	}
	return c, err
}

func (n *cutNode) cut() {
	n.mu.Lock()
	defer n.mu.Unlock()
	for _, c := range n.conns {
		_ = c.Close()
	}
	n.conns = nil
}

func startCutNode(t *testing.T, tm *TLSManager, addr string) *cutNode {
	t.Helper()
	cfg, err := tm.ServerTLSConfig()
	if err != nil {
		t.Fatal(err)
	}
	lis, err := net.Listen("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	n := &cutNode{addr: lis.Addr().String(), arrived: make(chan string, 8), answer: make(chan struct{})}
	srv := grpc.NewServer(grpc.Creds(credentials.NewTLS(cfg)))
	pb.RegisterClusterServiceServer(srv, n)
	go func() { _ = srv.Serve(keptListener{lis, n}) }()
	t.Cleanup(srv.Stop)
	return n
}

type proxied struct {
	resp *pb.APIResponse
	err  error
}

func proxyInBackground(ctx context.Context, pool *ConnPool, addr, method, path string) <-chan proxied {
	out := make(chan proxied, 1)
	go func() {
		resp, err := pool.Proxy(ctx, addr, &pb.APIRequest{Method: method, Path: path})
		out <- proxied{resp, err}
	}()
	return out
}

func (n *cutNode) next(t *testing.T) string {
	t.Helper()
	select {
	case what := <-n.arrived:
		return what
	case <-time.After(10 * time.Second):
		t.Fatal("nothing reached the node")
		return ""
	}
}

func (n *cutNode) nothingMore(t *testing.T) {
	t.Helper()
	select {
	case what := <-n.arrived:
		t.Fatalf("%s reached the node a second time", what)
	case <-time.After(300 * time.Millisecond):
	}
}

// The requests to a node share one connection. A poll of a page the operator
// leaves ends in an error like any other, and used to have that connection
// closed and dialed again: what was running over it was cut off from its answer
// and sent once more, so that the node made the container twice.
func TestProxy_APageThatIsLeftDoesNotRepeatWhatRuns(t *testing.T) {
	_, tm := setupCertDir(t)
	node := startCutNode(t, tm, "127.0.0.1:0")
	pool := NewConnPool(tm)
	defer pool.Close()

	made := proxyInBackground(context.Background(), pool, node.addr, http.MethodPost, "/api/v1/docker/containers")
	node.next(t)
	shared, err := pool.Get(node.addr)
	if err != nil {
		t.Fatal(err)
	}
	page, leave := context.WithCancel(context.Background())
	poll := proxyInBackground(page, pool, node.addr, http.MethodGet, "/api/v1/system/info")
	node.next(t)
	leave()
	if got := <-poll; got.err == nil {
		t.Fatal("the poll that was given up has an answer")
	}
	node.nothingMore(t)
	close(node.answer)
	if got := <-made; got.err != nil || got.resp.StatusCode != http.StatusOK {
		t.Fatalf("the POST ended with %v, %v: it was cut off from its answer", got.resp, got.err)
	}
	if now, err := pool.Get(node.addr); err != nil || now != shared {
		t.Fatalf("the connection was replaced (%v), though nothing was wrong with it", err)
	}
}

// When the connection breaks under a request nobody can say how far the node
// got with it. A read is asked again; anything else is reported.
func TestProxy_WhatMayHaveBeenDoneIsNotSentAgain(t *testing.T) {
	_, tm := setupCertDir(t)
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete, http.MethodGet} {
		t.Run(method, func(t *testing.T) {
			node := startCutNode(t, tm, "127.0.0.1:0")
			pool := NewConnPool(tm)
			defer pool.Close()
			sent := proxyInBackground(context.Background(), pool, node.addr, method, "/api/v1/firewall/rules/3?x=1")
			node.next(t)
			node.cut()
			if method == http.MethodGet {
				node.next(t) // again, on a fresh connection
				close(node.answer)
				if got := <-sent; got.err != nil {
					t.Fatalf("a read ended with %v", got.err)
				}
				return
			}
			node.nothingMore(t)
			if got := <-sent; !errors.Is(got.err, ErrAnswerLost) {
				t.Fatalf("ended with %v, want ErrAnswerLost", got.err)
			}
		})
	}
}

// A connection that waits out its backoff refuses a request without sending it.
// The node is back by then, and whatever the request does has not been done.
func TestProxy_WhatNeverLeftIsSentOnAFreshConnection(t *testing.T) {
	_, tm := setupCertDir(t)
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := lis.Addr().String()
	lis.Close() // the node is down
	pool := NewConnPool(tm)
	defer pool.Close()

	if _, err := pool.Proxy(context.Background(), addr, &pb.APIRequest{Method: http.MethodPost, Path: "/x"}); err == nil || errors.Is(err, ErrAnswerLost) {
		t.Fatalf("to a node that is down: %v, want an error that is not ErrAnswerLost", err)
	}
	client, err := pool.Get(addr)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.ProxyRequest(context.Background(), &pb.APIRequest{Method: http.MethodGet, Path: "/x"}); err == nil {
		t.Fatal("a node that is down answered")
	}
	node := startCutNode(t, tm, addr)
	close(node.answer)
	resp, err := pool.Proxy(context.Background(), addr, &pb.APIRequest{Method: http.MethodPost, Path: "/api/v1/cron"})
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("the POST ended with %v, %v", resp, err)
	}
	node.next(t)
	node.nothingMore(t)
}

// A package upgrade is one request of half an hour. The connection under it was
// closed as idle after five minutes without another, and one that is replaced
// is still the one its requests wait on.
func TestPool_AConnectionIsClosedWhenItsRequestsHaveTheirAnswers(t *testing.T) {
	_, tm := setupCertDir(t)
	for _, tc := range []struct {
		name string
		end  func(pool *ConnPool, addr string, client *GRPCClient)
	}{
		{"idle for long", func(pool *ConnPool, addr string, _ *GRPCClient) {
			pool.conns[addr].lastUsed.Store(time.Now().Add(-time.Hour).UnixNano())
			pool.closeIdle()
		}},
		{"found broken by another request", func(pool *ConnPool, addr string, client *GRPCClient) { pool.discard(addr, client) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			node := startCutNode(t, tm, "127.0.0.1:0")
			pool := NewConnPool(tm)
			defer pool.Close()
			client, err := pool.Get(node.addr)
			if err != nil {
				t.Fatal(err)
			}
			upgrade := proxyInBackground(context.Background(), pool, node.addr, http.MethodPost, "/api/v1/packages/upgrade")
			node.next(t)
			tc.end(pool, node.addr, client)
			if client.conn.GetState() == connectivity.Shutdown {
				t.Error("closed under the request")
			}
			close(node.answer)
			if got := <-upgrade; got.err != nil {
				t.Errorf("the request ended with %v", got.err)
			}
			tc.end(pool, node.addr, client)
			if client.conn.GetState() != connectivity.Shutdown {
				t.Error("still open with nothing left to wait for")
			}
		})
	}
}
