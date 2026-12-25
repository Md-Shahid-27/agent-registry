package v1

import (
	"context"
	"errors"
	"testing"

	kerrors "github.com/go-kratos/kratos/v2/errors"
	"google.golang.org/protobuf/encoding/protowire"

	apiv1 "github.com/Md-Shahid-27/agent-registry/api/registry/v1"
	"github.com/Md-Shahid-27/agent-registry/internal/domain/agent"
	domerr "github.com/Md-Shahid-27/agent-registry/internal/domain/errors"
	registrysvc "github.com/Md-Shahid-27/agent-registry/internal/service/registry"
)

func TestConfigToDomainPreservesOptionalZeroAndDropsUnknownFields(t *testing.T) {
	zeroF := 0.0
	zeroI := int32(0)
	src := &apiv1.Configuration{
		SystemPrompt: "prompt",
		Model:        "gpt-4o",
		Temperature:  &zeroF,
		Seed:         &zeroI,
		Access: []*apiv1.ToolAccess{
			{Server: "db", Tools: []string{"query"}},
		},
	}

	var unknown []byte
	unknown = protowire.AppendTag(unknown, 999, protowire.VarintType)
	unknown = protowire.AppendVarint(unknown, 7)
	src.ProtoReflect().SetUnknown(unknown)

	cfg, present := configToDomain(src)
	if cfg.Temperature == nil || *cfg.Temperature != 0.0 {
		t.Fatalf("expected explicit 0.0 temperature, got %v", cfg.Temperature)
	}
	if cfg.Seed == nil || *cfg.Seed != 0 {
		t.Fatalf("expected explicit 0 seed, got %v", cfg.Seed)
	}
	if !present[agent.FieldTemperature] || !present[agent.FieldSeed] || !present[agent.FieldAccess] {
		t.Fatalf("unexpected present map: %v", present)
	}
	if len(present) != 5 {
		t.Fatalf("expected 5 present fields, got %v", present)
	}

	src.Access[0].Tools[0] = "changed"
	if cfg.Access[0].Tools[0] != "query" {
		t.Fatal("domain slice aliased proto slice")
	}

	rt := configToProto(cfg)
	if rt.Temperature == nil || *rt.Temperature != 0.0 || rt.Seed == nil || *rt.Seed != 0 {
		t.Fatal("round-trip lost explicit zero optional fields")
	}
	if rt.TopP != nil {
		t.Fatal("round-trip fabricated top_p")
	}
	if len(rt.ProtoReflect().GetUnknown()) != 0 {
		t.Fatal("round-trip leaked unknown fields")
	}
}

func TestResolveRequestToInputPreservesEmptyOneof(t *testing.T) {
	if got := resolveRequestToInput(&apiv1.ResolveRequest{Selector: &apiv1.ResolveRequest_AgentId{AgentId: ""}}); got.Selector != registrysvc.SelectorAgentID {
		t.Fatalf("got %v, want SelectorAgentID", got.Selector)
	}
	if got := resolveRequestToInput(&apiv1.ResolveRequest{Selector: &apiv1.ResolveRequest_System{System: ""}}); got.Selector != registrysvc.SelectorSystem {
		t.Fatalf("got %v, want SelectorSystem", got.Selector)
	}
	if got := resolveRequestToInput(&apiv1.ResolveRequest{}); got.Selector != registrysvc.SelectorUnspecified {
		t.Fatalf("got %v, want SelectorUnspecified", got.Selector)
	}
}

