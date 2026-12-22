package compose

import (
	"bytes"
	"context"
	"errors"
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
	if got := read(); !strings.Contains(got, "limit 2097152 1GiB") {
		t.Errorf("limits: %q", got)
	}
	if err := r.Run(context.Background(), "", Project{Name: "shop", Compose: okFile, Guard: GuardOff}, &bytes.Buffer{}, "pull"); err != nil {
		t.Fatal(err)
	}
	if got := read(); strings.Count(got, "2097152") != 1 {
		t.Errorf("limits of the operator: %q", got)
	}

	_ = os.Remove(log)
	done := make(chan error, 9)
	for range 8 {
		go func() { done <- r.Run(context.Background(), "", p, &bytes.Buffer{}, "pull") }()
	}
	for deadline := time.Now().Add(5 * time.Second); strings.Count(read(), "start") < maxOwnerRuns; {
		if time.Now().After(deadline) {
			t.Fatal("not started")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if n := strings.Count(read(), "start"); n != maxOwnerRuns {
		t.Errorf("%d commands at a time", n)
	}
	// Somebody else does not wait, and who waits gives up in time.
	other := p
	other.Owner = "bob"
	free, err := r.owners.take(context.Background(), other.Owner, maxOwnerRuns)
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
