package agents

import (
	"testing"

	"github.com/hoangndst/buddy-sandboxes/internal/identity"
	"github.com/hoangndst/buddy-sandboxes/internal/store"
)

func TestAgentAuthz(t *testing.T) {
	admin := identity.Principal{ID: "usr_admin", Role: identity.RoleAdmin, Namespace: "default"}
	alice := identity.Principal{ID: "usr_alice", Role: identity.RoleUser, Namespace: "ns-alice"}
	bob := identity.Principal{ID: "usr_bob", Role: identity.RoleUser, Namespace: "ns-bob"}

	platformAgent := &store.Agent{
		ID:        "agent-platform",
		OwnerKind: OwnerKindPlatform,
		Enabled:   true,
	}
	platformDisabled := &store.Agent{
		ID:        "agent-platform-disabled",
		OwnerKind: OwnerKindPlatform,
		Enabled:   false,
	}
	aliceNSAgent := &store.Agent{
		ID:             "agent-alice-ns",
		OwnerKind:      OwnerKindNamespace,
		OwnerNamespace: "ns-alice",
		Enabled:        true,
	}
	aliceUserAgent := &store.Agent{
		ID:             "agent-alice-user",
		OwnerKind:      OwnerKindNamespace,
		OwnerNamespace: "ns-alice",
		Enabled:        true,
	}
	aliceDisabledAgent := &store.Agent{
		ID:             "agent-alice-disabled",
		OwnerKind:      OwnerKindNamespace,
		OwnerNamespace: "ns-alice",
		Enabled:        false,
	}
	emptyNSUserAgent := &store.Agent{
		ID:        "agent-empty-ns",
		OwnerKind: OwnerKindNamespace,
		Enabled:   true,
	}

	tests := []struct {
		name      string
		principal identity.Principal
		ns        string
		agent     *store.Agent
		wantView  bool
		wantUse   bool
		wantMng   bool
	}{
		{
			name:      "admin platform enabled",
			principal: admin,
			ns:        "default",
			agent:     platformAgent,
			wantView:  true,
			wantUse:   true,
			wantMng:   true,
		},
		{
			name:      "admin platform disabled",
			principal: admin,
			ns:        "default",
			agent:     platformDisabled,
			wantView:  true,
			wantUse:   false,
			wantMng:   true,
		},
		{
			name:      "admin cross-tenant agent",
			principal: admin,
			ns:        "default",
			agent:     aliceNSAgent,
			wantView:  true,
			wantUse:   true,
			wantMng:   true,
		},
		{
			name:      "user platform enabled",
			principal: alice,
			ns:        "ns-alice",
			agent:     platformAgent,
			wantView:  true,
			wantUse:   true,
			wantMng:   false,
		},
		{
			name:      "user platform disabled",
			principal: alice,
			ns:        "ns-alice",
			agent:     platformDisabled,
			wantView:  true,
			wantUse:   false,
			wantMng:   false,
		},
		{
			name:      "owner namespace agent",
			principal: alice,
			ns:        "ns-alice",
			agent:     aliceNSAgent,
			wantView:  true,
			wantUse:   true,
			wantMng:   true,
		},
		{
			name:      "owner user agent",
			principal: alice,
			ns:        "ns-alice",
			agent:     aliceUserAgent,
			wantView:  true,
			wantUse:   true,
			wantMng:   true,
		},
		{
			name:      "owner disabled agent",
			principal: alice,
			ns:        "ns-alice",
			agent:     aliceDisabledAgent,
			wantView:  true,
			wantUse:   false,
			wantMng:   true,
		},
		{
			name:      "other tenant namespace agent denied",
			principal: bob,
			ns:        "ns-bob",
			agent:     aliceNSAgent,
			wantView:  false,
			wantUse:   false,
			wantMng:   false,
		},
		{
			name:      "other tenant user agent denied",
			principal: bob,
			ns:        "ns-bob",
			agent:     aliceUserAgent,
			wantView:  false,
			wantUse:   false,
			wantMng:   false,
		},
		{
			name:      "empty owner namespace user agent denied to non-admin",
			principal: alice,
			ns:        "ns-alice",
			agent:     emptyNSUserAgent,
			wantView:  false,
			wantUse:   false,
			wantMng:   false,
		},
		{
			name:      "unauthenticated principal denied",
			principal: identity.Principal{},
			ns:        "ns-alice",
			agent:     platformAgent,
			wantView:  false,
			wantUse:   false,
			wantMng:   false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := CanViewAgent(tc.principal, tc.ns, tc.agent); got != tc.wantView {
				t.Errorf("CanViewAgent() = %v, want %v", got, tc.wantView)
			}
			if got := CanUseAgent(tc.principal, tc.ns, tc.agent); got != tc.wantUse {
				t.Errorf("CanUseAgent() = %v, want %v", got, tc.wantUse)
			}
			if got := CanManageAgent(tc.principal, tc.ns, tc.agent); got != tc.wantMng {
				t.Errorf("CanManageAgent() = %v, want %v", got, tc.wantMng)
			}
		})
	}
}
