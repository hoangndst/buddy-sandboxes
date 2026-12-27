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
	ID                  string    `json:"id"`
	Name                string    `json:"name"`
	Namespace           string    `json:"namespace"`
	Description         string    `json:"description,omitempty"`
	Content             string    `json:"content,omitempty"`
	Enabled             bool      `json:"enabled"`
	SourceType          string    `json:"sourceType,omitempty"`
	ConnectorSlug       *string   `json:"connectorSlug,omitempty"`
	DefaultForNamespace bool      `json:"defaultForNamespace"`
	SourceRepo          string    `json:"sourceRepo,omitempty"`
	PinnedCommitSHA     string    `json:"pinnedCommitSha,omitempty"`
	Subpath             string    `json:"subpath,omitempty"`
	ArchiveSHA256       string    `json:"archiveSha256,omitempty"`
	CreatedBy           string    `json:"createdBy,omitempty"`
	CreatedAt           time.Time `json:"createdAt"`
	UpdatedAt           time.Time `json:"updatedAt"`
}

// SkillPatch holds partial updates to a skill.
type SkillPatch struct {
	Description         *string
	Content             *string
	Enabled             *bool
	ConnectorSlug       *string
	ClearConnectorSlug  bool
	DefaultForNamespace *bool
}

const (
	skillSourceInline = "inline"

	skillColumns = `
	id, name, namespace, description, content, enabled,
	source_type, connector_slug, default_for_namespace,
	source_repo, pinned_commit_sha, subpath, archive_sha256,
	created_by, created_at, updated_at`
)

func scanSkill(row pgx.Row) (Skill, error) {
	var s Skill
	err := row.Scan(
		&s.ID, &s.Name, &s.Namespace, &s.Description, &s.Content, &s.Enabled,
		&s.SourceType, &s.ConnectorSlug, &s.DefaultForNamespace,
		&s.SourceRepo, &s.PinnedCommitSHA, &s.Subpath, &s.ArchiveSHA256,
		&s.CreatedBy, &s.CreatedAt, &s.UpdatedAt,
	)
	if s.SourceType == "" {
		s.SourceType = skillSourceInline
	}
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

func (p *Postgres) GetSkillByID(ctx context.Context, namespace, id string) (*Skill, error) {
	s, err := scanSkill(p.Pool.QueryRow(ctx,
		`SELECT `+skillColumns+` FROM skills WHERE namespace = $1 AND id = $2`,
		strings.TrimSpace(namespace), strings.TrimSpace(id),
	))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("get skill by id: %w", err)
	}
	return &s, nil
}

func (p *Postgres) CreateSkill(ctx context.Context, s Skill) (*Skill, error) {
	sourceType := strings.TrimSpace(s.SourceType)
	if sourceType == "" {
		sourceType = skillSourceInline
	}
	var connSlug *string
	if s.ConnectorSlug != nil && strings.TrimSpace(*s.ConnectorSlug) != "" {
		v := strings.TrimSpace(*s.ConnectorSlug)
		connSlug = &v
	}
	row := p.Pool.QueryRow(ctx, `
		INSERT INTO skills (
			id, name, namespace, description, content, enabled,
			source_type, connector_slug, default_for_namespace,
			source_repo, pinned_commit_sha, subpath, archive_sha256,
			created_by, created_at, updated_at
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, NOW(), NOW())
		RETURNING `+skillColumns,
		s.ID, strings.TrimSpace(s.Name), strings.TrimSpace(s.Namespace),
		s.Description, s.Content, s.Enabled,
		sourceType, connSlug, s.DefaultForNamespace,
		strings.TrimSpace(s.SourceRepo), strings.ToLower(strings.TrimSpace(s.PinnedCommitSHA)),
		strings.TrimSpace(s.Subpath), strings.ToLower(strings.TrimSpace(s.ArchiveSHA256)),
		s.CreatedBy,
	)
	created, err := scanSkill(row)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return nil, fmt.Errorf("%w: skill %q already exists", ErrConflict, s.Name)
		}
		if errors.As(err, &pgErr) && pgErr.Code == "23514" {
			return nil, fmt.Errorf("%w: %s", ErrInvalidInput, pgErr.Message)
		}
		return nil, fmt.Errorf("create skill: %w", err)
	}
	return &created, nil
}

