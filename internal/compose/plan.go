package compose

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Plan actions of a service.
const (
	ActionCreate    = "create"
	ActionRecreate  = "recreate"
	ActionRestart   = "restart"
	ActionStart     = "start"
	ActionUnchanged = "unchanged"
	ActionRemove    = "remove"
)

// ServicePlan says what a deploy does with one service and why.
type ServicePlan struct {
	Name   string
	Action string
	// Changes lists the top-level keys of the service that differ from the
	// active configuration.
	Changes            []string
	ImageFrom, ImageTo string
	// DependsOn lists changed services this one depends on.
	DependsOn []string
}

// Services returns the normalized configuration ("compose config") of each
// service. Values of secrets are replaced by "***".
func (r *Runner) Services(ctx context.Context, p Project) (map[string]json.RawMessage, error) {
	dir, args, err := r.prepare(p, false)
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := r.command(ctx, "", p, dir, append(args, "config", "--format", "json"))
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("compose config: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	out := stdout.String()
	for _, v := range p.Secrets {
		if len(v) >= 4 {
			out = strings.ReplaceAll(out, v, "***")
		}
	}
	var cfg struct {
		Services map[string]json.RawMessage `json:"services"`
	}
	if err := json.Unmarshal([]byte(out), &cfg); err != nil {
		return nil, fmt.Errorf("compose config output: %w", err)
	}
	return cfg.Services, nil
}

var dryRunRe = regexp.MustCompile(`(?m)^\s*(?:DRY-RUN MODE -\s+)?Container\s+(\S+)\s+([A-Za-z]+)`)

// rank orders actions: the strongest action seen for a service wins.
var rank = map[string]int{ActionUnchanged: 1, ActionRemove: 2, ActionStart: 3, ActionRestart: 4, ActionCreate: 5, ActionRecreate: 6}

func verbAction(verb string) string {
	v := strings.ToLower(verb)
	switch {
	case strings.HasPrefix(v, "recreat"):
		return ActionRecreate
	case strings.HasPrefix(v, "creat"):
		return ActionCreate
	case strings.HasPrefix(v, "restart"):
		return ActionRestart
	case strings.HasPrefix(v, "start"):
		return ActionStart
	case v == "running":
		return ActionUnchanged
	case strings.HasPrefix(v, "remov"):
		return ActionRemove
	}
	return ""
}

// serviceOfContainer maps a container name to its service: from the known
// containers, else from the default name "<project>-<service>-<n>".
func serviceOfContainer(name, project string, known map[string]string) string {
	if s, ok := known[name]; ok {
		return s
	}
	n := strings.TrimPrefix(name, project+"-")
	if i := strings.LastIndex(n, "-"); i > 0 {
		if _, err := fmt.Sscanf(n[i+1:], "%d", new(int)); err == nil {
			return n[:i]
		}
	}
	return n
}

// PlanServices combines the dry-run output of "up" with a comparison of the
// active and the new service configurations. known maps names of existing
// containers to their services. active is nil before the first deploy.
func PlanServices(project, dryRun string, known map[string]string, active, draft map[string]json.RawMessage) []ServicePlan {
	fromRun := map[string]string{}
	for _, m := range dryRunRe.FindAllStringSubmatch(dryRun, -1) {
		a := verbAction(m[2])
		if a == "" {
			continue
		}
		svc := serviceOfContainer(m[1], project, known)
		if rank[a] > rank[fromRun[svc]] {
			fromRun[svc] = a
		}
	}
	names := map[string]bool{}
	for n := range draft {
		names[n] = true
	}
	for n := range active {
		names[n] = true
	}
	for n, a := range fromRun {
		if a == ActionRemove {
			names[n] = true
		}
	}
	type parsed = map[string]any
	decode := func(raw json.RawMessage) parsed {
		var m parsed
		_ = json.Unmarshal(raw, &m)
		return m
	}
	changed := map[string]bool{}
	out := make([]ServicePlan, 0, len(names))
	for n := range names {
		sp := ServicePlan{Name: n, Changes: []string{}}
		d, inDraft := draft[n]
		a, inActive := active[n]
		switch {
		case !inDraft:
			sp.Action = ActionRemove
		case !inActive:
			sp.Action = ActionCreate
			sp.ImageTo, _ = decode(d)["image"].(string)
		default:
			dm, am := decode(d), decode(a)
			keys := map[string]bool{}
			for k := range dm {
				keys[k] = true
			}
			for k := range am {
				keys[k] = true
			}
			for k := range keys {
				if !reflect.DeepEqual(dm[k], am[k]) {
					sp.Changes = append(sp.Changes, k)
				}
			}
			sort.Strings(sp.Changes)
			from, _ := am["image"].(string)
			to, _ := dm["image"].(string)
			if from != to {
				sp.ImageFrom, sp.ImageTo = from, to
			}
			sp.Action = ActionUnchanged
			if len(sp.Changes) > 0 {
				sp.Action = ActionRecreate
			}
		}
		if a, ok := fromRun[n]; ok {
			sp.Action = a
		}
		if len(sp.Changes) > 0 || sp.Action == ActionCreate || sp.Action == ActionRemove {
			changed[n] = true
		}
		out = append(out, sp)
	}
	for i := range out {
		sp := &out[i]
		if changed[sp.Name] || sp.Action == ActionUnchanged {
			continue
		}
		var deps struct {
			DependsOn map[string]json.RawMessage `json:"depends_on"`
		}
		_ = json.Unmarshal(draft[sp.Name], &deps)
		for dep := range deps.DependsOn {
			if changed[dep] {
				sp.DependsOn = append(sp.DependsOn, dep)
			}
		}
		sort.Strings(sp.DependsOn)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}
