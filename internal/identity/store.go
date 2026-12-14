package identity

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"
	"unicode"

	"github.com/hoangndst/buddy-sandboxes/internal/store"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const LoginTokenLifetime = 90 * 24 * time.Hour
const CLITokenLifetime = 90 * 24 * time.Hour
const SessionPrefix = "bbs_"
const SessionIdleTTL = 12 * time.Hour
const SessionMaxTTL = 7 * 24 * time.Hour
const MaxSessionsPerUser = 20
const TokenKindAPI = "api"
const TokenKindSession = "session"
const TokenKindCLI = "cli"
const WSPurposePTY = "pty"
const WSPurposePortForward = "port-forward"
const WSPurposeSessionStream = "session-stream"

var ErrUnauthorized = errors.New("unauthorized")
var ErrDeviceAuthorization = errors.New("device authorization is invalid or expired")

const DeviceAuthorizationLifetime = 10 * time.Minute
const DeviceAuthorizationGlobalLimit = 600
const DeviceAuthorizationSourceLimit = 120
const DeviceUserCodeAlphabet = "23456789ABCDEFGHJKLMNPQRSTUVWXYZ"
const deviceAuthorizationPending = "pending"

type DeviceAuthorization struct {
	ID         string
	DeviceCode string
	UserCode   string
	ExpiresAt  time.Time
	Interval   time.Duration
}

type DevicePollResult struct {
	Status    string
	Token     *IssuedToken
	ExpiresAt time.Time
	Interval  time.Duration
}

type Role string

const (
	RoleAdmin Role = "admin"
	RoleUser  Role = "user"
)

type Principal struct {
	ID          string `json:"id"`
	Email       string `json:"email"`
	DisplayName string `json:"displayName,omitempty"`
	Namespace   string `json:"namespace"`
	Role        Role   `json:"role"`
	TokenID     string `json:"-"`
	TokenKind   string `json:"-"`
}

type User struct {
	Principal
	Disabled                    bool      `json:"disabled"`
	Created                     time.Time `json:"created"`
	MaxOwnedNamespaces          *int      `json:"maxOwnedNamespaces,omitempty"`
	EffectiveMaxOwnedNamespaces int       `json:"effectiveMaxOwnedNamespaces"`
	OwnedNamespaces             int       `json:"ownedNamespaces"`
}

type IssuedToken struct {
	ID        string
	Value     string
	ExpiresAt time.Time
}

type TokenRecord struct {
	ID                string     `json:"id"`
	Kind              string     `json:"kind"`
	ClientLabel       string     `json:"clientLabel,omitempty"`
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
	err := s.pool.QueryRow(ctx, `SELECT u.id, u.email, u.display_name, COALESCE(u.namespace, ''), u.role, t.id, t.kind
		FROM auth_tokens t JOIN users u ON u.id=t.user_id
		WHERE t.token_hash=$1 AND t.revoked_at IS NULL AND t.expires_at > $2
		AND (t.absolute_expires_at IS NULL OR t.absolute_expires_at > $2) AND u.disabled=false
		AND (u.role='admin' OR EXISTS (SELECT 1 FROM namespace_registry n WHERE n.name=u.namespace AND n.ready=true AND (n.verified_until IS NULL OR n.verified_until>now())))`, hash, now).
		Scan(&principal.ID, &principal.Email, &principal.DisplayName, &principal.Namespace, &principal.Role, &principal.TokenID, &principal.TokenKind)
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
	} else if principal.TokenKind == TokenKindCLI {
		if touchErr := s.TouchCLIToken(ctx, principal.TokenID, now); touchErr != nil {
			slog.Error("failed to update CLI credential activity", "token_id", principal.TokenID, "error", touchErr)
		}
	}
	return principal, nil
}

// TokenActive reports whether a previously authenticated token is still valid.
// It is used to terminate long-lived streams after revocation or account disablement.
func (s *Store) TokenActive(ctx context.Context, tokenID string) (bool, error) {
	states, err := s.TokenStates(ctx, []string{tokenID})
	if err != nil {
		return false, err
	}
	return states[tokenID], nil
}

