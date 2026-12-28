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

// ConnectorCatalogEntry represents a platform-wide connector template (zero secrets).
type ConnectorCatalogEntry struct {
	ID                          string
	Slug                        string
	DisplayName                 string
	Description                 string
	IconKey                     string
	IconURL                     string
	AuthorName                  string
	AuthorURL                   string
	HomepageURL                 string
	License                     string
	SkillsSummary               json.RawMessage
	Category                    string
	Kind                        string
	DefaultUpstreamURL          string
	DefaultAuthType             string
	DefaultHeaderName           string
	DefaultQueryParam           string
	DefaultOAuthClientID        string
	DefaultOAuthScope           string
	HasDefaultOAuthClientSecret bool
	SuggestedRules              json.RawMessage
	SuggestedAllowedTools       json.RawMessage
	PluginSourceRepo            string
	PluginCommitSHA             string
	PluginSubpath               string
	PluginVersion               string
	PluginETag                  string
	PluginArchiveSHA256         string
	PluginImportedAt            *time.Time
	Enabled                     bool
	BuiltIn                     bool
	CreatedBy                   *string
	UpdatedBy                   *string
	CreatedAt                   time.Time
	UpdatedAt                   time.Time
}

// ConnectorCatalogPatch holds partial updates to a connector catalog template.
type ConnectorCatalogPatch struct {
	DisplayName           *string
	Description           *string
	IconKey               *string
	IconURL               *string
	AuthorName            *string
	AuthorURL             *string
	HomepageURL           *string
	License               *string
	SkillsSummary         json.RawMessage
	Category              *string
	Kind                  *string
	DefaultUpstreamURL    *string
	DefaultAuthType       *string
	DefaultHeaderName     *string
	DefaultQueryParam     *string
	DefaultOAuthClientID  *string
	DefaultOAuthScope     *string
	SuggestedRules        json.RawMessage
	SuggestedAllowedTools json.RawMessage
	PluginSourceRepo      *string
	PluginCommitSHA       *string
	PluginSubpath         *string
	PluginVersion         *string
	PluginETag            *string
	PluginArchiveSHA256   *string
	PluginImportedAt      *time.Time
	Enabled               *bool
	UpdatedBy             *string
}

const (
	pgCodeCheckViolation    = "23514"
	pgCodeInvalidTextRepr   = "22P02"
	pgCodeUniqueViolation   = "23505"
	connectorCatalogColumns = `
	id, slug, display_name, description, icon_key, icon_url,
	author_name, author_url, homepage_url, license, skills_summary,
	category, kind,
	default_upstream_url, default_auth_type, default_header_name, default_query_param,
	default_oauth_client_id, default_oauth_scope, (default_oauth_client_secret_ciphertext IS NOT NULL),
	suggested_rules, suggested_allowed_tools,
	plugin_source_repo, plugin_commit_sha, plugin_subpath, plugin_version,
	plugin_etag, plugin_archive_sha256, plugin_imported_at,
	enabled, built_in, created_by, updated_by, created_at, updated_at`
)

func scanConnectorCatalog(row pgx.Row) (ConnectorCatalogEntry, error) {
	var e ConnectorCatalogEntry
	err := row.Scan(
		&e.ID, &e.Slug, &e.DisplayName, &e.Description, &e.IconKey, &e.IconURL,
		&e.AuthorName, &e.AuthorURL, &e.HomepageURL, &e.License, &e.SkillsSummary,
		&e.Category, &e.Kind,
		&e.DefaultUpstreamURL, &e.DefaultAuthType, &e.DefaultHeaderName, &e.DefaultQueryParam,
		&e.DefaultOAuthClientID, &e.DefaultOAuthScope, &e.HasDefaultOAuthClientSecret,
		&e.SuggestedRules, &e.SuggestedAllowedTools,
		&e.PluginSourceRepo, &e.PluginCommitSHA, &e.PluginSubpath, &e.PluginVersion,
		&e.PluginETag, &e.PluginArchiveSHA256, &e.PluginImportedAt,
		&e.Enabled, &e.BuiltIn, &e.CreatedBy, &e.UpdatedBy, &e.CreatedAt, &e.UpdatedAt,
	)
	if len(e.SkillsSummary) == 0 {
		e.SkillsSummary = json.RawMessage("[]")
	}
	if len(e.SuggestedRules) == 0 {
		e.SuggestedRules = json.RawMessage("[]")
	}
	if len(e.SuggestedAllowedTools) == 0 {
		e.SuggestedAllowedTools = json.RawMessage("[]")
	}
	return e, err
}

