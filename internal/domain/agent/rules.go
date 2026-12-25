package agent

import (
	"math"
	"slices"
	"strings"
	"unicode/utf8"

	domerr "github.com/Md-Shahid-27/agent-registry/internal/domain/errors"
)

// Normalize clones cfg and materializes default budgets for zero-valued fields.
// Optional pointer fields (temperature, top_p, seed, penalties) are left untouched.
func Normalize(cfg Configuration) Configuration {
	out := cfg.Clone()
	if out.MaxSteps == 0 {
		out.MaxSteps = DefaultMaxSteps
	}
	if out.TimeoutSeconds == 0 {
		out.TimeoutSeconds = DefaultTimeoutSeconds
	}
	if out.MaxCompletionTokens == 0 {
		out.MaxCompletionTokens = DefaultMaxCompletionTokens
	}
	if out.MaxTaskChars == 0 {
		out.MaxTaskChars = DefaultMaxTaskChars
	}
	if out.ToolOutputChars == 0 {
		out.ToolOutputChars = DefaultToolOutputChars
	}
	return out
}

// Validate checks cfg against all domain invariants and the optional allowedModels catalog.
// When allowedModels is empty, any syntactically valid model ID is accepted.
func Validate(cfg Configuration, allowedModels []string) error {
	var check func(string) bool
	if len(allowedModels) > 0 {
		check = func(model string) bool {
			return slices.Contains(allowedModels, model)
		}
	}
	return ValidateWithModelCheck(cfg, check)
}

// ValidateWithModelCheck checks cfg against all domain invariants using an
// optional predicate to avoid copying model catalog snapshots on hot paths.
// When allowModel is nil, any syntactically valid model ID is accepted.
func ValidateWithModelCheck(cfg Configuration, allowModel func(string) bool) error {
	if strings.TrimSpace(cfg.SystemPrompt) == "" || utf8.RuneCountInString(cfg.SystemPrompt) > MaxPromptRunes {
		return domerr.InvalidArgument(domerr.ReasonConfigInvalid, "Invalid prompt")
	}
	if cfg.Provider != "" && !identifierPattern.MatchString(cfg.Provider) {
		return domerr.InvalidArgument(domerr.ReasonConfigInvalid, "Invalid provider profile")
	}
	if cfg.MaxToolCalls != nil && *cfg.MaxToolCalls > MaxStepsLimit {
		return domerr.InvalidArgument(domerr.ReasonConfigInvalid, "Invalid tool call budget")
	}
	if !modelIDPattern.MatchString(cfg.Model) {
		return domerr.InvalidArgument(domerr.ReasonInvalidModel, "Invalid or unavailable model")
	}
	if allowModel != nil && !allowModel(cfg.Model) {
		return domerr.InvalidArgument(domerr.ReasonModelUnavailable, "Invalid or unavailable model")
	}
	if cfg.MaxSteps < 1 || cfg.MaxSteps > MaxStepsLimit || cfg.TimeoutSeconds < 1 || cfg.TimeoutSeconds > MaxTimeoutSeconds {
		return domerr.InvalidArgument(domerr.ReasonConfigInvalid, "Invalid execution budget")
	}
	if cfg.MaxCompletionTokens < 1 || cfg.MaxCompletionTokens > MaxCompletionTokensLimit ||
		cfg.MaxTaskChars < 1 || cfg.MaxTaskChars > MaxTaskCharsLimit ||
		cfg.ToolOutputChars < 1 || cfg.ToolOutputChars > MaxToolOutputCharsLimit {
		return domerr.InvalidArgument(domerr.ReasonConfigInvalid, "Invalid token or text budget")
	}
	for _, opt := range []struct {
		name     string
		value    *float64
		min, max float64
	}{
		{FieldTemperature, cfg.Temperature, 0, 2},
		{FieldTopP, cfg.TopP, 0, 1},
		{FieldFrequencyPenalty, cfg.FrequencyPenalty, -2, 2},
		{FieldPresencePenalty, cfg.PresencePenalty, -2, 2},
	} {
		if v := opt.value; v != nil && (math.IsNaN(*v) || math.IsInf(*v, 0) || *v < opt.min || *v > opt.max) {
			return domerr.InvalidArgument(domerr.ReasonConfigInvalid, "Invalid "+opt.name)
		}
	}
	if len(cfg.Access) > MaxServers {
		return domerr.InvalidArgument(domerr.ReasonConfigInvalid, "Too many MCP servers")
	}
	servers := make(map[string]struct{}, len(cfg.Access))
	totalTools := 0
	for _, rule := range cfg.Access {
		if !serverNamePattern.MatchString(rule.Server) {
			return domerr.InvalidArgument(domerr.ReasonConfigInvalid, "Invalid MCP server or empty grant")
		}
		if _, dup := servers[rule.Server]; dup || len(rule.Tools) == 0 {
			return domerr.InvalidArgument(domerr.ReasonConfigInvalid, "Invalid MCP server or empty grant")
		}
		servers[rule.Server] = struct{}{}
		totalTools += len(rule.Tools)
		if totalTools > MaxTotalTools {
			return domerr.InvalidArgument(domerr.ReasonConfigInvalid, "Too many tools")
		}
		seen := make(map[string]struct{}, len(rule.Tools))
		for _, tool := range rule.Tools {
			if !toolNamePattern.MatchString(tool) {
				return domerr.InvalidArgument(domerr.ReasonConfigInvalid, "Invalid or duplicate tool")
			}
			if _, dup := seen[tool]; dup {
				return domerr.InvalidArgument(domerr.ReasonConfigInvalid, "Invalid or duplicate tool")
			}
			seen[tool] = struct{}{}
		}
	}
	return nil
}

