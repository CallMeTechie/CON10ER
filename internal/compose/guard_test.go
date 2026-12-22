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

	"go.yaml.in/yaml/v3"
)

// spyRunner has a docker-compose that only leaves a mark when it is started.
func spyRunner(t *testing.T) (*Runner, func() bool) {
	t.Helper()
	dir := t.TempDir()
	bin, mark := filepath.Join(dir, "docker-compose"), filepath.Join(dir, "started")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\necho x >"+mark+"\necho '{}'\n"), 0o700); err != nil { //nolint:gosec // test program
		t.Fatal(err)
	}
	return &Runner{Binary: bin, WorkDir: filepath.Join(dir, "work"), Timeout: time.Minute, Guarded: true}, func() bool {
		_, err := os.Stat(mark)
		_ = os.Remove(mark)
		return err == nil
	}
}

const okFile = "services:\n  web:\n    image: nginx\n"

// Everything that reaches the CON10ER server through a Compose file is refused
// before docker-compose starts, whatever command it is for.
func TestGuardServer(t *testing.T) {
	svc := func(s string) string { return okFile + "    " + strings.ReplaceAll(s, "\n", "\n    ") + "\n" }
	big := "x-a: &a [x,x,x,x,x,x,x,x,x,x]\n"
	for _, n := range "bcdefg" {
		p := string(n - 1)
		big += "x-" + string(n) + ": &" + string(n) + " [" + strings.TrimSuffix(strings.Repeat("*"+p+",", 10), ",") + "]\n"
	}
	cases := map[string]struct {
		p    Project
		want string
	}{
		"provider":              {Project{Compose: "services:\n  x:\n    provider:\n      type: /usr/bin/id\n"}, "provider"},
		"env_file":              {Project{Compose: svc("env_file: /etc/passwd")}, "env_file"},
		"env_file list":         {Project{Compose: svc("env_file:\n  - path: /data/key\n    required: false")}, "env_file"},
		"label_file":            {Project{Compose: svc("label_file: /etc/passwd")}, "label_file"},
		"credential_spec":       {Project{Compose: svc("credential_spec: {file: x}")}, "credential_spec"},
		"build":                 {Project{Compose: svc("build: /")}, "build"},
		"develop":               {Project{Compose: svc("develop: {watch: [{path: /, action: sync, target: /x}]}")}, "develop"},
		"use_api_socket":        {Project{Compose: svc("use_api_socket: true")}, "use_api_socket"},
		"service models":        {Project{Compose: svc("models: [m]")}, "models"},
		"include":               {Project{Compose: "include: [/etc/x.yaml]\n" + okFile}, "include"},
		"models":                {Project{Compose: "models: {m: {model: x}}\n" + okFile}, "models"},
		"extends file":          {Project{Compose: svc("extends: {file: /etc/x.yaml, service: y}")}, "extends"},
		"config file":           {Project{Compose: okFile + "configs: {a: {file: /etc/passwd}}\n"}, "file"},
		"secret file":           {Project{Compose: okFile + "secrets: {a: {file: /etc/passwd}}\n"}, "file"},
		"secret driver":         {Project{Compose: okFile + "secrets: {a: {driver: x}}\n"}, "driver"},
		"unknown key":           {Project{Compose: svc("brand_new: 1")}, "brand_new"},
		"unknown top key":       {Project{Compose: "brand_new: 1\n" + okFile}, "brand_new"},
		"case":                  {Project{Compose: svc("Provider: {type: id}")}, "Provider"},
		"merge key":             {Project{Compose: "x-a: &a\n  provider: {type: id}\nservices:\n  web:\n    <<: *a\n    image: x\n"}, "provider"},
		"merge list":            {Project{Compose: "x-a: &a {env_file: /etc/passwd}\nx-b: &b {image: x}\nservices:\n  web:\n    <<: [*b, *a]\n"}, "env_file"},
		"nested merge":          {Project{Compose: "x-a: &a {env_file: /x}\nx-b: &b\n  <<: *a\nservices:\n  web:\n    <<: *b\n"}, "env_file"},
		"alias service":         {Project{Compose: "x-s: &s {image: x, build: .}\nservices:\n  web: *s\n"}, "build"},
		"alias services":        {Project{Compose: "x-s: &s\n  web: {image: x, build: .}\nservices: *s\n"}, "build"},
		"merged top":            {Project{Compose: "x-s: &s {include: [a]}\n<<: *s\n" + okFile}, "include"},
		"quoted key":            {Project{Compose: svc("\"\\u0065nv_file\": /etc/passwd")}, "env_file"},
		"flow":                  {Project{Compose: "{services: {web: {image: x, env_file: /etc/passwd}}}"}, "env_file"},
		"duplicate key":         {Project{Compose: okFile + "services:\n  x: {image: y, build: .}\n"}, "doppelt"},
		"duplicate service key": {Project{Compose: svc("image: other")}, "doppelt"},
		"second document":       {Project{Compose: okFile + "---\nservices: {web: {env_file: /etc/passwd}}\n"}, "Dokument"},
		"empty first document":  {Project{Compose: "---\n---\n" + okFile}, "Dokument"},
		"tag":                   {Project{Compose: svc("environment: !reset {}")}, "YAML-Tag"},
		"map key":               {Project{Compose: svc("? [a, b]\n: 1")}, "Schlüssel"},
		"billion laughs":        {Project{Compose: big + "services:\n  web:\n    image: x\n    command: *g\n"}, "zu groß"},
		"self reference":        {Project{Compose: "services: &a\n  web: *a\n"}, ""},
		"broken":                {Project{Compose: "services: [\n"}, "gültiges YAML"},
		"empty":                 {Project{Compose: "# nothing\n"}, "leer"},
		"list":                  {Project{Compose: "- a\n"}, "services"},

		"COMPOSE_FILE in .env":  {Project{Compose: okFile, Env: "A=1\nCOMPOSE_FILE=/etc/x.yaml\n"}, "COMPOSE_FILE"},
		"export in .env":        {Project{Compose: okFile, Env: "export COMPOSE_BAKE = 1"}, "COMPOSE_BAKE"},
		"yaml style .env":       {Project{Compose: okFile, Env: "COMPOSE_FILE: /etc/x"}, "COMPOSE_FILE"},
		"carriage return .env":  {Project{Compose: okFile, Env: "A=1\rDOCKER_HOST=unix:///x"}, "DOCKER_HOST"},
		"after quotes in .env":  {Project{Compose: okFile, Env: "A='x\ny' COMPOSE_FILE=/x"}, "COMPOSE_FILE"},
		"no-break space .env":   {Project{Compose: okFile, Env: "COMPOSE_FILE\u00a0=/x"}, "COMPOSE_FILE"},
		"vertical tab .env":     {Project{Compose: okFile, Env: "COMPOSE_FILE\v=/x"}, "COMPOSE_FILE"},
		"form feed .env":        {Project{Compose: okFile, Env: "COMPOSE_FILE\f = /x"}, "COMPOSE_FILE"},
		"cr before = in .env":   {Project{Compose: okFile, Env: "COMPOSE_FILE\r=/x"}, "COMPOSE_FILE"},
		"next line .env":        {Project{Compose: okFile, Env: "COMPOSE_FILE\u0085=/x"}, "COMPOSE_FILE"},
		"line break .env":       {Project{Compose: okFile, Env: "COMPOSE_FILE\n=/x"}, "COMPOSE_FILE"},
		"space around .env":     {Project{Compose: okFile, Env: "\u202fexport\u00a0COMPOSE_FILE \u2003=/x"}, "COMPOSE_FILE"},
		"byte order mark .env":  {Project{Compose: okFile, Env: "\ufeffCOMPOSE_FILE=/x"}, "COMPOSE_FILE"},
		"DOCKER_HOST secret":    {Project{Compose: okFile, Secrets: map[string]string{"DOCKER_HOST": "unix:///var/run/docker.sock"}}, "DOCKER_HOST"},
		"COMPOSE_FILE secret":   {Project{Compose: okFile, Secrets: map[string]string{"COMPOSE_FILE": "/x"}}, "COMPOSE_FILE"},
		"PATH secret":           {Project{Compose: okFile, Secrets: map[string]string{"PATH": "/x"}}, "PATH"},
		"LD_PRELOAD secret":     {Project{Compose: okFile, Secrets: map[string]string{"LD_PRELOAD": "/x"}}, "LD_PRELOAD"},
		"proxy secret":          {Project{Compose: okFile, Secrets: map[string]string{"https_proxy": "http://x"}}, "https_proxy"},
		"GODEBUG secret":        {Project{Compose: okFile, Secrets: map[string]string{"GODEBUG": "x"}}, "GODEBUG"},
		"OTEL .env":             {Project{Compose: okFile, Env: "OTEL_EXPORTER_OTLP_ENDPOINT=http://x"}, "OTEL"},
		"OTEL secret":           {Project{Compose: okFile, Secrets: map[string]string{"OTEL_EXPORTER_OTLP_ENDPOINT": "x"}}, "OTEL"},
		"environment in a name": {Project{Compose: okFile, Secrets: map[string]string{"A=1\nPATH": "x"}}, "reserviert"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			r, started := spyRunner(t)
			c.p.Name = "shop"
			for _, g := range []Project{{}, {Guard: GuardServer}, {Guard: GuardCloud, Prefix: "cabcdefghij-"}} {
				p := c.p
				p.Guard, p.Prefix = g.Guard, g.Prefix
				v, err := r.Validate(context.Background(), p)
				if err != nil || v.Valid || len(v.Issues) == 0 {
					t.Fatalf("Validate: %+v, %v", v, err)
				}
				all := ""
				for _, is := range v.Issues {
					all += is.Text() + "\n"
				}
				if !strings.Contains(all, c.want) {
					t.Errorf("message without %q: %s", c.want, all)
				}
				var ge *GuardError
				if _, err := r.Services(context.Background(), p); !errors.As(err, &ge) {
					t.Errorf("Services: %v", err)
				}
				for _, sub := range [][]string{{"pull"}, {"up", "-d"}, {"up", "--dry-run"}, {"down"}} {
					if err := r.Run(context.Background(), "", p, &bytes.Buffer{}, sub...); !errors.As(err, &ge) {
						t.Errorf("Run %v: %v", sub, err)
					}
				}
				if started() {
					t.Fatal("docker-compose was started")
				}
			}
		})
	}
	// Without CON10ER Cloud, and for the operator's own stacks, only the check
	// of serverfiles.go applies.
	r, started := spyRunner(t)
	p := Project{Name: "shop", Compose: okFile + "    build: .\n    env_file: app.env\n", Env: "OTEL_X=x", Guard: GuardOff}
	if err := r.Run(context.Background(), "", p, &bytes.Buffer{}, "up"); err != nil || !started() {
		t.Errorf("a trusted project was refused: %v", err)
	}
	r.Guarded, p.Guard = false, GuardUnset
	if err := r.Run(context.Background(), "", p, &bytes.Buffer{}, "up"); err != nil || !started() {
		t.Errorf("a server without CON10ER Cloud refused: %v", err)
	}
}

