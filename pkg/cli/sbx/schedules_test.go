package sbx

import (
	"bytes"
	"strings"
	"testing"
)

func TestScheduleCLISubcommands(t *testing.T) {
	fake := newFakeGitOpsServer(t)

	runCLI := func(args ...string) string {
		t.Helper()
		var out bytes.Buffer
		cmd := NewRootCmd()
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs(append([]string{"--endpoint", fake.srv.URL, "--token", "tok", "--namespace", "team-a"}, args...))
		if err := cmd.Execute(); err != nil {
			t.Fatalf("buddy-sbx %v failed: %v\noutput: %s", args, err, out.String())
		}
		return out.String()
	}

	out := runCLI(
		"create", "schedule", "hourly-lint",
		"--cron", "0 * * * *",
		"--timezone", "UTC",
		"--agent", "agent-go",
		"--workspace", "repo-a",
		"--pre-wake", "30",
		"--prompt", "Run golangci-lint",
	)
	if !strings.Contains(out, "Created schedule sched-hourly-lint") {
		t.Fatalf("unexpected create schedule output: %s", out)
	}

	listOut := runCLI("get", "schedules")
	if !strings.Contains(listOut, "hourly-lint") || !strings.Contains(listOut, "0 * * * *") {
		t.Fatalf("unexpected get schedules output: %s", listOut)
	}

	setOut := runCLI("set", "schedule", "hourly-lint", "--suspend=true")
	if !strings.Contains(setOut, "Suspended: true") {
		t.Fatalf("unexpected set schedule --suspend=true output: %s", setOut)
	}

	resumeOut := runCLI("set", "schedule", "sched-hourly-lint", "--suspend=false")
	if !strings.Contains(resumeOut, "Suspended: false") {
		t.Fatalf("unexpected set schedule --suspend=false output: %s", resumeOut)
	}

	delOut := runCLI("delete", "schedule", "hourly-lint")
	if !strings.Contains(delOut, `schedule "hourly-lint" deleted`) {
		t.Fatalf("unexpected delete schedule output: %s", delOut)
	}

	emptyOut := runCLI("get", "schedules")
	if !strings.Contains(emptyOut, "No schedules found.") {
		t.Fatalf("expected empty schedules after delete, got: %s", emptyOut)
	}
}
