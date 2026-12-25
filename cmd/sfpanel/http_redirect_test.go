package main

import (
	"crypto/tls"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/labstack/echo/v4"

	"github.com/svrforum/SFPanel/internal/config"
	"github.com/svrforum/SFPanel/internal/paneltls"
)

func TestAPlainRequestOnThePanelsPortIsSentToHTTPS(t *testing.T) {
	cfg := &config.Config{}
	cfg.Server.TLS.Enabled = true
	cfg.Server.TLS.Dir = t.TempDir()
	if _, err := paneltls.New(cfg.Server.TLS.Dir).Ensure(); err != nil {
		t.Fatal(err)
	}
	e := echo.New()
	e.HideBanner, e.HidePort = true, true
	served := 0
	e.Any("/*", func(c echo.Context) error { served++; return c.String(http.StatusOK, "panel") })
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	go func() { _ = serveTLS(e, l, managedTLSConfig(cfg)) }()
	defer e.Close()

	// One that says nothing must not keep the next from being answered.
	idle, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer idle.Close()

	client := &http.Client{
		Timeout:       5 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Transport:     &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}, //nolint:gosec // the test's own server
	}
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		req, _ := http.NewRequest(method, "http://"+addr+"/terminal?session=a&node=b", nil)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("%s: %v", method, err)
		}
		resp.Body.Close()
		if got, want := resp.Header.Get("Location"), "https://"+addr+"/terminal?session=a&node=b"; resp.StatusCode != http.StatusTemporaryRedirect || got != want {
			t.Errorf("%s: %d to %q, want 307 to %q", method, resp.StatusCode, got, want)
		}
		if len(resp.Cookies()) != 0 {
			t.Errorf("%s: a cookie went out without TLS", method)
		}
	}
	resp, err := client.Post("http://"+addr+"/api/v1/auth/login", "application/json", strings.NewReader(`{"username":"a","password":"b"}`))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("a plain POST: %d, want the refusal of before", resp.StatusCode)
	}
	if served != 0 {
		t.Errorf("the panel answered %d plain requests", served)
	}

	resp, err = client.Get("https://" + addr + "/")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || served != 1 {
		t.Errorf("over TLS: %d, served %d", resp.StatusCode, served)
	}
}
