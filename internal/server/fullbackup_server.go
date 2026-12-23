package server

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"slices"
	"strings"

	"github.com/callmetechie/con10er/internal/store"
	"github.com/callmetechie/con10er/internal/version"
)

// Server-Sicherung: every tenant plus what belongs to no tenant – hosts,
// server settings, sign-in providers, scan policies, platform
// administrators. Not included: the licence (activated again on the new
// server), TLS certificates and ACME state (issued again as soon as the
// domains point to the new server) and the installation's own keys
// (signing key, Edge cookie key, agent CA – agents join again).

// fbServerInfo describes the old server (for the report of a restore).
type fbServerInfo struct {
	Version   string     `json:"version"`
	PublicURL string     `json:"publicUrl,omitempty"`
	IPv4      string     `json:"ipv4,omitempty"`
	IPv6      string     `json:"ipv6,omitempty"`
	Domains   []string   `json:"domains"`
	Hosts     []fbEnvRef `json:"hosts"`
	Tenants   int        `json:"tenants"`
	Users     int        `json:"users"`
	Stacks    int        `json:"stacks"`
	Licensed  bool       `json:"licensed"`
}

// fbServerContent is the part "server".
type fbServerContent struct {
	Info   fbServerInfo           `json:"info"`
	Tables map[string][]store.Row `json:"tables"`
}

// fbServerSettingExcluded lists settings that belong to this installation.
func fbServerSettingExcluded(key string) bool {
	for _, p := range []string{"license.", "fullbackup.", "edge.cookieKey", "edge.kubeToken.", "gatecontrol.installationId", "update.check",
		"tls.acme", "selfupdate.", settingShopLink} {
		if strings.HasPrefix(key, p) {
			return true
		}
	}
	return false
}

// Sealed settings: values are opened on export and sealed again on restore.
const (
	fbSealedB64  = "b64"  // the whole value is base64 of a sealed value
	fbSealedJSON = "json" // a JSON object with a sealed field
)

var fbSealedSettings = map[string]struct{ kind, field, aad string }{
	settingAssistantKey: {kind: fbSealedB64, aad: assistantKeyAAD},
	settingSystemEmail:  {kind: fbSealedJSON, field: "password", aad: systemEmailAAD},
	settingGCConnection: {kind: fbSealedJSON, field: "token", aad: gcTokenAAD},
}

func (h *handlers) fbOpenSetting(key, value string) (string, bool) {
	spec, ok := fbSealedSettings[key]
	if !ok || value == "" {
		return value, true
	}
	switch spec.kind {
	case fbSealedB64:
		raw, err := base64.StdEncoding.DecodeString(value)
		if err != nil {
			return "", false
		}
		plain, err := h.opts.Secrets.Open(raw, spec.aad)
		if err != nil {
			return "", false
		}
		return base64.StdEncoding.EncodeToString(plain), true
	default:
		var m map[string]any
		if json.Unmarshal([]byte(value), &m) != nil {
			return value, true
		}
		s, _ := m[spec.field].(string)
		if s == "" {
			return value, true
		}
		raw, err := base64.StdEncoding.DecodeString(s)
		if err != nil {
			return "", false
		}
		plain, err := h.opts.Secrets.Open(raw, spec.aad)
		if err != nil {
			delete(m, spec.field)
		} else {
			m[spec.field] = base64.StdEncoding.EncodeToString(plain)
		}
		b, _ := json.Marshal(m)
		return string(b), true
	}
}

func (h *handlers) fbSealSetting(key, value string) string {
	spec, ok := fbSealedSettings[key]
	if !ok || value == "" {
		return value
	}
	switch spec.kind {
	case fbSealedB64:
		plain, err := base64.StdEncoding.DecodeString(value)
		if err != nil {
			return ""
		}
		return base64.StdEncoding.EncodeToString(h.opts.Secrets.Seal(plain, spec.aad))
	default:
		var m map[string]any
		if json.Unmarshal([]byte(value), &m) != nil {
			return value
		}
		s, _ := m[spec.field].(string)
		if s == "" {
			return value
		}
		plain, err := base64.StdEncoding.DecodeString(s)
		if err != nil {
			return value
		}
		m[spec.field] = base64.StdEncoding.EncodeToString(h.opts.Secrets.Seal(plain, spec.aad))
		b, _ := json.Marshal(m)
		return string(b)
	}
}

// fbServerTables are the server-level tables and how rows are selected.
var fbServerTables = []struct{ name, where string }{
	{"tenants", ""},
	{"cloud_tenants", ""},
	{"cloud_delete_mails", ""},
	{"environments", ""},
	{"environment_labels", ""},
	{"cloud_hosts", ""},
	{"cloud_slots", ""},
	{"cloud_holds", ""},
	{"cloud_images", ""},
	{"cloud_host_images", ""},
	{"cloud_usage", ""},
	{"cloud_cleanups", ""},
	{"cloud_backups", ""},
	{"cloud_repos", ""},
	{"cloud_no_address", ""},
	{"settings", ""},
	{"identity_providers", ""},
	{"group_mappings", ""},
	// Links to the providers, so people of OIDC and LDAP keep their account.
	{"user_identities", ""},
	{"scan_policies", ""},
	{"scan_exceptions", ""},
	{"scan_module_offers", ""},
	{"external_domains", ""},
	{"roles", "tenant_id = ''"},
	{"role_permissions", "role IN (SELECT name FROM roles WHERE tenant_id = '')"},
	{"role_bindings", "tenant_id = ''"},
}

