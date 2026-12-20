package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

var (
	// ErrInvalidInput indicates a caller-supplied field failed validation.
	ErrInvalidInput = errors.New("invalid input")
	// ErrBuiltinHarnessImmutable indicates an attempt to mutate non-patchable fields of a builtin harness.
	ErrBuiltinHarnessImmutable = errors.New("builtin harness allows only image and enabled updates")
	// ErrCustomHarnessImmutable indicates an attempt to mutate immutable fields of a custom harness.
	ErrCustomHarnessImmutable = errors.New("custom harness image, entrypoint, and provider are immutable")
	// ErrBuiltinHarnessDeleteForbidden indicates an attempt to delete a builtin harness.
	ErrBuiltinHarnessDeleteForbidden = errors.New("builtin harnesses cannot be deleted")
	// ErrHarnessInUse indicates a harness cannot be deleted because profiles or active executions reference it.
	ErrHarnessInUse = fmt.Errorf("%w: harness is in use", ErrConflict)
)

// Harness represents a persisted agent runtime harness definition.
type Harness struct {
	ID                string    `json:"id"`
	Name              string    `json:"name,omitempty"`
	Image             string    `json:"image"`
	Entrypoint        string    `json:"entrypoint"`
	Provider          string    `json:"provider"`
	RequiresWorkspace bool      `json:"requiresWorkspace"`
	ModelAllowlist    []string  `json:"modelAllowlist,omitempty"`
	AllowedNamespaces []string  `json:"allowedNamespaces,omitempty"`
	SupportedAPIModes []string  `json:"supportedApiModes,omitempty"`
	PreferredAPIMode  string    `json:"preferredApiMode,omitempty"`
	Builtin           bool      `json:"builtin"`
	SpecVersion       string    `json:"specVersion"`
	Enabled           bool      `json:"enabled"`
	CreatedAt         time.Time `json:"createdAt"`
	UpdatedAt         time.Time `json:"updatedAt"`
}

// HarnessUpdate describes fields to patch on an existing harness.
type HarnessUpdate struct {
	Image                *string
	Entrypoint           *string
	Provider             *string
	RequiresWorkspace    *bool
	ModelAllowlist       []string
	HasModelAllowlist    bool
	AllowedNamespaces    []string
	HasAllowedNamespaces bool
	Enabled              *bool
}

// HarnessStore defines persistence operations for harnesses and execution harness snapshots.
type HarnessStore interface {
	ListHarnesses(ctx context.Context) ([]Harness, error)
	GetHarness(ctx context.Context, id string) (*Harness, error)
	CreateHarness(ctx context.Context, actorID string, harness Harness) (*Harness, error)
	UpdateHarness(ctx context.Context, actorID, id string, patch HarnessUpdate) (*Harness, error)
	DeleteHarness(ctx context.Context, actorID, id string) error
	RecordExecutionHarness(ctx context.Context, executionID, harnessID, harnessImage string) error
}

const harnessSelectCols = `id, name, image, entrypoint, provider, requires_workspace, model_allowlist, allowed_namespaces, supported_api_modes, preferred_api_mode, builtin, spec_version, enabled, created_at, updated_at`

func scanHarness(row pgx.Row) (*Harness, error) {
	var h Harness
	var allowlistRaw []byte
	var namespacesRaw []byte
	var apiModesRaw []byte
	err := row.Scan(
		&h.ID, &h.Name, &h.Image, &h.Entrypoint, &h.Provider, &h.RequiresWorkspace,
		&allowlistRaw, &namespacesRaw, &apiModesRaw, &h.PreferredAPIMode,
		&h.Builtin, &h.SpecVersion, &h.Enabled, &h.CreatedAt, &h.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}
	if len(allowlistRaw) > 0 {
		if err := json.Unmarshal(allowlistRaw, &h.ModelAllowlist); err != nil {
			return nil, fmt.Errorf("unmarshal model allowlist: %w", err)
		}
	}
	if len(namespacesRaw) > 0 {
		if err := json.Unmarshal(namespacesRaw, &h.AllowedNamespaces); err != nil {
			return nil, fmt.Errorf("unmarshal allowed namespaces: %w", err)
		}
	}
	if len(apiModesRaw) > 0 {
		if err := json.Unmarshal(apiModesRaw, &h.SupportedAPIModes); err != nil {
			return nil, fmt.Errorf("unmarshal supported api modes: %w", err)
		}
	}
	return &h, nil
}

