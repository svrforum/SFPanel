package main

import (
	"context"
	"crypto/tls"
	"fmt"
	"log/slog"
	"net"
	"os"
	"time"

	"github.com/labstack/echo/v4"

	"github.com/svrforum/SFPanel/internal/config"
	"github.com/svrforum/SFPanel/internal/paneltls"
)

// selfPanel describes how in-process code reaches this node's own panel port.
// Everything that used to hardcode "http://127.0.0.1:<port>" goes through it,
// so the scheme decision exists once instead of in five places.
func selfPanel(cfg *config.Config) paneltls.Self {
	return paneltls.Self{
		TLSEnabled: cfg.Server.TLS.Enabled,
		Dir:        cfg.Server.TLS.Dir,
		CertFile:   cfg.Server.TLS.CertFile,
		CAFile:     cfg.Server.TLS.CAFile,
		Port:       cfg.Server.Port,
	}
}

// prepareTLS resolves the certificate pair the HTTP server should present, or
// ("", "", nil) when the panel is to serve plain HTTP.
//
// Two modes, and the difference between them is who owns the material:
//
//   - Managed (the default when tls.enabled is set): the panel keeps a local CA
//     and issues itself a certificate, renewing it when it nears expiry or when
//     the host's addresses change. Missing or damaged files are regenerated,
//     because a panel that will not start is worse than one that hands out a
//     fresh certificate signed by the CA every device already trusts.
//   - Operator-supplied (cert_file and key_file both set): the panel touches
//     nothing. If those files cannot be loaded it refuses to start rather than
//     quietly substituting a self-issued certificate — an operator who provided
//     a certificate did so deliberately, and silently serving a different one
//     would be a worse outcome than a loud failure.
func prepareTLS(cfg *config.Config) (certFile, keyFile string, err error) {
	if !cfg.Server.TLS.Enabled {
		return "", "", nil
	}

	if !cfg.Server.TLS.Managed() {
		for label, path := range map[string]string{
			"server.tls.cert_file": cfg.Server.TLS.CertFile,
			"server.tls.key_file":  cfg.Server.TLS.KeyFile,
		} {
			if _, statErr := os.Stat(path); statErr != nil {
				return "", "", fmt.Errorf("%s: %w", label, statErr)
			}
		}
		slog.Info("serving HTTPS with an operator-supplied certificate",
			"component", "tls", "cert", cfg.Server.TLS.CertFile)
		return cfg.Server.TLS.CertFile, cfg.Server.TLS.KeyFile, nil
	}

	mgr := paneltls.New(cfg.Server.TLS.Dir)
	res, err := mgr.Ensure()
	if err != nil {
		return "", "", fmt.Errorf("prepare panel certificate: %w", err)
	}

	// A replaced CA is the one event with a real human cost: every device that
	// installed the old anchor has to install the new one, and until it does the
	// browser shows a warning again. It must never scroll past unnoticed.
	if res.CAAction == paneltls.ActionIssuedCA {
		slog.Warn("generated a new local certificate authority — every device that trusted the previous one must install the new ca.crt",
			"component", "tls",
			"path", mgr.CACertPath(),
			"expires", res.CANotAfter.Format("2006-01-02"))
	}
	if res.LeafAction == paneltls.ActionIssuedLeaf {
		slog.Info("issued panel certificate",
			"component", "tls",
			"reason", res.LeafReason,
			"expires", res.NotAfter.Format("2006-01-02"),
			"names", res.DNSNames,
			"addresses", res.IPs)
	}

	return mgr.ServerCertPath(), mgr.ServerKeyPath(), nil
}

// managedTLSConfig is what the HTTPS server presents in managed mode: the
// certificate on disk as it is now, not as it was when the panel started.
// Operator-supplied certificates return nil and are loaded once, as before.
func managedTLSConfig(cfg *config.Config) *tls.Config {
	if !cfg.Server.TLS.Enabled || !cfg.Server.TLS.Managed() {
		return nil
	}
	return &tls.Config{
		MinVersion:     tls.VersionTLS12,
		GetCertificate: paneltls.New(cfg.Server.TLS.Dir).GetCertificate(),
	}
}

// refreshLeafAfterBoot reissues the panel certificate when the host's
// addresses change in the first minutes after start.
//
// The certificate is issued before the server listens, and at boot that can be
// before the LAN link is up: the panel then served a certificate naming only
// loopback and the Docker bridge until its next restart, and every device
// reaching it by its LAN address got a warning. bound is the same wait the
// cluster start gives the link.
func refreshLeafAfterBoot(ctx context.Context, ensure func() (*paneltls.Result, error), bound, poll time.Duration) {
	deadline := time.NewTimer(bound)
	defer deadline.Stop()
	tick := time.NewTicker(poll)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-deadline.C:
			return
		case <-tick.C:
			res, err := ensure()
			if err != nil {
				slog.Warn("could not check the panel certificate against the host's addresses", "component", "tls", "error", err)
				continue
			}
			if res.LeafAction == paneltls.ActionIssuedLeaf {
				slog.Info("issued panel certificate",
					"component", "tls",
					"reason", res.LeafReason,
					"names", res.DNSNames,
					"addresses", res.IPs)
			}
		}
	}
}

// serveTLS serves e over HTTPS on l with tlsCfg, and sends a plain GET on the same
// port there (redirectListener). Not Echo's StartTLS: that loads the
// certificate pair once, and the managed certificate can be reissued while the
// panel runs (refreshLeafAfterBoot).
func serveTLS(e *echo.Echo, l net.Listener, tlsCfg *tls.Config) error {
	tlsCfg.NextProtos = []string{"h2", "http/1.1"}
	e.TLSServer.Addr, e.TLSServer.TLSConfig = l.Addr().String(), tlsCfg
	e.TLSListener = tls.NewListener(redirectListener{l}, tlsCfg)
	return e.StartServer(e.TLSServer)
}

// ownTLSConfig presents the certificate the operator supplied.
func ownTLSConfig(certFile, keyFile string) (*tls.Config, error) {
	pair, err := tls.LoadX509KeyPair(certFile, keyFile)
	if err != nil {
		return nil, err
	}
	return &tls.Config{Certificates: []tls.Certificate{pair}, MinVersion: tls.VersionTLS12}, nil
}
