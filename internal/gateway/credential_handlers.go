package gateway

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/hoangndst/buddy-sandboxes/internal/credentials"
	"github.com/hoangndst/buddy-sandboxes/internal/identity"
	apiv1 "github.com/hoangndst/buddy-sandboxes/pkg/api/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const (
	credentialsPath           = "/api/v1/credentials"
	queryParamScope           = "scope"
	errInvalidCredentialScope = "Invalid credential scope"
)

type providerCredentialStore interface {
	List(context.Context, string) ([]credentials.Metadata, error)
	SetAudited(context.Context, string, string, string, string, string, ...credentials.Options) error
	DeleteAudited(context.Context, string, string, string, string, ...string) error
}

type providerCredentialRecordGetter interface {
	GetRecordByIDInNamespace(context.Context, string, string, string, string) (credentials.Record, credentials.Metadata, error)
}

type ProviderConnectionTester interface {
	TestProviderConnection(context.Context, credentials.Record) (ProviderConnectionResult, error)
}

type namespaceProviderCredentialStore interface {
	ListInNamespace(context.Context, string, string) ([]credentials.Metadata, error)
	SetNamespaceAudited(context.Context, string, string, string, string, ...credentials.Options) error
	DeleteNamespaceAudited(context.Context, string, string, string, ...string) error
}

type credentialAuditStore interface {
	Audit(context.Context, string, string, string, bool) error
}

type gitCredentialStore interface {
	List(context.Context, string) ([]credentials.GitMetadata, error)
	SetAudited(context.Context, string, string, string, string, string) error
	DeleteAudited(context.Context, string, string, string, string) error
}

type namespaceGitCredentialStore interface {
	ListInNamespace(context.Context, string, string) ([]credentials.GitMetadata, error)
	SetNamespaceAudited(context.Context, string, string, string, string) error
	DeleteNamespaceAudited(context.Context, string, string, string) error
}

type CredentialHandlers struct {
	store  providerCredentialStore
	client client.Client
	users  credentialAuditStore
	git    gitCredentialStore
	tester ProviderConnectionTester
	router chi.Router
}

func (h *CredentialHandlers) SetGitStore(store gitCredentialStore) {
	h.git = store
	h.router = h.initRouter()
}

func (h *CredentialHandlers) SetProviderTester(tester ProviderConnectionTester) {
	h.tester = tester
}

func NewCredentialHandlers(store providerCredentialStore, kubeClient client.Client, users credentialAuditStore) *CredentialHandlers {
	h := &CredentialHandlers{store: store, client: kubeClient, users: users}
	h.router = h.initRouter()
	return h
}

// CredentialRouter returns a Chi router for provider credentials.
func (h *CredentialHandlers) CredentialRouter() chi.Router {
	r := chi.NewRouter()
	r.Get("/", h.ListCredentialsHandler)
	r.Post("/test-connection", h.TestProviderConnectionHandler)
	r.Patch("/", h.UpdateCredentialByIDHandler)
	r.Delete("/", h.DeleteCredentialByIDHandler)
	r.Route("/{service}", func(srv chi.Router) {
		srv.Put("/", h.SetCredentialHandler)
		srv.Delete("/", h.DeleteCredentialHandler)
	})
	return r
}

type capabilityPersister interface {
	SaveDiscoveredCapabilities(context.Context, string, credentials.DiscoveredCapabilities) error
}

func providerResultToCapabilities(result ProviderConnectionResult) credentials.DiscoveredCapabilities {
	supported := make([]string, 0, 2)
	if result.ResponsesAPI == providerStatusSupported {
		supported = append(supported, credentials.APIModeResponses)
	}
	if result.ChatCompletions == providerStatusSupported {
		supported = append(supported, credentials.APIModeChatCompletions)
	}
	return credentials.DiscoveredCapabilities{
		ChatCompletions:    result.ChatCompletions,
		ResponsesAPI:       result.ResponsesAPI,
		SupportedAPIModes:  supported,
		RecommendedAPIMode: result.RecommendedAPIMode,
		ProbedAt:           time.Now().UTC(),
	}
}

const providerStatusReachable = "reachable"

type baseURLCapabilityPersister interface {
	SaveDiscoveredCapabilitiesForBaseURL(context.Context, string, string, credentials.DiscoveredCapabilities) error
}

