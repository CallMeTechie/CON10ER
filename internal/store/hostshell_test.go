package store

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestHostShellStore(t *testing.T) {
	eachDB(t, func(t *testing.T, db *DB) {
		ctx := context.Background()
		now := time.Now().UTC().Truncate(time.Microsecond)
		if err := db.CreateEnvironment(ctx, Environment{ID: "e1", Name: "edge", Kind: EnvironmentAgent, CreatedAt: now}); err != nil {
			t.Fatal(err)
		}
		if e, _ := db.GetEnvironment(ctx, "e1"); e.HostShellEnabled {
			t.Fatal("enabled by default")
		}
		if err := db.SetHostShellEnabled(ctx, "e1", true); err != nil {
			t.Fatal(err)
		}
		if e, _ := db.GetEnvironment(ctx, "e1"); !e.HostShellEnabled {
			t.Fatal("not enabled")
		}
		if err := db.SetHostShellEnabled(ctx, "nope", true); !errors.Is(err, ErrNotFound) {
			t.Fatalf("unknown env: %v", err)
		}
		for _, ts := range []TerminalSession{
			{ID: "t1", UserID: "u", Username: "u", EnvironmentID: "e1", ContainerID: "c", ContainerName: "c", Command: "sh", StartedAt: now},
			{ID: "t2", Kind: TerminalHost, UserID: "u", Username: "u", EnvironmentID: "e1", Command: "host-shell", StartedAt: now.Add(time.Second)},
		} {
			if err := db.CreateTerminalSession(ctx, ts); err != nil {
				t.Fatal(err)
			}
		}
		list, err := db.ListTerminalSessions(ctx, 10)
		if err != nil || len(list) != 2 || list[0].Kind != TerminalHost || list[1].Kind != TerminalContainer {
			t.Fatalf("list: %+v %v", list, err)
		}
	})
}