// fbGatherServer reads the server-level part.
func (h *handlers) fbGatherServer(ctx context.Context, envs []store.Environment) (*fbServerContent, error) {
	ctx = store.Unscoped(ctx)
	out := &fbServerContent{Tables: map[string][]store.Row{}}
	for _, t := range fbServerTables {
		if !h.opts.Store.HasTable(ctx, t.name) {
			continue
		}
		rows, err := h.opts.Store.SelectRows(ctx, nil, t.name, t.where)
		if err != nil {
			return nil, err
		}
		switch t.name {
		case "settings":
			rows = slices.DeleteFunc(rows, func(r store.Row) bool { return fbServerSettingExcluded(r.Str("key")) })
			for _, r := range rows {
				if v, ok := h.fbOpenSetting(r.Str("key"), r.Str("value")); ok {
					r["value"] = v
				} else {
					r["value"] = ""
				}
			}
		case "environments":
			for _, r := range rows {
				// Agents join the new server again; its CA is a new one.
				for _, c := range []string{"agent_cert_serial", "agent_cert_expires_at", "enroll_token_hash", "enroll_expires_at", "last_seen_at"} {
					delete(r, c)
				}
				if raw := r.Bytes("tls"); len(raw) > 0 {
					if plain, err := h.opts.Secrets.Open(raw, tlsAAD(r.Str("id"))); err == nil {
						r["tls"], r["tls_aad"] = plain, "tls"
					} else if plain, err := h.opts.Secrets.Open(raw, kubeAAD(r.Str("id"))); err == nil {
						r["tls"], r["tls_aad"] = plain, "kube"
					} else {
						r["tls"] = nil
					}
				}
			}
		case "cloud_repos":
			// Without its password a repository is lost.
			rows = slices.DeleteFunc(rows, func(r store.Row) bool {
				plain, err := h.opts.Secrets.Open(r.Bytes("password"), cloudRepoAAD(r.Str("tenant_id"), r.Str("repository_id")))
				if err != nil {
					h.log.ErrorContext(ctx, "full backup: password of a customer's cloud backups", "tenant", r.Str("tenant_id"), "error", err)
				}
				r["password"] = plain
				return err != nil
			})
		case "identity_providers":
			for _, r := range rows {
				if raw := r.Bytes("secrets"); len(raw) > 0 {
					if plain, err := h.opts.Secrets.Open(raw, idpAAD(r.Str("id"))); err == nil {
						r["secrets"] = plain
					} else {
						r["secrets"] = nil
					}
				}
			}
		}
		out.Tables[t.name] = rows
	}
	info := fbServerInfo{Version: version.Version, PublicURL: h.publicURL(ctx), Domains: []string{}, Hosts: []fbEnvRef{}}
	if h.dns != nil {
		v4, v6 := h.publicIPs(ctx, false)
		if v4.IsValid() {
			info.IPv4 = v4.String()
		}
		if v6.IsValid() {
			info.IPv6 = v6.String()
		}
	}
	routes, _ := h.opts.Store.SelectRows(ctx, nil, "proxy_routes", "kind = 'http'")
	for _, r := range routes {
		if d := r.Str("hostname"); d != "" && !slices.Contains(info.Domains, d) {
			info.Domains = append(info.Domains, d)
		}
	}
	slices.Sort(info.Domains)
	for _, e := range envs {
		info.Hosts = append(info.Hosts, fbEnvRef{ID: e.ID, Name: e.Name, Kind: e.Kind, Hostname: e.Hostname, TenantID: e.TenantID})
	}
	tenants, _ := h.opts.Store.ListTenants(ctx)
	info.Tenants = len(tenants)
	if n, err := h.opts.Store.CountUsers(ctx); err == nil {
		info.Users = n
	}
	if rows, err := h.opts.Store.SelectRows(ctx, nil, "stacks", ""); err == nil {
		info.Stacks = len(rows)
	}
	if rows, err := h.opts.Store.SelectRows(ctx, nil, "settings", `"key" = ?`, "license.key"); err == nil && len(rows) > 0 {
		info.Licensed = rows[0].Str("value") != ""
	}
	out.Info = info
	return out, nil
}