// Ordinary files keep their meaning on their way through the guard.
func TestGuardKeepsFiles(t *testing.T) {
	bin, err := Find("")
	if err != nil {
		t.Skip(err)
	}
	r := &Runner{Binary: bin, WorkDir: t.TempDir(), Timeout: time.Minute}
	p := Project{Name: "shop", Env: "TAG=1.27\nCOMPOSE_PROFILES=extra\nMY_DOCKER_HOST=a\nDOCKER_INFLUXDB_INIT_MODE=setup\n", Secrets: map[string]string{"DB_PASS": "s3cret-value"}, Compose: `
version: "3.9"
name: other
x-common: &common
  restart: unless-stopped
  environment: &env
    DAY: 2024-01-02
    MODE: 0644
    ON: "yes"
    TIME: "12:34"
services:
  web:
    <<: *common
    image: nginx:${TAG}
    environment:
      <<: *env
      PASS: ${DB_PASS}
      DAY: 2025-01-01
    ports: ["${BIND:-127.0.0.1}:8080:80", "443:443/udp"]
    volumes: [data:/data]
    configs: [{source: conf, target: /c, mode: 0440}]
    healthcheck: {test: ["CMD", "true"], interval: 10s}
    depends_on: {db: {condition: service_started}}
  db:
    <<: *common
    image: postgres
    profiles: [extra]
    command: ["-c", "a: b # no comment"]
volumes: {data: {}}
configs: {conf: {content: "a ${TAG}\nb: 'c'\n"}}
`}
	config := func(g Guard) string {
		q := p
		q.Guard = g
		s, err := r.Services(context.Background(), q)
		if err != nil {
			t.Fatal(err)
		}
		return string(s["web"]) + string(s["db"])
	}
	if a, b := config(GuardOff), config(GuardServer); a != b || !strings.Contains(a, "2025-01-01") {
		t.Errorf("the guard changed the file:\n%s\n%s", a, b)
	}
}