func normalizeJSONArray(raw json.RawMessage) json.RawMessage {
	if len(strings.TrimSpace(string(raw))) == 0 {
		return json.RawMessage("[]")
	}
	return raw
}

func nullableUserID(id *string) *string {
	if id == nil || strings.TrimSpace(*id) == "" {
		return nil
	}
	v := strings.TrimSpace(*id)
	return &v
}

// ListConnectorCatalog returns catalog entries filtered by optional category and enabled flag.
func (p *Postgres) ListConnectorCatalog(ctx context.Context, category string, includeDisabled bool) ([]ConnectorCatalogEntry, error) {
	cat := strings.TrimSpace(category)
	var rows pgx.Rows
	var err error
	switch {
	case cat != "" && includeDisabled:
		rows, err = p.Pool.Query(ctx, `SELECT `+connectorCatalogColumns+` FROM connector_catalog WHERE category = $1 ORDER BY slug ASC`, cat)
	case cat != "":
		rows, err = p.Pool.Query(ctx, `SELECT `+connectorCatalogColumns+` FROM connector_catalog WHERE enabled = true AND category = $1 ORDER BY slug ASC`, cat)
	case includeDisabled:
		rows, err = p.Pool.Query(ctx, `SELECT `+connectorCatalogColumns+` FROM connector_catalog ORDER BY category ASC, slug ASC`)
	default:
		rows, err = p.Pool.Query(ctx, `SELECT `+connectorCatalogColumns+` FROM connector_catalog WHERE enabled = true ORDER BY category ASC, slug ASC`)
	}
	if err != nil {
		return nil, fmt.Errorf("list connector catalog: %w", err)
	}
	defer rows.Close()

	var items []ConnectorCatalogEntry
	for rows.Next() {
		e, err := scanConnectorCatalog(rows)
		if err != nil {
			return nil, fmt.Errorf("scan connector catalog entry: %w", err)
		}
		items = append(items, e)
	}
	return items, rows.Err()
}

// GetConnectorCatalogBySlug retrieves a catalog template by slug.
func (p *Postgres) GetConnectorCatalogBySlug(ctx context.Context, slug string, includeDisabled bool) (*ConnectorCatalogEntry, error) {
	query := `SELECT ` + connectorCatalogColumns + ` FROM connector_catalog WHERE slug = $1`
	if !includeDisabled {
		query += ` AND enabled = true`
	}
	e, err := scanConnectorCatalog(p.Pool.QueryRow(ctx, query, strings.TrimSpace(slug)))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("get connector catalog %q: %w", slug, err)
	}
	return &e, nil
}

