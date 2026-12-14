package credentials

import (
	"context"
	"fmt"
	"testing"
	"time"
)

func TestNamespaceScopedCredentialsSurviveMemberRemovalPostgres(t *testing.T) {
	db, ownerID, keys := newCredentialTestDatabase(t)
	providers := NewStore(db.Pool, keys)
	gitCreds := NewGitStore(db.Pool, keys)
	ctx := t.Context()

	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	ns := "buddy-nscred-" + suffix
	memberID := "usr_mem_" + suffix
	if _, err := db.Pool.Exec(ctx, `INSERT INTO namespace_registry(name, ready) VALUES($1, true)`, ns); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Pool.Exec(ctx, `INSERT INTO users(id, email, display_name, role, namespace) VALUES($1, $2, 'Member', 'user', $3)`,
		memberID, "mem."+suffix+"@example.com", ns); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = db.Pool.Exec(context.WithoutCancel(ctx), `DELETE FROM users WHERE id=$1`, memberID)
		_, _ = db.Pool.Exec(context.WithoutCancel(ctx), `DELETE FROM namespace_registry WHERE name=$1`, ns)
	})

	// Store a namespace-scoped OpenAI credential as ownerID.
	if err := providers.SetNamespaceAudited(ctx, ownerID, ns, ServiceOpenAI, "sk-namespace-1", Options{Name: "shared-openai"}); err != nil {
		t.Fatalf("SetNamespaceAudited: %v", err)
	}
	// Store a namespace-scoped GitHub credential as ownerID.
	if err := gitCreds.SetNamespaceAudited(ctx, ownerID, ns, "https://github.com/acme/repo.git", "ghp_namespace_123456"); err != nil {
		t.Fatalf("GitStore.SetNamespaceAudited: %v", err)
	}

	// Member sees both namespace-scoped credentials.
	items, err := providers.ListInNamespace(ctx, memberID, ns)
	if err != nil || len(items) != 1 || items[0].Scope != ScopeNamespace || items[0].Namespace != ns {
		t.Fatalf("ListInNamespace = %+v, err=%v", items, err)
	}
	gitItems, err := gitCreds.ListInNamespace(ctx, memberID, ns)
	if err != nil || len(gitItems) != 1 || gitItems[0].Scope != ScopeNamespace || gitItems[0].Namespace != ns {
		t.Fatalf("GitStore.ListInNamespace = %+v, err=%v", gitItems, err)
	}

	// Member can resolve provider credential for a sandbox in the namespace.
	has, err := providers.HasForSandboxInNamespace(ctx, memberID, ns, ServiceOpenAI, "sbx-1", "shared-openai")
	if err != nil || !has {
		t.Fatalf("HasForSandboxInNamespace = %v, err=%v", has, err)
	}
	rec, err := providers.GetRecordForSandboxInNamespace(ctx, memberID, ns, ServiceOpenAI, "sbx-1", "shared-openai")
	if err != nil || rec.Key != "sk-namespace-1" {
		t.Fatalf("GetRecordForSandboxInNamespace = %+v, err=%v", rec, err)
	}

	// Member can bind GitHub namespace-scoped credential.
	repo, err := ParseGitHubRepository("https://github.com/acme/repo.git")
	if err != nil {
		t.Fatal(err)
	}
	binding, ok, err := gitCreds.PrepareBinding(ctx, memberID, ns, "sbx-1", "crt-ns-1", repo)
	if err != nil || !ok {
		t.Fatalf("PrepareBinding = ok:%v err:%v", ok, err)
	}
	if err := gitCreds.Bind(ctx, binding.ID, "sbx-uid-1"); err != nil {
		t.Fatalf("Bind: %v", err)
	}
	binding.SandboxUID = "sbx-uid-1"
	token, err := gitCreds.ClaimGitCredential(ctx, binding, "pod-1", "pod-uid-1", time.Now().Add(time.Minute), "")
	if err != nil || token != "ghp_namespace_123456" {
		t.Fatalf("ClaimGitCredential = %q, err=%v", token, err)
	}

	// Removing the creator user does not delete namespace-scoped credentials.
	if _, err := db.Pool.Exec(ctx, `DELETE FROM users WHERE id=$1`, ownerID); err != nil {
		t.Fatal(err)
	}
	hasAfter, err := providers.HasForSandboxInNamespace(ctx, memberID, ns, ServiceOpenAI, "sbx-1", "shared-openai")
	if err != nil || !hasAfter {
		t.Fatalf("namespace credential should survive creator deletion: has=%v err=%v", hasAfter, err)
	}

	verifyNamespaceCredentialIsolation(t, providers, memberID, ns)

	// Owner/admin can delete namespace-scoped credentials.
	if err := providers.DeleteNamespaceAudited(ctx, memberID, ns, ServiceOpenAI, "shared-openai"); err != nil {
		t.Fatalf("DeleteNamespaceAudited: %v", err)
	}
	if err := gitCreds.DeleteNamespaceAudited(ctx, memberID, ns, "https://github.com/acme/repo.git"); err != nil {
		t.Fatalf("GitStore.DeleteNamespaceAudited: %v", err)
	}
}

func verifyNamespaceCredentialIsolation(t *testing.T, providers *Store, memberID, ns string) {
	t.Helper()
	ctx := t.Context()
	nsOther := ns + "-other"
	if _, err := providers.pool.Exec(ctx, `INSERT INTO namespace_registry(name, ready) VALUES($1, true) ON CONFLICT(name) DO NOTHING`, nsOther); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = providers.pool.Exec(context.WithoutCancel(ctx), `DELETE FROM namespace_registry WHERE name=$1`, nsOther)
	})
	if err := providers.SetNamespaceAudited(ctx, memberID, nsOther, ServiceOpenAI, "sk-other-only", Options{Name: "other-only"}); err != nil {
		t.Fatalf("SetNamespaceAudited: %v", err)
	}
	hasLeak, err := providers.HasForSandboxInNamespace(ctx, memberID, ns, ServiceOpenAI, "sbx-1", "other-only")
	if err != nil {
		t.Fatalf("HasForSandboxInNamespace leak check: %v", err)
	}
	if hasLeak {
		t.Fatal("credential from another namespace leaked into shared namespace")
	}

	// Deleting a credential in nsOther must not delete a same-named credential in ns.
	if err := providers.SetNamespaceAudited(ctx, memberID, ns, ServiceOpenAI, "sk-ns", Options{Name: "ns-key"}); err != nil {
		t.Fatalf("SetNamespaceAudited(ns): %v", err)
	}
	if err := providers.DeleteNamespaceAudited(ctx, memberID, nsOther, ServiceOpenAI, "ns-key"); err != nil {
		t.Fatalf("DeleteNamespaceAudited(nsOther): %v", err)
	}
	hasNS, err := providers.HasForSandboxInNamespace(ctx, memberID, ns, ServiceOpenAI, "sbx-1", "ns-key")
	if err != nil || !hasNS {
		t.Fatalf("namespace credential was deleted cross-namespace: has=%v err=%v", hasNS, err)
	}
}
