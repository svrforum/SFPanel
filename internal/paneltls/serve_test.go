package paneltls

import (
	"crypto/tls"
	"crypto/x509"
	"net"
	"testing"
	"time"
)

// The panel used to hand the certificate files to the HTTP server once, at
// start. A host whose LAN link came up after the panel did kept presenting a
// certificate without its LAN address until the next restart, however often
// the certificate on disk was reissued.
func TestAReissuedCertificateIsTheOneTheNextHandshakeGets(t *testing.T) {
	m := New(t.TempDir())
	m.hostname = func() (string, error) { return "panel", nil }
	m.hosts = func() ([]byte, error) { return nil, nil }
	lan := net.ParseIP("192.0.2.10")
	ips := []net.IP{net.ParseIP("127.0.0.1")}
	m.localIPs = func() ([]net.IP, error) { return ips, nil }
	if _, err := m.Ensure(); err != nil {
		t.Fatalf("Ensure: %v", err)
	}

	ln, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{GetCertificate: m.GetCertificate()})
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() { _ = c.(*tls.Conn).Handshake(); _ = c.Close() }()
		}
	}()
	presented := func() *x509.Certificate {
		t.Helper()
		c, err := tls.Dial("tcp", ln.Addr().String(), &tls.Config{InsecureSkipVerify: true})
		if err != nil {
			t.Fatalf("dial: %v", err)
		}
		defer c.Close()
		return c.ConnectionState().PeerCertificates[0]
	}
	covers := func(cert *x509.Certificate) bool {
		for _, ip := range cert.IPAddresses {
			if ip.Equal(lan) {
				return true
			}
		}
		return false
	}
	if covers(presented()) {
		t.Fatal("the first certificate already covers the LAN address; the test proves nothing")
	}

	// The link comes up. Some filesystems stamp to the second, so the
	// reissued file is given a moment to differ from the first.
	time.Sleep(1100 * time.Millisecond)
	ips = append(ips, lan)
	res, err := m.Ensure()
	if err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	if res.LeafAction != ActionIssuedLeaf {
		t.Fatalf("LeafAction = %v, want a reissue once the address is there", res.LeafAction)
	}
	if !covers(presented()) {
		t.Error("the handshake after a reissue still presents the certificate without the LAN address")
	}
}
