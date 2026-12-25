package agent

import (
	"fmt"
	"math"
	"strings"
	"testing"

	domerr "github.com/Md-Shahid-27/agent-registry/internal/domain/errors"
)

func f64(v float64) *float64 { return &v }
func i32(v int32) *int32     { return &v }

func validBaseConfig() Configuration {
	return Configuration{
		SystemPrompt:        "You are a helpful assistant.",
		Model:               "gpt-4o",
		MaxSteps:            DefaultMaxSteps,
		TimeoutSeconds:      DefaultTimeoutSeconds,
		MaxCompletionTokens: DefaultMaxCompletionTokens,
		MaxTaskChars:        DefaultMaxTaskChars,
		ToolOutputChars:     DefaultToolOutputChars,
	}
}

func TestNormalizeAndDefaults(t *testing.T) {
	in := Configuration{
		SystemPrompt: "hello",
		Model:        "model-a",
		Temperature:  f64(0.5),
		Seed:         i32(7),
		Access:       []ToolAccess{{Server: "srv", Tools: []string{"t1"}}},
	}
	out := Normalize(in)

	if out.MaxSteps != 10 || out.TimeoutSeconds != 110 || out.MaxCompletionTokens != 2048 ||
		out.MaxTaskChars != 8000 || out.ToolOutputChars != 12000 {
		t.Fatalf("unexpected defaults: %+v", out)
	}
	if out.Temperature == nil || *out.Temperature != 0.5 || out.Seed == nil || *out.Seed != 7 {
		t.Fatalf("optional fields modified: %+v", out)
	}
	if out.TopP != nil || out.FrequencyPenalty != nil || out.PresencePenalty != nil {
		t.Fatalf("unset optional fields should remain nil: %+v", out)
	}

	// Verify deep clone isolation.
	*out.Temperature = 1.9
	*out.Seed = 99
	out.Access[0].Tools[0] = "mutated"
	if *in.Temperature != 0.5 || *in.Seed != 7 || in.Access[0].Tools[0] != "t1" {
		t.Fatal("Normalize mutated original input")
	}
}

func TestCloneIsolation(t *testing.T) {
	rev := &Revision{
		AgentID: "alpha",
		Version: 3,
		Status:  StatusPublished,
		Config: Configuration{
			SystemPrompt:        "p",
			Model:               "m",
			Temperature:         f64(0.2),
			TopP:                f64(0.8),
			Seed:                i32(42),
			FrequencyPenalty:    f64(-0.5),
			PresencePenalty:     f64(0.5),
			MaxSteps:            5,
			TimeoutSeconds:      30,
			MaxCompletionTokens: 100,
			MaxTaskChars:        200,
			ToolOutputChars:     300,
			Access:              []ToolAccess{{Server: "fs", Tools: []string{"read", "write"}}},
		},
	}
	cp := rev.Clone()
	if !EqualConfig(rev.Config, cp.Config) {
		t.Fatal("cloned config should equal original")
	}

	*cp.Config.Temperature = 1.5
	*cp.Config.TopP = 0.1
	*cp.Config.Seed = 0
	*cp.Config.FrequencyPenalty = 2
	*cp.Config.PresencePenalty = -2
	cp.Config.Access[0].Server = "other"
	cp.Config.Access[0].Tools[0] = "delete"

	if *rev.Config.Temperature != 0.2 || *rev.Config.TopP != 0.8 || *rev.Config.Seed != 42 ||
		*rev.Config.FrequencyPenalty != -0.5 || *rev.Config.PresencePenalty != 0.5 ||
		rev.Config.Access[0].Server != "fs" || rev.Config.Access[0].Tools[0] != "read" {
		t.Fatal("mutating cloned revision affected original")
	}

	var nilRev *Revision
	if nilRev.Clone() != nil {
		t.Fatal("nil Revision Clone should return nil")
	}
}

