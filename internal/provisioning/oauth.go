package provisioning

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

var ErrOAuthTransaction = errors.New("GitHub authorization transaction is invalid or expired")
var ErrBrowserHandoff = errors.New("browser handoff is invalid or expired")

const (
	OAuthIntentLogin = "login"
	OAuthIntentLink  = "link"
)

type OAuthTransaction struct {
	ID                     string
	PKCEVerifierCiphertext []byte
	PKCEKeyVersion         int
	HandoffChallenge       string
	Intent                 string
	LinkUserID             string
	UICallback             string
	ExpiresAt              time.Time
}

type ExternalIdentity struct {
	UserID      string
	OperationID string
	Status      string
}

type BrowserHandoff struct {
	ID            string
	VerifierProof string
	UserID        string
	OperationID   string
	Intent        string
	ExpiresAt     time.Time
}

type LoginAttempt struct {
	ID          string
	OperationID string
	UserID      string
	Status      string
	FailureCode string
	RetryAt     *time.Time
	ExpiresAt   time.Time
}

const (
	GitHubOAuthSourceLimit = 120
	GitHubOAuthGlobalLimit = 600
)

func (s *Store) AllowGitHubOAuthRequest(ctx context.Context, source string) (bool, error) {
	if source == "" {
		return false, fmt.Errorf("GitHub OAuth request source is required")
	}
	now := s.now()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return false, fmt.Errorf("begin GitHub OAuth rate check: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `DELETE FROM cli_device_rate_limits WHERE window_started_at < ($1::timestamptz - interval '5 minutes')`, now); err != nil {
		return false, fmt.Errorf("prune GitHub OAuth rate limits: %w", err)
	}
	sourceHash := sha256.Sum256([]byte(source))
	sourceCount, err := incrementOAuthBucket(ctx, tx, fmt.Sprintf("github:source:%x", sourceHash), now)
	if err != nil {
		return false, err
	}
	if sourceCount > GitHubOAuthSourceLimit {
		if err := tx.Commit(ctx); err != nil {
			return false, fmt.Errorf("commit GitHub OAuth source limit: %w", err)
		}
		return false, nil
	}
	globalCount, err := incrementOAuthBucket(ctx, tx, "global", now)
	if err != nil {
		return false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return false, fmt.Errorf("commit GitHub OAuth rate check: %w", err)
	}
	return globalCount <= GitHubOAuthGlobalLimit, nil
}

func incrementOAuthBucket(ctx context.Context, tx pgx.Tx, key string, now time.Time) (int, error) {
	var attempts int
	err := tx.QueryRow(ctx, `INSERT INTO cli_device_rate_limits(bucket_key,window_started_at,attempts)
		VALUES($1,$2,1) ON CONFLICT(bucket_key) DO UPDATE SET
		attempts=CASE WHEN cli_device_rate_limits.window_started_at <= ($2::timestamptz - interval '1 minute') THEN 1 ELSE cli_device_rate_limits.attempts+1 END,
		window_started_at=CASE WHEN cli_device_rate_limits.window_started_at <= ($2::timestamptz - interval '1 minute') THEN $2::timestamptz ELSE cli_device_rate_limits.window_started_at END
		RETURNING attempts`, key, now).Scan(&attempts)
	if err != nil {
		return 0, fmt.Errorf("update GitHub OAuth rate bucket: %w", err)
	}
	return attempts, nil
}

func hashOAuthSecret(value string) [32]byte { return sha256.Sum256([]byte(value)) }

func (s *Store) CreateOAuthTransaction(ctx context.Context, tx OAuthTransaction, state string) error {
	now := s.now()
	if tx.ID == "" || len(tx.ID) > 120 || state == "" || len(state) > 200 || len(tx.PKCEVerifierCiphertext) == 0 || len(tx.PKCEVerifierCiphertext) > 4096 || tx.PKCEKeyVersion < 1 || !validS256Challenge(tx.HandoffChallenge) || tx.UICallback == "" || len(tx.UICallback) > 2048 || !tx.ExpiresAt.After(now) || tx.ExpiresAt.After(now.Add(15*time.Minute)) {
		return fmt.Errorf("invalid GitHub authorization transaction")
	}
	if tx.Intent != OAuthIntentLogin && tx.Intent != OAuthIntentLink || (tx.Intent == OAuthIntentLink) != (tx.LinkUserID != "") {
		return fmt.Errorf("invalid GitHub authorization intent")
	}
	if _, err := s.pool.Exec(ctx, `WITH expired_states AS (
 DELETE FROM github_oauth_transactions WHERE id IN (SELECT id FROM github_oauth_transactions WHERE expires_at<=$1 LIMIT 100 FOR UPDATE SKIP LOCKED)
 ), expired_handoffs AS (
 DELETE FROM browser_handoffs WHERE id IN (SELECT id FROM browser_handoffs WHERE expires_at<=$1 LIMIT 100 FOR UPDATE SKIP LOCKED)
 ) DELETE FROM login_attempts WHERE id IN (SELECT id FROM login_attempts WHERE expires_at<=$1 LIMIT 100 FOR UPDATE SKIP LOCKED)`, now); err != nil {
		return fmt.Errorf("expire OAuth records: %w", err)
	}
	stateHash := hashOAuthSecret(state)
	_, err := s.pool.Exec(ctx, `INSERT INTO github_oauth_transactions
		(id,state_hash,pkce_verifier_ciphertext,pkce_key_version,handoff_challenge,intent,link_user_id,ui_callback,expires_at)
		VALUES($1,$2,$3,$4,$5,$6,NULLIF($7,''),$8,$9)`, tx.ID, stateHash[:], tx.PKCEVerifierCiphertext, tx.PKCEKeyVersion, tx.HandoffChallenge, tx.Intent, tx.LinkUserID, tx.UICallback, tx.ExpiresAt)
	if err != nil {
		return fmt.Errorf("persist GitHub authorization transaction: %w", err)
	}
	return nil
}

