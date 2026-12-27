package dnsprovider

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

// Service accounts of OVHcloud: the client id and secret buy an access token
// that is valid for about an hour (OAuth2 client credentials) and goes along
// as a bearer token. What the account may do is decided by IAM policies.

// ovhTokenURLs are the token endpoints per region.
var ovhTokenURLs = map[string]string{
	"eu": "https://www.ovh.com/auth/oauth2/token",
	"ca": "https://ca.ovh.com/auth/oauth2/token",
	"us": "https://us.ovhcloud.com/auth/oauth2/token",
}

// The actions an IAM policy has to allow on the DNS zones, nothing more. The
// interface offers the same list to copy (web/src/lib/ovh.ts).
const (
	ovhActionZone    = "dnsZone:apiovh:get"
	ovhActionRead    = "dnsZone:apiovh:record/get"
	ovhActionCreate  = "dnsZone:apiovh:record/create"
	ovhActionDelete  = "dnsZone:apiovh:record/delete"
	ovhActionRefresh = "dnsZone:apiovh:refresh"
)

var ovhActions = []string{ovhActionZone, ovhActionRead, ovhActionCreate, ovhActionDelete, ovhActionRefresh}

// ovhActionOf is the action a request needs.
func ovhActionOf(method, path string) string {
	switch {
	case strings.HasSuffix(path, "/refresh"):
		return ovhActionRefresh
	case !strings.Contains(path, "/record"):
		return ovhActionZone
	case method == http.MethodPost:
		return ovhActionCreate
	case method == http.MethodDelete:
		return ovhActionDelete
	}
	return ovhActionRead
}

var (
	ovhClientIDRE     = regexp.MustCompile(`^[A-Za-z0-9._-]{4,128}$`)
	ovhClientSecretRE = regexp.MustCompile(`^[A-Za-z0-9._~+/=-]{4,256}$`)
)

type ovhAccount struct {
	id, secret string
	tokenURL   string
	iamURL     string // API v2
	token      *ovhAccess
}

func newOVHAccount(b base, region, id, secret, endpoint string, test bool) (Provider, error) {
	if !ovhClientIDRE.MatchString(id) {
		return nil, errors.New("OVH: Client-ID fehlt oder enthält unerlaubte Zeichen")
	}
	if !ovhClientSecretRE.MatchString(secret) {
		return nil, errors.New("OVH: Client-Secret fehlt oder enthält unerlaubte Zeichen")
	}
	b.url = endpoint
	root := strings.TrimSuffix(endpoint, "/1.0")
	a := &ovhAccount{id: id, secret: secret, tokenURL: ovhTokenURLs[region], iamURL: root + "/v2"}
	if test {
		a.tokenURL = root + "/auth/oauth2/token"
	}
	a.token = ovhAccessFor(a.tokenURL, id, secret)
	return &ovh{base: b, account: a}, nil
}

// ---- access tokens ----

// ovhAccess is the current access token of one service account, shared by
// everything in this process that uses the account. It is kept in memory only.
type ovhAccess struct {
	lock  chan struct{} // one request for a new token at a time
	value string
	until time.Time
}

var ovhAccesses = struct {
	sync.Mutex
	m map[[sha256.Size]byte]*ovhAccess
}{m: map[[sha256.Size]byte]*ovhAccess{}}

// ovhAccessFor returns the shared token of an account; the key is a hash, the
// credentials themselves are not kept.
func ovhAccessFor(tokenURL, id, secret string) *ovhAccess {
	key := sha256.Sum256([]byte(tokenURL + "\n" + id + "\n" + secret))
	ovhAccesses.Lock()
	defer ovhAccesses.Unlock()
	if a, ok := ovhAccesses.m[key]; ok {
		return a
	}
	if len(ovhAccesses.m) >= 256 {
		// Mistyped and replaced credentials; who still uses one keeps it.
		clear(ovhAccesses.m)
	}
	a := &ovhAccess{lock: make(chan struct{}, 1)}
	ovhAccesses.m[key] = a
	return a
}

