package dnsprovider

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
)

// ---- Cloudflare (API v4) ----

type cloudflare struct {
	base
	once   sync.Once
	zoneID string
	err    error
}

type cfRecord struct {
	ID      string `json:"id,omitempty"`
	Type    string `json:"type"`
	Name    string `json:"name"`
	Content string `json:"content"`
	TTL     int    `json:"ttl"`
	Proxied *bool  `json:"proxied,omitempty"`
}

func (c *cloudflare) id(ctx context.Context) (string, error) {
	c.once.Do(func() {
		var out struct {
			Result []struct {
				ID   string `json:"id"`
				Name string `json:"name"`
			} `json:"result"`
		}
		if c.err = c.do(ctx, http.MethodGet, "/zones?name="+url.QueryEscape(c.zone), nil, &out); c.err != nil {
			return
		}
		for _, z := range out.Result {
			if strings.EqualFold(z.Name, c.zone) {
				c.zoneID = z.ID
				return
			}
		}
		c.err = zoneError("die Zone %s ist mit diesem Token nicht sichtbar", c.zone)
	})
	return c.zoneID, c.err
}

func (c *cloudflare) Verify(ctx context.Context) (string, error) {
	var v struct {
		Result struct {
			Status string `json:"status"`
		} `json:"result"`
	}
	if err := c.do(ctx, http.MethodGet, "/user/tokens/verify", nil, &v); err != nil {
		return "", err
	}
	if v.Result.Status != "active" {
		return "", fmt.Errorf("das Token ist %s", v.Result.Status)
	}
	if _, err := c.id(ctx); err != nil {
		return "", err
	}
	return "Zugriff auf Zone " + c.zone, nil
}

func (c *cloudflare) list(ctx context.Context, name, typ string) (string, []cfRecord, error) {
	id, err := c.id(ctx)
	if err != nil {
		return "", nil, err
	}
	var out struct {
		Result []cfRecord `json:"result"`
	}
	q := url.Values{"type": {typ}, "name": {FQDN(name, c.zone)}, "per_page": {"100"}}
	err = c.do(ctx, http.MethodGet, "/zones/"+url.PathEscape(id)+"/dns_records?"+q.Encode(), nil, &out)
	return id, out.Result, err
}

func (c *cloudflare) Get(ctx context.Context, name, typ string) ([]string, error) {
	_, recs, err := c.list(ctx, name, typ)
	var vals []string
	for _, r := range recs {
		vals = append(vals, readHost(typ, unquoteTXT(typ, r.Content)))
	}
	return sorted(vals), err
}

func (c *cloudflare) Set(ctx context.Context, name, typ string, values []string, ttl int) error {
	values = hostValues(typ, values, false)
	id, recs, err := c.list(ctx, name, typ)
	if err != nil {
		return err
	}
	have := map[string]bool{}
	for _, r := range recs {
		v := readHost(typ, unquoteTXT(typ, r.Content))
		if !slices.Contains(values, v) {
			if err := c.do(ctx, http.MethodDelete, "/zones/"+url.PathEscape(id)+"/dns_records/"+url.PathEscape(r.ID), nil, nil); err != nil {
				return err
			}
			continue
		}
		have[v] = true
	}
	for _, v := range values {
		if have[v] {
			continue
		}
		if err := c.create(ctx, id, name, typ, v, ttl); err != nil {
			return err
		}
	}
	return nil
}

func (c *cloudflare) create(ctx context.Context, id, name, typ, v string, ttl int) error {
	rec := cfRecord{Type: typ, Name: FQDN(name, c.zone), Content: v, TTL: ttl}
	if typ == "A" || typ == "AAAA" || typ == "CNAME" {
		rec.Proxied = new(bool)
	}
	return c.do(ctx, http.MethodPost, "/zones/"+url.PathEscape(id)+"/dns_records", rec, nil)
}

