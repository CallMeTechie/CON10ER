package dnsprovider

import (
	"bytes"
	"context"
	"crypto/sha1" //nolint:gosec // the signature scheme of the OVH API
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ---- OVHcloud (API 1.0) ----
//
// OVH has no simple tokens but two kinds of access, both stored as one value:
//
//   - a service account (OAuth2 client credentials, ovh_account.go) as
//     region:client_id:client_secret. Its rights come from an IAM policy;
//   - three keys as region:key:secret:consumer: an application key and
//     secret identify the program, a consumer key carries the rights a
//     customer granted. Every request is signed with them.

// ovhEndpoints are the API endpoints per region.
var ovhEndpoints = map[string]string{
	"eu": "https://api.eu.ovhcloud.com/1.0",
	"ca": "https://api.ca.ovhcloud.com/1.0",
	"us": "https://api.us.ovhcloud.com/1.0",
}

// ovhRefreshPause lies between two attempts to publish a zone.
var ovhRefreshPause = 2 * time.Second

var ovhKeyRE = regexp.MustCompile(`^[A-Za-z0-9]{4,128}$`)

// ovhRight is one right a consumer key needs.
type ovhRight struct{ Method, Path string }

// ovhRights are the rights CON10ER needs for one zone, nothing more. The
// link to the token page in the interface asks for the same ones.
func ovhRights(zone string) []ovhRight {
	p := "/domain/zone/" + zone
	return []ovhRight{
		{http.MethodGet, p + "/record"},
		{http.MethodGet, p + "/record/*"},
		{http.MethodPost, p + "/record"},
		{http.MethodDelete, p + "/record/*"},
		{http.MethodPost, p + "/refresh"},
	}
}

type ovh struct {
	base
	// account is set for a service account, else the three keys are used.
	account *ovhAccount

	appKey, appSecret, consumerKey string

	mu     sync.Mutex
	synced bool
	delta  time.Duration // clock of the API minus ours
}

type ovhRecord struct {
	ID        int64  `json:"id,omitempty"`
	FieldType string `json:"fieldType"`
	SubDomain string `json:"subDomain"`
	Target    string `json:"target"`
	TTL       int    `json:"ttl,omitempty"`
}

func newOVH(b base, token, baseURL string) (Provider, error) {
	f := strings.Split(token, ":")
	if len(f) != 3 && len(f) != 4 {
		return nil, errors.New("OVH: ein Dienstkonto als region:client_id:client_secret oder drei Schlüssel als region:key:secret:consumer angeben")
	}
	for i := range f {
		f[i] = strings.TrimSpace(f[i])
	}
	region := strings.ToLower(f[0])
	endpoint, ok := ovhEndpoints[region]
	if !ok {
		return nil, errors.New("OVH: Region muss eu, ca oder us sein")
	}
	if len(f) == 3 {
		return newOVHAccount(b, region, f[1], f[2], or(baseURL, endpoint), baseURL != "")
	}
	for i, name := range []string{"Application Key", "Application Secret", "Consumer Key"} {
		if !ovhKeyRE.MatchString(f[i+1]) {
			return nil, errors.New("OVH: " + name + " fehlt oder enthält unerlaubte Zeichen")
		}
	}
	b.url = or(baseURL, endpoint)
	return &ovh{base: b, appKey: f[1], appSecret: f[2], consumerKey: f[3]}, nil
}

// ovhSign is the signature of a request:
// "$1$" + SHA1_HEX(AS+"+"+CK+"+"+METHOD+"+"+QUERY+"+"+BODY+"+"+TSTAMP).
func ovhSign(appSecret, consumerKey, method, fullURL, body string, ts int64) string {
	h := sha1.Sum([]byte(strings.Join([]string{appSecret, consumerKey, method, fullURL, body, strconv.FormatInt(ts, 10)}, "+"))) //nolint:gosec // see above
	return "$1$" + hex.EncodeToString(h[:])
}

// now is the time of the API: requests with a clock that is off are
// refused, so the difference is asked once.
func (o *ovh) now(ctx context.Context) (int64, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if !o.synced {
		var ts int64
		if err := o.send(ctx, http.MethodGet, "/auth/time", nil, &ts, 0); err != nil {
			return 0, err
		}
		o.delta, o.synced = time.Until(time.Unix(ts, 0)), true
	}
	return time.Now().Add(o.delta).Unix(), nil
}

// call sends a request with the access of the zone.
func (o *ovh) call(ctx context.Context, method, path string, in, out any) error {
	if o.account != nil {
		return o.account.call(ctx, o.client, o.zone, method, o.url+path, in, out)
	}
	ts, err := o.now(ctx)
	if err != nil {
		return err
	}
	return o.send(ctx, method, path, in, out, ts)
}

// send sends a request, signed when ts is set.
func (o *ovh) send(ctx context.Context, method, path string, in, out any, ts int64) error {
	sign := func(req *http.Request, body string) {
		if ts == 0 {
			return
		}
		req.Header.Set("X-Ovh-Application", o.appKey)
		req.Header.Set("X-Ovh-Consumer", o.consumerKey)
		req.Header.Set("X-Ovh-Timestamp", strconv.FormatInt(ts, 10))
		req.Header.Set("X-Ovh-Signature", ovhSign(o.appSecret, o.consumerKey, method, req.URL.String(), body, ts))
	}
	return ovhRequest(ctx, o.client, method, o.url+path, in, out, sign, o.refusal)
}

// ovhRequest sends a JSON request; sign adds the access, refused turns an
// error answer into an error.
func ovhRequest(ctx context.Context, client *http.Client, method, fullURL string, in, out any,
	sign func(req *http.Request, body string), refused func(status int, body []byte) error,
) error {
	var raw []byte
	var err error
	if in != nil {
		if raw, err = json.Marshal(in); err != nil {
			return err
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, fullURL, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	if in != nil {
		req.Header.Set("Content-Type", "application/json;charset=utf-8")
	}
	sign(req, string(raw))
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("keine Verbindung zum Anbieter: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode >= 300 {
		return refused(resp.StatusCode, body)
	}
	if out != nil {
		if err := json.Unmarshal(body, out); err != nil {
			return fmt.Errorf("unerwartete Antwort des Anbieters: %w", err)
		}
	}
	return nil
}

// refusal turns an error answer into a message that says what is missing.
func (o *ovh) refusal(status int, body []byte) error {
	var v struct {
		ErrorCode string `json:"errorCode"`
	}
	_ = json.Unmarshal(body, &v)
	msg := errorText(body)
	// The keys never appear in messages, whatever the API echoes.
	for _, secret := range []string{o.appKey, o.appSecret, o.consumerKey} {
		msg = strings.ReplaceAll(msg, secret, "…")
	}
	low := strings.ToLower(msg)
	access := func(m string) error {
		return &AccessError{Reason: ReasonAccess, Message: "OVH: " + m + " (" + msg + ")"}
	}
	switch {
	case o.zone == "" && (v.ErrorCode == "NOT_GRANTED_CALL" || strings.Contains(low, "not been granted")):
		return &AccessError{Reason: ReasonRight, Message: "OVH: diese Schlüssel dürfen die Liste der Zonen nicht lesen (" + msg +
			"). Nimm ein Dienstkonto oder richte die Zone einzeln ein."}
	case v.ErrorCode == "NOT_GRANTED_CALL" || status == http.StatusForbidden && strings.Contains(low, "not been granted"):
		return &AccessError{Reason: ReasonRight, Message: "OVH: dem Consumer Key fehlt ein Recht für die Zone " + o.zone +
			" (" + msg + "). Erstelle die Schlüssel über den Link neu, dort sind die Rechte schon ausgefüllt."}
	case v.ErrorCode == "INVALID_KEY" || strings.Contains(low, "application key"):
		return access("der Application Key ist falsch oder gehört zu einer anderen Region")
	case v.ErrorCode == "INVALID_CREDENTIAL" || v.ErrorCode == "NOT_CREDENTIAL" || strings.Contains(low, "credential"):
		return access("der Consumer Key ist falsch, abgelaufen oder noch nicht bestätigt")
	case strings.Contains(low, "signature"):
		return access("die Signatur stimmt nicht, prüfe das Application Secret")
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		return access("der Zugang wurde abgelehnt")
	}
	return &APIError{Status: status, Message: msg}
}

func (o *ovh) recordPath() string { return "/domain/zone/" + url.PathEscape(o.zone) + "/record" }

// ovhCredential is what the API says about the consumer key.
type ovhCredential struct {
	Status     string `json:"status"`
	Expiration string `json:"expiration"`
	Rules      []struct {
		Method string `json:"method"`
		Path   string `json:"path"`
	} `json:"rules"`
}

// allows reports whether a rule of the key covers a right; * stands for
// anything.
func (c ovhCredential) allows(r ovhRight) bool {
	for _, rule := range c.Rules {
		if !strings.EqualFold(rule.Method, r.Method) {
			continue
		}
		pre, _, wild := strings.Cut(rule.Path, "*")
		if rule.Path == r.Path || wild && strings.HasPrefix(r.Path, pre) {
			return true
		}
	}
	return false
}

// Verify reads one kind of record of the zone. What the key may do beyond
// that is taken from its own description, as far as the API gives it.
func (o *ovh) Verify(ctx context.Context) (string, error) {
	if o.account != nil {
		return o.verifyAccount(ctx)
	}
	var ids []int64
	err := o.call(ctx, http.MethodGet, o.recordPath()+"?fieldType=TXT&subDomain=_acme-challenge", nil, &ids)
	if IsNotFound(err) {
		return "", zoneError("die Zone %s gibt es in diesem OVH-Konto nicht", o.zone)
	}
	if err != nil && ReasonOf(err) != ReasonRight {
		return "", err
	}
	var c ovhCredential
	if cerr := o.call(ctx, http.MethodGet, "/auth/currentCredential", nil, &c); cerr == nil && len(c.Rules) > 0 {
		var missing []string
		for _, r := range ovhRights(o.zone) {
			if !c.allows(r) {
				missing = append(missing, r.Method+" "+r.Path)
			}
		}
		if len(missing) > 0 {
			return "", &AccessError{Reason: ReasonRight, Message: "OVH: dem Consumer Key fehlen Rechte: " + strings.Join(missing, ", ") +
				". Erstelle die Schlüssel über den Link neu, dort sind sie schon ausgefüllt."}
		}
	}
	if err != nil {
		return "", err
	}
	info := "Zugriff auf Zone " + o.zone
	if t, perr := time.Parse(time.RFC3339, c.Expiration); perr == nil {
		info += ", gültig bis " + t.Format("02.01.2006")
	}
	return info, nil
}

// Zones lists the zones of the account the access can see.
func (o *ovh) Zones(ctx context.Context) ([]string, error) {
	var list []string
	if err := o.call(ctx, http.MethodGet, "/domain/zone", nil, &list); err != nil {
		return nil, err
	}
	for i, z := range list {
		list[i] = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(z)), ".")
	}
	slices.Sort(list)
	return slices.Compact(list), nil
}

func (o *ovh) sub(name string) string { return desecSub(name) }

// list returns the records of name/type. The filter of the API is checked
// again: the apex is asked with an empty subDomain.
func (o *ovh) list(ctx context.Context, name, typ string) ([]ovhRecord, error) {
	q := url.Values{"fieldType": {typ}, "subDomain": {o.sub(name)}}
	var ids []int64
	if err := o.call(ctx, http.MethodGet, o.recordPath()+"?"+q.Encode(), nil, &ids); err != nil {
		if IsNotFound(err) {
			return nil, zoneError("die Zone %s gibt es in diesem OVH-Konto nicht", o.zone)
		}
		return nil, err
	}
	slices.Sort(ids)
	var out []ovhRecord
	for _, id := range ids {
		var r ovhRecord
		err := o.call(ctx, http.MethodGet, o.recordPath()+"/"+strconv.FormatInt(id, 10), nil, &r)
		if IsNotFound(err) {
			continue // removed in between
		}
		if err != nil {
			return nil, err
		}
		if r.FieldType == typ && strings.EqualFold(r.SubDomain, o.sub(name)) {
			r.ID = id
			out = append(out, r)
		}
	}
	return out, nil
}

func ovhValue(typ string, r ovhRecord) string { return readHost(typ, unquoteTXT(typ, r.Target)) }

func (o *ovh) Get(ctx context.Context, name, typ string) ([]string, error) {
	recs, err := o.list(ctx, name, typ)
	var vals []string
	for _, r := range recs {
		vals = append(vals, ovhValue(typ, r))
	}
	return sorted(vals), err
}

// change applies additions and removals and publishes them: OVH hands
// changes to its name servers only after a refresh of the zone. Without a
// change it still refreshes, an earlier attempt may have ended before that.
func (o *ovh) change(ctx context.Context, name, typ string, remove []ovhRecord, add []string, ttl int) error {
	for _, r := range remove {
		err := o.call(ctx, http.MethodDelete, o.recordPath()+"/"+strconv.FormatInt(r.ID, 10), nil, nil)
		if err != nil && !IsNotFound(err) {
			return err
		}
	}
	for _, v := range add {
		rec := ovhRecord{FieldType: typ, SubDomain: o.sub(name), Target: hostValues(typ, []string{v}, true)[0], TTL: max(ttl, 60)}
		if err := o.call(ctx, http.MethodPost, o.recordPath(), rec, nil); err != nil {
			return err
		}
	}
	return o.refresh(ctx)
}

// refresh publishes the changes of the zone. It is tried again after a
// short pause, or changes that were written would stay unpublished.
func (o *ovh) refresh(ctx context.Context) error {
	var err error
	for i := range 3 {
		if i > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(ovhRefreshPause):
			}
		}
		err = o.call(ctx, http.MethodPost, "/domain/zone/"+url.PathEscape(o.zone)+"/refresh", nil, nil)
		if err == nil || ReasonOf(err) != "" {
			return err
		}
	}
	return fmt.Errorf("OVH hat die Zone nicht veröffentlicht: %w", err)
}