func TestCloudFile(t *testing.T) {
	bin, err := Find("")
	if err != nil {
		t.Skip(err)
	}
	r := &Runner{Binary: bin, WorkDir: t.TempDir(), Timeout: time.Minute, Guarded: true}
	p := Project{Name: "shop", Guard: GuardCloud, Prefix: "cabcdefghij-", MaxContainers: 5, Compose: `
services:
  web:
    image: nginx
    container_name: ${NAME:-web}
    ports: ["${P:-8080}:80", "53:53/udp", {target: 90, published: 9000, protocol: udp}, 3000-3002]
    networks: [proxy, default]
    volumes: [data:/data, media:/media, /tmp/x]
  side:
    image: busybox
    network_mode: container:web
volumes:
  data: {name: shop-data}
  media: {external: true}
networks:
  proxy: {external: true, name: other_default}
`}
	q, err := r.guarded(p, true)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`container_name: "cabcdefghij-${NAME:-web}"`, `name: "cabcdefghij-shop-data"`, `name: "cabcdefghij-media"`,
		`name: "cabcdefghij-other_default"`, `network_mode: "container:cabcdefghij-web"`, `- "80"`, `- "53/udp"`, `- "90/udp"`, `- "3000-3002"`} {
		if !strings.Contains(q.Compose, want) {
			t.Errorf("%s is missing in\n%s", want, q.Compose)
		}
	}
	if q.Name != "cabcdefghij-shop" || strings.Contains(q.Compose, "ports:") {
		t.Errorf("name %s, compose\n%s", q.Name, q.Compose)
	}
	v, err := r.Validate(context.Background(), p)
	if err != nil || !v.Valid {
		t.Errorf("an ordinary file: %+v %v", v, err)
	}
	// Everything that does not work is told at once.
	p.Compose = `
services:
  a:
    image: x
    privileged: true
    network_mode: host
    pid: host
    ipc: host
    cap_add: [CHOWN, SYS_ADMIN]
    security_opt: [apparmor=unconfined]
    volumes: ["/etc:/e", "./conf:/c", "/var/run/docker.sock:/var/run/docker.sock", "${DIR:-/srv}:/s"]
    extra_hosts: ["h:host-gateway"]
    ulimits: {rtprio: 1}
    labels: {io.con10er.role: server}
    logging: {driver: syslog}
    oom_score_adj: -5
  b:
    image: x
    deploy: {replicas: 7}
    networks: {default: {ipv4_address: 10.0.0.5}}
    volumes: [vol:/v, "v:/v"]
    secrets: [s]
networks: {default: {ipam: {config: [{subnet: 10.0.0.0/24}]}, driver_opts: {a: b}}}
volumes: {vol: {driver_opts: {type: none, o: bind, device: /etc}}}
secrets: {s: {external: true}}
`
	if v, err = r.Validate(context.Background(), p); err != nil || v.Valid {
		t.Fatalf("%+v %v", v, err)
	}
	all := ""
	for _, is := range v.Issues {
		all += is.Text() + "\n"
	}
	for _, want := range []string{"privileged", "network_mode: host", "pid: host", "ipc: host", "SYS_ADMIN", "apparmor", "Ziel /e", "Ziel /c", "Docker-Socket",
		"Ziel /s", "host-gateway", "rtprio", "io.con10er.role", "syslog", "oom_score_adj", "mehr als 5 Container", "feste Adressen", "Volume vol", "mindestens zwei Zeichen", "IP-Bereiche", "secrets.s",
		"Dienst a, Zeile 5: privileged"} {
		if !strings.Contains(all, want) {
			t.Errorf("%q is missing in\n%s", want, all)
		}
	}
	for _, k := range []string{"devices: [/dev/sda]", "sysctls: {a: 1}", "runtime: runc", "cgroup_parent: x", "userns_mode: host", "gpus: all"} {
		p.Compose = okFile + "    " + k + "\n"
		if v, err := r.Validate(context.Background(), p); err != nil || v.Valid || !strings.Contains(v.Issues[0].Message, "CON10ER Cloud") {
			t.Errorf("%s: %+v %v", k, v, err)
		}
		if _, err := r.Services(context.Background(), Project{Name: "a", Compose: p.Compose}); err != nil {
			t.Errorf("%s on an own host: %v", k, err)
		}
	}
	if err := r.Run(context.Background(), "", Project{Name: "a", Compose: okFile, Guard: GuardCloud}, &bytes.Buffer{}, "up"); err == nil {
		t.Error("a shared host without a prefix")
	}
}

