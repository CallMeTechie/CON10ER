package server

import (
	"context"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/callmetechie/con10er/internal/api"
)

// Every warning has its code next to the text, in the same order.
func TestCloudWarningCodes(t *testing.T) {
	e := newCloudTest(t, nil)
	var set api.CloudSettings
	if code := e.admin.do("GET", "/cloud/settings", nil, &set); code != 200 {
		t.Fatalf("settings: %d", code)
	}
	if set.BackupWarning == nil || set.BackupWarningDetail == nil || set.BackupWarningDetail.Code != "backup_no_target" ||
		set.BackupWarningDetail.Text != *set.BackupWarning {
		t.Errorf("backup warning: %+v", set)
	}
	set.AppDomain = "apps.example.net"
	if code := e.admin.do("PUT", "/cloud/settings", set, nil); code != 200 {
		t.Fatalf("settings with the read-only fields sent back: %d", code)
	}
	var ov api.CloudHostOverview
	if code := e.admin.do("GET", "/cloud/hosts", nil, &ov); code != 200 || ov.WarningDetails == nil {
		t.Fatalf("hosts: %d %+v", code, ov)
	}
	codes := []string{}
	for i, d := range *ov.WarningDetails {
		codes = append(codes, d.Code)
		if d.Text != ov.Warnings[i] {
			t.Errorf("%s: text %q, warning %q", d.Code, d.Text, ov.Warnings[i])
		}
		if d.Code == "no_wildcard" && d.Params["domain"] != "apps.example.net" {
			t.Errorf("params: %v", d.Params)
		}
	}
	if got := strings.Join(codes, " "); got != "no_host no_wildcard backup_no_target" || len(ov.Warnings) != len(codes) {
		t.Errorf("codes: %s of %q", got, ov.Warnings)
	}
}

// The check of a host names what is missing as text and as code.
func TestCloudHostCheckCodes(t *testing.T) {
	e := newCloudTest(t, nil)
	e.agentEnv("env-cloudhost")
	for id, code := range map[string]string{"env-cloudhost": "check_offline", e.envID: "check_no_agent"} {
		var c api.CloudHostCheck
		if st := e.admin.do("GET", "/cloud/hosts/check?environmentId="+id, nil, &c); st != 200 || c.Ok || c.ProblemDetails == nil || c.HintDetails == nil {
			t.Fatalf("%s: %d %+v", id, st, c)
		}
		if d := *c.ProblemDetails; len(d) != 1 || len(c.Problems) != 1 || d[0].Code != code || d[0].Text != c.Problems[0] {
			t.Errorf("%s: %+v", id, c)
		}
	}
}

func TestOperatorNoticeParams(t *testing.T) {
	e := newCloudTest(t, nil)
	e.h.tellOperators(context.Background(), "orphan:h/p", "Titel", "Text", "stack", "Lena / fotos")
	var l []map[string]any
	e.admin.do("GET", "/auth/me/notices", nil, &l)
	s := asJSON(l)
	for _, want := range []string{`"event":"orphan"`, `"title":"Titel"`, `"message":"Text"`, `"params":{"stack":"Lena / fotos"}`} {
		if !strings.Contains(s, want) {
			t.Errorf("notice without %s: %s", want, s)
		}
	}
}

// The interface knows every code and event the server sends.
func TestCloudMessagesTranslated(t *testing.T) {
	ui, err := os.ReadFile("../../web/src/lib/cloudmessages.ts")
	if err != nil {
		t.Fatal(err)
	}
	files, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	sent := regexp.MustCompile(`(?:cloudMessage\(|tellOperators\(\w+, )"([a-z0-9_]+)`)
	n := 0
	for _, f := range files {
		if !strings.HasSuffix(f.Name(), ".go") || strings.HasSuffix(f.Name(), "_test.go") {
			continue
		}
		src, err := os.ReadFile(f.Name())
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range sent.FindAllStringSubmatch(string(src), -1) {
			n++
			if !strings.Contains(string(ui), "\n\t"+m[1]+": (") {
				t.Errorf("%s: %q has no text in cloudmessages.ts", f.Name(), m[1])
			}
		}
	}
	if n < 40 {
		t.Errorf("only %d messages found", n)
	}
}
