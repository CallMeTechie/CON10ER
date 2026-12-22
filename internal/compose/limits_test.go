package compose

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// scale and replicas count in every form, on hosts of customers too, and no
// sum gets around the limit.
func TestTooManyContainers(t *testing.T) {
	bin, err := Find("")
	if err != nil {
		t.Skip(err)
	}
	r := &Runner{Binary: bin, WorkDir: t.TempDir(), Timeout: time.Minute, Guarded: true}
	one := func(s string) string { return okFile + "    " + s + "\n" }
	max63 := "9223372036854775807"
	for name, c := range map[string]struct {
		file, env   string
		server, own bool // allowed with GuardServer (100), in the cloud (5)
	}{
		"plain":             {okFile, "", true, true},
		"scale 5":           {one("scale: 5"), "", true, true},
		"scale 6":           {one("scale: 6"), "", true, false},
		"scale 101":         {one("scale: 101"), "", false, false},
		"scale 0":           {one("scale: 0") + "  b: {image: x, scale: 5}\n", "", true, true},
		"scale of a string": {one("scale: \"7\""), "", true, false},
		"variable":          {one("scale: ${N}"), "N=1000000", false, false},
		"replicas":          {one("deploy: {replicas: 6}"), "", true, false},
		"replicas and more": {one("deploy: {replicas: 3}") + "  b: {image: x, scale: 3}\n", "", true, false},
		"huge":              {one("scale: " + max63), "", false, false},
		"overflow":          {one("scale: "+max63) + "  b: {image: x, scale: " + max63 + "}\n  c: {image: x, scale: 4}\n", "", false, false},
		"negative":          {one("scale: -5") + "  b: {image: x, scale: 9}\n", "", false, false},
		"extends":           {one("scale: 200") + "  b: {extends: {service: web}}\n", "", false, false},
	} {
		t.Run(name, func(t *testing.T) {
			for _, p := range []Project{{Guard: GuardServer}, {Guard: GuardCloud, Prefix: "cabcdefghij-", MaxContainers: 5}} {
				want := c.server
				if p.Guard == GuardCloud {
					want = c.own
				}
				p.Name, p.Compose, p.Env = "shop", c.file, c.env
				v, err := r.Validate(context.Background(), p)
				if err != nil || v.Valid != want {
					t.Errorf("guard %d: valid %v, want %v (%v, %+v)", p.Guard, v.Valid, want, err, v.Issues)
				}
				// The dry run of a preview comes without a check before.
				err = r.checkScale(context.Background(), p)
				if (err == nil) != want {
					t.Errorf("guard %d: up: %v, want %v", p.Guard, err, want)
				}
				if !want && name != "negative" { // compose itself refuses that
					if err := r.Run(context.Background(), "", p, &bytes.Buffer{}, "up", "-d", "--dry-run"); err == nil || strings.Contains(err.Error(), "exit status") {
						t.Errorf("guard %d: run: %v", p.Guard, err)
					}
				}
			}
		})
	}
	// The operator's own stacks have no limit.
	if err := r.checkScale(context.Background(), Project{Name: "shop", Compose: one("scale: 500"), Guard: GuardOff}); err != nil {
		t.Error(err)
	}
}

// One customer cannot take all the memory and processes of the server.
func TestGuardedCommandsAreLimited(t *testing.T) {
	dir := t.TempDir()
	bin, log := filepath.Join(dir, "docker-compose"), filepath.Join(dir, "log")
	script := "#!/bin/sh\necho start >>" + log + "\nsleep 0.5\necho \"limit $(ulimit -d) $GOMEMLIMIT\" >>" + log + "\necho '{}'\n"
	if err := os.WriteFile(bin, []byte(script), 0o700); err != nil { //nolint:gosec // test program
		t.Fatal(err)
	}
	r := &Runner{Binary: bin, WorkDir: filepath.Join(dir, "work"), Timeout: time.Minute, Guarded: true}
	p := Project{Name: "shop", Compose: okFile, Owner: "lena"}
	read := func() string { b, _ := os.ReadFile(log); return string(b) }
	if err := r.Run(context.Background(), "", p, &bytes.Buffer{}, "pull"); err != nil {
		t.Fatal(err)
	}
	if got := read(); !strings.Contains(got, "limit 1048576 512MiB") {
		t.Errorf("limits: %q", got)
	}
	if err := r.Run(context.Background(), "", Project{Name: "shop", Compose: okFile, Guard: GuardOff}, &bytes.Buffer{}, "pull"); err != nil {
		t.Fatal(err)
	}
	if got := read(); strings.Count(got, "1048576") != 1 {
		t.Errorf("limits of the operator: %q", got)
	}

	// "config" may take less, whatever a secret with that name says.
	q := p
	q.Secrets = map[string]string{"GOMEMLIMIT": "off"}
	if _, err := r.Validate(context.Background(), p); err != nil {
		t.Fatal(err)
	}
	if got := read(); !strings.Contains(got, "limit 524288 256MiB") {
		t.Errorf("limits of config: %q", got)
	}
	if v, err := r.Validate(context.Background(), q); err != nil || v.Valid {
		t.Errorf("a secret named GOMEMLIMIT: %+v %v", v, err)
	}

	_, runs := r.queues()
	each := runs.each
	_ = os.Remove(log)
	done := make(chan error, 9)
	for range 8 {
		go func() { done <- r.Run(context.Background(), "", p, &bytes.Buffer{}, "pull") }()
	}
	for deadline := time.Now().Add(5 * time.Second); strings.Count(read(), "start") < each; {
		if time.Now().After(deadline) {
			t.Fatal("not started")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if n := strings.Count(read(), "start"); n != each {
		t.Errorf("%d commands at a time", n)
	}
	// Somebody else does not wait, and who waits gives up in time.
	other := p
	other.Owner = "bob"
	free, err := runs.take(context.Background(), other.Owner)
	if err != nil {
		t.Fatal(err)
	}
	free()
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if err := r.Run(ctx, "", p, &bytes.Buffer{}, "pull"); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("waiting: %v", err)
	}
	for range 8 {
		if err := <-done; err != nil {
			t.Error(err)
		}
	}
	// Too much output ends a command.
	b := &cappedBuffer{max: 10}
	if _, err := b.Write(make([]byte, 11)); err == nil {
		t.Error("the output has no limit")
	}
}

// All customers together have a limit, and whoever has the least running is next.
func TestCommandQueue(t *testing.T) {
	ctx := context.Background()
	q := &commandQueue{total: 4, each: 3}
	var free []func()
	for range 3 {
		f, err := q.take(ctx, "lena")
		if err != nil {
			t.Fatal(err)
		}
		free = append(free, f)
	}
	bob, err := q.take(ctx, "bob")
	if err != nil {
		t.Fatal(err)
	}
	order := make(chan string, 9)
	wait := func(owner string) {
		q.mu.Lock()
		n := len(q.waiting)
		q.mu.Unlock()
		go func() {
			f, err := q.take(ctx, owner)
			if err != nil {
				t.Error(err)
				return
			}
			order <- owner
			time.Sleep(5 * time.Millisecond)
			f()
		}()
		for {
			q.mu.Lock()
			now := len(q.waiting)
			q.mu.Unlock()
			if now > n {
				return
			}
			time.Sleep(time.Millisecond)
		}
	}
	for _, o := range []string{"lena", "lena", "bob", "bob", "eva"} {
		wait(o)
	}
	// Five places are never taken, and who gives up leaves the queue.
	short, cancel := context.WithTimeout(ctx, 20*time.Millisecond)
	defer cancel()
	if _, err := q.take(short, "kim"); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("a fifth command: %v", err)
	}
	if q.sum != 4 || len(q.waiting) != 5 {
		t.Errorf("%d running, %d waiting", q.sum, len(q.waiting))
	}
	free[0]()
	got := ""
	for range 5 {
		got += <-order + " "
	}
	if !strings.HasPrefix(got, "eva bob bob ") {
		t.Errorf("order: %s", got)
	}
	free[1]()
	free[2]()
	bob()
	time.Sleep(20 * time.Millisecond)
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.sum != 0 || len(q.running) != 0 {
		t.Errorf("left: %d %v", q.sum, q.running)
	}
}

