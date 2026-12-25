// Package repository implements durable and in-memory storage adapters for
// the domain registry repository interfaces.
package repository

import (
	"github.com/Md-Shahid-27/agent-registry/internal/data/persistence"
	"github.com/Md-Shahid-27/agent-registry/internal/domain/agent"
	domerr "github.com/Md-Shahid-27/agent-registry/internal/domain/errors"
	api "github.com/Md-Shahid-27/agent-registry/registry_api"
	"google.golang.org/protobuf/proto"
)

// MarshalConfig encodes a pure domain Configuration into the exact agents.v1
// protobuf wire format stored in revisions.config.
func MarshalConfig(cfg agent.Configuration) ([]byte, error) {
	pb := &api.Configuration{
		SystemPrompt:        cfg.SystemPrompt,
		Model:               cfg.Model,
		MaxSteps:            cfg.MaxSteps,
		TimeoutSeconds:      cfg.TimeoutSeconds,
		Temperature:         cloneFloat64Ptr(cfg.Temperature),
		TopP:                cloneFloat64Ptr(cfg.TopP),
		Seed:                cloneIntPtr(cfg.Seed),
		MaxCompletionTokens: cfg.MaxCompletionTokens,
		FrequencyPenalty:    cloneFloat64Ptr(cfg.FrequencyPenalty),
		PresencePenalty:     cloneFloat64Ptr(cfg.PresencePenalty),
		MaxTaskChars:        cfg.MaxTaskChars,
		ToolOutputChars:     cfg.ToolOutputChars,
		Provider:            cfg.Provider,
		DisableSandbox:      cfg.DisableSandbox,
		MaxToolCalls:        cloneIntPtr(cfg.MaxToolCalls),
	}
	if len(cfg.Access) > 0 {
		pb.Access = make([]*api.ToolAccess, len(cfg.Access))
		for i, entry := range cfg.Access {
			var tools []string
			if len(entry.Tools) > 0 {
				tools = make([]string, len(entry.Tools))
				copy(tools, entry.Tools)
			}
			pb.Access[i] = &api.ToolAccess{
				Server: entry.Server,
				Tools:  tools,
			}
		}
	}
	raw, err := proto.Marshal(pb)
	if err != nil {
		return nil, domerr.Wrap(domerr.CodeInternal, domerr.ReasonInternal, "Failed to encode configuration", err)
	}
	return raw, nil
}

// UnmarshalConfig decodes serialized agents.v1.Configuration bytes into a pure
// domain Configuration, preserving optional field presence and dropping unknown fields.
func UnmarshalConfig(raw []byte) (agent.Configuration, error) {
	var pb api.Configuration
	if err := proto.Unmarshal(raw, &pb); err != nil {
		return agent.Configuration{}, domerr.Wrap(domerr.CodeDataLoss, domerr.ReasonDataCorrupt, "Invalid stored configuration", err)
	}

	cfg := agent.Configuration{
		SystemPrompt:        pb.SystemPrompt,
		Model:               pb.Model,
		MaxSteps:            pb.MaxSteps,
		TimeoutSeconds:      pb.TimeoutSeconds,
		Temperature:         cloneFloat64Ptr(pb.Temperature),
		TopP:                cloneFloat64Ptr(pb.TopP),
		Seed:                cloneIntPtr(pb.Seed),
		MaxCompletionTokens: pb.MaxCompletionTokens,
		FrequencyPenalty:    cloneFloat64Ptr(pb.FrequencyPenalty),
		PresencePenalty:     cloneFloat64Ptr(pb.PresencePenalty),
		MaxTaskChars:        pb.MaxTaskChars,
		ToolOutputChars:     pb.ToolOutputChars,
		Provider:            pb.Provider,
		DisableSandbox:      pb.DisableSandbox,
		MaxToolCalls:        cloneIntPtr(pb.MaxToolCalls),
	}
	if len(pb.Access) > 0 {
		cfg.Access = make([]agent.ToolAccess, 0, len(pb.Access))
		for _, entry := range pb.Access {
			if entry == nil {
				continue
			}
			var tools []string
			if len(entry.Tools) > 0 {
				tools = make([]string, len(entry.Tools))
				copy(tools, entry.Tools)
			}
			cfg.Access = append(cfg.Access, agent.ToolAccess{
				Server: entry.Server,
				Tools:  tools,
			})
		}
	}
	return cfg, nil
}

func toDomainRevision(row persistence.Revision) (*agent.Revision, error) {
	if row.Version < 1 || row.Version > int64(agent.MaxVersion) {
		return nil, domerr.DataLoss(domerr.ReasonDataCorrupt, "Invalid stored revision version")
	}
	cfg, err := UnmarshalConfig(row.Config)
	if err != nil {
		return nil, err
	}
	status := agent.StatusDraft
	if row.Published {
		status = agent.StatusPublished
	}
	return &agent.Revision{
		AgentID: row.AgentID,
		Version: uint32(row.Version),
		Status:  status,
		Config:  cfg,
	}, nil
}

func cloneFloat64Ptr(v *float64) *float64 {
	if v == nil {
		return nil
	}
	cp := *v
	return &cp
}

func cloneIntPtr[T int32 | uint32](v *T) *T {
	if v == nil {
		return nil
	}
	cp := *v
	return &cp
}
