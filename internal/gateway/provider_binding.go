package gateway

import (
	"context"
	"fmt"
	"net/http"
	"time"

	sandboxesv1alpha1 "github.com/hoangndst/buddy-sandboxes/api/v1alpha1"
	"github.com/hoangndst/buddy-sandboxes/internal/controlplane"
	"github.com/hoangndst/buddy-sandboxes/internal/credentials"
	corev1 "k8s.io/api/core/v1"
)

// ProviderBindingError wraps an error with an HTTP status code for gateway handlers.
type ProviderBindingError struct {
	StatusCode int
	Message    string
	Err        error
}

func (e *ProviderBindingError) Error() string {
	if e.Err != nil {
		return fmt.Sprintf("%s: %v", e.Message, e.Err)
	}
	return e.Message
}

func (e *ProviderBindingError) Unwrap() error {
	return e.Err
}

const (
	defaultProviderCapabilityTTL = 7 * 24 * time.Hour
	maxProviderCapabilityTTL     = 30 * 24 * time.Hour
)

// ProviderBindingParams contains the parameters needed to bind a provider credential and broker capability to a sandbox.
type ProviderBindingParams struct {
	UserID                   string
	Namespace                string
	SandboxName              string
	CreationID               string
	Provider                 string
	CredentialID             string
	CredentialKey            string
	Model                    string
	TaskID                   string
	ExecutionID              string
	HarnessSupportedAPIModes []string
	HarnessPreferredAPIMode  string
	MaxDurationSeconds       *int64
	ProviderTokenTTLSeconds  *int64
	ExpiresAt                *time.Time
}

type taskAwareCapabilityIssuer interface {
	IssuePendingWithTask(ctx context.Context, userID, namespace, sandboxName, creationID, service, credentialKey string, expiresAt time.Time, routes []string, taskID, executionID string) (string, []byte, error)
}

const providerModeBroker = "broker"

