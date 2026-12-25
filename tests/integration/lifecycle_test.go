package integration_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	api "github.com/Md-Shahid-27/agent-registry/registry_api"
)

func repoRoot(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("failed to resolve test file path")
	}
	return filepath.Clean(filepath.Join(filepath.Dir(file), "..", ".."))
}

func requireBinary(t *testing.T, name string) string {
	t.Helper()
	p := filepath.Join(repoRoot(t), "bin", name)
	info, err := os.Stat(p)
	if err != nil {
		t.Fatalf("required binary %s not found (%v); run `make build` first", p, err)
	}
	if info.IsDir() {
		t.Fatalf("expected executable file at %s, found directory", p)
	}
	return p
}

func freeTCPAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("allocate free TCP port: %v", err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	return addr
}

const (
	testReader = "test-reader-0123456789abcdef0123456789"
	testAdmin  = "test-admin-0123456789abcdef0123456789"
)

func startBinary(t *testing.T, binPath, sockPath, httpAddr, grpcAddr, models string) (*exec.Cmd, *bytes.Buffer) {
	t.Helper()
	cmd := exec.Command(binPath)
	env := []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + os.Getenv("HOME"),
		"REGISTRY_STORAGE_DRIVER=memory",
		"AGENT_REGISTRY_SOCKET=" + sockPath,
		"AGENT_MODELS=" + models,
		"REGISTRY_LOG_LEVEL=info",
		"REGISTRY_LOG_FORMAT=json",
	}
	if httpAddr != "" {
		env = append(env, "REGISTRY_HTTP_ADDR="+httpAddr)
	}
	if grpcAddr != "" {
		env = append(env, "REGISTRY_GRPC_ADDR="+grpcAddr)
	}
	if httpAddr != "" || grpcAddr != "" {
		env = append(env, "REGISTRY_ADMIN_TOKEN="+testAdmin, "REGISTRY_READ_TOKEN="+testReader)
	}
	cmd.Env = env

	var logs bytes.Buffer
	cmd.Stdout = &logs
	cmd.Stderr = &logs

	if err := cmd.Start(); err != nil {
		t.Fatalf("start %s: %v", binPath, err)
	}

	t.Cleanup(func() {
		if cmd.ProcessState == nil {
			_ = cmd.Process.Signal(syscall.SIGTERM)
			done := make(chan struct{})
			go func() {
				_ = cmd.Wait()
				close(done)
			}()
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				_ = cmd.Process.Kill()
				<-done
			}
		}
	})

	return cmd, &logs
}

