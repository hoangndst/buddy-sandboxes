package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// Skill represents a namespace-scoped reusable skill stored in PostgreSQL.
type Skill struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	Namespace   string    `json:"namespace"`
	Description string    `json:"description,omitempty"`
	Content     string    `json:"content,omitempty"`
	Enabled     bool      `json:"enabled"`
	CreatedBy   string    `json:"createdBy,omitempty"`
	CreatedAt   time.Time `json:"createdAt"`
	UpdatedAt   time.Time `json:"updatedAt"`
}

// SkillPatch holds partial updates to a skill.
type SkillPatch struct {
	Description *string
	Content     *string
	Enabled     *bool
}

const skillColumns = `id, name, namespace, description, content, enabled, created_by, created_at, updated_at`

func scanSkill(row pgx.Row) (Skill, error) {
	var s Skill
	err := row.Scan(
		&s.ID, &s.Name, &s.Namespace, &s.Description,
		&s.Content, &s.Enabled, &s.CreatedBy, &s.CreatedAt, &s.UpdatedAt,
	)
	return s, err
}

func (p *Postgres) ListSkills(ctx context.Context, namespace string) ([]Skill, error) {
	rows, err := p.Pool.Query(ctx,
		`SELECT `+skillColumns+` FROM skills WHERE namespace = $1 ORDER BY name ASC`,
		strings.TrimSpace(namespace),
	)
	if err != nil {
		return nil, fmt.Errorf("list skills: %w", err)
	}
	defer rows.Close()

	var items []Skill
	for rows.Next() {
		s, err := scanSkill(rows)
		if err != nil {
			return nil, fmt.Errorf("scan skill: %w", err)
		}
		items = append(items, s)
	}
	return items, rows.Err()
}

func (p *Postgres) GetSkillByName(ctx context.Context, namespace, name string) (*Skill, error) {
	s, err := scanSkill(p.Pool.QueryRow(ctx,
		`SELECT `+skillColumns+` FROM skills WHERE namespace = $1 AND name = $2`,
		strings.TrimSpace(namespace), strings.TrimSpace(name),
	))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("get skill: %w", err)
	}
	return &s, nil
}

func (p *Postgres) CreateSkill(ctx context.Context, s Skill) (*Skill, error) {
	row := p.Pool.QueryRow(ctx, `
		INSERT INTO skills (id, name, namespace, description, content, enabled, created_by, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, NOW(), NOW())
		RETURNING `+skillColumns,
		s.ID, strings.TrimSpace(s.Name), strings.TrimSpace(s.Namespace),
		s.Description, s.Content, s.Enabled, s.CreatedBy,
	)
	created, err := scanSkill(row)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return nil, fmt.Errorf("%w: skill %q already exists", ErrConflict, s.Name)
		}
		return nil, fmt.Errorf("create skill: %w", err)
	}
	return &created, nil
}

func (p *Postgres) UpdateSkill(ctx context.Context, namespace, name string, patch SkillPatch) (*Skill, error) {
	row := p.Pool.QueryRow(ctx, `
		UPDATE skills
		SET description = COALESCE($3, description),
		    content     = COALESCE($4, content),
		    enabled     = COALESCE($5, enabled),
		    updated_at  = NOW()
		WHERE namespace = $1 AND name = $2
		RETURNING `+skillColumns,
		strings.TrimSpace(namespace), strings.TrimSpace(name),
		patch.Description, patch.Content, patch.Enabled,
	)
	updated, err := scanSkill(row)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("update skill: %w", err)
	}
	return &updated, nil
}

func (p *Postgres) DeleteSkill(ctx context.Context, namespace, name string) error {
	tag, err := p.Pool.Exec(ctx,
		`DELETE FROM skills WHERE namespace = $1 AND name = $2`,
		strings.TrimSpace(namespace), strings.TrimSpace(name),
	)
	if err != nil {
		return fmt.Errorf("delete skill: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}