// BuildProviderBinding validates provider credentials, configures environment variables,
// enables API broker networking, and issues a pending capability token for the sandbox.
// It returns the capability hash if a capability was issued, or nil if no provider was requested.
func BuildProviderBinding(
	ctx context.Context,
	providerCreds credentials.ProviderCredentialPolicy,
	brokerCaps credentials.ProviderCapabilityLifecycle,
	params ProviderBindingParams,
	sbx *sandboxesv1alpha1.Sandbox,
) ([]byte, error) {
	if params.Provider == "" && params.CredentialID == "" {
		return nil, nil
	}
	if providerCreds == nil || brokerCaps == nil {
		return nil, &ProviderBindingError{
			StatusCode: http.StatusServiceUnavailable,
			Message:    "Provider credential store is unavailable",
		}
	}

	resolvedMeta, resolvedByID, err := resolveProviderBindingCredential(ctx, providerCreds, &params)
	if err != nil {
		return nil, err
	}

	providerService, providerSupported := credentials.LookupService(params.Provider)
	if !providerSupported || providerService.Kind != credentials.ServiceKindProvider {
		return nil, &ProviderBindingError{
			StatusCode: http.StatusBadRequest,
			Message:    fmt.Sprintf("Unsupported provider %q", params.Provider),
		}
	}

	type namespaceProviderPolicy interface {
		HasForSandboxInNamespace(context.Context, string, string, string, string, string) (bool, error)
		GetRecordForSandboxInNamespace(context.Context, string, string, string, string, string) (credentials.Record, error)
	}
	if !resolvedByID {
		var exists bool
		if nsPolicy, ok := providerCreds.(namespaceProviderPolicy); ok {
			exists, err = nsPolicy.HasForSandboxInNamespace(ctx, params.UserID, params.Namespace, params.Provider, params.SandboxName, params.CredentialKey)
		} else {
			exists, err = providerCreds.HasForSandbox(ctx, params.UserID, params.Provider, params.SandboxName, params.CredentialKey)
		}
		if err != nil {
			return nil, &ProviderBindingError{
				StatusCode: http.StatusServiceUnavailable,
				Message:    "Provider credential store is unavailable",
				Err:        err,
			}
		}
		if !exists {
			return nil, &ProviderBindingError{
				StatusCode: http.StatusConflict,
				Message:    "Provider credential is not configured; run buddy-sbx secret set first",
			}
		}
	}

	expiresAt := resolveProviderCapabilityExpiresAt(time.Now(), params)

	routes := []string{providerService.BrokerRoute}
	if providerService.BaseURLEnvironment != "" {
		sbx.Spec.Env = append(sbx.Spec.Env, corev1.EnvVar{
			Name:  providerService.BaseURLEnvironment,
			Value: providerService.ClientBaseURLFor(controlplane.LoadFromEnv().APIInternalURL),
		})
	}
	if err := appendOpenAIAPIModeEnv(sbx, params, resolvedMeta); err != nil {
		return nil, err
	}

	if providerService.SupportsDefaultModel {
		effectiveModel := params.Model
		if effectiveModel == "" {
			if resolvedByID {
				effectiveModel = resolvedMeta.DefaultModel
			} else {
				var rec credentials.Record
				var recErr error
				if nsPolicy, ok := providerCreds.(namespaceProviderPolicy); ok {
					rec, recErr = nsPolicy.GetRecordForSandboxInNamespace(ctx, params.UserID, params.Namespace, params.Provider, params.SandboxName, params.CredentialKey)
				} else {
					rec, recErr = providerCreds.GetRecordForSandbox(ctx, params.UserID, params.Provider, params.SandboxName, params.CredentialKey)
				}
				if recErr == nil && rec.DefaultModel != "" {
					effectiveModel = rec.DefaultModel
				}
			}
		}
		if effectiveModel != "" {
			if err := credentials.ValidateModelName(effectiveModel); err != nil {
				return nil, &ProviderBindingError{
					StatusCode: http.StatusBadRequest,
					Message:    err.Error(),
					Err:        err,
				}
			}
			sbx.Spec.Env = append(sbx.Spec.Env, corev1.EnvVar{
				Name:  providerService.ModelEnvironment,
				Value: effectiveModel,
			})
		}
	}

	var (
		token string
		hash  []byte
	)
	if params.CredentialID != "" {
		type credentialIDCapabilityIssuer interface {
			IssuePendingWithCredentialID(context.Context, string, string, string, string, string, string, string, time.Time, []string, string, string) (string, []byte, error)
		}
		issuer, ok := brokerCaps.(credentialIDCapabilityIssuer)
		if !ok {
			return nil, &ProviderBindingError{
				StatusCode: http.StatusServiceUnavailable,
				Message:    "Broker capability store does not support credentialId binding",
			}
		}
		token, hash, err = issuer.IssuePendingWithCredentialID(ctx, params.UserID, params.Namespace, params.SandboxName, params.CreationID, params.Provider, params.CredentialID, params.CredentialKey, expiresAt, routes, params.TaskID, params.ExecutionID)
	} else if params.TaskID != "" || params.ExecutionID != "" {
		if issuer, ok := brokerCaps.(taskAwareCapabilityIssuer); ok {
			token, hash, err = issuer.IssuePendingWithTask(ctx, params.UserID, params.Namespace, params.SandboxName, params.CreationID, params.Provider, params.CredentialKey, expiresAt, routes, params.TaskID, params.ExecutionID)
		} else {
			token, hash, err = brokerCaps.IssuePending(ctx, params.UserID, params.Namespace, params.SandboxName, params.CreationID, params.Provider, params.CredentialKey, expiresAt, routes)
		}
	} else {
		token, hash, err = brokerCaps.IssuePending(ctx, params.UserID, params.Namespace, params.SandboxName, params.CreationID, params.Provider, params.CredentialKey, expiresAt, routes)
	}
	if err != nil {
		return nil, &ProviderBindingError{
			StatusCode: http.StatusServiceUnavailable,
			Message:    "Unable to create provider capability",
			Err:        err,
		}
	}

	sbx.Spec.Env = append(sbx.Spec.Env,
		corev1.EnvVar{Name: providerService.ValueEnvironment, Value: token},
		corev1.EnvVar{Name: "BUDDY_PROVIDER_MODE", Value: providerModeBroker},
	)
	sbx.Spec.Network.AllowAPIBroker = true
	if params.CredentialID != "" {
		if sbx.Annotations == nil {
			sbx.Annotations = make(map[string]string)
		}
		sbx.Annotations[sandboxCredentialIDAnnotation] = params.CredentialID
	}

	return hash, nil
}

