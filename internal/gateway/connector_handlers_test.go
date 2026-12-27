package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/hoangndst/buddy-sandboxes/internal/connectors"
	"github.com/hoangndst/buddy-sandboxes/internal/identity"
	"github.com/hoangndst/buddy-sandboxes/internal/store"
)

type memConnectorCred struct {
	meta   ConnectorCredentialRecord
	secret string
}

type memConnectorStore struct {
	mu         sync.Mutex
	creds      map[string]*memConnectorCred
	connectors map[string]*ConnectorRecord
	bindings   map[string]*ConnectorBindingRecord
	audits     []ConnectorAuditEventRecord
}

func newMemConnectorStore() *memConnectorStore {
	return &memConnectorStore{
		creds:      make(map[string]*memConnectorCred),
		connectors: make(map[string]*ConnectorRecord),
		bindings:   make(map[string]*ConnectorBindingRecord),
	}
}

func (m *memConnectorStore) CreateConnectorCredential(_ context.Context, in CreateConnectorCredentialInput) (*ConnectorCredentialRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, c := range m.creds {
		if c.meta.Namespace == in.Namespace && c.meta.Name == in.Name {
			return nil, store.ErrConflict
		}
	}
	now := time.Now().UTC()
	rec := ConnectorCredentialRecord{
		ID:         in.ID,
		Namespace:  in.Namespace,
		Name:       in.Name,
		AuthType:   in.AuthType,
		HeaderName: in.HeaderName,
		QueryParam: in.QueryParam,
		Username:   in.Username,
		KeyVersion: 1,
		CreatedBy:  in.ActorUserID,
		UpdatedBy:  in.ActorUserID,
		CreatedAt:  now,
		UpdatedAt:  now,
	}
	m.creds[rec.ID] = &memConnectorCred{meta: rec, secret: in.Value}
	cp := rec
	return &cp, nil
}

func (m *memConnectorStore) ListConnectorCredentials(_ context.Context, namespace string) ([]ConnectorCredentialRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]ConnectorCredentialRecord, 0)
	for _, c := range m.creds {
		if c.meta.Namespace == namespace {
			out = append(out, c.meta)
		}
	}
	return out, nil
}

func (m *memConnectorStore) UpdateConnectorCredential(_ context.Context, namespace, id string, in UpdateConnectorCredentialInput) (*ConnectorCredentialRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, ok := m.creds[id]
	if !ok || c.meta.Namespace != namespace {
		return nil, store.ErrNotFound
	}
	if in.Name != nil {
		for otherID, other := range m.creds {
			if otherID != id && other.meta.Namespace == namespace && other.meta.Name == *in.Name {
				return nil, store.ErrConflict
			}
		}
		c.meta.Name = *in.Name
	}
	if in.AuthType != nil {
		c.meta.AuthType = *in.AuthType
	}
	if in.HeaderName != nil {
		c.meta.HeaderName = *in.HeaderName
	}
	if in.QueryParam != nil {
		c.meta.QueryParam = *in.QueryParam
	}
	if in.Username != nil {
		c.meta.Username = *in.Username
	}
	if in.Value != nil {
		c.secret = *in.Value
		c.meta.KeyVersion++
	}
	c.meta.UpdatedBy = in.ActorUserID
	c.meta.UpdatedAt = time.Now().UTC()
	cp := c.meta
	return &cp, nil
}

func (m *memConnectorStore) DeleteConnectorCredential(_ context.Context, namespace, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, ok := m.creds[id]
	if !ok || c.meta.Namespace != namespace {
		return store.ErrNotFound
	}
	for _, conn := range m.connectors {
		if conn.Namespace == namespace && conn.CredentialID == id {
			return store.ErrConflict
		}
	}
	delete(m.creds, id)
	return nil
}

func (m *memConnectorStore) CreateConnector(_ context.Context, in CreateConnectorInput) (*ConnectorRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, conn := range m.connectors {
		if conn.Namespace == in.Namespace && conn.Slug == in.Slug {
			return nil, store.ErrConflict
		}
	}
	if in.CredentialID != "" {
		cred, ok := m.creds[in.CredentialID]
		if !ok || cred.meta.Namespace != in.Namespace {
			return nil, store.ErrNotFound
		}
	}
	now := time.Now().UTC()
	rec := ConnectorRecord{
		ID:           in.ID,
		Namespace:    in.Namespace,
		Slug:         in.Slug,
		DisplayName:  in.DisplayName,
		Description:  in.Description,
		IconKey:      in.IconKey,
		IconURL:      in.IconURL,
		UpstreamURL:  in.UpstreamURL,
		CredentialID: in.CredentialID,
		CatalogSlug:  in.CatalogSlug,
		Kind:         in.Kind,
		Rules:        cloneConnectorRules(in.Rules),
		AllowedTools: cloneConnectorToolRules(in.AllowedTools),
		Enabled:      in.Enabled,
		RateLimitRPS: in.RateLimitRPS,
		CreatedBy:    in.ActorUserID,
		UpdatedBy:    in.ActorUserID,
		CreatedAt:    now,
		UpdatedAt:    now,
	}
	m.connectors[rec.ID] = &rec
	cp := rec
	return &cp, nil
}

func (m *memConnectorStore) ListConnectors(_ context.Context, namespace string) ([]ConnectorRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]ConnectorRecord, 0)
	for _, conn := range m.connectors {
		if conn.Namespace == namespace {
			out = append(out, *conn)
		}
	}
	return out, nil
}

func (m *memConnectorStore) GetConnectorBySlug(_ context.Context, namespace, slug string) (*ConnectorRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, conn := range m.connectors {
		if conn.Namespace == namespace && conn.Slug == slug {
			cp := *conn
			return &cp, nil
		}
	}
	return nil, store.ErrNotFound
}

func (m *memConnectorStore) UpdateConnector(_ context.Context, namespace, slug string, in UpdateConnectorInput) (*ConnectorRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var target *ConnectorRecord
	for _, conn := range m.connectors {
		if conn.Namespace == namespace && conn.Slug == slug {
			target = conn
			break
		}
	}
	if target == nil {
		return nil, store.ErrNotFound
	}
	if in.DisplayName != nil {
		target.DisplayName = *in.DisplayName
	}
	if in.Description != nil {
		target.Description = *in.Description
	}
	if in.IconKey != nil {
		target.IconKey = *in.IconKey
	}
	if in.IconURL != nil {
		target.IconURL = *in.IconURL
	}
	if in.UpstreamURL != nil {
		target.UpstreamURL = *in.UpstreamURL
	}
	if in.CredentialID != nil {
		cred, ok := m.creds[*in.CredentialID]
		if !ok || cred.meta.Namespace != namespace {
			return nil, store.ErrNotFound
		}
		target.CredentialID = *in.CredentialID
	}
	if in.Kind != nil {
		target.Kind = *in.Kind
	}
	if in.Rules != nil {
		target.Rules = cloneConnectorRules(*in.Rules)
	}
	if in.AllowedTools != nil {
		target.AllowedTools = cloneConnectorToolRules(*in.AllowedTools)
	}
	if in.Enabled != nil {
		target.Enabled = *in.Enabled
	}
	if in.RateLimitRPS != nil {
		target.RateLimitRPS = in.RateLimitRPS
	}
	target.UpdatedBy = in.ActorUserID
	target.UpdatedAt = time.Now().UTC()
	cp := *target
	return &cp, nil
}