func (s *Store) ConsumeOAuthTransaction(ctx context.Context, state string) (OAuthTransaction, error) {
	if state == "" || len(state) > 200 {
		return OAuthTransaction{}, ErrOAuthTransaction
	}
	hash := hashOAuthSecret(state)
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return OAuthTransaction{}, fmt.Errorf("begin GitHub transaction consume: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	now := s.now()
	var result OAuthTransaction
	err = tx.QueryRow(ctx, `SELECT id,pkce_verifier_ciphertext,pkce_key_version,handoff_challenge,intent,COALESCE(link_user_id,''),ui_callback,expires_at
		FROM github_oauth_transactions WHERE state_hash=$1 AND consumed_at IS NULL AND expires_at>$2 FOR UPDATE`, hash[:], now).
		Scan(&result.ID, &result.PKCEVerifierCiphertext, &result.PKCEKeyVersion, &result.HandoffChallenge, &result.Intent, &result.LinkUserID, &result.UICallback, &result.ExpiresAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return OAuthTransaction{}, ErrOAuthTransaction
	}
	if err != nil {
		return OAuthTransaction{}, fmt.Errorf("read GitHub authorization transaction: %w", err)
	}
	command, err := tx.Exec(ctx, `UPDATE github_oauth_transactions SET consumed_at=$2,pkce_verifier_ciphertext=''::bytea WHERE id=$1 AND consumed_at IS NULL`, result.ID, now)
	if err != nil {
		return OAuthTransaction{}, fmt.Errorf("consume GitHub authorization transaction: %w", err)
	}
	if command.RowsAffected() != 1 {
		return OAuthTransaction{}, ErrOAuthTransaction
	}
	if err := tx.Commit(ctx); err != nil {
		return OAuthTransaction{}, fmt.Errorf("commit GitHub authorization transaction: %w", err)
	}
	return result, nil
}

func (s *Store) GetExternalIdentity(ctx context.Context, issuer, subject string) (ExternalIdentity, error) {
	var identity ExternalIdentity
	err := s.pool.QueryRow(ctx, `SELECT user_id,COALESCE(operation_id,''),status FROM external_identities WHERE issuer=$1 AND subject=$2`, issuer, subject).
		Scan(&identity.UserID, &identity.OperationID, &identity.Status)
	if errors.Is(err, pgx.ErrNoRows) {
		return ExternalIdentity{}, pgx.ErrNoRows
	}
	if err != nil {
		return ExternalIdentity{}, fmt.Errorf("read external identity: %w", err)
	}
	return identity, nil
}

func (s *Store) LinkExternalIdentity(ctx context.Context, issuer, subject, userID, providerLogin string) error {
	if issuer == "" || subject == "" || userID == "" || len(providerLogin) > 100 {
		return fmt.Errorf("invalid external identity link")
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin external identity link: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var enabled bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM users u WHERE u.id=$1 AND u.disabled=false
		AND (u.role='admin' OR EXISTS(SELECT 1 FROM namespace_registry n WHERE n.name=u.namespace AND n.ready=true AND (n.verified_until IS NULL OR n.verified_until>now()))))`, userID).Scan(&enabled); err != nil {
		return fmt.Errorf("verify external identity owner: %w", err)
	}
	if !enabled {
		return ErrOperation
	}
	if _, err := tx.Exec(ctx, `INSERT INTO external_identities(issuer,subject,user_id,provider_login,status)
		VALUES($1,$2,$3,$4,'active')`, issuer, subject, userID, providerLogin); err != nil {
		return fmt.Errorf("link external identity: %w", err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO audit_events(actor_user_id,action,target,succeeded)
		VALUES($1,'identity.github.linked',$2,true)`, userID, issuer); err != nil {
		return fmt.Errorf("audit external identity link: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit external identity link: %w", err)
	}
	return nil
}