func (c *cloudflare) Add(ctx context.Context, name, typ, value string, ttl int) error {
	value = readHost(typ, value)
	id, recs, err := c.list(ctx, name, typ)
	if err != nil {
		return err
	}
	for _, r := range recs {
		if readHost(typ, unquoteTXT(typ, r.Content)) == value {
			return nil
		}
	}
	return c.create(ctx, id, name, typ, value, ttl)
}

func (c *cloudflare) Remove(ctx context.Context, name, typ, value string) error {
	id, recs, err := c.list(ctx, name, typ)
	if err != nil {
		return err
	}
	for _, r := range recs {
		if readHost(typ, unquoteTXT(typ, r.Content)) != readHost(typ, value) {
			continue
		}
		err := c.do(ctx, http.MethodDelete, "/zones/"+url.PathEscape(id)+"/dns_records/"+url.PathEscape(r.ID), nil, nil)
		if err != nil && !IsNotFound(err) {
			return err
		}
	}
	return nil
}

func (c *cloudflare) Delete(ctx context.Context, name, typ string) error {
	return c.Set(ctx, name, typ, nil, 0)
}

// ---- Hetzner (Hetzner Cloud API, DNS zones and RRsets) ----

type hetzner struct{ base }

type hzRRSet struct {
	Name    string `json:"name"`
	Type    string `json:"type"`
	TTL     *int   `json:"ttl,omitempty"`
	Records []struct {
		Value string `json:"value"`
	} `json:"records"`
}

func (h *hetzner) zonePath() string { return "/zones/" + url.PathEscape(h.zone) }

func (h *hetzner) Verify(ctx context.Context) (string, error) {
	var out struct {
		Zone struct {
			Name string `json:"name"`
		} `json:"zone"`
	}
	if err := h.do(ctx, http.MethodGet, h.zonePath(), nil, &out); err != nil {
		if IsNotFound(err) {
			return "", zoneError("die Zone %s ist mit diesem Token nicht sichtbar", h.zone)
		}
		return "", err
	}
	return "Zugriff auf Zone " + h.zone, nil
}

func relName(name string) string {
	if name == "" {
		return "@"
	}
	return name
}

func (h *hetzner) Get(ctx context.Context, name, typ string) ([]string, error) {
	var out struct {
		RRSet hzRRSet `json:"rrset"`
	}
	err := h.do(ctx, http.MethodGet, h.zonePath()+"/rrsets/"+url.PathEscape(relName(name))+"/"+typ, nil, &out)
	if IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var vals []string
	for _, r := range out.RRSet.Records {
		vals = append(vals, readHost(typ, unquoteTXT(typ, r.Value)))
	}
	return sorted(vals), nil
}

func hzRecords(typ string, values []string) []map[string]string {
	out := []map[string]string{}
	for _, v := range values {
		out = append(out, map[string]string{"value": quoteTXT(typ, v)})
	}
	return out
}

func (h *hetzner) Set(ctx context.Context, name, typ string, values []string, ttl int) error {
	values = hostValues(typ, values, true)
	if len(values) == 0 {
		return h.Delete(ctx, name, typ)
	}
	cur, err := h.Get(ctx, name, typ)
	if err != nil {
		return err
	}
	path := h.zonePath() + "/rrsets"
	if cur == nil {
		return h.do(ctx, http.MethodPost, path, map[string]any{"name": relName(name), "type": typ, "ttl": ttl,
			"records": hzRecords(typ, values)}, nil)
	}
	return h.do(ctx, http.MethodPost, path+"/"+url.PathEscape(relName(name))+"/"+typ+"/actions/set_records",
		map[string]any{"records": hzRecords(typ, values)}, nil)
}

func (h *hetzner) Delete(ctx context.Context, name, typ string) error {
	err := h.do(ctx, http.MethodDelete, h.zonePath()+"/rrsets/"+url.PathEscape(relName(name))+"/"+typ, nil, nil)
	if IsNotFound(err) {
		return nil
	}
	return err
}

