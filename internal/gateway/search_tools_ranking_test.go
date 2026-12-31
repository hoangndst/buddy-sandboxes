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
	items, allNames, total, truncated, toolNamesTruncated := rankAndFormatSearchTools(
		searchToolsArgs{slug: "gmail", limit: searchToolsBrowseLimit},
		byConnID, candidates,
	)
	if total != len(names) || truncated || toolNamesTruncated || len(items) != len(names) || len(allNames) != 0 {
		t.Fatalf("browse = (items:%d allNames:%d total:%d truncated:%v toolNamesTruncated:%v), want all %d", len(items), len(allNames), total, truncated, toolNamesTruncated, len(names))
	}

	// Query "thread" must rank search_threads and get_thread ahead of apply_sensitive_thread_label/trash_thread.
	items, allNames, total, truncated, toolNamesTruncated = rankAndFormatSearchTools(
		searchToolsArgs{slug: "gmail", query: "thread", limit: searchToolsDefaultLimit, includeSchema: true},
		byConnID, candidates,
	)
	if len(items) < 2 {
		t.Fatalf("expected >=2 thread matches, got %d", len(items))
	}
	if items[0].Name != "get_thread" || items[1].Name != "search_threads" {
		t.Fatalf("top 2 for 'thread' = [%s, %s], want [get_thread, search_threads]", items[0].Name, items[1].Name)
	}
	if !truncated || toolNamesTruncated || len(allNames) != total {
		t.Fatalf("expected truncated=true, toolNamesTruncated=false and full toolNames (got %d vs total %d)", len(allNames), total)
	}
	// Both single- and cross-connector searches must return structured {slug, name}
	// entries matching call_tool's separate slug and bare tool arguments.
	for _, ref := range allNames {
		if ref.Slug != "gmail" || ref.Name == "" {
			t.Fatalf("unexpected toolNames entry: %+v", ref)
		}
		if ref.Name == "gmail:search_threads" {
			t.Fatalf("expected bare tool name in toolNames, got %+v", ref)
		}
	}
	_, crossNames, _, _, _ := rankAndFormatSearchTools(
		searchToolsArgs{query: "thread", limit: searchToolsDefaultLimit, includeSchema: true},
		byConnID, candidates,
	)
	if len(crossNames) != total || crossNames[0].Slug != "gmail" || crossNames[0].Name != "get_thread" {
		t.Fatalf("unexpected cross-connector toolNames: %+v", crossNames[:min(2, len(crossNames))])
	}
}

func TestRankAndFormatSearchToolsCapsToolNamesBytes(t *testing.T) {
	connID := "conn-big"
	rules := []connectors.ToolRule{{Name: "*", Effect: "allow"}}
	byConnID := map[string]effectiveMCPBinding{
		connID: {
			connector: connectors.Connector{ID: connID, Slug: "big-connector", AllowedTools: rules},
			binding:   connectors.Binding{AllowedTools: rules},
		},
	}
	const count = 800
	candidates := make([]connectors.StoredDiscoveredTool, count)
	for i := 0; i < count; i++ {
		candidates[i] = connectors.StoredDiscoveredTool{
			ConnectorID: connID,
			Name:        "very_long_enterprise_connector_tool_name_" + string(rune('a'+(i%26))) + "_" + string(rune('0'+(i/26)%10)) + "_" + string(rune('0'+(i/260)%10)) + "_action",
			Description: "Tool description",
		}
	}
	_, allNames, total, truncated, toolNamesTruncated := rankAndFormatSearchTools(
		searchToolsArgs{slug: "big-connector", query: "tool", limit: searchToolsDefaultLimit, includeSchema: true},
		byConnID, candidates,
	)
	if total != count || !truncated || !toolNamesTruncated || len(allNames) >= count {
		t.Fatalf("expected byte cap to truncate toolNames (got %d/%d truncated=%v toolNamesTruncated=%v)", len(allNames), total, truncated, toolNamesTruncated)
	}
}
