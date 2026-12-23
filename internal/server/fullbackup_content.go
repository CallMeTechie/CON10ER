package server

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/callmetechie/con10er/internal/store"
)

// fbCategory is the content of one category part: rows per table. Sealed
// columns hold the plain value ([]byte); the file itself is encrypted.
type fbCategory struct {
	Tables map[string][]store.Row `json:"tables"`
}

func (c *fbCategory) rows(table string) []store.Row {
	if c == nil {
		return nil
	}
	return c.Tables[table]
}

// fbTenantInfo describes a tenant in a file.
type fbTenantInfo struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Slug     string `json:"slug"`
	ParentID string `json:"parentId,omitempty"`
	Provider bool   `json:"provider,omitempty"`
}

// fbEnvRef is a host referenced by the content (mapped on import).
type fbEnvRef struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Kind     string `json:"kind"`
	Hostname string `json:"hostname,omitempty"`
	TenantID string `json:"tenantId,omitempty"`
}

// fbVolume is a volume or bind mount whose data is in the file (part
// data/<n>) or referenced by a snapshot.
type fbVolume struct {
	Part    string `json:"part,omitempty"`
	EnvID   string `json:"envId"`
	Name    string `json:"name"`
	Stack   string `json:"stack,omitempty"`
	StackID string `json:"stackId,omitempty"`
	Bind    bool   `json:"bind,omitempty"`
	Size    int64  `json:"size,omitempty"`
	Section string `json:"section,omitempty"`
}

// fbSnapshotRef points to the newest restic snapshot of a backup policy:
// automatic files keep the data in the backup target.
type fbSnapshotRef struct {
	RepositoryID   string    `json:"repositoryId"`
	RepositoryName string    `json:"repositoryName"`
	PolicyID       string    `json:"policyId"`
	PolicyName     string    `json:"policyName"`
	SnapshotID     string    `json:"snapshotId"`
	Time           time.Time `json:"time"`
	EnvID          string    `json:"envId"`
	Volumes        []string  `json:"volumes"`
	Stacks         []string  `json:"stacks,omitempty"`
	Paths          []string  `json:"paths,omitempty"`
	Section        string    `json:"section,omitempty"`
}

// fbSectionInfo lists a tenant in the index.
type fbSectionInfo struct {
	ID         string         `json:"id"`
	Tenant     fbTenantInfo   `json:"tenant"`
	Categories []string       `json:"categories"`
	Counts     map[string]int `json:"counts"`
}

// fbIndex is the table of contents (part "index"), encrypted.
type fbIndex struct {
	Kind         string          `json:"kind"`
	Sections     []fbSectionInfo `json:"sections"`
	Environments []fbEnvRef      `json:"environments"`
	Volumes      []fbVolume      `json:"volumes,omitempty"`
	Snapshots    []fbSnapshotRef `json:"snapshots,omitempty"`
	Selection    *fbSelection    `json:"selection,omitempty"`
	CreatedBy    string          `json:"createdBy,omitempty"`
	Audit        bool            `json:"audit,omitempty"`
	// Server describes the old server (server files).
	Server *fbServerInfo `json:"server,omitempty"`
}

// fbSelection is what a partial file was made of.
type fbSelection struct {
	Stacks  []string `json:"stacks,omitempty"`
	Volumes []string `json:"volumes,omitempty"`
	// Dependencies are what came along automatically (labels).
	Dependencies []string `json:"dependencies,omitempty"`
	Description  string   `json:"description,omitempty"`
}

// fbSection is a loaded tenant of a file.
type fbSection struct {
	ID     string
	Tenant fbTenantInfo
	Cats   map[string]*fbCategory
}

// fbContent is the decrypted content of a file (without the data parts).
type fbContent struct {
	Index    fbIndex
	Sections []*fbSection
	Server   *fbServerContent
}

func (c *fbContent) section(id string) *fbSection {
	for _, s := range c.Sections {
		if s.ID == id {
			return s
		}
	}
	return nil
}

// fbPartName is the name of a category part of a section.
func fbPartName(section, cat string) string { return section + "/" + cat }

// fbPartBase returns the category of a part name ("t0/stacks" → "stacks",
// "data/3" → "data", "index" → "index").
func fbPartBase(name string) string {
	if strings.HasPrefix(name, "data/") {
		return "data"
	}
	if i := strings.LastIndexByte(name, '/'); i >= 0 {
		return name[i+1:]
	}
	return name
}

// fbUnseal replaces sealed columns of a row by their plain value. A value
// that cannot be opened is dropped (nil) and reported.
func (h *handlers) fbUnseal(t *fbTable, r store.Row) []string {
	var problems []string
	for _, s := range t.sealed {
		raw := r.Bytes(s.col)
		if len(raw) == 0 {
			r[s.col] = nil
			continue
		}
		if s.b64 {
			b, err := base64.StdEncoding.DecodeString(string(raw))
			if err != nil {
				r[s.col] = nil
				problems = append(problems, t.name+"."+s.col)
				continue
			}
			raw = b
		}
		aad := s.aad(r)
		if t.name == "vault_entries" && r.Str("seal_aad") != "" {
			aad = r.Str("seal_aad")
		}
		plain, err := h.opts.Secrets.Open(raw, aad)
		if err != nil {
			r[s.col] = nil
			problems = append(problems, t.name+"."+s.col)
			continue
		}
		r[s.col] = plain
	}
	return problems
}

