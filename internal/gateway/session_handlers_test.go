package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	kubefake "k8s.io/client-go/kubernetes/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	sandboxesv1alpha1 "github.com/hoangndst/buddy-sandboxes/api/v1alpha1"
	"github.com/hoangndst/buddy-sandboxes/internal/sessions"
	apiv1 "github.com/hoangndst/buddy-sandboxes/pkg/api/v1"
)

type dummyMockRemoteExecutor struct {
	mu       sync.Mutex
	lastCmd  []string
	commands [][]string
	unblock  chan struct{}
	stopErr  error
	stopCode int
}

func TestReconcileSupervisorExitAfterPodDisappears(t *testing.T) {
	server := &Server{kubeClient: kubefake.NewSimpleClientset()}
	h := NewSessionHandlers(server, nil, nil)
	state, code := h.reconcileSupervisorExit(t.Context(), "tenant", "sandbox-pod", "pod-uid", "session-id")
	if state != apiv1.SessionStateTerminated || code != nil {
		t.Fatalf("missing pod reconciled as state=%q, exit=%v", state, code)
	}
}

func TestReconcileSupervisorExitRecoversCompletedWorkload(t *testing.T) {
	server := &Server{remoteExecutor: &failingMockExecutor{exitJSON: `{"exitCode":23}`}}
	h := NewSessionHandlers(server, nil, nil)
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	state, code := h.reconcileSupervisorExit(ctx, "tenant", "sandbox-pod", "pod-uid", "session-id")
	if state != apiv1.SessionStateFailed || code == nil || *code != 23 {
		t.Fatalf("completed workload reconciled as state=%q, exit=%v", state, code)
	}
}

func TestListSessionsReconcilesPersistedActiveSession(t *testing.T) {
	scheme := setupTestScheme(t)
	sandbox := &sandboxesv1alpha1.Sandbox{
		ObjectMeta: metav1.ObjectMeta{Name: "sandbox", Namespace: "tenant"},
		Status:     sandboxesv1alpha1.SandboxStatus{PodName: "sandbox-pod"},
	}
	client := fake.NewClientBuilder().WithScheme(scheme).WithObjects(sandbox).Build()
	kube := kubefake.NewSimpleClientset(&corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: "sandbox-pod", Namespace: "tenant"},
		Status:     corev1.PodStatus{Phase: corev1.PodRunning},
	})
	server := NewServer(Config{
		Client:         client,
		KubeClient:     kube,
		RemoteExecutor: &failingMockExecutor{exitJSON: `{"exitCode":23}`},
	})
	h := server.sessionHandlers
	h.memSessions["session"] = &sessions.Session{
		ID: "session", Namespace: "tenant", SandboxName: "sandbox", State: apiv1.SessionStateRunning,
	}

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req = req.WithContext(WithTenantNamespace(req.Context(), "tenant"))
	resp := httptest.NewRecorder()
	h.ListSessions(resp, req, "sandbox")
	if resp.Code != http.StatusOK {
		t.Fatalf("list returned %d: %s", resp.Code, resp.Body.String())
	}
	var result apiv1.ListSessionsResponse
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		t.Fatalf("decode list response: %v", err)
	}
	if len(result.Sessions) != 1 || result.Sessions[0].State != apiv1.SessionStateFailed ||
		result.Sessions[0].ExitCode == nil || *result.Sessions[0].ExitCode != 23 {
		t.Fatalf("list did not reconcile the runner exit record: %+v", result.Sessions)
	}
}

