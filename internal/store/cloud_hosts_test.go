package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

func cloudFixture(t *testing.T, db *DB, limit int, tenants ...string) time.Time {
	t.Helper()
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Microsecond)
	for _, id := range tenants {
		if err := db.CreateTenant(ctx, Tenant{ID: id, Name: "Kunde " + id, Slug: id, Kind: TenantKindCloud, CreatedAt: now, UpdatedAt: now}); err != nil {
			t.Fatal(err)
		}
		if err := db.CreateCloudTenant(ctx, CloudTenant{TenantID: id, Slug: id, Name: "Kunde " + id, ExternalRef: "ref-" + id, Plan: "start",
			LimitStacks: limit, LimitUsers: 3, State: CloudActive, StateSince: now, CreatedAt: now, UpdatedAt: now}); err != nil {
			t.Fatal(err)
		}
	}
	return now
}

func cloudHostFixture(t *testing.T, db *DB, id string, places int) {
	t.Helper()
	ctx := context.Background()
	if err := db.CreateEnvironment(ctx, Environment{ID: id, Name: "Name " + id, Kind: EnvironmentAgent, CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if err := db.AddCloudHost(ctx, CloudHost{EnvID: id, MaxStacks: places, Isolation: CloudIsolationUserns, CreatedAt: time.Now(), CreatedBy: "admin"}); err != nil {
		t.Fatal(err)
	}
}

func TestCloudPrefix(t *testing.T) {
	a, b := CloudPrefix("tenant-a"), CloudPrefix("tenant-b")
	if a == b || len(a) != 12 || a[0] != 'c' || !strings.HasSuffix(a, "-") || strings.ToLower(a) != a || a != CloudPrefix("tenant-a") {
		t.Errorf("prefixes %q, %q", a, b)
	}
}

func TestPlaceCloudStack(t *testing.T) {
	eachDB(t, func(t *testing.T, db *DB) {
		ctx := context.Background()
		now := cloudFixture(t, db, -1, "ta", "tb")
		if _, err := db.PlaceCloudStack(ctx, "ta", []string{"h1"}, 1, now); !errors.Is(err, ErrCloudFull) {
			t.Fatalf("without a host: %v", err)
		}
		cloudHostFixture(t, db, "h1", 4)
		cloudHostFixture(t, db, "h2", 2)
		if err := db.AddCloudHost(ctx, CloudHost{EnvID: "h1", MaxStacks: 1, Isolation: "userns", CreatedAt: now}); !errors.Is(err, ErrConflict) {
			t.Errorf("marking twice: %v", err)
		}
		add := func(tenant string, online ...string) string {
			t.Helper()
			sl, err := db.PlaceCloudStack(ctx, tenant, online, 1, now)
			if err != nil {
				t.Fatal(err)
			}
			n := 0
			_ = db.QueryRowContext(ctx, `SELECT COUNT(*) FROM stacks`).Scan(&n)
			if err := db.CreateStack(ctx, Stack{ID: fmt.Sprintf("s%d", n), EnvironmentID: sl.EnvID, Name: fmt.Sprintf("s%d", n), CreatedAt: now}); err != nil {
				t.Fatal(err)
			}
			return sl.HostEnvID
		}
		// Smallest share: h1 (0/4), then h2 (0/2), then h1 (1/4 < 1/2), h1 (2/4 = 1/2 by ID).
		for i, want := range []string{"h1", "h2", "h1", "h1"} {
			if got := add("ta", "h1", "h2"); got != want {
				t.Errorf("stack %d on %s, want %s", i, got, want)
			}
		}
		// Offline hosts and drained hosts take nothing.
		if got := add("tb", "h1"); got != "h1" {
			t.Errorf("placed on the offline host %s", got)
		}
		if err := db.UpdateCloudHost(ctx, "h2", 2, true); err != nil {
			t.Fatal(err)
		}
		if _, err := db.PlaceCloudStack(ctx, "tb", []string{"h1", "h2"}, 1, now); !errors.Is(err, ErrCloudFull) {
			t.Errorf("full and drained: %v", err)
		}
		slots, err := db.ListCloudSlots(ctx, "ta")
		if err != nil || len(slots) != 2 {
			t.Fatalf("slots of ta: %+v, %v", slots, err)
		}
		// Slots are named alike, belong to the customer and are no hosts.
		envs, err := db.ListEnvironments(WithTenant(ctx, "ta"))
		if err != nil || len(envs) != 2 {
			t.Fatalf("environments: %+v, %v", envs, err)
		}
		for _, e := range envs {
			if e.Name != CloudSlotName || e.Kind != EnvironmentCloud || e.DockerHost != "" {
				t.Errorf("slot = %+v", e)
			}
		}
		if hosts, err := db.ListHosts(WithTenant(ctx, "ta")); err != nil || len(hosts) != 0 {
			t.Errorf("hosts of a customer: %+v, %v", hosts, err)
		}
		u, err := db.CloudUsageOf(ctx, "ta")
		if err != nil || u.Hosts != 0 || u.Stacks != 4 || u.CloudStacks != 4 {
			t.Errorf("usage = %+v, %v", u, err)
		}
		all, err := db.TenantUsages(ctx)
		if err != nil || all["ta"].Hosts != 0 || all["ta"].Stacks != 4 {
			t.Errorf("tenant usage = %+v, %v", all["ta"], err)
		}
		hosts, err := db.ListCloudHosts(ctx)
		if err != nil || len(hosts) != 2 || hosts[0].Stacks != 4 || hosts[0].Tenants != 2 || hosts[1].Stacks != 1 || !hosts[1].Drain {
			t.Errorf("cloud hosts = %+v, %v", hosts, err)
		}
		// Only empty hosts can be removed; empty slots go with them.
		if _, err := db.RemoveCloudHost(ctx, "h2", false); !errors.Is(err, ErrCloudHostInUse) {
			t.Errorf("removing a used host: %v", err)
		}
		if err := db.DeleteEnvironment(ctx, "h2"); err == nil {
			t.Error("the environment of a cloud host was deleted")
		}
		if err := db.DeleteStack(ctx, "s1"); err != nil {
			t.Fatal(err)
		}
		if gone, err := db.RemoveCloudHost(ctx, "h2", false); err != nil || len(gone) != 1 {
			t.Errorf("removing an empty host: %v, %v", gone, err)
		}
		if ok, err := db.IsCloudHost(ctx, "h2"); err != nil || ok {
			t.Errorf("still a cloud host: %v", err)
		}
		if _, err := db.GetEnvironment(ctx, "h2"); err != nil {
			t.Errorf("the environment itself: %v", err)
		}
	})
}

// Parallel stacks never exceed the plan or the places of a host.
func TestCloudStackLimitsParallel(t *testing.T) {
	eachDB(t, func(t *testing.T, db *DB) {
		ctx := context.Background()
		now := cloudFixture(t, db, 3, "ta", "tb", "tc")
		cloudHostFixture(t, db, "h1", 5)
		if err := db.CreateEnvironment(ctx, Environment{ID: "own", Name: "eigen", Kind: EnvironmentAgent, CreatedAt: now, TenantID: "ta"}); err != nil {
			t.Fatal(err)
		}
		var (
			wg          sync.WaitGroup
			mu          sync.Mutex
			limit, full int
		)
		for i := range 24 {
			tenant := []string{"ta", "tb", "tc"}[i%3]
			wg.Go(func() {
				env := "own"
				if tenant != "ta" || i%2 == 0 {
					sl, err := db.PlaceCloudStack(ctx, tenant, []string{"h1"}, 1, now)
					if errors.Is(err, ErrCloudFull) {
						mu.Lock()
						full++
						mu.Unlock()
						return
					}
					if err != nil {
						t.Error(err)
						return
					}
					env = sl.EnvID
				}
				err := db.CreateStack(ctx, Stack{ID: fmt.Sprintf("s%d", i), EnvironmentID: env, Name: fmt.Sprintf("s%d", i), CreatedAt: now})
				var le *StackLimitError
				mu.Lock()
				defer mu.Unlock()
				switch {
				case errors.As(err, &le):
					limit++
					if le.Used != 3 || le.Tenant.LimitStacks != 3 {
						t.Errorf("limit error = %+v", le)
					}
				case errors.Is(err, ErrCloudFull):
					full++
				case err != nil:
					t.Error(err)
				}
			})
		}
		wg.Wait()
		for _, tenant := range []string{"ta", "tb", "tc"} {
			u, err := db.CloudUsageOf(ctx, tenant)
			if err != nil || u.Stacks > 3 {
				t.Errorf("%s has %d stacks, %v", tenant, u.Stacks, err)
			}
			if sl, _ := db.ListCloudSlots(ctx, tenant); len(sl) > 1 {
				t.Errorf("%s has %d slots on one host", tenant, len(sl))
			}
		}
		h, err := db.GetCloudHost(ctx, "h1")
		if err != nil || h.Stacks > 5 {
			t.Errorf("host carries %d of 5, %v", h.Stacks, err)
		}
		if limit+full == 0 {
			t.Error("nothing was refused")
		}
		// A smaller plan leaves what is there and refuses more.
		c, _ := db.GetCloudTenant(ctx, "ta")
		c.LimitStacks = 1
		if err := db.UpdateCloudTenant(ctx, c); err != nil {
			t.Fatal(err)
		}
		if err := db.InTx(ctx, func(tx *sql.Tx) error { return db.CheckTenantStacks(ctx, tx, DefaultTenantID, 1000) }); err != nil {
			t.Errorf("the default tenant has no plan: %v", err)
		}
	})
}

func TestCloudImagesBackupsNotices(t *testing.T) {
	eachDB(t, func(t *testing.T, db *DB) {
		ctx := context.Background()
		now := cloudFixture(t, db, -1, "ta", "tb")
		cloudHostFixture(t, db, "h1", 50)
		a, err := db.PlaceCloudStack(ctx, "ta", []string{"h1"}, 1, now)
		if err != nil {
			t.Fatal(err)
		}
		b, err := db.PlaceCloudStack(ctx, "tb", []string{"h1"}, 1, now)
		if err != nil {
			t.Fatal(err)
		}
		for range 2 { // again: the newer image wins
			if err := db.AddCloudImage(ctx, a.EnvID, "nginx:1", "sha256:abc", now); err != nil {
				t.Fatal(err)
			}
		}
		for ref, want := range map[string]bool{"nginx:1": true, "sha256:abc": true, "redis:7": false} {
			if ok, err := db.CloudImageAllowed(ctx, a.EnvID, ref); err != nil || ok != want {
				t.Errorf("%s allowed = %v, %v", ref, ok, err)
			}
		}
		if ok, _ := db.CloudImageAllowed(ctx, b.EnvID, "nginx:1"); ok {
			t.Error("the image of another customer is allowed")
		}
		if err := db.CreateStack(ctx, Stack{ID: "s1", EnvironmentID: a.EnvID, Name: "fotos", CreatedAt: now}); err != nil {
			t.Fatal(err)
		}
		if first, err := db.SetCloudNotice(ctx, "s1", "memory", 1, 2, now); err != nil || !first {
			t.Errorf("first notice: %v, %v", first, err)
		}
		if first, err := db.SetCloudNotice(ctx, "s1", "memory", 2, 2, now); err != nil || first {
			t.Errorf("second notice: %v, %v", first, err)
		}
		if l, err := db.ListCloudNotices(ctx, "ta"); err != nil || len(l) != 1 || l[0].Value != 2 || l[0].StackName != "fotos" || l[0].TenantName != "Kunde ta" {
			t.Errorf("notices = %+v, %v", l, err)
		}
		if l, _ := db.ListCloudNotices(ctx, "tb"); len(l) != 0 {
			t.Errorf("notices of another customer: %+v", l)
		}
		old := now.Add(-8 * 24 * time.Hour)
		for i, at := range []time.Time{old, now} {
			if err := db.AddCloudBackup(ctx, CloudBackup{ID: fmt.Sprint(i), StackID: "s1", TenantID: "ta", RepositoryID: "r1", SnapshotID: "snap",
				Volumes: []string{"fotos_data"}, Status: CloudBackupOK, CreatedAt: at}); err != nil {
				t.Fatal(err)
			}
		}
		if l, err := db.ListOldCloudBackups(ctx, now.Add(-7*24*time.Hour)); err != nil || len(l) != 1 || l[0].ID != "0" || l[0].Volumes[0] != "fotos_data" {
			t.Errorf("old backups = %+v, %v", l, err)
		}
		// The last good backup of a stack stays, however old it is.
		ids := func(before time.Time) (out string) {
			l, err := db.ListOldCloudBackups(ctx, before)
			if err != nil {
				t.Fatal(err)
			}
			for _, b := range l {
				out += b.ID + " "
			}
			return out
		}
		for i, b := range []CloudBackup{{StackID: "s1", Status: CloudBackupFailed, CreatedAt: now.Add(time.Hour)},
			{StackID: "s1", Status: CloudBackupOK, CreatedAt: now.Add(2 * time.Hour)}, // without volumes
			{StackID: "gone", Status: CloudBackupOK, SnapshotID: "snap", CreatedAt: old}} {
			b.ID, b.TenantID, b.RepositoryID = fmt.Sprint("x", i), "ta", "r1"
			if err := db.AddCloudBackup(ctx, b); err != nil {
				t.Fatal(err)
			}
		}
		if got := ids(now.Add(30 * 24 * time.Hour)); got != "x1 x0 0 x2 " {
			t.Errorf("old backups: %q, all but 1", got)
		}
		for i := range 3 {
			if err := db.DeleteCloudBackup(ctx, fmt.Sprint("x", i)); err != nil {
				t.Fatal(err)
			}
		}
		if l, err := db.LastCloudBackups(ctx, "ta"); err != nil || !l["s1"].Equal(now) {
			t.Errorf("last backups = %v, %v", l, err)
		}
		for _, r := range []CloudRepo{{TenantID: "ta", RepositoryID: "r1", Password: []byte("one"), CreatedAt: now},
			{TenantID: "ta", RepositoryID: "r1", Password: []byte("two"), CreatedAt: now}, {TenantID: "tb", RepositoryID: "r1", Password: []byte("three"), CreatedAt: now}} {
			if err := db.AddCloudRepo(ctx, r); err != nil {
				t.Fatal(err)
			}
		}
		if err := db.MarkCloudRepoInitialized(ctx, "ta", "r1", now); err != nil {
			t.Fatal(err)
		}
		if r, err := db.GetCloudRepo(ctx, "ta", "r1"); err != nil || string(r.Password) != "one" || r.InitializedAt == nil {
			t.Errorf("repository = %+v, %v", r, err)
		}
		if r, err := db.GetCloudRepo(ctx, "tb", "r1"); err != nil || string(r.Password) != "three" || r.InitializedAt != nil {
			t.Errorf("repository of another customer = %+v, %v", r, err)
		}
		// Deleting the customer leaves the work that is still to do.
		if err := db.PurgeTenant(ctx, "ta", now); err != nil {
			t.Fatal(err)
		}
		if _, err := db.GetCloudRepo(ctx, "ta", "r1"); err != nil {
			t.Errorf("the password has to stay until the backups are gone: %v", err)
		}
		if err := db.DeleteCloudRepo(ctx, "ta", "r1"); err != nil {
			t.Error(err)
		}
		if _, err := db.GetCloudRepo(ctx, "ta", "r1"); !errors.Is(err, ErrNotFound) {
			t.Errorf("after deleting: %v", err)
		}
		l, err := db.ListCloudCleanups(ctx)
		if err != nil || len(l) != 2 {
			t.Fatalf("cleanups = %+v, %v", l, err)
		}
		for _, c := range l {
			if c.TenantID != "ta" || c.Label != DeletedCloudName("ta") ||
				(c.Kind == CloudCleanupObjects && (c.HostEnvID != "h1" || c.Prefix != a.Prefix)) ||
				(c.Kind == CloudCleanupBackups && c.RepositoryID != "r1") {
				t.Errorf("cleanup = %+v", c)
			}
			if err := db.FailCloudCleanup(ctx, c.ID, "offline", now); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := db.RemoveCloudHost(ctx, "h1", false); !errors.Is(err, ErrCloudHostInUse) {
			t.Errorf("removing a host with unfinished work: %v", err)
		}
		if l, _ = db.ListCloudCleanups(ctx); l[0].Attempts != 1 || l[0].LastError != "offline" || l[0].LastTryAt == nil {
			t.Errorf("after a try: %+v", l[0])
		}
		if err := db.DeleteCloudCleanup(ctx, l[0].ID); err != nil {
			t.Fatal(err)
		}
	})
}

// Migration 79 up, down and up again with rows in it: customers keep their
// limits, their places go on the way back.
func TestMigrateCloudStacks(t *testing.T) {
	eachEmptyDB(t, func(t *testing.T, db *DB) {
		ctx := Unscoped(context.Background())
		p, err := db.migrationProvider()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := p.UpTo(ctx, 79); err != nil {
			t.Fatal(err)
		}
		now := time.Now()
		if err := db.CreateTenant(ctx, Tenant{ID: "t1", Slug: "acme", Name: "Acme", CreatedAt: now, UpdatedAt: now}); err != nil {
			t.Fatal(err)
		}
		if err := db.CreateEnvironment(ctx, Environment{ID: "host", Name: "fsn1", Kind: EnvironmentAgent, CreatedAt: now}); err != nil {
			t.Fatal(err)
		}
		if err := db.AddCloudHost(ctx, CloudHost{EnvID: "host", MaxStacks: 5, Isolation: CloudIsolationUserns, CreatedAt: now}); err != nil {
			t.Fatal(err)
		}
		for _, q := range []string{
			`INSERT INTO environments (id, name, kind, tenant_id, created_at) VALUES ('slot', 'CON10ER Cloud', 'cloud', 't1', 1)`,
			`INSERT INTO cloud_slots (env_id, host_env_id, tenant_id, prefix, created_at) VALUES ('slot', 'host', 't1', 'cabcdefghij-', 1)`,
		} {
			if _, err := db.ExecContext(ctx, q); err != nil {
				t.Fatalf("%s: %v", q, err)
			}
		}
		if _, err := p.DownTo(ctx, 78); err != nil {
			t.Fatal(err)
		}
		var hosts, slots int
		if err := db.QueryRowContext(ctx, `SELECT (SELECT COUNT(*) FROM environments WHERE id = 'host'), (SELECT COUNT(*) FROM environments WHERE kind = 'cloud')`).
			Scan(&hosts, &slots); err != nil || hosts != 1 || slots != 0 {
			t.Fatalf("after down: %v, %d hosts, %d places", err, hosts, slots)
		}
		if _, err := db.ExecContext(ctx, `SELECT limit_hosts FROM cloud_tenants`); err != nil {
			t.Fatal(err)
		}
		if _, err := p.UpTo(ctx, 79); err != nil {
			t.Fatal(err)
		}
		if l, err := db.ListCloudHosts(ctx); err != nil || len(l) != 0 {
			t.Fatalf("up again: %v %+v", err, l)
		}
	})
}

func TestCloudHolds(t *testing.T) {
	eachEmptyDB(t, func(t *testing.T, db *DB) {
		ctx := Unscoped(context.Background())
		if _, err := db.Migrate(ctx, quiet); err != nil {
			t.Fatal(err)
		}
		now := time.Now()
		if err := db.CreateTenant(ctx, Tenant{ID: "t1", Slug: "acme", Name: "Acme", CreatedAt: now, UpdatedAt: now}); err != nil {
			t.Fatal(err)
		}
		if err := db.CreateEnvironment(ctx, Environment{ID: "host", Name: "fsn1", Kind: EnvironmentAgent, CreatedAt: now}); err != nil {
			t.Fatal(err)
		}
		if err := db.AddCloudHost(ctx, CloudHost{EnvID: "host", MaxStacks: 5, Isolation: CloudIsolationUserns, CreatedAt: now}); err != nil {
			t.Fatal(err)
		}
		for _, q := range []string{
			`INSERT INTO environments (id, name, kind, tenant_id, created_at) VALUES ('slot', 'CON10ER Cloud', 'cloud', 't1', 1)`,
			`INSERT INTO cloud_slots (env_id, host_env_id, tenant_id, prefix, created_at) VALUES ('slot', 'host', 't1', 'cabcdefghij-', 1)`,
		} {
			if _, err := db.ExecContext(ctx, q); err != nil {
				t.Fatalf("%s: %v", q, err)
			}
		}
		h := CloudHold{EnvID: "slot", ContainerID: "a", Project: "shop", Running: true, RestartPolicy: "on-failure", RestartRetries: 3, HeldAt: now}
		again := h // the second round sees it stopped and without a policy
		again.Running, again.RestartPolicy, again.RestartRetries = false, "", 0
		late := CloudHold{EnvID: "slot", ContainerID: "b", Project: "shop", HeldAt: now}
		started := late
		started.Running, started.RestartPolicy = true, "always"
		for _, x := range []CloudHold{h, again, late, started} {
			if err := db.HoldCloudContainer(ctx, x); err != nil {
				t.Fatal(err)
			}
		}
		if err := db.FailCloudHold(ctx, "slot", "b"); err != nil {
			t.Fatal(err)
		}
		l, err := db.ListCloudHolds(ctx, "slot")
		if err != nil || len(l) != 2 || !l[0].Running || l[0].RestartPolicy != "on-failure" || l[0].RestartRetries != 3 || l[0].Project != "shop" ||
			!l[1].Running || l[1].RestartPolicy != "always" || l[1].Attempts != 1 {
			t.Fatalf("records: %v %+v", err, l)
		}
		if err := db.DeleteCloudHold(ctx, "slot", "a"); err != nil {
			t.Fatal(err)
		}
		// The rest goes with the place.
		if _, err := db.ExecContext(ctx, `DELETE FROM environments WHERE id = 'slot'`); err != nil {
			t.Fatal(err)
		}
		if l, err := db.ListCloudHolds(ctx, ""); err != nil || len(l) != 0 {
			t.Errorf("after the place: %v %+v", err, l)
		}
		p, err := db.migrationProvider()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := p.DownTo(ctx, 79); err != nil {
			t.Fatal(err)
		}
		if _, err := db.ListCloudHolds(ctx, ""); err == nil {
			t.Error("the table is still there after down")
		}
		if _, err := db.Migrate(ctx, quiet); err != nil {
			t.Fatal(err)
		}
		if _, err := db.ListCloudHolds(ctx, ""); err != nil {
			t.Error(err)
		}
	})
}
