package identity

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const LoginTokenLifetime = 90 * 24 * time.Hour
const SessionPrefix = "bbs_"
const SessionIdleTTL = 12 * time.Hour
const SessionMaxTTL = 7 * 24 * time.Hour
const MaxSessionsPerUser = 20
const TokenKindAPI = "api"
const TokenKindSession = "session"
const WSPurposePTY = "pty"
const WSPurposePortForward = "port-forward"
const WSPurposeSessionStream = "session-stream"

var ErrUnauthorized = errors.New("unauthorized")

type Role string

const (
	RoleAdmin Role = "admin"
	RoleUser  Role = "user"
)

type Principal struct {
	ID          string `json:"id"`
	DisplayName string `json:"displayName"`
	Namespace   string `json:"namespace"`
	Role        Role   `json:"role"`
	TokenID     string `json:"-"`
	TokenKind   string `json:"-"`
}

type User struct {
	Principal
	Disabled bool      `json:"disabled"`
	Created  time.Time `json:"created"`
}

type IssuedToken struct {
	ID        string
	Value     string
	ExpiresAt time.Time
}

type TokenRecord struct {
	ID                string     `json:"id"`
	Kind              string     `json:"kind"`
	CreatedAt         time.Time  `json:"createdAt"`
	ExpiresAt         time.Time  `json:"expiresAt"`
	AbsoluteExpiresAt *time.Time `json:"absoluteExpiresAt"`
	LastUsedAt        *time.Time `json:"lastUsedAt"`
	Current           bool       `json:"current"`
}

type Store struct {
	pool          *pgxpool.Pool
	now           func() time.Time
	tokenLifetime time.Duration
}

func NewStore(pool *pgxpool.Pool) *Store {
	return &Store{pool: pool, now: time.Now, tokenLifetime: LoginTokenLifetime}
}

// SetTokenLifetime configures the lifetime used for newly issued API tokens.
func (s *Store) SetTokenLifetime(lifetime time.Duration) { s.tokenLifetime = lifetime }

// SetClock replaces the store clock. It is intended for deterministic tests.
func (s *Store) SetClock(now func() time.Time) { s.now = now }

func (s *Store) Authenticate(ctx context.Context, token string) (Principal, error) {
	if token == "" {
		return Principal{}, ErrUnauthorized
	}
	hash := hashToken(token)
	var principal Principal
	now := s.now()
	err := s.pool.QueryRow(ctx, `SELECT u.id, u.display_name, COALESCE(u.namespace, ''), u.role, t.id, t.kind
		FROM auth_tokens t JOIN users u ON u.id=t.user_id
		WHERE t.token_hash=$1 AND t.revoked_at IS NULL AND t.expires_at > $2
		AND (t.absolute_expires_at IS NULL OR t.absolute_expires_at > $2) AND u.disabled=false`, hash, now).
		Scan(&principal.ID, &principal.DisplayName, &principal.Namespace, &principal.Role, &principal.TokenID, &principal.TokenKind)
	if errors.Is(err, pgx.ErrNoRows) {
		return Principal{}, ErrUnauthorized
	}
	if err != nil {
		return Principal{}, fmt.Errorf("authenticate Buddy token: %w", err)
	}
	if principal.TokenKind == "session" {
		if touchErr := s.TouchSession(ctx, principal.TokenID, now); touchErr != nil {
			slog.Error("failed to update session activity", "token_id", principal.TokenID, "error", touchErr)
		}
	}
	return principal, nil
}

// TouchSession extends the idle expiry, capped by the session's absolute expiry.
func (s *Store) TouchSession(ctx context.Context, tokenID string, now time.Time) error {
	_, err := s.pool.Exec(ctx, `UPDATE auth_tokens
		SET last_used_at=$2, expires_at=LEAST($2 + interval '12 hours', absolute_expires_at)
		WHERE id=$1 AND kind='session' AND revoked_at IS NULL AND expires_at>$2
		AND absolute_expires_at>$2 AND (last_used_at IS NULL OR last_used_at < $2 - interval '1 minute')`, tokenID, now)
	if err != nil {
		return fmt.Errorf("touch Buddy session: %w", err)
	}
	return nil
}

func (s *Store) TouchSessionNow(ctx context.Context, tokenID string) error {
	return s.TouchSession(ctx, tokenID, s.now())
}

