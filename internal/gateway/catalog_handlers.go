package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/hoangndst/buddy-sandboxes/internal/connectors"
	"github.com/hoangndst/buddy-sandboxes/internal/identity"
	"github.com/hoangndst/buddy-sandboxes/internal/plugins"
	"github.com/hoangndst/buddy-sandboxes/internal/store"
	apiv1 "github.com/hoangndst/buddy-sandboxes/pkg/api/v1"
)

const (
	catalogMaxBodyBytes      = 256 * 1024
	defaultSyncRef           = "main"
	catalogOAuthProbeLimit   = 5 * time.Second
	bulkImportMaxWorkers     = 3
	bulkImportMaxItems       = 50
	bulkImportStatusImported = "imported"
	bulkImportStatusUpdated  = "updated"
	bulkImportStatusSkipped  = "skipped"
	bulkImportStatusFailed   = "failed"
)

// ConnectorCatalogStore defines persistence operations for platform connector catalog templates.
type ConnectorCatalogStore interface {
	ListConnectorCatalog(ctx context.Context, category string, includeDisabled bool) ([]store.ConnectorCatalogEntry, error)
	GetConnectorCatalogBySlug(ctx context.Context, slug string, includeDisabled bool) (*store.ConnectorCatalogEntry, error)
	CreateConnectorCatalog(ctx context.Context, entry store.ConnectorCatalogEntry) (*store.ConnectorCatalogEntry, error)
	UpsertConnectorCatalog(ctx context.Context, entry store.ConnectorCatalogEntry) (*store.ConnectorCatalogEntry, error)
	UpdateConnectorCatalog(ctx context.Context, slug string, patch store.ConnectorCatalogPatch) (*store.ConnectorCatalogEntry, error)
	DeleteConnectorCatalog(ctx context.Context, slug string, force bool) error
}

// CatalogOAuthClientStore encrypts and reads platform-level default OAuth client secrets on connector_catalog.
type CatalogOAuthClientStore interface {
	SetCatalogOAuthClientSecret(ctx context.Context, slug, secret string) error
	GetCatalogOAuthClient(ctx context.Context, slug string) (clientID, clientSecret, scope string, err error)
}

// CatalogHandlers serves public catalog read endpoints and admin catalog/plugin import endpoints.
type CatalogHandlers struct {
	store            ConnectorCatalogStore
	oauthClientStore CatalogOAuthClientStore
	cache            plugins.ArchiveCache
	fetchOpts        plugins.FetchOptions
	oauthClientOpts  connectors.OAuthClientOptions
}

// SetOAuthClientStore configures encrypted persistence for catalog default OAuth client secrets.
func (h *CatalogHandlers) SetOAuthClientStore(s CatalogOAuthClientStore) {
	if h != nil {
		h.oauthClientStore = s
	}
}

// NewCatalogHandlers constructs CatalogHandlers with optional archive cache (defaults to DiskCache).
func NewCatalogHandlers(cs ConnectorCatalogStore, cache plugins.ArchiveCache) *CatalogHandlers {
	if cache == nil {
		if dc, err := plugins.NewDiskCache(""); err == nil {
			cache = dc
		}
	}
	return &CatalogHandlers{
		store: cs,
		cache: cache,
	}
}

// SetFetchOptions overrides outbound fetch options (primarily for unit tests).
func (h *CatalogHandlers) SetFetchOptions(opts plugins.FetchOptions) {
	if h != nil {
		h.fetchOpts = opts
	}
}

// SetOAuthClientOptions overrides outbound OAuth discovery client options (primarily for unit tests).
func (h *CatalogHandlers) SetOAuthClientOptions(opts connectors.OAuthClientOptions) {
	if h != nil {
		h.oauthClientOpts = opts
	}
}

// PublicRouter returns a Chi router mounted at /api/v1/connector-catalog.
func (h *CatalogHandlers) PublicRouter() chi.Router {
	r := chi.NewRouter()
	r.Get("/", h.ListCatalogHandler)
	r.Get("/{slug}", func(w http.ResponseWriter, r *http.Request) {
		h.GetCatalogHandler(w, r, chi.URLParam(r, "slug"))
	})
	return r
}

// AdminRouter returns a Chi router mounted at /api/v1/admin/connector-catalog.
func (h *CatalogHandlers) AdminRouter() chi.Router {
	r := chi.NewRouter()
	r.Post("/", h.CreateCatalogHandler)
	r.Post("/import", h.ImportPluginHandler)
	r.Post("/discover", h.DiscoverPluginsHandler)
	r.Post("/bulk-import", h.BulkImportPluginsHandler)
	r.Route("/{slug}", func(sr chi.Router) {
		sr.Patch("/", func(w http.ResponseWriter, r *http.Request) {
			h.UpdateCatalogHandler(w, r, chi.URLParam(r, "slug"))
		})
		sr.Delete("/", func(w http.ResponseWriter, r *http.Request) {
			h.DeleteCatalogHandler(w, r, chi.URLParam(r, "slug"))
		})
		sr.Post("/sync", func(w http.ResponseWriter, r *http.Request) {
			h.SyncPluginHandler(w, r, chi.URLParam(r, "slug"))
		})
	})
	return r
}

func (h *CatalogHandlers) storeOrError(w http.ResponseWriter) (ConnectorCatalogStore, bool) {
	if h == nil || h.store == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "Connector catalog store unavailable")
		return nil, false
	}
	return h.store, true
}

func requirePlatformAdmin(w http.ResponseWriter, r *http.Request) (identity.Principal, bool) {
	p, ok := PrincipalFromContext(r.Context())
	if !ok || p.ID == "" {
		writeJSONError(w, http.StatusUnauthorized, "Unauthorized")
		return identity.Principal{}, false
	}
	if p.Role != identity.RoleAdmin {
		writeJSONError(w, http.StatusForbidden, "Forbidden: platform admin required")
		return identity.Principal{}, false
	}
	return p, true
}

