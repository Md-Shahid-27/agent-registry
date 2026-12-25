// Package agent defines pure domain entities, defaults, limits, and validation
// rules for agent configurations and revisions.
package agent

import (
	"math"
	"regexp"

	domerr "github.com/Md-Shahid-27/agent-registry/internal/domain/errors"
)

// Status represents the lifecycle state of an agent revision.
type Status uint8

const (
	StatusUnspecified Status = iota
	StatusDraft
	StatusPublished
)

// String returns the canonical uppercase status name.
func (s Status) String() string {
	switch s {
	case StatusDraft:
		return "DRAFT"
	case StatusPublished:
		return "PUBLISHED"
	default:
		return "UNSPECIFIED"
	}
}

// Configuration defaults and validation bounds matching agents.v1 and Python parity.
const (
	DefaultMaxSteps            uint32 = 10
	DefaultTimeoutSeconds      uint32 = 110
	DefaultMaxCompletionTokens uint32 = 2048
	DefaultMaxTaskChars        uint32 = 8000
	DefaultToolOutputChars     uint32 = 12000

	MaxPromptRunes           = 16000
	MaxStepsLimit     uint32 = 100
	MaxTimeoutSeconds uint32 = 3600

	MaxCompletionTokensLimit uint32 = 1000000
	MaxTaskCharsLimit        uint32 = 1000000
	MaxToolOutputCharsLimit  uint32 = 65536

	MaxServers    = 16
	MaxTotalTools = 128

	MaxVersion       = uint32(math.MaxUint32)
	DefaultPageLimit = uint32(50)
	MaxPageLimit     = uint32(100)
)

// Canonical snake_case field names matching agents.v1.Configuration proto3 fields.
const (
	FieldSystemPrompt        = "system_prompt"
	FieldModel               = "model"
	FieldMaxSteps            = "max_steps"
	FieldTimeoutSeconds      = "timeout_seconds"
	FieldAccess              = "access"
	FieldTemperature         = "temperature"
	FieldTopP                = "top_p"
	FieldSeed                = "seed"
	FieldMaxCompletionTokens = "max_completion_tokens"
	FieldFrequencyPenalty    = "frequency_penalty"
	FieldPresencePenalty     = "presence_penalty"
	FieldMaxTaskChars        = "max_task_chars"
	FieldProvider            = "provider"
	FieldDisableSandbox      = "disable_sandbox"
	FieldMaxToolCalls        = "max_tool_calls"
	FieldToolOutputChars     = "tool_output_chars"
)

