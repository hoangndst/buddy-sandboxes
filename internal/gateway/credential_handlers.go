package gateway

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	sandboxesv1alpha1 "github.com/hoangndst/buddy-sandboxes/api/v1alpha1"
	"github.com/hoangndst/buddy-sandboxes/internal/credentials"
	"github.com/hoangndst/buddy-sandboxes/internal/identity"
	apiv1 "github.com/hoangndst/buddy-sandboxes/pkg/api/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const (
	credentialsPath           = "/api/v1/credentials"
	queryParamScope           = "scope"
	queryParamSandbox         = "sandbox"
	errInvalidCredentialScope = "Invalid credential scope"
)

type providerCredentialStore interface {
	List(context.Context, string) ([]credentials.Metadata, error)
	SetAudited(context.Context, string, string, string, string, string, ...credentials.Options) error
	DeleteAudited(context.Context, string, string, string, string, ...string) error
}

type namespaceProviderCredentialStore interface {
	ListInNamespace(context.Context, string, string) ([]credentials.Metadata, error)
	SetNamespaceAudited(context.Context, string, string, string, string, ...credentials.Options) error
	DeleteNamespaceAudited(context.Context, string, string, string, ...string) error
	SetSandboxAudited(context.Context, string, string, string, string, string, ...credentials.Options) error
	DeleteSandboxAudited(context.Context, string, string, string, string, ...string) error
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
	SetSandboxAudited(context.Context, string, string, string, string, string) error
	DeleteSandboxAudited(context.Context, string, string, string, string) error
}

type CredentialHandlers struct {
	store  providerCredentialStore
	client client.Client
	users  credentialAuditStore
	git    gitCredentialStore
	router chi.Router
}

func (h *CredentialHandlers) SetGitStore(store gitCredentialStore) {
	h.git = store
	h.router = h.initRouter()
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
	r.Patch("/", h.UpdateCredentialByIDHandler)
	r.Delete("/", h.DeleteCredentialByIDHandler)
	r.Route("/{service}", func(srv chi.Router) {
		srv.Put("/", h.SetCredentialHandler)
		srv.Delete("/", h.DeleteCredentialHandler)
	})
	return r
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
	writeJSON(w, http.StatusOK, credentialMetadataToAPI(updated))
}

