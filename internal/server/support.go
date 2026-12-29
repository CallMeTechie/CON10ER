package server

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/assistant"
	"github.com/callmetechie/con10er/internal/selfupdate"
	"github.com/callmetechie/con10er/internal/store"
	"github.com/callmetechie/con10er/internal/version"
)

// Hilfe & Support (0.6.0): the status of the server for everyone signed in and
// a support bundle for the operator: redacted logs, status, configuration
// without secrets and, on request, the hosts and stacks.

// GetSupportStatus reports versions, database, licence and update server and
// the space of the data directory.
func (h *handlers) GetSupportStatus(ctx context.Context, _ api.GetSupportStatusRequestObject) (api.GetSupportStatusResponseObject, error) {
	if _, err := require(ctx, ""); err != nil {
		return nil, err
	}
	if _, ok := h.cloudClient(ctx); ok {
		return nil, errNotInCloud("Diese Funktion")
	}
	return api.GetSupportStatus200JSONResponse(h.supportStatus(ctx)), nil
}

func (h *handlers) supportStatus(ctx context.Context) api.SupportStatus {
	out := api.SupportStatus{
		CheckedAt: time.Now().UTC(), Version: version.Version, Commit: nonEmpty(version.Commit),
		BuildDate: nonEmpty(version.BuildDate), StartedAt: h.opts.StartedAt.UTC(),
		Database: struct {
			Driver    string `json:"driver"`
			Ok        bool   `json:"ok"`
			SizeBytes *int64 `json:"sizeBytes,omitempty"`
		}{Driver: h.opts.DBDriver, Ok: ping(ctx, h.opts.DB) == nil},
	}
	if out.Database.Ok && h.opts.Store != nil {
		if n, err := h.databaseSize(ctx); err == nil {
			out.Database.SizeBytes = &n
		}
	}

	out.License.State, out.License.Reachable = "none", api.SupportStatusLicenseReachableUnknown
	if h.lic != nil {
		s := h.lic.Status(ctx)
		out.License.State = s.State
		out.License.LastCheckAt, out.License.LastCheckOk = optTime(s.LastCheckAt), optTime(s.LastCheckOK)
		if s.HasKey && !s.Offline && !s.LastCheckAt.IsZero() {
			out.License.Reachable = api.SupportStatusLicenseReachableError
			if !s.LastCheckOK.IsZero() && !s.LastCheckOK.Before(s.LastCheckAt) {
				out.License.Reachable = api.SupportStatusLicenseReachableOk
			}
		}
	}

	out.Updates.Current = version.Version
	out.Updates.Enabled = !h.opts.Updates.CheckDisabled
	out.Updates.Reachable = api.SupportStatusUpdatesReachableUnknown
	if h.opts.Store != nil {
		c := h.loadUpdateCheck(ctx)
		if !c.CheckedAt.IsZero() {
			out.Updates.LastCheckAt = ptr(c.CheckedAt.UTC())
			out.Updates.Reachable = api.SupportStatusUpdatesReachableOk
			if c.Error != "" {
				out.Updates.Reachable = api.SupportStatusUpdatesReachableError
			}
		}
		if rel := c.Latest; rel != nil {
			out.Updates.Latest = ptr(rel.Version())
			out.Updates.UpdateAvailable = selfupdate.Newer(rel.Version(), version.Version)
		}
	}

	out.RemoteSupport = h.remoteStatus(ctx)
	if h.opts.Store != nil {
		out.VendorSupport = h.vendorStatus(ctx)
	}

	if h.opts.DataDir != "" {
		var st syscall.Statfs_t
		if err := syscall.Statfs(h.opts.DataDir, &st); err == nil && st.Blocks > 0 {
			total := int64(st.Blocks) * st.Bsize //nolint:gosec // block counts fit into int64
			free := int64(st.Bavail) * st.Bsize  //nolint:gosec // block counts fit into int64
			used := float32(total-free) / float32(total) * 100
			out.Disk = &struct {
				FreeBytes   int64   `json:"freeBytes"`
				TotalBytes  int64   `json:"totalBytes"`
				UsedPercent float32 `json:"usedPercent"`
			}{FreeBytes: free, TotalBytes: total, UsedPercent: used}
		}
	}
	return out
}

// databaseSize returns the size of the database in bytes.
func (h *handlers) databaseSize(ctx context.Context) (int64, error) {
	q := `SELECT page_count * page_size FROM pragma_page_count(), pragma_page_size()`
	if h.opts.Store.Driver == "postgres" {
		q = `SELECT pg_database_size(current_database())`
	}
	var n int64
	err := h.opts.Store.QueryRowContext(ctx, q).Scan(&n)
	return n, err
}