// Add uses the action of the API: it creates the RRset when there is none
// and leaves the other records alone. An existing RRset keeps its TTL (a
// different one is refused).
func (h *hetzner) Add(ctx context.Context, name, typ, value string, ttl int) error {
	cur, err := h.Get(ctx, name, typ)
	if err != nil {
		return err
	}
	if slices.Contains(cur, readHost(typ, value)) {
		return nil
	}
	in := map[string]any{"records": hzRecords(typ, hostValues(typ, []string{value}, true))}
	if len(cur) == 0 {
		in["ttl"] = ttl
	}
	return h.do(ctx, http.MethodPost, h.rrsetPath(name, typ)+"/actions/add_records", in, nil)
}

// Remove leaves the other records alone; the API deletes an empty RRset.
func (h *hetzner) Remove(ctx context.Context, name, typ, value string) error {
	cur, err := h.Get(ctx, name, typ)
	if err != nil || !slices.Contains(cur, readHost(typ, value)) {
		return err
	}
	err = h.do(ctx, http.MethodPost, h.rrsetPath(name, typ)+"/actions/remove_records",
		map[string]any{"records": hzRecords(typ, hostValues(typ, []string{value}, true))}, nil)
	if IsNotFound(err) {
		return nil
	}
	return err
}

func (h *hetzner) rrsetPath(name, typ string) string {
	return h.zonePath() + "/rrsets/" + url.PathEscape(relName(name)) + "/" + typ
}

// ---- IONOS (Hosting DNS API) ----

type ionos struct {
	base
	once   sync.Once
	zoneID string
	err    error
}

type ionosRecord struct {
	ID       string `json:"id,omitempty"`
	Name     string `json:"name"`
	Type     string `json:"type"`
	Content  string `json:"content"`
	TTL      int    `json:"ttl"`
	Prio     int    `json:"prio"`
	Disabled bool   `json:"disabled"`
}

func (i *ionos) id(ctx context.Context) (string, error) {
	i.once.Do(func() {
		var zones []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		}
		if i.err = i.do(ctx, http.MethodGet, "/zones", nil, &zones); i.err != nil {
			return
		}
		for _, z := range zones {
			if strings.EqualFold(z.Name, i.zone) {
				i.zoneID = z.ID
				return
			}
		}
		i.err = zoneError("die Zone %s ist mit diesem Schlüssel nicht sichtbar", i.zone)
	})
	return i.zoneID, i.err
}

func (i *ionos) Verify(ctx context.Context) (string, error) {
	if _, err := i.id(ctx); err != nil {
		return "", err
	}
	return "Zugriff auf Zone " + i.zone, nil
}

func (i *ionos) list(ctx context.Context, name, typ string) (string, []ionosRecord, error) {
	id, err := i.id(ctx)
	if err != nil {
		return "", nil, err
	}
	var out struct {
		Records []ionosRecord `json:"records"`
	}
	q := url.Values{"recordName": {FQDN(name, i.zone)}, "recordType": {typ}}
	err = i.do(ctx, http.MethodGet, "/zones/"+url.PathEscape(id)+"?"+q.Encode(), nil, &out)
	var recs []ionosRecord
	for _, r := range out.Records {
		if strings.EqualFold(r.Name, FQDN(name, i.zone)) && r.Type == typ {
			recs = append(recs, r)
		}
	}
	return id, recs, err
}

func (i *ionos) Get(ctx context.Context, name, typ string) ([]string, error) {
	_, recs, err := i.list(ctx, name, typ)
	var vals []string
	for _, r := range recs {
		vals = append(vals, readHost(typ, unquoteTXT(typ, r.Content)))
	}
	return sorted(vals), err
}

