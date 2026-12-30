package gateway

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/hoangndst/buddy-sandboxes/internal/store"
)

func formatScheduleNextRunLocal(nextRunAt time.Time, tz string) string {
	if nextRunAt.IsZero() {
		return ""
	}
	loc := time.UTC
	if trimmed := strings.TrimSpace(tz); trimmed != "" {
		if loaded, err := time.LoadLocation(trimmed); err == nil {
			loc = loaded
		}
	}
	return nextRunAt.In(loc).Format("Mon 2006-01-02 15:04:05 MST")
}

func scheduleMCPResponse(s *store.Schedule) map[string]any {
	resp := map[string]any{"schedule": s}
	if s != nil {
		if local := formatScheduleNextRunLocal(s.NextRunAt, s.Timezone); local != "" {
			resp["nextRunLocal"] = local
		}
	}
	return resp
}

type scheduleMCPSummary struct {
	store.PlatformMCPScheduleSummary
	NextRunLocal string `json:"nextRunLocal,omitempty"`
}

type scheduleGetter interface {
	GetSchedule(ctx context.Context, namespace, id string) (*store.Schedule, error)
}

func (h *PlatformMCPHandler) getScheduleReader() scheduleGetter {
	if h.scheduleWriter != nil {
		return h.scheduleWriter
	}
	if r, ok := h.store.(scheduleGetter); ok {
		return r
	}
	return nil
}

func scheduleReadableByCapability(s *store.Schedule, capRow *store.PlatformMCPCapability) bool {
	if s == nil || capRow == nil {
		return false
	}
	if s.Namespace != capRow.Namespace {
		return false
	}
	if s.UserID == nil || *s.UserID != capRow.UserID {
		return false
	}
	aid := strings.TrimSpace(capRow.AgentID)
	return aid == "" || s.AgentID == aid
}

func execGetSchedule(r *mcpToolRequest) mcpToolResult {
	if err := checkAllowedKeys(r.args, "id"); err != nil {
		return mcpRPCErrorResult("", store.PlatformMCPDecisionDeny, "invalid_params", jsonRPCErrorInvalidParams, err.Error())
	}
	id, _ := r.args["id"].(string)
	id = strings.TrimSpace(id)
	if id == "" {
		return mcpRPCErrorResult("", store.PlatformMCPDecisionDeny, "invalid_params", jsonRPCErrorInvalidParams, "id is required")
	}
	reader := r.handler.getScheduleReader()
	if reader == nil {
		return mcpRPCErrorResult(id, store.PlatformMCPDecisionError, "schedule_lookup_failed", jsonRPCErrorInvalidRequest, "schedule lookup is not configured")
	}
	existing, err := reader.GetSchedule(r.ctx, r.capRow.Namespace, id)
	if err != nil || !scheduleReadableByCapability(existing, r.capRow) {
		return mcpRPCErrorResult(id, store.PlatformMCPDecisionDeny, "schedule_not_found", jsonRPCErrorNotFoundOrNotBound, "schedule not found or not owned by this execution")
	}
	return mcpAllowResult(id, "", scheduleMCPResponse(existing))
}

func execListSchedules(r *mcpToolRequest) mcpToolResult {
	includeSuspended, err := parseListSchedulesArgs(r.args)
	if err != nil {
		return mcpRPCErrorResult("", store.PlatformMCPDecisionDeny, "invalid_params", jsonRPCErrorInvalidParams, err.Error())
	}
	schedules, err := r.handler.store.ListSchedulesForCapability(
		r.ctx,
		r.capRow.Namespace,
		r.capRow.UserID,
		r.capRow.AgentID,
		includeSuspended,
		defaultPlatformMCPScheduleCap,
	)
	if err != nil {
		return mcpRPCErrorResult("", store.PlatformMCPDecisionError, "schedule_lookup_failed", jsonRPCErrorInvalidRequest, "failed to load schedules")
	}
	out := make([]scheduleMCPSummary, 0, len(schedules))
	for _, s := range schedules {
		out = append(out, scheduleMCPSummary{
			PlatformMCPScheduleSummary: s,
			NextRunLocal:               formatScheduleNextRunLocal(s.NextRunAt, s.Timezone),
		})
	}
	return mcpAllowResult("", "", map[string]any{"schedules": out})
}

