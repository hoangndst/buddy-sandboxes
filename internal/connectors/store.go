package connectors

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/hoangndst/buddy-sandboxes/internal/credentials"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	pgUniqueViolation     = "23505"
	pgForeignKeyViolation = "23503"
	lastUsedThrottle      = time.Minute
	defaultAuditLimit     = 50
	maxAuditLimit         = 200
	MaxAuditLimit         = maxAuditLimit
)

// Store implements Postgres persistence for connectors, credentials, bindings, capabilities, and audit events.
type Store struct {
	pool        *pgxpool.Pool
	keys        *credentials.KeySet
	oauthOpts   OAuthClientOptions
	oauthMinter *OAuthTokenMinter
}

// NewStore creates a new Postgres connector store.
func NewStore(pool *pgxpool.Pool, keys *credentials.KeySet) *Store {
	s := &Store{pool: pool, keys: keys}
	s.oauthMinter = NewOAuthTokenMinter(s, keys, s.oauthOpts)
	return s
}

// SetOAuthClientOptions configures the SSRF-pinned HTTP client used by the token minter.
func (s *Store) SetOAuthClientOptions(opts OAuthClientOptions) {
	s.oauthOpts = opts
	s.oauthMinter = NewOAuthTokenMinter(s, s.keys, opts)
}

// CreateCredentialInput defines parameters for creating a connector credential.
type CreateCredentialInput struct {
	Namespace  string
	Name       string
	AuthType   string
	HeaderName string
	QueryParam string
	Username   string
	Secret     string
	CreatedBy  string
}

// UpdateCredentialInput defines parameters for updating a connector credential.
type UpdateCredentialInput struct {
	Namespace  string
	ID         string
	Name       *string
	AuthType   *string
	HeaderName *string
	QueryParam *string
	Username   *string
	Secret     *string
	UpdatedBy  string
}

// CreateConnectorInput defines parameters for creating a connector.
type CreateConnectorInput struct {
	Namespace       string
	Slug            string
	DisplayName     string
	Description     string
	IconKey         string
	IconURL         string
	UpstreamURL     string
	CredentialID    string
	CatalogSlug     string
	Enabled         *bool
	Kind            string
	ToolLoadingMode string
	Rules           []Rule
	AllowedTools    []ToolRule
	RateLimitRPS    int
	CreatedBy       string
}

// UpdateConnectorInput defines parameters for updating a connector.
type UpdateConnectorInput struct {
	Namespace       string
	Slug            string
	DisplayName     *string
	Description     *string
	IconKey         *string
	IconURL         *string
	UpstreamURL     *string
	CredentialID    *string
	Enabled         *bool
	Kind            *string
	ToolLoadingMode *string
	Rules           *[]Rule
	AllowedTools    *[]ToolRule
	RateLimitRPS    *int
	UpdatedBy       string
}

// CreateBindingInput defines parameters for creating a connector binding.
type CreateBindingInput struct {
	Namespace    string
	ConnectorID  string
	TargetType   string
	TargetID     string
	Enabled      *bool
	Rules        []Rule
	AllowedTools []ToolRule
	CreatedBy    string
}

// IssueCapabilityInput defines parameters for issuing a pending connector capability token.
type IssueCapabilityInput struct {
	Namespace    string
	SandboxName  string
	CreationID   string
	TaskID       string
	ExecutionID  string
	AgentID      string
	ThreadID     string
	ConnectorIDs []string
	ExpiresAt    time.Time
}

// AuditEventFilter defines query parameters for listing connector audit events.
type AuditEventFilter struct {
	Namespace string
	Slug      string
	TaskID    string
	Decision  string
	Limit     int
	Cursor    string
}

// AuditEventPage contains a cursor-paginated slice of connector audit events.
type AuditEventPage struct {
	Events     []AuditEvent `json:"events"`
	NextCursor string       `json:"nextCursor,omitempty"`
}

func randomID(prefix string) (string, error) {
	buf := make([]byte, 12)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("generate id: %w", err)
	}
	return prefix + hex.EncodeToString(buf), nil
}

func isPGCode(err error, code string) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == code
}

func nullableString(s string) any {
	trimmed := strings.TrimSpace(s)
	if trimmed == "" {
		return nil
	}
	return trimmed
}

func marshalRules(rules []Rule) ([]byte, error) {
	if rules == nil {
		rules = []Rule{}
	}
	data, err := json.Marshal(rules)
	if err != nil {
		return nil, fmt.Errorf("marshal rules: %w", err)
	}
	return data, nil
}

func unmarshalRules(data []byte) ([]Rule, error) {
	if len(data) == 0 {
		return []Rule{}, nil
	}
	var rules []Rule
	if err := json.Unmarshal(data, &rules); err != nil {
		return nil, fmt.Errorf("unmarshal rules: %w", err)
	}
	if rules == nil {
		rules = []Rule{}
	}
	return rules, nil
}

func marshalToolRules(rules []ToolRule) ([]byte, error) {
	if rules == nil {
		rules = []ToolRule{}
	}
	data, err := json.Marshal(rules)
	if err != nil {
		return nil, fmt.Errorf("marshal tool rules: %w", err)
	}
	return data, nil
}

func unmarshalToolRules(data []byte) ([]ToolRule, error) {
	if len(data) == 0 {
		return []ToolRule{}, nil
	}
	var rules []ToolRule
	if err := json.Unmarshal(data, &rules); err != nil {
		return nil, fmt.Errorf("unmarshal tool rules: %w", err)
	}
	if rules == nil {
		rules = []ToolRule{}
	}
	return rules, nil
}

// CreateCredential encrypts and stores a new connector credential using length-prefixed AAD.
func (s *Store) CreateCredential(ctx context.Context, in CreateCredentialInput) (*Credential, error) {
	ns := strings.TrimSpace(in.Namespace)
	name := strings.TrimSpace(in.Name)
	if ns == "" || name == "" {
		return nil, fmt.Errorf("%w: namespace and name are required", ErrInvalidInput)
	}
	requireSecret := in.AuthType != AuthOAuth2
	if err := ValidateCredentialInput(in.AuthType, in.HeaderName, in.QueryParam, in.Username, in.Secret, requireSecret); err != nil {
		return nil, err
	}
	if s.keys == nil && requireSecret {
		return nil, fmt.Errorf("credential encryption keys are not configured")
	}
	id, err := randomID("ccred_")
	if err != nil {
		return nil, err
	}
	var ciphertext []byte
	var keyVersion int
	if requireSecret {
		aad := BuildAAD(ns, id)
		ciphertext, keyVersion, err = s.keys.EncryptWithAAD([]byte(in.Secret), aad)
		if err != nil {
			return nil, fmt.Errorf("encrypt connector credential: %w", err)
		}
	} else {
		ciphertext = []byte{}
		keyVersion = 0
	}

	var cred Credential
	var createdBy, updatedBy string
	err = s.pool.QueryRow(ctx, `
		INSERT INTO connector_credentials (
			id, namespace, name, auth_type, header_name, query_param, username,
			ciphertext, key_version, created_by, updated_by
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$10)
		RETURNING id, namespace, name, auth_type, header_name, query_param, username,
			key_version, last_used_at, COALESCE(created_by,''), COALESCE(updated_by,''), created_at, updated_at
	`, id, ns, name, in.AuthType, strings.TrimSpace(in.HeaderName), strings.TrimSpace(in.QueryParam),
		strings.TrimSpace(in.Username), ciphertext, keyVersion, nullableString(in.CreatedBy)).Scan(
		&cred.ID, &cred.Namespace, &cred.Name, &cred.AuthType, &cred.HeaderName, &cred.QueryParam,
		&cred.Username, &cred.KeyVersion, &cred.LastUsedAt, &createdBy, &updatedBy, &cred.CreatedAt, &cred.UpdatedAt,
	)
	if err != nil {
		if isPGCode(err, pgUniqueViolation) {
			return nil, fmt.Errorf("%w: credential %q already exists", ErrConflict, name)
		}
		return nil, fmt.Errorf("create connector credential: %w", err)
	}
	if in.AuthType == AuthOAuth2 {
		if _, err := s.pool.Exec(ctx, `
			INSERT INTO connector_oauth_tokens (credential_id, namespace, status)
			VALUES ($1, $2, 'pending')
			ON CONFLICT (credential_id) DO NOTHING
		`, cred.ID, cred.Namespace); err != nil {
			return nil, fmt.Errorf("initialize oauth token row: %w", err)
		}
		cred.OAuthStatus = OAuthStatusPending
	}
	cred.CreatedBy = createdBy
	cred.UpdatedBy = updatedBy
	return &cred, nil
}