func (i *ionos) Set(ctx context.Context, name, typ string, values []string, ttl int) error {
	values = hostValues(typ, values, false)
	id, recs, err := i.list(ctx, name, typ)
	if err != nil {
		return err
	}
	have := map[string]bool{}
	for _, r := range recs {
		v := readHost(typ, unquoteTXT(typ, r.Content))
		if !slices.Contains(values, v) {
			if err := i.do(ctx, http.MethodDelete, "/zones/"+url.PathEscape(id)+"/records/"+url.PathEscape(r.ID), nil, nil); err != nil {
				return err
			}
			continue
		}
		have[v] = true
	}
	var add []ionosRecord
	for _, v := range values {
		if !have[v] {
			add = append(add, ionosRecord{Name: FQDN(name, i.zone), Type: typ, Content: v, TTL: ttl})
		}
	}
	if len(add) == 0 {
		return nil
	}
	return i.do(ctx, http.MethodPost, "/zones/"+url.PathEscape(id)+"/records", add, nil)
}

func (i *ionos) Delete(ctx context.Context, name, typ string) error {
	return i.Set(ctx, name, typ, nil, 0)
}

func (i *ionos) Add(ctx context.Context, name, typ, value string, ttl int) error {
	value = readHost(typ, value)
	id, recs, err := i.list(ctx, name, typ)
	if err != nil {
		return err
	}
	for _, r := range recs {
		if readHost(typ, unquoteTXT(typ, r.Content)) == value {
			return nil
		}
	}
	return i.do(ctx, http.MethodPost, "/zones/"+url.PathEscape(id)+"/records",
		[]ionosRecord{{Name: FQDN(name, i.zone), Type: typ, Content: value, TTL: ttl}}, nil)
}

func (i *ionos) Remove(ctx context.Context, name, typ, value string) error {
	id, recs, err := i.list(ctx, name, typ)
	if err != nil {
		return err
	}
	for _, r := range recs {
		if readHost(typ, unquoteTXT(typ, r.Content)) != readHost(typ, value) {
			continue
		}
		err := i.do(ctx, http.MethodDelete, "/zones/"+url.PathEscape(id)+"/records/"+url.PathEscape(r.ID), nil, nil)
		if err != nil && !IsNotFound(err) {
			return err
		}
	}
	return nil
}

// ---- deSEC ----

type desec struct{ base }

func desecSub(name string) string {
	if name == "" || name == "@" {
		return ""
	}
	return name
}

func (d *desec) Verify(ctx context.Context) (string, error) {
	var out struct {
		Name string `json:"name"`
	}
	if err := d.do(ctx, http.MethodGet, "/domains/"+url.PathEscape(d.zone)+"/", nil, &out); err != nil {
		if IsNotFound(err) {
			return "", zoneError("die Domain %s ist mit diesem Token nicht sichtbar", d.zone)
		}
		return "", err
	}
	return "Zugriff auf Domain " + d.zone, nil
}

func (d *desec) Get(ctx context.Context, name, typ string) ([]string, error) {
	var out struct {
		Records []string `json:"records"`
	}
	sub := desecSub(name)
	if sub == "" {
		sub = "@"
	}
	err := d.do(ctx, http.MethodGet, "/domains/"+url.PathEscape(d.zone)+"/rrsets/"+url.PathEscape(sub)+"/"+typ+"/", nil, &out)
	if IsNotFound(err) {
		return nil, nil
	}
	var vals []string
	for _, r := range out.Records {
		vals = append(vals, readHost(typ, unquoteTXT(typ, r)))
	}
	return sorted(vals), err
}

func (d *desec) Set(ctx context.Context, name, typ string, values []string, ttl int) error {
	values = hostValues(typ, values, true)
	recs := []string{}
	for _, v := range values {
		recs = append(recs, quoteTXT(typ, v))
	}
	// deSEC does not accept TTLs below 3600 on most accounts.
	body := []map[string]any{{"subname": desecSub(name), "type": typ, "ttl": max(ttl, 3600), "records": recs}}
	return d.do(ctx, http.MethodPatch, "/domains/"+url.PathEscape(d.zone)+"/rrsets/", body, nil)
}

func (d *desec) Delete(ctx context.Context, name, typ string) error {
	return d.Set(ctx, name, typ, nil, 3600)
}