// fbSeal seals the plain values of a row for this installation, with the
// additional data of the final row.
func (h *handlers) fbSeal(t *fbTable, r store.Row) {
	for _, s := range t.sealed {
		plain := r.Bytes(s.col)
		if len(plain) == 0 && t.name == "stack_secrets" {
			r[s.col] = []byte{} // linked with the Tresor, no value of its own
			continue
		}
		if r[s.col] == nil {
			if s.b64 {
				r[s.col] = ""
			}
			continue
		}
		sealed := h.opts.Secrets.Seal(plain, s.aad(r))
		if s.digest != "" {
			r[s.digest] = h.opts.Secrets.Digest(plain)
		}
		if s.b64 {
			r[s.col] = base64.StdEncoding.EncodeToString(sealed)
		} else {
			r[s.col] = sealed
		}
	}
	if t.name == "vault_entries" {
		r["seal_aad"] = ""
	}
}

// fbSelectRoot returns the rows of a root table of a tenant.
func (h *handlers) fbSelectRoot(ctx context.Context, q store.Querier, t *fbTable, tenantID string) ([]store.Row, error) {
	return h.opts.Store.SelectRows(ctx, q, t.name, t.sel, tenantID)
}

// fbSelectChildren returns the rows of a child table whose parent is one
// of the given rows.
func (h *handlers) fbSelectChildren(ctx context.Context, q store.Querier, t *fbTable, parents []store.Row) ([]store.Row, error) {
	if len(parents) == 0 {
		return []store.Row{}, nil
	}
	p := fbTableByName(t.parent)
	var out []store.Row
	ids := make([]any, 0, len(parents))
	for _, r := range parents {
		ids = append(ids, r[p.pk[0]])
	}
	for chunk := range slices.Chunk(ids, 400) {
		rows, err := h.opts.Store.SelectRows(ctx, q, t.name, t.fk+" IN ("+store.Placeholders(len(chunk))+")", chunk...)
		if err != nil {
			return nil, err
		}
		out = append(out, rows...)
	}
	if out == nil {
		out = []store.Row{}
	}
	return out, nil
}

// fbCollectCategory reads a category of a tenant with plain secrets.
func (h *handlers) fbCollectCategory(ctx context.Context, q store.Querier, tenantID, cat string) (*fbCategory, []string, error) {
	c := &fbCategory{Tables: map[string][]store.Row{}}
	var problems []string
	for _, t := range fbTablesOf(cat) {
		if !h.opts.Store.HasTable(ctx, t.name) {
			continue
		}
		var (
			rows []store.Row
			err  error
		)
		if t.parent == "" {
			rows, err = h.fbSelectRoot(ctx, q, t, tenantID)
		} else {
			rows, err = h.fbSelectChildren(ctx, q, t, c.Tables[t.parent])
		}
		if err != nil {
			return nil, nil, err
		}
		for _, r := range rows {
			problems = append(problems, h.fbUnseal(t, r)...)
		}
		c.Tables[t.name] = rows
	}
	if cat == fbCatUsers {
		// Service accounts of the assistant belong to the server's
		// connection; they are set up again there.
		c.Tables["users"] = slices.DeleteFunc(c.Tables["users"], func(r store.Row) bool { return r.Str("kind") == store.UserKindService })
		fbPruneChildren(c)
	}
	return c, problems, nil
}

// fbPruneChildren drops child rows whose parent is not in the category.
func fbPruneChildren(c *fbCategory) {
	for name := range c.Tables {
		t := fbTableByName(name)
		if t == nil || t.parent == "" {
			continue
		}
		p := fbTableByName(t.parent)
		have := map[string]bool{}
		for _, r := range c.Tables[t.parent] {
			have[r.Str(p.pk[0])] = true
		}
		c.Tables[name] = slices.DeleteFunc(c.Tables[name], func(r store.Row) bool { return !have[r.Str(t.fk)] })
	}
}

// fbAuditCategory reads the audit log of a tenant (optional content), with
// the personal data that still exists: the file is encrypted.
func (h *handlers) fbAuditCategory(ctx context.Context, tenantID string) (*fbCategory, error) {
	rows, err := h.opts.Store.AuditBackupRows(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	return &fbCategory{Tables: map[string][]store.Row{"audit_events": rows}}, nil
}

// fbCounts counts root items per category (for "Was steckt drin?").
func fbCounts(cats map[string]*fbCategory) map[string]int {
	out := map[string]int{}
	for cat, c := range cats {
		for name, rows := range c.Tables {
			t := fbTableByName(name)
			if (t != nil && t.parent == "") || name == "audit_events" {
				out[cat+"."+name] += len(rows)
			}
		}
	}
	return out
}

// writeJSONPart writes v as the content of the next part.
func writeJSONPart(w interface {
	Part(string) (io.WriteCloser, error)
}, name string, v any,
) error {
	pw, err := w.Part(name)
	if err != nil {
		return err
	}
	if err := json.NewEncoder(pw).Encode(v); err != nil {
		_ = pw.Close()
		return err
	}
	return pw.Close()
}

// readJSONPart decodes a part, migrating older schema versions first.
func readJSONPart(r io.Reader, base string, schema int, v any) error {
	dec := json.NewDecoder(r)
	dec.UseNumber()
	if c, ok := v.(*fbCategory); ok {
		if err := dec.Decode(c); err != nil {
			return fmt.Errorf("teil %s: %w", base, err)
		}
		for s := max(schema, 1); s < fbSchemas[base]; s++ {
			m := fbMigrations[base][s]
			if m == nil {
				return fmt.Errorf("teil %s: keine Migration von Version %d", base, s)
			}
			if err := m(c); err != nil {
				return err
			}
		}
		// Drain: reading to the end authenticates the last chunk.
		_, err := io.Copy(io.Discard, r)
		return err
	}
	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("teil %s: %w", base, err)
	}
	_, err := io.Copy(io.Discard, r)
	return err
}