// GetCredential fetches credential metadata without decrypting the secret.
func (s *Store) GetCredential(ctx context.Context, namespace, id string) (*Credential, error) {
	var cred Credential
	err := s.pool.QueryRow(ctx, `
		SELECT c.id, c.namespace, c.name, c.auth_type, c.header_name, c.query_param, c.username,
			c.key_version, COALESCE(t.status, ''), t.expires_at, COALESCE(t.scope, ''),
			c.last_used_at, COALESCE(c.created_by,''), COALESCE(c.updated_by,''), c.created_at, c.updated_at
		FROM connector_credentials c
		LEFT JOIN connector_oauth_tokens t
			ON t.namespace = c.namespace AND t.credential_id = c.id
		WHERE c.namespace=$1 AND c.id=$2
	`, namespace, id).Scan(
		&cred.ID, &cred.Namespace, &cred.Name, &cred.AuthType, &cred.HeaderName, &cred.QueryParam,
		&cred.Username, &cred.KeyVersion, &cred.OAuthStatus, &cred.OAuthExpiresAt, &cred.OAuthScope,
		&cred.LastUsedAt, &cred.CreatedBy, &cred.UpdatedBy, &cred.CreatedAt, &cred.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("get connector credential: %w", err)
	}
	return &cred, nil
}

