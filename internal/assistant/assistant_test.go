package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestRedactor(t *testing.T) {
	r := NewRedactor([]string{"hunter2-secret", "ab", "quote\"d-value", "line-one-key\nline-two-key", "hunter2-secret-longer"})
	cases := map[string]string{
		"pw=hunter2-secret;":         "pw=[REDACTED];",
		"pw=hunter2-secret-longer":   "pw=[REDACTED]",
		"short ab stays":             "short ab stays",
		`{"v":"quote\"d-value"}`:     `{"v":"[REDACTED]"}`,
		"line-two-key appears alone": "[REDACTED] appears alone",
	}
	for in, want := range cases {
		if got := r.Redact(in); got != want {
			t.Errorf("Redact(%q) = %q, want %q", in, got, want)
		}
	}
	var nilR *Redactor
	if nilR.Redact("x") != "x" {
		t.Error("nil redactor")
	}
}

func TestUnifiedDiff(t *testing.T) {
	a := "a\nb\nc\nd\n"
	b := "a\nb\nC\nd\ne\n"
	d := UnifiedDiff("alt", "neu", a, b)
	for _, want := range []string{"--- alt", "+++ neu", "-c", "+C", "+e", " a"} {
		if !strings.Contains(d, want) {
			t.Errorf("diff misses %q:\n%s", want, d)
		}
	}
	if UnifiedDiff("a", "b", a, a) != "" {
		t.Error("diff of equal texts")
	}
}

func TestClientToolUse(t *testing.T) {
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-api-key") != "k" || r.Header.Get("anthropic-version") == "" || r.URL.Path != "/v1/messages" {
			w.WriteHeader(401)
			_, _ = w.Write([]byte(`{"type":"error","error":{"type":"authentication_error","message":"bad key"}}`))
			return
		}
		_ = json.NewDecoder(r.Body).Decode(&got)
		_, _ = w.Write([]byte(`{"content":[{"type":"text","text":"hi"},{"type":"tool_use","id":"t1","name":"x","input":{"a":1}}],"stop_reason":"tool_use","model":"m"}`))
	}))
	defer srv.Close()
	c := &Client{BaseURL: srv.URL, APIKey: "k", Model: "m", HTTP: srv.Client()}
	res, err := c.Create(context.Background(), "sys", []Message{{Role: "user", Content: TextBlock("hallo")}},
		[]Tool{{Name: "x", Description: "d", InputSchema: map[string]any{"type": "object"}}})
	if err != nil || res.StopReason != "tool_use" || len(res.Blocks) != 2 || res.Blocks[1].Name != "x" || string(res.Blocks[1].Input) != `{"a":1}` {
		t.Fatalf("create: %+v %v", res, err)
	}
	if got["system"] != "sys" || got["model"] != "m" || got["tools"] == nil {
		t.Fatalf("request: %v", got)
	}
	c.APIKey = "wrong"
	_, err = c.Create(context.Background(), "", []Message{{Role: "user", Content: TextBlock("x")}}, nil)
	var ae *APIError
	if err == nil || !errors.As(err, &ae) || ae.Status != 401 || !strings.Contains(ae.Error(), "bad key") {
		t.Fatalf("error: %v", err)
	}
	var blocks []map[string]any
	_ = json.Unmarshal(ToolResults([]ToolResult{{ToolUseID: "t1", Content: "out", IsError: true}}), &blocks)
	if blocks[0]["type"] != "tool_result" || blocks[0]["is_error"] != true {
		t.Fatalf("tool results: %v", blocks)
	}
}

func TestWindow(t *testing.T) {
	loc, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Skip("no tzdata")
	}
	night := Window{StartMinute: 23 * 60, EndMinute: 60, Weekdays: AllWeekdays}
	if err := night.Validate(); err != nil || night.Duration() != 2*time.Hour {
		t.Fatalf("night: %v %s", err, night.Duration())
	}
	now := time.Date(2026, 12, 10, 21, 4, 0, 0, loc) // Thursday
	o, ok := night.Next(now, loc)
	if !ok || !o.Start.Equal(time.Date(2026, 12, 10, 23, 0, 0, 0, loc)) || !o.End.Equal(time.Date(2026, 12, 11, 1, 0, 0, 0, loc)) {
		t.Fatalf("next: %+v", o)
	}
	if _, ok := night.Current(now, loc); ok {
		t.Fatal("not active at 21:04")
	}
	if c, ok := night.Current(time.Date(2026, 12, 11, 0, 30, 0, 0, loc), loc); !ok || c.Start.Day() != 10 {
		t.Fatalf("active after midnight: %+v %v", c, ok)
	}
	weekend := Window{StartMinute: 6 * 60, EndMinute: 10 * 60, Weekdays: 1 << 5} // Saturday
	o, _ = weekend.Next(now, loc)
	if !o.Start.Equal(time.Date(2026, 12, 12, 6, 0, 0, 0, loc)) {
		t.Fatalf("weekend: %+v", o)
	}
	patch := Window{StartMinute: 20 * 60, EndMinute: 22 * 60, Weekdays: 1 << 1, WeekOfMonth: 2} // 2nd Tuesday
	o, _ = patch.Next(now, loc)
	if !o.Start.Equal(time.Date(2027, 1, 12, 20, 0, 0, 0, loc)) {
		t.Fatalf("patchday: %+v", o)
	}
	last := Window{StartMinute: 0, EndMinute: 0, Weekdays: 1 << 6, WeekOfMonth: 5} // last Sunday, 24 h
	o, _ = last.Next(now, loc)
	if !o.Start.Equal(time.Date(2026, 12, 27, 0, 0, 0, 0, loc)) || o.End.Sub(o.Start) != 24*time.Hour {
		t.Fatalf("last sunday: %+v", o)
	}
	if (Window{StartMinute: 1440, Weekdays: 1}).Validate() == nil || (Window{Weekdays: 0}).Validate() == nil {
		t.Fatal("invalid windows accepted")
	}
	if NextMidnight(now, loc) != time.Date(2026, 12, 11, 0, 0, 0, 0, loc) || DayKey(now, loc) != "2026-12-10" {
		t.Fatal("midnight")
	}
}