func waitForSocket(t *testing.T, sockPath string, logs *bytes.Buffer) api.AgentRegistryClient {
	t.Helper()
	conn, err := grpc.NewClient(
		"unix://"+sockPath,
		grpc.WithTransportCredentials(insecure.NewCredentials()),
	)
	if err != nil {
		t.Fatalf("grpc.NewClient: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })

	client := api.NewAgentRegistryClient(conn)
	deadline := time.Now().Add(5 * time.Second)
	var lastErr error
	for time.Now().Before(deadline) {
		ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		_, lastErr = client.ListModels(ctx, &api.ModelQuery{})
		cancel()
		if lastErr == nil {
			return client
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("unix socket %s not ready: %v\nserver logs:\n%s", sockPath, lastErr, logs.String())
	return nil
}

func waitForHTTP(t *testing.T, url string, logs *bytes.Buffer) {
	t.Helper()
	httpClient := &http.Client{Timeout: 300 * time.Millisecond}
	deadline := time.Now().Add(5 * time.Second)
	var lastErr error
	for time.Now().Before(deadline) {
		resp, err := httpClient.Get(url)
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return
			}
			lastErr = err
		} else {
			lastErr = err
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("http endpoint %s not ready: %v\nserver logs:\n%s", url, lastErr, logs.String())
}

func runRegistryctl(t *testing.T, ctlPath, sockPath string, args []string, stdin []byte) (string, string, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, ctlPath, args...)
	cmd.Env = []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + os.Getenv("HOME"),
		"AGENT_REGISTRY_SOCKET=" + sockPath,
	}
	cmd.Stdin = bytes.NewReader(stdin)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	return stdout.String(), stderr.String(), err
}

func TestRegistryLifecycleAndCLI(t *testing.T) {
	registryBin := requireBinary(t, "registry")
	ctlBin := requireBinary(t, "registryctl")

	sockPath := filepath.Join(t.TempDir(), "sock", "registry.sock")
	httpAddr := freeTCPAddr(t)
	cmd, logs := startBinary(t, registryBin, sockPath, httpAddr, "", "other,example,example")

	waitForSocket(t, sockPath, logs)
	waitForHTTP(t, "http://"+httpAddr+"/healthz", logs)

	// 1. ListModels via registryctl (sorted, deduplicated)
	stdout, stderr, err := runRegistryctl(t, ctlBin, sockPath, []string{"ListModels"}, []byte(`{}`))
	if err != nil {
		t.Fatalf("registryctl ListModels failed: %v (stderr=%s)", err, stderr)
	}
	var modelsResp struct {
		Models []string `json:"models"`
	}
	if err := json.Unmarshal([]byte(stdout), &modelsResp); err != nil {
		t.Fatalf("unmarshal ListModels output %q: %v", stdout, err)
	}
	if !slices.Equal(modelsResp.Models, []string{"example", "other"}) {
		t.Fatalf("expected models [example other], got %v", modelsResp.Models)
	}

	// 2. CreateAgent
	createReq := `{
		"agent_id": "ops",
		"config": {
			"model": "example",
			"system_prompt": "Check health",
			"temperature": 0,
			"seed": 42,
			"access": [{"server": "workspace", "tools": ["read_get_service_health"]}]
		}
	}`
	stdout, stderr, err = runRegistryctl(t, ctlBin, sockPath, []string{"CreateAgent"}, []byte(createReq))
	if err != nil {
		t.Fatalf("registryctl CreateAgent failed: %v (stderr=%s)", err, stderr)
	}
	var rev struct {
		AgentID string `json:"agent_id"`
		Version uint32 `json:"version"`
		Status  string `json:"status"`
	}
	if err := json.Unmarshal([]byte(stdout), &rev); err != nil {
		t.Fatalf("unmarshal CreateAgent output %q: %v", stdout, err)
	}
	if rev.AgentID != "ops" || rev.Version != 1 || rev.Status != "DRAFT" {
		t.Fatalf("unexpected CreateAgent response: %+v", rev)
	}

	// 3. PublishAgent
	stdout, stderr, err = runRegistryctl(t, ctlBin, sockPath, []string{"PublishAgent"}, []byte(`{"agent_id":"ops","version":1}`))
	if err != nil {
		t.Fatalf("registryctl PublishAgent failed: %v (stderr=%s)", err, stderr)
	}
	if err := json.Unmarshal([]byte(stdout), &rev); err != nil {
		t.Fatalf("unmarshal PublishAgent output %q: %v", stdout, err)
	}
	if rev.Version != 1 || rev.Status != "PUBLISHED" {
		t.Fatalf("unexpected PublishAgent response: %+v", rev)
	}

	// 4. SelectConfig
	stdout, stderr, err = runRegistryctl(t, ctlBin, sockPath, []string{"SelectConfig"}, []byte(`{"system":"billing","agent_id":"ops","version":1}`))
	if err != nil {
		t.Fatalf("registryctl SelectConfig failed: %v (stderr=%s)", err, stderr)
	}
	if err := json.Unmarshal([]byte(stdout), &rev); err != nil {
		t.Fatalf("unmarshal SelectConfig output %q: %v", stdout, err)
	}
	if rev.AgentID != "ops" || rev.Version != 1 {
		t.Fatalf("unexpected SelectConfig response: %+v", rev)
	}

	// 5. UpdateAgent
	updateReq := `{"agent_id":"ops","expected_version":1,"config":{"temperature":0.2,"max_completion_tokens":1500}}`
	stdout, stderr, err = runRegistryctl(t, ctlBin, sockPath, []string{"UpdateAgent"}, []byte(updateReq))
	if err != nil {
		t.Fatalf("registryctl UpdateAgent failed: %v (stderr=%s)", err, stderr)
	}
	if err := json.Unmarshal([]byte(stdout), &rev); err != nil {
		t.Fatalf("unmarshal UpdateAgent output %q: %v", stdout, err)
	}
	if rev.Version != 2 || rev.Status != "DRAFT" {
		t.Fatalf("unexpected UpdateAgent response: %+v", rev)
	}

	// 6. ResolveAgent (agent_id and system both remain on published v1)
	for _, payload := range []string{`{"agent_id":"ops"}`, `{"system":"billing"}`} {
		stdout, stderr, err = runRegistryctl(t, ctlBin, sockPath, []string{"ResolveAgent"}, []byte(payload))
		if err != nil {
			t.Fatalf("registryctl ResolveAgent(%s) failed: %v (stderr=%s)", payload, err, stderr)
		}
		if err := json.Unmarshal([]byte(stdout), &rev); err != nil {
			t.Fatalf("unmarshal ResolveAgent output %q: %v", stdout, err)
		}
		if rev.AgentID != "ops" || rev.Version != 1 || rev.Status != "PUBLISHED" {
			t.Fatalf("unexpected ResolveAgent(%s) response: %+v", payload, rev)
		}
	}

	// 7. Error handling in registryctl
	if _, _, err := runRegistryctl(t, ctlBin, sockPath, []string{"NoSuchMethod"}, []byte(`{}`)); err == nil {
		t.Fatal("expected non-zero exit for unknown method")
	}
	if _, _, err := runRegistryctl(t, ctlBin, sockPath, nil, []byte(`{}`)); err == nil {
		t.Fatal("expected non-zero exit for missing method arg")
	}
	oversized := append([]byte(`{"agent_id":"x","config":{"system_prompt":"`), bytes.Repeat([]byte("a"), 131072+10)...)
	oversized = append(oversized, []byte(`"}}`)...)
	if _, stderr, err := runRegistryctl(t, ctlBin, sockPath, []string{"CreateAgent"}, oversized); err == nil {
		t.Fatal("expected non-zero exit for oversized stdin (>128 KiB)")
	} else if !strings.Contains(stderr, "131072") {
		t.Fatalf("expected oversized error mentioning 131072, got stderr=%q", stderr)
	}

	// gRPC error formats cleanly as CODE: message
	_, stderr, err = runRegistryctl(t, ctlBin, sockPath, []string{"CreateAgent"}, []byte(createReq))
	if err == nil {
		t.Fatal("expected non-zero exit for duplicate CreateAgent")
	}
	if !strings.Contains(stderr, "AlreadyExists: ") {
		t.Fatalf("expected clean 'AlreadyExists: message' error in stderr, got %q", stderr)
	}

	// 8. HTTP endpoints verification
	httpClient := &http.Client{Timeout: 3 * time.Second}
	checkGET := func(path string) (int, []byte) {
		t.Helper()
		req, err := http.NewRequest(http.MethodGet, "http://"+httpAddr+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+testReader)
		resp, err := httpClient.Do(req)
		if err != nil {
			t.Fatalf("GET %s: %v", path, err)
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatalf("read body %s: %v", path, err)
		}
		return resp.StatusCode, body
	}

	code, body := checkGET("/healthz")
	if code != http.StatusOK || !strings.Contains(string(body), `"ok"`) {
		t.Fatalf("GET /healthz: status=%d body=%s", code, body)
	}
	code, body = checkGET("/readyz")
	if code != http.StatusOK || !strings.Contains(string(body), `"ready"`) {
		t.Fatalf("GET /readyz: status=%d body=%s", code, body)
	}
	code, body = checkGET("/v1/agents")
	if code != http.StatusOK || !strings.Contains(string(body), `"ops"`) {
		t.Fatalf("GET /v1/agents: status=%d body=%s", code, body)
	}
	code, body = checkGET("/v1/resolve?agent_id=ops")
	if code != http.StatusOK || !strings.Contains(string(body), `"ops"`) {
		t.Fatalf("GET /v1/resolve?agent_id=ops: status=%d body=%s", code, body)
	}
	code, body = checkGET("/v1/resolve?system=billing")
	if code != http.StatusOK || !strings.Contains(string(body), `"ops"`) {
		t.Fatalf("GET /v1/resolve?system=billing: status=%d body=%s", code, body)
	}

	code, body = checkGET("/v1/agents/ops/compare?from_version=1&to_version=2")
	if code != http.StatusOK || !bytes.Contains(body, []byte(`"temperature"`)) || !bytes.Contains(body, []byte(`"max_completion_tokens"`)) {
		t.Fatalf("compare versions: status=%d body=%s", code, body)
	}
	clone, err := http.NewRequest(http.MethodPost, "http://"+httpAddr+"/v1/agents/ops/versions/1:clone", strings.NewReader(`{"target_agent_id":"copy"}`))
	if err != nil {
		t.Fatal(err)
	}
	clone.Header.Set("Content-Type", "application/json")
	clone.Header.Set("Authorization", "Bearer "+testAdmin)
	response, err := httpClient.Do(clone)
	if err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(response.Body)
	_ = response.Body.Close()
	if err != nil || response.StatusCode != http.StatusOK || !bytes.Contains(data, []byte(`"copy"`)) || !bytes.Contains(data, []byte(`"DRAFT"`)) || bytes.Contains(data, []byte("workspace")) {
		t.Fatalf("clone: status=%d body=%s err=%v", response.StatusCode, data, err)
	}

	// Oversized HTTP body rejection (413 or 400)
	req, err := http.NewRequest(http.MethodPost, "http://"+httpAddr+"/v1/agents", bytes.NewReader(oversized))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+testAdmin)
	resp, err := httpClient.Do(req)
	if err != nil {
		t.Fatalf("POST oversized /v1/agents: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusRequestEntityTooLarge && resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 413 or 400 for oversized HTTP body, got %d", resp.StatusCode)
	}

	// 9. Graceful shutdown on SIGTERM removes Unix socket
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatalf("SIGTERM: %v", err)
	}
	if err := cmd.Wait(); err != nil {
		t.Fatalf("expected clean exit on SIGTERM, got %v\nlogs:\n%s", err, logs.String())
	}
	if _, err := os.Stat(sockPath); !os.IsNotExist(err) {
		t.Fatalf("expected socket %s to be removed after SIGTERM, stat err=%v", sockPath, err)
	}
}

