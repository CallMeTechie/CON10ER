package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/store"
)

// The Tresor and the built-in assistant (0.8.0): the assistant reads
// entries (values stay masked: the model never gets them, CON10ER uses them
// server-side in a step) and stores values (new entries, new values), but
// it never deletes an entry. The rule is enforced here, in the tool layer
// and in the API handler, not only in the interface.

// Tool names of the Tresor.
const (
	toolVaultRead     = "vault_read"
	toolVaultCreate   = "vault_entry_create"
	toolVaultSetValue = "vault_entry_set_value"
	// toolVaultDelete does not exist on purpose; a call is refused with
	// errAssistantVaultDelete.
	toolVaultDelete = "vault_entry_delete"
)

// vaultMasked stands for every Tresor value in chat, plans and audit.
const vaultMasked = "••••"

var errAssistantVaultDelete = errStatus(http.StatusForbidden, "assistant_vault_delete",
	"Tresor-Einträge löscht nur ein Mensch – der Assistent darf Tresor-Werte lesen und speichern, aber nie löschen")

// errRemoteVaultDelete refuses deleting a Tresor entry in remote support,
// for the support person and for the vendor's assistant alike.
var errRemoteVaultDelete = errStatus(http.StatusForbidden, "remote_vault_delete",
	"Tresor-Einträge löscht nur der Kunde selbst – im Fernsupport lassen sich Tresor-Werte lesen und speichern, aber nie löschen")

// vendorVaultKinds are the kinds the remote support may create and change
// (Git and registry credentials stay with the customer).
var vendorVaultKinds = []string{store.VaultSecret, store.VaultToken, store.VaultUserPass}

// vendorVaultFields are the fields the remote support may change in an
// existing entry; targets, AI use, expiry and the rest stay with the customer.
var vendorVaultFields = []string{"value", "username", "description"}

// vendorVaultWrite checks a Tresor write of a vendor view (the support
// person's interface and the vendor's assistant): only with "Ändern
// erlauben" (vault:manage), only the kinds of vendorVaultKinds, on create no
// entry the AI may write with, on change only vendorVaultFields. Outside a
// vendor view it allows everything.
func vendorVaultWrite(p *principal, e store.VaultEntry, changed []string, create bool) error {
	if vendorView(p) == nil {
		return nil
	}
	if !slices.Contains(vendorVaultKinds, e.Kind) {
		return errStatus(http.StatusForbidden, "remote_vault_kind",
			"Im Fernsupport lassen sich nur Tresor-Einträge der Arten Secret, Token und Benutzer/Passwort anlegen und ändern")
	}
	if create {
		if e.AIAccess == store.VaultAIWrite {
			return errStatus(http.StatusForbidden, "remote_vault_fields",
				"Einträge, mit denen die KI schreiben darf, legt im Fernsupport niemand an – das entscheidet der Kunde")
		}
		return nil
	}
	for _, f := range changed {
		if !slices.Contains(vendorVaultFields, f) {
			return errStatus(http.StatusForbidden, "remote_vault_fields", fmt.Sprintf(
				"Im Fernsupport lassen sich nur Wert, Benutzername und Beschreibung eines Tresor-Eintrags ändern (nicht %s) – den Rest ändert der Kunde", f))
		}
	}
	return nil
}

// isAssistantVaultDelete reports whether a tool name asks to delete a
// Tresor entry (also names a model may make up).
func isAssistantVaultDelete(name string) bool {
	n := strings.ToLower(name)
	return n == toolVaultDelete || (strings.Contains(n, "vault") && (strings.Contains(n, "delete") || strings.Contains(n, "remove")))
}

// builtinAssistantOnly refuses Tresor writes outside the built-in assistant
// (MCP clients and assistant accounts keep the rule of 0.5.0).
func builtinAssistantOnly(ctx context.Context) error {
	if a, ok := assistantFrom(ctx); ok && a.Connection == connChat {
		return nil
	}
	return errStatus(http.StatusForbidden, "builtin_only",
		"Tresor-Werte speichert nur der eingebaute Assistent im Auftrag eines Menschen (nicht über MCP oder Tokens)")
}

// findVaultEntry looks an entry up by ID or name (case-insensitive).
func (h *handlers) findVaultEntry(ctx context.Context, ref string) (store.VaultEntry, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return store.VaultEntry{}, badRequest("entry fehlt")
	}
	if e, err := h.opts.Store.GetVaultEntry(ctx, ref); err == nil {
		return e, nil
	} else if !isStoreNotFound(err) {
		return e, err
	}
	list, err := h.opts.Store.ListVaultEntries(ctx)
	if err != nil {
		return store.VaultEntry{}, err
	}
	i := slices.IndexFunc(list, func(x store.VaultEntry) bool { return strings.EqualFold(x.Name, ref) })
	if i < 0 {
		return store.VaultEntry{}, errStatus(http.StatusNotFound, "not_found", fmt.Sprintf("Tresor-Eintrag %q nicht gefunden", ref))
	}
	return list[i], nil
}

