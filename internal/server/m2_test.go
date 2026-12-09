package server

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
)

func (c *cl) wsDial(t *testing.T, path string) (*websocket.Conn, int) {
	t.Helper()
	hdr := http.Header{}
	for _, ck := range c.h.Jar.Cookies(mustURL(c.e.srv.URL)) {
		hdr.Add("Cookie", ck.Name+"="+ck.Value)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	ws, res, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(c.e.srv.URL, "http")+"/api/v1"+path, &websocket.DialOptions{HTTPHeader: hdr})
	code := 0
	if res != nil {
		code = res.StatusCode
		if res.Body != nil {
			_ = res.Body.Close()
		}
	}
	if err != nil {
		return nil, code
	}
	return ws, code
}

func TestEnvironmentManagement(t *testing.T) {
	e := newEnv(t)
	admin := e.admin()
	viewer := e.userWithRole(admin, "viewer1", auth.RoleViewer)

	if code := viewer.do("POST", "/environments", api.CreateEnvironmentRequest{Name: "edge"}, nil); code != 403 {
		t.Fatalf("viewer create: %d", code)
	}
	var env api.Environment
	if code := admin.do("POST", "/environments", api.CreateEnvironmentRequest{Name: "edge"}, &env); code != 201 ||
		env.Kind != api.EnvironmentKindAgent || env.Status != api.EnvironmentStatusPending {
		t.Fatalf("create: %d %+v", code, env)
	}
	if code := admin.do("POST", "/environments", api.CreateEnvironmentRequest{Name: "edge"}, nil); code != 409 {
		t.Fatalf("duplicate: %d", code)
	}
	var enr api.Enrollment
	if code := admin.do("POST", "/environments/"+env.Id+"/enrollment", nil, &enr); code != 201 ||
		!strings.HasPrefix(enr.Token, "c10e_") || !strings.Contains(enr.Command, enr.Token) || !strings.Contains(enr.Command, enr.CaFingerprint) {
		t.Fatalf("enrollment: %d %+v", code, enr)
	}
	if code := admin.do("POST", "/environments/"+e.envID+"/enrollment", nil, nil); code != 409 {
		t.Fatalf("enroll local: %d", code)
	}
	newName := "edge-1"
	if code := admin.do("PATCH", "/environments/"+env.Id, api.UpdateEnvironmentRequest{Name: &newName}, &env); code != 200 || env.Name != newName {
		t.Fatalf("rename: %d %+v", code, env)
	}
	var st api.HostStats
	if code := viewer.do("GET", "/environments/"+e.envID+"/stats", nil, &st); code != 200 || st.MemoryTotalBytes == 0 {
		t.Fatalf("local stats: %d %+v", code, st)
	}
	if code := admin.do("GET", "/environments/"+env.Id+"/stats", nil, nil); code != 503 {
		t.Fatalf("offline agent stats: %d", code)
	}
	if code := admin.do("DELETE", "/environments/"+e.envID, nil, nil); code != 409 {
		t.Fatalf("delete local: %d", code)
	}
	if code := admin.do("DELETE", "/environments/"+env.Id, nil, nil); code != 204 {
		t.Fatalf("delete: %d", code)
	}
	if code := admin.do("GET", "/environments/"+env.Id, nil, nil); code != 404 {
		t.Fatalf("deleted env: %d", code)
	}
}

func TestTerminalAndStats(t *testing.T) {
	dc := dockerClient(t)
	e := newEnv(t)
	admin := e.admin()
	viewer := e.userWithRole(admin, "viewer2", auth.RoleViewer)
	auditor := e.userWithRole(admin, "auditor2", auth.RoleAuditor)
	id := runBusybox(t, dc, "c10-term-"+strings.ReplaceAll(t.Name(), "/", "-"), nil, "sleep", "300")
	base := "/environments/" + e.envID + "/containers/" + id

	if _, code := viewer.wsDial(t, base+"/exec"); code != 403 {
		t.Fatalf("viewer exec: %d", code)
	}
	ws, code := admin.wsDial(t, base+"/exec?cmd=sh&cols=100&rows=30")
	if ws == nil {
		t.Fatalf("exec dial: %d", code)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	send := func(v any) {
		b, _ := json.Marshal(v)
		if err := ws.Write(ctx, websocket.MessageText, b); err != nil {
			t.Fatal(err)
		}
	}
	send(terminalInput{Type: "resize", Cols: 120, Rows: 40})
	send(terminalInput{Type: "input", Data: "echo hello-$((6*7))\n"})
	var out strings.Builder
	var hello terminalHello
	for !strings.Contains(out.String(), "hello-42") {
		typ, data, err := ws.Read(ctx)
		if err != nil {
			t.Fatalf("read: %v (got %q)", err, out.String())
		}
		if typ == websocket.MessageBinary {
			out.Write(data)
		} else if hello.Type == "" {
			_ = json.Unmarshal(data, &hello)
		}
	}
	if hello.Type != "session" || hello.ID == "" || !hello.Recording {
		t.Fatalf("hello: %+v", hello)
	}
	send(terminalInput{Type: "input", Data: "exit 3\n"})
	for {
		if _, _, err := ws.Read(ctx); err != nil {
			if websocket.CloseStatus(err) != websocket.StatusNormalClosure || !strings.Contains(err.Error(), "exit 3") {
				t.Fatalf("close: %v", err)
			}
			break
		}
	}
	var sessions []api.TerminalSession
	deadline := time.Now().Add(5 * time.Second)
	for {
		if code := auditor.do("GET", "/terminal-sessions", nil, &sessions); code != 200 {
			t.Fatalf("sessions: %d", code)
		}
		if len(sessions) == 1 && sessions[0].ExitCode != nil || time.Now().After(deadline) {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if len(sessions) != 1 || sessions[0].ExitCode == nil || *sessions[0].ExitCode != 3 || !sessions[0].HasRecording {
		t.Fatalf("session: %+v", sessions)
	}
	if code := viewer.do("GET", "/terminal-sessions", nil, nil); code != 403 {
		t.Fatalf("viewer sessions: %d", code)
	}
	req, _ := http.NewRequest("GET", e.srv.URL+"/api/v1/terminal-sessions/"+sessions[0].Id+"/recording", nil)
	res, err := auditor.h.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var lines []json.RawMessage
	dec := json.NewDecoder(res.Body)
	for dec.More() {
		var m json.RawMessage
		if err := dec.Decode(&m); err != nil {
			break
		}
		lines = append(lines, m)
	}
	_ = res.Body.Close()
	if res.StatusCode != 200 || len(lines) < 2 || !strings.Contains(string(lines[0]), `"version":2`) {
		t.Fatalf("recording: %d %d lines", res.StatusCode, len(lines))
	}

	// Stats stream.
	sws, code := viewer.wsDial(t, base+"/stats/stream")
	if sws == nil {
		t.Fatalf("stats dial: %d", code)
	}
	defer func() { _ = sws.CloseNow() }()
	_, data, err := sws.Read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var cs containerStats
	if err := json.Unmarshal(data, &cs); err != nil || cs.At.IsZero() {
		t.Fatalf("stats: %s %v", data, err)
	}
}