func catalogEntryToAPI(e *store.ConnectorCatalogEntry) apiv1.ConnectorCatalogItem {
	var rules []apiv1.CatalogConnectorRule
	if len(e.SuggestedRules) > 0 {
		_ = json.Unmarshal(e.SuggestedRules, &rules)
	}
	var toolRules []apiv1.CatalogConnectorToolRule
	if len(e.SuggestedAllowedTools) > 0 {
		_ = json.Unmarshal(e.SuggestedAllowedTools, &toolRules)
	}
	var pluginPtr *apiv1.CatalogPluginPointer
	if e.PluginSourceRepo != "" && e.PluginCommitSHA != "" {
		pluginPtr = &apiv1.CatalogPluginPointer{
			SourceRepo: e.PluginSourceRepo,
			CommitSHA:  e.PluginCommitSHA,
			Subpath:    e.PluginSubpath,
			Version:    e.PluginVersion,
			ImportedAt: e.PluginImportedAt,
		}
	}
	return apiv1.ConnectorCatalogItem{
		ID:                          e.ID,
		Slug:                        e.Slug,
		DisplayName:                 e.DisplayName,
		Description:                 e.Description,
		IconKey:                     e.IconKey,
		IconURL:                     e.IconURL,
		AuthorName:                  e.AuthorName,
		AuthorURL:                   e.AuthorURL,
		HomepageURL:                 e.HomepageURL,
		License:                     e.License,
		Category:                    e.Category,
		Kind:                        e.Kind,
		DefaultUpstreamURL:          e.DefaultUpstreamURL,
		DefaultAuthType:             e.DefaultAuthType,
		DefaultHeaderName:           e.DefaultHeaderName,
		DefaultQueryParam:           e.DefaultQueryParam,
		DefaultOAuthClientID:        e.DefaultOAuthClientID,
		DefaultOAuthScope:           e.DefaultOAuthScope,
		HasDefaultOAuthClientSecret: e.HasDefaultOAuthClientSecret,
		SuggestedRules:              rules,
		SuggestedAllowedTools:       toolRules,
		Plugin:                      pluginPtr,
		Enabled:                     e.Enabled,
		BuiltIn:                     e.BuiltIn,
		CreatedAt:                   e.CreatedAt,
		UpdatedAt:                   e.UpdatedAt,
	}
}

func validCatalogKind(kind string) bool {
	return kind == connectors.KindHTTP || kind == connectors.KindMCP
}

func validCatalogAuthType(authType string) bool {
	switch authType {
	case platformMCPAuthTypeNone, providerAuthTypeBearer, "header", "query", "basic", "path_token", connectors.AuthOAuth2:
		return true
	default:
		return false
	}
}

func marshalCatalogJSON(v any) json.RawMessage {
	if v == nil {
		return json.RawMessage("[]")
	}
	b, err := json.Marshal(v)
	if err != nil || string(b) == "null" {
		return json.RawMessage("[]")
	}
	return b
}

func sanitizeCatalogHTTPSURL(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || len(trimmed) > 2048 {
		return ""
	}
	for _, r := range trimmed {
		if r <= 0x20 || r == 0x7f {
			return ""
		}
	}
	if strings.ContainsAny(trimmed, `\<>"'`) {
		return ""
	}
	u, err := url.Parse(trimmed)
	if err != nil || !strings.EqualFold(u.Scheme, "https") || u.User != nil || strings.TrimSpace(u.Hostname()) == "" {
		return ""
	}
	return trimmed
}

func extractManifestMetadata(m plugins.PluginManifest) (authorName, authorURL, homepageURL, license string) {
	if m.Author != nil {
		authorName = strings.TrimSpace(m.Author.Name)
		authorURL = sanitizeCatalogHTTPSURL(m.Author.URL)
	}
	homepageURL = sanitizeCatalogHTTPSURL(m.Homepage)
	license = strings.TrimSpace(m.License)
	return authorName, authorURL, homepageURL, license
}

func marshalSkillsSummary(skills []plugins.SkillMetadata) json.RawMessage {
	if len(skills) == 0 {
		return json.RawMessage("[]")
	}
	out := make([]apiv1.CatalogSkillSummary, 0, len(skills))
	for _, sk := range skills {
		out = append(out, apiv1.CatalogSkillSummary{
			Name:        sk.Name,
			Description: sk.Description,
		})
	}
	return marshalCatalogJSON(out)
}

func unmarshalCatalogSkills(raw json.RawMessage) []apiv1.CatalogSkillSummary {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil
	}
	var skills []apiv1.CatalogSkillSummary
	if err := json.Unmarshal(trimmed, &skills); err != nil {
		return nil
	}
	if skills == nil {
		return []apiv1.CatalogSkillSummary{}
	}
	return skills
}

// ListCatalogHandler handles GET /api/v1/connector-catalog.
func (h *CatalogHandlers) ListCatalogHandler(w http.ResponseWriter, r *http.Request) {
	cs, ok := h.storeOrError(w)
	if !ok {
		return
	}
	category := strings.TrimSpace(r.URL.Query().Get("category"))
	entries, err := cs.ListConnectorCatalog(r.Context(), category, false)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, msgInternalServerError)
		return
	}
	items := make([]apiv1.ConnectorCatalogItem, 0, len(entries))
	for i := range entries {
		items = append(items, catalogEntryToAPI(&entries[i]))
	}
	writeJSON(w, http.StatusOK, apiv1.ListConnectorCatalogResponse{Items: items})
}

// GetCatalogHandler handles GET /api/v1/connector-catalog/{slug}.
func (h *CatalogHandlers) GetCatalogHandler(w http.ResponseWriter, r *http.Request, slug string) {
	cs, ok := h.storeOrError(w)
	if !ok {
		return
	}
	entry, err := cs.GetConnectorCatalogBySlug(r.Context(), strings.TrimSpace(slug), false)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeJSONError(w, http.StatusNotFound, "Catalog template not found")
			return
		}
		writeJSONError(w, http.StatusInternalServerError, msgInternalServerError)
		return
	}
	item := catalogEntryToAPI(entry)
	if skills := unmarshalCatalogSkills(entry.SkillsSummary); skills != nil {
		item.DiscoveredSkills = skills
	} else {
		item.DiscoveredSkills = h.loadCachedPluginSkills(r.Context(), entry)
	}
	writeJSON(w, http.StatusOK, item)
}