// ListHarnesses returns all harnesses ordered by ID.
func (p *Postgres) ListHarnesses(ctx context.Context) ([]Harness, error) {
	rows, err := p.Pool.Query(ctx, `SELECT `+harnessSelectCols+` FROM harnesses ORDER BY id ASC`)
	if err != nil {
		return nil, fmt.Errorf("list harnesses: %w", err)
	}
	defer rows.Close()

	var items []Harness
	for rows.Next() {
		h, err := scanHarness(rows)
		if err != nil {
			return nil, fmt.Errorf("scan harness: %w", err)
		}
		items = append(items, *h)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate harnesses: %w", err)
	}
	return items, nil
}

// GetHarness returns a harness by ID.
func (p *Postgres) GetHarness(ctx context.Context, id string) (*Harness, error) {
	h, err := scanHarness(p.Pool.QueryRow(ctx, `SELECT `+harnessSelectCols+` FROM harnesses WHERE id = $1`, id))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("get harness: %w", err)
	}
	return h, nil
}

// CreateHarness persists a new custom harness inside a transaction and records an audit event.
func (p *Postgres) CreateHarness(ctx context.Context, actorID string, harness Harness) (*Harness, error) {
	if harness.Builtin {
		return nil, fmt.Errorf("%w: cannot create builtin harness", ErrInvalidInput)
	}
	id := strings.TrimSpace(harness.ID)
	image := strings.TrimSpace(harness.Image)
	entrypoint := strings.TrimSpace(harness.Entrypoint)
	if id == "" || image == "" || entrypoint == "" {
		return nil, fmt.Errorf("%w: id, image, and entrypoint are required", ErrInvalidInput)
	}
	specVersion := strings.TrimSpace(harness.SpecVersion)
	if specVersion == "" {
		specVersion = "buddy.agent/v1"
	}

	allowlist := harness.ModelAllowlist
	if allowlist == nil {
		allowlist = []string{}
	}
	allowlistJSON, err := json.Marshal(allowlist)
	if err != nil {
		return nil, fmt.Errorf("marshal model allowlist: %w", err)
	}

	namespaces := harness.AllowedNamespaces
	if namespaces == nil {
		namespaces = []string{}
	}
	namespacesJSON, err := json.Marshal(namespaces)
	if err != nil {
		return nil, fmt.Errorf("marshal allowed namespaces: %w", err)
	}

	apiModes := harness.SupportedAPIModes
	if apiModes == nil {
		apiModes = []string{}
	}
	apiModesJSON, err := json.Marshal(apiModes)
	if err != nil {
		return nil, fmt.Errorf("marshal supported api modes: %w", err)
	}

	tx, err := p.Pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return nil, fmt.Errorf("begin harness create: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	created, err := scanHarness(tx.QueryRow(ctx, `
		INSERT INTO harnesses (id, name, image, entrypoint, provider, requires_workspace, model_allowlist, allowed_namespaces, supported_api_modes, preferred_api_mode, builtin, spec_version, enabled)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, false, $11, $12)
		RETURNING `+harnessSelectCols,
		id, strings.TrimSpace(harness.Name), image, entrypoint, strings.TrimSpace(harness.Provider),
		harness.RequiresWorkspace, allowlistJSON, namespacesJSON, apiModesJSON, strings.TrimSpace(harness.PreferredAPIMode), specVersion, harness.Enabled,
	))
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return nil, fmt.Errorf("%w: harness %q already exists", ErrConflict, id)
		}
		return nil, fmt.Errorf("create harness: %w", err)
	}

	if _, err := tx.Exec(ctx, `
		INSERT INTO audit_events (actor_user_id, action, target, succeeded)
		VALUES (NULLIF($1, ''), 'create_harness', $2, true)
	`, actorID, id); err != nil {
		return nil, fmt.Errorf("audit harness create: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit harness create: %w", err)
	}
	return created, nil
}

type harnessPatchValues struct {
	image             string
	entrypoint        string
	provider          string
	requiresWorkspace bool
	allowlistJSON     []byte
	namespacesJSON    []byte
	enabled           bool
}

func validateAndApplyHarnessPatch(existing *Harness, patch HarnessUpdate) (harnessPatchValues, error) {
	if existing.Builtin {
		if patch.Entrypoint != nil || patch.Provider != nil || patch.RequiresWorkspace != nil || patch.HasModelAllowlist || patch.HasAllowedNamespaces {
			return harnessPatchValues{}, ErrBuiltinHarnessImmutable
		}
	} else if patch.Image != nil || patch.Entrypoint != nil || patch.Provider != nil {
		return harnessPatchValues{}, ErrCustomHarnessImmutable
	}

	if patch.Image == nil && patch.Entrypoint == nil && patch.Provider == nil && patch.RequiresWorkspace == nil && !patch.HasModelAllowlist && !patch.HasAllowedNamespaces && patch.Enabled == nil {
		return harnessPatchValues{}, fmt.Errorf("%w: no updatable fields provided", ErrInvalidInput)
	}

	out := harnessPatchValues{
		image:             existing.Image,
		entrypoint:        existing.Entrypoint,
		provider:          existing.Provider,
		requiresWorkspace: existing.RequiresWorkspace,
		enabled:           existing.Enabled,
	}

	if patch.Image != nil {
		trimmed := strings.TrimSpace(*patch.Image)
		if trimmed == "" {
			return harnessPatchValues{}, fmt.Errorf("%w: image cannot be empty", ErrInvalidInput)
		}
		out.image = trimmed
	}
	if patch.Entrypoint != nil {
		trimmed := strings.TrimSpace(*patch.Entrypoint)
		if trimmed == "" {
			return harnessPatchValues{}, fmt.Errorf("%w: entrypoint cannot be empty", ErrInvalidInput)
		}
		out.entrypoint = trimmed
	}
	if patch.Provider != nil {
		out.provider = strings.TrimSpace(*patch.Provider)
	}
	if patch.RequiresWorkspace != nil {
		out.requiresWorkspace = *patch.RequiresWorkspace
	}
	if patch.Enabled != nil {
		out.enabled = *patch.Enabled
	}

	allowlist := existing.ModelAllowlist
	if patch.HasModelAllowlist {
		allowlist = patch.ModelAllowlist
	}
	if allowlist == nil {
		allowlist = []string{}
	}
	var err error
	out.allowlistJSON, err = json.Marshal(allowlist)
	if err != nil {
		return harnessPatchValues{}, fmt.Errorf("marshal model allowlist: %w", err)
	}

	namespaces := existing.AllowedNamespaces
	if patch.HasAllowedNamespaces {
		namespaces = patch.AllowedNamespaces
	}
	if namespaces == nil {
		namespaces = []string{}
	}
	out.namespacesJSON, err = json.Marshal(namespaces)
	if err != nil {
		return harnessPatchValues{}, fmt.Errorf("marshal allowed namespaces: %w", err)
	}

	return out, nil
}

// UpdateHarness updates allowed fields on a harness inside a transaction and records an audit event.
// Builtin harnesses allow patching only image and enabled.
// Custom harnesses treat image, entrypoint, and provider as immutable.
func (p *Postgres) UpdateHarness(ctx context.Context, actorID, id string, patch HarnessUpdate) (*Harness, error) {
	tx, err := p.Pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return nil, fmt.Errorf("begin harness update: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	existing, err := scanHarness(tx.QueryRow(ctx, `SELECT `+harnessSelectCols+` FROM harnesses WHERE id = $1 FOR UPDATE`, id))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("lock harness: %w", err)
	}

	vals, err := validateAndApplyHarnessPatch(existing, patch)
	if err != nil {
		return nil, err
	}

	updated, err := scanHarness(tx.QueryRow(ctx, `
		UPDATE harnesses
		SET image = $2,
		    entrypoint = $3,
		    provider = $4,
		    requires_workspace = $5,
		    model_allowlist = $6,
		    allowed_namespaces = $7,
		    enabled = $8,
		    updated_at = NOW()
		WHERE id = $1
		RETURNING `+harnessSelectCols,
		id, vals.image, vals.entrypoint, vals.provider, vals.requiresWorkspace, vals.allowlistJSON, vals.namespacesJSON, vals.enabled,
	))
	if err != nil {
		return nil, fmt.Errorf("update harness: %w", err)
	}

	if _, err := tx.Exec(ctx, `
		INSERT INTO audit_events (actor_user_id, action, target, succeeded)
		VALUES (NULLIF($1, ''), 'update_harness', $2, true)
	`, actorID, id); err != nil {
		return nil, fmt.Errorf("audit harness update: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit harness update: %w", err)
	}
	return updated, nil
}

// DeleteHarness removes a non-builtin harness if it is not referenced by any agent profile or active execution.
func (p *Postgres) DeleteHarness(ctx context.Context, actorID, id string) error {
	tx, err := p.Pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return fmt.Errorf("begin harness delete: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	existing, err := scanHarness(tx.QueryRow(ctx, `SELECT `+harnessSelectCols+` FROM harnesses WHERE id = $1 FOR UPDATE`, id))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		return fmt.Errorf("lock harness: %w", err)
	}

	if existing.Builtin {
		return ErrBuiltinHarnessDeleteForbidden
	}

	var inUseByProfile bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS(SELECT 1 FROM agents WHERE harness_id = $1)
	`, id).Scan(&inUseByProfile); err != nil {
		return fmt.Errorf("check agent references: %w", err)
	}
	if inUseByProfile {
		return fmt.Errorf("%w: referenced by agent profile", ErrHarnessInUse)
	}

	var inUseByExecution bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS(
			SELECT 1 FROM executions
			WHERE resolved_harness_id = $1
			  AND status IN ('scheduled', 'running', 'verifying', 'waiting_for_input')
		)
	`, id).Scan(&inUseByExecution); err != nil {
		return fmt.Errorf("check active execution references: %w", err)
	}
	if inUseByExecution {
		return fmt.Errorf("%w: referenced by active execution", ErrHarnessInUse)
	}

	if _, err := tx.Exec(ctx, `DELETE FROM harnesses WHERE id = $1`, id); err != nil {
		return fmt.Errorf("delete harness: %w", err)
	}

	if _, err := tx.Exec(ctx, `
		INSERT INTO audit_events (actor_user_id, action, target, succeeded)
		VALUES (NULLIF($1, ''), 'delete_harness', $2, true)
	`, actorID, id); err != nil {
		return fmt.Errorf("audit harness delete: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit harness delete: %w", err)
	}
	return nil
}

// RecordExecutionHarness snapshots the resolved harness ID and image onto an execution row.
func (p *Postgres) RecordExecutionHarness(ctx context.Context, executionID, harnessID, harnessImage string) error {
	tag, err := p.Pool.Exec(ctx, `
		UPDATE executions
		SET resolved_harness_id = $2,
		    resolved_image = $3,
		    resolved_harness_image = $3
		WHERE id = $1
	`, executionID, harnessID, harnessImage)
	if err != nil {
		return fmt.Errorf("record execution harness: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}