// ListCredentials lists credential metadata for a namespace without secret values.
func (s *Store) ListCredentials(ctx context.Context, namespace string) ([]Credential, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT c.id, c.namespace, c.name, c.auth_type, c.header_name, c.query_param, c.username,
			c.key_version, COALESCE(t.status, ''), t.expires_at, COALESCE(t.scope, ''),
			c.last_used_at, COALESCE(c.created_by,''), COALESCE(c.updated_by,''), c.created_at, c.updated_at
		FROM connector_credentials c
		LEFT JOIN connector_oauth_tokens t
			ON t.namespace = c.namespace AND t.credential_id = c.id
		WHERE c.namespace=$1
		ORDER BY c.name ASC, c.id ASC
	`, namespace)
	if err != nil {
		return nil, fmt.Errorf("list connector credentials: %w", err)
	}
	defer rows.Close()

	var out []Credential
	for rows.Next() {
		var cred Credential
		if err := rows.Scan(
			&cred.ID, &cred.Namespace, &cred.Name, &cred.AuthType, &cred.HeaderName, &cred.QueryParam,
			&cred.Username, &cred.KeyVersion, &cred.OAuthStatus, &cred.OAuthExpiresAt, &cred.OAuthScope,
			&cred.LastUsedAt, &cred.CreatedBy, &cred.UpdatedBy, &cred.CreatedAt, &cred.UpdatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan connector credential: %w", err)
		}
		out = append(out, cred)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list connector credentials: %w", err)
	}
	if out == nil {
		out = []Credential{}
	}
	return out, nil
}

// UpdateCredential updates credential metadata and optionally rotates its encrypted secret.
func (s *Store) UpdateCredential(ctx context.Context, in UpdateCredentialInput) (*Credential, error) {
	existing, err := s.GetCredential(ctx, in.Namespace, in.ID)
	if err != nil {
		return nil, err
	}
	name := existing.Name
	if in.Name != nil {
		name = strings.TrimSpace(*in.Name)
	}
	authType := existing.AuthType
	if in.AuthType != nil {
		authType = strings.TrimSpace(*in.AuthType)
	}
	headerName := existing.HeaderName
	if in.HeaderName != nil {
		headerName = strings.TrimSpace(*in.HeaderName)
	}
	queryParam := existing.QueryParam
	if in.QueryParam != nil {
		queryParam = strings.TrimSpace(*in.QueryParam)
	}
	username := existing.Username
	if in.Username != nil {
		username = strings.TrimSpace(*in.Username)
	}
	if name == "" {
		return nil, fmt.Errorf("%w: credential name is required", ErrInvalidInput)
	}
	if existing.AuthType == AuthOAuth2 {
		if in.Secret != nil {
			return nil, fmt.Errorf("%w: oauth2 credential secrets cannot be rotated manually", ErrInvalidInput)
		}
		if in.AuthType != nil && authType != AuthOAuth2 {
			return nil, fmt.Errorf("%w: oauth2 credential authType cannot be changed", ErrInvalidInput)
		}
	} else if in.AuthType != nil && authType == AuthOAuth2 {
		return nil, fmt.Errorf("%w: credential authType cannot be changed to oauth2", ErrInvalidInput)
	}
	secretVal := ""
	rotateSecret := in.Secret != nil
	if rotateSecret {
		secretVal = *in.Secret
	}
	if err := ValidateCredentialInput(authType, headerName, queryParam, username, secretVal, rotateSecret && authType != AuthOAuth2); err != nil {
		return nil, err
	}

	var cred Credential
	if rotateSecret {
		if s.keys == nil {
			return nil, fmt.Errorf("credential encryption keys are not configured")
		}
		aad := BuildAAD(in.Namespace, in.ID)
		ciphertext, keyVersion, encErr := s.keys.EncryptWithAAD([]byte(secretVal), aad)
		if encErr != nil {
			return nil, fmt.Errorf("encrypt connector credential: %w", encErr)
		}
		err = s.pool.QueryRow(ctx, `
			UPDATE connector_credentials
			SET name=$3, auth_type=$4, header_name=$5, query_param=$6, username=$7,
				ciphertext=$8, key_version=$9, updated_by=$10, updated_at=now()
			WHERE namespace=$1 AND id=$2
			RETURNING id, namespace, name, auth_type, header_name, query_param, username,
				key_version, last_used_at, COALESCE(created_by,''), COALESCE(updated_by,''), created_at, updated_at
		`, in.Namespace, in.ID, name, authType, headerName, queryParam, username,
			ciphertext, keyVersion, nullableString(in.UpdatedBy)).Scan(
			&cred.ID, &cred.Namespace, &cred.Name, &cred.AuthType, &cred.HeaderName, &cred.QueryParam,
			&cred.Username, &cred.KeyVersion, &cred.LastUsedAt, &cred.CreatedBy, &cred.UpdatedBy, &cred.CreatedAt, &cred.UpdatedAt,
		)
	} else {
		err = s.pool.QueryRow(ctx, `
			UPDATE connector_credentials
			SET name=$3, auth_type=$4, header_name=$5, query_param=$6, username=$7,
				updated_by=$8, updated_at=now()
			WHERE namespace=$1 AND id=$2
			RETURNING id, namespace, name, auth_type, header_name, query_param, username,
				key_version, last_used_at, COALESCE(created_by,''), COALESCE(updated_by,''), created_at, updated_at
		`, in.Namespace, in.ID, name, authType, headerName, queryParam, username,
			nullableString(in.UpdatedBy)).Scan(
			&cred.ID, &cred.Namespace, &cred.Name, &cred.AuthType, &cred.HeaderName, &cred.QueryParam,
			&cred.Username, &cred.KeyVersion, &cred.LastUsedAt, &cred.CreatedBy, &cred.UpdatedBy, &cred.CreatedAt, &cred.UpdatedAt,
		)
	}
	if err != nil {
		if isPGCode(err, pgUniqueViolation) {
			return nil, fmt.Errorf("%w: credential %q already exists", ErrConflict, name)
		}
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("update connector credential: %w", err)
	}
	return &cred, nil
}

// DeleteCredential deletes a credential. Returns ErrCredentialInUse (wrapping ErrConflict) if referenced by a connector.
func (s *Store) DeleteCredential(ctx context.Context, namespace, id string) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM connector_credentials WHERE namespace=$1 AND id=$2`, namespace, id)
	if err != nil {
		if isPGCode(err, pgForeignKeyViolation) {
			return ErrCredentialInUse
		}
		return fmt.Errorf("delete connector credential: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// ResolveSecret decrypts a connector credential using length-prefixed AAD and updates last_used_at
// at most once per minute.
func (s *Store) ResolveSecret(ctx context.Context, namespace, credentialID string) (CredentialSecret, error) {
	if s.keys == nil {
		return CredentialSecret{}, fmt.Errorf("credential encryption keys are not configured")
	}
	var secret CredentialSecret
	var keyVersion int
	var ciphertext []byte
	var lastUsedAt *time.Time
	err := s.pool.QueryRow(ctx, `
		SELECT id, namespace, auth_type, header_name, query_param, username, key_version, ciphertext, last_used_at
		FROM connector_credentials
		WHERE namespace=$1 AND id=$2
	`, namespace, credentialID).Scan(
		&secret.ID, &secret.Namespace, &secret.AuthType, &secret.HeaderName,
		&secret.QueryParam, &secret.Username, &keyVersion, &ciphertext, &lastUsedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return CredentialSecret{}, ErrNotFound
		}
		return CredentialSecret{}, fmt.Errorf("load connector credential: %w", err)
	}
	if secret.AuthType == AuthOAuth2 {
		minter := s.oauthMinter
		if minter == nil {
			minter = NewOAuthTokenMinter(s, s.keys, s.oauthOpts)
		}
		token, tokErr := minter.ResolveAccessToken(ctx, secret.Namespace, secret.ID)
		if tokErr != nil {
			return CredentialSecret{}, tokErr
		}
		secret.Value = token
	} else {
		aad := BuildAAD(secret.Namespace, secret.ID)
		plaintext, decErr := s.keys.DecryptWithAAD(keyVersion, ciphertext, aad)
		if decErr != nil {
			return CredentialSecret{}, fmt.Errorf("decrypt connector credential: %w", decErr)
		}
		secret.Value = string(plaintext)
	}

	if lastUsedAt == nil || time.Since(*lastUsedAt) >= lastUsedThrottle {
		_, _ = s.pool.Exec(ctx, `
			UPDATE connector_credentials
			SET last_used_at = now()
			WHERE namespace=$1 AND id=$2
				AND (last_used_at IS NULL OR last_used_at < now() - interval '1 minute')
		`, namespace, credentialID)
	}
	return secret, nil
}

// CreateConnector creates a new connector within a namespace.
func (s *Store) CreateConnector(ctx context.Context, in CreateConnectorInput) (*Connector, error) {
	ns := strings.TrimSpace(in.Namespace)
	slug := strings.TrimSpace(in.Slug)
	if ns == "" {
		return nil, fmt.Errorf("%w: namespace is required", ErrInvalidInput)
	}
	if err := ValidateSlug(slug); err != nil {
		return nil, err
	}
	if err := ValidateIconKey(in.IconKey); err != nil {
		return nil, err
	}
	if err := ValidateIconURL(in.IconURL); err != nil {
		return nil, err
	}
	if _, err := ValidateUpstreamURL(in.UpstreamURL); err != nil {
		return nil, err
	}
	if credID := strings.TrimSpace(in.CredentialID); credID != "" {
		cred, credErr := s.GetCredential(ctx, ns, credID)
		if credErr != nil {
			if errors.Is(credErr, ErrNotFound) {
				return nil, fmt.Errorf("%w: credential not found in namespace", ErrInvalidInput)
			}
			return nil, credErr
		}
		if _, err := ValidateUpstreamURLForAuth(in.UpstreamURL, cred.AuthType); err != nil {
			return nil, err
		}
	}
	if err := ValidateRules(in.Rules); err != nil {
		return nil, err
	}
	kind := strings.TrimSpace(in.Kind)
	if kind == "" {
		kind = KindHTTP
	}
	if err := ValidateKind(kind); err != nil {
		return nil, err
	}
	toolLoadingMode, err := ValidateToolLoadingMode(in.ToolLoadingMode)
	if err != nil {
		return nil, err
	}
	if err := ValidateToolRules(in.AllowedTools); err != nil {
		return nil, err
	}
	if in.RateLimitRPS < 0 {
		return nil, fmt.Errorf("%w: rateLimitRps must be non-negative", ErrInvalidInput)
	}
	rulesJSON, err := marshalRules(in.Rules)
	if err != nil {
		return nil, err
	}
	allowedToolsJSON, err := marshalToolRules(in.AllowedTools)
	if err != nil {
		return nil, err
	}
	id, err := randomID("conn_")
	if err != nil {
		return nil, err
	}
	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	displayName := strings.TrimSpace(in.DisplayName)
	if displayName == "" {
		displayName = slug
	}

	var conn Connector
	var rawRules []byte
	var rawAllowedTools []byte
	err = s.pool.QueryRow(ctx, `
		INSERT INTO connectors (
			id, namespace, slug, display_name, description, icon_key, icon_url, upstream_url, credential_id, catalog_slug,
			enabled, kind, tool_loading_mode, rules, allowed_tools, rate_limit_rps, created_by, updated_by
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$17)
		RETURNING id, namespace, slug, display_name, description, icon_key, icon_url, upstream_url, COALESCE(credential_id,''), COALESCE(catalog_slug,''),
			enabled, kind, tool_loading_mode, tools_count, tools_discovered_at, rules, allowed_tools, rate_limit_rps, COALESCE(created_by,''), COALESCE(updated_by,''), created_at, updated_at
	`, id, ns, slug, displayName, strings.TrimSpace(in.Description), strings.TrimSpace(in.IconKey), strings.TrimSpace(in.IconURL), strings.TrimSpace(in.UpstreamURL),
		nullableString(in.CredentialID), nullableString(in.CatalogSlug), enabled, kind, toolLoadingMode, rulesJSON, allowedToolsJSON, in.RateLimitRPS, nullableString(in.CreatedBy)).Scan(
		&conn.ID, &conn.Namespace, &conn.Slug, &conn.DisplayName, &conn.Description,
		&conn.IconKey, &conn.IconURL,
		&conn.UpstreamURL, &conn.CredentialID, &conn.CatalogSlug, &conn.Enabled, &conn.Kind, &conn.ToolLoadingMode, &conn.ToolsCount, &conn.ToolsDiscoveredAt, &rawRules, &rawAllowedTools, &conn.RateLimitRPS,
		&conn.CreatedBy, &conn.UpdatedBy, &conn.CreatedAt, &conn.UpdatedAt,
	)
	if err != nil {
		if isPGCode(err, pgUniqueViolation) {
			return nil, fmt.Errorf("%w: connector %q already exists", ErrConflict, slug)
		}
		if isPGCode(err, pgForeignKeyViolation) {
			return nil, fmt.Errorf("%w: credential not found in namespace", ErrInvalidInput)
		}
		return nil, fmt.Errorf("create connector: %w", err)
	}
	conn.Rules, err = unmarshalRules(rawRules)
	if err != nil {
		return nil, err
	}
	conn.AllowedTools, err = unmarshalToolRules(rawAllowedTools)
	if err != nil {
		return nil, err
	}
	return &conn, nil
}

// GetConnector fetches a connector by namespace and slug.
func (s *Store) GetConnector(ctx context.Context, namespace, slug string) (*Connector, error) {
	return s.getConnector(ctx, `WHERE c.namespace=$1 AND c.slug=$2`, namespace, slug)
}

// GetConnectorByID fetches a connector by namespace and ID.
func (s *Store) GetConnectorByID(ctx context.Context, namespace, id string) (*Connector, error) {
	return s.getConnector(ctx, `WHERE c.namespace=$1 AND c.id=$2`, namespace, id)
}

func (s *Store) getConnector(ctx context.Context, where, namespace, key string) (*Connector, error) {
	var conn Connector
	var rawRules []byte
	var rawAllowedTools []byte
	query := `
		SELECT c.id, c.namespace, c.slug, c.display_name, c.description,
			CASE WHEN c.icon_key = '' AND c.icon_url = '' THEN COALESCE(cat.icon_key, '') ELSE c.icon_key END,
			CASE WHEN c.icon_key = '' AND c.icon_url = '' THEN COALESCE(cat.icon_url, '') ELSE c.icon_url END,
			c.upstream_url, COALESCE(c.credential_id,''), COALESCE(c.catalog_slug,''),
			c.enabled, c.kind, c.tool_loading_mode, c.tools_count, c.tools_discovered_at, c.rules, c.allowed_tools, c.rate_limit_rps, COALESCE(c.created_by,''), COALESCE(c.updated_by,''), c.created_at, c.updated_at
		FROM connectors c
		LEFT JOIN connector_catalog cat ON cat.slug = c.catalog_slug ` + where
	err := s.pool.QueryRow(ctx, query, namespace, key).Scan(
		&conn.ID, &conn.Namespace, &conn.Slug, &conn.DisplayName, &conn.Description,
		&conn.IconKey, &conn.IconURL,
		&conn.UpstreamURL, &conn.CredentialID, &conn.CatalogSlug, &conn.Enabled, &conn.Kind, &conn.ToolLoadingMode, &conn.ToolsCount, &conn.ToolsDiscoveredAt, &rawRules, &rawAllowedTools, &conn.RateLimitRPS,
		&conn.CreatedBy, &conn.UpdatedBy, &conn.CreatedAt, &conn.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("get connector: %w", err)
	}
	conn.Rules, err = unmarshalRules(rawRules)
	if err != nil {
		return nil, err
	}
	conn.AllowedTools, err = unmarshalToolRules(rawAllowedTools)
	if err != nil {
		return nil, err
	}
	return &conn, nil
}

// ListConnectors lists all connectors in a namespace.
func (s *Store) ListConnectors(ctx context.Context, namespace string) ([]Connector, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT c.id, c.namespace, c.slug, c.display_name, c.description,
			CASE WHEN c.icon_key = '' AND c.icon_url = '' THEN COALESCE(cat.icon_key, '') ELSE c.icon_key END,
			CASE WHEN c.icon_key = '' AND c.icon_url = '' THEN COALESCE(cat.icon_url, '') ELSE c.icon_url END,
			c.upstream_url, COALESCE(c.credential_id,''), COALESCE(c.catalog_slug,''),
			c.enabled, c.kind, c.tool_loading_mode, c.tools_count, c.tools_discovered_at, c.rules, c.allowed_tools, c.rate_limit_rps, COALESCE(c.created_by,''), COALESCE(c.updated_by,''), c.created_at, c.updated_at
		FROM connectors c
		LEFT JOIN connector_catalog cat ON cat.slug = c.catalog_slug
		WHERE c.namespace=$1
		ORDER BY c.slug ASC, c.id ASC
	`, namespace)
	if err != nil {
		return nil, fmt.Errorf("list connectors: %w", err)
	}
	defer rows.Close()

	var out []Connector
	for rows.Next() {
		var conn Connector
		var rawRules []byte
		var rawAllowedTools []byte
		if err := rows.Scan(
			&conn.ID, &conn.Namespace, &conn.Slug, &conn.DisplayName, &conn.Description,
			&conn.IconKey, &conn.IconURL,
			&conn.UpstreamURL, &conn.CredentialID, &conn.CatalogSlug, &conn.Enabled, &conn.Kind, &conn.ToolLoadingMode, &conn.ToolsCount, &conn.ToolsDiscoveredAt, &rawRules, &rawAllowedTools, &conn.RateLimitRPS,
			&conn.CreatedBy, &conn.UpdatedBy, &conn.CreatedAt, &conn.UpdatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan connector: %w", err)
		}
		conn.Rules, err = unmarshalRules(rawRules)
		if err != nil {
			return nil, err
		}
		conn.AllowedTools, err = unmarshalToolRules(rawAllowedTools)
		if err != nil {
			return nil, err
		}
		out = append(out, conn)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list connectors: %w", err)
	}
	if out == nil {
		out = []Connector{}
	}
	return out, nil
}

// UpdateConnector updates mutable fields of a connector.
func (s *Store) UpdateConnector(ctx context.Context, in UpdateConnectorInput) (*Connector, error) {
	existing, err := s.GetConnector(ctx, in.Namespace, in.Slug)
	if err != nil {
		return nil, err
	}
	displayName := existing.DisplayName
	if in.DisplayName != nil {
		displayName = strings.TrimSpace(*in.DisplayName)
	}
	description := existing.Description
	if in.Description != nil {
		description = strings.TrimSpace(*in.Description)
	}
	iconKey, iconURL, err := resolveConnectorIcons(existing.IconKey, existing.IconURL, in.IconKey, in.IconURL)
	if err != nil {
		return nil, err
	}
	upstreamURL := existing.UpstreamURL
	if in.UpstreamURL != nil {
		upstreamURL = strings.TrimSpace(*in.UpstreamURL)
		if _, err := ValidateUpstreamURL(upstreamURL); err != nil {
			return nil, err
		}
	}
	credID := existing.CredentialID
	if in.CredentialID != nil {
		credID = strings.TrimSpace(*in.CredentialID)
	}
	if credID != "" {
		cred, credErr := s.GetCredential(ctx, in.Namespace, credID)
		if credErr != nil {
			if errors.Is(credErr, ErrNotFound) {
				return nil, fmt.Errorf("%w: credential not found in namespace", ErrInvalidInput)
			}
			return nil, credErr
		}
		if _, err := ValidateUpstreamURLForAuth(upstreamURL, cred.AuthType); err != nil {
			return nil, err
		}
	}
	enabled := existing.Enabled
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	kind, toolLoadingMode, err := resolveConnectorKindAndMode(existing.Kind, existing.ToolLoadingMode, in.Kind, in.ToolLoadingMode)
	if err != nil {
		return nil, err
	}
	rules := existing.Rules
	if in.Rules != nil {
		rules = *in.Rules
		if err := ValidateRules(rules); err != nil {
			return nil, err
		}
	}
	allowedTools := existing.AllowedTools
	if in.AllowedTools != nil {
		allowedTools = *in.AllowedTools
		if err := ValidateToolRules(allowedTools); err != nil {
			return nil, err
		}
	}
	rateLimit := existing.RateLimitRPS
	if in.RateLimitRPS != nil {
		if *in.RateLimitRPS < 0 {
			return nil, fmt.Errorf("%w: rateLimitRps must be non-negative", ErrInvalidInput)
		}
		rateLimit = *in.RateLimitRPS
	}
	rulesJSON, err := marshalRules(rules)
	if err != nil {
		return nil, err
	}
	allowedToolsJSON, err := marshalToolRules(allowedTools)
	if err != nil {
		return nil, err
	}

	var conn Connector
	var rawRules []byte
	var rawAllowedTools []byte
	err = s.pool.QueryRow(ctx, `
		UPDATE connectors
		SET display_name=$3, description=$4, icon_key=$5, icon_url=$6, upstream_url=$7, credential_id=$8,
			enabled=$9, kind=$10, tool_loading_mode=$11, rules=$12, allowed_tools=$13, rate_limit_rps=$14, updated_by=$15, updated_at=now()
		WHERE namespace=$1 AND slug=$2
		RETURNING id, namespace, slug, display_name, description, icon_key, icon_url, upstream_url, COALESCE(credential_id,''), COALESCE(catalog_slug,''),
			enabled, kind, tool_loading_mode, tools_count, tools_discovered_at, rules, allowed_tools, rate_limit_rps, COALESCE(created_by,''), COALESCE(updated_by,''), created_at, updated_at
	`, in.Namespace, in.Slug, displayName, description, iconKey, iconURL, upstreamURL, nullableString(credID),
		enabled, kind, toolLoadingMode, rulesJSON, allowedToolsJSON, rateLimit, nullableString(in.UpdatedBy)).Scan(
		&conn.ID, &conn.Namespace, &conn.Slug, &conn.DisplayName, &conn.Description,
		&conn.IconKey, &conn.IconURL,
		&conn.UpstreamURL, &conn.CredentialID, &conn.CatalogSlug, &conn.Enabled, &conn.Kind, &conn.ToolLoadingMode, &conn.ToolsCount, &conn.ToolsDiscoveredAt, &rawRules, &rawAllowedTools, &conn.RateLimitRPS,
		&conn.CreatedBy, &conn.UpdatedBy, &conn.CreatedAt, &conn.UpdatedAt,
	)
	if err != nil {
		if isPGCode(err, pgForeignKeyViolation) {
			return nil, fmt.Errorf("%w: credential not found in namespace", ErrInvalidInput)
		}
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("update connector: %w", err)
	}
	conn.Rules, err = unmarshalRules(rawRules)
	if err != nil {
		return nil, err
	}
	conn.AllowedTools, err = unmarshalToolRules(rawAllowedTools)
	if err != nil {
		return nil, err
	}
	return &conn, nil
}

func resolveConnectorKindAndMode(existingKind, existingMode string, patchKind, patchMode *string) (string, string, error) {
	kind := existingKind
	if kind == "" {
		kind = KindHTTP
	}
	if patchKind != nil {
		kind = strings.TrimSpace(*patchKind)
		if err := ValidateKind(kind); err != nil {
			return "", "", err
		}
	}
	mode := existingMode
	if mode == "" {
		mode = ToolLoadingModeAuto
	}
	if patchMode != nil {
		var err error
		mode, err = ValidateToolLoadingMode(*patchMode)
		if err != nil {
			return "", "", err
		}
	}
	return kind, mode, nil
}

func resolveConnectorIcons(existingKey, existingURL string, patchKey, patchURL *string) (string, string, error) {
	iconKey := existingKey
	if patchKey != nil {
		iconKey = strings.TrimSpace(*patchKey)
		if err := ValidateIconKey(iconKey); err != nil {
			return "", "", err
		}
	}
	iconURL := existingURL
	if patchURL != nil {
		iconURL = strings.TrimSpace(*patchURL)
		if err := ValidateIconURL(iconURL); err != nil {
			return "", "", err
		}
	}
	return iconKey, iconURL, nil
}

// DeleteConnector deletes a connector and cascades to bindings.
func (s *Store) DeleteConnector(ctx context.Context, namespace, slug string) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM connectors WHERE namespace=$1 AND slug=$2`, namespace, slug)
	if err != nil {
		return fmt.Errorf("delete connector: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// CreateBinding creates a connector binding for a target.
func (s *Store) CreateBinding(ctx context.Context, in CreateBindingInput) (*Binding, error) {
	ns := strings.TrimSpace(in.Namespace)
	connID := strings.TrimSpace(in.ConnectorID)
	targetID := strings.TrimSpace(in.TargetID)
	if ns == "" || connID == "" || targetID == "" {
		return nil, fmt.Errorf("%w: namespace, connectorId, and targetId are required", ErrInvalidInput)
	}
	if err := ValidateTargetType(in.TargetType); err != nil {
		return nil, err
	}
	if err := ValidateRules(in.Rules); err != nil {
		return nil, err
	}
	if err := ValidateToolRules(in.AllowedTools); err != nil {
		return nil, err
	}
	rulesJSON, err := marshalRules(in.Rules)
	if err != nil {
		return nil, err
	}
	allowedToolsJSON, err := marshalToolRules(in.AllowedTools)
	if err != nil {
		return nil, err
	}
	id, err := randomID("cbind_")
	if err != nil {
		return nil, err
	}
	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}

	var b Binding
	var rawRules []byte
	var rawAllowedTools []byte
	err = s.pool.QueryRow(ctx, `
		INSERT INTO connector_bindings (
			id, namespace, connector_id, target_type, target_id, enabled, rules, allowed_tools, created_by, updated_by
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$9)
		RETURNING id, namespace, connector_id, target_type, target_id, enabled, rules, allowed_tools,
			COALESCE(created_by,''), COALESCE(updated_by,''), created_at, updated_at
	`, id, ns, connID, in.TargetType, targetID, enabled, rulesJSON, allowedToolsJSON, nullableString(in.CreatedBy)).Scan(
		&b.ID, &b.Namespace, &b.ConnectorID, &b.TargetType, &b.TargetID,
		&b.Enabled, &rawRules, &rawAllowedTools, &b.CreatedBy, &b.UpdatedBy, &b.CreatedAt, &b.UpdatedAt,
	)
	if err != nil {
		if isPGCode(err, pgUniqueViolation) {
			return nil, fmt.Errorf("%w: binding already exists for target", ErrConflict)
		}
		if isPGCode(err, pgForeignKeyViolation) {
			return nil, fmt.Errorf("%w: connector not found in namespace", ErrInvalidInput)
		}
		return nil, fmt.Errorf("create connector binding: %w", err)
	}
	b.Rules, err = unmarshalRules(rawRules)
	if err != nil {
		return nil, err
	}
	b.AllowedTools, err = unmarshalToolRules(rawAllowedTools)
	if err != nil {
		return nil, err
	}
	return &b, nil
}

// ListBindings lists bindings in a namespace, optionally filtered by targetType and targetId.
func (s *Store) ListBindings(ctx context.Context, namespace, targetType, targetID string) ([]Binding, error) {
	query := `
		SELECT id, namespace, connector_id, target_type, target_id, enabled, rules, allowed_tools,
			COALESCE(created_by,''), COALESCE(updated_by,''), created_at, updated_at
		FROM connector_bindings
		WHERE namespace=$1`
	args := []any{namespace}
	if targetType != "" {
		args = append(args, targetType)
		query += fmt.Sprintf(" AND target_type=$%d", len(args))
	}
	if targetID != "" {
		args = append(args, targetID)
		query += fmt.Sprintf(" AND target_id=$%d", len(args))
	}
	query += " ORDER BY created_at DESC, id DESC"

	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list connector bindings: %w", err)
	}
	defer rows.Close()

	var out []Binding
	for rows.Next() {
		var b Binding
		var rawRules []byte
		var rawAllowedTools []byte
		if err := rows.Scan(
			&b.ID, &b.Namespace, &b.ConnectorID, &b.TargetType, &b.TargetID,
			&b.Enabled, &rawRules, &rawAllowedTools, &b.CreatedBy, &b.UpdatedBy, &b.CreatedAt, &b.UpdatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan connector binding: %w", err)
		}
		b.Rules, err = unmarshalRules(rawRules)
		if err != nil {
			return nil, err
		}
		b.AllowedTools, err = unmarshalToolRules(rawAllowedTools)
		if err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list connector bindings: %w", err)
	}
	if out == nil {
		out = []Binding{}
	}
	return out, nil
}

// DeleteBinding removes a connector binding by namespace and ID.
func (s *Store) DeleteBinding(ctx context.Context, namespace, id string) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM connector_bindings WHERE namespace=$1 AND id=$2`, namespace, id)
	if err != nil {
		return fmt.Errorf("delete connector binding: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// IssueCapability creates a pending connector capability token and links allowed connectors.
func (s *Store) IssueCapability(ctx context.Context, in IssueCapabilityInput) (string, *Capability, error) {
	if in.Namespace == "" || in.SandboxName == "" || in.CreationID == "" || !in.ExpiresAt.After(time.Now()) {
		return "", nil, fmt.Errorf("%w: invalid connector capability input", ErrInvalidInput)
	}
	id, err := randomID("ccap_")
	if err != nil {
		return "", nil, err
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", nil, fmt.Errorf("generate connector capability token: %w", err)
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	hash := sha256.Sum256([]byte(token))

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return "", nil, fmt.Errorf("begin issue capability tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var capRow Capability
	err = tx.QueryRow(ctx, `
		INSERT INTO connector_capabilities (
			id, token_hash, namespace, sandbox_name, creation_id,
			task_id, execution_id, agent_id, thread_id, state, expires_at
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,'pending',$10)
		RETURNING id, token_hash, namespace, sandbox_name, sandbox_uid, creation_id,
			COALESCE(task_id,''), COALESCE(execution_id,''), COALESCE(agent_id,''), COALESCE(thread_id,''),
			state, expires_at, revoked_at, created_at, updated_at
	`, id, hash[:], in.Namespace, in.SandboxName, in.CreationID,
		nullableString(in.TaskID), nullableString(in.ExecutionID),
		nullableString(in.AgentID), nullableString(in.ThreadID), in.ExpiresAt).Scan(
		&capRow.ID, &capRow.TokenHash, &capRow.Namespace, &capRow.SandboxName, &capRow.SandboxUID, &capRow.CreationID,
		&capRow.TaskID, &capRow.ExecutionID, &capRow.AgentID, &capRow.ThreadID,
		&capRow.State, &capRow.ExpiresAt, &capRow.RevokedAt, &capRow.CreatedAt, &capRow.UpdatedAt,
	)
	if err != nil {
		return "", nil, fmt.Errorf("insert connector capability: %w", err)
	}
	for _, connID := range in.ConnectorIDs {
		trimmed := strings.TrimSpace(connID)
		if trimmed == "" {
			continue
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO connector_capability_bindings (namespace, capability_id, connector_id)
			VALUES ($1,$2,$3)
			ON CONFLICT DO NOTHING
		`, in.Namespace, id, trimmed); err != nil {
			if isPGCode(err, pgForeignKeyViolation) {
				return "", nil, fmt.Errorf("%w: connector %q not found in namespace", ErrInvalidInput, trimmed)
			}
			return "", nil, fmt.Errorf("insert connector capability binding: %w", err)
		}
		capRow.ConnectorIDs = append(capRow.ConnectorIDs, trimmed)
	}
	if err := tx.Commit(ctx); err != nil {
		return "", nil, fmt.Errorf("commit issue capability tx: %w", err)
	}
	return token, &capRow, nil
}