func (s *Store) IssueSession(ctx context.Context, userID string) (IssuedToken, time.Time, error) {
	now := s.now()
	issued, hash, err := newPrefixedToken(SessionPrefix, now, SessionIdleTTL)
	if err != nil {
		return IssuedToken{}, time.Time{}, err
	}
	absoluteExpiry := now.Add(SessionMaxTTL)
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return IssuedToken{}, time.Time{}, fmt.Errorf("begin session issuance: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var disabled bool
	if err := tx.QueryRow(ctx, `SELECT disabled FROM users WHERE id=$1 FOR UPDATE`, userID).Scan(&disabled); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return IssuedToken{}, time.Time{}, ErrUnauthorized
		}
		return IssuedToken{}, time.Time{}, fmt.Errorf("find user for session issuance: %w", err)
	}
	if disabled {
		return IssuedToken{}, time.Time{}, ErrUnauthorized
	}
	if _, err := tx.Exec(ctx, `WITH excess AS (
			SELECT id FROM auth_tokens WHERE user_id=$1 AND kind='session' AND revoked_at IS NULL
			ORDER BY created_at DESC,id DESC OFFSET $2 FOR UPDATE
		)
		UPDATE auth_tokens AS token SET revoked_at=$3 FROM excess WHERE token.id=excess.id`, userID, MaxSessionsPerUser-1, now); err != nil {
		return IssuedToken{}, time.Time{}, fmt.Errorf("enforce per-user session limit: %w", err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO auth_tokens(id,user_id,token_hash,kind,expires_at,absolute_expires_at)
		VALUES($1,$2,$3,'session',$4,$5)`, issued.ID, userID, hash, issued.ExpiresAt, absoluteExpiry); err != nil {
		return IssuedToken{}, time.Time{}, fmt.Errorf("persist Buddy session: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return IssuedToken{}, time.Time{}, fmt.Errorf("commit Buddy session: %w", err)
	}
	return issued, absoluteExpiry, nil
}

func (s *Store) ListTokens(ctx context.Context, userID string, includeRevoked bool) ([]TokenRecord, error) {
	rows, err := s.pool.Query(ctx, `SELECT id,kind,created_at,expires_at,absolute_expires_at,last_used_at
		FROM auth_tokens WHERE user_id=$1 AND ($2 OR revoked_at IS NULL) ORDER BY created_at DESC,id`, userID, includeRevoked)
	if err != nil {
		return nil, fmt.Errorf("list Buddy tokens: %w", err)
	}
	defer rows.Close()
	items := make([]TokenRecord, 0)
	for rows.Next() {
		var item TokenRecord
		if err := rows.Scan(&item.ID, &item.Kind, &item.CreatedAt, &item.ExpiresAt, &item.AbsoluteExpiresAt, &item.LastUsedAt); err != nil {
			return nil, fmt.Errorf("scan Buddy token: %w", err)
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *Store) RevokeOwnedToken(ctx context.Context, userID, tokenID, kind string) (bool, error) {
	now := s.now()
	tag, err := s.pool.Exec(ctx, `UPDATE auth_tokens SET revoked_at=$4
		WHERE user_id=$1 AND id=$2 AND revoked_at IS NULL AND ($3 = '' OR kind=$3)`, userID, tokenID, kind, now)
	if err != nil {
		return false, fmt.Errorf("revoke owned Buddy token: %w", err)
	}
	return tag.RowsAffected() > 0, nil
}

type WSTicket struct {
	Value     string
	ExpiresAt time.Time
}

func (s *Store) IssueWSTicket(ctx context.Context, userID, tokenID, purpose, target string) (WSTicket, error) {
	now := s.now()
	if _, err := s.pool.Exec(ctx, `DELETE FROM ws_tickets WHERE expires_at < $1`, now.Add(-time.Hour)); err != nil {
		return WSTicket{}, fmt.Errorf("prune expired websocket tickets: %w", err)
	}
	issued, hash, err := newPrefixedToken("wst_", now, 30*time.Second)
	if err != nil {
		return WSTicket{}, err
	}
	id, err := randomID()
	if err != nil {
		return WSTicket{}, err
	}
	tag, err := s.pool.Exec(ctx, `INSERT INTO ws_tickets(id,ticket_hash,user_id,token_id,purpose,target_id,expires_at,created_at)
		SELECT $1,$2,$3,$4,$5,$6,$7,$8 WHERE EXISTS(SELECT 1 FROM auth_tokens t JOIN users u ON u.id=t.user_id WHERE t.id=$4 AND t.user_id=$3 AND t.kind='session' AND t.revoked_at IS NULL AND t.expires_at>$8 AND t.absolute_expires_at>$8 AND u.disabled=false)`, id, hash, userID, tokenID, purpose, target, issued.ExpiresAt, now)
	if err != nil {
		return WSTicket{}, fmt.Errorf("persist websocket ticket: %w", err)
	}
	if tag.RowsAffected() != 1 {
		return WSTicket{}, ErrUnauthorized
	}
	return WSTicket{Value: issued.Value, ExpiresAt: issued.ExpiresAt}, nil
}

func (s *Store) RedeemWSTicket(ctx context.Context, value, purpose, target string) (Principal, error) {
	now := s.now()
	hash := hashToken(value)
	var principal Principal
	err := s.pool.QueryRow(ctx, `WITH redeemed AS (
		UPDATE ws_tickets SET used_at=$4 WHERE ticket_hash=$1 AND used_at IS NULL AND expires_at>$4 AND purpose=$2 AND target_id=$3 RETURNING user_id,token_id
	) SELECT u.id,u.display_name,COALESCE(u.namespace,''),u.role,t.id,t.kind
	FROM redeemed x JOIN users u ON u.id=x.user_id JOIN auth_tokens t ON t.id=x.token_id
	WHERE t.user_id=x.user_id AND t.revoked_at IS NULL AND t.expires_at>$4
	AND (t.absolute_expires_at IS NULL OR t.absolute_expires_at>$4) AND u.disabled=false`, hash, purpose, target, now).
		Scan(&principal.ID, &principal.DisplayName, &principal.Namespace, &principal.Role, &principal.TokenID, &principal.TokenKind)
	if errors.Is(err, pgx.ErrNoRows) {
		return Principal{}, ErrUnauthorized
	}
	if err != nil {
		return Principal{}, fmt.Errorf("redeem websocket ticket: %w", err)
	}
	return principal, nil
}

func (s *Store) EnableNamespace(ctx context.Context, namespace string) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO namespace_registry(name) VALUES($1) ON CONFLICT(name) DO NOTHING`, namespace)
	if err != nil {
		return fmt.Errorf("register enabled namespace: %w", err)
	}
	return nil
}

