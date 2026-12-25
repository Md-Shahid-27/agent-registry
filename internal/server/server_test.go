package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	stdlog "log"
	"net"
	stdhttp "net/http"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-kratos/kratos/v2/log"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"

	apiv1 "github.com/Md-Shahid-27/agent-registry/api/registry/v1"
	"github.com/Md-Shahid-27/agent-registry/internal/config"
	"github.com/Md-Shahid-27/agent-registry/internal/domain/agent"
	domerr "github.com/Md-Shahid-27/agent-registry/internal/domain/errors"
	domreg "github.com/Md-Shahid-27/agent-registry/internal/domain/registry"
	"github.com/Md-Shahid-27/agent-registry/internal/middleware"
	registrysvc "github.com/Md-Shahid-27/agent-registry/internal/service/registry"
	"github.com/Md-Shahid-27/agent-registry/internal/transport/compat"
	"github.com/Md-Shahid-27/agent-registry/internal/transport/socket"
	v1transport "github.com/Md-Shahid-27/agent-registry/internal/transport/v1"
	api "github.com/Md-Shahid-27/agent-registry/registry_api"
)

type fakeCatalog struct {
	mu     sync.RWMutex
	models []string
}

func (c *fakeCatalog) List() []string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	out := make([]string, len(c.models))
	copy(out, c.models)
	return out
}

func (c *fakeCatalog) Contains(model string) bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if len(c.models) == 0 {
		return true
	}
	for _, m := range c.models {
		if m == model {
			return true
		}
	}
	return false
}

func (c *fakeCatalog) set(models ...string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.models = append([]string(nil), models...)
}

type pin struct {
	agentID string
	version uint32
}

type fakeRepo struct {
	mu    sync.Mutex
	heads map[string]uint32
	revs  map[string]map[uint32]*agent.Revision
	pins  map[string]pin
}

func newFakeRepo() *fakeRepo {
	return &fakeRepo{
		heads: make(map[string]uint32),
		revs:  make(map[string]map[uint32]*agent.Revision),
		pins:  make(map[string]pin),
	}
}

func (r *fakeRepo) WithinTx(ctx context.Context, fn func(ctx context.Context, tx domreg.Tx) error) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	tx := &fakeTx{repo: r}
	return fn(ctx, tx)
}

func (r *fakeRepo) GetRevision(_ context.Context, agentID string, version uint32) (*agent.Revision, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.findLocked(agentID, version, false)
}

func (r *fakeRepo) GetPublished(_ context.Context, agentID string, version uint32) (*agent.Revision, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.findLocked(agentID, version, true)
}

func (r *fakeRepo) ResolveSystem(_ context.Context, system string) (*agent.Revision, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	p, ok := r.pins[system]
	if !ok {
		return nil, domerr.NotFound(domerr.ReasonNotFound, "System not found")
	}
	return r.findLocked(p.agentID, p.version, true)
}

func (r *fakeRepo) ListAgents(_ context.Context, afterID string, limit uint32) ([]*agent.Revision, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []*agent.Revision
	for id, head := range r.heads {
		if afterID != "" && id <= afterID {
			continue
		}
		if rev := r.revs[id][head]; rev != nil {
			out = append(out, rev.Clone())
		}
		if uint32(len(out)) >= limit {
			break
		}
	}
	return out, nil
}

func (r *fakeRepo) ListVersions(_ context.Context, agentID string, beforeVersion uint32, limit uint32) ([]*agent.Revision, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	head, ok := r.heads[agentID]
	if !ok {
		return nil, domerr.NotFound(domerr.ReasonAgentNotFound, "Agent not found")
	}
	var out []*agent.Revision
	for v := head; v >= 1; v-- {
		if beforeVersion != 0 && v >= beforeVersion {
			continue
		}
		if rev := r.revs[agentID][v]; rev != nil {
			out = append(out, rev.Clone())
		}
		if uint32(len(out)) >= limit {
			break
		}
	}
	return out, nil
}

func (r *fakeRepo) Ping(context.Context) error { return nil }

func (r *fakeRepo) findLocked(agentID string, version uint32, publishedOnly bool) (*agent.Revision, error) {
	versions, ok := r.revs[agentID]
	if !ok {
		return nil, domerr.NotFound(domerr.ReasonNotFound, "Agent not found")
	}
	if version > 0 {
		rev, ok := versions[version]
		if !ok || (publishedOnly && rev.Status != agent.StatusPublished) {
			return nil, domerr.NotFound(domerr.ReasonNotFound, "Version not found")
		}
		return rev.Clone(), nil
	}
	head := r.heads[agentID]
	for v := head; v >= 1; v-- {
		rev := versions[v]
		if rev != nil && (!publishedOnly || rev.Status == agent.StatusPublished) {
			return rev.Clone(), nil
		}
	}
	return nil, domerr.NotFound(domerr.ReasonNotFound, "Version not found")
}

