package server

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/store"
)

// Everything a customer has on a host counts, and above the limit there is
// nothing new, while what runs stays.
func TestCloudStorage(t *testing.T) {
	const mb = 1 << 20
	s := newStackCloud(t, 10)
	ctx := store.Unscoped(context.Background())
	lena, jana := s.order(t, cloudOrder("lena"))
	bert, other := s.order(t, cloudOrder("bert"))
	mine, _, _ := s.stack(t, jana, "shop")
	theirs, _, _ := s.stack(t, other, "shop")
	a, b := s.slot(t, mine.EnvironmentId), s.slot(t, theirs.EnvironmentId)
	host := s.hosts["env-cloudhost-1"]
	host.add(a.Prefix, "shop")
	host.add(b.Prefix, "shop")
	anon := strings.Repeat("a1", 32)
	host.do(func() {
		host.volumes[anon], host.volumes[a.Prefix+"gone_data"], host.volumes["operator"] = true, true, true
		host.uses = map[string]string{a.Prefix + "shop-web-1": anon}
		host.images = map[string]int64{"sha256:used": 110 * mb, "sha256:old": 60 * mb, "sha256:new": 30 * mb, "sha256:operator": 500 * mb}
		host.usesImage = map[string]string{a.Prefix + "shop-web-1": "sha256:used", b.Prefix + "shop-web-1": "sha256:used"}
		host.sizes = map[string]int64{a.Prefix + "shop-web-1": 1 * mb, anon: 2 * mb, a.Prefix + "gone_data": 4 * mb, a.Prefix + "shop_data": 8 * mb,
			b.Prefix + "shop_data": 3 * mb, "operator": 1000 * mb}
	})
	pull := func(slot store.CloudSlot, id string, ago time.Duration) {
		if err := s.db.AddCloudImage(ctx, slot.EnvID, "docker.io/library/"+id[7:]+":1", id, time.Now().Add(-ago)); err != nil {
			t.Fatal(err)
		}
	}
	pull(a, "sha256:used", 90*24*time.Hour)
	pull(b, "sha256:used", 90*24*time.Hour)
	pull(a, "sha256:old", 2*time.Hour)
	pull(b, "sha256:old", 48*time.Hour)
	pull(a, "sha256:new", time.Minute)
	used := func(tenant string) int64 {
		t.Helper()
		var n int64
		list, err := s.db.ListCloudUse(ctx, tenant)
		if err != nil {
			t.Fatal(err)
		}
		for _, u := range list {
			n += u.DiskMB
		}
		return n
	}
	s.h.cloudMeasure(ctx)
	// 1 + 2 + 4 + 8, images 100 + 50 + 20 and the shared 10.
	if got := used(lena.TenantId); got != 195 {
		t.Errorf("first customer: %d MB", got)
	}
	if got := used(bert.TenantId); got != 3+100+10 { // the unused one is gone
		t.Errorf("second customer: %d MB", got)
	}
	if ok, _ := s.db.CloudImageAllowed(ctx, b.EnvID, "sha256:old"); ok {
		t.Error("an unused image stays with the second customer")
	}
	if host.images["sha256:old"] == 0 {
		t.Error("the image is gone although the first customer has it")
	}

	var set api.CloudSettings
	s.admin.do("GET", "/cloud/settings", nil, &set)
	if set.TenantDiskMb == nil || *set.TenantDiskMb != 51200 || set.MemoryMb != 3072 {
		t.Errorf("defaults: %s", asJSON(set))
	}
	set.TenantDiskMb = ptr(150)
	if code := s.admin.do("PUT", "/cloud/settings", set, nil); code != 200 {
		t.Fatalf("settings: %d", code)
	}
	set.TenantDiskMb = nil
	if code := s.admin.do("PUT", "/cloud/settings", set, &set); code != 200 || *set.TenantDiskMb != 150 {
		t.Fatalf("the limit is not kept: %s", asJSON(set))
	}
	full := func(want bool) {
		t.Helper()
		refused := func(what string, code int, e api.Error) {
			t.Helper()
			if (code == 409 && e.Code == "storage_full") != want {
				t.Errorf("%s: %d %+v, full %v", what, code, e, want)
			}
			if strings.Contains(e.Message, "150") || strings.Contains(e.Message, "195") {
				t.Errorf("%s shows figures: %s", what, e.Message)
			}
		}
		var e api.Error
		code := jana.do("POST", "/stacks/"+*mine.Id+"/deploy", map[string]any{}, &e)
		refused("deploy", code, e)
		if want { // else they would run
			for _, action := range []string{"pull"} {
				e = api.Error{}
				refused(action, jana.do("POST", "/stacks/"+*mine.Id+"/actions/"+action, map[string]any{}, &e), e)
			}
			_, code, e = s.stack(t, jana, "another")
			refused("new stack", code, e)
		}
		p, err := s.h.slotPolicy(ctx, a, false)
		if err != nil || (p.NoPull != "") != want || p.ReadOnly {
			t.Errorf("policy: %+v %v", p, err)
		}
		if p, err := s.h.slotPolicy(ctx, a, true); err != nil || p.NoPull != "" {
			t.Errorf("policy of helpers: %+v %v", p, err)
		}
		var ws api.CloudWorkspace
		if code := jana.do("GET", "/cloud/workspace", nil, &ws); code != 200 || ws.StorageFull == nil || *ws.StorageFull != want {
			t.Errorf("workspace: %d %v", code, ws.StorageFull)
		}
		var ct api.CloudTenant
		if code := s.admin.do("GET", "/cloud/tenants/"+lena.TenantId, nil, &ct); code != 200 || ct.StorageFull == nil || *ct.StorageFull != want || *ct.StorageMb == 0 {
			t.Errorf("tenant: %d %s", code, asJSON(ct))
		}
	}
	full(true)
	host.do(func() { host.calls = nil; host.sizes[a.Prefix+"gone_data"] = 104 * mb })
	s.h.cloudMeasure(ctx) // frees the image that nobody uses, sooner than usual
	if s.h.cloud.slots.told["storage_full:"+lena.TenantId].IsZero() {
		t.Error("the operator was not told")
	}
	host.do(func() {
		if host.images["sha256:old"] != 0 || host.images["sha256:used"] == 0 || host.images["sha256:new"] == 0 || host.images["sha256:operator"] == 0 {
			t.Errorf("images left: %v", host.images)
		}
		if len(host.calls) != 0 || len(host.containers) != 2 {
			t.Errorf("containers were touched: %v", host.calls)
		}
		host.sizes[a.Prefix+"gone_data"] = 4 * mb
	})
	s.h.cloudMeasure(ctx)
	if got := used(lena.TenantId); got != 145 {
		t.Errorf("after the cleanup: %d MB", got)
	}
	full(false)

	// Images of a customer who is gone go too.
	host.do(func() { delete(host.containers, b.Prefix+"shop-web-1"); delete(host.usesImage, b.Prefix+"shop-web-1") })
	pull(b, "sha256:new", 48*time.Hour)
	if _, err := s.db.Exec(sqlFor(s.db, `DELETE FROM cloud_images WHERE slot_env_id = ?`), a.EnvID); err != nil {
		t.Fatal(err)
	}
	s.h.cloudMeasure(ctx)
	host.do(func() {
		if host.images["sha256:new"] != 0 || host.images["sha256:used"] == 0 || host.images["sha256:operator"] == 0 {
			t.Errorf("images left: %v", host.images)
		}
	})
}