// ApplyPatch applies a field-masked partial update onto a deep clone of current.
// Neither current nor patch is mutated.
//
// Presence semantics match agents.v1.UpdateRequest:
//   - Every name in fields and every true entry in present must be a known field name.
//   - When len(fields) > 0, any true entry in present not listed in fields is rejected.
//   - When len(fields) == 0, the effective mask is the set of true entries in present.
//   - An empty effective mask is rejected.
//   - Every masked field is cleared before copying any present value from patch,
//     so Access replaces rather than appends and explicit zero pointers (0, 0.0) stay non-nil.
func ApplyPatch(current Configuration, fields []string, patch Configuration, present map[string]bool) (Configuration, error) {
	out := current.Clone()
	mask := make(map[string]bool, len(fields)+len(present))

	for _, key := range fields {
		if !IsKnownField(key) {
			return Configuration{}, domerr.InvalidArgument(domerr.ReasonInvalidPatch, "Unknown configuration field")
		}
		mask[key] = true
	}

	hasExplicitMask := len(fields) > 0
	for key, isPresent := range present {
		if !isPresent {
			continue
		}
		if !IsKnownField(key) {
			return Configuration{}, domerr.InvalidArgument(domerr.ReasonInvalidPatch, "Unknown configuration field")
		}
		if hasExplicitMask && !mask[key] {
			return Configuration{}, domerr.InvalidArgument(domerr.ReasonInvalidPatch, "Unmasked field")
		}
		mask[key] = true
	}

	if len(mask) == 0 {
		return Configuration{}, domerr.InvalidArgument(domerr.ReasonInvalidPatch, "Specify configuration fields")
	}

	for key := range mask {
		clearField(&out, key)
	}
	for key := range mask {
		if present[key] {
			copyField(&out, patch, key)
		}
	}
	return out, nil
}

func clearField(cfg *Configuration, field string) {
	switch field {
	case FieldSystemPrompt:
		cfg.SystemPrompt = ""
	case FieldProvider:
		cfg.Provider = ""
	case FieldDisableSandbox:
		cfg.DisableSandbox = false
	case FieldMaxToolCalls:
		cfg.MaxToolCalls = nil
	case FieldModel:
		cfg.Model = ""
	case FieldMaxSteps:
		cfg.MaxSteps = 0
	case FieldTimeoutSeconds:
		cfg.TimeoutSeconds = 0
	case FieldAccess:
		cfg.Access = nil
	case FieldTemperature:
		cfg.Temperature = nil
	case FieldTopP:
		cfg.TopP = nil
	case FieldSeed:
		cfg.Seed = nil
	case FieldMaxCompletionTokens:
		cfg.MaxCompletionTokens = 0
	case FieldFrequencyPenalty:
		cfg.FrequencyPenalty = nil
	case FieldPresencePenalty:
		cfg.PresencePenalty = nil
	case FieldMaxTaskChars:
		cfg.MaxTaskChars = 0
	case FieldToolOutputChars:
		cfg.ToolOutputChars = 0
	}
}