func TestServerAliasServesResolveAgent(t *testing.T) {
	serverBin := requireBinary(t, "server")
	sockPath := filepath.Join(t.TempDir(), "sock", "server.sock")
	cmd, logs := startBinary(t, serverBin, sockPath, "", "", "example")

	client := waitForSocket(t, sockPath, logs)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	if _, err := client.CreateAgent(ctx, &api.CreateRequest{
		AgentId: "alias-ops",
		Config:  &api.Configuration{Model: "example", SystemPrompt: "Alias check"},
	}); err != nil {
		t.Fatalf("CreateAgent via bin/server: %v", err)
	}
	if _, err := client.PublishAgent(ctx, &api.VersionRequest{AgentId: "alias-ops", Version: 1}); err != nil {
		t.Fatalf("PublishAgent via bin/server: %v", err)
	}

	resolved, err := client.ResolveAgent(ctx, &api.ResolveRequest{
		Selector: &api.ResolveRequest_AgentId{AgentId: "alias-ops"},
	})
	if err != nil {
		t.Fatalf("ResolveAgent via bin/server: %v", err)
	}
	if resolved.AgentId != "alias-ops" || resolved.Version != 1 || resolved.Status != api.Revision_PUBLISHED {
		t.Fatalf("unexpected resolved revision: %v", resolved)
	}

	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatalf("SIGTERM bin/server: %v", err)
	}
	if err := cmd.Wait(); err != nil {
		t.Fatalf("expected clean exit from bin/server on SIGTERM, got %v\nlogs:\n%s", err, logs.String())
	}
	if _, err := os.Stat(sockPath); !os.IsNotExist(err) {
		t.Fatalf("expected socket %s to be removed after SIGTERM, stat err=%v", sockPath, err)
	}
}