// TokenStates checks the validity of multiple credentials with one database query.
func (s *Store) TokenStates(ctx context.Context, tokenIDs []string) (map[string]bool, error) {
	states := make(map[string]bool, len(tokenIDs))
	if len(tokenIDs) == 0 {
		return states, nil
	}
	for _, tokenID := range tokenIDs {
		states[tokenID] = false
	}
	rows, err := s.pool.Query(ctx, `SELECT t.id,
		(t.revoked_at IS NULL AND t.expires_at>$2
		 AND (t.absolute_expires_at IS NULL OR t.absolute_expires_at>$2)
		 AND u.disabled=false
		 AND (u.role='admin' OR EXISTS (SELECT 1 FROM namespace_registry n WHERE n.name=u.namespace AND n.ready=true AND (n.verified_until IS NULL OR n.verified_until>now()))))
		FROM auth_tokens t JOIN users u ON u.id=t.user_id
		WHERE t.id=ANY($1::text[])`, tokenIDs, s.now())
	if err != nil {
		return nil, fmt.Errorf("check Buddy token statuses: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var tokenID string
		var active bool
		if err := rows.Scan(&tokenID, &active); err != nil {
			return nil, fmt.Errorf("read Buddy token status: %w", err)
		}
		states[tokenID] = active
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read Buddy token statuses: %w", err)
	}
	return states, nil
}

// TouchCLIToken records CLI credential use without extending its fixed expiry.
func (s *Store) TouchCLIToken(ctx context.Context, tokenID string, now time.Time) error {
	_, err := s.pool.Exec(ctx, `UPDATE auth_tokens SET last_used_at=$2
		WHERE id=$1 AND kind='cli' AND revoked_at IS NULL AND expires_at>$2
		AND (last_used_at IS NULL OR last_used_at < $2 - interval '1 minute')`, tokenID, now)
	if err != nil {
		return fmt.Errorf("touch CLI credential: %w", err)
	}
	return nil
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
	var blocked bool
	if err := tx.QueryRow(ctx, `SELECT disabled OR (role='user' AND NOT EXISTS (
		SELECT 1 FROM namespace_registry n WHERE n.name=users.namespace AND n.ready=true AND (n.verified_until IS NULL OR n.verified_until>$2)))
		FROM users WHERE id=$1 FOR UPDATE`, userID, now).Scan(&blocked); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return IssuedToken{}, time.Time{}, ErrUnauthorized
		}
		return IssuedToken{}, time.Time{}, fmt.Errorf("find user for session issuance: %w", err)
	}
	if blocked {
		return IssuedToken{}, time.Time{}, ErrUnauthorized
	}
	if _, err := tx.Exec(ctx, `WITH excess AS (
			SELECT id FROM auth_tokens WHERE user_id=$1 AND kind='session' AND revoked_at IS NULL AND expires_at>$3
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

// IssueCLIToken creates a user-approved CLI credential with a bounded lifetime.
func (s *Store) IssueCLIToken(ctx context.Context, userID, clientLabel string, lifetime time.Duration) (IssuedToken, error) {
	if lifetime <= 0 || lifetime > 365*24*time.Hour {
		return IssuedToken{}, fmt.Errorf("CLI token lifetime is invalid")
	}
	if len(clientLabel) > 120 {
		return IssuedToken{}, fmt.Errorf("CLI client label is too long")
	}
	now := s.now()
	issued, hash, err := newToken(now, lifetime)
	if err != nil {
		return IssuedToken{}, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return IssuedToken{}, fmt.Errorf("begin CLI token issuance: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var blocked bool
	if err := tx.QueryRow(ctx, `SELECT disabled OR (role='user' AND NOT EXISTS (
		SELECT 1 FROM namespace_registry n WHERE n.name=users.namespace AND n.ready=true AND (n.verified_until IS NULL OR n.verified_until>now())))
		FROM users WHERE id=$1 FOR UPDATE`, userID).Scan(&blocked); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return IssuedToken{}, ErrUnauthorized
		}
		return IssuedToken{}, fmt.Errorf("find user for CLI token issuance: %w", err)
	}
	if blocked {
		return IssuedToken{}, ErrUnauthorized
	}
	if _, err := tx.Exec(ctx, `INSERT INTO auth_tokens(id,user_id,token_hash,kind,client_label,expires_at)
		VALUES($1,$2,$3,'cli',$4,$5)`, issued.ID, userID, hash, clientLabel, issued.ExpiresAt); err != nil {
		return IssuedToken{}, fmt.Errorf("persist CLI token: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return IssuedToken{}, fmt.Errorf("commit CLI token: %w", err)
	}
	return issued, nil
}

func (s *Store) CreateDeviceAuthorization(ctx context.Context, clientLabel string) (DeviceAuthorization, error) {
	clientLabel = strings.TrimSpace(clientLabel)
	if clientLabel == "" || len(clientLabel) > 120 || strings.IndexFunc(clientLabel, unicode.IsControl) >= 0 {
		return DeviceAuthorization{}, fmt.Errorf("invalid CLI client label")
	}
	now := s.now()
	if _, err := s.pool.Exec(ctx, `DELETE FROM cli_device_authorizations WHERE expires_at < ($1::timestamptz - interval '1 day') OR consumed_at < ($1::timestamptz - interval '1 day')`, now); err != nil {
		return DeviceAuthorization{}, fmt.Errorf("prune expired CLI device authorizations: %w", err)
	}
	secret, secretHash, err := newPrefixedToken("bdv_", now, DeviceAuthorizationLifetime)
	if err != nil {
		return DeviceAuthorization{}, err
	}
	id, err := randomID()
	if err != nil {
		return DeviceAuthorization{}, err
	}
	userCode, err := newDeviceUserCode()
	if err != nil {
		return DeviceAuthorization{}, err
	}
	expiresAt := now.Add(DeviceAuthorizationLifetime)
	if _, err := s.pool.Exec(ctx, `INSERT INTO cli_device_authorizations
		(id,device_secret_hash,user_code_hash,client_label,state,expires_at)
		VALUES($1,$2,$3,$4,'pending',$5)`, id, secretHash, hashDeviceCode(normalizeDeviceCode(userCode)), clientLabel, expiresAt); err != nil {
		return DeviceAuthorization{}, fmt.Errorf("create CLI device authorization: %w", err)
	}
	return DeviceAuthorization{ID: id, DeviceCode: secret.Value, UserCode: userCode, ExpiresAt: expiresAt, Interval: 5 * time.Second}, nil
}

// AllowDeviceAuthorizationRequest applies shared per-source and installation limits.
func (s *Store) AllowDeviceAuthorizationRequest(ctx context.Context, source string) (bool, error) {
	if strings.TrimSpace(source) == "" {
		return false, fmt.Errorf("device authorization source is required")
	}
	sourceKey := "source:" + fmt.Sprintf("%x", hashToken(source))
	return store.CheckAndIncrementRateLimit(ctx, s.pool, s.now(), sourceKey, "device:global", DeviceAuthorizationSourceLimit, DeviceAuthorizationGlobalLimit)
}

func (s *Store) ApproveDeviceAuthorization(ctx context.Context, userCode, userID string) error {
	now := s.now()
	code := normalizeDeviceCode(userCode)
	if !validDeviceUserCode(code) {
		return ErrDeviceAuthorization
	}
	codeHash := hashDeviceCode(code)
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin CLI device approval: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	tag, err := tx.Exec(ctx, `UPDATE cli_device_authorizations SET state='approved',approved_user_id=$2
		WHERE user_code_hash=$1 AND state='pending' AND expires_at>$3`, codeHash, userID, now)
	if err != nil {
		return fmt.Errorf("approve CLI device authorization: %w", err)
	}
	if tag.RowsAffected() != 1 {
		return ErrDeviceAuthorization
	}
	return tx.Commit(ctx)
}

func (s *Store) InspectDeviceAuthorization(ctx context.Context, userCode string) (string, time.Time, time.Time, error) {
	code := normalizeDeviceCode(userCode)
	if !validDeviceUserCode(code) {
		return "", time.Time{}, time.Time{}, ErrDeviceAuthorization
	}
	var label string
	var createdAt, expiresAt time.Time
	err := s.pool.QueryRow(ctx, `SELECT client_label,created_at,expires_at FROM cli_device_authorizations
		WHERE user_code_hash=$1 AND state='pending' AND expires_at>$2`,
		hashDeviceCode(code), s.now()).Scan(&label, &createdAt, &expiresAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", time.Time{}, time.Time{}, ErrDeviceAuthorization
	}
	if err != nil {
		return "", time.Time{}, time.Time{}, fmt.Errorf("inspect CLI device authorization: %w", err)
	}
	return label, createdAt, expiresAt, nil
}

func (s *Store) DenyDeviceAuthorization(ctx context.Context, userCode string) error {
	code := normalizeDeviceCode(userCode)
	if !validDeviceUserCode(code) {
		return ErrDeviceAuthorization
	}
	tag, err := s.pool.Exec(ctx, `UPDATE cli_device_authorizations SET state='denied'
		WHERE user_code_hash=$1 AND state='pending' AND expires_at>$2`,
		hashDeviceCode(code), s.now())
	if err != nil {
		return fmt.Errorf("deny CLI device authorization: %w", err)
	}
	if tag.RowsAffected() != 1 {
		return ErrDeviceAuthorization
	}
	return nil
}

func (s *Store) PollDeviceAuthorization(ctx context.Context, deviceCode string) (DevicePollResult, error) {
	if deviceCode == "" {
		return DevicePollResult{}, ErrUnauthorized
	}
	now := s.now()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return DevicePollResult{}, fmt.Errorf("begin CLI device poll: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var id, state, userID, label string
	var expiresAt time.Time
	var interval int
	var lastPolled sql.NullTime
	err = tx.QueryRow(ctx, `SELECT id,state,COALESCE(approved_user_id,''),client_label,expires_at,poll_interval_seconds,last_polled_at
		FROM cli_device_authorizations WHERE device_secret_hash=$1 FOR UPDATE`, hashToken(deviceCode)).
		Scan(&id, &state, &userID, &label, &expiresAt, &interval, &lastPolled)
	if errors.Is(err, pgx.ErrNoRows) {
		return DevicePollResult{}, ErrUnauthorized
	}
	if err != nil {
		return DevicePollResult{}, fmt.Errorf("read CLI device authorization: %w", err)
	}
	if !expiresAt.After(now) || state == "consumed" {
		return DevicePollResult{Status: "expired", ExpiresAt: expiresAt}, nil
	}
	if state == "denied" {
		return DevicePollResult{Status: "denied", ExpiresAt: expiresAt}, nil
	}
	if state == deviceAuthorizationPending {
		status := deviceAuthorizationPending
		if lastPolled.Valid && now.Sub(lastPolled.Time) < time.Duration(interval)*time.Second {
			interval = min(interval+5, 60)
			status = "slow_down"
		}
		if _, err := tx.Exec(ctx, `UPDATE cli_device_authorizations SET last_polled_at=$2,poll_interval_seconds=$3 WHERE id=$1`, id, now, interval); err != nil {
			return DevicePollResult{}, fmt.Errorf("update CLI device poll: %w", err)
		}
		if err := tx.Commit(ctx); err != nil {
			return DevicePollResult{}, fmt.Errorf("commit CLI device poll: %w", err)
		}
		return DevicePollResult{Status: status, ExpiresAt: expiresAt, Interval: time.Duration(interval) * time.Second}, nil
	}
	if state != "approved" || userID == "" {
		return DevicePollResult{}, ErrUnauthorized
	}
	var blocked bool
	if err := tx.QueryRow(ctx, `SELECT disabled OR (role='user' AND NOT EXISTS (
		SELECT 1 FROM namespace_registry n WHERE n.name=users.namespace AND n.ready=true AND (n.verified_until IS NULL OR n.verified_until>now())))
		FROM users WHERE id=$1 FOR UPDATE`, userID).Scan(&blocked); err != nil {
		return DevicePollResult{}, fmt.Errorf("check user for CLI credential issuance: %w", err)
	}
	if blocked {
		if _, err := tx.Exec(ctx, `UPDATE cli_device_authorizations SET state='denied',approved_user_id=NULL WHERE id=$1`, id); err != nil {
			return DevicePollResult{}, fmt.Errorf("deny CLI authorization for disabled user: %w", err)
		}
		if err := tx.Commit(ctx); err != nil {
			return DevicePollResult{}, fmt.Errorf("commit CLI authorization denial: %w", err)
		}
		return DevicePollResult{Status: "denied", ExpiresAt: expiresAt}, nil
	}
	issued, tokenHash, err := newToken(now, CLITokenLifetime)
	if err != nil {
		return DevicePollResult{}, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO auth_tokens(id,user_id,token_hash,kind,client_label,expires_at)
		VALUES($1,$2,$3,'cli',$4,$5)`, issued.ID, userID, tokenHash, label, issued.ExpiresAt); err != nil {
		return DevicePollResult{}, fmt.Errorf("issue approved CLI credential: %w", err)
	}
	if _, err := tx.Exec(ctx, `UPDATE cli_device_authorizations SET state='consumed',consumed_at=$2 WHERE id=$1 AND state='approved'`, id, now); err != nil {
		return DevicePollResult{}, fmt.Errorf("consume CLI device authorization: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return DevicePollResult{}, fmt.Errorf("commit CLI credential issuance: %w", err)
	}
	return DevicePollResult{Status: "approved", Token: &issued, ExpiresAt: issued.ExpiresAt}, nil
}