func (h *CatalogHandlers) loadCachedPluginSkills(ctx context.Context, entry *store.ConnectorCatalogEntry) []apiv1.CatalogSkillSummary {
	if h.cache == nil || entry == nil || entry.PluginSourceRepo == "" || entry.PluginCommitSHA == "" {
		return nil
	}
	fetchCtx, cancel := context.WithTimeout(ctx, catalogOAuthProbeLimit)
	defer cancel()
	archiveBytes, err := plugins.ReadOrFetchVerifiedArchiveWithSubpath(
		fetchCtx,
		h.cache,
		entry.PluginSourceRepo,
		entry.PluginCommitSHA,
		entry.PluginSubpath,
		entry.PluginArchiveSHA256,
		plugins.MaxCompressedBytes,
		h.fetchOpts,
	)
	if err != nil {
		return nil
	}
	parsed, err := plugins.ParsePluginArchive(archiveBytes, entry.PluginSubpath)
	if err != nil || len(parsed.DiscoveredSkills) == 0 {
		return nil
	}
	out := make([]apiv1.CatalogSkillSummary, 0, len(parsed.DiscoveredSkills))
	for _, sk := range parsed.DiscoveredSkills {
		out = append(out, apiv1.CatalogSkillSummary{
			Name:        sk.Name,
			Description: sk.Description,
		})
	}
	return out
}

// CreateCatalogHandler handles POST /api/v1/admin/connector-catalog.
func (h *CatalogHandlers) CreateCatalogHandler(w http.ResponseWriter, r *http.Request) {
	cs, ok := h.storeOrError(w)
	if !ok {
		return
	}
	principal, ok := requirePlatformAdmin(w, r)
	if !ok {
		return
	}
	var req apiv1.UpsertConnectorCatalogRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, catalogMaxBodyBytes)).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "Invalid JSON payload")
		return
	}
	req.Slug = strings.ToLower(strings.TrimSpace(req.Slug))
	req.DisplayName = strings.TrimSpace(req.DisplayName)
	req.IconKey = strings.TrimSpace(req.IconKey)
	req.IconURL = strings.TrimSpace(req.IconURL)
	req.Kind = strings.ToLower(strings.TrimSpace(req.Kind))
	if req.Kind == "" {
		req.Kind = connectors.KindHTTP
	}
	req.DefaultAuthType = strings.ToLower(strings.TrimSpace(req.DefaultAuthType))
	if req.DefaultAuthType == "" {
		req.DefaultAuthType = providerAuthTypeBearer
	}
	if req.Slug == "" || req.DisplayName == "" {
		writeJSONError(w, http.StatusBadRequest, "slug and displayName are required")
		return
	}
	if err := connectors.ValidateIconKey(req.IconKey); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := connectors.ValidateIconURL(req.IconURL); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	if !validCatalogKind(req.Kind) {
		writeJSONError(w, http.StatusBadRequest, "kind must be 'http' or 'mcp'")
		return
	}
	if !validCatalogAuthType(req.DefaultAuthType) {
		writeJSONError(w, http.StatusBadRequest, "invalid defaultAuthType")
		return
	}
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	actorID := principal.ID
	entry := store.ConnectorCatalogEntry{
		ID:                    generateID("cat"),
		Slug:                  req.Slug,
		DisplayName:           req.DisplayName,
		Description:           strings.TrimSpace(req.Description),
		IconKey:               req.IconKey,
		IconURL:               req.IconURL,
		Category:              strings.TrimSpace(req.Category),
		Kind:                  req.Kind,
		DefaultUpstreamURL:    strings.TrimSpace(req.DefaultUpstreamURL),
		DefaultAuthType:       req.DefaultAuthType,
		DefaultHeaderName:     strings.TrimSpace(req.DefaultHeaderName),
		DefaultQueryParam:     strings.TrimSpace(req.DefaultQueryParam),
		SuggestedRules:        marshalCatalogJSON(req.SuggestedRules),
		SuggestedAllowedTools: marshalCatalogJSON(req.SuggestedAllowedTools),
		Enabled:               enabled,
		CreatedBy:             &actorID,
		UpdatedBy:             &actorID,
	}
	created, err := cs.CreateConnectorCatalog(r.Context(), entry)
	if err != nil {
		switch {
		case errors.Is(err, store.ErrConflict):
			writeJSONError(w, http.StatusConflict, "Catalog slug already exists")
		case errors.Is(err, store.ErrInvalidInput):
			writeJSONError(w, http.StatusBadRequest, err.Error())
		default:
			writeJSONError(w, http.StatusInternalServerError, msgInternalServerError)
		}
		return
	}
	writeJSON(w, http.StatusCreated, catalogEntryToAPI(created))
}