func FuzzGuard(f *testing.F) {
	f.Add(okFile, "A=1")
	f.Add("x: &a {provider: {type: id}}\nservices: {w: {<<: *a}}", "COMPOSE_FILE=x")
	f.Fuzz(func(t *testing.T, file, env string) {
		root, err := guard(Project{Compose: file, Env: env, Guard: GuardCloud})
		if err != nil {
			return
		}
		each(get(root, "services"), func(_, svc *yamlNode) {
			each(svc, func(k, _ *yamlNode) {
				if !serviceKeys[k.Value] {
					t.Errorf("%q came through", k.Value)
				}
			})
		})
	})
}

type yamlNode = yaml.Node

// Whatever character is before the =: when Compose takes the variable, the
// guard has found it.
func TestGuardEnvLikeCompose(t *testing.T) {
	bin, err := Find("")
	if err != nil {
		t.Skip(err)
	}
	file := okFile + "  hidden:\n    image: nginx\n    profiles: [x]\n"
	var chars []rune
	for c := rune(1); c <= 0x20; c++ {
		chars = append(chars, c)
	}
	chars = append(chars, 0x7f, 0x85, 0xa0, 0x1680, 0x2000, 0x2007, 0x200b, 0x2028, 0x2029, 0x202f, 0x205f, 0x3000, 0xfeff)
	taken := 0
	for _, c := range chars {
		for _, format := range []string{"COMPOSE_PROFILES%s=x", "%sCOMPOSE_PROFILES=x", "A=1%sCOMPOSE_PROFILES=x", "export%sCOMPOSE_PROFILES%[1]s=x"} {
			env := fmt.Sprintf(format, string(c))
			r := &Runner{Binary: bin, WorkDir: t.TempDir(), Timeout: time.Minute}
			svcs, err := r.Services(context.Background(), Project{Name: "shop", Compose: file, Env: env})
			if err != nil || len(svcs) != 2 {
				continue // refused or not taken
			}
			taken++
			if len(guardEnv(strings.ReplaceAll(env, "PROFILES", "BAKE"))) == 0 {
				t.Errorf("compose reads %q, the guard does not", env)
			}
		}
	}
	if taken < 8 {
		t.Errorf("compose took the variable only %d times: the test no longer tests anything", taken)
	}
}