// A host that is nearly full gets no new stacks.
func TestCloudHostNearlyFull(t *testing.T) {
	s := newStackCloud(t, 10, 10)
	_, jana := s.order(t, cloudOrder("lena"))
	free := map[string]uint64{"env-cloudhost-1": 15 << 30, "env-cloudhost-2": 30 << 30}
	s.h.opts.Cloud.Disk = func(id string) (uint64, uint64, bool) { return free[id], 1 << 40, true }
	s.h.cloudMeasure(context.Background())
	var one api.StackDetail
	for _, n := range []string{"one", "two"} {
		st, code, e := s.stack(t, jana, n)
		if code != 201 || s.slot(t, st.EnvironmentId).HostEnvID != "env-cloudhost-2" {
			t.Errorf("%s: %d %+v", n, code, e)
		}
		one = st
	}
	if s.h.cloud.slots.told["host_disk:env-cloudhost-1"].IsZero() || !s.h.cloud.slots.told["host_disk:env-cloudhost-2"].IsZero() {
		t.Error("the operator was not told about the right host")
	}
	free["env-cloudhost-2"] = 1 << 30
	s.h.cloudMeasure(context.Background())
	if _, code, e := s.stack(t, jana, "three"); code != 503 || e.Code != "cloud_full" {
		t.Errorf("no host has space: %d %+v", code, e)
	} else {
		noHostSecrets(t, "cloud_full", asJSON(e))
	}
	// Nor does a backup come back there: the state before needs space too.
	bid := uuid.NewString()
	if err := s.db.AddCloudBackup(context.Background(), store.CloudBackup{ID: bid, StackID: *one.Id, TenantID: s.slot(t, one.EnvironmentId).TenantID,
		RepositoryID: "gone", SnapshotID: "snap", Status: store.CloudBackupOK, CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	restore := func(want int, code string) {
		t.Helper()
		var e api.Error
		if got := jana.do("POST", "/stacks/"+*one.Id+"/cloud-backups/"+bid+"/restore", nil, &e); got != want || e.Code != code {
			t.Errorf("restore: %d %+v", got, e)
		}
	}
	restore(503, "cloud_disk_low")
	free["env-cloudhost-2"] = 30 << 30 // seen at once
	restore(410, "backup_gone")
	free["env-cloudhost-2"] = 1 << 30
	s.h.cloudMeasure(context.Background())
	free["env-cloudhost-1"] = 25 << 30
	s.h.cloudMeasure(context.Background())
	if st, code, e := s.stack(t, jana, "three"); code != 201 || s.slot(t, st.EnvironmentId).HostEnvID != "env-cloudhost-1" {
		t.Errorf("there is space again: %d %+v", code, e)
	}
}

// A host that cannot tell how much its customers use holds up neither the
// others nor its own cleanup, and the operator hears of it.
func TestCloudMeasureSlowHost(t *testing.T) {
	const mb = 1 << 20
	s := newStackCloud(t, 1, 1)
	ctx := store.Unscoped(context.Background())
	_, jana := s.order(t, cloudOrder("lena"))
	slow, fast := s.hosts["env-cloudhost-1"], s.hosts["env-cloudhost-2"]
	wait := make(chan struct{})
	slow.do(func() { slow.dfWait, slow.images = wait, map[string]int64{"sha256:old": 60 * mb} })
	var a, b store.CloudSlot
	for _, n := range []string{"one", "two"} {
		st, code, e := s.stack(t, jana, n)
		if code != 201 {
			t.Fatalf("%s: %d %+v", n, code, e)
		}
		sl := s.slot(t, st.EnvironmentId)
		s.hosts[sl.HostEnvID].add(sl.Prefix, n)
		if sl.HostEnvID == "env-cloudhost-1" {
			a = sl
		} else {
			b = sl
			fast.do(func() { fast.sizes = map[string]int64{sl.Prefix + n + "_data": 7 * mb} })
		}
	}
	if a.EnvID == "" || b.EnvID == "" {
		t.Fatal("both stacks on one host")
	}
	if err := s.db.AddCloudImage(ctx, a.EnvID, "docker.io/library/old:1", "sha256:old", time.Now().Add(-48*time.Hour)); err != nil {
		t.Fatal(err)
	}
	use := func(env string) (int64, bool) {
		list, err := s.db.ListCloudUse(ctx, "")
		if err != nil {
			t.Fatal(err)
		}
		for _, u := range list {
			if u.SlotEnvID == env {
				return u.DiskMB, true
			}
		}
		return 0, false
	}
	done := make(chan struct{})
	go func() { defer close(done); s.h.cloudMeasure(ctx) }()
	waitFor(t, func() bool { n, ok := use(b.EnvID); return ok && n == 7 })
	waitFor(t, func() bool { slow.mu.Lock(); defer slow.mu.Unlock(); return slow.images["sha256:old"] == 0 })
	// The next round does not wait for it either.
	fast.do(func() { fast.sizes[b.Prefix+"two_data"], fast.sizes[b.Prefix+"one_data"] = 9*mb, 9*mb })
	s.h.cloudMeasure(ctx)
	if n, _ := use(b.EnvID); n != 9 {
		t.Errorf("the other host: %d MB", n)
	}
	slow.do(func() { slow.dfBroken, slow.dfWait = true, nil })
	close(wait)
	<-done
	told := func() bool { return !s.h.cloud.slots.told["measure:env-cloudhost-1"].IsZero() }
	for range cloudMeasureTellAfter - 1 {
		if told() {
			t.Error("told too early")
		}
		s.h.cloudMeasure(ctx)
	}
	if !told() || !s.h.cloud.slots.told["measure:env-cloudhost-2"].IsZero() {
		t.Error("the operator was not told about the right host")
	}
	if _, ok := use(a.EnvID); ok {
		t.Error("a value for a host that did not answer")
	}
	warning := func() string {
		var o api.CloudHostOverview
		s.admin.do("GET", "/cloud/hosts", nil, &o)
		for _, x := range o.Hosts {
			if x.EnvironmentId == "env-cloudhost-1" {
				return deref(x.Warning)
			}
		}
		return "no host"
	}
	if w := warning(); !strings.Contains(w, "nicht messen") {
		t.Errorf("warning: %q", w)
	}
	slow.do(func() { slow.dfBroken = false })
	s.h.cloudMeasure(ctx)
	if w := warning(); strings.Contains(w, "nicht messen") {
		t.Errorf("warning: %q", w)
	}
}

// Too few networks: a single customer could use them up.
func TestCloudHostNetworks(t *testing.T) {
	s := newStackCloud(t, 10)
	e, err := s.db.GetEnvironment(store.Unscoped(context.Background()), "env-cloudhost-1")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.h.opts.Docker.AddRemote(e.ID, s.h.cloudHostDial(e.ID)); err != nil {
		t.Fatal(err)
	}
	few := func() bool {
		return slices.ContainsFunc(s.h.checkCloudHost(context.Background(), e).problems, func(p api.CloudMessage) bool {
			return p.Code == "check_networks" && p.Params["count"] == "31" && p.Params["min"] == "256" && strings.Contains(p.Text, "31 Netze")
		})
	}
	if !few() {
		t.Errorf("only the pools of Docker: %v", s.h.checkCloudHost(context.Background(), e).problems)
	}
	host := s.hosts["env-cloudhost-1"]
	host.do(func() { host.pools = []map[string]any{{"Base": "10.200.0.0/14", "Size": 24}} })
	if few() {
		t.Error("1024 networks")
	}
}
