package gateway

import (
	"context"
	"io"
	"strings"
	"testing"
	"time"

	sandboxesv1alpha1 "github.com/hoangndst/buddy-sandboxes/api/v1alpha1"
	corev1 "k8s.io/api/core/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func newTestSandboxScheme(t *testing.T) *runtime.Scheme {
	t.Helper()
	scheme := runtime.NewScheme()
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatalf("add corev1: %v", err)
	}
	if err := sandboxesv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatalf("add sandboxes: %v", err)
	}
	return scheme
}

func TestSuspendSandboxForDebugDeletesEphemeral(t *testing.T) {
	ephemeral := true
	sbx := &sandboxesv1alpha1.Sandbox{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "sbx-ephemeral",
			Namespace: "tenant-a",
		},
		Spec: sandboxesv1alpha1.SandboxSpec{
			Workspace: sandboxesv1alpha1.WorkspaceSpec{
				Ephemeral: &ephemeral,
				MountPath: "/workspace",
			},
		},
	}
	cl := fake.NewClientBuilder().WithScheme(newTestSandboxScheme(t)).WithObjects(sbx).Build()

	if err := suspendSandboxForDebug(context.Background(), cl, "tenant-a", "sbx-ephemeral", time.Now().Add(time.Hour)); err != nil {
		t.Fatalf("suspendSandboxForDebug: %v", err)
	}

	got := &sandboxesv1alpha1.Sandbox{}
	err := cl.Get(context.Background(), client.ObjectKey{Namespace: "tenant-a", Name: "sbx-ephemeral"}, got)
	if !k8serrors.IsNotFound(err) {
		t.Fatalf("expected ephemeral sandbox to be deleted, got err=%v", err)
	}
}

func TestSuspendSandboxForDebugSuspendsPVCBacked(t *testing.T) {
	ephemeral := false
	sbx := &sandboxesv1alpha1.Sandbox{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "sbx-pvc",
			Namespace: "tenant-a",
		},
		Spec: sandboxesv1alpha1.SandboxSpec{
			Workspace: sandboxesv1alpha1.WorkspaceSpec{
				Ephemeral: &ephemeral,
				Size:      "5Gi",
				MountPath: "/workspace",
			},
		},
	}
	cl := fake.NewClientBuilder().WithScheme(newTestSandboxScheme(t)).WithObjects(sbx).Build()

	if err := suspendSandboxForDebug(context.Background(), cl, "tenant-a", "sbx-pvc", time.Now().Add(time.Hour)); err != nil {
		t.Fatalf("suspendSandboxForDebug: %v", err)
	}

	got := &sandboxesv1alpha1.Sandbox{}
	if err := cl.Get(context.Background(), client.ObjectKey{Namespace: "tenant-a", Name: "sbx-pvc"}, got); err != nil {
		t.Fatalf("expected PVC sandbox to remain, got err=%v", err)
	}
	if !got.Spec.Suspend {
		t.Fatal("expected PVC sandbox spec.suspend=true")
	}
}

func TestStreamExecErrorMessageIncludesPodTermination(t *testing.T) {
	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "sbx-pod",
			Namespace: "tenant-a",
		},
		Status: corev1.PodStatus{
			ContainerStatuses: []corev1.ContainerStatus{
				{
					Name: "agent",
					State: corev1.ContainerState{
						Terminated: &corev1.ContainerStateTerminated{
							Reason:   "OOMKilled",
							ExitCode: 137,
						},
					},
				},
			},
		},
	}
	cl := fake.NewClientBuilder().WithScheme(newTestSandboxScheme(t)).WithObjects(pod).Build()

	msg := streamExecErrorMessage(context.Background(), cl, "tenant-a", "sbx-pod", io.ErrUnexpectedEOF)
	if !strings.Contains(msg, "OOMKilled") || !strings.Contains(msg, "exitCode=137") {
		t.Fatalf("expected termination details in message, got %q", msg)
	}
}
