package config

import (
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"regexp"
)

// Tokens contains environment-only bearer credentials. An empty token disables its role.
type Tokens struct {
	Read  string
	Admin string
}

func (Tokens) String() string { return "[redacted]" }

var bearerToken = regexp.MustCompile(`^[a-zA-Z0-9._~-]{32,256}$`)

func (s ServerConfig) validateNetwork() error {
	if !s.HTTP.Enabled && !s.GRPC.Enabled {
		return nil
	}
	if s.Tokens.Read == "" && s.Tokens.Admin == "" {
		return errors.New("config: network listeners require REGISTRY_READ_TOKEN or REGISTRY_ADMIN_TOKEN")
	}
	if s.Tokens.Read == s.Tokens.Admin {
		return errors.New("config: REGISTRY_READ_TOKEN and REGISTRY_ADMIN_TOKEN must differ")
	}
	for name, token := range map[string]string{"REGISTRY_READ_TOKEN": s.Tokens.Read, "REGISTRY_ADMIN_TOKEN": s.Tokens.Admin} {
		if token != "" && !bearerToken.MatchString(token) {
			return fmt.Errorf("config: %s must contain 32–256 URL-unreserved characters", name)
		}
	}
	if (s.TLSCertFile == "") != (s.TLSKeyFile == "") {
		return errors.New("config: TLS requires both server.tls_cert_file and server.tls_key_file")
	}
	if s.TLSCertFile == "" {
		for _, listener := range []TransportConfig{s.HTTP, s.GRPC} {
			if listener.Enabled {
				host, _, err := net.SplitHostPort(listener.Addr)
				if err != nil || !net.ParseIP(host).IsLoopback() {
					return errors.New("config: network listeners require TLS unless bound to a loopback IP")
				}
			}
		}
	}
	return nil
}

// NetworkTLS loads the certificate pair before bootstrap opens any listeners.
func (s ServerConfig) NetworkTLS() (*tls.Config, error) {
	if (!s.HTTP.Enabled && !s.GRPC.Enabled) || s.TLSCertFile == "" {
		return nil, nil
	}
	pair, err := tls.LoadX509KeyPair(s.TLSCertFile, s.TLSKeyFile)
	if err != nil {
		return nil, fmt.Errorf("config: load network TLS certificate: %w", err)
	}
	return &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{pair}}, nil
}
