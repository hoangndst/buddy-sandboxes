package provisioning

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/hoangndst/buddy-sandboxes/internal/identity"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	ErrDisabled               = errors.New("personal namespace provisioning is disabled")
	ErrCapacity               = errors.New("personal namespace capacity is exhausted")
	ErrNamespaceQuotaExceeded = errors.New("owned namespace quota exceeded")
	ErrIdempotency            = errors.New("idempotency key conflicts with another request")
	ErrEmailConflict          = errors.New("an account with this email already exists")
	ErrOperation              = errors.New("provisioning operation not found")
	ErrClaimLost              = errors.New("provisioning lease is no longer current")
)

const (
	ReservationSourceAdmin         = "admin"
	ReservationSourceGitHub        = "github"
	ReservationSourceUser          = "user"
	ReservationActionCreateNS      = "create_namespace"
	ReservationActionCreateUser    = "create_user"
	ReservationActionGitHubLogin   = "github_login"
	defaultMaxOwnedNamespacesLimit = 3
)

const (
	leaseDuration           = 30 * time.Second
	settingKeyDefaultPolicy = "provisioning.defaultPolicy"
)

type NamespacePolicyRecord struct {
	Namespace      string       `json:"namespace"`
	OperationID    string       `json:"operationId"`
	PolicyVersion  string       `json:"policyVersion"`
	CustomOverride bool         `json:"customOverride"`
	Policy         TenantPolicy `json:"policy"`
	UpdatedAt      time.Time    `json:"updatedAt"`
}

type AdmissionConfig struct {
	Enabled         bool
	TenantLimit     int
	ConcurrentLimit int
	PolicyVersion   string
	Policy          TenantPolicy
}

type ReservationRequest struct {
	ActorUserID    string
	Source         string
	Action         string
	Email          string
	EmailVerified  bool
	DisplayName    string
	Issuer         string
	Subject        string
	ProviderLogin  string
	IdempotencyKey string
}

type Operation struct {
	ID          string     `json:"id"`
	UserID      string     `json:"userId"`
	Email       string     `json:"email,omitempty"`
	Namespace   string     `json:"namespace"`
	DisplayName string     `json:"displayName,omitempty"`
	Source      string     `json:"source"`
	Status      string     `json:"status"`
	Stage       string     `json:"stage"`
	FailureCode string     `json:"failureCode,omitempty"`
	RetryAt     *time.Time `json:"retryAt,omitempty"`
	CreatedAt   time.Time  `json:"createdAt"`
	UpdatedAt   time.Time  `json:"updatedAt"`
}

type Claim struct {
	Operation
	Policy          TenantPolicy
	PolicyVersion   string
	TenantUID       string
	NamespaceUID    string
	VerifiedUntil   *time.Time
	LeaseOwner      string
	LeaseID         string
	LeaseGeneration int64
	LeaseExpiresAt  time.Time
}

type UserProvisioner interface {
	Reserve(context.Context, ReservationRequest, AdmissionConfig) (Operation, bool, error)
	GetOperation(context.Context, string) (Operation, error)
}

type Store struct {
	pool *pgxpool.Pool
	now  func() time.Time
}

func NewStore(pool *pgxpool.Pool) *Store { return &Store{pool: pool, now: time.Now} }

func (s *Store) SetClock(now func() time.Time) { s.now = now }

