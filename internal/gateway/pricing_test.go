package gateway

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestPricingDefaultTableCoverage(t *testing.T) {
	t.Setenv(EnvModelPricingFile, "")

	table := DefaultPricingTable()
	if table.Version == "" {
		t.Fatal("expected non-empty DefaultPricingTable Version")
	}

	requiredModels := []string{
		"gpt-4o",
		"gpt-4o-mini",
		"gpt-4.1",
		"o1",
		"o3",
		"o4-mini",
		"gpt-5",
		"claude-3-5-sonnet",
		"claude-3-7-sonnet",
		"claude-sonnet-4",
		"claude-opus-4",
		"claude-haiku-4",
	}

	for _, model := range requiredModels {
		price, ok := LookupModelPrice(model)
		if !ok {
			t.Fatalf("expected default pricing for %q", model)
		}
		if price.InputPerMillionMicrocents <= 0 || price.OutputPerMillionMicrocents <= 0 {
			t.Fatalf("expected positive input/output rates for %q, got %+v", model, price)
		}
	}
}

func TestPricingLookupNormalization(t *testing.T) {
	t.Setenv(EnvModelPricingFile, "")

	cases := []struct {
		query   string
		wantKey string
		wantOK  bool
	}{
		{query: "gpt-4o", wantKey: "gpt-4o", wantOK: true},
		{query: "  OpenAI/GPT-4o  ", wantKey: "gpt-4o", wantOK: true},
		{query: "openai/gpt-4o-2024-11-20", wantKey: "gpt-4o", wantOK: true},
		{query: "gpt-4.1-2025-04-14", wantKey: "gpt-4.1", wantOK: true},
		{query: "o4-mini-2025-04-16", wantKey: "o4-mini", wantOK: true},
		{query: "gpt-5-2025-08-07", wantKey: "gpt-5", wantOK: true},
		{query: "anthropic/claude-3-5-sonnet-20241022", wantKey: "claude-3-5-sonnet", wantOK: true},
		{query: "anthropic/claude-3-5-sonnet-latest", wantKey: "claude-3-5-sonnet", wantOK: true},
		{query: "openrouter/anthropic/claude-3-7-sonnet-20250219", wantKey: "claude-3-7-sonnet", wantOK: true},
		{query: "claude-sonnet-4-20250514", wantKey: "claude-sonnet-4", wantOK: true},
		{query: "claude-opus-4-20250514", wantKey: "claude-opus-4", wantOK: true},
		{query: "claude-haiku-4-5-20251001", wantKey: "claude-haiku-4-5", wantOK: true},
		{query: "", wantOK: false},
		{query: "   ", wantOK: false},
		{query: "unknown/nonexistent-model", wantOK: false},
	}

	table := DefaultPricingTable()
	for _, tc := range cases {
		got, ok := LookupModelPrice(tc.query)
		if ok != tc.wantOK {
			t.Fatalf("LookupModelPrice(%q) ok=%v, want %v", tc.query, ok, tc.wantOK)
		}
		if !tc.wantOK {
			continue
		}
		want := table.Models[tc.wantKey]
		if got != want {
			t.Fatalf("LookupModelPrice(%q)=%+v, want %+v (from %q)", tc.query, got, want, tc.wantKey)
		}
	}
}

func TestPricingCalculateCostMicrocents(t *testing.T) {
	// claude-sonnet-4: $3/1M input, $15/1M output, $0.30/1M cache_read, $3.75/1M cache_creation.
	price := defaultPricingModels["claude-sonnet-4"]

	// Exact 1M tokens each:
	// $3.00 + $15.00 + $0.30 + $3.75 = $22.05 = 22,050,000 microcents.
	got := CalculateCostMicrocents(price, 1_000_000, 1_000_000, 1_000_000, 1_000_000)
	const wantExact int64 = 22_050_000
	if got != wantExact {
		t.Fatalf("1M each cost=%d, want %d", got, wantExact)
	}

	// Verify 1 USD cent = 10,000 microcents with gpt-4o ($2.50/1M input, $10/1M output).
	gpt4o := defaultPricingModels["gpt-4o"]
	// 4,000 input tokens at $2.50/1M = $0.01 = 1 cent = 10,000 microcents.
	if c := CalculateCostMicrocents(gpt4o, 4_000, 0, 0, 0); c != MicrocentsPerCent {
		t.Fatalf("4k gpt-4o input tokens cost=%d, want %d", c, MicrocentsPerCent)
	}

	// Sub-million precision across components without premature per-component truncation:
	// 1 input (3_000_000) + 1 output (15_000_000) + 1 cache_read (300_000) + 1 cache_creation (3_750_000)
	// = 22_050_000 / 1_000_000 = 22 microcents.
	if c := CalculateCostMicrocents(price, 1, 1, 1, 1); c != 22 {
		t.Fatalf("1 token each cost=%d, want 22", c)
	}

	// Zero and negative inputs clamp to zero.
	if c := CalculateCostMicrocents(price, -100, -50, 0, -1); c != 0 {
		t.Fatalf("negative token cost=%d, want 0", c)
	}

	// Large token counts use big.Int fallback without int64 overflow.
	// 1_000_000_000_000 (1e12) input tokens at $15/1M (15_000_000) = 15_000_000_000_000 microcents.
	opus := defaultPricingModels["claude-opus-4"]
	if c := CalculateCostMicrocents(opus, 1_000_000_000_000, 0, 0, 0); c != 15_000_000_000_000 {
		t.Fatalf("large token cost=%d, want 15000000000000", c)
	}
}

