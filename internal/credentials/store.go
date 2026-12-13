package credentials

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	ErrCredentialNotFound     = errors.New("credential not found")
	ErrCredentialNameConflict = errors.New("credential name already exists")
)

const (
	ScopeUser        = "user"
	ScopeSandbox     = "sandbox"
	ScopeNamespace   = "namespace"
	MaxCredentialLen = 8 << 10
)

type Metadata struct {
	ID                string    `json:"id"`
	Service           string    `json:"service"`
	Name              string    `json:"name,omitempty"`
	Scope             string    `json:"scope"`
	Namespace         string    `json:"namespace,omitempty"`
	SandboxName       string    `json:"sandboxName,omitempty"`
	BaseURL           string    `json:"baseUrl,omitempty"`
	DefaultModel      string    `json:"defaultModel,omitempty"`
	AuthType          string    `json:"authType,omitempty"`
	RequestsPerMinute int       `json:"requestsPerMinute,omitempty"`
	MaxConcurrent     int       `json:"maxConcurrent,omitempty"`
	TokensPerMinute   int64     `json:"tokensPerMinute,omitempty"`
	UpdatedAt         time.Time `json:"updatedAt"`
}

type Options struct {
	Name              string
	BaseURL           string
	DefaultModel      string
	AuthType          string
	RequestsPerMinute int
	MaxConcurrent     int
	TokensPerMinute   int64
}

// UpdatePatch describes partial updates to an existing provider credential.
type UpdatePatch struct {
	Name              *string
	Value             *string
	BaseURL           *string
	DefaultModel      *string
	AuthType          *string
	RequestsPerMinute *int
	MaxConcurrent     *int
	TokensPerMinute   *int64
}

type Record struct {
	Key               string
	BaseURL           string
	DefaultModel      string
	AuthType          string
	RequestsPerMinute int
	MaxConcurrent     int
	TokensPerMinute   int64
}

type Store struct {
	pool *pgxpool.Pool
	keys *KeySet
	now  func() time.Time
}

func NewStore(pool *pgxpool.Pool, keys *KeySet) *Store {
	return &Store{pool: pool, keys: keys, now: time.Now}
}

func (s *Store) Set(ctx context.Context, userID, service, scope, sandboxName, value string, opts ...Options) error {
	return s.set(ctx, userID, "", service, scope, sandboxName, value, false, opts...)
}

// SetAudited stores a provider credential and its successful audit event atomically.
func (s *Store) SetAudited(ctx context.Context, userID, service, scope, sandboxName, value string, opts ...Options) error {
	return s.set(ctx, userID, "", service, scope, sandboxName, value, true, opts...)
}

// SetSandboxAudited stores a sandbox-scoped provider credential bound to namespace and records an audit event.
func (s *Store) SetSandboxAudited(ctx context.Context, userID, namespace, service, sandboxName, value string, opts ...Options) error {
	return s.set(ctx, userID, namespace, service, ScopeSandbox, sandboxName, value, true, opts...)
}

// SetNamespaceAudited stores a namespace-scoped provider credential and records an audit event under actorUserID.
func (s *Store) SetNamespaceAudited(ctx context.Context, actorUserID, namespace, service, value string, opts ...Options) error {
	return s.set(ctx, actorUserID, namespace, service, ScopeNamespace, "", value, true, opts...)
}

func validateProviderOptions(descriptor ServiceDescriptor, opt Options) error {
	if err := ValidateCredentialName(opt.Name); err != nil {
		return err
	}
	if (!descriptor.SupportsCustomEndpoint && opt.BaseURL != "") ||
		(!descriptor.SupportsDefaultModel && opt.DefaultModel != "") ||
		(!descriptor.SupportsAuthType && opt.AuthType != "") {
		return fmt.Errorf("credential options are not supported for %s", descriptor.DisplayName)
	}
	if err := ValidateBaseURL(opt.BaseURL); err != nil {
		return err
	}
	if err := ValidateModelName(opt.DefaultModel); err != nil {
		return err
	}
	if opt.RequestsPerMinute < 0 || opt.MaxConcurrent < 0 || opt.TokensPerMinute < 0 {
		return fmt.Errorf("invalid rate limit options")
	}
	return nil
}