// SyncStartupConfig persists environment admission defaults for non-overridden system_settings
// and synchronizes personal_tenant_capacity with the effective configuration.
func (s *Store) SyncStartupConfig(ctx context.Context, config AdmissionConfig) error {
	now := s.now()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin startup provisioning sync: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	enabledJSON, _ := json.Marshal(config.Enabled)
	tenantLimitJSON, _ := json.Marshal(config.TenantLimit)
	concurrentLimitJSON, _ := json.Marshal(config.ConcurrentLimit)
	items := []struct {
		key string
		val []byte
	}{
		{"provisioning.enabled", enabledJSON},
		{"provisioning.tenantLimit", tenantLimitJSON},
		{"provisioning.concurrentLimit", concurrentLimitJSON},
	}
	if config.Policy.Validate() == nil {
		if policyJSON, marshalErr := json.Marshal(config.Policy); marshalErr == nil {
			items = append(items, struct {
				key string
				val []byte
			}{settingKeyDefaultPolicy, policyJSON})
		}
	}
	for _, item := range items {
		if _, err := tx.Exec(ctx, `
			INSERT INTO system_settings(key, value, updated_at) VALUES($1, $2::jsonb, $3)
			ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value, updated_at = EXCLUDED.updated_at
			WHERE system_settings.updated_by IS NULL`,
			item.key, string(item.val), now); err != nil {
			return fmt.Errorf("sync startup setting %s: %w", item.key, err)
		}
	}

	effective := config
	rows, err := tx.Query(ctx, `SELECT key, value, (updated_by IS NOT NULL) FROM system_settings WHERE key IN ('provisioning.enabled','provisioning.tenantLimit','provisioning.concurrentLimit','provisioning.defaultPolicy')`)
	if err != nil {
		return fmt.Errorf("read provisioning settings: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var key string
		var raw []byte
		var adminSet bool
		if scanErr := rows.Scan(&key, &raw, &adminSet); scanErr != nil {
			return fmt.Errorf("scan provisioning setting: %w", scanErr)
		}
		if !adminSet {
			continue
		}
		applyAdmissionSetting(&effective, key, raw)
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterate provisioning settings: %w", err)
	}
	if _, err := tx.Exec(ctx, `UPDATE personal_tenant_capacity SET enabled = $1, tenant_limit = $2, concurrent_limit = $3, policy_version = $4, updated_at = $5 WHERE id = true`,
		effective.Enabled, effective.TenantLimit, effective.ConcurrentLimit, effective.PolicyVersion, now); err != nil {
		return fmt.Errorf("sync startup provisioning capacity: %w", err)
	}
	return tx.Commit(ctx)
}

func applyAdmissionSetting(effective *AdmissionConfig, key string, raw []byte) {
	switch key {
	case "provisioning.enabled":
		var v bool
		if json.Unmarshal(raw, &v) == nil {
			effective.Enabled = v
		}
	case "provisioning.tenantLimit":
		var v int
		if json.Unmarshal(raw, &v) == nil && v >= 0 {
			effective.TenantLimit = v
		}
	case "provisioning.concurrentLimit":
		var v int
		if json.Unmarshal(raw, &v) == nil && v >= 0 {
			effective.ConcurrentLimit = v
		}
	case settingKeyDefaultPolicy:
		var p TenantPolicy
		if json.Unmarshal(raw, &p) == nil && p.Validate() == nil {
			effective.Policy = p
		}
	}
}

// EffectiveConfig returns startup overlaid with admin-overridden provisioning system_settings.
func (s *Store) EffectiveConfig(ctx context.Context, startup AdmissionConfig) (AdmissionConfig, error) {
	effective := startup
	rows, err := s.pool.Query(ctx, `SELECT key, value, (updated_by IS NOT NULL) FROM system_settings WHERE key IN ('provisioning.enabled','provisioning.tenantLimit','provisioning.concurrentLimit','provisioning.defaultPolicy')`)
	if err != nil {
		return AdmissionConfig{}, fmt.Errorf("read provisioning settings: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var key string
		var raw []byte
		var adminSet bool
		if scanErr := rows.Scan(&key, &raw, &adminSet); scanErr != nil {
			return AdmissionConfig{}, fmt.Errorf("scan provisioning setting: %w", scanErr)
		}
		if adminSet {
			applyAdmissionSetting(&effective, key, raw)
		}
	}
	if err := rows.Err(); err != nil {
		return AdmissionConfig{}, fmt.Errorf("iterate provisioning settings: %w", err)
	}
	return effective, nil
}

// GetTenantPolicy returns the active provisioning policy record for a managed tenant namespace.
func (s *Store) GetTenantPolicy(ctx context.Context, namespace string) (NamespacePolicyRecord, error) {
	ns := strings.TrimSpace(namespace)
	if ns == "" {
		return NamespacePolicyRecord{}, ErrOperation
	}
	var rec NamespacePolicyRecord
	var rawPolicy []byte
	err := s.pool.QueryRow(ctx, `SELECT namespace, id, policy_version, custom_policy_override, policy_template, updated_at
		FROM personal_tenant_operations
		WHERE namespace = $1 AND status IN ('pending','retry_backoff','ready','repair_required')
		ORDER BY created_at DESC
		LIMIT 1`, ns).Scan(&rec.Namespace, &rec.OperationID, &rec.PolicyVersion, &rec.CustomOverride, &rawPolicy, &rec.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return NamespacePolicyRecord{}, ErrOperation
	}
	if err != nil {
		return NamespacePolicyRecord{}, fmt.Errorf("read tenant policy: %w", err)
	}
	if err := json.Unmarshal(rawPolicy, &rec.Policy); err != nil {
		return NamespacePolicyRecord{}, fmt.Errorf("decode tenant policy: %w", err)
	}
	return rec, nil
}

// ListManagedTenantNamespaces lists all namespaces with an active provisioning operation.
func (s *Store) ListManagedTenantNamespaces(ctx context.Context) ([]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT namespace
		FROM personal_tenant_operations
		WHERE status IN ('pending','retry_backoff','ready','repair_required')
		ORDER BY namespace`)
	if err != nil {
		return nil, fmt.Errorf("list managed tenant namespaces: %w", err)
	}
	defer rows.Close()
	var namespaces []string
	for rows.Next() {
		var ns string
		if scanErr := rows.Scan(&ns); scanErr != nil {
			return nil, fmt.Errorf("scan managed tenant namespace: %w", scanErr)
		}
		namespaces = append(namespaces, ns)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate managed tenant namespaces: %w", err)
	}
	return namespaces, nil
}

// UpdateTenantPolicy atomically updates a managed namespace's policy snapshot, mints a fresh HMAC proof,
// and records an audit event.
func (s *Store) UpdateTenantPolicy(ctx context.Context, namespace string, policy TenantPolicy, actorID string, customOverride bool) (Operation, string, error) {
	ns := strings.TrimSpace(namespace)
	if ns == "" {
		return Operation{}, "", ErrOperation
	}
	if err := policy.Validate(); err != nil {
		return Operation{}, "", fmt.Errorf("invalid tenant policy: %w", err)
	}
	snapshot, err := json.Marshal(policy)
	if err != nil {
		return Operation{}, "", fmt.Errorf("encode tenant policy: %w", err)
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Operation{}, "", fmt.Errorf("begin tenant policy update: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var opID string
	err = tx.QueryRow(ctx, `SELECT id FROM personal_tenant_operations
		WHERE namespace = $1 AND status IN ('pending','retry_backoff','ready','repair_required')
		FOR UPDATE`, ns).Scan(&opID)
	if errors.Is(err, pgx.ErrNoRows) {
		return Operation{}, "", ErrOperation
	}
	if err != nil {
		return Operation{}, "", fmt.Errorf("lock tenant operation: %w", err)
	}
	if _, err := tx.Exec(ctx, `UPDATE personal_tenant_operations
		SET policy_template = $2::jsonb, custom_policy_override = $3, updated_at = $4
		WHERE id = $1`, opID, string(snapshot), customOverride, s.now()); err != nil {
		return Operation{}, "", fmt.Errorf("update tenant policy snapshot: %w", err)
	}
	var proof *string
	if err := tx.QueryRow(ctx, `SELECT public.buddy_tenant_proof($1, $2)`, opID, string(snapshot)).Scan(&proof); err != nil {
		return Operation{}, "", fmt.Errorf("sign tenant policy proof: %w", err)
	}
	if proof == nil || *proof == "" {
		return Operation{}, "", fmt.Errorf("sign tenant policy proof: empty proof for operation %s", opID)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO audit_events(actor_user_id, action, target, succeeded)
		VALUES(NULLIF($1,''), 'admin.namespace.policy_update', $2, true)`, strings.TrimSpace(actorID), ns); err != nil {
		return Operation{}, "", fmt.Errorf("audit tenant policy update: %w", err)
	}
	op, err := scanOperation(tx.QueryRow(ctx, operationSelect+` WHERE id=$1`, opID))
	if err != nil {
		return Operation{}, "", err
	}
	if err := tx.Commit(ctx); err != nil {
		return Operation{}, "", fmt.Errorf("commit tenant policy update: %w", err)
	}
	return op, *proof, nil
}

func (s *Store) Reserve(ctx context.Context, req ReservationRequest, config AdmissionConfig) (Operation, bool, error) {
	if err := config.Policy.Validate(); err != nil {
		return Operation{}, false, fmt.Errorf("invalid personal tenant policy: %w", err)
	}
	displayName := strings.TrimSpace(req.DisplayName)
	if err := validateReservationRequest(req, displayName); err != nil {
		return Operation{}, false, err
	}
	normalizedEmail := strings.TrimSpace(strings.ToLower(req.Email))
	if req.Action != ReservationActionCreateNS {
		var err error
		normalizedEmail, err = identity.NormalizeAndValidateEmail(req.Email)
		if err != nil {
			return Operation{}, false, err
		}
	}
	keyHash := sha256.Sum256([]byte(req.IdempotencyKey))
	payloadHash := sha256.Sum256([]byte(strings.Join([]string{req.Source, req.Action, normalizedEmail, displayName, req.Issuer, req.Subject, req.ProviderLogin}, "\x00")))
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Operation{}, false, fmt.Errorf("begin personal namespace reservation: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	effective, err := resolveEffectiveAdmissionTx(ctx, tx, config, s.now())
	if err != nil {
		return Operation{}, false, err
	}
	if err := effective.Policy.Validate(); err != nil {
		return Operation{}, false, fmt.Errorf("invalid personal tenant policy: %w", err)
	}
	policyTemplate, err := json.Marshal(effective.Policy)
	if err != nil {
		return Operation{}, false, fmt.Errorf("encode personal tenant policy: %w", err)
	}
	if !effective.Enabled || effective.TenantLimit < 1 || effective.ConcurrentLimit < 1 || strings.TrimSpace(effective.PolicyVersion) == "" {
		return Operation{}, false, ErrDisabled
	}
	if op, found, err := lookupIdempotentReservationTx(ctx, tx, keyHash[:], req, payloadHash[:]); err != nil || found {
		if found && err == nil {
			if err := tx.Commit(ctx); err != nil {
				return Operation{}, false, fmt.Errorf("commit idempotent reservation lookup: %w", err)
			}
		}
		return op, found, err
	}
	userID, emailForOp, err := prepareReservationUserTx(ctx, tx, req, normalizedEmail)
	if err != nil {
		return Operation{}, false, err
	}
	var tenantCount, inFlight int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM personal_tenant_slots`).Scan(&tenantCount); err != nil {
		return Operation{}, false, fmt.Errorf("count personal tenant reservations: %w", err)
	}
	if err := tx.QueryRow(ctx, "SELECT count(*) FROM personal_tenant_operations WHERE status IN ('pending','retry_backoff')").Scan(&inFlight); err != nil {
		return Operation{}, false, err
	}
	if tenantCount >= effective.TenantLimit || inFlight >= effective.ConcurrentLimit {
		return Operation{}, false, ErrCapacity
	}
	operation, err := insertReservationTx(ctx, tx, req, userID, emailForOp, displayName, keyHash[:], payloadHash[:], effective.PolicyVersion, policyTemplate)
	if err != nil {
		return Operation{}, false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Operation{}, false, fmt.Errorf("commit personal namespace reservation: %w", err)
	}
	return operation, false, nil
}

func insertReservationTx(
	ctx context.Context,
	tx pgx.Tx,
	req ReservationRequest,
	userID, emailForOp, displayName string,
	keyHash, payloadHash []byte,
	policyVersion string,
	policyTemplate []byte,
) (Operation, error) {
	opID, err := randomIdentifier("op_")
	if err != nil {
		return Operation{}, err
	}
	namespace, err := randomNamespace()
	if err != nil {
		return Operation{}, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO personal_tenant_operations(id,user_id,email,namespace,display_name,source,actor_user_id,issuer,subject,action,idempotency_key_hash,payload_hash,policy_version,policy_template,status)
		VALUES($1,$2,$3,$4,$5,$6,NULLIF($7,''),NULLIF($8,''),NULLIF($9,''),$10,$11,$12,$13,$14,'pending')`,
		opID, userID, emailForOp, namespace, displayName, req.Source, req.ActorUserID, req.Issuer, req.Subject, req.Action, keyHash, payloadHash, policyVersion, policyTemplate); err != nil {
		return Operation{}, fmt.Errorf("create personal namespace operation: %w", err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO personal_tenant_slots(namespace,user_id,operation_id) VALUES($1,$2,$3)`, namespace, userID, opID); err != nil {
		return Operation{}, fmt.Errorf("reserve personal tenant slot: %w", err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO provisioning_idempotency(idempotency_key_hash,actor_user_id,source,action,payload_hash,operation_id)
		VALUES($1,NULLIF($2,''),$3,$4,$5,$6)`, keyHash, req.ActorUserID, req.Source, req.Action, payloadHash, opID); err != nil {
		return Operation{}, fmt.Errorf("persist provisioning idempotency: %w", err)
	}
	if req.Source == ReservationSourceGitHub {
		if _, err := tx.Exec(ctx, `INSERT INTO external_identities(issuer,subject,user_id,operation_id,provider_login,email,email_verified,status)
			VALUES($1,$2,$3,$4,$5,NULLIF($6,''),$7,'pending')`, req.Issuer, req.Subject, userID, opID, req.ProviderLogin, emailForOp, req.EmailVerified); err != nil {
			return Operation{}, fmt.Errorf("reserve external identity: %w", err)
		}
	}
	auditAction := "user.provisioning.requested"
	if req.Action == ReservationActionCreateNS {
		auditAction = "namespace.provisioning.requested"
	}
	if _, err := tx.Exec(ctx, `INSERT INTO audit_events(actor_user_id,action,target,succeeded)
		VALUES(NULLIF($1,''),$2,$3,true)`, req.ActorUserID, auditAction, opID); err != nil {
		return Operation{}, fmt.Errorf("audit provisioning reservation: %w", err)
	}
	return scanOperation(tx.QueryRow(ctx, operationSelect+` WHERE id=$1`, opID))
}

func validateReservationRequest(req ReservationRequest, displayName string) error {
	if strings.TrimSpace(req.IdempotencyKey) == "" || len(req.IdempotencyKey) > 200 || len(displayName) > 80 {
		return fmt.Errorf("invalid personal namespace reservation")
	}
	switch req.Source {
	case ReservationSourceAdmin:
		if req.Action != ReservationActionCreateUser || req.ActorUserID == "" {
			return fmt.Errorf("invalid personal namespace action")
		}
	case ReservationSourceGitHub:
		if req.Action != ReservationActionGitHubLogin {
			return fmt.Errorf("invalid personal namespace action")
		}
		if req.Issuer == "" || req.Subject == "" {
			return fmt.Errorf("GitHub reservation requires a provider subject")
		}
	case ReservationSourceUser:
		if req.Action != ReservationActionCreateNS || req.ActorUserID == "" {
			return fmt.Errorf("invalid personal namespace action")
		}
	default:
		return fmt.Errorf("invalid personal namespace reservation")
	}
	return nil
}

func resolveEffectiveAdmissionTx(ctx context.Context, tx pgx.Tx, config AdmissionConfig, now time.Time) (AdmissionConfig, error) {
	var capacityRow bool
	if err := tx.QueryRow(ctx, `SELECT id FROM personal_tenant_capacity WHERE id=true FOR UPDATE`).Scan(&capacityRow); err != nil {
		return AdmissionConfig{}, fmt.Errorf("read personal tenant capacity: %w", err)
	}
	effective := config
	rows, err := tx.Query(ctx, `SELECT key, value, (updated_by IS NOT NULL) FROM system_settings WHERE key IN ('provisioning.enabled','provisioning.tenantLimit','provisioning.concurrentLimit','provisioning.defaultPolicy')`)
	if err != nil {
		return AdmissionConfig{}, fmt.Errorf("read provisioning settings: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var key string
		var raw []byte
		var adminSet bool
		if scanErr := rows.Scan(&key, &raw, &adminSet); scanErr != nil {
			return AdmissionConfig{}, fmt.Errorf("scan provisioning setting: %w", scanErr)
		}
		if adminSet {
			applyAdmissionSetting(&effective, key, raw)
		}
	}
	if rows.Err() != nil {
		return AdmissionConfig{}, fmt.Errorf("iterate provisioning settings: %w", rows.Err())
	}
	if effective.Enabled {
		if _, err := tx.Exec(ctx, `UPDATE personal_tenant_capacity SET enabled=true,tenant_limit=$1,concurrent_limit=$2,policy_version=$3,updated_at=$4 WHERE id=true`,
			effective.TenantLimit, effective.ConcurrentLimit, effective.PolicyVersion, now); err != nil {
			return AdmissionConfig{}, fmt.Errorf("update personal tenant limits: %w", err)
		}
	}
	return effective, nil
}

func lookupIdempotentReservationTx(ctx context.Context, tx pgx.Tx, keyHash []byte, req ReservationRequest, payloadHash []byte) (Operation, bool, error) {
	var priorActor, priorSource, priorAction string
	var priorPayload []byte
	var priorOperationID string
	err := tx.QueryRow(ctx, `SELECT COALESCE(actor_user_id,''),source,action,payload_hash,operation_id
		FROM provisioning_idempotency WHERE idempotency_key_hash=$1`, keyHash).Scan(&priorActor, &priorSource, &priorAction, &priorPayload, &priorOperationID)
	if errors.Is(err, pgx.ErrNoRows) {
		return Operation{}, false, nil
	}
	if err != nil {
		return Operation{}, false, fmt.Errorf("read provisioning idempotency record: %w", err)
	}
	if priorActor != req.ActorUserID || priorSource != req.Source || priorAction != req.Action || !equalBytes(priorPayload, payloadHash) {
		return Operation{}, false, ErrIdempotency
	}
	operation, err := scanOperation(tx.QueryRow(ctx, operationSelect+` WHERE id=$1`, priorOperationID))
	if err != nil {
		return Operation{}, false, err
	}
	return operation, true, nil
}

func prepareReservationUserTx(ctx context.Context, tx pgx.Tx, req ReservationRequest, normalizedEmail string) (userID, emailForOp string, err error) {
	if req.Action == ReservationActionCreateNS {
		var userEmail string
		var override *int
		err := tx.QueryRow(ctx, `SELECT email, max_owned_namespaces FROM users WHERE id=$1 AND disabled=false AND deleting_at IS NULL FOR UPDATE`, req.ActorUserID).
			Scan(&userEmail, &override)
		if errors.Is(err, pgx.ErrNoRows) {
			return "", "", fmt.Errorf("user not found")
		}
		if err != nil {
			return "", "", fmt.Errorf("lock user for namespace quota: %w", err)
		}
		maxOwned := defaultMaxOwnedNamespacesLimit
		var rawDefault []byte
		if qErr := tx.QueryRow(ctx, `SELECT value FROM system_settings WHERE key='defaultMaxOwnedNamespaces'`).Scan(&rawDefault); qErr == nil {
			var parsed int
			if json.Unmarshal(rawDefault, &parsed) == nil && parsed >= 0 {
				maxOwned = parsed
			}
		}
		if override != nil {
			maxOwned = *override
		}
		var ownedCount, inFlightCount int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM tenant_memberships WHERE user_id=$1 AND role='owner'`, req.ActorUserID).Scan(&ownedCount); err != nil {
			return "", "", fmt.Errorf("count owned namespaces: %w", err)
		}
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM personal_tenant_operations WHERE user_id=$1 AND action=$2 AND status IN ('pending','retry_backoff')`, req.ActorUserID, ReservationActionCreateNS).Scan(&inFlightCount); err != nil {
			return "", "", fmt.Errorf("count in-flight namespace reservations: %w", err)
		}
		if ownedCount+inFlightCount >= maxOwned {
			return "", "", ErrNamespaceQuotaExceeded
		}
		return req.ActorUserID, userEmail, nil
	}

	var emailTaken bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE lower(email)=$1)
		OR EXISTS(SELECT 1 FROM personal_tenant_operations WHERE lower(email)=$1 AND status IN ('pending','retry_backoff','ready','repair_required'))`, normalizedEmail).Scan(&emailTaken); err != nil {
		return "", "", fmt.Errorf("check user email uniqueness: %w", err)
	}
	if emailTaken {
		return "", "", ErrEmailConflict
	}
	if req.Source == ReservationSourceGitHub {
		var identityExists bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM external_identities WHERE issuer=$1 AND subject=$2)`, req.Issuer, req.Subject).Scan(&identityExists); err != nil {
			return "", "", fmt.Errorf("check external identity: %w", err)
		}
		if identityExists {
			return "", "", ErrIdempotency
		}
	}
	userID, err = randomIdentifier("usr_")
	if err != nil {
		return "", "", err
	}
	return userID, normalizedEmail, nil
}

