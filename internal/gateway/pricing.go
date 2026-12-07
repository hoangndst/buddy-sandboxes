package gateway

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/big"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"

	"gopkg.in/yaml.v3"
)

const (
	// EnvModelPricingFile is the optional runtime override path (JSON or YAML)
	// for the model pricing table.
	EnvModelPricingFile = "BUDDY_MODEL_PRICING_FILE"

	// DefaultPricingTableVersion identifies the embedded pricing table revision.
	DefaultPricingTableVersion = "2026-12-01"

	// MicrocentsPerCent is the number of microcents in one USD cent.
	MicrocentsPerCent int64 = 10_000

	// MicrocentsPerUSD is the number of microcents in one US dollar.
	MicrocentsPerUSD int64 = 1_000_000

	tokensPerMillion int64 = 1_000_000
)

// ModelPrice holds per-1M-token rates in integer microcents
// (1 USD cent = 10,000 microcents; $1 = 1,000,000 microcents).
type ModelPrice struct {
	InputPerMillionMicrocents         int64 `json:"input" yaml:"input"`
	OutputPerMillionMicrocents        int64 `json:"output" yaml:"output"`
	CacheReadPerMillionMicrocents     int64 `json:"cache_read" yaml:"cache_read"`
	CacheCreationPerMillionMicrocents int64 `json:"cache_creation" yaml:"cache_creation"`
}

// PricingTable is a versioned mapping from normalized model identifiers to
// their per-1M-token microcent rates.
type PricingTable struct {
	Version string                `json:"version" yaml:"version"`
	Models  map[string]ModelPrice `json:"models" yaml:"models"`
}

var (
	dashDateSuffixPattern    = regexp.MustCompile(`-\d{4}-\d{2}-\d{2}$`)
	compactDateSuffixPattern = regexp.MustCompile(`-\d{8}$`)
)

// defaultPricingModels is the embedded baseline pricing table.
// Rates are expressed in microcents per 1,000,000 tokens ($1.00 = 1,000,000).
var defaultPricingModels = map[string]ModelPrice{
	// OpenAI
	"gpt-4o": {
		InputPerMillionMicrocents:     2_500_000,
		OutputPerMillionMicrocents:    10_000_000,
		CacheReadPerMillionMicrocents: 1_250_000,
	},
	"gpt-4o-mini": {
		InputPerMillionMicrocents:     150_000,
		OutputPerMillionMicrocents:    600_000,
		CacheReadPerMillionMicrocents: 75_000,
	},
	"gpt-4.1": {
		InputPerMillionMicrocents:     2_000_000,
		OutputPerMillionMicrocents:    8_000_000,
		CacheReadPerMillionMicrocents: 500_000,
	},
	"gpt-4.1-mini": {
		InputPerMillionMicrocents:     400_000,
		OutputPerMillionMicrocents:    1_600_000,
		CacheReadPerMillionMicrocents: 100_000,
	},
	"gpt-4.1-nano": {
		InputPerMillionMicrocents:     100_000,
		OutputPerMillionMicrocents:    400_000,
		CacheReadPerMillionMicrocents: 25_000,
	},
	"o1": {
		InputPerMillionMicrocents:     15_000_000,
		OutputPerMillionMicrocents:    60_000_000,
		CacheReadPerMillionMicrocents: 7_500_000,
	},
	"o1-mini": {
		InputPerMillionMicrocents:     1_100_000,
		OutputPerMillionMicrocents:    4_400_000,
		CacheReadPerMillionMicrocents: 550_000,
	},
	"o3": {
		InputPerMillionMicrocents:     2_000_000,
		OutputPerMillionMicrocents:    8_000_000,
		CacheReadPerMillionMicrocents: 500_000,
	},
	"o3-mini": {
		InputPerMillionMicrocents:     1_100_000,
		OutputPerMillionMicrocents:    4_400_000,
		CacheReadPerMillionMicrocents: 550_000,
	},
	"o4-mini": {
		InputPerMillionMicrocents:     1_100_000,
		OutputPerMillionMicrocents:    4_400_000,
		CacheReadPerMillionMicrocents: 275_000,
	},
	"gpt-5": {
		InputPerMillionMicrocents:     1_250_000,
		OutputPerMillionMicrocents:    10_000_000,
		CacheReadPerMillionMicrocents: 125_000,
	},
	"gpt-5-mini": {
		InputPerMillionMicrocents:     250_000,
		OutputPerMillionMicrocents:    2_000_000,
		CacheReadPerMillionMicrocents: 25_000,
	},
	"gpt-5-nano": {
		InputPerMillionMicrocents:     50_000,
		OutputPerMillionMicrocents:    400_000,
		CacheReadPerMillionMicrocents: 5_000,
	},

	// Anthropic
	"claude-3-5-sonnet": {
		InputPerMillionMicrocents:         3_000_000,
		OutputPerMillionMicrocents:        15_000_000,
		CacheReadPerMillionMicrocents:     300_000,
		CacheCreationPerMillionMicrocents: 3_750_000,
	},
	"claude-3-5-haiku": {
		InputPerMillionMicrocents:         800_000,
		OutputPerMillionMicrocents:        4_000_000,
		CacheReadPerMillionMicrocents:     80_000,
		CacheCreationPerMillionMicrocents: 1_000_000,
	},
	"claude-3-7-sonnet": {
		InputPerMillionMicrocents:         3_000_000,
		OutputPerMillionMicrocents:        15_000_000,
		CacheReadPerMillionMicrocents:     300_000,
		CacheCreationPerMillionMicrocents: 3_750_000,
	},
	"claude-sonnet-4": {
		InputPerMillionMicrocents:         3_000_000,
		OutputPerMillionMicrocents:        15_000_000,
		CacheReadPerMillionMicrocents:     300_000,
		CacheCreationPerMillionMicrocents: 3_750_000,
	},
	"claude-sonnet-4-5": {
		InputPerMillionMicrocents:         3_000_000,
		OutputPerMillionMicrocents:        15_000_000,
		CacheReadPerMillionMicrocents:     300_000,
		CacheCreationPerMillionMicrocents: 3_750_000,
	},
	"claude-opus-4": {
		InputPerMillionMicrocents:         15_000_000,
		OutputPerMillionMicrocents:        75_000_000,
		CacheReadPerMillionMicrocents:     1_500_000,
		CacheCreationPerMillionMicrocents: 18_750_000,
	},
	"claude-opus-4-1": {
		InputPerMillionMicrocents:         15_000_000,
		OutputPerMillionMicrocents:        75_000_000,
		CacheReadPerMillionMicrocents:     1_500_000,
		CacheCreationPerMillionMicrocents: 18_750_000,
	},
	"claude-haiku-4": {
		InputPerMillionMicrocents:         800_000,
		OutputPerMillionMicrocents:        4_000_000,
		CacheReadPerMillionMicrocents:     80_000,
		CacheCreationPerMillionMicrocents: 1_000_000,
	},
	"claude-haiku-4-5": {
		InputPerMillionMicrocents:         1_000_000,
		OutputPerMillionMicrocents:        5_000_000,
		CacheReadPerMillionMicrocents:     100_000,
		CacheCreationPerMillionMicrocents: 1_250_000,
	},
}

