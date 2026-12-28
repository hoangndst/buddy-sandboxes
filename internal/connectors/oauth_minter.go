package connectors

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/hoangndst/buddy-sandboxes/internal/credentials"
	"github.com/jackc/pgx/v5"
)

const (
	oauthRefreshTxTimeout          = 15 * time.Second
	oauthAccessExpiredNoRefreshMsg = "oauth access token expired without refresh token"
)

// OAuthTokenRecord represents a row in connector_oauth_tokens.
type OAuthTokenRecord struct {
	CredentialID           string
	Namespace              string
	Status                 string
	TokenEndpoint          string
	ClientID               string
	ClientSecretCiphertext []byte
	ClientSecretKeyVersion int
	AccessTokenCiphertext  []byte
	AccessTokenKeyVersion  int
	RefreshTokenCiphertext []byte
	RefreshTokenKeyVersion int
	TokenType              string
	Scope                  string
	ExpiresAt              *time.Time
	LastRefreshedAt        *time.Time
	RefreshError           string
	UpdatedAt              time.Time
}

// OAuthTokenLockTx abstracts the write operations allowed while holding a row lock
// on connector_oauth_tokens (SELECT ... FOR UPDATE in Postgres).
type OAuthTokenLockTx interface {
	SaveRefreshed(ctx context.Context, accessCT []byte, accessKV int, refreshCT []byte, refreshKV int, tokenType, scope string, expiresAt *time.Time) error
	MarkExpired(ctx context.Context, refreshErr string) error
}

// OAuthTokenLockBackend abstracts the locking and storage layer used by OAuthTokenMinter.
type OAuthTokenLockBackend interface {
	LoadOAuthToken(ctx context.Context, namespace, credentialID string) (*OAuthTokenRecord, error)
	WithLockedOAuthToken(ctx context.Context, namespace, credentialID string, fn func(ctx context.Context, rec *OAuthTokenRecord, tx OAuthTokenLockTx) error) error
}

// OAuthTokenMinter resolves valid OAuth 2.1 access tokens with multi-replica
// database row-level locking on refresh.
type OAuthTokenMinter struct {
	backend    OAuthTokenLockBackend
	keys       *credentials.KeySet
	clientOpts OAuthClientOptions
	now        func() time.Time
}

// NewOAuthTokenMinter constructs an OAuthTokenMinter.
func NewOAuthTokenMinter(backend OAuthTokenLockBackend, keys *credentials.KeySet, opts OAuthClientOptions) *OAuthTokenMinter {
	return &OAuthTokenMinter{
		backend:    backend,
		keys:       keys,
		clientOpts: opts,
		now:        time.Now,
	}
}

// ResolveAccessToken returns a valid decrypted access token for an OAuth 2.1 credential.
// Fast path avoids locking when expires_at > now() + 60s. When expired or near-expiry,
// it acquires a FOR UPDATE transaction lock, re-checks expiry, and refreshes at most once.
func (m *OAuthTokenMinter) ResolveAccessToken(ctx context.Context, namespace, credentialID string) (string, error) {
	if m == nil || m.backend == nil || m.keys == nil {
		return "", fmt.Errorf("oauth token minter is not configured")
	}

	// Fast path: read without lock.
	rec, err := m.backend.LoadOAuthToken(ctx, namespace, credentialID)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return "", ErrUnauthorized
		}
		return "", err
	}
	now := m.now()
	if m.isTokenFresh(rec, now) {
		return m.decryptAccessToken(rec)
	}
	if rec.Status != OAuthStatusConnected {
		return "", ErrUnauthorized
	}

	// Refresh path: acquire exclusive row lock within a 15s transaction context.
	txCtx, cancel := context.WithTimeout(ctx, oauthRefreshTxTimeout)
	defer cancel()

	var resolvedToken string
	var authFailed bool
	err = m.backend.WithLockedOAuthToken(txCtx, namespace, credentialID, func(lockedCtx context.Context, locked *OAuthTokenRecord, tx OAuthTokenLockTx) error {
		checkNow := m.now()
		// Re-check after acquiring lock: another replica may have already refreshed.
		if m.isTokenFresh(locked, checkNow) {
			tok, decErr := m.decryptAccessToken(locked)
			if decErr != nil {
				return decErr
			}
			resolvedToken = tok
			return nil
		}
		if locked.Status != OAuthStatusConnected {
			authFailed = true
			return nil
		}
		if len(locked.RefreshTokenCiphertext) == 0 {
			tok, expired, err := m.resolveNoRefreshToken(lockedCtx, locked, tx, checkNow)
			if err != nil {
				return err
			}
			resolvedToken = tok
			authFailed = expired
			return nil
		}
		if _, urlErr := ValidateUpstreamURL(locked.TokenEndpoint); urlErr != nil {
			return urlErr
		}

		refreshAAD := BuildOAuthAAD(OAuthAADPurposeRefreshToken, locked.Namespace, locked.CredentialID)
		refreshPlain, decErr := m.keys.DecryptWithAAD(locked.RefreshTokenKeyVersion, locked.RefreshTokenCiphertext, refreshAAD)
		if decErr != nil {
			return fmt.Errorf("decrypt oauth refresh token: %w", decErr)
		}

		var clientSecret string
		if len(locked.ClientSecretCiphertext) > 0 {
			secretAAD := BuildOAuthAAD(OAuthAADPurposeClientSecret, locked.Namespace, locked.CredentialID)
			secretPlain, secErr := m.keys.DecryptWithAAD(locked.ClientSecretKeyVersion, locked.ClientSecretCiphertext, secretAAD)
			if secErr != nil {
				return fmt.Errorf("decrypt oauth client secret: %w", secErr)
			}
			clientSecret = string(secretPlain)
		}

		tokResp, refErr := RefreshOAuthToken(lockedCtx, RefreshOAuthTokenInput{
			TokenEndpoint: locked.TokenEndpoint,
			RefreshToken:  string(refreshPlain),
			ClientID:      locked.ClientID,
			ClientSecret:  clientSecret,
		}, m.clientOpts)
		if refErr != nil {
			var oauthErr *OAuthTokenError
			if errors.As(refErr, &oauthErr) && oauthErr.Permanent {
				// 400/401 (e.g. invalid_grant): wipe ciphertexts, mark expired, commit.
				if markErr := tx.MarkExpired(lockedCtx, oauthRefreshRejectedMsg); markErr != nil {
					return fmt.Errorf("mark oauth token expired: %w", markErr)
				}
				authFailed = true
				return nil
			}
			// 5xx / timeout / network error: rollback preserves existing refresh token.
			return refErr
		}

		accessAAD := BuildOAuthAAD(OAuthAADPurposeAccessToken, locked.Namespace, locked.CredentialID)
		accessCT, accessKV, encErr := m.keys.EncryptWithAAD([]byte(tokResp.AccessToken), accessAAD)
		if encErr != nil {
			return fmt.Errorf("encrypt refreshed oauth access token: %w", encErr)
		}

		refreshCT := locked.RefreshTokenCiphertext
		refreshKV := locked.RefreshTokenKeyVersion
		if tokResp.RefreshToken != "" {
			newRefreshCT, newRefreshKV, rEncErr := m.keys.EncryptWithAAD([]byte(tokResp.RefreshToken), refreshAAD)
			if rEncErr != nil {
				return fmt.Errorf("encrypt refreshed oauth refresh token: %w", rEncErr)
			}
			refreshCT = newRefreshCT
			refreshKV = newRefreshKV
		}

		var expiresAt *time.Time
		if tokResp.ExpiresIn > 0 {
			exp := m.now().Add(time.Duration(tokResp.ExpiresIn) * time.Second)
			expiresAt = &exp
		}
		scope := tokResp.Scope
		if scope == "" {
			scope = locked.Scope
		}
		if saveErr := tx.SaveRefreshed(lockedCtx, accessCT, accessKV, refreshCT, refreshKV, tokResp.TokenType, scope, expiresAt); saveErr != nil {
			return fmt.Errorf("save refreshed oauth token: %w", saveErr)
		}
		resolvedToken = tokResp.AccessToken
		return nil
	})
	if err != nil {
		return "", err
	}
	if authFailed {
		return "", ErrUnauthorized
	}
	return resolvedToken, nil
}

