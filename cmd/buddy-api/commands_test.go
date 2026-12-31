package main

import (
	"testing"

	"github.com/hoangndst/buddy-sandboxes/internal/controlplane"
	rbacv1 "k8s.io/api/rbac/v1"
)

func TestLoadValidatedEnableNamespaceControlPlane(t *testing.T) {
	t.Setenv(controlplane.EnvSystemNamespace, "custom-cp")
	t.Setenv(controlplane.EnvAPIServiceAccount, "release.buddy-api")
	cfg, err := loadValidatedEnableNamespaceControlPlane()
	if err != nil {
		t.Fatalf("unexpected error for valid namespace and dotted SA: %v", err)
	}
	if cfg.SystemNamespace != "custom-cp" || cfg.APIServiceAccount != "release.buddy-api" {
		t.Fatalf("unexpected cfg: %+v", cfg)
	}

	t.Setenv(controlplane.EnvSystemNamespace, "INVALID_NS")
	if _, err := loadValidatedEnableNamespaceControlPlane(); err == nil {
		t.Fatal("expected error for invalid BUDDY_SYSTEM_NAMESPACE")
	}

	t.Setenv(controlplane.EnvSystemNamespace, "custom-cp")
	t.Setenv(controlplane.EnvAPIServiceAccount, "INVALID_SA")
	if _, err := loadValidatedEnableNamespaceControlPlane(); err == nil {
		t.Fatal("expected error for invalid BUDDY_API_SERVICE_ACCOUNT")
	}
}

func TestRoleBindingMatches(t *testing.T) {
	binding := &rbacv1.RoleBinding{
		RoleRef: rbacv1.RoleRef{
			Kind: "ClusterRole",
			Name: "buddy-api-sandbox-access",
		},
		Subjects: []rbacv1.Subject{
			{Kind: "ServiceAccount", Name: "rel-buddy-api", Namespace: "custom-cp"},
		},
	}

	if !roleBindingMatches(binding, "rel-buddy-api", "custom-cp") {
		t.Fatal("expected matching binding to return true")
	}
	if roleBindingMatches(binding, "buddy-api", "custom-cp") {
		t.Fatal("expected mismatched service account to return false")
	}
	if roleBindingMatches(binding, "rel-buddy-api", "buddy-sandboxes-system") {
		t.Fatal("expected mismatched namespace to return false")
	}
}