var defaultPricingTable = &PricingTable{
	Version: DefaultPricingTableVersion,
	Models:  defaultPricingModels,
}

type cachedPricingTable struct {
	mu      sync.RWMutex
	path    string
	modTime time.Time
	size    int64
	table   *PricingTable
}

var envPricingCache cachedPricingTable

// DefaultPricingTable returns a copy of the embedded default pricing table.
func DefaultPricingTable() *PricingTable {
	return clonePricingTable(defaultPricingTable)
}

func clonePricingTable(src *PricingTable) *PricingTable {
	models := make(map[string]ModelPrice, len(src.Models))
	for k, v := range src.Models {
		models[k] = v
	}
	return &PricingTable{
		Version: src.Version,
		Models:  models,
	}
}

// ParsePricingTable parses a JSON or YAML pricing table and merges its entries
// on top of the embedded default pricing table.
func ParsePricingTable(data []byte) (*PricingTable, error) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return nil, errors.New("pricing table payload is empty")
	}

	var override PricingTable
	if trimmed[0] == '{' {
		if err := json.Unmarshal(trimmed, &override); err != nil {
			return nil, fmt.Errorf("parse pricing table json: %w", err)
		}
	} else {
		if err := yaml.Unmarshal(trimmed, &override); err != nil {
			return nil, fmt.Errorf("parse pricing table yaml: %w", err)
		}
	}

	if len(override.Models) == 0 {
		return nil, errors.New("pricing table contains no models")
	}

	merged := DefaultPricingTable()
	if v := strings.TrimSpace(override.Version); v != "" {
		merged.Version = v
	}
	for rawName, price := range override.Models {
		name := normalizeModelKey(rawName)
		if name == "" {
			return nil, errors.New("pricing table contains an empty model name")
		}
		if err := validateModelPrice(name, price); err != nil {
			return nil, err
		}
		merged.Models[name] = price
	}
	return merged, nil
}

// LoadPricingTable reads a JSON or YAML pricing override file from path and
// merges it onto the embedded default pricing table.
func LoadPricingTable(path string) (*PricingTable, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read pricing table %q: %w", path, err)
	}
	return ParsePricingTable(data)
}

// LoadPricingTableFromEnv loads the pricing table configured by
// BUDDY_MODEL_PRICING_FILE, or returns the embedded default table if unset.
func LoadPricingTableFromEnv() (*PricingTable, error) {
	path := strings.TrimSpace(os.Getenv(EnvModelPricingFile))
	if path == "" {
		return DefaultPricingTable(), nil
	}

	info, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("stat pricing table %q: %w", path, err)
	}

	envPricingCache.mu.RLock()
	if envPricingCache.table != nil &&
		envPricingCache.path == path &&
		envPricingCache.modTime.Equal(info.ModTime()) &&
		envPricingCache.size == info.Size() {
		cached := envPricingCache.table
		envPricingCache.mu.RUnlock()
		return cached, nil
	}
	envPricingCache.mu.RUnlock()

	table, err := LoadPricingTable(path)
	if err != nil {
		return nil, err
	}

	envPricingCache.mu.Lock()
	envPricingCache.path = path
	envPricingCache.modTime = info.ModTime()
	envPricingCache.size = info.Size()
	envPricingCache.table = table
	envPricingCache.mu.Unlock()

	return table, nil
}