func copyField(dst *Configuration, src Configuration, field string) {
	switch field {
	case FieldSystemPrompt:
		dst.SystemPrompt = src.SystemPrompt
	case FieldProvider:
		dst.Provider = src.Provider
	case FieldDisableSandbox:
		dst.DisableSandbox = src.DisableSandbox
	case FieldMaxToolCalls:
		dst.MaxToolCalls = cloneIntPtr(src.MaxToolCalls)
	case FieldModel:
		dst.Model = src.Model
	case FieldMaxSteps:
		dst.MaxSteps = src.MaxSteps
	case FieldTimeoutSeconds:
		dst.TimeoutSeconds = src.TimeoutSeconds
	case FieldAccess:
		if len(src.Access) == 0 {
			dst.Access = nil
			return
		}
		dst.Access = make([]ToolAccess, len(src.Access))
		for i, entry := range src.Access {
			dst.Access[i] = entry.Clone()
		}
	case FieldTemperature:
		dst.Temperature = cloneFloat64Ptr(src.Temperature)
	case FieldTopP:
		dst.TopP = cloneFloat64Ptr(src.TopP)
	case FieldSeed:
		dst.Seed = cloneIntPtr(src.Seed)
	case FieldMaxCompletionTokens:
		dst.MaxCompletionTokens = src.MaxCompletionTokens
	case FieldFrequencyPenalty:
		dst.FrequencyPenalty = cloneFloat64Ptr(src.FrequencyPenalty)
	case FieldPresencePenalty:
		dst.PresencePenalty = cloneFloat64Ptr(src.PresencePenalty)
	case FieldMaxTaskChars:
		dst.MaxTaskChars = src.MaxTaskChars
	case FieldToolOutputChars:
		dst.ToolOutputChars = src.ToolOutputChars
	}
}

// EqualConfig reports whether a and b represent identical configurations.
// Nil and empty Access slices are treated as equal (matching proto3 semantics).
// Optional float pointers compare equal when both are nil, numerically equal, or both NaN.
func EqualConfig(a, b Configuration) bool {
	if a.SystemPrompt != b.SystemPrompt ||
		a.Model != b.Model || a.Provider != b.Provider || a.DisableSandbox != b.DisableSandbox || !intPtrEqual(a.MaxToolCalls, b.MaxToolCalls) ||
		a.MaxSteps != b.MaxSteps ||
		a.TimeoutSeconds != b.TimeoutSeconds ||
		a.MaxCompletionTokens != b.MaxCompletionTokens ||
		a.MaxTaskChars != b.MaxTaskChars ||
		a.ToolOutputChars != b.ToolOutputChars {
		return false
	}
	if !floatPtrEqual(a.Temperature, b.Temperature) ||
		!floatPtrEqual(a.TopP, b.TopP) ||
		!intPtrEqual(a.Seed, b.Seed) ||
		!floatPtrEqual(a.FrequencyPenalty, b.FrequencyPenalty) ||
		!floatPtrEqual(a.PresencePenalty, b.PresencePenalty) {
		return false
	}
	if len(a.Access) != len(b.Access) {
		return false
	}
	for i := range a.Access {
		if a.Access[i].Server != b.Access[i].Server || !slices.Equal(a.Access[i].Tools, b.Access[i].Tools) {
			return false
		}
	}
	return true
}

func floatPtrEqual(a, b *float64) bool {
	if a == nil || b == nil {
		return a == b
	}
	if *a == *b {
		return true
	}
	return math.IsNaN(*a) && math.IsNaN(*b)
}

func intPtrEqual[T int32 | uint32](a, b *T) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}