// ActivateCapability transitions a pending capability to active for the given sandbox UID.
func (s *Store) ActivateCapability(ctx context.Context, tokenHash []byte, sandboxUID string) error {
	if strings.TrimSpace(sandboxUID) == "" {
		return fmt.Errorf("%w: sandboxUID is required", ErrInvalidInput)
	}
	tag, err := s.pool.Exec(ctx, `
		UPDATE connector_capabilities
		SET sandbox_uid=$2, state='active', updated_at=now()
		WHERE token_hash=$1 AND state='pending' AND expires_at > now()
	`, tokenHash, sandboxUID)
	if err != nil {
		return fmt.Errorf("activate connector capability: %w", err)
	}
	if tag.RowsAffected() != 1 {
		return fmt.Errorf("pending connector capability is unavailable")
	}
	return nil
}

// RevokeCapability revokes a single capability by token hash.
func (s *Store) RevokeCapability(ctx context.Context, tokenHash []byte) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE connector_capabilities
		SET state='revoked', revoked_at=now(), updated_at=now()
		WHERE token_hash=$1 AND state <> 'revoked'
	`, tokenHash)
	if err != nil {
		return fmt.Errorf("revoke connector capability: %w", err)
	}
	return nil
}

// RevokeSandboxCapabilities revokes all non-revoked capabilities for a sandbox instance.
func (s *Store) RevokeSandboxCapabilities(ctx context.Context, namespace, sandboxName, creationID string) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE connector_capabilities
		SET state='revoked', revoked_at=now(), updated_at=now()
		WHERE namespace=$1 AND sandbox_name=$2 AND creation_id=$3 AND state <> 'revoked'
	`, namespace, sandboxName, creationID)
	if err != nil {
		return fmt.Errorf("revoke sandbox connector capabilities: %w", err)
	}
	return nil
}