func (m *memConnectorStore) DeleteConnector(_ context.Context, namespace, slug string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, conn := range m.connectors {
		if conn.Namespace == namespace && conn.Slug == slug {
			delete(m.connectors, id)
			for bid, b := range m.bindings {
				if b.Namespace == namespace && b.ConnectorID == id {
					delete(m.bindings, bid)
				}
			}
			return nil
		}
	}
	return store.ErrNotFound
}

func (m *memConnectorStore) CreateConnectorBinding(_ context.Context, in CreateConnectorBindingInput) (*ConnectorBindingRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var conn *ConnectorRecord
	for _, c := range m.connectors {
		if c.Namespace != in.Namespace {
			continue
		}
		if (in.ConnectorID != "" && c.ID == in.ConnectorID) || (in.ConnectorSlug != "" && c.Slug == in.ConnectorSlug) {
			conn = c
			break
		}
	}
	if conn == nil {
		return nil, store.ErrNotFound
	}
	rec := ConnectorBindingRecord{
		ID:            in.ID,
		Namespace:     in.Namespace,
		ConnectorID:   conn.ID,
		ConnectorSlug: conn.Slug,
		TargetType:    in.TargetType,
		TargetID:      in.TargetID,
		Rules:         cloneConnectorRules(in.Rules),
		AllowedTools:  cloneConnectorToolRules(in.AllowedTools),
		CreatedBy:     in.ActorUserID,
		CreatedAt:     time.Now().UTC(),
	}
	m.bindings[rec.ID] = &rec
	cp := rec
	return &cp, nil
}

func (m *memConnectorStore) ListConnectorBindings(_ context.Context, namespace string, filter ConnectorBindingFilter) ([]ConnectorBindingRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]ConnectorBindingRecord, 0)
	for _, b := range m.bindings {
		if b.Namespace != namespace {
			continue
		}
		if filter.TargetType != "" && b.TargetType != filter.TargetType {
			continue
		}
		if filter.TargetID != "" && b.TargetID != filter.TargetID {
			continue
		}
		out = append(out, *b)
	}
	return out, nil
}

func (m *memConnectorStore) DeleteConnectorBinding(_ context.Context, namespace, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	b, ok := m.bindings[id]
	if !ok || b.Namespace != namespace {
		return store.ErrNotFound
	}
	delete(m.bindings, id)
	return nil
}

func (m *memConnectorStore) ListConnectorAuditEvents(_ context.Context, namespace string, filter ConnectorAuditFilter) ([]ConnectorAuditEventRecord, string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	filtered := make([]ConnectorAuditEventRecord, 0, len(m.audits))
	for _, e := range m.audits {
		if e.Namespace != namespace {
			continue
		}
		if filter.Slug != "" && e.ConnectorSlug != filter.Slug {
			continue
		}
		if filter.TaskID != "" && e.TaskID != filter.TaskID {
			continue
		}
		if filter.Decision != "" && e.Decision != filter.Decision {
			continue
		}
		if filter.Cursor != "" {
			cursorTS, cursorID, err := connectors.DecodeAuditCursor(filter.Cursor)
			if err != nil {
				return nil, "", err
			}
			id, err := strconv.ParseInt(e.ID, 10, 64)
			if err != nil {
				return nil, "", err
			}
			if e.CreatedAt.After(cursorTS) || (e.CreatedAt.Equal(cursorTS) && id >= cursorID) {
				continue
			}
		}
		filtered = append(filtered, e)
	}
	sort.Slice(filtered, func(i, j int) bool {
		if filtered[i].CreatedAt.Equal(filtered[j].CreatedAt) {
			return filtered[i].ID > filtered[j].ID
		}
		return filtered[i].CreatedAt.After(filtered[j].CreatedAt)
	})
	var nextCursor string
	if filter.Limit > 0 && len(filtered) > filter.Limit {
		last := filtered[filter.Limit-1]
		if id, err := strconv.ParseInt(last.ID, 10, 64); err == nil {
			nextCursor = connectors.EncodeAuditCursor(last.CreatedAt, id)
		}
		filtered = filtered[:filter.Limit]
	}
	return filtered, nextCursor, nil
}

func newConnectorTestRouter(s connectorStore) chi.Router {
	h := NewConnectorHandlers(s)
	r := chi.NewRouter()
	r.Mount("/api/v1/connector-credentials", h.CredentialRouter())
	r.Mount("/api/v1/connectors", h.ConnectorRouter())
	r.Mount("/api/v1/connector-bindings", h.BindingRouter())
	r.Mount("/api/v1/connector-audit-events", h.AuditEventRouter())
	return r
}

func doConnectorReq(router http.Handler, method, target string, body any, ns, nsRole, userID string) *httptest.ResponseRecorder {
	var buf bytes.Buffer
	if body != nil {
		_ = json.NewEncoder(&buf).Encode(body)
	}
	req := httptest.NewRequest(method, target, &buf)
	req.Header.Set("Content-Type", "application/json")
	ctx := WithPrincipal(req.Context(), identity.Principal{
		ID:        userID,
		Namespace: ns,
		Role:      identity.RoleUser,
	})
	ctx = WithTenantNamespace(ctx, ns)
	ctx = WithNamespaceRole(ctx, nsRole)
	req = req.WithContext(ctx)
	rr := httptest.NewRecorder()
	router.ServeHTTP(rr, req)
	return rr
}

func mustDecodeConnectorJSON[T any](t *testing.T, rr *httptest.ResponseRecorder) T {
	t.Helper()
	var out T
	if err := json.Unmarshal(rr.Body.Bytes(), &out); err != nil {
		t.Fatalf("unmarshal response: %v (body=%s)", err, rr.Body.String())
	}
	return out
}

