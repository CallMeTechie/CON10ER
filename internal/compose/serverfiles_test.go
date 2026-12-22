package compose

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCheckServerAccess(t *testing.T) {
	root := t.TempDir()
	stack := filepath.Join(root, "demo")
	if err := os.Mkdir(stack, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "secret.key"), []byte("A=b"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../secret.key", filepath.Join(stack, "link.env")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../missing", filepath.Join(stack, "dangling.env")); err != nil {
		t.Fatal(err)
	}
	svc := func(s string) string { return "services:\n  web:\n    image: a\n    " + s + "\n" }
	bad := map[string]string{
		"provider":          svc("provider: {type: docker}"),
		"env_file":          svc("env_file: /data/secret.key"),
		"env_file list":     svc("env_file: [a.env, ../secret.key]"),
		"env_file map":      svc("env_file: [{path: /etc/passwd, required: false}]"),
		"env_file home":     svc("env_file: ~/x"),
		"env_file variable": svc("env_file: ${X}"),
		"env_file symlink":  svc("env_file: link.env"),
		"env_file sibling":  svc("env_file: " + stack + "-2/x"),
		"escaped key":       svc(`"env\x5ffile": /etc/passwd`),
		"binary key":        svc("!!binary ZW52X2ZpbGU=: /etc/passwd"),
		"label_file":        svc("label_file: /etc/passwd"),
		"extends":           svc("extends: {file: other.yaml, service: a}"),
		"seccomp":           svc("security_opt: ['seccomp:/etc/passwd']"),
		"seccomp =":         svc("security_opt: ['seccomp=/etc/passwd']"),
		"seccomp variable":  svc("security_opt: ['${A}:/etc/passwd']"),
		"build":             svc("build: /data"),
		"build context":     svc("build: {context: ..}"),
		"build file URL":    svc("build: 'file:///data'"),
		"build dockerfile":  svc("build: {context: ., dockerfile: /data/secret.key}"),
		"build extra":       svc("build: {context: ., additional_contexts: {d: /data}}"),
		"build extra list":  svc("build: {context: ., additional_contexts: [d=/data]}"),
		"build cache":       svc("build: {context: ., cache_from: ['type=local,src=/data']}"),
		"build ssh":         svc("build: {context: ., ssh: [default=/data/key]}"),
		"build secret":      svc("build: {context: ., secrets: [s]}") + "secrets: {s: {file: /data/secret.key}}\n",
		"include":           "include: [other.yaml]\n" + svc("restart: always"),
		"merge key":         "x-a: &a {env_file: /etc/passwd}\nservices:\n  web: {<<: *a, image: a}\n",
		"merge list":        "x-a: &a {env_file: /etc/passwd}\nservices:\n  web: {<<: [*a], image: a}\n",
		"alias service":     "x-a: &a {env_file: /etc/passwd}\nservices: {web: *a}\n",
		"second document":   svc("restart: always") + "---\n" + svc("env_file: /etc/passwd"),
		"duplicate key":     svc("env_file: a.env") + "    env_file: /etc/passwd\n",
		"reset tag":         svc("env_file: !override [/etc/passwd]"),
		"no YAML":           "services: [",
	}
	for name, src := range bad {
		var b *BlockedError
		if err := CheckServerAccess(src, stack); !errors.As(err, &b) || len(b.Found) == 0 {
			t.Errorf("%s: not refused (%v)", name, err)
		}
	}
	good := map[string]string{
		"plain":        svc("environment: {provider: x, env_file: /etc/passwd}"),
		"env_file":     svc("env_file: [.env, conf/a.env, {path: ./b.env, required: false}]"),
		"absolute":     svc("env_file: " + stack + "/a.env"),
		"extends":      svc("extends: {service: b}"),
		"seccomp":      svc("security_opt: ['seccomp:unconfined', 'no-new-privileges:true', 'apparmor=x']"),
		"build":        svc("build: ."),
		"build remote": svc("build: {context: 'https://github.com/a/b.git', args: {A: '${B}'}}"),
		"build extra":  svc("build: {context: ., additional_contexts: {a: 'docker-image://alpine', b: 'service:c'}, cache_from: [a/b]}"),
		"mounted file": svc("secrets: [s]") + "secrets: {s: {file: /srv/s}}\nconfigs: {c: {file: ./c}}\n",
		"empty":        "",
	}
	for name, src := range good {
		if err := CheckServerAccess(src, stack); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	for name, src := range map[string]string{
		"config": svc("image: a") + "configs: {c: {file: ./c}}\n", "secret": svc("image: a") + "secrets: {c: {file: /data/secret.key}}\n",
		"env_file": svc("env_file: a.env"),
	} {
		if CheckServerAccess(strings.Replace(src, "    image: a\n    image: a", "    image: a", 1), "") == nil {
			t.Errorf("swarm %s: not refused", name)
		}
	}
	// Aliases of aliases must not keep the check busy.
	var bomb strings.Builder
	bomb.WriteString("x0: &a0 {k: v}\n")
	for i := 1; i < 40; i++ {
		n, p := string(rune('a'+i%26))+strings.Repeat("z", i/26), string(rune('a'+(i-1)%26))+strings.Repeat("z", (i-1)/26)
		if i == 1 {
			p = "a0"
		}
		bomb.WriteString("x" + n + ": &" + n + " {<<: [*" + p + ", *" + p + "]}\n")
	}
	bomb.WriteString("services: {web: *nz}\n")
	if err := CheckServerAccess(bomb.String(), stack); err == nil {
		t.Error("alias bomb accepted")
	}
}

func TestSecretsDoNotSteerCompose(t *testing.T) {
	r := &Runner{Binary: "docker-compose", WorkDir: t.TempDir()}
	p := Project{Name: "demo", Compose: "services: {a: {image: a, environment: {P: '${DOCKER_PASSWORD}'}}}",
		Secrets: map[string]string{"DOCKER_HOST": "unix:///wrong.sock", "PATH": "/tmp", "LD_PRELOAD": "x", "DOCKER_PASSWORD": "n"}}
	dir, args, err := r.prepare(p, false)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.RemoveAll(dir) }()
	env := strings.Join(r.command(context.Background(), "unix:///right.sock", p, dir, args).Env, "\n")
	if strings.Contains(env, "wrong") || strings.Contains(env, "PATH=/tmp") || strings.Contains(env, "LD_PRELOAD") {
		t.Fatalf("secret steers the command: %s", env)
	}
	if !strings.Contains(env, "DOCKER_PASSWORD=n") || !strings.Contains(env, "DOCKER_HOST=unix:///right.sock") {
		t.Fatalf("environment: %s", env)
	}
	p.Compose = "services:\n  a:\n    image: ${DOCKER_HOST}\n"
	var b *BlockedError
	if _, _, err := r.prepare(p, false); !errors.As(err, &b) || b.Found[0].Line != 3 {
		t.Fatalf("use of a reserved secret: %v", err)
	}
}

func TestValidateReportsBlocked(t *testing.T) {
	r := runner(t)
	v, err := r.Validate(context.Background(), Project{Name: "demo", Compose: "services:\n  web:\n    image: a\n    env_file: /etc/passwd\n"})
	if err != nil {
		t.Fatal(err)
	}
	if v.Valid || len(v.Issues) != 1 || v.Issues[0].Line != 4 || v.Issues[0].Service != "web" || v.Issues[0].Severity != "error" {
		t.Fatalf("validation: %+v", v)
	}
}