// SweepExpiredCapabilities marks expired pending and active capabilities as expired
// and prunes expired or revoked capability rows older than 24 hours.
func (s *Store) SweepExpiredCapabilities(ctx context.Context) (int64, error) {
	tag, err := s.pool.Exec(ctx, `
		UPDATE connector_capabilities
		SET state='expired', updated_at=now()
		WHERE state IN ('pending', 'active') AND expires_at <= now()
	`)
	if err != nil {
		return 0, fmt.Errorf("sweep expired connector capabilities: %w", err)
	}
	if _, err := s.pool.Exec(ctx, `
		DELETE FROM connector_capabilities
		WHERE state IN ('expired', 'revoked') AND updated_at <= now() - interval '24 hours'
	`); err != nil {
		return tag.RowsAffected(), fmt.Errorf("prune stale connector capabilities: %w", err)
	}
	return tag.RowsAffected(), nil
}

// UpsertMCPSession records ownership of an upstream MCP session ID (stored as SHA-256 hash).
// If an existing row belongs to a different execution_key or namespace, ErrMCPSessionCollision is returned.
func (s *Store) UpsertMCPSession(ctx context.Context, namespace, connectorID, sessionID, executionKey string, expiresAt time.Time) error {
	hash := sha256.Sum256([]byte(sessionID))
	if _, err := s.pool.Exec(ctx, `
		INSERT INTO connector_mcp_sessions (
			connector_id, session_id_hash, execution_key, namespace, expires_at
		) VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (connector_id, session_id_hash) DO NOTHING
	`, connectorID, hash[:], executionKey, namespace, expiresAt); err != nil {
		return fmt.Errorf("upsert mcp session: %w", err)
	}
	var existingExec, existingNS string
	var revokedAt *time.Time
	err := s.pool.QueryRow(ctx, `
		SELECT execution_key, namespace, revoked_at
		FROM connector_mcp_sessions
		WHERE connector_id=$1 AND session_id_hash=$2
	`, connectorID, hash[:]).Scan(&existingExec, &existingNS, &revokedAt)
	if err != nil {
		return fmt.Errorf("verify upserted mcp session: %w", err)
	}
	if existingExec != executionKey || existingNS != namespace {
		return ErrMCPSessionCollision
	}
	if revokedAt != nil {
		return ErrMCPSessionCollision
	}
	return nil
}

