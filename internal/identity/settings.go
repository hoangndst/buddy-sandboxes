package identity

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	apiv1 "github.com/hoangndst/buddy-sandboxes/pkg/api/v1"
	"github.com/jackc/pgx/v5"
	"k8s.io/apimachinery/pkg/api/resource"
)

const (
	DefaultMaxOwnedNamespaces = 3

	// SettingKeyPlatformInstructions stores the platform-wide instructions override in system_settings.
	SettingKeyPlatformInstructions = "platform.instructions"
	// MaxPlatformInstructionsBytes is the maximum byte length for platform instructions overrides.
	MaxPlatformInstructionsBytes = 16384
)

// PlatformInstructionsRecord represents the stored platform instructions override and audit metadata.
type PlatformInstructionsRecord struct {
	Content     string     `json:"content"`
	UpdatedBy   string     `json:"updatedBy,omitempty"`
	UpdatedAt   *time.Time `json:"updatedAt,omitempty"`
	HasOverride bool       `json:"hasOverride"`
}

func validatePlatformInstructions(content string) (string, error) {
	if !utf8.ValidString(content) {
		return "", fmt.Errorf("%w: platform instructions must be valid UTF-8", ErrInvalidSetting)
	}
	trimmed := strings.TrimSpace(content)
	if trimmed == "" {
		return "", fmt.Errorf("%w: platform instructions cannot be empty", ErrInvalidSetting)
	}
	if len(trimmed) > MaxPlatformInstructionsBytes {
		return "", fmt.Errorf("%w: platform instructions exceed %d bytes", ErrInvalidSetting, MaxPlatformInstructionsBytes)
	}
	return trimmed, nil
}

const (
	settingKeyDefaultMaxOwnedNamespaces   = "defaultMaxOwnedNamespaces"
	settingKeyProvisioningEnabled         = "provisioning.enabled"
	settingKeyProvisioningTenantLimit     = "provisioning.tenantLimit"
	settingKeyProvisioningConcurrentLimit = "provisioning.concurrentLimit"
	settingKeyDefaultTenantPolicy         = "provisioning.defaultPolicy"
)

var requiredTenantQuotaKeys = []string{
	"pods",
	"requests.cpu",
	"requests.memory",
	"limits.cpu",
	"limits.memory",
	"persistentvolumeclaims",
	"requests.storage",
}

var ErrInvalidSetting = errors.New("invalid system setting")

// SystemSettings holds runtime-configurable platform defaults.
type SystemSettings struct {
	DefaultMaxOwnedNamespaces   int                 `json:"defaultMaxOwnedNamespaces"`
	ProvisioningEnabled         bool                `json:"provisioningEnabled"`
	ProvisioningTenantLimit     int                 `json:"provisioningTenantLimit"`
	ProvisioningConcurrentLimit int                 `json:"provisioningConcurrentLimit"`
	DefaultTenantPolicy         *apiv1.TenantPolicy `json:"defaultTenantPolicy,omitempty"`
}

// SystemSettingsPatch defines partial updates for runtime platform settings.
type SystemSettingsPatch struct {
	DefaultMaxOwnedNamespaces   *int                `json:"defaultMaxOwnedNamespaces,omitempty"`
	ProvisioningEnabled         *bool               `json:"provisioningEnabled,omitempty"`
	ProvisioningTenantLimit     *int                `json:"provisioningTenantLimit,omitempty"`
	ProvisioningConcurrentLimit *int                `json:"provisioningConcurrentLimit,omitempty"`
	DefaultTenantPolicy         *apiv1.TenantPolicy `json:"defaultTenantPolicy,omitempty"`
}

var allowedTenantQuotaKeys = map[string]struct{}{
	"pods":                   {},
	"requests.cpu":           {},
	"requests.memory":        {},
	"limits.cpu":             {},
	"limits.memory":          {},
	"persistentvolumeclaims": {},
	"requests.storage":       {},
}

var allowedTenantLimitKeys = map[string]struct{}{
	"cpu":    {},
	"memory": {},
}

