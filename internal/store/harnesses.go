package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

var (
	// ErrInvalidInput indicates a caller-supplied field failed validation.
	ErrInvalidInput = errors.New("invalid input")
	// ErrBuiltinHarnessImmutable indicates an attempt to mutate non-patchable fields of a builtin harness.
	ErrBuiltinHarnessImmutable = errors.New("builtin harness allows only image and enabled updates")
)

// Harness represents a persisted agent runtime harness definition.
type Harness struct {
	ID                string    `json:"id"`
	Image             string    `json:"image"`
	Entrypoint        string    `json:"entrypoint"`
	Provider          string    `json:"provider"`
	RequiresWorkspace bool      `json:"requiresWorkspace"`
	ModelAllowlist    []string  `json:"modelAllowlist,omitempty"`
	Builtin           bool      `json:"builtin"`
	SpecVersion       string    `json:"specVersion"`
	Enabled           bool      `json:"enabled"`
	CreatedAt         time.Time `json:"createdAt"`
	UpdatedAt         time.Time `json:"updatedAt"`
}

// HarnessUpdate describes fields to patch on an existing harness.
type HarnessUpdate struct {
	Image             *string
	Entrypoint        *string
	Provider          *string
	RequiresWorkspace *bool
	ModelAllowlist    []string
	HasModelAllowlist bool
	Enabled           *bool
}

// HarnessStore defines persistence operations for harnesses and execution harness snapshots.
type HarnessStore interface {
	ListHarnesses(ctx context.Context) ([]Harness, error)
	GetHarness(ctx context.Context, id string) (*Harness, error)
	UpdateHarness(ctx context.Context, actorID, id string, patch HarnessUpdate) (*Harness, error)
	RecordExecutionHarness(ctx context.Context, executionID, harnessID, harnessImage string) error
}

const harnessSelectCols = `id, image, entrypoint, provider, requires_workspace, model_allowlist, builtin, spec_version, enabled, created_at, updated_at`

func scanHarness(row pgx.Row) (*Harness, error) {
	var h Harness
	var allowlistRaw []byte
	err := row.Scan(
		&h.ID, &h.Image, &h.Entrypoint, &h.Provider, &h.RequiresWorkspace,
		&allowlistRaw, &h.Builtin, &h.SpecVersion, &h.Enabled, &h.CreatedAt, &h.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}
	if len(allowlistRaw) > 0 {
		if err := json.Unmarshal(allowlistRaw, &h.ModelAllowlist); err != nil {
			return nil, fmt.Errorf("unmarshal model allowlist: %w", err)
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

// UpdateHarness updates allowed fields on a harness inside a transaction and records an audit event.
// Builtin harnesses allow patching only image and enabled.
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

	if existing.Builtin {
		if patch.Entrypoint != nil || patch.Provider != nil || patch.RequiresWorkspace != nil || patch.HasModelAllowlist {
			return nil, ErrBuiltinHarnessImmutable
		}
	}

	if patch.Image == nil && patch.Entrypoint == nil && patch.Provider == nil && patch.RequiresWorkspace == nil && !patch.HasModelAllowlist && patch.Enabled == nil {
		return nil, fmt.Errorf("%w: no updatable fields provided", ErrInvalidInput)
	}

	image := existing.Image
	if patch.Image != nil {
		trimmed := strings.TrimSpace(*patch.Image)
		if trimmed == "" {
			return nil, fmt.Errorf("%w: image cannot be empty", ErrInvalidInput)
		}
		image = trimmed
	}

	entrypoint := existing.Entrypoint
	if patch.Entrypoint != nil {
		trimmed := strings.TrimSpace(*patch.Entrypoint)
		if trimmed == "" {
			return nil, fmt.Errorf("%w: entrypoint cannot be empty", ErrInvalidInput)
		}
		entrypoint = trimmed
	}

	provider := existing.Provider
	if patch.Provider != nil {
		provider = strings.TrimSpace(*patch.Provider)
	}

	requiresWorkspace := existing.RequiresWorkspace
	if patch.RequiresWorkspace != nil {
		requiresWorkspace = *patch.RequiresWorkspace
	}

	allowlist := existing.ModelAllowlist
	if patch.HasModelAllowlist {
		allowlist = patch.ModelAllowlist
	}
	if allowlist == nil {
		allowlist = []string{}
	}
	allowlistJSON, err := json.Marshal(allowlist)
	if err != nil {
		return nil, fmt.Errorf("marshal model allowlist: %w", err)
	}

	enabled := existing.Enabled
	if patch.Enabled != nil {
		enabled = *patch.Enabled
	}

	updated, err := scanHarness(tx.QueryRow(ctx, `
		UPDATE harnesses
		SET image = $2,
		    entrypoint = $3,
		    provider = $4,
		    requires_workspace = $5,
		    model_allowlist = $6,
		    enabled = $7,
		    updated_at = NOW()
		WHERE id = $1
		RETURNING `+harnessSelectCols,
		id, image, entrypoint, provider, requiresWorkspace, allowlistJSON, enabled,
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

// RecordExecutionHarness snapshots the resolved harness ID and image onto an execution row.
func (p *Postgres) RecordExecutionHarness(ctx context.Context, executionID, harnessID, harnessImage string) error {
	tag, err := p.Pool.Exec(ctx, `
		UPDATE executions
		SET resolved_harness_id = $2,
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
