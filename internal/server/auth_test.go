package server

import (
	"context"
	"crypto/x509"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	apiv1 "github.com/Md-Shahid-27/agent-registry/api/registry/v1"
	"github.com/Md-Shahid-27/agent-registry/internal/config"
	"github.com/Md-Shahid-27/agent-registry/internal/middleware"
	registrysvc "github.com/Md-Shahid-27/agent-registry/internal/service/registry"
	v1transport "github.com/Md-Shahid-27/agent-registry/internal/transport/v1"
)

func TestNetworkTLS(t *testing.T) {
	// Use the test server's certificate and trust root for both transports.
	fixture := httptest.NewTLSServer(http.NotFoundHandler())
	defer fixture.Close()
	cfg := config.Default().Server
	cfg.HTTP.Addr = "127.0.0.1:0"
	cfg.Tokens.Read = "test-read-token-0123456789abcdef"
	svc, err := registrysvc.New(newFakeRepo(), &fakeCatalog{models: []string{"test"}})
	if err != nil {
		t.Fatal(err)
	}
	v1 := v1transport.New(svc)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	metrics := new(middleware.Metrics)
	rpc := NewGRPCServer(cfg, ln, fixture.TLS, nil, v1, testLogger(), metrics)
	web := NewHTTPServer(cfg, fixture.TLS, v1, nil, testLogger(), metrics)
	ep, err := web.Endpoint()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	webErr := make(chan error, 1)
	rpcErr := make(chan error, 1)
	go func() { webErr <- web.Start(ctx) }()
	go func() { rpcErr <- rpc.Start(ctx) }()
	defer func() {
		_ = web.Stop(ctx)
		_ = rpc.Stop(ctx)
		for range 2 {
			select {
			case err := <-webErr:
				if err != nil {
					t.Errorf("web server error: %v", err)
				}
			case err := <-rpcErr:
				if err != nil {
					t.Errorf("rpc server error: %v", err)
				}
			case <-ctx.Done():
			}
		}
	}()

	// Wait until HTTPS listener is ready instead of racing server startup.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		r, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+ep.Host+"/healthz", nil)
		if err == nil {
			if resp, doErr := fixture.Client().Do(r); doErr == nil {
				_ = resp.Body.Close()
				if resp.StatusCode == http.StatusOK {
					break
				}
			}
		}
		time.Sleep(15 * time.Millisecond)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+ep.Host+"/v1/models", nil)
	if err != nil {
		t.Fatal(err)
	}
	auth := "Bearer " + cfg.Tokens.Read
	req.Header.Set("Authorization", auth)
	resp, err := fixture.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("TLS HTTP list models: %d", resp.StatusCode)
	}

	roots := x509.NewCertPool()
	roots.AddCert(fixture.Certificate())
	conn, err := grpc.NewClient(ln.Addr().String(), grpc.WithTransportCredentials(credentials.NewClientTLSFromCert(roots, "")))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	client := apiv1.NewAgentRegistryClient(conn)
	reader := metadata.AppendToOutgoingContext(ctx, "authorization", auth)
	if _, err := client.ListModels(reader, &apiv1.ModelQuery{}); err != nil {
		t.Fatal(err)
	}
	if _, err := client.CloneAgent(reader, &apiv1.CloneRequest{}); status.Code(err) != codes.PermissionDenied {
		t.Fatalf("reader clone: %v", err)
	}
	if !readRPC(apiv1.AgentRegistry_CompareVersions_FullMethodName) {
		t.Fatal("reader must be able to compare versions")
	}
	duplicate := metadata.AppendToOutgoingContext(reader, "authorization", auth)
	if _, err := client.ListModels(duplicate, &apiv1.ModelQuery{}); status.Code(err) != codes.Unauthenticated {
		t.Fatalf("duplicate credentials: %v", err)
	}
}
