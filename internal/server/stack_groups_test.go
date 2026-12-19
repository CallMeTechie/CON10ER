package server

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/store"
)

// TestStackGroupsAPI: groups bundle stacks of several hosts of a tenant,
// show in the stack list and detail, and are renamed or dissolved without
// touching the stacks.
func TestStackGroupsAPI(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	for _, id := range []string{"env-g1", "env-g2"} {
		if err := e.db.CreateEnvironment(ctx, store.Environment{ID: id, Name: "srv-" + id, Kind: store.EnvironmentAgent,
			CreatedAt: time.Now()}); err != nil {
			t.Fatal(err)
		}
	}
	for _, s := range []store.Stack{{ID: "sg-relay", EnvironmentID: "env-g1", Name: "con10er-relay"},
		{ID: "sg-solo", EnvironmentID: "env-g1", Name: "solo"}, {ID: "sg-shop", EnvironmentID: "env-g2", Name: "con10er-shop"}} {
		s.CreatedAt, s.CreatedBy, s.DraftCompose = time.Now(), "admin", "services:\n  web:\n    image: nginx\n"
		if err := e.db.CreateStack(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	admin := e.admin()
	viewer := e.userWithRole(admin, "groupviewer", auth.RoleViewer)

	var g api.StackGroup
	if code := admin.do("PUT", "/environments/env-g1/compose-projects/con10er-relay/group",
		api.StackGroupInput{Name: " CON10ER-Plattform "}, &g); code != 200 || g.Name != "CON10ER-Plattform" || len(g.Members) != 1 {
		t.Fatalf("set: %d %+v", code, g)
	}
	var g2 api.StackGroup
	if code := admin.do("PUT", "/environments/env-g2/compose-projects/con10er-shop/group",
		api.StackGroupInput{Name: "con10er-plattform"}, &g2); code != 200 || g2.Id != g.Id || len(g2.Members) != 2 {
		t.Fatalf("join: %d %+v", code, g2)
	}
	if code := admin.do("PUT", "/environments/env-g1/compose-projects/missing/group", api.StackGroupInput{Name: "x"}, nil); code != 404 {
		t.Fatalf("missing project: %d", code)
	}
	if code := admin.do("PUT", "/environments/env-g1/compose-projects/solo/group", api.StackGroupInput{Name: "  "}, nil); code != 400 {
		t.Fatalf("empty name: %d", code)
	}
	if code := viewer.do("PUT", "/environments/env-g1/compose-projects/solo/group", api.StackGroupInput{Name: "x"}, nil); code != 403 {
		t.Fatalf("viewer set: %d", code)
	}
	var groups []api.StackGroup
	if code := viewer.do("GET", "/stack-groups", nil, &groups); code != 200 || len(groups) != 1 || len(groups[0].Members) != 2 {
		t.Fatalf("list: %d %+v", code, groups)
	}
	if m := groups[0].Members; m[0].Project != "con10er-relay" || deref(m[0].StackId) != "sg-relay" || m[0].EnvironmentName != "srv-env-g1" {
		t.Fatalf("members: %+v", m)
	}

	var list []api.StackSummary
	if code := admin.do("GET", "/environments/env-g1/stacks", nil, &list); code != 200 {
		t.Fatalf("stacks: %d", code)
	}
	groupOf := func(name string) string {
		i := slices.IndexFunc(list, func(s api.StackSummary) bool { return s.Name == name })
		if i < 0 || list[i].Group == nil {
			return ""
		}
		return list[i].Group.Name
	}
	if groupOf("con10er-relay") != "CON10ER-Plattform" || groupOf("solo") != "" {
		t.Fatalf("summary groups: %+v", list)
	}
	var det api.StackDetail
	if code := admin.do("GET", "/stacks/sg-shop", nil, &det); code != 200 || det.Group == nil || det.Group.Id != g.Id {
		t.Fatalf("detail: %d %+v", code, det.Group)
	}

	// Rename, with a conflict.
	if code := admin.do("PUT", "/environments/env-g1/compose-projects/solo/group", api.StackGroupInput{Name: "Andere"}, nil); code != 200 {
		t.Fatalf("set solo: %d", code)
	}
	if code := admin.do("PATCH", "/stack-groups/"+g.Id, api.StackGroupInput{Name: "andere"}, nil); code != 409 {
		t.Fatalf("rename conflict: %d", code)
	}
	if code := viewer.do("PATCH", "/stack-groups/"+g.Id, api.StackGroupInput{Name: "Plattform"}, nil); code != 403 {
		t.Fatalf("viewer rename: %d", code)
	}
	if code := admin.do("PATCH", "/stack-groups/"+g.Id, api.StackGroupInput{Name: "Plattform"}, &g); code != 200 || g.Name != "Plattform" {
		t.Fatalf("rename: %d %+v", code, g)
	}

	// Leaving the last member removes a group.
	if code := admin.do("DELETE", "/environments/env-g1/compose-projects/solo/group", nil, nil); code != 204 {
		t.Fatalf("clear: %d", code)
	}
	if code := admin.do("DELETE", "/environments/env-g1/compose-projects/solo/group", nil, nil); code != 404 {
		t.Fatalf("clear again: %d", code)
	}
	groups = nil
	if code := admin.do("GET", "/stack-groups", nil, &groups); code != 200 || len(groups) != 1 {
		t.Fatalf("after clear: %+v", groups)
	}

	// Deleting a stack without down keeps the project (unmanaged) in its group.
	if code := admin.do("DELETE", "/stacks/sg-shop?down=false", nil, nil); code != 204 {
		t.Fatalf("delete stack: %d", code)
	}
	if got, _ := e.db.GetStackGroup(ctx, g.Id); len(got.Members) != 2 {
		t.Fatalf("membership lost: %+v", got)
	}

	// Dissolving a group leaves the stacks alone.
	if code := viewer.do("DELETE", "/stack-groups/"+g.Id, nil, nil); code != 403 {
		t.Fatalf("viewer delete: %d", code)
	}
	if code := admin.do("DELETE", "/stack-groups/"+g.Id, nil, nil); code != 204 {
		t.Fatalf("delete: %d", code)
	}
	if code := admin.do("DELETE", "/stack-groups/"+g.Id, nil, nil); code != 404 {
		t.Fatalf("delete again: %d", code)
	}
	if _, err := e.db.GetStack(ctx, "sg-relay"); err != nil {
		t.Fatalf("stack gone: %v", err)
	}
}
