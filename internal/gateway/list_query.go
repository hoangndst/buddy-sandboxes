package gateway

import (
	"fmt"
	"strconv"
	"strings"
)

const maxListSearchLen = 128

var validTaskStatusFilters = map[string]bool{
	"pending":               true,
	"running":               true,
	"waiting_for_input":     true,
	"verifying":             true,
	"succeeded":             true,
	"failed":                true,
	"cancelled":             true,
	"TestTamperingDetected": true,
	"BudgetExceeded":        true,
}

func parseSearchQuery(raw string) (string, error) {
	q := strings.TrimSpace(raw)
	if len(q) > maxListSearchLen {
		return "", fmt.Errorf("q must be at most %d characters", maxListSearchLen)
	}
	return q, nil
}

func parseTaskStatusFilter(raw string) (string, error) {
	status := strings.TrimSpace(raw)
	if status == "" {
		return "", nil
	}
	if !validTaskStatusFilters[status] {
		return "", fmt.Errorf("invalid status filter %q", status)
	}
	return status, nil
}

func parseAgentStatusFilter(raw string) (*bool, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "all":
		return nil, nil
	case "enabled":
		v := true
		return &v, nil
	case "disabled":
		v := false
		return &v, nil
	default:
		return nil, fmt.Errorf("status must be enabled, disabled, or all")
	}
}

func parseIncludeTotal(raw string) (bool, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return false, nil
	}
	v, err := strconv.ParseBool(trimmed)
	if err != nil {
		return false, fmt.Errorf("includeTotal must be a boolean")
	}
	return v, nil
}
