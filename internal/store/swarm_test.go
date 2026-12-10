package store

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestSwarmStacks(t *testing.T) {
	eachDB(t, func(t *testing.T, db *DB) {
		ctx := context.Background()
		now := time.Now().UTC().Truncate(time.Microsecond)
		if err := db.CreateEnvironment(ctx, Environment{ID: "e1", Name: "swarm", Kind: EnvironmentLocal, CreatedAt: now}); err != nil {
			t.Fatal(err)
		}
		if _, err := db.GetSwarmStack(ctx, "e1", "web"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("missing: %v", err)
		}
		rev, err := db.SaveSwarmStackDeploy(ctx, SwarmStack{EnvironmentID: "e1", Name: "web", Compose: "a", DeployedAt: now, DeployedBy: "admin"})
		if err != nil || rev != 1 {
			t.Fatalf("first deploy: %d %v", rev, err)
		}
		rev, err = db.SaveSwarmStackDeploy(ctx, SwarmStack{EnvironmentID: "e1", Name: "web", Compose: "b", Env: "X=1", DeployedAt: now.Add(time.Minute), DeployedBy: "bob"})
		if err != nil || rev != 2 {
			t.Fatalf("second deploy: %d %v", rev, err)
		}
		s, err := db.GetSwarmStack(ctx, "e1", "web")
		if err != nil || s.Compose != "b" || s.Env != "X=1" || s.Revision != 2 || s.DeployedBy != "bob" || !s.DeployedAt.Equal(now.Add(time.Minute)) {
			t.Fatalf("get: %+v %v", s, err)
		}
		if _, err := db.SaveSwarmStackDeploy(ctx, SwarmStack{EnvironmentID: "e1", Name: "db", Compose: "c", DeployedAt: now, DeployedBy: "admin"}); err != nil {
			t.Fatal(err)
		}
		list, err := db.ListSwarmStacks(ctx, "e1")
		if err != nil || len(list) != 2 || list[0].Name != "db" {
			t.Fatalf("list: %+v %v", list, err)
		}
		if err := db.DeleteSwarmStack(ctx, "e1", "web"); err != nil {
			t.Fatal(err)
		}
		if list, _ := db.ListSwarmStacks(ctx, "e1"); len(list) != 1 {
			t.Fatalf("after delete: %+v", list)
		}
	})
}
