package gateway

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"path"
	"strings"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/types"

	sandboxesv1alpha1 "github.com/hoangndst/buddy-sandboxes/api/v1alpha1"
)

const (
	buddyRunnerBinary      = "/opt/buddy/bin/buddy-runner"
	maxSingleFileWriteSize = 50 << 20 // 50 MiB
)

func (h *Handlers) resolveRunningSandboxForFiles(
	w http.ResponseWriter,
	r *http.Request,
) (*sandboxesv1alpha1.Sandbox, string, string, bool) {
	ns, ok := TenantNamespaceFromContext(r.Context())
	if !ok || ns == "" {
		http.Error(w, "Tenant namespace not resolved", http.StatusUnauthorized)
		return nil, "", "", false
	}

	id := extractIDFromRequest(r)
	if id == "" {
		http.Error(w, "Missing sandbox ID", http.StatusBadRequest)
		return nil, "", "", false
	}

	var sbx sandboxesv1alpha1.Sandbox
	if err := h.client.Get(r.Context(), types.NamespacedName{Namespace: ns, Name: id}, &sbx); err != nil {
		if apierrors.IsNotFound(err) {
			http.Error(w, fmt.Sprintf("Sandbox %s not found", id), http.StatusNotFound)
			return nil, "", "", false
		}
		http.Error(w, fmt.Sprintf("Failed to get sandbox: %v", err), http.StatusInternalServerError)
		return nil, "", "", false
	}
	if rejectSuspendedPodAccess(w, &sbx) {
		return nil, "", "", false
	}
	if sbx.Status.Phase != sandboxesv1alpha1.SandboxPhaseRunning {
		http.Error(w, fmt.Sprintf("Sandbox is in phase %s, must be Running to access files", sbx.Status.Phase), http.StatusConflict)
		return nil, "", "", false
	}
	if h.remoteExec == nil {
		http.Error(w, "Remote execution is not configured on gateway", http.StatusInternalServerError)
		return nil, "", "", false
	}

	podName := sbx.Status.PodName
	if podName == "" {
		podName = sbx.Name
	}
	return &sbx, ns, podName, true
}

func workspaceRootForSandbox(sbx *sandboxesv1alpha1.Sandbox) string {
	if sbx != nil && strings.TrimSpace(sbx.Spec.Workspace.MountPath) != "" {
		return path.Clean(strings.TrimSpace(sbx.Spec.Workspace.MountPath))
	}
	return workspaceMountPath
}

func isReadOnlyWorkspace(sbx *sandboxesv1alpha1.Sandbox) bool {
	return sbx != nil &&
		sbx.Spec.Workspace.PersistentVolumeClaim != nil &&
		sbx.Spec.Workspace.PersistentVolumeClaim.ReadOnly
}

func writeRunnerFSError(w http.ResponseWriter, stderr string, execErr error, exitCode int) {
	msg := strings.TrimSpace(stderr)
	msg = strings.TrimPrefix(msg, "FS error: ")
	if msg == "" && execErr != nil {
		msg = execErr.Error()
	}
	if msg == "" {
		msg = fmt.Sprintf("filesystem command failed (exit code %d)", exitCode)
	}

	status := http.StatusInternalServerError
	switch {
	case strings.Contains(msg, "not found:"):
		status = http.StatusNotFound
	case strings.Contains(msg, "forbidden:"):
		status = http.StatusForbidden
	case strings.Contains(msg, "invalid:"):
		status = http.StatusBadRequest
	case strings.Contains(msg, "too large:"):
		status = http.StatusRequestEntityTooLarge
	}
	http.Error(w, msg, status)
}