func TestConnectorCRUDLifecycleAndSecretRedaction(t *testing.T) {
	const (
		initialSecret = "super-secret-token-value-1"
		rotatedSecret = "rotated-secret-value-2"
		ns            = "buddy-team"
	)
	ms := newMemConnectorStore()
	router := newConnectorTestRouter(ms)

	// Create credential
	rr := doConnectorReq(router, http.MethodPost, "/api/v1/connector-credentials", map[string]any{
		"name":     "github-token",
		"authType": "bearer",
		"value":    initialSecret,
	}, ns, identity.NamespaceRoleAdmin, "user-admin")
	if rr.Code != http.StatusCreated {
		t.Fatalf("create credential status=%d body=%s", rr.Code, rr.Body.String())
	}
	if strings.Contains(rr.Body.String(), initialSecret) {
		t.Fatal("create credential response leaked raw secret")
	}
	cred := mustDecodeConnectorJSON[ConnectorCredentialResponse](t, rr)
	if cred.KeyVersion != 1 {
		t.Fatalf("keyVersion=%d, want 1", cred.KeyVersion)
	}

	// List credentials must never expose secret
	rr = doConnectorReq(router, http.MethodGet, "/api/v1/connector-credentials", nil, ns, identity.NamespaceRoleMember, "user-member")
	if rr.Code != http.StatusOK {
		t.Fatalf("list credentials status=%d body=%s", rr.Code, rr.Body.String())
	}
	if strings.Contains(rr.Body.String(), initialSecret) {
		t.Fatal("list credentials response leaked raw secret")
	}

	// Rotate credential secret
	rr = doConnectorReq(router, http.MethodPatch, "/api/v1/connector-credentials/"+cred.ID, map[string]any{
		"value": rotatedSecret,
	}, ns, identity.NamespaceRoleOwner, "user-owner")
	if rr.Code != http.StatusOK {
		t.Fatalf("rotate credential status=%d body=%s", rr.Code, rr.Body.String())
	}
	if strings.Contains(rr.Body.String(), rotatedSecret) || strings.Contains(rr.Body.String(), initialSecret) {
		t.Fatal("rotate credential response leaked raw secret")
	}
	rotated := mustDecodeConnectorJSON[ConnectorCredentialResponse](t, rr)
	if rotated.KeyVersion != 2 {
		t.Fatalf("rotated keyVersion=%d, want 2", rotated.KeyVersion)
	}
	ms.mu.Lock()
	storedSecret := ms.creds[cred.ID].secret
	ms.mu.Unlock()
	if storedSecret != rotatedSecret {
		t.Fatalf("stored secret did not rotate immediately")
	}

	// Create connector referencing credential
	rr = doConnectorReq(router, http.MethodPost, "/api/v1/connectors", map[string]any{
		"slug":         "github-api",
		"displayName":  "GitHub API",
		"upstreamUrl":  "https://api.github.com",
		"credentialId": cred.ID,
		"rules": []map[string]any{
			{"methods": []string{"get"}, "pathPattern": "/repos/**", "effect": "allow"},
			{"methods": []string{"DELETE"}, "pathPattern": "/repos/*/issues/**", "effect": "deny"},
		},
	}, ns, identity.NamespaceRoleAdmin, "user-admin")
	if rr.Code != http.StatusCreated {
		t.Fatalf("create connector status=%d body=%s", rr.Code, rr.Body.String())
	}
	conn := mustDecodeConnectorJSON[ConnectorResponse](t, rr)
	if !conn.Enabled {
		t.Fatal("expected connector enabled by default")
	}

	// Deleting in-use credential must return 409 Conflict
	rr = doConnectorReq(router, http.MethodDelete, "/api/v1/connector-credentials/"+cred.ID, nil, ns, identity.NamespaceRoleAdmin, "user-admin")
	if rr.Code != http.StatusConflict {
		t.Fatalf("delete in-use credential status=%d, want 409 body=%s", rr.Code, rr.Body.String())
	}

	// Immediate disable via PATCH
	rr = doConnectorReq(router, http.MethodPatch, "/api/v1/connectors/github-api", map[string]any{
		"enabled": false,
	}, ns, identity.NamespaceRoleAdmin, "user-admin")
	if rr.Code != http.StatusOK {
		t.Fatalf("disable connector status=%d body=%s", rr.Code, rr.Body.String())
	}
	rr = doConnectorReq(router, http.MethodGet, "/api/v1/connectors/github-api", nil, ns, identity.NamespaceRoleMember, "user-member")
	if rr.Code != http.StatusOK {
		t.Fatalf("get connector status=%d body=%s", rr.Code, rr.Body.String())
	}
	conn = mustDecodeConnectorJSON[ConnectorResponse](t, rr)
	if conn.Enabled {
		t.Fatal("expected connector to be immediately disabled")
	}

	// Cross-tenant isolation: another namespace cannot view this connector.
	rr = doConnectorReq(router, http.MethodGet, "/api/v1/connectors/github-api", nil, "other-ns", identity.NamespaceRoleAdmin, "user-other")
	if rr.Code != http.StatusNotFound {
		t.Fatalf("cross-tenant get connector status=%d, want 404", rr.Code)
	}

	// Create and filter bindings
	rr = doConnectorReq(router, http.MethodPost, "/api/v1/connector-bindings", map[string]any{
		"connectorSlug": "github-api",
		"targetType":    "agent",
		"targetId":      "agent-1",
		"rules": []map[string]any{
			{"methods": []string{"GET"}, "pathPattern": "/repos/org/**", "effect": "allow"},
		},
	}, ns, identity.NamespaceRoleAdmin, "user-admin")
	if rr.Code != http.StatusCreated {
		t.Fatalf("create binding status=%d body=%s", rr.Code, rr.Body.String())
	}
	binding := mustDecodeConnectorJSON[ConnectorBindingResponse](t, rr)

	rr = doConnectorReq(router, http.MethodGet, "/api/v1/connector-bindings?targetType=agent&targetId=agent-1", nil, ns, identity.NamespaceRoleMember, "user-member")
	if rr.Code != http.StatusOK {
		t.Fatalf("list bindings status=%d body=%s", rr.Code, rr.Body.String())
	}
	bindingList := mustDecodeConnectorJSON[ListConnectorBindingsResponse](t, rr)
	if len(bindingList.Bindings) != 1 || bindingList.Bindings[0].ID != binding.ID {
		t.Fatalf("unexpected bindings list: %+v", bindingList.Bindings)
	}

	// Delete binding, then connector, then credential succeeds
	if rr = doConnectorReq(router, http.MethodDelete, "/api/v1/connector-bindings/"+binding.ID, nil, ns, identity.NamespaceRoleAdmin, "user-admin"); rr.Code != http.StatusNoContent {
		t.Fatalf("delete binding status=%d", rr.Code)
	}
	if rr = doConnectorReq(router, http.MethodDelete, "/api/v1/connectors/github-api", nil, ns, identity.NamespaceRoleAdmin, "user-admin"); rr.Code != http.StatusNoContent {
		t.Fatalf("delete connector status=%d", rr.Code)
	}
	if rr = doConnectorReq(router, http.MethodDelete, "/api/v1/connector-credentials/"+cred.ID, nil, ns, identity.NamespaceRoleAdmin, "user-admin"); rr.Code != http.StatusNoContent {
		t.Fatalf("delete unused credential status=%d, want 204", rr.Code)
	}
}

