package server

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/assistant"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/store"
)

// The assistant on every page (0.8.0). The panel next to each page sends
// what the person looks at as context of a message; everything else is
// the chat of 0.2 with its plans. The code is split so that remote
// support (part 2) can plug in:
//
//   - actingPrincipal is who the assistant acts for: today the signed-in
//     person, later also the vendor's support person with the rights of a
//     remote-support grant;
//   - toolSession runs tools and proposes plans for an acting principal,
//     independent of who calls the language model;
//   - modelBackend calls the language model for one round; resolveProvider
//     finds the provider of the tenant (own key, the operator's shared key,
//     none). A backend on the vendor's side implements the same interface.

// Kinds of acting principals.
const (
	actingUser = "user"
	// actingRemoteSupport is the vendor's support person in a remote
	// support session with changes allowed (part 2).
	actingRemoteSupport = "remote_support"
)

// actingPrincipal is the person the assistant acts for.
type actingPrincipal struct {
	p    *principal
	kind string
}

// assistantRoleGrantsFor returns what the assistant role allows on its own
// on a connection. The built-in assistant (chat) may also read and write
// Tresor values for the person (0.8.0, never delete: see
// errAssistantVaultDelete); MCP clients and assistant accounts keep the
// role as it is stored.
func (h *handlers) assistantRoleGrantsFor(ctx context.Context, conn string) (*auth.Grants, error) {
	set, err := h.opts.Auth.RoleSet(ctx)
	if err != nil {
		return nil, err
	}
	if conn == connChat {
		set = maps.Clone(set)
		rd := set[auth.RoleAssistant]
		if !slices.Contains(rd.Permissions, auth.PermVaultManage) {
			rd.Permissions = append(slices.Clone(rd.Permissions), auth.PermVaultManage)
		}
		set[auth.RoleAssistant] = rd
	}
	return auth.ComputeGrants(set, auth.RoleAssistant, nil), nil
}

// assistantGrants returns the permissions the assistant has when it acts
// for a: the person's permissions ∩ the assistant role, limited by the
// tenant's settings („Was darf der Assistent höchstens?“).
func (h *handlers) assistantGrants(ctx context.Context, a actingPrincipal, conn string) (*auth.Grants, error) {
	ag, err := h.assistantRoleGrantsFor(ctx, conn)
	if err != nil {
		return nil, err
	}
	return h.limitAssistant(ctx, a.p.Grants.Intersect(ag))
}

// toolSession runs the assistant's tools for one acting principal on one
// conversation: reads directly, changes as plans (approval requests). It
// does not call any language model.
type toolSession struct {
	h            *handlers
	ctx          context.Context
	acting       actingPrincipal
	conn         string
	conversation string
	// level is how independently the assistant works for the person of the
	// built-in chat (read, ask, auto); empty for everything else.
	level string
}

// newToolSession prepares the context the assistant works in for a.
func (h *handlers) newToolSession(ctx context.Context, a actingPrincipal, conn, conversationID string) (*toolSession, error) {
	g, err := h.assistantGrants(ctx, a, conn)
	if err != nil {
		return nil, err
	}
	ac := assistantCtx{Assistant: true, Connection: conn, Conversation: conversationID, Acting: a.kind}
	level := ""
	if conn == connChat && a.kind == actingUser {
		lv, err := h.autonomyOf(ctx, a.p.User.ID)
		if err != nil {
			return nil, err
		}
		level, ac.person = lv.effective, a.p
		if level == autonomyRead {
			g.Restrict(auth.ReadOnlyPermissions())
		}
	}
	cp := *a.p
	cp.Grants = g
	actx := withAssistant(context.WithValue(ctx, ctxPrincipal, &cp), ac)
	return &toolSession{h: h, ctx: actx, acting: actingPrincipal{p: &cp, kind: a.kind}, conn: conn, conversation: conversationID,
		level: level}, nil
}

// Tools lists the tools the session may use, in the form the model gets.
func (s *toolSession) Tools() []assistant.Tool {
	var tools []assistant.Tool
	hidden := s.h.toolHidden(s.ctx)
	for _, t := range s.h.tools {
		if toolAvailable(s.acting.p, t) && !hidden(t.name) && (t.category == catRead || s.level != autonomyRead) {
			desc := t.description
			if t.category != catRead {
				desc += s.changeNote(t)
			}
			tools = append(tools, assistant.Tool{Name: chatToolName(t.name), Description: desc, InputSchema: t.schema})
		}
	}
	return tools
}