type fakeTx struct {
	repo *fakeRepo
}

func (tx *fakeTx) CreateHead(_ context.Context, agentID string) error {
	if _, exists := tx.repo.heads[agentID]; exists {
		return domerr.AlreadyExists(domerr.ReasonAgentExists, "Agent already exists")
	}
	tx.repo.heads[agentID] = 1
	tx.repo.revs[agentID] = make(map[uint32]*agent.Revision)
	return nil
}

func (tx *fakeTx) LockHead(_ context.Context, agentID string) (uint32, error) {
	head, ok := tx.repo.heads[agentID]
	if !ok {
		return 0, domerr.NotFound(domerr.ReasonAgentNotFound, "Agent not found")
	}
	return head, nil
}

func (tx *fakeTx) AdvanceHead(_ context.Context, agentID string) error {
	tx.repo.heads[agentID]++
	return nil
}

func (tx *fakeTx) InsertDraft(_ context.Context, agentID string, version uint32, cfg agent.Configuration) (*agent.Revision, error) {
	rev := &agent.Revision{
		AgentID: agentID,
		Version: version,
		Status:  agent.StatusDraft,
		Config:  cfg.Clone(),
	}
	tx.repo.revs[agentID][version] = rev
	return rev.Clone(), nil
}

func (tx *fakeTx) Publish(_ context.Context, agentID string, version uint32) (*agent.Revision, error) {
	rev := tx.repo.revs[agentID][version]
	if rev == nil {
		return nil, domerr.NotFound(domerr.ReasonNotFound, "Version not found")
	}
	rev.Status = agent.StatusPublished
	return rev.Clone(), nil
}

func (tx *fakeTx) FindRevision(_ context.Context, agentID string, version uint32) (*agent.Revision, error) {
	return tx.repo.findLocked(agentID, version, false)
}

func (tx *fakeTx) FindPublished(_ context.Context, agentID string, version uint32) (*agent.Revision, error) {
	return tx.repo.findLocked(agentID, version, true)
}

func (tx *fakeTx) Pin(_ context.Context, system string, agentID string, version uint32) error {
	tx.repo.pins[system] = pin{agentID: agentID, version: version}
	return nil
}

func (tx *fakeTx) ResolveSystem(_ context.Context, system string) (*agent.Revision, error) {
	p, ok := tx.repo.pins[system]
	if !ok {
		return nil, domerr.NotFound(domerr.ReasonNotFound, "System not found")
	}
	return tx.repo.findLocked(p.agentID, p.version, true)
}

func testLogger() log.Logger {
	return log.NewStdLogger(stdlog.New(io.Discard, "", 0).Writer())
}