func TestConnectorEnumAlignment(t *testing.T) {
	const ns = "buddy-team"
	ms := newMemConnectorStore()
	router := newConnectorTestRouter(ms)

	rr := doConnectorReq(router, http.MethodPost, "/api/v1/connector-credentials", map[string]any{
		"name":       "query-cred",
		"authType":   "query",
		"queryParam": "api_key",
		"value":      "q-secret",
	}, ns, identity.NamespaceRoleAdmin, "user-admin")
	if rr.Code != http.StatusCreated {
		t.Fatalf("create query credential status=%d body=%s", rr.Code, rr.Body.String())
	}
	if strings.Contains(rr.Body.String(), "q-secret") {
		t.Fatal("query credential leaked secret")
	}
	qCred := mustDecodeConnectorJSON[ConnectorCredentialResponse](t, rr)
	if qCred.QueryParam != "api_key" {
		t.Fatalf("queryParam=%q, want api_key", qCred.QueryParam)
	}

	rr = doConnectorReq(router, http.MethodPost, "/api/v1/connector-credentials", map[string]any{
		"name":     "basic-cred",
		"authType": "basic",
		"username": "svc-user",
		"value":    "b-secret",
	}, ns, identity.NamespaceRoleAdmin, "user-admin")
	if rr.Code != http.StatusCreated {
		t.Fatalf("create basic credential status=%d body=%s", rr.Code, rr.Body.String())
	}
	if strings.Contains(rr.Body.String(), "b-secret") {
		t.Fatal("basic credential leaked secret")
	}
	bCred := mustDecodeConnectorJSON[ConnectorCredentialResponse](t, rr)
	if bCred.Username != "svc-user" {
		t.Fatalf("username=%q, want svc-user", bCred.Username)
	}

	rr = doConnectorReq(router, http.MethodPost, "/api/v1/connectors", map[string]any{
		"slug":         "sandbox-api",
		"upstreamUrl":  "https://api.example.com",
		"credentialId": qCred.ID,
		"rules":        []map[string]any{{"methods": []string{"GET"}, "pathPattern": "/v1/**", "effect": "allow"}},
	}, ns, identity.NamespaceRoleAdmin, "user-admin")
	if rr.Code != http.StatusCreated {
		t.Fatalf("create connector status=%d body=%s", rr.Code, rr.Body.String())
	}

	rr = doConnectorReq(router, http.MethodPost, "/api/v1/connector-bindings", map[string]any{
		"connectorSlug": "sandbox-api",
		"targetType":    "sandbox",
		"targetId":      "sbx-1",
	}, ns, identity.NamespaceRoleAdmin, "user-admin")
	if rr.Code != http.StatusCreated {
		t.Fatalf("create sandbox binding status=%d body=%s", rr.Code, rr.Body.String())
	}
	sbxBinding := mustDecodeConnectorJSON[ConnectorBindingResponse](t, rr)
	if sbxBinding.TargetType != "sandbox" {
		t.Fatalf("targetType=%q, want sandbox", sbxBinding.TargetType)
	}

	// path_token credential and Telegram connector
	rr = doConnectorReq(router, http.MethodPost, "/api/v1/connector-credentials", map[string]any{
		"name":     "telegram-cred",
		"authType": "path_token",
		"value":    "123456:tg-secret-token",
	}, ns, identity.NamespaceRoleAdmin, "user-admin")
	if rr.Code != http.StatusCreated {
		t.Fatalf("create path_token credential status=%d body=%s", rr.Code, rr.Body.String())
	}
	if strings.Contains(rr.Body.String(), "123456:tg-secret-token") {
		t.Fatal("path_token credential leaked secret")
	}
	tgCred := mustDecodeConnectorJSON[ConnectorCredentialResponse](t, rr)
	if tgCred.AuthType != "path_token" {
		t.Fatalf("authType=%q, want path_token", tgCred.AuthType)
	}

	rr = doConnectorReq(router, http.MethodPost, "/api/v1/connectors", map[string]any{
		"slug":         "telegram",
		"upstreamUrl":  "https://api.telegram.org/bot{token}",
		"credentialId": tgCred.ID,
		"rules":        []map[string]any{{"methods": []string{"POST"}, "pathPattern": "/sendMessage", "effect": "allow"}},
	}, ns, identity.NamespaceRoleAdmin, "user-admin")
	if rr.Code != http.StatusCreated {
		t.Fatalf("create telegram connector status=%d body=%s", rr.Code, rr.Body.String())
	}

	// Reject update to unknown authType
	badAuth := "api_key"
	rr = doConnectorReq(router, http.MethodPatch, "/api/v1/connector-credentials/"+tgCred.ID, map[string]any{
		"authType": badAuth,
	}, ns, identity.NamespaceRoleAdmin, "user-admin")
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("patch invalid authType status=%d, want 400", rr.Code)
	}

	// Reject duplicate or host {token} placeholder in upstreamUrl
	rr = doConnectorReq(router, http.MethodPost, "/api/v1/connectors", map[string]any{
		"slug":         "tg-dup",
		"upstreamUrl":  "https://api.telegram.org/bot{token}/{token}",
		"credentialId": tgCred.ID,
	}, ns, identity.NamespaceRoleAdmin, "user-admin")
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("duplicate {token} status=%d, want 400", rr.Code)
	}
	rr = doConnectorReq(router, http.MethodPost, "/api/v1/connectors", map[string]any{
		"slug":         "tg-host",
		"upstreamUrl":  "https://{token}.api.telegram.org/bot",
		"credentialId": tgCred.ID,
	}, ns, identity.NamespaceRoleAdmin, "user-admin")
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("host {token} status=%d, want 400", rr.Code)
	}
}

func TestConnectorRBACMemberDeniedMutationsAllowedReads(t *testing.T) {
	ms := newMemConnectorStore()
	router := newConnectorTestRouter(ms)
	const ns = "buddy-team"

	mutations := []struct {
		method string
		path   string
		body   any
	}{
		{http.MethodPost, "/api/v1/connector-credentials", map[string]any{"name": "c1", "authType": "bearer", "value": "tok"}},
		{http.MethodPatch, "/api/v1/connector-credentials/ccred_1", map[string]any{"name": "c2"}},
		{http.MethodDelete, "/api/v1/connector-credentials/ccred_1", nil},
		{http.MethodPost, "/api/v1/connectors", map[string]any{"slug": "gh", "upstreamUrl": "https://api.github.com", "credentialId": "ccred_1"}},
		{http.MethodPatch, "/api/v1/connectors/gh", map[string]any{"enabled": false}},
		{http.MethodDelete, "/api/v1/connectors/gh", nil},
		{http.MethodPost, "/api/v1/connector-bindings", map[string]any{"connectorSlug": "gh", "targetType": "task", "targetId": "t1"}},
		{http.MethodDelete, "/api/v1/connector-bindings/cbind_1", nil},
	}
	for _, tc := range mutations {
		rr := doConnectorReq(router, tc.method, tc.path, tc.body, ns, identity.NamespaceRoleMember, "user-member")
		if rr.Code != http.StatusForbidden {
			t.Errorf("member %s %s status=%d, want 403", tc.method, tc.path, rr.Code)
		}
	}

	reads := []string{
		"/api/v1/connector-credentials",
		"/api/v1/connectors",
		"/api/v1/connector-bindings",
		"/api/v1/connector-audit-events",
	}
	for _, path := range reads {
		rr := doConnectorReq(router, http.MethodGet, path, nil, ns, identity.NamespaceRoleMember, "user-member")
		if rr.Code != http.StatusOK {
			t.Errorf("member GET %s status=%d, want 200", path, rr.Code)
		}
	}
}

