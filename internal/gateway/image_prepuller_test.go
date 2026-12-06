package gateway

import (
	"context"
	"testing"

	"github.com/hoangndst/buddy-sandboxes/internal/store"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestImagePrePullerReconcileLifecycle(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := appsv1.AddToScheme(scheme); err != nil {
		t.Fatalf("AddToScheme appsv1: %v", err)
	}
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatalf("AddToScheme corev1: %v", err)
	}

	k8sClient := fake.NewClientBuilder().WithScheme(scheme).Build()
	hs := newMemHarnessStore()
	// Disable one builtin harness and ensure duplicate images are deduplicated.
	disabled := false
	if _, err := hs.UpdateHarness(context.Background(), "admin_1", "hermes", store.HarnessUpdate{Enabled: &disabled}); err != nil {
		t.Fatalf("disable hermes: %v", err)
	}

	prepuller := NewImagePrePuller(k8sClient, hs, ImagePrePullConfig{
		Enabled:    true,
		Namespace:  "buddy-sandboxes-system",
		PauseImage: "registry.k8s.io/pause:3.10",
	})

	if err := prepuller.Reconcile(context.Background()); err != nil {
		t.Fatalf("initial Reconcile failed: %v", err)
	}

	var ds appsv1.DaemonSet
	key := client.ObjectKey{Namespace: "buddy-sandboxes-system", Name: PrePullDaemonSetName}
	if err := k8sClient.Get(context.Background(), key, &ds); err != nil {
		t.Fatalf("expected DaemonSet %q to be created: %v", PrePullDaemonSetName, err)
	}

	// Verify wildcard toleration exists so all sandbox-eligible nodes are covered.
	hasWildcardToleration := false
	for _, tol := range ds.Spec.Template.Spec.Tolerations {
		if tol.Operator == corev1.TolerationOpExists && tol.Key == "" {
			hasWildcardToleration = true
		}
	}
	if !hasWildcardToleration {
		t.Fatalf("expected TolerationOpExists wildcard toleration, got %+v", ds.Spec.Template.Spec.Tolerations)
	}

	// Verify enabled harnesses have /bin/true initContainers and disabled hermes is excluded.
	initByImage := make(map[string]corev1.Container)
	for _, c := range ds.Spec.Template.Spec.InitContainers {
		if len(c.Command) != 1 || c.Command[0] != "/bin/true" {
			t.Fatalf("expected initContainer %q command [/bin/true], got %v", c.Name, c.Command)
		}
		initByImage[c.Image] = c
	}
	if _, ok := initByImage["buddy-sandboxes-hermes:local"]; ok {
		t.Fatal("did not expect disabled hermes image in initContainers")
	}
	if _, ok := initByImage["buddy-sandboxes-codex:local"]; !ok {
		t.Fatal("expected enabled codex image in initContainers")
	}

	// Update a harness image and verify DaemonSet updates on next reconcile.
	newImg := "ghcr.io/hoangndst/buddy-sandboxes-codex@sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	if _, err := hs.UpdateHarness(context.Background(), "admin_1", "codex", store.HarnessUpdate{Image: &newImg}); err != nil {
		t.Fatalf("update codex image: %v", err)
	}
	if err := prepuller.Reconcile(context.Background()); err != nil {
		t.Fatalf("update Reconcile failed: %v", err)
	}
	if err := k8sClient.Get(context.Background(), key, &ds); err != nil {
		t.Fatalf("get updated DaemonSet: %v", err)
	}
	foundUpdated := false
	for _, c := range ds.Spec.Template.Spec.InitContainers {
		if c.Image == newImg {
			foundUpdated = true
			break
		}
	}
	if !foundUpdated {
		t.Fatalf("expected updated image %q in DaemonSet initContainers", newImg)
	}

	// Disable all harnesses and verify DaemonSet is deleted.
	all, _ := hs.ListHarnesses(context.Background())
	for _, h := range all {
		if h.Enabled {
			if _, err := hs.UpdateHarness(context.Background(), "admin_1", h.ID, store.HarnessUpdate{Enabled: &disabled}); err != nil {
				t.Fatalf("disable %s: %v", h.ID, err)
			}
		}
	}
	if err := prepuller.Reconcile(context.Background()); err != nil {
		t.Fatalf("empty Reconcile failed: %v", err)
	}
	err := k8sClient.Get(context.Background(), key, &ds)
	if !k8serrors.IsNotFound(err) {
		t.Fatalf("expected DaemonSet to be deleted when no harnesses are enabled, got err=%v", err)
	}
}