// desecLocks serializes read-modify-write per domain: deSEC only replaces
// whole RRsets, so two challenges at once would lose one of them.
var desecLocks sync.Map // domain -> *sync.Mutex

// change rewrites the records of name/type as they are stored (quoting and
// long TXT values of others untouched); f returns the new list.
func (d *desec) change(ctx context.Context, name, typ string, ttl int, f func([]string) []string) error {
	l, _ := desecLocks.LoadOrStore(d.zone, &sync.Mutex{})
	mu := l.(*sync.Mutex)
	mu.Lock()
	defer mu.Unlock()
	var cur struct {
		TTL     int      `json:"ttl"`
		Records []string `json:"records"`
	}
	sub := relName(desecSub(name))
	err := d.do(ctx, http.MethodGet, "/domains/"+url.PathEscape(d.zone)+"/rrsets/"+url.PathEscape(sub)+"/"+typ+"/", nil, &cur)
	if err != nil && !IsNotFound(err) {
		return err
	}
	next := f(slices.Clone(cur.Records))
	if slices.Equal(next, cur.Records) {
		return nil
	}
	if next == nil {
		next = []string{}
	}
	if cur.TTL > 0 {
		ttl = cur.TTL
	} else {
		ttl = max(ttl, 3600)
	}
	body := []map[string]any{{"subname": desecSub(name), "type": typ, "ttl": ttl, "records": next}}
	return d.do(ctx, http.MethodPatch, "/domains/"+url.PathEscape(d.zone)+"/rrsets/", body, nil)
}

func (d *desec) Add(ctx context.Context, name, typ, value string, ttl int) error {
	return d.change(ctx, name, typ, ttl, func(recs []string) []string {
		for _, r := range recs {
			if readHost(typ, unquoteTXT(typ, r)) == readHost(typ, value) {
				return recs
			}
		}
		return append(recs, quoteTXT(typ, hostValues(typ, []string{value}, true)[0]))
	})
}

func (d *desec) Remove(ctx context.Context, name, typ, value string) error {
	return d.change(ctx, name, typ, 0, func(recs []string) []string {
		return slices.DeleteFunc(recs, func(r string) bool { return readHost(typ, unquoteTXT(typ, r)) == readHost(typ, value) })
	})
}

// ---- INWX (JSON-RPC, user and password; accounts with 2FA need an API user without it) ----

type inwx struct {
	base
	user, pass string
	mu         sync.Mutex
	cookie     string
}

type inwxRecord struct {
	ID      int    `json:"id"`
	Name    string `json:"name"`
	Type    string `json:"type"`
	Content string `json:"content"`
	TTL     int    `json:"ttl"`
}

func (n *inwx) call(ctx context.Context, method string, params map[string]any, out any) error {
	type resp struct {
		Code    int    `json:"code"`
		Msg     string `json:"msg"`
		ResData any    `json:"resData"`
	}
	r := resp{ResData: out}
	b := n.base
	b.header = map[string]string{}
	if n.cookie != "" {
		b.header["Cookie"] = n.cookie
	}
	req := map[string]any{"method": method, "params": params}
	if err := b.doCookie(ctx, req, &r, &n.cookie); err != nil {
		return err
	}
	if r.Code < 1000 || r.Code >= 2000 {
		if r.Code == 2200 || r.Code == 2201 {
			// 2200: login refused, 2201: the user may not do this.
			status := http.StatusUnauthorized
			if r.Code == 2201 {
				status = http.StatusForbidden
			}
			return &APIError{Status: status, Message: r.Msg}
		}
		return fmt.Errorf("INWX: %s (%d)", r.Msg, r.Code)
	}
	return nil
}

func (n *inwx) login(ctx context.Context) error {
	if n.cookie != "" {
		return nil
	}
	var res struct {
		TFA string `json:"tfa"`
	}
	if err := n.call(ctx, "account.login", map[string]any{"user": n.user, "pass": n.pass}, &res); err != nil {
		return err
	}
	if res.TFA != "" && res.TFA != "0" {
		n.cookie = ""
		return errors.New("INWX: das Konto verlangt einen zweiten Faktor, lege einen API-Benutzer ohne 2FA an")
	}
	return nil
}