func (h *CredentialHandlers) persistDiscoveredCapabilities(ctx context.Context, credID, expectedBaseURL string, result ProviderConnectionResult) {
	if result.Connection != providerStatusReachable {
		return
	}
	caps := providerResultToCapabilities(result)
	if guarded, ok := h.store.(baseURLCapabilityPersister); ok {
		if err := guarded.SaveDiscoveredCapabilitiesForBaseURL(ctx, credID, expectedBaseURL, caps); err != nil {
			slog.Warn("failed to persist discovered credential capabilities", "credential_id", credID, "err", err)
		}
		return
	}
	persister, ok := h.store.(capabilityPersister)
	if !ok {
		return
	}
	if err := persister.SaveDiscoveredCapabilities(ctx, credID, caps); err != nil {
		slog.Warn("failed to persist discovered credential capabilities", "credential_id", credID, "err", err)
	}
}

func (h *CredentialHandlers) discoverCredentialCapabilitiesAsync(credID string, cred credentials.Record) {
	if h.tester == nil || strings.TrimSpace(credID) == "" || strings.TrimSpace(cred.Key) == "" {
		return
	}
	expectedBaseURL := strings.TrimSpace(cred.BaseURL)
	go func() {
		probeCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		result, err := h.tester.TestProviderConnection(probeCtx, cred)
		if err != nil {
			slog.Warn("background credential discovery failed", "credential_id", credID, "err", err)
			return
		}
		h.persistDiscoveredCapabilities(probeCtx, credID, expectedBaseURL, result)
	}()
}

func (h *CredentialHandlers) TestProviderConnectionHandler(w http.ResponseWriter, r *http.Request) {
	principal, ok := PrincipalFromContext(r.Context())
	if !ok || principal.ID == "" {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}
	activeNS := activeNamespaceOrPrincipal(r, principal)
	if activeNS == "" || !canManageActiveNamespace(r.Context(), principal) {
		http.Error(w, "Forbidden: namespace admin or owner required", http.StatusForbidden)
		return
	}
	if h.tester == nil {
		http.Error(w, "Provider connection testing is unavailable", http.StatusServiceUnavailable)
		return
	}
	getter, ok := h.store.(providerCredentialRecordGetter)
	if !ok {
		http.Error(w, "Credential lookup is unavailable", http.StatusServiceUnavailable)
		return
	}
	var request struct {
		CredentialID string `json:"credentialId"`
	}
	if !decodeIdentityRequest(w, r, &request) {
		return
	}
	if strings.TrimSpace(request.CredentialID) == "" {
		http.Error(w, "Credential ID is required", http.StatusBadRequest)
		return
	}
	credential, metadata, err := getter.GetRecordByIDInNamespace(r.Context(), request.CredentialID, principal.ID, activeNS, "")
	if err != nil {
		http.Error(w, "Credential not found", http.StatusNotFound)
		return
	}
	if metadata.Service != credentials.ServiceOpenAI {
		http.Error(w, "Connection testing is available for OpenAI-compatible credentials", http.StatusBadRequest)
		return
	}
	result, err := h.tester.TestProviderConnection(r.Context(), credential)
	if err != nil {
		http.Error(w, "Unable to test provider connection", http.StatusBadGateway)
		return
	}
	h.persistDiscoveredCapabilities(r.Context(), metadata.ID, credential.BaseURL, result)
	writeJSON(w, http.StatusOK, result)
}