func TestReconcileActiveSessionDetectsReplacedPod(t *testing.T) {
	scheme := setupTestScheme(t)
	sandbox := &sandboxesv1alpha1.Sandbox{
		ObjectMeta: metav1.ObjectMeta{Name: "sandbox", Namespace: "tenant"},
		Status:     sandboxesv1alpha1.SandboxStatus{PodName: "sandbox-pod"},
	}
	client := fake.NewClientBuilder().WithScheme(scheme).WithObjects(sandbox).Build()
	kube := kubefake.NewSimpleClientset(&corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: "sandbox-pod", Namespace: "tenant", UID: "new-pod-uid"},
		Status:     corev1.PodStatus{Phase: corev1.PodRunning},
	})
	server := NewServer(Config{
		Client:         client,
		KubeClient:     kube,
		RemoteExecutor: &failingMockExecutor{exitJSON: `{"exitCode":0}`},
	})
	h := server.sessionHandlers
	sess := &sessions.Session{
		ID: "session", Namespace: "tenant", SandboxName: "sandbox", State: apiv1.SessionStateRunning,
		Metadata: map[string]string{"buddyPodUID": "old-pod-uid"},
	}
	h.memSessions[sess.ID] = sess

	h.reconcilePersistedSession(t.Context(), sess)
	if sess.State != apiv1.SessionStateTerminated {
		t.Fatalf("session for replaced pod remained %q", sess.State)
	}
}

func TestSessionResponseOmitsInternalPodIdentity(t *testing.T) {
	response := toSessionResponse(&sessions.Session{
		Metadata: map[string]string{sessionPodUIDMetadataKey: "pod-uid", "purpose": "review"},
	})
	if _, ok := response.Metadata[sessionPodUIDMetadataKey]; ok {
		t.Fatal("response exposed internal pod identity metadata")
	}
	if response.Metadata["purpose"] != "review" {
		t.Fatalf("user metadata was not preserved: %v", response.Metadata)
	}
}

func (m *dummyMockRemoteExecutor) getCommands() [][]string {
	m.mu.Lock()
	defer m.mu.Unlock()
	res := make([][]string, len(m.commands))
	copy(res, m.commands)
	return res
}

func (m *dummyMockRemoteExecutor) StreamExec(
	ctx context.Context,
	namespace, podName string,
	cmd []string,
	tty bool,
	stdin io.Reader,
	stdout, stderr io.Writer,
	resizeChan <-chan apiv1.ResizeMessage,
) (int, error) {
	m.mu.Lock()
	m.lastCmd = cmd
	m.commands = append(m.commands, cmd)
	m.mu.Unlock()
	if stdout != nil {
		_, _ = stdout.Write([]byte("mock output\n"))
	}
	if len(cmd) > 1 && cmd[1] == "start" && m.unblock != nil {
		select {
		case <-ctx.Done():
			return 137, ctx.Err()
		case <-m.unblock:
			return 0, nil
		}
	}
	if len(cmd) > 1 && cmd[1] == "stop" {
		if m.stopErr != nil || m.stopCode != 0 {
			return m.stopCode, m.stopErr
		}
		if m.unblock != nil {
			select {
			case m.unblock <- struct{}{}:
			default:
			}
		}
	}
	return 0, nil
}

func TestDeleteSessionReportsStopFailure(t *testing.T) {
	for _, tc := range []struct {
		name string
		code int
		err  error
	}{
		{name: "transport", err: errors.New("disconnected")},
		{name: "runner", code: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mockExec := &dummyMockRemoteExecutor{stopCode: tc.code, stopErr: tc.err}
			sandbox := &sandboxesv1alpha1.Sandbox{
				ObjectMeta: metav1.ObjectMeta{Name: "sandbox", Namespace: "tenant", UID: "sbx-uid-1"},
				Status:     sandboxesv1alpha1.SandboxStatus{PodName: "sandbox-pod"},
			}
			server := NewServer(Config{
				Client:         fake.NewClientBuilder().WithScheme(setupTestScheme(t)).WithObjects(sandbox).Build(),
				RemoteExecutor: mockExec,
			})
			handlers := NewSessionHandlers(server, nil, nil)
			handlers.memSessions["session"] = &sessions.Session{
				Namespace: "tenant", SandboxName: "sandbox", SandboxUID: "sbx-uid-1", State: apiv1.SessionStateRunning,
			}
			req := httptest.NewRequest(http.MethodDelete, "/", nil)
			req = req.WithContext(WithTenantNamespace(req.Context(), "tenant"))
			resp := httptest.NewRecorder()
			handlers.DeleteSession(resp, req, "sandbox", "session")
			if resp.Code != http.StatusBadGateway || handlers.memSessions["session"].State != apiv1.SessionStateRunning {
				t.Fatalf("stop failure returned %d, stored state %s", resp.Code, handlers.memSessions["session"].State)
			}
		})
	}
}

