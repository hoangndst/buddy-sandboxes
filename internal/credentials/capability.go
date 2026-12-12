package credentials

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Capability struct {
	UserID        string
	Namespace     string
	SandboxName   string
	SandboxUID    string
	CreationID    string
	Service       string
	CredentialID  string
	CredentialKey string
	TaskID        string
	ExecutionID   string
	Routes        []string
	ExpiresAt     time.Time
}

type Capabilities struct {
	pool *pgxpool.Pool
}

func NewCapabilities(pool *pgxpool.Pool) *Capabilities {
	return &Capabilities{pool: pool}
}

func (s *Capabilities) IssuePending(ctx context.Context, userID, namespace, sandboxName, creationID, service, credentialKey string, expiresAt time.Time, routes []string) (string, []byte, error) {
	return s.IssuePendingWithTask(ctx, userID, namespace, sandboxName, creationID, service, credentialKey, expiresAt, routes, "", "")
}

// IssuePendingWithTask issues a pending broker capability optionally bound to a task and execution.
func (s *Capabilities) IssuePendingWithTask(ctx context.Context, userID, namespace, sandboxName, creationID, service, credentialKey string, expiresAt time.Time, routes []string, taskID, executionID string) (string, []byte, error) {
	return s.IssuePendingWithCredentialID(ctx, userID, namespace, sandboxName, creationID, service, "", credentialKey, expiresAt, routes, taskID, executionID)
}

// IssuePendingWithCredentialID issues a pending broker capability bound to a credential ID, task, and execution.
func (s *Capabilities) IssuePendingWithCredentialID(ctx context.Context, userID, namespace, sandboxName, creationID, service, credentialID, credentialKey string, expiresAt time.Time, routes []string, taskID, executionID string) (string, []byte, error) {
	if !validService(service) || namespace == "" || sandboxName == "" || creationID == "" || len(routes) == 0 || !expiresAt.After(time.Now()) {
		return "", nil, fmt.Errorf("invalid broker capability")
	}
	if credentialKey != "" {
		if err := ValidateCredentialName(credentialKey); err != nil {
			return "", nil, fmt.Errorf("invalid broker capability: %w", err)
		}
	} else if strings.TrimSpace(credentialID) == "" {
		return "", nil, fmt.Errorf("invalid broker capability: credentialId or credentialKey is required")
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", nil, fmt.Errorf("generate broker capability")
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	hash := sha256.Sum256([]byte(token))
	_, err := s.pool.Exec(ctx, `INSERT INTO broker_capabilities(token_hash,user_id,namespace,sandbox_name,creation_id,service,credential_id,credential_key,allowed_routes,state,expires_at,task_id,execution_id)
		VALUES($1,$2,$3,$4,$5,$6,NULLIF($7,''),$8,$9,'pending',$10,NULLIF($11,''),NULLIF($12,''))`, hash[:], userID, namespace, sandboxName, creationID, service, strings.TrimSpace(credentialID), credentialKey, routes, expiresAt, taskID, executionID)
	if err != nil {
		return "", nil, fmt.Errorf("persist broker capability")
	}
	return token, hash[:], nil
}

func (s *Capabilities) Activate(ctx context.Context, tokenHash []byte, sandboxUID string) error {
	if sandboxUID == "" {
		return fmt.Errorf("Sandbox UID is required")
	}
	result, err := s.pool.Exec(ctx, `UPDATE broker_capabilities SET sandbox_uid=$2,state='active'
		WHERE token_hash=$1 AND state='pending' AND expires_at>now()`, tokenHash, sandboxUID)
	if err != nil {
		return fmt.Errorf("activate broker capability")
	}
	if result.RowsAffected() != 1 {
		return fmt.Errorf("pending broker capability is unavailable")
	}
	return nil
}

func (s *Capabilities) Revoke(ctx context.Context, tokenHash []byte) error {
	_, err := s.pool.Exec(ctx, `UPDATE broker_capabilities SET state='revoked',revoked_at=now() WHERE token_hash=$1 AND state<>'revoked'`, tokenHash)
	if err != nil {
		return fmt.Errorf("revoke broker capability")
	}
	return nil
}

func (s *Capabilities) RevokeSandbox(ctx context.Context, namespace, sandboxName, creationID string) error {
	_, err := s.pool.Exec(ctx, `UPDATE broker_capabilities SET state='revoked',revoked_at=now()
		WHERE namespace=$1 AND sandbox_name=$2 AND creation_id=$3 AND state<>'revoked'`, namespace, sandboxName, creationID)
	if err != nil {
		return fmt.Errorf("revoke Sandbox broker capabilities")
	}
	return nil
}

func (s *Capabilities) Authenticate(ctx context.Context, token, method, path string) (Capability, error) {
	if token == "" {
		return Capability{}, fmt.Errorf("unauthorized")
	}
	hash := sha256.Sum256([]byte(token))
	var capability Capability
	var routes []string
	err := s.pool.QueryRow(ctx, `SELECT c.user_id,c.namespace,c.sandbox_name,c.sandbox_uid,c.creation_id,c.service,COALESCE(c.credential_id,''),c.credential_key,COALESCE(c.task_id,''),COALESCE(c.execution_id,''),c.allowed_routes,c.expires_at
		FROM broker_capabilities c JOIN users u ON u.id=c.user_id
		WHERE c.token_hash=$1 AND c.state='active' AND c.revoked_at IS NULL AND c.expires_at>now() AND u.disabled=false`, hash[:]).
		Scan(&capability.UserID, &capability.Namespace, &capability.SandboxName, &capability.SandboxUID, &capability.CreationID,
			&capability.Service, &capability.CredentialID, &capability.CredentialKey, &capability.TaskID, &capability.ExecutionID, &routes, &capability.ExpiresAt)
	if err != nil {
		if err == pgx.ErrNoRows {
			return Capability{}, fmt.Errorf("unauthorized")
		}
		return Capability{}, fmt.Errorf("authenticate broker capability")
	}
	if !containsRoute(routes, method, path) {
		return Capability{}, fmt.Errorf("unauthorized")
	}
	capability.Routes = routes
	return capability, nil
}

func containsRoute(routes []string, method, path string) bool {
	for _, route := range routes {
		if route == method+" "+path {
			return true
		}
		routeMethod, routePattern, ok := strings.Cut(route, " ")
		if !ok || (routeMethod != "*" && routeMethod != method) || !strings.HasSuffix(routePattern, "/*") {
			continue
		}
		prefix := strings.TrimSuffix(routePattern, "*")
		if strings.HasPrefix(path, prefix) && len(path) > len(prefix) && !strings.Contains(path, "..") {
			return true
		}
	}
	return false
}