func parseListSchedulesArgs(args map[string]any) (bool, error) {
	if err := checkAllowedKeys(args, "includeSuspended"); err != nil {
		return false, err
	}
	raw, ok := args["includeSuspended"]
	if !ok || raw == nil {
		return true, nil
	}
	v, ok := raw.(bool)
	if !ok {
		return false, fmt.Errorf("includeSuspended must be a boolean")
	}
	return v, nil
}

// checkScheduleWriteAuth verifies agent-scoped write authorization without consuming mutation budget.
func (h *PlatformMCPHandler) checkScheduleWriteAuth(capRow *store.PlatformMCPCapability, targetID string) *mcpToolResult {
	if strings.TrimSpace(capRow.AgentID) == "" {
		res := mcpRPCErrorResult(targetID, store.PlatformMCPDecisionDeny, "agent_scope_required", jsonRPCErrorForbidden, "agent-scoped capability required for schedule mutations")
		return &res
	}
	return nil
}

// consumeScheduleMutationBudget decrements the per-capability mutation budget after input validation succeeds.
func (h *PlatformMCPHandler) consumeScheduleMutationBudget(ctx context.Context, capRow *store.PlatformMCPCapability, targetID string) *mcpToolResult {
	if err := h.scheduleWriter.ConsumePlatformMCPMutation(ctx, capRow.ID); err != nil {
		if errors.Is(err, store.ErrPlatformMCPMutationLimit) {
			res := mcpRPCErrorResult(targetID, store.PlatformMCPDecisionDeny, "mutation_limit_exceeded", jsonRPCErrorRateLimited, "mutation limit exceeded for this execution")
			return &res
		}
		res := mcpRPCErrorResult(targetID, store.PlatformMCPDecisionError, "mutation_budget_failed", jsonRPCErrorInvalidRequest, "failed to verify mutation budget")
		return &res
	}
	return nil
}

func scheduleOwnedByCapability(s *store.Schedule, capRow *store.PlatformMCPCapability) bool {
	if s == nil || capRow == nil {
		return false
	}
	if s.Namespace != capRow.Namespace {
		return false
	}
	if s.UserID == nil || *s.UserID != capRow.UserID {
		return false
	}
	return strings.TrimSpace(capRow.AgentID) != "" && s.AgentID == capRow.AgentID
}