func (o *ovh) Set(ctx context.Context, name, typ string, values []string, ttl int) error {
	recs, err := o.list(ctx, name, typ)
	if err != nil {
		return err
	}
	values = hostValues(typ, values, false)
	var have []string
	var remove []ovhRecord
	for _, r := range recs {
		if v := ovhValue(typ, r); slices.Contains(values, v) && !slices.Contains(have, v) {
			have = append(have, v)
		} else {
			remove = append(remove, r)
		}
	}
	var add []string
	for _, v := range values {
		if !slices.Contains(have, v) {
			add = append(add, v)
		}
	}
	return o.change(ctx, name, typ, remove, add, ttl)
}

func (o *ovh) Delete(ctx context.Context, name, typ string) error {
	return o.Set(ctx, name, typ, nil, 0)
}

func (o *ovh) Add(ctx context.Context, name, typ, value string, ttl int) error {
	recs, err := o.list(ctx, name, typ)
	if err != nil {
		return err
	}
	add := []string{value}
	for _, r := range recs {
		if ovhValue(typ, r) == readHost(typ, value) {
			add = nil
		}
	}
	return o.change(ctx, name, typ, nil, add, ttl)
}

func (o *ovh) Remove(ctx context.Context, name, typ, value string) error {
	recs, err := o.list(ctx, name, typ)
	if err != nil {
		return err
	}
	if recs = slices.DeleteFunc(recs, func(r ovhRecord) bool { return ovhValue(typ, r) != readHost(typ, value) }); len(recs) == 0 {
		return nil
	}
	return o.change(ctx, name, typ, recs, nil, 0)
}