func (s *Store) CreateUser(ctx context.Context, displayName, namespace string) (User, error) {
	id, err := randomID()
	if err != nil {
		return User{}, err
	}
	var user User
	err = s.pool.QueryRow(ctx, `INSERT INTO users(id, display_name, role, namespace)
		VALUES($1,$2,'user',$3) RETURNING id, display_name, namespace, role, disabled, created_at`,
		id, displayName, namespace).Scan(&user.ID, &user.DisplayName, &user.Namespace, &user.Role, &user.Disabled, &user.Created)
	if err != nil {
		return User{}, fmt.Errorf("create user: %w", err)
	}
	return user, nil
}

func (s *Store) ListUsers(ctx context.Context) ([]User, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, display_name, COALESCE(namespace,''), role, disabled, created_at FROM users ORDER BY created_at, id`)
	if err != nil {
		return nil, fmt.Errorf("list users: %w", err)
	}
	defer rows.Close()
	users := make([]User, 0)
	for rows.Next() {
		var user User
		if err := rows.Scan(&user.ID, &user.DisplayName, &user.Namespace, &user.Role, &user.Disabled, &user.Created); err != nil {
			return nil, fmt.Errorf("scan user: %w", err)
		}
		users = append(users, user)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read users: %w", err)
	}
	return users, nil
}

func (s *Store) GetUser(ctx context.Context, userID string) (User, error) {
	var user User
	err := s.pool.QueryRow(ctx, `SELECT id,display_name,COALESCE(namespace,''),role,disabled,created_at FROM users WHERE id=$1`, userID).
		Scan(&user.ID, &user.DisplayName, &user.Namespace, &user.Role, &user.Disabled, &user.Created)
	if err != nil {
		return User{}, fmt.Errorf("get user")
	}
	return user, nil
}

func (s *Store) NamespaceEnabled(ctx context.Context, namespace string) (bool, error) {
	var enabled bool
	if err := s.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM namespace_registry WHERE name=$1)`, namespace).Scan(&enabled); err != nil {
		return false, fmt.Errorf("check namespace registration")
	}
	return enabled, nil
}

