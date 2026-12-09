package notify

import "strings"

// Rule selects which messages go to a channel: event type × environment ×
// minimum severity. Empty lists match everything.
type Rule struct {
	// Events are event names or patterns: "*" matches all, "stack.*"
	// matches every event below "stack." (e.g. "stack.deploy.failed").
	Events []string `json:"events,omitempty"`
	// Environments are environment IDs. A message without environment
	// (envID 0) only matches rules without an environment list.
	Environments []int64 `json:"environments,omitempty"`
	// MinSeverity is the lowest severity that matches; empty matches all.
	MinSeverity Severity `json:"minSeverity,omitempty"`
}

// Match reports whether m, raised in environment envID, matches the rule.
func (r Rule) Match(m Message, envID int64) bool {
	if r.MinSeverity != "" && severityOrInfo(m.Severity).Rank() < r.MinSeverity.Rank() {
		return false
	}
	if len(r.Environments) > 0 {
		found := false
		for _, id := range r.Environments {
			if id == envID && envID != 0 {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	if len(r.Events) == 0 {
		return true
	}
	for _, p := range r.Events {
		if MatchEvent(p, m.Event) {
			return true
		}
	}
	return false
}

// MatchEvent matches an event name against a pattern: an exact name, "*",
// or a prefix ending in ".*".
func MatchEvent(pattern, event string) bool {
	pattern = strings.TrimSpace(pattern)
	switch {
	case pattern == "*":
		return true
	case strings.HasSuffix(pattern, ".*"):
		return strings.HasPrefix(event, strings.TrimSuffix(pattern, "*")) && len(event) > len(pattern)-1
	default:
		return pattern == event
	}
}