var (
	identifierPattern = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,62}$`)
	modelIDPattern    = regexp.MustCompile(`^[A-Za-z0-9_./:-]{1,128}$`)
	serverNamePattern = regexp.MustCompile(`^[a-z][a-z0-9_]{0,30}$`)
	toolNamePattern   = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)
)

// ToolAccess grants an agent access to specific unprefixed tools on an MCP server.
type ToolAccess struct {
	Server string
	Tools  []string
}

// Clone returns a deep copy of the ToolAccess entry.
func (a ToolAccess) Clone() ToolAccess {
	out := ToolAccess{Server: a.Server}
	if len(a.Tools) > 0 {
		out.Tools = make([]string, len(a.Tools))
		copy(out.Tools, a.Tools)
	}
	return out
}

// Configuration contains the fields of agents.v1.Configuration using pure Go types.
type Configuration struct {
	SystemPrompt        string
	Model               string
	MaxSteps            uint32
	TimeoutSeconds      uint32
	Access              []ToolAccess
	Temperature         *float64
	TopP                *float64
	Seed                *int32
	MaxCompletionTokens uint32
	FrequencyPenalty    *float64
	PresencePenalty     *float64
	MaxTaskChars        uint32
	ToolOutputChars     uint32
	Provider            string
	DisableSandbox      bool
	MaxToolCalls        *uint32
}

// Clone returns a deep copy of Configuration so mutations never alias pointers or slices.
func (c Configuration) Clone() Configuration {
	out := Configuration{
		SystemPrompt:        c.SystemPrompt,
		Model:               c.Model,
		MaxSteps:            c.MaxSteps,
		TimeoutSeconds:      c.TimeoutSeconds,
		Temperature:         cloneFloat64Ptr(c.Temperature),
		TopP:                cloneFloat64Ptr(c.TopP),
		Seed:                cloneIntPtr(c.Seed),
		MaxCompletionTokens: c.MaxCompletionTokens,
		FrequencyPenalty:    cloneFloat64Ptr(c.FrequencyPenalty),
		PresencePenalty:     cloneFloat64Ptr(c.PresencePenalty),
		MaxTaskChars:        c.MaxTaskChars,
		ToolOutputChars:     c.ToolOutputChars,
		Provider:            c.Provider,
		DisableSandbox:      c.DisableSandbox,
		MaxToolCalls:        cloneIntPtr(c.MaxToolCalls),
	}
	if len(c.Access) > 0 {
		out.Access = make([]ToolAccess, len(c.Access))
		for i, entry := range c.Access {
			out.Access[i] = entry.Clone()
		}
	}
	return out
}

// Revision represents an immutable versioned snapshot of an agent configuration.
type Revision struct {
	AgentID string
	Version uint32
	Status  Status
	Config  Configuration
}

// Clone returns a deep copy of Revision.
func (r *Revision) Clone() *Revision {
	if r == nil {
		return nil
	}
	return &Revision{
		AgentID: r.AgentID,
		Version: r.Version,
		Status:  r.Status,
		Config:  r.Config.Clone(),
	}
}

// Patch captures a partial configuration update with explicit field mask and presence info.
type Patch struct {
	Fields  []string
	Config  Configuration
	Present map[string]bool
}

// IsKnownField reports whether name is a canonical Configuration field name.
func IsKnownField(name string) bool {
	switch name {
	case FieldSystemPrompt,
		FieldModel,
		FieldMaxSteps,
		FieldTimeoutSeconds,
		FieldAccess,
		FieldTemperature,
		FieldTopP,
		FieldSeed,
		FieldMaxCompletionTokens,
		FieldFrequencyPenalty,
		FieldPresencePenalty,
		FieldMaxTaskChars,
		FieldToolOutputChars,
		FieldProvider,
		FieldDisableSandbox,
		FieldMaxToolCalls:
		return true
	default:
		return false
	}
}

// ValidateAgentID validates an agent identifier against ^[a-z][a-z0-9_-]{0,62}$.
func ValidateAgentID(id string) error {
	if !identifierPattern.MatchString(id) {
		return domerr.InvalidArgument(domerr.ReasonInvalidAgentID, "Invalid agent identifier")
	}
	return nil
}

// ValidateSystemName validates a pinned system name against ^[a-z][a-z0-9_-]{0,62}$.
func ValidateSystemName(system string) error {
	if !identifierPattern.MatchString(system) {
		return domerr.InvalidArgument(domerr.ReasonInvalidSystemName, "Invalid system identifier")
	}
	return nil
}

// ValidateModelID validates a model identifier against ^[A-Za-z0-9_./:-]{1,128}$.
func ValidateModelID(model string) error {
	if !modelIDPattern.MatchString(model) {
		return domerr.InvalidArgument(domerr.ReasonInvalidModel, "Invalid model identifier")
	}
	return nil
}

// ValidatePageLimit normalizes a zero limit to DefaultPageLimit and rejects values > MaxPageLimit.
func ValidatePageLimit(limit uint32) (uint32, error) {
	if limit > MaxPageLimit {
		return 0, domerr.InvalidArgument(domerr.ReasonInvalidPageLimit, "Page limit exceeds 100")
	}
	if limit == 0 {
		return DefaultPageLimit, nil
	}
	return limit, nil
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
