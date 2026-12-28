package gateway

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/hoangndst/buddy-sandboxes/internal/agents"
	"github.com/hoangndst/buddy-sandboxes/internal/credentials"
	"github.com/hoangndst/buddy-sandboxes/internal/identity"
	"github.com/hoangndst/buddy-sandboxes/internal/store"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	sandboxesv1alpha1 "github.com/hoangndst/buddy-sandboxes/api/v1alpha1"
	apiv1 "github.com/hoangndst/buddy-sandboxes/pkg/api/v1"
)

func setupTestScheme(t *testing.T) *runtime.Scheme {
	s := runtime.NewScheme()
	if err := clientgoscheme.AddToScheme(s); err != nil {
		t.Fatalf("failed to add clientgo scheme: %v", err)
	}
	if err := sandboxesv1alpha1.AddToScheme(s); err != nil {
		t.Fatalf("failed to add sandbox scheme: %v", err)
	}
	return s
}

type gitSandboxCredentialServiceStub struct {
	repository credentials.GitHubRepository
	calls      int
}

func (s *gitSandboxCredentialServiceStub) PrepareBinding(_ context.Context, _, _, _, _ string, repo credentials.GitHubRepository) (credentials.GitBinding, bool, error) {
	s.repository = repo
	s.calls++
	return credentials.GitBinding{}, false, nil
}

func (*gitSandboxCredentialServiceStub) Bind(context.Context, string, string) error    { return nil }
func (*gitSandboxCredentialServiceStub) RollbackBinding(context.Context, string) error { return nil }
func (*gitSandboxCredentialServiceStub) RevokeSandbox(context.Context, string, string, string, string) error {
	return nil
}

func TestAuthMiddleware(t *testing.T) {
	tokens := map[string]string{
		"token-valid-a": "tenant-ns-a",
		"token-valid-b": "tenant-ns-b",
	}
	auth := NewStaticTokenAuthenticator(tokens)

	handlerCalled := false
	var capturedNamespace string
	dummyHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		handlerCalled = true
		capturedNamespace, _ = TenantNamespaceFromContext(r.Context())
		w.WriteHeader(http.StatusOK)
	})

	wrapped := AuthMiddleware(auth, dummyHandler)

	// Case 1: Missing token
	req := httptest.NewRequest(http.MethodGet, "/api/v1/sandboxes", nil)
	rr := httptest.NewRecorder()
	wrapped.ServeHTTP(rr, req)
	if rr.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 Unauthorized for missing token, got %d", rr.Code)
	}
	if handlerCalled {
		t.Fatal("handler should not have been called on unauthorized request")
	}

	// Case 2: Invalid token
	req = httptest.NewRequest(http.MethodGet, "/api/v1/sandboxes", nil)
	req.Header.Set("Authorization", "Bearer invalid-token")
	rr = httptest.NewRecorder()
	wrapped.ServeHTTP(rr, req)
	if rr.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 Unauthorized for invalid token, got %d", rr.Code)
	}

	// Case 3: Valid bearer header token
	handlerCalled = false
	req = httptest.NewRequest(http.MethodGet, "/api/v1/sandboxes", nil)
	req.Header.Set("Authorization", "Bearer token-valid-a")
	rr = httptest.NewRecorder()
	wrapped.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200 OK for valid token, got %d", rr.Code)
	}
	if !handlerCalled || capturedNamespace != "tenant-ns-a" {
		t.Fatalf("expected namespace 'tenant-ns-a', got '%s'", capturedNamespace)
	}

	// Case 4: Query parameter token is rejected (hardened)
	handlerCalled = false
	req = httptest.NewRequest(http.MethodGet, "/api/v1/sandboxes?token=token-valid-b", nil)
	rr = httptest.NewRecorder()
	wrapped.ServeHTTP(rr, req)
	if rr.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 Unauthorized for query token, got %d", rr.Code)
	}
	if handlerCalled {
		t.Fatal("handler should not have been called on query token request")
	}
}

//nolint:gocyclo // The table-style lifecycle test keeps API and Kubernetes assertions together.
func TestSandboxRESTLifecycle(t *testing.T) {
	scheme := setupTestScheme(t)
	fakeClient := fake.NewClientBuilder().WithScheme(scheme).Build()
	handlers := NewHandlers(fakeClient, nil, nil)

	tenantCtx := WithTenantNamespace(context.Background(), "test-tenant")

	// 1. Test Create - missing image
	badBody, _ := json.Marshal(apiv1.CreateSandboxRequest{})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/sandboxes", bytes.NewReader(badBody)).WithContext(tenantCtx)
	rr := httptest.NewRecorder()
	handlers.CreateSandboxHandler(rr, req)
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 Bad Request for missing image, got %d", rr.Code)
	}

	// 2. Test Create - valid request
	const testRuntimeClass = "gvisor"
	dur := int64(3600)
	runtimeClass := testRuntimeClass
	createReq := apiv1.CreateSandboxRequest{
		CreationID:            "MDEyMzQ1Njc4OWFiY2RlZg",
		Image:                 "golang:1.25",
		Command:               []string{"/bin/sh", "-c"},
		Args:                  []string{"sleep 3600"},
		WorkingDir:            "/workspace",
		RuntimeClassName:      &runtimeClass,
		MaxDurationSeconds:    &dur,
		ShareProcessNamespace: func() *bool { value := true; return &value }(),
		Resources: &apiv1.ResourceRequirements{
			Limits:   map[string]string{"cpu": "1", "memory": "2Gi"},
			Requests: map[string]string{"cpu": "500m", "memory": "1Gi"},
		},
		Env: []apiv1.EnvVar{
			{Name: "ENV", Value: "test"},
		},
		Network: &apiv1.NetworkSpec{AllowAPIBroker: true},
	}
	validBody, _ := json.Marshal(createReq)
	req = httptest.NewRequest(http.MethodPost, "/api/v1/sandboxes", bytes.NewReader(validBody)).WithContext(tenantCtx)
	rr = httptest.NewRecorder()
	handlers.CreateSandboxHandler(rr, req)
	if rr.Code != http.StatusCreated {
		t.Fatalf("expected 201 Created, got %d: %s", rr.Code, rr.Body.String())
	}

	var createdResp apiv1.SandboxResponse
	if err := json.NewDecoder(rr.Body).Decode(&createdResp); err != nil {
		t.Fatalf("failed to decode create response: %v", err)
	}
	if createdResp.ID == "" || createdResp.Namespace != "test-tenant" {
		t.Fatalf("unexpected created sandbox response: %+v", createdResp)
	}
	if createdResp.RuntimeClassName == nil || *createdResp.RuntimeClassName != testRuntimeClass {
		t.Fatalf("expected RuntimeClassName '%s', got %v", testRuntimeClass, createdResp.RuntimeClassName)
	}
	if !createdResp.ShareProcessNamespace {
		t.Fatal("expected opt-in process namespace policy in create response")
	}
	if createdResp.CreationID != createReq.CreationID {
		t.Fatalf("expected creation ID %q, got %q", createReq.CreationID, createdResp.CreationID)
	}
	if createdResp.Network == nil || !createdResp.Network.AllowAPIBroker {
		t.Fatal("expected API broker network capability in create response")
	}
	createdSandbox := &sandboxesv1alpha1.Sandbox{}
	if err := fakeClient.Get(context.Background(), types.NamespacedName{Namespace: "test-tenant", Name: createdResp.ID}, createdSandbox); err != nil {
		t.Fatalf("get created Sandbox: %v", err)
	}
	if createdSandbox.Annotations[sandboxCreationIDAnnotation] != createReq.CreationID {
		t.Fatalf("expected creation marker %q, got %q", createReq.CreationID, createdSandbox.Annotations[sandboxCreationIDAnnotation])
	}
	if !createdSandbox.Spec.Network.AllowAPIBroker {
		t.Fatal("expected API broker network capability in Sandbox spec")
	}
	sandboxID := createdResp.ID

	// 3. Test List
	req = httptest.NewRequest(http.MethodGet, "/api/v1/sandboxes", nil).WithContext(tenantCtx)
	rr = httptest.NewRecorder()
	handlers.ListSandboxesHandler(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200 OK on list, got %d", rr.Code)
	}
	var listResp apiv1.ListSandboxesResponse
	if err := json.NewDecoder(rr.Body).Decode(&listResp); err != nil {
		t.Fatalf("failed to decode list response: %v", err)
	}
	if listResp.Total != 1 || len(listResp.Items) != 1 || listResp.Items[0].ID != sandboxID {
		t.Fatalf("unexpected list response: %+v", listResp)
	}
	if !listResp.Items[0].ShareProcessNamespace {
		t.Fatal("expected opt-in process namespace policy in list response")
	}

	// 4. Test Get existing
	req = httptest.NewRequest(http.MethodGet, "/api/v1/sandboxes/"+sandboxID, nil).WithContext(tenantCtx)
	rr = httptest.NewRecorder()
	handlers.GetSandboxHandler(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200 OK on get, got %d", rr.Code)
	}
	var getResp apiv1.SandboxResponse
	if err := json.NewDecoder(rr.Body).Decode(&getResp); err != nil {
		t.Fatalf("failed to decode get response: %v", err)
	}
	if getResp.RuntimeClassName == nil || *getResp.RuntimeClassName != testRuntimeClass {
		t.Fatalf("expected get response RuntimeClassName '%s', got %v", testRuntimeClass, getResp.RuntimeClassName)
	}
	if !getResp.ShareProcessNamespace {
		t.Fatal("expected opt-in process namespace policy in get response")
	}

	// 5. Test Logs endpoint
	var runningSandbox sandboxesv1alpha1.Sandbox
	if err := fakeClient.Get(tenantCtx, types.NamespacedName{Namespace: "test-tenant", Name: sandboxID}, &runningSandbox); err != nil {
		t.Fatalf("failed to get sandbox for log test: %v", err)
	}
	runningSandbox.Status.Phase = sandboxesv1alpha1.SandboxPhaseRunning
	if err := fakeClient.Update(tenantCtx, &runningSandbox); err != nil {
		t.Fatalf("failed to mark sandbox running for log test: %v", err)
	}
	req = httptest.NewRequest(http.MethodGet, "/api/v1/sandboxes/"+sandboxID+"/logs", nil).WithContext(tenantCtx)
	rr = httptest.NewRecorder()
	handlers.LogsHandler(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200 OK on logs, got %d", rr.Code)
	}
	if !strings.Contains(rr.Body.String(), sandboxID) {
		t.Fatalf("expected logs to contain sandbox ID, got: %s", rr.Body.String())
	}

	// 6. Test Get non-existent
	req = httptest.NewRequest(http.MethodGet, "/api/v1/sandboxes/sbx-missing", nil).WithContext(tenantCtx)
	rr = httptest.NewRecorder()
	handlers.GetSandboxHandler(rr, req)
	if rr.Code != http.StatusNotFound {
		t.Fatalf("expected 404 Not Found on missing sandbox, got %d", rr.Code)
	}

	// 7. Test Delete
	req = httptest.NewRequest(http.MethodDelete, "/api/v1/sandboxes/"+sandboxID, nil).WithContext(tenantCtx)
	rr = httptest.NewRecorder()
	handlers.DeleteSandboxHandler(rr, req)
	if rr.Code != http.StatusNoContent {
		t.Fatalf("expected 204 No Content on delete, got %d", rr.Code)
	}

	// 8. Verify deletion via List
	req = httptest.NewRequest(http.MethodGet, "/api/v1/sandboxes", nil).WithContext(tenantCtx)
	rr = httptest.NewRecorder()
	handlers.ListSandboxesHandler(rr, req)
	_ = json.NewDecoder(rr.Body).Decode(&listResp)
	if listResp.Total != 0 {
		t.Fatalf("expected 0 sandboxes after delete, got %d", listResp.Total)
	}
}

