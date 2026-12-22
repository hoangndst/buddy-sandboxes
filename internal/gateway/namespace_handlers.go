package gateway

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	sandboxesv1alpha1 "github.com/hoangndst/buddy-sandboxes/api/v1alpha1"
	"github.com/hoangndst/buddy-sandboxes/internal/identity"
	"github.com/hoangndst/buddy-sandboxes/internal/provisioning"
	apiv1 "github.com/hoangndst/buddy-sandboxes/pkg/api/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

type NamespaceMembershipStore interface {
	GetNamespaceMembership(ctx context.Context, namespace, userID string) (identity.NamespaceMembership, error)
	ListUserNamespaces(ctx context.Context, userID string) ([]identity.NamespaceSummary, error)
	UpdateNamespaceDisplayName(ctx context.Context, namespace, displayName, actorID string) (identity.NamespaceSummary, error)
	ListNamespaceMembers(ctx context.Context, namespace string) ([]identity.NamespaceMember, error)
	UpdateNamespaceMemberRole(ctx context.Context, namespace, targetUserID, nextRole, actorID string) (identity.NamespaceMember, error)
	RemoveNamespaceMember(ctx context.Context, namespace, targetUserID, actorID string) error
	CreateNamespaceInvitation(ctx context.Context, namespace, invitedEmail, role, invitedBy string, ttl time.Duration) (identity.NamespaceInvitation, string, error)
	ListNamespaceInvitations(ctx context.Context, namespace string) ([]identity.NamespaceInvitation, error)
	RevokeNamespaceInvitation(ctx context.Context, namespace, invitationID, actorID string) error
	VerifyNamespaceInvitation(ctx context.Context, rawToken string) (identity.NamespaceInvitationPreview, error)
	AcceptNamespaceInvitation(ctx context.Context, rawToken string, principal identity.Principal) (identity.NamespaceMembership, error)
	DeleteNamespace(ctx context.Context, namespace, actorID string, preDBCleanup func(context.Context) error) error
}

type namespaceAuditLister interface {
	ListNamespaceAuditEvents(ctx context.Context, filter identity.NamespaceAuditFilter) (identity.NamespaceAuditPage, error)
}

type NamespaceHandlers struct {
	store           NamespaceMembershipStore
	kubeClient      client.Client
	systemNamespace string
	provisioner     provisioning.UserProvisioner
	admission       provisioning.AdmissionConfig
}

func NewNamespaceHandlers(store NamespaceMembershipStore) *NamespaceHandlers {
	return &NamespaceHandlers{store: store}
}

// SetProvisioner configures asynchronous namespace provisioning for self-service creation.
func (h *NamespaceHandlers) SetProvisioner(p provisioning.UserProvisioner, admission provisioning.AdmissionConfig) {
	h.provisioner = p
	h.admission = admission
}

// SetKubernetesClient configures the Kubernetes client and system namespace used to delete Tenant CRs.
func (h *NamespaceHandlers) SetKubernetesClient(kubeClient client.Client, systemNamespace string) {
	h.kubeClient = kubeClient
	h.systemNamespace = strings.TrimSpace(systemNamespace)
}

func (h *NamespaceHandlers) requireStore(w http.ResponseWriter) bool {
	if h == nil || h.store == nil {
		http.Error(w, "Namespace membership store is unavailable", http.StatusServiceUnavailable)
		return false
	}
	return true
}

func (h *NamespaceHandlers) ListNamespaces(w http.ResponseWriter, r *http.Request) {
	if !h.requireStore(w) {
		return
	}
	principal, ok := PrincipalFromContext(r.Context())
	if !ok || principal.ID == "" {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}
	items, err := h.store.ListUserNamespaces(r.Context(), principal.ID)
	if err != nil {
		http.Error(w, "Unable to list namespaces", http.StatusInternalServerError)
		return
	}
	resp := make([]apiv1.NamespaceSummary, 0, len(items))
	for _, item := range items {
		resp = append(resp, namespaceSummaryToAPI(item))
	}
	writeJSON(w, http.StatusOK, apiv1.ListNamespacesResponse{Items: resp})
}