func (n *inwx) records(ctx context.Context, name, typ string) ([]inwxRecord, error) {
	var res struct {
		Record []inwxRecord `json:"record"`
	}
	params := map[string]any{"domain": n.zone, "name": FQDN(name, n.zone)}
	if typ != "" {
		params["type"] = typ
	}
	if err := n.call(ctx, "nameserver.info", params, &res); err != nil {
		return nil, err
	}
	return res.Record, nil
}

func (n *inwx) Verify(ctx context.Context) (string, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if err := n.login(ctx); err != nil {
		return "", err
	}
	var res struct {
		Record []inwxRecord `json:"record"`
	}
	if err := n.call(ctx, "nameserver.info", map[string]any{"domain": n.zone, "type": "SOA"}, &res); err != nil {
		var ae *APIError
		if errors.As(err, &ae) {
			return "", err
		}
		return "", zoneError("die Zone %s wurde in diesem Konto nicht gefunden: %s", n.zone, err)
	}
	return "Zugriff auf Zone " + n.zone, nil
}

func (n *inwx) Get(ctx context.Context, name, typ string) ([]string, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if err := n.login(ctx); err != nil {
		return nil, err
	}
	recs, err := n.records(ctx, name, typ)
	var vals []string
	for _, r := range recs {
		vals = append(vals, readHost(typ, unquoteTXT(typ, r.Content)))
	}
	return sorted(vals), err
}

func (n *inwx) Set(ctx context.Context, name, typ string, values []string, ttl int) error {
	values = hostValues(typ, values, false)
	n.mu.Lock()
	defer n.mu.Unlock()
	if err := n.login(ctx); err != nil {
		return err
	}
	recs, err := n.records(ctx, name, typ)
	if err != nil {
		return err
	}
	have := map[string]bool{}
	for _, r := range recs {
		v := readHost(typ, unquoteTXT(typ, r.Content))
		if !slices.Contains(values, v) {
			if err := n.call(ctx, "nameserver.deleteRecord", map[string]any{"id": r.ID}, nil); err != nil {
				return err
			}
			continue
		}
		have[v] = true
	}
	for _, v := range values {
		if have[v] {
			continue
		}
		if err := n.create(ctx, name, typ, v, ttl); err != nil {
			return err
		}
	}
	return nil
}

func (n *inwx) create(ctx context.Context, name, typ, v string, ttl int) error {
	return n.call(ctx, "nameserver.createRecord", map[string]any{"domain": n.zone, "type": typ,
		"name": FQDN(name, n.zone), "content": v, "ttl": max(ttl, 300)}, nil)
}

func (n *inwx) Add(ctx context.Context, name, typ, value string, ttl int) error {
	value = readHost(typ, value)
	n.mu.Lock()
	defer n.mu.Unlock()
	if err := n.login(ctx); err != nil {
		return err
	}
	recs, err := n.records(ctx, name, typ)
	if err != nil {
		return err
	}
	for _, r := range recs {
		if readHost(typ, unquoteTXT(typ, r.Content)) == value {
			return nil
		}
	}
	return n.create(ctx, name, typ, value, ttl)
}

func (n *inwx) Remove(ctx context.Context, name, typ, value string) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	if err := n.login(ctx); err != nil {
		return err
	}
	recs, err := n.records(ctx, name, typ)
	if err != nil {
		return err
	}
	for _, r := range recs {
		if readHost(typ, unquoteTXT(typ, r.Content)) != readHost(typ, value) {
			continue
		}
		if err := n.call(ctx, "nameserver.deleteRecord", map[string]any{"id": r.ID}, nil); err != nil {
			return err
		}
	}
	return nil
}

func (n *inwx) Delete(ctx context.Context, name, typ string) error {
	return n.Set(ctx, name, typ, nil, 0)
}
