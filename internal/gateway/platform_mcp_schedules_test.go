package gateway

import (
	"context"
	"testing"
	"time"

	"github.com/hoangndst/buddy-sandboxes/internal/store"
)

func TestFormatScheduleNextRunLocal(t *testing.T) {
	ts := time.Date(2027, time.January, 1, 18, 0, 0, 0, time.UTC)

	tests := []struct {
		name      string
		nextRunAt time.Time
		tz        string
		want      string
	}{
		{
			name:      "valid IANA timezone",
			nextRunAt: ts,
			tz:        "America/Chicago",
			want:      "Fri 2027-01-01 12:00:00 CST",
		},
		{
			name:      "valid timezone with surrounding whitespace",
			nextRunAt: ts,
			tz:        "  America/New_York  ",
			want:      "Fri 2027-01-01 13:00:00 EST",
		},
		{
			name:      "empty timezone falls back to UTC",
			nextRunAt: ts,
			tz:        "",
			want:      "Fri 2027-01-01 18:00:00 UTC",
		},
		{
			name:      "invalid timezone falls back to UTC",
			nextRunAt: ts,
			tz:        "Not/A_Zone",
			want:      "Fri 2027-01-01 18:00:00 UTC",
		},
		{
			name:      "zero NextRunAt returns empty string",
			nextRunAt: time.Time{},
			tz:        "America/Chicago",
			want:      "",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := formatScheduleNextRunLocal(tc.nextRunAt, tc.tz); got != tc.want {
				t.Fatalf("formatScheduleNextRunLocal(%v, %q) = %q, want %q", tc.nextRunAt, tc.tz, got, tc.want)
			}
		})
	}
}

func TestExecGetSchedule(t *testing.T) {
	const (
		ns      = "ns-sched-get"
		userID  = "user-1"
		agentID = "agent-1"
		schedID = "sched-1"
	)
	uid := userID
	otherUID := "user-2"
	nextRun := time.Date(2027, time.January, 1, 18, 0, 0, 0, time.UTC)
	writer := &fakePlatformMCPScheduleWriter{
		schedules: map[string]store.Schedule{
			schedID: {
				ID:                schedID,
				Namespace:         ns,
				UserID:            &uid,
				AgentID:           agentID,
				Name:              "weekly-report",
				CronExpr:          "0 12 * * 5",
				Timezone:          "America/Chicago",
				Prompt:            "Generate the weekly report.",
				ConcurrencyPolicy: store.ConcurrencyForbid,
				NextRunAt:         nextRun,
			},
			"sched-other-user": {
				ID:        "sched-other-user",
				Namespace: ns,
				UserID:    &otherUID,
				AgentID:   agentID,
				Name:      "other",
				Prompt:    "secret prompt",
			},
			"sched-other-agent": {
				ID:        "sched-other-agent",
				Namespace: ns,
				UserID:    &uid,
				AgentID:   "agent-2",
				Name:      "other-agent",
				Prompt:    "other agent prompt",
			},
		},
	}
	h := NewPlatformMCPHandler(PlatformMCPHandlerConfig{ScheduleWriter: writer})

	t.Run("returns full schedule with prompt and nextRunLocal", func(t *testing.T) {
		res := execGetSchedule(&mcpToolRequest{
			ctx:     context.Background(),
			handler: h,
			capRow:  &store.PlatformMCPCapability{Namespace: ns, UserID: userID, AgentID: agentID},
			args:    map[string]any{"id": schedID},
		})
		if res.rpcErrCode != 0 {
			t.Fatalf("unexpected rpc error: code=%d msg=%q", res.rpcErrCode, res.rpcErrMsg)
		}
		payload, ok := res.payload.(map[string]any)
		if !ok {
			t.Fatalf("expected map payload, got %T", res.payload)
		}
		got, ok := payload["schedule"].(*store.Schedule)
		if !ok || got.Prompt != "Generate the weekly report." {
			t.Fatalf("unexpected schedule payload: %+v", payload["schedule"])
		}
		if payload["nextRunLocal"] != "Fri 2027-01-01 12:00:00 CST" {
			t.Fatalf("unexpected nextRunLocal: %v", payload["nextRunLocal"])
		}
	})

	t.Run("denies schedule owned by another user", func(t *testing.T) {
		res := execGetSchedule(&mcpToolRequest{
			ctx:     context.Background(),
			handler: h,
			capRow:  &store.PlatformMCPCapability{Namespace: ns, UserID: userID, AgentID: agentID},
			args:    map[string]any{"id": "sched-other-user"},
		})
		if res.rpcErrCode == 0 || res.auditReason != "schedule_not_found" {
			t.Fatalf("expected schedule_not_found denial, got code=%d reason=%q", res.rpcErrCode, res.auditReason)
		}
	})

	t.Run("denies schedule owned by another agent when agent-scoped", func(t *testing.T) {
		res := execGetSchedule(&mcpToolRequest{
			ctx:     context.Background(),
			handler: h,
			capRow:  &store.PlatformMCPCapability{Namespace: ns, UserID: userID, AgentID: agentID},
			args:    map[string]any{"id": "sched-other-agent"},
		})
		if res.rpcErrCode == 0 || res.auditReason != "schedule_not_found" {
			t.Fatalf("expected schedule_not_found denial, got code=%d reason=%q", res.rpcErrCode, res.auditReason)
		}
	})

	t.Run("allows reading own schedules across agents when capability has no agent scope", func(t *testing.T) {
		res := execGetSchedule(&mcpToolRequest{
			ctx:     context.Background(),
			handler: h,
			capRow:  &store.PlatformMCPCapability{Namespace: ns, UserID: userID},
			args:    map[string]any{"id": "sched-other-agent"},
		})
		if res.rpcErrCode != 0 {
			t.Fatalf("unexpected rpc error: code=%d msg=%q", res.rpcErrCode, res.rpcErrMsg)
		}
	})
}
