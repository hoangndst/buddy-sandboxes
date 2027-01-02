package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/hoangndst/buddy-sandboxes/internal/connectors"
	"github.com/hoangndst/buddy-sandboxes/internal/store"
	apiv1 "github.com/hoangndst/buddy-sandboxes/pkg/api/v1"
)

const (
	connectorMaxBodyBytes = 256 * 1024
	connectorDefaultLimit = 50
	connectorMaxLimit     = connectors.MaxAuditLimit

	msgConnectorAdminRequired = "Forbidden: namespace admin or owner required"
	msgConnectorInvalidJSON   = "Invalid JSON payload"
	msgConnectorCredNotFound  = "Connector credential not found"
	msgConnectorNotFound      = "Connector not found"
	msgConnectorBindNotFound  = "Connector binding not found"
	msgConnectorStoreUnavail  = "Connector store unavailable"
)

// ConnectorRule aliases connectors.Rule so gateway and broker share one policy schema.
type ConnectorRule = connectors.Rule

// ConnectorToolRule aliases connectors.ToolRule so gateway and broker share one tool policy schema.
type ConnectorToolRule = connectors.ToolRule

// ConnectorCredentialRecord represents connector credential metadata returned by the store.
// Raw secret values and ciphertext are intentionally excluded.
type ConnectorCredentialRecord struct {
	ID             string
	Namespace      string
	Name           string
	AuthType       string
	HeaderName     string
	QueryParam     string
	Username       string
	KeyVersion     int
	OAuthStatus    string
	OAuthExpiresAt *time.Time
	OAuthScope     string
	LastUsedAt     *time.Time
	CreatedBy      string
	UpdatedBy      string
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

// CreateConnectorCredentialInput carries fields to create an encrypted connector credential.
type CreateConnectorCredentialInput struct {
	ID          string
	Namespace   string
	Name        string
	AuthType    string
	HeaderName  string
	QueryParam  string
	Username    string
	Value       string
	ActorUserID string
}

// UpdateConnectorCredentialInput carries fields to update or rotate a connector credential.
type UpdateConnectorCredentialInput struct {
	Name        *string
	AuthType    *string
	HeaderName  *string
	QueryParam  *string
	Username    *string
	Value       *string
	ActorUserID string
}

// ConnectorRecord represents a declarative connector definition returned by the store.
type ConnectorRecord struct {
	ID                string
	Namespace         string
	Slug              string
	DisplayName       string
	Description       string
	IconKey           string
	IconURL           string
	UpstreamURL       string
	CredentialID      string
	CatalogSlug       string
	Kind              string
	Rules             []ConnectorRule
	AllowedTools      []ConnectorToolRule
	Enabled           bool
	RateLimitRPS      *int
	ToolLoadingMode   string
	ToolsCount        int
	ToolsDiscoveredAt *time.Time
	CreatedBy         string
	UpdatedBy         string
	CreatedAt         time.Time
	UpdatedAt         time.Time
}

// CreateConnectorInput carries fields to create a declarative connector.
type CreateConnectorInput struct {
	ID              string
	Namespace       string
	Slug            string
	DisplayName     string
	Description     string
	IconKey         string
	IconURL         string
	UpstreamURL     string
	CredentialID    string
	CatalogSlug     string
	Kind            string
	ToolLoadingMode string
	Rules           []ConnectorRule
	AllowedTools    []ConnectorToolRule
	Enabled         bool
	RateLimitRPS    *int
	ActorUserID     string
}

// UpdateConnectorInput carries fields to patch an existing connector.
type UpdateConnectorInput struct {
	DisplayName     *string
	Description     *string
	IconKey         *string
	IconURL         *string
	UpstreamURL     *string
	CredentialID    *string
	Kind            *string
	ToolLoadingMode *string
	Rules           *[]ConnectorRule
	AllowedTools    *[]ConnectorToolRule
	Enabled         *bool
	RateLimitRPS    *int
	ActorUserID     string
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
	AllowedTools  []ConnectorToolRule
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
	AllowedTools  []ConnectorToolRule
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
	Slug     string
	TaskID   string
	Decision string
	Limit    int
	Cursor   string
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

	ListConnectorAuditEvents(ctx context.Context, namespace string, filter ConnectorAuditFilter) ([]ConnectorAuditEventRecord, string, error)
}

type connectorStore = ConnectorStore

// ConnectorCredentialResponse is the public JSON view of a connector credential.
// It never exposes raw secret values or ciphertext.
type ConnectorCredentialResponse struct {
	ID             string     `json:"id"`
	Namespace      string     `json:"namespace"`
	Name           string     `json:"name"`
	AuthType       string     `json:"authType"`
	HeaderName     string     `json:"headerName,omitempty"`
	QueryParam     string     `json:"queryParam,omitempty"`
	Username       string     `json:"username,omitempty"`
	KeyVersion     int        `json:"keyVersion"`
	OAuthStatus    string     `json:"oauthStatus,omitempty"`
	OAuthExpiresAt *time.Time `json:"oauthExpiresAt,omitempty"`
	OAuthScope     string     `json:"oauthScope,omitempty"`
	LastUsedAt     *time.Time `json:"lastUsedAt,omitempty"`
	CreatedBy      string     `json:"createdBy,omitempty"`
	UpdatedBy      string     `json:"updatedBy,omitempty"`
	CreatedAt      time.Time  `json:"createdAt"`
	UpdatedAt      time.Time  `json:"updatedAt"`
}

// CreateConnectorCredentialRequest is the payload for POST /api/v1/connector-credentials.
type CreateConnectorCredentialRequest struct {
	Name       string `json:"name"`
	AuthType   string `json:"authType"`
	HeaderName string `json:"headerName,omitempty"`
	QueryParam string `json:"queryParam,omitempty"`
	Username   string `json:"username,omitempty"`
	Value      string `json:"value"`
}

// UpdateConnectorCredentialRequest is the payload for PATCH /api/v1/connector-credentials/{id}.
type UpdateConnectorCredentialRequest struct {
	Name       *string `json:"name,omitempty"`
	AuthType   *string `json:"authType,omitempty"`
	HeaderName *string `json:"headerName,omitempty"`
	QueryParam *string `json:"queryParam,omitempty"`
	Username   *string `json:"username,omitempty"`
	Value      *string `json:"value,omitempty"`
}

// ListConnectorCredentialsResponse wraps connector credential metadata responses.
type ListConnectorCredentialsResponse struct {
	Credentials []ConnectorCredentialResponse `json:"credentials"`
}

// ConnectorResponse is the public JSON view of a declarative connector.
type ConnectorResponse struct {
	ID                string              `json:"id"`
	Namespace         string              `json:"namespace"`
	Slug              string              `json:"slug"`
	DisplayName       string              `json:"displayName,omitempty"`
	Description       string              `json:"description,omitempty"`
	IconKey           string              `json:"iconKey,omitempty"`
	IconURL           string              `json:"iconUrl,omitempty"`
	UpstreamURL       string              `json:"upstreamUrl"`
	CredentialID      string              `json:"credentialId"`
	CatalogSlug       string              `json:"catalogSlug,omitempty"`
	Kind              string              `json:"kind"`
	ToolLoadingMode   string              `json:"toolLoadingMode"`
	ToolsCount        int                 `json:"toolsCount"`
	ToolsDiscoveredAt *time.Time          `json:"toolsDiscoveredAt,omitempty"`
	Rules             []ConnectorRule     `json:"rules"`
	AllowedTools      []ConnectorToolRule `json:"allowedTools"`
	Enabled           bool                `json:"enabled"`
	RateLimitRPS      *int                `json:"rateLimitRps,omitempty"`
	CreatedBy         string              `json:"createdBy,omitempty"`
	UpdatedBy         string              `json:"updatedBy,omitempty"`
	CreatedAt         time.Time           `json:"createdAt"`
	UpdatedAt         time.Time           `json:"updatedAt"`
}

// CreateConnectorRequest is the payload for POST /api/v1/connectors.
type CreateConnectorRequest struct {
	Slug            string              `json:"slug"`
	DisplayName     string              `json:"displayName,omitempty"`
	Description     string              `json:"description,omitempty"`
	IconKey         string              `json:"iconKey,omitempty"`
	IconURL         string              `json:"iconUrl,omitempty"`
	UpstreamURL     string              `json:"upstreamUrl"`
	CredentialID    string              `json:"credentialId"`
	CatalogSlug     string              `json:"catalogSlug,omitempty"`
	Kind            string              `json:"kind,omitempty"`
	ToolLoadingMode string              `json:"toolLoadingMode,omitempty"`
	Rules           []ConnectorRule     `json:"rules,omitempty"`
	AllowedTools    []ConnectorToolRule `json:"allowedTools,omitempty"`
	Enabled         *bool               `json:"enabled,omitempty"`
	RateLimitRPS    *int                `json:"rateLimitRps,omitempty"`
}

// UpdateConnectorRequest is the payload for PATCH /api/v1/connectors/{slug}.
type UpdateConnectorRequest struct {
	DisplayName     *string              `json:"displayName,omitempty"`
	Description     *string              `json:"description,omitempty"`
	IconKey         *string              `json:"iconKey,omitempty"`
	IconURL         *string              `json:"iconUrl,omitempty"`
	UpstreamURL     *string              `json:"upstreamUrl,omitempty"`
	CredentialID    *string              `json:"credentialId,omitempty"`
	CatalogSlug     *string              `json:"catalogSlug,omitempty"`
	Kind            *string              `json:"kind,omitempty"`
	ToolLoadingMode *string              `json:"toolLoadingMode,omitempty"`
	Rules           *[]ConnectorRule     `json:"rules,omitempty"`
	AllowedTools    *[]ConnectorToolRule `json:"allowedTools,omitempty"`
	Enabled         *bool                `json:"enabled,omitempty"`
	RateLimitRPS    *int                 `json:"rateLimitRps,omitempty"`
}

// ListConnectorsResponse wraps connector list responses.
type ListConnectorsResponse struct {
	Connectors []ConnectorResponse `json:"connectors"`
}

// ConnectorBindingResponse is the public JSON view of a connector binding.
type ConnectorBindingResponse struct {
	ID            string              `json:"id"`
	Namespace     string              `json:"namespace"`
	ConnectorID   string              `json:"connectorId"`
	ConnectorSlug string              `json:"connectorSlug"`
	TargetType    string              `json:"targetType"`
	TargetID      string              `json:"targetId"`
	Rules         []ConnectorRule     `json:"rules"`
	AllowedTools  []ConnectorToolRule `json:"allowedTools"`
	CreatedBy     string              `json:"createdBy,omitempty"`
	CreatedAt     time.Time           `json:"createdAt"`
}

// CreateConnectorBindingRequest is the payload for POST /api/v1/connector-bindings.
type CreateConnectorBindingRequest struct {
	ConnectorID   string              `json:"connectorId,omitempty"`
	ConnectorSlug string              `json:"connectorSlug,omitempty"`
	TargetType    string              `json:"targetType"`
	TargetID      string              `json:"targetId"`
	Rules         []ConnectorRule     `json:"rules,omitempty"`
	AllowedTools  []ConnectorToolRule `json:"allowedTools,omitempty"`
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

// ConnectorSecretResolver decrypts a namespace-owned connector credential for server-side discovery.
type ConnectorSecretResolver interface {
	ResolveSecret(ctx context.Context, namespace, credentialID string) (connectors.CredentialSecret, error)
}

// ConnectorToolCacheWriter persists unfiltered discovered MCP tool catalogs.
type ConnectorToolCacheWriter interface {
	ReplaceDiscoveredTools(ctx context.Context, namespace, connectorID string, tools []connectors.DiscoveredTool) error
}

type discoverInflightCall struct {
	done  chan struct{}
	tools []connectors.DiscoveredTool
	err   error
}

// ConnectorHandlers serves control-plane HTTP CRUD endpoints for connectors.
type ConnectorHandlers struct {
	store                    connectorStore
	catalogStore             ConnectorCatalogStore
	secretResolver           ConnectorSecretResolver
	discoverOpts             connectors.DiscoverOptions
	requireCatalog           bool
	oauthStore               ConnectorOAuthStore
	oauthCallbackURL         string
	oauthUIRedirectURL       string
	oauthUIRedirectAllowlist []string
	oauthClientOpts          connectors.OAuthClientOptions
	discoverMu               sync.Mutex
	discoverInflight         map[string]*discoverInflightCall
}

// NewConnectorHandlers creates a new ConnectorHandlers backed by the given store.
func NewConnectorHandlers(s connectorStore) *ConnectorHandlers {
	return &ConnectorHandlers{store: s}
}

// LoadConnectorsRequireCatalogFromEnv parses CONNECTORS_REQUIRE_CATALOG (default false).
func LoadConnectorsRequireCatalogFromEnv() bool {
	raw := strings.TrimSpace(os.Getenv("CONNECTORS_REQUIRE_CATALOG"))
	if raw == "" {
		return false
	}
	v, err := strconv.ParseBool(raw)
	if err != nil {
		return false
	}
	return v
}

// SetRequireCatalog enforces catalog-backed connectors on POST and locks immutable fields on PATCH.
func (h *ConnectorHandlers) SetRequireCatalog(required bool) {
	if h != nil {
		h.requireCatalog = required
	}
}

// SetCatalogStore enables template pre-population when creating connectors with catalogSlug.
func (h *ConnectorHandlers) SetCatalogStore(cs ConnectorCatalogStore) {
	if h != nil {
		h.catalogStore = cs
	}
}

// SetSecretResolver configures credential decryption for admin MCP tool discovery.
func (h *ConnectorHandlers) SetSecretResolver(r ConnectorSecretResolver) {
	if h != nil {
		h.secretResolver = r
	}
}

// SetDiscoverOptions overrides outbound discovery options (primarily for unit tests).
func (h *ConnectorHandlers) SetDiscoverOptions(opts connectors.DiscoverOptions) {
	if h != nil {
		h.discoverOpts = opts
	}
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
		sr.Post("/oauth/disconnect", func(w http.ResponseWriter, r *http.Request) {
			h.DisconnectConnectorOAuthHandler(w, r, chi.URLParam(r, "id"))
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
		sr.Post("/discover-tools", func(w http.ResponseWriter, r *http.Request) {
			h.DiscoverConnectorToolsHandler(w, r, chi.URLParam(r, "slug"))
		})
		sr.Post("/oauth/start", func(w http.ResponseWriter, r *http.Request) {
			h.StartConnectorOAuthHandler(w, r, chi.URLParam(r, "slug"))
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

	if err := validateConnectorCredentialCreate(req); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}

	created, err := cs.CreateConnectorCredential(r.Context(), CreateConnectorCredentialInput{
		ID:          generateID("ccred"),
		Namespace:   actor.namespace,
		Name:        req.Name,
		AuthType:    req.AuthType,
		HeaderName:  req.HeaderName,
		QueryParam:  req.QueryParam,
		Username:    req.Username,
		Value:       req.Value,
		ActorUserID: actor.principalID,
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
		Name:        req.Name,
		AuthType:    req.AuthType,
		HeaderName:  req.HeaderName,
		QueryParam:  req.QueryParam,
		Username:    req.Username,
		Value:       req.Value,
		ActorUserID: actor.principalID,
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
	req.IconKey = strings.TrimSpace(req.IconKey)
	req.IconURL = strings.TrimSpace(req.IconURL)
	req.UpstreamURL = strings.TrimSpace(req.UpstreamURL)
	req.CredentialID = strings.TrimSpace(req.CredentialID)
	req.CatalogSlug = strings.ToLower(strings.TrimSpace(req.CatalogSlug))
	req.Kind = strings.ToLower(strings.TrimSpace(req.Kind))

	var catalogTmpl *store.ConnectorCatalogEntry
	if h.requireCatalog {
		if req.CatalogSlug == "" {
			writeJSONError(w, http.StatusBadRequest, "catalogSlug is required when CONNECTORS_REQUIRE_CATALOG is enabled")
			return
		}
		if h.catalogStore == nil {
			writeJSONError(w, http.StatusServiceUnavailable, "Connector catalog store unavailable")
			return
		}
		tmpl, err := h.catalogStore.GetConnectorCatalogBySlug(r.Context(), req.CatalogSlug, true)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				writeJSONError(w, http.StatusNotFound, "Catalog template not found")
				return
			}
			writeJSONError(w, http.StatusInternalServerError, msgInternalServerError)
			return
		}
		if !tmpl.Enabled {
			writeJSONError(w, http.StatusForbidden, "Catalog template is disabled")
			return
		}
		if req.Kind == "" {
			req.Kind = tmpl.Kind
		} else if req.Kind != tmpl.Kind {
			writeJSONError(w, http.StatusBadRequest, "kind must match catalog template")
			return
		}
		if tmpl.DefaultUpstreamURL != "" {
			if req.UpstreamURL == "" {
				req.UpstreamURL = tmpl.DefaultUpstreamURL
			} else if !sameCatalogUpstreamURL(req.UpstreamURL, tmpl.DefaultUpstreamURL) {
				writeJSONError(w, http.StatusBadRequest, "upstreamUrl must match catalog template defaultUpstreamUrl")
				return
			}
		}
		if err := verifyCatalogCredentialAuthType(r.Context(), cs, actor.namespace, req.CredentialID, tmpl.DefaultAuthType); err != nil {
			writeJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
		catalogTmpl = tmpl
		applyCatalogDefaults(&req, tmpl)
	} else if req.CatalogSlug != "" && h.catalogStore != nil {
		tmpl, err := h.catalogStore.GetConnectorCatalogBySlug(r.Context(), req.CatalogSlug, false)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				writeJSONError(w, http.StatusNotFound, "Catalog template not found")
				return
			}
			writeJSONError(w, http.StatusInternalServerError, msgInternalServerError)
			return
		}
		catalogTmpl = tmpl
		applyCatalogDefaults(&req, tmpl)
	}
	if req.Kind == "" {
		req.Kind = connectors.KindHTTP
	}

	if err := validateConnectorCreate(req); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}

	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	created, err := cs.CreateConnector(r.Context(), CreateConnectorInput{
		ID:              generateID("conn"),
		Namespace:       actor.namespace,
		Slug:            req.Slug,
		DisplayName:     req.DisplayName,
		Description:     req.Description,
		IconKey:         req.IconKey,
		IconURL:         req.IconURL,
		UpstreamURL:     req.UpstreamURL,
		CredentialID:    req.CredentialID,
		CatalogSlug:     req.CatalogSlug,
		Kind:            req.Kind,
		ToolLoadingMode: req.ToolLoadingMode,
		Rules:           cloneConnectorRules(req.Rules),
		AllowedTools:    cloneConnectorToolRules(req.AllowedTools),
		Enabled:         enabled,
		RateLimitRPS:    req.RateLimitRPS,
		ActorUserID:     actor.principalID,
	})
	if err != nil {
		writeConnectorStoreError(w, err, msgConnectorCredNotFound, "Connector with this slug already exists")
		return
	}
	if catalogTmpl != nil && created.IconKey == "" && created.IconURL == "" {
		created.IconKey = catalogTmpl.IconKey
		created.IconURL = catalogTmpl.IconURL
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
	if connectors.ValidateSlug(slug) != nil {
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
	if connectors.ValidateSlug(slug) != nil {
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
	if h.requireCatalog {
		if req.UpstreamURL != nil || req.Kind != nil || req.CatalogSlug != nil {
			writeJSONError(w, http.StatusForbidden, "Cannot modify upstreamUrl, kind, or catalogSlug when CONNECTORS_REQUIRE_CATALOG is enabled")
			return
		}
		if req.CredentialID != nil && h.catalogStore != nil {
			existing, err := cs.GetConnectorBySlug(r.Context(), actor.namespace, slug)
			if err != nil {
				writeConnectorStoreError(w, err, msgConnectorNotFound, "")
				return
			}
			if existing.CatalogSlug != "" {
				if tmpl, err := h.catalogStore.GetConnectorCatalogBySlug(r.Context(), existing.CatalogSlug, true); err == nil {
					if err := verifyCatalogCredentialAuthType(r.Context(), cs, actor.namespace, *req.CredentialID, tmpl.DefaultAuthType); err != nil {
						writeJSONError(w, http.StatusBadRequest, err.Error())
						return
					}
				}
			}
		}
	}
	var rules *[]ConnectorRule
	if req.Rules != nil {
		cp := cloneConnectorRules(*req.Rules)
		rules = &cp
	}
	var allowedTools *[]ConnectorToolRule
	if req.AllowedTools != nil {
		cp := cloneConnectorToolRules(*req.AllowedTools)
		allowedTools = &cp
	}
	updated, err := cs.UpdateConnector(r.Context(), actor.namespace, slug, UpdateConnectorInput{
		DisplayName:     req.DisplayName,
		Description:     req.Description,
		IconKey:         req.IconKey,
		IconURL:         req.IconURL,
		UpstreamURL:     req.UpstreamURL,
		CredentialID:    req.CredentialID,
		Kind:            req.Kind,
		ToolLoadingMode: req.ToolLoadingMode,
		Rules:           rules,
		AllowedTools:    allowedTools,
		Enabled:         req.Enabled,
		RateLimitRPS:    req.RateLimitRPS,
		ActorUserID:     actor.principalID,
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
	if connectors.ValidateSlug(slug) != nil {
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
		AllowedTools:  cloneConnectorToolRules(req.AllowedTools),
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
	if targetType != "" && connectors.ValidateTargetType(targetType) != nil {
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
			writeJSONError(w, http.StatusBadRequest, "limit must be between 1 and "+strconv.Itoa(connectorMaxLimit))
			return
		}
		limit = n
	}
	cursor := strings.TrimSpace(q.Get("cursor"))
	if cursor != "" {
		if _, _, err := connectors.DecodeAuditCursor(cursor); err != nil {
			writeJSONError(w, http.StatusBadRequest, "Invalid cursor")
			return
		}
	}
	slug := strings.TrimSpace(q.Get("slug"))
	if slug != "" && connectors.ValidateSlug(slug) != nil {
		writeJSONError(w, http.StatusBadRequest, "Invalid slug filter")
		return
	}
	filter := ConnectorAuditFilter{
		Slug:     slug,
		TaskID:   strings.TrimSpace(q.Get("taskId")),
		Decision: strings.TrimSpace(q.Get("decision")),
		Limit:    limit,
		Cursor:   cursor,
	}
	rows, nextCursor, err := cs.ListConnectorAuditEvents(r.Context(), actor.namespace, filter)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, msgInternalServerError)
		return
	}
	out := ListConnectorAuditEventsResponse{
		Events:     make([]ConnectorAuditEventResponse, 0, len(rows)),
		NextCursor: nextCursor,
	}
	for i := range rows {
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
	requireSecret := req.AuthType != connectors.AuthOAuth2
	return connectors.ValidateCredentialInput(req.AuthType, req.HeaderName, req.QueryParam, req.Username, req.Value, requireSecret)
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
		switch v {
		case connectors.AuthBearer, connectors.AuthHeader, connectors.AuthQuery, connectors.AuthBasic, connectors.AuthPathToken:
		case connectors.AuthOAuth2:
			return errors.New("authType cannot be changed to oauth2")
		default:
			return errors.New("authType must be one of bearer, header, query, basic, path_token")
		}
		req.AuthType = &v
	}
	if req.HeaderName != nil {
		v := strings.TrimSpace(*req.HeaderName)
		if v != "" {
			if err := connectors.ValidateHeaderName(v); err != nil {
				return err
			}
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
	if req.Value != nil && *req.Value == "" {
		return errors.New("value must not be empty")
	}
	return nil
}

func applyCatalogDefaults(req *CreateConnectorRequest, tmpl *store.ConnectorCatalogEntry) {
	if req.Kind == "" {
		req.Kind = tmpl.Kind
	}
	if req.UpstreamURL == "" {
		req.UpstreamURL = tmpl.DefaultUpstreamURL
	}
	if req.DisplayName == "" {
		req.DisplayName = tmpl.DisplayName
	}
	if req.Description == "" {
		req.Description = tmpl.Description
	}
	if len(req.Rules) == 0 && len(tmpl.SuggestedRules) > 0 {
		var suggested []ConnectorRule
		if err := json.Unmarshal(tmpl.SuggestedRules, &suggested); err == nil {
			req.Rules = suggested
		}
	}
	if len(req.AllowedTools) == 0 && len(tmpl.SuggestedAllowedTools) > 0 {
		var suggested []ConnectorToolRule
		if err := json.Unmarshal(tmpl.SuggestedAllowedTools, &suggested); err == nil {
			req.AllowedTools = suggested
		}
	}
}

func sameCatalogUpstreamURL(a, b string) bool {
	return strings.TrimRight(strings.TrimSpace(a), "/") == strings.TrimRight(strings.TrimSpace(b), "/")
}

func verifyCatalogCredentialAuthType(ctx context.Context, cs connectorStore, namespace, credentialID, defaultAuthType string) error {
	if credentialID == "" || defaultAuthType == "" {
		return nil
	}
	creds, err := cs.ListConnectorCredentials(ctx, namespace)
	if err != nil {
		return err
	}
	for i := range creds {
		if creds[i].ID != credentialID {
			continue
		}
		if defaultAuthType == platformMCPAuthTypeNone {
			return errors.New("credentialId is not allowed for catalog template with defaultAuthType none")
		}
		if !strings.EqualFold(creds[i].AuthType, defaultAuthType) {
			return errors.New("credential authType must match catalog template defaultAuthType")
		}
		return nil
	}
	return nil
}

func validateConnectorCreate(req CreateConnectorRequest) error {
	if err := connectors.ValidateSlug(req.Slug); err != nil {
		return err
	}
	if err := connectors.ValidateIconKey(req.IconKey); err != nil {
		return err
	}
	if err := connectors.ValidateIconURL(req.IconURL); err != nil {
		return err
	}
	if _, err := connectors.ValidateUpstreamURL(req.UpstreamURL); err != nil {
		return err
	}
	if req.CredentialID == "" {
		return errors.New("credentialId is required")
	}
	if err := connectors.ValidateKind(req.Kind); err != nil {
		return err
	}
	mode, err := connectors.ValidateToolLoadingMode(req.ToolLoadingMode)
	if err != nil {
		return err
	}
	req.ToolLoadingMode = mode
	if req.RateLimitRPS != nil && *req.RateLimitRPS < 0 {
		return errors.New("rateLimitRps must be non-negative")
	}
	if err := connectors.ValidateRules(req.Rules); err != nil {
		return err
	}
	return connectors.ValidateToolRules(req.AllowedTools)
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
	if req.IconKey != nil {
		v := strings.TrimSpace(*req.IconKey)
		if err := connectors.ValidateIconKey(v); err != nil {
			return err
		}
		req.IconKey = &v
	}
	if req.IconURL != nil {
		v := strings.TrimSpace(*req.IconURL)
		if err := connectors.ValidateIconURL(v); err != nil {
			return err
		}
		req.IconURL = &v
	}
	if req.UpstreamURL != nil {
		v := strings.TrimSpace(*req.UpstreamURL)
		if _, err := connectors.ValidateUpstreamURL(v); err != nil {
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
	if req.Kind != nil {
		v := strings.ToLower(strings.TrimSpace(*req.Kind))
		if err := connectors.ValidateKind(v); err != nil {
			return err
		}
		req.Kind = &v
	}
	if req.ToolLoadingMode != nil {
		v, err := connectors.ValidateToolLoadingMode(*req.ToolLoadingMode)
		if err != nil {
			return err
		}
		req.ToolLoadingMode = &v
	}
	if req.RateLimitRPS != nil && *req.RateLimitRPS < 0 {
		return errors.New("rateLimitRps must be non-negative")
	}
	if req.Rules != nil {
		if err := connectors.ValidateRules(*req.Rules); err != nil {
			return err
		}
	}
	if req.AllowedTools != nil {
		if err := connectors.ValidateToolRules(*req.AllowedTools); err != nil {
			return err
		}
	}
	return nil
}

func validateConnectorBindingCreate(req CreateConnectorBindingRequest) error {
	if req.ConnectorID == "" && req.ConnectorSlug == "" {
		return errors.New("connectorId or connectorSlug is required")
	}
	if req.ConnectorSlug != "" {
		if err := connectors.ValidateSlug(req.ConnectorSlug); err != nil {
			return err
		}
	}
	if err := connectors.ValidateTargetType(req.TargetType); err != nil {
		return err
	}
	if req.TargetID == "" {
		return errors.New("targetId is required")
	}
	if err := connectors.ValidateRules(req.Rules); err != nil {
		return err
	}
	return connectors.ValidateToolRules(req.AllowedTools)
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
		out[i] = ConnectorRule{
			Methods:     methods,
			PathPattern: r.PathPattern,
			Effect:      r.Effect,
		}
	}
	return out
}

func cloneConnectorToolRules(rules []ConnectorToolRule) []ConnectorToolRule {
	if rules == nil {
		return []ConnectorToolRule{}
	}
	out := make([]ConnectorToolRule, len(rules))
	copy(out, rules)
	return out
}

func connectorCredentialToResponse(c *ConnectorCredentialRecord) ConnectorCredentialResponse {
	return ConnectorCredentialResponse{
		ID:             c.ID,
		Namespace:      c.Namespace,
		Name:           c.Name,
		AuthType:       c.AuthType,
		HeaderName:     c.HeaderName,
		QueryParam:     c.QueryParam,
		Username:       c.Username,
		KeyVersion:     c.KeyVersion,
		OAuthStatus:    c.OAuthStatus,
		OAuthExpiresAt: c.OAuthExpiresAt,
		OAuthScope:     c.OAuthScope,
		LastUsedAt:     c.LastUsedAt,
		CreatedBy:      c.CreatedBy,
		UpdatedBy:      c.UpdatedBy,
		CreatedAt:      c.CreatedAt,
		UpdatedAt:      c.UpdatedAt,
	}
}

func connectorToResponse(c *ConnectorRecord) ConnectorResponse {
	kind := c.Kind
	if kind == "" {
		kind = connectors.KindHTTP
	}
	toolLoadingMode := c.ToolLoadingMode
	if toolLoadingMode == "" {
		toolLoadingMode = connectors.ToolLoadingModeAuto
	}
	return ConnectorResponse{
		ID:                c.ID,
		Namespace:         c.Namespace,
		Slug:              c.Slug,
		DisplayName:       c.DisplayName,
		Description:       c.Description,
		IconKey:           c.IconKey,
		IconURL:           c.IconURL,
		UpstreamURL:       c.UpstreamURL,
		CredentialID:      c.CredentialID,
		CatalogSlug:       c.CatalogSlug,
		Kind:              kind,
		ToolLoadingMode:   toolLoadingMode,
		ToolsCount:        c.ToolsCount,
		ToolsDiscoveredAt: c.ToolsDiscoveredAt,
		Rules:             cloneConnectorRules(c.Rules),
		AllowedTools:      cloneConnectorToolRules(c.AllowedTools),
		Enabled:           c.Enabled,
		RateLimitRPS:      c.RateLimitRPS,
		CreatedBy:         c.CreatedBy,
		UpdatedBy:         c.UpdatedBy,
		CreatedAt:         c.CreatedAt,
		UpdatedAt:         c.UpdatedAt,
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
		AllowedTools:  cloneConnectorToolRules(b.AllowedTools),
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

// DiscoverConnectorToolsHandler handles POST /api/v1/connectors/{slug}/discover-tools.
// Restricted to namespace owner/admin. Performs ephemeral initialize + tools/list + DELETE
// using the connector's decrypted credential and never modifies allowed_tools.
func (h *ConnectorHandlers) DiscoverConnectorToolsHandler(w http.ResponseWriter, r *http.Request, slug string) {
	cs, ok := h.storeOrError(w)
	if !ok {
		return
	}
	actor, ok := requireConnectorManager(w, r)
	if !ok {
		return
	}
	conn, err := cs.GetConnectorBySlug(r.Context(), actor.namespace, strings.TrimSpace(slug))
	if err != nil {
		writeConnectorStoreError(w, err, msgConnectorNotFound, "")
		return
	}
	if conn.Kind != connectors.KindMCP {
		writeJSONError(w, http.StatusBadRequest, "Tool discovery is only supported for MCP connectors (kind=mcp)")
		return
	}
	discovered, err := h.discoverAndCacheConnector(r.Context(), conn)
	if err != nil {
		writeJSONError(w, http.StatusBadGateway, err.Error())
		return
	}
	tools := make([]apiv1.DiscoveredTool, 0, len(discovered))
	for _, t := range discovered {
		var ann *apiv1.DiscoveredToolAnnotations
		if t.Annotations != nil {
			ann = &apiv1.DiscoveredToolAnnotations{
				ReadOnlyHint:    t.Annotations.ReadOnlyHint,
				DestructiveHint: t.Annotations.DestructiveHint,
				IdempotentHint:  t.Annotations.IdempotentHint,
				OpenWorldHint:   t.Annotations.OpenWorldHint,
			}
		}
		tools = append(tools, apiv1.DiscoveredTool{
			Name:            t.Name,
			Description:     t.Description,
			InputSchema:     t.InputSchema,
			Annotations:     ann,
			SchemaDigest:    t.SchemaDigest,
			SuggestedEffect: t.SuggestedEffect,
		})
	}
	writeJSON(w, http.StatusOK, apiv1.DiscoverToolsResponse{Tools: tools})
}

// DiscoverAndCacheConnectorTools runs singleflight unfiltered MCP tool discovery for a connector
// and persists the result when the backing store implements ConnectorToolCacheWriter.
func (h *ConnectorHandlers) DiscoverAndCacheConnectorTools(ctx context.Context, namespace, connectorID string) ([]connectors.DiscoveredTool, error) {
	if h == nil || h.store == nil {
		return nil, errors.New(msgConnectorStoreUnavail)
	}
	conns, err := h.store.ListConnectors(ctx, namespace)
	if err != nil {
		return nil, err
	}
	var target *ConnectorRecord
	for i := range conns {
		if conns[i].ID == connectorID {
			target = &conns[i]
			break
		}
	}
	if target == nil {
		return nil, connectors.ErrNotFound
	}
	if target.Kind != connectors.KindMCP {
		return nil, fmt.Errorf("%w: tool discovery is only supported for MCP connectors", connectors.ErrInvalidInput)
	}
	return h.discoverAndCacheConnector(ctx, target)
}

func (h *ConnectorHandlers) discoverAndCacheConnector(ctx context.Context, conn *ConnectorRecord) ([]connectors.DiscoveredTool, error) {
	key := conn.Namespace + "\x00" + conn.ID
	h.discoverMu.Lock()
	if h.discoverInflight == nil {
		h.discoverInflight = make(map[string]*discoverInflightCall)
	}
	call, ok := h.discoverInflight[key]
	if !ok {
		call = &discoverInflightCall{done: make(chan struct{})}
		h.discoverInflight[key] = call
		connCopy := *conn
		discCtx, discCancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
		go func() {
			defer func() {
				discCancel()
				h.discoverMu.Lock()
				delete(h.discoverInflight, key)
				h.discoverMu.Unlock()
				close(call.done)
			}()

			var secret connectors.CredentialSecret
			if strings.TrimSpace(connCopy.CredentialID) != "" {
				if h.secretResolver == nil {
					call.err = errors.New("Connector credential resolver unavailable")
					return
				}
				var resolveErr error
				secret, resolveErr = h.secretResolver.ResolveSecret(discCtx, connCopy.Namespace, connCopy.CredentialID)
				if resolveErr != nil {
					call.err = errors.New("Failed to resolve connector credential")
					return
				}
			}
			discovered, err := connectors.DiscoverTools(discCtx, connectors.Connector{
				ID:           connCopy.ID,
				Namespace:    connCopy.Namespace,
				Slug:         connCopy.Slug,
				UpstreamURL:  connCopy.UpstreamURL,
				CredentialID: connCopy.CredentialID,
				Kind:         connCopy.Kind,
			}, secret, h.discoverOpts)
			if err != nil {
				call.err = errors.New(connectors.ScrubSecrets(err.Error(), []string{secret.Value}))
				return
			}
			if writer, ok := h.store.(ConnectorToolCacheWriter); ok {
				persistCtx, cancel := context.WithTimeout(context.WithoutCancel(discCtx), 10*time.Second)
				if pErr := writer.ReplaceDiscoveredTools(persistCtx, connCopy.Namespace, connCopy.ID, discovered); pErr != nil {
					slog.Warn("failed to persist discovered connector tools",
						"namespace", connCopy.Namespace,
						"connector", connCopy.Slug,
						"err", pErr,
					)
				}
				cancel()
			}
			call.tools = discovered
		}()
	}
	h.discoverMu.Unlock()

	select {
	case <-call.done:
		return call.tools, call.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}