func (h *CredentialHandlers) DeleteCredentialByIDHandler(w http.ResponseWriter, r *http.Request) {
	principal, ok := PrincipalFromContext(r.Context())
	if !ok || principal.ID == "" {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}
	credID := strings.TrimSpace(r.URL.Query().Get("id"))
	if credID == "" {
		http.Error(w, "Credential id is required", http.StatusBadRequest)
		return
	}
	type idDeleter interface {
		DeleteByIDAudited(context.Context, string, string, string, bool) (bool, error)
	}
	deleter, ok := h.store.(idDeleter)
	if !ok {
		http.Error(w, "Credential removal by id is unavailable", http.StatusServiceUnavailable)
		return
	}
	activeNS := activeNamespaceOrPrincipal(r, principal)
	deleted, err := deleter.DeleteByIDAudited(r.Context(), principal.ID, activeNS, credID, canManageActiveNamespace(r.Context(), principal))
	if err != nil {
		if errors.Is(err, credentials.ErrAuditUnavailable) {
			http.Error(w, "Credential change was not saved because audit storage is unavailable", http.StatusServiceUnavailable)
			return
		}
		http.Error(w, "Unable to remove credential", http.StatusInternalServerError)
		return
	}
	if !deleted {
		http.Error(w, "Credential not found", http.StatusNotFound)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *CredentialHandlers) UpdateCredentialByIDHandler(w http.ResponseWriter, r *http.Request) {
	principal, ok := PrincipalFromContext(r.Context())
	if !ok || principal.ID == "" {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}
	credID := strings.TrimSpace(r.URL.Query().Get("id"))
	if credID == "" {
		http.Error(w, "Credential id is required", http.StatusBadRequest)
		return
	}
	type idUpdater interface {
		UpdateByIDAudited(context.Context, string, string, string, bool, credentials.UpdatePatch) (credentials.Metadata, error)
	}
	updater, ok := h.store.(idUpdater)
	if !ok {
		http.Error(w, "Credential update by id is unavailable", http.StatusServiceUnavailable)
		return
	}
	var request apiv1.UpdateCredentialRequest
	if !decodeIdentityRequest(w, r, &request) {
		return
	}
	activeNS := activeNamespaceOrPrincipal(r, principal)
	updated, err := updater.UpdateByIDAudited(
		r.Context(),
		principal.ID,
		activeNS,
		credID,
		canManageActiveNamespace(r.Context(), principal),
		credentials.UpdatePatch{
			Name:              request.Name,
			Value:             request.Value,
			BaseURL:           request.BaseURL,
			DefaultModel:      request.DefaultModel,
			AuthType:          request.AuthType,
			APIMode:           request.APIMode,
			RequestsPerMinute: request.RequestsPerMinute,
			MaxConcurrent:     request.MaxConcurrent,
			TokensPerMinute:   request.TokensPerMinute,
		},
	)
	if err != nil {
		switch {
		case errors.Is(err, credentials.ErrAuditUnavailable):
			slog.Error("credential update rolled back because its audit event could not be stored", "id", credID, "operation", "update")
			http.Error(w, "Credential change was not saved because audit storage is unavailable", http.StatusServiceUnavailable)
		case errors.Is(err, credentials.ErrCredentialNotFound):
			http.Error(w, "Credential not found", http.StatusNotFound)
		case errors.Is(err, credentials.ErrCredentialNameConflict):
			http.Error(w, "Credential name already exists in this scope", http.StatusConflict)
		default:
			http.Error(w, err.Error(), http.StatusBadRequest)
		}
		return
	}
	SetAuditResource(r.Context(), updated.ID, updated.Name)
	if updated.Service == credentials.ServiceOpenAI && (request.BaseURL != nil || (request.Value != nil && *request.Value != "")) {
		if getter, ok := h.store.(providerCredentialRecordGetter); ok {
			if rec, _, gerr := getter.GetRecordByIDInNamespace(r.Context(), updated.ID, principal.ID, activeNS, ""); gerr == nil {
				h.discoverCredentialCapabilitiesAsync(updated.ID, rec)
			}
		}
	}
	writeJSON(w, http.StatusOK, credentialMetadataToAPI(updated))
}

func credentialMetadataToAPI(item credentials.Metadata) apiv1.CredentialMetadata {
	var discovered *apiv1.DiscoveredCapabilities
	if item.DiscoveredCapabilities != nil {
		discovered = &apiv1.DiscoveredCapabilities{
			ChatCompletions:    item.DiscoveredCapabilities.ChatCompletions,
			ResponsesAPI:       item.DiscoveredCapabilities.ResponsesAPI,
			SupportedAPIModes:  append([]string(nil), item.DiscoveredCapabilities.SupportedAPIModes...),
			RecommendedAPIMode: item.DiscoveredCapabilities.RecommendedAPIMode,
			ProbedAt:           item.DiscoveredCapabilities.ProbedAt,
		}
	}
	return apiv1.CredentialMetadata{
		ID:                     item.ID,
		Service:                item.Service,
		Name:                   item.Name,
		Scope:                  item.Scope,
		Namespace:              item.Namespace,
		SandboxName:            item.SandboxName,
		BaseURL:                item.BaseURL,
		DefaultModel:           item.DefaultModel,
		AuthType:               item.AuthType,
		APIMode:                item.APIMode,
		DiscoveredCapabilities: discovered,
		RequestsPerMinute:      item.RequestsPerMinute,
		MaxConcurrent:          item.MaxConcurrent,
		TokensPerMinute:        item.TokensPerMinute,
		LastUsedAt:             item.LastUsedAt,
		ExpiresAt:              item.ExpiresAt,
		UpdatedAt:              item.UpdatedAt,
		Attribution: apiv1.Attribution{
			CreatedBy:            item.CreatedBy,
			CreatedByDisplayName: item.CreatedByDisplayName,
			UpdatedBy:            item.UpdatedBy,
			UpdatedByDisplayName: item.UpdatedByDisplayName,
		},
	}
}

// GitCredentialRouter returns a Chi router for git credentials.
func (h *CredentialHandlers) GitCredentialRouter() chi.Router {
	r := chi.NewRouter()
	r.Put("/", h.SetGitCredentialHandler)
	r.Delete("/", h.DeleteGitCredentialHandler)
	return r
}

func (h *CredentialHandlers) initRouter() chi.Router {
	r := chi.NewRouter()
	r.Mount("/api/v1/credentials", h.CredentialRouter())
	r.Mount("/api/v1/git-credentials", h.GitCredentialRouter())
	r.Mount("/credentials", h.CredentialRouter())
	r.Mount("/git-credentials", h.GitCredentialRouter())
	return r
}

func (h *CredentialHandlers) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if h.router == nil {
		h.router = h.initRouter()
	}
	h.router.ServeHTTP(w, r)
}