func credentialMetadataToAPI(item credentials.Metadata) apiv1.CredentialMetadata {
	return apiv1.CredentialMetadata{
		ID:                item.ID,
		Service:           item.Service,
		Name:              item.Name,
		Scope:             item.Scope,
		Namespace:         item.Namespace,
		SandboxName:       item.SandboxName,
		BaseURL:           item.BaseURL,
		DefaultModel:      item.DefaultModel,
		AuthType:          item.AuthType,
		RequestsPerMinute: item.RequestsPerMinute,
		MaxConcurrent:     item.MaxConcurrent,
		TokensPerMinute:   item.TokensPerMinute,
		UpdatedAt:         item.UpdatedAt,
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
	descriptor credentials.ServiceDescriptor,
	allowName bool,
) (activeNS, scope, sandboxName, credName string, status int, msg string) {
	query := r.URL.Query()
	sandboxName = query.Get(queryParamSandbox)
	scopeParam := query.Get(queryParamScope)
	credName = query.Get("name")
	if sandboxName != "" && !descriptor.SupportsSandboxScope {
		return "", "", "", "", http.StatusBadRequest, "Credential service does not support sandbox scope"
	}
	for key := range query {
		if key != queryParamSandbox && key != queryParamScope && (!allowName || key != "name") {
			return "", "", "", "", http.StatusBadRequest, errInvalidCredentialScope
		}
	}
	if sandboxName != "" {
		if scopeParam != "" && scopeParam != credentials.ScopeSandbox {
			return "", "", "", "", http.StatusBadRequest, errInvalidCredentialScope
		}
		if err := validateSandboxName(sandboxName); err != nil {
			return "", "", "", "", http.StatusBadRequest, errInvalidCredentialScope
		}
	} else if scopeParam != "" && scopeParam != credentials.ScopeUser && scopeParam != credentials.ScopeNamespace {
		return "", "", "", "", http.StatusBadRequest, errInvalidCredentialScope
	}
	if allowName {
		if err := credentials.ValidateCredentialName(credName); err != nil {
			return "", "", "", "", http.StatusBadRequest, "Invalid credential name"
		}
	}
	activeNS = activeNamespaceOrPrincipal(r, principal)
	scope = credentials.ScopeUser
	if sandboxName != "" {
		scope = credentials.ScopeSandbox
	} else if scopeParam == credentials.ScopeNamespace {
		if activeNS == "" || !canManageActiveNamespace(r.Context(), principal) {
			return "", "", "", "", http.StatusForbidden, "Forbidden: namespace admin or owner required"
		}
		scope = credentials.ScopeNamespace
	}
	return activeNS, scope, sandboxName, credName, 0, ""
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
	activeNS, scope, sandboxName, _, status, msg := parseProviderCredentialScope(r, principal, descriptor, false)
	if status != 0 {
		http.Error(w, msg, status)
		return
	}
	if scope == credentials.ScopeSandbox {
		if err := h.requireOwnedSandbox(r, activeNS, sandboxName); err != nil {
			http.Error(w, "Sandbox not found", http.StatusNotFound)
			return
		}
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
		RequestsPerMinute: request.RequestsPerMinute,
		MaxConcurrent:     request.MaxConcurrent,
		TokensPerMinute:   request.TokensPerMinute,
	}
	var err error
	switch scope {
	case credentials.ScopeNamespace:
		nsStore, ok := h.store.(namespaceProviderCredentialStore)
		if !ok {
			http.Error(w, "Namespace credentials are unavailable", http.StatusServiceUnavailable)
			return
		}
		err = nsStore.SetNamespaceAudited(r.Context(), principal.ID, activeNS, service, request.Value, opts)
	case credentials.ScopeSandbox:
		if nsStore, ok := h.store.(namespaceProviderCredentialStore); ok {
			err = nsStore.SetSandboxAudited(r.Context(), principal.ID, activeNS, service, sandboxName, request.Value, opts)
		} else {
			err = h.store.SetAudited(r.Context(), principal.ID, service, scope, sandboxName, request.Value, opts)
		}
	default:
		err = h.store.SetAudited(r.Context(), principal.ID, service, scope, sandboxName, request.Value, opts)
	}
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
	activeNS, scope, sandboxName, credName, status, msg := parseProviderCredentialScope(r, principal, descriptor, true)
	if status != 0 {
		http.Error(w, msg, status)
		return
	}
	if r.ContentLength > 0 {
		http.Error(w, "Remove request must not have a body", http.StatusBadRequest)
		return
	}
	var err error
	switch scope {
	case credentials.ScopeNamespace:
		nsStore, ok := h.store.(namespaceProviderCredentialStore)
		if !ok {
			http.Error(w, "Namespace credentials are unavailable", http.StatusServiceUnavailable)
			return
		}
		err = nsStore.DeleteNamespaceAudited(r.Context(), principal.ID, activeNS, service, credName)
	case credentials.ScopeSandbox:
		if nsStore, ok := h.store.(namespaceProviderCredentialStore); ok {
			err = nsStore.DeleteSandboxAudited(r.Context(), principal.ID, activeNS, service, sandboxName, credName)
		} else {
			err = h.store.DeleteAudited(r.Context(), principal.ID, service, scope, sandboxName, credName)
		}
	default:
		err = h.store.DeleteAudited(r.Context(), principal.ID, service, scope, sandboxName, credName)
	}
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

func parseGitCredentialTarget(r *http.Request, principal identity.Principal) (repository, activeNS, scope, sandboxName string, status int, msg string) {
	query := r.URL.Query()
	repository = query.Get("repository")
	sandboxName = query.Get(queryParamSandbox)
	scopeParam := query.Get(queryParamScope)
	for key := range query {
		if key != "repository" && key != queryParamSandbox && key != queryParamScope {
			return "", "", "", "", http.StatusBadRequest, "Repository and optional sandbox or namespace scope are required"
		}
	}
	if repository == "" || len(query["repository"]) != 1 || (query.Has(queryParamSandbox) && sandboxName == "") {
		return "", "", "", "", http.StatusBadRequest, "Repository and optional sandbox or namespace scope are required"
	}
	if sandboxName != "" {
		if scopeParam != "" && scopeParam != credentials.ScopeSandbox {
			return "", "", "", "", http.StatusBadRequest, errInvalidCredentialScope
		}
		if err := validateSandboxName(sandboxName); err != nil {
			return "", "", "", "", http.StatusBadRequest, errInvalidCredentialScope
		}
	} else if scopeParam != "" && scopeParam != credentials.ScopeUser && scopeParam != credentials.ScopeNamespace {
		return "", "", "", "", http.StatusBadRequest, errInvalidCredentialScope
	}
	activeNS = activeNamespaceOrPrincipal(r, principal)
	scope = credentials.ScopeUser
	if sandboxName != "" {
		scope = credentials.ScopeSandbox
	} else if scopeParam == credentials.ScopeNamespace {
		if activeNS == "" || !canManageActiveNamespace(r.Context(), principal) {
			return "", "", "", "", http.StatusForbidden, "Forbidden: namespace admin or owner required"
		}
		scope = credentials.ScopeNamespace
	}
	return repository, activeNS, scope, sandboxName, 0, ""
}

func (h *CredentialHandlers) serveGitCredentials(w http.ResponseWriter, r *http.Request, principal identity.Principal) {
	descriptor, registered := credentials.LookupService(credentials.ServiceGitHub)
	if !registered || descriptor.Kind != credentials.ServiceKindGitRepository || h.git == nil {
		http.Error(w, "Git credential store is unavailable", http.StatusServiceUnavailable)
		return
	}
	repository, activeNS, scope, sandboxName, status, msg := parseGitCredentialTarget(r, principal)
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
		var err error
		switch scope {
		case credentials.ScopeNamespace:
			nsGit, ok := h.git.(namespaceGitCredentialStore)
			if !ok {
				http.Error(w, "Namespace Git credentials are unavailable", http.StatusServiceUnavailable)
				return
			}
			err = nsGit.SetNamespaceAudited(r.Context(), principal.ID, activeNS, repository, request.Value)
		case credentials.ScopeSandbox:
			if nsGit, ok := h.git.(namespaceGitCredentialStore); ok {
				err = nsGit.SetSandboxAudited(r.Context(), principal.ID, activeNS, repository, sandboxName, request.Value)
			} else {
				err = h.git.SetAudited(r.Context(), principal.ID, repository, scope, sandboxName, request.Value)
			}
		default:
			err = h.git.SetAudited(r.Context(), principal.ID, repository, scope, sandboxName, request.Value)
		}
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
		var err error
		switch scope {
		case credentials.ScopeNamespace:
			nsGit, ok := h.git.(namespaceGitCredentialStore)
			if !ok {
				http.Error(w, "Namespace Git credentials are unavailable", http.StatusServiceUnavailable)
				return
			}
			err = nsGit.DeleteNamespaceAudited(r.Context(), principal.ID, activeNS, repository)
		case credentials.ScopeSandbox:
			if nsGit, ok := h.git.(namespaceGitCredentialStore); ok {
				err = nsGit.DeleteSandboxAudited(r.Context(), principal.ID, activeNS, repository, sandboxName)
			} else {
				err = h.git.DeleteAudited(r.Context(), principal.ID, repository, scope, sandboxName)
			}
		default:
			err = h.git.DeleteAudited(r.Context(), principal.ID, repository, scope, sandboxName)
		}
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

func (h *CredentialHandlers) requireOwnedSandbox(r *http.Request, namespace, name string) error {
	if namespace == "" {
		return errors.New("user has no assigned namespace")
	}
	sandbox := &sandboxesv1alpha1.Sandbox{}
	return h.client.Get(r.Context(), client.ObjectKey{Namespace: namespace, Name: name}, sandbox)
}
