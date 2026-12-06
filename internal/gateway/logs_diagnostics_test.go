package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	sandboxesv1alpha1 "github.com/hoangndst/buddy-sandboxes/api/v1alpha1"
	apiv1 "github.com/hoangndst/buddy-sandboxes/pkg/api/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	kubefake "k8s.io/client-go/kubernetes/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

const (
	testLogsNamespace = "logs-tenant"
	testDiagBoxName   = "diag-box"
)

func TestSandboxLogsContainerValidationAndWaiting(t *testing.T) {
	scheme := setupTestScheme(t)
	ns := testLogsNamespace
	sbxName := "logs-box"

	sbx := &sandboxesv1alpha1.Sandbox{
		ObjectMeta: metav1.ObjectMeta{Name: sbxName, Namespace: ns},
		Spec:       sandboxesv1alpha1.SandboxSpec{Image: "alpine:latest"},
		Status: sandboxesv1alpha1.SandboxStatus{
			Phase:   sandboxesv1alpha1.SandboxPhaseRunning,
			PodName: sbxName,
		},
	}

	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: sbxName, Namespace: ns},
		Spec: corev1.PodSpec{
			InitContainers: []corev1.Container{{Name: "git-init", Image: "alpine/git"}},
			Containers: []corev1.Container{
				{Name: "agent", Image: "alpine:latest"},
				{Name: "mcp-fs", Image: "mcp/fs:latest"},
			},
		},
		Status: corev1.PodStatus{
			Phase: corev1.PodPending,
			InitContainerStatuses: []corev1.ContainerStatus{
				{
					Name:  "git-init",
					Ready: true,
					State: corev1.ContainerState{
						Terminated: &corev1.ContainerStateTerminated{ExitCode: 0, Reason: "Completed"},
					},
				},
			},
			ContainerStatuses: []corev1.ContainerStatus{
				{
					Name:         "agent",
					Ready:        false,
					RestartCount: 1,
					State: corev1.ContainerState{
						Waiting: &corev1.ContainerStateWaiting{
							Reason:  "ImagePullBackOff",
							Message: "Back-off pulling image",
						},
					},
				},
				{
					Name:  "mcp-fs",
					Ready: true,
					State: corev1.ContainerState{
						Running: &corev1.ContainerStateRunning{},
					},
				},
			},
		},
	}

	apiClient := fake.NewClientBuilder().WithScheme(scheme).WithObjects(sbx).Build()
	kubeClient := kubefake.NewSimpleClientset(pod)
	handlers := NewHandlers(apiClient, kubeClient, nil)
	ctx := WithTenantNamespace(context.Background(), ns)

	t.Run("sidecar container succeeds", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/sandboxes/"+sbxName+"/logs?container=mcp-fs", nil).WithContext(ctx)
		rr := httptest.NewRecorder()
		handlers.LogsHandler(rr, req)
		if rr.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d: %s", rr.Code, rr.Body.String())
		}
		if ct := rr.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/plain") {
			t.Fatalf("expected text/plain content type, got %q", ct)
		}
	})

	t.Run("init container succeeds", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/sandboxes/"+sbxName+"/logs?container=git-init", nil).WithContext(ctx)
		rr := httptest.NewRecorder()
		handlers.LogsHandler(rr, req)
		if rr.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d: %s", rr.Code, rr.Body.String())
		}
	})

	t.Run("unknown container returns 400 JSON error", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/sandboxes/"+sbxName+"/logs?container=does-not-exist", nil).WithContext(ctx)
		rr := httptest.NewRecorder()
		handlers.LogsHandler(rr, req)
		if rr.Code != http.StatusBadRequest {
			t.Fatalf("expected 400, got %d: %s", rr.Code, rr.Body.String())
		}
		var errBody map[string]string
		if err := json.Unmarshal(rr.Body.Bytes(), &errBody); err != nil {
			t.Fatalf("expected JSON error body, got %q: %v", rr.Body.String(), err)
		}
		if !strings.Contains(errBody["error"], "does-not-exist") {
			t.Fatalf("unexpected error message: %q", errBody["error"])
		}
	})

	t.Run("waiting container returns 409 JSON error without previous", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/sandboxes/"+sbxName+"/logs", nil).WithContext(ctx)
		rr := httptest.NewRecorder()
		handlers.LogsHandler(rr, req)
		if rr.Code != http.StatusConflict {
			t.Fatalf("expected 409, got %d: %s", rr.Code, rr.Body.String())
		}
		var errBody map[string]string
		if err := json.Unmarshal(rr.Body.Bytes(), &errBody); err != nil {
			t.Fatalf("expected JSON error body, got %q: %v", rr.Body.String(), err)
		}
		if !strings.Contains(errBody["error"], "Container agent is waiting: ImagePullBackOff") {
			t.Fatalf("unexpected waiting error message: %q", errBody["error"])
		}
	})

	t.Run("waiting container with previous=true proceeds when restarted", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/sandboxes/"+sbxName+"/logs?previous=true", nil).WithContext(ctx)
		rr := httptest.NewRecorder()
		handlers.LogsHandler(rr, req)
		if rr.Code != http.StatusOK {
			t.Fatalf("expected 200 with previous=true, got %d: %s", rr.Code, rr.Body.String())
		}
	})

	t.Run("previous=true with zero restarts returns 404 JSON error", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/sandboxes/"+sbxName+"/logs?container=mcp-fs&previous=true", nil).WithContext(ctx)
		rr := httptest.NewRecorder()
		handlers.LogsHandler(rr, req)
		if rr.Code != http.StatusNotFound {
			t.Fatalf("expected 404 with previous=true and restartCount=0, got %d: %s", rr.Code, rr.Body.String())
		}
		var errBody map[string]string
		if err := json.Unmarshal(rr.Body.Bytes(), &errBody); err != nil {
			t.Fatalf("expected JSON error body, got %q: %v", rr.Body.String(), err)
		}
		if !strings.Contains(errBody["error"], "restartCount is 0") {
			t.Fatalf("unexpected error message: %q", errBody["error"])
		}
	})

	t.Run("missing sandbox returns 404 JSON error", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/sandboxes/missing-box/logs", nil).WithContext(ctx)
		rr := httptest.NewRecorder()
		handlers.LogsHandler(rr, req)
		if rr.Code != http.StatusNotFound {
			t.Fatalf("expected 404, got %d: %s", rr.Code, rr.Body.String())
		}
		var errBody map[string]string
		if err := json.Unmarshal(rr.Body.Bytes(), &errBody); err != nil {
			t.Fatalf("expected JSON error body, got %q: %v", rr.Body.String(), err)
		}
		if errBody["error"] == "" {
			t.Fatalf("expected non-empty error field")
		}
	})
}

