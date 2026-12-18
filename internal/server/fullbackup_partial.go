package server

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/callmetechie/con10er/internal/store"
)

// Teilsicherung: only selected stacks, and what they need to run after an
// import – Tresor entries they use, their domains, schedules, backup
// policies with targets, alert rules. Shared things (an external network
// such as edge-public) are only referenced and are mapped on import.

// fbApplySelection reduces a section to the selection and its
// dependencies. It returns the dependencies (for "Kommt automatisch mit")
// and a description.
func (h *handlers) fbApplySelection(_ context.Context, sec *fbSection, sel *fbSelectionRequest) ([]string, string, error) {
	deps, keep := fbDependencies(sec, sel.Stacks)
	for cat, c := range sec.Cats {
		for name, rows := range c.Tables {
			t := fbTableByName(name)
			if t == nil || t.parent != "" {
				continue
			}
			c.Tables[name] = slices.DeleteFunc(rows, func(r store.Row) bool { return !keep[name+"/"+r.Str(t.pk[0])] })
		}
		fbPruneChildren(c)
		empty := true
		for _, rows := range c.Tables {
			if len(rows) > 0 {
				empty = false
			}
		}
		if empty || cat == fbCatUsers || cat == fbCatSettings || cat == fbCatAudit {
			delete(sec.Cats, cat)
		}
	}
	var names []string
	for _, r := range sec.Cats[fbCatStacks].rows("stacks") {
		names = append(names, r.Str("name"))
	}
	desc := "Teil: " + strings.Join(names, ", ")
	if len(names) == 0 {
		desc = "Teil: nur Daten"
	}
	labels := make([]string, 0, len(deps))
	for _, d := range deps {
		labels = append(labels, fbDepString(d))
	}
	return labels, desc, nil
}

// fbDep is something a selection pulls in.
type fbDep struct {
	Kind  string `json:"kind"` // vault, route, schedule, policy, target, alert, statuspage, network, channel
	Label string `json:"label"`
	Note  string `json:"note,omitempty"`
	// Reference only (shared, mapped on import).
	Reference bool `json:"reference,omitempty"`
}

// fbDependencies computes the closure of the selected stacks: rows that
// the stacks reference (by ID) and rows that point to the stacks (by ID or
// by name on the same host). keep holds "table/pk" of everything kept.
func fbDependencies(sec *fbSection, stackIDs []string) ([]fbDep, map[string]bool) {
	keep := map[string]bool{}
	var deps []fbDep
	byID := map[string]string{} // id → table
	for _, c := range sec.Cats {
		for name, rows := range c.Tables {
			t := fbTableByName(name)
			if t == nil || t.parent != "" || t.pk[0] != "id" {
				continue
			}
			for _, r := range rows {
				byID[r.Str("id")] = name
			}
		}
	}
	stacks := map[string]store.Row{}
	for _, r := range sec.Cats[fbCatStacks].rows("stacks") {
		if slices.Contains(stackIDs, r.Str("id")) {
			stacks[r.Str("id")] = r
			keep["stacks/"+r.Str("id")] = true
		}
	}
	add := func(table string, r store.Row, kind, label, note string) {
		t := fbTableByName(table)
		k := table + "/" + r.Str(t.pk[0])
		if keep[k] {
			return
		}
		keep[k] = true
		deps = append(deps, fbDep{Kind: kind, Label: label, Note: note})
	}
	// Referenced by ID from the stacks and their children (vault entries).
	queue := []store.Row{}
	for _, st := range stacks {
		queue = append(queue, st)
		for _, ct := range fbChildren("stacks") {
			for _, r := range sec.Cats[fbCatStacks].rows(ct.name) {
				if stacks[r.Str("stack_id")] != nil {
					queue = append(queue, r)
				}
			}
		}
	}
	rowOf := func(table, id string) store.Row {
		t := fbTableByName(table)
		for _, r := range sec.Cats[t.cat].rows(table) {
			if r.Str("id") == id {
				return r
			}
		}
		return nil
	}
	for len(queue) > 0 {
		r := queue[0]
		queue = queue[1:]
		for _, v := range r {
			s, ok := v.(string)
			if !ok {
				continue
			}
			for _, id := range fbUUIDRe.FindAllString(s, -1) {
				table, ok := byID[id]
				if !ok || table == "users" || table == "user_groups" || table == "role_bindings" || table == "stacks" {
					continue
				}
				row := rowOf(table, id)
				if row == nil || keep[table+"/"+id] {
					continue
				}
				t := fbTableByName(table)
				add(table, row, t.kind, fbLabelOf(t, row), "")
				queue = append(queue, row)
			}
		}
	}
	// Pointing to the stacks.
	for _, st := range stacks {
		id, name, env := st.Str("id"), st.Str("name"), st.Str("environment_id")
		for _, r := range sec.Cats[fbCatDomains].rows("proxy_routes") {
			if r.Str("environment_id") == env && r.Str("target_project") == name {
				add("proxy_routes", r, "route", fbLabelOf(fbTableByName("proxy_routes"), r), "")
			}
		}
		for _, r := range sec.Cats[fbCatSchedules].rows("schedules") {
			if strings.Contains(r.Str("target"), id) {
				add("schedules", r, "schedule", r.Str("name"), "")
			}
		}
		for _, r := range sec.Cats[fbCatBackup].rows("backup_policies") {
			if strings.Contains(r.Str("sources"), id) || (r.Str("environment_id") == env && strings.Contains(r.Str("sources"), `"`+name+`"`)) {
				add("backup_policies", r, "policy", r.Str("name"), "")
				if repo := rowOf("backup_repositories", r.Str("repository_id")); repo != nil {
					add("backup_repositories", repo, "target", repo.Str("name"), "")
				}
			}
		}
		for _, r := range sec.Cats[fbCatMonitoring].rows("alert_rules") {
			if strings.Contains(r.Str("stacks"), id) || strings.Contains(r.Str("stacks"), `"`+name+`"`) {
				add("alert_rules", r, "alert", r.Str("name"), "")
				queue = append(queue, r)
			}
		}
		for _, r := range sec.Cats[fbCatMonitoring].rows("status_pages") {
			if r.Str("stack_id") == id {
				add("status_pages", r, "statuspage", r.Str("title"), "")
			}
		}
		for _, n := range fbExternalNetworks(st.Str("draft_compose")) {
			deps = append(deps, fbDep{Kind: "network", Label: n, Reference: true})
		}
	}
	// Channels used by kept alert rules.
	for len(queue) > 0 {
		r := queue[0]
		queue = queue[1:]
		for _, v := range r {
			if s, ok := v.(string); ok {
				for _, id := range fbUUIDRe.FindAllString(s, -1) {
					if byID[id] == "notification_channels" {
						if row := rowOf("notification_channels", id); row != nil {
							add("notification_channels", row, "channel", row.Str("name"), "")
						}
					}
				}
			}
		}
	}
	return deps, keep
}