func TestSuspensionLifecycleAndPodRouteAdmission(t *testing.T) {
	scheme := setupTestScheme(t)
	sbx := &sandboxesv1alpha1.Sandbox{
		ObjectMeta: metav1.ObjectMeta{Name: "suspend-test", Namespace: "tenant"},
		Spec: sandboxesv1alpha1.SandboxSpec{
			Image: "alpine:latest",
			Workspace: sandboxesv1alpha1.WorkspaceSpec{
				PersistentVolumeClaim: &sandboxesv1alpha1.PersistentVolumeClaimWorkspace{ClaimName: "workspace"},
			},
		},
		Status: sandboxesv1alpha1.SandboxStatus{Phase: sandboxesv1alpha1.SandboxPhaseRunning, PodName: "suspend-test-sandbox"},
	}
	fakeClient := fake.NewClientBuilder().WithScheme(scheme).WithObjects(sbx).Build()
	handlers := NewHandlers(fakeClient, nil, nil)
	tenantCtx := WithTenantNamespace(context.Background(), "tenant")

	server := NewServer(Config{Client: fakeClient, Auth: NewStaticTokenAuthenticator(map[string]string{"test-token": "tenant"})})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/sandboxes/suspend-test/suspend", nil).WithContext(tenantCtx)
	req.Header.Set("Authorization", "Bearer test-token")
	rr := httptest.NewRecorder()
	server.httpServer.Handler.ServeHTTP(rr, req)
	if rr.Code != http.StatusAccepted {
		t.Fatalf("expected suspend accepted, got %d: %s", rr.Code, rr.Body.String())
	}
	var response apiv1.SandboxResponse
	if err := json.NewDecoder(rr.Body).Decode(&response); err != nil {
		t.Fatalf("decode suspend response: %v", err)
	}
	if !response.Suspend || response.SuspensionPhase != "None" {
		t.Fatalf("unexpected suspend response: %+v", response)
	}

	var updated sandboxesv1alpha1.Sandbox
	if err := fakeClient.Get(tenantCtx, types.NamespacedName{Namespace: "tenant", Name: sbx.Name}, &updated); err != nil {
		t.Fatalf("get updated Sandbox: %v", err)
	}
	if !updated.Spec.Suspend {
		t.Fatal("expected suspend desired state to be recorded")
	}

	for _, route := range []struct {
		name   string
		method string
		call   func(http.ResponseWriter, *http.Request)
	}{
		{"logs", http.MethodGet, handlers.LogsHandler},
		{"upload", http.MethodPost, handlers.UploadHandler},
		{"download", http.MethodGet, handlers.DownloadHandler},
	} {
		t.Run(route.name, func(t *testing.T) {
			req := httptest.NewRequest(route.method, "/api/v1/sandboxes/suspend-test/"+route.name, nil).WithContext(tenantCtx)
			rr := httptest.NewRecorder()
			route.call(rr, req)
			if rr.Code != http.StatusConflict {
				t.Fatalf("expected 409 for suspended %s route, got %d", route.name, rr.Code)
			}
		})
	}

	ws := NewWSHandler(fakeClient, &Server{}, nil)
	for _, route := range []struct {
		name   string
		method string
		call   func(http.ResponseWriter, *http.Request)
	}{
		{"portforward", http.MethodGet, ws.PortForwardHandler},
	} {
		t.Run(route.name, func(t *testing.T) {
			req := httptest.NewRequest(route.method, "/api/v1/sandboxes/suspend-test/"+route.name+"?port=80", nil).WithContext(tenantCtx)
			rr := httptest.NewRecorder()
			route.call(rr, req)
			if rr.Code != http.StatusConflict {
				t.Fatalf("expected 409 for suspended %s route, got %d", route.name, rr.Code)
			}
		})
	}

	for _, phase := range []sandboxesv1alpha1.SuspensionPhase{
		sandboxesv1alpha1.SuspensionPhaseSuspending,
		sandboxesv1alpha1.SuspensionPhaseSuspended,
		sandboxesv1alpha1.SuspensionPhaseResuming,
	} {
		updated.Spec.Suspend = false
		updated.Status.SuspensionPhase = phase
		if err := fakeClient.Update(tenantCtx, &updated); err != nil {
			t.Fatalf("update transition state %s: %v", phase, err)
		}
		req := httptest.NewRequest(http.MethodGet, "/api/v1/sandboxes/suspend-test/logs?follow=true", nil).WithContext(tenantCtx)
		rr := httptest.NewRecorder()
		handlers.LogsHandler(rr, req)
		if rr.Code != http.StatusConflict {
			t.Fatalf("expected 409 for logs during %s, got %d", phase, rr.Code)
		}
	}
}

type updateTrackingClient struct {
	client.Client
	updates int
	err     error
}

func (c *updateTrackingClient) Update(ctx context.Context, obj client.Object, opts ...client.UpdateOption) error {
	c.updates++
	if c.err != nil {
		return c.err
	}
	return c.Client.Update(ctx, obj, opts...)
}

func TestSuspensionRequestsAreValidatedIdempotentAndConflictSafe(t *testing.T) {
	scheme := setupTestScheme(t)
	ctx := WithTenantNamespace(context.Background(), "tenant")
	newSandbox := func(name string, suspend bool, phase sandboxesv1alpha1.SandboxPhase, workspace sandboxesv1alpha1.WorkspaceSpec) *sandboxesv1alpha1.Sandbox {
		return &sandboxesv1alpha1.Sandbox{
			ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "tenant"},
			Spec:       sandboxesv1alpha1.SandboxSpec{Image: "alpine", Suspend: suspend, Workspace: workspace},
			Status:     sandboxesv1alpha1.SandboxStatus{Phase: phase},
		}
	}
	pvcWorkspace := sandboxesv1alpha1.WorkspaceSpec{
		PersistentVolumeClaim: &sandboxesv1alpha1.PersistentVolumeClaimWorkspace{ClaimName: "workspace"},
	}

	for _, test := range []struct {
		name string
		sbx  *sandboxesv1alpha1.Sandbox
	}{
		{name: "ephemeral", sbx: newSandbox("ephemeral", false, sandboxesv1alpha1.SandboxPhaseRunning, sandboxesv1alpha1.WorkspaceSpec{})},
		{name: "terminal", sbx: newSandbox("terminal", false, sandboxesv1alpha1.SandboxPhaseSucceeded, pvcWorkspace)},
	} {
		t.Run(test.name, func(t *testing.T) {
			base := fake.NewClientBuilder().WithScheme(scheme).WithObjects(test.sbx).Build()
			tracking := &updateTrackingClient{Client: base}
			h := NewHandlers(tracking, nil, nil)
			r := httptest.NewRequest(http.MethodPost, "/api/v1/sandboxes/"+test.sbx.Name+"/suspend", nil).WithContext(ctx)
			w := httptest.NewRecorder()
			h.SetSandboxSuspensionHandler(w, r, true)
			if w.Code != http.StatusConflict {
				t.Fatalf("expected conflict, got %d: %s", w.Code, w.Body.String())
			}
			if tracking.updates != 0 {
				t.Fatalf("invalid request attempted %d updates", tracking.updates)
			}
		})
	}

	t.Run("idempotent", func(t *testing.T) {
		sbx := newSandbox("idempotent", true, sandboxesv1alpha1.SandboxPhaseRunning, pvcWorkspace)
		base := fake.NewClientBuilder().WithScheme(scheme).WithObjects(sbx).Build()
		tracking := &updateTrackingClient{Client: base}
		h := NewHandlers(tracking, nil, nil)
		for i := 0; i < 2; i++ {
			r := httptest.NewRequest(http.MethodPost, "/api/v1/sandboxes/idempotent/suspend", nil).WithContext(ctx)
			w := httptest.NewRecorder()
			h.SetSandboxSuspensionHandler(w, r, true)
			if w.Code != http.StatusAccepted {
				t.Fatalf("request %d: expected accepted, got %d", i, w.Code)
			}
		}
		if tracking.updates != 0 {
			t.Fatalf("idempotent requests made %d updates", tracking.updates)
		}
	})

	t.Run("resource version conflict", func(t *testing.T) {
		sbx := newSandbox("conflict", false, sandboxesv1alpha1.SandboxPhaseRunning, pvcWorkspace)
		base := fake.NewClientBuilder().WithScheme(scheme).WithObjects(sbx).Build()
		tracking := &updateTrackingClient{Client: base, err: apierrors.NewConflict(
			schema.GroupResource{Group: "sandboxes.buddy.io", Resource: "sandboxes"}, sbx.Name, errors.New("concurrent update"),
		)}
		h := NewHandlers(tracking, nil, nil)
		r := httptest.NewRequest(http.MethodPost, "/api/v1/sandboxes/conflict/suspend", nil).WithContext(ctx)
		w := httptest.NewRecorder()
		h.SetSandboxSuspensionHandler(w, r, true)
		if w.Code != http.StatusConflict || tracking.updates != 1 {
			t.Fatalf("expected one update attempt and 409, got status=%d updates=%d", w.Code, tracking.updates)
		}
	})
}

func TestLogsRemainAvailableForUnsuspendedSandboxPhases(t *testing.T) {
	scheme := setupTestScheme(t)
	objects := []client.Object{}
	for name, phase := range map[string]sandboxesv1alpha1.SandboxPhase{
		"pending":   sandboxesv1alpha1.SandboxPhasePending,
		"succeeded": sandboxesv1alpha1.SandboxPhaseSucceeded,
		"failed":    sandboxesv1alpha1.SandboxPhaseFailed,
	} {
		objects = append(objects, &sandboxesv1alpha1.Sandbox{
			ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "tenant"},
			Spec:       sandboxesv1alpha1.SandboxSpec{Image: "alpine"},
			Status:     sandboxesv1alpha1.SandboxStatus{Phase: phase},
		})
	}
	apiClient := fake.NewClientBuilder().WithScheme(scheme).WithObjects(objects...).Build()
	handlers := NewHandlers(apiClient, nil, nil)
	ctx := WithTenantNamespace(context.Background(), "tenant")
	for _, name := range []string{"pending", "succeeded", "failed"} {
		t.Run(name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodGet, "/api/v1/sandboxes/"+name+"/logs", nil).WithContext(ctx)
			w := httptest.NewRecorder()
			handlers.LogsHandler(w, r)
			if w.Code != http.StatusOK {
				t.Fatalf("expected logs for unsuspended %s Sandbox, got %d: %s", name, w.Code, w.Body.String())
			}
		})
	}
}

