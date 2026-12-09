package server

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/moby/moby/client"

	"github.com/callmetechie/con10er/internal/agent"
	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/store"
)

// shellDial opens the host terminal and returns the error code on refusal.
func (c *cl) shellDial(t *testing.T, envID string) (*websocket.Conn, int, string) {
	t.Helper()
	hdr := http.Header{}
	if c.bearer != "" {
		hdr.Set("Authorization", "Bearer "+c.bearer)
	} else {
		for _, ck := range c.h.Jar.Cookies(mustURL(c.e.srv.URL)) {
			hdr.Add("Cookie", ck.Name+"="+ck.Value)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	url := "ws" + strings.TrimPrefix(c.e.srv.URL, "http") + "/api/v1/environments/" + envID + "/host-shell?cols=100&rows=30"
	ws, res, err := websocket.Dial(ctx, url, &websocket.DialOptions{HTTPHeader: hdr})
	if err == nil {
		return ws, res.StatusCode, ""
	}
	if res == nil {
		t.Fatalf("dial: %v", err)
	}
	var e api.Error
	if res.Body != nil {
		_ = json.NewDecoder(res.Body).Decode(&e)
		_ = res.Body.Close()
	}
	return nil, res.StatusCode, e.Code
}

func (e *env) agentEnv(id string) {
	e.t.Helper()
	if err := e.db.CreateEnvironment(context.Background(), store.Environment{ID: id, Name: id, Kind: store.EnvironmentAgent, CreatedAt: time.Now()}); err != nil {
		e.t.Fatal(err)
	}
}

// shellAdmin returns the administrator with host:shell on envID.
func (e *env) shellAdmin(envID string) *cl {
	e.t.Helper()
	admin := e.admin()
	e.newRole(admin, "host-operator", auth.PermHostShell)
	e.bind(admin, api.SubjectTypeUser, admin.me().User.Id, "host-operator", envID)
	return admin
}

func TestHostShellRefusals(t *testing.T) {
	e := newEnv(t)
	e.agentEnv("edge")
	admin := e.admin()
	op := e.userWithRole(admin, "op", auth.RoleOperator)

	// Administrators do not hold host:shell implicitly.
	if _, st, code := admin.shellDial(t, "edge"); st != 403 || code != "forbidden" {
		t.Fatalf("admin without binding: %d %s", st, code)
	}
	if _, st, code := op.shellDial(t, "edge"); st != 403 || code != "forbidden" {
		t.Fatalf("operator: %d %s", st, code)
	}
	e.newRole(admin, "host-operator", auth.PermHostShell)
	if code := admin.do("POST", "/role-bindings", api.CreateRoleBindingRequest{SubjectType: api.SubjectTypeUser,
		SubjectId: admin.me().User.Id, Role: "host-operator"}, nil); code != 400 {
		t.Fatalf("global host:shell binding: %d", code)
	}
	e.bind(admin, api.SubjectTypeUser, admin.me().User.Id, "host-operator", "edge")

	// The local environment never has a host terminal.
	e.bind(admin, api.SubjectTypeUser, admin.me().User.Id, "host-operator", e.envID)
	if _, st, code := admin.shellDial(t, e.envID); st != 409 || code != "host_shell_unavailable" {
		t.Fatalf("local: %d %s", st, code)
	}
	if st, code := errCode(t, admin, "PATCH", "/environments/"+e.envID, api.UpdateEnvironmentRequest{HostShellEnabled: ptr(true)}); st != 409 || code != "host_shell_unavailable" {
		t.Fatalf("enable on local: %d %s", st, code)
	}

	if _, st, code := admin.shellDial(t, "edge"); st != 403 || code != "host_shell_disabled" {
		t.Fatalf("not enabled: %d %s", st, code)
	}
	// Only settings:manage may switch it on.
	if code := op.do("PATCH", "/environments/edge", api.UpdateEnvironmentRequest{HostShellEnabled: ptr(true)}, nil); code != 403 {
		t.Fatalf("operator enables: %d", code)
	}
	var env api.Environment
	if code := admin.do("PATCH", "/environments/edge", api.UpdateEnvironmentRequest{HostShellEnabled: ptr(true)}, &env); code != 200 ||
		env.HostShellEnabled == nil || !*env.HostShellEnabled {
		t.Fatalf("enable: %d %+v", code, env.HostShellEnabled)
	}

	// No second factor at all.
	if _, st, code := admin.shellDial(t, "edge"); st != 403 || code != "mfa_not_configured" {
		t.Fatalf("no 2FA: %d %s", st, code)
	}
	secret, _ := enableTOTP(t, admin)
	// Fresh second factor, but the agent is not connected.
	if _, st, code := admin.shellDial(t, "edge"); st != 409 || code != "agent_offline" {
		t.Fatalf("offline: %d %s", st, code)
	}
	e.ageMFA(t, admin)
	if _, st, code := admin.shellDial(t, "edge"); st != 403 || code != "step_up_required" {
		t.Fatalf("stale 2FA: %d %s", st, code)
	}
	otp := totpAt(t, secret, 30*time.Second)
	if code := admin.do("POST", "/auth/mfa/verify", api.SecondFactorRequest{Method: api.SecondFactorMethodTotp, Code: &otp}, nil); code != 200 {
		t.Fatalf("step-up: %d", code)
	}
	if _, st, code := admin.shellDial(t, "edge"); st != 409 || code != "agent_offline" {
		t.Fatalf("after step-up: %d %s", st, code)
	}

	// API tokens never open a host terminal.
	var created api.ApiTokenCreated
	if code := admin.do("POST", "/auth/tokens", api.CreateTokenRequest{Name: "t"}, &created); code != 201 {
		t.Fatalf("token: %d", code)
	}
	if _, st, code := e.withToken(created.Secret).shellDial(t, "edge"); st != 403 || code != "session_required" {
		t.Fatalf("token: %d %s", st, code)
	}

	events, err := e.db.ListAudit(context.Background(), store.AuditFilter{ActionPrefix: "host.shell", Limit: 50})
	if err != nil || len(events) < 4 {
		t.Fatalf("denials not audited: %d %v", len(events), err)
	}
	if ev, _ := e.db.ListAudit(context.Background(), store.AuditFilter{ActionPrefix: "environment.host_shell.enable"}); len(ev) != 1 {
		t.Fatalf("toggle not audited: %d", len(ev))
	}
}

func TestHostShellAgent(t *testing.T) {
	dc := dockerClient(t)
	e := newEnv(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Enroll a real agent with the host terminal switched on. The test uses
	// busybox and a plain shell instead of nsenter into the test machine.
	e.agentEnv("edge")
	if err := e.hub.Register("edge"); err != nil {
		t.Fatal(err)
	}
	if err := e.db.SetEnrollToken(ctx, "edge", HashEnrollToken("tok"), time.Now().Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	cfg := agent.Config{ServerURL: e.srv.URL, DataDir: t.TempDir(), DockerHost: "unix://" + dockerSock,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), ReconnectBase: 50 * time.Millisecond,
		HostShell: true, HostShellImage: "busybox:1.37", HostShellCommand: []string{"sh"}}
	if _, err := agent.Enroll(ctx, cfg, "tok", ""); err != nil {
		t.Fatal(err)
	}
	a, err := agent.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = a.Run(ctx) }()
	deadline := time.Now().Add(10 * time.Second)
	for !e.hub.Online("edge") {
		if time.Now().After(deadline) {
			t.Fatal("agent did not connect")
		}
		time.Sleep(20 * time.Millisecond)
	}

	admin := e.shellAdmin("edge")
	admin.do("PATCH", "/environments/edge", api.UpdateEnvironmentRequest{HostShellEnabled: ptr(true)}, nil)
	enableTOTP(t, admin)

	ws, st, code := admin.shellDial(t, "edge")
	if ws == nil {
		t.Fatalf("open: %d %s", st, code)
	}
	defer func() { _ = ws.CloseNow() }()
	send := func(ws *websocket.Conn, in terminalInput) {
		b, _ := json.Marshal(in)
		if err := ws.Write(ctx, websocket.MessageText, b); err != nil {
			t.Fatal(err)
		}
	}
	readUntil := func(ws *websocket.Conn, want string) {
		t.Helper()
		rctx, rcancel := context.WithTimeout(ctx, 20*time.Second)
		defer rcancel()
		var out strings.Builder
		for !strings.Contains(out.String(), want) {
			_, data, err := ws.Read(rctx)
			if err != nil {
				t.Fatalf("waiting for %q: %v (got %q)", want, err, out.String())
			}
			out.Write(data)
		}
	}
	send(ws, terminalInput{Type: "resize", Cols: 120, Rows: 40})
	send(ws, terminalInput{Type: "input", Data: "echo hello-$((40+2))\n"})
	readUntil(ws, "hello-42")

	// The helper container is privileged and shares the host's PID namespace.
	list, err := dc.ContainerList(ctx, client.ContainerListOptions{Filters: make(client.Filters).Add("label", "con10er.hostshell=true")})
	if err != nil || len(list.Items) != 1 {
		t.Fatalf("helper container: %v %d", err, len(list.Items))
	}
	helper := list.Items[0].ID
	insp, err := dc.ContainerInspect(ctx, helper, client.ContainerInspectOptions{})
	if err != nil || !insp.Container.HostConfig.Privileged || string(insp.Container.HostConfig.PidMode) != "host" {
		t.Fatalf("helper config: %v %+v", err, insp.Container.HostConfig)
	}

	// Two sessions per host by default; the third is refused.
	ws2, st, _ := admin.shellDial(t, "edge")
	if ws2 == nil {
		t.Fatalf("second session: %d", st)
	}
	if _, st, code := admin.shellDial(t, "edge"); st != 429 || code != "too_many_sessions" {
		t.Fatalf("third session: %d %s", st, code)
	}
	_ = ws2.Close(websocket.StatusNormalClosure, "")

	send(ws, terminalInput{Type: "input", Data: "exit 3\n"})
	rctx, rcancel := context.WithTimeout(ctx, 20*time.Second)
	defer rcancel()
	for {
		if _, _, err := ws.Read(rctx); err != nil {
			var ce websocket.CloseError
			if !errors.As(err, &ce) || ce.Reason != "exit 3" {
				t.Fatalf("close: %v", err)
			}
			break
		}
	}

	// Recorded with input, ended, audited, and the helpers are gone.
	var sessions []api.TerminalSession
	deadline = time.Now().Add(10 * time.Second)
	for {
		sessions = nil
		admin.do("GET", "/terminal-sessions", nil, &sessions)
		ended := 0
		for _, s := range sessions {
			if s.Kind == api.TerminalSessionKindHost && s.EndedAt != nil {
				ended++
			}
		}
		if ended == 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("sessions: %+v", sessions)
		}
		time.Sleep(50 * time.Millisecond)
	}
	var first api.TerminalSession
	for _, s := range sessions {
		if s.ExitCode != nil && *s.ExitCode == 3 {
			first = s
		}
	}
	if !first.HasRecording {
		t.Fatalf("no exit code / recording: %+v", sessions)
	}
	rec, err := e.db.ListTerminalSessions(ctx, 10)
	if err != nil {
		t.Fatal(err)
	}
	var path string
	for _, r := range rec {
		if r.ID == first.Id {
			path = r.Recording
		}
	}
	f, err := os.Open(path) //nolint:gosec // test file
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	kinds := map[string]bool{}
	sc := bufio.NewScanner(f)
	sc.Scan() // header
	for sc.Scan() {
		var ev []any
		if json.Unmarshal(sc.Bytes(), &ev) == nil && len(ev) == 3 {
			kinds[ev[1].(string)] = true
		}
	}
	if !kinds["i"] || !kinds["o"] || !kinds["r"] {
		t.Fatalf("recording events: %v", kinds)
	}
	// The end of a session is audited after its connection closed, which
	// can lag behind the client a little.
	for _, action := range []string{"host.shell.start", "host.shell.end"} {
		auditDeadline := time.Now().Add(10 * time.Second)
		for {
			ev, _ := e.db.ListAudit(ctx, store.AuditFilter{ActionPrefix: action})
			if len(ev) >= 2 {
				break
			}
			if time.Now().After(auditDeadline) {
				t.Fatalf("%s audited %d times", action, len(ev))
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
	deadline = time.Now().Add(20 * time.Second)
	for {
		list, err := dc.ContainerList(ctx, client.ContainerListOptions{All: true, Filters: make(client.Filters).Add("label", "con10er.hostshell=true")})
		if err == nil && len(list.Items) == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("helper containers left: %d", len(list.Items))
		}
		time.Sleep(100 * time.Millisecond)
	}
}