func (p *Postgres) UpdateSkill(ctx context.Context, namespace, name string, patch SkillPatch) (*Skill, error) {
	var connSlug *string
	setConnSlug := false
	if patch.ClearConnectorSlug {
		setConnSlug = true
		connSlug = nil
	} else if patch.ConnectorSlug != nil {
		setConnSlug = true
		v := strings.TrimSpace(*patch.ConnectorSlug)
		if v != "" {
			connSlug = &v
		}
	}
	row := p.Pool.QueryRow(ctx, `
		UPDATE skills
		SET description           = COALESCE($3, description),
		    content               = COALESCE($4, content),
		    enabled               = COALESCE($5, enabled),
		    connector_slug        = CASE WHEN $6::boolean THEN $7 ELSE connector_slug END,
		    default_for_namespace = COALESCE($8, default_for_namespace),
		    updated_at            = NOW()
		WHERE namespace = $1 AND name = $2
		RETURNING `+skillColumns,
		strings.TrimSpace(namespace), strings.TrimSpace(name),
		patch.Description, patch.Content, patch.Enabled,
		setConnSlug, connSlug, patch.DefaultForNamespace,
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

// ListAgentSkills returns all skills explicitly bound to an agent within a namespace.
func (p *Postgres) ListAgentSkills(ctx context.Context, namespace, agentID string) ([]Skill, error) {
	rows, err := p.Pool.Query(ctx, `
		SELECT s.id, s.name, s.namespace, s.description, s.content, s.enabled,
		       s.source_type, s.connector_slug, s.default_for_namespace,
		       s.source_repo, s.pinned_commit_sha, s.subpath, s.archive_sha256,
		       s.created_by, s.created_at, s.updated_at
		FROM agent_skills a
		JOIN skills s ON s.namespace = a.namespace AND s.id = a.skill_id
		WHERE a.namespace = $1 AND a.agent_id = $2
		ORDER BY s.name ASC`,
		strings.TrimSpace(namespace), strings.TrimSpace(agentID),
	)
	if err != nil {
		return nil, fmt.Errorf("list agent skills: %w", err)
	}
	defer rows.Close()

	var items []Skill
	for rows.Next() {
		s, err := scanSkill(rows)
		if err != nil {
			return nil, fmt.Errorf("scan agent skill: %w", err)
		}
		items = append(items, s)
	}
	return items, rows.Err()
}

// BindAgentSkill idempotently binds a namespace-owned skill to an agent.
func (p *Postgres) BindAgentSkill(ctx context.Context, namespace, agentID, skillID, createdBy string) error {
	var creator *string
	if strings.TrimSpace(createdBy) != "" {
		v := strings.TrimSpace(createdBy)
		creator = &v
	}
	_, err := p.Pool.Exec(ctx, `
		INSERT INTO agent_skills (namespace, agent_id, skill_id, created_by, created_at)
		VALUES ($1, $2, $3, $4, NOW())
		ON CONFLICT (agent_id, skill_id) DO NOTHING`,
		strings.TrimSpace(namespace), strings.TrimSpace(agentID), strings.TrimSpace(skillID), creator,
	)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23503" {
			return ErrNotFound
		}
		return fmt.Errorf("bind agent skill: %w", err)
	}
	return nil
}

// UnbindAgentSkill removes an explicit agent-to-skill binding.
func (p *Postgres) UnbindAgentSkill(ctx context.Context, namespace, agentID, skillID string) error {
	tag, err := p.Pool.Exec(ctx, `
		DELETE FROM agent_skills
		WHERE namespace = $1 AND agent_id = $2 AND skill_id = $3`,
		strings.TrimSpace(namespace), strings.TrimSpace(agentID), strings.TrimSpace(skillID),
	)
	if err != nil {
		return fmt.Errorf("unbind agent skill: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// ListScopedSkills returns the deduplicated union of enabled skills for a run:
//  1. Explicitly bound via agent_skills (highest precedence)
//  2. Matching connector_slug in connectorSlugs
//  3. Opt-in default_for_namespace = true (lowest precedence)
//
// Precedence collisions are resolved by skill.Name.
func (p *Postgres) ListScopedSkills(ctx context.Context, namespace, agentID string, connectorSlugs []string) ([]Skill, error) {
	ns := strings.TrimSpace(namespace)
	aid := strings.TrimSpace(agentID)
	slugs := make([]string, 0, len(connectorSlugs))
	for _, s := range connectorSlugs {
		if trimmed := strings.TrimSpace(s); trimmed != "" {
			slugs = append(slugs, trimmed)
		}
	}

	rows, err := p.Pool.Query(ctx, `
		SELECT s.id, s.name, s.namespace, s.description, s.content, s.enabled,
		       s.source_type, s.connector_slug, s.default_for_namespace,
		       s.source_repo, s.pinned_commit_sha, s.subpath, s.archive_sha256,
		       s.created_by, s.created_at, s.updated_at,
		       CASE
		           WHEN a.skill_id IS NOT NULL THEN 1
		           WHEN s.connector_slug IS NOT NULL AND s.connector_slug = ANY($3::text[]) THEN 2
		           ELSE 3
		       END AS priority
		FROM skills s
		LEFT JOIN agent_skills a
		  ON a.namespace = s.namespace AND a.skill_id = s.id AND a.agent_id = $2
		WHERE s.namespace = $1
		  AND s.enabled = true
		  AND (
		      a.skill_id IS NOT NULL
		      OR (s.connector_slug IS NOT NULL AND s.connector_slug = ANY($3::text[]))
		      OR s.default_for_namespace = true
		  )
		ORDER BY s.name ASC, priority ASC`,
		ns, aid, slugs,
	)
	if err != nil {
		return nil, fmt.Errorf("list scoped skills: %w", err)
	}
	defer rows.Close()

	seen := make(map[string]struct{})
	var out []Skill
	for rows.Next() {
		var s Skill
		var priority int
		err := rows.Scan(
			&s.ID, &s.Name, &s.Namespace, &s.Description, &s.Content, &s.Enabled,
			&s.SourceType, &s.ConnectorSlug, &s.DefaultForNamespace,
			&s.SourceRepo, &s.PinnedCommitSHA, &s.Subpath, &s.ArchiveSHA256,
			&s.CreatedBy, &s.CreatedAt, &s.UpdatedAt, &priority,
		)
		if err != nil {
			return nil, fmt.Errorf("scan scoped skill: %w", err)
		}
		if s.SourceType == "" {
			s.SourceType = "inline"
		}
		if _, dup := seen[s.Name]; dup {
			continue
		}
		seen[s.Name] = struct{}{}
		out = append(out, s)
	}
	return out, rows.Err()
}
