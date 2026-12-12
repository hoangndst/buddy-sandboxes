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
	ErrDisabled      = errors.New("personal namespace provisioning is disabled")
	ErrCapacity      = errors.New("personal namespace capacity is exhausted")
	ErrIdempotency   = errors.New("idempotency key conflicts with another request")
	ErrEmailConflict = errors.New("an account with this email already exists")
	ErrOperation     = errors.New("provisioning operation not found")
	ErrClaimLost     = errors.New("provisioning lease is no longer current")
)

const (
	ReservationSourceAdmin  = "admin"
	ReservationSourceGitHub = "github"
)

const leaseDuration = 30 * time.Second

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

//nolint:gocyclo // Keep admission and all reservation side effects in one transaction.
func (s *Store) Reserve(ctx context.Context, req ReservationRequest, config AdmissionConfig) (Operation, bool, error) {
	if !config.Enabled || config.TenantLimit < 1 || config.ConcurrentLimit < 1 || strings.TrimSpace(config.PolicyVersion) == "" {
		return Operation{}, false, ErrDisabled
	}
	if err := config.Policy.Validate(); err != nil {
		return Operation{}, false, fmt.Errorf("invalid personal tenant policy: %w", err)
	}
	normalizedEmail, err := identity.NormalizeAndValidateEmail(req.Email)
	if err != nil {
		return Operation{}, false, err
	}
	displayName := strings.TrimSpace(req.DisplayName)
	if (req.Source != ReservationSourceAdmin && req.Source != ReservationSourceGitHub) || strings.TrimSpace(req.IdempotencyKey) == "" || len(req.IdempotencyKey) > 200 || len(displayName) > 80 {
		return Operation{}, false, fmt.Errorf("invalid personal namespace reservation")
	}
	if (req.Source == ReservationSourceAdmin && (req.Action != "create_user" || req.ActorUserID == "")) || (req.Source == ReservationSourceGitHub && req.Action != "github_login") {
		return Operation{}, false, fmt.Errorf("invalid personal namespace action")
	}
	if req.Source == ReservationSourceGitHub && (req.Issuer == "" || req.Subject == "") {
		return Operation{}, false, fmt.Errorf("GitHub reservation requires a provider subject")
	}
	keyHash := sha256.Sum256([]byte(req.IdempotencyKey))
	payloadHash := sha256.Sum256([]byte(strings.Join([]string{req.Source, req.Action, normalizedEmail, displayName, req.Issuer, req.Subject, req.ProviderLogin}, "\x00")))
	policyTemplate, err := json.Marshal(config.Policy)
	if err != nil {
		return Operation{}, false, fmt.Errorf("encode personal tenant policy: %w", err)
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Operation{}, false, fmt.Errorf("begin personal namespace reservation: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var capacityRow bool
	if err := tx.QueryRow(ctx, `SELECT id FROM personal_tenant_capacity WHERE id=true FOR UPDATE`).Scan(&capacityRow); err != nil {
		return Operation{}, false, fmt.Errorf("read personal tenant capacity: %w", err)
	}
	if _, err := tx.Exec(ctx, `UPDATE personal_tenant_capacity SET enabled=true,tenant_limit=$1,concurrent_limit=$2,policy_version=$3,updated_at=$4 WHERE id=true`, config.TenantLimit, config.ConcurrentLimit, config.PolicyVersion, s.now()); err != nil {
		return Operation{}, false, fmt.Errorf("update personal tenant limits: %w", err)
	}
	var priorActor, priorSource, priorAction string
	var priorPayload []byte
	var priorOperationID string
	err = tx.QueryRow(ctx, `SELECT COALESCE(actor_user_id,''),source,action,payload_hash,operation_id
		FROM provisioning_idempotency WHERE idempotency_key_hash=$1`, keyHash[:]).Scan(&priorActor, &priorSource, &priorAction, &priorPayload, &priorOperationID)
	if err == nil {
		if priorActor != req.ActorUserID || priorSource != req.Source || priorAction != req.Action || !equalBytes(priorPayload, payloadHash[:]) {
			return Operation{}, false, ErrIdempotency
		}
		operation, err := scanOperation(tx.QueryRow(ctx, operationSelect+` WHERE id=$1`, priorOperationID))
		if err != nil {
			return Operation{}, false, err
		}
		if err := tx.Commit(ctx); err != nil {
			return Operation{}, false, fmt.Errorf("commit idempotent reservation lookup: %w", err)
		}
		return operation, true, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return Operation{}, false, fmt.Errorf("read provisioning idempotency record: %w", err)
	}
	var emailTaken bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE lower(email)=$1)
		OR EXISTS(SELECT 1 FROM personal_tenant_operations WHERE lower(email)=$1 AND status IN ('pending','retry_backoff','ready','repair_required'))`, normalizedEmail).Scan(&emailTaken); err != nil {
		return Operation{}, false, fmt.Errorf("check user email uniqueness: %w", err)
	}
	if emailTaken {
		return Operation{}, false, ErrEmailConflict
	}
	var identityExists bool
	if req.Source == ReservationSourceGitHub {
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM external_identities WHERE issuer=$1 AND subject=$2)`, req.Issuer, req.Subject).Scan(&identityExists); err != nil {
			return Operation{}, false, fmt.Errorf("check external identity: %w", err)
		}
		if identityExists {
			return Operation{}, false, ErrIdempotency
		}
	}
	var tenantCount int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM personal_tenant_slots`).Scan(&tenantCount); err != nil {
		return Operation{}, false, fmt.Errorf("count personal tenant reservations: %w", err)
	}
	var inFlight int
	if err := tx.QueryRow(ctx, "SELECT count(*) FROM personal_tenant_operations WHERE status IN ('pending','retry_backoff')").Scan(&inFlight); err != nil {
		return Operation{}, false, err
	}
	if tenantCount >= config.TenantLimit || inFlight >= config.ConcurrentLimit {
		return Operation{}, false, ErrCapacity
	}
	opID, err := randomIdentifier("op_")
	if err != nil {
		return Operation{}, false, err
	}
	userID, err := randomIdentifier("usr_")
	if err != nil {
		return Operation{}, false, err
	}
	namespace, err := randomNamespace()
	if err != nil {
		return Operation{}, false, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO personal_tenant_operations(id,user_id,email,namespace,display_name,source,actor_user_id,issuer,subject,action,idempotency_key_hash,payload_hash,policy_version,policy_template,status)
		VALUES($1,$2,$3,$4,$5,$6,NULLIF($7,''),NULLIF($8,''),NULLIF($9,''),$10,$11,$12,$13,$14,'pending')`,
		opID, userID, normalizedEmail, namespace, displayName, req.Source, req.ActorUserID, req.Issuer, req.Subject, req.Action, keyHash[:], payloadHash[:], config.PolicyVersion, policyTemplate); err != nil {
		return Operation{}, false, fmt.Errorf("create personal namespace operation: %w", err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO personal_tenant_slots(user_id,operation_id) VALUES($1,$2)`, userID, opID); err != nil {
		return Operation{}, false, fmt.Errorf("reserve personal tenant slot: %w", err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO provisioning_idempotency(idempotency_key_hash,actor_user_id,source,action,payload_hash,operation_id)
		VALUES($1,NULLIF($2,''),$3,$4,$5,$6)`, keyHash[:], req.ActorUserID, req.Source, req.Action, payloadHash[:], opID); err != nil {
		return Operation{}, false, fmt.Errorf("persist provisioning idempotency: %w", err)
	}
	if req.Source == ReservationSourceGitHub {
		if _, err := tx.Exec(ctx, `INSERT INTO external_identities(issuer,subject,user_id,operation_id,provider_login,email,email_verified,status)
			VALUES($1,$2,$3,$4,$5,NULLIF($6,''),$7,'pending')`, req.Issuer, req.Subject, userID, opID, req.ProviderLogin, normalizedEmail, req.EmailVerified); err != nil {
			return Operation{}, false, fmt.Errorf("reserve external identity: %w", err)
		}
	}
	if _, err := tx.Exec(ctx, `INSERT INTO audit_events(actor_user_id,action,target,succeeded)
		VALUES(NULLIF($1,''),$2,$3,true)`, req.ActorUserID, "user.provisioning.requested", opID); err != nil {
		return Operation{}, false, fmt.Errorf("audit provisioning reservation: %w", err)
	}
	operation, err := scanOperation(tx.QueryRow(ctx, operationSelect+` WHERE id=$1`, opID))
	if err != nil {
		return Operation{}, false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Operation{}, false, fmt.Errorf("commit personal namespace reservation: %w", err)
	}
	return operation, false, nil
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
	var userID, email, namespace, displayName, source, issuer, subject string
	err = tx.QueryRow(ctx, `SELECT user_id,COALESCE(email,''),namespace,display_name,source,COALESCE(issuer,''),COALESCE(subject,'')
		FROM personal_tenant_operations
		WHERE id=$1 AND lease_owner=$2 AND lease_id=$3 AND lease_generation=$4
		AND status='pending' AND lease_expires_at>$5 AND tenant_uid=$6 FOR UPDATE`,
		claim.ID, claim.LeaseOwner, claim.LeaseID, claim.LeaseGeneration, now, claim.TenantUID).
		Scan(&userID, &email, &namespace, &displayName, &source, &issuer, &subject)
	if errors.Is(err, pgx.ErrNoRows) {
		return Operation{}, ErrClaimLost
	}
	if err != nil {
		return Operation{}, fmt.Errorf("read provisioning activation reservation: %w", err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO namespace_registry(name,ready,verified_until) VALUES($1,true,$2)`, namespace, claim.VerifiedUntil); err != nil {
		return Operation{}, fmt.Errorf("activate namespace registry entry: %w", err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO users(id,email,display_name,role,namespace) VALUES($1,$2,$3,'user',$4)`, userID, email, displayName, namespace); err != nil {
		return Operation{}, fmt.Errorf("activate provisioned user: %w", err)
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