func TestTerminalSandboxSuspensionStateKeepsLogsAndBlocksExecutionRoutes(t *testing.T) {
	scheme := setupTestScheme(t)
	objects := []client.Object{
		&sandboxesv1alpha1.Sandbox{
			ObjectMeta: metav1.ObjectMeta{Name: "terminal-suspended", Namespace: "tenant"},
			Spec:       sandboxesv1alpha1.SandboxSpec{Image: "alpine", Suspend: true},
			Status: sandboxesv1alpha1.SandboxStatus{
				Phase: sandboxesv1alpha1.SandboxPhaseSucceeded, SuspensionPhase: sandboxesv1alpha1.SuspensionPhaseResuming,
			},
		},
	}
	apiClient := fake.NewClientBuilder().WithScheme(scheme).WithObjects(objects...).Build()
	handlers := NewHandlers(apiClient, nil, nil)
	ws := NewWSHandler(apiClient, &Server{}, nil)
	ctx := WithTenantNamespace(context.Background(), "tenant")

	logsReq := httptest.NewRequest(http.MethodGet, "/api/v1/sandboxes/terminal-suspended/logs", nil).WithContext(ctx)
	logsResp := httptest.NewRecorder()
	handlers.LogsHandler(logsResp, logsReq)
	if logsResp.Code != http.StatusOK {
		t.Fatalf("expected terminal Sandbox logs to remain available, got %d: %s", logsResp.Code, logsResp.Body.String())
	}

	for _, route := range []struct {
		name string
		call func(http.ResponseWriter, *http.Request)
		path string
	}{
		{name: "exec", call: ws.ExecHandler, path: "/api/v1/sandboxes/terminal-suspended/exec"},
		{name: "portforward", call: ws.PortForwardHandler, path: "/api/v1/sandboxes/terminal-suspended/portforward?port=80"},
		{name: "upload", call: handlers.UploadHandler, path: "/api/v1/sandboxes/terminal-suspended/upload"},
		{name: "download", call: handlers.DownloadHandler, path: "/api/v1/sandboxes/terminal-suspended/download"},
	} {
		t.Run(route.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, route.path, nil).WithContext(ctx)
			if route.name == "upload" {
				req.Method = http.MethodPost
			}
			if route.name == "exec" {
				req.Header.Set("Origin", "http://"+req.Host)
			}
			resp := httptest.NewRecorder()
			route.call(resp, req)
			if resp.Code != http.StatusConflict {
				t.Fatalf("expected 409 for terminal %s route, got %d: %s", route.name, resp.Code, resp.Body.String())
			}
		})
	}
}

func TestSandboxRESTRejectsInvalidDurationAndReservedEnvironment(t *testing.T) {
	scheme := setupTestScheme(t)
	fakeClient := fake.NewClientBuilder().WithScheme(scheme).Build()
	handlers := NewHandlers(fakeClient, nil, nil)
	tenantCtx := WithTenantNamespace(context.Background(), "test-tenant")

	zero := int64(0)
	negative := int64(-1)
	tooLarge := sandboxesv1alpha1.MaxActiveDeadlineSeconds + 1
	tooLargeTTL := int64(maxProviderCapabilityTTL/time.Second) + 1
	shortDur := int64(600)
	longerTTL := int64(1200)
	requests := []apiv1.CreateSandboxRequest{
		{Image: "alpine:latest", MaxDurationSeconds: &zero},
		{Image: "alpine:latest", MaxDurationSeconds: &negative},
		{Image: "alpine:latest", MaxDurationSeconds: &tooLarge},
		{Image: "alpine:latest", ProviderTokenTTLSeconds: &zero},
		{Image: "alpine:latest", ProviderTokenTTLSeconds: &negative},
		{Image: "alpine:latest", ProviderTokenTTLSeconds: &tooLargeTTL},
		{Image: "alpine:latest", MaxDurationSeconds: &shortDur, ProviderTokenTTLSeconds: &longerTTL},
		{Image: "alpine:latest", Env: []apiv1.EnvVar{{Name: sandboxesv1alpha1.AgentEnvPodName, Value: "spoof"}}},
	}
	for _, payload := range requests {
		body, err := json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodPost, "/api/v1/sandboxes", bytes.NewReader(body)).WithContext(tenantCtx)
		rr := httptest.NewRecorder()
		handlers.CreateSandboxHandler(rr, req)
		if rr.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 for invalid request %+v, got %d: %s", payload, rr.Code, rr.Body.String())
		}
	}
	var sandboxes sandboxesv1alpha1.SandboxList
	if err := fakeClient.List(context.Background(), &sandboxes); err != nil {
		t.Fatal(err)
	}
	if len(sandboxes.Items) != 0 {
		t.Fatalf("invalid requests created Sandbox objects: %d", len(sandboxes.Items))
	}
}

func TestSandboxNameAndLabelsValidation(t *testing.T) {
	scheme := setupTestScheme(t)
	fakeClient := fake.NewClientBuilder().WithScheme(scheme).Build()
	handlers := NewHandlers(fakeClient, nil, nil)
	tenantCtx := WithTenantNamespace(context.Background(), "test-tenant")

	// 1. Valid custom name
	validReq := apiv1.CreateSandboxRequest{
		Name:  "my-custom-sbx-1",
		Image: "alpine:latest",
		Labels: map[string]string{
			"team": "core",
			"env":  "dev",
		},
	}
	body, _ := json.Marshal(validReq)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/sandboxes", bytes.NewReader(body)).WithContext(tenantCtx)
	rr := httptest.NewRecorder()
	handlers.CreateSandboxHandler(rr, req)
	if rr.Code != http.StatusCreated {
		t.Fatalf("expected 201 Created for valid custom name, got %d: %s", rr.Code, rr.Body.String())
	}

	var resp apiv1.SandboxResponse
	_ = json.NewDecoder(rr.Body).Decode(&resp)
	if resp.Name != "my-custom-sbx-1" || resp.Labels["team"] != "core" {
		t.Fatalf("unexpected response: %+v", resp)
	}
	if resp.ShareProcessNamespace {
		t.Fatal("omitted process namespace setting should default to false")
	}

	// 2. Duplicate custom name should return 409 Conflict
	req = httptest.NewRequest(http.MethodPost, "/api/v1/sandboxes", bytes.NewReader(body)).WithContext(tenantCtx)
	rr = httptest.NewRecorder()
	handlers.CreateSandboxHandler(rr, req)
	if rr.Code != http.StatusConflict {
		t.Fatalf("expected 409 Conflict for duplicate name, got %d", rr.Code)
	}

	// 3. Invalid custom names (uppercase, bad symbols, leading dash)
	invalidNames := []string{"MySbx", "sbx_test", "-leading-dash", "trailing-dash-", strings.Repeat("a", 64)}
	for _, badName := range invalidNames {
		badReq := apiv1.CreateSandboxRequest{
			Name:  badName,
			Image: "alpine:latest",
		}
		b, _ := json.Marshal(badReq)
		req = httptest.NewRequest(http.MethodPost, "/api/v1/sandboxes", bytes.NewReader(b)).WithContext(tenantCtx)
		rr = httptest.NewRecorder()
		handlers.CreateSandboxHandler(rr, req)
		if rr.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 Bad Request for name %q, got %d", badName, rr.Code)
		}
	}

	// 4. Prohibited labels (starting with buddy.io/, kubernetes.io/, k8s.io/)
	prohibitedLabelKeys := []string{"buddy.io/role", "kubernetes.io/hostname", "k8s.io/custom"}
	for _, forbiddenKey := range prohibitedLabelKeys {
		badReq := apiv1.CreateSandboxRequest{
			Image: "alpine:latest",
			Labels: map[string]string{
				forbiddenKey: "malicious-value",
			},
		}
		b, _ := json.Marshal(badReq)
		req = httptest.NewRequest(http.MethodPost, "/api/v1/sandboxes", bytes.NewReader(b)).WithContext(tenantCtx)
		rr = httptest.NewRecorder()
		handlers.CreateSandboxHandler(rr, req)
		if rr.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 Bad Request for label key %q, got %d", forbiddenKey, rr.Code)
		}
	}

	// 5. Reserved environment variables
	reservedEnvs := []string{
		"BUDDY_SANDBOX_NAME",
		"OPENAI_API_KEY",
		"ANTHROPIC_API_KEY",
		"BUDDY_PROVIDER_MODE",
		"ANTHROPIC_BASE_URL",
		"OPENAI_BASE_URL",
	}
	for _, envName := range reservedEnvs {
		badReq := apiv1.CreateSandboxRequest{
			Image: "alpine:latest",
			Env: []apiv1.EnvVar{
				{Name: envName, Value: "injected"},
			},
		}
		b, _ := json.Marshal(badReq)
		req = httptest.NewRequest(http.MethodPost, "/api/v1/sandboxes", bytes.NewReader(b)).WithContext(tenantCtx)
		rr = httptest.NewRecorder()
		handlers.CreateSandboxHandler(rr, req)
		if rr.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 Bad Request for reserved env %q, got %d", envName, rr.Code)
		}
	}
}

func TestPortForwardingTunnel(t *testing.T) {
	scheme := setupTestScheme(t)

	// Pre-create running sandbox
	sbx := &sandboxesv1alpha1.Sandbox{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "test-pf-sbx",
			Namespace: "test-tenant",
		},
		Spec: sandboxesv1alpha1.SandboxSpec{
			Image: "nginx:latest",
		},
		Status: sandboxesv1alpha1.SandboxStatus{
			Phase:   sandboxesv1alpha1.SandboxPhaseRunning,
			PodName: "test-pf-pod",
		},
	}
	fakeClient := fake.NewClientBuilder().WithScheme(scheme).WithObjects(sbx).Build()

	// Spin up a mock TCP echo server
	tcpListener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("failed to start mock TCP listener: %v", err)
	}
	defer func() { _ = tcpListener.Close() }()

	go func() {
		for {
			conn, err := tcpListener.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer func() { _ = c.Close() }()
				_, _ = io.Copy(c, c)
			}(conn)
		}
	}()

	mockDialer := func(ctx context.Context, namespace, podName string, targetPort int) (net.Conn, error) {
		return net.Dial("tcp", tcpListener.Addr().String())
	}

	auth := NewStaticTokenAuthenticator(map[string]string{"test-token": "test-tenant"})
	server := NewServer(Config{
		Client: fakeClient,
		Auth:   auth,
	})
	server.SetPortForwardDialer(mockDialer)

	ts := httptest.NewServer(server.httpServer.Handler)
	defer ts.Close()

	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/api/v1/sandboxes/test-pf-sbx/portforward?port=8080"
	headers := http.Header{"Authorization": []string{"Bearer test-token"}}

	wsConn, resp, err := websocket.DefaultDialer.Dial(wsURL, headers)
	if err != nil {
		t.Fatalf("failed to dial portforward websocket: %v (status %d)", err, resp.StatusCode)
	}
	defer func() { _ = wsConn.Close() }()

	// Send test payload
	testPayload := []byte("hello-port-forwarding-stream")
	if err := wsConn.WriteMessage(websocket.BinaryMessage, testPayload); err != nil {
		t.Fatalf("failed to write binary message: %v", err)
	}

	_ = wsConn.SetReadDeadline(time.Now().Add(3 * time.Second))
	msgType, data, err := wsConn.ReadMessage()
	if err != nil {
		t.Fatalf("failed to read echoed binary message: %v", err)
	}
	if msgType != websocket.BinaryMessage || string(data) != string(testPayload) {
		t.Fatalf("expected binary echo %q, got msgType=%d %q", string(testPayload), msgType, string(data))
	}
}

func TestKubeTerminalSizeQueue(t *testing.T) {
	resizeChan := make(chan apiv1.ResizeMessage, 2)
	q := &kubeTerminalSizeQueue{resizeChan: resizeChan}

	// 1. Cols/Rows
	resizeChan <- apiv1.ResizeMessage{Cols: 80, Rows: 24}
	size := q.Next()
	if size == nil || size.Width != 80 || size.Height != 24 {
		t.Fatalf("expected 80x24, got %+v", size)
	}

	// 2. Width/Height
	resizeChan <- apiv1.ResizeMessage{Width: 120, Height: 40}
	size = q.Next()
	if size == nil || size.Width != 120 || size.Height != 40 {
		t.Fatalf("expected 120x40, got %+v", size)
	}

	// 3. Closed channel
	close(resizeChan)
	if size = q.Next(); size != nil {
		t.Fatalf("expected nil size on closed channel, got %+v", size)
	}
}