// BuildTurnProviderEnv validates credentials and issues a per-turn broker capability,
// returning the environment variables for TaskSpec.ProviderEnv without mutating Sandbox.Spec.Env.
func BuildTurnProviderEnv(
	ctx context.Context,
	providerCreds credentials.ProviderCredentialPolicy,
	brokerCaps credentials.ProviderCapabilityLifecycle,
	params ProviderBindingParams,
) (map[string]string, []byte, error) {
	if params.Provider == "" && params.CredentialID == "" {
		return nil, nil, nil
	}
	if providerCreds == nil || brokerCaps == nil {
		return nil, nil, &ProviderBindingError{
			StatusCode: http.StatusServiceUnavailable,
			Message:    "Provider credential store is unavailable",
		}
	}

	resolvedMeta, resolvedByID, err := resolveProviderBindingCredential(ctx, providerCreds, &params)
	if err != nil {
		return nil, nil, err
	}

	providerService, providerSupported := credentials.LookupService(params.Provider)
	if !providerSupported || providerService.Kind != credentials.ServiceKindProvider {
		return nil, nil, &ProviderBindingError{
			StatusCode: http.StatusBadRequest,
			Message:    fmt.Sprintf("Unsupported provider %q", params.Provider),
		}
	}

	type namespaceProviderPolicy interface {
		HasForSandboxInNamespace(context.Context, string, string, string, string, string) (bool, error)
		GetRecordForSandboxInNamespace(context.Context, string, string, string, string, string) (credentials.Record, error)
	}
	if !resolvedByID {
		var exists bool
		if nsPolicy, ok := providerCreds.(namespaceProviderPolicy); ok {
			exists, err = nsPolicy.HasForSandboxInNamespace(ctx, params.UserID, params.Namespace, params.Provider, params.SandboxName, params.CredentialKey)
		} else {
			exists, err = providerCreds.HasForSandbox(ctx, params.UserID, params.Provider, params.SandboxName, params.CredentialKey)
		}
		if err != nil {
			return nil, nil, &ProviderBindingError{
				StatusCode: http.StatusServiceUnavailable,
				Message:    "Provider credential store is unavailable",
				Err:        err,
			}
		}
		if !exists {
			return nil, nil, &ProviderBindingError{
				StatusCode: http.StatusConflict,
				Message:    "Provider credential is not configured; run buddy-sbx secret set first",
			}
		}
	}

	env := make(map[string]string, 4)
	if providerService.BaseURLEnvironment != "" {
		env[providerService.BaseURLEnvironment] = providerService.ClientBaseURLFor(controlplane.LoadFromEnv().APIInternalURL)
	}
	if providerService.SupportsDefaultModel {
		effectiveModel := params.Model
		if effectiveModel == "" {
			if resolvedByID {
				effectiveModel = resolvedMeta.DefaultModel
			} else if nsPolicy, ok := providerCreds.(namespaceProviderPolicy); ok {
				if rec, recErr := nsPolicy.GetRecordForSandboxInNamespace(ctx, params.UserID, params.Namespace, params.Provider, params.SandboxName, params.CredentialKey); recErr == nil && rec.DefaultModel != "" {
					effectiveModel = rec.DefaultModel
				}
			}
		}
		if effectiveModel != "" {
			if err := credentials.ValidateModelName(effectiveModel); err != nil {
				return nil, nil, &ProviderBindingError{
					StatusCode: http.StatusBadRequest,
					Message:    err.Error(),
					Err:        err,
				}
			}
			env[providerService.ModelEnvironment] = effectiveModel
		}
	}

	expiresAt := resolveProviderCapabilityExpiresAt(time.Now(), params)
	routes := []string{providerService.BrokerRoute}

	var (
		token string
		hash  []byte
	)
	if params.CredentialID != "" {
		type credentialIDCapabilityIssuer interface {
			IssuePendingWithCredentialID(context.Context, string, string, string, string, string, string, string, time.Time, []string, string, string) (string, []byte, error)
		}
		issuer, ok := brokerCaps.(credentialIDCapabilityIssuer)
		if !ok {
			return nil, nil, &ProviderBindingError{
				StatusCode: http.StatusServiceUnavailable,
				Message:    "Broker capability store does not support credentialId binding",
			}
		}
		token, hash, err = issuer.IssuePendingWithCredentialID(ctx, params.UserID, params.Namespace, params.SandboxName, params.CreationID, params.Provider, params.CredentialID, params.CredentialKey, expiresAt, routes, params.TaskID, params.ExecutionID)
	} else if issuer, ok := brokerCaps.(taskAwareCapabilityIssuer); ok {
		token, hash, err = issuer.IssuePendingWithTask(ctx, params.UserID, params.Namespace, params.SandboxName, params.CreationID, params.Provider, params.CredentialKey, expiresAt, routes, params.TaskID, params.ExecutionID)
	} else {
		token, hash, err = brokerCaps.IssuePending(ctx, params.UserID, params.Namespace, params.SandboxName, params.CreationID, params.Provider, params.CredentialKey, expiresAt, routes)
	}
	if err != nil {
		return nil, nil, &ProviderBindingError{
			StatusCode: http.StatusServiceUnavailable,
			Message:    "Unable to create provider capability",
			Err:        err,
		}
	}

	env[providerService.ValueEnvironment] = token
	env["BUDDY_PROVIDER_MODE"] = providerModeBroker
	if params.Provider == credentials.ServiceOpenAI {
		apiMode, compatErr := resolveOpenAIAPIModeForHarness(params.Provider, params.HarnessSupportedAPIModes, params.HarnessPreferredAPIMode, resolvedMeta.APIMode, resolvedMeta.BaseURL, resolvedMeta.DiscoveredCapabilities)
		if compatErr != nil {
			return nil, nil, compatErr
		}
		// Always set explicitly so reused warm pods do not inherit a stale API mode.
		env[openAIAPIModeEnv] = apiMode
	}
	return env, hash, nil
}

