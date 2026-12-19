package controller

import (
	"context"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	sandboxesv1alpha1 "github.com/hoangndst/buddy-sandboxes/api/v1alpha1"
)

func TestResolveWorkspacePVCLayout(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := sandboxesv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}

	v2PVC := &corev1.PersistentVolumeClaim{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "ws-repo-pvc",
			Namespace: "ns-1",
			Annotations: map[string]string{
				sandboxesv1alpha1.PVCLayoutAnnotation: sandboxesv1alpha1.PVCLayoutV2,
			},
		},
	}
	v1PVC := &corev1.PersistentVolumeClaim{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "legacy-pvc",
			Namespace: "ns-1",
		},
	}
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(v2PVC, v1PVC).Build()
	r := &SandboxReconciler{Client: c, Scheme: scheme}

	// Thread-labeled sandbox on v2 PVC gets home/<thread-id>.
	sbxThread := &sandboxesv1alpha1.Sandbox{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "sbx-thr-1",
			Namespace: "ns-1",
			Labels:    map[string]string{"sandboxes.buddy.io/thread-id": "thr-abc123"},
		},
		Spec: sandboxesv1alpha1.SandboxSpec{
			WorkspaceRef: &corev1.LocalObjectReference{Name: "repo"},
		},
	}
	isV2, homeSubPath := r.resolveWorkspacePVCLayout(context.Background(), sbxThread)
	if !isV2 || homeSubPath != "home/thr-abc123" {
		t.Fatalf("expected (true, home/thr-abc123), got (%v, %q)", isV2, homeSubPath)
	}

	// Non-thread sandbox on v2 PVC scopes home by sandbox name.
	sbxDev := &sandboxesv1alpha1.Sandbox{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "dev-box",
			Namespace: "ns-1",
		},
		Spec: sandboxesv1alpha1.SandboxSpec{
			WorkspaceRef: &corev1.LocalObjectReference{Name: "repo"},
		},
	}
	isV2, homeSubPath = r.resolveWorkspacePVCLayout(context.Background(), sbxDev)
	if !isV2 || homeSubPath != "home/dev-box" {
		t.Fatalf("expected (true, home/dev-box), got (%v, %q)", isV2, homeSubPath)
	}

	// Legacy v1 PVC stays on root mount with EmptyDir home fallback.
	sbxLegacy := &sandboxesv1alpha1.Sandbox{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "old-box",
			Namespace: "ns-1",
		},
		Spec: sandboxesv1alpha1.SandboxSpec{
			Workspace: sandboxesv1alpha1.WorkspaceSpec{
				PersistentVolumeClaim: &sandboxesv1alpha1.PersistentVolumeClaimWorkspace{ClaimName: "legacy-pvc"},
			},
		},
	}
	isV2, homeSubPath = r.resolveWorkspacePVCLayout(context.Background(), sbxLegacy)
	if isV2 || homeSubPath != "" {
		t.Fatalf("expected (false, \"\"), got (%v, %q)", isV2, homeSubPath)
	}
}

func TestBuildSandboxPodWithV2LayoutDualMounts(t *testing.T) {
	r := &SandboxReconciler{}
	sbx := &sandboxesv1alpha1.Sandbox{
		ObjectMeta: metav1.ObjectMeta{Name: "sbx-1", Namespace: "ns-1"},
		Spec: sandboxesv1alpha1.SandboxSpec{
			Image: "alpine:latest",
			Workspace: sandboxesv1alpha1.WorkspaceSpec{
				PersistentVolumeClaim: &sandboxesv1alpha1.PersistentVolumeClaimWorkspace{
					ClaimName: "ws-1-pvc",
					ReadOnly:  true,
				},
			},
		},
	}
	pod := r.buildSandboxPodWithLayout(sbx, "sbx-1-pod", true, "home/thr-1")
	mounts := pod.Spec.Containers[0].VolumeMounts

	var foundWS, foundHome bool
	for _, m := range mounts {
		if m.MountPath == "/workspace" {
			foundWS = true
			if m.Name != testWorkspaceVolume || m.SubPath != "workspace" || !m.ReadOnly {
				t.Fatalf("unexpected /workspace mount: %+v", m)
			}
		}
		if m.MountPath == defaultHomeDir {
			foundHome = true
			if m.Name != testWorkspaceVolume || m.SubPath != "home/thr-1" || m.ReadOnly {
				t.Fatalf("unexpected /home/sandbox mount: %+v", m)
			}
		}
	}
	if !foundWS || !foundHome {
		t.Fatalf("missing expected mounts (ws=%v home=%v)", foundWS, foundHome)
	}
	var foundVol bool
	for _, v := range pod.Spec.Volumes {
		if v.Name == testWorkspaceVolume && v.PersistentVolumeClaim != nil {
			foundVol = true
			if v.PersistentVolumeClaim.ReadOnly {
				t.Fatalf("expected workspace-volume VolumeSource ReadOnly=false for v2 layout so /home/sandbox stays writable")
			}
		}
	}
	if !foundVol {
		t.Fatal("missing workspace-volume PersistentVolumeClaim volume source")
	}
}
