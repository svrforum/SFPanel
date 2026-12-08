package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/labstack/echo/v4"

	"github.com/svrforum/SFPanel/internal/config"
	"github.com/svrforum/SFPanel/internal/paneltls"
)

// The managed certificate is served the way main serves it, and a certificate
// reissued inside the boot window reaches the next connection without a
// restart.
func TestTheServerPresentsACertificateReissuedAfterItStarted(t *testing.T) {
	cfg := &config.Config{}
	cfg.Server.TLS.Enabled = true
	cfg.Server.TLS.Dir = t.TempDir()
	mgr := paneltls.New(cfg.Server.TLS.Dir)
	if _, err := mgr.Ensure(); err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	tlsCfg := managedTLSConfig(cfg)
	if tlsCfg == nil {
		t.Fatal("managed mode produced no TLS config")
	}

	e := echo.New()
	e.HideBanner, e.HidePort = true, true
	e.GET("/ping", func(c echo.Context) error { return c.String(http.StatusOK, "pong") })
	go func() { _ = serveManagedTLS(e, "127.0.0.1:0", tlsCfg) }()
	defer e.Close()
	var addr string
	for i := 0; i < 200 && addr == ""; i++ {
		if a := e.TLSListenerAddr(); a != nil {
			addr = a.String()
		} else {
			time.Sleep(10 * time.Millisecond)
		}
	}
	if addr == "" {
		t.Fatal("the server never listened")
	}

	caPEM, err := mgr.CACertPEM()
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(caPEM)
	get := func() (proto string, serial string) {
		t.Helper()
		tr := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool}, ForceAttemptHTTP2: true}
		defer tr.CloseIdleConnections()
		resp, err := (&http.Client{Transport: tr, Timeout: 5 * time.Second}).Get("https://" + addr + "/ping")
		if err != nil {
			t.Fatalf("GET: %v", err)
		}
		defer resp.Body.Close()
		return resp.Proto, resp.TLS.PeerCertificates[0].SerialNumber.String()
	}

	proto, first := get()
	if proto != "HTTP/2.0" {
		t.Errorf("proto = %s, want HTTP/2.0 as StartTLS served", proto)
	}

	time.Sleep(1100 * time.Millisecond) // file stamps can be a second coarse
	if err := os.Remove(mgr.ServerCertPath()); err != nil {
		t.Fatal(err)
	}
	refreshLeafAfterBoot(context.Background(), mgr.Ensure, 300*time.Millisecond, 50*time.Millisecond)

	if _, second := get(); second == first {
		t.Error("the server still presents the certificate it started with")
	}
}