func TestSandboxDiagnostics(t *testing.T) {
	scheme := setupTestScheme(t)
	ns := testLogsNamespace
	sbxName := testDiagBoxName

	sbx := &sandboxesv1alpha1.Sandbox{
		ObjectMeta: metav1.ObjectMeta{Name: sbxName, Namespace: ns},
		Spec:       sandboxesv1alpha1.SandboxSpec{Image: "alpine:latest"},
		Status: sandboxesv1alpha1.SandboxStatus{
			Phase:   sandboxesv1alpha1.SandboxPhaseRunning,
			PodName: sbxName,
		},
	}

	currentPodUID := types.UID("pod-uid-current")
	alwaysRestart := corev1.ContainerRestartPolicyAlways
	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: sbxName, Namespace: ns, UID: currentPodUID},
		Spec: corev1.PodSpec{
			InitContainers: []corev1.Container{
				{Name: "git-init"},
				{Name: "mcp-init-sidecar", RestartPolicy: &alwaysRestart},
			},
			Containers: []corev1.Container{
				{Name: "agent"},
				{Name: "mcp-db"},
				{Name: "pending-sidecar"},
			},
		},
		Status: corev1.PodStatus{
			Phase: corev1.PodRunning,
			InitContainerStatuses: []corev1.ContainerStatus{
				{
					Name:         "git-init",
					Ready:        true,
					RestartCount: 0,
					State: corev1.ContainerState{
						Terminated: &corev1.ContainerStateTerminated{
							ExitCode: 0,
							Reason:   "Completed",
						},
					},
				},
				{
					Name:         "mcp-init-sidecar",
					Ready:        true,
					RestartCount: 0,
					State: corev1.ContainerState{
						Running: &corev1.ContainerStateRunning{},
					},
				},
			},
			ContainerStatuses: []corev1.ContainerStatus{
				{
					Name:         "agent",
					Ready:        true,
					RestartCount: 1,
					State: corev1.ContainerState{
						Running: &corev1.ContainerStateRunning{},
					},
				},
				{
					Name:         "mcp-db",
					Ready:        false,
					RestartCount: 3,
					State: corev1.ContainerState{
						Waiting: &corev1.ContainerStateWaiting{
							Reason:  "CrashLoopBackOff",
							Message: "back-off 40s restarting failed container",
						},
					},
				},
			},
		},
	}

	baseTime := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	k8sObjs := []runtime.Object{pod}
	for i := 0; i < 30; i++ {
		ts := metav1.NewTime(baseTime.Add(time.Duration(i) * time.Minute))
		k8sObjs = append(k8sObjs, &corev1.Event{
			ObjectMeta: metav1.ObjectMeta{
				Name:      fmt.Sprintf("ev-%02d", i),
				Namespace: ns,
			},
			InvolvedObject: corev1.ObjectReference{Name: sbxName, UID: currentPodUID},
			Type:           "Normal",
			Reason:         fmt.Sprintf("Reason-%02d", i),
			Message:        fmt.Sprintf("Message %d", i),
			Count:          int32(i + 1),
			LastTimestamp:  ts,
		})
	}
	// Recurring series event whose initial EventTime is old but Series.LastObservedTime is newest.
	k8sObjs = append(k8sObjs, &corev1.Event{
		ObjectMeta:     metav1.ObjectMeta{Name: "series-ev", Namespace: ns},
		InvolvedObject: corev1.ObjectReference{Name: sbxName, UID: currentPodUID},
		Type:           "Warning",
		Reason:         "RecurringSeriesWarning",
		Message:        "Series keeps firing",
		EventTime:      metav1.NewMicroTime(baseTime),
		Series: &corev1.EventSeries{
			Count:            7,
			LastObservedTime: metav1.NewMicroTime(baseTime.Add(3 * time.Hour)),
		},
	})
	// Event from a replaced pod with the same name but different UID must be filtered out.
	k8sObjs = append(k8sObjs, &corev1.Event{
		ObjectMeta:     metav1.ObjectMeta{Name: "stale-uid-ev", Namespace: ns},
		InvolvedObject: corev1.ObjectReference{Name: sbxName, UID: types.UID("pod-uid-stale")},
		Type:           "Warning",
		Reason:         "StalePodUIDReason",
		Message:        "Should not appear",
		LastTimestamp:  metav1.NewTime(baseTime.Add(4 * time.Hour)),
	})
	// Event for another pod that must be filtered out.
	k8sObjs = append(k8sObjs, &corev1.Event{
		ObjectMeta:     metav1.ObjectMeta{Name: "other-pod-ev", Namespace: ns},
		InvolvedObject: corev1.ObjectReference{Name: "other-pod"},
		Type:           "Warning",
		Reason:         "OtherPodReason",
		Message:        "Should not appear",
		LastTimestamp:  metav1.NewTime(baseTime.Add(2 * time.Hour)),
	})

	apiClient := fake.NewClientBuilder().WithScheme(scheme).WithObjects(sbx).Build()
	kubeClient := kubefake.NewSimpleClientset(k8sObjs...)
	handlers := NewHandlers(apiClient, kubeClient, nil)
	ctx := WithTenantNamespace(context.Background(), ns)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/sandboxes/"+sbxName+"/diagnostics", nil).WithContext(ctx)
	rr := httptest.NewRecorder()
	handlers.GetSandboxDiagnosticsHandler(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rr.Code, rr.Body.String())
	}

	var diag apiv1.SandboxDiagnosticsResponse
	if err := json.Unmarshal(rr.Body.Bytes(), &diag); err != nil {
		t.Fatalf("failed to decode diagnostics response: %v", err)
	}

	assertDiagnosticsContainers(t, diag)
	assertDiagnosticsEvents(t, diag)
}

