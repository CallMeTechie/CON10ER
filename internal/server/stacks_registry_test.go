package server

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/callmetechie/con10er/internal/api"
)

const testRegistryImage = "mirror.gcr.io/library/registry:2"

// dockerCLI runs the docker CLI with an optional private DOCKER_CONFIG.
func dockerCLI(ctx context.Context, cfgDir, stdin string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "docker", args...)
	cmd.Env = os.Environ()
	if cfgDir != "" {
		cmd.Env = append(cmd.Env, "DOCKER_CONFIG="+cfgDir)
	}
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

// startAuthRegistry runs a local registry with basic auth on a random port
// of 127.0.0.1 (Docker pulls from localhost without TLS) and returns its
// host:port.
func startAuthRegistry(t *testing.T, user, pass string) string {
	t.Helper()
	ctx := context.Background()
	if _, err := exec.LookPath("docker"); err != nil {
		t.Skip("docker CLI not available")
	}
	if _, err := dockerCLI(ctx, "", "", "image", "inspect", testRegistryImage); err != nil {
		pctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
		defer cancel()
		if out, err := dockerCLI(pctx, "", "", "pull", testRegistryImage); err != nil {
			t.Skipf("registry image not available: %v: %s", err, out)
		}
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(pass), bcrypt.DefaultCost)
	if err != nil {
		t.Fatal(err)
	}
	htpasswd := filepath.Join(t.TempDir(), "htpasswd")
	if err := os.WriteFile(htpasswd, []byte(user+":"+string(hash)+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	name := uniqueName("c10testreg")
	if out, err := dockerCLI(ctx, "", "", "create", "--name", name, "-p", "127.0.0.1::5000",
		"-e", "REGISTRY_AUTH=htpasswd", "-e", "REGISTRY_AUTH_HTPASSWD_REALM=c10test",
		"-e", "REGISTRY_AUTH_HTPASSWD_PATH=/auth/htpasswd", testRegistryImage); err != nil {
		t.Fatalf("create registry: %v: %s", err, out)
	}
	t.Cleanup(func() { _, _ = dockerCLI(context.Background(), "", "", "rm", "-f", "-v", name) })
	// Copied rather than bind-mounted, so it works whatever the daemon sees
	// of this file system.
	if out, err := dockerCLI(ctx, "", "", "cp", filepath.Dir(htpasswd)+"/.", name+":/auth"); err != nil {
		t.Fatalf("copy htpasswd: %v: %s", err, out)
	}
	if out, err := dockerCLI(ctx, "", "", "start", name); err != nil {
		t.Fatalf("start registry: %v: %s", err, out)
	}
	out, err := dockerCLI(ctx, "", "", "port", name, "5000/tcp")
	if err != nil {
		t.Fatalf("registry port: %v: %s", err, out)
	}
	_, port, ok := strings.Cut(strings.Fields(out)[0], ":")
	if !ok {
		t.Fatalf("registry port: %q", out)
	}
	return "127.0.0.1:" + port
}

// The dry run of a stack (plan) pulls missing images and so needs the
// registry logins the deploy uses.
func TestStackPlanPrivateRegistry(t *testing.T) {
	if testCompose(t) == nil {
		t.Skip("docker-compose not available")
	}
	dockerClient(t) // skips without Docker or busybox:1.37
	const user, pass = "robot", "s3cret-pull"
	reg := startAuthRegistry(t, user, pass)
	ctx := context.Background()

	// Push busybox as a private image with a login in a private config.
	cfgDir := t.TempDir()
	ref := reg + "/c10test/busybox:" + uniqueName("t")
	if out, err := dockerCLI(ctx, "", "", "tag", "busybox:1.37", ref); err != nil {
		t.Fatalf("tag: %v: %s", err, out)
	}
	t.Cleanup(func() { _, _ = dockerCLI(context.Background(), "", "", "rmi", "-f", ref) })
	var loginErr error
	for range 30 { // the registry needs a moment to listen
		var out string
		if out, loginErr = dockerCLI(ctx, cfgDir, pass, "login", "-u", user, "--password-stdin", reg); loginErr == nil {
			break
		} else if strings.Contains(out, "unauthorized") {
			t.Fatalf("login: %s", out)
		}
		time.Sleep(200 * time.Millisecond)
	}
	if loginErr != nil {
		t.Fatalf("login: %v", loginErr)
	}
	pctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	if out, err := dockerCLI(pctx, cfgDir, "", "push", ref); err != nil {
		t.Fatalf("push: %v: %s", err, out)
	}
	// Only the registry has the image now.
	if out, err := dockerCLI(ctx, "", "", "rmi", ref); err != nil {
		t.Fatalf("rmi: %v: %s", err, out)
	}

	e := newEnv(t)
	admin := e.admin()
	compose := "services:\n  app:\n    image: " + ref + "\n    command: [\"sleep\", \"300\"]\n"
	var st api.StackDetail
	if code := admin.do("POST", "/environments/"+e.envID+"/stacks", api.CreateStackRequest{Name: uniqueName("c10plan"), Compose: compose}, &st); code != 201 {
		t.Fatalf("create stack: %d", code)
	}
	t.Cleanup(func() { admin.do("DELETE", "/stacks/"+*st.Id+"?down=true", nil, nil) })

	// Without a registry login the dry run fails.
	var plan api.StackPlan
	if code := admin.do("POST", "/stacks/"+*st.Id+"/plan", nil, &plan); code != 200 || plan.Valid ||
		!strings.Contains(strings.ToLower(plan.Output), "unauthorized") && !strings.Contains(plan.Output, "no basic auth credentials") {
		t.Fatalf("plan without login: %d valid=%v output=%s", code, plan.Valid, plan.Output)
	}

	in := api.RegistryCredentialInput{Host: reg, Username: user, Password: ptr(pass)}
	var c api.RegistryCredential
	if code := admin.do("POST", "/registry-credentials", in, &c); code != 201 {
		t.Fatalf("registry credential: %d", code)
	}
	plan = api.StackPlan{}
	if code := admin.do("POST", "/stacks/"+*st.Id+"/plan", nil, &plan); code != 200 || !plan.Valid {
		t.Fatalf("plan with login: %d valid=%v output=%s", code, plan.Valid, plan.Output)
	}
}
