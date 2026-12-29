package store

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"
)

// Every table that names an environment has one decision about what moving a
// stack to another place does with it.
func TestCloudMoveCoversEveryTable(t *testing.T) {
	eachDB(t, func(t *testing.T, db *DB) {
		ctx := context.Background()
		tables, _ := schemaOf(t)
		decided := map[string]int{}
		for _, m := range []map[string]string{moveReferences, moveSpecial, moveKeeps} {
			for tb := range m {
				decided[tb]++
			}
		}
		for _, tb := range append(slices.Clone(moveWithStack), moveWithPlace...) {
			if decided[tb] == 0 || slices.Contains(moveWithStack, tb) && slices.Contains(moveWithPlace, tb) {
				decided[tb] = 1
			} else {
				decided[tb]++
			}
		}
		for _, tb := range tables {
			cols, err := db.Columns(ctx, tb)
			if err != nil {
				t.Fatal(err)
			}
			names := slices.ContainsFunc(cols, func(c Column) bool {
				return slices.Contains([]string{"environment_id", "env_id", "environments", "hosts", "slot_env_id", "host_env_id", "second_environment_id", "source_env_id", "target_env_id"}, c.Name)
			})
			if want := map[bool]int{true: 1}[names]; decided[tb] != want {
				t.Errorf("%s has %d decisions in cloud_moves.go, want %d", tb, decided[tb], want)
			}
		}
	})
}

func moveFixture(t *testing.T, db *DB) (from, to CloudSlot, now time.Time) {
	t.Helper()
	ctx := context.Background()
	now = cloudFixture(t, db, -1, "ta")
	cloudHostFixture(t, db, "h1", 4)
	cloudHostFixture(t, db, "h2", 2)
	var err error
	if from, err = db.PlaceCloudStack(ctx, "ta", []string{"h1"}, 1, now); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"shop", "blog"} {
		if err := db.CreateStack(ctx, Stack{ID: "id-" + n, EnvironmentID: from.EnvID, Name: n, CreatedAt: now}); err != nil {
			t.Fatal(err)
		}
	}
	if to, err = db.PlaceCloudStack(ctx, "ta", []string{"h2"}, 1, now); err != nil {
		t.Fatal(err)
	}
	return from, to, now
}

func moveItem(t *testing.T, db *DB, name string, from CloudSlot, phase string, now time.Time) CloudMoveItem {
	t.Helper()
	ctx := context.Background()
	it := CloudMoveItem{ID: "item-" + name, MoveID: "move-" + name, TenantID: "ta", Label: "Kunde ta / " + name, SourceEnv: from.EnvID, Phase: CloudMoveQueued,
		Stacks: []CloudMoveStackRef{{ID: "id-" + name, Name: name}}}
	if err := db.CreateCloudMove(ctx, CloudMove{ID: it.MoveID, Kind: CloudMoveStack, HostID: "h1", HostName: "H1", Status: CloudMoveRunning, CreatedAt: now,
		Items: []CloudMoveItem{it}}); err != nil {
		t.Fatal(err)
	}
	it.Phase, it.TargetHost, it.Detail = phase, "h2", "{}"
	if err := db.SaveCloudMoveItem(ctx, it); err != nil {
		t.Fatal(err)
	}
	return it
}

