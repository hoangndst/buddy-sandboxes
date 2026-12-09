package gateway

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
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

type sandboxFileTarget struct {
	ns       string
	podName  string
	wsRoot   string
	readOnly bool
}

func (h *Handlers) resolveRunningSandboxForFiles(
	w http.ResponseWriter,
	r *http.Request,
) (sandboxFileTarget, bool) {
	ns, ok := TenantNamespaceFromContext(r.Context())
	if !ok || ns == "" {
		http.Error(w, "Tenant namespace not resolved", http.StatusUnauthorized)
		return sandboxFileTarget{}, false
	}

	id := extractIDFromRequest(r)
	if id == "" {
		http.Error(w, "Missing sandbox ID", http.StatusBadRequest)
		return sandboxFileTarget{}, false
	}

	var sbx sandboxesv1alpha1.Sandbox
	if err := h.client.Get(r.Context(), types.NamespacedName{Namespace: ns, Name: id}, &sbx); err != nil {
		if apierrors.IsNotFound(err) {
			http.Error(w, fmt.Sprintf("Sandbox %s not found", id), http.StatusNotFound)
			return sandboxFileTarget{}, false
		}
		http.Error(w, fmt.Sprintf("Failed to get sandbox: %v", err), http.StatusInternalServerError)
		return sandboxFileTarget{}, false
	}
	if rejectSuspendedPodAccess(w, &sbx) {
		return sandboxFileTarget{}, false
	}
	if sbx.Status.Phase != sandboxesv1alpha1.SandboxPhaseRunning {
		http.Error(w, fmt.Sprintf("Sandbox is in phase %s, must be Running to access files", sbx.Status.Phase), http.StatusConflict)
		return sandboxFileTarget{}, false
	}
	if h.remoteExec == nil {
		http.Error(w, "Remote execution is not configured on gateway", http.StatusInternalServerError)
		return sandboxFileTarget{}, false
	}

	wsRoot, readOnly, err := h.resolveEffectiveWorkspace(r.Context(), ns, &sbx)
	if err != nil {
		if apierrors.IsNotFound(err) {
			http.Error(w, err.Error(), http.StatusNotFound)
			return sandboxFileTarget{}, false
		}
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return sandboxFileTarget{}, false
	}

	podName := sbx.Status.PodName
	if podName == "" {
		podName = sbx.Name
	}
	return sandboxFileTarget{ns: ns, podName: podName, wsRoot: wsRoot, readOnly: readOnly}, true
}

func (h *Handlers) resolveEffectiveWorkspace(
	ctx context.Context,
	ns string,
	sbx *sandboxesv1alpha1.Sandbox,
) (string, bool, error) {
	ws := sbx.Spec.Workspace
	if sbx.Spec.WorkspaceRef != nil && strings.TrimSpace(sbx.Spec.WorkspaceRef.Name) != "" {
		var referenced sandboxesv1alpha1.Workspace
		if err := h.client.Get(ctx, types.NamespacedName{
			Namespace: ns,
			Name:      strings.TrimSpace(sbx.Spec.WorkspaceRef.Name),
		}, &referenced); err != nil {
			return "", false, fmt.Errorf("resolve referenced workspace %q: %w", sbx.Spec.WorkspaceRef.Name, err)
		}
		ws = referenced.Spec
	}
	mountPath := workspaceMountPath
	if strings.TrimSpace(ws.MountPath) != "" {
		mountPath = path.Clean(strings.TrimSpace(ws.MountPath))
	}
	readOnly := ws.PersistentVolumeClaim != nil && ws.PersistentVolumeClaim.ReadOnly
	return mountPath, readOnly, nil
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
	target, ok := h.resolveRunningSandboxForFiles(w, r)
	if !ok {
		return
	}
	rel := r.URL.Query().Get("path")
	if rel == "" {
		rel = "."
	}
	h.execRunnerFSJSON(w, r.Context(), target.ns, target.podName, nil, "list", "--root", target.wsRoot, "--path", rel)
}