const openAIAPIModeEnv = "BUDDY_OPENAI_API_MODE"

func appendOpenAIAPIModeEnv(sbx *sandboxesv1alpha1.Sandbox, params ProviderBindingParams, meta credentials.Metadata) error {
	if params.Provider != credentials.ServiceOpenAI {
		return nil
	}
	apiMode, err := resolveOpenAIAPIModeForHarness(params.Provider, params.HarnessSupportedAPIModes, params.HarnessPreferredAPIMode, meta.APIMode, meta.BaseURL, meta.DiscoveredCapabilities)
	if err != nil {
		return err
	}
	if apiMode != "" {
		sbx.Spec.Env = append(sbx.Spec.Env, corev1.EnvVar{
			Name:  openAIAPIModeEnv,
			Value: apiMode,
		})
	}
	return nil
}

func resolveOpenAIAPIMode(serviceID, apiMode, baseURL string, discovered *credentials.DiscoveredCapabilities) string {
	mode, _ := resolveOpenAIAPIModeForHarness(serviceID, nil, "", apiMode, baseURL, discovered)
	return mode
}

func resolveOpenAIAPIModeForHarness(serviceID string, harnessSupported []string, harnessPreferred, apiMode, baseURL string, discovered *credentials.DiscoveredCapabilities) (string, error) {
	if serviceID != credentials.ServiceOpenAI {
		return "", nil
	}
	var discModes []string
	if discovered != nil {
		discModes = discovered.SupportedAPIModes
	}
	compat := credentials.ResolveAPIModeCompatibility(harnessSupported, harnessPreferred, apiMode, discModes, baseURL)
	if !compat.Compatible {
		return "", &ProviderBindingError{
			StatusCode: http.StatusConflict,
			Message:    "Credential API mode is incompatible with harness: " + compat.Reason,
		}
	}
	return compat.ResolvedMode, nil
}

func resolveProviderBindingCredential(ctx context.Context, providerCreds credentials.ProviderCredentialPolicy, params *ProviderBindingParams) (credentials.Metadata, bool, error) {
	type idLookup interface {
		GetByIDInNamespace(context.Context, string, string, string, string) (credentials.Metadata, error)
	}
	lookup, hasIDLookup := providerCreds.(idLookup)
	if params.CredentialID == "" {
		if params.CredentialKey == "" && hasIDLookup {
			return credentials.Metadata{}, false, &ProviderBindingError{
				StatusCode: http.StatusBadRequest,
				Message:    "credentialId is required when provider is set",
			}
		}
		return credentials.Metadata{}, false, nil
	}
	if !hasIDLookup {
		return credentials.Metadata{}, false, &ProviderBindingError{
			StatusCode: http.StatusServiceUnavailable,
			Message:    "Provider credential store does not support credentialId lookup",
		}
	}
	meta, err := lookup.GetByIDInNamespace(ctx, params.CredentialID, params.UserID, params.Namespace, params.SandboxName)
	if err != nil {
		return credentials.Metadata{}, false, &ProviderBindingError{
			StatusCode: http.StatusConflict,
			Message:    "Referenced provider credential was not found or is not accessible",
			Err:        err,
		}
	}
	if params.Provider != "" && params.Provider != meta.Service {
		return credentials.Metadata{}, false, &ProviderBindingError{
			StatusCode: http.StatusBadRequest,
			Message:    fmt.Sprintf("Credential %q belongs to provider %q, not %q", params.CredentialID, meta.Service, params.Provider),
		}
	}
	params.Provider = meta.Service
	params.CredentialKey = meta.Name
	return meta, true, nil
}

func resolveProviderCapabilityExpiresAt(now time.Time, params ProviderBindingParams) time.Time {
	if params.ExpiresAt != nil && !params.ExpiresAt.IsZero() {
		return *params.ExpiresAt
	}
	ttl := defaultProviderCapabilityTTL
	if params.MaxDurationSeconds != nil && *params.MaxDurationSeconds > 0 {
		ttl = clampCapabilityTTL(time.Duration(*params.MaxDurationSeconds) * time.Second)
	}
	if params.ProviderTokenTTLSeconds != nil && *params.ProviderTokenTTLSeconds > 0 {
		requested := clampCapabilityTTL(time.Duration(*params.ProviderTokenTTLSeconds) * time.Second)
		if params.MaxDurationSeconds != nil && *params.MaxDurationSeconds > 0 && requested > ttl {
			requested = ttl
		}
		ttl = requested
	}
	return now.Add(ttl)
}

func clampCapabilityTTL(d time.Duration) time.Duration {
	if d > maxProviderCapabilityTTL {
		return maxProviderCapabilityTTL
	}
	return d
}