// assistantMayUse reports why the built-in assistant may not use an entry
// ("" = it may): the tenant switched AI use off for it or did not allow the
// built-in assistant.
func assistantMayUse(e store.VaultEntry) string {
	switch {
	case e.AIAccess != store.VaultAIRead && e.AIAccess != store.VaultAIWrite:
		return "KI-Nutzung ist für diesen Eintrag aus"
	case !e.AIForBuiltin:
		return "nicht für den eingebauten Assistenten freigegeben"
	}
	return ""
}

type vaultReadArgs struct {
	Entry string `json:"entry"`
}

type vaultWriteArgs struct {
	EntryID     string `json:"entryId,omitempty"`
	Name        string `json:"name,omitempty"`
	Kind        string `json:"kind,omitempty"`
	Username    string `json:"username,omitempty"`
	Description string `json:"description,omitempty"`
	Reason      string `json:"reason,omitempty"`
}

// vaultValueSchema describes the value argument of the write tools.
func vaultValueSchema() map[string]any {
	return strProp(`Wert: "$generate" (CON10ER erzeugt 32 zufällige Zeichen) oder "$step:N" (ein Mensch trägt ihn in einem ` +
		`human_step mit kind secret ein). Klartext nie – Werte erreichen dich nie.`)
}

// vaultTools returns the Tresor tools of the built-in assistant.
func vaultTools() []toolDef {
	return []toolDef{
		readOnly(toolDef{name: toolVaultRead, title: "Tresor-Eintrag lesen", perm: auth.PermVaultRead,
			description: "Liest einen Tresor-Eintrag (Name oder ID): Art, Zweck, Benutzername, Ziele, KI-Nutzung und ob der Assistent ihn " +
				"verwenden darf. Der Wert bleibt verdeckt (" + vaultMasked + "): CON10ER setzt ihn erst in dem Schritt ein, der ihn braucht " +
				"(z. B. stack_secret_set mit vaultEntryId).",
			schema: objSchema(map[string]any{"entry": strProp("Name oder ID des Eintrags")}, "entry")},
			func(_ context.Context, a *vaultReadArgs) error { return requireArg("entry", a.Entry) },
			func(ctx context.Context, h *handlers, a *vaultReadArgs) (any, error) {
				if _, err := require(ctx, auth.PermVaultRead); err != nil {
					return nil, err
				}
				e, err := h.findVaultEntry(ctx, a.Entry)
				if err != nil {
					return nil, err
				}
				why := assistantMayUse(e)
				out := map[string]any{"id": e.ID, "name": e.Name, "kind": e.Kind, "description": e.Description, "value": vaultMasked,
					"hasValue": len(e.Secret) > 0, "aiAccess": e.AIAccess, "usableByAssistant": why == "",
					"usableInStacks": e.AIAccess != store.VaultAIWrite, "targets": e.Targets}
				if e.Username != "" {
					out["username"] = e.Username
				}
				if why != "" {
					out["notUsableBecause"] = why
				}
				if e.ExpiresAt != nil {
					out["expiresAt"] = e.ExpiresAt
				}
				return out, nil
			}),
		vaultWriteTool(toolVaultCreate, "Tresor-Eintrag anlegen",
			"Legt einen Tresor-Eintrag an (Art secret, token oder userpass) und speichert seinen Wert verschlüsselt. "+
				"Der Eintrag ist danach für den eingebauten Assistenten und für Stacks nutzbar (KI-Nutzung lesen). Löschen kann nur ein Mensch.",
			objSchema(withReason(map[string]any{"name": strProp("Name, z. B. smtp/kanzlei-weber"),
				"kind":     map[string]any{"type": "string", "enum": []string{"secret", "token", "userpass"}, "description": "Art des Eintrags"},
				"username": strProp("Benutzername (nur userpass)"), "description": strProp("Wofür der Eintrag ist"),
				"value": vaultValueSchema()}), "name", "kind", "value")),
		vaultWriteTool(toolVaultSetValue, "Tresor-Wert speichern",
			"Speichert einen neuen Wert in einem bestehenden Tresor-Eintrag (entryId). Ziele, KI-Nutzung und andere Einstellungen "+
				"des Eintrags ändert nur ein Mensch. Löschen kann nur ein Mensch.",
			objSchema(withReason(map[string]any{"entryId": strProp("ID oder Name des Eintrags"), "value": vaultValueSchema()}),
				"entryId", "value")),
	}
}