// ValidateTenantPolicy validates required quota keys, Kubernetes quantities,
// and request/limit relationships for a tenant namespace policy.
func ValidateTenantPolicy(p apiv1.TenantPolicy) error {
	for key := range p.ResourceQuota {
		if _, ok := allowedTenantQuotaKeys[key]; !ok {
			return fmt.Errorf("%w: unsupported tenant resource quota key %q", ErrInvalidSetting, key)
		}
	}
	for key := range p.DefaultRequests {
		if _, ok := allowedTenantLimitKeys[key]; !ok {
			return fmt.Errorf("%w: unsupported tenant default request key %q", ErrInvalidSetting, key)
		}
	}
	for key := range p.DefaultLimits {
		if _, ok := allowedTenantLimitKeys[key]; !ok {
			return fmt.Errorf("%w: unsupported tenant default limit key %q", ErrInvalidSetting, key)
		}
	}
	for _, name := range requiredTenantQuotaKeys {
		value := strings.TrimSpace(p.ResourceQuota[name])
		if value == "" {
			return fmt.Errorf("%w: tenant resource quota %q is required", ErrInvalidSetting, name)
		}
		if name == "pods" || name == "persistentvolumeclaims" {
			count, err := strconv.ParseInt(value, 10, 64)
			if err != nil || count < 1 {
				return fmt.Errorf("%w: tenant resource quota %q must be a positive integer", ErrInvalidSetting, name)
			}
			continue
		}
		qty, err := resource.ParseQuantity(value)
		if err != nil || qty.Sign() <= 0 {
			return fmt.Errorf("%w: tenant resource quota %q must be a positive Kubernetes quantity", ErrInvalidSetting, name)
		}
	}
	for _, name := range []string{"cpu", "memory"} {
		request, err := resource.ParseQuantity(strings.TrimSpace(p.DefaultRequests[name]))
		if err != nil || request.Sign() <= 0 {
			return fmt.Errorf("%w: tenant default request %q must be a positive Kubernetes quantity", ErrInvalidSetting, name)
		}
		limit, err := resource.ParseQuantity(strings.TrimSpace(p.DefaultLimits[name]))
		if err != nil || limit.Sign() <= 0 || request.Cmp(limit) > 0 {
			return fmt.Errorf("%w: tenant default limit %q must be positive and at least its default request", ErrInvalidSetting, name)
		}
		quotaRequest, err := resource.ParseQuantity(strings.TrimSpace(p.ResourceQuota["requests."+name]))
		if err != nil || quotaRequest.Cmp(request) < 0 {
			return fmt.Errorf("%w: tenant request quota for %q is below its default request", ErrInvalidSetting, name)
		}
		quotaLimit, err := resource.ParseQuantity(strings.TrimSpace(p.ResourceQuota["limits."+name]))
		if err != nil || quotaLimit.Cmp(limit) < 0 {
			return fmt.Errorf("%w: tenant limit quota for %q is below its default limit", ErrInvalidSetting, name)
		}
		if quotaRequest.Cmp(quotaLimit) > 0 {
			return fmt.Errorf("%w: tenant request quota for %q exceeds its limit quota", ErrInvalidSetting, name)
		}
	}
	return nil
}

func (p SystemSettingsPatch) validate() error {
	if p.DefaultMaxOwnedNamespaces != nil && *p.DefaultMaxOwnedNamespaces < 0 {
		return fmt.Errorf("%w: defaultMaxOwnedNamespaces must be non-negative", ErrInvalidSetting)
	}
	if p.ProvisioningTenantLimit != nil && *p.ProvisioningTenantLimit < 0 {
		return fmt.Errorf("%w: provisioningTenantLimit must be non-negative", ErrInvalidSetting)
	}
	if p.ProvisioningConcurrentLimit != nil && *p.ProvisioningConcurrentLimit < 0 {
		return fmt.Errorf("%w: provisioningConcurrentLimit must be non-negative", ErrInvalidSetting)
	}
	if p.DefaultTenantPolicy != nil {
		if err := ValidateTenantPolicy(*p.DefaultTenantPolicy); err != nil {
			return err
		}
	}
	return nil
}

// GetSystemSettings returns the current runtime system settings.
func (s *Store) GetSystemSettings(ctx context.Context) (SystemSettings, error) {
	return loadSystemSettings(ctx, s.pool)
}

