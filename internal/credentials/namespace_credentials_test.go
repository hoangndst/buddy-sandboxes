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

	verifySandboxCredentialIsolation(t, providers, memberID, ns)

	// Owner/admin can delete namespace-scoped credentials.
	if err := providers.DeleteNamespaceAudited(ctx, memberID, ns, ServiceOpenAI, "shared-openai"); err != nil {
		t.Fatalf("DeleteNamespaceAudited: %v", err)
	}
	if err := gitCreds.DeleteNamespaceAudited(ctx, memberID, ns, "https://github.com/acme/repo.git"); err != nil {
		t.Fatalf("GitStore.DeleteNamespaceAudited: %v", err)
	}
}

func verifySandboxCredentialIsolation(t *testing.T, providers *Store, memberID, ns string) {
	t.Helper()
	ctx := t.Context()
	nsOther := ns + "-other"
	if _, err := providers.pool.Exec(ctx, `INSERT INTO namespace_registry(name, ready) VALUES($1, true) ON CONFLICT(name) DO NOTHING`, nsOther); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = providers.pool.Exec(context.WithoutCancel(ctx), `DELETE FROM namespace_registry WHERE name=$1`, nsOther)
	})
	if err := providers.SetSandboxAudited(ctx, memberID, nsOther, ServiceOpenAI, "sbx-1", "sk-personal-only", Options{Name: "personal-only"}); err != nil {
		t.Fatalf("SetSandboxAudited: %v", err)
	}
	if err := providers.SetSandboxAudited(ctx, memberID, nsOther, ServiceOpenAI, "sbx-1", "sk-personal-unnamed"); err != nil {
		t.Fatalf("SetSandboxAudited(unnamed): %v", err)
	}
	if err := providers.DeleteSandboxAudited(ctx, memberID, nsOther, ServiceOpenAI, "sbx-1"); err != nil {
		t.Fatalf("DeleteSandboxAudited(unnamed): %v", err)
	}

	// Deleting an unnamed sandbox credential in nsOther must not delete a legacy personal credential for sbx-1 in ns.
	if err := providers.Set(ctx, memberID, ServiceOpenAI, ScopeSandbox, "sbx-1", "sk-legacy-personal"); err != nil {
		t.Fatalf("Set(legacy personal): %v", err)
	}
	if _, err := providers.pool.Exec(ctx, `UPDATE service_credentials SET namespace=$1 WHERE user_id=$2 AND service=$3 AND scope='sandbox' AND sandbox_name='sbx-1' AND namespace IS NULL`,
		ns, memberID, ServiceOpenAI); err != nil {
		t.Fatal(err)
	}
	if err := providers.DeleteSandboxAudited(ctx, memberID, nsOther, ServiceOpenAI, "sbx-1"); err != nil {
		t.Fatalf("DeleteSandboxAudited(nsOther): %v", err)
	}
	hasLegacy, err := providers.HasForSandboxInNamespace(ctx, memberID, ns, ServiceOpenAI, "sbx-1", "")
	if err != nil || !hasLegacy {
		t.Fatalf("legacy personal sandbox credential was deleted cross-namespace: has=%v err=%v", hasLegacy, err)
	}
	hasLeak, err := providers.HasForSandboxInNamespace(ctx, memberID, ns, ServiceOpenAI, "sbx-1", "personal-only")
	if err != nil {
		t.Fatalf("HasForSandboxInNamespace leak check: %v", err)
	}
	if hasLeak {
		t.Fatal("sandbox-scoped credential from another namespace leaked into shared namespace")
	}
}