func newDeviceUserCode() (string, error) {
	raw := make([]byte, 11)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("generate CLI user code: %w", err)
	}
	var code strings.Builder
	checksum := 0
	for i, value := range raw {
		if i == 4 || i == 8 {
			code.WriteByte('-')
		}
		index := int(value) & 31
		checksum += index
		code.WriteByte(DeviceUserCodeAlphabet[index])
	}
	code.WriteByte(DeviceUserCodeAlphabet[checksum&31])
	return code.String(), nil
}

func normalizeDeviceCode(code string) string {
	return strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(code), "-", ""))
}

func validDeviceUserCode(code string) bool {
	if len(code) != 12 {
		return false
	}
	checksum := 0
	for _, char := range code[:11] {
		index := strings.IndexRune(DeviceUserCodeAlphabet, char)
		if index < 0 {
			return false
		}
		checksum += index
	}
	return strings.IndexRune(DeviceUserCodeAlphabet, rune(code[11])) == (checksum & 31)
}

func hashDeviceCode(code string) []byte { return hashToken(code) }

func (s *Store) ListTokens(ctx context.Context, userID string, includeRevoked bool) ([]TokenRecord, error) {
	rows, err := s.pool.Query(ctx, `SELECT id,kind,client_label,created_at,expires_at,absolute_expires_at,last_used_at
		FROM auth_tokens WHERE user_id=$1 AND ($2 OR revoked_at IS NULL) ORDER BY created_at DESC,id`, userID, includeRevoked)
	if err != nil {
		return nil, fmt.Errorf("list Buddy tokens: %w", err)
	}
	defer rows.Close()
	items := make([]TokenRecord, 0)
	for rows.Next() {
		var item TokenRecord
		if err := rows.Scan(&item.ID, &item.Kind, &item.ClientLabel, &item.CreatedAt, &item.ExpiresAt, &item.AbsoluteExpiresAt, &item.LastUsedAt); err != nil {
			return nil, fmt.Errorf("scan Buddy token: %w", err)
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *Store) RevokeOwnedToken(ctx context.Context, userID, tokenID, kind string) (bool, error) {
	if kind != TokenKindSession && kind != TokenKindCLI && kind != "session-owner" {
		return false, nil
	}
	now := s.now()
	tag, err := s.pool.Exec(ctx, `UPDATE auth_tokens SET revoked_at=$4
		WHERE user_id=$1 AND id=$2 AND revoked_at IS NULL AND
		(kind=$3 OR ($3='session-owner' AND kind IN ('session','cli')))`, userID, tokenID, kind, now)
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
	return s.IssueWSTicketInNamespace(ctx, userID, tokenID, "", purpose, target)
}

func (s *Store) IssueWSTicketInNamespace(ctx context.Context, userID, tokenID, namespace, purpose, target string) (WSTicket, error) {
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
	tag, err := s.pool.Exec(ctx, `INSERT INTO ws_tickets(id,ticket_hash,user_id,token_id,namespace,purpose,target_id,expires_at,created_at)
		SELECT $1,$2,$3,$4,NULLIF($9,''),$5,$6,$7,$8 WHERE EXISTS(SELECT 1 FROM auth_tokens t JOIN users u ON u.id=t.user_id WHERE t.id=$4 AND t.user_id=$3 AND t.kind IN ('session','cli') AND t.revoked_at IS NULL AND t.expires_at>$8 AND (t.absolute_expires_at IS NULL OR t.absolute_expires_at>$8) AND u.disabled=false AND (u.role='admin' OR EXISTS (SELECT 1 FROM namespace_registry n WHERE n.name=u.namespace AND n.ready=true AND (n.verified_until IS NULL OR n.verified_until>now()))))`, id, hash, userID, tokenID, purpose, target, issued.ExpiresAt, now, strings.TrimSpace(namespace))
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
		UPDATE ws_tickets SET used_at=$4 WHERE ticket_hash=$1 AND used_at IS NULL AND expires_at>$4 AND purpose=$2 AND target_id=$3 RETURNING user_id,token_id,COALESCE(namespace,'') AS namespace
	) SELECT u.id,u.display_name,COALESCE(NULLIF(x.namespace,''),u.namespace,''),u.role,t.id,t.kind
	FROM redeemed x JOIN users u ON u.id=x.user_id JOIN auth_tokens t ON t.id=x.token_id
	WHERE t.user_id=x.user_id AND t.revoked_at IS NULL AND t.expires_at>$4
	AND (t.absolute_expires_at IS NULL OR t.absolute_expires_at>$4) AND u.disabled=false
	AND (u.role='admin' OR EXISTS (SELECT 1 FROM namespace_registry n WHERE n.name=u.namespace AND n.ready=true AND (n.verified_until IS NULL OR n.verified_until>now())))`, hash, purpose, target, now).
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

func (s *Store) CreateUser(ctx context.Context, email, displayName, namespace string) (User, error) {
	normalizedEmail, err := NormalizeAndValidateEmail(email)
	if err != nil {
		return User{}, err
	}
	id, err := randomID()
	if err != nil {
		return User{}, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return User{}, fmt.Errorf("begin create user: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var user User
	err = tx.QueryRow(ctx, `INSERT INTO users(id, email, display_name, role, namespace)
		SELECT $1,$2,$3,'user',$4 WHERE EXISTS(SELECT 1 FROM namespace_registry WHERE name=$4 AND ready=true AND (verified_until IS NULL OR verified_until>now()))
		RETURNING id, email, display_name, namespace, role, disabled, created_at`,
		id, normalizedEmail, strings.TrimSpace(displayName), namespace).Scan(&user.ID, &user.Email, &user.DisplayName, &user.Namespace, &user.Role, &user.Disabled, &user.Created)
	if err != nil {
		return User{}, fmt.Errorf("create user: %w", err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO tenant_memberships(namespace, user_id, role) VALUES($1, $2, 'owner') ON CONFLICT(namespace, user_id) DO NOTHING`, namespace, user.ID); err != nil {
		return User{}, fmt.Errorf("create owner membership: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return User{}, fmt.Errorf("commit create user: %w", err)
	}
	return user, nil
}

func (s *Store) ListUsers(ctx context.Context) ([]User, error) {
	settings, err := s.GetSystemSettings(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `SELECT
		u.id, u.email, u.display_name, COALESCE(u.namespace,''), u.role, u.disabled, u.created_at,
		u.max_owned_namespaces,
		COALESCE((SELECT count(*) FROM tenant_memberships m WHERE m.user_id = u.id AND m.role = 'owner'), 0)
		FROM users u ORDER BY u.created_at, u.id`)
	if err != nil {
		return nil, fmt.Errorf("list users: %w", err)
	}
	defer rows.Close()
	users := make([]User, 0)
	for rows.Next() {
		var user User
		if err := rows.Scan(&user.ID, &user.Email, &user.DisplayName, &user.Namespace, &user.Role, &user.Disabled, &user.Created, &user.MaxOwnedNamespaces, &user.OwnedNamespaces); err != nil {
			return nil, fmt.Errorf("scan user: %w", err)
		}
		user.EffectiveMaxOwnedNamespaces = settings.DefaultMaxOwnedNamespaces
		if user.MaxOwnedNamespaces != nil {
			user.EffectiveMaxOwnedNamespaces = *user.MaxOwnedNamespaces
		}
		users = append(users, user)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read users: %w", err)
	}
	return users, nil
}

func (s *Store) GetUser(ctx context.Context, userID string) (User, error) {
	settings, err := s.GetSystemSettings(ctx)
	if err != nil {
		return User{}, err
	}
	var user User
	err = s.pool.QueryRow(ctx, `SELECT
		u.id, u.email, u.display_name, COALESCE(u.namespace,''), u.role, u.disabled, u.created_at,
		u.max_owned_namespaces,
		COALESCE((SELECT count(*) FROM tenant_memberships m WHERE m.user_id = u.id AND m.role = 'owner'), 0)
		FROM users u WHERE u.id=$1`, userID).
		Scan(&user.ID, &user.Email, &user.DisplayName, &user.Namespace, &user.Role, &user.Disabled, &user.Created, &user.MaxOwnedNamespaces, &user.OwnedNamespaces)
	if err != nil {
		return User{}, fmt.Errorf("get user")
	}
	user.EffectiveMaxOwnedNamespaces = settings.DefaultMaxOwnedNamespaces
	if user.MaxOwnedNamespaces != nil {
		user.EffectiveMaxOwnedNamespaces = *user.MaxOwnedNamespaces
	}
	return user, nil
}

func (s *Store) NamespaceEnabled(ctx context.Context, namespace string) (bool, error) {
	var enabled bool
	if err := s.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM namespace_registry WHERE name=$1 AND ready=true AND (verified_until IS NULL OR verified_until>now()))`, namespace).Scan(&enabled); err != nil {
		return false, fmt.Errorf("check namespace registration")
	}
	return enabled, nil
}

func (s *Store) ListEnabledNamespaces(ctx context.Context) ([]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT name FROM namespace_registry WHERE ready=true AND (verified_until IS NULL OR verified_until>now()) ORDER BY name`)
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