// CreateConnectorCatalog inserts a new connector catalog template.
func (p *Postgres) CreateConnectorCatalog(ctx context.Context, e ConnectorCatalogEntry) (*ConnectorCatalogEntry, error) {
	category := strings.TrimSpace(e.Category)
	if category == "" {
		category = "general"
	}
	kind := strings.TrimSpace(e.Kind)
	if kind == "" {
		kind = "http"
	}
	authType := strings.TrimSpace(e.DefaultAuthType)
	if authType == "" {
		authType = "bearer"
	}
	row := p.Pool.QueryRow(ctx, `
		INSERT INTO connector_catalog (
			id, slug, display_name, description, icon_key, icon_url,
			author_name, author_url, homepage_url, license, skills_summary,
			category, kind,
			default_upstream_url, default_auth_type, default_header_name, default_query_param,
			suggested_rules, suggested_allowed_tools,
			plugin_source_repo, plugin_commit_sha, plugin_subpath, plugin_version,
			plugin_etag, plugin_archive_sha256, plugin_imported_at,
			enabled, built_in, created_by, updated_by, created_at, updated_at
		) VALUES (
			$1, $2, $3, $4, $5, $6,
			$26, $27, $28, $29, $30::jsonb,
			$7, $8,
			$9, $10, $11, $12,
			$13::jsonb, $14::jsonb,
			$15, $16, $17, $18,
			$19, $20, $21,
			$22, $23, $24, $25, NOW(), NOW()
		)
		RETURNING `+connectorCatalogColumns,
		e.ID, strings.TrimSpace(e.Slug), strings.TrimSpace(e.DisplayName),
		e.Description, strings.TrimSpace(e.IconKey), e.IconURL, category, kind,
		e.DefaultUpstreamURL, authType, e.DefaultHeaderName, e.DefaultQueryParam,
		string(normalizeJSONArray(e.SuggestedRules)), string(normalizeJSONArray(e.SuggestedAllowedTools)),
		e.PluginSourceRepo, strings.ToLower(strings.TrimSpace(e.PluginCommitSHA)),
		e.PluginSubpath, e.PluginVersion,
		e.PluginETag, strings.ToLower(strings.TrimSpace(e.PluginArchiveSHA256)), e.PluginImportedAt,
		e.Enabled, e.BuiltIn, nullableUserID(e.CreatedBy), nullableUserID(e.UpdatedBy),
		strings.TrimSpace(e.AuthorName), strings.TrimSpace(e.AuthorURL),
		strings.TrimSpace(e.HomepageURL), strings.TrimSpace(e.License),
		string(normalizeJSONArray(e.SkillsSummary)),
	)
	created, err := scanConnectorCatalog(row)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == pgCodeUniqueViolation {
			return nil, fmt.Errorf("%w: catalog slug %q already exists", ErrConflict, e.Slug)
		}
		if errors.As(err, &pgErr) && (pgErr.Code == pgCodeCheckViolation || pgErr.Code == pgCodeInvalidTextRepr) {
			return nil, fmt.Errorf("%w: %s", ErrInvalidInput, pgErr.Message)
		}
		return nil, fmt.Errorf("create connector catalog: %w", err)
	}
	return &created, nil
}

