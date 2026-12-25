package compat

import (
	"context"
	"errors"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/protowire"

	"github.com/Md-Shahid-27/agent-registry/internal/domain/agent"
	domerr "github.com/Md-Shahid-27/agent-registry/internal/domain/errors"
	registrysvc "github.com/Md-Shahid-27/agent-registry/internal/service/registry"
	api "github.com/Md-Shahid-27/agent-registry/registry_api"
)

func TestConfigToDomainPreservesOptionalZeroAndDropsUnknownFields(t *testing.T) {
	zeroF := 0.0
	zeroI := int32(0)
	src := &api.Configuration{
		SystemPrompt: "hello",
		Model:        "gpt-4o-mini",
		Temperature:  &zeroF,
		Seed:         &zeroI,
		Access: []*api.ToolAccess{
			{Server: "fs", Tools: []string{"read"}},
		},
	}

	// Inject unknown field #999 to verify it is never copied or recorded in Present.
	var unknown []byte
	unknown = protowire.AppendTag(unknown, 999, protowire.VarintType)
	unknown = protowire.AppendVarint(unknown, 42)
	src.ProtoReflect().SetUnknown(unknown)

	cfg, present := configToDomain(src)
	if cfg.Temperature == nil || *cfg.Temperature != 0.0 {
		t.Fatalf("expected explicit 0.0 temperature, got %v", cfg.Temperature)
	}
	if cfg.Seed == nil || *cfg.Seed != 0 {
		t.Fatalf("expected explicit 0 seed, got %v", cfg.Seed)
	}
	if cfg.TopP != nil {
		t.Fatalf("expected nil top_p, got %v", cfg.TopP)
	}
	for _, field := range []string{
		agent.FieldSystemPrompt,
		agent.FieldModel,
		agent.FieldTemperature,
		agent.FieldSeed,
		agent.FieldAccess,
	} {
		if !present[field] {
			t.Fatalf("expected present[%q] = true", field)
		}
	}
	if present[agent.FieldTopP] {
		t.Fatal("expected unset top_p to be absent from present map")
	}
	if len(present) != 5 {
		t.Fatalf("expected exactly 5 present fields, got %v", present)
	}

	// Mutating proto slice must not mutate domain slice.
	src.Access[0].Tools[0] = "mutated"
	if cfg.Access[0].Tools[0] != "read" {
		t.Fatal("domain access slice aliased protobuf slice")
	}

	// Round-trip back to proto preserves optional zero vs nil.
	rt := configToProto(cfg)
	if rt.Temperature == nil || *rt.Temperature != 0.0 {
		t.Fatalf("round-trip lost explicit 0.0 temperature")
	}
	if rt.Seed == nil || *rt.Seed != 0 {
		t.Fatalf("round-trip lost explicit 0 seed")
	}
	if rt.TopP != nil {
		t.Fatalf("round-trip fabricated top_p")
	}
	if len(rt.ProtoReflect().GetUnknown()) != 0 {
		t.Fatal("round-trip leaked unknown fields")
	}
}

func TestResolveRequestToInputPreservesEmptyOneof(t *testing.T) {
	in := resolveRequestToInput(&api.ResolveRequest{
		Selector: &api.ResolveRequest_AgentId{AgentId: ""},
	})
	if in.Selector != registrysvc.SelectorAgentID {
		t.Fatalf("got selector %v, want SelectorAgentID", in.Selector)
	}

	in = resolveRequestToInput(&api.ResolveRequest{
		Selector: &api.ResolveRequest_System{System: ""},
	})
	if in.Selector != registrysvc.SelectorSystem {
		t.Fatalf("got selector %v, want SelectorSystem", in.Selector)
	}

	in = resolveRequestToInput(&api.ResolveRequest{})
	if in.Selector != registrysvc.SelectorUnspecified {
		t.Fatalf("got selector %v, want SelectorUnspecified", in.Selector)
	}
}

