package client

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

const (
	testSchedulesPath  = "/api/v1/schedules"
	testScheduleIDPath = "/api/v1/schedules/sched_1"
)

func newMockScheduleServer(t *testing.T, now time.Time, gotMethod, gotPath *string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*gotMethod = r.Method
		*gotPath = r.URL.Path
		w.Header().Set("Content-Type", "application/json")

		switch {
		case r.Method == http.MethodPost && r.URL.Path == testSchedulesPath:
			var req CreateScheduleRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Fatalf("decode create request: %v", err)
			}
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(Schedule{
				ID:                "sched_1",
				Namespace:         "team-a",
				Name:              req.Name,
				CronExpr:          req.CronExpr,
				Timezone:          req.Timezone,
				AgentID:           req.AgentID,
				Prompt:            req.Prompt,
				ConcurrencyPolicy: "Forbid",
				PreWakeSeconds:    45,
				NextRunAt:         now,
				CreatedAt:         now,
				UpdatedAt:         now,
			})
		case r.Method == http.MethodGet && r.URL.Path == testSchedulesPath:
			_ = json.NewEncoder(w).Encode(ListSchedulesResponse{
				Items: []Schedule{{
					ID:        "sched_1",
					Namespace: "team-a",
					Name:      "nightly",
					CronExpr:  "0 2 * * *",
					Timezone:  "UTC",
					AgentID:   "agent-1",
					Prompt:    "Run checks",
				}},
			})
		case r.Method == http.MethodGet && r.URL.Path == testScheduleIDPath:
			_ = json.NewEncoder(w).Encode(Schedule{
				ID:        "sched_1",
				Namespace: "team-a",
				Name:      "nightly",
			})
		case r.Method == http.MethodPatch && r.URL.Path == testScheduleIDPath:
			var req UpdateScheduleRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Fatalf("decode update request: %v", err)
			}
			suspended := req.Suspended != nil && *req.Suspended
			_ = json.NewEncoder(w).Encode(Schedule{
				ID:        "sched_1",
				Namespace: "team-a",
				Name:      "nightly",
				Suspended: suspended,
			})
		case r.Method == http.MethodPost && r.URL.Path == testScheduleIDPath+"/trigger":
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(TriggerScheduleResponse{
				TaskID:     "task_1",
				ScheduleID: "sched_1",
				Status:     "scheduled",
			})
		case r.Method == http.MethodDelete && r.URL.Path == testScheduleIDPath:
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
}

func TestScheduleClientCRUDAndTrigger(t *testing.T) {
	now := time.Unix(1700000000, 0).UTC()
	var gotMethod, gotPath string

	srv := newMockScheduleServer(t, now, &gotMethod, &gotPath)
	defer srv.Close()

	c, err := NewClient(Config{Endpoint: srv.URL, Token: "tok", Namespace: "team-a"})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	ctx := context.Background()

	created, err := c.CreateSchedule(ctx, &CreateScheduleRequest{
		Name:     "nightly",
		CronExpr: "0 2 * * *",
		Timezone: "UTC",
		AgentID:  "agent-1",
		Prompt:   "Run checks",
	})
	if err != nil {
		t.Fatalf("CreateSchedule: %v", err)
	}
	if created.ID != "sched_1" || gotMethod != http.MethodPost || gotPath != testSchedulesPath {
		t.Fatalf("unexpected create result: %+v (%s %s)", created, gotMethod, gotPath)
	}

	listed, err := c.ListSchedules(ctx)
	if err != nil {
		t.Fatalf("ListSchedules: %v", err)
	}
	if len(listed.Items) != 1 || listed.Items[0].Name != "nightly" {
		t.Fatalf("unexpected list result: %+v", listed)
	}

	got, err := c.GetSchedule(ctx, "sched_1")
	if err != nil {
		t.Fatalf("GetSchedule: %v", err)
	}
	if got.ID != "sched_1" {
		t.Fatalf("unexpected get result: %+v", got)
	}

	suspend := true
	updated, err := c.UpdateSchedule(ctx, "sched_1", &UpdateScheduleRequest{Suspended: &suspend})
	if err != nil {
		t.Fatalf("UpdateSchedule: %v", err)
	}
	if !updated.Suspended {
		t.Fatalf("expected Suspended=true, got false")
	}

	triggered, err := c.TriggerSchedule(ctx, "sched_1")
	if err != nil {
		t.Fatalf("TriggerSchedule: %v", err)
	}
	if triggered.TaskID != "task_1" {
		t.Fatalf("unexpected trigger result: %+v", triggered)
	}

	if err := c.DeleteSchedule(ctx, "sched_1"); err != nil {
		t.Fatalf("DeleteSchedule: %v", err)
	}
}