func TestToKratosErrorMappings(t *testing.T) {
	cases := []struct {
		name       string
		err        error
		wantCode   int32
		wantReason apiv1.ErrorReason
		wantMsg    string
	}{
		{name: "invalid_agent_id", err: domerr.InvalidArgument(domerr.ReasonInvalidAgentID, "bad %s id"), wantCode: 400, wantReason: apiv1.ErrorReason_INVALID_AGENT_ID, wantMsg: "bad %s id"},
		{name: "invalid_system", err: domerr.InvalidArgument(domerr.ReasonInvalidSystemName, "bad sys"), wantCode: 400, wantReason: apiv1.ErrorReason_INVALID_SYSTEM_NAME},
		{name: "config_invalid", err: domerr.InvalidArgument(domerr.ReasonConfigInvalid, "bad cfg"), wantCode: 400, wantReason: apiv1.ErrorReason_CONFIG_INVALID},
		{name: "model_unavailable", err: domerr.InvalidArgument(domerr.ReasonModelUnavailable, "no model"), wantCode: 400, wantReason: apiv1.ErrorReason_MODEL_UNAVAILABLE},
		{name: "agent_not_found", err: domerr.NotFound(domerr.ReasonAgentNotFound, "missing"), wantCode: 404, wantReason: apiv1.ErrorReason_AGENT_NOT_FOUND},
		{name: "version_not_found", err: domerr.NotFound(domerr.ReasonNotFound, "missing ver"), wantCode: 404, wantReason: apiv1.ErrorReason_VERSION_NOT_FOUND},
		{name: "agent_exists", err: domerr.AlreadyExists(domerr.ReasonAgentExists, "dup"), wantCode: 409, wantReason: apiv1.ErrorReason_AGENT_EXISTS},
		{name: "stale_version", err: domerr.Aborted(domerr.ReasonStaleVersion, "stale"), wantCode: 409, wantReason: apiv1.ErrorReason_STALE_VERSION},
		{name: "failed_precondition", err: domerr.FailedPrecondition(domerr.ReasonFailedPrecondition, "policy"), wantCode: 412, wantReason: apiv1.ErrorReason_FAILED_PRECONDITION},
		{name: "version_limit", err: domerr.ResourceExhausted(domerr.ReasonVersionLimit, "limit"), wantCode: 429, wantReason: apiv1.ErrorReason_VERSION_LIMIT},
		{name: "data_corrupt", err: domerr.Wrap(domerr.CodeDataLoss, domerr.ReasonDataCorrupt, "secret", errors.New("corrupt")), wantCode: 500, wantReason: apiv1.ErrorReason_DATA_CORRUPT, wantMsg: defaultDataLossMessage},
		{name: "storage_unavailable", err: domerr.Wrap(domerr.CodeUnavailable, domerr.ReasonStorageUnavailable, "secret dsn", errors.New("down")), wantCode: 503, wantReason: apiv1.ErrorReason_STORAGE_UNAVAILABLE, wantMsg: defaultUnavailableMessage},
		{name: "internal", err: domerr.Wrap(domerr.CodeInternal, domerr.ReasonInternal, "panic", errors.New("boom")), wantCode: 500, wantReason: apiv1.ErrorReason_INTERNAL_ERROR, wantMsg: defaultInternalMessage},
		{name: "unknown", err: errors.New("raw error"), wantCode: 500, wantReason: apiv1.ErrorReason_INTERNAL_ERROR, wantMsg: defaultInternalMessage},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ke := kerrors.FromError(ToKratosError(tc.err))
			if ke.Code != tc.wantCode {
				t.Fatalf("code = %d, want %d", ke.Code, tc.wantCode)
			}
			if ke.Reason != tc.wantReason.String() {
				t.Fatalf("reason = %q, want %q", ke.Reason, tc.wantReason.String())
			}
			if tc.wantMsg != "" && ke.Message != tc.wantMsg {
				t.Fatalf("message = %q, want %q", ke.Message, tc.wantMsg)
			}
		})
	}

	if ToKratosError(nil) != nil {
		t.Fatal("expected nil for nil error")
	}
	if ke := kerrors.FromError(ToKratosError(context.DeadlineExceeded)); ke.Code != 504 {
		t.Fatalf("expected 504 for deadline exceeded, got %d", ke.Code)
	}
}

func TestNilRequestGuards(t *testing.T) {
	s := New(nil)
	ctx := context.Background()

	assertInvalid := func(name string, err error) {
		t.Helper()
		if !apiv1.IsInvalidArgument(err) {
			t.Fatalf("%s: expected INVALID_ARGUMENT, got %v", name, err)
		}
	}

	_, err := s.CreateAgent(ctx, nil)
	assertInvalid("CreateAgent", err)
	_, err = s.DraftAgent(ctx, nil)
	assertInvalid("DraftAgent", err)
	_, err = s.UpdateAgent(ctx, nil)
	assertInvalid("UpdateAgent", err)
	_, err = s.RestoreVersion(ctx, nil)
	assertInvalid("RestoreVersion", err)
	_, err = s.PublishAgent(ctx, nil)
	assertInvalid("PublishAgent", err)
	_, err = s.GetAgent(ctx, nil)
	assertInvalid("GetAgent", err)
	_, err = s.ListAgents(ctx, nil)
	assertInvalid("ListAgents", err)
	_, err = s.ListVersions(ctx, nil)
	assertInvalid("ListVersions", err)
	_, err = s.ListModels(ctx, nil)
	assertInvalid("ListModels", err)
	_, err = s.SelectConfig(ctx, nil)
	assertInvalid("SelectConfig", err)
	_, err = s.ResolveAgent(ctx, nil)
	assertInvalid("ResolveAgent", err)
}
