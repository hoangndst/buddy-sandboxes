package gateway

import (
	"context"
	"testing"

	"github.com/hoangndst/buddy-sandboxes/internal/store"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func setupPrePullTestHarnesses(t *testing.T) *memHarnessStore {
	t.Helper()
	hs := newMemHarnessStore()
	// Configure remote images for 4 builtins; keep shell as :local to verify :local images are skipped.
	for id, img := range map[string]string{
		"codex":       "ghcr.io/hoangndst/buddy-sandboxes-codex:0.173.0",
		"claude-code": "ghcr.io/hoangndst/buddy-sandboxes-claude-code:2.1.335",
		"opencode":    "ghcr.io/hoangndst/buddy-sandboxes-opencode:1.19.6",
		"hermes":      "ghcr.io/hoangndst/buddy-sandboxes-hermes:0.19.0",
	} {
		imgCopy := img
		if _, err := hs.UpdateHarness(context.Background(), "admin_1", id, store.HarnessUpdate{Image: &imgCopy}); err != nil {
			t.Fatalf("set remote image for %s: %v", id, err)
		}
	}
	disabled := false
	if _, err := hs.UpdateHarness(context.Background(), "admin_1", "hermes", store.HarnessUpdate{Enabled: &disabled}); err != nil {
		t.Fatalf("disable hermes: %v", err)
	}
	// Enabled custom harnesses must not be pre-pulled outside isolated sandbox RuntimeClass/NetworkPolicy.
	if _, err := hs.CreateHarness(context.Background(), "admin_1", store.Harness{
		ID:      "custom-untrusted",
		Name:    "custom-untrusted",
		Image:   "ghcr.io/hoangndst/custom-untrusted@sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
		Builtin: false,
		Enabled: true,
	}); err != nil {
		t.Fatalf("create custom harness: %v", err)
	}
	return hs
}

func TestImagePrePullerReconcileLifecycle(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := appsv1.AddToScheme(scheme); err != nil {
		t.Fatalf("AddToScheme appsv1: %v", err)
	}
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatalf("AddToScheme corev1: %v", err)
	}

	k8sClient := fake.NewClientBuilder().WithScheme(scheme).Build()
	hs := setupPrePullTestHarnesses(t)
	disabled := false

	prepuller := NewImagePrePuller(k8sClient, hs, ImagePrePullConfig{
		Enabled:    true,
		Namespace:  "buddy-sandboxes-system",
		PauseImage: "registry.k8s.io/pause:3.10",
	})

	if err := prepuller.Reconcile(context.Background()); err != nil {
		t.Fatalf("initial Reconcile failed: %v", err)
	}

	var list appsv1.DaemonSetList
	if err := k8sClient.List(context.Background(), &list, client.InNamespace("buddy-sandboxes-system")); err != nil {
		t.Fatalf("list DaemonSets: %v", err)
	}
	if len(list.Items) != 3 {
		t.Fatalf("expected 3 per-image DaemonSets (4 remote builtins - 1 disabled; :local shell skipped), got %d", len(list.Items))
	}

	byImage := make(map[string]appsv1.DaemonSet, len(list.Items))
	for _, ds := range list.Items {
		img := ds.Annotations[prePullImageAnn]
		byImage[img] = ds
		assertPrePullDaemonSet(t, ds, img)
	}
	if _, ok := byImage["ghcr.io/hoangndst/buddy-sandboxes-hermes:0.19.0"]; ok {
		t.Fatal("did not expect disabled hermes image DaemonSet")
	}
	if _, ok := byImage["buddy-sandboxes-base:local"]; ok {
		t.Fatal("did not expect :local shell image DaemonSet")
	}
	codexDS, ok := byImage["ghcr.io/hoangndst/buddy-sandboxes-codex:0.173.0"]
	if !ok {
		t.Fatal("expected enabled codex image DaemonSet")
	}

	// Repeated Reconcile with unchanged harnesses must be a no-op (ResourceVersion unchanged).
	if err := prepuller.Reconcile(context.Background()); err != nil {
		t.Fatalf("second Reconcile failed: %v", err)
	}
	var codexAfter appsv1.DaemonSet
	if err := k8sClient.Get(context.Background(), client.ObjectKeyFromObject(&codexDS), &codexAfter); err != nil {
		t.Fatalf("get codex DaemonSet after no-op reconcile: %v", err)
	}
	if codexAfter.ResourceVersion != codexDS.ResourceVersion {
		t.Fatalf("expected ResourceVersion %q to stay unchanged on no-op reconcile, got %q", codexDS.ResourceVersion, codexAfter.ResourceVersion)
	}

	// Updating codex image creates the new per-image DaemonSet and prunes the old one.
	newImg := "ghcr.io/hoangndst/buddy-sandboxes-codex@sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	if _, err := hs.UpdateHarness(context.Background(), "admin_1", "codex", store.HarnessUpdate{Image: &newImg}); err != nil {
		t.Fatalf("update codex image: %v", err)
	}
	if err := prepuller.Reconcile(context.Background()); err != nil {
		t.Fatalf("update Reconcile failed: %v", err)
	}
	if err := k8sClient.List(context.Background(), &list, client.InNamespace("buddy-sandboxes-system")); err != nil {
		t.Fatalf("list DaemonSets after update: %v", err)
	}
	if len(list.Items) != 3 {
		t.Fatalf("expected 3 DaemonSets after image swap, got %d", len(list.Items))
	}
	foundNew := false
	for _, ds := range list.Items {
		if ds.Annotations[prePullImageAnn] == "ghcr.io/hoangndst/buddy-sandboxes-codex:0.173.0" {
			t.Fatal("expected stale codex DaemonSet to be pruned")
		}
		if ds.Annotations[prePullImageAnn] == newImg {
			foundNew = true
		}
	}
	if !foundNew {
		t.Fatalf("expected new DaemonSet for %q", newImg)
	}

	// Disable all harnesses and verify all pre-pull DaemonSets are pruned.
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
	if err := k8sClient.List(context.Background(), &list, client.InNamespace("buddy-sandboxes-system")); err != nil {
		t.Fatalf("list DaemonSets after disabling all: %v", err)
	}
	if len(list.Items) != 0 {
		t.Fatalf("expected 0 DaemonSets when no harnesses are enabled, got %d", len(list.Items))
	}
}

func assertPrePullDaemonSet(t *testing.T, ds appsv1.DaemonSet, wantImage string) {
	t.Helper()
	hasWildcardTol := false
	for _, tol := range ds.Spec.Template.Spec.Tolerations {
		if tol.Operator == corev1.TolerationOpExists && tol.Key == "" {
			hasWildcardTol = true
		}
	}
	if !hasWildcardTol {
		t.Fatalf("expected wildcard toleration on %s for tainted worker nodes", ds.Name)
	}
	if ds.Spec.Template.Spec.Affinity == nil || ds.Spec.Template.Spec.Affinity.NodeAffinity == nil {
		t.Fatalf("expected control-plane exclusion NodeAffinity on %s", ds.Name)
	}
	if len(ds.Spec.Template.Spec.InitContainers) != 1 || ds.Spec.Template.Spec.InitContainers[0].Image != wantImage {
		t.Fatalf("expected single initContainer for %s, got %+v", wantImage, ds.Spec.Template.Spec.InitContainers)
	}
	if len(ds.Spec.Template.Spec.InitContainers[0].Command) != 1 || ds.Spec.Template.Spec.InitContainers[0].Command[0] != "/bin/true" {
		t.Fatalf("expected initContainer command [/bin/true], got %v", ds.Spec.Template.Spec.InitContainers[0].Command)
	}
}
