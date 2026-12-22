package server

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/callmetechie/con10er/internal/store"
)

// While a stack is being deleted nothing starts, and afterwards nothing can:
// containers without a stack would be left.
func TestCloudDeleteBlocksDeploy(t *testing.T) {
	s := newStackCloud(t, 10)
	ctx := store.Unscoped(context.Background())
	_, jana := s.order(t, cloudOrder("lena"))
	st, _, _ := s.stack(t, jana, "shop")
	host, sl := s.hosts["env-cloudhost-1"], s.slot(t, st.EnvironmentId)
	host.add(sl.Prefix, "shop")
	row, err := s.db.GetStack(ctx, *st.Id)
	if err != nil {
		t.Fatal(err)
	}
	during, again := 0, 0
	host.do(func() {
		host.onRemove = func() {
			during = jana.do("POST", "/stacks/"+row.ID+"/actions/start", nil, nil)
			again = jana.do("DELETE", "/stacks/"+row.ID, nil, nil)
		}
	})
	if code := jana.do("DELETE", "/stacks/"+row.ID, nil, nil); code != 204 {
		t.Fatalf("delete: %d", code)
	}
	if during != 409 || again != 409 {
		t.Errorf("while it is deleted: start %d, delete %d", during, again)
	}
	// Somebody who read the stack before it was deleted comes too late.
	ran := false
	_, _, err = s.h.startOperation(ctx, row, "deploy", nil, func(context.Context, *liveOp) (*int64, error) { ran = true; return nil, nil })
	if err == nil || errMessage(err) != "Stack nicht gefunden" || ran {
		t.Errorf("deploy of a deleted stack: %v, ran %v", err, ran)
	}
	if s.h.ops.get(row.ID) != nil {
		t.Error("the operation is still taken")
	}
}

// Containers without a stack are found, but nothing that is just being
// created, belongs to a stack or to somebody else.
func TestCloudOrphans(t *testing.T) {
	s := newStackCloud(t, 10)
	ctx := store.Unscoped(context.Background())
	_, jana := s.order(t, cloudOrder("lena"))
	st, _, _ := s.stack(t, jana, "shop")
	host, sl := s.hosts["env-cloudhost-1"], s.slot(t, st.EnvironmentId)
	host.add(sl.Prefix, "shop")
	host.add(sl.Prefix, "lost")
	host.add("cabcdefghij-", "x")
	host.add("operator-", "shop")
	start := time.Now()
	round := func(after time.Duration) {
		t.Helper()
		s.clock.set(start.Add(after))
		s.h.cloudOrphans(ctx)
		s.h.cloudCleanups(ctx)
	}
	round(0)
	round(9 * time.Minute)
	if got := host.left(sl.Prefix + "lost"); len(got) != 3 {
		t.Errorf("removed too early: %v", got)
	}
	round(11 * time.Minute)
	if got := host.left(sl.Prefix + "lost"); len(got) != 1 || !strings.HasSuffix(got[0], "_data") {
		t.Errorf("left: %v (only the volume stays)", got)
	}
	for _, p := range []string{sl.Prefix + "shop", "cabcdefghij-x", "operator-shop"} {
		if got := host.left(p); len(got) != 3 {
			t.Errorf("%s lost something: %v", p, got)
		}
	}
	if want := []string{sl.Prefix + "lost-web-1"}; !slices.Equal(host.keptVols, want) {
		t.Errorf("the anonymous volumes stay only for %v: %v", want, host.keptVols)
	}
	told := s.h.cloud.slots.told
	if told["orphan:env-cloudhost-1/"+sl.Prefix+"lost"].IsZero() || told["orphan_unknown:env-cloudhost-1/cabcdefghij-"].IsZero() {
		t.Errorf("told: %v", told)
	}

	// Seen once, then it has its stack: later it starts from zero again.
	host.add(sl.Prefix, "new")
	round(20 * time.Minute)
	if _, code, _ := s.stack(t, jana, "new"); code != 201 {
		t.Fatalf("stack: %d", code)
	}
	round(40 * time.Minute)
	if got := host.left(sl.Prefix + "new"); len(got) != 3 {
		t.Errorf("the new stack lost something: %v", got)
	}
}

// What was held and then deleted does not start again before it is removed.
func TestCloudHoldDeleted(t *testing.T) {
	s := newStackCloud(t, 10)
	ctx := store.Unscoped(context.Background())
	lena, jana := s.order(t, cloudOrder("lena"))
	st, _, _ := s.stack(t, jana, "shop")
	host, sl := s.hosts["env-cloudhost-1"], s.slot(t, st.EnvironmentId)
	host.add(sl.Prefix, "shop")
	s.patch(t, lena.TenantId, map[string]any{"state": "read_only"})
	s.holds()
	if err := s.db.DeleteStack(ctx, *st.Id); err != nil {
		t.Fatal(err)
	}
	s.patch(t, lena.TenantId, map[string]any{"state": "active"})
	s.holds()
	if got := host.is(sl.Prefix + "shop-web-1"); got != "exited no" {
		t.Errorf("container of a deleted stack: %s", got)
	}
	if l, err := s.db.ListCloudHolds(ctx, sl.EnvID); err != nil || len(l) != 0 {
		t.Errorf("records: %v %+v", err, l)
	}
}