func TestPricingRuntimeOverrideJSON(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "pricing.json")
	payload := `{
  "version": "custom-json-v1",
  "models": {
    "gpt-4o": {
      "input": 2000000,
      "output": 8000000,
      "cache_read": 1000000,
      "cache_creation": 0
    },
    "custom-model-x": {
      "input": 500000,
      "output": 1500000,
      "cache_read": 50000,
      "cache_creation": 625000
    }
  }
}`
	if err := os.WriteFile(path, []byte(payload), 0o600); err != nil {
		t.Fatalf("write json pricing file: %v", err)
	}
	t.Setenv(EnvModelPricingFile, path)

	table, err := LoadPricingTableFromEnv()
	if err != nil {
		t.Fatalf("LoadPricingTableFromEnv() error = %v", err)
	}
	if table.Version != "custom-json-v1" {
		t.Fatalf("Version = %q, want custom-json-v1", table.Version)
	}

	got4o, ok := LookupModelPrice("openai/gpt-4o-2024-11-20")
	if !ok || got4o.InputPerMillionMicrocents != 2_000_000 {
		t.Fatalf("overridden gpt-4o = %+v (ok=%v), want input=2000000", got4o, ok)
	}

	gotCustom, ok := LookupModelPrice("custom-model-x")
	if !ok || gotCustom.CacheCreationPerMillionMicrocents != 625_000 {
		t.Fatalf("custom-model-x = %+v (ok=%v), want cache_creation=625000", gotCustom, ok)
	}

	// Un-overridden defaults remain available.
	if _, ok := LookupModelPrice("claude-sonnet-4"); !ok {
		t.Fatal("expected un-overridden default claude-sonnet-4 to remain available")
	}
}

func TestPricingRuntimeOverrideYAMLAndReload(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "pricing.yaml")
	yamlV1 := `
version: custom-yaml-v1
models:
  openai/gpt-4o-2024-11-20:
    input: 3333333
    output: 9999999
    cache_read: 1111111
    cache_creation: 0
`
	if err := os.WriteFile(path, []byte(yamlV1), 0o600); err != nil {
		t.Fatalf("write yaml pricing file: %v", err)
	}
	t.Setenv(EnvModelPricingFile, path)

	// Exact prefixed+dated key should take precedence over normalized fallback.
	exact, ok := LookupModelPrice("openai/gpt-4o-2024-11-20")
	if !ok || exact.InputPerMillionMicrocents != 3_333_333 {
		t.Fatalf("exact override = %+v (ok=%v), want input=3333333", exact, ok)
	}
	base, ok := LookupModelPrice("gpt-4o")
	if !ok || base.InputPerMillionMicrocents != 2_500_000 {
		t.Fatalf("base gpt-4o = %+v (ok=%v), want default input=2500000", base, ok)
	}

	// Update file with a different size and mtime to verify cache invalidation.
	yamlV2 := `
version: custom-yaml-v2
models:
  openai/gpt-4o-2024-11-20:
    input: 4444444
    output: 9999999
    cache_read: 1111111
    cache_creation: 0
  extra-yaml-model:
    input: 100000
    output: 200000
`
	if err := os.WriteFile(path, []byte(yamlV2), 0o600); err != nil {
		t.Fatalf("rewrite yaml pricing file: %v", err)
	}
	future := time.Now().Add(2 * time.Second)
	if err := os.Chtimes(path, future, future); err != nil {
		t.Fatalf("chtimes: %v", err)
	}

	reloaded, ok := LookupModelPrice("openai/gpt-4o-2024-11-20")
	if !ok || reloaded.InputPerMillionMicrocents != 4_444_444 {
		t.Fatalf("reloaded override = %+v (ok=%v), want input=4444444", reloaded, ok)
	}
	if _, ok := LookupModelPrice("extra-yaml-model"); !ok {
		t.Fatal("expected extra-yaml-model after reload")
	}
}

func TestPricingOverrideValidationErrors(t *testing.T) {
	dir := t.TempDir()

	negPath := filepath.Join(dir, "negative.json")
	if err := os.WriteFile(negPath, []byte(`{"models":{"gpt-4o":{"input":-1,"output":100}}}`), 0o600); err != nil {
		t.Fatalf("write negative file: %v", err)
	}
	t.Setenv(EnvModelPricingFile, negPath)
	if _, err := LoadPricingTableFromEnv(); err == nil {
		t.Fatal("expected error for negative rate")
	}
	// LookupModelPrice falls back safely to embedded defaults on invalid override.
	if price, ok := LookupModelPrice("gpt-4o"); !ok || price.InputPerMillionMicrocents != 2_500_000 {
		t.Fatalf("fallback gpt-4o = %+v (ok=%v), want default", price, ok)
	}

	emptyModelsPath := filepath.Join(dir, "empty.yaml")
	if err := os.WriteFile(emptyModelsPath, []byte("version: v1\nmodels: {}\n"), 0o600); err != nil {
		t.Fatalf("write empty file: %v", err)
	}
	if _, err := LoadPricingTable(emptyModelsPath); err == nil {
		t.Fatal("expected error for empty models map")
	}

	t.Setenv(EnvModelPricingFile, filepath.Join(dir, "missing.json"))
	if _, err := LoadPricingTableFromEnv(); err == nil {
		t.Fatal("expected error for missing file")
	}
}