// CreateSupportBundle returns the support bundle as a ZIP file.
func (h *handlers) CreateSupportBundle(ctx context.Context, req api.CreateSupportBundleRequestObject) (api.CreateSupportBundleResponseObject, error) {
	if _, err := requirePlatform(ctx); err != nil {
		return nil, err
	}
	if req.Body == nil {
		return nil, errStatus(http.StatusBadRequest, "invalid_request", "body required")
	}
	files := h.supportFiles(ctx, *req.Body)
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, f := range files {
		w, err := zw.CreateHeader(&zip.FileHeader{Name: f.name, Method: zip.Deflate, Modified: time.Now()})
		if err != nil {
			return nil, err
		}
		if _, err := w.Write(f.data); err != nil {
			return nil, err
		}
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	h.audit(ctx, auditEntry{Action: "support.bundle", ResourceType: "support", ResourceName: "support-bundle",
		Outcome: outcomeSuccess, Details: supportParts(*req.Body)})
	return api.CreateSupportBundle200ApplicationzipResponse{Body: &buf, ContentLength: int64(buf.Len())}, nil
}

// PreviewSupportBundle returns the files of the bundle as text, to look at
// before sending it.
func (h *handlers) PreviewSupportBundle(ctx context.Context, req api.PreviewSupportBundleRequestObject) (api.PreviewSupportBundleResponseObject, error) {
	if _, err := requirePlatform(ctx); err != nil {
		return nil, err
	}
	if req.Body == nil {
		return nil, errStatus(http.StatusBadRequest, "invalid_request", "body required")
	}
	const maxPreview = 64 << 10
	out := api.SupportBundlePreview{Files: []api.SupportBundleFile{}}
	for _, f := range h.supportFiles(ctx, *req.Body) {
		content, cut := f.data, false
		if len(content) > maxPreview {
			content, cut = content[:maxPreview], true
		}
		out.Files = append(out.Files, api.SupportBundleFile{Name: f.name, Size: len(f.data), Content: string(content), Truncated: cut})
	}
	details := supportParts(*req.Body)
	details["preview"] = true
	h.audit(ctx, auditEntry{Action: "support.bundle", ResourceType: "support", ResourceName: "support-bundle",
		Outcome: outcomeSuccess, Details: details})
	return api.PreviewSupportBundle200JSONResponse(out), nil
}

func supportParts(r api.SupportBundleRequest) map[string]any {
	return map[string]any{"logs": r.Logs, "status": r.Status, "settings": r.Settings, "inventory": r.Inventory}
}

type supportFile struct {
	name string
	data []byte
}

// supportFiles collects the parts of the bundle; everything passes the
// redaction before it leaves the server.
func (h *handlers) supportFiles(ctx context.Context, r api.SupportBundleRequest) []supportFile {
	files := []supportFile{{name: "README.txt", data: []byte(fmt.Sprintf(
		"CON10ER support bundle\nVersion: %s\nCreated: %s\n\nPasswords, tokens, Tresor values and e-mail addresses were removed.\n",
		version.Version, time.Now().UTC().Format(time.RFC3339)))}}
	// Every value the server knows as secret (Tresor, stack secrets, credentials of every
	// tenant: the same list the assistant's filter uses) goes first, then the patterns.
	values := assistant.NewRedactor(h.knownSecrets(store.Unscoped(context.WithoutCancel(ctx))))
	clean := func(s string) string { return redactSupport(values.Redact(s)) }
	jsonFile := func(name string, v any) {
		b, err := json.MarshalIndent(v, "", "  ")
		if err != nil {
			b = []byte(err.Error())
		}
		files = append(files, supportFile{name: name, data: []byte(clean(string(b)))})
	}
	if r.Status {
		jsonFile("status.json", h.supportStatus(ctx))
	}
	if r.Settings {
		cfg := h.opts.Config
		if cfg == nil {
			cfg = map[string]any{}
		}
		jsonFile("config.json", cfg)
		jsonFile("settings-keys.json", h.settingKeys(ctx))
	}
	if r.Logs {
		files = append(files, supportFile{name: "logs.txt", data: []byte(clean(strings.Join(h.recentLogs(24*time.Hour), "\n")))})
	}
	if r.Inventory {
		jsonFile("inventory.json", h.supportInventory(ctx))
	}
	return files
}

// settingKeys lists the names of the stored server settings (never values:
// they hold keys and passwords).
func (h *handlers) settingKeys(ctx context.Context) []string {
	keys := []string{}
	if h.opts.Store == nil {
		return keys
	}
	rows, err := h.opts.Store.QueryContext(ctx, `SELECT key FROM settings ORDER BY key`)
	if err != nil {
		return keys
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var k string
		if rows.Scan(&k) == nil {
			keys = append(keys, k)
		}
	}
	return keys
}

// recentLogs returns the log lines of the last period (JSON lines with a time
// field; lines without one are kept).
func (h *handlers) recentLogs(period time.Duration) []string {
	if h.opts.LogRing == nil {
		return nil
	}
	since := time.Now().Add(-period)
	var out []string
	for _, l := range h.opts.LogRing.Lines() {
		var rec struct {
			Time time.Time `json:"time"`
		}
		if json.Unmarshal([]byte(l), &rec) == nil && !rec.Time.IsZero() && rec.Time.Before(since) {
			continue
		}
		out = append(out, l)
	}
	return out
}

type supportHost struct {
	Name           string     `json:"name"`
	Kind           string     `json:"kind"`
	Runtime        string     `json:"runtime,omitempty"`
	RuntimeVersion string     `json:"runtimeVersion,omitempty"`
	AgentVersion   string     `json:"agentVersion,omitempty"`
	LastSeenAt     *time.Time `json:"lastSeenAt,omitempty"`
	Stacks         []string   `json:"stacks"`
}

// supportInventory lists hosts and their stacks of every tenant.
func (h *handlers) supportInventory(ctx context.Context) []supportHost {
	out := []supportHost{}
	if h.opts.Store == nil {
		return out
	}
	uctx := store.Unscoped(ctx)
	envs, err := h.opts.Store.ListHosts(uctx)
	if err != nil {
		return out
	}
	for _, e := range envs {
		sh := supportHost{Name: e.Name, Kind: e.Kind, Runtime: e.Runtime, RuntimeVersion: e.RuntimeVersion,
			AgentVersion: e.AgentVersion, LastSeenAt: e.LastSeenAt, Stacks: []string{}}
		if stacks, err := h.opts.Store.ListStacks(uctx, e.ID); err == nil {
			for _, s := range stacks {
				sh.Stacks = append(sh.Stacks, s.Name)
			}
		}
		slices.Sort(sh.Stacks)
		out = append(out, sh)
	}
	return out
}

var (
	reEmail = regexp.MustCompile(`[A-Za-z0-9._%+\-]+@[A-Za-z0-9.\-]+\.[A-Za-z]{2,}`)
	// "password":"x", password=x, Authorization: Bearer x and the like.
	reSecretJSON = regexp.MustCompile(`(?i)("[^"]*(?:password|passwd|secret|token|api[_-]?key|apikey|authorization|cookie|private[_-]?key|credential)[^"]*"\s*:\s*)"(?:[^"\\]|\\.)*"`)
	reSecretKV   = regexp.MustCompile(`(?i)\b([A-Za-z0-9_.\-]*(?:password|passwd|secret|token|api[_-]?key|apikey|cookie|private[_-]?key|credential)[A-Za-z0-9_.\-]*)=("(?:[^"\\]|\\.)*"|[^\s,&]+)`)
	reBearer     = regexp.MustCompile(`(?i)\b(bearer|basic)\s+[A-Za-z0-9._~+/=\-]{8,}`)
	reURLUser    = regexp.MustCompile(`([a-z][a-z0-9+.\-]*://)[^/\s:@]+:[^/\s@]+@`)
	reToken      = regexp.MustCompile(`\bc10[a-z]?_[A-Za-z0-9_\-]{8,}`)
	reKeyBlock   = regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY-----[\s\S]*?-----END [A-Z ]*PRIVATE KEY-----`)
)

// redactSupport removes what must not leave the server: e-mail addresses,
// values of secret-looking fields, bearer tokens, API tokens, passwords in
// URLs and private keys.
func redactSupport(s string) string {
	s = reKeyBlock.ReplaceAllString(s, "[REDACTED KEY]")
	s = reURLUser.ReplaceAllString(s, "${1}REDACTED@")
	s = reSecretJSON.ReplaceAllString(s, `${1}"[REDACTED]"`)
	s = reSecretKV.ReplaceAllString(s, "${1}=[REDACTED]")
	s = reBearer.ReplaceAllString(s, "${1} [REDACTED]")
	s = reToken.ReplaceAllString(s, "[REDACTED TOKEN]")
	s = reEmail.ReplaceAllString(s, "[E-MAIL]")
	return s
}
