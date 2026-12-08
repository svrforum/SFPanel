package paneltls

import (
	"crypto/tls"
	"os"
	"sync"
	"time"
)

// GetCertificate returns the callback a tls.Config uses to present the managed
// certificate. It reads the pair from disk again whenever the certificate file
// changes, so a certificate Ensure reissues while the panel is running is the
// one the next handshake gets.
//
// A pair that will not load — Ensure writes the certificate before the key, so
// a handshake can land between the two — leaves the previous one in service,
// and the next handshake tries again.
func (m *Manager) GetCertificate() func(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	var (
		mu      sync.Mutex
		current *tls.Certificate
		stamp   time.Time
		size    int64
	)
	return func(*tls.ClientHelloInfo) (*tls.Certificate, error) {
		mu.Lock()
		defer mu.Unlock()
		info, statErr := os.Stat(m.ServerCertPath())
		if current != nil && (statErr != nil || (info.ModTime().Equal(stamp) && info.Size() == size)) {
			return current, nil
		}
		pair, err := tls.LoadX509KeyPair(m.ServerCertPath(), m.ServerKeyPath())
		if err != nil {
			if current != nil {
				return current, nil
			}
			return nil, err
		}
		current = &pair
		if statErr == nil {
			stamp, size = info.ModTime(), info.Size()
		}
		return current, nil
	}
}