func (m *OAuthTokenMinter) resolveNoRefreshToken(ctx context.Context, locked *OAuthTokenRecord, tx OAuthTokenLockTx, now time.Time) (string, bool, error) {
	if len(locked.AccessTokenCiphertext) > 0 && (locked.ExpiresAt == nil || locked.ExpiresAt.After(now)) {
		tok, err := m.decryptAccessToken(locked)
		if err != nil {
			return "", false, err
		}
		return tok, false, nil
	}
	if err := tx.MarkExpired(ctx, oauthAccessExpiredNoRefreshMsg); err != nil {
		return "", false, fmt.Errorf("mark oauth token expired: %w", err)
	}
	return "", true, nil
}

func (m *OAuthTokenMinter) isTokenFresh(rec *OAuthTokenRecord, now time.Time) bool {
	if rec == nil || rec.Status != OAuthStatusConnected || len(rec.AccessTokenCiphertext) == 0 {
		return false
	}
	if rec.ExpiresAt == nil {
		return true
	}
	return rec.ExpiresAt.After(now.Add(OAuthRefreshSkew))
}

func (m *OAuthTokenMinter) decryptAccessToken(rec *OAuthTokenRecord) (string, error) {
	aad := BuildOAuthAAD(OAuthAADPurposeAccessToken, rec.Namespace, rec.CredentialID)
	plain, err := m.keys.DecryptWithAAD(rec.AccessTokenKeyVersion, rec.AccessTokenCiphertext, aad)
	if err != nil {
		return "", fmt.Errorf("decrypt oauth access token: %w", err)
	}
	return string(plain), nil
}

// pgOAuthTokenTx implements OAuthTokenLockTx against a pgx.Tx.
type pgOAuthTokenTx struct {
	tx           pgx.Tx
	namespace    string
	credentialID string
}

func (p *pgOAuthTokenTx) SaveRefreshed(ctx context.Context, accessCT []byte, accessKV int, refreshCT []byte, refreshKV int, tokenType, scope string, expiresAt *time.Time) error {
	_, err := p.tx.Exec(ctx, `
		UPDATE connector_oauth_tokens
		SET status = 'connected',
			access_token_ciphertext = $3,
			access_token_key_version = $4,
			refresh_token_ciphertext = $5,
			refresh_token_key_version = $6,
			token_type = $7,
			scope = $8,
			expires_at = $9,
			last_refreshed_at = now(),
			refresh_error = '',
			updated_at = now()
		WHERE namespace = $1 AND credential_id = $2
	`, p.namespace, p.credentialID, accessCT, accessKV, refreshCT, refreshKV, tokenType, scope, expiresAt)
	return err
}

func (p *pgOAuthTokenTx) MarkExpired(ctx context.Context, refreshErr string) error {
	_, err := p.tx.Exec(ctx, `
		UPDATE connector_oauth_tokens
		SET status = 'expired',
			access_token_ciphertext = NULL,
			access_token_key_version = 0,
			refresh_token_ciphertext = NULL,
			refresh_token_key_version = 0,
			expires_at = NULL,
			refresh_error = $3,
			updated_at = now()
		WHERE namespace = $1 AND credential_id = $2
	`, p.namespace, p.credentialID, refreshErr)
	return err
}
