package server

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/store"
)

// holds runs one round to the end.
func (s *stackCloud) holds() {
	var wg sync.WaitGroup
	s.h.cloudHoldRound(context.Background(), &wg)
	wg.Wait()
}

func (s *stackCloud) holdOf(t *testing.T, c *cl, name string) string {
	t.Helper()
	var list []api.StackSummary
	if code := c.do("GET", "/environments/cloud/stacks", nil, &list); code != 200 {
		t.Fatalf("stacks: %d", code)
	}
	for _, x := range list {
		if x.Name == name {
			var det api.StackDetail
			if code := c.do("GET", "/stacks/"+*x.Id, nil, &det); code != 200 || deref(det.Hold) != deref(x.Hold) {
				t.Errorf("detail of %s: %d %q, list %q", name, code, deref(det.Hold), deref(x.Hold))
			}
			return string(deref(x.Hold))
		}
	}
	t.Fatalf("no stack %s", name)
	return ""
}

func TestCloudHold(t *testing.T) {
	s := newStackCloud(t, 10)
	ctx := store.Unscoped(context.Background())
	host := s.hosts["env-cloudhost-1"]
	lena, jana := s.order(t, cloudOrder("lena"))
	_, bob := s.order(t, cloudOrder("bob"))
	shop, _, _ := s.stack(t, jana, "shop")
	_, _, _ = s.stack(t, jana, "blog")
	other, _, _ := s.stack(t, bob, "shop")
	pre, preB := s.slot(t, shop.EnvironmentId).Prefix, s.slot(t, other.EnvironmentId).Prefix
	host.add(pre, "shop")
	host.add(pre, "blog")
	host.add(preB, "shop")
	host.add("operator-", "agent")
	web, blog := pre+"shop-web-1", pre+"blog-web-1"
	paused := pre + "shop-paused-1"
	host.do(func() {
		host.containers[paused] = map[string]string{"com.docker.compose.project": pre + "shop", "com.docker.compose.service": "paused"}
		host.setState(paused, "paused")
		host.setState(blog, "exited") // by the customer
		host.setPolicy(blog, "always")
	})
	want := func(when string, m map[string]string) {
		t.Helper()
		for n, w := range m {
			if got := host.is(n); got != w {
				t.Errorf("%s: %s is %q, want %q", when, n, got, w)
			}
		}
		for _, n := range []string{preB + "shop-web-1", "operator-agent-web-1"} {
			if got := host.is(n); got != "running unless-stopped" {
				t.Errorf("%s: %s of somebody else is %q", when, n, got)
			}
		}
	}
	state := func(st string) { t.Helper(); s.patch(t, lena.TenantId, map[string]any{"state": st}) }
	before := map[string]string{web: "running unless-stopped", blog: "exited always", paused: "paused unless-stopped"}
	held := map[string]string{web: "exited no", blog: "exited no", paused: "exited no"}
	after := map[string]string{web: "running unless-stopped", blog: "exited always", paused: "exited unless-stopped"}

	// A late payment changes nothing.
	state("past_due")
	s.holds()
	want("past_due", before)

	// Offline: it follows when the host is back.
	host.set(false)
	state("read_only")
	s.holds()
	want("offline", before)
	host.set(true)
	s.holds()
	want("read_only", held)
	if a, b := s.holdOf(t, jana, "shop"), s.holdOf(t, jana, "blog"); a != "cancelled" || b != "" {
		t.Errorf("hold: shop %q, blog %q", a, b)
	}
	if code := jana.do("POST", "/environments/"+shop.EnvironmentId+"/containers/shop-web-1/actions/start", map[string]any{}, nil); code != 403 {
		t.Errorf("start by the customer: %d", code)
	}
	// Somebody or something starts it all the same: stopped again.
	host.do(func() { host.setState(web, "running") })
	s.holds()
	want("started from outside", held)
	// From cancelled to suspended nothing starts in between.
	host.do(func() { host.calls = nil })
	state("suspended")
	s.holds()
	want("suspended", held)
	host.do(func() {
		if len(host.calls) != 0 {
			t.Errorf("calls between two states without containers: %v", host.calls)
		}
	})

	// Active again while the host is offline.
	host.set(false)
	state("active")
	s.holds()
	want("active, offline", held)
	jana = s.signIn(t, "it@lena.example")
	if a, b := s.holdOf(t, jana, "shop"), s.holdOf(t, jana, "blog"); a != "resuming" || b != "" {
		t.Errorf("hold while resuming: shop %q, blog %q", a, b)
	}
	host.set(true)
	s.holds()
	want("active", after)
	if l, _ := s.db.ListCloudHolds(ctx, ""); len(l) != 0 {
		t.Errorf("records left: %+v", l)
	}
	if a := s.holdOf(t, jana, "shop"); a != "" {
		t.Errorf("hold after resuming: %q", a)
	}

	// The state changes in the middle of the work: the last one wins.
	var once sync.Once
	host.do(func() {
		host.onStop = func() {
			once.Do(func() {
				c, err := s.db.GetCloudTenant(ctx, lena.TenantId)
				if err == nil {
					c.State = store.CloudActive
					err = s.db.UpdateCloudTenant(ctx, c)
				}
				if err != nil {
					t.Error(err)
				}
			})
		}
	})
	state("suspended")
	s.holds()
	want("back and forth", after)

	// A host that refuses is tried again, for as long as it takes.
	host.do(func() { host.broken = true })
	state("suspended")
	for range cloudHoldTellAfter + 1 {
		s.holds()
	}
	host.do(func() { host.broken = false })
	s.holds()
	want("after errors", held)
	// A container that cannot start any more does not block for ever.
	host.do(func() { host.noStart = true })
	state("active")
	for range cloudHoldAttempts {
		s.holds()
	}
	host.do(func() { host.noStart = false; host.calls = nil })
	s.holds()
	host.do(func() {
		if slices.ContainsFunc(host.calls, func(c string) bool { return strings.HasPrefix(c, "start") }) {
			t.Errorf("tries for ever: %v", host.calls)
		}
	})
}

