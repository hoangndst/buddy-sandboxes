package gateway

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/hoangndst/buddy-sandboxes/internal/store"
)

const (
	connectorMaxBodyBytes = 256 * 1024
	connectorDefaultLimit = 50
	connectorMaxLimit     = 99

	msgConnectorAdminRequired = "Forbidden: namespace admin or owner required"
	msgConnectorInvalidJSON   = "Invalid JSON payload"
	msgConnectorCredNotFound  = "Connector credential not found"
	msgConnectorNotFound      = "Connector not found"
	msgConnectorBindNotFound  = "Connector binding not found"
	msgConnectorStoreUnavail  = "Connector store unavailable"
)

var (
	connectorSlugPattern = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$`)

	validConnectorAuthTypes = map[string]bool{
		"bearer": true,
		"header": true,
		"query":  true,
		"basic":  true,
	}

	validConnectorTargetTypes = map[string]bool{
		"agent":   true,
		"task":    true,
		"sandbox": true,
		"thread":  true,
	}

	validConnectorHTTPMethods = map[string]bool{
		"*":                true,
		http.MethodGet:     true,
		http.MethodHead:    true,
		http.MethodPost:    true,
		http.MethodPut:     true,
		http.MethodPatch:   true,
		http.MethodDelete:  true,
		http.MethodOptions: true,
	}

	forbiddenConnectorAuthHeaders = map[string]bool{
		"host":                true,
		"content-length":      true,
		"transfer-encoding":   true,
		"connection":          true,
		"keep-alive":          true,
		"proxy-authenticate":  true,
		"proxy-authorization": true,
		"te":                  true,
		"trailer":             true,
		"upgrade":             true,
	}

	forbiddenConnectorHostSuffixes = []string{
		".internal",
		".local",
		".svc",
		".cluster.local",
		".localhost",
	}
)

// ConnectorRule restricts which HTTP methods and URL path globs a connector or binding allows.
type ConnectorRule struct {
	Methods []string `json:"methods"`
	Paths   []string `json:"paths"`
}

// ConnectorCredentialRecord represents connector credential metadata returned by the store.
// Raw secret values and ciphertext are intentionally excluded.
type ConnectorCredentialRecord struct {
	ID           string
	Namespace    string
	Name         string
	AuthType     string
	HeaderName   string
	HeaderPrefix string
	QueryParam   string
	Username     string
	KeyVersion   int
	LastUsedAt   *time.Time
	CreatedBy    string
	UpdatedBy    string
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

// CreateConnectorCredentialInput carries fields to create an encrypted connector credential.
type CreateConnectorCredentialInput struct {
	ID           string
	Namespace    string
	Name         string
	AuthType     string
	HeaderName   string
	HeaderPrefix string
	QueryParam   string
	Username     string
	Value        string
	ActorUserID  string
}

// UpdateConnectorCredentialInput carries fields to update or rotate a connector credential.
type UpdateConnectorCredentialInput struct {
	Name         *string
	AuthType     *string
	HeaderName   *string
	HeaderPrefix *string
	QueryParam   *string
	Username     *string
	Value        *string
	ActorUserID  string
}

// ConnectorRecord represents a declarative connector definition returned by the store.
type ConnectorRecord struct {
	ID           string
	Namespace    string
	Slug         string
	DisplayName  string
	Description  string
	UpstreamURL  string
	CredentialID string
	Rules        []ConnectorRule
	Enabled      bool
	RateLimitRPS *int
	CreatedBy    string
	UpdatedBy    string
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

// CreateConnectorInput carries fields to create a declarative connector.
type CreateConnectorInput struct {
	ID           string
	Namespace    string
	Slug         string
	DisplayName  string
	Description  string
	UpstreamURL  string
	CredentialID string
	Rules        []ConnectorRule
	Enabled      bool
	RateLimitRPS *int
	ActorUserID  string
}

// UpdateConnectorInput carries fields to patch an existing connector.
type UpdateConnectorInput struct {
	DisplayName  *string
	Description  *string
	UpstreamURL  *string
	CredentialID *string
	Rules        *[]ConnectorRule
	Enabled      *bool
	RateLimitRPS *int
	ActorUserID  string
}

// ConnectorBindingRecord links a connector to a namespace, agent, thread, task, or schedule.
type ConnectorBindingRecord struct {
	ID            string
	Namespace     string
	ConnectorID   string
	ConnectorSlug string
	TargetType    string
	TargetID      string
	Rules         []ConnectorRule
	CreatedBy     string
	CreatedAt     time.Time
}

// CreateConnectorBindingInput carries fields to create a connector binding.
type CreateConnectorBindingInput struct {
	ID            string
	Namespace     string
	ConnectorID   string
	ConnectorSlug string
	TargetType    string
	TargetID      string
	Rules         []ConnectorRule
	ActorUserID   string
}

// ConnectorBindingFilter filters bindings within a namespace.
type ConnectorBindingFilter struct {
	TargetType string
	TargetID   string
}

// ConnectorAuditEventRecord represents a single append-only connector proxy audit entry.
type ConnectorAuditEventRecord struct {
	ID            string
	Namespace     string
	ConnectorSlug string
	TaskID        string
	ExecutionID   string
	Method        string
	Path          string
	Decision      string
	StatusCode    int
	Reason        string
	CreatedAt     time.Time
}

// ConnectorAuditFilter filters cursor-paginated connector audit events.
type ConnectorAuditFilter struct {
	Slug       string
	TaskID     string
	Decision   string
	Limit      int
	BeforeTime time.Time
	BeforeID   string
}

// ConnectorStore defines the storage operations required by ConnectorHandlers.
// It is kept local so handler tests use an in-memory fake and production wiring
// adapts internal/connectors.Store onto this interface.
type ConnectorStore interface {
	CreateConnectorCredential(ctx context.Context, in CreateConnectorCredentialInput) (*ConnectorCredentialRecord, error)
	ListConnectorCredentials(ctx context.Context, namespace string) ([]ConnectorCredentialRecord, error)
	UpdateConnectorCredential(ctx context.Context, namespace, id string, in UpdateConnectorCredentialInput) (*ConnectorCredentialRecord, error)
	DeleteConnectorCredential(ctx context.Context, namespace, id string) error

	CreateConnector(ctx context.Context, in CreateConnectorInput) (*ConnectorRecord, error)
	ListConnectors(ctx context.Context, namespace string) ([]ConnectorRecord, error)
	GetConnectorBySlug(ctx context.Context, namespace, slug string) (*ConnectorRecord, error)
	UpdateConnector(ctx context.Context, namespace, slug string, in UpdateConnectorInput) (*ConnectorRecord, error)
	DeleteConnector(ctx context.Context, namespace, slug string) error

	CreateConnectorBinding(ctx context.Context, in CreateConnectorBindingInput) (*ConnectorBindingRecord, error)
	ListConnectorBindings(ctx context.Context, namespace string, filter ConnectorBindingFilter) ([]ConnectorBindingRecord, error)
	DeleteConnectorBinding(ctx context.Context, namespace, id string) error

	ListConnectorAuditEvents(ctx context.Context, namespace string, filter ConnectorAuditFilter) ([]ConnectorAuditEventRecord, error)
}

type connectorStore = ConnectorStore

// ConnectorCredentialResponse is the public JSON view of a connector credential.
// It never exposes raw secret values or ciphertext.
type ConnectorCredentialResponse struct {
	ID           string     `json:"id"`
	Namespace    string     `json:"namespace"`
	Name         string     `json:"name"`
	AuthType     string     `json:"authType"`
	HeaderName   string     `json:"headerName,omitempty"`
	HeaderPrefix string     `json:"headerPrefix,omitempty"`
	QueryParam   string     `json:"queryParam,omitempty"`
	Username     string     `json:"username,omitempty"`
	KeyVersion   int        `json:"keyVersion"`
	LastUsedAt   *time.Time `json:"lastUsedAt,omitempty"`
	CreatedBy    string     `json:"createdBy,omitempty"`
	UpdatedBy    string     `json:"updatedBy,omitempty"`
	CreatedAt    time.Time  `json:"createdAt"`
	UpdatedAt    time.Time  `json:"updatedAt"`
}

// CreateConnectorCredentialRequest is the payload for POST /api/v1/connector-credentials.
type CreateConnectorCredentialRequest struct {
	Name         string `json:"name"`
	AuthType     string `json:"authType"`
	HeaderName   string `json:"headerName,omitempty"`
	HeaderPrefix string `json:"headerPrefix,omitempty"`
	QueryParam   string `json:"queryParam,omitempty"`
	Username     string `json:"username,omitempty"`
	Value        string `json:"value"`
}

// UpdateConnectorCredentialRequest is the payload for PATCH /api/v1/connector-credentials/{id}.
type UpdateConnectorCredentialRequest struct {
	Name         *string `json:"name,omitempty"`
	AuthType     *string `json:"authType,omitempty"`
	HeaderName   *string `json:"headerName,omitempty"`
	HeaderPrefix *string `json:"headerPrefix,omitempty"`
	QueryParam   *string `json:"queryParam,omitempty"`
	Username     *string `json:"username,omitempty"`
	Value        *string `json:"value,omitempty"`
}

// ListConnectorCredentialsResponse wraps connector credential metadata responses.
type ListConnectorCredentialsResponse struct {
	Credentials []ConnectorCredentialResponse `json:"credentials"`
}

// ConnectorResponse is the public JSON view of a declarative connector.
type ConnectorResponse struct {
	ID           string          `json:"id"`
	Namespace    string          `json:"namespace"`
	Slug         string          `json:"slug"`
	DisplayName  string          `json:"displayName,omitempty"`
	Description  string          `json:"description,omitempty"`
	UpstreamURL  string          `json:"upstreamUrl"`
	CredentialID string          `json:"credentialId"`
	Rules        []ConnectorRule `json:"rules"`
	Enabled      bool            `json:"enabled"`
	RateLimitRPS *int            `json:"rateLimitRps,omitempty"`
	CreatedBy    string          `json:"createdBy,omitempty"`
	UpdatedBy    string          `json:"updatedBy,omitempty"`
	CreatedAt    time.Time       `json:"createdAt"`
	UpdatedAt    time.Time       `json:"updatedAt"`
}

// CreateConnectorRequest is the payload for POST /api/v1/connectors.
type CreateConnectorRequest struct {
	Slug         string          `json:"slug"`
	DisplayName  string          `json:"displayName,omitempty"`
	Description  string          `json:"description,omitempty"`
	UpstreamURL  string          `json:"upstreamUrl"`
	CredentialID string          `json:"credentialId"`
	Rules        []ConnectorRule `json:"rules"`
	Enabled      *bool           `json:"enabled,omitempty"`
	RateLimitRPS *int            `json:"rateLimitRps,omitempty"`
}

// UpdateConnectorRequest is the payload for PATCH /api/v1/connectors/{slug}.
type UpdateConnectorRequest struct {
	DisplayName  *string          `json:"displayName,omitempty"`
	Description  *string          `json:"description,omitempty"`
	UpstreamURL  *string          `json:"upstreamUrl,omitempty"`
	CredentialID *string          `json:"credentialId,omitempty"`
	Rules        *[]ConnectorRule `json:"rules,omitempty"`
	Enabled      *bool            `json:"enabled,omitempty"`
	RateLimitRPS *int             `json:"rateLimitRps,omitempty"`
}

// ListConnectorsResponse wraps connector list responses.
type ListConnectorsResponse struct {
	Connectors []ConnectorResponse `json:"connectors"`
}

// ConnectorBindingResponse is the public JSON view of a connector binding.
type ConnectorBindingResponse struct {
	ID            string          `json:"id"`
	Namespace     string          `json:"namespace"`
	ConnectorID   string          `json:"connectorId"`
	ConnectorSlug string          `json:"connectorSlug"`
	TargetType    string          `json:"targetType"`
	TargetID      string          `json:"targetId"`
	Rules         []ConnectorRule `json:"rules"`
	CreatedBy     string          `json:"createdBy,omitempty"`
	CreatedAt     time.Time       `json:"createdAt"`
}

// CreateConnectorBindingRequest is the payload for POST /api/v1/connector-bindings.
type CreateConnectorBindingRequest struct {
	ConnectorID   string          `json:"connectorId,omitempty"`
	ConnectorSlug string          `json:"connectorSlug,omitempty"`
	TargetType    string          `json:"targetType"`
	TargetID      string          `json:"targetId"`
	Rules         []ConnectorRule `json:"rules,omitempty"`
}

// ListConnectorBindingsResponse wraps connector binding list responses.
type ListConnectorBindingsResponse struct {
	Bindings []ConnectorBindingResponse `json:"bindings"`
}

// ConnectorAuditEventResponse is the public JSON view of a connector audit event.
type ConnectorAuditEventResponse struct {
	ID            string    `json:"id"`
	Namespace     string    `json:"namespace"`
	ConnectorSlug string    `json:"connectorSlug"`
	TaskID        string    `json:"taskId,omitempty"`
	ExecutionID   string    `json:"executionId,omitempty"`
	Method        string    `json:"method"`
	Path          string    `json:"path"`
	Decision      string    `json:"decision"`
	StatusCode    int       `json:"statusCode"`
	Reason        string    `json:"reason,omitempty"`
	CreatedAt     time.Time `json:"createdAt"`
}

// ListConnectorAuditEventsResponse wraps cursor-paginated audit event responses.
type ListConnectorAuditEventsResponse struct {
	Events     []ConnectorAuditEventResponse `json:"events"`
	NextCursor string                        `json:"nextCursor,omitempty"`
}

// ConnectorHandlers serves control-plane HTTP CRUD endpoints for connectors.
type ConnectorHandlers struct {
	store connectorStore
}

// NewConnectorHandlers creates a new ConnectorHandlers backed by the given store.
func NewConnectorHandlers(s connectorStore) *ConnectorHandlers {
	return &ConnectorHandlers{store: s}
}

// CredentialRouter returns a Chi router mounted at /api/v1/connector-credentials.
func (h *ConnectorHandlers) CredentialRouter() chi.Router {
	r := chi.NewRouter()
	r.Get("/", h.ListCredentialsHandler)
	r.Post("/", h.CreateCredentialHandler)
	r.Route("/{id}", func(sr chi.Router) {
		sr.Patch("/", func(w http.ResponseWriter, r *http.Request) {
			h.UpdateCredentialHandler(w, r, chi.URLParam(r, "id"))
		})
		sr.Delete("/", func(w http.ResponseWriter, r *http.Request) {
			h.DeleteCredentialHandler(w, r, chi.URLParam(r, "id"))
		})
	})
	return r
}

// ConnectorRouter returns a Chi router mounted at /api/v1/connectors.
func (h *ConnectorHandlers) ConnectorRouter() chi.Router {
	r := chi.NewRouter()
	r.Get("/", h.ListConnectorsHandler)
	r.Post("/", h.CreateConnectorHandler)
	r.Route("/{slug}", func(sr chi.Router) {
		sr.Get("/", func(w http.ResponseWriter, r *http.Request) {
			h.GetConnectorHandler(w, r, chi.URLParam(r, "slug"))
		})
		sr.Patch("/", func(w http.ResponseWriter, r *http.Request) {
			h.UpdateConnectorHandler(w, r, chi.URLParam(r, "slug"))
		})
		sr.Delete("/", func(w http.ResponseWriter, r *http.Request) {
			h.DeleteConnectorHandler(w, r, chi.URLParam(r, "slug"))
		})
	})
	return r
}

// BindingRouter returns a Chi router mounted at /api/v1/connector-bindings.
func (h *ConnectorHandlers) BindingRouter() chi.Router {
	r := chi.NewRouter()
	r.Get("/", h.ListBindingsHandler)
	r.Post("/", h.CreateBindingHandler)
	r.Delete("/{id}", func(w http.ResponseWriter, r *http.Request) {
		h.DeleteBindingHandler(w, r, chi.URLParam(r, "id"))
	})
	return r
}

// AuditEventRouter returns a Chi router mounted at /api/v1/connector-audit-events.
func (h *ConnectorHandlers) AuditEventRouter() chi.Router {
	r := chi.NewRouter()
	r.Get("/", h.ListAuditEventsHandler)
	return r
}

func (h *ConnectorHandlers) storeOrError(w http.ResponseWriter) (connectorStore, bool) {
	if h == nil || h.store == nil {
		writeJSONError(w, http.StatusServiceUnavailable, msgConnectorStoreUnavail)
		return nil, false
	}
	return h.store, true
}

func requireConnectorReader(w http.ResponseWriter, r *http.Request) (principalNamespace, bool) {
	principal, ok := PrincipalFromContext(r.Context())
	if !ok || principal.ID == "" {
		writeJSONError(w, http.StatusUnauthorized, "Unauthorized")
		return principalNamespace{}, false
	}
	ns := activeNamespaceOrPrincipal(r, principal)
	if ns == "" {
		writeJSONError(w, http.StatusForbidden, "Forbidden: no active namespace")
		return principalNamespace{}, false
	}
	return principalNamespace{principalID: principal.ID, namespace: ns}, true
}

func requireConnectorManager(w http.ResponseWriter, r *http.Request) (principalNamespace, bool) {
	principal, ok := PrincipalFromContext(r.Context())
	if !ok || principal.ID == "" {
		writeJSONError(w, http.StatusUnauthorized, "Unauthorized")
		return principalNamespace{}, false
	}
	ns := activeNamespaceOrPrincipal(r, principal)
	if ns == "" || !canManageActiveNamespace(r.Context(), principal) {
		writeJSONError(w, http.StatusForbidden, msgConnectorAdminRequired)
		return principalNamespace{}, false
	}
	return principalNamespace{principalID: principal.ID, namespace: ns}, true
}

type principalNamespace struct {
	principalID string
	namespace   string
}

func decodeConnectorJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, connectorMaxBodyBytes)).Decode(dst); err != nil {
		writeJSONError(w, http.StatusBadRequest, msgConnectorInvalidJSON)
		return false
	}
	return true
}

// CreateCredentialHandler handles POST /api/v1/connector-credentials.
func (h *ConnectorHandlers) CreateCredentialHandler(w http.ResponseWriter, r *http.Request) {
	cs, ok := h.storeOrError(w)
	if !ok {
		return
	}
	actor, ok := requireConnectorManager(w, r)
	if !ok {
		return
	}
	var req CreateConnectorCredentialRequest
	if !decodeConnectorJSON(w, r, &req) {
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	req.AuthType = strings.ToLower(strings.TrimSpace(req.AuthType))
	req.HeaderName = strings.TrimSpace(req.HeaderName)
	req.QueryParam = strings.TrimSpace(req.QueryParam)
	req.Username = strings.TrimSpace(req.Username)
	req.Value = strings.TrimSpace(req.Value)

	if err := validateConnectorCredentialCreate(req); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}

	created, err := cs.CreateConnectorCredential(r.Context(), CreateConnectorCredentialInput{
		ID:           generateID("ccred"),
		Namespace:    actor.namespace,
		Name:         req.Name,
		AuthType:     req.AuthType,
		HeaderName:   req.HeaderName,
		HeaderPrefix: req.HeaderPrefix,
		QueryParam:   req.QueryParam,
		Username:     req.Username,
		Value:        req.Value,
		ActorUserID:  actor.principalID,
	})
	if err != nil {
		writeConnectorStoreError(w, err, msgConnectorCredNotFound, "Connector credential with this name already exists")
		return
	}
	SetAuditResource(r.Context(), created.ID, created.Name)
	writeJSON(w, http.StatusCreated, connectorCredentialToResponse(created))
}

// ListCredentialsHandler handles GET /api/v1/connector-credentials.
func (h *ConnectorHandlers) ListCredentialsHandler(w http.ResponseWriter, r *http.Request) {
	cs, ok := h.storeOrError(w)
	if !ok {
		return
	}
	actor, ok := requireConnectorReader(w, r)
	if !ok {
		return
	}
	items, err := cs.ListConnectorCredentials(r.Context(), actor.namespace)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, msgInternalServerError)
		return
	}
	out := ListConnectorCredentialsResponse{
		Credentials: make([]ConnectorCredentialResponse, 0, len(items)),
	}
	for i := range items {
		out.Credentials = append(out.Credentials, connectorCredentialToResponse(&items[i]))
	}
	writeJSON(w, http.StatusOK, out)
}

// UpdateCredentialHandler handles PATCH /api/v1/connector-credentials/{id}.
func (h *ConnectorHandlers) UpdateCredentialHandler(w http.ResponseWriter, r *http.Request, id string) {
	cs, ok := h.storeOrError(w)
	if !ok {
		return
	}
	actor, ok := requireConnectorManager(w, r)
	if !ok {
		return
	}
	id = strings.TrimSpace(id)
	if id == "" {
		writeJSONError(w, http.StatusBadRequest, "Credential id is required")
		return
	}
	var req UpdateConnectorCredentialRequest
	if !decodeConnectorJSON(w, r, &req) {
		return
	}
	if err := validateConnectorCredentialUpdate(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}

	updated, err := cs.UpdateConnectorCredential(r.Context(), actor.namespace, id, UpdateConnectorCredentialInput{
		Name:         req.Name,
		AuthType:     req.AuthType,
		HeaderName:   req.HeaderName,
		HeaderPrefix: req.HeaderPrefix,
		QueryParam:   req.QueryParam,
		Username:     req.Username,
		Value:        req.Value,
		ActorUserID:  actor.principalID,
	})
	if err != nil {
		writeConnectorStoreError(w, err, msgConnectorCredNotFound, "Connector credential with this name already exists")
		return
	}
	SetAuditResource(r.Context(), updated.ID, updated.Name)
	writeJSON(w, http.StatusOK, connectorCredentialToResponse(updated))
}

// DeleteCredentialHandler handles DELETE /api/v1/connector-credentials/{id}.
func (h *ConnectorHandlers) DeleteCredentialHandler(w http.ResponseWriter, r *http.Request, id string) {
	cs, ok := h.storeOrError(w)
	if !ok {
		return
	}
	actor, ok := requireConnectorManager(w, r)
	if !ok {
		return
	}
	id = strings.TrimSpace(id)
	if id == "" {
		writeJSONError(w, http.StatusBadRequest, "Credential id is required")
		return
	}
	if err := cs.DeleteConnectorCredential(r.Context(), actor.namespace, id); err != nil {
		writeConnectorStoreError(w, err, msgConnectorCredNotFound, "Connector credential is still referenced by a connector")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// CreateConnectorHandler handles POST /api/v1/connectors.
func (h *ConnectorHandlers) CreateConnectorHandler(w http.ResponseWriter, r *http.Request) {
	cs, ok := h.storeOrError(w)
	if !ok {
		return
	}
	actor, ok := requireConnectorManager(w, r)
	if !ok {
		return
	}
	var req CreateConnectorRequest
	if !decodeConnectorJSON(w, r, &req) {
		return
	}
	req.Slug = strings.TrimSpace(req.Slug)
	req.DisplayName = strings.TrimSpace(req.DisplayName)
	req.Description = strings.TrimSpace(req.Description)
	req.UpstreamURL = strings.TrimSpace(req.UpstreamURL)
	req.CredentialID = strings.TrimSpace(req.CredentialID)

	if err := validateConnectorCreate(req); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}

	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	created, err := cs.CreateConnector(r.Context(), CreateConnectorInput{
		ID:           generateID("conn"),
		Namespace:    actor.namespace,
		Slug:         req.Slug,
		DisplayName:  req.DisplayName,
		Description:  req.Description,
		UpstreamURL:  req.UpstreamURL,
		CredentialID: req.CredentialID,
		Rules:        cloneConnectorRules(req.Rules),
		Enabled:      enabled,
		RateLimitRPS: req.RateLimitRPS,
		ActorUserID:  actor.principalID,
	})
	if err != nil {
		writeConnectorStoreError(w, err, msgConnectorCredNotFound, "Connector with this slug already exists")
		return
	}
	SetAuditResource(r.Context(), created.ID, created.Slug)
	writeJSON(w, http.StatusCreated, connectorToResponse(created))
}

// ListConnectorsHandler handles GET /api/v1/connectors.
func (h *ConnectorHandlers) ListConnectorsHandler(w http.ResponseWriter, r *http.Request) {
	cs, ok := h.storeOrError(w)
	if !ok {
		return
	}
	actor, ok := requireConnectorReader(w, r)
	if !ok {
		return
	}
	items, err := cs.ListConnectors(r.Context(), actor.namespace)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, msgInternalServerError)
		return
	}
	out := ListConnectorsResponse{
		Connectors: make([]ConnectorResponse, 0, len(items)),
	}
	for i := range items {
		out.Connectors = append(out.Connectors, connectorToResponse(&items[i]))
	}
	writeJSON(w, http.StatusOK, out)
}

// GetConnectorHandler handles GET /api/v1/connectors/{slug}.
func (h *ConnectorHandlers) GetConnectorHandler(w http.ResponseWriter, r *http.Request, slug string) {
	cs, ok := h.storeOrError(w)
	if !ok {
		return
	}
	actor, ok := requireConnectorReader(w, r)
	if !ok {
		return
	}
	slug = strings.TrimSpace(slug)
	if !connectorSlugPattern.MatchString(slug) {
		writeJSONError(w, http.StatusBadRequest, "Invalid connector slug")
		return
	}
	item, err := cs.GetConnectorBySlug(r.Context(), actor.namespace, slug)
	if err != nil {
		writeConnectorStoreError(w, err, msgConnectorNotFound, "")
		return
	}
	writeJSON(w, http.StatusOK, connectorToResponse(item))
}

// UpdateConnectorHandler handles PATCH /api/v1/connectors/{slug}.
func (h *ConnectorHandlers) UpdateConnectorHandler(w http.ResponseWriter, r *http.Request, slug string) {
	cs, ok := h.storeOrError(w)
	if !ok {
		return
	}
	actor, ok := requireConnectorManager(w, r)
	if !ok {
		return
	}
	slug = strings.TrimSpace(slug)
	if !connectorSlugPattern.MatchString(slug) {
		writeJSONError(w, http.StatusBadRequest, "Invalid connector slug")
		return
	}
	var req UpdateConnectorRequest
	if !decodeConnectorJSON(w, r, &req) {
		return
	}
	if err := validateConnectorUpdate(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	var rules *[]ConnectorRule
	if req.Rules != nil {
		cp := cloneConnectorRules(*req.Rules)
		rules = &cp
	}
	updated, err := cs.UpdateConnector(r.Context(), actor.namespace, slug, UpdateConnectorInput{
		DisplayName:  req.DisplayName,
		Description:  req.Description,
		UpstreamURL:  req.UpstreamURL,
		CredentialID: req.CredentialID,
		Rules:        rules,
		Enabled:      req.Enabled,
		RateLimitRPS: req.RateLimitRPS,
		ActorUserID:  actor.principalID,
	})
	if err != nil {
		writeConnectorStoreError(w, err, msgConnectorNotFound, "Connector conflict")
		return
	}
	SetAuditResource(r.Context(), updated.ID, updated.Slug)
	writeJSON(w, http.StatusOK, connectorToResponse(updated))
}

// DeleteConnectorHandler handles DELETE /api/v1/connectors/{slug}.
func (h *ConnectorHandlers) DeleteConnectorHandler(w http.ResponseWriter, r *http.Request, slug string) {
	cs, ok := h.storeOrError(w)
	if !ok {
		return
	}
	actor, ok := requireConnectorManager(w, r)
	if !ok {
		return
	}
	slug = strings.TrimSpace(slug)
	if !connectorSlugPattern.MatchString(slug) {
		writeJSONError(w, http.StatusBadRequest, "Invalid connector slug")
		return
	}
	if err := cs.DeleteConnector(r.Context(), actor.namespace, slug); err != nil {
		writeConnectorStoreError(w, err, msgConnectorNotFound, "")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// CreateBindingHandler handles POST /api/v1/connector-bindings.
func (h *ConnectorHandlers) CreateBindingHandler(w http.ResponseWriter, r *http.Request) {
	cs, ok := h.storeOrError(w)
	if !ok {
		return
	}
	actor, ok := requireConnectorManager(w, r)
	if !ok {
		return
	}
	var req CreateConnectorBindingRequest
	if !decodeConnectorJSON(w, r, &req) {
		return
	}
	req.ConnectorID = strings.TrimSpace(req.ConnectorID)
	req.ConnectorSlug = strings.TrimSpace(req.ConnectorSlug)
	req.TargetType = strings.ToLower(strings.TrimSpace(req.TargetType))
	req.TargetID = strings.TrimSpace(req.TargetID)

	if err := validateConnectorBindingCreate(req); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	created, err := cs.CreateConnectorBinding(r.Context(), CreateConnectorBindingInput{
		ID:            generateID("cbind"),
		Namespace:     actor.namespace,
		ConnectorID:   req.ConnectorID,
		ConnectorSlug: req.ConnectorSlug,
		TargetType:    req.TargetType,
		TargetID:      req.TargetID,
		Rules:         cloneConnectorRules(req.Rules),
		ActorUserID:   actor.principalID,
	})
	if err != nil {
		writeConnectorStoreError(w, err, msgConnectorNotFound, "Connector binding already exists")
		return
	}
	SetAuditResource(r.Context(), created.ID, created.ConnectorSlug)
	writeJSON(w, http.StatusCreated, connectorBindingToResponse(created))
}

// ListBindingsHandler handles GET /api/v1/connector-bindings.
func (h *ConnectorHandlers) ListBindingsHandler(w http.ResponseWriter, r *http.Request) {
	cs, ok := h.storeOrError(w)
	if !ok {
		return
	}
	actor, ok := requireConnectorReader(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	targetType := strings.ToLower(strings.TrimSpace(q.Get("targetType")))
	targetID := strings.TrimSpace(q.Get("targetId"))
	if targetType != "" && !validConnectorTargetTypes[targetType] {
		writeJSONError(w, http.StatusBadRequest, "Invalid targetType")
		return
	}
	items, err := cs.ListConnectorBindings(r.Context(), actor.namespace, ConnectorBindingFilter{
		TargetType: targetType,
		TargetID:   targetID,
	})
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, msgInternalServerError)
		return
	}
	out := ListConnectorBindingsResponse{
		Bindings: make([]ConnectorBindingResponse, 0, len(items)),
	}
	for i := range items {
		out.Bindings = append(out.Bindings, connectorBindingToResponse(&items[i]))
	}
	writeJSON(w, http.StatusOK, out)
}

// DeleteBindingHandler handles DELETE /api/v1/connector-bindings/{id}.
func (h *ConnectorHandlers) DeleteBindingHandler(w http.ResponseWriter, r *http.Request, id string) {
	cs, ok := h.storeOrError(w)
	if !ok {
		return
	}
	actor, ok := requireConnectorManager(w, r)
	if !ok {
		return
	}
	id = strings.TrimSpace(id)
	if id == "" {
		writeJSONError(w, http.StatusBadRequest, "Binding id is required")
		return
	}
	if err := cs.DeleteConnectorBinding(r.Context(), actor.namespace, id); err != nil {
		writeConnectorStoreError(w, err, msgConnectorBindNotFound, "")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ListAuditEventsHandler handles GET /api/v1/connector-audit-events.
func (h *ConnectorHandlers) ListAuditEventsHandler(w http.ResponseWriter, r *http.Request) {
	cs, ok := h.storeOrError(w)
	if !ok {
		return
	}
	actor, ok := requireConnectorReader(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	limit := connectorDefaultLimit
	if raw := strings.TrimSpace(q.Get("limit")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > connectorMaxLimit {
			writeJSONError(w, http.StatusBadRequest, "limit must be between 1 and 99")
			return
		}
		limit = n
	}
	var c resourceCursor
	if raw := strings.TrimSpace(q.Get("cursor")); raw != "" {
		b, err := base64.RawURLEncoding.DecodeString(raw)
		if err != nil || json.Unmarshal(b, &c) != nil || c.ID == "" || c.Time.IsZero() {
			writeJSONError(w, http.StatusBadRequest, "Invalid cursor")
			return
		}
	}
	slug := strings.TrimSpace(q.Get("slug"))
	if slug != "" && !connectorSlugPattern.MatchString(slug) {
		writeJSONError(w, http.StatusBadRequest, "Invalid slug filter")
		return
	}
	filter := ConnectorAuditFilter{
		Slug:       slug,
		TaskID:     strings.TrimSpace(q.Get("taskId")),
		Decision:   strings.TrimSpace(q.Get("decision")),
		Limit:      limit + 1,
		BeforeTime: c.Time,
		BeforeID:   c.ID,
	}
	rows, err := cs.ListConnectorAuditEvents(r.Context(), actor.namespace, filter)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, msgInternalServerError)
		return
	}
	out := ListConnectorAuditEventsResponse{
		Events: make([]ConnectorAuditEventResponse, 0, len(rows)),
	}
	for i := range rows {
		if i == limit {
			out.NextCursor = encodeResourceCursor(rows[i-1].CreatedAt, rows[i-1].ID)
			break
		}
		out.Events = append(out.Events, connectorAuditEventToResponse(&rows[i]))
	}
	writeJSON(w, http.StatusOK, out)
}

func writeConnectorStoreError(w http.ResponseWriter, err error, notFoundMsg, conflictMsg string) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeJSONError(w, http.StatusNotFound, notFoundMsg)
	case errors.Is(err, store.ErrConflict):
		if conflictMsg == "" {
			conflictMsg = "Conflict"
		}
		writeJSONError(w, http.StatusConflict, conflictMsg)
	case errors.Is(err, store.ErrInvalidInput):
		writeJSONError(w, http.StatusBadRequest, err.Error())
	default:
		writeJSONError(w, http.StatusInternalServerError, msgInternalServerError)
	}
}

func validateConnectorCredentialCreate(req CreateConnectorCredentialRequest) error {
	if req.Name == "" {
		return errors.New("name is required")
	}
	if !validConnectorAuthTypes[req.AuthType] {
		return errors.New("authType must be one of bearer, header, query, basic")
	}
	if req.Value == "" {
		return errors.New("value is required")
	}
	if err := validateConnectorAuthHeader(req.HeaderName); err != nil {
		return err
	}
	if req.AuthType == "header" && req.HeaderName == "" {
		return errors.New("headerName is required when authType is header")
	}
	if req.AuthType == "query" && req.QueryParam == "" {
		return errors.New("queryParam is required when authType is query")
	}
	if req.AuthType == "basic" && req.Username == "" {
		return errors.New("username is required when authType is basic")
	}
	return nil
}

func validateConnectorCredentialUpdate(req *UpdateConnectorCredentialRequest) error {
	if req.Name != nil {
		v := strings.TrimSpace(*req.Name)
		if v == "" {
			return errors.New("name must not be empty")
		}
		req.Name = &v
	}
	if req.AuthType != nil {
		v := strings.ToLower(strings.TrimSpace(*req.AuthType))
		if !validConnectorAuthTypes[v] {
			return errors.New("authType must be one of bearer, header, query, basic")
		}
		req.AuthType = &v
	}
	if req.HeaderName != nil {
		v := strings.TrimSpace(*req.HeaderName)
		if err := validateConnectorAuthHeader(v); err != nil {
			return err
		}
		req.HeaderName = &v
	}
	if req.QueryParam != nil {
		v := strings.TrimSpace(*req.QueryParam)
		req.QueryParam = &v
	}
	if req.Username != nil {
		v := strings.TrimSpace(*req.Username)
		req.Username = &v
	}
	if req.Value != nil {
		v := strings.TrimSpace(*req.Value)
		if v == "" {
			return errors.New("value must not be empty")
		}
		req.Value = &v
	}
	return nil
}

func validateConnectorAuthHeader(headerName string) error {
	if headerName == "" {
		return nil
	}
	lower := strings.ToLower(headerName)
	if forbiddenConnectorAuthHeaders[lower] {
		return fmt.Errorf("headerName %q is forbidden", headerName)
	}
	for i := range len(headerName) {
		c := headerName[i]
		if c <= 0x20 || c >= 0x7f || c == ':' {
			return fmt.Errorf("headerName %q contains invalid characters", headerName)
		}
	}
	return nil
}

func validateConnectorCreate(req CreateConnectorRequest) error {
	if !connectorSlugPattern.MatchString(req.Slug) {
		return errors.New("slug must match lowercase alphanumeric DNS label format")
	}
	if err := validateConnectorUpstreamURL(req.UpstreamURL); err != nil {
		return err
	}
	if req.CredentialID == "" {
		return errors.New("credentialId is required")
	}
	if req.RateLimitRPS != nil && *req.RateLimitRPS < 0 {
		return errors.New("rateLimitRps must be non-negative")
	}
	return validateConnectorRules(req.Rules)
}

func validateConnectorUpdate(req *UpdateConnectorRequest) error {
	if req.DisplayName != nil {
		v := strings.TrimSpace(*req.DisplayName)
		req.DisplayName = &v
	}
	if req.Description != nil {
		v := strings.TrimSpace(*req.Description)
		req.Description = &v
	}
	if req.UpstreamURL != nil {
		v := strings.TrimSpace(*req.UpstreamURL)
		if err := validateConnectorUpstreamURL(v); err != nil {
			return err
		}
		req.UpstreamURL = &v
	}
	if req.CredentialID != nil {
		v := strings.TrimSpace(*req.CredentialID)
		if v == "" {
			return errors.New("credentialId must not be empty")
		}
		req.CredentialID = &v
	}
	if req.RateLimitRPS != nil && *req.RateLimitRPS < 0 {
		return errors.New("rateLimitRps must be non-negative")
	}
	if req.Rules != nil {
		return validateConnectorRules(*req.Rules)
	}
	return nil
}

func validateConnectorUpstreamURL(raw string) error {
	if raw == "" {
		return errors.New("upstreamUrl is required")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return errors.New("upstreamUrl is invalid")
	}
	if u.Scheme != "https" {
		return errors.New("upstreamUrl must use https scheme")
	}
	if u.User != nil {
		return errors.New("upstreamUrl must not contain userinfo")
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return errors.New("upstreamUrl must not contain query or fragment")
	}
	if port := u.Port(); port != "" && port != "443" {
		return errors.New("upstreamUrl must use port 443")
	}
	host := strings.ToLower(strings.TrimSpace(u.Hostname()))
	if host == "" {
		return errors.New("upstreamUrl host is required")
	}
	if net.ParseIP(host) != nil {
		return errors.New("upstreamUrl must not use a raw IP address")
	}
	if host == "localhost" {
		return errors.New("upstreamUrl host is forbidden")
	}
	for _, suffix := range forbiddenConnectorHostSuffixes {
		if strings.HasSuffix(host, suffix) {
			return errors.New("upstreamUrl host is forbidden")
		}
	}
	return nil
}

func validateConnectorBindingCreate(req CreateConnectorBindingRequest) error {
	if req.ConnectorID == "" && req.ConnectorSlug == "" {
		return errors.New("connectorId or connectorSlug is required")
	}
	if req.ConnectorSlug != "" && !connectorSlugPattern.MatchString(req.ConnectorSlug) {
		return errors.New("Invalid connectorSlug")
	}
	if !validConnectorTargetTypes[req.TargetType] {
		return errors.New("targetType must be one of agent, task, sandbox, thread")
	}
	if req.TargetID == "" {
		return errors.New("targetId is required")
	}
	return validateConnectorRules(req.Rules)
}

func validateConnectorRules(rules []ConnectorRule) error {
	for i, rule := range rules {
		if len(rule.Methods) == 0 {
			return fmt.Errorf("rules[%d].methods must not be empty", i)
		}
		for _, m := range rule.Methods {
			upper := strings.ToUpper(strings.TrimSpace(m))
			if !validConnectorHTTPMethods[upper] {
				return fmt.Errorf("rules[%d] contains invalid HTTP method %q", i, m)
			}
		}
		if len(rule.Paths) == 0 {
			return fmt.Errorf("rules[%d].paths must not be empty", i)
		}
		for _, p := range rule.Paths {
			if err := validateConnectorRulePath(p); err != nil {
				return fmt.Errorf("rules[%d]: %w", i, err)
			}
		}
	}
	return nil
}

func validateConnectorRulePath(p string) error {
	if !strings.HasPrefix(p, "/") {
		return errors.New("path pattern must start with /")
	}
	lower := strings.ToLower(p)
	if strings.Contains(lower, "%2f") || strings.Contains(lower, "%5c") ||
		strings.Contains(p, "//") || strings.Contains(p, "..") || strings.ContainsAny(p, "?#\\") {
		return errors.New("path pattern contains forbidden sequence")
	}
	for i := range len(p) {
		if p[i] < 0x20 || p[i] == 0x7f {
			return errors.New("path pattern contains control character")
		}
	}
	return nil
}

func cloneConnectorRules(rules []ConnectorRule) []ConnectorRule {
	if rules == nil {
		return []ConnectorRule{}
	}
	out := make([]ConnectorRule, len(rules))
	for i, r := range rules {
		methods := make([]string, len(r.Methods))
		for j, m := range r.Methods {
			methods[j] = strings.ToUpper(strings.TrimSpace(m))
		}
		paths := append([]string(nil), r.Paths...)
		out[i] = ConnectorRule{
			Methods: methods,
			Paths:   paths,
		}
	}
	return out
}

func connectorCredentialToResponse(c *ConnectorCredentialRecord) ConnectorCredentialResponse {
	return ConnectorCredentialResponse{
		ID:           c.ID,
		Namespace:    c.Namespace,
		Name:         c.Name,
		AuthType:     c.AuthType,
		HeaderName:   c.HeaderName,
		HeaderPrefix: c.HeaderPrefix,
		QueryParam:   c.QueryParam,
		Username:     c.Username,
		KeyVersion:   c.KeyVersion,
		LastUsedAt:   c.LastUsedAt,
		CreatedBy:    c.CreatedBy,
		UpdatedBy:    c.UpdatedBy,
		CreatedAt:    c.CreatedAt,
		UpdatedAt:    c.UpdatedAt,
	}
}

func connectorToResponse(c *ConnectorRecord) ConnectorResponse {
	return ConnectorResponse{
		ID:           c.ID,
		Namespace:    c.Namespace,
		Slug:         c.Slug,
		DisplayName:  c.DisplayName,
		Description:  c.Description,
		UpstreamURL:  c.UpstreamURL,
		CredentialID: c.CredentialID,
		Rules:        cloneConnectorRules(c.Rules),
		Enabled:      c.Enabled,
		RateLimitRPS: c.RateLimitRPS,
		CreatedBy:    c.CreatedBy,
		UpdatedBy:    c.UpdatedBy,
		CreatedAt:    c.CreatedAt,
		UpdatedAt:    c.UpdatedAt,
	}
}

func connectorBindingToResponse(b *ConnectorBindingRecord) ConnectorBindingResponse {
	return ConnectorBindingResponse{
		ID:            b.ID,
		Namespace:     b.Namespace,
		ConnectorID:   b.ConnectorID,
		ConnectorSlug: b.ConnectorSlug,
		TargetType:    b.TargetType,
		TargetID:      b.TargetID,
		Rules:         cloneConnectorRules(b.Rules),
		CreatedBy:     b.CreatedBy,
		CreatedAt:     b.CreatedAt,
	}
}

func connectorAuditEventToResponse(e *ConnectorAuditEventRecord) ConnectorAuditEventResponse {
	return ConnectorAuditEventResponse{
		ID:            e.ID,
		Namespace:     e.Namespace,
		ConnectorSlug: e.ConnectorSlug,
		TaskID:        e.TaskID,
		ExecutionID:   e.ExecutionID,
		Method:        e.Method,
		Path:          e.Path,
		Decision:      e.Decision,
		StatusCode:    e.StatusCode,
		Reason:        e.Reason,
		CreatedAt:     e.CreatedAt,
	}
}