func activePricingTable() *PricingTable {
	if strings.TrimSpace(os.Getenv(EnvModelPricingFile)) == "" {
		return defaultPricingTable
	}
	table, err := LoadPricingTableFromEnv()
	if err != nil {
		return defaultPricingTable
	}
	return table
}

// LookupModelPrice resolves a model's pricing using the active pricing table
// (embedded defaults plus any valid BUDDY_MODEL_PRICING_FILE overrides).
func LookupModelPrice(model string) (ModelPrice, bool) {
	return activePricingTable().Lookup(model)
}

// Lookup resolves a model's pricing from this PricingTable, normalizing
// casing, provider prefixes (such as openai/ or anthropic/), and date/latest
// suffixes.
func (t *PricingTable) Lookup(model string) (ModelPrice, bool) {
	if t == nil || len(t.Models) == 0 {
		return ModelPrice{}, false
	}

	normalized := normalizeModelKey(model)
	if normalized == "" {
		return ModelPrice{}, false
	}

	if price, ok := t.Models[normalized]; ok {
		return price, true
	}

	withoutProvider := stripProviderPrefix(normalized)
	if withoutProvider != normalized {
		if price, ok := t.Models[withoutProvider]; ok {
			return price, true
		}
	}

	for _, candidate := range []string{normalized, withoutProvider} {
		if stripped := stripVersionSuffix(candidate); stripped != "" && stripped != candidate {
			if price, ok := t.Models[stripped]; ok {
				return price, true
			}
		}
	}

	return ModelPrice{}, false
}

// CalculateCostMicrocents computes the total cost in integer microcents for
// the given token counts using integer arithmetic (truncating fractional
// microcents after summing all token components). Negative token counts or
// rates are clamped to zero.
func CalculateCostMicrocents(
	price ModelPrice,
	inputTokens, outputTokens, cacheReadTokens, cacheCreationTokens int64,
) int64 {
	terms := [4]struct {
		tokens int64
		rate   int64
	}{
		{tokens: clampNonNegative(inputTokens), rate: clampNonNegative(price.InputPerMillionMicrocents)},
		{tokens: clampNonNegative(outputTokens), rate: clampNonNegative(price.OutputPerMillionMicrocents)},
		{tokens: clampNonNegative(cacheReadTokens), rate: clampNonNegative(price.CacheReadPerMillionMicrocents)},
		{tokens: clampNonNegative(cacheCreationTokens), rate: clampNonNegative(price.CacheCreationPerMillionMicrocents)},
	}

	var totalScaled int64
	for _, term := range terms {
		if term.tokens == 0 || term.rate == 0 {
			continue
		}
		if term.tokens > math.MaxInt64/term.rate {
			return calculateCostMicrocentsBig(terms[:])
		}
		prod := term.tokens * term.rate
		if totalScaled > math.MaxInt64-prod {
			return calculateCostMicrocentsBig(terms[:])
		}
		totalScaled += prod
	}

	return totalScaled / tokensPerMillion
}

func calculateCostMicrocentsBig(terms []struct {
	tokens int64
	rate   int64
}) int64 {
	sum := new(big.Int)
	var a, b, prod big.Int
	for _, term := range terms {
		if term.tokens == 0 || term.rate == 0 {
			continue
		}
		a.SetInt64(term.tokens)
		b.SetInt64(term.rate)
		prod.Mul(&a, &b)
		sum.Add(sum, &prod)
	}
	sum.Div(sum, big.NewInt(tokensPerMillion))
	if !sum.IsInt64() {
		return math.MaxInt64
	}
	return sum.Int64()
}

func clampNonNegative(v int64) int64 {
	if v < 0 {
		return 0
	}
	return v
}

func validateModelPrice(model string, price ModelPrice) error {
	if price.InputPerMillionMicrocents < 0 ||
		price.OutputPerMillionMicrocents < 0 ||
		price.CacheReadPerMillionMicrocents < 0 ||
		price.CacheCreationPerMillionMicrocents < 0 {
		return fmt.Errorf("pricing for model %q cannot have negative rates", model)
	}
	return nil
}

func normalizeModelKey(model string) string {
	return strings.ToLower(strings.TrimSpace(model))
}

func stripProviderPrefix(model string) string {
	if idx := strings.LastIndex(model, "/"); idx >= 0 && idx+1 < len(model) {
		return model[idx+1:]
	}
	return model
}

func stripVersionSuffix(model string) string {
	s := strings.TrimSuffix(model, "-latest")
	s = dashDateSuffixPattern.ReplaceAllString(s, "")
	s = compactDateSuffixPattern.ReplaceAllString(s, "")
	return s
}