func TestConnectorValidationErrors(t *testing.T) {
	ms := newMemConnectorStore()
	router := newConnectorTestRouter(ms)
	const ns = "buddy-team"

	badRequests := []struct {
		name   string
		method string
		path   string
		body   any
	}{
		{"cred missing name", http.MethodPost, "/api/v1/connector-credentials", map[string]any{"authType": "bearer", "value": "tok"}},
		{"cred bad authType", http.MethodPost, "/api/v1/connector-credentials", map[string]any{"name": "c", "authType": "api_key", "value": "tok"}},
		{"cred forbidden header", http.MethodPost, "/api/v1/connector-credentials", map[string]any{"name": "c", "authType": "header", "headerName": "Host", "value": "tok"}},
		{"cred header missing headerName", http.MethodPost, "/api/v1/connector-credentials", map[string]any{"name": "c", "authType": "header", "value": "tok"}},
		{"cred query missing queryParam", http.MethodPost, "/api/v1/connector-credentials", map[string]any{"name": "c", "authType": "query", "value": "tok"}},
		{"cred basic missing username", http.MethodPost, "/api/v1/connector-credentials", map[string]any{"name": "c", "authType": "basic", "value": "tok"}},
		{"conn bad slug", http.MethodPost, "/api/v1/connectors", map[string]any{"slug": "Bad_Slug", "upstreamUrl": "https://api.github.com", "credentialId": "ccred_1"}},
		{"conn http url", http.MethodPost, "/api/v1/connectors", map[string]any{"slug": "gh", "upstreamUrl": "http://api.github.com", "credentialId": "ccred_1"}},
		{"conn non-443 port", http.MethodPost, "/api/v1/connectors", map[string]any{"slug": "gh", "upstreamUrl": "https://api.github.com:8443", "credentialId": "ccred_1"}},
		{"conn raw ip", http.MethodPost, "/api/v1/connectors", map[string]any{"slug": "gh", "upstreamUrl": "https://127.0.0.1", "credentialId": "ccred_1"}},
		{"conn internal suffix", http.MethodPost, "/api/v1/connectors", map[string]any{"slug": "gh", "upstreamUrl": "https://svc.cluster.local", "credentialId": "ccred_1"}},
		{"conn path traversal rule", http.MethodPost, "/api/v1/connectors", map[string]any{"slug": "gh", "upstreamUrl": "https://api.github.com", "credentialId": "ccred_1", "rules": []map[string]any{{"methods": []string{"GET"}, "pathPattern": "/repos/../secret", "effect": "allow"}}}},
		{"conn invalid rule effect", http.MethodPost, "/api/v1/connectors", map[string]any{"slug": "gh", "upstreamUrl": "https://api.github.com", "credentialId": "ccred_1", "rules": []map[string]any{{"methods": []string{"GET"}, "pathPattern": "/repos/**", "effect": "permit"}}}},
		{"binding bad targetType namespace", http.MethodPost, "/api/v1/connector-bindings", map[string]any{"connectorSlug": "gh", "targetType": "namespace", "targetId": "ns1"}},
		{"binding bad targetType schedule", http.MethodPost, "/api/v1/connector-bindings", map[string]any{"connectorSlug": "gh", "targetType": "schedule", "targetId": "s1"}},
		{"binding missing connector", http.MethodPost, "/api/v1/connector-bindings", map[string]any{"targetType": "task", "targetId": "t1"}},
		{"bindings filter bad targetType", http.MethodGet, "/api/v1/connector-bindings?targetType=unknown", nil},
		{"audit bad limit", http.MethodGet, "/api/v1/connector-audit-events?limit=201", nil},
		{"audit bad cursor", http.MethodGet, "/api/v1/connector-audit-events?cursor=not-valid", nil},
		{"audit bad slug", http.MethodGet, "/api/v1/connector-audit-events?slug=INVALID!", nil},
	}
	for _, tc := range badRequests {
		t.Run(tc.name, func(t *testing.T) {
			rr := doConnectorReq(router, tc.method, tc.path, tc.body, ns, identity.NamespaceRoleAdmin, "user-admin")
			if rr.Code != http.StatusBadRequest {
				t.Fatalf("%s: status=%d, want 400 body=%s", tc.name, rr.Code, rr.Body.String())
			}
		})
	}
}