func (s *Store) set(ctx context.Context, actorUserID, namespace, service, scope, sandboxName, value string, audited bool, opts ...Options) error {
	if err := validateKey(value); err != nil {
		return err
	}
	descriptor, registered := LookupService(service)
	if !registered || descriptor.Kind != ServiceKindProvider ||
		(scope != ScopeUser && scope != ScopeSandbox && scope != ScopeNamespace) ||
		(scope == ScopeUser && sandboxName != "") ||
		(scope == ScopeSandbox && sandboxName == "") ||
		(scope == ScopeNamespace && (strings.TrimSpace(namespace) == "" || sandboxName != "")) ||
		len(value) > MaxCredentialLen {
		return fmt.Errorf("invalid provider credential")
	}
	var opt Options
	if len(opts) > 0 {
		opt = opts[0]
	}
	if err := validateProviderOptions(descriptor, opt); err != nil {
		return err
	}
	ciphertext, version, err := s.keys.Encrypt([]byte(value))
	if err != nil {
		return fmt.Errorf("encrypt provider credential: %w", err)
	}
	id, err := randomCredentialID()
	if err != nil {
		return err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin provider credential transaction")
	}
	defer func() { _ = tx.Rollback(ctx) }()
	targetKey := opt.Name
	if err := upsertServiceCredentialTx(ctx, tx, id, actorUserID, namespace, service, scope, sandboxName, targetKey, ciphertext, version, opt); err != nil {
		return fmt.Errorf("store provider credential: %w", err)
	}
	if audited {
		target := service + "/" + scope
		if targetKey != "" {
			target += "/" + targetKey
		}
		if sandboxName != "" {
			target += "/" + sandboxName
		}
		if err := writeCredentialAudit(ctx, tx, actorUserID, "set_service_credential", target); err != nil {
			return err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit provider credential")
	}
	return nil
}

func upsertServiceCredentialTx(
	ctx context.Context,
	tx pgx.Tx,
	id, actorUserID, namespace, service, scope, sandboxName, targetKey string,
	ciphertext []byte,
	version int,
	opt Options,
) error {
	bURL := nullIfEmpty(opt.BaseURL)
	defModel := nullIfEmpty(opt.DefaultModel)
	aType := nullIfEmpty(opt.AuthType)
	rpm := nullIfZeroInt(opt.RequestsPerMinute)
	conc := nullIfZeroInt(opt.MaxConcurrent)
	tpm := nullIfZeroInt64(opt.TokensPerMinute)

	switch scope {
	case ScopeUser:
		query := `INSERT INTO service_credentials(id,user_id,service,scope,sandbox_name,target_key,ciphertext,key_version,options)
			VALUES($1,$2,$3,'user',NULL,$4,$5,$6,jsonb_strip_nulls(jsonb_build_object('baseUrl',$7::text,'defaultModel',$8::text,'authType',$9::text,'requestsPerMinute',$10::int,'maxConcurrent',$11::int,'tokensPerMinute',$12::bigint)))
			ON CONFLICT(user_id,service,target_key) WHERE scope='user'
			DO UPDATE SET ciphertext=EXCLUDED.ciphertext,key_version=EXCLUDED.key_version,
				options=service_credentials.options || EXCLUDED.options,updated_at=now()`
		_, err := tx.Exec(ctx, query, id, actorUserID, service, targetKey, ciphertext, version, bURL, defModel, aType, rpm, conc, tpm)
		return err
	case ScopeSandbox:
		query := `INSERT INTO service_credentials(id,user_id,namespace,service,scope,sandbox_name,target_key,ciphertext,key_version,options)
			VALUES($1,$2,NULLIF($14,''),$3,'sandbox',$4,$5,$6,$7,jsonb_strip_nulls(jsonb_build_object('baseUrl',$8::text,'defaultModel',$9::text,'authType',$10::text,'requestsPerMinute',$11::int,'maxConcurrent',$12::int,'tokensPerMinute',$13::bigint)))
			ON CONFLICT(user_id,COALESCE(namespace,''),service,target_key,sandbox_name) WHERE scope='sandbox'
			DO UPDATE SET ciphertext=EXCLUDED.ciphertext,key_version=EXCLUDED.key_version,
				options=service_credentials.options || EXCLUDED.options,updated_at=now()`
		_, err := tx.Exec(ctx, query, id, actorUserID, service, sandboxName, targetKey, ciphertext, version, bURL, defModel, aType, rpm, conc, tpm, strings.TrimSpace(namespace))
		return err
	case ScopeNamespace:
		query := `INSERT INTO service_credentials(id,user_id,namespace,service,scope,sandbox_name,target_key,ciphertext,key_version,options)
			VALUES($1,NULL,$2,$3,'namespace',NULL,$4,$5,$6,jsonb_strip_nulls(jsonb_build_object('baseUrl',$7::text,'defaultModel',$8::text,'authType',$9::text,'requestsPerMinute',$10::int,'maxConcurrent',$11::int,'tokensPerMinute',$12::bigint)))
			ON CONFLICT(namespace,service,target_key) WHERE scope='namespace'
			DO UPDATE SET ciphertext=EXCLUDED.ciphertext,key_version=EXCLUDED.key_version,
				options=service_credentials.options || EXCLUDED.options,updated_at=now()`
		_, err := tx.Exec(ctx, query, id, namespace, service, targetKey, ciphertext, version, bURL, defModel, aType, rpm, conc, tpm)
		return err
	default:
		return fmt.Errorf("invalid scope %q", scope)
	}
}

// GetByIDInNamespace looks up provider credential metadata by ID if accessible to userID in namespace.
func (s *Store) GetByIDInNamespace(ctx context.Context, id, userID, namespace, sandboxName string) (Metadata, error) {
	var item Metadata
	err := s.pool.QueryRow(ctx, `SELECT id,service,target_key,scope,COALESCE(namespace,''),COALESCE(sandbox_name,''),COALESCE(options->>'baseUrl',''),COALESCE(options->>'defaultModel',''),COALESCE(options->>'authType',''),COALESCE((options->>'requestsPerMinute')::int,0),COALESCE((options->>'maxConcurrent')::int,0),COALESCE((options->>'tokensPerMinute')::bigint,0),updated_at
		FROM service_credentials
		WHERE id=$1 AND service <> $2 AND (
			(user_id=$3 AND ((scope='sandbox' AND sandbox_name=$5 AND ($4='' OR namespace=$4 OR namespace IS NULL)) OR scope='user'))
			OR ($4 <> '' AND scope='namespace' AND namespace=$4)
		)`, strings.TrimSpace(id), ServiceGitHub, userID, strings.TrimSpace(namespace), sandboxName).
		Scan(&item.ID, &item.Service, &item.Name, &item.Scope, &item.Namespace, &item.SandboxName, &item.BaseURL, &item.DefaultModel, &item.AuthType, &item.RequestsPerMinute, &item.MaxConcurrent, &item.TokensPerMinute, &item.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Metadata{}, fmt.Errorf("provider credential not found")
	}
	if err != nil {
		return Metadata{}, fmt.Errorf("get provider credential by id: %w", err)
	}
	return item, nil
}

// GetRecordByIDInNamespace decrypts a provider credential by ID if accessible to userID in namespace.
func (s *Store) GetRecordByIDInNamespace(ctx context.Context, id, userID, namespace, sandboxName string) (Record, Metadata, error) {
	var ciphertext []byte
	var version int
	var item Metadata
	err := s.pool.QueryRow(ctx, `SELECT id,service,target_key,scope,COALESCE(namespace,''),COALESCE(sandbox_name,''),ciphertext,key_version,
		COALESCE(options->>'baseUrl',''),COALESCE(options->>'defaultModel',''),COALESCE(options->>'authType',''),
		COALESCE((options->>'requestsPerMinute')::int,0),COALESCE((options->>'maxConcurrent')::int,0),COALESCE((options->>'tokensPerMinute')::bigint,0),updated_at
		FROM service_credentials
		WHERE id=$1 AND service <> $2 AND (
			(user_id=$3 AND ((scope='sandbox' AND sandbox_name=$5 AND ($4='' OR namespace=$4 OR namespace IS NULL)) OR scope='user'))
			OR ($4 <> '' AND scope='namespace' AND namespace=$4)
		)`, strings.TrimSpace(id), ServiceGitHub, userID, strings.TrimSpace(namespace), sandboxName).
		Scan(&item.ID, &item.Service, &item.Name, &item.Scope, &item.Namespace, &item.SandboxName, &ciphertext, &version,
			&item.BaseURL, &item.DefaultModel, &item.AuthType, &item.RequestsPerMinute, &item.MaxConcurrent, &item.TokensPerMinute, &item.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Record{}, Metadata{}, fmt.Errorf("provider credential is not configured")
	}
	if err != nil {
		return Record{}, Metadata{}, fmt.Errorf("resolve provider credential by id: %w", err)
	}
	plaintext, err := s.keys.Decrypt(version, ciphertext)
	if err != nil {
		return Record{}, Metadata{}, fmt.Errorf("decrypt provider credential")
	}
	return Record{
		Key:               string(plaintext),
		BaseURL:           item.BaseURL,
		DefaultModel:      item.DefaultModel,
		AuthType:          item.AuthType,
		RequestsPerMinute: item.RequestsPerMinute,
		MaxConcurrent:     item.MaxConcurrent,
		TokensPerMinute:   item.TokensPerMinute,
	}, item, nil
}

func (s *Store) GetRecordForSandbox(ctx context.Context, userID, service, sandboxName, targetKey string) (Record, error) {
	return s.GetRecordForSandboxInNamespace(ctx, userID, "", service, sandboxName, targetKey)
}

func (s *Store) GetRecordForSandboxInNamespace(ctx context.Context, userID, namespace, service, sandboxName, targetKey string) (Record, error) {
	var ciphertext []byte
	var version int
	var baseURL, defaultModel, authType *string
	var rpm, maxConcurrent *int
	var tpm *int64
	err := s.pool.QueryRow(ctx, `SELECT ciphertext,key_version,options->>'baseUrl',options->>'defaultModel',options->>'authType',
		(options->>'requestsPerMinute')::int,(options->>'maxConcurrent')::int,(options->>'tokensPerMinute')::bigint FROM service_credentials
		WHERE service=$2 AND target_key=$3 AND (
			(user_id=$1 AND ((scope='sandbox' AND sandbox_name=$4 AND ($5='' OR namespace=$5 OR namespace IS NULL)) OR scope='user'))
			OR ($5 <> '' AND scope='namespace' AND namespace=$5)
		)
		ORDER BY CASE WHEN scope='sandbox' THEN 0 WHEN scope='user' THEN 1 ELSE 2 END LIMIT 1`, userID, service, targetKey, sandboxName, strings.TrimSpace(namespace)).Scan(&ciphertext, &version, &baseURL, &defaultModel, &authType, &rpm, &maxConcurrent, &tpm)
	if err != nil {
		if err == pgx.ErrNoRows {
			return Record{}, fmt.Errorf("provider credential is not configured")
		}
		return Record{}, fmt.Errorf("resolve provider credential")
	}
	plaintext, err := s.keys.Decrypt(version, ciphertext)
	if err != nil {
		return Record{}, fmt.Errorf("decrypt provider credential")
	}
	var bURL, defModel, aType string
	if baseURL != nil {
		bURL = *baseURL
	}
	if defaultModel != nil {
		defModel = *defaultModel
	}
	if authType != nil {
		aType = *authType
	}
	var rpmVal, concVal int
	var tpmVal int64
	if rpm != nil {
		rpmVal = *rpm
	}
	if maxConcurrent != nil {
		concVal = *maxConcurrent
	}
	if tpm != nil {
		tpmVal = *tpm
	}
	return Record{
		Key:               string(plaintext),
		BaseURL:           bURL,
		DefaultModel:      defModel,
		AuthType:          aType,
		RequestsPerMinute: rpmVal,
		MaxConcurrent:     concVal,
		TokensPerMinute:   tpmVal,
	}, nil
}

func (s *Store) GetForSandbox(ctx context.Context, userID, service, sandboxName, targetKey string) (string, error) {
	rec, err := s.GetRecordForSandbox(ctx, userID, service, sandboxName, targetKey)
	if err != nil {
		return "", err
	}
	return rec.Key, nil
}

func (s *Store) HasForSandbox(ctx context.Context, userID, service, sandboxName, targetKey string) (bool, error) {
	return s.HasForSandboxInNamespace(ctx, userID, "", service, sandboxName, targetKey)
}

func (s *Store) HasForSandboxInNamespace(ctx context.Context, userID, namespace, service, sandboxName, targetKey string) (bool, error) {
	var exists bool
	err := s.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM service_credentials
		WHERE service=$2 AND target_key=$3 AND (
			(user_id=$1 AND ((scope='sandbox' AND sandbox_name=$4 AND ($5='' OR namespace=$5 OR namespace IS NULL)) OR scope='user'))
			OR ($5 <> '' AND scope='namespace' AND namespace=$5)
		))`, userID, service, targetKey, sandboxName, strings.TrimSpace(namespace)).Scan(&exists)
	if err != nil {
		return false, fmt.Errorf("check provider credential")
	}
	return exists, nil
}

func (s *Store) List(ctx context.Context, userID string) ([]Metadata, error) {
	return s.ListInNamespace(ctx, userID, "")
}

func (s *Store) ListInNamespace(ctx context.Context, userID, namespace string) ([]Metadata, error) {
	rows, err := s.pool.Query(ctx, `SELECT id,service,target_key,scope,COALESCE(namespace,''),COALESCE(sandbox_name,''),COALESCE(options->>'baseUrl',''),COALESCE(options->>'defaultModel',''),COALESCE(options->>'authType',''),COALESCE((options->>'requestsPerMinute')::int,0),COALESCE((options->>'maxConcurrent')::int,0),COALESCE((options->>'tokensPerMinute')::bigint,0),updated_at
		FROM service_credentials WHERE (user_id=$1 OR ($2 <> '' AND scope='namespace' AND namespace=$2)) AND service <> $3 ORDER BY service,target_key,scope,sandbox_name`, userID, strings.TrimSpace(namespace), ServiceGitHub)
	if err != nil {
		return nil, fmt.Errorf("list provider credentials")
	}
	defer rows.Close()
	items := make([]Metadata, 0)
	for rows.Next() {
		var item Metadata
		if err := rows.Scan(&item.ID, &item.Service, &item.Name, &item.Scope, &item.Namespace, &item.SandboxName, &item.BaseURL, &item.DefaultModel, &item.AuthType, &item.RequestsPerMinute, &item.MaxConcurrent, &item.TokensPerMinute, &item.UpdatedAt); err != nil {
			return nil, fmt.Errorf("read provider credential metadata: %w", err)
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read provider credential metadata: %w", err)
	}
	return items, nil
}

func (s *Store) Delete(ctx context.Context, userID, service, scope, sandboxName string, targetKey ...string) error {
	var key string
	if len(targetKey) > 0 {
		key = targetKey[0]
	}
	return s.delete(ctx, userID, "", service, scope, sandboxName, key, false)
}

// DeleteAudited removes a provider credential and records the successful operation atomically.
func (s *Store) DeleteAudited(ctx context.Context, userID, service, scope, sandboxName string, targetKey ...string) error {
	var key string
	if len(targetKey) > 0 {
		key = targetKey[0]
	}
	return s.delete(ctx, userID, "", service, scope, sandboxName, key, true)
}

// DeleteSandboxAudited removes a sandbox-scoped provider credential in namespace and records an audit event.
func (s *Store) DeleteSandboxAudited(ctx context.Context, userID, namespace, service, sandboxName string, targetKey ...string) error {
	var key string
	if len(targetKey) > 0 {
		key = targetKey[0]
	}
	return s.delete(ctx, userID, namespace, service, ScopeSandbox, sandboxName, key, true)
}

// DeleteNamespaceAudited removes a namespace-scoped provider credential and records the audit event under actorUserID.
func (s *Store) DeleteNamespaceAudited(ctx context.Context, actorUserID, namespace, service string, targetKey ...string) error {
	var key string
	if len(targetKey) > 0 {
		key = targetKey[0]
	}
	return s.delete(ctx, actorUserID, namespace, service, ScopeNamespace, "", key, true)
}

func (s *Store) delete(ctx context.Context, actorUserID, namespace, service, scope, sandboxName, targetKey string, audited bool) error {
	if !validService(service) || (scope != ScopeUser && scope != ScopeSandbox && scope != ScopeNamespace) ||
		(scope == ScopeUser && sandboxName != "") ||
		(scope == ScopeSandbox && sandboxName == "") ||
		(scope == ScopeNamespace && (strings.TrimSpace(namespace) == "" || sandboxName != "")) {
		return fmt.Errorf("invalid provider credential scope")
	}
	if err := ValidateCredentialName(targetKey); err != nil {
		return err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin provider credential removal")
	}
	defer func() { _ = tx.Rollback(ctx) }()
	switch scope {
	case ScopeUser:
		_, err = tx.Exec(ctx, `DELETE FROM service_credentials WHERE user_id=$1 AND service=$2 AND target_key=$3 AND scope='user'`, actorUserID, service, targetKey)
	case ScopeSandbox:
		if ns := strings.TrimSpace(namespace); ns != "" {
			_, err = tx.Exec(ctx, `DELETE FROM service_credentials WHERE user_id=$1 AND service=$2 AND target_key=$3 AND scope='sandbox' AND sandbox_name=$4 AND namespace=$5`, actorUserID, service, targetKey, sandboxName, ns)
		} else {
			_, err = tx.Exec(ctx, `DELETE FROM service_credentials WHERE user_id=$1 AND service=$2 AND target_key=$3 AND scope='sandbox' AND sandbox_name=$4`, actorUserID, service, targetKey, sandboxName)
		}
	case ScopeNamespace:
		_, err = tx.Exec(ctx, `DELETE FROM service_credentials WHERE namespace=$1 AND service=$2 AND target_key=$3 AND scope='namespace'`, strings.TrimSpace(namespace), service, targetKey)
	}
	if err != nil {
		return fmt.Errorf("remove provider credential")
	}
	if audited {
		target := service + "/" + scope
		if targetKey != "" {
			target += "/" + targetKey
		}
		if sandboxName != "" {
			target += "/" + sandboxName
		}
		if err := writeCredentialAudit(ctx, tx, actorUserID, "remove_service_credential", target); err != nil {
			return err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit provider credential removal")
	}
	return nil
}

// DeleteByIDAudited removes a provider or git credential by ID if owned by actorUserID or (for namespace scope) managed by them.
func (s *Store) DeleteByIDAudited(ctx context.Context, actorUserID, namespace, id string, canManageNamespace bool) (bool, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return false, fmt.Errorf("begin credential removal")
	}
	defer func() { _ = tx.Rollback(ctx) }()
	tag, err := tx.Exec(ctx, `DELETE FROM service_credentials
		WHERE id=$1 AND ((scope IN ('user','sandbox') AND user_id=$2) OR ($3=true AND scope='namespace' AND namespace=$4))`,
		strings.TrimSpace(id), actorUserID, canManageNamespace, strings.TrimSpace(namespace))
	if err != nil {
		return false, fmt.Errorf("remove credential by id: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return false, nil
	}
	if err := writeCredentialAudit(ctx, tx, actorUserID, "remove_service_credential", "id/"+strings.TrimSpace(id)); err != nil {
		return false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return false, fmt.Errorf("commit credential removal")
	}
	return true, nil
}

// GetMetadataByIDsInNamespace returns provider credential metadata keyed by ID for accessible credentials.
func (s *Store) GetMetadataByIDsInNamespace(ctx context.Context, ids []string, userID, namespace string) (map[string]Metadata, error) {
	cleaned := make([]string, 0, len(ids))
	seen := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		trimmed := strings.TrimSpace(id)
		if trimmed == "" {
			continue
		}
		if _, ok := seen[trimmed]; ok {
			continue
		}
		seen[trimmed] = struct{}{}
		cleaned = append(cleaned, trimmed)
	}
	result := make(map[string]Metadata, len(cleaned))
	if len(cleaned) == 0 {
		return result, nil
	}
	ns := strings.TrimSpace(namespace)
	rows, err := s.pool.Query(ctx, `SELECT id,service,target_key,scope,COALESCE(namespace,''),COALESCE(sandbox_name,''),COALESCE(options->>'baseUrl',''),COALESCE(options->>'defaultModel',''),COALESCE(options->>'authType',''),COALESCE((options->>'requestsPerMinute')::int,0),COALESCE((options->>'maxConcurrent')::int,0),COALESCE((options->>'tokensPerMinute')::bigint,0),updated_at
		FROM service_credentials
		WHERE id = ANY($1) AND service <> $2 AND (
			(user_id=$3 AND (scope='user' OR (scope='sandbox' AND ($4='' OR namespace=$4 OR namespace IS NULL))))
			OR ($4 <> '' AND scope='namespace' AND namespace=$4)
		)`, cleaned, ServiceGitHub, userID, ns)
	if err != nil {
		return nil, fmt.Errorf("list provider credentials by id: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var item Metadata
		if err := rows.Scan(&item.ID, &item.Service, &item.Name, &item.Scope, &item.Namespace, &item.SandboxName,
			&item.BaseURL, &item.DefaultModel, &item.AuthType, &item.RequestsPerMinute, &item.MaxConcurrent, &item.TokensPerMinute, &item.UpdatedAt); err != nil {
			return nil, fmt.Errorf("scan provider credential metadata: %w", err)
		}
		result[item.ID] = item
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate provider credential metadata: %w", err)
	}
	return result, nil
}

// UpdateByIDAudited updates a provider credential by ID if owned by actorUserID or (for namespace scope) managed by them.
func (s *Store) UpdateByIDAudited(ctx context.Context, actorUserID, namespace, id string, canManageNamespace bool, patch UpdatePatch) (Metadata, error) {
	trimmedID := strings.TrimSpace(id)
	if trimmedID == "" {
		return Metadata{}, ErrCredentialNotFound
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Metadata{}, fmt.Errorf("begin credential update")
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var item Metadata
	var ciphertext []byte
	var version int
	err = tx.QueryRow(ctx, `SELECT id,service,target_key,scope,COALESCE(namespace,''),COALESCE(sandbox_name,''),ciphertext,key_version,
		COALESCE(options->>'baseUrl',''),COALESCE(options->>'defaultModel',''),COALESCE(options->>'authType',''),
		COALESCE((options->>'requestsPerMinute')::int,0),COALESCE((options->>'maxConcurrent')::int,0),COALESCE((options->>'tokensPerMinute')::bigint,0),updated_at
		FROM service_credentials
		WHERE id=$1 AND service <> $2 AND ((scope IN ('user','sandbox') AND user_id=$3) OR ($4=true AND scope='namespace' AND namespace=$5))
		FOR UPDATE`,
		trimmedID, ServiceGitHub, actorUserID, canManageNamespace, strings.TrimSpace(namespace)).
		Scan(&item.ID, &item.Service, &item.Name, &item.Scope, &item.Namespace, &item.SandboxName, &ciphertext, &version,
			&item.BaseURL, &item.DefaultModel, &item.AuthType, &item.RequestsPerMinute, &item.MaxConcurrent, &item.TokensPerMinute, &item.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Metadata{}, ErrCredentialNotFound
	}
	if err != nil {
		return Metadata{}, fmt.Errorf("load credential for update: %w", err)
	}

	descriptor, registered := LookupService(item.Service)
	if !registered || descriptor.Kind != ServiceKindProvider {
		return Metadata{}, fmt.Errorf("invalid provider credential")
	}

	merged := Options{
		Name:              item.Name,
		BaseURL:           item.BaseURL,
		DefaultModel:      item.DefaultModel,
		AuthType:          item.AuthType,
		RequestsPerMinute: item.RequestsPerMinute,
		MaxConcurrent:     item.MaxConcurrent,
		TokensPerMinute:   item.TokensPerMinute,
	}
	if patch.Name != nil {
		merged.Name = strings.TrimSpace(*patch.Name)
	}
	if patch.BaseURL != nil {
		merged.BaseURL = strings.TrimSpace(*patch.BaseURL)
	}
	if patch.DefaultModel != nil {
		merged.DefaultModel = strings.TrimSpace(*patch.DefaultModel)
	}
	if patch.AuthType != nil {
		merged.AuthType = strings.TrimSpace(*patch.AuthType)
	}
	if patch.RequestsPerMinute != nil {
		if *patch.RequestsPerMinute < 0 {
			return Metadata{}, fmt.Errorf("requestsPerMinute cannot be negative")
		}
		merged.RequestsPerMinute = *patch.RequestsPerMinute
	}
	if patch.MaxConcurrent != nil {
		if *patch.MaxConcurrent < 0 {
			return Metadata{}, fmt.Errorf("maxConcurrent cannot be negative")
		}
		merged.MaxConcurrent = *patch.MaxConcurrent
	}
	if patch.TokensPerMinute != nil {
		if *patch.TokensPerMinute < 0 {
			return Metadata{}, fmt.Errorf("tokensPerMinute cannot be negative")
		}
		merged.TokensPerMinute = *patch.TokensPerMinute
	}
	if err := validateProviderOptions(descriptor, merged); err != nil {
		return Metadata{}, err
	}

	if patch.Value != nil {
		if err := validateKey(*patch.Value); err != nil {
			return Metadata{}, err
		}
		ciphertext, version, err = s.keys.Encrypt([]byte(*patch.Value))
		if err != nil {
			return Metadata{}, fmt.Errorf("encrypt provider credential: %w", err)
		}
	}

	err = tx.QueryRow(ctx, `UPDATE service_credentials
		SET target_key=$1,
			ciphertext=$2,
			key_version=$3,
			options=jsonb_strip_nulls(jsonb_build_object(
				'baseUrl',$4::text,
				'defaultModel',$5::text,
				'authType',$6::text,
				'requestsPerMinute',$7::int,
				'maxConcurrent',$8::int,
				'tokensPerMinute',$9::bigint
			)),
			updated_at=now()
		WHERE id=$10
		RETURNING updated_at`,
		merged.Name, ciphertext, version,
		nullIfEmpty(merged.BaseURL), nullIfEmpty(merged.DefaultModel), nullIfEmpty(merged.AuthType),
		nullIfZeroInt(merged.RequestsPerMinute), nullIfZeroInt(merged.MaxConcurrent), nullIfZeroInt64(merged.TokensPerMinute),
		trimmedID).Scan(&item.UpdatedAt)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return Metadata{}, ErrCredentialNameConflict
		}
		return Metadata{}, fmt.Errorf("update provider credential: %w", err)
	}

	if err := writeCredentialAudit(ctx, tx, actorUserID, "update_service_credential", "id/"+trimmedID); err != nil {
		return Metadata{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Metadata{}, fmt.Errorf("commit credential update")
	}

	item.Name = merged.Name
	item.BaseURL = merged.BaseURL
	item.DefaultModel = merged.DefaultModel
	item.AuthType = merged.AuthType
	item.RequestsPerMinute = merged.RequestsPerMinute
	item.MaxConcurrent = merged.MaxConcurrent
	item.TokensPerMinute = merged.TokensPerMinute
	return item, nil
}

func validService(service string) bool {
	return IsProviderService(service)
}

func randomCredentialID() (string, error) {
	data := make([]byte, 16)
	if _, err := rand.Read(data); err != nil {
		return "", fmt.Errorf("generate credential ID: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(data), nil
}

func validateKey(value string) error {
	if strings.TrimSpace(value) != value || len(value) == 0 || len(value) > MaxCredentialLen || strings.IndexFunc(value, unicode.IsControl) >= 0 {
		return fmt.Errorf("invalid provider credential")
	}
	return nil
}

func nullIfEmpty(s string) *string {
	trimmed := strings.TrimSpace(s)
	if trimmed == "" {
		return nil
	}
	return &trimmed
}

func nullIfZeroInt(n int) *int {
	if n <= 0 {
		return nil
	}
	return &n
}

func nullIfZeroInt64(n int64) *int64 {
	if n <= 0 {
		return nil
	}
	return &n
}

// ValidateBaseURL checks that custom base URLs are valid absolute HTTPS URLs with valid FQDNs.
func ValidateBaseURL(rawURL string) error {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return nil
	}
	u, err := url.ParseRequestURI(rawURL)
	if err != nil {
		return fmt.Errorf("invalid provider URL: %w", err)
	}
	if u.Scheme != "https" {
		// Allow plain http only for localhost/127.0.0.1 in testing/dev environments
		if u.Scheme != "http" || (u.Hostname() != "localhost" && u.Hostname() != "127.0.0.1") {
			return fmt.Errorf("provider URL must use HTTPS scheme")
		}
	}
	host := u.Hostname()
	if host == "" {
		return fmt.Errorf("provider URL must include a valid host")
	}
	if ip := net.ParseIP(host); ip != nil {
		if !ip.IsLoopback() {
			return fmt.Errorf("provider URL host must be an FQDN, not a raw IP literal")
		}
	}
	if port := u.Port(); port != "" && port != "443" {
		if u.Hostname() != "localhost" && u.Hostname() != "127.0.0.1" {
			return fmt.Errorf("provider URL port %s is not permitted; egress proxy only permits standard HTTPS port 443", port)
		}
	}
	hostLower := strings.ToLower(host)
	blockedSuffixes := []string{".cluster.local", ".svc", ".internal", ".local", ".onion", ".test", ".example", ".invalid"}
	for _, suffix := range blockedSuffixes {
		if strings.HasSuffix(hostLower, suffix) {
			return fmt.Errorf("provider URL host %q is not permitted", host)
		}
	}
	return nil
}

var credentialNameRegex = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,62}$`)

// ValidateCredentialName validates an optional named credential key.
func ValidateCredentialName(name string) error {
	if name == "" {
		return fmt.Errorf("credential name is required")
	}
	if strings.TrimSpace(name) != name || strings.Contains(name, "..") || !credentialNameRegex.MatchString(name) {
		return fmt.Errorf("invalid credential name %q", name)
	}
	return nil
}

var modelNameRegex = regexp.MustCompile(`^[a-zA-Z0-9_\-\.:/]{1,128}$`)

// ValidateModelName validates model identifiers according to DEC-040.
func ValidateModelName(model string) error {
	model = strings.TrimSpace(model)
	if model == "" {
		return nil
	}
	if strings.HasPrefix(model, "-") {
		return fmt.Errorf("model identifier cannot start with a dash: %q", model)
	}
	if !modelNameRegex.MatchString(model) || strings.Contains(model, "..") || strings.HasPrefix(model, "/") || strings.HasSuffix(model, "/") {
		return fmt.Errorf("invalid model identifier %q", model)
	}
	return nil
}
