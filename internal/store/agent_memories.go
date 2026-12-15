package store

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	maxAgentMemoryKeyBytes     = 128
	maxAgentMemoryContentBytes = 4096
	maxAgentMemoriesPerUpsert  = 20
	defaultAgentMemoryLimit    = 50
)

// AgentMemory represents a persisted memory entry scoped to an agent, tenant namespace, and optional workspace.
type AgentMemory struct {
	ID                string    `json:"id"`
	AgentID           string    `json:"agentId"`
	Namespace         string    `json:"namespace"`
	WorkspaceName     string    `json:"workspaceName,omitempty"`
	Key               string    `json:"key"`
	Content           string    `json:"content"`
	SourceTaskID      string    `json:"sourceTaskId,omitempty"`
	SourceExecutionID string    `json:"sourceExecutionId,omitempty"`
	CreatedAt         time.Time `json:"createdAt"`
	UpdatedAt         time.Time `json:"updatedAt"`
}

// AgentMemoryInput describes a memory entry to upsert.
type AgentMemoryInput struct {
	Key     string
	Content string
}

// ListAgentMemories returns persisted memories for an agent within a tenant namespace.
// When workspaceName is set, both namespace-global (workspace_name = ”) and workspace-scoped memories are returned.
func (p *Postgres) ListAgentMemories(ctx context.Context, agentID, namespace, workspaceName string, limit int) ([]AgentMemory, error) {
	agentID = strings.TrimSpace(agentID)
	if agentID == "" {
		return nil, nil
	}
	ns := normalizeMemoryNamespace(namespace)
	ws := strings.TrimSpace(workspaceName)
	if limit <= 0 || limit > defaultAgentMemoryLimit {
		limit = defaultAgentMemoryLimit
	}

	var query string
	var args []any
	if ws != "" {
		query = `
			SELECT id, agent_id, namespace, workspace_name, memory_key, content,
			       COALESCE(source_task_id, ''), COALESCE(source_execution_id, ''),
			       created_at, updated_at
			FROM agent_memories
			WHERE agent_id = $1 AND namespace = $2 AND (workspace_name = $3 OR workspace_name = '')
			ORDER BY updated_at DESC, memory_key ASC
			LIMIT $4`
		args = []any{agentID, ns, ws, limit}
	} else {
		query = `
			SELECT id, agent_id, namespace, workspace_name, memory_key, content,
			       COALESCE(source_task_id, ''), COALESCE(source_execution_id, ''),
			       created_at, updated_at
			FROM agent_memories
			WHERE agent_id = $1 AND namespace = $2 AND workspace_name = ''
			ORDER BY updated_at DESC, memory_key ASC
			LIMIT $3`
		args = []any{agentID, ns, limit}
	}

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
			&m.SourceTaskID, &m.SourceExecutionID, &m.CreatedAt, &m.UpdatedAt,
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

// UpsertAgentMemories validates and upserts proposed memories for an agent, tenant namespace, and optional workspace.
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
		key := truncateUTF8Bytes(strings.TrimSpace(m.Key), maxAgentMemoryKeyBytes)
		content := truncateUTF8Bytes(strings.TrimSpace(m.Content), maxAgentMemoryContentBytes)
		if key == "" || content == "" {
			continue
		}

		id := newMemoryID()
		_, err := p.Pool.Exec(ctx, `
			INSERT INTO agent_memories (id, agent_id, namespace, workspace_name, memory_key, content, source_task_id, source_execution_id)
			VALUES ($1, $2, $3, $4, $5, $6, NULLIF($7, ''), NULLIF($8, ''))
			ON CONFLICT (agent_id, namespace, workspace_name, memory_key) DO UPDATE SET
				content = EXCLUDED.content,
				source_task_id = EXCLUDED.source_task_id,
				source_execution_id = EXCLUDED.source_execution_id,
				updated_at = now()`,
			id, agentID, ns, ws, key, content, taskID, execID,
		)
		if err != nil {
			return fmt.Errorf("upsert agent memory %q: %w", key, err)
		}
		count++
	}
	return nil
}