func TestWrappedPortForwardConn(t *testing.T) {
	c1, c2 := net.Pipe()
	defer func() { _ = c2.Close() }()

	stopChan := make(chan struct{})
	wrapped := &wrappedPortForwardConn{
		Conn:     c1,
		stopChan: stopChan,
	}

	if err := wrapped.Close(); err != nil {
		t.Fatalf("wrapped.Close() failed: %v", err)
	}

	select {
	case <-stopChan:
	default:
		t.Fatal("stopChan was not closed by wrapped.Close()")
	}

	// Idempotent second close
	if err := wrapped.Close(); err != nil {
		t.Fatalf("second wrapped.Close() failed: %v", err)
	}
}

func TestHandlersErrorBranches(t *testing.T) {
	scheme := setupTestScheme(t)
	fakeClient := fake.NewClientBuilder().WithScheme(scheme).Build()
	handlers := NewHandlers(fakeClient, nil, nil)
	tenantCtx := WithTenantNamespace(context.Background(), "test-tenant")
	noTenantCtx := context.Background()

	// 1. Method Not Allowed checks
	req := httptest.NewRequest(http.MethodPut, "/api/v1/sandboxes", nil).WithContext(tenantCtx)
	rr := httptest.NewRecorder()
	handlers.CreateSandboxHandler(rr, req)
	if rr.Code != http.StatusMethodNotAllowed {
		t.Errorf("expected 405, got %d", rr.Code)
	}

	req = httptest.NewRequest(http.MethodPost, "/api/v1/sandboxes", nil).WithContext(tenantCtx)
	rr = httptest.NewRecorder()
	handlers.ListSandboxesHandler(rr, req)
	if rr.Code != http.StatusMethodNotAllowed {
		t.Errorf("expected 405, got %d", rr.Code)
	}

	req = httptest.NewRequest(http.MethodPost, "/api/v1/sandboxes/test-1", nil).WithContext(tenantCtx)
	rr = httptest.NewRecorder()
	handlers.GetSandboxHandler(rr, req)
	if rr.Code != http.StatusMethodNotAllowed {
		t.Errorf("expected 405, got %d", rr.Code)
	}

	req = httptest.NewRequest(http.MethodGet, "/api/v1/sandboxes/test-1", nil).WithContext(tenantCtx)
	rr = httptest.NewRecorder()
	handlers.DeleteSandboxHandler(rr, req)
	if rr.Code != http.StatusMethodNotAllowed {
		t.Errorf("expected 405, got %d", rr.Code)
	}

	req = httptest.NewRequest(http.MethodPost, "/api/v1/sandboxes/test-1/logs", nil).WithContext(tenantCtx)
	rr = httptest.NewRecorder()
	handlers.LogsHandler(rr, req)
	if rr.Code != http.StatusMethodNotAllowed {
		t.Errorf("expected 405, got %d", rr.Code)
	}

	// 2. Missing tenant context checks
	req = httptest.NewRequest(http.MethodPost, "/api/v1/sandboxes", nil).WithContext(noTenantCtx)
	rr = httptest.NewRecorder()
	handlers.CreateSandboxHandler(rr, req)
	if rr.Code != http.StatusUnauthorized {
		t.Errorf("expected 401, got %d", rr.Code)
	}

	req = httptest.NewRequest(http.MethodGet, "/api/v1/sandboxes", nil).WithContext(noTenantCtx)
	rr = httptest.NewRecorder()
	handlers.ListSandboxesHandler(rr, req)
	if rr.Code != http.StatusUnauthorized {
		t.Errorf("expected 401, got %d", rr.Code)
	}

	req = httptest.NewRequest(http.MethodGet, "/api/v1/sandboxes/test-1", nil).WithContext(noTenantCtx)
	rr = httptest.NewRecorder()
	handlers.GetSandboxHandler(rr, req)
	if rr.Code != http.StatusUnauthorized {
		t.Errorf("expected 401, got %d", rr.Code)
	}

	req = httptest.NewRequest(http.MethodDelete, "/api/v1/sandboxes/test-1", nil).WithContext(noTenantCtx)
	rr = httptest.NewRecorder()
	handlers.DeleteSandboxHandler(rr, req)
	if rr.Code != http.StatusUnauthorized {
		t.Errorf("expected 401, got %d", rr.Code)
	}

	req = httptest.NewRequest(http.MethodGet, "/api/v1/sandboxes/test-1/logs", nil).WithContext(noTenantCtx)
	rr = httptest.NewRecorder()
	handlers.LogsHandler(rr, req)
	if rr.Code != http.StatusUnauthorized {
		t.Errorf("expected 401, got %d", rr.Code)
	}

	// 3. Delete missing sandbox
	req = httptest.NewRequest(http.MethodDelete, "/api/v1/sandboxes/missing-delete-id", nil).WithContext(tenantCtx)
	rr = httptest.NewRecorder()
	handlers.DeleteSandboxHandler(rr, req)
	if rr.Code != http.StatusNotFound {
		t.Errorf("expected 404, got %d", rr.Code)
	}
}

func TestPortForwardValidationBranches(t *testing.T) {
	scheme := setupTestScheme(t)
	pendingSbx := &sandboxesv1alpha1.Sandbox{
		ObjectMeta: metav1.ObjectMeta{Name: "pending-sbx", Namespace: "test-tenant"},
		Spec:       sandboxesv1alpha1.SandboxSpec{Image: "alpine"},
		Status:     sandboxesv1alpha1.SandboxStatus{Phase: sandboxesv1alpha1.SandboxPhasePending},
	}
	fakeClient := fake.NewClientBuilder().WithScheme(scheme).WithObjects(pendingSbx).Build()

	server := NewServer(Config{Client: fakeClient})
	tenantCtx := WithTenantNamespace(context.Background(), "test-tenant")
	noTenantCtx := context.Background()

	// Missing tenant
	req := httptest.NewRequest(http.MethodGet, "/api/v1/sandboxes/pending-sbx/portforward?port=8080", nil).WithContext(noTenantCtx)
	rr := httptest.NewRecorder()
	server.wsHandler.PortForwardHandler(rr, req)
	if rr.Code != http.StatusUnauthorized {
		t.Errorf("expected 401, got %d", rr.Code)
	}

	// Missing port query
	req = httptest.NewRequest(http.MethodGet, "/api/v1/sandboxes/pending-sbx/portforward", nil).WithContext(tenantCtx)
	rr = httptest.NewRecorder()
	server.wsHandler.PortForwardHandler(rr, req)
	if rr.Code != http.StatusBadRequest {
		t.Errorf("expected 400, got %d", rr.Code)
	}

	// Invalid port query
	badPorts := []string{"abc", "0", "70000", "-5"}
	for _, bp := range badPorts {
		req = httptest.NewRequest(http.MethodGet, "/api/v1/sandboxes/pending-sbx/portforward?port="+bp, nil).WithContext(tenantCtx)
		rr = httptest.NewRecorder()
		server.wsHandler.PortForwardHandler(rr, req)
		if rr.Code != http.StatusBadRequest {
			t.Errorf("expected 400 for port %q, got %d", bp, rr.Code)
		}
	}

	// Missing sandbox
	req = httptest.NewRequest(http.MethodGet, "/api/v1/sandboxes/missing-sbx/portforward?port=8080", nil).WithContext(tenantCtx)
	rr = httptest.NewRecorder()
	server.wsHandler.PortForwardHandler(rr, req)
	if rr.Code != http.StatusNotFound {
		t.Errorf("expected 404, got %d", rr.Code)
	}

	// Sandbox not in Running phase (pending)
	req = httptest.NewRequest(http.MethodGet, "/api/v1/sandboxes/pending-sbx/portforward?port=8080", nil).WithContext(tenantCtx)
	rr = httptest.NewRecorder()
	server.wsHandler.PortForwardHandler(rr, req)
	if rr.Code != http.StatusConflict {
		t.Errorf("expected 409 Conflict, got %d", rr.Code)
	}
}

func TestChannelWriter(t *testing.T) {
	var capturedChannel byte
	var capturedData []byte
	sendFunc := func(channel byte, data []byte) error {
		capturedChannel = channel
		capturedData = data
		return nil
	}

	w := &channelWriter{channel: apiv1.ChannelStdout, send: sendFunc}

	// 1. Empty write
	n, err := w.Write([]byte{})
	if n != 0 || err != nil {
		t.Fatalf("unexpected result on empty write: n=%d, err=%v", n, err)
	}

	// 2. Data write
	n, err = w.Write([]byte("hello stdout"))
	if n != len("hello stdout") || err != nil || capturedChannel != apiv1.ChannelStdout || string(capturedData) != "hello stdout" {
		t.Fatalf("unexpected write result: n=%d, channel=%d, data=%q", n, capturedChannel, string(capturedData))
	}
}

func TestServerHealthEndpoints(t *testing.T) {
	auth := NewStaticTokenAuthenticator(map[string]string{"test-token": "test-tenant"})
	server := NewServer(Config{Auth: auth})

	// 1. livez
	req := httptest.NewRequest(http.MethodGet, "/livez", nil)
	rr := httptest.NewRecorder()
	server.livezHandler(rr, req)
	if rr.Code != http.StatusOK || rr.Body.String() != "ok" {
		t.Fatalf("unexpected livez response: code=%d body=%q", rr.Code, rr.Body.String())
	}

	// 2. readyz healthy
	req = httptest.NewRequest(http.MethodGet, "/readyz", nil)
	rr = httptest.NewRecorder()
	server.readyzHandler(rr, req)
	if rr.Code != http.StatusOK || rr.Body.String() != "ok" {
		t.Fatalf("unexpected readyz response: code=%d body=%q", rr.Code, rr.Body.String())
	}

	// 3. extractIDFromPath
	if id := extractIDFromPath("/api/v1/sandboxes/my-sbx-id"); id != "my-sbx-id" {
		t.Fatalf("expected 'my-sbx-id', got %q", id)
	}
	if id := extractIDFromPath("/api/v1/sandboxes/my-sbx-id/exec"); id != "my-sbx-id" {
		t.Fatalf("expected 'my-sbx-id', got %q", id)
	}
	if id := extractIDFromPath(""); id != "" {
		t.Fatalf("expected empty id, got %q", id)
	}

	// 4. Server router status codes
	mux := server.httpServer.Handler

	// Method not allowed on /api/v1/sandboxes
	r1 := httptest.NewRequest(http.MethodPut, "/api/v1/sandboxes", nil)
	r1.Header.Set("Authorization", "Bearer test-token")
	w1 := httptest.NewRecorder()
	mux.ServeHTTP(w1, r1)
	if w1.Code != http.StatusMethodNotAllowed {
		t.Errorf("expected 405, got %d", w1.Code)
	}

	// Method not allowed on /api/v1/sandboxes/id
	r2 := httptest.NewRequest(http.MethodPut, "/api/v1/sandboxes/test-id", nil)
	r2.Header.Set("Authorization", "Bearer test-token")
	w2 := httptest.NewRecorder()
	mux.ServeHTTP(w2, r2)
	if w2.Code != http.StatusMethodNotAllowed {
		t.Errorf("expected 405, got %d", w2.Code)
	}

	// 404 on unrecognized subpath
	r3 := httptest.NewRequest(http.MethodGet, "/api/v1/sandboxes/test-id/unknown", nil)
	r3.Header.Set("Authorization", "Bearer test-token")
	w3 := httptest.NewRecorder()
	mux.ServeHTTP(w3, r3)
	if w3.Code != http.StatusNotFound {
		t.Errorf("expected 404, got %d", w3.Code)
	}

	// 404 on unrecognized api route
	r4 := httptest.NewRequest(http.MethodGet, "/api/v1/unknown", nil)
	r4.Header.Set("Authorization", "Bearer test-token")
	w4 := httptest.NewRecorder()
	mux.ServeHTTP(w4, r4)
	if w4.Code != http.StatusNotFound {
		t.Errorf("expected 404, got %d", w4.Code)
	}
}