func assertDiagnosticsContainers(t *testing.T, diag apiv1.SandboxDiagnosticsResponse) {
	t.Helper()
	if diag.SandboxName != testDiagBoxName || diag.Namespace != testLogsNamespace || diag.PodName != testDiagBoxName || diag.PodPhase != "Running" {
		t.Fatalf("unexpected diagnostics header fields: %+v", diag)
	}
	if len(diag.Containers) != 5 {
		t.Fatalf("expected 5 containers, got %d", len(diag.Containers))
	}
	if diag.Containers[0].Name != "git-init" || diag.Containers[0].Kind != "init" || diag.Containers[0].State != "terminated" || diag.Containers[0].ExitCode == nil || *diag.Containers[0].ExitCode != 0 {
		t.Fatalf("unexpected init container diagnostic: %+v", diag.Containers[0])
	}
	if diag.Containers[1].Name != "mcp-init-sidecar" || diag.Containers[1].Kind != containerKindSidecar || diag.Containers[1].State != containerStateRunning || !diag.Containers[1].Ready {
		t.Fatalf("unexpected native init-sidecar container diagnostic: %+v", diag.Containers[1])
	}
	if diag.Containers[2].Name != "agent" || diag.Containers[2].Kind != "main" || diag.Containers[2].State != containerStateRunning || !diag.Containers[2].Ready || diag.Containers[2].RestartCount != 1 {
		t.Fatalf("unexpected main container diagnostic: %+v", diag.Containers[2])
	}
	if diag.Containers[3].Name != "mcp-db" || diag.Containers[3].Kind != containerKindSidecar || diag.Containers[3].State != "waiting" || diag.Containers[3].Reason != "CrashLoopBackOff" {
		t.Fatalf("unexpected sidecar container diagnostic: %+v", diag.Containers[3])
	}
	if diag.Containers[4].Name != "pending-sidecar" || diag.Containers[4].Kind != containerKindSidecar || diag.Containers[4].State != "unknown" {
		t.Fatalf("unexpected unknown container diagnostic: %+v", diag.Containers[4])
	}
}

func assertDiagnosticsEvents(t *testing.T, diag apiv1.SandboxDiagnosticsResponse) {
	t.Helper()
	if len(diag.Events) != 25 {
		t.Fatalf("expected events capped at 25, got %d", len(diag.Events))
	}
	if diag.Events[0].Reason != "RecurringSeriesWarning" || diag.Events[0].Count != 7 {
		t.Fatalf("expected recurring series event first with count 7, got %+v", diag.Events[0])
	}
	if diag.Events[1].Reason != "Reason-29" {
		t.Fatalf("expected second event Reason-29, got %q", diag.Events[1].Reason)
	}
	if diag.Events[24].Reason != "Reason-06" {
		t.Fatalf("expected 25th event Reason-06, got %q", diag.Events[24].Reason)
	}
	for _, ev := range diag.Events {
		if ev.Reason == "OtherPodReason" || ev.Reason == "StalePodUIDReason" {
			t.Fatalf("event from another or stale pod leaked into diagnostics: %q", ev.Reason)
		}
	}
}
