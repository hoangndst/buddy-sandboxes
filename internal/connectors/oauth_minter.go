package connectors

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/hoangndst/buddy-sandboxes/internal/credentials"
	"github.com/jackc/pgx/v5"
)

const (
	oauthRefreshTxTimeout          = 15 * time.Second
	oauthRefreshLeaseTTL           = 20 * time.Second
	oauthRefreshLeaseWaitTimeout   = 15 * time.Second
	oauthRefreshLeasePollInterval  = 150 * time.Millisecond
	oauthRefreshPersistTimeout     = 5 * time.Second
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

// OAuthRefreshLeaseBackend abstracts optimistic refresh leasing so outbound HTTPS
// refresh calls never hold a Postgres FOR UPDATE transaction lock.
type OAuthRefreshLeaseBackend interface {
	ClaimRefreshLease(ctx context.Context, namespace, credentialID, leaseOwner string, leaseTTL time.Duration) (*OAuthTokenRecord, bool, error)
	SaveRefreshedWithLease(ctx context.Context, namespace, credentialID, leaseOwner string, accessCT []byte, accessKV int, refreshCT []byte, refreshKV int, tokenType, scope string, expiresAt *time.Time) error
	MarkExpiredWithLease(ctx context.Context, namespace, credentialID, leaseOwner, refreshErr string) error
	ReleaseRefreshLease(ctx context.Context, namespace, credentialID, leaseOwner string) error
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

	if leaseBackend, ok := m.backend.(OAuthRefreshLeaseBackend); ok {
		return m.resolveWithLease(ctx, leaseBackend, namespace, credentialID)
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

func newRefreshLeaseOwner() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

func (m *OAuthTokenMinter) resolveWithLease(ctx context.Context, leaseBackend OAuthRefreshLeaseBackend, namespace, credentialID string) (string, error) {
	owner, err := newRefreshLeaseOwner()
	if err != nil {
		return "", fmt.Errorf("generate oauth refresh lease owner: %w", err)
	}
	locked, claimed, err := leaseBackend.ClaimRefreshLease(ctx, namespace, credentialID, owner, oauthRefreshLeaseTTL)
	if err != nil {
		return "", err
	}
	if !claimed {
		return m.waitForLeasedRefresh(ctx, namespace, credentialID)
	}

	release := func() {
		relCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = leaseBackend.ReleaseRefreshLease(relCtx, namespace, credentialID, owner)
	}

	checkNow := m.now()
	if m.isTokenFresh(locked, checkNow) {
		release()
		return m.decryptAccessToken(locked)
	}
	if locked.Status != OAuthStatusConnected {
		release()
		return "", ErrUnauthorized
	}
	if len(locked.RefreshTokenCiphertext) == 0 {
		if len(locked.AccessTokenCiphertext) > 0 && (locked.ExpiresAt == nil || locked.ExpiresAt.After(checkNow)) {
			release()
			return m.decryptAccessToken(locked)
		}
		persistCtx, persistCancel := context.WithTimeout(context.WithoutCancel(ctx), oauthRefreshPersistTimeout)
		defer persistCancel()
		_ = leaseBackend.MarkExpiredWithLease(persistCtx, namespace, credentialID, owner, oauthAccessExpiredNoRefreshMsg)
		return "", ErrUnauthorized
	}
	if _, urlErr := ValidateUpstreamURL(locked.TokenEndpoint); urlErr != nil {
		release()
		return "", urlErr
	}

	refreshAAD := BuildOAuthAAD(OAuthAADPurposeRefreshToken, locked.Namespace, locked.CredentialID)
	refreshPlain, decErr := m.keys.DecryptWithAAD(locked.RefreshTokenKeyVersion, locked.RefreshTokenCiphertext, refreshAAD)
	if decErr != nil {
		release()
		return "", fmt.Errorf("decrypt oauth refresh token: %w", decErr)
	}
	var clientSecret string
	if len(locked.ClientSecretCiphertext) > 0 {
		secretAAD := BuildOAuthAAD(OAuthAADPurposeClientSecret, locked.Namespace, locked.CredentialID)
		secretPlain, secErr := m.keys.DecryptWithAAD(locked.ClientSecretKeyVersion, locked.ClientSecretCiphertext, secretAAD)
		if secErr != nil {
			release()
			return "", fmt.Errorf("decrypt oauth client secret: %w", secErr)
		}
		clientSecret = string(secretPlain)
	}

	// Perform outbound HTTPS refresh with NO database transaction open.
	refreshCtx, cancel := context.WithTimeout(ctx, oauthRefreshTxTimeout)
	defer cancel()
	tokResp, refErr := RefreshOAuthToken(refreshCtx, RefreshOAuthTokenInput{
		TokenEndpoint: locked.TokenEndpoint,
		RefreshToken:  string(refreshPlain),
		ClientID:      locked.ClientID,
		ClientSecret:  clientSecret,
	}, m.clientOpts)
	if refErr != nil {
		var oauthErr *OAuthTokenError
		if errors.As(refErr, &oauthErr) && oauthErr.Permanent {
			persistCtx, persistCancel := context.WithTimeout(context.WithoutCancel(ctx), oauthRefreshPersistTimeout)
			defer persistCancel()
			if markErr := leaseBackend.MarkExpiredWithLease(persistCtx, namespace, credentialID, owner, oauthRefreshRejectedMsg); markErr != nil {
				return "", fmt.Errorf("mark oauth token expired: %w", markErr)
			}
			return "", ErrUnauthorized
		}
		release()
		return "", refErr
	}

	accessAAD := BuildOAuthAAD(OAuthAADPurposeAccessToken, locked.Namespace, locked.CredentialID)
	accessCT, accessKV, encErr := m.keys.EncryptWithAAD([]byte(tokResp.AccessToken), accessAAD)
	if encErr != nil {
		release()
		return "", fmt.Errorf("encrypt refreshed oauth access token: %w", encErr)
	}
	refreshCT := locked.RefreshTokenCiphertext
	refreshKV := locked.RefreshTokenKeyVersion
	if tokResp.RefreshToken != "" {
		newRefreshCT, newRefreshKV, rEncErr := m.keys.EncryptWithAAD([]byte(tokResp.RefreshToken), refreshAAD)
		if rEncErr != nil {
			release()
			return "", fmt.Errorf("encrypt refreshed oauth refresh token: %w", rEncErr)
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
	// Detach from caller cancellation so a rotated single-use refresh token is not lost
	// if the triggering client disconnects after the upstream token endpoint responded.
	persistCtx, persistCancel := context.WithTimeout(context.WithoutCancel(ctx), oauthRefreshPersistTimeout)
	defer persistCancel()
	if saveErr := leaseBackend.SaveRefreshedWithLease(persistCtx, namespace, credentialID, owner, accessCT, accessKV, refreshCT, refreshKV, tokResp.TokenType, scope, expiresAt); saveErr != nil {
		release()
		return "", fmt.Errorf("save refreshed oauth token: %w", saveErr)
	}
	return tokResp.AccessToken, nil
}

func (m *OAuthTokenMinter) waitForLeasedRefresh(ctx context.Context, namespace, credentialID string) (string, error) {
	waitCtx, cancel := context.WithTimeout(ctx, oauthRefreshLeaseWaitTimeout)
	defer cancel()
	ticker := time.NewTicker(oauthRefreshLeasePollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-waitCtx.Done():
			return "", waitCtx.Err()
		case <-ticker.C:
			rec, err := m.backend.LoadOAuthToken(waitCtx, namespace, credentialID)
			if err != nil {
				if errors.Is(err, ErrNotFound) {
					return "", ErrUnauthorized
				}
				return "", err
			}
			if m.isTokenFresh(rec, m.now()) {
				return m.decryptAccessToken(rec)
			}
			if rec.Status != OAuthStatusConnected {
				return "", ErrUnauthorized
			}
		}
	}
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