type settingsQuerier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

func loadSystemSettings(ctx context.Context, q settingsQuerier) (SystemSettings, error) {
	settings := SystemSettings{
		DefaultMaxOwnedNamespaces: DefaultMaxOwnedNamespaces,
	}
	rows, err := q.Query(ctx, `SELECT key, value FROM system_settings`)
	if err != nil {
		return SystemSettings{}, fmt.Errorf("load system settings: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var key string
		var raw []byte
		if err := rows.Scan(&key, &raw); err != nil {
			return SystemSettings{}, fmt.Errorf("scan system setting: %w", err)
		}
		switch key {
		case settingKeyDefaultMaxOwnedNamespaces:
			var v int
			if err := json.Unmarshal(raw, &v); err == nil && v >= 0 {
				settings.DefaultMaxOwnedNamespaces = v
			}
		case settingKeyProvisioningEnabled:
			var v bool
			if err := json.Unmarshal(raw, &v); err == nil {
				settings.ProvisioningEnabled = v
			}
		case settingKeyProvisioningTenantLimit:
			var v int
			if err := json.Unmarshal(raw, &v); err == nil && v >= 0 {
				settings.ProvisioningTenantLimit = v
			}
		case settingKeyProvisioningConcurrentLimit:
			var v int
			if err := json.Unmarshal(raw, &v); err == nil && v >= 0 {
				settings.ProvisioningConcurrentLimit = v
			}
		case settingKeyDefaultTenantPolicy:
			var v apiv1.TenantPolicy
			if err := json.Unmarshal(raw, &v); err == nil {
				settings.DefaultTenantPolicy = &v
			}
		}
	}
	if err := rows.Err(); err != nil {
		return SystemSettings{}, fmt.Errorf("iterate system settings: %w", err)
	}
	return settings, nil
}

// UpdateSystemSettings validates and persists runtime setting changes atomically.
func (s *Store) UpdateSystemSettings(ctx context.Context, actorID string, patch SystemSettingsPatch) (SystemSettings, error) {
	if err := patch.validate(); err != nil {
		return SystemSettings{}, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return SystemSettings{}, fmt.Errorf("begin system settings update: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	upsert := func(key string, val any) error {
		encoded, err := json.Marshal(val)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO system_settings(key, value, updated_by, updated_at)
			VALUES($1, $2::jsonb, NULLIF($3, ''), now())
			ON CONFLICT(key) DO UPDATE SET value = EXCLUDED.value, updated_by = EXCLUDED.updated_by, updated_at = now()`,
			key, string(encoded), strings.TrimSpace(actorID))
		return err
	}

	if patch.DefaultMaxOwnedNamespaces != nil {
		if err := upsert(settingKeyDefaultMaxOwnedNamespaces, *patch.DefaultMaxOwnedNamespaces); err != nil {
			return SystemSettings{}, fmt.Errorf("update %s: %w", settingKeyDefaultMaxOwnedNamespaces, err)
		}
	}
	if patch.ProvisioningEnabled != nil {
		if err := upsert(settingKeyProvisioningEnabled, *patch.ProvisioningEnabled); err != nil {
			return SystemSettings{}, fmt.Errorf("update %s: %w", settingKeyProvisioningEnabled, err)
		}
	}
	if patch.ProvisioningTenantLimit != nil {
		if err := upsert(settingKeyProvisioningTenantLimit, *patch.ProvisioningTenantLimit); err != nil {
			return SystemSettings{}, fmt.Errorf("update %s: %w", settingKeyProvisioningTenantLimit, err)
		}
	}
	if patch.ProvisioningConcurrentLimit != nil {
		if err := upsert(settingKeyProvisioningConcurrentLimit, *patch.ProvisioningConcurrentLimit); err != nil {
			return SystemSettings{}, fmt.Errorf("update %s: %w", settingKeyProvisioningConcurrentLimit, err)
		}
	}
	if patch.DefaultTenantPolicy != nil {
		if err := upsert(settingKeyDefaultTenantPolicy, *patch.DefaultTenantPolicy); err != nil {
			return SystemSettings{}, fmt.Errorf("update %s: %w", settingKeyDefaultTenantPolicy, err)
		}
	}

	updated, err := loadSystemSettings(ctx, tx)
	if err != nil {
		return SystemSettings{}, err
	}

	if patch.ProvisioningEnabled != nil || patch.ProvisioningTenantLimit != nil || patch.ProvisioningConcurrentLimit != nil {
		if _, err := tx.Exec(ctx, `UPDATE personal_tenant_capacity
			SET enabled = COALESCE($1, enabled),
				tenant_limit = COALESCE($2, tenant_limit),
				concurrent_limit = COALESCE($3, concurrent_limit),
				updated_at = now()
			WHERE id = true`,
			patch.ProvisioningEnabled, patch.ProvisioningTenantLimit, patch.ProvisioningConcurrentLimit); err != nil {
			return SystemSettings{}, fmt.Errorf("sync personal_tenant_capacity: %w", err)
		}
	}

	if _, err := tx.Exec(ctx, `INSERT INTO audit_events(actor_user_id, action, target, succeeded)
		VALUES(NULLIF($1, ''), 'admin.settings.update', 'system_settings', true)`, strings.TrimSpace(actorID)); err != nil {
		return SystemSettings{}, fmt.Errorf("audit system settings update: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return SystemSettings{}, fmt.Errorf("commit system settings update: %w", err)
	}
	return updated, nil
}

// UpdateUserQuota sets or clears (when maxOwnedNamespaces is nil) a user's owned-namespace quota override.
func (s *Store) UpdateUserQuota(ctx context.Context, actorID, targetUserID string, maxOwnedNamespaces *int) (User, error) {
	if maxOwnedNamespaces != nil && *maxOwnedNamespaces < 0 {
		return User{}, fmt.Errorf("%w: maxOwnedNamespaces must be non-negative", ErrInvalidSetting)
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return User{}, fmt.Errorf("begin user quota update: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	tag, err := tx.Exec(ctx, `UPDATE users SET max_owned_namespaces = $2 WHERE id = $1`, strings.TrimSpace(targetUserID), maxOwnedNamespaces)
	if err != nil {
		return User{}, fmt.Errorf("update user quota: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return User{}, ErrUserNotFound
	}
	if _, err := tx.Exec(ctx, `INSERT INTO audit_events(actor_user_id, action, target, succeeded)
		VALUES(NULLIF($1, ''), 'admin.user.quota_update', $2, true)`, strings.TrimSpace(actorID), strings.TrimSpace(targetUserID)); err != nil {
		return User{}, fmt.Errorf("audit user quota update: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return User{}, fmt.Errorf("commit user quota update: %w", err)
	}
	return s.GetUser(ctx, strings.TrimSpace(targetUserID))
}

func decodePlatformInstructions(raw []byte) (string, bool, error) {
	var content *string
	if err := json.Unmarshal(raw, &content); err != nil {
		return "", false, fmt.Errorf("decode platform instructions: %w", err)
	}
	if content == nil || strings.TrimSpace(*content) == "" {
		return "", false, nil
	}
	return *content, true, nil
}

// GetPlatformInstructions returns the stored platform instructions override, if any.
func (s *Store) GetPlatformInstructions(ctx context.Context) (PlatformInstructionsRecord, error) {
	var (
		raw       []byte
		updatedBy string
		updatedAt time.Time
	)
	err := s.pool.QueryRow(ctx, `
		SELECT value, COALESCE(updated_by, ''), updated_at
		FROM system_settings
		WHERE key = $1`, SettingKeyPlatformInstructions).Scan(&raw, &updatedBy, &updatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return PlatformInstructionsRecord{}, nil
	}
	if err != nil {
		return PlatformInstructionsRecord{}, fmt.Errorf("get platform instructions: %w", err)
	}
	content, hasOverride, err := decodePlatformInstructions(raw)
	if err != nil {
		return PlatformInstructionsRecord{}, err
	}
	if !hasOverride {
		return PlatformInstructionsRecord{}, nil
	}
	return PlatformInstructionsRecord{
		Content:     content,
		UpdatedBy:   updatedBy,
		UpdatedAt:   &updatedAt,
		HasOverride: true,
	}, nil
}

// SetPlatformInstructions validates and persists the platform instructions override in system_settings.
func (s *Store) SetPlatformInstructions(ctx context.Context, actorID, content string) (PlatformInstructionsRecord, error) {
	trimmed, err := validatePlatformInstructions(content)
	if err != nil {
		return PlatformInstructionsRecord{}, err
	}
	encoded, err := json.Marshal(trimmed)
	if err != nil {
		return PlatformInstructionsRecord{}, fmt.Errorf("encode platform instructions: %w", err)
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return PlatformInstructionsRecord{}, fmt.Errorf("begin platform instructions update: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	actor := strings.TrimSpace(actorID)
	var (
		updatedBy string
		updatedAt time.Time
	)
	if err := tx.QueryRow(ctx, `
		INSERT INTO system_settings(key, value, updated_by, updated_at)
		VALUES($1, $2::jsonb, NULLIF($3, ''), now())
		ON CONFLICT(key) DO UPDATE SET
			value = EXCLUDED.value,
			updated_by = EXCLUDED.updated_by,
			updated_at = now()
		RETURNING COALESCE(updated_by, ''), updated_at`,
		SettingKeyPlatformInstructions, string(encoded), actor,
	).Scan(&updatedBy, &updatedAt); err != nil {
		return PlatformInstructionsRecord{}, fmt.Errorf("update platform instructions: %w", err)
	}

	if _, err := tx.Exec(ctx, `
		INSERT INTO audit_events(actor_user_id, action, target, succeeded)
		VALUES(NULLIF($1, ''), 'admin.platform_instructions.update', 'system_settings', true)`, actor); err != nil {
		return PlatformInstructionsRecord{}, fmt.Errorf("audit platform instructions update: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return PlatformInstructionsRecord{}, fmt.Errorf("commit platform instructions update: %w", err)
	}

	return PlatformInstructionsRecord{
		Content:     trimmed,
		UpdatedBy:   updatedBy,
		UpdatedAt:   &updatedAt,
		HasOverride: true,
	}, nil
}

// ResetPlatformInstructions clears the platform instructions override in system_settings
// by writing JSON null so the least-privilege runtime role does not require DELETE.
func (s *Store) ResetPlatformInstructions(ctx context.Context, actorID string) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin platform instructions reset: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	actor := strings.TrimSpace(actorID)
	if _, err := tx.Exec(ctx, `
		INSERT INTO system_settings(key, value, updated_by, updated_at)
		VALUES($1, 'null'::jsonb, NULLIF($2, ''), now())
		ON CONFLICT(key) DO UPDATE SET
			value = 'null'::jsonb,
			updated_by = EXCLUDED.updated_by,
			updated_at = now()`, SettingKeyPlatformInstructions, actor); err != nil {
		return fmt.Errorf("reset platform instructions: %w", err)
	}

	if _, err := tx.Exec(ctx, `
		INSERT INTO audit_events(actor_user_id, action, target, succeeded)
		VALUES(NULLIF($1, ''), 'admin.platform_instructions.reset', 'system_settings', true)`, actor); err != nil {
		return fmt.Errorf("audit platform instructions reset: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit platform instructions reset: %w", err)
	}
	return nil
}

// GetUserNamespaceQuota returns owned namespace count, effective quota, and any per-user override.
func (s *Store) GetUserNamespaceQuota(ctx context.Context, userID string) (owned, effectiveMax int, override *int, err error) {
	settings, err := s.GetSystemSettings(ctx)
	if err != nil {
		return 0, 0, nil, err
	}
	err = s.pool.QueryRow(ctx, `SELECT
		u.max_owned_namespaces,
		(SELECT count(*) FROM tenant_memberships m WHERE m.user_id = u.id AND m.role = 'owner')
		FROM users u WHERE u.id = $1`, strings.TrimSpace(userID)).Scan(&override, &owned)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, settings.DefaultMaxOwnedNamespaces, nil, nil
		}
		return 0, 0, nil, fmt.Errorf("get user namespace quota: %w", err)
	}
	effectiveMax = settings.DefaultMaxOwnedNamespaces
	if override != nil {
		effectiveMax = *override
	}
	return owned, effectiveMax, override, nil
}