// UpdateCatalogHandler handles PATCH /api/v1/admin/connector-catalog/{slug}.
func (h *CatalogHandlers) UpdateCatalogHandler(w http.ResponseWriter, r *http.Request, slug string) {
	cs, ok := h.storeOrError(w)
	if !ok {
		return
	}
	principal, ok := requirePlatformAdmin(w, r)
	if !ok {
		return
	}
	var req apiv1.UpdateConnectorCatalogRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, catalogMaxBodyBytes)).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "Invalid JSON payload")
		return
	}
	if req.Kind != nil {
		k := strings.ToLower(strings.TrimSpace(*req.Kind))
		if !validCatalogKind(k) {
			writeJSONError(w, http.StatusBadRequest, "kind must be 'http' or 'mcp'")
			return
		}
		req.Kind = &k
	}
	if req.DefaultAuthType != nil {
		at := strings.ToLower(strings.TrimSpace(*req.DefaultAuthType))
		if !validCatalogAuthType(at) {
			writeJSONError(w, http.StatusBadRequest, "invalid defaultAuthType")
			return
		}
		req.DefaultAuthType = &at
	}
	if req.IconKey != nil {
		ik := strings.TrimSpace(*req.IconKey)
		if err := connectors.ValidateIconKey(ik); err != nil {
			writeJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
		req.IconKey = &ik
	}
	if req.IconURL != nil {
		iu := strings.TrimSpace(*req.IconURL)
		if err := connectors.ValidateIconURL(iu); err != nil {
			writeJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
		req.IconURL = &iu
	}
	if req.DefaultOAuthClientID != nil {
		cid := strings.TrimSpace(*req.DefaultOAuthClientID)
		req.DefaultOAuthClientID = &cid
	}
	if req.DefaultOAuthScope != nil {
		sc := strings.TrimSpace(*req.DefaultOAuthScope)
		req.DefaultOAuthScope = &sc
	}
	actorID := principal.ID
	patch := store.ConnectorCatalogPatch{
		DisplayName:          req.DisplayName,
		Description:          req.Description,
		IconKey:              req.IconKey,
		IconURL:              req.IconURL,
		Category:             req.Category,
		Kind:                 req.Kind,
		DefaultUpstreamURL:   req.DefaultUpstreamURL,
		DefaultAuthType:      req.DefaultAuthType,
		DefaultHeaderName:    req.DefaultHeaderName,
		DefaultQueryParam:    req.DefaultQueryParam,
		DefaultOAuthClientID: req.DefaultOAuthClientID,
		DefaultOAuthScope:    req.DefaultOAuthScope,
		Enabled:              req.Enabled,
		UpdatedBy:            &actorID,
	}
	if req.SuggestedRules != nil {
		patch.SuggestedRules = marshalCatalogJSON(req.SuggestedRules)
	}
	if req.SuggestedAllowedTools != nil {
		patch.SuggestedAllowedTools = marshalCatalogJSON(req.SuggestedAllowedTools)
	}
	if req.DefaultOAuthClientSecret != nil && h.oauthClientStore == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "OAuth client secret storage is not configured")
		return
	}
	secretToSet := req.DefaultOAuthClientSecret
	if secretToSet == nil && req.DefaultOAuthClientID != nil && *req.DefaultOAuthClientID == "" && h.oauthClientStore != nil {
		empty := ""
		secretToSet = &empty
	}
	targetSlug := strings.TrimSpace(slug)
	if handled, err := h.applyAtomicCatalogOAuthUpdate(r.Context(), cs, targetSlug, req, patch, secretToSet); handled {
		if err != nil {
			h.writeCatalogUpdateError(w, err)
			return
		}
		h.respondCatalogBySlug(w, r.Context(), cs, targetSlug)
		return
	}
	if _, hasAtomic := h.oauthClientStore.(atomicCatalogOAuthUpdater); hasAtomic {
		patch.DefaultOAuthClientID = nil
		patch.DefaultOAuthScope = nil
	}
	updated, err := cs.UpdateConnectorCatalog(r.Context(), targetSlug, patch)
	if err != nil {
		h.writeCatalogUpdateError(w, err)
		return
	}
	if _, hasAtomic := h.oauthClientStore.(atomicCatalogOAuthUpdater); !hasAtomic && secretToSet != nil {
		if err := h.oauthClientStore.SetCatalogOAuthClientSecret(r.Context(), targetSlug, *secretToSet); err != nil {
			writeJSONError(w, http.StatusInternalServerError, msgInternalServerError)
			return
		}
		if refreshed, rErr := cs.GetConnectorCatalogBySlug(r.Context(), targetSlug, true); rErr == nil {
			updated = refreshed
		}
	}
	writeJSON(w, http.StatusOK, catalogEntryToAPI(updated))
}

func (h *CatalogHandlers) applyAtomicCatalogOAuthUpdate(
	ctx context.Context,
	_ ConnectorCatalogStore,
	targetSlug string,
	req apiv1.UpdateConnectorCatalogRequest,
	patch store.ConnectorCatalogPatch,
	secretToSet *string,
) (bool, error) {
	atomicUpdater, hasAtomic := h.oauthClientStore.(atomicCatalogOAuthUpdater)
	if !hasAtomic || (req.DefaultOAuthClientID == nil && req.DefaultOAuthScope == nil && secretToSet == nil) {
		return false, nil
	}
	if err := atomicUpdater.UpdateCatalogOAuthClient(ctx, targetSlug, req.DefaultOAuthClientID, req.DefaultOAuthScope, secretToSet); err != nil {
		return true, err
	}
	patch.DefaultOAuthClientID = nil
	patch.DefaultOAuthScope = nil
	if !hasCatalogPatchFields(patch) {
		return true, nil
	}
	return false, nil
}

func hasCatalogPatchFields(patch store.ConnectorCatalogPatch) bool {
	return patch.DisplayName != nil ||
		patch.Description != nil ||
		patch.Category != nil ||
		patch.IconKey != nil ||
		patch.IconURL != nil ||
		patch.Kind != nil ||
		patch.DefaultUpstreamURL != nil ||
		patch.DefaultAuthType != nil ||
		patch.DefaultHeaderName != nil ||
		patch.DefaultQueryParam != nil ||
		patch.SuggestedRules != nil ||
		patch.SuggestedAllowedTools != nil ||
		patch.Enabled != nil ||
		patch.DefaultOAuthClientID != nil ||
		patch.DefaultOAuthScope != nil
}

func (h *CatalogHandlers) writeCatalogUpdateError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeJSONError(w, http.StatusNotFound, "Catalog template not found")
	case errors.Is(err, store.ErrInvalidInput):
		writeJSONError(w, http.StatusBadRequest, err.Error())
	default:
		writeJSONError(w, http.StatusInternalServerError, msgInternalServerError)
	}
}

func (h *CatalogHandlers) respondCatalogBySlug(w http.ResponseWriter, ctx context.Context, cs ConnectorCatalogStore, slug string) {
	refreshed, err := cs.GetConnectorCatalogBySlug(ctx, slug, true)
	if err != nil {
		h.writeCatalogUpdateError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, catalogEntryToAPI(refreshed))
}

type atomicCatalogOAuthUpdater interface {
	UpdateCatalogOAuthClient(ctx context.Context, slug string, clientID, scope, secret *string) error
}