func execCreateSchedule(r *mcpToolRequest) mcpToolResult {
	if err := checkAllowedKeys(r.args, "name", "cronExpr", "timezone", "prompt", "concurrencyPolicy", "suspended", "useCurrentThread", "preWakeSeconds", "startingDeadlineSeconds"); err != nil {
		return mcpRPCErrorResult("", store.PlatformMCPDecisionDeny, "invalid_params", jsonRPCErrorInvalidParams, err.Error())
	}
	name, _ := r.args["name"].(string)
	cronExpr, _ := r.args["cronExpr"].(string)
	prompt, _ := r.args["prompt"].(string)
	name = strings.TrimSpace(name)
	cronExpr = strings.TrimSpace(cronExpr)
	prompt = strings.TrimSpace(prompt)
	if name == "" || cronExpr == "" || prompt == "" {
		return mcpRPCErrorResult("", store.PlatformMCPDecisionDeny, "invalid_params", jsonRPCErrorInvalidParams, "name, cronExpr, and prompt are required")
	}
	tz, _ := r.args["timezone"].(string)
	tz = strings.TrimSpace(tz)
	if tz == "" {
		tz = defaultTimezone
	}
	policy, _ := r.args["concurrencyPolicy"].(string)
	policy = strings.TrimSpace(policy)
	if policy == "" {
		policy = store.ConcurrencyForbid
	}
	suspended := false
	if rawSusp, exists := r.args["suspended"]; exists {
		b, ok := rawSusp.(bool)
		if !ok {
			return mcpRPCErrorResult("", store.PlatformMCPDecisionDeny, "invalid_params", jsonRPCErrorInvalidParams, "suspended must be a boolean")
		}
		suspended = b
	}
	var threadID *string
	if rawUseThread, exists := r.args["useCurrentThread"]; exists {
		b, ok := rawUseThread.(bool)
		if !ok {
			return mcpRPCErrorResult("", store.PlatformMCPDecisionDeny, "invalid_params", jsonRPCErrorInvalidParams, "useCurrentThread must be a boolean")
		}
		if b {
			tid := strings.TrimSpace(r.capRow.ThreadID)
			if tid == "" {
				return mcpRPCErrorResult("", store.PlatformMCPDecisionDeny, "invalid_params", jsonRPCErrorInvalidParams, "current execution is not attached to a thread")
			}
			threadID = &tid
		}
	}
	preWakePtr, err := parseOptionalIntArg(r.args, "preWakeSeconds")
	if err != nil {
		return mcpRPCErrorResult("", store.PlatformMCPDecisionDeny, "invalid_params", jsonRPCErrorInvalidParams, err.Error())
	}
	preWake := 0
	if preWakePtr != nil {
		preWake = *preWakePtr
	}
	deadlinePtr, err := parseOptionalIntArg(r.args, "startingDeadlineSeconds")
	if err != nil {
		return mcpRPCErrorResult("", store.PlatformMCPDecisionDeny, "invalid_params", jsonRPCErrorInvalidParams, err.Error())
	}
	if err := store.ValidateScheduleFields(cronExpr, tz, policy, deadlinePtr, preWake); err != nil {
		return mcpRPCErrorResult("", store.PlatformMCPDecisionDeny, "invalid_params", jsonRPCErrorInvalidParams, err.Error())
	}
	if authErr := r.handler.checkScheduleWriteAuth(r.capRow, ""); authErr != nil {
		return *authErr
	}
	if budgetErr := r.handler.consumeScheduleMutationBudget(r.ctx, r.capRow, ""); budgetErr != nil {
		return *budgetErr
	}
	uid := r.capRow.UserID
	created, err := r.handler.scheduleWriter.CreateSchedule(r.ctx, store.Schedule{
		Namespace:               r.capRow.Namespace,
		UserID:                  &uid,
		Name:                    name,
		CronExpr:                cronExpr,
		Timezone:                tz,
		AgentID:                 r.capRow.AgentID,
		ThreadID:                threadID,
		Prompt:                  prompt,
		ConcurrencyPolicy:       policy,
		StartingDeadlineSeconds: deadlinePtr,
		PreWakeSeconds:          preWake,
		Suspended:               suspended,
	})
	if err != nil {
		return mcpToolErrResult("", "create_schedule_failed", err.Error())
	}
	return mcpAllowResult(created.ID, "", scheduleMCPResponse(created))
}

func execUpdateSchedule(r *mcpToolRequest) mcpToolResult {
	if err := checkAllowedKeys(r.args, "id", "name", "cronExpr", "timezone", "prompt", "concurrencyPolicy", "suspended", "preWakeSeconds", "startingDeadlineSeconds"); err != nil {
		return mcpRPCErrorResult("", store.PlatformMCPDecisionDeny, "invalid_params", jsonRPCErrorInvalidParams, err.Error())
	}
	id, _ := r.args["id"].(string)
	id = strings.TrimSpace(id)
	if id == "" {
		return mcpRPCErrorResult("", store.PlatformMCPDecisionDeny, "invalid_params", jsonRPCErrorInvalidParams, "id is required")
	}
	if authErr := r.handler.checkScheduleWriteAuth(r.capRow, id); authErr != nil {
		return *authErr
	}
	existing, err := r.handler.scheduleWriter.GetSchedule(r.ctx, r.capRow.Namespace, id)
	if err != nil || !scheduleOwnedByCapability(existing, r.capRow) {
		return mcpRPCErrorResult(id, store.PlatformMCPDecisionDeny, "schedule_not_found", jsonRPCErrorNotFoundOrNotBound, "schedule not found or not owned by this execution")
	}
	patch, err := parseUpdateSchedulePatch(r.args)
	if err != nil {
		return mcpRPCErrorResult(id, store.PlatformMCPDecisionDeny, "invalid_params", jsonRPCErrorInvalidParams, err.Error())
	}
	mergedCron := existing.CronExpr
	if patch.CronExpr != nil {
		mergedCron = *patch.CronExpr
	}
	mergedTZ := existing.Timezone
	if patch.Timezone != nil {
		mergedTZ = *patch.Timezone
	}
	mergedPolicy := existing.ConcurrencyPolicy
	if patch.ConcurrencyPolicy != nil {
		mergedPolicy = *patch.ConcurrencyPolicy
	}
	mergedDeadline := existing.StartingDeadlineSeconds
	if patch.StartingDeadlineSeconds != nil {
		mergedDeadline = patch.StartingDeadlineSeconds
	}
	mergedPreWake := existing.PreWakeSeconds
	if patch.PreWakeSeconds != nil {
		mergedPreWake = *patch.PreWakeSeconds
	}
	if err := store.ValidateScheduleFields(mergedCron, mergedTZ, mergedPolicy, mergedDeadline, mergedPreWake); err != nil {
		return mcpRPCErrorResult(id, store.PlatformMCPDecisionDeny, "invalid_params", jsonRPCErrorInvalidParams, err.Error())
	}
	if budgetErr := r.handler.consumeScheduleMutationBudget(r.ctx, r.capRow, id); budgetErr != nil {
		return *budgetErr
	}
	updated, err := r.handler.scheduleWriter.UpdateSchedule(r.ctx, r.capRow.Namespace, id, patch)
	if err != nil {
		return mcpToolErrResult(id, "update_schedule_failed", err.Error())
	}
	return mcpAllowResult(id, "", scheduleMCPResponse(updated))
}

