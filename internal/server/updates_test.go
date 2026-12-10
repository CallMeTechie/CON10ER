package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/selfupdate"
	"github.com/callmetechie/con10er/internal/store"
	"github.com/callmetechie/con10er/internal/version"
)

// fakeSig accepts bundles "good:<digest>:<version>" (fake signatures).
type fakeSig struct{}

func (fakeSig) VerifyDigest(_ context.Context, b []byte, digest, ver string, _ bool) error {
	if string(b) != "good:"+digest+":"+ver {
		return fmt.Errorf("%w: forged", selfupdate.ErrUnverified)
	}
	return nil
}

type fakeReleases struct {
	mu       sync.Mutex
	srv      *httptest.Server
	files    map[string][]byte
	releases []selfupdate.Release
}

func newFakeReleases(t *testing.T) *fakeReleases {
	f := &fakeReleases{files: map[string][]byte{}}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /repos/CallMeTechie/CON10ER/releases", func(w http.ResponseWriter, _ *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		_ = json.NewEncoder(w).Encode(f.releases)
	})
	mux.HandleFunc("GET /raw/CallMeTechie/CON10ER/{tag}/CHANGELOG.md", func(w http.ResponseWriter, r *http.Request) {
		v := strings.TrimPrefix(r.PathValue("tag"), "v")
		_, _ = fmt.Fprintf(w, "# Changelog\n\n## [%s] – 2026-12-08\n\n### Behoben\n\n- SFTP-Ziele mit Port ≠ 22\n- Kubernetes-Logs\n", v)
	})
	mux.HandleFunc("GET /dl/{name}", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		b, ok := f.files[r.PathValue("name")]
		f.mu.Unlock()
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(b)
	})
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

// add publishes a release with signed (or forged) SHA256SUMS.
func (f *fakeReleases) add(tag string, pre, forged bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	v := strings.TrimPrefix(tag, "v")
	bin := []byte("binary " + v)
	name := selfupdate.BinaryName("con10er-server", v)
	sums := []byte(fmt.Sprintf("%x  %s\n", sha256.Sum256(bin), name))
	sig := func(b []byte) []byte {
		s := sha256.Sum256(b)
		return []byte("good:" + hex.EncodeToString(s[:]) + ":" + v)
	}
	files := map[string][]byte{name: bin, name + ".sigstore.json": sig(bin), "SHA256SUMS": sums, "SHA256SUMS.sigstore.json": sig(sums)}
	if forged {
		files["SHA256SUMS.sigstore.json"] = []byte("forged")
	}
	rel := selfupdate.Release{Tag: tag, Prerelease: pre, PublishedAt: time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC), HTMLURL: "https://example/" + tag}
	for n, b := range files {
		key := v + "-" + n
		f.files[key] = b
		rel.Assets = append(rel.Assets, selfupdate.Asset{Name: n, URL: f.srv.URL + "/dl/" + key})
	}
	f.releases = append(f.releases, rel)
}