// ExternalIdentityRecord describes an active external identity linked to a Buddy user.
type ExternalIdentityRecord struct {
	Provider string
	Issuer   string
	Login    string
}

// ListExternalIdentities returns active external identities linked to a Buddy user.
func (s *Store) ListExternalIdentities(ctx context.Context, userID string) ([]ExternalIdentityRecord, error) {
	if strings.TrimSpace(userID) == "" {
		return nil, nil
	}
	rows, err := s.pool.Query(ctx, `SELECT issuer, COALESCE(provider_login, '')
		FROM external_identities
		WHERE user_id = $1 AND status = 'active'
		ORDER BY created_at ASC, issuer ASC`, userID)
	if err != nil {
		return nil, fmt.Errorf("list external identities: %w", err)
	}
	defer rows.Close()
	var items []ExternalIdentityRecord
	for rows.Next() {
		var issuer, login string
		if err := rows.Scan(&issuer, &login); err != nil {
			return nil, fmt.Errorf("scan external identity: %w", err)
		}
		provider := issuer
		if issuer == "https://github.com" {
			provider = "github"
		}
		items = append(items, ExternalIdentityRecord{
			Provider: provider,
			Issuer:   issuer,
			Login:    login,
		})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate external identities: %w", err)
	}
	return items, nil
}