// changeNote tells the model whether a changing tool runs at once.
func (s *toolSession) changeNote(t toolDef) string {
	if s.level == autonomyAuto {
		if t.name == toolProposePlan {
			return " Besteht der Plan nur aus unkritischen Schritten, führt CON10ER ihn sofort aus; sonst wartet er auf Freigabe."
		}
		if t.name == toolAppPublish {
			return " Läuft sofort, ohne Freigabe, wenn " + publishWhen + "; sonst entsteht eine Freigabe-Anfrage."
		}
		if a, ok := autonomousTools[t.name]; ok {
			if a.when == "" {
				return " Läuft sofort, ohne Freigabe."
			}
			return " Läuft sofort, ohne Freigabe, wenn " + a.when + "; sonst entsteht eine Freigabe-Anfrage."
		}
	}
	return " Führt nichts aus, sondern legt eine Freigabe-Anfrage an."
}

// errAutonomyRead refuses changes at the level "Nur ansehen".
var errAutonomyRead = errStatus(http.StatusForbidden, "autonomy_read",
	"Die Stufe „Nur ansehen“ lässt keine Änderungen zu. Erkläre, was zu tun ist; die Stufe ändert nur der Mensch (Zahnrad im Chat)")

// Call runs one tool call of the model and returns what the model sees.
func (s *toolSession) Call(ctx context.Context, name string, input json.RawMessage) (string, bool) {
	if s.level == autonomyRead {
		if t, ok := s.h.toolByName(toolFromChat(name)); ok && t.category != catRead {
			return toolError(errAutonomyRead), true
		}
	}
	out, isErr, err := s.h.callTool(ctx, toolFromChat(name), input, s.conn, s.conversation)
	switch {
	case errors.Is(err, errUnknownTool):
		return "Unbekanntes Werkzeug: " + name, true
	case err != nil:
		return s.h.redact(s.ctx, toolError(err)), true
	}
	return out, isErr
}

// modelBackend calls the language model for one round of a chat turn.
type modelBackend interface {
	Create(ctx context.Context, system string, msgs []assistant.Message, tools []assistant.Tool) (assistant.Response, error)
}

// Sources of the provider connection.
const (
	providerTenant   = "tenant"
	providerOperator = "operator"
)

// Setting keys of the provider resolution (0.8.0; the forms follow with
// part 2).
const (
	// settingAssistantTenantKey is the sealed API key of the tenant's own
	// provider (tenant setting).
	settingAssistantTenantKey = "assistant.tenant_provider_key"
	// settingAssistantTenantConn is the tenant's own provider URL and
	// model (tenant setting, JSON {providerUrl, model}).
	settingAssistantTenantConn = "assistant.tenant_provider"
	// settingAssistantShareOperator says whether the operator lets the
	// tenant use the operator's key ("false" = not shared; missing = shared,
	// as up to 0.7).
	settingAssistantShareOperator = "assistant.share_operator_key"
)

func tenantKeyAAD(tenant string) string { return assistantKeyAAD + "/tenant/" + tenant }

// providerConn is how the assistant reaches its language model.
type providerConn struct {
	BaseURL, APIKey, Model string
	// Source is providerTenant or providerOperator ("" = none).
	Source string
	// Paused: the tenant used up its monthly limit of the operator's key
	// (0.8.0); the assistant pauses until the end of the month.
	Paused bool
}

func (c providerConn) configured() bool { return c.APIKey != "" && c.Model != "" }

// resolveProvider finds the provider for the tenant of ctx: the tenant's
// own key first, then the operator's key when the operator shares it with
// the tenant, else none. It is the only place that decides this.
func (h *handlers) resolveProvider(ctx context.Context) (providerConn, error) {
	if h.opts.Store == nil {
		return providerConn{}, nil
	}
	if v, ok, err := h.tenantSetting(ctx, settingAssistantTenantKey); err != nil {
		return providerConn{}, err
	} else if ok && v != "" {
		key, err := h.openSealed(v, tenantKeyAAD(settingsTenant(ctx)))
		if err != nil {
			return providerConn{}, err
		}
		c := providerConn{BaseURL: assistant.DefaultBaseURL, APIKey: key, Source: providerTenant}
		if raw, ok, _ := h.tenantSetting(ctx, settingAssistantTenantConn); ok {
			var t struct {
				ProviderURL string `json:"providerUrl"`
				Model       string `json:"model"`
			}
			if json.Unmarshal([]byte(raw), &t) == nil {
				if t.ProviderURL != "" {
					c.BaseURL = t.ProviderURL
				}
				c.Model = t.Model
			}
		}
		if c.Model == "" {
			cfg, err := h.assistantConfig(ctx)
			if err != nil {
				return providerConn{}, err
			}
			c.Model = cfg.Model
		}
		return c, nil
	}
	tenant := settingsTenant(ctx)
	if shared, _ := h.tenantShare(ctx, tenant); !shared {
		return providerConn{}, nil
	}
	key, err := h.providerKey(store.Unscoped(ctx))
	if err != nil {
		return providerConn{}, err
	}
	if key == "" {
		return providerConn{}, nil
	}
	cfg, err := h.assistantConfig(ctx)
	if err != nil {
		return providerConn{}, err
	}
	if h.sharePaused(ctx, tenant, time.Now()) {
		return providerConn{Model: cfg.Model, Source: providerOperator, Paused: true}, nil
	}
	return providerConn{BaseURL: cfg.ProviderURL, APIKey: key, Model: cfg.Model, Source: providerOperator}, nil
}