// vaultWriteTool builds the change tools that store a value. The value is
// sealed in the plan right away ("$generate", a person's input via
// "$step:N"); the model never sees it.
func vaultWriteTool(name, title, desc string, schema map[string]any) toolDef {
	d := toolDef{name: name, title: title, category: catChange, perm: auth.PermVaultManage, description: desc, schema: schema,
		risk: api.PlanStepRiskMedium}
	parse := func(raw json.RawMessage) (map[string]any, vaultWriteArgs, error) {
		var m map[string]any
		if err := json.Unmarshal(raw, &m); err != nil || m == nil {
			return nil, vaultWriteArgs{}, badRequest("Ungültige Argumente")
		}
		val := m["value"]
		rest := map[string]any{}
		for k, v := range m {
			if k != "value" {
				rest[k] = v
			}
		}
		b, _ := json.Marshal(rest)
		a, err := decodeArgs[vaultWriteArgs](b)
		if err != nil {
			return nil, vaultWriteArgs{}, err
		}
		if val == nil {
			return nil, *a, badRequest("value fehlt")
		}
		return m, *a, nil
	}
	d.prepare = func(ctx context.Context, h *handlers, raw json.RawMessage) (toolPrep, error) {
		if err := builtinAssistantOnly(ctx); err != nil {
			return toolPrep{}, err
		}
		p, err := require(ctx, auth.PermVaultManage)
		if err != nil {
			return toolPrep{}, err
		}
		m, a, err := parse(raw)
		if err != nil {
			return toolPrep{}, err
		}
		if s, ok := m["value"].(string); ok && s != generateMarker && !strings.HasPrefix(s, stepRefPrefix) {
			return toolPrep{}, badRequest(`value: "$generate" oder "$step:N" – Klartext nimmt der Assistent nicht an`)
		}
		if err := h.sealSecrets(ctx, m, []string{"value"}); err != nil {
			return toolPrep{}, err
		}
		var sum string
		switch name {
		case toolVaultCreate:
			if err := requireArg("name", a.Name); err != nil {
				return toolPrep{}, err
			}
			if a.Kind != store.VaultSecret && a.Kind != store.VaultToken && a.Kind != store.VaultUserPass {
				return toolPrep{}, badRequest("kind: secret, token oder userpass")
			}
			if err := vendorVaultWrite(p, store.VaultEntry{Kind: a.Kind, AIAccess: store.VaultAIRead}, nil, true); err != nil {
				return toolPrep{}, err
			}
			if _, err := h.findVaultEntry(ctx, a.Name); err == nil {
				return toolPrep{}, errStatus(http.StatusConflict, "conflict", fmt.Sprintf("Den Tresor-Eintrag %q gibt es schon – vault_entry_set_value ändert seinen Wert", a.Name))
			}
			sum = fmt.Sprintf("Tresor-Eintrag **%s** (%s) anlegen, Wert %s", a.Name, a.Kind, vaultMasked)
		default:
			e, err := h.findVaultEntry(ctx, a.EntryID)
			if err != nil {
				return toolPrep{}, err
			}
			if why := assistantMayUse(e); why != "" {
				return toolPrep{}, errStatus(http.StatusForbidden, "vault_blocked", "Tresor-Eintrag "+e.Name+": "+why)
			}
			if err := vendorVaultWrite(p, e, []string{"value"}, false); err != nil {
				return toolPrep{}, err
			}
			m["entryId"] = e.ID
			sum = fmt.Sprintf("Neuen Wert im Tresor-Eintrag **%s** speichern (%s)", e.Name, vaultMasked)
		}
		return toolPrep{summary: sum, args: m}, nil
	}
	d.run = func(ctx context.Context, h *handlers, raw json.RawMessage) (any, error) {
		if err := builtinAssistantOnly(ctx); err != nil {
			return nil, err
		}
		m, a, err := parse(raw)
		if err != nil {
			return nil, err
		}
		if err := h.openSecrets(ctx, m, []string{"value"}); err != nil {
			return nil, err
		}
		value, _ := m["value"].(string)
		if value == "" {
			return nil, badRequest("value fehlt")
		}
		switch name {
		case toolVaultCreate:
			kind := api.VaultKind(a.Kind)
			in := api.VaultEntryInput{Name: ptr(a.Name), Kind: &kind, Value: ptr(value), Description: nonEmpty(a.Description),
				Username: nonEmpty(a.Username), AiAccess: ptr(api.VaultAIAccess(store.VaultAIRead)), AiForBuiltin: ptr(true),
				AiForMcp: ptr(false)}
			res, err := h.CreateVaultEntry(ctx, api.CreateVaultEntryRequestObject{Body: &in})
			if err != nil {
				return nil, err
			}
			e, ok := res.(api.CreateVaultEntry201JSONResponse)
			if !ok {
				return nil, errors.New("unexpected response")
			}
			return map[string]any{"id": e.Id, "name": e.Name, "value": vaultMasked, "createdAt": time.Now().UTC()}, nil
		default:
			e, err := h.findVaultEntry(ctx, a.EntryID)
			if err != nil {
				return nil, err
			}
			if why := assistantMayUse(e); why != "" {
				return nil, errStatus(http.StatusForbidden, "vault_blocked", "Tresor-Eintrag "+e.Name+": "+why)
			}
			if _, err := h.UpdateVaultEntry(ctx, api.UpdateVaultEntryRequestObject{EntryId: e.ID,
				Body: &api.VaultEntryInput{Value: ptr(value)}}); err != nil {
				return nil, err
			}
			return map[string]any{"id": e.ID, "name": e.Name, "value": vaultMasked, "changed": true}, nil
		}
	}
	return d
}