type mockStreamExecutor struct {
	exitCode int
	err      error
	cmd      []string
	stdin    []byte
}

type localUploadExecutor struct{}

func (localUploadExecutor) StreamExec(
	ctx context.Context,
	_, _ string,
	cmd []string,
	_ bool,
	stdin io.Reader,
	_, stderr io.Writer,
	_ <-chan apiv1.ResizeMessage,
) (int, error) {
	localCmd := append([]string(nil), cmd...)
	localCmd[2] = "umask 0022; " + localCmd[2]
	process := exec.CommandContext(ctx, localCmd[0], localCmd[1:]...)
	process.Stdin = stdin
	process.Stderr = stderr
	if err := process.Run(); err != nil {
		return 1, err
	}
	return 0, nil
}

func (m *mockStreamExecutor) StreamExec(
	ctx context.Context,
	namespace, podName string,
	cmd []string,
	tty bool,
	stdin io.Reader,
	stdout, stderr io.Writer,
	resizeChan <-chan apiv1.ResizeMessage,
) (int, error) {
	m.cmd = cmd
	if stdin != nil {
		m.stdin, _ = io.ReadAll(stdin)
	}
	if stdout != nil {
		_, _ = stdout.Write([]byte("mock-tar-archive-bytes"))
	}
	return m.exitCode, m.err
}

func TestWhoAmIHandler(t *testing.T) {
	scheme := setupTestScheme(t)
	fakeClient := fake.NewClientBuilder().WithScheme(scheme).Build()
	handlers := NewHandlers(fakeClient, nil, nil)

	// Unauthorized (no tenant namespace)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/whoami", nil)
	rr := httptest.NewRecorder()
	handlers.WhoAmIHandler(rr, req)
	if rr.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 Unauthorized, got %d", rr.Code)
	}

	// Authorized
	tenantCtx := WithTenantNamespace(context.Background(), "my-tenant")
	req = httptest.NewRequest(http.MethodGet, "/api/v1/auth/whoami", nil).WithContext(tenantCtx)
	rr = httptest.NewRecorder()
	handlers.WhoAmIHandler(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d", rr.Code)
	}

	var resp apiv1.WhoAmIResponse
	if err := json.NewDecoder(rr.Body).Decode(&resp); err != nil {
		t.Fatalf("failed to decode WhoAmIResponse: %v", err)
	}
	if resp.Namespace != "my-tenant" {
		t.Errorf("expected namespace 'my-tenant', got %q", resp.Namespace)
	}
	if resp.User != "developer" {
		t.Errorf("expected user 'developer', got %q", resp.User)
	}

	// Authorized with principal and linked external identity
	handlers.SetExternalIdentityReader(stubExternalIdentityReader{
		items: []identity.ExternalIdentityRecord{{Provider: "github", Issuer: "https://github.com", Login: "octocat"}},
	})
	principalCtx := WithPrincipal(tenantCtx, identity.Principal{
		ID:          "usr_123",
		DisplayName: "octocat",
		Namespace:   "my-tenant",
		Role:        identity.RoleUser,
	})
	req = httptest.NewRequest(http.MethodGet, "/api/v1/auth/whoami", nil).WithContext(principalCtx)
	rr = httptest.NewRecorder()
	handlers.WhoAmIHandler(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d", rr.Code)
	}
	var linkedResp apiv1.WhoAmIResponse
	if err := json.NewDecoder(rr.Body).Decode(&linkedResp); err != nil {
		t.Fatalf("failed to decode WhoAmIResponse: %v", err)
	}
	if len(linkedResp.ExternalIdentities) != 1 || linkedResp.ExternalIdentities[0].Provider != testCatalogSlug || linkedResp.ExternalIdentities[0].Login != "octocat" {
		t.Fatalf("unexpected externalIdentities: %+v", linkedResp.ExternalIdentities)
	}
}

type stubExternalIdentityReader struct {
	items []identity.ExternalIdentityRecord
}

func (s stubExternalIdentityReader) ListExternalIdentities(context.Context, string) ([]identity.ExternalIdentityRecord, error) {
	return s.items, nil
}

func TestUploadAndDownloadHandlers(t *testing.T) {
	scheme := setupTestScheme(t)
	mockExec := &mockStreamExecutor{}
	fakeClient := fake.NewClientBuilder().WithScheme(scheme).Build()
	handlers := NewHandlers(fakeClient, nil, mockExec)

	tenantCtx := WithTenantNamespace(context.Background(), "test-tenant")

	// Create running sandbox custom resource
	sbx := &sandboxesv1alpha1.Sandbox{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "sbx-sync-1",
			Namespace: "test-tenant",
		},
		Spec: sandboxesv1alpha1.SandboxSpec{
			Image: "alpine:latest",
		},
		Status: sandboxesv1alpha1.SandboxStatus{
			Phase:   sandboxesv1alpha1.SandboxPhaseRunning,
			PodName: "sbx-sync-1-pod",
		},
	}
	if err := fakeClient.Create(tenantCtx, sbx); err != nil {
		t.Fatalf("failed to create sandbox: %v", err)
	}

	// 1. Upload test
	uploadBody := bytes.NewReader([]byte("tar-payload"))
	uploadReq := httptest.NewRequest(http.MethodPost, "/api/v1/sandboxes/sbx-sync-1/upload?path=/workspace/project", uploadBody).WithContext(tenantCtx)
	uploadRR := httptest.NewRecorder()
	handlers.UploadHandler(uploadRR, uploadReq)
	if uploadRR.Code != http.StatusOK {
		t.Fatalf("expected 200 OK on upload, got %d: %s", uploadRR.Code, uploadRR.Body.String())
	}
	if !strings.Contains(strings.Join(mockExec.cmd, " "), "umask 000") || !strings.Contains(strings.Join(mockExec.cmd, " "), "tar -xf -") {
		t.Errorf("project upload command does not preserve archive modes: %v", mockExec.cmd)
	}
	if string(mockExec.stdin) != "tar-payload" {
		t.Errorf("expected stdin 'tar-payload', got %q", string(mockExec.stdin))
	}
	fileUploadReq := httptest.NewRequest(http.MethodPost, "/api/v1/sandboxes/sbx-sync-1/upload?path=/workspace/renamed.json&file=renamed.json", bytes.NewReader([]byte("tar-file"))).WithContext(tenantCtx)
	fileUploadRR := httptest.NewRecorder()
	handlers.UploadHandler(fileUploadRR, fileUploadReq)
	if fileUploadRR.Code != http.StatusOK {
		t.Fatalf("expected 200 OK on file upload, got %d: %s", fileUploadRR.Code, fileUploadRR.Body.String())
	}
	if !strings.Contains(strings.Join(mockExec.cmd, " "), `mv "$TMP/$NAME" "$DEST"`) {
		t.Errorf("expected file upload command to place archive entry at exact destination, got %v", mockExec.cmd)
	}
	if !strings.Contains(strings.Join(mockExec.cmd, " "), "umask 000") || !strings.Contains(strings.Join(mockExec.cmd, " "), "tar -xf -") {
		t.Errorf("file upload command does not preserve archive modes: %v", mockExec.cmd)
	}
	if len(mockExec.cmd) < 3 || !strings.HasPrefix(mockExec.cmd[2], "set -e\n") {
		t.Errorf("expected file upload extraction script to stop on tar errors, got %v", mockExec.cmd)
	}
	directoryUploadReq := httptest.NewRequest(http.MethodPost, "/api/v1/sandboxes/sbx-sync-1/upload?path=/workspace/project&directory=project", bytes.NewReader([]byte("tar-directory"))).WithContext(tenantCtx)
	directoryUploadRR := httptest.NewRecorder()
	handlers.UploadHandler(directoryUploadRR, directoryUploadReq)
	if directoryUploadRR.Code != http.StatusOK {
		t.Fatalf("expected 200 OK on directory upload, got %d: %s", directoryUploadRR.Code, directoryUploadRR.Body.String())
	}
	if !strings.Contains(strings.Join(mockExec.cmd, " "), `mv "$TMP/$NAME" "$DEST"`) {
		t.Errorf("expected directory upload command to place archive root at exact destination, got %v", mockExec.cmd)
	}
	if !strings.Contains(strings.Join(mockExec.cmd, " "), "umask 000") || !strings.Contains(strings.Join(mockExec.cmd, " "), "tar -xf -") {
		t.Errorf("directory upload command does not preserve archive modes: %v", mockExec.cmd)
	}

	// 2. Download test
	downloadReq := httptest.NewRequest(http.MethodGet, "/api/v1/sandboxes/sbx-sync-1/download?path=/workspace/dist.tar.gz", nil).WithContext(tenantCtx)
	downloadRR := httptest.NewRecorder()
	handlers.DownloadHandler(downloadRR, downloadReq)
	if downloadRR.Code != http.StatusOK {
		t.Fatalf("expected 200 OK on download, got %d", downloadRR.Code)
	}
	if downloadRR.Body.String() != "mock-tar-archive-bytes" {
		t.Errorf("expected download content 'mock-tar-archive-bytes', got %q", downloadRR.Body.String())
	}
	trailingSlashReq := httptest.NewRequest(http.MethodGet, "/api/v1/sandboxes/sbx-sync-1/download?path=%2Fworkspace%2Fproject%2F", nil).WithContext(tenantCtx)
	trailingSlashRR := httptest.NewRecorder()
	handlers.DownloadHandler(trailingSlashRR, trailingSlashReq)
	if trailingSlashRR.Code != http.StatusOK {
		t.Fatalf("expected 200 OK for trailing-slash directory download, got %d", trailingSlashRR.Code)
	}
	if !strings.Contains(strings.Join(mockExec.cmd, " "), "-C /workspace project") {
		t.Errorf("expected normalized directory download command, got %v", mockExec.cmd)
	}

	mockExec.err = errors.New("remote pod exec failed")
	failingReq := httptest.NewRequest(http.MethodGet, "/api/v1/sandboxes/sbx-sync-1/download?path=/workspace/missing", nil).WithContext(tenantCtx)
	failingRR := httptest.NewRecorder()
	handlers.DownloadHandler(failingRR, failingReq)
	if got := failingRR.Result().Trailer.Get("X-Buddy-Stream-Error"); got == "" {
		t.Fatal("expected download failure to be reported in the response trailer")
	}
}