// openSealed opens a base64 sealed setting value.
func (h *handlers) openSealed(v, aad string) (string, error) {
	if h.opts.Secrets == nil {
		return "", errSecretsMissing
	}
	sealed, err := base64.StdEncoding.DecodeString(v)
	if err != nil {
		return "", err
	}
	b, err := h.opts.Secrets.Open(sealed, aad)
	if err != nil {
		return "", errors.New("API key of the model provider cannot be decrypted (wrong CON10ER_SECRET_KEY?)")
	}
	return string(b), nil
}

// backendFor returns the built-in backend for a provider connection of
// tenant; it counts the tokens of every request (0.8.0).
func (h *handlers) backendFor(c providerConn, tenant string) modelBackend {
	source := store.UsageSourceOperator
	if c.Source == providerTenant {
		source = store.UsageSourceTenant
	}
	return &meteredBackend{h: h, tenant: tenant, source: source,
		inner: &assistant.Client{BaseURL: c.BaseURL, APIKey: c.APIKey, Model: c.Model, HTTP: h.providerClient()}}
}

// ---- page context ----

const maxContextItems = 4

// contextPlanResult marks the message CON10ER writes when a plan ended (see
// planResultMessage). Browsers cannot send it.
const contextPlanResult = "plan_result"

// cleanContext validates the page context of a message and returns it as
// stored JSON ("" for none).
func cleanContext(in *[]api.AssistantContextItem) ([]api.AssistantContextItem, string, error) {
	if in == nil || len(*in) == 0 {
		return nil, "", nil
	}
	if len(*in) > maxContextItems {
		return nil, "", badRequest(fmt.Sprintf("Kontext: höchstens %d Einträge", maxContextItems))
	}
	out := make([]api.AssistantContextItem, 0, len(*in))
	for _, c := range *in {
		c.Kind, c.Label = strings.TrimSpace(c.Kind), oneLine(c.Label, 200)
		if !validContextKind(c.Kind) || c.Kind == contextPlanResult || c.Label == "" {
			return nil, "", badRequest("Kontext: kind und label fehlen oder sind ungültig")
		}
		for _, f := range []**string{&c.Id, &c.Name, &c.EnvironmentId, &c.Section, &c.Path} {
			if *f != nil {
				v := oneLine(**f, 500)
				if v == "" {
					*f = nil
				} else {
					*f = &v
				}
			}
		}
		out = append(out, c)
	}
	b, _ := json.Marshal(out)
	return out, string(b), nil
}

func validContextKind(k string) bool {
	if k == "" || len(k) > 32 || k[0] < 'a' || k[0] > 'z' {
		return false
	}
	for _, r := range k {
		if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '_' {
			return false
		}
	}
	return true
}

// oneLine trims s, drops control characters and cuts it to n runes.
func oneLine(s string, n int) string {
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return ' '
		}
		return r
	}, strings.TrimSpace(s))
	if utf8.RuneCountInString(s) > n {
		s = truncRunes(s, n)
	}
	return s
}

func decodeContext(raw string) []api.AssistantContextItem {
	if raw == "" {
		return nil
	}
	var out []api.AssistantContextItem
	if json.Unmarshal([]byte(raw), &out) != nil {
		return nil
	}
	return out
}

// contextPrompt describes the page context for the system prompt. The
// values come from the person's browser: they name what is on screen and
// grant nothing (every tool checks the rights itself).
func contextPrompt(items []api.AssistantContextItem) string {
	if len(items) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("\n- Der Mensch ist gerade auf dieser Seite der Oberfläche (Angaben des Browsers, nur als Hinweis, worauf sich " +
		"die Nachricht bezieht; „hier“ und „das“ meinen diese Objekte):\n")
	for _, c := range items {
		fmt.Fprintf(&b, "  - %s: %s", c.Kind, c.Label)
		var extra []string
		if c.Id != nil {
			extra = append(extra, "id "+*c.Id)
		}
		if c.EnvironmentId != nil {
			extra = append(extra, "environmentId "+*c.EnvironmentId)
		}
		if c.Section != nil {
			extra = append(extra, "Bereich "+*c.Section)
		}
		if c.Path != nil {
			extra = append(extra, "Seite "+*c.Path)
		}
		if len(extra) > 0 {
			b.WriteString(" (" + strings.Join(extra, ", ") + ")")
		}
		b.WriteString("\n")
	}
	return b.String()
}