func TestCommitCloudMove(t *testing.T) {
	eachDB(t, func(t *testing.T, db *DB) {
		ctx := context.Background()
		from, to, now := moveFixture(t, db)
		run := func(q string, args ...any) {
			t.Helper()
			if _, err := db.ExecContext(ctx, db.q(q), args...); err != nil {
				t.Fatalf("%s: %v", q, err)
			}
		}
		env := func(q string, args ...any) string {
			t.Helper()
			var s string
			if err := db.QueryRowContext(ctx, db.q(q), args...).Scan(&s); err != nil {
				t.Fatalf("%s: %v", q, err)
			}
			switch s {
			case from.EnvID:
				return "from"
			case to.EnvID:
				return "to"
			}
			return s
		}
		for _, n := range []string{"shop", "blog"} {
			run(`INSERT INTO proxy_routes (id, environment_id, kind, hostname, target_kind, target_project, created_at, updated_at) VALUES (?, ?, 'http', ?, 'service', ?, 1, 1)`,
				"route-"+n, from.EnvID, n+".example.org", n)
			run(`INSERT INTO schedules (id, name, job_type, environment_id, target, cron, created_by, created_at, updated_at) VALUES (?, 'n', 'stack_update', ?, ?, '1 1 * * *', 'x', 1, 1)`,
				"update-"+n, from.EnvID, `{"stackId":"id-`+n+`"}`)
			run(`INSERT INTO schedules (id, name, job_type, environment_id, target, cron, created_by, created_at, updated_at) VALUES (?, 'n', 'container_exec', ?, ?, '1 1 * * *', 'x', 1, 1)`,
				"exec-"+n, from.EnvID, `{"container":"`+n+`-web-1","cmd":["x"]}`)
			run(`INSERT INTO jobs (id, type, environment_id, target, status, run_after, created_by, actor_type, created_at) VALUES (?, 'stack_update', ?, ?, 'queued', 1, 'x', 'user', 1)`,
				"job-"+n, from.EnvID, `{"stackId":"id-`+n+`"}`)
			if err := db.HoldCloudContainer(ctx, CloudHold{EnvID: from.EnvID, ContainerID: "old-" + n, Project: n, Running: true, HeldAt: now}); err != nil {
				t.Fatal(err)
			}
		}
		run(`INSERT INTO schedules (id, name, job_type, environment_id, target, cron, created_by, created_at, updated_at) VALUES ('all', 'n', 'image_update_check', ?, '{}', '2 2 * * *', 'x', 1, 1)`, from.EnvID)
		run(`INSERT INTO alert_rules (id, tenant_id, name, metric, threshold, environments, created_at, updated_at) VALUES ('a', 'ta', 'n', 'uptime_down', 1, ?, 1, 1)`, `["`+from.EnvID+`"]`)
		run(`INSERT INTO tenant_settings (tenant_id, key, value) VALUES ('ta', 'assistant.config', ?)`, `{"access":"read","environments":["`+from.EnvID+`"]}`)
		run(`INSERT INTO roles (name, created_at, updated_at) VALUES ('r', 1, 1)`)
		run(`INSERT INTO role_bindings (id, subject_type, subject_id, role, environment_id, created_at, tenant_id) VALUES ('b', 'user', 'u', 'r', ?, 1, 'ta')`, from.EnvID)
		run(`INSERT INTO image_update_checks (environment_id, image_ref, status, checked_at) VALUES (?, 'alpine:3.22', 'update', 1)`, from.EnvID)

		it := moveItem(t, db, "shop", from, CloudMoveStart, now)
		c := CloudMoveCommit{Item: it, ToEnv: to.EnvID, Containers: []string{"shop-web-1"}, Images: []string{"alpine:3.22"}, At: now,
			Holds:   []CloudHold{{EnvID: to.EnvID, ContainerID: "new-shop", Project: "shop", Running: true, HeldAt: now}},
			Cleanup: CloudCleanup{ID: "c1", Kind: CloudCleanupMoved, HostEnvID: "h1", TenantID: "ta", Prefix: from.Prefix, CreatedAt: now, Detail: `{"projects":["` + from.Prefix + `shop"]}`}}
		// Another stack is still there: the place cannot go, and nothing happened.
		c.DropSource = true
		if err := db.CommitCloudMove(ctx, c); !errors.Is(err, ErrCloudHostInUse) {
			t.Fatalf("dropping a place in use: %v", err)
		}
		if got := env(`SELECT environment_id FROM stacks WHERE id = 'id-shop'`); got != "from" {
			t.Fatalf("half a move: %s", got)
		}
		c.DropSource = false
		if err := db.CommitCloudMove(ctx, c); err != nil {
			t.Fatal(err)
		}
		if err := db.CommitCloudMove(ctx, c); !errors.Is(err, ErrNotFound) {
			t.Errorf("twice: %v", err)
		}
		for q, want := range map[string]string{
			`SELECT environment_id FROM stacks WHERE id = 'id-shop'`:                                      "to",
			`SELECT environment_id FROM stacks WHERE id = 'id-blog'`:                                      "from",
			`SELECT environment_id FROM proxy_routes WHERE id = 'route-shop'`:                             "to",
			`SELECT environment_id FROM proxy_routes WHERE id = 'route-blog'`:                             "from",
			`SELECT environment_id FROM schedules WHERE id = 'update-shop'`:                               "to",
			`SELECT environment_id FROM schedules WHERE id = 'update-blog'`:                               "from",
			`SELECT environment_id FROM schedules WHERE id = 'exec-shop'`:                                 "to",
			`SELECT environment_id FROM schedules WHERE id = 'exec-blog'`:                                 "from",
			`SELECT environment_id FROM jobs WHERE id = 'job-shop'`:                                       "to",
			`SELECT environment_id FROM jobs WHERE id = 'job-blog'`:                                       "from",
			`SELECT environment_id FROM schedules WHERE job_type = 'image_update_check' AND id <> 'all'`:  "to",
			`SELECT environment_id FROM role_bindings WHERE id <> 'b'`:                                    "to",
			`SELECT environment_id FROM image_update_checks WHERE environment_id <> '` + from.EnvID + `'`: "to",
			`SELECT environments FROM alert_rules`:                                                        `["` + from.EnvID + `","` + to.EnvID + `"]`,
			`SELECT value FROM tenant_settings`:                                                           `{"access":"read","environments":["` + from.EnvID + `","` + to.EnvID + `"]}`,
			`SELECT phase FROM cloud_move_items`:                                                          CloudMoveMoved,
		} {
			if got := env(q); got != want {
				t.Errorf("%s: %s, want %s", q, got, want)
			}
		}
		holds, err := db.ListCloudHolds(ctx, "")
		if err != nil || len(holds) != 2 || !slices.ContainsFunc(holds, func(h CloudHold) bool { return h.ContainerID == "new-shop" && h.EnvID == to.EnvID }) ||
			!slices.ContainsFunc(holds, func(h CloudHold) bool { return h.ContainerID == "old-blog" }) {
			t.Errorf("holds: %v %+v", err, holds)
		}

		// The last one: the place goes and leaves nothing behind.
		run(`INSERT INTO terminal_sessions (id, user_id, username, environment_id, container_id, started_at) VALUES ('term', 'u', 'u', ?, 'x', 1)`, from.EnvID)
		it = moveItem(t, db, "blog", from, CloudMoveStart, now)
		c = CloudMoveCommit{Item: it, ToEnv: to.EnvID, Containers: []string{"blog-web-1"}, DropSource: true, At: now}
		if err := db.CommitCloudMove(ctx, c); err != nil {
			t.Fatal(err)
		}
		if _, err := db.GetEnvironment(ctx, from.EnvID); !errors.Is(err, ErrNotFound) {
			t.Errorf("the old place: %v", err)
		}
		for q, want := range map[string]string{
			`SELECT environments FROM alert_rules`:                                       `["` + to.EnvID + `"]`,
			`SELECT value FROM tenant_settings`:                                          `{"access":"read","environments":["` + to.EnvID + `"]}`,
			`SELECT environment_id FROM terminal_sessions`:                               "to",
			`SELECT environment_id FROM role_bindings`:                                   "to",
			`SELECT environment_id FROM schedules WHERE job_type = 'image_update_check'`: "to",
			`SELECT environment_id FROM schedules WHERE id = 'exec-blog'`:                "to",
		} {
			if got := env(q); got != want {
				t.Errorf("%s: %s, want %s", q, got, want)
			}
		}
		var n int
		if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM schedules`).Scan(&n); err != nil || n != 5 {
			t.Errorf("%d schedules: %v", n, err)
		}
		if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM role_bindings`).Scan(&n); err != nil || n != 1 {
			t.Errorf("%d bindings: %v", n, err)
		}
	})
}

