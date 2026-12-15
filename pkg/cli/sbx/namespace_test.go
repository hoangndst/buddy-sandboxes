package sbx

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	apiv1 "github.com/hoangndst/buddy-sandboxes/pkg/api/v1"
)

func TestCreateTaskPropagatesNamespaceHeaderAndBody(t *testing.T) {
	var gotHeader string
	var gotBody apiv1.CreateTaskRequest

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/tasks" && r.Method == http.MethodPost {
			gotHeader = r.Header.Get("X-Buddy-Namespace")
			_ = json.NewDecoder(r.Body).Decode(&gotBody)
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(apiv1.TaskResponse{ID: "task_1", Status: "queued"})
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	cmd := NewRootCmdWithOptions(&RootOptions{
		Endpoint: srv.URL,
		Token:    "tok_1",
	})
	cmd.SetArgs([]string{"create", "task", "--namespace", "buddy-shared", "--agent", "codex", "--prompt", "hello"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("create task failed: %v", err)
	}
	if gotHeader != "buddy-shared" {
		t.Fatalf("X-Buddy-Namespace = %q, want %q", gotHeader, "buddy-shared")
	}
	if gotBody.Namespace != "buddy-shared" {
		t.Fatalf("CreateTaskRequest.Namespace = %q, want %q", gotBody.Namespace, "buddy-shared")
	}
}

func TestConfigSetContextNamespaceAndKubectlNamespaceVerbs(t *testing.T) {
	var (
		gotMembersNS   string
		gotInviteEmail string
		gotAcceptTok   string
		gotRenameName  string
		gotMemberRole  string
		removedMember  string
		revokedInvite  string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/namespaces/buddy-team/members":
			gotMembersNS = "buddy-team"
			_ = json.NewEncoder(w).Encode(apiv1.ListNamespaceMembersResponse{
				Items: []apiv1.NamespaceMember{{UserID: "usr_1", Email: "a@b.com", Role: "owner"}},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/namespaces/buddy-team/invitations":
			var req apiv1.CreateNamespaceInvitationRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			gotInviteEmail = req.Email
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(apiv1.CreateNamespaceInvitationResponse{
				Invitation: apiv1.NamespaceInvitation{ID: "inv_1", InvitedEmail: req.Email, Role: req.Role},
				Token:      "tok_inv",
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/invitations/accept":
			var req apiv1.AcceptNamespaceInvitationRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			gotAcceptTok = req.Token
			_ = json.NewEncoder(w).Encode(apiv1.NamespaceMembershipResponse{Namespace: "buddy-team", Role: "member"})
		case r.Method == http.MethodPatch && r.URL.Path == "/api/v1/namespaces/buddy-team":
			var req apiv1.UpdateNamespaceRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			gotRenameName = req.DisplayName
			_ = json.NewEncoder(w).Encode(apiv1.NamespaceSummary{Name: "buddy-team", DisplayName: req.DisplayName})
		case r.Method == http.MethodPatch && r.URL.Path == "/api/v1/namespaces/buddy-team/members/usr_2":
			var req apiv1.UpdateNamespaceMemberRoleRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			gotMemberRole = req.Role
			_ = json.NewEncoder(w).Encode(apiv1.NamespaceMember{UserID: "usr_2", Role: req.Role})
		case r.Method == http.MethodDelete && r.URL.Path == "/api/v1/namespaces/buddy-team/members/usr_2":
			removedMember = "usr_2"
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodDelete && r.URL.Path == "/api/v1/namespaces/buddy-team/invitations/inv_1":
			revokedInvite = "inv_1"
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/namespaces/buddy-team/audit":
			_ = json.NewEncoder(w).Encode(apiv1.ListNamespaceAuditResponse{
				Items: []apiv1.NamespaceAuditEvent{{
					EventID:      "evt_1",
					Namespace:    "buddy-team",
					Action:       "sandbox.create",
					Outcome:      "succeeded",
					StatusCode:   201,
					ResourceType: "sandbox",
					ResourceID:   "sbx-1",
				}},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	cfgPath := filepath.Join(t.TempDir(), "config.yaml")
	run := func(args ...string) {
		t.Helper()
		cmd := NewRootCmdWithOptions(&RootOptions{ConfigFile: cfgPath})
		cmd.SetArgs(args)
		if err := cmd.Execute(); err != nil {
			t.Fatalf("%v failed: %v", args, err)
		}
	}

	run("config", "set-context", "default", "--endpoint", srv.URL, "--token", "tok_1")
	run("config", "set-context", "--current", "--namespace", "buddy-team")
	run("get", "members")
	run("create", "invitation", "--email", "invitee@example.com", "--role", "admin")
	run("create", "membership", "tok_inv")
	run("set", "namespace", "--display-name", "Team Alpha")
	run("set", "member-role", "usr_2", "admin")
	run("delete", "member", "usr_2")
	run("delete", "invitation", "inv_1")
	run("get", "audit")

	if gotMembersNS != "buddy-team" || gotInviteEmail != "invitee@example.com" || gotAcceptTok != "tok_inv" ||
		gotRenameName != "Team Alpha" || gotMemberRole != "admin" || removedMember != "usr_2" || revokedInvite != "inv_1" {
		t.Fatalf("unexpected calls: members=%q invite=%q accept=%q rename=%q role=%q rm=%q revoke=%q",
			gotMembersNS, gotInviteEmail, gotAcceptTok, gotRenameName, gotMemberRole, removedMember, revokedInvite)
	}
}
