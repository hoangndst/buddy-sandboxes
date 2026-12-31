package gateway

import (
	"testing"

	"github.com/hoangndst/buddy-sandboxes/internal/connectors"
)

func TestRankAndFormatSearchToolsGmailRankingAndCompleteness(t *testing.T) {
	connID := "conn-gmail"
	allowAll := func(names ...string) []connectors.ToolRule {
		rules := make([]connectors.ToolRule, len(names))
		for i, n := range names {
			rules[i] = connectors.ToolRule{Name: n, Effect: "allow"}
		}
		return rules
	}
	names := []string{
		"apply_sensitive_message_label", "apply_sensitive_thread_label",
		"create_draft", "create_filter", "create_label",
		"forward", "get_draft", "get_message", "get_thread",
		"label_message", "label_thread",
		"list_drafts", "list_filters", "list_labels",
		"mark_message_spam", "mark_thread_spam", "reply",
		"search_threads", "send_message",
		"trash_message", "trash_thread",
		"unlabel_message", "unlabel_thread",
		"unmark_message_spam", "unmark_thread_spam",
		"untrash_message", "untrash_thread",
		"update_draft", "update_label", "update_message_labels",
	}
	rules := allowAll(names...)
	byConnID := map[string]effectiveMCPBinding{
		connID: {
			connector: connectors.Connector{ID: connID, Slug: "gmail", AllowedTools: rules},
			binding:   connectors.Binding{AllowedTools: rules},
		},
	}
	candidates := make([]connectors.StoredDiscoveredTool, len(names))
	for i, n := range names {
		desc := "Gmail tool " + n
		if n == "search_threads" {
			desc = "Searches and lists email threads in Gmail with search query and pagination"
		}
		candidates[i] = connectors.StoredDiscoveredTool{
			ConnectorID: connID,
			Name:        n,
			Description: desc,
		}
	}

	// Browse (empty query) must return all 30 tools, not silently cut off at 15.
	items, allNames, total, truncated := rankAndFormatSearchTools(
		searchToolsArgs{slug: "gmail", limit: searchToolsBrowseLimit},
		byConnID, candidates,
	)
	if total != len(names) || truncated || len(items) != len(names) || len(allNames) != len(names) {
		t.Fatalf("browse = (items:%d allNames:%d total:%d truncated:%v), want all %d", len(items), len(allNames), total, truncated, len(names))
	}

	// Query "thread" must rank search_threads and get_thread ahead of apply_sensitive_thread_label/trash_thread.
	items, allNames, total, truncated = rankAndFormatSearchTools(
		searchToolsArgs{slug: "gmail", query: "thread", limit: searchToolsDefaultLimit, includeSchema: true},
		byConnID, candidates,
	)
	if len(items) < 2 {
		t.Fatalf("expected >=2 thread matches, got %d", len(items))
	}
	if items[0].Name != "get_thread" || items[1].Name != "search_threads" {
		t.Fatalf("top 2 for 'thread' = [%s, %s], want [get_thread, search_threads]", items[0].Name, items[1].Name)
	}
	if !truncated || len(allNames) != total {
		t.Fatalf("expected truncated=true and full toolNames (got %d vs total %d)", len(allNames), total)
	}
	// Single-connector searches must return bare tool names (without "slug:")
	// so agents can pass them directly to call_tool.
	for _, n := range allNames {
		if n == "gmail:search_threads" {
			t.Fatalf("expected bare tool name in toolNames for single-connector search, got %q", n)
		}
	}
}
