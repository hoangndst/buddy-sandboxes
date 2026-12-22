package credentials

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"
)

// DiscoveredCapabilities captures server-probed wire-protocol support for an
// OpenAI-compatible credential endpoint. It is stored separately from
// user-editable options so PATCH updates cannot accidentally erase it.
type DiscoveredCapabilities struct {
	ChatCompletions    string    `json:"chatCompletions,omitempty"`
	ResponsesAPI       string    `json:"responsesApi,omitempty"`
	SupportedAPIModes  []string  `json:"supportedApiModes,omitempty"`
	RecommendedAPIMode string    `json:"recommendedApiMode,omitempty"`
	ProbedAt           time.Time `json:"probedAt,omitempty"`
}

// APIModeCompatibility describes whether a harness and credential can talk
// over a shared OpenAI wire protocol.
type APIModeCompatibility struct {
	Compatible          bool     `json:"compatible"`
	Status              string   `json:"status"` // "compatible" | "incompatible" | "unknown"
	ResolvedMode        string   `json:"resolvedMode,omitempty"`
	HarnessSupported    []string `json:"harnessSupported,omitempty"`
	CredentialSupported []string `json:"credentialSupported,omitempty"`
	Reason              string   `json:"reason,omitempty"`
}

var apiModePreferenceOrder = []string{APIModeResponses, APIModeChatCompletions}

// IsOpenAIDefaultHost reports whether baseURL is empty or points to api.openai.com.
func IsOpenAIDefaultHost(baseURL string) bool {
	trimmed := strings.TrimSpace(baseURL)
	if trimmed == "" {
		return true
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return false
	}
	return strings.EqualFold(u.Hostname(), "api.openai.com")
}

func normalizeAPIModeList(modes []string) []string {
	out := make([]string, 0, len(modes))
	for _, raw := range modes {
		m := strings.ToLower(strings.TrimSpace(raw))
		if m != APIModeResponses && m != APIModeChatCompletions {
			continue
		}
		if !slices.Contains(out, m) {
			out = append(out, m)
		}
	}
	return out
}

func pickPreferredMode(candidates []string, preferred string) string {
	pref := strings.ToLower(strings.TrimSpace(preferred))
	if pref != "" && slices.Contains(candidates, pref) {
		return pref
	}
	for _, mode := range apiModePreferenceOrder {
		if slices.Contains(candidates, mode) {
			return mode
		}
	}
	if len(candidates) > 0 {
		return candidates[0]
	}
	return ""
}

// ResolveAPIModeCompatibility intersects harness-declared API modes with
// credential-pinned or discovered API modes using global preference order
// (responses > chat_completions). Zero harness-name branching is used.
func ResolveAPIModeCompatibility(
	harnessSupported []string,
	harnessPreferred string,
	credAPIMode string,
	credDiscovered []string,
	credBaseURL string,
) APIModeCompatibility {
	hModes := normalizeAPIModeList(harnessSupported)
	pinned := strings.ToLower(strings.TrimSpace(credAPIMode))

	var cModes []string
	switch pinned {
	case APIModeResponses, APIModeChatCompletions:
		cModes = []string{pinned}
	default:
		if disc := normalizeAPIModeList(credDiscovered); len(disc) > 0 {
			cModes = disc
		} else if IsOpenAIDefaultHost(credBaseURL) {
			cModes = []string{APIModeResponses, APIModeChatCompletions}
		}
	}

	result := APIModeCompatibility{
		Compatible:          true,
		Status:              "compatible",
		HarnessSupported:    hModes,
		CredentialSupported: cModes,
	}

	// Legacy / unspecified harness accepts any OpenAI-compatible credential.
	if len(hModes) == 0 {
		result.ResolvedMode = pickPreferredMode(cModes, "")
		return result
	}

	// Unprobed custom credential: allow execution using harness preference.
	if len(cModes) == 0 {
		result.Status = "unknown"
		result.ResolvedMode = pickPreferredMode(hModes, harnessPreferred)
		return result
	}

	intersection := make([]string, 0, len(hModes))
	for _, m := range hModes {
		if slices.Contains(cModes, m) {
			intersection = append(intersection, m)
		}
	}
	if len(intersection) == 0 {
		result.Compatible = false
		result.Status = "incompatible"
		result.Reason = fmt.Sprintf(
			"harness requires %s; credential supports %s",
			strings.Join(hModes, " or "),
			strings.Join(cModes, " or "),
		)
		return result
	}

	result.ResolvedMode = pickPreferredMode(intersection, harnessPreferred)
	return result
}

// SaveDiscoveredCapabilities persists server-probed wire-protocol capabilities
// for a credential without modifying user-editable options.
func (s *Store) SaveDiscoveredCapabilities(ctx context.Context, id string, caps DiscoveredCapabilities) error {
	if strings.TrimSpace(id) == "" {
		return nil
	}
	if caps.ProbedAt.IsZero() {
		caps.ProbedAt = s.now().UTC()
	}
	raw, err := json.Marshal(caps)
	if err != nil {
		return fmt.Errorf("marshal discovered capabilities: %w", err)
	}
	_, err = s.pool.Exec(ctx,
		`UPDATE service_credentials SET discovered_capabilities = $2::jsonb WHERE id = $1`,
		strings.TrimSpace(id), string(raw),
	)
	if err != nil {
		return fmt.Errorf("save discovered capabilities: %w", err)
	}
	return nil
}

// SaveDiscoveredCapabilitiesForBaseURL persists probe capabilities only when the
// stored baseUrl still matches the endpoint that was probed.
func (s *Store) SaveDiscoveredCapabilitiesForBaseURL(
	ctx context.Context,
	id string,
	expectedBaseURL string,
	caps DiscoveredCapabilities,
) error {
	if strings.TrimSpace(id) == "" {
		return nil
	}
	if caps.ProbedAt.IsZero() {
		caps.ProbedAt = s.now().UTC()
	}
	raw, err := json.Marshal(caps)
	if err != nil {
		return fmt.Errorf("marshal discovered capabilities: %w", err)
	}
	_, err = s.pool.Exec(ctx,
		`UPDATE service_credentials
		 SET discovered_capabilities = $2::jsonb
		 WHERE id = $1 AND COALESCE(options->>'baseUrl', '') = $3`,
		strings.TrimSpace(id), string(raw), strings.TrimSpace(expectedBaseURL),
	)
	if err != nil {
		return fmt.Errorf("save discovered capabilities: %w", err)
	}
	return nil
}

// ClearDiscoveredCapabilities removes stale probe metadata when a credential's
// base URL or secret changes.
func (s *Store) ClearDiscoveredCapabilities(ctx context.Context, id string) error {
	if strings.TrimSpace(id) == "" {
		return nil
	}
	_, err := s.pool.Exec(ctx,
		`UPDATE service_credentials SET discovered_capabilities = NULL WHERE id = $1`,
		strings.TrimSpace(id),
	)
	if err != nil {
		return fmt.Errorf("clear discovered capabilities: %w", err)
	}
	return nil
}