func TestToGRPCErrorMappings(t *testing.T) {
	cases := []struct {
		name     string
		err      error
		wantCode codes.Code
		wantMsg  string
	}{
		{name: "nil", err: nil, wantCode: codes.OK},
		{name: "invalid", err: domerr.InvalidArgument(domerr.ReasonInvalidAgentID, "bad id"), wantCode: codes.InvalidArgument, wantMsg: "bad id"},
		{name: "not_found", err: domerr.NotFound(domerr.ReasonAgentNotFound, "missing"), wantCode: codes.NotFound, wantMsg: "missing"},
		{name: "exists", err: domerr.AlreadyExists(domerr.ReasonAgentExists, "exists"), wantCode: codes.AlreadyExists, wantMsg: "exists"},
		{name: "aborted", err: domerr.Aborted(domerr.ReasonStaleVersion, "stale"), wantCode: codes.Aborted, wantMsg: "stale"},
		{name: "failed_precondition", err: domerr.FailedPrecondition(domerr.ReasonFailedPrecondition, "bad policy"), wantCode: codes.FailedPrecondition, wantMsg: "bad policy"},
		{name: "resource_exhausted", err: domerr.ResourceExhausted(domerr.ReasonVersionLimit, "limit"), wantCode: codes.ResourceExhausted, wantMsg: "limit"},
		{name: "data_loss", err: domerr.Wrap(domerr.CodeDataLoss, domerr.ReasonDataCorrupt, "secret sql detail", errors.New("corrupt")), wantCode: codes.DataLoss, wantMsg: defaultDataLossMessage},
		{name: "unavailable", err: domerr.Wrap(domerr.CodeUnavailable, domerr.ReasonStorageUnavailable, "dsn password", errors.New("down")), wantCode: codes.Unavailable, wantMsg: defaultUnavailableMessage},
		{name: "internal_sanitized", err: domerr.Wrap(domerr.CodeInternal, domerr.ReasonInternal, "panic details", errors.New("boom")), wantCode: codes.Internal, wantMsg: defaultInternalMessage},
		{name: "unknown_sanitized", err: errors.New("raw db error"), wantCode: codes.Internal, wantMsg: defaultInternalMessage},
		{name: "canceled", err: context.Canceled, wantCode: codes.Canceled},
		{name: "deadline", err: context.DeadlineExceeded, wantCode: codes.DeadlineExceeded},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ToGRPCError(tc.err)
			if tc.err == nil {
				if got != nil {
					t.Fatalf("expected nil, got %v", got)
				}
				return
			}
			st, ok := status.FromError(got)
			if !ok {
				t.Fatalf("expected gRPC status error, got %T: %v", got, got)
			}
			if st.Code() != tc.wantCode {
				t.Fatalf("code = %v, want %v", st.Code(), tc.wantCode)
			}
			if tc.wantMsg != "" && st.Message() != tc.wantMsg {
				t.Fatalf("message = %q, want %q", st.Message(), tc.wantMsg)
			}
		})
	}
}

func TestNilRequestGuards(t *testing.T) {
	s := New(nil)
	ctx := context.Background()

	assertInvalid := func(name string, err error) {
		t.Helper()
		if st, ok := status.FromError(err); !ok || st.Code() != codes.InvalidArgument {
			t.Fatalf("%s: expected InvalidArgument, got %v", name, err)
		}
	}

	_, err := s.CreateAgent(ctx, nil)
	assertInvalid("CreateAgent", err)
	_, err = s.DraftAgent(ctx, nil)
	assertInvalid("DraftAgent", err)
	_, err = s.UpdateAgent(ctx, nil)
	assertInvalid("UpdateAgent", err)
	_, err = s.ListVersions(ctx, nil)
	assertInvalid("ListVersions", err)
	_, err = s.RestoreVersion(ctx, nil)
	assertInvalid("RestoreVersion", err)
	_, err = s.ListModels(ctx, nil)
	assertInvalid("ListModels", err)
	_, err = s.PublishAgent(ctx, nil)
	assertInvalid("PublishAgent", err)
	_, err = s.GetAgent(ctx, nil)
	assertInvalid("GetAgent", err)
	_, err = s.ListAgents(ctx, nil)
	assertInvalid("ListAgents", err)
	_, err = s.SelectConfig(ctx, nil)
	assertInvalid("SelectConfig", err)
	_, err = s.ResolveAgent(ctx, nil)
	assertInvalid("ResolveAgent", err)
}