func (h *NamespaceHandlers) CreateNamespace(w http.ResponseWriter, r *http.Request) {
	principal, ok := PrincipalFromContext(r.Context())
	if !ok || principal.ID == "" {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}
	if h.provisioner == nil {
		http.Error(w, "Namespace provisioning is unavailable", http.StatusServiceUnavailable)
		return
	}
	var req apiv1.CreateNamespaceRequest
	if !decodeIdentityRequest(w, r, &req) {
		return
	}
	displayName := strings.TrimSpace(req.DisplayName)
	if displayName == "" || len(displayName) > 80 {
		http.Error(w, "A valid displayName (1-80 characters) is required", http.StatusBadRequest)
		return
	}
	idemKey := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	if idemKey == "" {
		idemKey = strings.TrimSpace(req.IdempotencyKey)
	}
	if idemKey == "" {
		http.Error(w, "Idempotency-Key header or idempotencyKey is required", http.StatusBadRequest)
		return
	}
	op, existing, err := h.provisioner.Reserve(r.Context(), provisioning.ReservationRequest{
		ActorUserID:    principal.ID,
		Source:         provisioning.ReservationSourceUser,
		Action:         provisioning.ReservationActionCreateNS,
		DisplayName:    displayName,
		IdempotencyKey: idemKey,
	}, h.admission)
	if err != nil {
		switch {
		case errors.Is(err, provisioning.ErrDisabled):
			http.Error(w, "Namespace provisioning is disabled", http.StatusServiceUnavailable)
		case errors.Is(err, provisioning.ErrNamespaceQuotaExceeded):
			http.Error(w, "Owned namespace quota exceeded", http.StatusForbidden)
		case errors.Is(err, provisioning.ErrCapacity):
			http.Error(w, "Namespace provisioning capacity is exhausted", http.StatusTooManyRequests)
		case errors.Is(err, provisioning.ErrIdempotency):
			http.Error(w, err.Error(), http.StatusConflict)
		default:
			http.Error(w, "Unable to reserve namespace", http.StatusInternalServerError)
		}
		return
	}
	status := http.StatusAccepted
	if existing {
		status = http.StatusOK
	}
	writeJSON(w, status, operationToProvisioningResponse(op))
}