// Places on the way count, and a host nobody can reach may go.
func TestCloudMovePlaces(t *testing.T) {
	eachDB(t, func(t *testing.T, db *DB) {
		ctx := context.Background()
		from, to, now := moveFixture(t, db)
		it := moveItem(t, db, "shop", from, CloudMovePrepare, now)
		if err := db.CreateStack(ctx, Stack{ID: "x", EnvironmentID: to.EnvID, Name: "x", CreatedAt: now}); err != nil {
			t.Fatal(err)
		}
		if err := db.CreateStack(ctx, Stack{ID: "y", EnvironmentID: to.EnvID, Name: "y", CreatedAt: now}); !errors.Is(err, ErrCloudFull) {
			t.Errorf("the place of the move is given away: %v", err)
		}
		if _, err := db.PlaceCloudStack(ctx, "ta", []string{"h2"}, 1, now); !errors.Is(err, ErrCloudFull) {
			t.Errorf("placing: %v", err)
		}
		for _, h := range []string{"h1", "h2"} {
			if _, err := db.RemoveCloudHost(ctx, h, true); !errors.Is(err, ErrCloudHostInUse) {
				t.Errorf("%s goes during a move: %v", h, err)
			}
		}
		if ok, err := db.DropEmptySlot(ctx, to.EnvID); ok || err != nil {
			t.Errorf("a place in use: %v %v", ok, err)
		}
		if err := db.CommitCloudMove(ctx, CloudMoveCommit{Item: it, ToEnv: to.EnvID, At: now, Cleanup: CloudCleanup{ID: "c", Kind: CloudCleanupLost, HostEnvID: "h1",
			TenantID: "ta", Prefix: from.Prefix, CreatedAt: now, Detail: "{}"}}); err != nil {
			t.Fatal(err)
		}
		if err := db.DeleteStack(ctx, "id-blog"); err != nil {
			t.Fatal(err)
		}
		if _, err := db.RemoveCloudHost(ctx, "h1", false); !errors.Is(err, ErrCloudHostInUse) {
			t.Errorf("with an open removal: %v", err)
		}
		if _, err := db.RemoveCloudHost(ctx, "h1", true); err != nil {
			t.Errorf("a host that is gone: %v", err)
		}
		if l, err := db.ListCloudCleanups(ctx); err != nil || len(l) != 1 {
			t.Errorf("the removal waits for the host: %v %+v", err, l)
		}
		// The customer goes: also from where their stacks had been.
		if err := db.PurgeTenant(ctx, "ta", now); err != nil {
			t.Fatal(err)
		}
		l, err := db.ListCloudCleanups(ctx)
		if err != nil || len(l) != 2 || slices.ContainsFunc(l, func(c CloudCleanup) bool { return c.Kind != CloudCleanupObjects || c.Project != "" }) {
			t.Errorf("after the end: %v %+v", err, l)
		}
		if m, err := db.GetCloudMove(ctx, "move-shop"); err != nil || len(m.Items) != 0 {
			t.Errorf("the journal still names the customer: %v %+v", err, m)
		}
	})
}