func TestUploadHandlerPreservesGroupWritableProjectMode(t *testing.T) {
	if goruntime.GOOS != "linux" {
		t.Skip("GNU tar umask behavior is verified on Linux")
	}
	destination := t.TempDir()
	var archive bytes.Buffer
	writer := tar.NewWriter(&archive)
	content := []byte("source")
	if err := writer.WriteHeader(&tar.Header{Name: "source.txt", Typeflag: tar.TypeReg, Mode: 0o664, Size: int64(len(content))}); err != nil {
		t.Fatal(err)
	}
	if _, err := writer.Write(content); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}

	scheme := setupTestScheme(t)
	fakeClient := fake.NewClientBuilder().WithScheme(scheme).Build()
	sandbox := &sandboxesv1alpha1.Sandbox{
		ObjectMeta: metav1.ObjectMeta{Name: "sbx-mode-test", Namespace: "test-tenant"},
		Spec:       sandboxesv1alpha1.SandboxSpec{Image: "alpine:latest"},
		Status:     sandboxesv1alpha1.SandboxStatus{Phase: sandboxesv1alpha1.SandboxPhaseRunning, PodName: "sbx-mode-test-pod"},
	}
	ctx := WithTenantNamespace(context.Background(), "test-tenant")
	if err := fakeClient.Create(ctx, sandbox); err != nil {
		t.Fatal(err)
	}
	handlers := NewHandlers(fakeClient, nil, localUploadExecutor{})
	request := httptest.NewRequest(http.MethodPost, "/api/v1/sandboxes/sbx-mode-test/upload?path="+filepath.ToSlash(destination), bytes.NewReader(archive.Bytes())).WithContext(ctx)
	response := httptest.NewRecorder()
	handlers.UploadHandler(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("upload status = %d: %s", response.Code, response.Body.String())
	}
	info, err := os.Stat(filepath.Join(destination, "source.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o664 {
		t.Fatalf("extracted file mode = %04o, want 0664 under umask 0022", got)
	}
}

func TestCreateSandboxWithWorkspaceAndGit(t *testing.T) {
	scheme := setupTestScheme(t)
	fakeClient := fake.NewClientBuilder().WithScheme(scheme).Build()
	handlers := NewHandlers(fakeClient, nil, nil)
	tenantCtx := WithTenantNamespace(context.Background(), "test-tenant")

	createReq := apiv1.CreateSandboxRequest{
		Name:  "sbx-workspace-test",
		Image: "alpine:latest",
		Workspace: &apiv1.WorkspaceSpec{
			Ephemeral: false,
			MountPath: "/workspace",
			Git: &apiv1.GitRepositorySpec{
				URL:       "https://github.com/example/repo.git",
				Revision:  "feat/new-ui",
				Depth:     1,
				SecretRef: "my-git-creds",
			},
			PersistentVolumeClaim: &apiv1.PersistentVolumeClaimWorkspace{
				ClaimName: "custom-pvc",
				ReadOnly:  true,
			},
		},
	}

	body, _ := json.Marshal(createReq)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/sandboxes", bytes.NewReader(body)).WithContext(tenantCtx)
	rr := httptest.NewRecorder()
	handlers.CreateSandboxHandler(rr, req)
	if rr.Code != http.StatusCreated {
		t.Fatalf("expected 201 Created, got %d: %s", rr.Code, rr.Body.String())
	}

	var resp apiv1.SandboxResponse
	if err := json.NewDecoder(rr.Body).Decode(&resp); err != nil {
		t.Fatalf("failed to decode SandboxResponse: %v", err)
	}
	if resp.Workspace == nil {
		t.Fatalf("expected Workspace in response")
	}
	if resp.Workspace.Git == nil || resp.Workspace.Git.URL != "https://github.com/example/repo.git" {
		t.Errorf("expected Git URL in response")
	}
	if resp.Workspace.Git.SecretRef != "my-git-creds" {
		t.Errorf("expected SecretRef 'my-git-creds', got %q", resp.Workspace.Git.SecretRef)
	}
	if resp.Workspace.PersistentVolumeClaim == nil || resp.Workspace.PersistentVolumeClaim.ClaimName != "custom-pvc" {
		t.Errorf("expected ClaimName 'custom-pvc'")
	}
	if !resp.Workspace.PersistentVolumeClaim.ReadOnly {
		t.Errorf("expected ReadOnly true")
	}
}

func TestCreateSandboxRejectsUnsafeGitWorkspace(t *testing.T) {
	tests := []struct {
		name string
		git  apiv1.GitRepositorySpec
	}{
		{name: "userinfo", git: apiv1.GitRepositorySpec{URL: "https://user:token@git.example.net/team/repo.git"}},
		{name: "credentialed HTTP", git: apiv1.GitRepositorySpec{URL: "http://git.example.net/team/repo.git", SecretRef: "git-secret"}},
		{name: "traversal subpath", git: apiv1.GitRepositorySpec{URL: "https://git.example.net/team/repo.git", Subpath: "../../outside"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			scheme := setupTestScheme(t)
			fakeClient := fake.NewClientBuilder().WithScheme(scheme).Build()
			handlers := NewHandlers(fakeClient, nil, nil)
			body, err := json.Marshal(apiv1.CreateSandboxRequest{
				Name: "unsafe-git-test", Image: "alpine:latest",
				Workspace: &apiv1.WorkspaceSpec{Git: &tt.git},
			})
			if err != nil {
				t.Fatal(err)
			}
			req := httptest.NewRequest(http.MethodPost, "/api/v1/sandboxes", bytes.NewReader(body))
			req = req.WithContext(WithTenantNamespace(context.Background(), "test-tenant"))
			recorder := httptest.NewRecorder()
			handlers.CreateSandboxHandler(recorder, req)
			if recorder.Code != http.StatusBadRequest {
				t.Fatalf("expected 400 for invalid Git workspace, got %d: %s", recorder.Code, recorder.Body.String())
			}
			var list sandboxesv1alpha1.SandboxList
			if err := fakeClient.List(context.Background(), &list); err != nil {
				t.Fatal(err)
			}
			if len(list.Items) != 0 {
				t.Fatalf("unsafe Git request persisted %d Sandboxes", len(list.Items))
			}
		})
	}
}

func TestSandboxResponseFailureDetailsOnlyForFailedSandboxes(t *testing.T) {
	for _, phase := range []sandboxesv1alpha1.SandboxPhase{
		sandboxesv1alpha1.SandboxPhasePending,
		sandboxesv1alpha1.SandboxPhaseRunning,
		sandboxesv1alpha1.SandboxPhaseSucceeded,
		sandboxesv1alpha1.SandboxPhaseFailed,
	} {
		t.Run(string(phase), func(t *testing.T) {
			response := mapSandboxToResponse(&sandboxesv1alpha1.Sandbox{
				Status: sandboxesv1alpha1.SandboxStatus{
					Phase: phase,
					Conditions: []metav1.Condition{{
						Type: sandboxesv1alpha1.ConditionReady, Status: metav1.ConditionFalse,
						Reason: "ConditionReason", Message: "condition message",
					}},
				},
			})
			if phase == sandboxesv1alpha1.SandboxPhaseFailed {
				if response.FailureReason != "ConditionReason" || response.FailureMessage != "condition message" {
					t.Fatalf("failed Sandbox omitted failure condition: %+v", response)
				}
			} else if response.FailureReason != "" || response.FailureMessage != "" {
				t.Fatalf("non-failed Sandbox exposed failure details: %+v", response)
			}
		})
	}
}

func TestCreateSandboxWithMCPServers(t *testing.T) {
	scheme := setupTestScheme(t)
	fakeClient := fake.NewClientBuilder().WithScheme(scheme).Build()
	handlers := NewHandlers(fakeClient, nil, nil)

	tenantCtx := WithTenantNamespace(context.Background(), "test-tenant")

	createReq := apiv1.CreateSandboxRequest{
		Name:  "sbx-mcp",
		Image: "golang:1.24",
		MCPServers: []apiv1.MCPServerSpec{
			{
				Name:                   "filesystem",
				Image:                  "mcp/filesystem:v1",
				Port:                   8080,
				MountWorkspace:         true,
				MountWorkspaceReadOnly: true,
				Env: []apiv1.EnvVar{
					{Name: "DEBUG", Value: "1"},
				},
				Resources: &apiv1.ResourceRequirements{
					Limits:   map[string]string{"cpu": "500m", "memory": "256Mi"},
					Requests: map[string]string{"cpu": "100m", "memory": "64Mi"},
				},
			},
			{
				Name:  "db",
				Image: "redis:7-alpine",
				Port:  6379,
			},
		},
	}

	body, _ := json.Marshal(createReq)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/sandboxes", bytes.NewReader(body)).WithContext(tenantCtx)
	rr := httptest.NewRecorder()
	handlers.CreateSandboxHandler(rr, req)
	if rr.Code != http.StatusCreated {
		t.Fatalf("expected 201 Created, got %d: %s", rr.Code, rr.Body.String())
	}

	var resp apiv1.SandboxResponse
	if err := json.NewDecoder(rr.Body).Decode(&resp); err != nil {
		t.Fatalf("failed to decode SandboxResponse: %v", err)
	}

	if len(resp.MCPServers) != 2 {
		t.Fatalf("expected 2 MCPServers in response, got %d", len(resp.MCPServers))
	}
	if resp.MCPServers[0].Name != "filesystem" || resp.MCPServers[0].Port != 8080 || !resp.MCPServers[0].MountWorkspace || !resp.MCPServers[0].MountWorkspaceReadOnly {
		t.Errorf("unexpected MCPServer[0]: %+v", resp.MCPServers[0])
	}
	if resp.MCPServers[1].Name != "db" || resp.MCPServers[1].Port != 6379 {
		t.Errorf("unexpected MCPServer[1]: %+v", resp.MCPServers[1])
	}

	var sbx sandboxesv1alpha1.Sandbox
	if err := fakeClient.Get(context.Background(), types.NamespacedName{Namespace: "test-tenant", Name: "sbx-mcp"}, &sbx); err != nil {
		t.Fatalf("failed to get created Sandbox from client: %v", err)
	}
	if len(sbx.Spec.MCPServers) != 2 {
		t.Fatalf("expected 2 MCPServers in CRD, got %d", len(sbx.Spec.MCPServers))
	}
	if sbx.Spec.MCPServers[0].Name != "filesystem" || sbx.Spec.MCPServers[0].Port != 8080 {
		t.Errorf("unexpected CRD MCPServer[0]: %+v", sbx.Spec.MCPServers[0])
	}
	if len(sbx.Spec.MCPServers[0].Env) != 1 || sbx.Spec.MCPServers[0].Env[0].Name != "DEBUG" {
		t.Errorf("expected Env DEBUG=1 in CRD")
	}
	if sbx.Spec.MCPServers[0].Resources.Limits.Cpu().String() != "500m" {
		t.Errorf("expected CPU limit 500m, got %s", sbx.Spec.MCPServers[0].Resources.Limits.Cpu().String())
	}
}