// A restore that ends during a hold leaves the start to the end of the hold.
// A container that does not end by itself is killed.
func TestCloudHoldStubborn(t *testing.T) {
	s := newStackCloud(t, 10)
	host := s.hosts["env-cloudhost-1"]
	lena, jana := s.order(t, cloudOrder("lena"))
	st, _, _ := s.stack(t, jana, "shop")
	pre := s.slot(t, st.EnvironmentId).Prefix
	host.add(pre, "shop")
	host.add(pre, "blog")
	host.do(func() { host.stubborn = map[string]bool{pre + "shop-web-1": true} })
	s.patch(t, lena.TenantId, map[string]any{"state": "suspended"})
	s.holds()
	for _, n := range []string{"shop-web-1", "blog-web-1"} {
		if got := host.is(pre + n); got != "exited no" {
			t.Errorf("%s: %s", n, got)
		}
	}
	host.do(func() {
		if !slices.Equal(host.stopWait, []string{"30", "30"}) {
			t.Errorf("waits %v", host.stopWait)
		}
	})
}

func TestCloudHoldAfterWork(t *testing.T) {
	s := newStackCloud(t, 10)
	ctx := store.Unscoped(context.Background())
	host := s.hosts["env-cloudhost-1"]
	lena, jana := s.order(t, cloudOrder("lena"))
	st, _, _ := s.stack(t, jana, "shop")
	sl := s.slot(t, st.EnvironmentId)
	host.add(sl.Prefix, "shop")
	web := sl.Prefix + "shop-web-1"
	host.do(func() { host.setState(web, "exited") }) // by the restore
	s.patch(t, lena.TenantId, map[string]any{"state": "read_only"})
	s.holds()
	c, err := s.h.helperEngine(sl.EnvID)
	if err != nil {
		t.Fatal(err)
	}
	var id string
	if l, err := s.db.ListCloudHolds(ctx, sl.EnvID); err != nil || len(l) != 1 || l[0].Running {
		t.Fatalf("records: %v %+v", err, l)
	} else {
		id = l[0].ContainerID
	}
	if err := s.h.startAfterWork(ctx, sl, "shop", c, []string{id}); err != nil {
		t.Fatal(err)
	}
	s.holds()
	if got := host.is(web); got != "exited no" {
		t.Errorf("during the hold: %s", got)
	}
	s.patch(t, lena.TenantId, map[string]any{"state": "active"})
	s.holds()
	if got := host.is(web); got != "running unless-stopped" {
		t.Errorf("after the hold: %s", got)
	}
}

func TestStartOrder(t *testing.T) {
	c := func(service, needs string) heldContainer {
		return heldContainer{service: service, needs: composeNeeds(needs)}
	}
	var got []string
	for _, x := range startOrder([]heldContainer{c("web", "api:service_started:false"), c("api", "db:service_healthy:true,cache:service_started:false"),
		c("db", ""), c("cache", ""), c("a", "b:service_started:false"), c("b", "a:service_started:false")}) {
		got = append(got, x.service)
	}
	if len(got) != 6 || slices.Index(got, "db") > slices.Index(got, "api") || slices.Index(got, "cache") > slices.Index(got, "api") ||
		slices.Index(got, "api") > slices.Index(got, "web") {
		t.Errorf("order: %v", got)
	}
}

// The addresses of a held customer answer with a page that says nothing about
// the reason; those of others go on.
func TestCloudHoldAddress(t *testing.T) {
	s := newStackCloud(t, 10)
	ctx := store.Unscoped(context.Background())
	if err := s.db.SetSetting(ctx, settingIngress, IngressEdge); err != nil {
		t.Fatal(err)
	}
	lena, jana := s.order(t, cloudOrder("lena"))
	_, bob := s.order(t, cloudOrder("bob"))
	for n, c := range map[string]*cl{"lena": jana, "bob": bob} {
		st, _, _ := s.stack(t, c, "shop")
		if err := s.db.CreateProxyRoute(ctx, store.ProxyRoute{ID: n, EnvironmentID: st.EnvironmentId, Kind: "http", Hostname: n + ".example.org", TargetKind: "service",
			TargetProject: "shop", TargetService: "web", TargetPort: 80, Enabled: true}); err != nil {
			t.Fatal(err)
		}
	}
	off := func() map[string]bool {
		t.Helper()
		cfg, problems, _, _, err := s.h.buildEdgeConfig(ctx, s.h.loadEdgeSettings(ctx))
		if err != nil || len(cfg.Routes) != 2 {
			t.Fatalf("edge: %v %+v %v", err, cfg.Routes, problems)
		}
		out := map[string]bool{}
		for _, r := range cfg.Routes {
			out[r.ID] = r.Off
		}
		return out
	}
	for _, st := range []struct {
		state string
		off   bool
	}{{"read_only", true}, {"suspended", true}, {"past_due", false}, {"active", false}} {
		s.patch(t, lena.TenantId, map[string]any{"state": st.state})
		if got := off(); got["lena"] != st.off || got["bob"] {
			t.Errorf("%s: %v", st.state, got)
		}
	}
}
