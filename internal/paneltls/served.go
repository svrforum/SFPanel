package paneltls

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"path/filepath"
	"strconv"
	"time"
)

// ServedExpiry is until when the certificate is good that this panel hands out
// now, read off its own port, and whether the file has a newer one that a
// restart would bring into use. ok is false on a panel without HTTPS.
func (s Self) ServedExpiry(ctx context.Context) (notAfter time.Time, restart, ok bool, err error) {
	if !s.TLSEnabled {
		return time.Time{}, false, false, nil
	}
	// Not verified: a certificate that has expired is what this looks for.
	dialer := tls.Dialer{Config: &tls.Config{InsecureSkipVerify: true}} // #nosec G402 -- only its date is read, off loopback
	conn, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(s.Port)))
	if err != nil {
		return time.Time{}, false, true, err
	}
	defer conn.Close()
	certs := conn.(*tls.Conn).ConnectionState().PeerCertificates
	if len(certs) == 0 {
		return time.Time{}, false, true, errors.New("the panel sent no certificate")
	}
	file := s.CertFile
	if file == "" {
		file = filepath.Join(s.Dir, ServerCertFile)
	}
	if leaf, err := parseCertFile(file); err == nil {
		restart = leaf.NotAfter.After(certs[0].NotAfter)
	}
	return certs[0].NotAfter, restart, true, nil
}