func TestConnectorAuditEventsPaginationAndServerRoutes(t *testing.T) {
	ms := newMemConnectorStore()
	base := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	ms.audits = []ConnectorAuditEventRecord{
		{ID: "1", Namespace: "buddy-team", ConnectorSlug: "github-api", TaskID: "t1", Method: "GET", Path: "/repos/a", Decision: "allow", StatusCode: 200, CreatedAt: base.Add(1 * time.Second)},
		{ID: "2", Namespace: "buddy-team", ConnectorSlug: "github-api", TaskID: "t1", Method: "POST", Path: "/repos/b", Decision: "deny", StatusCode: 403, CreatedAt: base.Add(2 * time.Second)},
		{ID: "3", Namespace: "buddy-team", ConnectorSlug: "github-api", TaskID: "t1", Method: "GET", Path: "/repos/c", Decision: "allow", StatusCode: 200, CreatedAt: base.Add(3 * time.Second)},
		{ID: "4", Namespace: "other-ns", ConnectorSlug: "github-api", TaskID: "t1", Method: "GET", Path: "/repos/d", Decision: "allow", StatusCode: 200, CreatedAt: base.Add(4 * time.Second)},
	}

	router := newConnectorTestRouter(ms)
	rr := doConnectorReq(router, http.MethodGet, "/api/v1/connector-audit-events?slug=github-api&taskId=t1&limit=2", nil, "buddy-team", identity.NamespaceRoleMember, "user-member")
	if rr.Code != http.StatusOK {
		t.Fatalf("page 1 status=%d body=%s", rr.Code, rr.Body.String())
	}
	var page1 ListConnectorAuditEventsResponse
	if err := json.Unmarshal(rr.Body.Bytes(), &page1); err != nil {
		t.Fatalf("unmarshal page1: %v", err)
	}
	if len(page1.Events) != 2 || page1.Events[0].ID != "3" || page1.Events[1].ID != "2" || page1.NextCursor == "" {
		t.Fatalf("unexpected page1: %+v", page1)
	}

	rr = doConnectorReq(router, http.MethodGet, "/api/v1/connector-audit-events?slug=github-api&taskId=t1&limit=2&cursor="+page1.NextCursor, nil, "buddy-team", identity.NamespaceRoleMember, "user-member")
	if rr.Code != http.StatusOK {
		t.Fatalf("page 2 status=%d body=%s", rr.Code, rr.Body.String())
	}
	var page2 ListConnectorAuditEventsResponse
	if err := json.Unmarshal(rr.Body.Bytes(), &page2); err != nil {
		t.Fatalf("unmarshal page2: %v", err)
	}
	if len(page2.Events) != 1 || page2.Events[0].ID != "1" || page2.NextCursor != "" {
		t.Fatalf("unexpected page2: %+v", page2)
	}

	// Verify limit=200 preserves nextCursor when more than 200 events exist.
	msMax := newMemConnectorStore()
	for i := 1; i <= 205; i++ {
		msMax.audits = append(msMax.audits, ConnectorAuditEventRecord{
			ID:            strconv.Itoa(i),
			Namespace:     "buddy-team",
			ConnectorSlug: "github-api",
			Method:        "GET",
			Path:          "/repos/x",
			Decision:      "allow",
			StatusCode:    200,
			CreatedAt:     base.Add(time.Duration(i) * time.Second),
		})
	}
	routerMax := newConnectorTestRouter(msMax)
	rrMax1 := doConnectorReq(routerMax, http.MethodGet, "/api/v1/connector-audit-events?limit=200", nil, "buddy-team", identity.NamespaceRoleMember, "user-member")
	if rrMax1.Code != http.StatusOK {
		t.Fatalf("max limit page 1 status=%d body=%s", rrMax1.Code, rrMax1.Body.String())
	}
	maxPage1 := mustDecodeConnectorJSON[ListConnectorAuditEventsResponse](t, rrMax1)
	if len(maxPage1.Events) != 200 || maxPage1.NextCursor == "" {
		t.Fatalf("expected 200 events and non-empty nextCursor, got len=%d cursor=%q", len(maxPage1.Events), maxPage1.NextCursor)
	}
	rrMax2 := doConnectorReq(routerMax, http.MethodGet, "/api/v1/connector-audit-events?limit=200&cursor="+maxPage1.NextCursor, nil, "buddy-team", identity.NamespaceRoleMember, "user-member")
	if rrMax2.Code != http.StatusOK {
		t.Fatalf("max limit page 2 status=%d body=%s", rrMax2.Code, rrMax2.Body.String())
	}
	maxPage2 := mustDecodeConnectorJSON[ListConnectorAuditEventsResponse](t, rrMax2)
	if len(maxPage2.Events) != 5 || maxPage2.NextCursor != "" {
		t.Fatalf("expected 5 remaining events and empty nextCursor, got len=%d cursor=%q", len(maxPage2.Events), maxPage2.NextCursor)
	}

	// Verify Server mounts all connector routes and session route policy classifies them.
	server := NewServer(Config{
		Auth:           NewStaticTokenAuthenticator(map[string]string{"api-token": "default"}),
		IdentityStore:  newMemIdentityStore(),
		ConnectorStore: ms,
	})
	err := chi.Walk(server.router, func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		if strings.HasPrefix(route, "/api/v1/connector") && !sessionRouteIsClassified(method, route) {
			t.Errorf("connector route lacks session policy: %s %s", method, route)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("chi.Walk failed: %v", err)
	}
}

func TestConnectorHandlersMCPValidation(t *testing.T) {
	ms := newMemConnectorStore()
	router := newConnectorTestRouter(ms)

	rrCred := doConnectorReq(router, http.MethodPost, "/api/v1/connector-credentials", map[string]any{
		"name":     "mcp-tok",
		"authType": "bearer",
		"value":    "secret",
	}, "buddy-team", identity.NamespaceRoleAdmin, "user-admin")
	if rrCred.Code != http.StatusCreated {
		t.Fatalf("create cred status=%d body=%s", rrCred.Code, rrCred.Body.String())
	}
	cred := mustDecodeConnectorJSON[ConnectorCredentialResponse](t, rrCred)

	// Invalid kind rejected.
	rrBadKind := doConnectorReq(router, http.MethodPost, "/api/v1/connectors", map[string]any{
		"slug":         "bad-mcp",
		"upstreamUrl":  "https://mcp.example.com/mcp",
		"credentialId": cred.ID,
		"kind":         "grpc",
	}, "buddy-team", identity.NamespaceRoleAdmin, "user-admin")
	if rrBadKind.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid kind, got %d", rrBadKind.Code)
	}

	// Invalid tool rule rejected.
	rrBadTool := doConnectorReq(router, http.MethodPost, "/api/v1/connectors", map[string]any{
		"slug":         "bad-tool",
		"upstreamUrl":  "https://mcp.example.com/mcp",
		"credentialId": cred.ID,
		"kind":         "mcp",
		"allowedTools": []map[string]string{{"name": "get issue", "effect": "allow"}},
	}, "buddy-team", identity.NamespaceRoleAdmin, "user-admin")
	if rrBadTool.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid tool rule, got %d", rrBadTool.Code)
	}

	// Valid MCP connector created.
	rrConn := doConnectorReq(router, http.MethodPost, "/api/v1/connectors", map[string]any{
		"slug":         "linear-mcp",
		"upstreamUrl":  "https://mcp.example.com/mcp",
		"credentialId": cred.ID,
		"kind":         "mcp",
		"allowedTools": []map[string]string{{"name": "get_*", "effect": "allow"}, {"name": "delete_*", "effect": "deny"}},
	}, "buddy-team", identity.NamespaceRoleAdmin, "user-admin")
	if rrConn.Code != http.StatusCreated {
		t.Fatalf("create mcp connector status=%d body=%s", rrConn.Code, rrConn.Body.String())
	}
	conn := mustDecodeConnectorJSON[ConnectorResponse](t, rrConn)
	if conn.Kind != connectors.KindMCP || len(conn.AllowedTools) != 2 {
		t.Fatalf("unexpected mcp connector response: %+v", conn)
	}

	// Invalid binding tool rule rejected.
	rrBadBind := doConnectorReq(router, http.MethodPost, "/api/v1/connector-bindings", map[string]any{
		"connectorSlug": "linear-mcp",
		"targetType":    "agent",
		"targetId":      "agent_1",
		"allowedTools":  []map[string]string{{"name": "", "effect": "allow"}},
	}, "buddy-team", identity.NamespaceRoleAdmin, "user-admin")
	if rrBadBind.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid binding tool rule, got %d", rrBadBind.Code)
	}
}