// ReadFileHandler handles GET /api/v1/sandboxes/{name}/files/content.
func (h *Handlers) ReadFileHandler(w http.ResponseWriter, r *http.Request) {
	target, ok := h.resolveRunningSandboxForFiles(w, r)
	if !ok {
		return
	}
	rel := r.URL.Query().Get("path")
	if rel == "" {
		http.Error(w, "Missing path query parameter", http.StatusBadRequest)
		return
	}
	if r.URL.Query().Get("download") != queryTrue {
		h.execRunnerFSJSON(w, r.Context(), target.ns, target.podName, nil, "read", "--root", target.wsRoot, "--path", rel)
		return
	}

	pr, pw := io.Pipe()
	defer func() { _ = pr.Close() }()
	var stderrBuf strings.Builder
	cmd := []string{buddyRunnerBinary, "fs", "download", "--root", target.wsRoot, "--path", rel}

	go func() {
		exitCode, execErr := h.remoteExec.StreamExec(r.Context(), target.ns, target.podName, cmd, false, nil, pw, &stderrBuf, nil)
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
	target, ok := h.resolveRunningSandboxForFiles(w, r)
	if !ok {
		return
	}
	if target.readOnly {
		http.Error(w, "forbidden: workspace is mounted read-only", http.StatusForbidden)
		return
	}
	rel := r.URL.Query().Get("path")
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

	// Stage and validate the complete bounded upload before invoking the remote write
	// so oversized or aborted payloads never overwrite the destination with truncated bytes.
	stagedFile, err := os.CreateTemp("", "buddy-upload-*")
	if err != nil {
		http.Error(w, fmt.Sprintf("Stage upload: %v", err), http.StatusInternalServerError)
		return
	}
	defer func() {
		_ = stagedFile.Close()
		_ = os.Remove(stagedFile.Name())
	}()

	written, err := io.Copy(stagedFile, io.LimitReader(bodyReader, maxSingleFileWriteSize+1))
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			http.Error(w, "too large: file exceeds maximum upload size", http.StatusRequestEntityTooLarge)
			return
		}
		http.Error(w, fmt.Sprintf("Read upload body: %v", err), http.StatusBadRequest)
		return
	}
	if written > maxSingleFileWriteSize {
		http.Error(w, "too large: file exceeds maximum upload size", http.StatusRequestEntityTooLarge)
		return
	}
	if _, err := stagedFile.Seek(0, io.SeekStart); err != nil {
		http.Error(w, fmt.Sprintf("Rewind staged upload: %v", err), http.StatusInternalServerError)
		return
	}

	h.execRunnerFSJSON(w, r.Context(), target.ns, target.podName, stagedFile, "write", "--root", target.wsRoot, "--path", rel)
}

// MkdirHandler handles POST /api/v1/sandboxes/{name}/files/mkdir.
func (h *Handlers) MkdirHandler(w http.ResponseWriter, r *http.Request) {
	target, ok := h.resolveRunningSandboxForFiles(w, r)
	if !ok {
		return
	}
	if target.readOnly {
		http.Error(w, "forbidden: workspace is mounted read-only", http.StatusForbidden)
		return
	}
	rel := r.URL.Query().Get("path")
	if rel == "" {
		http.Error(w, "Missing path query parameter", http.StatusBadRequest)
		return
	}
	h.execRunnerFSJSON(w, r.Context(), target.ns, target.podName, nil, "mkdir", "--root", target.wsRoot, "--path", rel)
}

// DeleteFileHandler handles DELETE /api/v1/sandboxes/{name}/files.
func (h *Handlers) DeleteFileHandler(w http.ResponseWriter, r *http.Request) {
	target, ok := h.resolveRunningSandboxForFiles(w, r)
	if !ok {
		return
	}
	if target.readOnly {
		http.Error(w, "forbidden: workspace is mounted read-only", http.StatusForbidden)
		return
	}
	rel := r.URL.Query().Get("path")
	if rel == "" {
		http.Error(w, "Missing path query parameter", http.StatusBadRequest)
		return
	}
	args := []string{"delete", "--root", target.wsRoot, "--path", rel}
	if r.URL.Query().Get("recursive") == queryTrue {
		args = append(args, "--recursive")
	}
	h.execRunnerFSJSON(w, r.Context(), target.ns, target.podName, nil, args...)
}
