package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	sandboxesv1alpha1 "github.com/hoangndst/buddy-sandboxes/api/v1alpha1"
	apiv1 "github.com/hoangndst/buddy-sandboxes/pkg/api/v1"
)

func newTestSandboxForFiles(name string, readOnly, suspended bool) *sandboxesv1alpha1.Sandbox {
	phase := sandboxesv1alpha1.SandboxPhaseRunning
	var suspPhase sandboxesv1alpha1.SuspensionPhase
	if suspended {
		suspPhase = sandboxesv1alpha1.SuspensionPhaseSuspended
	}
	return &sandboxesv1alpha1.Sandbox{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: "default",
		},
		Spec: sandboxesv1alpha1.SandboxSpec{
			Suspend: suspended,
			Workspace: sandboxesv1alpha1.WorkspaceSpec{
				MountPath: "/workspace",
				PersistentVolumeClaim: &sandboxesv1alpha1.PersistentVolumeClaimWorkspace{
					ClaimName: "ws-pvc",
					ReadOnly:  readOnly,
				},
			},
		},
		Status: sandboxesv1alpha1.SandboxStatus{
			Phase:           phase,
			SuspensionPhase: suspPhase,
			PodName:         name + "-sandbox",
		},
	}
}

func TestSandboxFilesHandlers(t *testing.T) {
	scheme := setupTestScheme(t)
	sbx := newTestSandboxForFiles("dev-box", false, false)
	roSbx := newTestSandboxForFiles("ro-box", true, false)
	suspSbx := newTestSandboxForFiles("susp-box", false, true)
	fakeClient := fake.NewClientBuilder().WithScheme(scheme).WithObjects(sbx, roSbx, suspSbx).Build()

	mockExec := &memoryMockExecutor{
		execFn: func(_ context.Context, _ string, _ string, cmd []string, _ bool, stdin io.Reader, stdout, stderr io.Writer) (int, error) {
			if len(cmd) < 2 || cmd[0] != buddyRunnerBinary || cmd[1] != "fs" {
				t.Fatalf("unexpected command: %v", cmd)
			}
			switch cmd[2] {
			case "list":
				_ = json.NewEncoder(stdout).Encode(apiv1.ListFilesResponse{
					Path: "",
					Entries: []apiv1.FileEntry{
						{Name: "README.md", Path: "README.md", Type: "file", Size: 12},
					},
				})
			case "read":
				if strings.Contains(strings.Join(cmd, " "), "missing.txt") {
					_, _ = io.WriteString(stderr, "FS error: not found: missing.txt")
					return 1, nil
				}
				_ = json.NewEncoder(stdout).Encode(apiv1.ReadFileResponse{
					Path: "README.md", Size: 12, MimeType: "text/plain; charset=utf-8", Content: "# Hello\n",
				})
			case "download":
				_, _ = io.WriteString(stdout, "raw-bytes")
			case "write":
				raw, _ := io.ReadAll(stdin)
				_ = json.NewEncoder(stdout).Encode(apiv1.WriteFileResponse{
					Path: "new.txt", Size: int64(len(raw)),
				})
			case "mkdir":
				_ = json.NewEncoder(stdout).Encode(apiv1.MkdirResponse{Path: "sub"})
			case "delete":
				_ = json.NewEncoder(stdout).Encode(apiv1.DeleteFileResponse{Path: "old.txt", Deleted: true})
			}
			return 0, nil
		},
	}

	h := NewHandlers(fakeClient, nil, mockExec)
	ctx := WithTenantNamespace(context.Background(), "default")

	// List
	req := httptest.NewRequest(http.MethodGet, "/api/v1/sandboxes/dev-box/files", nil).WithContext(ctx)
	w := httptest.NewRecorder()
	h.ListFilesHandler(w, req)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "README.md") {
		t.Fatalf("list failed: code=%d body=%s", w.Code, w.Body.String())
	}

	// Read 404 mapping
	req = httptest.NewRequest(http.MethodGet, "/api/v1/sandboxes/dev-box/files/content?path=missing.txt", nil).WithContext(ctx)
	w = httptest.NewRecorder()
	h.ReadFileHandler(w, req)
	if w.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for missing file, got %d", w.Code)
	}

	// Download raw stream
	req = httptest.NewRequest(http.MethodGet, "/api/v1/sandboxes/dev-box/files/content?path=README.md&download=true", nil).WithContext(ctx)
	w = httptest.NewRecorder()
	h.ReadFileHandler(w, req)
	if w.Code != http.StatusOK || w.Body.String() != "raw-bytes" {
		t.Fatalf("download failed: code=%d body=%q", w.Code, w.Body.String())
	}

	// Write
	req = httptest.NewRequest(http.MethodPut, "/api/v1/sandboxes/dev-box/files/content?path=new.txt", strings.NewReader("abc")).WithContext(ctx)
	w = httptest.NewRecorder()
	h.WriteFileHandler(w, req)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"size":3`) {
		t.Fatalf("write failed: code=%d body=%s", w.Code, w.Body.String())
	}

	// Read-only PVC write rejected
	req = httptest.NewRequest(http.MethodPut, "/api/v1/sandboxes/ro-box/files/content?path=new.txt", strings.NewReader("abc")).WithContext(ctx)
	w = httptest.NewRecorder()
	h.WriteFileHandler(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for read-only workspace, got %d", w.Code)
	}

	// Suspended sandbox rejected with 409
	req = httptest.NewRequest(http.MethodGet, "/api/v1/sandboxes/susp-box/files", nil).WithContext(ctx)
	w = httptest.NewRecorder()
	h.ListFilesHandler(w, req)
	if w.Code != http.StatusConflict {
		t.Fatalf("expected 409 for suspended sandbox, got %d", w.Code)
	}

	// Mkdir & Delete
	req = httptest.NewRequest(http.MethodPost, "/api/v1/sandboxes/dev-box/files/mkdir?path=sub", nil).WithContext(ctx)
	w = httptest.NewRecorder()
	h.MkdirHandler(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("mkdir failed: code=%d body=%s", w.Code, w.Body.String())
	}

	req = httptest.NewRequest(http.MethodDelete, "/api/v1/sandboxes/dev-box/files?path=old.txt", nil).WithContext(ctx)
	w = httptest.NewRecorder()
	h.DeleteFileHandler(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("delete failed: code=%d body=%s", w.Code, w.Body.String())
	}

	// Oversized raw upload (>50 MiB) must fail with 413 without invoking StreamExec.
	execCalled := false
	oversizeExec := &memoryMockExecutor{
		execFn: func(_ context.Context, _ string, _ string, _ []string, _ bool, _ io.Reader, _, _ io.Writer) (int, error) {
			execCalled = true
			return 0, nil
		},
	}
	hOversize := NewHandlers(fakeClient, nil, oversizeExec)
	bigPayload := bytes.NewReader(make([]byte, maxSingleFileWriteSize+10))
	req = httptest.NewRequest(http.MethodPut, "/api/v1/sandboxes/dev-box/files/content?path=new.txt", bigPayload).WithContext(ctx)
	w = httptest.NewRecorder()
	hOversize.WriteFileHandler(w, req)
	if w.Code != http.StatusRequestEntityTooLarge || execCalled {
		t.Fatalf("expected 413 without calling StreamExec, got code=%d execCalled=%v", w.Code, execCalled)
	}

	// WorkspaceRef custom mountPath and readOnly must override inline Workspace.
	refWS := &sandboxesv1alpha1.Workspace{
		ObjectMeta: metav1.ObjectMeta{Name: "team-ws", Namespace: "default"},
		Spec: sandboxesv1alpha1.WorkspaceSpec{
			MountPath: "/custom/ws",
			PersistentVolumeClaim: &sandboxesv1alpha1.PersistentVolumeClaimWorkspace{
				ClaimName: "team-pvc",
				ReadOnly:  true,
			},
		},
	}
	refSbx := &sandboxesv1alpha1.Sandbox{
		ObjectMeta: metav1.ObjectMeta{Name: "ref-box", Namespace: "default"},
		Spec: sandboxesv1alpha1.SandboxSpec{
			WorkspaceRef: &corev1.LocalObjectReference{Name: "team-ws"},
			Workspace:    sandboxesv1alpha1.WorkspaceSpec{MountPath: "/workspace"},
		},
		Status: sandboxesv1alpha1.SandboxStatus{
			Phase:   sandboxesv1alpha1.SandboxPhaseRunning,
			PodName: "ref-box-sandbox",
		},
	}
	refClient := fake.NewClientBuilder().WithScheme(scheme).WithObjects(refWS, refSbx).Build()
	var gotRoot string
	refExec := &memoryMockExecutor{
		execFn: func(_ context.Context, _ string, _ string, cmd []string, _ bool, _ io.Reader, stdout, _ io.Writer) (int, error) {
			for i := 0; i+1 < len(cmd); i++ {
				if cmd[i] == "--root" {
					gotRoot = cmd[i+1]
				}
			}
			_ = json.NewEncoder(stdout).Encode(apiv1.ListFilesResponse{Path: "", Entries: []apiv1.FileEntry{}})
			return 0, nil
		},
	}
	hRef := NewHandlers(refClient, nil, refExec)
	req = httptest.NewRequest(http.MethodGet, "/api/v1/sandboxes/ref-box/files", nil).WithContext(ctx)
	w = httptest.NewRecorder()
	hRef.ListFilesHandler(w, req)
	if w.Code != http.StatusOK || gotRoot != "/custom/ws" {
		t.Fatalf("expected referenced workspace root /custom/ws, got code=%d root=%q", w.Code, gotRoot)
	}
	req = httptest.NewRequest(http.MethodPut, "/api/v1/sandboxes/ref-box/files/content?path=a.txt", strings.NewReader("x")).WithContext(ctx)
	w = httptest.NewRecorder()
	hRef.WriteFileHandler(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for read-only referenced workspace, got %d", w.Code)
	}
}