func TestConnectorIconInheritanceAndValidation(t *testing.T) {
	s := newMemConnectorStore()
	catStore := newMemCatalogStore()
	_, _ = catStore.CreateConnectorCatalog(context.Background(), store.ConnectorCatalogEntry{
		ID:                 "cat-github",
		Slug:               "github-tpl",
		DisplayName:        "GitHub Template",
		Description:        "Template desc",
		IconKey:            "github_mark",
		IconURL:            "https://assets.example.com/github.svg",
		Kind:               connectors.KindHTTP,
		DefaultUpstreamURL: "https://api.github.com",
		DefaultAuthType:    connectors.AuthBearer,
		Enabled:            true,
	})
	h := NewConnectorHandlers(s)
	h.SetCatalogStore(catStore)
	r := chi.NewRouter()
	r.Mount("/api/v1/connector-credentials", h.CredentialRouter())
	r.Mount("/api/v1/connectors", h.ConnectorRouter())

	rrCred := doConnectorReq(r, http.MethodPost, "/api/v1/connector-credentials", map[string]any{
		"name":     "gh-tok",
		"authType": "bearer",
		"value":    "secret",
	}, "buddy-team", identity.NamespaceRoleOwner, "user-owner")
	cred := mustDecodeConnectorJSON[ConnectorCredentialResponse](t, rrCred)

	// Inherit iconKey and iconUrl from catalog template when omitted.
	rrInherit := doConnectorReq(r, http.MethodPost, "/api/v1/connectors", map[string]any{
		"slug":         "gh-inherited",
		"catalogSlug":  "github-tpl",
		"credentialId": cred.ID,
	}, "buddy-team", identity.NamespaceRoleOwner, "user-owner")
	if rrInherit.Code != http.StatusCreated {
		t.Fatalf("create inherited connector status=%d body=%s", rrInherit.Code, rrInherit.Body.String())
	}
	inherited := mustDecodeConnectorJSON[ConnectorResponse](t, rrInherit)
	if inherited.IconKey != "github_mark" || inherited.IconURL != "https://assets.example.com/github.svg" {
		t.Fatalf("expected inherited icons, got key=%q url=%q", inherited.IconKey, inherited.IconURL)
	}

	// Custom connector can set iconKey and https:// iconUrl; owner/admin can update via PATCH.
	rrCustom := doConnectorReq(r, http.MethodPost, "/api/v1/connectors", map[string]any{
		"slug":         "custom-api",
		"upstreamUrl":  "https://api.custom.example.com",
		"credentialId": cred.ID,
		"iconKey":      "custom-1",
		"iconUrl":      "https://cdn.custom.example.com/logo.png",
	}, "buddy-team", identity.NamespaceRoleAdmin, "user-admin")
	if rrCustom.Code != http.StatusCreated {
		t.Fatalf("create custom connector status=%d body=%s", rrCustom.Code, rrCustom.Body.String())
	}
	custom := mustDecodeConnectorJSON[ConnectorResponse](t, rrCustom)
	if custom.IconKey != "custom-1" || custom.IconURL != "https://cdn.custom.example.com/logo.png" {
		t.Fatalf("unexpected custom icons: %+v", custom)
	}

	rrPatch := doConnectorReq(r, http.MethodPatch, "/api/v1/connectors/custom-api", map[string]any{
		"iconKey": "custom_v2",
		"iconUrl": "https://cdn.custom.example.com/logo-v2.png",
	}, "buddy-team", identity.NamespaceRoleOwner, "user-owner")
	if rrPatch.Code != http.StatusOK {
		t.Fatalf("patch custom connector icons status=%d body=%s", rrPatch.Code, rrPatch.Body.String())
	}
	patched := mustDecodeConnectorJSON[ConnectorResponse](t, rrPatch)
	if patched.IconKey != "custom_v2" || patched.IconURL != "https://cdn.custom.example.com/logo-v2.png" {
		t.Fatalf("unexpected patched icons: %+v", patched)
	}

	// Reject invalid iconUrl schemes and invalid iconKey on POST and PATCH.
	for _, badURL := range []string{"http://example.com/a.png", "data:image/png;base64,abc", "javascript:alert(1)"} {
		rrBad := doConnectorReq(r, http.MethodPost, "/api/v1/connectors", map[string]any{
			"slug":         "bad-icon-url",
			"upstreamUrl":  "https://api.example.com",
			"credentialId": cred.ID,
			"iconUrl":      badURL,
		}, "buddy-team", identity.NamespaceRoleOwner, "user-owner")
		if rrBad.Code != http.StatusBadRequest {
			t.Errorf("POST iconUrl=%q status=%d, want 400", badURL, rrBad.Code)
		}
		rrBadPatch := doConnectorReq(r, http.MethodPatch, "/api/v1/connectors/custom-api", map[string]any{
			"iconUrl": badURL,
		}, "buddy-team", identity.NamespaceRoleOwner, "user-owner")
		if rrBadPatch.Code != http.StatusBadRequest {
			t.Errorf("PATCH iconUrl=%q status=%d, want 400", badURL, rrBadPatch.Code)
		}
	}
	rrBadKey := doConnectorReq(r, http.MethodPost, "/api/v1/connectors", map[string]any{
		"slug":         "bad-icon-key",
		"upstreamUrl":  "https://api.example.com",
		"credentialId": cred.ID,
		"iconKey":      "Bad Key!",
	}, "buddy-team", identity.NamespaceRoleOwner, "user-owner")
	if rrBadKey.Code != http.StatusBadRequest {
		t.Fatalf("POST bad iconKey status=%d, want 400", rrBadKey.Code)
	}
}