// Everything that is wrong is told at once, although compose is not asked.
func TestGuardTellsEverything(t *testing.T) {
	r, started := spyRunner(t)
	v, err := r.Validate(context.Background(), Project{Name: "shop", Guard: GuardCloud, Prefix: "cabcdefghij-", Compose: `services:
  web:
    image: nginx:1
    env_file: x.env
    network_mode: host
  db:
    image: postgres:17
    privileged: true
    cap_add: [SYS_ADMIN, CHOWN]
    volumes: ["/srv/db:/data", "data:/x", "/var/run/docker.sock:/var/run/docker.sock"]
    devices: ["/dev/kvm"]
volumes: {data: {}}
`})
	if err != nil || v.Valid || started() {
		t.Fatalf("%+v %v", v, err)
	}
	all := ""
	for _, is := range v.Issues {
		all += is.Text() + "\n"
	}
	for _, want := range []string{"Dienst web, Zeile 4: env_file", "Dienst web, Zeile 5: network_mode: host", "Zeile 8: privileged", "SYS_ADMIN", "Ziel /data", "Docker-Socket", "devices"} {
		if !strings.Contains(all, want) {
			t.Errorf("%q missing in:\n%s", want, all)
		}
	}
	if len(v.Issues) != 7 {
		t.Errorf("%d problems:\n%s", len(v.Issues), all)
	}
}