const operationSelect = `SELECT id,user_id,COALESCE(email,''),namespace,display_name,source,status,stage,COALESCE(failure_code,''),retry_at,created_at,updated_at FROM personal_tenant_operations`

type rowScanner interface{ Scan(...any) error }

func scanOperation(row rowScanner) (Operation, error) {
	var op Operation
	if err := row.Scan(&op.ID, &op.UserID, &op.Email, &op.Namespace, &op.DisplayName, &op.Source, &op.Status, &op.Stage, &op.FailureCode, &op.RetryAt, &op.CreatedAt, &op.UpdatedAt); err != nil {
		return Operation{}, fmt.Errorf("read provisioning operation: %w", err)
	}
	return op, nil
}

func (s *Store) GetOperation(ctx context.Context, operationID string) (Operation, error) {
	op, err := scanOperation(s.pool.QueryRow(ctx, operationSelect+` WHERE id=$1`, operationID))
	if errors.Is(err, pgx.ErrNoRows) {
		return Operation{}, ErrOperation
	}
	return op, err
}

func (s *Store) GetUserOperation(ctx context.Context, userID, operationID string) (Operation, error) {
	op, err := scanOperation(s.pool.QueryRow(ctx, operationSelect+` WHERE id=$1 AND (user_id=$2 OR actor_user_id=$2)`, operationID, userID))
	if errors.Is(err, pgx.ErrNoRows) {
		return Operation{}, ErrOperation
	}
	return op, err
}

