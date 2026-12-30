package store

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
)

const (
	// MaxAgentMemoryKeyBytes is the maximum byte length for a memory key.
	MaxAgentMemoryKeyBytes = 128
	// MaxAgentMemoryPinnedBytes is the maximum byte length for a single pinned memory entry.
	MaxAgentMemoryPinnedBytes = 2048
	// MaxAgentMemoryPinnedSlotBytes is the maximum combined content bytes per pinned memory slot.
	MaxAgentMemoryPinnedSlotBytes = 2048
	// MaxAgentMemoryTopicBytes is the maximum byte length for a single topic (unpinned) memory entry.
	MaxAgentMemoryTopicBytes = 16384
	// MaxAgentMemoryTotalPinnedBytes is the maximum combined content bytes across pinned memories per scope.
	MaxAgentMemoryTotalPinnedBytes = 8192
	// MaxAgentMemorySummaryRunes is the maximum rune count for a single-line memory summary.
	MaxAgentMemorySummaryRunes = 160
	// MaxAgentMemoriesPerScope is the maximum number of memories stored per (agent, namespace, workspace).
	MaxAgentMemoriesPerScope = 100
	// DefaultAgentMemoryIndexLimit is the maximum number of memories returned by ListAgentMemories.
	DefaultAgentMemoryIndexLimit = 200

	// AgentMemoryKindUser classifies user profile/context pinned memories.
	AgentMemoryKindUser = "user"
	// AgentMemoryKindConvention classifies repository or workspace convention memories.
	AgentMemoryKindConvention = "convention"
	// AgentMemoryKindToolNote classifies tool usage notes.
	AgentMemoryKindToolNote = "tool_note"
	// AgentMemoryKindFact classifies factual pinned or unpinned memories.
	AgentMemoryKindFact = "fact"
	// AgentMemoryKindPreference classifies user or team preference memories.
	AgentMemoryKindPreference = "preference"
	// AgentMemoryKindTopic classifies unpinned topic notes.
	AgentMemoryKindTopic = "topic"

	// AgentMemoryUpdatedByUser identifies memories written through user/API calls.
	AgentMemoryUpdatedByUser = "user"
	// AgentMemoryUpdatedByAgent identifies memories written by agent executions or tools.
	AgentMemoryUpdatedByAgent = "agent"

	maxAgentMemoriesPerUpsert = 20
)

// ErrMemoryUserManaged is returned when an agent attempts to overwrite or delete a user-managed memory entry.
var ErrMemoryUserManaged = errors.New("memory entry is user-managed")

var agentMemoryWriteKeyPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,127}$`)

// AgentMemory represents a persisted memory entry scoped to an agent, tenant namespace, and optional workspace.
type AgentMemory struct {
	ID                string    `json:"id"`
	AgentID           string    `json:"agentId"`
	Namespace         string    `json:"namespace"`
	WorkspaceName     string    `json:"workspaceName,omitempty"`
	Key               string    `json:"key"`
	Content           string    `json:"content"`
	Summary           string    `json:"summary,omitempty"`
	Kind              string    `json:"kind"`
	Pinned            bool      `json:"pinned"`
	UpdatedBy         string    `json:"updatedBy"`
	SourceTaskID      string    `json:"sourceTaskId,omitempty"`
	SourceExecutionID string    `json:"sourceExecutionId,omitempty"`
	CreatedAt         time.Time `json:"createdAt"`
	UpdatedAt         time.Time `json:"updatedAt"`
}

// AgentMemoryInput describes a memory entry to upsert.
type AgentMemoryInput struct {
	Key     string
	Content string
	Summary string
	Kind    string
	Pinned  *bool
}

// ValidateAgentMemoryKind checks that kind is one of the supported memory kinds.
func ValidateAgentMemoryKind(kind string) error {
	switch kind {
	case AgentMemoryKindUser,
		AgentMemoryKindConvention,
		AgentMemoryKindToolNote,
		AgentMemoryKindFact,
		AgentMemoryKindPreference,
		AgentMemoryKindTopic:
		return nil
	default:
		return fmt.Errorf("%w: invalid memory kind %q", ErrInvalidInput, kind)
	}
}

func validateAgentMemoryUpdatedBy(actor string) error {
	switch actor {
	case AgentMemoryUpdatedByUser, AgentMemoryUpdatedByAgent:
		return nil
	default:
		return fmt.Errorf("%w: invalid memory updatedBy %q", ErrInvalidInput, actor)
	}
}

func validateAgentMemoryKindAndPinned(kind string, pinned bool) error {
	if err := ValidateAgentMemoryKind(kind); err != nil {
		return err
	}
	if kind == AgentMemoryKindTopic && pinned {
		return fmt.Errorf("%w: topic memory cannot be pinned", ErrInvalidInput)
	}
	return nil
}

func agentMemoryPinnedSlot(kind string) string {
	switch kind {
	case AgentMemoryKindUser:
		return AgentMemoryKindUser
	case AgentMemoryKindConvention:
		return AgentMemoryKindConvention
	case AgentMemoryKindToolNote:
		return AgentMemoryKindToolNote
	default:
		return "fact_preference"
	}
}

func agentMemorySlotKinds(slot string) []string {
	switch slot {
	case AgentMemoryKindUser:
		return []string{AgentMemoryKindUser}
	case AgentMemoryKindConvention:
		return []string{AgentMemoryKindConvention}
	case AgentMemoryKindToolNote:
		return []string{AgentMemoryKindToolNote}
	default:
		return []string{AgentMemoryKindFact, AgentMemoryKindPreference}
	}
}

// ValidateAgentMemoryWriteKey enforces slug-safe keys for new memory writes.
func ValidateAgentMemoryWriteKey(key string) error {
	trimmed := strings.TrimSpace(key)
	if !agentMemoryWriteKeyPattern.MatchString(trimmed) {
		return fmt.Errorf("%w: memory key must match ^[a-z0-9][a-z0-9_-]{0,127}$", ErrInvalidInput)
	}
	return nil
}

// ValidateAgentMemoryLookupKey permits legacy keys for reads/deletes while blocking traversal and control chars.
func ValidateAgentMemoryLookupKey(key string) error {
	trimmed := strings.TrimSpace(key)
	if trimmed == "" || len(trimmed) > MaxAgentMemoryKeyBytes {
		return fmt.Errorf("%w: invalid memory key length", ErrInvalidInput)
	}
	if !utf8.ValidString(trimmed) || strings.ContainsAny(trimmed, `/\`) || strings.Contains(trimmed, "..") {
		return fmt.Errorf("%w: invalid memory key", ErrInvalidInput)
	}
	for _, r := range trimmed {
		if r < 0x20 || r == 0x7f {
			return fmt.Errorf("%w: memory key must not contain control characters", ErrInvalidInput)
		}
	}
	return nil
}

// SanitizeAgentMemorySummary collapses control chars into spaces, escapes angle brackets,
// and trims to MaxAgentMemorySummaryRunes.
func SanitizeAgentMemorySummary(raw string) string {
	var b strings.Builder
	b.Grow(len(raw))
	lastSpace := false
	for _, r := range raw {
		if r == '\n' || r == '\r' || r == '\t' || unicode.IsControl(r) {
			if !lastSpace && b.Len() > 0 {
				b.WriteByte(' ')
				lastSpace = true
			}
			continue
		}
		switch r {
		case '<':
			b.WriteString("&lt;")
		case '>':
			b.WriteString("&gt;")
		default:
			b.WriteRune(r)
		}
		lastSpace = r == ' '
	}
	out := strings.TrimSpace(b.String())
	runes := []rune(out)
	if len(runes) > MaxAgentMemorySummaryRunes {
		out = strings.TrimSpace(string(runes[:MaxAgentMemorySummaryRunes]))
	}
	return out
}

// DeriveAgentMemorySummary builds a sanitized 1-line summary from the first non-empty line of content.
func DeriveAgentMemorySummary(content string) string {
	for _, line := range strings.Split(content, "\n") {
		clean := strings.TrimLeft(strings.TrimSpace(line), "#-* ")
		if clean != "" {
			return SanitizeAgentMemorySummary(clean)
		}
	}
	return ""
}

func validateAgentMemoryContent(content string, pinned bool) (string, error) {
	trimmed := strings.TrimSpace(content)
	if trimmed == "" {
		return "", fmt.Errorf("%w: memory content is required", ErrInvalidInput)
	}
	if !utf8.ValidString(trimmed) {
		return "", fmt.Errorf("%w: memory content must be valid UTF-8", ErrInvalidInput)
	}
	maxBytes := MaxAgentMemoryTopicBytes
	if pinned {
		maxBytes = MaxAgentMemoryPinnedBytes
	}
	if len(trimmed) > maxBytes {
		return "", fmt.Errorf("%w: memory content exceeds %d bytes", ErrInvalidInput, maxBytes)
	}
	return trimmed, nil
}

// ListAgentMemories returns persisted memories for an agent within a tenant namespace.
// Pinned entries are ordered first so unpinned topic notes never evict them; ordering is
// deterministic by (pinned DESC, scope precedence, memory_key ASC).
func (p *Postgres) ListAgentMemories(ctx context.Context, agentID, namespace, workspaceName string, limit int) ([]AgentMemory, error) {
	agentID = strings.TrimSpace(agentID)
	if agentID == "" {
		return nil, nil
	}
	ns := normalizeMemoryNamespace(namespace)
	ws := strings.TrimSpace(workspaceName)
	if limit <= 0 || limit > DefaultAgentMemoryIndexLimit {
		limit = DefaultAgentMemoryIndexLimit
	}

	var query string
	var args []any
	if ws != "" {
		query = `
			SELECT id, agent_id, namespace, workspace_name, memory_key, content,
			       COALESCE(summary, ''), kind, pinned, updated_by,
			       COALESCE(source_task_id, ''), COALESCE(source_execution_id, ''),
			       created_at, updated_at
			FROM agent_memories
			WHERE agent_id = $1 AND namespace = $2 AND (workspace_name = $3 OR workspace_name = '')
			ORDER BY pinned DESC, (workspace_name <> '') DESC, memory_key ASC
			LIMIT $4`
		args = []any{agentID, ns, ws, limit}
	} else {
		query = `
			SELECT id, agent_id, namespace, workspace_name, memory_key, content,
			       COALESCE(summary, ''), kind, pinned, updated_by,
			       COALESCE(source_task_id, ''), COALESCE(source_execution_id, ''),
			       created_at, updated_at
			FROM agent_memories
			WHERE agent_id = $1 AND namespace = $2 AND workspace_name = ''
			ORDER BY pinned DESC, memory_key ASC
			LIMIT $3`
		args = []any{agentID, ns, limit}
	}

	return p.queryAgentMemories(ctx, query, args...)
}

// GetAgentMemory fetches a single memory entry for (agentID, namespace, workspaceName, key).
func (p *Postgres) GetAgentMemory(ctx context.Context, agentID, namespace, workspaceName, key string) (*AgentMemory, error) {
	agentID = strings.TrimSpace(agentID)
	if agentID == "" {
		return nil, ErrNotFound
	}
	key = strings.TrimSpace(key)
	if err := ValidateAgentMemoryLookupKey(key); err != nil {
		return nil, err
	}
	ns := normalizeMemoryNamespace(namespace)
	ws := strings.TrimSpace(workspaceName)

	var m AgentMemory
	err := p.Pool.QueryRow(ctx, `
		SELECT id, agent_id, namespace, workspace_name, memory_key, content,
		       COALESCE(summary, ''), kind, pinned, updated_by,
		       COALESCE(source_task_id, ''), COALESCE(source_execution_id, ''),
		       created_at, updated_at
		FROM agent_memories
		WHERE agent_id = $1 AND namespace = $2 AND workspace_name = $3 AND memory_key = $4`,
		agentID, ns, ws, key,
	).Scan(
		&m.ID, &m.AgentID, &m.Namespace, &m.WorkspaceName, &m.Key, &m.Content,
		&m.Summary, &m.Kind, &m.Pinned, &m.UpdatedBy, &m.SourceTaskID, &m.SourceExecutionID, &m.CreatedAt, &m.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get agent memory %q: %w", key, err)
	}
	return &m, nil
}

// UpsertAgentMemories validates and upserts unpinned proposed memories from harness results.
// Never creates pinned entries and never overwrites an existing pinned or user-managed memory.
func (p *Postgres) UpsertAgentMemories(ctx context.Context, agentID, namespace, workspaceName, taskID, execID string, memories []AgentMemoryInput) error {
	agentID = strings.TrimSpace(agentID)
	if agentID == "" || len(memories) == 0 {
		return nil
	}
	ns := normalizeMemoryNamespace(namespace)
	ws := strings.TrimSpace(workspaceName)

	count := 0
	for _, m := range memories {
		if count >= maxAgentMemoriesPerUpsert {
			break
		}
		key := strings.TrimSpace(m.Key)
		if err := ValidateAgentMemoryWriteKey(key); err != nil {
			continue
		}
		content, err := validateAgentMemoryContent(m.Content, false)
		if err != nil {
			continue
		}
		kind := strings.TrimSpace(m.Kind)
		if kind == "" {
			kind = AgentMemoryKindTopic
		}
		if err := validateAgentMemoryKindAndPinned(kind, false); err != nil {
			continue
		}
		summary := SanitizeAgentMemorySummary(m.Summary)
		if summary == "" {
			summary = DeriveAgentMemorySummary(content)
		}
		_, err = p.upsertAgentMemoryTx(ctx, agentID, ns, ws, key, content, summary, taskID, execID, kind, AgentMemoryUpdatedByAgent, false, false)
		if err != nil {
			if errors.Is(err, ErrInvalidInput) || errors.Is(err, ErrMemoryUserManaged) {
				continue
			}
			return err
		}
		count++
	}
	return nil
}

// ListAgentMemoriesForAPI returns memories for an agent in a namespace.
func (p *Postgres) ListAgentMemoriesForAPI(ctx context.Context, agentID, namespace, workspaceName string, globalOnly bool, limit int) ([]AgentMemory, error) {
	return p.ListAgentMemoriesForAPIWithKindFilter(ctx, agentID, namespace, workspaceName, globalOnly, nil, "", limit)
}

// ListAgentMemoriesForAPIWithFilter returns memories for an agent with an optional pinned filter.
func (p *Postgres) ListAgentMemoriesForAPIWithFilter(ctx context.Context, agentID, namespace, workspaceName string, globalOnly bool, pinnedFilter *bool, limit int) ([]AgentMemory, error) {
	return p.ListAgentMemoriesForAPIWithKindFilter(ctx, agentID, namespace, workspaceName, globalOnly, pinnedFilter, "", limit)
}

// ListAgentMemoriesForAPIWithKindFilter returns memories for an agent with optional pinned and kind filters.
func (p *Postgres) ListAgentMemoriesForAPIWithKindFilter(ctx context.Context, agentID, namespace, workspaceName string, globalOnly bool, pinnedFilter *bool, kindFilter string, limit int) ([]AgentMemory, error) {
	agentID = strings.TrimSpace(agentID)
	if agentID == "" {
		return nil, nil
	}
	kind := strings.TrimSpace(kindFilter)
	if kind != "" {
		if err := ValidateAgentMemoryKind(kind); err != nil {
			return nil, err
		}
	}
	ns := normalizeMemoryNamespace(namespace)
	ws := strings.TrimSpace(workspaceName)
	if limit <= 0 || limit > DefaultAgentMemoryIndexLimit {
		limit = DefaultAgentMemoryIndexLimit
	}

	var conds []string
	args := []any{agentID, ns}
	conds = append(conds, "agent_id = $1", "namespace = $2")
	switch {
	case ws != "":
		args = append(args, ws)
		conds = append(conds, fmt.Sprintf("workspace_name = $%d", len(args)))
	case globalOnly:
		conds = append(conds, "workspace_name = ''")
	}
	if pinnedFilter != nil {
		args = append(args, *pinnedFilter)
		conds = append(conds, fmt.Sprintf("pinned = $%d", len(args)))
	}
	if kind != "" {
		args = append(args, kind)
		conds = append(conds, fmt.Sprintf("kind = $%d", len(args)))
	}
	args = append(args, limit)
	query := fmt.Sprintf(`
		SELECT id, agent_id, namespace, workspace_name, memory_key, content,
		       COALESCE(summary, ''), kind, pinned, updated_by,
		       COALESCE(source_task_id, ''), COALESCE(source_execution_id, ''),
		       created_at, updated_at
		FROM agent_memories
		WHERE %s
		ORDER BY pinned DESC, workspace_name ASC, memory_key ASC
		LIMIT $%d`, strings.Join(conds, " AND "), len(args))

	return p.queryAgentMemories(ctx, query, args...)
}

// ListAgentMemoriesForScopeWithFilter returns memories for an agent in a namespace
// scoped to global entries and optionally a single workspace (workspace_name = ” OR workspace_name = $ws).
func (p *Postgres) ListAgentMemoriesForScopeWithFilter(ctx context.Context, agentID, namespace, workspaceName string, pinnedFilter *bool, limit int) ([]AgentMemory, error) {
	return p.ListAgentMemoriesForScopeWithKindFilter(ctx, agentID, namespace, workspaceName, pinnedFilter, "", limit)
}

// ListAgentMemoriesForScopeWithKindFilter returns memories for an agent in a namespace
// scoped to global entries and optionally a single workspace, with optional pinned and kind filters.
func (p *Postgres) ListAgentMemoriesForScopeWithKindFilter(ctx context.Context, agentID, namespace, workspaceName string, pinnedFilter *bool, kindFilter string, limit int) ([]AgentMemory, error) {
	agentID = strings.TrimSpace(agentID)
	if agentID == "" {
		return nil, nil
	}
	kind := strings.TrimSpace(kindFilter)
	if kind != "" {
		if err := ValidateAgentMemoryKind(kind); err != nil {
			return nil, err
		}
	}
	ns := normalizeMemoryNamespace(namespace)
	ws := strings.TrimSpace(workspaceName)
	if limit <= 0 || limit > DefaultAgentMemoryIndexLimit {
		limit = DefaultAgentMemoryIndexLimit
	}

	var conds []string
	args := []any{agentID, ns}
	conds = append(conds, "agent_id = $1", "namespace = $2")
	if ws != "" {
		args = append(args, ws)
		conds = append(conds, fmt.Sprintf("(workspace_name = '' OR workspace_name = $%d)", len(args)))
	} else {
		conds = append(conds, "workspace_name = ''")
	}
	if pinnedFilter != nil {
		args = append(args, *pinnedFilter)
		conds = append(conds, fmt.Sprintf("pinned = $%d", len(args)))
	}
	if kind != "" {
		args = append(args, kind)
		conds = append(conds, fmt.Sprintf("kind = $%d", len(args)))
	}
	args = append(args, limit)
	query := fmt.Sprintf(`
		SELECT id, agent_id, namespace, workspace_name, memory_key, content,
		       COALESCE(summary, ''), kind, pinned, updated_by,
		       COALESCE(source_task_id, ''), COALESCE(source_execution_id, ''),
		       created_at, updated_at
		FROM agent_memories
		WHERE %s
		ORDER BY pinned DESC, workspace_name ASC, memory_key ASC
		LIMIT $%d`, strings.Join(conds, " AND "), len(args))

	return p.queryAgentMemories(ctx, query, args...)
}

func agentMemoryLockKey(agentID, ns, ws string) string {
	return fmt.Sprintf("%d:%s|%d:%s|%d:%s", len(agentID), agentID, len(ns), ns, len(ws), ws)
}

// PutAgentMemory validates and upserts a single memory entry for an agent in a namespace.
// Keeps existing REST behavior defaulting to pinned=true, kind=fact, updatedBy=user.
func (p *Postgres) PutAgentMemory(ctx context.Context, agentID, namespace, workspaceName, key, content string) (*AgentMemory, error) {
	return p.PutAgentMemoryWithKindAndActor(ctx, agentID, namespace, workspaceName, key, content, "", "", "", AgentMemoryKindFact, AgentMemoryUpdatedByUser, true)
}

// PutAgentMemoryWithMeta validates and upserts a single memory entry with explicit summary,
// pinned flag, and optional source task/execution metadata under a scope-level advisory lock.
func (p *Postgres) PutAgentMemoryWithMeta(
	ctx context.Context,
	agentID, namespace, workspaceName, key, content, summary, sourceTaskID, sourceExecID string,
	pinned bool,
) (*AgentMemory, error) {
	kind := AgentMemoryKindTopic
	if pinned {
		kind = AgentMemoryKindFact
	}
	updatedBy := AgentMemoryUpdatedByUser
	if strings.TrimSpace(sourceTaskID) != "" || strings.TrimSpace(sourceExecID) != "" {
		updatedBy = AgentMemoryUpdatedByAgent
	}
	return p.PutAgentMemoryWithKindAndActor(ctx, agentID, namespace, workspaceName, key, content, summary, sourceTaskID, sourceExecID, kind, updatedBy, pinned)
}

// PutAgentMemoryWithKindAndActor validates and upserts a single memory entry with explicit kind,
// actor (updatedBy), summary, pinned flag, and optional source task/execution metadata.
func (p *Postgres) PutAgentMemoryWithKindAndActor(
	ctx context.Context,
	agentID, namespace, workspaceName, key, content, summary, sourceTaskID, sourceExecID, kind, updatedBy string,
	pinned bool,
) (*AgentMemory, error) {
	agentID = strings.TrimSpace(agentID)
	if agentID == "" {
		return nil, fmt.Errorf("%w: agentId is required", ErrInvalidInput)
	}
	key = strings.TrimSpace(key)
	if err := ValidateAgentMemoryWriteKey(key); err != nil {
		return nil, err
	}
	cleanKind := strings.TrimSpace(kind)
	if cleanKind == "" {
		if pinned {
			cleanKind = AgentMemoryKindFact
		} else {
			cleanKind = AgentMemoryKindTopic
		}
	}
	if err := validateAgentMemoryKindAndPinned(cleanKind, pinned); err != nil {
		return nil, err
	}
	cleanActor := strings.TrimSpace(updatedBy)
	if err := validateAgentMemoryUpdatedBy(cleanActor); err != nil {
		return nil, err
	}
	cleanContent, err := validateAgentMemoryContent(content, pinned)
	if err != nil {
		return nil, err
	}
	cleanSummary := SanitizeAgentMemorySummary(summary)
	if cleanSummary == "" {
		cleanSummary = DeriveAgentMemorySummary(cleanContent)
	}
	ns := normalizeMemoryNamespace(namespace)
	ws := strings.TrimSpace(workspaceName)
	return p.upsertAgentMemoryTx(ctx, agentID, ns, ws, key, cleanContent, cleanSummary, sourceTaskID, sourceExecID, cleanKind, cleanActor, pinned, true)
}

func (p *Postgres) upsertAgentMemoryTx(
	ctx context.Context,
	agentID, ns, ws, key, content, summary, taskID, execID, kind, callerUpdatedBy string,
	pinned, allowOverwritePinned bool,
) (*AgentMemory, error) {
	if err := validateAgentMemoryKindAndPinned(kind, pinned); err != nil {
		return nil, err
	}
	if err := validateAgentMemoryUpdatedBy(callerUpdatedBy); err != nil {
		return nil, err
	}

	tx, err := p.Pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin agent memory tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	lockKey := agentMemoryLockKey(agentID, ns, ws)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, lockKey); err != nil {
		return nil, fmt.Errorf("lock agent memory scope: %w", err)
	}

	slotKinds := agentMemorySlotKinds(agentMemoryPinnedSlot(kind))
	var (
		totalCount        int
		pinnedBytes       int
		slotPinnedBytes   int
		exists            bool
		existingPinned    bool
		existingUpdatedBy string
	)
	if err := tx.QueryRow(ctx, `
		SELECT
			COUNT(*) FILTER (WHERE memory_key <> $4),
			COALESCE(SUM(octet_length(content)) FILTER (WHERE pinned = true AND memory_key <> $4), 0),
			COALESCE(SUM(octet_length(content)) FILTER (WHERE pinned = true AND memory_key <> $4 AND kind = ANY($5)), 0),
			COALESCE(BOOL_OR(memory_key = $4), false),
			COALESCE(BOOL_OR(pinned) FILTER (WHERE memory_key = $4), false),
			COALESCE(MAX(updated_by) FILTER (WHERE memory_key = $4), '')
		FROM agent_memories
		WHERE agent_id = $1 AND namespace = $2 AND workspace_name = $3`,
		agentID, ns, ws, key, slotKinds,
	).Scan(&totalCount, &pinnedBytes, &slotPinnedBytes, &exists, &existingPinned, &existingUpdatedBy); err != nil {
		return nil, fmt.Errorf("check agent memory limits: %w", err)
	}
	if exists && callerUpdatedBy == AgentMemoryUpdatedByAgent && existingUpdatedBy == AgentMemoryUpdatedByUser {
		return nil, fmt.Errorf("%w: refusing to overwrite user-managed memory %q", ErrMemoryUserManaged, key)
	}
	if exists && existingPinned && !allowOverwritePinned {
		return nil, fmt.Errorf("%w: refusing to overwrite pinned memory %q", ErrInvalidInput, key)
	}
	if totalCount >= MaxAgentMemoriesPerScope {
		return nil, fmt.Errorf("%w: memory limit exceeded (%d per scope)", ErrInvalidInput, MaxAgentMemoriesPerScope)
	}
	if pinned && slotPinnedBytes+len(content) > MaxAgentMemoryPinnedSlotBytes {
		return nil, fmt.Errorf("%w: pinned memory slot budget exceeded (%d bytes max for slot %s)", ErrInvalidInput, MaxAgentMemoryPinnedSlotBytes, agentMemoryPinnedSlot(kind))
	}
	if pinned && pinnedBytes+len(content) > MaxAgentMemoryTotalPinnedBytes {
		return nil, fmt.Errorf("%w: pinned memory budget exceeded (%d bytes max per scope)", ErrInvalidInput, MaxAgentMemoryTotalPinnedBytes)
	}

	id := newMemoryID()
	var m AgentMemory
	err = tx.QueryRow(ctx, `
		INSERT INTO agent_memories (
			id, agent_id, namespace, workspace_name, memory_key, content,
			summary, kind, pinned, updated_by, source_task_id, source_execution_id
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, NULLIF($11, ''), NULLIF($12, ''))
		ON CONFLICT (agent_id, namespace, workspace_name, memory_key) DO UPDATE SET
			content = EXCLUDED.content,
			summary = EXCLUDED.summary,
			kind = EXCLUDED.kind,
			pinned = EXCLUDED.pinned,
			updated_by = EXCLUDED.updated_by,
			source_task_id = EXCLUDED.source_task_id,
			source_execution_id = EXCLUDED.source_execution_id,
			updated_at = now()
		RETURNING id, agent_id, namespace, workspace_name, memory_key, content,
		          COALESCE(summary, ''), kind, pinned, updated_by,
		          COALESCE(source_task_id, ''), COALESCE(source_execution_id, ''),
		          created_at, updated_at`,
		id, agentID, ns, ws, key, content, summary, kind, pinned, callerUpdatedBy, taskID, execID,
	).Scan(
		&m.ID, &m.AgentID, &m.Namespace, &m.WorkspaceName, &m.Key, &m.Content,
		&m.Summary, &m.Kind, &m.Pinned, &m.UpdatedBy, &m.SourceTaskID, &m.SourceExecutionID, &m.CreatedAt, &m.UpdatedAt,
	)
	if err != nil {
		return nil, fmt.Errorf("put agent memory %q: %w", key, err)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit agent memory tx: %w", err)
	}
	return &m, nil
}

// DeleteAgentMemory removes a single memory entry for an agent in a namespace as a user actor.
func (p *Postgres) DeleteAgentMemory(ctx context.Context, agentID, namespace, workspaceName, key string) error {
	return p.DeleteAgentMemoryByActor(ctx, agentID, namespace, workspaceName, key, AgentMemoryUpdatedByUser)
}

// DeleteAgentMemoryByActor removes a single memory entry enforcing ErrMemoryUserManaged when
// callerUpdatedBy is "agent" and the existing row is user-managed.
func (p *Postgres) DeleteAgentMemoryByActor(ctx context.Context, agentID, namespace, workspaceName, key, callerUpdatedBy string) error {
	agentID = strings.TrimSpace(agentID)
	ns := normalizeMemoryNamespace(namespace)
	ws := strings.TrimSpace(workspaceName)
	key = strings.TrimSpace(key)
	actor := strings.TrimSpace(callerUpdatedBy)
	if err := validateAgentMemoryUpdatedBy(actor); err != nil {
		return err
	}
	if agentID == "" || key == "" {
		return ErrNotFound
	}
	if err := ValidateAgentMemoryLookupKey(key); err != nil {
		return err
	}

	if actor == AgentMemoryUpdatedByUser {
		tag, err := p.Pool.Exec(ctx, `
			DELETE FROM agent_memories
			WHERE agent_id = $1 AND namespace = $2 AND workspace_name = $3 AND memory_key = $4`,
			agentID, ns, ws, key,
		)
		if err != nil {
			return fmt.Errorf("delete agent memory: %w", err)
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		return nil
	}

	tx, err := p.Pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin delete agent memory tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var existingUpdatedBy string
	err = tx.QueryRow(ctx, `
		SELECT updated_by
		FROM agent_memories
		WHERE agent_id = $1 AND namespace = $2 AND workspace_name = $3 AND memory_key = $4
		FOR UPDATE`,
		agentID, ns, ws, key,
	).Scan(&existingUpdatedBy)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("lock agent memory for delete: %w", err)
	}
	if existingUpdatedBy == AgentMemoryUpdatedByUser {
		return fmt.Errorf("%w: refusing to delete user-managed memory %q", ErrMemoryUserManaged, key)
	}

	if _, err := tx.Exec(ctx, `
		DELETE FROM agent_memories
		WHERE agent_id = $1 AND namespace = $2 AND workspace_name = $3 AND memory_key = $4`,
		agentID, ns, ws, key,
	); err != nil {
		return fmt.Errorf("delete agent memory: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit delete agent memory tx: %w", err)
	}
	return nil
}

func (p *Postgres) queryAgentMemories(ctx context.Context, query string, args ...any) ([]AgentMemory, error) {
	rows, err := p.Pool.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list agent memories: %w", err)
	}
	defer rows.Close()

	var out []AgentMemory
	for rows.Next() {
		var m AgentMemory
		if err := rows.Scan(
			&m.ID, &m.AgentID, &m.Namespace, &m.WorkspaceName, &m.Key, &m.Content,
			&m.Summary, &m.Kind, &m.Pinned, &m.UpdatedBy, &m.SourceTaskID, &m.SourceExecutionID, &m.CreatedAt, &m.UpdatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan agent memory: %w", err)
		}
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate agent memories: %w", err)
	}
	return out, nil
}

func normalizeMemoryNamespace(ns string) string {
	trimmed := strings.TrimSpace(ns)
	if trimmed == "" {
		return "default"
	}
	return trimmed
}

func truncateUTF8Bytes(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

func newMemoryID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return "mem-" + hex.EncodeToString(b[:])
}