func (h *CredentialHandlers) ListCredentialsHandler(w http.ResponseWriter, r *http.Request) {
	principal, ok := PrincipalFromContext(r.Context())
	if !ok || principal.ID == "" {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}
	h.listCredentials(w, r, principal)
}

func parseProviderCredentialScope(
	r *http.Request,
	principal identity.Principal,
	allowName bool,
) (activeNS, credName string, status int, msg string) {
	query := r.URL.Query()
	scopeParam := query.Get(queryParamScope)
	credName = query.Get("name")
	for key := range query {
		if key != queryParamScope && (!allowName || key != "name") {
			return "", "", http.StatusBadRequest, errInvalidCredentialScope
		}
	}
	if scopeParam != "" && scopeParam != credentials.ScopeNamespace {
		return "", "", http.StatusBadRequest, errInvalidCredentialScope
	}
	if allowName {
		if err := credentials.ValidateCredentialName(credName); err != nil {
			return "", "", http.StatusBadRequest, "Invalid credential name"
		}
	}
	activeNS = activeNamespaceOrPrincipal(r, principal)
	if activeNS == "" || !canManageActiveNamespace(r.Context(), principal) {
		return "", "", http.StatusForbidden, "Forbidden: namespace admin or owner required"
	}
	return activeNS, credName, 0, ""
}

