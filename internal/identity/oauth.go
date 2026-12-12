package identity

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// CompleteGitHubLoginAttempt consumes the scoped login capability and issues
// its browser session in one database transaction.
func (s *Store) CompleteGitHubLoginAttempt(ctx context.Context, attemptID, capability string) (IssuedToken, time.Time, error) {
	if attemptID == "" || capability == "" {
		return IssuedToken{}, time.Time{}, ErrUnauthorized
	}
	now := s.now()
	issued, tokenHash, err := newPrefixedToken(SessionPrefix, now, SessionIdleTTL)
	if err != nil {
		return IssuedToken{}, time.Time{}, err
	}
	absoluteExpiry := now.Add(SessionMaxTTL)
	capabilityHash := hashToken(capability)
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return IssuedToken{}, time.Time{}, fmt.Errorf("begin GitHub login completion: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var userID string
	err = tx.QueryRow(ctx, `SELECT u.id FROM login_attempts a
		JOIN personal_tenant_operations o ON o.id=a.operation_id
		JOIN users u ON u.id=o.user_id
		JOIN namespace_registry n ON n.name=o.namespace
		WHERE a.id=$1 AND a.capability_hash=$2 AND a.expires_at>$3 AND a.consumed_at IS NULL
		AND o.status='ready' AND u.disabled=false AND n.ready=true AND (n.verified_until IS NULL OR n.verified_until>$3)
		FOR UPDATE OF a,u`, attemptID, capabilityHash, now).Scan(&userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return IssuedToken{}, time.Time{}, ErrUnauthorized
	}
	if err != nil {
		return IssuedToken{}, time.Time{}, fmt.Errorf("verify GitHub login attempt: %w", err)
	}
	if _, err := tx.Exec(ctx, `WITH excess AS (
			SELECT id FROM auth_tokens WHERE user_id=$1 AND kind='session' AND revoked_at IS NULL AND expires_at>$3
			ORDER BY created_at DESC,id DESC OFFSET $2 FOR UPDATE
		)
		UPDATE auth_tokens AS token SET revoked_at=$3 FROM excess WHERE token.id=excess.id`, userID, MaxSessionsPerUser-1, now); err != nil {
		return IssuedToken{}, time.Time{}, fmt.Errorf("enforce per-user session limit: %w", err)
	}
	command, err := tx.Exec(ctx, `UPDATE login_attempts SET consumed_at=$2 WHERE id=$1 AND capability_hash=$3 AND consumed_at IS NULL`, attemptID, now, capabilityHash)
	if err != nil {
		return IssuedToken{}, time.Time{}, fmt.Errorf("consume GitHub login attempt: %w", err)
	}
	if command.RowsAffected() != 1 {
		return IssuedToken{}, time.Time{}, ErrUnauthorized
	}
	if _, err := tx.Exec(ctx, `INSERT INTO auth_tokens(id,user_id,token_hash,kind,expires_at,absolute_expires_at)
		VALUES($1,$2,$3,'session',$4,$5)`, issued.ID, userID, tokenHash, issued.ExpiresAt, absoluteExpiry); err != nil {
		return IssuedToken{}, time.Time{}, fmt.Errorf("persist GitHub browser session: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return IssuedToken{}, time.Time{}, fmt.Errorf("commit GitHub login completion: %w", err)
	}
	return issued, absoluteExpiry, nil
}
