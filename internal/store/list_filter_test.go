package store

import (
	"strings"
	"testing"
)

func TestEscapeILIKEPattern(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{"hello", "%hello%"},
		{"100%", `%100\%%`},
		{"foo_bar", `%foo\_bar%`},
		{`a\b`, `%a\\b%`},
		{`\%_`, `%\\\%\_%`},
	}
	for _, tc := range cases {
		if got := EscapeILIKEPattern(tc.in); got != tc.want {
			t.Errorf("EscapeILIKEPattern(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestBuildTaskWhere_CountSkipsJoinWithoutSearch(t *testing.T) {
	where, args, needsJoin := buildTaskWhere(TaskFilter{Namespace: "ns-a", Status: "running"}, false)
	if needsJoin {
		t.Fatal("expected needsAgentJoin=false when search is empty")
	}
	if len(args) != 2 || !strings.Contains(where, "t.namespace = $1") || !strings.Contains(where, "t.status = $2") {
		t.Fatalf("unexpected where=%q args=%v", where, args)
	}

	where, args, needsJoin = buildTaskWhere(TaskFilter{Namespace: "ns-a", Search: "50%_test"}, false)
	if !needsJoin {
		t.Fatal("expected needsAgentJoin=true when search is set")
	}
	if !strings.Contains(where, `ESCAPE '\'`) {
		t.Fatalf("expected ESCAPE clause in %q", where)
	}
	if args[1] != `%50\%\_test%` {
		t.Fatalf("expected escaped search pattern, got %v", args[1])
	}

	where, args, needsJoin = buildTaskWhere(TaskFilter{Namespace: "ns-a", ScheduleID: "sched-1"}, false)
	if needsJoin {
		t.Fatal("expected needsAgentJoin=false for scheduleId filter")
	}
	if len(args) != 2 || !strings.Contains(where, "t.namespace = $1") || !strings.Contains(where, "t.schedule_id = $2") {
		t.Fatalf("unexpected scheduleId where=%q args=%v", where, args)
	}
}

func TestBuildAgentWhere_RBACParityAndSearch(t *testing.T) {
	enabled := true
	where, args := buildAgentWhere(AgentFilter{
		OwnerNamespace:        "ns-a",
		IncludePlatformGlobal: true,
		Enabled:               &enabled,
		Search:                `a_b\c`,
	}, false)
	if !strings.Contains(where, "a.owner_kind = 'platform'") || !strings.Contains(where, "a.owner_kind = 'namespace'") {
		t.Fatalf("missing RBAC predicate in %q", where)
	}
	if !strings.Contains(where, "a.enabled =") {
		t.Fatalf("missing enabled predicate in %q", where)
	}
	if args[len(args)-1] != `%a\_b\\c%` {
		t.Fatalf("expected escaped search pattern, got %v", args[len(args)-1])
	}
}