func (s *Store) ListEnabledNamespaces(ctx context.Context) ([]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT name FROM namespace_registry ORDER BY name`)
	if err != nil {
		return nil, fmt.Errorf("list enabled namespaces")
	}
	defer rows.Close()
	namespaces := make([]string, 0)
	for rows.Next() {
		var namespace string
		if err := rows.Scan(&namespace); err != nil {
			return nil, fmt.Errorf("read enabled namespaces")
		}
		namespaces = append(namespaces, namespace)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read enabled namespaces")
	}
	return namespaces, nil
}

func (s *Store) Audit(ctx context.Context, actorID, action, target string, succeeded bool) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO audit_events(actor_user_id,action,target,succeeded) VALUES($1,$2,$3,$4)`, actorID, action, target, succeeded)
	if err != nil {
		return fmt.Errorf("record audit event")
	}
	return nil
}

func (s *Store) IssueToken(ctx context.Context, userID string) (IssuedToken, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return IssuedToken{}, fmt.Errorf("begin token issuance: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var disabled bool
	if err := tx.QueryRow(ctx, `SELECT disabled FROM users WHERE id=$1 FOR UPDATE`, userID).Scan(&disabled); err != nil {
		return IssuedToken{}, fmt.Errorf("find user for token issuance: %w", err)
	}
	if disabled {
		return IssuedToken{}, fmt.Errorf("cannot issue a token for a disabled user")
	}
	issued, hash, err := newToken(s.now(), s.tokenLifetime)
	if err != nil {
		return IssuedToken{}, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO auth_tokens(id,user_id,token_hash,expires_at) VALUES($1,$2,$3,$4)`,
		issued.ID, userID, hash, issued.ExpiresAt); err != nil {
		return IssuedToken{}, fmt.Errorf("persist Buddy token: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return IssuedToken{}, fmt.Errorf("commit Buddy token: %w", err)
	}
	return issued, nil
}

func (s *Store) RevokeToken(ctx context.Context, userID, tokenID string) error {
	_, err := s.pool.Exec(ctx, `UPDATE auth_tokens SET revoked_at=$3 WHERE user_id=$1 AND id=$2 AND revoked_at IS NULL`, userID, tokenID, s.now())
	if err != nil {
		return fmt.Errorf("revoke Buddy token: %w", err)
	}
	return nil
}

func (s *Store) SetDisabled(ctx context.Context, userID string, disabled bool) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin user status update: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(485017234)`); err != nil {
		return fmt.Errorf("lock administrator state: %w", err)
	}
	var role Role
	if err := tx.QueryRow(ctx, `SELECT role FROM users WHERE id=$1 FOR UPDATE`, userID).Scan(&role); err != nil {
		return fmt.Errorf("find user: %w", err)
	}
	if role == RoleAdmin && disabled {
		var activeAdmins int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM users WHERE role='admin' AND disabled=false AND id<>$1`, userID).Scan(&activeAdmins); err != nil {
			return fmt.Errorf("count active administrators: %w", err)
		}
		if activeAdmins == 0 {
			return fmt.Errorf("cannot disable the last active administrator")
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE users SET disabled=$2 WHERE id=$1`, userID, disabled); err != nil {
		return fmt.Errorf("update user status: %w", err)
	}
	if disabled {
		if _, err := tx.Exec(ctx, `UPDATE auth_tokens SET revoked_at=$2 WHERE user_id=$1 AND revoked_at IS NULL`, userID, s.now()); err != nil {
			return fmt.Errorf("revoke disabled user's tokens: %w", err)
		}
		if _, err := tx.Exec(ctx, `UPDATE broker_capabilities SET state='revoked', revoked_at=now() WHERE user_id=$1 AND state<>'revoked'`, userID); err != nil {
			return fmt.Errorf("revoke disabled user's broker capabilities: %w", err)
		}
	}
	return tx.Commit(ctx)
}

func (s *Store) SetRole(ctx context.Context, userID string, role Role) error {
	if role != RoleAdmin && role != RoleUser {
		return fmt.Errorf("invalid user role")
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin role update: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(485017234)`); err != nil {
		return fmt.Errorf("lock administrator state: %w", err)
	}
	var current Role
	var disabled bool
	if err := tx.QueryRow(ctx, `SELECT role, disabled FROM users WHERE id=$1 FOR UPDATE`, userID).Scan(&current, &disabled); err != nil {
		return fmt.Errorf("find user: %w", err)
	}
	if current == RoleAdmin && role != RoleAdmin && !disabled {
		var activeAdmins int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM users WHERE role='admin' AND disabled=false AND id<>$1`, userID).Scan(&activeAdmins); err != nil {
			return fmt.Errorf("count active administrators: %w", err)
		}
		if activeAdmins == 0 {
			return fmt.Errorf("cannot demote the last active administrator")
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE users SET role=$2 WHERE id=$1`, userID, role); err != nil {
		return fmt.Errorf("update user role: %w", err)
	}
	return tx.Commit(ctx)
}

func (s *Store) BootstrapAdmin(ctx context.Context, bootstrapToken, displayName, namespace string) (User, IssuedToken, error) {
	if bootstrapToken == "" {
		return User{}, IssuedToken{}, ErrUnauthorized
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return User{}, IssuedToken{}, fmt.Errorf("begin administrator bootstrap: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var savedHash []byte
	var consumed *time.Time
	if err := tx.QueryRow(ctx, `SELECT token_hash, consumed_at FROM bootstrap_state WHERE id=true FOR UPDATE`).Scan(&savedHash, &consumed); err != nil {
		return User{}, IssuedToken{}, fmt.Errorf("read administrator bootstrap state: %w", err)
	}
	providedHash := hashToken(bootstrapToken)
	if consumed != nil || len(savedHash) != len(providedHash) || subtle.ConstantTimeCompare(savedHash, providedHash) != 1 {
		return User{}, IssuedToken{}, ErrUnauthorized
	}
	var adminCount int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM users WHERE role='admin'`).Scan(&adminCount); err != nil {
		return User{}, IssuedToken{}, fmt.Errorf("count administrators: %w", err)
	}
	if adminCount != 0 {
		return User{}, IssuedToken{}, fmt.Errorf("administrator bootstrap has already been completed")
	}
	id, err := randomID()
	if err != nil {
		return User{}, IssuedToken{}, err
	}
	var user User
	if err := tx.QueryRow(ctx, `INSERT INTO users(id,display_name,role,namespace) VALUES($1,$2,'admin',$3)
		RETURNING id,display_name,COALESCE(namespace,''),role,disabled,created_at`, id, displayName, namespace).
		Scan(&user.ID, &user.DisplayName, &user.Namespace, &user.Role, &user.Disabled, &user.Created); err != nil {
		return User{}, IssuedToken{}, fmt.Errorf("create first administrator: %w", err)
	}
	issued, tokenHash, err := newToken(s.now(), s.tokenLifetime)
	if err != nil {
		return User{}, IssuedToken{}, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO auth_tokens(id,user_id,token_hash,expires_at) VALUES($1,$2,$3,$4)`, issued.ID, user.ID, tokenHash, issued.ExpiresAt); err != nil {
		return User{}, IssuedToken{}, fmt.Errorf("issue administrator login token: %w", err)
	}
	if _, err := tx.Exec(ctx, `UPDATE bootstrap_state SET token_hash=NULL,consumed_at=now() WHERE id=true`); err != nil {
		return User{}, IssuedToken{}, fmt.Errorf("consume administrator bootstrap: %w", err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO audit_events(actor_user_id,action,target,succeeded) VALUES($1,'bootstrap_admin',$2,true)`, user.ID, user.ID); err != nil {
		return User{}, IssuedToken{}, fmt.Errorf("audit administrator bootstrap: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return User{}, IssuedToken{}, fmt.Errorf("commit administrator bootstrap: %w", err)
	}
	return user, issued, nil
}

func (s *Store) ImportLegacyAdmin(ctx context.Context, displayName, namespace, legacyToken string) (User, IssuedToken, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return User{}, IssuedToken{}, fmt.Errorf("begin legacy identity migration: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var enabled bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM namespace_registry WHERE name=$1)`, namespace).Scan(&enabled); err != nil {
		return User{}, IssuedToken{}, fmt.Errorf("check legacy namespace: %w", err)
	}
	if !enabled {
		return User{}, IssuedToken{}, fmt.Errorf("legacy namespace is not enabled")
	}
	var count int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM users`).Scan(&count); err != nil {
		return User{}, IssuedToken{}, fmt.Errorf("check existing users: %w", err)
	}
	if count != 0 {
		return User{}, IssuedToken{}, fmt.Errorf("legacy migration requires an empty identity store")
	}
	id, err := randomID()
	if err != nil {
		return User{}, IssuedToken{}, err
	}
	var user User
	if err := tx.QueryRow(ctx, `INSERT INTO users(id,display_name,role,namespace) VALUES($1,$2,'admin',$3)
		RETURNING id,display_name,COALESCE(namespace,''),role,disabled,created_at`, id, displayName, namespace).
		Scan(&user.ID, &user.DisplayName, &user.Namespace, &user.Role, &user.Disabled, &user.Created); err != nil {
		return User{}, IssuedToken{}, fmt.Errorf("create migrated administrator: %w", err)
	}
	issued, tokenHash, err := newToken(s.now(), s.tokenLifetime)
	if err != nil {
		return User{}, IssuedToken{}, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO auth_tokens(id,user_id,token_hash,expires_at) VALUES($1,$2,$3,$4)`, issued.ID, user.ID, tokenHash, issued.ExpiresAt); err != nil {
		return User{}, IssuedToken{}, fmt.Errorf("issue migrated administrator token: %w", err)
	}
	fingerprint := fmt.Sprintf("sha256:%x", hashToken(legacyToken))
	if _, err := tx.Exec(ctx, `INSERT INTO audit_events(actor_user_id,action,target,succeeded) VALUES($1,'migrate_legacy_token',$2,true)`, user.ID, fingerprint); err != nil {
		return User{}, IssuedToken{}, fmt.Errorf("audit legacy identity migration: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return User{}, IssuedToken{}, fmt.Errorf("commit legacy identity migration: %w", err)
	}
	return user, issued, nil
}

func (s *Store) RecoverAdminToken(ctx context.Context, userID string) (IssuedToken, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return IssuedToken{}, fmt.Errorf("begin administrator token recovery: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var role Role
	var disabled bool
	if err := tx.QueryRow(ctx, `SELECT role,disabled FROM users WHERE id=$1 FOR UPDATE`, userID).Scan(&role, &disabled); err != nil {
		return IssuedToken{}, fmt.Errorf("find administrator for recovery: %w", err)
	}
	if role != RoleAdmin || disabled {
		return IssuedToken{}, fmt.Errorf("active administrator is required")
	}
	if _, err := tx.Exec(ctx, `UPDATE auth_tokens SET revoked_at=$2 WHERE user_id=$1 AND revoked_at IS NULL`, userID, s.now()); err != nil {
		return IssuedToken{}, fmt.Errorf("revoke previous administrator tokens: %w", err)
	}
	issued, hash, err := newToken(s.now(), s.tokenLifetime)
	if err != nil {
		return IssuedToken{}, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO auth_tokens(id,user_id,token_hash,expires_at) VALUES($1,$2,$3,$4)`, issued.ID, userID, hash, issued.ExpiresAt); err != nil {
		return IssuedToken{}, fmt.Errorf("issue recovered administrator token: %w", err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO audit_events(actor_user_id,action,target,succeeded) VALUES($1,'recover_admin_token',$1,true)`, userID); err != nil {
		return IssuedToken{}, fmt.Errorf("audit administrator token recovery: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return IssuedToken{}, fmt.Errorf("commit administrator token recovery: %w", err)
	}
	return issued, nil
}

func (s *Store) InitializeBootstrapToken(ctx context.Context, token string) error {
	if token == "" {
		return fmt.Errorf("bootstrap token is required")
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO bootstrap_state(id,token_hash) VALUES(true,$1) ON CONFLICT(id) DO NOTHING`, hashToken(token))
	if err != nil {
		return fmt.Errorf("initialize administrator bootstrap: %w", err)
	}
	return nil
}

func newToken(now time.Time, lifetime time.Duration) (IssuedToken, []byte, error) {
	return newPrefixedToken("bbt_", now, lifetime)
}

func newPrefixedToken(prefix string, now time.Time, lifetime time.Duration) (IssuedToken, []byte, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return IssuedToken{}, nil, fmt.Errorf("generate Buddy token: %w", err)
	}
	token := prefix + base64.RawURLEncoding.EncodeToString(raw)
	idRaw := make([]byte, 16)
	if _, err := rand.Read(idRaw); err != nil {
		return IssuedToken{}, nil, fmt.Errorf("generate token ID: %w", err)
	}
	return IssuedToken{ID: base64.RawURLEncoding.EncodeToString(idRaw), Value: token, ExpiresAt: now.Add(lifetime)}, hashToken(token), nil
}

func randomID() (string, error) {
	data := make([]byte, 16)
	if _, err := rand.Read(data); err != nil {
		return "", fmt.Errorf("generate user ID: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(data), nil
}

func hashToken(token string) []byte {
	hash := sha256.Sum256([]byte(token))
	return hash[:]
}
