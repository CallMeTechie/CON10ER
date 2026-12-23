package server

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/store"
)

// A new subscription takes over a cancelled tenant.
func TestCloudReactivate(t *testing.T) {
	s := newStackCloud(t, 10)
	host := s.hosts["env-cloudhost-1"]
	lena, jana := s.order(t, cloudOrder("lena"))
	bert, _ := s.order(t, cloudOrder("bert"))
	st, _, _ := s.stack(t, jana, "shop")
	pre := s.slot(t, st.EnvironmentId).Prefix
	host.add(pre, "shop")
	del := time.Now().Add(20 * 24 * time.Hour).UTC().Truncate(time.Second)
	s.patch(t, lena.TenantId, map[string]any{"state": "read_only", "readOnlyUntil": del, "deleteAt": del})
	s.holds()
	if got := host.is(pre + "shop-web-1"); got != "exited no" {
		t.Fatalf("cancelled: %s", got)
	}
	get := func() (out api.CloudTenant) {
		t.Helper()
		if code := s.shop.do("GET", "/cloud/tenants/"+lena.TenantId, nil, &out); code != 200 {
			t.Fatalf("tenant: %d", code)
		}
		return out
	}

	// Refused: nothing of the request applies.
	for ref, want := range map[string]string{bert.ExternalRef: "409 external_ref_taken", " ": "400 bad_request", fmt.Sprintf("%0201d", 1): "400 bad_request"} {
		var e api.Error
		code := s.shop.do("PATCH", "/cloud/tenants/"+lena.TenantId, map[string]any{"externalRef": ref, "plan": "team", "state": "active"}, &e)
		if got := fmt.Sprint(code, " ", e.Code); got != want {
			t.Errorf("%.20q: %s, want %s", ref, got, want)
		}
	}
	if c := get(); c.State != "read_only" || c.Plan != "start" || c.ExternalRef != lena.ExternalRef || c.DeleteAt == nil {
		t.Errorf("a refused request changed something: %s", asJSON(c))
	}

	body := map[string]any{"externalRef": " sub_new ", "plan": "team", "state": "active"}
	for range 2 { // the shop repeats after a lost answer
		if code, raw := s.shop.keyed("PATCH", "/cloud/tenants/"+lena.TenantId, body, "reactivate-1"); code != 200 {
			t.Fatalf("reactivate: %d %s", code, raw)
		}
	}
	c := get()
	if c.State != "active" || c.Plan != "team" || c.ExternalRef != "sub_new" || c.ReadOnlyUntil != nil || c.DeleteAt != nil || c.Slug != "lena" {
		t.Errorf("reactivated: %s", asJSON(c))
	}
	find := func(ref string) int {
		t.Helper()
		var list []json.RawMessage
		if code := s.shop.do("GET", "/cloud/tenants?externalRef="+ref, nil, &list); code != 200 {
			t.Fatalf("search: %d", code)
		}
		return len(list)
	}
	if find("sub_new") != 1 || find(lena.ExternalRef) != 0 {
		t.Error("the search does not follow the new reference")
	}
	s.holds()
	if got := host.is(pre + "shop-web-1"); got != "running unless-stopped" {
		t.Errorf("reactivated: %s", got)
	}
}

// Deleting and taking back at the same moment: one of them, never half.
func TestCloudReactivateOrDelete(t *testing.T) {
	s := newStackCloud(t, 50)
	ctx := store.Unscoped(context.Background())
	host := s.hosts["env-cloudhost-1"]
	for i := range 8 {
		slug := fmt.Sprintf("kunde-%d", i)
		ct, c := s.order(t, cloudOrder(slug))
		st, _, _ := s.stack(t, c, "shop")
		pre := s.slot(t, st.EnvironmentId).Prefix
		host.add(pre, "shop")
		s.patch(t, ct.TenantId, map[string]any{"state": "read_only", "deleteAt": time.Now().Add(-time.Minute)})
		s.warned(t, ct)
		s.holds()
		var wg sync.WaitGroup
		var code int
		var e api.Error
		wg.Add(2)
		go func() { defer wg.Done(); s.h.cloudLifecycle(context.Background()) }()
		go func() {
			defer wg.Done()
			time.Sleep(time.Duration(i) * 500 * time.Microsecond)
			code = s.shop.do("PATCH", "/cloud/tenants/"+ct.TenantId, map[string]any{"externalRef": "sub-new-" + slug, "plan": "team", "state": "active"}, &e)
		}()
		wg.Wait()
		s.h.cloudCleanups(ctx)
		s.holds()
		row, err := s.db.GetCloudTenant(ctx, ct.TenantId)
		if err != nil {
			t.Fatal(err)
		}
		_, stackErr := s.db.GetStack(ctx, *st.Id)
		left := len(host.left(pre))
		switch {
		case code == 200:
			if row.State != store.CloudActive || row.DeleteAt != nil || stackErr != nil || left != 3 || host.is(pre+"shop-web-1") != "running unless-stopped" {
				t.Errorf("taken back, but %s, stack %v, %d objects", row.State, stackErr, left)
			}
		case code == 409 && e.Code == "tenant_deleted":
			if row.State != store.CloudDeleted || row.ExternalRef != ct.ExternalRef || stackErr == nil || left != 0 {
				t.Errorf("deleted, but %s %s, stack %v, %d objects", row.State, row.ExternalRef, stackErr, left)
			}
		default:
			t.Errorf("answer %d %+v", code, e)
		}
	}
}
