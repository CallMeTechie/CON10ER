package server

import (
	"context"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/labels"
	"github.com/callmetechie/con10er/internal/store"
)

// describeHostLabels adds location and labels to an environment.
func (h *handlers) describeHostLabels(ctx context.Context, envID string, out *api.Environment) {
	hl, err := h.opts.Store.GetHostLabels(ctx, envID)
	if err != nil {
		h.log.WarnContext(ctx, "host labels", "env", envID, "error", err)
	}
	if hl.Location != "" {
		out.Location = ptr(hl.Location)
	}
	l := hl.Labels
	if l == nil {
		l = []string{}
	}
	out.Labels = &l
}

func validLocation(s string) (string, error) {
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) > 100 || strings.ContainsAny(s, "\x00") {
		return "", badRequest("Standort: höchstens 100 Zeichen")
	}
	return s, nil
}

// updateHostLabels stores location and/or labels of an environment (the
// caller holds environment:manage).
func (h *handlers) updateHostLabels(ctx context.Context, e store.Environment, location *string, list *[]string) error {
	cur, err := h.opts.Store.GetHostLabels(ctx, e.ID)
	if err != nil {
		return err
	}
	next := cur
	if location != nil {
		if next.Location, err = validLocation(*location); err != nil {
			return err
		}
	}
	if list != nil {
		if next.Labels, err = labels.Normalize(*list); err != nil {
			return badRequest(err.Error())
		}
	}
	if next.Location == cur.Location && slices.Equal(next.Labels, cur.Labels) {
		return nil
	}
	next.UpdatedBy, next.UpdatedAt = actorName(ctx), time.Now()
	if err := h.opts.Store.SetHostLabels(ctx, next); err != nil {
		return err
	}
	h.audit(ctx, auditEntry{Action: "environment.labels", ResourceType: "environment", ResourceID: e.ID, ResourceName: e.Name,
		EnvironmentID: e.ID, Outcome: outcomeSuccess, Details: map[string]any{"location": next.Location, "labels": next.Labels,
			"oldLocation": cur.Location, "oldLabels": cur.Labels}})
	return nil
}

// hostLabelsOf returns the labels of every environment (nil entries for
// environments without labels).
func (h *handlers) hostLabelsOf(ctx context.Context) (map[string][]string, error) {
	all, err := h.opts.Store.AllHostLabels(ctx)
	if err != nil {
		return nil, err
	}
	out := make(map[string][]string, len(all))
	for id, hl := range all {
		out[id] = hl.Labels
	}
	return out, nil
}

// EnvironmentsMatching returns the IDs of the environments whose labels match
// a selector (every environment for an empty selector). Features that scope
// by label (maintenance windows, registry credentials, scan policies) use it.
func (h *handlers) EnvironmentsMatching(ctx context.Context, sel labels.Selector) ([]string, error) {
	envs, err := h.opts.Store.ListEnvironments(ctx)
	if err != nil {
		return nil, err
	}
	byEnv, err := h.hostLabelsOf(ctx)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range envs {
		if sel.Matches(byEnv[e.ID]) {
			out = append(out, e.ID)
		}
	}
	return out, nil
}

func (h *handlers) GetHostLabelSummary(ctx context.Context, _ api.GetHostLabelSummaryRequestObject) (api.GetHostLabelSummaryResponseObject, error) {
	p, err := require(ctx, "")
	if err != nil {
		return nil, err
	}
	all, err := h.opts.Store.AllHostLabels(ctx)
	if err != nil {
		return nil, err
	}
	locs, lbls := map[string]int{}, map[string]int{}
	for id, hl := range all {
		if !p.Grants.HasEnv(auth.PermEnvironmentRead, id) {
			continue
		}
		if hl.Location != "" {
			locs[hl.Location]++
		}
		for _, l := range hl.Labels {
			lbls[l]++
		}
	}
	return api.GetHostLabelSummary200JSONResponse{Locations: countList(locs), Labels: countList(lbls)}, nil
}

func countList(m map[string]int) []api.HostLabelCount {
	out := make([]api.HostLabelCount, 0, len(m))
	for v, n := range m {
		out = append(out, api.HostLabelCount{Value: v, Count: n})
	}
	slices.SortFunc(out, func(a, b api.HostLabelCount) int {
		if a.Count != b.Count {
			return b.Count - a.Count
		}
		return strings.Compare(a.Value, b.Value)
	})
	return out
}

// validateHostLabelInput checks location and labels without storing them.
func validateHostLabelInput(location *string, list *[]string) error {
	if location != nil {
		if _, err := validLocation(*location); err != nil {
			return err
		}
	}
	if list != nil {
		if _, err := labels.Normalize(*list); err != nil {
			return badRequest(err.Error())
		}
	}
	return nil
}
