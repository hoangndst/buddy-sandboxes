package connectors

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// ReplaceDiscoveredTools atomically replaces the cached discovered tool catalog for a connector
// and updates connectors.tools_count and connectors.tools_discovered_at in a single transaction.
// Only unfiltered discovery output should be passed here.
func (s *Store) ReplaceDiscoveredTools(ctx context.Context, namespace, connectorID string, tools []DiscoveredTool) error {
	ns := strings.TrimSpace(namespace)
	connID := strings.TrimSpace(connectorID)
	if ns == "" || connID == "" {
		return fmt.Errorf("%w: namespace and connectorID are required", ErrInvalidInput)
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin replace discovered tools tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// Verify connector belongs to namespace and lock its row.
	var exists string
	if err := tx.QueryRow(ctx, `
		SELECT id FROM connectors WHERE namespace=$1 AND id=$2 FOR UPDATE
	`, ns, connID).Scan(&exists); err != nil {
		if err == pgx.ErrNoRows {
			return ErrNotFound
		}
		return fmt.Errorf("lock connector for discovered tools: %w", err)
	}

	if _, err := tx.Exec(ctx, `
		DELETE FROM connector_discovered_tools WHERE namespace=$1 AND connector_id=$2
	`, ns, connID); err != nil {
		return fmt.Errorf("delete stale discovered tools: %w", err)
	}

	seen := make(map[string]struct{}, len(tools))
	count := 0
	now := time.Now().UTC()
	for _, t := range tools {
		name := strings.TrimSpace(t.Name)
		if name == "" {
			continue
		}
		if _, dup := seen[name]; dup {
			continue
		}
		seen[name] = struct{}{}

		var schemaJSON []byte
		if len(t.InputSchema) > 0 {
			encoded, err := json.Marshal(t.InputSchema)
			if err != nil {
				return fmt.Errorf("marshal inputSchema for tool %q: %w", name, err)
			}
			schemaJSON = encoded
		}
		var annJSON []byte
		if t.Annotations != nil {
			encoded, err := json.Marshal(t.Annotations)
			if err != nil {
				return fmt.Errorf("marshal annotations for tool %q: %w", name, err)
			}
			annJSON = encoded
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO connector_discovered_tools (
				connector_id, namespace, tool_name, description, input_schema, annotations, schema_digest, discovered_at
			) VALUES ($1,$2,$3,$4,$5,$6,$7,$8)
		`, connID, ns, name, t.Description, nullableJSON(schemaJSON), nullableJSON(annJSON), t.SchemaDigest, now); err != nil {
			return fmt.Errorf("insert discovered tool %q: %w", name, err)
		}
		count++
	}

	if _, err := tx.Exec(ctx, `
		UPDATE connectors
		SET tools_count=$3, tools_discovered_at=$4, updated_at=now()
		WHERE namespace=$1 AND id=$2
	`, ns, connID, count, now); err != nil {
		return fmt.Errorf("update connector discovered tool summary: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit replace discovered tools tx: %w", err)
	}
	return nil
}

// ListDiscoveredToolsForConnectors returns cached discovered tools for the given connectors
// within a namespace.
func (s *Store) ListDiscoveredToolsForConnectors(ctx context.Context, namespace string, connectorIDs []string) ([]StoredDiscoveredTool, error) {
	ns := strings.TrimSpace(namespace)
	if ns == "" || len(connectorIDs) == 0 {
		return []StoredDiscoveredTool{}, nil
	}

	rows, err := s.pool.Query(ctx, `
		SELECT connector_id, namespace, tool_name, description, input_schema, annotations, schema_digest, discovered_at
		FROM connector_discovered_tools
		WHERE namespace=$1 AND connector_id = ANY($2)
		ORDER BY connector_id ASC, tool_name ASC
	`, ns, connectorIDs)
	if err != nil {
		return nil, fmt.Errorf("list discovered tools: %w", err)
	}
	defer rows.Close()

	var out []StoredDiscoveredTool
	for rows.Next() {
		var tool StoredDiscoveredTool
		var rawSchema []byte
		var rawAnn []byte
		if err := rows.Scan(
			&tool.ConnectorID,
			&tool.Namespace,
			&tool.Name,
			&tool.Description,
			&rawSchema,
			&rawAnn,
			&tool.SchemaDigest,
			&tool.DiscoveredAt,
		); err != nil {
			return nil, fmt.Errorf("scan discovered tool: %w", err)
		}
		if len(rawSchema) > 0 {
			var schema map[string]any
			if err := json.Unmarshal(rawSchema, &schema); err == nil {
				tool.InputSchema = schema
			}
		}
		if len(rawAnn) > 0 {
			var ann DiscoveredToolAnnotations
			if err := json.Unmarshal(rawAnn, &ann); err == nil {
				tool.Annotations = &ann
			}
		}
		out = append(out, tool)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list discovered tools: %w", err)
	}
	if out == nil {
		out = []StoredDiscoveredTool{}
	}
	return out, nil
}

func nullableJSON(b []byte) any {
	if len(b) == 0 {
		return nil
	}
	return b
}
