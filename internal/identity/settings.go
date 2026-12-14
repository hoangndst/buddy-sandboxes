package identity

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
)

const (
	DefaultMaxOwnedNamespaces = 3
	maxSettingOwnedNamespaces = 1000
	maxSettingTenantLimit     = 100000
	maxSettingConcurrentLimit = 1000
)

const (
	settingKeyDefaultMaxOwnedNamespaces   = "defaultMaxOwnedNamespaces"
	settingKeyProvisioningEnabled         = "provisioning.enabled"
	settingKeyProvisioningTenantLimit     = "provisioning.tenantLimit"
	settingKeyProvisioningConcurrentLimit = "provisioning.concurrentLimit"
)

var ErrInvalidSetting = errors.New("invalid system setting")

// SystemSettings holds runtime-configurable platform defaults.
type SystemSettings struct {
	DefaultMaxOwnedNamespaces   int  `json:"defaultMaxOwnedNamespaces"`
	ProvisioningEnabled         bool `json:"provisioningEnabled"`
	ProvisioningTenantLimit     int  `json:"provisioningTenantLimit"`
	ProvisioningConcurrentLimit int  `json:"provisioningConcurrentLimit"`
}

// SystemSettingsPatch defines partial updates for runtime platform settings.
type SystemSettingsPatch struct {
	DefaultMaxOwnedNamespaces   *int  `json:"defaultMaxOwnedNamespaces,omitempty"`
	ProvisioningEnabled         *bool `json:"provisioningEnabled,omitempty"`
	ProvisioningTenantLimit     *int  `json:"provisioningTenantLimit,omitempty"`
	ProvisioningConcurrentLimit *int  `json:"provisioningConcurrentLimit,omitempty"`
}

func (p SystemSettingsPatch) validate() error {
	if p.DefaultMaxOwnedNamespaces != nil && (*p.DefaultMaxOwnedNamespaces < 0 || *p.DefaultMaxOwnedNamespaces > maxSettingOwnedNamespaces) {
		return fmt.Errorf("%w: defaultMaxOwnedNamespaces must be between 0 and %d", ErrInvalidSetting, maxSettingOwnedNamespaces)
	}
	if p.ProvisioningTenantLimit != nil && (*p.ProvisioningTenantLimit < 0 || *p.ProvisioningTenantLimit > maxSettingTenantLimit) {
		return fmt.Errorf("%w: provisioningTenantLimit must be between 0 and %d", ErrInvalidSetting, maxSettingTenantLimit)
	}
	if p.ProvisioningConcurrentLimit != nil && (*p.ProvisioningConcurrentLimit < 0 || *p.ProvisioningConcurrentLimit > maxSettingConcurrentLimit) {
		return fmt.Errorf("%w: provisioningConcurrentLimit must be between 0 and %d", ErrInvalidSetting, maxSettingConcurrentLimit)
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
	if maxOwnedNamespaces != nil && (*maxOwnedNamespaces < 0 || *maxOwnedNamespaces > maxSettingOwnedNamespaces) {
		return User{}, fmt.Errorf("%w: maxOwnedNamespaces must be between 0 and %d", ErrInvalidSetting, maxSettingOwnedNamespaces)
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