func TestIdentifierAndLimitValidators(t *testing.T) {
	validIDs := []string{"a", "agent_1-test", "a" + strings.Repeat("b", 62)}
	for _, id := range validIDs {
		if err := ValidateAgentID(id); err != nil {
			t.Errorf("ValidateAgentID(%q) unexpected error: %v", id, err)
		}
		if err := ValidateSystemName(id); err != nil {
			t.Errorf("ValidateSystemName(%q) unexpected error: %v", id, err)
		}
	}

	invalidIDs := []string{"", "A", "1abc", "_abc", "-abc", "a" + strings.Repeat("b", 63), "valid\n", "a b", "a.b"}
	for _, id := range invalidIDs {
		if err := ValidateAgentID(id); !domerr.IsCode(err, domerr.CodeInvalidArgument) || domerr.ReasonOf(err) != domerr.ReasonInvalidAgentID {
			t.Errorf("ValidateAgentID(%q) = %v, want INVALID_AGENT_ID", id, err)
		}
		if err := ValidateSystemName(id); !domerr.IsCode(err, domerr.CodeInvalidArgument) || domerr.ReasonOf(err) != domerr.ReasonInvalidSystemName {
			t.Errorf("ValidateSystemName(%q) = %v, want INVALID_SYSTEM_NAME", id, err)
		}
	}

	validModels := []string{"a", "openai/gpt-4.1:latest_v2-beta", strings.Repeat("m", 128)}
	for _, m := range validModels {
		if err := ValidateModelID(m); err != nil {
			t.Errorf("ValidateModelID(%q) unexpected error: %v", m, err)
		}
	}
	invalidModels := []string{"", "bad model", "model\n", "model*", strings.Repeat("m", 129)}
	for _, m := range invalidModels {
		if err := ValidateModelID(m); !domerr.IsCode(err, domerr.CodeInvalidArgument) || domerr.ReasonOf(err) != domerr.ReasonInvalidModel {
			t.Errorf("ValidateModelID(%q) = %v, want INVALID_MODEL", m, err)
		}
	}

	got, err := ValidatePageLimit(0)
	if err != nil || got != DefaultPageLimit {
		t.Fatalf("ValidatePageLimit(0) = (%d, %v), want (%d, nil)", got, err, DefaultPageLimit)
	}
	got, err = ValidatePageLimit(100)
	if err != nil || got != 100 {
		t.Fatalf("ValidatePageLimit(100) = (%d, %v), want (100, nil)", got, err)
	}
	if _, err := ValidatePageLimit(101); !domerr.IsCode(err, domerr.CodeInvalidArgument) || domerr.ReasonOf(err) != domerr.ReasonInvalidPageLimit {
		t.Fatalf("ValidatePageLimit(101) = %v, want INVALID_PAGE_LIMIT", err)
	}
}