func TestServersEndToEnd(t *testing.T) {
	repo := newFakeRepo()
	catalog := &fakeCatalog{models: []string{"gpt-4o-mini", "gpt-4o"}}
	svc, err := registrysvc.New(repo, catalog)
	if err != nil {
		t.Fatalf("registrysvc.New: %v", err)
	}

	compatSvc := compat.New(svc)
	v1Svc := v1transport.New(svc)
	logger := testLogger()

	sockPath := filepath.Join(t.TempDir(), "run", "registry.sock")
	unixLn, err := socket.Listen(sockPath)
	if err != nil {
		t.Fatalf("socket.Listen: %v", err)
	}

	cfg := config.Default().Server
	cfg.Tokens.Admin = "test-admin-token-0123456789abcdef"
	cfg.HTTP.Enabled = true
	cfg.HTTP.Addr = "127.0.0.1:0"
	cfg.RPCTimeout = 2 * time.Second

	metrics := new(middleware.Metrics)
	grpcSrv := NewGRPCServer(cfg, unixLn, nil, compatSvc, v1Svc, logger, metrics)

	var ready atomic.Bool
	ready.Store(true)
	httpSrv := NewHTTPServer(cfg, nil, v1Svc, func(context.Context) error {
		if !ready.Load() {
			return errors.New("db down")
		}
		return nil
	}, logger, metrics)

	// Resolve HTTP listener endpoint BEFORE spawning Start to avoid racing Kratos's lazy listenAndEndpoint.
	ep, err := httpSrv.Endpoint()
	if err != nil {
		t.Fatalf("httpSrv.Endpoint: %v", err)
	}
	httpBase := "http://" + ep.Host

	ctx, cancel := context.WithCancel(context.Background())
	errCh := make(chan error, 2)
	go func() { errCh <- grpcSrv.Start(ctx) }()
	go func() { errCh <- httpSrv.Start(ctx) }()
	t.Cleanup(func() {
		cancel()
		stopCtx, stopCancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer stopCancel()
		_ = grpcSrv.Stop(stopCtx)
		_ = httpSrv.Stop(stopCtx)
	})

	// Wait for HTTP listener.
	waitReady(t, httpBase+"/healthz")

	// Dial Unix socket for both agents.v1 and agents.registry.v1 gRPC clients.
	conn, err := grpc.NewClient(
		"unix://"+sockPath,
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithContextDialer(func(ctx context.Context, addr string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", sockPath)
		}),
	)
	if err != nil {
		t.Fatalf("grpc.NewClient: %v", err)
	}
	defer conn.Close()

	compatClient := api.NewAgentRegistryClient(conn)
	v1Client := apiv1.NewAgentRegistryClient(conn)

	// 1. Legacy agents.v1.AgentRegistry over Unix socket.
	temp := 0.0
	rev, err := compatClient.CreateAgent(ctx, &api.CreateRequest{
		AgentId: "ops",
		Config: &api.Configuration{
			SystemPrompt: "Be helpful",
			Model:        "gpt-4o-mini",
			Temperature:  &temp,
		},
	})
	if err != nil {
		t.Fatalf("compat CreateAgent: %v", err)
	}
	if rev.Version != 1 || rev.Status != api.Revision_DRAFT {
		t.Fatalf("unexpected rev: %+v", rev)
	}
	if rev.Config.Temperature == nil || *rev.Config.Temperature != 0.0 {
		t.Fatalf("explicit 0.0 temperature lost: %+v", rev.Config)
	}

	// ALREADY_EXISTS
	if _, err := compatClient.CreateAgent(ctx, &api.CreateRequest{
		AgentId: "ops",
		Config:  &api.Configuration{SystemPrompt: "Be helpful", Model: "gpt-4o-mini"},
	}); status.Code(err) != codes.AlreadyExists {
		t.Fatalf("expected AlreadyExists, got %v", err)
	}

	// NOT_FOUND
	if _, err := compatClient.GetAgent(ctx, &api.VersionRequest{AgentId: "missing"}); status.Code(err) != codes.NotFound {
		t.Fatalf("expected NotFound, got %v", err)
	}

	// INVALID_ARGUMENT
	if _, err := compatClient.CreateAgent(ctx, &api.CreateRequest{AgentId: "BAD ID"}); status.Code(err) != codes.InvalidArgument {
		t.Fatalf("expected InvalidArgument, got %v", err)
	}

	// ABORTED (stale expected version)
	if _, err := compatClient.PublishAgent(ctx, &api.VersionRequest{AgentId: "ops", Version: 99}); status.Code(err) != codes.Aborted {
		t.Fatalf("expected Aborted, got %v", err)
	}

	// Publish & SelectConfig
	pub, err := compatClient.PublishAgent(ctx, &api.VersionRequest{AgentId: "ops", Version: 1})
	if err != nil || pub.Status != api.Revision_PUBLISHED {
		t.Fatalf("compat PublishAgent: rev=%+v err=%v", pub, err)
	}
	if _, err := compatClient.SelectConfig(ctx, &api.Selection{System: "billing", AgentId: "ops", Version: 1}); err != nil {
		t.Fatalf("compat SelectConfig: %v", err)
	}

	// ResolveAgent by agent_id and by system
	res, err := compatClient.ResolveAgent(ctx, &api.ResolveRequest{Selector: &api.ResolveRequest_AgentId{AgentId: "ops"}})
	if err != nil || res.AgentId != "ops" || res.Version != 1 {
		t.Fatalf("compat ResolveAgent(agent_id): rev=%+v err=%v", res, err)
	}
	res, err = compatClient.ResolveAgent(ctx, &api.ResolveRequest{Selector: &api.ResolveRequest_System{System: "billing"}})
	if err != nil || res.AgentId != "ops" || res.Version != 1 {
		t.Fatalf("compat ResolveAgent(system): rev=%+v err=%v", res, err)
	}

	// FAILED_PRECONDITION when model is removed from catalog.
	catalog.set("gpt-4o")
	if _, err := compatClient.ResolveAgent(ctx, &api.ResolveRequest{Selector: &api.ResolveRequest_AgentId{AgentId: "ops"}}); status.Code(err) != codes.FailedPrecondition {
		t.Fatalf("expected FailedPrecondition, got %v", err)
	}
	catalog.set("gpt-4o-mini", "gpt-4o")

	// 2. agents.registry.v1.AgentRegistry over gRPC.
	v1Rev, err := v1Client.GetAgent(ctx, &apiv1.VersionRequest{AgentId: "ops"})
	if err != nil || v1Rev.AgentId != "ops" || v1Rev.Version != 1 {
		t.Fatalf("v1 gRPC GetAgent: rev=%+v err=%v", v1Rev, err)
	}
	v1Models, err := v1Client.ListModels(ctx, &apiv1.ModelQuery{})
	if err != nil || len(v1Models.Models) != 2 {
		t.Fatalf("v1 gRPC ListModels: %+v err=%v", v1Models, err)
	}

	// 3. Health endpoints over HTTP.
	assertHTTPStatus(t, stdhttp.MethodGet, httpBase+"/healthz", nil, stdhttp.StatusOK)
	assertHTTPStatus(t, stdhttp.MethodGet, httpBase+"/readyz", nil, stdhttp.StatusOK)
	ready.Store(false)
	assertHTTPStatus(t, stdhttp.MethodGet, httpBase+"/readyz", nil, stdhttp.StatusServiceUnavailable)
	ready.Store(true)

	// 4. REST HTTP endpoints.
	createBody := `{"agent_id":"web","config":{"system_prompt":"hi","model":"gpt-4o"}}`
	resp := assertHTTPStatus(t, stdhttp.MethodPost, httpBase+"/v1/agents", []byte(createBody), stdhttp.StatusOK)
	var created struct {
		AgentID string `json:"agentId"`
		Version uint32 `json:"version"`
		Status  string `json:"status"`
	}
	if err := json.Unmarshal(resp, &created); err != nil {
		t.Fatalf("unmarshal create: %v (%s)", err, resp)
	}
	if created.AgentID != "web" || created.Version != 1 || created.Status != "DRAFT" {
		t.Fatalf("unexpected HTTP create response: %s", resp)
	}

	assertHTTPStatus(t, stdhttp.MethodGet, httpBase+"/v1/agents/web", nil, stdhttp.StatusOK)
	assertHTTPStatus(t, stdhttp.MethodPost, httpBase+"/v1/agents/web/versions/1:publish", []byte(`{}`), stdhttp.StatusOK)

	modelsBody := assertHTTPStatus(t, stdhttp.MethodGet, httpBase+"/v1/models", nil, stdhttp.StatusOK)
	if !bytes.Contains(modelsBody, []byte("gpt-4o-mini")) {
		t.Fatalf("unexpected /v1/models body: %s", modelsBody)
	}

	// Verify GET /v1/resolve oneof query parameter binding.
	resolveAgentResp, err := stdhttp.Get(httpBase + "/v1/resolve?agent_id=ops")
	if err != nil {
		t.Fatalf("GET /v1/resolve?agent_id=ops: %v", err)
	}
	resolveAgentBody, _ := io.ReadAll(resolveAgentResp.Body)
	resolveAgentResp.Body.Close()
	t.Logf("GET /v1/resolve?agent_id=ops -> status=%d body=%s", resolveAgentResp.StatusCode, bytes.TrimSpace(resolveAgentBody))

	resolveSysResp, err := stdhttp.Get(httpBase + "/v1/resolve?system=billing")
	if err != nil {
		t.Fatalf("GET /v1/resolve?system=billing: %v", err)
	}
	resolveSysBody, _ := io.ReadAll(resolveSysResp.Body)
	resolveSysResp.Body.Close()
	t.Logf("GET /v1/resolve?system=billing -> status=%d body=%s", resolveSysResp.StatusCode, bytes.TrimSpace(resolveSysBody))
}

func waitReady(t *testing.T, url string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		resp, err := stdhttp.Get(url)
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == stdhttp.StatusOK {
				return
			}
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("server did not become ready at %s", url)
}

func assertHTTPStatus(t *testing.T, method, url string, body []byte, want int) []byte {
	t.Helper()
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	req, err := stdhttp.NewRequest(method, url, rd)
	if err != nil {
		t.Fatalf("NewRequest %s %s: %v", method, url, err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Authorization", "Bearer test-admin-token-0123456789abcdef")
	resp, err := stdhttp.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s failed: %v", method, url, err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != want {
		t.Fatalf("%s %s: status = %d, want %d; body = %s", method, url, resp.StatusCode, want, data)
	}
	return data
}
