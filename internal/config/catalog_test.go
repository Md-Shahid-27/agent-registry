package config

import "testing"

func TestCatalogOptIn(t *testing.T) {
	clearConfigEnv(t)
	t.Setenv("AGENT_REGISTRY_CONFIG", "")
	t.Setenv("REGISTRY_STORAGE_DRIVER", "memory")
	for _, raw := range []string{"true", "false", "typo"} {
		t.Setenv("REGISTRY_ALLOW_UNRESTRICTED_MODELS", raw)
		cfg, err := Load("")
		if (err != nil) != (raw == "typo") || cfg.Catalog.AllowUnrestricted != (raw == "true") {
			t.Fatalf("unexpected policy for %q: %v", raw, err)
		}
	}
}