// DeleteCatalogHandler handles DELETE /api/v1/admin/connector-catalog/{slug}.
func (h *CatalogHandlers) DeleteCatalogHandler(w http.ResponseWriter, r *http.Request, slug string) {
	cs, ok := h.storeOrError(w)
	if !ok {
		return
	}
	if _, ok := requirePlatformAdmin(w, r); !ok {
		return
	}
	force := isTruthyQuery(r.URL.Query().Get("force"))
	if err := cs.DeleteConnectorCatalog(r.Context(), strings.TrimSpace(slug), force); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeJSONError(w, http.StatusNotFound, "Catalog template not found")
			return
		}
		if errors.Is(err, store.ErrConflict) {
			writeJSONError(w, http.StatusConflict, "Catalog template is still referenced by active connectors; disable it instead or pass ?force=true")
			return
		}
		writeJSONError(w, http.StatusInternalServerError, msgInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type catalogImportOutcome struct {
	saved            *store.ConnectorCatalogEntry
	discoveredSkills []string
	skippedPaths     []string
	existed          bool
	skipped          bool
}

func (h *CatalogHandlers) importPlugin(
	ctx context.Context,
	cs ConnectorCatalogStore,
	actorID string,
	req apiv1.ImportConnectorPluginRequest,
	skipIfUnchanged bool,
	preRepacked []byte,
) (*catalogImportOutcome, int, error) {
	subpath, err := normalizeAndValidateImportRequest(&req)
	if err != nil {
		return nil, http.StatusBadRequest, err
	}

	resolvedSHA, resolvedETag, err := h.resolveImportCommitSHA(ctx, req.RepoURL, req.CommitSHA, req.Ref)
	if err != nil {
		return nil, http.StatusBadRequest, err
	}

	existing, err := cs.GetConnectorCatalogBySlug(ctx, req.Slug, true)
	existed := false
	if err == nil && existing != nil {
		existed = true
		if skipIfUnchanged &&
			strings.EqualFold(existing.PluginSourceRepo, req.RepoURL) &&
			existing.PluginSubpath == subpath &&
			existing.PluginCommitSHA == resolvedSHA {
			return &catalogImportOutcome{
				saved:   existing,
				existed: true,
				skipped: true,
			}, http.StatusOK, nil
		}
	} else if err != nil && !errors.Is(err, store.ErrNotFound) {
		return nil, http.StatusInternalServerError, errors.New(msgInternalServerError)
	}

	var archiveBytes []byte
	if len(preRepacked) > 0 {
		archiveBytes = preRepacked
	} else {
		archiveBytes, err = plugins.FetchAndRepackPluginArchiveWithSubpath(ctx, req.RepoURL, resolvedSHA, subpath, h.fetchOpts)
		if err != nil {
			return nil, http.StatusBadRequest, err
		}
	}
	if int64(len(archiveBytes)) > plugins.MaxCompressedBytes {
		return nil, http.StatusBadRequest, plugins.ErrArchiveTooLarge
	}

	parsed, err := plugins.ParsePluginArchive(archiveBytes, subpath)
	if err != nil {
		return nil, http.StatusBadRequest, err
	}

	archiveSHA := ""
	if h.cache != nil {
		key := plugins.ArchiveKeyWithSubpath(req.RepoURL, resolvedSHA, subpath)
		digest, err := h.cache.Put(ctx, key, bytes.NewReader(archiveBytes), plugins.MaxCompressedBytes)
		if err != nil {
			return nil, http.StatusInternalServerError, errors.New("Failed to cache plugin archive")
		}
		archiveSHA = digest
	}

	kind, defaultUpstreamURL, defaultAuthType, defaultHeaderName := h.deriveImportMCPDefaults(ctx, parsed.MCPServers)
	category := req.Category
	if category == "" {
		category = parsed.Manifest.Category
	}
	if category == "" {
		category = "general"
	}

	iconURL := req.IconURL
	if iconURL == "" {
		candidate := plugins.ResolveManifestIconURL(parsed.Manifest, req.RepoURL, resolvedSHA, subpath, h.fetchOpts.AllowedHosts)
		if connectors.ValidateIconURL(candidate) == nil {
			iconURL = candidate
		}
	}
	displayName := strings.TrimSpace(parsed.Manifest.DisplayName)
	if displayName == "" {
		displayName = strings.TrimSpace(parsed.Manifest.Name)
	}
	if displayName == "" {
		displayName = req.Slug
	}
	authorName, authorURL, homepageURL, license := extractManifestMetadata(parsed.Manifest)
	skillsSummary := marshalSkillsSummary(parsed.DiscoveredSkills)
	now := time.Now().UTC()
	entry := store.ConnectorCatalogEntry{
		ID:                  generateID("cat"),
		Slug:                req.Slug,
		DisplayName:         displayName,
		Description:         parsed.Manifest.Description,
		IconKey:             req.IconKey,
		IconURL:             iconURL,
		AuthorName:          authorName,
		AuthorURL:           authorURL,
		HomepageURL:         homepageURL,
		License:             license,
		SkillsSummary:       skillsSummary,
		Category:            category,
		Kind:                kind,
		DefaultUpstreamURL:  defaultUpstreamURL,
		DefaultAuthType:     defaultAuthType,
		DefaultHeaderName:   defaultHeaderName,
		PluginSourceRepo:    req.RepoURL,
		PluginCommitSHA:     resolvedSHA,
		PluginSubpath:       subpath,
		PluginVersion:       parsed.Manifest.Version,
		PluginETag:          resolvedETag,
		PluginArchiveSHA256: archiveSHA,
		PluginImportedAt:    &now,
		Enabled:             true,
		CreatedBy:           &actorID,
		UpdatedBy:           &actorID,
	}
	saved, err := cs.UpsertConnectorCatalog(ctx, entry)
	if err != nil {
		return nil, http.StatusInternalServerError, errors.New(msgInternalServerError)
	}

	skillNames := make([]string, 0, len(parsed.DiscoveredSkills))
	for _, sk := range parsed.DiscoveredSkills {
		skillNames = append(skillNames, sk.Name)
	}
	return &catalogImportOutcome{
		saved:            saved,
		discoveredSkills: skillNames,
		skippedPaths:     parsed.SkippedPaths,
		existed:          existed,
	}, http.StatusOK, nil
}

// ImportPluginHandler handles POST /api/v1/admin/connector-catalog/import.
func (h *CatalogHandlers) ImportPluginHandler(w http.ResponseWriter, r *http.Request) {
	cs, ok := h.storeOrError(w)
	if !ok {
		return
	}
	principal, ok := requirePlatformAdmin(w, r)
	if !ok {
		return
	}
	var req apiv1.ImportConnectorPluginRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, catalogMaxBodyBytes)).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "Invalid JSON payload")
		return
	}
	outcome, status, err := h.importPlugin(r.Context(), cs, principal.ID, req, false, nil)
	if err != nil {
		writeJSONError(w, status, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, apiv1.ImportConnectorPluginResponse{
		Item:             catalogEntryToAPI(outcome.saved),
		DiscoveredSkills: outcome.discoveredSkills,
		SkippedPaths:     outcome.skippedPaths,
	})
}