func (h *NamespaceHandlers) GetProvisioningStatus(w http.ResponseWriter, r *http.Request) {
	principal, ok := PrincipalFromContext(r.Context())
	if !ok || principal.ID == "" {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}
	if h.provisioner == nil {
		http.Error(w, "Namespace provisioning is unavailable", http.StatusServiceUnavailable)
		return
	}
	opID := strings.TrimSpace(chi.URLParam(r, "operationID"))
	if !operationIDPattern.MatchString(opID) {
		http.NotFound(w, r)
		return
	}
	type userOperationGetter interface {
		GetUserOperation(context.Context, string, string) (provisioning.Operation, error)
	}
	var op provisioning.Operation
	var err error
	if uog, ok := h.provisioner.(userOperationGetter); ok {
		op, err = uog.GetUserOperation(r.Context(), principal.ID, opID)
	} else {
		op, err = h.provisioner.GetOperation(r.Context(), opID)
	}
	if err != nil {
		if errors.Is(err, provisioning.ErrOperation) {
			http.NotFound(w, r)
			return
		}
		http.Error(w, "Unable to load provisioning status", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, operationToProvisioningResponse(op))
}

func operationToProvisioningResponse(op provisioning.Operation) apiv1.NamespaceProvisioningResponse {
	return apiv1.NamespaceProvisioningResponse{
		OperationID: op.ID,
		Namespace:   op.Namespace,
		DisplayName: op.DisplayName,
		Status:      op.Status,
		Stage:       op.Stage,
		FailureCode: op.FailureCode,
		RetryAt:     op.RetryAt,
		CreatedAt:   op.CreatedAt,
		UpdatedAt:   op.UpdatedAt,
	}
}

func namespaceSummaryToAPI(item identity.NamespaceSummary) apiv1.NamespaceSummary {
	return apiv1.NamespaceSummary{
		Name:        item.Name,
		DisplayName: item.DisplayName,
		Role:        item.Role,
		IsDefault:   item.IsDefault,
		MemberCount: item.MemberCount,
		IsShared:    item.IsShared || item.MemberCount > 1,
	}
}

func (h *NamespaceHandlers) UpdateNamespace(w http.ResponseWriter, r *http.Request) {
	if !h.requireStore(w) {
		return
	}
	principal, ok := PrincipalFromContext(r.Context())
	if !ok || principal.ID == "" {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}
	namespace := strings.TrimSpace(chi.URLParam(r, "namespace"))
	var req apiv1.UpdateNamespaceRequest
	if !decodeIdentityRequest(w, r, &req) {
		return
	}
	updated, err := h.store.UpdateNamespaceDisplayName(r.Context(), namespace, req.DisplayName, principal.ID)
	if err != nil {
		writeNamespaceStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, apiv1.NamespaceSummary{
		Name:        updated.Name,
		DisplayName: updated.DisplayName,
		Role:        updated.Role,
		IsDefault:   updated.IsDefault,
	})
}

func (h *NamespaceHandlers) ListMembers(w http.ResponseWriter, r *http.Request) {
	if !h.requireStore(w) {
		return
	}
	principal, ok := PrincipalFromContext(r.Context())
	if !ok || principal.ID == "" {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}
	namespace := strings.TrimSpace(chi.URLParam(r, "namespace"))
	if principal.Role != roleAdmin {
		if _, err := h.store.GetNamespaceMembership(r.Context(), namespace, principal.ID); err != nil {
			writeNamespaceStoreError(w, err)
			return
		}
	}
	members, err := h.store.ListNamespaceMembers(r.Context(), namespace)
	if err != nil {
		http.Error(w, "Unable to list namespace members", http.StatusInternalServerError)
		return
	}
	items := make([]apiv1.NamespaceMember, 0, len(members))
	for _, m := range members {
		items = append(items, apiv1.NamespaceMember{
			UserID:      m.UserID,
			Email:       m.Email,
			DisplayName: m.DisplayName,
			Role:        m.Role,
			CreatedAt:   m.CreatedAt,
		})
	}
	writeJSON(w, http.StatusOK, apiv1.ListNamespaceMembersResponse{Items: items})
}

func (h *NamespaceHandlers) UpdateMemberRole(w http.ResponseWriter, r *http.Request) {
	if !h.requireStore(w) {
		return
	}
	principal, ok := PrincipalFromContext(r.Context())
	if !ok || principal.ID == "" {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}
	namespace := strings.TrimSpace(chi.URLParam(r, "namespace"))
	targetUserID := strings.TrimSpace(chi.URLParam(r, "userId"))
	var req apiv1.UpdateNamespaceMemberRoleRequest
	if !decodeIdentityRequest(w, r, &req) {
		return
	}
	updated, err := h.store.UpdateNamespaceMemberRole(r.Context(), namespace, targetUserID, strings.TrimSpace(req.Role), principal.ID)
	if err != nil {
		writeNamespaceStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, apiv1.NamespaceMember{
		UserID:      updated.UserID,
		Email:       updated.Email,
		DisplayName: updated.DisplayName,
		Role:        updated.Role,
		CreatedAt:   updated.CreatedAt,
	})
}

func (h *NamespaceHandlers) RemoveMember(w http.ResponseWriter, r *http.Request) {
	if !h.requireStore(w) {
		return
	}
	principal, ok := PrincipalFromContext(r.Context())
	if !ok || principal.ID == "" {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}
	namespace := strings.TrimSpace(chi.URLParam(r, "namespace"))
	targetUserID := strings.TrimSpace(chi.URLParam(r, "userId"))
	if err := h.store.RemoveNamespaceMember(r.Context(), namespace, targetUserID, principal.ID); err != nil {
		writeNamespaceStoreError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *NamespaceHandlers) CreateInvitation(w http.ResponseWriter, r *http.Request) {
	if !h.requireStore(w) {
		return
	}
	principal, ok := PrincipalFromContext(r.Context())
	if !ok || principal.ID == "" {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}
	namespace := strings.TrimSpace(chi.URLParam(r, "namespace"))
	var req apiv1.CreateNamespaceInvitationRequest
	if !decodeIdentityRequest(w, r, &req) {
		return
	}
	role := strings.TrimSpace(req.Role)
	if role == "" {
		role = identity.NamespaceRoleMember
	}
	inv, rawToken, err := h.store.CreateNamespaceInvitation(r.Context(), namespace, req.Email, role, principal.ID, identity.DefaultInvitationTTL)
	if err != nil {
		writeNamespaceStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, apiv1.CreateNamespaceInvitationResponse{
		Invitation: invitationToAPI(inv),
		Token:      rawToken,
	})
}

func (h *NamespaceHandlers) ListInvitations(w http.ResponseWriter, r *http.Request) {
	if !h.requireStore(w) {
		return
	}
	principal, ok := PrincipalFromContext(r.Context())
	if !ok || principal.ID == "" {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}
	namespace := strings.TrimSpace(chi.URLParam(r, "namespace"))
	membership, err := h.store.GetNamespaceMembership(r.Context(), namespace, principal.ID)
	if err != nil {
		writeNamespaceStoreError(w, err)
		return
	}
	if !identity.CanManageNamespaceResources(membership.Role) {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	}
	invitations, err := h.store.ListNamespaceInvitations(r.Context(), namespace)
	if err != nil {
		http.Error(w, "Unable to list invitations", http.StatusInternalServerError)
		return
	}
	items := make([]apiv1.NamespaceInvitation, 0, len(invitations))
	for _, inv := range invitations {
		items = append(items, invitationToAPI(inv))
	}
	writeJSON(w, http.StatusOK, apiv1.ListNamespaceInvitationsResponse{Items: items})
}

func (h *NamespaceHandlers) RevokeInvitation(w http.ResponseWriter, r *http.Request) {
	if !h.requireStore(w) {
		return
	}
	principal, ok := PrincipalFromContext(r.Context())
	if !ok || principal.ID == "" {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}
	namespace := strings.TrimSpace(chi.URLParam(r, "namespace"))
	invitationID := strings.TrimSpace(chi.URLParam(r, "invitationId"))
	if err := h.store.RevokeNamespaceInvitation(r.Context(), namespace, invitationID, principal.ID); err != nil {
		writeNamespaceStoreError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *NamespaceHandlers) ListAuditEvents(w http.ResponseWriter, r *http.Request) {
	if !h.requireStore(w) {
		return
	}
	lister, ok := h.store.(namespaceAuditLister)
	if !ok {
		http.Error(w, "Namespace audit log is unavailable", http.StatusServiceUnavailable)
		return
	}
	principal, ok := PrincipalFromContext(r.Context())
	if !ok || principal.ID == "" {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}
	namespace := strings.TrimSpace(chi.URLParam(r, "namespace"))
	if principal.Role != roleAdmin {
		membership, err := h.store.GetNamespaceMembership(r.Context(), namespace, principal.ID)
		if err != nil {
			writeNamespaceStoreError(w, err)
			return
		}
		if membership.Role != identity.NamespaceRoleOwner && membership.Role != identity.NamespaceRoleAdmin {
			http.Error(w, "Forbidden: only namespace owners or admins can view audit logs", http.StatusForbidden)
			return
		}
	}

	q := r.URL.Query()
	search, err := parseSearchQuery(q.Get("q"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	includeTotal, err := parseIncludeTotal(q.Get("includeTotal"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	filter := identity.NamespaceAuditFilter{
		Namespace:    namespace,
		Action:       q.Get("action"),
		ResourceType: q.Get("resourceType"),
		ActorUserID:  q.Get("actorUserId"),
		Outcome:      q.Get("outcome"),
		Search:       search,
		IncludeTotal: includeTotal,
		Cursor:       q.Get("cursor"),
	}
	if rawLimit := strings.TrimSpace(q.Get("limit")); rawLimit != "" {
		limit, err := strconv.Atoi(rawLimit)
		if err != nil || limit < 1 || limit > 100 {
			http.Error(w, "limit must be between 1 and 100", http.StatusBadRequest)
			return
		}
		filter.Limit = limit
	}
	if rawFrom := strings.TrimSpace(q.Get("from")); rawFrom != "" {
		parsed, err := time.Parse(time.RFC3339, rawFrom)
		if err != nil {
			http.Error(w, "from must be an RFC3339 timestamp", http.StatusBadRequest)
			return
		}
		filter.From = &parsed
	}
	if rawTo := strings.TrimSpace(q.Get("to")); rawTo != "" {
		parsed, err := time.Parse(time.RFC3339, rawTo)
		if err != nil {
			http.Error(w, "to must be an RFC3339 timestamp", http.StatusBadRequest)
			return
		}
		filter.To = &parsed
	}

	page, err := lister.ListNamespaceAuditEvents(r.Context(), filter)
	if err != nil {
		if errors.Is(err, identity.ErrInvalidAuditCursor) {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		http.Error(w, "Unable to list namespace audit events", http.StatusInternalServerError)
		return
	}
	items := make([]apiv1.NamespaceAuditEvent, 0, len(page.Items))
	for _, item := range page.Items {
		items = append(items, apiv1.NamespaceAuditEvent{
			EventID:          item.EventID,
			Namespace:        item.Namespace,
			OccurredAt:       item.OccurredAt,
			ActorUserID:      item.ActorUserID,
			ActorDisplayName: item.ActorDisplayName,
			ActorEmail:       item.ActorEmail,
			ActorType:        item.ActorType,
			RequestID:        item.RequestID,
			SourceIP:         item.SourceIP,
			UserAgent:        item.UserAgent,
			Action:           item.Action,
			Outcome:          item.Outcome,
			StatusCode:       item.StatusCode,
			Reason:           item.Reason,
			ResourceType:     item.ResourceType,
			ResourceID:       item.ResourceID,
			ResourceName:     item.ResourceName,
			ChangedFields:    item.ChangedFields,
			Metadata:         item.Metadata,
		})
	}
	writeJSON(w, http.StatusOK, apiv1.ListNamespaceAuditResponse{
		Items:      items,
		NextCursor: page.NextCursor,
		HasMore:    page.HasMore,
		Total:      page.Total,
	})
}

func (h *NamespaceHandlers) VerifyInvitation(w http.ResponseWriter, r *http.Request) {
	if !h.requireStore(w) {
		return
	}
	rawToken := r.URL.Query().Get("token")
	preview, err := h.store.VerifyNamespaceInvitation(r.Context(), rawToken)
	if err != nil {
		if errors.Is(err, identity.ErrInvitationNotFound) {
			http.Error(w, "This invitation link is invalid or has expired", http.StatusNotFound)
			return
		}
		http.Error(w, "Unable to verify invitation", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, apiv1.VerifyNamespaceInvitationResponse{
		Namespace:            preview.Namespace,
		NamespaceDisplayName: preview.NamespaceDisplayName,
		InvitedEmail:         preview.InvitedEmail,
		Role:                 preview.Role,
		ExpiresAt:            preview.ExpiresAt,
	})
}

func (h *NamespaceHandlers) AcceptInvitation(w http.ResponseWriter, r *http.Request) {
	if !h.requireStore(w) {
		return
	}
	principal, ok := PrincipalFromContext(r.Context())
	if !ok || principal.ID == "" {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}
	var req apiv1.AcceptNamespaceInvitationRequest
	if !decodeIdentityRequest(w, r, &req) {
		return
	}
	membership, err := h.store.AcceptNamespaceInvitation(r.Context(), req.Token, principal)
	if err != nil {
		writeNamespaceStoreError(w, err)
		return
	}
	if scope, ok := r.Context().Value(auditScopeContextKey{}).(*AuditScope); ok && scope != nil {
		scope.Namespace = membership.Namespace
		scope.ResourceID = membership.UserID
		scope.ResourceName = membership.Namespace
	}
	writeJSON(w, http.StatusOK, apiv1.NamespaceMembershipResponse{
		Namespace: membership.Namespace,
		UserID:    membership.UserID,
		Role:      membership.Role,
		CreatedAt: membership.CreatedAt,
	})
}

func invitationToAPI(inv identity.NamespaceInvitation) apiv1.NamespaceInvitation {
	return apiv1.NamespaceInvitation{
		ID:           inv.ID,
		Namespace:    inv.Namespace,
		InvitedEmail: inv.InvitedEmail,
		Role:         inv.Role,
		InvitedBy:    inv.InvitedBy,
		ExpiresAt:    inv.ExpiresAt,
		AcceptedBy:   inv.AcceptedBy,
		AcceptedAt:   inv.AcceptedAt,
		RevokedAt:    inv.RevokedAt,
		CreatedAt:    inv.CreatedAt,
	}
}

// DeleteNamespace deletes an owner's namespace, its Kubernetes resources, and its database records.
func (h *NamespaceHandlers) DeleteNamespace(w http.ResponseWriter, r *http.Request) {
	if !h.requireStore(w) {
		return
	}
	principal, ok := PrincipalFromContext(r.Context())
	if !ok || principal.ID == "" {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}
	namespace := strings.TrimSpace(chi.URLParam(r, "namespace"))
	err := h.store.DeleteNamespace(r.Context(), namespace, principal.ID, func(ctx context.Context) error {
		return deleteNamespaceKubernetesResources(ctx, h.kubeClient, h.systemNamespace, namespace)
	})
	if err != nil {
		writeNamespaceStoreError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func deletePendingTenantResource(ctx context.Context, kubeClient client.Client, systemNamespace, namespace string) error {
	if kubeClient == nil || strings.TrimSpace(systemNamespace) == "" || strings.TrimSpace(namespace) == "" {
		return nil
	}
	tenant := &sandboxesv1alpha1.Tenant{
		ObjectMeta: metav1.ObjectMeta{
			Name:      namespace,
			Namespace: systemNamespace,
		},
	}
	if err := kubeClient.Delete(ctx, tenant); err != nil && !apierrors.IsNotFound(err) {
		return err
	}
	return nil
}

func deleteNamespaceKubernetesResources(ctx context.Context, kubeClient client.Client, systemNamespace, namespace string) error {
	if kubeClient == nil || strings.TrimSpace(systemNamespace) == "" || strings.TrimSpace(namespace) == "" {
		return nil
	}
	tenant := &sandboxesv1alpha1.Tenant{
		ObjectMeta: metav1.ObjectMeta{
			Name:      namespace,
			Namespace: systemNamespace,
		},
	}
	err := kubeClient.Delete(ctx, tenant)
	if err == nil {
		return nil
	}
	if !apierrors.IsNotFound(err) {
		return err
	}
	// Operator-enabled namespaces created outside Tenant provisioning have no Tenant CR;
	// delete all Sandbox CRs in the namespace using buddy-api's namespace-scoped RoleBinding.
	var sandboxes sandboxesv1alpha1.SandboxList
	if listErr := kubeClient.List(ctx, &sandboxes, client.InNamespace(namespace)); listErr != nil {
		return listErr
	}
	for i := range sandboxes.Items {
		if delErr := kubeClient.Delete(ctx, &sandboxes.Items[i]); delErr != nil && !apierrors.IsNotFound(delErr) {
			return delErr
		}
	}
	return nil
}

func writeNamespaceStoreError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, identity.ErrMembershipNotFound), errors.Is(err, identity.ErrForbiddenNamespaceAction),
		errors.Is(err, identity.ErrCannotRemoveOwner), errors.Is(err, identity.ErrInvitationEmailMismatch):
		http.Error(w, err.Error(), http.StatusForbidden)
	case errors.Is(err, identity.ErrInvitationNotFound), errors.Is(err, identity.ErrUserNotFound):
		http.Error(w, err.Error(), http.StatusNotFound)
	case errors.Is(err, identity.ErrAlreadyMember), errors.Is(err, identity.ErrNamespaceConflict):
		http.Error(w, err.Error(), http.StatusConflict)
	case errors.Is(err, identity.ErrInvalidEmail), errors.Is(err, identity.ErrInvalidNamespaceDisplayName), errors.Is(err, identity.ErrInvalidNamespaceRole):
		http.Error(w, err.Error(), http.StatusBadRequest)
	default:
		http.Error(w, "Unable to process namespace request", http.StatusInternalServerError)
	}
}