func TestSessionRESTEndpoints(t *testing.T) {
	s := setupTestScheme(t)
	sbx := &sandboxesv1alpha1.Sandbox{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "test-box",
			Namespace: "tenant",
		},
		Status: sandboxesv1alpha1.SandboxStatus{
			Phase:   sandboxesv1alpha1.SandboxPhaseRunning,
			PodName: "test-box-pod",
		},
	}
	fakeClient := fake.NewClientBuilder().WithScheme(s).WithObjects(sbx).Build()
	mockExec := &dummyMockRemoteExecutor{
		unblock: make(chan struct{}, 1),
	}

	server := NewServer(Config{
		Client:         fakeClient,
		RemoteExecutor: mockExec,
		Auth:           NewStaticTokenAuthenticator(map[string]string{"test-token": "tenant", "other-token": "other-tenant"}),
	})

	tenantCtx := WithTenantNamespace(context.Background(), "tenant")

	// 1. POST /api/v1/sandboxes/test-box/sessions (Create)
	createReq := apiv1.CreateSessionRequest{
		Command:    []string{"echo", "hello"},
		WorkingDir: "/app",
	}
	body, _ := json.Marshal(createReq)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/sandboxes/test-box/sessions", bytes.NewReader(body)).WithContext(tenantCtx)
	req.Header.Set("Authorization", "Bearer test-token")
	rr := httptest.NewRecorder()
	server.httpServer.Handler.ServeHTTP(rr, req)

	if rr.Code != http.StatusCreated {
		t.Fatalf("expected 201 Created, got %d: %s", rr.Code, rr.Body.String())
	}

	var sessionResp apiv1.SessionResponse
	if err := json.NewDecoder(rr.Body).Decode(&sessionResp); err != nil {
		t.Fatalf("failed decoding session response: %v", err)
	}
	if sessionResp.ID == "" || sessionResp.SandboxName != "test-box" {
		t.Fatalf("unexpected session response: %+v", sessionResp)
	}

	// 2. GET /api/v1/sandboxes/test-box/sessions (List)
	listReq := httptest.NewRequest(http.MethodGet, "/api/v1/sandboxes/test-box/sessions", nil).WithContext(tenantCtx)
	listReq.Header.Set("Authorization", "Bearer test-token")
	listRR := httptest.NewRecorder()
	server.httpServer.Handler.ServeHTTP(listRR, listReq)

	if listRR.Code != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d: %s", listRR.Code, listRR.Body.String())
	}
	var listResp apiv1.ListSessionsResponse
	if err := json.NewDecoder(listRR.Body).Decode(&listResp); err != nil {
		t.Fatalf("failed decoding list response: %v", err)
	}
	if len(listResp.Sessions) != 1 || listResp.Sessions[0].ID != sessionResp.ID {
		t.Fatalf("unexpected list items: %+v", listResp.Sessions)
	}

	// 3. GET /api/v1/sandboxes/test-box/sessions/:id (Get)
	getReq := httptest.NewRequest(http.MethodGet, "/api/v1/sandboxes/test-box/sessions/"+sessionResp.ID, nil).WithContext(tenantCtx)
	getReq.Header.Set("Authorization", "Bearer test-token")
	getRR := httptest.NewRecorder()
	server.httpServer.Handler.ServeHTTP(getRR, getReq)

	if getRR.Code != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d: %s", getRR.Code, getRR.Body.String())
	}

	// 4. Ownership validation on DELETE: mismatched sandbox name
	delMismatchReq := httptest.NewRequest(http.MethodDelete, "/api/v1/sandboxes/other-box/sessions/"+sessionResp.ID, nil).WithContext(tenantCtx)
	delMismatchReq.Header.Set("Authorization", "Bearer test-token")
	delMismatchRR := httptest.NewRecorder()
	server.httpServer.Handler.ServeHTTP(delMismatchRR, delMismatchReq)

	if delMismatchRR.Code != http.StatusNotFound {
		t.Fatalf("expected 404 Not Found for sandbox mismatch on DELETE, got %d", delMismatchRR.Code)
	}

	// 5. Ownership validation on DELETE: mismatched tenant namespace
	otherTenantCtx := WithTenantNamespace(context.Background(), "other-tenant")
	delOtherTenantReq := httptest.NewRequest(http.MethodDelete, "/api/v1/sandboxes/test-box/sessions/"+sessionResp.ID, nil).WithContext(otherTenantCtx)
	delOtherTenantReq.Header.Set("Authorization", "Bearer other-token")
	delOtherTenantRR := httptest.NewRecorder()
	server.httpServer.Handler.ServeHTTP(delOtherTenantRR, delOtherTenantReq)

	if delOtherTenantRR.Code != http.StatusNotFound {
		t.Fatalf("expected 404 Not Found for tenant mismatch on DELETE, got %d", delOtherTenantRR.Code)
	}

	// 6. DELETE /api/v1/sandboxes/test-box/sessions/:id (Delete)
	delReq := httptest.NewRequest(http.MethodDelete, "/api/v1/sandboxes/test-box/sessions/"+sessionResp.ID, nil).WithContext(tenantCtx)
	delReq.Header.Set("Authorization", "Bearer test-token")
	delRR := httptest.NewRecorder()
	server.httpServer.Handler.ServeHTTP(delRR, delReq)

	if delRR.Code != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d: %s", delRR.Code, delRR.Body.String())
	}

	// Verify remoteExecutor was called to stop the process
	foundStop := false
	for i := 0; i < 50; i++ {
		for _, cmd := range mockExec.getCommands() {
			if len(cmd) >= 3 && cmd[0] == "/opt/buddy/bin/buddy-runner" && cmd[1] == "stop" && cmd[2] == sessionResp.ID {
				foundStop = true
				break
			}
		}
		if foundStop {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !foundStop {
		t.Fatalf("expected to find buddy-runner stop command, commands: %v", mockExec.getCommands())
	}

	// 7. Create session with TTY: false explicitly passes --tty=false
	falseVal := false
	createNoTTYReq := apiv1.CreateSessionRequest{
		Command: []string{"echo", "notty"},
		TTY:     &falseVal,
	}
	bodyNoTTY, _ := json.Marshal(createNoTTYReq)
	reqNoTTY := httptest.NewRequest(http.MethodPost, "/api/v1/sandboxes/test-box/sessions", bytes.NewReader(bodyNoTTY)).WithContext(tenantCtx)
	reqNoTTY.Header.Set("Authorization", "Bearer test-token")
	rrNoTTY := httptest.NewRecorder()
	server.httpServer.Handler.ServeHTTP(rrNoTTY, reqNoTTY)

	if rrNoTTY.Code != http.StatusCreated {
		t.Fatalf("expected 201 Created for non-tty session, got %d: %s", rrNoTTY.Code, rrNoTTY.Body.String())
	}

	// Check commands for --tty=false with brief poll for goroutine
	foundNoTTY := false
	for i := 0; i < 50; i++ {
		for _, cmd := range mockExec.getCommands() {
			for _, arg := range cmd {
				if arg == "--tty=false" {
					foundNoTTY = true
					break
				}
			}
			if foundNoTTY {
				break
			}
		}
		if foundNoTTY {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !foundNoTTY {
		t.Fatalf("expected to find --tty=false in start command, commands: %v", mockExec.getCommands())
	}
}

func TestReconcileSupervisorExitTimesOutToFailed(t *testing.T) {
	server := &Server{
		remoteExecutor: &failingMockExecutor{exitJSON: ""},
		kubeClient: kubefake.NewSimpleClientset(&corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{Name: "sandbox-pod", Namespace: "tenant", UID: "pod-uid"},
			Status:     corev1.PodStatus{Phase: corev1.PodRunning},
		}),
	}
	h := NewSessionHandlers(server, nil, nil)
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()

	state, code := h.reconcileSupervisorExit(ctx, "tenant", "sandbox-pod", "pod-uid", "session-id")
	if state != apiv1.SessionStateFailed || code != nil {
		t.Fatalf("expected failed state after timeout, got state=%q code=%v", state, code)
	}
}

type blockingStreamExecutor struct {
	unblock chan struct{}
}

func (b *blockingStreamExecutor) StreamExec(
	ctx context.Context, namespace, podName string, cmd []string, tty bool,
	stdin io.Reader, stdout, stderr io.Writer, resizeChan <-chan apiv1.ResizeMessage,
) (int, error) {
	select {
	case <-ctx.Done():
		return 0, ctx.Err()
	case <-b.unblock:
		return 0, nil
	}
}

func TestStreamSessionRegistersWithServer(t *testing.T) {
	scheme := setupTestScheme(t)
	sandbox := &sandboxesv1alpha1.Sandbox{
		ObjectMeta: metav1.ObjectMeta{Name: "sandbox", Namespace: "tenant"},
		Status: sandboxesv1alpha1.SandboxStatus{
			Phase:   sandboxesv1alpha1.SandboxPhaseRunning,
			PodName: "sandbox-pod",
		},
	}
	client := fake.NewClientBuilder().WithScheme(scheme).WithObjects(sandbox).Build()
	kube := kubefake.NewSimpleClientset(&corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: "sandbox-pod", Namespace: "tenant"},
		Status:     corev1.PodStatus{Phase: corev1.PodRunning},
	})
	unblock := make(chan struct{})
	server := NewServer(Config{
		Client:         client,
		KubeClient:     kube,
		RemoteExecutor: &blockingStreamExecutor{unblock: unblock},
	})
	h := server.sessionHandlers
	h.memSessions["sess-1"] = &sessions.Session{
		ID:          "sess-1",
		Namespace:   "tenant",
		SandboxName: "sandbox",
		State:       apiv1.SessionStateRunning,
	}

	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r = r.WithContext(WithTenantNamespace(r.Context(), "tenant"))
		r.Header.Set("Origin", "http://"+r.Host)
		h.StreamSession(w, r, "sandbox", "sess-1")
	}))
	defer s.Close()

	wsURL := "ws" + strings.TrimPrefix(s.URL, "http")
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatalf("dial failed: %v", err)
	}

	registered := false
	for i := 0; i < 50; i++ {
		server.sessionsMu.Lock()
		count := len(server.sessions)
		server.sessionsMu.Unlock()
		if count > 0 {
			registered = true
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !registered {
		t.Fatalf("expected stream session to be registered in server.sessions")
	}

	close(unblock)
	_ = conn.Close()

	deregistered := false
	for i := 0; i < 50; i++ {
		server.sessionsMu.Lock()
		count := len(server.sessions)
		server.sessionsMu.Unlock()
		if count == 0 {
			deregistered = true
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !deregistered {
		t.Fatalf("expected stream session to be deregistered after websocket close")
	}
}

func TestSessionIsolationAcrossSandboxDeleteAndRecreate(t *testing.T) {
	scheme := setupTestScheme(t)
	sbx1 := &sandboxesv1alpha1.Sandbox{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "reused-box",
			Namespace: "tenant",
			UID:       "uid-1",
		},
		Status: sandboxesv1alpha1.SandboxStatus{
			Phase:   sandboxesv1alpha1.SandboxPhaseRunning,
			PodName: "reused-box-pod-1",
		},
	}
	fakeClient := fake.NewClientBuilder().WithScheme(scheme).WithObjects(sbx1).Build()
	mockExec := &dummyMockRemoteExecutor{unblock: make(chan struct{}, 1)}
	server := NewServer(Config{
		Client:         fakeClient,
		RemoteExecutor: mockExec,
		Auth:           NewStaticTokenAuthenticator(map[string]string{"test-token": "tenant"}),
	})
	h := server.sessionHandlers

	// Seed a legacy session with empty SandboxUID to verify it never leaks into UID-scoped sandboxes.
	h.memSessions["sess-legacy"] = &sessions.Session{
		ID:          "sess-legacy",
		Namespace:   "tenant",
		SandboxName: "reused-box",
		SandboxUID:  "",
		State:       apiv1.SessionStateRunning,
	}

	tenantCtx := WithTenantNamespace(context.Background(), "tenant")

	// Create session on uid-1
	createBody, _ := json.Marshal(apiv1.CreateSessionRequest{Command: []string{"sleep", "60"}})
	createReq := httptest.NewRequest(http.MethodPost, "/api/v1/sandboxes/reused-box/sessions", bytes.NewReader(createBody)).WithContext(tenantCtx)
	createReq.Header.Set("Authorization", "Bearer test-token")
	createRR := httptest.NewRecorder()
	server.httpServer.Handler.ServeHTTP(createRR, createReq)
	if createRR.Code != http.StatusCreated {
		t.Fatalf("create on uid-1 returned %d: %s", createRR.Code, createRR.Body.String())
	}
	var created1 apiv1.SessionResponse
	if err := json.NewDecoder(createRR.Body).Decode(&created1); err != nil {
		t.Fatalf("decode create1: %v", err)
	}
	if h.memSessions[created1.ID].SandboxUID != "uid-1" {
		t.Fatalf("expected SandboxUID uid-1, got %q", h.memSessions[created1.ID].SandboxUID)
	}

	// List on uid-1 returns only created1 (not sess-legacy)
	listReq := httptest.NewRequest(http.MethodGet, "/api/v1/sandboxes/reused-box/sessions", nil).WithContext(tenantCtx)
	listReq.Header.Set("Authorization", "Bearer test-token")
	listRR := httptest.NewRecorder()
	server.httpServer.Handler.ServeHTTP(listRR, listReq)
	if listRR.Code != http.StatusOK {
		t.Fatalf("list on uid-1 returned %d: %s", listRR.Code, listRR.Body.String())
	}
	var list1 apiv1.ListSessionsResponse
	if err := json.NewDecoder(listRR.Body).Decode(&list1); err != nil {
		t.Fatalf("decode list1: %v", err)
	}
	if len(list1.Sessions) != 1 || list1.Sessions[0].ID != created1.ID {
		t.Fatalf("expected only uid-1 session, got %+v", list1.Sessions)
	}

	// DeleteSandboxHandler terminates uid-1 session in memSessions
	delSbxReq := httptest.NewRequest(http.MethodDelete, "/api/v1/sandboxes/reused-box", nil).WithContext(tenantCtx)
	delSbxReq.Header.Set("Authorization", "Bearer test-token")
	delSbxRR := httptest.NewRecorder()
	server.httpServer.Handler.ServeHTTP(delSbxRR, delSbxReq)
	if delSbxRR.Code != http.StatusNoContent {
		t.Fatalf("delete sandbox returned %d: %s", delSbxRR.Code, delSbxRR.Body.String())
	}
	h.memMu.RLock()
	uid1State := h.memSessions[created1.ID].State
	h.memMu.RUnlock()
	if uid1State != apiv1.SessionStateTerminated {
		t.Fatalf("expected uid-1 session to be terminated after sandbox delete, got %s", uid1State)
	}

	// Recreate sandbox with same name and new UID (uid-2)
	sbx2 := &sandboxesv1alpha1.Sandbox{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "reused-box",
			Namespace: "tenant",
			UID:       "uid-2",
		},
		Status: sandboxesv1alpha1.SandboxStatus{
			Phase:   sandboxesv1alpha1.SandboxPhaseRunning,
			PodName: "reused-box-pod-2",
		},
	}
	if err := fakeClient.Create(context.Background(), sbx2); err != nil {
		t.Fatalf("create recreated sandbox: %v", err)
	}

	// List on uid-2 must NOT return uid-1 or legacy sessions
	listReq2 := httptest.NewRequest(http.MethodGet, "/api/v1/sandboxes/reused-box/sessions", nil).WithContext(tenantCtx)
	listReq2.Header.Set("Authorization", "Bearer test-token")
	listRR2 := httptest.NewRecorder()
	server.httpServer.Handler.ServeHTTP(listRR2, listReq2)
	if listRR2.Code != http.StatusOK {
		t.Fatalf("list on uid-2 returned %d: %s", listRR2.Code, listRR2.Body.String())
	}
	var list2 apiv1.ListSessionsResponse
	if err := json.NewDecoder(listRR2.Body).Decode(&list2); err != nil {
		t.Fatalf("decode list2: %v", err)
	}
	if len(list2.Sessions) != 0 {
		t.Fatalf("expected 0 sessions on recreated sandbox, got %+v", list2.Sessions)
	}

	// Get/Delete/Stream on uid-2 for old uid-1 or legacy session IDs must return 404
	for _, oldID := range []string{created1.ID, "sess-legacy"} {
		for _, method := range []string{http.MethodGet, http.MethodDelete} {
			req := httptest.NewRequest(method, "/api/v1/sandboxes/reused-box/sessions/"+oldID, nil).WithContext(tenantCtx)
			req.Header.Set("Authorization", "Bearer test-token")
			rr := httptest.NewRecorder()
			server.httpServer.Handler.ServeHTTP(rr, req)
			if rr.Code != http.StatusNotFound {
				t.Fatalf("%s for old session %s on recreated sandbox returned %d, want 404", method, oldID, rr.Code)
			}
		}
		streamReq := httptest.NewRequest(http.MethodGet, "/api/v1/sandboxes/reused-box/sessions/"+oldID+"/stream", nil).WithContext(tenantCtx)
		streamReq.Header.Set("Authorization", "Bearer test-token")
		streamRR := httptest.NewRecorder()
		server.httpServer.Handler.ServeHTTP(streamRR, streamReq)
		if streamRR.Code != http.StatusNotFound {
			t.Fatalf("stream for old session %s on recreated sandbox returned %d, want 404", oldID, streamRR.Code)
		}
	}
}

func TestReconcileActiveSessionDetectsReplacedSandboxUID(t *testing.T) {
	scheme := setupTestScheme(t)
	sandbox := &sandboxesv1alpha1.Sandbox{
		ObjectMeta: metav1.ObjectMeta{Name: "sandbox", Namespace: "tenant", UID: "new-sbx-uid"},
		Status:     sandboxesv1alpha1.SandboxStatus{PodName: "sandbox-pod"},
	}
	client := fake.NewClientBuilder().WithScheme(scheme).WithObjects(sandbox).Build()
	kube := kubefake.NewSimpleClientset(&corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: "sandbox-pod", Namespace: "tenant", UID: "pod-uid"},
		Status:     corev1.PodStatus{Phase: corev1.PodRunning},
	})
	server := NewServer(Config{
		Client:         client,
		KubeClient:     kube,
		RemoteExecutor: &failingMockExecutor{exitJSON: `{"exitCode":0}`},
	})
	h := server.sessionHandlers
	sess := &sessions.Session{
		ID: "session", Namespace: "tenant", SandboxName: "sandbox", SandboxUID: "old-sbx-uid", State: apiv1.SessionStateRunning,
	}
	h.memSessions[sess.ID] = sess

	h.reconcilePersistedSession(t.Context(), sess)
	if sess.State != apiv1.SessionStateTerminated {
		t.Fatalf("session for replaced sandbox UID remained %q", sess.State)
	}
}
