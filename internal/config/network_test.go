package config

import (
	"strings"
	"testing"
)

func TestNetworkConfig(t *testing.T) {
	reader, admin := strings.Repeat("r", 32), strings.Repeat("a", 32)
	for _, tc := range []struct {
		name      string
		addr      string
		tokens    Tokens
		cert, key string
		valid     bool
	}{
		{"credentials required", "127.0.0.1:8080", Tokens{}, "", "", false},
		{"reader only", "[::1]:8080", Tokens{Read: reader}, "", "", true},
		{"admin only", "127.0.0.1:8080", Tokens{Admin: admin}, "", "", true},
		{"short token", "127.0.0.1:8080", Tokens{Read: "short"}, "", "", false},
		{"whitespace", "127.0.0.1:8080", Tokens{Read: reader + " "}, "", "", false},
		{"same tokens", "127.0.0.1:8080", Tokens{Read: reader, Admin: reader}, "", "", false},
		{"wildcard bind", ":8080", Tokens{Admin: admin}, "", "", false},
		{"remote plaintext", "0.0.0.0:8080", Tokens{Admin: admin}, "", "", false},
		{"missing key", "127.0.0.1:8080", Tokens{Admin: admin}, "cert", "", false},
		{"remote TLS", "0.0.0.0:8080", Tokens{Admin: admin}, "cert", "key", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := Default().Server
			s.HTTP = TransportConfig{Enabled: true, Addr: tc.addr}
			s.Tokens = tc.tokens
			s.TLSCertFile, s.TLSKeyFile = tc.cert, tc.key
			err := s.validateNetwork()
			if (err == nil) != tc.valid {
				t.Fatalf("validateNetwork() = %v, want valid=%t", err, tc.valid)
			}
			if tc.valid && tc.cert != "" {
				if _, err := s.NetworkTLS(); err == nil {
					t.Fatal("should reject nonexistent TLS files")
				}
			}
		})
	}
}