func (s *Store) IssueToken(ctx context.Context, userID string) (IssuedToken, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return IssuedToken{}, fmt.Errorf("begin token issuance: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var blocked bool
	if err := tx.QueryRow(ctx, `SELECT disabled OR (role='user' AND NOT EXISTS (
		SELECT 1 FROM namespace_registry n WHERE n.name=users.namespace AND n.ready=true AND (n.verified_until IS NULL OR n.verified_until>now())))
		FROM users WHERE id=$1 FOR UPDATE`, userID).Scan(&blocked); err != nil {
		return IssuedToken{}, fmt.Errorf("find user for token issuance: %w", err)
	}
	if blocked {
		return IssuedToken{}, fmt.Errorf("cannot issue a token for a disabled or unready user")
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
	adminEmail := strings.ToLower(id) + "@local.buddy.invalid"
	if err := tx.QueryRow(ctx, `INSERT INTO users(id,email,display_name,role,namespace) VALUES($1,$2,$3,'admin',$4)
		RETURNING id,email,display_name,COALESCE(namespace,''),role,disabled,created_at`, id, adminEmail, displayName, namespace).
		Scan(&user.ID, &user.Email, &user.DisplayName, &user.Namespace, &user.Role, &user.Disabled, &user.Created); err != nil {
		return User{}, IssuedToken{}, fmt.Errorf("create first administrator: %w", err)
	}
	if namespace != "" {
		if _, err := tx.Exec(ctx, `INSERT INTO tenant_memberships(namespace, user_id, role) VALUES($1, $2, 'owner') ON CONFLICT(namespace, user_id) DO NOTHING`, namespace, user.ID); err != nil {
			return User{}, IssuedToken{}, fmt.Errorf("create bootstrap owner membership: %w", err)
		}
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
	adminEmail := strings.ToLower(id) + "@local.buddy.invalid"
	if err := tx.QueryRow(ctx, `INSERT INTO users(id,email,display_name,role,namespace) VALUES($1,$2,$3,'admin',$4)
		RETURNING id,email,display_name,COALESCE(namespace,''),role,disabled,created_at`, id, adminEmail, displayName, namespace).
		Scan(&user.ID, &user.Email, &user.DisplayName, &user.Namespace, &user.Role, &user.Disabled, &user.Created); err != nil {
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