// DiscoverPluginsHandler handles POST /api/v1/admin/connector-catalog/discover.
func (h *CatalogHandlers) DiscoverPluginsHandler(w http.ResponseWriter, r *http.Request) {
	cs, ok := h.storeOrError(w)
	if !ok {
		return
	}
	if _, ok := requirePlatformAdmin(w, r); !ok {
		return
	}
	var req apiv1.DiscoverConnectorPluginsRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, catalogMaxBodyBytes)).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "Invalid JSON payload")
		return
	}
	req.RepoURL = strings.TrimSpace(req.RepoURL)
	req.CommitSHA = strings.ToLower(strings.TrimSpace(req.CommitSHA))
	req.Ref = strings.TrimSpace(req.Ref)
	if req.RepoURL == "" {
		writeJSONError(w, http.StatusBadRequest, "repoUrl is required")
		return
	}

	resolvedSHA := req.CommitSHA
	if resolvedSHA == "" {
		ref := req.Ref
		if ref == "" {
			ref = defaultSyncRef
		}
		res, err := plugins.ResolveCommitSHA(r.Context(), req.RepoURL, ref, "", h.fetchOpts)
		if err != nil {
			writeJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
		resolvedSHA = res.CommitSHA
	} else if !plugins.CommitSHAPattern.MatchString(resolvedSHA) {
		writeJSONError(w, http.StatusBadRequest, plugins.ErrInvalidCommitSHA.Error())
		return
	}

	discovered, err := plugins.DiscoverMarketplacePluginsFast(r.Context(), req.RepoURL, resolvedSHA, h.fetchOpts)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}

	entries, err := cs.ListConnectorCatalog(r.Context(), "", true)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, msgInternalServerError)
		return
	}
	existingBySlug := make(map[string]store.ConnectorCatalogEntry, len(entries))
	for i := range entries {
		existingBySlug[strings.ToLower(strings.TrimSpace(entries[i].Slug))] = entries[i]
	}

	items := make([]apiv1.DiscoveredConnectorPlugin, 0, len(discovered))
	for _, src := range discovered {
		sourceRepo := strings.TrimSpace(src.SourceRepo)
		if sourceRepo == "" {
			sourceRepo = req.RepoURL
		}
		item := apiv1.DiscoveredConnectorPlugin{
			Slug:        src.Slug,
			DisplayName: src.DisplayName,
			Description: src.Description,
			Category:    src.Category,
			SourceRepo:  sourceRepo,
			Ref:         src.Ref,
			Subpath:     src.Subpath,
			IconURL:     src.IconURL,
		}
		if existing, exists := existingBySlug[strings.ToLower(strings.TrimSpace(src.Slug))]; exists {
			item.AlreadyImported = true
			item.ExistingSHA = existing.PluginCommitSHA
			if strings.EqualFold(sourceRepo, req.RepoURL) &&
				strings.EqualFold(existing.PluginSourceRepo, sourceRepo) &&
				existing.PluginCommitSHA != "" &&
				resolvedSHA != "" &&
				existing.PluginCommitSHA != resolvedSHA {
				item.UpdateAvailable = true
			}
		}
		items = append(items, item)
	}
	writeJSON(w, http.StatusOK, apiv1.DiscoverConnectorPluginsResponse{
		RepoURL:   req.RepoURL,
		CommitSHA: resolvedSHA,
		Items:     items,
	})
}

// BulkImportPluginsHandler handles POST /api/v1/admin/connector-catalog/bulk-import.
func (h *CatalogHandlers) BulkImportPluginsHandler(w http.ResponseWriter, r *http.Request) {
	cs, ok := h.storeOrError(w)
	if !ok {
		return
	}
	principal, ok := requirePlatformAdmin(w, r)
	if !ok {
		return
	}
	var req apiv1.BulkImportConnectorPluginsRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, catalogMaxBodyBytes)).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "Invalid JSON payload")
		return
	}
	if len(req.Items) == 0 {
		writeJSONError(w, http.StatusBadRequest, "items must not be empty")
		return
	}
	if len(req.Items) > bulkImportMaxItems {
		writeJSONError(w, http.StatusBadRequest, "too many items in bulk import request")
		return
	}
	seenSlugs := make(map[string]struct{}, len(req.Items))
	for _, it := range req.Items {
		slug := strings.ToLower(strings.TrimSpace(it.Slug))
		if slug == "" {
			continue
		}
		if _, dup := seenSlugs[slug]; dup {
			writeJSONError(w, http.StatusBadRequest, "duplicate slug in bulk import request")
			return
		}
		seenSlugs[slug] = struct{}{}
	}

	prepacked := h.prefetchMonorepoBulkArchives(r.Context(), req.Items)

	results := make([]apiv1.BulkImportConnectorPluginResult, len(req.Items))
	jobs := make(chan int, len(req.Items))
	for i := range req.Items {
		jobs <- i
	}
	close(jobs)

	workers := bulkImportMaxWorkers
	if len(req.Items) < workers {
		workers = len(req.Items)
	}
	var wg sync.WaitGroup
	for wIdx := 0; wIdx < workers; wIdx++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for idx := range jobs {
				it := req.Items[idx]
				res := apiv1.BulkImportConnectorPluginResult{
					Slug:    strings.ToLower(strings.TrimSpace(it.Slug)),
					RepoURL: strings.TrimSpace(it.RepoURL),
					Subpath: strings.TrimSpace(it.Subpath),
				}
				if err := r.Context().Err(); err != nil {
					res.Status = bulkImportStatusFailed
					res.Error = err.Error()
					results[idx] = res
					continue
				}
				importReq := apiv1.ImportConnectorPluginRequest(it)
				var preBytes []byte
				if p, ok := prepacked[idx]; ok {
					importReq.CommitSHA = p.commitSHA
					preBytes = p.archive
				}
				outcome, _, err := h.importPlugin(r.Context(), cs, principal.ID, importReq, true, preBytes)
				if err != nil {
					res.Status = bulkImportStatusFailed
					res.Error = err.Error()
					results[idx] = res
					continue
				}
				apiItem := catalogEntryToAPI(outcome.saved)
				res.Item = &apiItem
				res.DiscoveredSkills = outcome.discoveredSkills
				res.SkippedPaths = outcome.skippedPaths
				switch {
				case outcome.skipped:
					res.Status = bulkImportStatusSkipped
				case outcome.existed:
					res.Status = bulkImportStatusUpdated
				default:
					res.Status = bulkImportStatusImported
				}
				results[idx] = res
			}
		}()
	}
	wg.Wait()

	writeJSON(w, http.StatusOK, apiv1.BulkImportConnectorPluginsResponse{
		Results: results,
	})
}