func TestCreateSandboxUsesOnlyValidatedGitHubRepositoryIdentity(t *testing.T) {
	tests := []struct {
		name           string
		url            string
		wantCatalogUse bool
	}{
		{name: "canonical repository", url: "https://github.com/acme/repo.git", wantCatalogUse: true},
		{name: "noncanonical path is not credentialed", url: "https://github.com/acme/repo.git/"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			fakeClient := fake.NewClientBuilder().WithScheme(setupTestScheme(t)).Build()
			handlers := NewHandlers(fakeClient, nil, nil)
			gitService := &gitSandboxCredentialServiceStub{}
			handlers.SetGitCredentials(gitService)

			body, err := json.Marshal(apiv1.CreateSandboxRequest{
				Name:      "repo-sandbox",
				Image:     "alpine:latest",
				Workspace: &apiv1.WorkspaceSpec{Git: &apiv1.GitRepositorySpec{URL: test.url}},
			})
			if err != nil {
				t.Fatal(err)
			}
			ctx := WithTenantNamespace(WithPrincipal(context.Background(), identity.Principal{ID: "user-a", Namespace: "tenant-a"}), "tenant-a")
			request := httptest.NewRequest(http.MethodPost, "/api/v1/sandboxes", bytes.NewReader(body)).WithContext(ctx)
			response := httptest.NewRecorder()
			handlers.CreateSandboxHandler(response, request)
			if response.Code != http.StatusCreated {
				t.Fatalf("create status = %d, body = %q", response.Code, response.Body.String())
			}
			if got := gitService.calls == 1; got != test.wantCatalogUse {
				t.Fatalf("managed credential lookup = %t, want %t", got, test.wantCatalogUse)
			}
			if test.wantCatalogUse && (gitService.repository.CloneURL() != test.url || gitService.repository.Hostname() != "github.com" || gitService.repository.RepositoryPath() != "acme/repo.git") {
				t.Fatalf("catalog received an unexpected repository identity: %+v", gitService.repository)
			}
		})
	}
}

type stubUserGetter struct {
	user identity.User
	err  error
}

func (s *stubUserGetter) GetUser(ctx context.Context, userID string) (identity.User, error) {
	if s.err != nil {
		return identity.User{}, s.err
	}
	return s.user, nil
}

type stubAdminAuthenticator struct {
	principal identity.Principal
}

func (a *stubAdminAuthenticator) Authenticate(r *http.Request) (string, error) {
	return a.principal.Namespace, nil
}

func (a *stubAdminAuthenticator) AuthenticatePrincipal(r *http.Request) (identity.Principal, error) {
	return a.principal, nil
}

func TestAdminUserSandboxesRouting(t *testing.T) {
	scheme := setupTestScheme(t)
	targetNamespace := "tenant-target"
	sbx := &sandboxesv1alpha1.Sandbox{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "target-sbx",
			Namespace: targetNamespace,
		},
		Spec: sandboxesv1alpha1.SandboxSpec{
			Image: "alpine:latest",
		},
	}
	fakeClient := fake.NewClientBuilder().WithScheme(scheme).WithObjects(sbx).Build()

	adminPrincipal := identity.Principal{
		ID:        "admin-1",
		Namespace: "tenant-admin",
		Role:      identity.RoleAdmin,
	}
	targetUser := identity.User{
		Principal: identity.Principal{
			ID:        "usr_123456789012",
			Namespace: targetNamespace,
			Role:      identity.RoleUser,
		},
	}

	server := NewServer(Config{
		Client:     fakeClient,
		Auth:       &stubAdminAuthenticator{principal: adminPrincipal},
		UserGetter: &stubUserGetter{user: targetUser},
	})

	// 1. Test Admin Listing user sandboxes via /api/v1/admin/users/usr_123456789012/sandboxes
	req := httptest.NewRequest(http.MethodGet, "/api/v1/admin/users/usr_123456789012/sandboxes", nil)
	req.Header.Set("Authorization", "Bearer admin-tok")
	rr := httptest.NewRecorder()
	server.httpServer.Handler.ServeHTTP(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200 OK from admin user sandboxes, got %d: %s", rr.Code, rr.Body.String())
	}

	var listResp apiv1.ListSandboxesResponse
	if err := json.NewDecoder(rr.Body).Decode(&listResp); err != nil {
		t.Fatalf("failed to decode list sandboxes response: %v", err)
	}
	if listResp.Total != 1 || len(listResp.Items) != 1 || listResp.Items[0].Name != "target-sbx" {
		t.Fatalf("unexpected list response: %+v", listResp)
	}

	// 2. Test Admin Deleting user sandbox via /api/v1/admin/users/usr_123456789012/sandboxes/target-sbx
	delReq := httptest.NewRequest(http.MethodDelete, "/api/v1/admin/users/usr_123456789012/sandboxes/target-sbx", nil)
	delReq.Header.Set("Authorization", "Bearer admin-tok")
	delRR := httptest.NewRecorder()
	server.httpServer.Handler.ServeHTTP(delRR, delReq)

	if delRR.Code != http.StatusNoContent {
		t.Fatalf("expected 204 No Content from admin delete user sandbox, got %d: %s", delRR.Code, delRR.Body.String())
	}

	// 3. Test Admin Exec to user sandbox via /api/v1/admin/users/usr_123456789012/sandboxes/running-sbx/exec
	runningSbx := &sandboxesv1alpha1.Sandbox{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "running-sbx",
			Namespace: targetNamespace,
		},
		Spec: sandboxesv1alpha1.SandboxSpec{
			Image: "alpine:latest",
		},
		Status: sandboxesv1alpha1.SandboxStatus{
			Phase: sandboxesv1alpha1.SandboxPhaseRunning,
		},
	}
	if err := fakeClient.Create(context.Background(), runningSbx); err != nil {
		t.Fatalf("failed to create running sandbox: %v", err)
	}

	execReq := httptest.NewRequest(http.MethodGet, "/api/v1/admin/users/usr_123456789012/sandboxes/running-sbx/exec", nil)
	execReq.Header.Set("Authorization", "Bearer admin-tok")
	execRR := httptest.NewRecorder()
	server.httpServer.Handler.ServeHTTP(execRR, execReq)
	// Without websocket upgrade headers, it reaches the upgrade step (not rejected as "Missing sandbox ID")
	if strings.Contains(execRR.Body.String(), "Missing sandbox ID") {
		t.Fatalf("admin exec failed with missing sandbox ID: %s", execRR.Body.String())
	}

	// 4. Test Admin PortForward to user sandbox via /api/v1/admin/users/usr_123456789012/sandboxes/running-sbx/portforward?port=8080
	pfReq := httptest.NewRequest(http.MethodGet, "/api/v1/admin/users/usr_123456789012/sandboxes/running-sbx/portforward?port=8080", nil)
	pfReq.Header.Set("Authorization", "Bearer admin-tok")
	pfRR := httptest.NewRecorder()
	server.httpServer.Handler.ServeHTTP(pfRR, pfReq)
	if strings.Contains(pfRR.Body.String(), "Missing sandbox ID") {
		t.Fatalf("admin portforward failed with missing sandbox ID: %s", pfRR.Body.String())
	}

	// 5. Verify that non-existent sandbox yields 404, proving ID was correctly extracted
	pfNotFoundReq := httptest.NewRequest(http.MethodGet, "/api/v1/admin/users/usr_123456789012/sandboxes/nonexistent-sbx/portforward?port=8080", nil)
	pfNotFoundReq.Header.Set("Authorization", "Bearer admin-tok")
	pfNotFoundRR := httptest.NewRecorder()
	server.httpServer.Handler.ServeHTTP(pfNotFoundRR, pfNotFoundReq)
	if pfNotFoundRR.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for nonexistent sandbox portforward, got %d: %s", pfNotFoundRR.Code, pfNotFoundRR.Body.String())
	}
}

func TestCreateSandboxWithAgent(t *testing.T) {
	scheme := setupTestScheme(t)
	fakeClient := fake.NewClientBuilder().WithScheme(scheme).Build()

	agentStore := newMemTaskStore()
	harnessStore := newMemHarnessStore()

	shellHarness := "shell"
	codexHarness := testHarnessCodex
	customHarnessID := "custom-cli"

	_ = agentStore.CreateAgent(context.Background(), &store.Agent{
		ID:             "agent-shell-1",
		Name:           "my-shell",
		HarnessID:      &shellHarness,
		OwnerKind:      agents.OwnerKindNamespace,
		OwnerNamespace: "test-tenant",
		Enabled:        true,
	})
	_ = agentStore.CreateAgent(context.Background(), &store.Agent{
		ID:             "agent-codex-1",
		Name:           "my-codex",
		HarnessID:      &codexHarness,
		OwnerKind:      agents.OwnerKindNamespace,
		OwnerNamespace: "test-tenant",
		ModelName:      "gpt-4o",
		Enabled:        true,
	})
	_ = agentStore.CreateAgent(context.Background(), &store.Agent{
		ID:             "agent-other-ns",
		Name:           "other-agent",
		HarnessID:      &shellHarness,
		OwnerKind:      agents.OwnerKindNamespace,
		OwnerNamespace: "other-tenant",
		Enabled:        true,
	})
	_ = agentStore.CreateAgent(context.Background(), &store.Agent{
		ID:             "agent-disabled",
		Name:           "disabled-agent",
		HarnessID:      &shellHarness,
		OwnerKind:      agents.OwnerKindNamespace,
		OwnerNamespace: "test-tenant",
		Enabled:        false,
	})
	_ = agentStore.CreateAgent(context.Background(), &store.Agent{
		ID:             "agent-custom-1",
		Name:           "my-custom",
		HarnessID:      &customHarnessID,
		OwnerKind:      agents.OwnerKindNamespace,
		OwnerNamespace: "test-tenant",
		Enabled:        true,
	})

	_, _ = harnessStore.CreateHarness(context.Background(), "admin", store.Harness{
		ID:                customHarnessID,
		Name:              "Custom CLI",
		Image:             "ghcr.io/allowed/custom@sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
		Entrypoint:        "/usr/local/bin/custom-cli",
		RequiresWorkspace: true,
		Builtin:           false,
		Enabled:           true,
	})

	handlers := NewHandlers(fakeClient, nil, nil)
	handlers.SetAgentServices(agentStore, harnessStore, CustomHarnessConfig{
		Enabled:           true,
		RuntimeClassName:  "kata",
		RegistryAllowlist: []string{"ghcr.io"},
	})

	principal := identity.Principal{
		ID:        "user-1",
		Namespace: "test-tenant",
		Role:      identity.RoleUser,
	}
	ctx := WithPrincipal(WithTenantNamespace(context.Background(), "test-tenant"), principal)

	t.Run("create by agent name with shell harness", func(t *testing.T) {
		body := `{"name":"sbx-shell-1","agent":"my-shell"}`
		req := httptest.NewRequest(http.MethodPost, "/api/v1/sandboxes", strings.NewReader(body)).WithContext(ctx)
		rr := httptest.NewRecorder()
		handlers.CreateSandboxHandler(rr, req)
		if rr.Code != http.StatusCreated {
			t.Fatalf("expected 201, got %d: %s", rr.Code, rr.Body.String())
		}
		var resp apiv1.SandboxResponse
		if err := json.NewDecoder(rr.Body).Decode(&resp); err != nil {
			t.Fatalf("decode response: %v", err)
		}
		if resp.Image != agents.DefaultAgentImageBase {
			t.Errorf("Image = %q, want %q", resp.Image, agents.DefaultAgentImageBase)
		}
		if len(resp.InteractiveCommand) != 1 || resp.InteractiveCommand[0] != "/bin/bash" {
			t.Errorf("InteractiveCommand = %v, want [/bin/bash]", resp.InteractiveCommand)
		}
		if resp.InitWorkspaceGit {
			t.Error("expected InitWorkspaceGit=false for shell harness")
		}
		if resp.Labels["buddy.io/agent-id"] != "agent-shell-1" {
			t.Errorf("expected buddy.io/agent-id=agent-shell-1, got %q", resp.Labels["buddy.io/agent-id"])
		}
	})

	t.Run("rejects agent and image together", func(t *testing.T) {
		body := `{"agent":"my-shell","image":"alpine:latest"}`
		req := httptest.NewRequest(http.MethodPost, "/api/v1/sandboxes", strings.NewReader(body)).WithContext(ctx)
		rr := httptest.NewRecorder()
		handlers.CreateSandboxHandler(rr, req)
		if rr.Code != http.StatusBadRequest {
			t.Fatalf("expected 400, got %d: %s", rr.Code, rr.Body.String())
		}
	})

	t.Run("rejects cross-namespace agent", func(t *testing.T) {
		body := `{"agent":"agent-other-ns"}`
		req := httptest.NewRequest(http.MethodPost, "/api/v1/sandboxes", strings.NewReader(body)).WithContext(ctx)
		rr := httptest.NewRecorder()
		handlers.CreateSandboxHandler(rr, req)
		if rr.Code != http.StatusForbidden {
			t.Fatalf("expected 403, got %d: %s", rr.Code, rr.Body.String())
		}
	})

	t.Run("rejects disabled agent", func(t *testing.T) {
		body := `{"agent":"agent-disabled"}`
		req := httptest.NewRequest(http.MethodPost, "/api/v1/sandboxes", strings.NewReader(body)).WithContext(ctx)
		rr := httptest.NewRecorder()
		handlers.CreateSandboxHandler(rr, req)
		if rr.Code != http.StatusBadRequest {
			t.Fatalf("expected 400, got %d: %s", rr.Code, rr.Body.String())
		}
	})

	t.Run("returns 404 for unknown agent", func(t *testing.T) {
		body := `{"agent":"does-not-exist"}`
		req := httptest.NewRequest(http.MethodPost, "/api/v1/sandboxes", strings.NewReader(body)).WithContext(ctx)
		rr := httptest.NewRecorder()
		handlers.CreateSandboxHandler(rr, req)
		if rr.Code != http.StatusNotFound {
			t.Fatalf("expected 404, got %d: %s", rr.Code, rr.Body.String())
		}
	})

	t.Run("enforces custom harness hardening", func(t *testing.T) {
		body := `{"name":"sbx-custom-1","agent":"agent-custom-1"}`
		req := httptest.NewRequest(http.MethodPost, "/api/v1/sandboxes", strings.NewReader(body)).WithContext(ctx)
		rr := httptest.NewRecorder()
		handlers.CreateSandboxHandler(rr, req)
		if rr.Code != http.StatusCreated {
			t.Fatalf("expected 201, got %d: %s", rr.Code, rr.Body.String())
		}
		var resp apiv1.SandboxResponse
		if err := json.NewDecoder(rr.Body).Decode(&resp); err != nil {
			t.Fatalf("decode response: %v", err)
		}
		if resp.RuntimeClassName == nil || *resp.RuntimeClassName != "kata" {
			t.Errorf("expected RuntimeClassName=kata, got %v", resp.RuntimeClassName)
		}
		if resp.Network == nil || resp.Network.AllowInternetWeb || !resp.Network.AllowAPIBroker || !resp.Network.AllowDNS {
			t.Errorf("expected hardened network spec, got %+v", resp.Network)
		}
		if !resp.InitWorkspaceGit {
			t.Error("expected InitWorkspaceGit=true for custom harness with RequiresWorkspace=true")
		}
		var sbx sandboxesv1alpha1.Sandbox
		if err := fakeClient.Get(context.Background(), types.NamespacedName{Namespace: "test-tenant", Name: "sbx-custom-1"}, &sbx); err != nil {
			t.Fatalf("get created sandbox: %v", err)
		}
		const runnerBin = "/opt/buddy/bin/buddy-runner"
		if len(sbx.Spec.Command) != 2 || sbx.Spec.Command[0] != runnerBin || sbx.Spec.Command[1] != "wait" {
			t.Errorf("expected hardened command [/opt/buddy/bin/buddy-runner wait], got %v", sbx.Spec.Command)
		}
	})

	t.Run("provider-backed agent requires broker services", func(t *testing.T) {
		body := `{"name":"sbx-codex-1","agent":"agent-codex-1","model":"gpt-5"}`
		req := httptest.NewRequest(http.MethodPost, "/api/v1/sandboxes", strings.NewReader(body)).WithContext(ctx)
		rr := httptest.NewRecorder()
		handlers.CreateSandboxHandler(rr, req)
		if rr.Code != http.StatusServiceUnavailable {
			t.Fatalf("expected 503 when provider broker unavailable, got %d: %s", rr.Code, rr.Body.String())
		}
	})
}