func TestValidateBoundaries(t *testing.T) {
	// Empty catalog allows any syntactically valid model.
	cfg := validBaseConfig()
	if err := Validate(cfg, nil); err != nil {
		t.Fatalf("expected valid config with empty catalog: %v", err)
	}
	// Non-empty catalog enforces membership.
	if err := Validate(cfg, []string{"gpt-4o", "claude"}); err != nil {
		t.Fatalf("expected valid config with matching catalog: %v", err)
	}
	if err := Validate(cfg, []string{"claude"}); !domerr.IsCode(err, domerr.CodeInvalidArgument) || domerr.ReasonOf(err) != domerr.ReasonModelUnavailable {
		t.Fatalf("expected MODEL_UNAVAILABLE, got %v", err)
	}

	// Exact min/max boundary valid config.
	minCfg := Configuration{
		SystemPrompt:        strings.Repeat("界", MaxPromptRunes), // 16000 runes, 48000 UTF-8 bytes
		Model:               "m1",
		MaxSteps:            1,
		TimeoutSeconds:      1,
		MaxCompletionTokens: 1,
		MaxTaskChars:        1,
		ToolOutputChars:     1,
		Temperature:         f64(0),
		TopP:                f64(0),
		Seed:                i32(math.MinInt32),
		FrequencyPenalty:    f64(-2),
		PresencePenalty:     f64(-2),
	}
	if err := Validate(minCfg, nil); err != nil {
		t.Fatalf("min boundary config rejected: %v", err)
	}

	maxServers := make([]ToolAccess, MaxServers)
	for i := 0; i < MaxServers; i++ {
		tools := make([]string, MaxTotalTools/MaxServers)
		for j := range tools {
			tools[j] = fmt.Sprintf("tool_%d_%d", i, j)
		}
		maxServers[i] = ToolAccess{Server: fmt.Sprintf("srv_%d", i), Tools: tools}
	}
	maxCfg := Configuration{
		SystemPrompt:        "ok",
		Model:               "m1",
		MaxSteps:            MaxStepsLimit,
		TimeoutSeconds:      MaxTimeoutSeconds,
		MaxCompletionTokens: MaxCompletionTokensLimit,
		MaxTaskChars:        MaxTaskCharsLimit,
		ToolOutputChars:     MaxToolOutputCharsLimit,
		Temperature:         f64(2),
		TopP:                f64(1),
		Seed:                i32(math.MaxInt32),
		FrequencyPenalty:    f64(2),
		PresencePenalty:     f64(2),
		Access:              maxServers,
	}
	if err := Validate(maxCfg, nil); err != nil {
		t.Fatalf("max boundary config rejected: %v", err)
	}

	cases := []struct {
		name   string
		mutate func(*Configuration)
	}{
		{"empty prompt", func(c *Configuration) { c.SystemPrompt = "" }},
		{"whitespace prompt", func(c *Configuration) { c.SystemPrompt = " \t\n " }},
		{"prompt over max runes", func(c *Configuration) { c.SystemPrompt = strings.Repeat("界", MaxPromptRunes+1) }},
		{"invalid model newline", func(c *Configuration) { c.Model = "gpt-4o\n" }},
		{"empty model", func(c *Configuration) { c.Model = "" }},
		{"max steps 0", func(c *Configuration) { c.MaxSteps = 0 }},
		{"max steps 101", func(c *Configuration) { c.MaxSteps = 101 }},
		{"timeout 0", func(c *Configuration) { c.TimeoutSeconds = 0 }},
		{"timeout 3601", func(c *Configuration) { c.TimeoutSeconds = 3601 }},
		{"max completion tokens 0", func(c *Configuration) { c.MaxCompletionTokens = 0 }},
		{"max completion tokens over", func(c *Configuration) { c.MaxCompletionTokens = MaxCompletionTokensLimit + 1 }},
		{"max task chars 0", func(c *Configuration) { c.MaxTaskChars = 0 }},
		{"max task chars over", func(c *Configuration) { c.MaxTaskChars = MaxTaskCharsLimit + 1 }},
		{"tool output chars 0", func(c *Configuration) { c.ToolOutputChars = 0 }},
		{"tool output chars over", func(c *Configuration) { c.ToolOutputChars = MaxToolOutputCharsLimit + 1 }},
		{"temperature NaN", func(c *Configuration) { c.Temperature = f64(math.NaN()) }},
		{"temperature +Inf", func(c *Configuration) { c.Temperature = f64(math.Inf(1)) }},
		{"temperature -Inf", func(c *Configuration) { c.Temperature = f64(math.Inf(-1)) }},
		{"temperature < 0", func(c *Configuration) { c.Temperature = f64(-0.01) }},
		{"temperature > 2", func(c *Configuration) { c.Temperature = f64(2.01) }},
		{"top_p NaN", func(c *Configuration) { c.TopP = f64(math.NaN()) }},
		{"top_p < 0", func(c *Configuration) { c.TopP = f64(-0.001) }},
		{"top_p > 1", func(c *Configuration) { c.TopP = f64(1.001) }},
		{"frequency_penalty < -2", func(c *Configuration) { c.FrequencyPenalty = f64(-2.01) }},
		{"frequency_penalty > 2", func(c *Configuration) { c.FrequencyPenalty = f64(2.01) }},
		{"frequency_penalty +Inf", func(c *Configuration) { c.FrequencyPenalty = f64(math.Inf(1)) }},
		{"presence_penalty < -2", func(c *Configuration) { c.PresencePenalty = f64(-2.01) }},
		{"presence_penalty > 2", func(c *Configuration) { c.PresencePenalty = f64(2.01) }},
		{"presence_penalty -Inf", func(c *Configuration) { c.PresencePenalty = f64(math.Inf(-1)) }},
		{"too many servers", func(c *Configuration) {
			c.Access = make([]ToolAccess, MaxServers+1)
			for i := range c.Access {
				c.Access[i] = ToolAccess{Server: fmt.Sprintf("s%d", i), Tools: []string{"t"}}
			}
		}},
		{"duplicate server", func(c *Configuration) {
			c.Access = []ToolAccess{
				{Server: "fs", Tools: []string{"read"}},
				{Server: "fs", Tools: []string{"write"}},
			}
		}},
		{"invalid server newline", func(c *Configuration) {
			c.Access = []ToolAccess{{Server: "fs\n", Tools: []string{"read"}}}
		}},
		{"empty tools grant", func(c *Configuration) {
			c.Access = []ToolAccess{{Server: "fs", Tools: nil}}
		}},
		{"wildcard tool", func(c *Configuration) {
			c.Access = []ToolAccess{{Server: "fs", Tools: []string{"*"}}}
		}},
		{"duplicate tool", func(c *Configuration) {
			c.Access = []ToolAccess{{Server: "fs", Tools: []string{"read", "read"}}}
		}},
		{"invalid tool newline", func(c *Configuration) {
			c.Access = []ToolAccess{{Server: "fs", Tools: []string{"read\n"}}}
		}},
		{"too many total tools", func(c *Configuration) {
			t1 := make([]string, 65)
			t2 := make([]string, 64)
			for i := range t1 {
				t1[i] = fmt.Sprintf("a%d", i)
			}
			for i := range t2 {
				t2[i] = fmt.Sprintf("b%d", i)
			}
			c.Access = []ToolAccess{
				{Server: "one", Tools: t1},
				{Server: "two", Tools: t2},
			}
		}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := validBaseConfig()
			tc.mutate(&c)
			if err := Validate(c, nil); !domerr.IsCode(err, domerr.CodeInvalidArgument) {
				t.Errorf("expected InvalidArgument for %q, got %v", tc.name, err)
			}
		})
	}
}