// get returns the token, a new one when it expires soon or is still the
// refused one.
func (t *ovhAccess) get(ctx context.Context, refused string, fetch func(context.Context) (string, time.Duration, error)) (string, error) {
	select {
	case t.lock <- struct{}{}:
	case <-ctx.Done():
		return "", ctx.Err()
	}
	defer func() { <-t.lock }()
	if t.value != "" && t.value != refused && time.Now().Before(t.until) {
		return t.value, nil
	}
	t.value = ""
	v, life, err := fetch(ctx)
	if err != nil {
		return "", err
	}
	// Renewed a little early, so that it does not expire on the way.
	t.value, t.until = v, time.Now().Add(life-min(time.Minute, life/2))
	return v, nil
}

// fetch buys an access token with the client id and secret.
func (a *ovhAccount) fetch(ctx context.Context, client *http.Client) (string, time.Duration, error) {
	form := url.Values{"grant_type": {"client_credentials"}, "client_id": {a.id}, "client_secret": {a.secret}, "scope": {"all"}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", 0, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := noRedirects(client).Do(req)
	if err != nil {
		return "", 0, fmt.Errorf("keine Verbindung zur Anmeldung von OVH: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", 0, err
	}
	if resp.StatusCode >= 300 {
		return "", 0, a.loginRefusal(resp.StatusCode, body)
	}
	var v struct {
		AccessToken string  `json:"access_token"`
		ExpiresIn   float64 `json:"expires_in"`
	}
	if json.Unmarshal(body, &v) != nil || v.AccessToken == "" {
		return "", 0, errors.New("unerwartete Antwort der Anmeldung von OVH")
	}
	life := time.Duration(min(max(v.ExpiresIn, 0), 86400) * float64(time.Second))
	return v.AccessToken, life, nil
}

// noRedirects is client without following redirects: the secret goes to the
// fixed endpoint and nowhere else.
func noRedirects(client *http.Client) *http.Client {
	c := *client
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &c
}

// clean removes the credentials from a message, whatever OVH echoes.
func (a *ovhAccount) clean(msg, token string) string {
	for _, secret := range []string{a.secret, a.id, token} {
		if secret != "" {
			msg = strings.ReplaceAll(msg, secret, "…")
		}
	}
	return msg
}

func (a *ovhAccount) loginRefusal(status int, body []byte) error {
	var v struct {
		Error string `json:"error"`
	}
	_ = json.Unmarshal(body, &v)
	msg := a.clean(errorText(body), "")
	switch {
	case v.Error == "invalid_client" || status == http.StatusUnauthorized:
		return &AccessError{Reason: ReasonAccess, Message: "OVH: Client-ID oder Client-Secret ist falsch, oder das Dienstkonto gehört zu einer anderen Region (" + msg + ")"}
	case status < 500 && status != http.StatusTooManyRequests:
		return &AccessError{Reason: ReasonAccess, Message: "OVH: die Anmeldung mit dem Dienstkonto wurde abgelehnt (" + msg + ")"}
	}
	return &APIError{Status: status, Message: msg}
}

// ---- requests ----

// ovhLoginError marks an access token the API does not accept (any more).
type ovhLoginError struct{ msg string }

func (e *ovhLoginError) Error() string { return e.msg }

// call sends a request with the access token; a token that is not accepted
// is replaced once.
func (a *ovhAccount) call(ctx context.Context, client *http.Client, zone, method, fullURL string, in, out any) error {
	refused := ""
	for {
		token, err := a.token.get(ctx, refused, func(ctx context.Context) (string, time.Duration, error) { return a.fetch(ctx, client) })
		if err != nil {
			return err
		}
		err = ovhRequest(ctx, noRedirects(client), method, fullURL, in, out,
			func(req *http.Request, _ string) { req.Header.Set("Authorization", "Bearer "+token) },
			func(status int, body []byte) error { return a.refusal(status, body, token, zone, method, fullURL) })
		var login *ovhLoginError
		if !errors.As(err, &login) {
			return err
		}
		if refused != "" {
			return &AccessError{Reason: ReasonAccess, Message: "OVH: die API nimmt die Anmeldung des Dienstkontos nicht an, prüfe Region und Dienstkonto (" + login.msg + ")"}
		}
		refused = token
	}
}

func (a *ovhAccount) refusal(status int, body []byte, token, zone, method, fullURL string) error {
	var v struct {
		ErrorCode string `json:"errorCode"`
	}
	_ = json.Unmarshal(body, &v)
	msg := a.clean(errorText(body), token)
	switch {
	case status == http.StatusUnauthorized || v.ErrorCode == "INVALID_CREDENTIAL" || v.ErrorCode == "NOT_CREDENTIAL":
		return &ovhLoginError{msg: msg}
	case status == http.StatusForbidden:
		path, _, _ := strings.Cut(fullURL, "?")
		return ovhMissing(zone, []string{ovhActionOf(method, path)}, msg)
	}
	return &APIError{Status: status, Message: msg}
}

// ovhMissing names the actions the policy at OVH lacks.
func ovhMissing(zone string, actions []string, msg string) error {
	what := "fehlt das Recht "
	if len(actions) > 1 {
		what = "fehlen die Rechte "
	}
	where := ""
	if zone != "" {
		where = " für die Zone " + zone
	}
	if msg != "" {
		msg = " (" + msg + ")"
	}
	return &AccessError{Reason: ReasonRight, Message: "OVH: dem Dienstkonto " + what + strings.Join(actions, ", ") + where + msg +
		". Ergänze die Richtlinie (IAM) bei OVH."}
}

// verifyAccount checks the access without writing: the zone is in the list,
// its records can be read, and OVH is asked whether the policy allows the
// rest. That question is optional; without an answer only the first record
// proves the right to write.
func (o *ovh) verifyAccount(ctx context.Context) (string, error) {
	zones, err := o.Zones(ctx)
	if err != nil {
		return "", err
	}
	if !slices.Contains(zones, o.zone) {
		return "", zoneError("die Zone %s gibt es in diesem OVH-Konto nicht, oder sie fehlt bei den Ressourcen der Richtlinie (IAM)", o.zone)
	}
	missing, proven := o.missingActions(ctx)
	if len(missing) > 0 {
		return "", ovhMissing(o.zone, missing, "")
	}
	var ids []int64
	if err := o.call(ctx, http.MethodGet, o.recordPath()+"?fieldType=TXT&subDomain=_acme-challenge", nil, &ids); err != nil {
		if IsNotFound(err) {
			return "", zoneError("die Zone %s gibt es in diesem OVH-Konto nicht", o.zone)
		}
		return "", err
	}
	if !proven {
		return "Zugriff auf Zone " + o.zone + "; ob CON10ER Einträge anlegen darf, zeigt erst der erste Eintrag", nil
	}
	return "Zugriff auf Zone " + o.zone + ", alle Rechte vorhanden", nil
}

// missingActions asks IAM which of the actions the account lacks on the
// zone; proven is false when there is no clear answer.
func (o *ovh) missingActions(ctx context.Context) (missing []string, proven bool) {
	var z struct {
		IAM struct {
			URN string `json:"urn"`
		} `json:"iam"`
	}
	if err := o.call(ctx, http.MethodGet, "/domain/zone/"+url.PathEscape(o.zone), nil, &z); err != nil || z.IAM.URN == "" {
		return nil, false
	}
	var res struct {
		Authorized   []string `json:"authorizedActions"`
		Unauthorized []string `json:"unauthorizedActions"`
	}
	in := map[string]any{"actions": ovhActions}
	if err := o.account.call(ctx, o.client, o.zone, http.MethodPost, o.account.iamURL+"/iam/resource/"+url.PathEscape(z.IAM.URN)+"/authorization/check", in, &res); err != nil {
		return nil, false
	}
	proven = true
	for _, a := range ovhActions {
		switch {
		case slices.Contains(res.Unauthorized, a):
			missing = append(missing, a)
		case !slices.Contains(res.Authorized, a):
			proven = false
		}
	}
	return missing, proven
}