// fbRestoreServerTables writes the server part into a fresh database. The
// local host of the file becomes the local host of this server. It
// returns the remapping of host IDs.
func (h *handlers) fbRestoreServerTables(ctx context.Context, srv *fbServerContent, phase string, remap map[string]string) error {
	ctx = store.Unscoped(ctx)
	return h.opts.Store.InTx(ctx, func(tx *sql.Tx) error {
		for _, t := range fbServerTables {
			late := t.name == "role_bindings" || t.name == "group_mappings" || t.name == "user_identities" || t.name == "cloud_no_address"
			if (phase == "early") == late {
				continue
			}
			rows := srv.Tables[t.name]
			switch t.name {
			case "tenants":
				for _, r := range rows {
					r = fbRemapRow(r, remap)
					if r.Str("id") == store.DefaultTenantID {
						if err := h.opts.Store.UpdateRow(ctx, tx, "tenants", r, []string{"id"}); err != nil {
							return err
						}
						continue
					}
					if _, err := h.opts.Store.InsertRow(ctx, tx, "tenants", r); err != nil {
						return err
					}
				}
				continue
			case "environments":
				for _, r := range rows {
					r = fbRemapRow(r, remap)
					if r.Str("kind") == store.EnvironmentLocal {
						// This server's own local host stays; it takes the old
						// one's name, tenant and settings.
						existing, err := h.opts.Store.SelectRows(ctx, tx, "environments", "id = ?", r.Str("id"))
						if err != nil {
							return err
						}
						if len(existing) > 0 {
							delete(r, "docker_host")
							delete(r, "tls")
							if err := h.opts.Store.UpdateRow(ctx, tx, "environments", r, []string{"id"}); err != nil {
								return err
							}
							continue
						}
					}
					if raw := r.Bytes("tls"); len(raw) > 0 {
						aad := tlsAAD(r.Str("id"))
						if r.Str("tls_aad") == "kube" {
							aad = kubeAAD(r.Str("id"))
						}
						r["tls"] = h.opts.Secrets.Seal(raw, aad)
					}
					delete(r, "tls_aad")
					if _, err := h.opts.Store.InsertRow(ctx, tx, "environments", r); err != nil {
						return err
					}
				}
				continue
			case "settings":
				for _, r := range rows {
					k := r.Str("key")
					if fbServerSettingExcluded(k) {
						continue
					}
					if _, err := h.opts.Store.DeleteRows(ctx, tx, "settings", `"key" = ?`, k); err != nil {
						return err
					}
					r["value"] = h.fbSealSetting(k, fbRemapString(r.Str("value"), remap))
					if _, err := h.opts.Store.InsertRow(ctx, tx, "settings", r); err != nil {
						return err
					}
				}
				continue
			case "roles":
				for _, r := range rows {
					if _, err := h.opts.Store.DeleteRows(ctx, tx, "role_permissions", "role = ?", r.Str("name")); err != nil {
						return err
					}
					ex, err := h.opts.Store.SelectRows(ctx, tx, "roles", "name = ?", r.Str("name"))
					if err != nil {
						return err
					}
					if len(ex) > 0 {
						if err := h.opts.Store.UpdateRow(ctx, tx, "roles", r, []string{"name"}); err != nil {
							return err
						}
						continue
					}
					if _, err := h.opts.Store.InsertRow(ctx, tx, "roles", r); err != nil {
						return err
					}
				}
				continue
			case "role_bindings":
				// The binding the setup would have made is not there yet: the
				// file brings the platform administrators.
				for _, r := range rows {
					r = fbRemapRow(r, remap)
					ex, err := h.opts.Store.SelectRows(ctx, tx, "users", "id = ?", r.Str("subject_id"))
					if err != nil {
						return err
					}
					if r.Str("subject_type") == store.SubjectUser && len(ex) == 0 {
						continue
					}
					if _, err := h.opts.Store.InsertRowIfNew(ctx, tx, "role_bindings", r); err != nil {
						return err
					}
				}
				continue
			case "user_identities":
				for _, r := range rows {
					// Accounts or providers left out of the restore keep no link.
					user, err := h.opts.Store.SelectRows(ctx, tx, "users", "id = ?", r.Str("user_id"))
					if err != nil {
						return err
					}
					idp, err := h.opts.Store.SelectRows(ctx, tx, "identity_providers", "id = ?", r.Str("provider_id"))
					if err != nil {
						return err
					}
					if len(user) == 0 || len(idp) == 0 {
						continue
					}
					if t := idp[0].Str("tenant_id"); t != "" && t != user[0].Str("tenant_id") {
						continue
					}
					if _, err := h.opts.Store.InsertRowIfNew(ctx, tx, "user_identities", r); err != nil {
						return err
					}
				}
				continue
			}
			for _, r := range rows {
				r = fbRemapRow(r, remap)
				if t.name == "cloud_repos" {
					r["password"] = h.opts.Secrets.Seal(r.Bytes("password"), cloudRepoAAD(r.Str("tenant_id"), r.Str("repository_id")))
				}
				if t.name == "identity_providers" {
					if plain := r.Bytes("secrets"); len(plain) > 0 {
						r["secrets"] = h.opts.Secrets.Seal(plain, idpAAD(r.Str("id")))
					}
				}
				isNew, err := h.opts.Store.InsertRowIfNew(ctx, tx, t.name, r)
				if err != nil {
					return err
				}
				// The default scan policy is there from the start; the one of
				// the file replaces it.
				if !isNew && t.name == "scan_policies" {
					if err := h.opts.Store.UpdateRow(ctx, tx, t.name, r, []string{"id"}); err != nil {
						return err
					}
				}
			}
		}
		return nil
	})
}