func TestConnectorsRequireCatalogPolicy(t *testing.T) {
	t.Setenv("CONNECTORS_REQUIRE_CATALOG", "")
	if LoadConnectorsRequireCatalogFromEnv() {
		t.Fatalf("expected default CONNECTORS_REQUIRE_CATALOG=false")
	}
	t.Setenv("CONNECTORS_REQUIRE_CATALOG", "true")
	if !LoadConnectorsRequireCatalogFromEnv() {
		t.Fatalf("expected CONNECTORS_REQUIRE_CATALOG=true")
	}
	t.Setenv("CONNECTORS_REQUIRE_CATALOG", "invalid")
	if LoadConnectorsRequireCatalogFromEnv() {
		t.Fatalf("expected invalid CONNECTORS_REQUIRE_CATALOG to default to false")
	}

	s := newMemConnectorStore()
	catStore := newMemCatalogStore()
	_, _ = catStore.CreateConnectorCatalog(context.Background(), store.ConnectorCatalogEntry{
		ID:                 "cat-enabled",
		Slug:               "linear-tpl",
		DisplayName:        "Linear",
		IconKey:            "linear",
		IconURL:            "https://assets.example.com/linear.png",
		Kind:               connectors.KindMCP,
		DefaultUpstreamURL: "https://mcp.linear.app/sse",
		DefaultAuthType:    connectors.AuthBearer,
		Enabled:            true,
	})
	_, _ = catStore.CreateConnectorCatalog(context.Background(), store.ConnectorCatalogEntry{
		ID:                 "cat-disabled",
		Slug:               "old-tpl",
		DisplayName:        "Old",
		Kind:               connectors.KindHTTP,
		DefaultUpstreamURL: "https://old.example.com",
		DefaultAuthType:    connectors.AuthBearer,
		Enabled:            false,
	})

	h := NewConnectorHandlers(s)
	h.SetCatalogStore(catStore)
	h.SetRequireCatalog(true)
	r := chi.NewRouter()
	r.Mount("/api/v1/connector-credentials", h.CredentialRouter())
	r.Mount("/api/v1/connectors", h.ConnectorRouter())

	rrBearer := doConnectorReq(r, http.MethodPost, "/api/v1/connector-credentials", map[string]any{
		"name":     "lin-bearer",
		"authType": "bearer",
		"value":    "secret-1",
	}, "buddy-team", identity.NamespaceRoleOwner, "user-owner")
	bearerCred := mustDecodeConnectorJSON[ConnectorCredentialResponse](t, rrBearer)

	rrHeader := doConnectorReq(r, http.MethodPost, "/api/v1/connector-credentials", map[string]any{
		"name":       "lin-header",
		"authType":   "header",
		"headerName": "X-API-Key",
		"value":      "secret-2",
	}, "buddy-team", identity.NamespaceRoleOwner, "user-owner")
	headerCred := mustDecodeConnectorJSON[ConnectorCredentialResponse](t, rrHeader)

	// Missing catalogSlug rejected.
	rrNoCat := doConnectorReq(r, http.MethodPost, "/api/v1/connectors", map[string]any{
		"slug":         "custom-blocked",
		"upstreamUrl":  "https://api.example.com",
		"credentialId": bearerCred.ID,
	}, "buddy-team", identity.NamespaceRoleOwner, "user-owner")
	if rrNoCat.Code != http.StatusBadRequest {
		t.Fatalf("missing catalogSlug status=%d, want 400: %s", rrNoCat.Code, rrNoCat.Body.String())
	}

	// Disabled catalogSlug rejected with 403.
	rrDisabled := doConnectorReq(r, http.MethodPost, "/api/v1/connectors", map[string]any{
		"slug":         "disabled-tpl",
		"catalogSlug":  "old-tpl",
		"credentialId": bearerCred.ID,
	}, "buddy-team", identity.NamespaceRoleOwner, "user-owner")
	if rrDisabled.Code != http.StatusForbidden {
		t.Fatalf("disabled catalogSlug status=%d, want 403: %s", rrDisabled.Code, rrDisabled.Body.String())
	}

	// Unknown catalogSlug rejected with 404.
	rrMissing := doConnectorReq(r, http.MethodPost, "/api/v1/connectors", map[string]any{
		"slug":         "missing-tpl",
		"catalogSlug":  "does-not-exist",
		"credentialId": bearerCred.ID,
	}, "buddy-team", identity.NamespaceRoleOwner, "user-owner")
	if rrMissing.Code != http.StatusNotFound {
		t.Fatalf("unknown catalogSlug status=%d, want 404: %s", rrMissing.Code, rrMissing.Body.String())
	}

	// Mismatched kind rejected with 400.
	rrBadKind := doConnectorReq(r, http.MethodPost, "/api/v1/connectors", map[string]any{
		"slug":         "bad-kind",
		"catalogSlug":  "linear-tpl",
		"kind":         "http",
		"credentialId": bearerCred.ID,
	}, "buddy-team", identity.NamespaceRoleOwner, "user-owner")
	if rrBadKind.Code != http.StatusBadRequest {
		t.Fatalf("mismatched kind status=%d, want 400: %s", rrBadKind.Code, rrBadKind.Body.String())
	}

	// Mismatched upstreamUrl rejected with 400.
	rrBadURL := doConnectorReq(r, http.MethodPost, "/api/v1/connectors", map[string]any{
		"slug":         "bad-url",
		"catalogSlug":  "linear-tpl",
		"upstreamUrl":  "https://evil.example.com/mcp",
		"credentialId": bearerCred.ID,
	}, "buddy-team", identity.NamespaceRoleOwner, "user-owner")
	if rrBadURL.Code != http.StatusBadRequest {
		t.Fatalf("mismatched upstreamUrl status=%d, want 400: %s", rrBadURL.Code, rrBadURL.Body.String())
	}

	// Mismatched authType rejected with 400.
	rrBadAuth := doConnectorReq(r, http.MethodPost, "/api/v1/connectors", map[string]any{
		"slug":         "bad-auth",
		"catalogSlug":  "linear-tpl",
		"credentialId": headerCred.ID,
	}, "buddy-team", identity.NamespaceRoleOwner, "user-owner")
	if rrBadAuth.Code != http.StatusBadRequest {
		t.Fatalf("mismatched authType status=%d, want 400: %s", rrBadAuth.Code, rrBadAuth.Body.String())
	}

	// Valid catalog-backed connector derives kind, upstreamUrl, icons.
	rrOK := doConnectorReq(r, http.MethodPost, "/api/v1/connectors", map[string]any{
		"slug":         "linear-prod",
		"catalogSlug":  "linear-tpl",
		"credentialId": bearerCred.ID,
	}, "buddy-team", identity.NamespaceRoleOwner, "user-owner")
	if rrOK.Code != http.StatusCreated {
		t.Fatalf("valid catalog connector status=%d, want 201: %s", rrOK.Code, rrOK.Body.String())
	}
	created := mustDecodeConnectorJSON[ConnectorResponse](t, rrOK)
	if created.Kind != connectors.KindMCP || created.UpstreamURL != "https://mcp.linear.app/sse" || created.IconKey != "linear" {
		t.Fatalf("unexpected derived connector: %+v", created)
	}

	// PATCH forbids changing upstreamUrl, kind, or catalogSlug.
	for _, payload := range []map[string]any{
		{"upstreamUrl": "https://other.example.com"},
		{"kind": "http"},
		{"catalogSlug": "other-tpl"},
	} {
		rrForbid := doConnectorReq(r, http.MethodPatch, "/api/v1/connectors/linear-prod", payload, "buddy-team", identity.NamespaceRoleOwner, "user-owner")
		if rrForbid.Code != http.StatusForbidden {
			t.Errorf("PATCH %v status=%d, want 403: %s", payload, rrForbid.Code, rrForbid.Body.String())
		}
	}

	// PATCH swapping credential to mismatched authType rejected.
	rrBadPatchCred := doConnectorReq(r, http.MethodPatch, "/api/v1/connectors/linear-prod", map[string]any{
		"credentialId": headerCred.ID,
	}, "buddy-team", identity.NamespaceRoleOwner, "user-owner")
	if rrBadPatchCred.Code != http.StatusBadRequest {
		t.Fatalf("PATCH mismatched authType credential status=%d, want 400: %s", rrBadPatchCred.Code, rrBadPatchCred.Body.String())
	}

	// PATCH allows mutable fields including iconKey and iconUrl.
	disabled := false
	rrAllowPatch := doConnectorReq(r, http.MethodPatch, "/api/v1/connectors/linear-prod", map[string]any{
		"enabled":      disabled,
		"displayName":  "Linear Prod",
		"description":  "Updated desc",
		"iconKey":      "linear-alt",
		"iconUrl":      "https://assets.example.com/linear-alt.png",
		"rateLimitRps": 10,
	}, "buddy-team", identity.NamespaceRoleOwner, "user-owner")
	if rrAllowPatch.Code != http.StatusOK {
		t.Fatalf("PATCH allowed fields status=%d, want 200: %s", rrAllowPatch.Code, rrAllowPatch.Body.String())
	}
	updated := mustDecodeConnectorJSON[ConnectorResponse](t, rrAllowPatch)
	if updated.Enabled || updated.DisplayName != "Linear Prod" || updated.IconKey != "linear-alt" {
		t.Fatalf("unexpected patched connector: %+v", updated)
	}
}