func fbLabelOf(t *fbTable, r store.Row) string {
	if t.label != nil {
		return t.label(r)
	}
	return r.Str(t.pk[0])
}

// fbExternalNetworks lists networks a compose file declares as external.
func fbExternalNetworks(compose string) []string {
	var doc struct {
		Networks map[string]struct {
			External any    `yaml:"external"`
			Name     string `yaml:"name"`
		} `yaml:"networks"`
	}
	if yaml.Unmarshal([]byte(compose), &doc) != nil {
		return nil
	}
	var out []string
	for key, n := range doc.Networks {
		ext := false
		switch v := n.External.(type) {
		case bool:
			ext = v
		case map[string]any:
			ext = true
			if name, ok := v["name"].(string); ok && n.Name == "" {
				n.Name = name
			}
		}
		if !ext {
			continue
		}
		name := key
		if n.Name != "" {
			name = n.Name
		}
		out = append(out, name)
	}
	slices.Sort(out)
	return out
}

// fbDependencyPreview returns what a selection would pull in, for the
// partial backup page.
func (h *handlers) fbDependencyPreview(ctx context.Context, tenantID string, stackIDs []string) ([]fbDep, error) {
	sec := &fbSection{ID: "t0", Cats: map[string]*fbCategory{}}
	for _, cat := range []string{fbCatVault, fbCatNotifications, fbCatMonitoring, fbCatBackup, fbCatDomains, fbCatStacks, fbCatSchedules} {
		c, _, err := h.fbCollectCategory(store.Unscoped(ctx), nil, tenantID, cat)
		if err != nil {
			return nil, err
		}
		// Secrets are not needed to compute dependencies.
		for name, rows := range c.Tables {
			t := fbTableByName(name)
			for _, r := range rows {
				for _, s := range t.sealed {
					r[s.col] = nil
				}
			}
		}
		sec.Cats[cat] = c
	}
	deps, _ := fbDependencies(sec, stackIDs)
	if deps == nil {
		deps = []fbDep{}
	}
	return deps, nil
}

func fbDepString(d fbDep) string { return fmt.Sprintf("%s:%s", d.Kind, d.Label) }