func (h *Handlers) execRunnerFSJSON(
	w http.ResponseWriter,
	ctx context.Context,
	ns, podName string,
	stdin io.Reader,
	args ...string,
) {
	cmd := append([]string{buddyRunnerBinary, "fs"}, args...)
	var stdout, stderr bytes.Buffer
	exitCode, err := h.remoteExec.StreamExec(ctx, ns, podName, cmd, false, stdin, &stdout, &stderr, nil)
	if err != nil || exitCode != 0 {
		writeRunnerFSError(w, stderr.String(), err, exitCode)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(stdout.Bytes())
}

// ListFilesHandler handles GET /api/v1/sandboxes/{name}/files.
func (h *Handlers) ListFilesHandler(w http.ResponseWriter, r *http.Request) {
	sbx, ns, podName, ok := h.resolveRunningSandboxForFiles(w, r)
	if !ok {
		return
	}
	rel := r.URL.Query().Get("path")
	if strings.TrimSpace(rel) == "" {
		rel = "."
	}
	h.execRunnerFSJSON(w, r.Context(), ns, podName, nil, "list", "--root", workspaceRootForSandbox(sbx), "--path", rel)
}

// ReadFileHandler handles GET /api/v1/sandboxes/{name}/files/content.
func (h *Handlers) ReadFileHandler(w http.ResponseWriter, r *http.Request) {
	sbx, ns, podName, ok := h.resolveRunningSandboxForFiles(w, r)
	if !ok {
		return
	}
	rel := strings.TrimSpace(r.URL.Query().Get("path"))
	if rel == "" {
		http.Error(w, "Missing path query parameter", http.StatusBadRequest)
		return
	}
	wsRoot := workspaceRootForSandbox(sbx)
	if r.URL.Query().Get("download") != queryTrue {
		h.execRunnerFSJSON(w, r.Context(), ns, podName, nil, "read", "--root", wsRoot, "--path", rel)
		return
	}

	pr, pw := io.Pipe()
	defer func() { _ = pr.Close() }()
	var stderrBuf strings.Builder
	cmd := []string{buddyRunnerBinary, "fs", "download", "--root", wsRoot, "--path", rel}

	go func() {
		exitCode, execErr := h.remoteExec.StreamExec(r.Context(), ns, podName, cmd, false, nil, pw, &stderrBuf, nil)
		if execErr != nil {
			_ = pw.CloseWithError(execErr)
		} else if exitCode != 0 {
			errMsg := strings.TrimSpace(stderrBuf.String())
			if errMsg == "" {
				errMsg = fmt.Sprintf("download failed with exit code %d", exitCode)
			}
			_ = pw.CloseWithError(errors.New(errMsg))
		} else {
			_ = pw.Close()
		}
	}()

	// Buffer the first byte/chunk so pre-stream errors (404/403/400) return proper HTTP status codes.
	buf := make([]byte, 4096)
	n, readErr := pr.Read(buf)
	if readErr != nil && !errors.Is(readErr, io.EOF) {
		writeRunnerFSError(w, readErr.Error(), readErr, 1)
		return
	}

	filename := path.Base(rel)
	if filename == "" || filename == "." || filename == "/" {
		filename = "download"
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": filename}))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Add("Trailer", "X-Buddy-Stream-Error")
	w.WriteHeader(http.StatusOK)

	if n > 0 {
		if _, err := w.Write(buf[:n]); err != nil {
			w.Header().Set("X-Buddy-Stream-Error", err.Error())
			return
		}
	}
	if errors.Is(readErr, io.EOF) {
		return
	}
	if _, err := io.Copy(w, pr); err != nil {
		w.Header().Set("X-Buddy-Stream-Error", err.Error())
	}
}

// WriteFileHandler handles PUT /api/v1/sandboxes/{name}/files/content.
func (h *Handlers) WriteFileHandler(w http.ResponseWriter, r *http.Request) {
	sbx, ns, podName, ok := h.resolveRunningSandboxForFiles(w, r)
	if !ok {
		return
	}
	if isReadOnlyWorkspace(sbx) {
		http.Error(w, "forbidden: workspace is mounted read-only", http.StatusForbidden)
		return
	}
	rel := strings.TrimSpace(r.URL.Query().Get("path"))
	if rel == "" {
		http.Error(w, "Missing path query parameter", http.StatusBadRequest)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxSingleFileWriteSize)
	var bodyReader io.Reader = r.Body
	if strings.HasPrefix(strings.ToLower(r.Header.Get("Content-Type")), "multipart/form-data") {
		if err := r.ParseMultipartForm(maxSingleFileWriteSize); err != nil {
			var maxErr *http.MaxBytesError
			if errors.As(err, &maxErr) {
				http.Error(w, "too large: file exceeds maximum upload size", http.StatusRequestEntityTooLarge)
				return
			}
			http.Error(w, fmt.Sprintf("Invalid multipart upload: %v", err), http.StatusBadRequest)
			return
		}
		file, _, err := r.FormFile("file")
		if err != nil {
			http.Error(w, "Missing multipart form field 'file'", http.StatusBadRequest)
			return
		}
		defer func() { _ = file.Close() }()
		bodyReader = file
	}

	h.execRunnerFSJSON(w, r.Context(), ns, podName, bodyReader, "write", "--root", workspaceRootForSandbox(sbx), "--path", rel)
}

// MkdirHandler handles POST /api/v1/sandboxes/{name}/files/mkdir.
func (h *Handlers) MkdirHandler(w http.ResponseWriter, r *http.Request) {
	sbx, ns, podName, ok := h.resolveRunningSandboxForFiles(w, r)
	if !ok {
		return
	}
	if isReadOnlyWorkspace(sbx) {
		http.Error(w, "forbidden: workspace is mounted read-only", http.StatusForbidden)
		return
	}
	rel := strings.TrimSpace(r.URL.Query().Get("path"))
	if rel == "" {
		http.Error(w, "Missing path query parameter", http.StatusBadRequest)
		return
	}
	h.execRunnerFSJSON(w, r.Context(), ns, podName, nil, "mkdir", "--root", workspaceRootForSandbox(sbx), "--path", rel)
}

// DeleteFileHandler handles DELETE /api/v1/sandboxes/{name}/files.
func (h *Handlers) DeleteFileHandler(w http.ResponseWriter, r *http.Request) {
	sbx, ns, podName, ok := h.resolveRunningSandboxForFiles(w, r)
	if !ok {
		return
	}
	if isReadOnlyWorkspace(sbx) {
		http.Error(w, "forbidden: workspace is mounted read-only", http.StatusForbidden)
		return
	}
	rel := strings.TrimSpace(r.URL.Query().Get("path"))
	if rel == "" {
		http.Error(w, "Missing path query parameter", http.StatusBadRequest)
		return
	}
	args := []string{"delete", "--root", workspaceRootForSandbox(sbx), "--path", rel}
	if r.URL.Query().Get("recursive") == queryTrue {
		args = append(args, "--recursive")
	}
	h.execRunnerFSJSON(w, r.Context(), ns, podName, nil, args...)
}