type prepackedBulkItem struct {
	commitSHA string
	archive   []byte
}

func (h *CatalogHandlers) prefetchMonorepoBulkArchives(ctx context.Context, items []apiv1.BulkImportConnectorPluginItem) map[int]prepackedBulkItem {
	type resolvedRef struct {
		commitSHA string
		subpath   string
		repoKey   string
	}
	type refCacheKey struct {
		repoKey string
		ref     string
	}
	resolved := make(map[int]resolvedRef, len(items))
	refCache := make(map[refCacheKey]string)
	type groupKey struct {
		repoKey   string
		commitSHA string
	}
	groups := make(map[groupKey][]int)
	repoURLByGroup := make(map[groupKey]string)

	for i, it := range items {
		req := apiv1.ImportConnectorPluginRequest(it)
		subpath, err := normalizeAndValidateImportRequest(&req)
		if err != nil {
			continue
		}
		repoKey := strings.ToLower(req.RepoURL)
		sha := req.CommitSHA
		if sha == "" {
			ck := refCacheKey{repoKey: repoKey, ref: req.Ref}
			if cached, ok := refCache[ck]; ok {
				sha = cached
			} else {
				res, resErr := plugins.ResolveCommitSHA(ctx, req.RepoURL, req.Ref, "", h.fetchOpts)
				if resErr != nil {
					continue
				}
				sha = res.CommitSHA
				refCache[ck] = sha
			}
		}
		resolved[i] = resolvedRef{commitSHA: sha, subpath: subpath, repoKey: repoKey}
		if subpath != "" {
			gk := groupKey{repoKey: repoKey, commitSHA: sha}
			groups[gk] = append(groups[gk], i)
			repoURLByGroup[gk] = req.RepoURL
		}
	}

	out := make(map[int]prepackedBulkItem)
	for gk, idxs := range groups {
		if len(idxs) < 2 {
			continue
		}
		subpaths := make([]string, 0, len(idxs))
		for _, idx := range idxs {
			subpaths = append(subpaths, resolved[idx].subpath)
		}
		rc, err := plugins.FetchArchive(ctx, repoURLByGroup[gk], gk.commitSHA, h.fetchOpts)
		if err != nil {
			slog.Warn("monorepo bulk prefetch archive failed; falling back to per-item fetch",
				"repo", repoURLByGroup[gk], "sha", gk.commitSHA, "err", err)
			continue
		}
		split, splitErr := plugins.StreamFilterAndRepackMultipleSubpaths(rc, subpaths)
		_ = rc.Close()
		if splitErr != nil {
			slog.Warn("monorepo bulk split failed; falling back to per-item fetch",
				"repo", repoURLByGroup[gk], "sha", gk.commitSHA, "err", splitErr)
			continue
		}
		for _, idx := range idxs {
			sub := resolved[idx].subpath
			data, ok := split[sub]
			if !ok || int64(len(data)) > plugins.MaxCompressedBytes {
				continue
			}
			out[idx] = prepackedBulkItem{
				commitSHA: gk.commitSHA,
				archive:   data,
			}
		}
	}
	return out
}

func (h *CatalogHandlers) deriveImportMCPDefaults(ctx context.Context, servers []plugins.MCPServerDefinition) (kind, upstreamURL, authType, headerName string) {
	kind = connectors.KindHTTP
	authType = providerAuthTypeBearer
	if len(servers) == 0 {
		return kind, "", authType, ""
	}
	kind = connectors.KindMCP
	upstreamURL = servers[0].URL
	if servers[0].AuthType != "" {
		authType = servers[0].AuthType
	} else {
		probeCtx, cancel := context.WithTimeout(ctx, catalogOAuthProbeLimit)
		if _, discErr := connectors.DiscoverOAuthMetadata(probeCtx, upstreamURL, h.oauthClientOpts); discErr == nil {
			authType = connectors.AuthOAuth2
		}
		cancel()
	}
	return kind, upstreamURL, authType, servers[0].HeaderName
}

func (h *CatalogHandlers) resolveImportCommitSHA(ctx context.Context, repoURL, commitSHA, ref string) (string, string, error) {
	if commitSHA == "" {
		res, err := plugins.ResolveCommitSHA(ctx, repoURL, ref, "", h.fetchOpts)
		if err != nil {
			return "", "", err
		}
		return res.CommitSHA, res.ETag, nil
	}
	if !plugins.CommitSHAPattern.MatchString(commitSHA) {
		return "", "", plugins.ErrInvalidCommitSHA
	}
	return commitSHA, "", nil
}

func normalizeAndValidateImportRequest(req *apiv1.ImportConnectorPluginRequest) (string, error) {
	req.Slug = strings.ToLower(strings.TrimSpace(req.Slug))
	req.RepoURL = strings.TrimSpace(req.RepoURL)
	req.CommitSHA = strings.ToLower(strings.TrimSpace(req.CommitSHA))
	req.Ref = strings.TrimSpace(req.Ref)
	req.Category = strings.TrimSpace(req.Category)
	req.IconKey = strings.TrimSpace(req.IconKey)
	req.IconURL = strings.TrimSpace(req.IconURL)

	if req.Slug == "" || req.RepoURL == "" {
		return "", errors.New("slug and repoUrl are required")
	}
	if req.CommitSHA == "" && req.Ref == "" {
		return "", errors.New("either commitSha or ref is required")
	}
	if err := connectors.ValidateIconKey(req.IconKey); err != nil {
		return "", err
	}
	if err := connectors.ValidateIconURL(req.IconURL); err != nil {
		return "", err
	}
	return plugins.ValidateSubpath(req.Subpath)
}