func execDeleteSchedule(r *mcpToolRequest) mcpToolResult {
	if err := checkAllowedKeys(r.args, "id"); err != nil {
		return mcpRPCErrorResult("", store.PlatformMCPDecisionDeny, "invalid_params", jsonRPCErrorInvalidParams, err.Error())
	}
	id, _ := r.args["id"].(string)
	id = strings.TrimSpace(id)
	if id == "" {
		return mcpRPCErrorResult("", store.PlatformMCPDecisionDeny, "invalid_params", jsonRPCErrorInvalidParams, "id is required")
	}
	if authErr := r.handler.checkScheduleWriteAuth(r.capRow, id); authErr != nil {
		return *authErr
	}
	existing, err := r.handler.scheduleWriter.GetSchedule(r.ctx, r.capRow.Namespace, id)
	if err != nil || !scheduleOwnedByCapability(existing, r.capRow) {
		return mcpRPCErrorResult(id, store.PlatformMCPDecisionDeny, "schedule_not_found", jsonRPCErrorNotFoundOrNotBound, "schedule not found or not owned by this execution")
	}
	if budgetErr := r.handler.consumeScheduleMutationBudget(r.ctx, r.capRow, id); budgetErr != nil {
		return *budgetErr
	}
	if err := r.handler.scheduleWriter.DeleteSchedule(r.ctx, r.capRow.Namespace, id); err != nil {
		return mcpToolErrResult(id, "delete_schedule_failed", err.Error())
	}
	return mcpAllowResult(id, "", map[string]any{"deleted": true, "id": id})
}

func parseUpdateSchedulePatch(args map[string]any) (store.SchedulePatch, error) {
	var patch store.SchedulePatch
	fields := 0
	strField := func(key string, dst **string) error {
		raw, exists := args[key]
		if !exists {
			return nil
		}
		v, ok := raw.(string)
		if !ok {
			return fmt.Errorf("%s must be a string", key)
		}
		s := strings.TrimSpace(v)
		if s == "" {
			return fmt.Errorf("%s must not be empty", key)
		}
		*dst = &s
		fields++
		return nil
	}
	if err := strField("name", &patch.Name); err != nil {
		return patch, err
	}
	if err := strField("cronExpr", &patch.CronExpr); err != nil {
		return patch, err
	}
	if err := strField("timezone", &patch.Timezone); err != nil {
		return patch, err
	}
	if err := strField("prompt", &patch.Prompt); err != nil {
		return patch, err
	}
	if err := strField("concurrencyPolicy", &patch.ConcurrencyPolicy); err != nil {
		return patch, err
	}
	if raw, exists := args["suspended"]; exists {
		b, ok := raw.(bool)
		if !ok {
			return patch, errors.New("suspended must be a boolean")
		}
		patch.Suspended = &b
		fields++
	}
	if v, err := parseOptionalIntArg(args, "preWakeSeconds"); err != nil {
		return patch, err
	} else if v != nil {
		patch.PreWakeSeconds = v
		fields++
	}
	if v, err := parseOptionalIntArg(args, "startingDeadlineSeconds"); err != nil {
		return patch, err
	} else if v != nil {
		patch.StartingDeadlineSeconds = v
		fields++
	}
	if fields == 0 {
		return patch, errors.New("at least one schedule field must be provided")
	}
	return patch, nil
}