// ListAgentMemoriesForAPI returns memories for an agent in a namespace.
// If workspaceName is non-empty, only that workspace's memories are returned; if empty and globalOnly is false, all memories in the namespace are returned.
func (p *Postgres) ListAgentMemoriesForAPI(ctx context.Context, agentID, namespace, workspaceName string, globalOnly bool, limit int) ([]AgentMemory, error) {
	agentID = strings.TrimSpace(agentID)
	if agentID == "" {
		return nil, nil
	}
	ns := normalizeMemoryNamespace(namespace)
	ws := strings.TrimSpace(workspaceName)
	if limit <= 0 || limit > 200 {
		limit = 200
	}

	var query string
	var args []any
	switch {
	case ws != "":
		query = `
			SELECT id, agent_id, namespace, workspace_name, memory_key, content,
			       COALESCE(source_task_id, ''), COALESCE(source_execution_id, ''),
			       created_at, updated_at
			FROM agent_memories
			WHERE agent_id = $1 AND namespace = $2 AND workspace_name = $3
			ORDER BY updated_at DESC, memory_key ASC
			LIMIT $4`
		args = []any{agentID, ns, ws, limit}
	case globalOnly:
		query = `
			SELECT id, agent_id, namespace, workspace_name, memory_key, content,
			       COALESCE(source_task_id, ''), COALESCE(source_execution_id, ''),
			       created_at, updated_at
			FROM agent_memories
			WHERE agent_id = $1 AND namespace = $2 AND workspace_name = ''
			ORDER BY updated_at DESC, memory_key ASC
			LIMIT $3`
		args = []any{agentID, ns, limit}
	default:
		query = `
			SELECT id, agent_id, namespace, workspace_name, memory_key, content,
			       COALESCE(source_task_id, ''), COALESCE(source_execution_id, ''),
			       created_at, updated_at
			FROM agent_memories
			WHERE agent_id = $1 AND namespace = $2
			ORDER BY workspace_name ASC, updated_at DESC, memory_key ASC
			LIMIT $3`
		args = []any{agentID, ns, limit}
	}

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
			&m.SourceTaskID, &m.SourceExecutionID, &m.CreatedAt, &m.UpdatedAt,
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

// PutAgentMemory validates and upserts a single memory entry for an agent in a namespace.
func (p *Postgres) PutAgentMemory(ctx context.Context, agentID, namespace, workspaceName, key, content string) (*AgentMemory, error) {
	agentID = strings.TrimSpace(agentID)
	ns := normalizeMemoryNamespace(namespace)
	ws := strings.TrimSpace(workspaceName)
	key = strings.TrimSpace(key)
	content = strings.TrimSpace(content)
	if agentID == "" || key == "" || content == "" {
		return nil, fmt.Errorf("agentId, key, and content are required")
	}
	if len(key) > maxAgentMemoryKeyBytes || strings.Contains(key, "/") || strings.Contains(key, "..") {
		return nil, fmt.Errorf("invalid memory key (max %d bytes, no '/' or '..')", maxAgentMemoryKeyBytes)
	}
	if len(content) > maxAgentMemoryContentBytes {
		return nil, fmt.Errorf("memory content exceeds %d bytes", maxAgentMemoryContentBytes)
	}

	id := newMemoryID()
	var m AgentMemory
	err := p.Pool.QueryRow(ctx, `
		INSERT INTO agent_memories (id, agent_id, namespace, workspace_name, memory_key, content)
		VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (agent_id, namespace, workspace_name, memory_key) DO UPDATE SET
			content = EXCLUDED.content,
			source_task_id = NULL,
			source_execution_id = NULL,
			updated_at = now()
		RETURNING id, agent_id, namespace, workspace_name, memory_key, content,
		          COALESCE(source_task_id, ''), COALESCE(source_execution_id, ''),
		          created_at, updated_at`,
		id, agentID, ns, ws, key, content,
	).Scan(
		&m.ID, &m.AgentID, &m.Namespace, &m.WorkspaceName, &m.Key, &m.Content,
		&m.SourceTaskID, &m.SourceExecutionID, &m.CreatedAt, &m.UpdatedAt,
	)
	if err != nil {
		return nil, fmt.Errorf("put agent memory %q: %w", key, err)
	}
	return &m, nil
}

// DeleteAgentMemory removes a single memory entry for an agent in a namespace.
func (p *Postgres) DeleteAgentMemory(ctx context.Context, agentID, namespace, workspaceName, key string) error {
	agentID = strings.TrimSpace(agentID)
	ns := normalizeMemoryNamespace(namespace)
	ws := strings.TrimSpace(workspaceName)
	key = strings.TrimSpace(key)
	if agentID == "" || key == "" {
		return ErrNotFound
	}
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
