package connectors

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// OAuthStateInput holds the parameters for persisting a pending OAuth authorization state.
type OAuthStateInput struct {
	StateHash             []byte
	Namespace             string
	UserID                string
	ConnectorID           string
	CredentialID          string
	CodeVerifier          string
	AuthorizationEndpoint string
	TokenEndpoint         string
	Resource              string
	ClientID              string
	ClientSecret          string
	RedirectURI           string
	Scope                 string
	ReturnTo              string
	ExpiresAt             time.Time
}

// OAuthStateRecord holds a consumed OAuth authorization state with decrypted PKCE verifier
// and optional client secret.
type OAuthStateRecord struct {
	StateHash             []byte
	Namespace             string
	UserID                string
	ConnectorID           string
	CredentialID          string
	CodeVerifier          string
	AuthorizationEndpoint string
	TokenEndpoint         string
	Resource              string
	ClientID              string
	ClientSecret          string
	RedirectURI           string
	Scope                 string
	ReturnTo              string
	ExpiresAt             time.Time
}

// OAuthConnectedTokenInput holds plaintext tokens returned by an OAuth authorization code exchange.
type OAuthConnectedTokenInput struct {
	Namespace     string
	CredentialID  string
	TokenEndpoint string
	ClientID      string
	ClientSecret  string
	AccessToken   string
	RefreshToken  string
	TokenType     string
	Scope         string
	ExpiresAt     *time.Time
}

// LoadOAuthToken reads a connector_oauth_tokens row without acquiring a lock.
func (s *Store) LoadOAuthToken(ctx context.Context, namespace, credentialID string) (*OAuthTokenRecord, error) {
	var rec OAuthTokenRecord
	err := s.pool.QueryRow(ctx, `
		SELECT credential_id, namespace, status, token_endpoint, client_id,
			client_secret_ciphertext, client_secret_key_version,
			access_token_ciphertext, access_token_key_version,
			refresh_token_ciphertext, refresh_token_key_version,
			token_type, scope, expires_at, last_refreshed_at, refresh_error, updated_at
		FROM connector_oauth_tokens
		WHERE namespace = $1 AND credential_id = $2
	`, namespace, credentialID).Scan(
		&rec.CredentialID, &rec.Namespace, &rec.Status, &rec.TokenEndpoint, &rec.ClientID,
		&rec.ClientSecretCiphertext, &rec.ClientSecretKeyVersion,
		&rec.AccessTokenCiphertext, &rec.AccessTokenKeyVersion,
		&rec.RefreshTokenCiphertext, &rec.RefreshTokenKeyVersion,
		&rec.TokenType, &rec.Scope, &rec.ExpiresAt, &rec.LastRefreshedAt, &rec.RefreshError, &rec.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("load oauth token: %w", err)
	}
	return &rec, nil
}

// WithLockedOAuthToken runs fn inside a transaction holding a FOR UPDATE row lock
// on the credential's connector_oauth_tokens row. If fn returns an error, the transaction rolls back.
func (s *Store) WithLockedOAuthToken(
	ctx context.Context,
	namespace, credentialID string,
	fn func(ctx context.Context, rec *OAuthTokenRecord, tx OAuthTokenLockTx) error,
) error {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return fmt.Errorf("begin oauth token tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var rec OAuthTokenRecord
	err = tx.QueryRow(ctx, `
		SELECT credential_id, namespace, status, token_endpoint, client_id,
			client_secret_ciphertext, client_secret_key_version,
			access_token_ciphertext, access_token_key_version,
			refresh_token_ciphertext, refresh_token_key_version,
			token_type, scope, expires_at, last_refreshed_at, refresh_error, updated_at
		FROM connector_oauth_tokens
		WHERE namespace = $1 AND credential_id = $2
		FOR UPDATE
	`, namespace, credentialID).Scan(
		&rec.CredentialID, &rec.Namespace, &rec.Status, &rec.TokenEndpoint, &rec.ClientID,
		&rec.ClientSecretCiphertext, &rec.ClientSecretKeyVersion,
		&rec.AccessTokenCiphertext, &rec.AccessTokenKeyVersion,
		&rec.RefreshTokenCiphertext, &rec.RefreshTokenKeyVersion,
		&rec.TokenType, &rec.Scope, &rec.ExpiresAt, &rec.LastRefreshedAt, &rec.RefreshError, &rec.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		return fmt.Errorf("lock oauth token: %w", err)
	}

	if err := fn(ctx, &rec, &pgOAuthTokenTx{tx: tx, namespace: namespace, credentialID: credentialID}); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit oauth token tx: %w", err)
	}
	return nil
}