// VerifyMCPSession reports whether the given session ID is active, unrevoked, and owned by executionKey and namespace.
func (s *Store) VerifyMCPSession(ctx context.Context, namespace, connectorID, sessionID, executionKey string) (bool, error) {
	hash := sha256.Sum256([]byte(sessionID))
	var ok bool
	err := s.pool.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM connector_mcp_sessions
			WHERE connector_id=$1
			  AND session_id_hash=$2
			  AND execution_key=$3
			  AND namespace=$4
			  AND revoked_at IS NULL
			  AND expires_at > now()
		)
	`, connectorID, hash[:], executionKey, namespace).Scan(&ok)
	if err != nil {
		return false, fmt.Errorf("verify mcp session: %w", err)
	}
	return ok, nil
}

// RevokeMCPSession marks an owned MCP session as revoked across all replicas.
func (s *Store) RevokeMCPSession(ctx context.Context, namespace, connectorID, sessionID, executionKey string) error {
	hash := sha256.Sum256([]byte(sessionID))
	if _, err := s.pool.Exec(ctx, `
		UPDATE connector_mcp_sessions
		SET revoked_at=now()
		WHERE connector_id=$1
		  AND session_id_hash=$2
		  AND execution_key=$3
		  AND namespace=$4
		  AND revoked_at IS NULL
	`, connectorID, hash[:], executionKey, namespace); err != nil {
		return fmt.Errorf("revoke mcp session: %w", err)
	}
	return nil
}

// SweepExpiredMCPSessions deletes expired sessions and revoked sessions older than one hour.
func (s *Store) SweepExpiredMCPSessions(ctx context.Context) (int64, error) {
	tag, err := s.pool.Exec(ctx, `
		DELETE FROM connector_mcp_sessions
		WHERE expires_at <= now()
		   OR (revoked_at IS NOT NULL AND revoked_at <= now() - interval '1 hour')
	`)
	if err != nil {
		return 0, fmt.Errorf("sweep expired mcp sessions: %w", err)
	}
	return tag.RowsAffected(), nil
}

// AuthenticateToken performs a direct SHA-256 lookup with no TTL cache.
func (s *Store) AuthenticateToken(ctx context.Context, rawToken string) (Capability, error) {
	if rawToken == "" {
		return Capability{}, ErrUnauthorized
	}
	hash := sha256.Sum256([]byte(rawToken))
	var capRow Capability
	err := s.pool.QueryRow(ctx, `
		SELECT id, token_hash, namespace, sandbox_name, sandbox_uid, creation_id,
			COALESCE(task_id,''), COALESCE(execution_id,''), COALESCE(agent_id,''), COALESCE(thread_id,''),
			state, expires_at, revoked_at, created_at, updated_at
		FROM connector_capabilities
		WHERE token_hash=$1 AND state='active' AND revoked_at IS NULL AND expires_at > now()
	`, hash[:]).Scan(
		&capRow.ID, &capRow.TokenHash, &capRow.Namespace, &capRow.SandboxName, &capRow.SandboxUID, &capRow.CreationID,
		&capRow.TaskID, &capRow.ExecutionID, &capRow.AgentID, &capRow.ThreadID,
		&capRow.State, &capRow.ExpiresAt, &capRow.RevokedAt, &capRow.CreatedAt, &capRow.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Capability{}, ErrUnauthorized
		}
		return Capability{}, fmt.Errorf("authenticate connector capability: %w", err)
	}
	rows, err := s.pool.Query(ctx, `
		SELECT connector_id
		FROM connector_capability_bindings
		WHERE namespace=$1 AND capability_id=$2
	`, capRow.Namespace, capRow.ID)
	if err != nil {
		return Capability{}, fmt.Errorf("load connector capability bindings: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var connID string
		if err := rows.Scan(&connID); err != nil {
			return Capability{}, fmt.Errorf("scan connector capability binding: %w", err)
		}
		capRow.ConnectorIDs = append(capRow.ConnectorIDs, connID)
	}
	if err := rows.Err(); err != nil {
		return Capability{}, fmt.Errorf("load connector capability bindings: %w", err)
	}
	return capRow, nil
}

// ResolveConnectorAndBinding loads an enabled connector linked to the capability and the most specific
// enabled binding matching the capability's task, sandbox, thread, or agent.
func (s *Store) ResolveConnectorAndBinding(ctx context.Context, namespace, slug string, capRow Capability) (Connector, Binding, error) {
	conn, err := s.GetConnector(ctx, namespace, slug)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return Connector{}, Binding{}, ErrAccessDenied
		}
		return Connector{}, Binding{}, err
	}
	if !conn.Enabled {
		return Connector{}, Binding{}, ErrAccessDenied
	}
	allowed := false
	for _, id := range capRow.ConnectorIDs {
		if id == conn.ID {
			allowed = true
			break
		}
	}
	if !allowed {
		return Connector{}, Binding{}, ErrAccessDenied
	}

	candidates := []struct {
		targetType string
		targetID   string
	}{
		{TargetTask, capRow.TaskID},
		{TargetSandbox, capRow.SandboxName},
		{TargetThread, capRow.ThreadID},
		{TargetAgent, capRow.AgentID},
	}
	for _, c := range candidates {
		if strings.TrimSpace(c.targetID) == "" {
			continue
		}
		var b Binding
		var rawRules []byte
		var rawAllowedTools []byte
		err := s.pool.QueryRow(ctx, `
			SELECT id, namespace, connector_id, target_type, target_id, enabled, rules, allowed_tools,
				COALESCE(created_by,''), COALESCE(updated_by,''), created_at, updated_at
			FROM connector_bindings
			WHERE namespace=$1 AND connector_id=$2 AND target_type=$3 AND target_id=$4 AND enabled=true
		`, namespace, conn.ID, c.targetType, c.targetID).Scan(
			&b.ID, &b.Namespace, &b.ConnectorID, &b.TargetType, &b.TargetID,
			&b.Enabled, &rawRules, &rawAllowedTools, &b.CreatedBy, &b.UpdatedBy, &b.CreatedAt, &b.UpdatedAt,
		)
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		}
		if err != nil {
			return Connector{}, Binding{}, fmt.Errorf("resolve connector binding: %w", err)
		}
		b.Rules, err = unmarshalRules(rawRules)
		if err != nil {
			return Connector{}, Binding{}, err
		}
		b.AllowedTools, err = unmarshalToolRules(rawAllowedTools)
		if err != nil {
			return Connector{}, Binding{}, err
		}
		return *conn, b, nil
	}
	return Connector{}, Binding{}, ErrAccessDenied
}

// WriteAuditEvent persists an append-only connector audit event.
func (s *Store) WriteAuditEvent(ctx context.Context, event AuditEvent) error {
	if event.EventID == "" {
		id, err := randomID("caud_")
		if err != nil {
			return fmt.Errorf("%w: %v", ErrAuditUnavailable, err)
		}
		event.EventID = id
	}
	if _, err := s.pool.Exec(ctx, `
		INSERT INTO connector_audit_events (
			event_id, namespace, connector_id, connector_slug, capability_id,
			task_id, execution_id, sandbox_name, method, path, decision,
			status_code, reason, latency_ms, bytes_in, bytes_out, request_id
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17)
	`, event.EventID, event.Namespace, event.ConnectorID, event.ConnectorSlug, event.CapabilityID,
		event.TaskID, event.ExecutionID, event.SandboxName, event.Method, event.Path, event.Decision,
		event.StatusCode, event.Reason, event.LatencyMS, event.BytesIn, event.BytesOut, event.RequestID); err != nil {
		return fmt.Errorf("%w: %v", ErrAuditUnavailable, err)
	}
	return nil
}

func EncodeAuditCursor(createdAt time.Time, id int64) string {
	raw := createdAt.UTC().Format(time.RFC3339Nano) + "|" + strconv.FormatInt(id, 10)
	return base64.RawURLEncoding.EncodeToString([]byte(raw))
}

func encodeAuditCursor(createdAt time.Time, id int64) string {
	return EncodeAuditCursor(createdAt, id)
}

func DecodeAuditCursor(cursor string) (time.Time, int64, error) {
	raw, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil {
		return time.Time{}, 0, fmt.Errorf("%w: invalid cursor", ErrInvalidInput)
	}
	tsStr, idStr, ok := strings.Cut(string(raw), "|")
	if !ok {
		return time.Time{}, 0, fmt.Errorf("%w: invalid cursor", ErrInvalidInput)
	}
	ts, err := time.Parse(time.RFC3339Nano, tsStr)
	if err != nil {
		return time.Time{}, 0, fmt.Errorf("%w: invalid cursor timestamp", ErrInvalidInput)
	}
	id, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil {
		return time.Time{}, 0, fmt.Errorf("%w: invalid cursor id", ErrInvalidInput)
	}
	return ts, id, nil
}

// ListAuditEvents returns cursor-paginated connector audit events ordered by (created_at DESC, id DESC).
func (s *Store) ListAuditEvents(ctx context.Context, filter AuditEventFilter) (AuditEventPage, error) {
	if strings.TrimSpace(filter.Namespace) == "" {
		return AuditEventPage{}, fmt.Errorf("%w: namespace is required", ErrInvalidInput)
	}
	limit := filter.Limit
	if limit <= 0 {
		limit = defaultAuditLimit
	}
	if limit > maxAuditLimit {
		limit = maxAuditLimit
	}

	query := `
		SELECT id, event_id, namespace, connector_id, connector_slug, capability_id,
			task_id, execution_id, sandbox_name, method, path, decision,
			status_code, reason, latency_ms, bytes_in, bytes_out, request_id, created_at
		FROM connector_audit_events
		WHERE namespace=$1`
	args := []any{filter.Namespace}
	if filter.Slug != "" {
		args = append(args, filter.Slug)
		query += fmt.Sprintf(" AND connector_slug=$%d", len(args))
	}
	if filter.TaskID != "" {
		args = append(args, filter.TaskID)
		query += fmt.Sprintf(" AND task_id=$%d", len(args))
	}
	if filter.Decision != "" {
		args = append(args, filter.Decision)
		query += fmt.Sprintf(" AND decision=$%d", len(args))
	}
	if filter.Cursor != "" {
		cursorTS, cursorID, err := DecodeAuditCursor(filter.Cursor)
		if err != nil {
			return AuditEventPage{}, err
		}
		args = append(args, cursorTS, cursorID)
		query += fmt.Sprintf(" AND (created_at, id) < ($%d, $%d)", len(args)-1, len(args))
	}
	args = append(args, limit+1)
	query += fmt.Sprintf(" ORDER BY created_at DESC, id DESC LIMIT $%d", len(args))

	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return AuditEventPage{}, fmt.Errorf("list connector audit events: %w", err)
	}
	defer rows.Close()

	var events []AuditEvent
	for rows.Next() {
		var ev AuditEvent
		if err := rows.Scan(
			&ev.ID, &ev.EventID, &ev.Namespace, &ev.ConnectorID, &ev.ConnectorSlug, &ev.CapabilityID,
			&ev.TaskID, &ev.ExecutionID, &ev.SandboxName, &ev.Method, &ev.Path, &ev.Decision,
			&ev.StatusCode, &ev.Reason, &ev.LatencyMS, &ev.BytesIn, &ev.BytesOut, &ev.RequestID, &ev.CreatedAt,
		); err != nil {
			return AuditEventPage{}, fmt.Errorf("scan connector audit event: %w", err)
		}
		events = append(events, ev)
	}
	if err := rows.Err(); err != nil {
		return AuditEventPage{}, fmt.Errorf("list connector audit events: %w", err)
	}

	page := AuditEventPage{Events: events}
	if len(events) > limit {
		last := events[limit-1]
		page.NextCursor = encodeAuditCursor(last.CreatedAt, last.ID)
		page.Events = events[:limit]
	}
	if page.Events == nil {
		page.Events = []AuditEvent{}
	}
	return page, nil
}