func (s *Store) CreateBrowserHandoff(ctx context.Context, handoff BrowserHandoff, code string) error {
	now := s.now()
	if handoff.ID == "" || len(handoff.ID) > 120 || code == "" || len(code) > 200 || !validS256Challenge(handoff.VerifierProof) || handoff.Intent != OAuthIntentLogin && handoff.Intent != OAuthIntentLink || (handoff.UserID == "") == (handoff.OperationID == "") || !handoff.ExpiresAt.After(now) || handoff.ExpiresAt.After(now.Add(5*time.Minute)) {
		return fmt.Errorf("invalid browser handoff")
	}
	codeHash := hashOAuthSecret(code)
	_, err := s.pool.Exec(ctx, `INSERT INTO browser_handoffs(id,code_hash,verifier_challenge,user_id,operation_id,intent,expires_at)
		VALUES($1,$2,$3,NULLIF($4,''),NULLIF($5,''),$6,$7)`, handoff.ID, codeHash[:], handoff.VerifierProof, handoff.UserID, handoff.OperationID, handoff.Intent, handoff.ExpiresAt)
	if err != nil {
		return fmt.Errorf("persist browser handoff: %w", err)
	}
	return nil
}

func (s *Store) ConsumeBrowserHandoff(ctx context.Context, code, verifier string) (BrowserHandoff, error) {
	if code == "" || len(code) > 200 || verifier == "" || len(verifier) > 200 {
		return BrowserHandoff{}, ErrBrowserHandoff
	}
	hash := hashOAuthSecret(code)
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return BrowserHandoff{}, fmt.Errorf("begin browser handoff exchange: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	now := s.now()
	var result BrowserHandoff
	err = tx.QueryRow(ctx, `SELECT id,verifier_challenge,COALESCE(user_id,''),COALESCE(operation_id,''),intent,expires_at
		FROM browser_handoffs WHERE code_hash=$1 AND consumed_at IS NULL AND expires_at>$2 FOR UPDATE`, hash[:], now).
		Scan(&result.ID, &result.VerifierProof, &result.UserID, &result.OperationID, &result.Intent, &result.ExpiresAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return BrowserHandoff{}, ErrBrowserHandoff
	}
	if err != nil {
		return BrowserHandoff{}, fmt.Errorf("read browser handoff: %w", err)
	}
	verifierHash := sha256.Sum256([]byte(verifier))
	if !constantStringEqual(result.VerifierProof, base64.RawURLEncoding.EncodeToString(verifierHash[:])) {
		return BrowserHandoff{}, ErrBrowserHandoff
	}
	command, err := tx.Exec(ctx, `UPDATE browser_handoffs SET consumed_at=$2 WHERE id=$1 AND consumed_at IS NULL`, result.ID, now)
	if err != nil {
		return BrowserHandoff{}, fmt.Errorf("consume browser handoff: %w", err)
	}
	if command.RowsAffected() != 1 {
		return BrowserHandoff{}, ErrBrowserHandoff
	}
	if err := tx.Commit(ctx); err != nil {
		return BrowserHandoff{}, fmt.Errorf("commit browser handoff: %w", err)
	}
	return result, nil
}

func constantStringEqual(left, right string) bool {
	return subtle.ConstantTimeCompare([]byte(left), []byte(right)) == 1
}

func (s *Store) CreateLoginAttempt(ctx context.Context, id, capability, operationID string, expiresAt time.Time) error {
	now := s.now()
	if id == "" || len(id) > 120 || capability == "" || operationID == "" || !expiresAt.After(now) || expiresAt.After(now.Add(15*time.Minute)) {
		return fmt.Errorf("invalid login attempt")
	}
	hash := hashOAuthSecret(capability)
	_, err := s.pool.Exec(ctx, `INSERT INTO login_attempts(id,capability_hash,operation_id,expires_at) VALUES($1,$2,$3,$4)`, id, hash[:], operationID, expiresAt)
	if err != nil {
		return fmt.Errorf("persist login attempt: %w", err)
	}
	return nil
}

func validS256Challenge(value string) bool {
	if len(value) != 43 {
		return false
	}
	decoded, err := base64.RawURLEncoding.DecodeString(value)
	return err == nil && len(decoded) == sha256.Size
}

func (s *Store) GetLoginAttempt(ctx context.Context, id, capability string) (LoginAttempt, error) {
	if id == "" || capability == "" {
		return LoginAttempt{}, ErrBrowserHandoff
	}
	hash := hashOAuthSecret(capability)
	var attempt LoginAttempt
	err := s.pool.QueryRow(ctx, `SELECT a.id,a.operation_id,o.user_id,o.status,COALESCE(o.failure_code,''),o.retry_at,a.expires_at
		FROM login_attempts a JOIN personal_tenant_operations o ON o.id=a.operation_id
		WHERE a.id=$1 AND a.capability_hash=$2 AND a.expires_at>$3 AND a.consumed_at IS NULL`, id, hash[:], s.now()).
		Scan(&attempt.ID, &attempt.OperationID, &attempt.UserID, &attempt.Status, &attempt.FailureCode, &attempt.RetryAt, &attempt.ExpiresAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return LoginAttempt{}, ErrBrowserHandoff
	}
	if err != nil {
		return LoginAttempt{}, fmt.Errorf("read GitHub login attempt: %w", err)
	}
	return attempt, nil
}