// UpsertConnectorCatalog inserts or updates a catalog template by slug (used by plugin import).
func (p *Postgres) UpsertConnectorCatalog(ctx context.Context, e ConnectorCatalogEntry) (*ConnectorCatalogEntry, error) {
	category := strings.TrimSpace(e.Category)
	if category == "" {
		category = "general"
	}
	kind := strings.TrimSpace(e.Kind)
	if kind == "" {
		kind = "http"
	}
	authType := strings.TrimSpace(e.DefaultAuthType)
	if authType == "" {
		authType = "bearer"
	}
	row := p.Pool.QueryRow(ctx, `
		INSERT INTO connector_catalog (
			id, slug, display_name, description, icon_key, icon_url,
			author_name, author_url, homepage_url, license, skills_summary,
			category, kind,
			default_upstream_url, default_auth_type, default_header_name, default_query_param,
			suggested_rules, suggested_allowed_tools,
			plugin_source_repo, plugin_commit_sha, plugin_subpath, plugin_version,
			plugin_etag, plugin_archive_sha256, plugin_imported_at,
			enabled, built_in, created_by, updated_by, created_at, updated_at
		) VALUES (
			$1, $2, $3, $4, $5, $6,
			$26, $27, $28, $29, $30::jsonb,
			$7, $8,
			$9, $10, $11, $12,
			$13::jsonb, $14::jsonb,
			$15, $16, $17, $18,
			$19, $20, $21,
			$22, $23, $24, $25, NOW(), NOW()
		)
		ON CONFLICT (slug) DO UPDATE SET
			display_name            = EXCLUDED.display_name,
			description             = EXCLUDED.description,
			icon_key                = EXCLUDED.icon_key,
			icon_url                = EXCLUDED.icon_url,
			author_name             = EXCLUDED.author_name,
			author_url              = EXCLUDED.author_url,
			homepage_url            = EXCLUDED.homepage_url,
			license                 = EXCLUDED.license,
			skills_summary          = EXCLUDED.skills_summary,
			category                = EXCLUDED.category,
			kind                    = EXCLUDED.kind,
			default_upstream_url    = EXCLUDED.default_upstream_url,
			default_auth_type       = EXCLUDED.default_auth_type,
			default_header_name     = EXCLUDED.default_header_name,
			default_query_param     = EXCLUDED.default_query_param,
			suggested_rules         = EXCLUDED.suggested_rules,
			suggested_allowed_tools = EXCLUDED.suggested_allowed_tools,
			plugin_source_repo      = EXCLUDED.plugin_source_repo,
			plugin_commit_sha       = EXCLUDED.plugin_commit_sha,
			plugin_subpath          = EXCLUDED.plugin_subpath,
			plugin_version          = EXCLUDED.plugin_version,
			plugin_etag             = EXCLUDED.plugin_etag,
			plugin_archive_sha256   = EXCLUDED.plugin_archive_sha256,
			plugin_imported_at      = EXCLUDED.plugin_imported_at,
			enabled                 = EXCLUDED.enabled,
			updated_by              = EXCLUDED.updated_by,
			updated_at              = NOW()
		RETURNING `+connectorCatalogColumns,
		e.ID, strings.TrimSpace(e.Slug), strings.TrimSpace(e.DisplayName),
		e.Description, strings.TrimSpace(e.IconKey), e.IconURL, category, kind,
		e.DefaultUpstreamURL, authType, e.DefaultHeaderName, e.DefaultQueryParam,
		string(normalizeJSONArray(e.SuggestedRules)), string(normalizeJSONArray(e.SuggestedAllowedTools)),
		e.PluginSourceRepo, strings.ToLower(strings.TrimSpace(e.PluginCommitSHA)),
		e.PluginSubpath, e.PluginVersion,
		e.PluginETag, strings.ToLower(strings.TrimSpace(e.PluginArchiveSHA256)), e.PluginImportedAt,
		e.Enabled, e.BuiltIn, nullableUserID(e.CreatedBy), nullableUserID(e.UpdatedBy),
		strings.TrimSpace(e.AuthorName), strings.TrimSpace(e.AuthorURL),
		strings.TrimSpace(e.HomepageURL), strings.TrimSpace(e.License),
		string(normalizeJSONArray(e.SkillsSummary)),
	)
	saved, err := scanConnectorCatalog(row)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && (pgErr.Code == pgCodeCheckViolation || pgErr.Code == pgCodeInvalidTextRepr) {
			return nil, fmt.Errorf("%w: %s", ErrInvalidInput, pgErr.Message)
		}
		return nil, fmt.Errorf("upsert connector catalog: %w", err)
	}
	return &saved, nil
}