func (s *Store) Claim(ctx context.Context, workerID string) (*Claim, error) {
	if strings.TrimSpace(workerID) == "" {
		return nil, fmt.Errorf("worker ID is required")
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin provisioning claim: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var enabled bool
	var concurrentLimit int
	if err := tx.QueryRow(ctx, `SELECT enabled,concurrent_limit FROM personal_tenant_capacity WHERE id=true FOR UPDATE`).Scan(&enabled, &concurrentLimit); err != nil {
		return nil, fmt.Errorf("read provisioning capacity: %w", err)
	}
	if !enabled || concurrentLimit < 1 {
		return nil, ErrDisabled
	}
	now := s.now()
	var activeLeases int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM personal_tenant_operations WHERE status IN ('pending','retry_backoff') AND lease_expires_at>$1`, now).Scan(&activeLeases); err != nil {
		return nil, fmt.Errorf("count active provisioning leases: %w", err)
	}
	if activeLeases >= concurrentLimit {
		return nil, nil
	}
	leaseID, err := randomIdentifier("lease_")
	if err != nil {
		return nil, err
	}
	row := tx.QueryRow(ctx, `WITH candidate AS (
		SELECT id FROM personal_tenant_operations
		WHERE status IN ('pending','retry_backoff') AND (retry_at IS NULL OR retry_at<=$1)
		AND (lease_expires_at IS NULL OR lease_expires_at<=$1)
		ORDER BY retry_at NULLS FIRST,created_at,id FOR UPDATE SKIP LOCKED LIMIT 1
	) UPDATE personal_tenant_operations op SET status='pending',lease_owner=$2,lease_id=$3,
		lease_generation=op.lease_generation+1,lease_expires_at=$4,attempts=op.attempts+1,
		updated_at=$1
		FROM candidate WHERE op.id=candidate.id
		RETURNING op.id,op.user_id,op.namespace,op.display_name,op.source,op.status,op.stage,COALESCE(op.failure_code,''),op.retry_at,op.created_at,op.updated_at,op.policy_version,op.policy_template,COALESCE(op.tenant_uid,''),op.lease_owner,op.lease_id,op.lease_generation,op.lease_expires_at`,
		now, workerID, leaseID, now.Add(leaseDuration))
	var claim Claim
	var policyTemplate []byte
	if err := row.Scan(&claim.ID, &claim.UserID, &claim.Namespace, &claim.DisplayName, &claim.Source, &claim.Status, &claim.Stage, &claim.FailureCode, &claim.RetryAt, &claim.CreatedAt, &claim.UpdatedAt, &claim.PolicyVersion, &policyTemplate, &claim.TenantUID, &claim.LeaseOwner, &claim.LeaseID, &claim.LeaseGeneration, &claim.LeaseExpiresAt); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			if err := tx.Commit(ctx); err != nil {
				return nil, fmt.Errorf("commit empty provisioning claim: %w", err)
			}
			return nil, nil
		}
		return nil, fmt.Errorf("claim provisioning operation: %w", err)
	}
	if err := json.Unmarshal(policyTemplate, &claim.Policy); err != nil {
		return nil, fmt.Errorf("decode claimed tenant policy: %w", err)
	}
	if err := claim.Policy.Validate(); err != nil {
		return nil, fmt.Errorf("validate claimed tenant policy: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit provisioning claim: %w", err)
	}
	return &claim, nil
}

func (s *Store) Renew(ctx context.Context, claim Claim) (time.Time, error) {
	deadline := s.now().Add(leaseDuration)
	tag, err := s.pool.Exec(ctx, `UPDATE personal_tenant_operations SET lease_expires_at=$5,updated_at=$6
		WHERE id=$1 AND lease_id=$2 AND lease_generation=$3 AND lease_owner=$4 AND lease_expires_at>$6
		AND status='pending'`, claim.ID, claim.LeaseID, claim.LeaseGeneration, claim.LeaseOwner, deadline, s.now())
	if err != nil {
		return time.Time{}, fmt.Errorf("renew provisioning lease: %w", err)
	}
	if tag.RowsAffected() != 1 {
		return time.Time{}, ErrClaimLost
	}
	return deadline, nil
}

func (s *Store) SetStage(ctx context.Context, claim Claim, stage string) error {
	if strings.TrimSpace(stage) == "" || len(stage) > 80 {
		return fmt.Errorf("invalid provisioning stage")
	}
	tag, err := s.pool.Exec(ctx, `UPDATE personal_tenant_operations SET stage=$5,updated_at=$6
		WHERE id=$1 AND lease_id=$2 AND lease_generation=$3 AND lease_owner=$4 AND lease_expires_at>$6 AND status='pending'`,
		claim.ID, claim.LeaseID, claim.LeaseGeneration, claim.LeaseOwner, stage, s.now())
	if err != nil {
		return fmt.Errorf("update provisioning stage: %w", err)
	}
	if tag.RowsAffected() != 1 {
		return ErrClaimLost
	}
	return nil
}

func (s *Store) Complete(ctx context.Context, claim Claim) (Operation, error) {
	if claim.TenantUID == "" || claim.NamespaceUID == "" || claim.VerifiedUntil == nil || !claim.VerifiedUntil.After(s.now()) || claim.VerifiedUntil.After(s.now().Add(100*time.Second)) {
		return Operation{}, ErrClaimLost
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Operation{}, fmt.Errorf("begin provisioning activation: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	now := s.now()
	var userID, email, namespace, displayName, source, action, issuer, subject string
	err = tx.QueryRow(ctx, `SELECT user_id,COALESCE(email,''),namespace,display_name,source,action,COALESCE(issuer,''),COALESCE(subject,'')
		FROM personal_tenant_operations
		WHERE id=$1 AND lease_owner=$2 AND lease_id=$3 AND lease_generation=$4
		AND status='pending' AND lease_expires_at>$5 AND tenant_uid=$6 FOR UPDATE`,
		claim.ID, claim.LeaseOwner, claim.LeaseID, claim.LeaseGeneration, now, claim.TenantUID).
		Scan(&userID, &email, &namespace, &displayName, &source, &action, &issuer, &subject)
	if errors.Is(err, pgx.ErrNoRows) {
		return Operation{}, ErrClaimLost
	}
	if err != nil {
		return Operation{}, fmt.Errorf("read provisioning activation reservation: %w", err)
	}
	nsDisplayName := displayName
	if action != ReservationActionCreateNS {
		nsDisplayName = ""
	}
	if _, err := tx.Exec(ctx, `INSERT INTO namespace_registry(name,display_name,ready,verified_until) VALUES($1,$2,true,$3)`, namespace, nsDisplayName, claim.VerifiedUntil); err != nil {
		return Operation{}, fmt.Errorf("activate namespace registry entry: %w", err)
	}
	if action != ReservationActionCreateNS {
		if _, err := tx.Exec(ctx, `INSERT INTO users(id,email,display_name,role,namespace) VALUES($1,$2,$3,'user',$4)`, userID, email, displayName, namespace); err != nil {
			return Operation{}, fmt.Errorf("activate provisioned user: %w", err)
		}
	}
	if _, err := tx.Exec(ctx, `INSERT INTO tenant_memberships(namespace,user_id,role) VALUES($1,$2,'owner') ON CONFLICT(namespace,user_id) DO NOTHING`, namespace, userID); err != nil {
		return Operation{}, fmt.Errorf("activate owner membership: %w", err)
	}
	if source == ReservationSourceGitHub {
		tag, err := tx.Exec(ctx, `UPDATE external_identities SET status='active',operation_id=NULL,updated_at=$4
			WHERE issuer=$1 AND subject=$2 AND user_id=$3 AND operation_id=$5 AND status='pending'`, issuer, subject, userID, now, claim.ID)
		if err != nil {
			return Operation{}, fmt.Errorf("activate external identity: %w", err)
		}
		if tag.RowsAffected() != 1 {
			return Operation{}, fmt.Errorf("pending external identity does not match provisioning operation")
		}
	}
	tag, err := tx.Exec(ctx, `UPDATE personal_tenant_operations SET status='ready',stage='complete',failure_code=NULL,namespace_uid=NULLIF($6,''),
		lease_owner=NULL,lease_id=NULL,lease_expires_at=NULL,retry_at=NULL,updated_at=$5
		WHERE id=$1 AND lease_owner=$2 AND lease_id=$3 AND lease_generation=$4 AND lease_expires_at>$5 AND status='pending'`,
		claim.ID, claim.LeaseOwner, claim.LeaseID, claim.LeaseGeneration, now, claim.NamespaceUID)
	if err != nil {
		return Operation{}, fmt.Errorf("complete provisioning operation: %w", err)
	}
	if tag.RowsAffected() != 1 {
		return Operation{}, ErrClaimLost
	}
	if _, err := tx.Exec(ctx, `INSERT INTO audit_events(actor_user_id,action,target,succeeded)
		VALUES(NULL,'user.provisioning.ready',$1,true)`, claim.ID); err != nil {
		return Operation{}, fmt.Errorf("audit provisioning activation: %w", err)
	}
	op, err := scanOperation(tx.QueryRow(ctx, operationSelect+` WHERE id=$1`, claim.ID))
	if err != nil {
		return Operation{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Operation{}, fmt.Errorf("commit provisioning activation: %w", err)
	}
	return op, nil
}

func (s *Store) Fail(ctx context.Context, claim Claim, failureCode string, retryAt *time.Time, retryable bool) error {
	failureCode = strings.TrimSpace(strings.ToLower(failureCode))
	if failureCode == "" || len(failureCode) > 64 {
		return fmt.Errorf("invalid provisioning failure code")
	}
	for _, r := range failureCode {
		if !(r == '_' || r >= 'a' && r <= 'z' || r >= '0' && r <= '9') {
			return fmt.Errorf("invalid provisioning failure code")
		}
	}
	status := "conflict"
	if retryable {
		if retryAt == nil || !retryAt.After(s.now()) {
			return fmt.Errorf("retryable provisioning failure requires a future retry time")
		}
		status = "retry_backoff"
	} else if retryAt != nil {
		return fmt.Errorf("terminal provisioning failure cannot include a retry time")
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin provisioning failure update: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var userID, issuer, subject string
	err = tx.QueryRow(ctx, `UPDATE personal_tenant_operations SET status=$5,retry_at=$6,failure_code=$7,
		lease_owner=NULL,lease_id=NULL,lease_expires_at=NULL,updated_at=$8
		WHERE id=$1 AND lease_owner=$2 AND lease_id=$3 AND lease_generation=$4 AND lease_expires_at>$8 AND status='pending'
		RETURNING user_id,COALESCE(issuer,''),COALESCE(subject,'')`,
		claim.ID, claim.LeaseOwner, claim.LeaseID, claim.LeaseGeneration, status, retryAt, failureCode, s.now()).Scan(&userID, &issuer, &subject)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrClaimLost
	}
	if err != nil {
		return fmt.Errorf("record provisioning failure: %w", err)
	}
	if !retryable {
		var hasReleaseFn bool
		if err := tx.QueryRow(ctx, `SELECT to_regprocedure('public.buddy_release_failed_tenant_slot(text)') IS NOT NULL`).Scan(&hasReleaseFn); err != nil {
			return fmt.Errorf("check failed tenant slot helper: %w", err)
		}
		if hasReleaseFn {
			if _, err := tx.Exec(ctx, `SELECT public.buddy_release_failed_tenant_slot($1)`, claim.ID); err != nil {
				return fmt.Errorf("release failed tenant slot: %w", err)
			}
		} else if _, err := tx.Exec(ctx, `DELETE FROM personal_tenant_slots WHERE user_id=$1 AND operation_id=$2`, userID, claim.ID); err != nil {
			return fmt.Errorf("release failed tenant slot: %w", err)
		}
		if issuer != "" && subject != "" {
			if _, err := tx.Exec(ctx, `DELETE FROM external_identities WHERE issuer=$1 AND subject=$2 AND operation_id=$3 AND status='pending'`, issuer, subject, claim.ID); err != nil {
				return fmt.Errorf("release pending external identity: %w", err)
			}
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit provisioning failure: %w", err)
	}
	return nil
}

func randomIdentifier(prefix string) (string, error) {
	bytes := make([]byte, 16)
	if _, err := rand.Read(bytes); err != nil {
		return "", fmt.Errorf("generate provisioning identifier: %w", err)
	}
	return prefix + strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(bytes)), nil
}

func randomNamespace() (string, error) {
	value, err := randomIdentifier("buddy-")
	if err != nil {
		return "", err
	}
	return value, nil
}

func equalBytes(a, b []byte) bool {
	if len(a) != len(b) {
		return false
	}
	var diff byte
	for i := range a {
		diff |= a[i] ^ b[i]
	}
	return diff == 0
}