// CreateOAuthState persists a hashed OAuth state with AAD-encrypted PKCE verifier
// and optional client secret, and ensures a pending token row exists.
func (s *Store) CreateOAuthState(ctx context.Context, in OAuthStateInput) error {
	if s.keys == nil {
		return fmt.Errorf("credential encryption keys are not configured")
	}
	stateID := hex.EncodeToString(in.StateHash)
	verifierAAD := BuildOAuthAAD(OAuthAADPurposeStateVerifier, in.Namespace, stateID)
	verifierCT, verifierKV, err := s.keys.EncryptWithAAD([]byte(in.CodeVerifier), verifierAAD)
	if err != nil {
		return fmt.Errorf("encrypt oauth code verifier: %w", err)
	}

	var clientSecretCT []byte
	var clientSecretKV int
	if in.ClientSecret != "" {
		secretAAD := BuildOAuthAAD(OAuthAADPurposeClientSecret, in.Namespace, stateID)
		clientSecretCT, clientSecretKV, err = s.keys.EncryptWithAAD([]byte(in.ClientSecret), secretAAD)
		if err != nil {
			return fmt.Errorf("encrypt oauth client secret: %w", err)
		}
	}

	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return fmt.Errorf("begin oauth state tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx, `
		INSERT INTO connector_oauth_states (
			state_hash, namespace, user_id, connector_id, credential_id,
			code_verifier_ciphertext, code_verifier_key_version,
			authorization_endpoint, token_endpoint, resource,
			client_id, client_secret_ciphertext, client_secret_key_version,
			redirect_uri, scope, return_to, expires_at
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17)
	`, in.StateHash, in.Namespace, in.UserID, in.ConnectorID, in.CredentialID,
		verifierCT, verifierKV,
		in.AuthorizationEndpoint, in.TokenEndpoint, in.Resource,
		in.ClientID, clientSecretCT, clientSecretKV,
		in.RedirectURI, in.Scope, in.ReturnTo, in.ExpiresAt,
	); err != nil {
		return fmt.Errorf("insert oauth state: %w", err)
	}

	if _, err := tx.Exec(ctx, `
		INSERT INTO connector_oauth_tokens (credential_id, namespace, status)
		VALUES ($1, $2, 'pending')
		ON CONFLICT (credential_id) DO NOTHING
	`, in.CredentialID, in.Namespace); err != nil {
		return fmt.Errorf("initialize pending oauth token: %w", err)
	}

	return tx.Commit(ctx)
}

// ConsumeOAuthState atomically marks a valid, unconsumed, unexpired state as consumed
// and returns its decrypted PKCE verifier and optional client secret.
func (s *Store) ConsumeOAuthState(ctx context.Context, stateHash []byte) (*OAuthStateRecord, error) {
	if s.keys == nil {
		return nil, fmt.Errorf("credential encryption keys are not configured")
	}
	var rec OAuthStateRecord
	var verifierCT, clientSecretCT []byte
	var verifierKV, clientSecretKV int
	err := s.pool.QueryRow(ctx, `
		UPDATE connector_oauth_states
		SET consumed_at = now()
		WHERE state_hash = $1
			AND consumed_at IS NULL
			AND expires_at > now()
		RETURNING state_hash, namespace, user_id, connector_id, credential_id,
			code_verifier_ciphertext, code_verifier_key_version,
			authorization_endpoint, token_endpoint, resource,
			client_id, client_secret_ciphertext, client_secret_key_version,
			redirect_uri, scope, return_to, expires_at
	`, stateHash).Scan(
		&rec.StateHash, &rec.Namespace, &rec.UserID, &rec.ConnectorID, &rec.CredentialID,
		&verifierCT, &verifierKV,
		&rec.AuthorizationEndpoint, &rec.TokenEndpoint, &rec.Resource,
		&rec.ClientID, &clientSecretCT, &clientSecretKV,
		&rec.RedirectURI, &rec.Scope, &rec.ReturnTo, &rec.ExpiresAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrOAuthStateInvalid
		}
		return nil, fmt.Errorf("consume oauth state: %w", err)
	}

	stateID := hex.EncodeToString(rec.StateHash)
	verifierAAD := BuildOAuthAAD(OAuthAADPurposeStateVerifier, rec.Namespace, stateID)
	verifierPlain, err := s.keys.DecryptWithAAD(verifierKV, verifierCT, verifierAAD)
	if err != nil {
		return nil, fmt.Errorf("decrypt oauth code verifier: %w", err)
	}
	rec.CodeVerifier = string(verifierPlain)

	if len(clientSecretCT) > 0 {
		secretAAD := BuildOAuthAAD(OAuthAADPurposeClientSecret, rec.Namespace, stateID)
		secretPlain, err := s.keys.DecryptWithAAD(clientSecretKV, clientSecretCT, secretAAD)
		if err != nil {
			return nil, fmt.Errorf("decrypt oauth client secret: %w", err)
		}
		rec.ClientSecret = string(secretPlain)
	}
	return &rec, nil
}

// SaveConnectedOAuthToken encrypts and persists tokens after a successful authorization code exchange.
func (s *Store) SaveConnectedOAuthToken(ctx context.Context, in OAuthConnectedTokenInput) error {
	if s.keys == nil {
		return fmt.Errorf("credential encryption keys are not configured")
	}
	accessAAD := BuildOAuthAAD(OAuthAADPurposeAccessToken, in.Namespace, in.CredentialID)
	accessCT, accessKV, err := s.keys.EncryptWithAAD([]byte(in.AccessToken), accessAAD)
	if err != nil {
		return fmt.Errorf("encrypt oauth access token: %w", err)
	}

	var refreshCT []byte
	var refreshKV int
	if in.RefreshToken != "" {
		refreshAAD := BuildOAuthAAD(OAuthAADPurposeRefreshToken, in.Namespace, in.CredentialID)
		refreshCT, refreshKV, err = s.keys.EncryptWithAAD([]byte(in.RefreshToken), refreshAAD)
		if err != nil {
			return fmt.Errorf("encrypt oauth refresh token: %w", err)
		}
	}

	var clientSecretCT []byte
	var clientSecretKV int
	if in.ClientSecret != "" {
		secretAAD := BuildOAuthAAD(OAuthAADPurposeClientSecret, in.Namespace, in.CredentialID)
		clientSecretCT, clientSecretKV, err = s.keys.EncryptWithAAD([]byte(in.ClientSecret), secretAAD)
		if err != nil {
			return fmt.Errorf("encrypt oauth client secret: %w", err)
		}
	}

	tokenType := in.TokenType
	if tokenType == "" {
		tokenType = "Bearer"
	}

	_, err = s.pool.Exec(ctx, `
		INSERT INTO connector_oauth_tokens (
			credential_id, namespace, status, token_endpoint, client_id,
			client_secret_ciphertext, client_secret_key_version,
			access_token_ciphertext, access_token_key_version,
			refresh_token_ciphertext, refresh_token_key_version,
			token_type, scope, expires_at, last_refreshed_at, refresh_error, updated_at
		) VALUES ($1,$2,'connected',$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,now(),'',now())
		ON CONFLICT (credential_id) DO UPDATE SET
			status = 'connected',
			token_endpoint = EXCLUDED.token_endpoint,
			client_id = EXCLUDED.client_id,
			client_secret_ciphertext = EXCLUDED.client_secret_ciphertext,
			client_secret_key_version = EXCLUDED.client_secret_key_version,
			access_token_ciphertext = EXCLUDED.access_token_ciphertext,
			access_token_key_version = EXCLUDED.access_token_key_version,
			refresh_token_ciphertext = EXCLUDED.refresh_token_ciphertext,
			refresh_token_key_version = EXCLUDED.refresh_token_key_version,
			token_type = EXCLUDED.token_type,
			scope = EXCLUDED.scope,
			expires_at = EXCLUDED.expires_at,
			last_refreshed_at = now(),
			refresh_error = '',
			updated_at = now()
		WHERE connector_oauth_tokens.namespace = EXCLUDED.namespace
	`, in.CredentialID, in.Namespace, in.TokenEndpoint, in.ClientID,
		clientSecretCT, clientSecretKV,
		accessCT, accessKV,
		refreshCT, refreshKV,
		tokenType, in.Scope, in.ExpiresAt,
	)
	if err != nil {
		return fmt.Errorf("save connected oauth token: %w", err)
	}
	return nil
}

// DisconnectOAuthToken wipes all encrypted OAuth tokens for a credential, deletes any
// pending authorization states for that credential, and marks it disconnected.
func (s *Store) DisconnectOAuthToken(ctx context.Context, namespace, credentialID string) error {
	cred, err := s.GetCredential(ctx, namespace, credentialID)
	if err != nil {
		return err
	}
	if cred.AuthType != AuthOAuth2 {
		return fmt.Errorf("%w: credential is not an oauth2 credential", ErrInvalidInput)
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin disconnect oauth token tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx, `
		DELETE FROM connector_oauth_states
		WHERE namespace = $1 AND credential_id = $2
	`, namespace, credentialID); err != nil {
		return fmt.Errorf("delete pending oauth states: %w", err)
	}

	_, err = tx.Exec(ctx, `
		INSERT INTO connector_oauth_tokens (credential_id, namespace, status, refresh_error, updated_at)
		VALUES ($1, $2, 'disconnected', '', now())
		ON CONFLICT (credential_id) DO UPDATE SET
			status = 'disconnected',
			client_secret_ciphertext = NULL,
			client_secret_key_version = 0,
			access_token_ciphertext = NULL,
			access_token_key_version = 0,
			refresh_token_ciphertext = NULL,
			refresh_token_key_version = 0,
			expires_at = NULL,
			refresh_error = '',
			updated_at = now()
		WHERE connector_oauth_tokens.namespace = EXCLUDED.namespace
	`, credentialID, namespace)
	if err != nil {
		return fmt.Errorf("disconnect oauth token: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit disconnect oauth token tx: %w", err)
	}
	return nil
}

// SweepExpiredOAuthStates deletes expired OAuth authorization state rows.
func (s *Store) SweepExpiredOAuthStates(ctx context.Context) (int64, error) {
	tag, err := s.pool.Exec(ctx, `
		DELETE FROM connector_oauth_states
		WHERE expires_at < now()
	`)
	if err != nil {
		return 0, fmt.Errorf("sweep expired oauth states: %w", err)
	}
	return tag.RowsAffected(), nil
}

const (
	oauthAADPurposeCatalogClientSecret = "catalog_client_secret"
	oauthAADCatalogNamespace           = "platform"
)

// SetCatalogOAuthClientSecret encrypts and stores (or clears when empty) the platform-wide
// default OAuth client secret for a connector_catalog template.
func (s *Store) SetCatalogOAuthClientSecret(ctx context.Context, slug, secret string) error {
	if secret == "" {
		tag, err := s.pool.Exec(ctx, `
			UPDATE connector_catalog
			SET default_oauth_client_secret_ciphertext = NULL,
			    default_oauth_client_secret_key_version = NULL,
			    updated_at = NOW()
			WHERE slug = $1
		`, slug)
		if err != nil {
			return fmt.Errorf("clear catalog oauth client secret: %w", err)
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		return nil
	}
	if s.keys == nil {
		return fmt.Errorf("credential encryption keys are not configured")
	}
	aad := BuildOAuthAAD(oauthAADPurposeCatalogClientSecret, oauthAADCatalogNamespace, slug)
	ct, kv, err := s.keys.EncryptWithAAD([]byte(secret), aad)
	if err != nil {
		return fmt.Errorf("encrypt catalog oauth client secret: %w", err)
	}
	tag, err := s.pool.Exec(ctx, `
		UPDATE connector_catalog
		SET default_oauth_client_secret_ciphertext = $2,
		    default_oauth_client_secret_key_version = $3,
		    updated_at = NOW()
		WHERE slug = $1
	`, slug, ct, kv)
	if err != nil {
		return fmt.Errorf("save catalog oauth client secret: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// GetCatalogOAuthClient returns the platform-wide default OAuth client credentials and scope
// configured on a connector_catalog template. Returns empty strings when unconfigured.
func (s *Store) GetCatalogOAuthClient(ctx context.Context, slug string) (string, string, string, error) {
	var clientID, scope string
	var ct []byte
	var kv *int
	err := s.pool.QueryRow(ctx, `
		SELECT default_oauth_client_id, default_oauth_scope,
		       default_oauth_client_secret_ciphertext, default_oauth_client_secret_key_version
		FROM connector_catalog
		WHERE slug = $1 AND enabled = true
	`, slug).Scan(&clientID, &scope, &ct, &kv)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", "", "", nil
		}
		return "", "", "", fmt.Errorf("get catalog oauth client %q: %w", slug, err)
	}
	if clientID == "" {
		return "", "", "", nil
	}
	var secret string
	if len(ct) > 0 && kv != nil {
		if s.keys == nil {
			return "", "", "", fmt.Errorf("credential encryption keys are not configured")
		}
		aad := BuildOAuthAAD(oauthAADPurposeCatalogClientSecret, oauthAADCatalogNamespace, slug)
		plain, decErr := s.keys.DecryptWithAAD(*kv, ct, aad)
		if decErr != nil {
			return "", "", "", fmt.Errorf("decrypt catalog oauth client secret: %w", decErr)
		}
		secret = string(plain)
	}
	return clientID, secret, scope, nil
}