// UpdateConnectorCatalog applies a partial patch to an existing catalog entry.
func (p *Postgres) UpdateConnectorCatalog(ctx context.Context, slug string, patch ConnectorCatalogPatch) (*ConnectorCatalogEntry, error) {
	var rulesParam, toolsParam *string
	if len(patch.SuggestedRules) > 0 {
		s := string(normalizeJSONArray(patch.SuggestedRules))
		rulesParam = &s
	}
	if len(patch.SuggestedAllowedTools) > 0 {
		s := string(normalizeJSONArray(patch.SuggestedAllowedTools))
		toolsParam = &s
	}
	var skillsParam *string
	if len(patch.SkillsSummary) > 0 {
		s := string(normalizeJSONArray(patch.SkillsSummary))
		skillsParam = &s
	}
	var commitSHA *string
	if patch.PluginCommitSHA != nil {
		s := strings.ToLower(strings.TrimSpace(*patch.PluginCommitSHA))
		commitSHA = &s
	}
	var archiveSHA *string
	if patch.PluginArchiveSHA256 != nil {
		s := strings.ToLower(strings.TrimSpace(*patch.PluginArchiveSHA256))
		archiveSHA = &s
	}
	row := p.Pool.QueryRow(ctx, `
		UPDATE connector_catalog
		SET display_name            = COALESCE($2, display_name),
		    description             = COALESCE($3, description),
		    icon_key                = COALESCE($4, icon_key),
		    icon_url                = COALESCE($5, icon_url),
		    author_name             = COALESCE($25, author_name),
		    author_url              = COALESCE($26, author_url),
		    homepage_url            = COALESCE($27, homepage_url),
		    license                 = COALESCE($28, license),
		    skills_summary          = COALESCE($29::jsonb, skills_summary),
		    category                = COALESCE($6, category),
		    kind                    = COALESCE($7, kind),
		    default_upstream_url    = COALESCE($8, default_upstream_url),
		    default_auth_type       = COALESCE($9, default_auth_type),
		    default_header_name     = COALESCE($10, default_header_name),
		    default_query_param     = COALESCE($11, default_query_param),
		    default_oauth_client_id = COALESCE($23, default_oauth_client_id),
		    default_oauth_scope     = COALESCE($24, default_oauth_scope),
		    suggested_rules         = COALESCE($12::jsonb, suggested_rules),
		    suggested_allowed_tools = COALESCE($13::jsonb, suggested_allowed_tools),
		    plugin_source_repo      = COALESCE($14, plugin_source_repo),
		    plugin_commit_sha       = COALESCE($15, plugin_commit_sha),
		    plugin_subpath          = COALESCE($16, plugin_subpath),
		    plugin_version          = COALESCE($17, plugin_version),
		    plugin_etag             = COALESCE($18, plugin_etag),
		    plugin_archive_sha256   = COALESCE($19, plugin_archive_sha256),
		    plugin_imported_at      = COALESCE($20, plugin_imported_at),
		    enabled                 = COALESCE($21, enabled),
		    updated_by              = COALESCE($22, updated_by),
		    updated_at              = NOW()
		WHERE slug = $1
		RETURNING `+connectorCatalogColumns,
		strings.TrimSpace(slug),
		patch.DisplayName, patch.Description, patch.IconKey, patch.IconURL, patch.Category, patch.Kind,
		patch.DefaultUpstreamURL, patch.DefaultAuthType, patch.DefaultHeaderName, patch.DefaultQueryParam,
		rulesParam, toolsParam,
		patch.PluginSourceRepo, commitSHA, patch.PluginSubpath, patch.PluginVersion,
		patch.PluginETag, archiveSHA, patch.PluginImportedAt,
		patch.Enabled, nullableUserID(patch.UpdatedBy),
		patch.DefaultOAuthClientID, patch.DefaultOAuthScope,
		patch.AuthorName, patch.AuthorURL, patch.HomepageURL, patch.License, skillsParam,
	)
	updated, err := scanConnectorCatalog(row)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && (pgErr.Code == pgCodeCheckViolation || pgErr.Code == pgCodeInvalidTextRepr) {
			return nil, fmt.Errorf("%w: %s", ErrInvalidInput, pgErr.Message)
		}
		return nil, fmt.Errorf("update connector catalog: %w", err)
	}
	return &updated, nil
}

// DeleteConnectorCatalog removes a catalog template.
// When force is false, deletion is atomically rejected with ErrConflict if any tenant connector
// still references the template. When force is true, the template is deleted and referencing
// connectors keep running with catalog_slug set to NULL.
func (p *Postgres) DeleteConnectorCatalog(ctx context.Context, slug string, force bool) error {
	slug = strings.TrimSpace(slug)
	if force {
		tag, err := p.Pool.Exec(ctx, `DELETE FROM connector_catalog WHERE slug = $1`, slug)
		if err != nil {
			return fmt.Errorf("delete connector catalog: %w", err)
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		return nil
	}

	tag, err := p.Pool.Exec(ctx, `
		DELETE FROM connector_catalog
		WHERE slug = $1
		  AND NOT EXISTS (SELECT 1 FROM connectors WHERE catalog_slug = $1)
	`, slug)
	if err != nil {
		return fmt.Errorf("delete connector catalog: %w", err)
	}
	if tag.RowsAffected() > 0 {
		return nil
	}

	var exists bool
	if err := p.Pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM connector_catalog WHERE slug = $1)`, slug).Scan(&exists); err != nil {
		return fmt.Errorf("check connector catalog existence: %w", err)
	}
	if exists {
		return fmt.Errorf("%w: catalog template %q is still referenced by active connectors", ErrConflict, slug)
	}
	return ErrNotFound
}
