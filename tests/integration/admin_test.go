package integration_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	v1 "github.com/Md-Shahid-27/agent-registry/api/registry/v1"
	compat "github.com/Md-Shahid-27/agent-registry/registry_api"
)

func TestAdminLifecycle(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "run", "registry.sock")
	addr, tcp := freeTCPAddr(t), freeTCPAddr(t)
	for addr == tcp {
		tcp = freeTCPAddr(t)
	}
	_, logs := startBinary(t, requireBinary(t, "registry"), sock, addr, tcp, "example")
	waitForHTTP(t, "http://"+addr+"/healthz", logs)
	conn, err := grpc.NewClient(tcp, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	reader := metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+testReader)
	admin := metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+testAdmin)
	api := v1.NewAgentRegistryClient(conn)
	runtime := compat.NewAgentRegistryClient(conn)
	httpCall := func(method, path, token, body string, want int) string {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, method, "http://"+addr+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		req.Header.Set("Content-Type", "application/json")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		data, err := io.ReadAll(res.Body)
		if err != nil || res.StatusCode != want {
			t.Fatalf("%s status=%d body=%s err=%v", path, res.StatusCode, data, err)
		}
		return string(data)
	}
	httpCall("POST", "/v1/agents", testAdmin, `{"agent_id":"ops","config":{"system_prompt":"private prompt","model":"example","provider":"local","max_tool_calls":0,"disable_sandbox":true}}`, 200)
	if _, err := api.PublishAgent(admin, &v1.VersionRequest{AgentId: "ops", Version: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := api.SelectConfig(admin, &v1.Selection{System: "billing", AgentId: "ops", Version: 1}); err != nil {
		t.Fatal(err)
	}
	sel := &compat.ResolveRequest{Selector: &compat.ResolveRequest_System{System: "billing"}}
	rev, err := runtime.ResolveAgent(reader, sel)
	if err != nil || rev.Config.Provider != "local" || !rev.Config.DisableSandbox || rev.Config.MaxToolCalls == nil || *rev.Config.MaxToolCalls != 0 {
		t.Fatalf("runtime policy: %v %v", rev, err)
	}
	req := &v1.ArchiveRequest{AgentId: "ops", ExpectedVersion: 1}
	if _, err := api.ArchiveAgent(reader, req); status.Code(err) != codes.PermissionDenied {
		t.Fatalf("reader archive: %v", err)
	}
	httpCall("POST", "/v1/agents/ops:archive", testAdmin, `{"expected_version":1}`, 200)
	if _, err := runtime.ResolveAgent(reader, sel); status.Code(err) != codes.NotFound {
		t.Fatalf("archived pin: %v", err)
	}
	if state, err := api.GetLifecycle(reader, &v1.AgentKey{AgentId: "ops"}); err != nil || !state.Archived {
		t.Fatalf("lifecycle: %v %v", state, err)
	}
	if _, err := api.UnarchiveAgent(admin, req); err != nil {
		t.Fatal(err)
	}
	if _, err := runtime.ResolveAgent(reader, sel); err != nil {
		t.Fatal(err)
	}
	events, err := api.ListAudit(reader, &v1.AuditRequest{AgentId: "ops", Limit: 2})
	if err != nil || len(events.Events) != 2 || events.Events[0].Action != "unarchive" || events.Events[1].Action != "archive" || events.Events[1].Actor != "admin" {
		t.Fatalf("audit: %v %v", events, err)
	}
	page := httpCall("GET", "/v1/agents/ops/audit", testReader, "", 200)
	if !json.Valid([]byte(page)) || strings.Contains(page, "private prompt") || !strings.Contains(page, "billing") {
		t.Fatal("unexpected audit data", page)
	}
	httpCall("GET", "/metrics", "", "", 401)
	if !strings.Contains(httpCall("GET", "/metrics", testReader, "", 200), "registry_rpc_completed_total ") {
		t.Fatal("missing metrics")
	}
}