func TestApplyPatch(t *testing.T) {
	original := Configuration{
		SystemPrompt:        "original",
		Model:               "model-a",
		MaxSteps:            10,
		TimeoutSeconds:      110,
		MaxCompletionTokens: 2048,
		MaxTaskChars:        8000,
		ToolOutputChars:     12000,
		Temperature:         f64(0.7),
		Seed:                i32(123),
		Access:              []ToolAccess{{Server: "first", Tools: []string{"one"}}},
	}

	// Implicit mask preserves explicit zero/0.0 and replaces Access without appending.
	patchCfg := Configuration{
		Seed:        i32(0),
		Temperature: f64(0),
		Access:      []ToolAccess{{Server: "next", Tools: []string{"two"}}},
	}
	updated, err := ApplyPatch(original, nil, patchCfg, map[string]bool{
		FieldSeed:        true,
		FieldTemperature: true,
		FieldAccess:      true,
	})
	if err != nil {
		t.Fatalf("implicit ApplyPatch failed: %v", err)
	}
	if updated.Seed == nil || *updated.Seed != 0 {
		t.Fatalf("expected explicit zero seed, got %v", updated.Seed)
	}
	if updated.Temperature == nil || *updated.Temperature != 0 {
		t.Fatalf("expected explicit zero temperature, got %v", updated.Temperature)
	}
	if len(updated.Access) != 1 || updated.Access[0].Server != "next" || len(updated.Access[0].Tools) != 1 || updated.Access[0].Tools[0] != "two" {
		t.Fatalf("unexpected access after replace: %+v", updated.Access)
	}
	// Verify input isolation.
	patchCfg.Access[0].Tools[0] = "tampered"
	*patchCfg.Seed = 999
	if updated.Access[0].Tools[0] != "two" || *updated.Seed != 0 {
		t.Fatal("mutating patch input affected result")
	}
	if original.Seed == nil || *original.Seed != 123 || *original.Temperature != 0.7 || original.Access[0].Server != "first" {
		t.Fatal("ApplyPatch mutated original config")
	}

	// Explicit mask clears absent fields (seed, access) while preserving unmasked fields.
	cleared, err := ApplyPatch(updated, []string{FieldSeed, FieldAccess}, Configuration{}, nil)
	if err != nil {
		t.Fatalf("explicit clear ApplyPatch failed: %v", err)
	}
	if cleared.Seed != nil {
		t.Fatalf("expected seed to be cleared, got %v", *cleared.Seed)
	}
	if len(cleared.Access) != 0 {
		t.Fatalf("expected access to be cleared, got %+v", cleared.Access)
	}
	if cleared.Temperature == nil || *cleared.Temperature != 0 || cleared.Model != "model-a" {
		t.Fatalf("unmasked fields modified: %+v", cleared)
	}

	// Explicit mask with matching present field replaces value.
	explicitUpdate, err := ApplyPatch(original, []string{FieldModel, FieldMaxSteps}, Configuration{Model: "model-b", MaxSteps: 25}, map[string]bool{
		FieldModel:    true,
		FieldMaxSteps: true,
		FieldSeed:     false, // false entry ignored
	})
	if err != nil {
		t.Fatalf("explicit update failed: %v", err)
	}
	if explicitUpdate.Model != "model-b" || explicitUpdate.MaxSteps != 25 || *explicitUpdate.Seed != 123 {
		t.Fatalf("unexpected explicit update result: %+v", explicitUpdate)
	}

	// Error cases.
	badCases := []struct {
		name    string
		fields  []string
		present map[string]bool
	}{
		{"empty mask", nil, nil},
		{"only false present", nil, map[string]bool{FieldModel: false}},
		{"unknown explicit field", []string{"missing"}, nil},
		{"unknown present field", nil, map[string]bool{"missing": true}},
		{"unmasked present field", []string{FieldSeed}, map[string]bool{FieldModel: true}},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := ApplyPatch(original, tc.fields, Configuration{}, tc.present); !domerr.IsCode(err, domerr.CodeInvalidArgument) || domerr.ReasonOf(err) != domerr.ReasonInvalidPatch {
				t.Errorf("expected INVALID_PATCH for %q, got %v", tc.name, err)
			}
		})
	}
}

func TestEqualConfig(t *testing.T) {
	a := validBaseConfig()
	b := a.Clone()
	if !EqualConfig(a, b) {
		t.Fatal("clones should be equal")
	}

	// Nil vs empty Access slice should be equal.
	a.Access = nil
	b.Access = []ToolAccess{}
	if !EqualConfig(a, b) {
		t.Fatal("nil and empty access should be equal")
	}

	// NaN equality.
	a.Temperature = f64(math.NaN())
	b.Temperature = f64(math.NaN())
	if !EqualConfig(a, b) {
		t.Fatal("NaN temperature pointers should compare equal")
	}

	// Different pointer presence.
	a.Seed = i32(0)
	b.Seed = nil
	if EqualConfig(a, b) {
		t.Fatal("seed 0 and nil should not be equal")
	}

	// Different Access tools.
	b.Seed = i32(0)
	a.Access = []ToolAccess{{Server: "s", Tools: []string{"t1"}}}
	b.Access = []ToolAccess{{Server: "s", Tools: []string{"t2"}}}
	if EqualConfig(a, b) {
		t.Fatal("different tool slices should not be equal")
	}
}
