package mcp

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type fakeBackend struct{}

func (fakeBackend) Tools(context.Context) []Tool {
	return []Tool{{Name: "echo", Description: "echo", InputSchema: map[string]any{"type": "object"}}}
}

func (fakeBackend) Call(_ context.Context, name string, args json.RawMessage) (CallResult, error) {
	if name != "echo" {
		return CallResult{}, ErrUnknownTool
	}
	return CallResult{Text: string(args)}, nil
}

func post(t *testing.T, h http.Handler, body string, hdr map[string]string) (int, string) {
	t.Helper()
	r := httptest.NewRequest("POST", "/mcp", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	for k, v := range hdr {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	b, _ := io.ReadAll(w.Body)
	return w.Code, string(b)
}

func TestServer(t *testing.T) {
	s := &Server{Name: "t", Version: "1"}
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { s.ServeHTTP(w, r, fakeBackend{}) })

	code, body := post(t, h, `{"jsonrpc":"2.0","id":"a","method":"initialize","params":{"protocolVersion":"1999-01-01"}}`, nil)
	if code != 200 || !strings.Contains(body, `"protocolVersion":"`+LatestVersion+`"`) || !strings.Contains(body, `"id":"a"`) {
		t.Fatalf("initialize: %d %s", code, body)
	}
	code, body = post(t, h, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"echo","arguments":{"x":1}}}`, nil)
	if code != 200 || !strings.Contains(body, `{\"x\":1}`) || !strings.Contains(body, `"isError":false`) {
		t.Fatalf("call: %d %s", code, body)
	}
	if _, body = post(t, h, `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"nope"}}`, nil); !strings.Contains(body, "-32602") {
		t.Fatalf("unknown tool: %s", body)
	}
	if _, body = post(t, h, `{not json`, nil); !strings.Contains(body, "-32700") {
		t.Fatalf("parse error: %s", body)
	}
	if code, _ = post(t, h, `{"jsonrpc":"2.0","method":"notifications/initialized"}`, nil); code != 202 {
		t.Fatalf("notification: %d", code)
	}
	if code, _ = post(t, h, `{"jsonrpc":"2.0","id":1,"method":"ping"}`, map[string]string{"MCP-Protocol-Version": "1.0"}); code != 400 {
		t.Fatalf("bad protocol header: %d", code)
	}
	if code, _ = post(t, h, `{"jsonrpc":"2.0","id":1,"method":"ping"}`, map[string]string{"Content-Type": "text/plain"}); code != 415 {
		t.Fatalf("content type: %d", code)
	}
	if _, body = post(t, h, `{"jsonrpc":"1.0","id":1,"method":"ping"}`, nil); !strings.Contains(body, "-32600") {
		t.Fatalf("version: %s", body)
	}
	r := httptest.NewRequest("DELETE", "/mcp", nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 405 {
		t.Fatalf("DELETE: %d", w.Code)
	}
}