func TestUpdatesCheckSettingsAndPermissions(t *testing.T) {
	old := version.Version
	version.Version = "0.2.0"
	t.Cleanup(func() { version.Version = old })

	f := newFakeReleases(t)
	f.add("v0.2.0", false, false)
	f.add("v0.2.1", false, false)
	f.add("v0.3.0-rc.1", true, true)
	e := newEnvWith(t, func(o *Options) {
		o.Updates = UpdateOptions{NoLoop: true, Verifier: fakeSig{}, HTTPClient: f.srv.Client(),
			GitHub: &selfupdate.GitHub{APIURL: f.srv.URL, RawURL: f.srv.URL + "/raw", Client: f.srv.Client()}}
	})
	admin := e.admin()

	var st api.UpdateStatus
	if code := admin.do("GET", "/system/updates", nil, &st); code != 200 {
		t.Fatalf("get: %d", code)
	}
	if st.CurrentVersion != "0.2.0" || st.Latest != nil || st.UpdateAvailable || st.CanUpdate || st.Settings.Channel != "stable" {
		t.Fatalf("initial %+v", st)
	}
	if code := admin.do("POST", "/system/updates/check", nil, &st); code != 200 {
		t.Fatalf("check: %d", code)
	}
	if st.Latest == nil || st.Latest.Version != "0.2.1" || !st.UpdateAvailable || st.LastCheckAt == nil {
		t.Fatalf("after check %+v", st)
	}
	if len(st.Latest.Notes) != 2 || st.Latest.Notes[0] != "Behoben: SFTP-Ziele mit Port ≠ 22" {
		t.Fatalf("notes %v", st.Latest.Notes)
	}
	if st.Verification == nil || !st.Verification.Verified || st.Verification.Identity != selfupdate.Identity("0.2.1") ||
		st.Verification.Artifact != "SHA256SUMS" {
		t.Fatalf("verification %+v", st.Verification)
	}
	if st.InstallType == api.UpdateStatusInstallTypeContainer {
		t.Skip("tests run in a container; the binary path is not exercised")
	}

	// Pre-releases: the newest is forged, so it may not be installed.
	if code := admin.do("PUT", "/system/updates/settings", api.UpdateSettings{Channel: "prerelease", AutoCheck: false, Notify: true}, &st); code != 200 {
		t.Fatalf("settings: %d", code)
	}
	if st.Latest == nil || st.Latest.Version != "0.3.0-rc.1" || st.Verification == nil || st.Verification.Verified || st.CanUpdate {
		t.Fatalf("prerelease %+v %+v", st.Latest, st.Verification)
	}
	if code := admin.do("POST", "/system/updates/apply", map[string]any{"version": "0.3.0-rc.1", "backup": false}, nil); code != 409 {
		t.Fatalf("unverified update started: %d", code)
	}
	if code := admin.do("POST", "/system/updates/apply", map[string]any{"version": "0.2.1", "backup": false}, nil); code != 409 {
		t.Fatalf("stale version accepted: %d", code)
	}

	// Without system:update nothing is visible.
	viewer := e.userWithRole(admin, "viewer", auth.RoleViewer)
	for _, c := range []struct{ m, p string }{{"GET", "/system/updates"}, {"POST", "/system/updates/check"}, {"POST", "/system/updates/agents"}} {
		if code := viewer.do(c.m, c.p, map[string]any{}, nil); code != 403 {
			t.Fatalf("%s %s as viewer: %d", c.m, c.p, code)
		}
	}
	// Audited.
	events, err := e.db.ListAudit(context.Background(), store.AuditFilter{Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, ev := range events {
		seen[ev.Action] = true
	}
	if !seen["update.check"] || !seen["update.settings"] {
		t.Fatalf("audit %v", seen)
	}
}

func TestUpdateHistoryFoldsAgentBatches(t *testing.T) {
	at := time.Date(2026, 11, 21, 10, 0, 0, 0, time.UTC)
	fin := at.Add(time.Minute)
	runs := []store.UpdateRun{
		{Kind: store.UpdateKindServer, FromVersion: "0.1.4", ToVersion: "0.2.0", Status: store.UpdateSucceeded, Actor: "admin", StartedAt: at, FinishedAt: &fin},
		{Kind: store.UpdateKindAgent, BatchID: "b", EnvironmentID: "1", FromVersion: "0.1.3", ToVersion: "0.1.4", Status: store.UpdateSucceeded, StartedAt: at},
		{Kind: store.UpdateKindAgent, BatchID: "b", EnvironmentID: "2", FromVersion: "0.1.2", ToVersion: "0.1.4", Status: store.UpdateSucceeded, StartedAt: at},
		{Kind: store.UpdateKindAgent, BatchID: "b", EnvironmentID: "3", FromVersion: "0.1.3", ToVersion: "0.1.4", Status: store.UpdateFailed, StartedAt: at},
		{Kind: store.UpdateKindAgent, BatchID: "c", EnvironmentID: "4", ToVersion: "0.2.0", Status: store.UpdateQueued, StartedAt: at},
	}
	h := updateHistory(runs, 6)
	if len(h) != 2 || h[1].Hosts != 2 || h[1].FromVersion != "0.1.2" || h[1].Status != api.UpdateHistoryEntryStatusSucceeded {
		t.Fatalf("%+v", h)
	}
}

func TestServerTLSEndpoints(t *testing.T) {
	e := newEnv(t)
	admin := e.admin()
	if code := admin.do("GET", "/system/tls", nil, nil); code != 503 {
		t.Fatalf("without manager: %d", code)
	}
	viewer := e.userWithRole(admin, "viewer", auth.RoleViewer)
	if code := viewer.do("GET", "/system/tls", nil, nil); code != 403 {
		t.Fatalf("viewer: %d", code)
	}
}
