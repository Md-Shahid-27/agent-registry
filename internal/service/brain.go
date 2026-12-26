// Package service adapts Kratos HTTP/gRPC requests to biz usecases.
package service

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"time"

	brainv1 "github.com/Md-Shahid-27/agent-registry/api/brain/v1"
	"github.com/Md-Shahid-27/agent-registry/internal/biz"
	domreg "github.com/Md-Shahid-27/agent-registry/internal/domain/registry"
	kerrors "github.com/go-kratos/kratos/v2/errors"
	"google.golang.org/protobuf/types/known/structpb"
)

// BrainService exposes BrainService gRPC and HTTP handlers.
type BrainService struct {
	brainv1.UnimplementedBrainServiceServer
	uc     *biz.BrainUsecase
	logger *slog.Logger
}

// NewBrainService builds a BrainService.
func NewBrainService(uc *biz.BrainUsecase, logger *slog.Logger) *BrainService {
	if logger == nil {
		logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	return &BrainService{uc: uc, logger: logger}
}

func (s *BrainService) CreateBrain(ctx context.Context, req *brainv1.CreateBrainRequest) (*brainv1.Brain, error) {
	if req == nil {
		return nil, kerrors.BadRequest("INVALID_ARGUMENT", "Request is required")
	}
	headers, err := structToJSONString(req.GetHeadersJson())
	if err != nil {
		return nil, kerrors.BadRequest("INVALID_ARGUMENT", "headers_json must be a valid JSON object")
	}
	params, err := structToJSONString(req.GetDefaultParams())
	if err != nil {
		return nil, kerrors.BadRequest("INVALID_ARGUMENT", "default_params must be a valid JSON object")
	}

	b := &biz.Brain{
		Name:           req.GetName(),
		Provider:       req.GetProvider(),
		ModelName:      req.GetModelName(),
		CurlTemplate:   req.GetCurlTemplate(),
		EndpointURL:    req.GetEndpointUrl(),
		HTTPMethod:     req.GetHttpMethod(),
		HeadersJSON:    headers,
		AuthKeyRef:     req.GetAuthKeyRef(),
		DefaultParams:  params,
		TimeoutSeconds: req.GetTimeoutSeconds(),
	}

	// actor comes strictly from authenticated caller context, never from request body.
	created, err := s.uc.Create(ctx, b, domreg.Actor(ctx))
	if err != nil {
		return nil, s.toKratosError(ctx, "create_brain", err)
	}
	return brainToProto(created), nil
}

func (s *BrainService) PutBrain(ctx context.Context, req *brainv1.PutBrainRequest) (*brainv1.Brain, error) {
	if req == nil {
		return nil, kerrors.BadRequest("INVALID_ARGUMENT", "Request is required")
	}
	headers, err := structToJSONString(req.GetHeadersJson())
	if err != nil {
		return nil, kerrors.BadRequest("INVALID_ARGUMENT", "headers_json must be a valid JSON object")
	}
	params, err := structToJSONString(req.GetDefaultParams())
	if err != nil {
		return nil, kerrors.BadRequest("INVALID_ARGUMENT", "default_params must be a valid JSON object")
	}

	b := &biz.Brain{
		ID:             req.GetId(),
		Name:           req.GetName(),
		Provider:       req.GetProvider(),
		ModelName:      req.GetModelName(),
		CurlTemplate:   req.GetCurlTemplate(),
		EndpointURL:    req.GetEndpointUrl(),
		HTTPMethod:     req.GetHttpMethod(),
		HeadersJSON:    headers,
		AuthKeyRef:     req.GetAuthKeyRef(),
		DefaultParams:  params,
		TimeoutSeconds: req.GetTimeoutSeconds(),
	}

	updated, err := s.uc.Put(ctx, b, domreg.Actor(ctx))
	if err != nil {
		return nil, s.toKratosError(ctx, "put_brain", err)
	}
	return brainToProto(updated), nil
}

func (s *BrainService) PatchBrain(ctx context.Context, req *brainv1.PatchBrainRequest) (*brainv1.Brain, error) {
	if req == nil {
		return nil, kerrors.BadRequest("INVALID_ARGUMENT", "Request is required")
	}
	patch := biz.BrainPatch{
		Name:           req.Name,
		Provider:       req.Provider,
		ModelName:      req.ModelName,
		CurlTemplate:   req.CurlTemplate,
		EndpointURL:    req.EndpointUrl,
		HTTPMethod:     req.HttpMethod,
		AuthKeyRef:     req.AuthKeyRef,
		TimeoutSeconds: req.TimeoutSeconds,
	}
	if req.HeadersJson != nil {
		headers, err := structToJSONString(req.HeadersJson)
		if err != nil {
			return nil, kerrors.BadRequest("INVALID_ARGUMENT", "headers_json must be a valid JSON object")
		}
		patch.HeadersJSON = &headers
	}
	if req.DefaultParams != nil {
		params, err := structToJSONString(req.DefaultParams)
		if err != nil {
			return nil, kerrors.BadRequest("INVALID_ARGUMENT", "default_params must be a valid JSON object")
		}
		patch.DefaultParams = &params
	}

	updated, err := s.uc.Patch(ctx, req.GetId(), patch, domreg.Actor(ctx))
	if err != nil {
		return nil, s.toKratosError(ctx, "patch_brain", err)
	}
	return brainToProto(updated), nil
}

func (s *BrainService) GetBrain(ctx context.Context, req *brainv1.GetBrainRequest) (*brainv1.Brain, error) {
	if req == nil {
		return nil, kerrors.BadRequest("INVALID_ARGUMENT", "Request is required")
	}
	b, err := s.uc.Get(ctx, req.GetId())
	if err != nil {
		return nil, s.toKratosError(ctx, "get_brain", err)
	}
	return brainToProto(b), nil
}

func (s *BrainService) ListBrains(ctx context.Context, req *brainv1.ListBrainsRequest) (*brainv1.ListBrainsResponse, error) {
	if req == nil {
		return nil, kerrors.BadRequest("INVALID_ARGUMENT", "Request is required")
	}
	items, err := s.uc.List(ctx, req.GetLimit(), req.GetOffset())
	if err != nil {
		return nil, s.toKratosError(ctx, "list_brains", err)
	}
	out := &brainv1.ListBrainsResponse{
		Brains: make([]*brainv1.Brain, 0, len(items)),
	}
	for _, b := range items {
		out.Brains = append(out.Brains, brainToProto(b))
	}
	return out, nil
}

func (s *BrainService) DiscardBrain(ctx context.Context, req *brainv1.DiscardBrainRequest) (*brainv1.Brain, error) {
	if req == nil {
		return nil, kerrors.BadRequest("INVALID_ARGUMENT", "Request is required")
	}
	b, err := s.uc.Discard(ctx, req.GetId(), domreg.Actor(ctx))
	if err != nil {
		return nil, s.toKratosError(ctx, "discard_brain", err)
	}
	return brainToProto(b), nil
}

func brainToProto(b *biz.Brain) *brainv1.Brain {
	return &brainv1.Brain{
		Id:             b.ID,
		Name:           b.Name,
		Provider:       b.Provider,
		ModelName:      b.ModelName,
		CurlTemplate:   b.CurlTemplate,
		EndpointUrl:    b.EndpointURL,
		HttpMethod:     b.HTTPMethod,
		HeadersJson:    jsonStringToStruct(b.HeadersJSON),
		AuthKeyRef:     b.AuthKeyRef,
		DefaultParams:  jsonStringToStruct(b.DefaultParams),
		TimeoutSeconds: b.TimeoutSeconds,
		Discarded:      b.Discarded,
		CreatedAt:      b.CreatedAt.UTC().Format(time.RFC3339Nano),
		UpdatedAt:      b.UpdatedAt.UTC().Format(time.RFC3339Nano),
	}
}

func structToJSONString(st *structpb.Struct) (string, error) {
	if st == nil {
		return "{}", nil
	}
	raw, err := json.Marshal(st.AsMap())
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

func jsonStringToStruct(raw string) *structpb.Struct {
	if raw == "" {
		raw = "{}"
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(raw), &m); err != nil || m == nil {
		m = map[string]any{}
	}
	st, err := structpb.NewStruct(m)
	if err != nil {
		return &structpb.Struct{}
	}
	return st
}

func (s *BrainService) toKratosError(ctx context.Context, op string, err error) error {
	if errors.Is(err, context.Canceled) {
		return kerrors.New(499, "CLIENT_CLOSED", "Request canceled")
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return kerrors.GatewayTimeout("DEADLINE_EXCEEDED", "Request timed out")
	}
	if errors.Is(err, biz.ErrBrainInvalid) {
		return kerrors.BadRequest("INVALID_ARGUMENT", err.Error())
	}
	if errors.Is(err, biz.ErrBrainNotFound) {
		return kerrors.NotFound("NOT_FOUND", err.Error())
	}
	if errors.Is(err, biz.ErrBrainConflict) {
		return kerrors.Conflict("CONFLICT", err.Error())
	}
	// Never log request payloads or secrets.
	s.logger.LogAttrs(ctx, slog.LevelError, "brain operation failed",
		slog.String("op", op),
		slog.String("error", err.Error()),
	)
	return kerrors.InternalServer("INTERNAL_ERROR", "Internal registry error")
}
