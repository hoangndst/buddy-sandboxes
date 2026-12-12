package gateway

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	sandboxesv1alpha1 "github.com/hoangndst/buddy-sandboxes/api/v1alpha1"
	"github.com/hoangndst/buddy-sandboxes/internal/identity"
	"github.com/hoangndst/buddy-sandboxes/internal/sessions"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/types"
)

type wsTicketStore interface {
	IssueWSTicket(ctx context.Context, userID, tokenID, purpose, target string) (identity.WSTicket, error)
}

type wsTicketNamespaceStore interface {
	IssueWSTicketInNamespace(ctx context.Context, userID, tokenID, namespace, purpose, target string) (identity.WSTicket, error)
}

type wsTicketSessionStore interface {
	GetSession(ctx context.Context, id string) (*sessions.Session, error)
}

type WSTicketHandlers struct {
	store        wsTicketStore
	sessionStore wsTicketSessionStore
	server       *Server
}

func NewWSTicketHandlers(store wsTicketStore, server *Server) *WSTicketHandlers {
	var sessionStore wsTicketSessionStore
	if server != nil && server.sessionStore != nil {
		sessionStore = server.sessionStore
	}
	return &WSTicketHandlers{store: store, sessionStore: sessionStore, server: server}
}

//nolint:gocyclo // Ticket issuance checks credential, target, and operation before persistence.
func (h *WSTicketHandlers) Issue(w http.ResponseWriter, r *http.Request) {
	p, ok := PrincipalFromContext(r.Context())
	if !ok || (p.TokenKind != identity.TokenKindSession && p.TokenKind != identity.TokenKindCLI) {
		http.Error(w, "Session or CLI authentication required", http.StatusForbidden)
		return
	}
	var req struct {
		Purpose  string `json:"purpose"`
		TargetID string `json:"targetId"`
	}
	if !decodeIdentityRequest(w, r, &req) {
		return
	}
	targetSandbox := req.TargetID
	if req.Purpose == identity.WSPurposePortForward {
		bits := strings.Split(req.TargetID, ":")
		if len(bits) != 2 {
			http.Error(w, "Invalid ticket target", http.StatusBadRequest)
			return
		}
		port, err := strconv.Atoi(bits[1])
		if err != nil || port < 1 || port > 65535 {
			http.Error(w, "Invalid ticket target", http.StatusBadRequest)
			return
		}
		targetSandbox = bits[0]
	}
	if req.Purpose == identity.WSPurposeSessionStream {
		segments := strings.Split(req.TargetID, "|")
		if len(segments) != 4 || !strings.HasPrefix(segments[1], "lease=") || (segments[1] != "lease=0" && segments[1] != "lease=1") || (segments[2] != "mode=ro" && segments[2] != "mode=rw") || (segments[3] != "follow=0" && segments[3] != "follow=1") {
			http.Error(w, "Invalid ticket target", http.StatusBadRequest)
			return
		}
		bits := strings.Split(segments[0], "/")
		if len(bits) != 2 || bits[1] == "" {
			http.Error(w, "Invalid ticket target", http.StatusBadRequest)
			return
		}
		targetSandbox = bits[0]
	}
	activeNS := p.Namespace
	if ns, hasNS := TenantNamespaceFromContext(r.Context()); hasNS {
		activeNS = strings.TrimSpace(ns)
	}
	if (req.Purpose != identity.WSPurposePTY && req.Purpose != identity.WSPurposePortForward && req.Purpose != identity.WSPurposeSessionStream) || !validNamespace(activeNS) || !validNamespace(targetSandbox) {
		http.Error(w, "Invalid ticket request", http.StatusBadRequest)
		return
	}
	var sandbox sandboxesv1alpha1.Sandbox
	if err := h.server.client.Get(r.Context(), types.NamespacedName{Namespace: activeNS, Name: targetSandbox}, &sandbox); err != nil {
		if apierrors.IsNotFound(err) {
			http.NotFound(w, r)
		} else {
			http.Error(w, "Unable to check websocket target", http.StatusInternalServerError)
		}
		return
	}
	if sandbox.Status.Phase != sandboxesv1alpha1.SandboxPhaseRunning {
		http.NotFound(w, r)
		return
	}
	if req.Purpose == identity.WSPurposeSessionStream {
		segments := strings.Split(req.TargetID, "|")
		bits := strings.Split(segments[0], "/")
		if h.sessionStore == nil {
			http.NotFound(w, r)
			return
		}
		sess, err := h.sessionStore.GetSession(r.Context(), bits[1])
		if err != nil || sess == nil || sess.Namespace != activeNS || sess.SandboxName != bits[0] || sess.SandboxUID != string(sandbox.UID) {
			http.NotFound(w, r)
			return
		}
	}
	var ticket identity.WSTicket
	var err error
	if nsStore, ok := h.store.(wsTicketNamespaceStore); ok {
		ticket, err = nsStore.IssueWSTicketInNamespace(r.Context(), p.ID, p.TokenID, activeNS, req.Purpose, req.TargetID)
	} else {
		ticket, err = h.store.IssueWSTicket(r.Context(), p.ID, p.TokenID, req.Purpose, req.TargetID)
	}
	if err != nil {
		if errors.Is(err, identity.ErrUnauthorized) {
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}
		http.Error(w, "Unable to issue websocket ticket", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"ticket": ticket.Value, "expiresAt": ticket.ExpiresAt})
}