func TestNetworkPermissions(t *testing.T) {
	sockPath := filepath.Join(t.TempDir(), "sock", "registry.sock")
	httpAddr, grpcAddr := freeTCPAddr(t), freeTCPAddr(t)
	for grpcAddr == httpAddr {
		grpcAddr = freeTCPAddr(t)
	}
	_, logs := startBinary(t, requireBinary(t, "registry"), sockPath, httpAddr, grpcAddr, "example")
	waitForSocket(t, sockPath, logs)
	waitForHTTP(t, "http://"+httpAddr+"/healthz", logs)

	client := &http.Client{Timeout: 2 * time.Second}
	for _, tc := range []struct {
		token  string
		method string
		want   int
	}{
		{"", http.MethodGet, http.StatusUnauthorized},
		{"wrong", http.MethodGet, http.StatusUnauthorized},
		{testReader, http.MethodGet, http.StatusOK},
		{testReader, http.MethodPost, http.StatusForbidden},
		{testAdmin, http.MethodPost, http.StatusOK},
	} {
		req, err := http.NewRequest(tc.method, "http://"+httpAddr+"/v1/agents", strings.NewReader(`{"agent_id":"web","config":{"model":"example","system_prompt":"hello"}}`))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		if tc.token != "" {
			req.Header.Set("Authorization", "Bearer "+tc.token)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != tc.want {
			t.Fatalf("%s /v1/agents status = %d, want %d", tc.method, resp.StatusCode, tc.want)
		}
	}

	conn, err := grpc.NewClient(grpcAddr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	rpc := api.NewAgentRegistryClient(conn)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if _, err := rpc.ListModels(ctx, &api.ModelQuery{}); status.Code(err) != codes.Unauthenticated {
		t.Fatalf("unauthenticated read: %v", err)
	}
	reader := metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+testReader)
	if _, err := rpc.ListModels(reader, &api.ModelQuery{}); err != nil {
		t.Fatalf("reader ListModels: %v", err)
	}
	publish := &api.VersionRequest{AgentId: "web", Version: 1}
	if _, err := rpc.PublishAgent(reader, publish); status.Code(err) != codes.PermissionDenied {
		t.Fatalf("reader PublishAgent: %v", err)
	}
	admin := metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+testAdmin)
	if _, err := rpc.PublishAgent(admin, publish); err != nil {
		t.Fatalf("admin PublishAgent: %v", err)
	}
}