// SyncPluginHandler handles POST /api/v1/admin/connector-catalog/{slug}/sync.
// Uses conditional ETag requests to check for a newer resolved commit SHA without wasting quota.
func (h *CatalogHandlers) SyncPluginHandler(w http.ResponseWriter, r *http.Request, slug string) {
	cs, ok := h.storeOrError(w)
	if !ok {
		return
	}
	principal, ok := requirePlatformAdmin(w, r)
	if !ok {
		return
	}
	existing, err := cs.GetConnectorCatalogBySlug(r.Context(), strings.TrimSpace(slug), true)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeJSONError(w, http.StatusNotFound, "Catalog template not found")
			return
		}
		writeJSONError(w, http.StatusInternalServerError, msgInternalServerError)
		return
	}
	if existing.PluginSourceRepo == "" {
		writeJSONError(w, http.StatusBadRequest, "Catalog template has no linked plugin repository")
		return
	}

	var req apiv1.SyncConnectorCatalogRequest
	if r.Body != nil && r.ContentLength != 0 {
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, catalogMaxBodyBytes)).Decode(&req); err != nil {
			writeJSONError(w, http.StatusBadRequest, "Invalid JSON payload")
			return
		}
	}
	ref := strings.TrimSpace(req.Ref)
	if ref == "" {
		ref = defaultSyncRef
	}
	force := req.Force || isTruthyQuery(r.URL.Query().Get("force"))
	etag := existing.PluginETag
	if force {
		etag = ""
	}

	res, err := plugins.ResolveCommitSHA(r.Context(), existing.PluginSourceRepo, ref, etag, h.fetchOpts)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	if !force && (res.NotModified || res.CommitSHA == existing.PluginCommitSHA) {
		// Ensure the pinned archive exists in cache even when upstream SHA is unchanged.
		if h.cache != nil && existing.PluginCommitSHA != "" {
			_, _ = plugins.ReadOrFetchVerifiedArchiveWithSubpath(
				r.Context(),
				h.cache,
				existing.PluginSourceRepo,
				existing.PluginCommitSHA,
				existing.PluginSubpath,
				existing.PluginArchiveSHA256,
				plugins.MaxCompressedBytes,
				h.fetchOpts,
			)
		}
		writeJSON(w, http.StatusOK, apiv1.SyncConnectorCatalogResponse{
			Item:        catalogEntryToAPI(existing),
			Updated:     false,
			PreviousSHA: existing.PluginCommitSHA,
			CurrentSHA:  existing.PluginCommitSHA,
		})
		return
	}

	archiveBytes, err := plugins.FetchAndRepackPluginArchiveWithSubpath(r.Context(), existing.PluginSourceRepo, res.CommitSHA, existing.PluginSubpath, h.fetchOpts)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	if int64(len(archiveBytes)) > plugins.MaxCompressedBytes {
		writeJSONError(w, http.StatusBadRequest, plugins.ErrArchiveTooLarge.Error())
		return
	}
	parsed, err := plugins.ParsePluginArchive(archiveBytes, existing.PluginSubpath)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}

	archiveSHA := ""
	if h.cache != nil {
		key := plugins.ArchiveKeyWithSubpath(existing.PluginSourceRepo, res.CommitSHA, existing.PluginSubpath)
		digest, err := h.cache.Put(r.Context(), key, bytes.NewReader(archiveBytes), plugins.MaxCompressedBytes)
		if err != nil {
			writeJSONError(w, http.StatusInternalServerError, "Failed to cache plugin archive")
			return
		}
		archiveSHA = digest
	}

	now := time.Now().UTC()
	actorID := principal.ID
	prevSHA := existing.PluginCommitSHA
	authorName, authorURL, homepageURL, license := extractManifestMetadata(parsed.Manifest)
	skillsSummary := marshalSkillsSummary(parsed.DiscoveredSkills)
	patch := store.ConnectorCatalogPatch{
		AuthorName:          &authorName,
		AuthorURL:           &authorURL,
		HomepageURL:         &homepageURL,
		License:             &license,
		SkillsSummary:       skillsSummary,
		PluginCommitSHA:     &res.CommitSHA,
		PluginVersion:       &parsed.Manifest.Version,
		PluginETag:          &res.ETag,
		PluginArchiveSHA256: &archiveSHA,
		PluginImportedAt:    &now,
		UpdatedBy:           &actorID,
	}
	fillEmptyCatalogMetadata(&patch, existing, parsed.Manifest)
	resolvedIcon := plugins.ResolveManifestIconURL(parsed.Manifest, existing.PluginSourceRepo, res.CommitSHA, existing.PluginSubpath, h.fetchOpts.AllowedHosts)
	if connectors.ValidateIconURL(resolvedIcon) == nil && resolvedIcon != "" {
		oldResolved := plugins.ResolveManifestIconURL(parsed.Manifest, existing.PluginSourceRepo, prevSHA, existing.PluginSubpath, h.fetchOpts.AllowedHosts)
		if existing.IconURL == "" || existing.IconURL == oldResolved {
			patch.IconURL = &resolvedIcon
		}
	}
	updated, err := cs.UpdateConnectorCatalog(r.Context(), existing.Slug, patch)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, msgInternalServerError)
		return
	}

	skillNames := make([]string, 0, len(parsed.DiscoveredSkills))
	for _, sk := range parsed.DiscoveredSkills {
		skillNames = append(skillNames, sk.Name)
	}
	writeJSON(w, http.StatusOK, apiv1.SyncConnectorCatalogResponse{
		Item:             catalogEntryToAPI(updated),
		Updated:          true,
		PreviousSHA:      prevSHA,
		CurrentSHA:       res.CommitSHA,
		DiscoveredSkills: skillNames,
		SkippedPaths:     parsed.SkippedPaths,
	})
}

func isTruthyQuery(raw string) bool {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case queryTrue, "1", "yes":
		return true
	default:
		return false
	}
}

func fillEmptyCatalogMetadata(patch *store.ConnectorCatalogPatch, existing *store.ConnectorCatalogEntry, manifest plugins.PluginManifest) {
	if patch == nil || existing == nil {
		return
	}
	curDisplay := strings.TrimSpace(existing.DisplayName)
	if curDisplay == "" || curDisplay == existing.Slug {
		candidate := strings.TrimSpace(manifest.DisplayName)
		if candidate == "" {
			candidate = strings.TrimSpace(manifest.Name)
		}
		if candidate != "" && candidate != existing.Slug {
			patch.DisplayName = &candidate
		}
	}
	if strings.TrimSpace(existing.Description) == "" {
		if desc := strings.TrimSpace(manifest.Description); desc != "" {
			patch.Description = &desc
		}
	}
	if strings.TrimSpace(existing.Category) == "" {
		if cat := strings.TrimSpace(manifest.Category); cat != "" {
			patch.Category = &cat
		}
	}
}