func TestCreateSandboxWithAnthropicAgent(t *testing.T) {
	scheme := setupTestScheme(t)
	fakeClient := fake.NewClientBuilder().WithScheme(scheme).Build()
	agentStore := newMemTaskStore()
	harnessStore := newMemHarnessStore()

	claudeHarness := "claude-code"
	claudeCredID := "cred_ant_1"
	_ = agentStore.CreateAgent(context.Background(), &store.Agent{
		ID:             "agent-claude-1",
		Name:           "my-claude",
		HarnessID:      &claudeHarness,
		OwnerKind:      agents.OwnerKindNamespace,
		OwnerNamespace: "test-tenant",
		CredentialID:   &claudeCredID,
		ModelName:      "claude-sonnet-4-5",
		Enabled:        true,
	})
	creds := &namedProviderRecordResolverStub{
		records: map[string]credentials.Record{
			"anthropic/primary": {Key: "ant-secret"},
		},
	}
	caps := &recordingCapabilityLifecycleStub{}
	handlers := NewHandlers(fakeClient, nil, nil)
	handlers.SetProviderServices(creds, caps)
	handlers.SetAgentServices(agentStore, harnessStore, CustomHarnessConfig{})

	ctx := WithPrincipal(WithTenantNamespace(context.Background(), "test-tenant"), identity.Principal{
		ID:        "user-1",
		Namespace: "test-tenant",
		Role:      identity.RoleUser,
	})
	body := `{"name":"sbx-claude-1","agent":"agent-claude-1","model":"claude-opus-4-1"}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/sandboxes", strings.NewReader(body)).WithContext(ctx)
	rr := httptest.NewRecorder()
	handlers.CreateSandboxHandler(rr, req)
	if rr.Code != http.StatusCreated {
		t.Fatalf("expected 201 for anthropic claude-code agent, got %d: %s", rr.Code, rr.Body.String())
	}
	var resp apiv1.SandboxResponse
	if err := json.NewDecoder(rr.Body).Decode(&resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if len(resp.InteractiveCommand) != 4 || resp.InteractiveCommand[0] != "claude" || resp.InteractiveCommand[3] != "claude-opus-4-1" {
		t.Fatalf("unexpected InteractiveCommand: %v", resp.InteractiveCommand)
	}
}

type mockSandboxEnrichCredStore struct {
	namedProviderRecordResolverStub
	byID map[string]credentials.Metadata
	list []credentials.Metadata
}

func (m *mockSandboxEnrichCredStore) GetMetadataByIDsInNamespace(_ context.Context, ids []string, _, _ string) (map[string]credentials.Metadata, error) {
	out := make(map[string]credentials.Metadata, len(ids))
	for _, id := range ids {
		if item, ok := m.byID[id]; ok {
			out[id] = item
		}
	}
	return out, nil
}

func (m *mockSandboxEnrichCredStore) ListInNamespace(_ context.Context, _, _ string) ([]credentials.Metadata, error) {
	return m.list, nil
}

func TestSandboxCredentialEnrichmentAndOverview(t *testing.T) {
	scheme := runtime.NewScheme()
	_ = sandboxesv1alpha1.AddToScheme(scheme)

	sbxRunning := &sandboxesv1alpha1.Sandbox{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "sbx-run",
			Namespace: "test-tenant",
			Annotations: map[string]string{
				sandboxCredentialIDAnnotation: "cred-1",
			},
			CreationTimestamp: metav1.Now(),
		},
		Spec:   sandboxesv1alpha1.SandboxSpec{Image: "img:1"},
		Status: sandboxesv1alpha1.SandboxStatus{Phase: sandboxesv1alpha1.SandboxPhaseRunning},
	}
	sbxSucceeded := &sandboxesv1alpha1.Sandbox{
		ObjectMeta: metav1.ObjectMeta{
			Name:              "sbx-done",
			Namespace:         "test-tenant",
			CreationTimestamp: metav1.Time{Time: time.Now().Add(-time.Minute)},
		},
		Spec:   sandboxesv1alpha1.SandboxSpec{Image: "img:1"},
		Status: sandboxesv1alpha1.SandboxStatus{Phase: sandboxesv1alpha1.SandboxPhaseSucceeded},
	}

	k8sClient := fake.NewClientBuilder().WithScheme(scheme).WithObjects(sbxRunning, sbxSucceeded).Build()
	credStore := &mockSandboxEnrichCredStore{
		byID: map[string]credentials.Metadata{
			"cred-1": {ID: "cred-1", Name: "prod-openai", Service: credentials.ServiceOpenAI},
		},
		list: []credentials.Metadata{
			{ID: "cred-1", Name: "prod-openai", Service: credentials.ServiceOpenAI},
		},
	}
	handlers := NewHandlers(k8sClient, nil, nil)
	handlers.SetProviderServices(credStore, &recordingCapabilityLifecycleStub{})
	ctx := WithTenantNamespace(context.Background(), "test-tenant")
	ctx = WithPrincipal(ctx, identity.Principal{ID: "user-1", Namespace: "test-tenant", Role: identity.RoleUser})

	// 1. ListSandboxesHandler enriches credentialId, credentialName, credentialService
	listReq := httptest.NewRequest(http.MethodGet, "/api/v1/sandboxes", nil).WithContext(ctx)
	listRes := httptest.NewRecorder()
	handlers.ListSandboxesHandler(listRes, listReq)
	if listRes.Code != http.StatusOK {
		t.Fatalf("ListSandboxes status = %d", listRes.Code)
	}
	var listBody apiv1.ListSandboxesResponse
	if err := json.NewDecoder(listRes.Body).Decode(&listBody); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	var found bool
	for _, item := range listBody.Items {
		if item.Name == "sbx-run" {
			found = true
			if item.CredentialID == nil || *item.CredentialID != "cred-1" ||
				item.CredentialName == nil || *item.CredentialName != "prod-openai" ||
				item.CredentialService == nil || *item.CredentialService != credentials.ServiceOpenAI {
				t.Fatalf("unexpected enriched sandbox: %+v", item)
			}
		}
	}
	if !found {
		t.Fatal("sbx-run missing from ListSandboxes response")
	}

	// 2. OverviewHandler returns counts + enriched recentSandboxes
	srv := &Server{
		handlers: handlers,
	}
	ovReq := httptest.NewRequest(http.MethodGet, "/api/v1/overview", nil).WithContext(ctx)
	ovRes := httptest.NewRecorder()
	srv.OverviewHandler(ovRes, ovReq)
	if ovRes.Code != http.StatusOK {
		t.Fatalf("OverviewHandler status = %d: %s", ovRes.Code, ovRes.Body.String())
	}
	var ov apiv1.OverviewResponse
	if err := json.NewDecoder(ovRes.Body).Decode(&ov); err != nil {
		t.Fatalf("decode overview: %v", err)
	}
	if ov.SandboxesTotal != 2 || ov.SandboxesRunning != 1 || ov.CredentialsTotal != 1 || len(ov.RecentSandboxes) != 2 {
		t.Fatalf("unexpected overview counts: %+v", ov)
	}
	if ov.RecentSandboxes[0].Name != "sbx-run" || ov.RecentSandboxes[0].CredentialName == nil || *ov.RecentSandboxes[0].CredentialName != "prod-openai" {
		t.Fatalf("unexpected recent sandboxes order/enrichment: %+v", ov.RecentSandboxes)
	}
}