func bomb(first, between string, lines int) string {
	b := "A0=" + first + "\n"
	for i := range lines {
		ref := fmt.Sprintf("${A%d}", i)
		b += fmt.Sprintf("A%d=%s\n", i+1, strings.ReplaceAll(between, "@", ref))
	}
	return b
}

// Variables and extends that grow without end are refused before
// docker-compose starts; what is allowed fits into its memory.
func TestGrowingProjects(t *testing.T) {
	bin, err := Find("")
	if err != nil {
		t.Skip(err)
	}
	r := &Runner{Binary: bin, WorkDir: t.TempDir(), Timeout: time.Minute, Guarded: true}
	use := func(v string) string { return okFile + "    environment: {X: \"" + v + "\"}\n" }
	tail := strings.Repeat("x", 20)
	chain := use(strings.Repeat("y", 100000))
	for i := range 90 {
		chain += fmt.Sprintf("  s%d: {extends: {service: web}, image: x}\n", i)
	}
	for name, c := range map[string]struct {
		file, env string
		secrets   map[string]string
		ok        bool
	}{
		"plain":            {use("${A3}"), bomb("x", "@", 3), nil, true},
		"unquoted":         {okFile, bomb(tail, "@@", 25), nil, false},
		"double quotes":    {okFile, bomb(tail, `"@@"`, 25), nil, false},
		"single quotes":    {okFile, bomb(tail, "'@@'", 25), nil, true}, // are not filled in
		"several lines":    {okFile, bomb(tail, "\"\nB=@\nC=@\"", 25), nil, false},
		"escaped dollar":   {okFile, strings.ReplaceAll(bomb(tail, `"@@"`, 25), "$", `\0044`), nil, false},
		"with export":      {okFile, "export " + strings.ReplaceAll(bomb(tail, "@@", 25), "\n", "\nexport "), nil, false},
		"defaults":         {okFile, strings.ReplaceAll(bomb(tail, "@@", 25), "}", ":-x}"), nil, false},
		"as a secret":      {okFile, bomb("${S}${S}", "@@", 6), map[string]string{"S": strings.Repeat("x", 60000)}, false},
		"in the file":      {use(strings.Repeat("${A1}", 1000)), "A1=" + strings.Repeat("x", 10000) + "\n", nil, false},
		"by name only":     {okFile + "    environment: [A9]\n", bomb(strings.Repeat("x", 3000), "@@", 9), nil, true},
		"extends":          {chain, "", nil, false},
		"just what may be": {use("${A14}"), bomb(strings.Repeat("x", 100), "@@", 14), nil, true},
	} {
		t.Run(name, func(t *testing.T) {
			for _, g := range []Guard{GuardServer, GuardCloud} {
				p := Project{Name: "shop", Compose: c.file, Env: c.env, Secrets: c.secrets, Guard: g, Prefix: "cabcdefghij-"}
				v, err := r.Validate(context.Background(), p)
				if err != nil || v.Valid != c.ok {
					t.Fatalf("valid %v, want %v (%v, %.300q)", v.Valid, c.ok, err, fmt.Sprint(v.Issues))
				}
				if !c.ok && v.Issues[0].Message != errExpanded {
					t.Errorf("refused with %+v", v.Issues)
				}
			}
		})
	}
}
