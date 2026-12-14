package cftunnel

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strings"
	"time"
)

// BaseURL is the Cloudflare API.
const BaseURL = "https://api.cloudflare.com/client/v4"

// API talks to the Cloudflare API with an API token. The token needs the
// permissions Account · Cloudflare Tunnel · Edit and Zone · DNS · Edit
// (Zone · Zone · Read to find the zones).
type API struct {
	Token   string
	BaseURL string
	HTTP    *http.Client
}

// APIError is an error answer of the Cloudflare API.
type APIError struct {
	Status   int
	Code     int
	Messages []string
}

func (e *APIError) Error() string {
	msg := strings.Join(e.Messages, "; ")
	if msg == "" {
		msg = http.StatusText(e.Status)
	}
	switch e.Status {
	case http.StatusUnauthorized:
		return "Cloudflare lehnt das API-Token ab (ungültig oder abgelaufen): " + msg
	case http.StatusForbidden:
		return "Dem API-Token fehlt eine Berechtigung (Cloudflare Tunnel: Bearbeiten, DNS: Bearbeiten): " + msg
	}
	return fmt.Sprintf("Cloudflare-API (%d): %s", e.Status, msg)
}

type envelope struct {
	Success bool `json:"success"`
	Errors  []struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"errors"`
	Result json.RawMessage `json:"result"`
}

func (a API) do(ctx context.Context, method, path string, body, out any) error {
	base := a.BaseURL
	if base == "" {
		base = BaseURL
	}
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, base+path, rd)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+a.Token)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	hc := a.HTTP
	if hc == nil {
		hc = &http.Client{Timeout: 30 * time.Second}
	}
	res, err := hc.Do(req)
	if err != nil {
		return fmt.Errorf("Cloudflare-API nicht erreichbar: %w", err)
	}
	defer func() { _ = res.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(res.Body, 8<<20))
	if err != nil {
		return err
	}
	var env envelope
	if err := json.Unmarshal(data, &env); err != nil {
		return &APIError{Status: res.StatusCode, Messages: []string{"unerwartete Antwort"}}
	}
	if res.StatusCode >= 300 || !env.Success {
		e := &APIError{Status: res.StatusCode}
		for _, x := range env.Errors {
			if e.Code == 0 {
				e.Code = x.Code
			}
			e.Messages = append(e.Messages, x.Message)
		}
		return e
	}
	if out != nil && len(env.Result) > 0 {
		return json.Unmarshal(env.Result, out)
	}
	return nil
}

// Account is a Cloudflare account.
type Account struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Accounts lists the accounts the token can see.
func (a API) Accounts(ctx context.Context) ([]Account, error) {
	var out []Account
	err := a.do(ctx, http.MethodGet, "/accounts?per_page=50", nil, &out)
	return out, err
}

// RemoteTunnel is a tunnel as the API returns it.
type RemoteTunnel struct {
	ID        string     `json:"id"`
	Name      string     `json:"name"`
	DeletedAt *time.Time `json:"deleted_at"`
	Status    string     `json:"status"`
}

func tunnelPath(account string, rest ...string) string {
	p := "/accounts/" + url.PathEscape(account) + "/cfd_tunnel"
	for _, r := range rest {
		p += "/" + url.PathEscape(r)
	}
	return p
}

// GetTunnel returns a tunnel; ok is false when it does not exist or was deleted.
func (a API) GetTunnel(ctx context.Context, account, id string) (RemoteTunnel, bool, error) {
	var t RemoteTunnel
	err := a.do(ctx, http.MethodGet, tunnelPath(account, id), nil, &t)
	var ae *APIError
	if errors.As(err, &ae) && ae.Status == http.StatusNotFound {
		return t, false, nil
	}
	if err != nil {
		return t, false, err
	}
	return t, t.DeletedAt == nil, nil
}

// FindTunnel looks a tunnel up by name.
func (a API) FindTunnel(ctx context.Context, account, name string) (RemoteTunnel, bool, error) {
	var list []RemoteTunnel
	if err := a.do(ctx, http.MethodGet, tunnelPath(account)+"?is_deleted=false&name="+url.QueryEscape(name), nil, &list); err != nil {
		return RemoteTunnel{}, false, err
	}
	for _, t := range list {
		if t.Name == name && t.DeletedAt == nil {
			return t, true, nil
		}
	}
	return RemoteTunnel{}, false, nil
}

// CreateTunnel creates a tunnel whose configuration is managed remotely
// (by the API, visible in the dashboard).
func (a API) CreateTunnel(ctx context.Context, account, name string) (RemoteTunnel, error) {
	var t RemoteTunnel
	err := a.do(ctx, http.MethodPost, tunnelPath(account), map[string]any{"name": name, "config_src": "cloudflare"}, &t)
	return t, err
}

// TunnelToken returns the token cloudflared runs the tunnel with.
func (a API) TunnelToken(ctx context.Context, account, id string) (string, error) {
	var tok string
	err := a.do(ctx, http.MethodGet, tunnelPath(account, id, "token"), nil, &tok)
	return tok, err
}

// PutIngress sets the public hostnames of a tunnel: each to service, the
// rest answers 404.
func (a API) PutIngress(ctx context.Context, account, id string, hostnames []string, service string) error {
	ingress := make([]map[string]any, 0, len(hostnames)+1)
	for _, h := range hostnames {
		ingress = append(ingress, map[string]any{"hostname": h, "service": service, "originRequest": map[string]any{}})
	}
	ingress = append(ingress, map[string]any{"service": "http_status:404"})
	return a.do(ctx, http.MethodPut, tunnelPath(account, id, "configurations"), map[string]any{"config": map[string]any{"ingress": ingress}}, nil)
}

// DeleteTunnel removes a tunnel (its connections first).
func (a API) DeleteTunnel(ctx context.Context, account, id string) error {
	_ = a.do(ctx, http.MethodDelete, tunnelPath(account, id, "connections"), nil, nil)
	err := a.do(ctx, http.MethodDelete, tunnelPath(account, id), nil, nil)
	var ae *APIError
	if errors.As(err, &ae) && ae.Status == http.StatusNotFound {
		return nil
	}
	return err
}

// Zone is a DNS zone in Cloudflare.
type Zone struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// ZoneFor finds the zone of a hostname (longest matching zone name).
func (a API) ZoneFor(ctx context.Context, host string) (Zone, bool, error) {
	labels := strings.Split(host, ".")
	for i := 0; i < len(labels)-1; i++ {
		name := strings.Join(labels[i:], ".")
		var zones []Zone
		if err := a.do(ctx, http.MethodGet, "/zones?name="+url.QueryEscape(name), nil, &zones); err != nil {
			return Zone{}, false, err
		}
		for _, z := range zones {
			if z.Name == name {
				return z, true, nil
			}
		}
	}
	return Zone{}, false, nil
}

// Record is a DNS record.
type Record struct {
	ID      string `json:"id"`
	Type    string `json:"type"`
	Name    string `json:"name"`
	Content string `json:"content"`
	Proxied bool   `json:"proxied"`
}

// Records lists the records of a name.
func (a API) Records(ctx context.Context, zoneID, name string) ([]Record, error) {
	var out []Record
	err := a.do(ctx, http.MethodGet, "/zones/"+url.PathEscape(zoneID)+"/dns_records?name="+url.QueryEscape(name), nil, &out)
	return out, err
}

// CreateCNAME adds a proxied CNAME.
func (a API) CreateCNAME(ctx context.Context, zoneID, name, target string) (Record, error) {
	var r Record
	err := a.do(ctx, http.MethodPost, "/zones/"+url.PathEscape(zoneID)+"/dns_records", map[string]any{"type": "CNAME", "name": name,
		"content": target, "proxied": true, "ttl": 1, "comment": "CON10ER-Tunnel"}, &r)
	return r, err
}

// DeleteRecord removes a record (a missing one is fine).
func (a API) DeleteRecord(ctx context.Context, zoneID, id string) error {
	err := a.do(ctx, http.MethodDelete, "/zones/"+url.PathEscape(zoneID)+"/dns_records/"+url.PathEscape(id), nil, nil)
	var ae *APIError
	if errors.As(err, &ae) && ae.Status == http.StatusNotFound {
		return nil
	}
	return err
}

// DNSRecord is a record CON10ER created for a tunnel.
type DNSRecord struct {
	ZoneID   string `json:"zoneId"`
	RecordID string `json:"recordId"`
	Hostname string `json:"hostname"`
}

// SyncInput is what a tunnel should look like at Cloudflare.
type SyncInput struct {
	AccountID  string
	TunnelID   string
	TunnelName string
	// Hostnames are routed to Service (the proxy's tunnel entry point).
	Hostnames []string
	Service   string
	// Records were created by CON10ER before; records of hostnames no
	// longer wanted are removed.
	Records []DNSRecord
}

// SyncResult is the state after Sync.
type SyncResult struct {
	AccountID string
	TunnelID  string
	Token     string
	Created   bool
	Records   []DNSRecord
	// Problems by hostname (zone missing, foreign record).
	Problems map[string]string
}

// Sync creates the tunnel if needed, sets its public hostnames and creates
// a CNAME per hostname. It never changes records CON10ER did not create.
func (a API) Sync(ctx context.Context, in SyncInput) (SyncResult, error) {
	res := SyncResult{AccountID: in.AccountID, TunnelID: in.TunnelID, Problems: map[string]string{}}
	if res.AccountID == "" {
		accounts, err := a.Accounts(ctx)
		if err != nil {
			return res, err
		}
		switch len(accounts) {
		case 0:
			return res, errors.New("das API-Token sieht kein Cloudflare-Konto (Berechtigung Konto fehlt)")
		case 1:
			res.AccountID = accounts[0].ID
		default:
			return res, errors.New("das API-Token sieht mehrere Cloudflare-Konten: bitte die Konto-ID angeben")
		}
	}
	found := false
	if res.TunnelID != "" {
		_, ok, err := a.GetTunnel(ctx, res.AccountID, res.TunnelID)
		if err != nil {
			return res, err
		}
		found = ok
	}
	if !found {
		t, ok, err := a.FindTunnel(ctx, res.AccountID, in.TunnelName)
		if err != nil {
			return res, err
		}
		if !ok {
			if t, err = a.CreateTunnel(ctx, res.AccountID, in.TunnelName); err != nil {
				return res, err
			}
			res.Created = true
		}
		res.TunnelID = t.ID
	}
	tok, err := a.TunnelToken(ctx, res.AccountID, res.TunnelID)
	if err != nil {
		return res, err
	}
	res.Token = tok
	hosts := slices.Clone(in.Hostnames)
	sort.Strings(hosts)
	hosts = slices.Compact(hosts)
	if err := a.PutIngress(ctx, res.AccountID, res.TunnelID, hosts, in.Service); err != nil {
		return res, err
	}
	target := RouteTarget(res.TunnelID)
	zones := map[string]Zone{}
	for _, h := range hosts {
		var zone Zone
		for name, z := range zones {
			if h == name || strings.HasSuffix(h, "."+name) {
				zone = z
			}
		}
		if zone.ID == "" {
			z, ok, err := a.ZoneFor(ctx, h)
			if err != nil {
				return res, err
			}
			if !ok {
				res.Problems[h] = "Die Zone von " + h + " liegt nicht in diesem Cloudflare-Konto; den DNS-Eintrag (CNAME auf " + target +
					") setzt du selbst"
				continue
			}
			zone, zones[z.Name] = z, z
		}
		recs, err := a.Records(ctx, zone.ID, h)
		if err != nil {
			return res, err
		}
		ours := slices.IndexFunc(in.Records, func(r DNSRecord) bool { return r.Hostname == h })
		ok := false
		for _, r := range recs {
			switch {
			case r.Type == "CNAME" && strings.EqualFold(r.Content, target):
				ok = true
				if ours >= 0 && in.Records[ours].RecordID == r.ID {
					res.Records = append(res.Records, in.Records[ours])
				}
			case ours >= 0 && in.Records[ours].RecordID == r.ID:
				// Ours, but for an earlier tunnel: replace it.
				if err := a.DeleteRecord(ctx, zone.ID, r.ID); err != nil {
					res.Problems[h] = err.Error()
				}
			case r.Type == "CNAME" || r.Type == "A" || r.Type == "AAAA":
				res.Problems[h] = "Für " + h + " gibt es schon einen DNS-Eintrag (" + r.Type + " " + r.Content +
					"); CON10ER überschreibt ihn nicht. Lösche ihn bei Cloudflare, dann legt CON10ER den CNAME an."
			}
		}
		if ok || res.Problems[h] != "" {
			continue
		}
		r, err := a.CreateCNAME(ctx, zone.ID, h, target)
		if err != nil {
			res.Problems[h] = err.Error()
			continue
		}
		res.Records = append(res.Records, DNSRecord{ZoneID: zone.ID, RecordID: r.ID, Hostname: h})
	}
	for _, r := range in.Records {
		if slices.Contains(hosts, r.Hostname) {
			continue
		}
		if err := a.DeleteRecord(ctx, r.ZoneID, r.RecordID); err != nil {
			res.Records = append(res.Records, r) // try again next time
		}
	}
	return res, nil
}

// Cleanup removes the records CON10ER created and, with deleteTunnel, the
// tunnel itself. It returns the records it could not remove.
func (a API) Cleanup(ctx context.Context, account, tunnelID string, records []DNSRecord, deleteTunnel bool) ([]DNSRecord, error) {
	var left []DNSRecord
	var firstErr error
	for _, r := range records {
		if err := a.DeleteRecord(ctx, r.ZoneID, r.RecordID); err != nil {
			left = append(left, r)
			if firstErr == nil {
				firstErr = err
			}
		}
	}
	if deleteTunnel && account != "" && tunnelID != "" {
		if err := a.DeleteTunnel(ctx, account, tunnelID); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return left, firstErr
}