func (h *CredentialHandlers) SetCredentialHandler(w http.ResponseWriter, r *http.Request) {
	principal, ok := PrincipalFromContext(r.Context())
	if !ok || principal.ID == "" {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}
	service := chi.URLParam(r, "service")
	if service == "" {
		service = strings.TrimPrefix(r.URL.Path, credentialsPath+"/")
	}
	descriptor, ok := credentials.LookupService(service)
	if !ok || descriptor.Kind != credentials.ServiceKindProvider {
		http.NotFound(w, r)
		return
	}
	activeNS, _, status, msg := parseProviderCredentialScope(r, principal, false)
	if status != 0 {
		http.Error(w, msg, status)
		return
	}
	var request apiv1.SetCredentialRequest
	if !decodeIdentityRequest(w, r, &request) {
		return
	}
	opts := credentials.Options{
		Name:              request.Name,
		BaseURL:           request.BaseURL,
		DefaultModel:      request.DefaultModel,
		AuthType:          request.AuthType,
		APIMode:           request.APIMode,
		RequestsPerMinute: request.RequestsPerMinute,
		MaxConcurrent:     request.MaxConcurrent,
		TokensPerMinute:   request.TokensPerMinute,
	}
	nsStore, ok := h.store.(namespaceProviderCredentialStore)
	if !ok {
		http.Error(w, "Namespace credentials are unavailable", http.StatusServiceUnavailable)
		return
	}
	err := nsStore.SetNamespaceAudited(r.Context(), principal.ID, activeNS, service, request.Value, opts)
	if err != nil {
		if errors.Is(err, credentials.ErrAuditUnavailable) {
			slog.Error("credential mutation rolled back because its audit event could not be stored", "service", service, "operation", "set")
			http.Error(w, "Credential change was not saved because audit storage is unavailable", http.StatusServiceUnavailable)
			return
		}
		http.Error(w, "Invalid or unavailable credential request", http.StatusBadRequest)
		h.recordFailedCredentialAttempt(r.Context(), principal.ID, "set_service_credential", service)
		return
	}
	if service == credentials.ServiceOpenAI {
		type namespaceCredentialLister interface {
			ListInNamespace(context.Context, string, string) ([]credentials.Metadata, error)
		}
		if lister, ok := h.store.(namespaceCredentialLister); ok {
			if list, lerr := lister.ListInNamespace(r.Context(), principal.ID, activeNS); lerr == nil {
				for _, item := range list {
					if item.Service == service && strings.TrimSpace(item.Name) == strings.TrimSpace(request.Name) {
						if getter, ok := h.store.(providerCredentialRecordGetter); ok {
							if rec, _, gerr := getter.GetRecordByIDInNamespace(r.Context(), item.ID, principal.ID, activeNS, ""); gerr == nil {
								h.discoverCredentialCapabilitiesAsync(item.ID, rec)
							}
						}
						break
					}
				}
			}
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *CredentialHandlers) DeleteCredentialHandler(w http.ResponseWriter, r *http.Request) {
	principal, ok := PrincipalFromContext(r.Context())
	if !ok || principal.ID == "" {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}
	service := chi.URLParam(r, "service")
	if service == "" {
		service = strings.TrimPrefix(r.URL.Path, credentialsPath+"/")
	}
	descriptor, ok := credentials.LookupService(service)
	if !ok || descriptor.Kind != credentials.ServiceKindProvider {
		http.NotFound(w, r)
		return
	}
	activeNS, credName, status, msg := parseProviderCredentialScope(r, principal, true)
	if status != 0 {
		http.Error(w, msg, status)
		return
	}
	if r.ContentLength > 0 {
		http.Error(w, "Remove request must not have a body", http.StatusBadRequest)
		return
	}
	nsStore, ok := h.store.(namespaceProviderCredentialStore)
	if !ok {
		http.Error(w, "Namespace credentials are unavailable", http.StatusServiceUnavailable)
		return
	}
	err := nsStore.DeleteNamespaceAudited(r.Context(), principal.ID, activeNS, service, credName)
	if err != nil {
		if errors.Is(err, credentials.ErrAuditUnavailable) {
			slog.Error("credential removal rolled back because its audit event could not be stored", "service", service, "operation", "remove")
			http.Error(w, "Credential change was not saved because audit storage is unavailable", http.StatusServiceUnavailable)
			return
		}
		http.Error(w, "Unable to remove credential", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *CredentialHandlers) SetGitCredentialHandler(w http.ResponseWriter, r *http.Request) {
	principal, ok := PrincipalFromContext(r.Context())
	if !ok || principal.ID == "" {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}
	h.serveGitCredentials(w, r, principal)
}

func (h *CredentialHandlers) DeleteGitCredentialHandler(w http.ResponseWriter, r *http.Request) {
	principal, ok := PrincipalFromContext(r.Context())
	if !ok || principal.ID == "" {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}
	h.serveGitCredentials(w, r, principal)
}

func (h *CredentialHandlers) listCredentials(w http.ResponseWriter, r *http.Request, principal identity.Principal) {
	activeNS := activeNamespaceOrPrincipal(r, principal)
	var items []credentials.Metadata
	var err error
	if nsStore, ok := h.store.(namespaceProviderCredentialStore); ok {
		items, err = nsStore.ListInNamespace(r.Context(), principal.ID, activeNS)
	} else {
		items, err = h.store.List(r.Context(), principal.ID)
	}
	if err != nil {
		http.Error(w, "Unable to list credentials", http.StatusInternalServerError)
		return
	}
	combined := make([]apiv1.CredentialMetadata, 0, len(items))
	for _, item := range items {
		descriptor, ok := credentials.LookupService(item.Service)
		if ok && descriptor.Kind == credentials.ServiceKindProvider {
			combined = append(combined, credentialMetadataToAPI(item))
		}
	}
	if h.git != nil {
		var gitItems []credentials.GitMetadata
		var err error
		if nsGit, ok := h.git.(namespaceGitCredentialStore); ok {
			gitItems, err = nsGit.ListInNamespace(r.Context(), principal.ID, activeNS)
		} else {
			gitItems, err = h.git.List(r.Context(), principal.ID)
		}
		if err != nil {
			http.Error(w, "Unable to list credentials", http.StatusInternalServerError)
			return
		}
		for _, item := range gitItems {
			descriptor, ok := credentials.LookupService(item.Service)
			if ok && descriptor.Kind == credentials.ServiceKindGitRepository {
				combined = append(combined, apiv1.CredentialMetadata{ID: item.ID, Service: item.Service, Scope: item.Scope,
					Namespace: item.Namespace, SandboxName: item.SandboxName, Repository: item.Repository, UpdatedAt: item.UpdatedAt})
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": combined})
}

func parseGitCredentialTarget(r *http.Request, principal identity.Principal) (repository, activeNS string, status int, msg string) {
	query := r.URL.Query()
	repository = query.Get("repository")
	scopeParam := query.Get(queryParamScope)
	for key := range query {
		if key != "repository" && key != queryParamScope {
			return "", "", http.StatusBadRequest, "Repository and optional namespace scope are required"
		}
	}
	if repository == "" || len(query["repository"]) != 1 {
		return "", "", http.StatusBadRequest, "Repository and optional namespace scope are required"
	}
	if scopeParam != "" && scopeParam != credentials.ScopeNamespace {
		return "", "", http.StatusBadRequest, errInvalidCredentialScope
	}
	activeNS = activeNamespaceOrPrincipal(r, principal)
	if activeNS == "" || !canManageActiveNamespace(r.Context(), principal) {
		return "", "", http.StatusForbidden, "Forbidden: namespace admin or owner required"
	}
	return repository, activeNS, 0, ""
}

func (h *CredentialHandlers) serveGitCredentials(w http.ResponseWriter, r *http.Request, principal identity.Principal) {
	descriptor, registered := credentials.LookupService(credentials.ServiceGitHub)
	if !registered || descriptor.Kind != credentials.ServiceKindGitRepository || h.git == nil {
		http.Error(w, "Git credential store is unavailable", http.StatusServiceUnavailable)
		return
	}
	repository, activeNS, status, msg := parseGitCredentialTarget(r, principal)
	if status != 0 {
		http.Error(w, msg, status)
		return
	}
	switch r.Method {
	case http.MethodPut:
		if r.ContentLength > credentials.MaxCredentialLen+1024 {
			http.Error(w, "Credential request is too large", http.StatusRequestEntityTooLarge)
			return
		}
		var request apiv1.SetGitCredentialRequest
		if !decodeIdentityRequest(w, r, &request) {
			return
		}
		nsGit, ok := h.git.(namespaceGitCredentialStore)
		if !ok {
			http.Error(w, "Namespace Git credentials are unavailable", http.StatusServiceUnavailable)
			return
		}
		err := nsGit.SetNamespaceAudited(r.Context(), principal.ID, activeNS, repository, request.Value)
		if err != nil {
			if errors.Is(err, credentials.ErrAuditUnavailable) {
				slog.Error("credential mutation rolled back because its audit event could not be stored", "service", credentials.ServiceGitHub, "operation", "set")
				http.Error(w, "Credential change was not saved because audit storage is unavailable", http.StatusServiceUnavailable)
				return
			}
			http.Error(w, "Invalid GitHub credential request", http.StatusBadRequest)
			h.recordFailedCredentialAttempt(r.Context(), principal.ID, "set_service_credential", credentials.ServiceGitHub)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	case http.MethodDelete:
		if r.ContentLength > 0 {
			http.Error(w, "Remove request must not have a body", http.StatusBadRequest)
			return
		}
		nsGit, ok := h.git.(namespaceGitCredentialStore)
		if !ok {
			http.Error(w, "Namespace Git credentials are unavailable", http.StatusServiceUnavailable)
			return
		}
		err := nsGit.DeleteNamespaceAudited(r.Context(), principal.ID, activeNS, repository)
		if err != nil {
			if errors.Is(err, credentials.ErrAuditUnavailable) {
				slog.Error("credential removal rolled back because its audit event could not be stored", "service", credentials.ServiceGitHub, "operation", "remove")
				http.Error(w, "Credential change was not saved because audit storage is unavailable", http.StatusServiceUnavailable)
				return
			}
			http.Error(w, "Unable to remove GitHub credential", http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	default:
		methodNotAllowed(w)
	}
}

func (h *CredentialHandlers) recordFailedCredentialAttempt(ctx context.Context, actorID, action, service string) {
	if h.users == nil {
		return
	}
	if err := h.users.Audit(ctx, actorID, action, service, false); err != nil {
		slog.Error("failed to record rejected credential mutation audit event", "service", service, "operation", action)
	}
}

func activeNamespaceOrPrincipal(r *http.Request, principal identity.Principal) string {
	if ns, ok := TenantNamespaceFromContext(r.Context()); ok {
		return strings.TrimSpace(ns)
	}
	return strings.TrimSpace(principal.Namespace)
}
