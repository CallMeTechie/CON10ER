package backup

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/callmetechie/con10er/internal/restic"
)

// fakeOps records what hooks do with containers.
type fakeOps struct {
	mu      sync.Mutex
	running map[string]bool
	calls   []string
	fail    map[string]error // call → error
	exit    map[string]int   // container → exec exit code
	block   bool             // exec waits for ctx
}

func (f *fakeOps) rec(call string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, call)
	return f.fail[call]
}

func (f *fakeOps) Running(_ context.Context, c string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.running[c], nil
}

func (f *fakeOps) Stop(_ context.Context, c string, _ time.Duration) error {
	if err := f.rec("stop " + c); err != nil {
		return err
	}
	f.mu.Lock()
	f.running[c] = false
	f.mu.Unlock()
	return nil
}

func (f *fakeOps) Start(_ context.Context, c string) error {
	if err := f.rec("start " + c); err != nil {
		return err
	}
	f.mu.Lock()
	f.running[c] = true
	f.mu.Unlock()
	return nil
}

func (f *fakeOps) Exec(ctx context.Context, c string, cmd []string) (int, string, error) {
	if err := f.rec("exec " + c + " " + strings.Join(cmd, " ")); err != nil {
		return -1, "", err
	}
	if f.block {
		<-ctx.Done()
		return -1, "", ctx.Err()
	}
	return f.exit[c], "dump done", nil
}

func newOps(running ...string) *fakeOps {
	f := &fakeOps{running: map[string]bool{}, fail: map[string]error{}, exit: map[string]int{}}
	for _, c := range running {
		f.running[c] = true
	}
	return f
}

func hooksFixture() []restic.Hook {
	return []restic.Hook{
		{When: restic.HookBefore, Kind: restic.HookExec, Container: "db", Command: []string{"pg_dump", "-f", "/backup/db.sql"}},
		{When: restic.HookBefore, Kind: restic.HookStop, Container: "app"},
		{When: restic.HookBefore, Kind: restic.HookStop, Container: "idle"},
		{When: restic.HookAfter, Kind: restic.HookExec, Container: "db", Command: []string{"rm", "/backup/db.sql"}},
	}
}

func TestWithHooksOrder(t *testing.T) {
	ops := newOps("db", "app")
	var ran bool
	var log []string
	err := WithHooks(context.Background(), ops, hooksFixture(), func(f string, a ...any) { log = append(log, fmt.Sprintf(f, a...)) },
		func(context.Context) error {
			ran = true
			return ops.rec("backup")
		})
	if err != nil || !ran {
		t.Fatalf("err %v ran %v", err, ran)
	}
	want := []string{"exec db pg_dump -f /backup/db.sql", "stop app", "backup", "exec db rm /backup/db.sql", "start app"}
	if !slices.Equal(ops.calls, want) {
		t.Fatalf("calls = %q", ops.calls)
	}
	if !slices.ContainsFunc(log, func(s string) bool { return strings.Contains(s, "idle läuft nicht") }) {
		t.Fatalf("log = %q", log)
	}
}

func TestWithHooksBeforeFailure(t *testing.T) {
	ops := newOps("db", "app")
	ops.exit["db"] = 2
	hooks := []restic.Hook{
		{When: restic.HookBefore, Kind: restic.HookStop, Container: "app"},
		{When: restic.HookBefore, Kind: restic.HookExec, Container: "db", Command: []string{"dump"}},
		{When: restic.HookBefore, Kind: restic.HookStop, Container: "db"},
		{When: restic.HookAfter, Kind: restic.HookExec, Container: "db", Command: []string{"cleanup"}},
	}
	err := WithHooks(context.Background(), ops, hooks, nil, func(context.Context) error {
		t.Fatal("backup must not run after a failed before hook")
		return nil
	})
	var he *HookError
	if !errors.As(err, &he) || he.Hook.Container != "db" || !strings.Contains(err.Error(), "exit-code 2") {
		t.Fatalf("err = %v", err)
	}
	// The after hook still runs and app is started again; db was never stopped.
	want := []string{"stop app", "exec db dump", "exec db cleanup", "start app"}
	if !slices.Equal(ops.calls, want) {
		t.Fatalf("calls = %q", ops.calls)
	}
}

func TestWithHooksBackupFailureAndAfterErrors(t *testing.T) {
	ops := newOps("app", "db")
	ops.fail["exec db first"] = errors.New("boom")
	hooks := []restic.Hook{
		{When: restic.HookBefore, Kind: restic.HookStop, Container: "app"},
		{When: restic.HookAfter, Kind: restic.HookExec, Container: "db", Command: []string{"first"}},
		{When: restic.HookAfter, Kind: restic.HookExec, Container: "db", Command: []string{"second"}},
		// An explicit start hook: the automatic restart is then not needed.
		{When: restic.HookAfter, Kind: restic.HookStart, Container: "app"},
	}
	backupErr := errors.New("restic failed")
	err := WithHooks(context.Background(), ops, hooks, nil, func(context.Context) error { return backupErr })
	if !errors.Is(err, backupErr) || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("err = %v", err)
	}
	want := []string{"stop app", "exec db first", "exec db second", "start app"}
	if !slices.Equal(ops.calls, want) {
		t.Fatalf("calls = %q", ops.calls)
	}
}

func TestWithHooksCancelled(t *testing.T) {
	ops := newOps("app")
	ctx, cancel := context.WithCancel(context.Background())
	hooks := []restic.Hook{
		{When: restic.HookBefore, Kind: restic.HookStop, Container: "app"},
		{When: restic.HookAfter, Kind: restic.HookExec, Container: "app", Command: []string{"after"}},
	}
	err := WithHooks(ctx, ops, hooks, nil, func(context.Context) error {
		cancel()
		return context.Canceled
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
	// After hooks and the restart run although the job was cancelled.
	if want := []string{"stop app", "exec app after", "start app"}; !slices.Equal(ops.calls, want) {
		t.Fatalf("calls = %q", ops.calls)
	}
	if !ops.running["app"] {
		t.Fatal("app not running again")
	}
}

func TestWithHooksExecTimeout(t *testing.T) {
	ops := newOps("db")
	ops.block = true
	hooks := []restic.Hook{{When: restic.HookBefore, Kind: restic.HookExec, Container: "db", Command: []string{"sleep"}, Timeout: 50 * time.Millisecond}}
	err := WithHooks(context.Background(), ops, hooks, nil, func(context.Context) error { return nil })
	if err == nil || !strings.Contains(err.Error(), "zeitlimit") {
		t.Fatalf("err = %v", err)
	}
}

func TestTags(t *testing.T) {
	info := ParseTags([]string{TagCon10er, PolicyTag("p1"), EnvTag("e1"), VolumeTag("data"), VolumeTag("db"), StackTag("web"), "custom"})
	if info.PolicyID != "p1" || info.EnvironmentID != "e1" || !slices.Equal(info.Volumes, []string{"data", "db"}) || !slices.Equal(info.Stacks, []string{"web"}) {
		t.Fatalf("info = %+v", info)
	}
	if !ValidVolumeName("my_vol-1.x") || ValidVolumeName("../x") || ValidVolumeName("") {
		t.Fatal("volume name validation")
	}
	if VolumePath("v") != "/data/v" || StackConfigPath("web") != "/stack/web/compose.yaml" {
		t.Fatal("paths")
	}
}
