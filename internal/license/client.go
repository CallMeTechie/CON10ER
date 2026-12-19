package license

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// ErrInvalid is the answer 403 license_invalid: unknown key, wrong
// product, blocked, expired or no free activation (ACTIV.8 does not say
// which on purpose).
type ErrInvalid struct{ Message string }

func (e *ErrInvalid) Error() string {
	if e.Message == "" {
		return "license_invalid"
	}
	return "license_invalid: " + e.Message
}

// ErrUnavailable is everything that does not decide about the licence:
// network errors, 429, 5xx, 503 unavailable, unexpected answers. The stored
// token keeps working.
type ErrUnavailable struct {
	Status     int
	RetryAfter time.Duration
	Err        error
}

func (e *ErrUnavailable) Error() string {
	switch {
	case e.Err != nil:
		return e.Err.Error()
	case e.Status == http.StatusTooManyRequests:
		return "ACTIV.8: zu viele Anfragen (429)"
	default:
		return fmt.Sprintf("ACTIV.8 antwortet mit HTTP %d", e.Status)
	}
}

func (e *ErrUnavailable) Unwrap() error { return e.Err }

// Info is the unsigned description next to the token; it is shown,
// never used to grant anything.
type Info struct {
	Product          string  `json:"product"`
	Plan             string  `json:"plan"`
	PlanType         string  `json:"plan_type"`
	Edition          *string `json:"edition"`
	Offline          bool    `json:"offline"`
	ExpiresAt        *string `json:"expires_at"`
	UpdatesUntil     *string `json:"updates_until"`
	MajorVersion     *int    `json:"major_version"`
	MaxActivations   *int    `json:"max_activations"`
	ActiveActivation *int    `json:"active_activations"`
}

// ValidateResult is the answer 200 of a validation.
type ValidateResult struct {
	Valid      bool           `json:"valid"`
	License    Info           `json:"license"`
	Token      string         `json:"token"`
	Plugins    []PluginResult `json:"plugins"`
	ServerTime string         `json:"server_time"`
}

// PluginResult is one entry of plugins[] in a validation: an add-on of the
// product, granted by the plan (source plan), by a lifetime licence
// (lifetime) or by an own key sent in plugin_keys (license). Only its
// verified token counts; the other fields are shown.
type PluginResult struct {
	Slug         string  `json:"slug"`
	Name         string  `json:"name"`
	Source       string  `json:"source"`
	KeyMasked    string  `json:"key_masked"`
	Valid        bool    `json:"valid"`
	Error        string  `json:"error"`
	ExpiresAt    *string `json:"expires_at"`
	UpdatesUntil *string `json:"updates_until"`
	Token        string  `json:"token"`
}

// Client talks to the public licence endpoints of ACTIV.8 (no secrets).
type Client struct {
	BaseURL string
	HTTP    *http.Client
}

func (c *Client) client() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return &http.Client{Timeout: 20 * time.Second}
}

// answer is a response read to the end.
type answer struct {
	status int
	header http.Header
	body   []byte
}

func (c *Client) post(ctx context.Context, path string, body any) (*answer, error) {
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(c.BaseURL, "/")+path, bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	resp, err := c.client().Do(req)
	if err != nil {
		return nil, &ErrUnavailable{Err: fmt.Errorf("ACTIV.8 nicht erreichbar: %w", err)}
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, &ErrUnavailable{Err: fmt.Errorf("ACTIV.8: Antwort abgebrochen: %w", err)}
	}
	return &answer{status: resp.StatusCode, header: resp.Header, body: data}, nil
}

func retryAfter(a *answer) time.Duration {
	if s := a.header.Get("Retry-After"); s != "" {
		if n, err := strconv.Atoi(s); err == nil && n > 0 {
			return time.Duration(n) * time.Second
		}
	}
	return 0
}

// Validate checks a key for this installation (POST /api/v2/licenses/validate).
// pluginKeys are the keys of add-ons bought separately (plugin_keys).
func (c *Client) Validate(ctx context.Context, key, fingerprint, device string, pluginKeys []string) (*ValidateResult, error) {
	body := map[string]any{"license_key": key, "hardware_fingerprint": fingerprint, "product_slug": ProductSlug}
	if device != "" {
		body["device_name"] = device
	}
	if len(pluginKeys) > 0 {
		body["plugin_keys"] = pluginKeys
	}
	resp, err := c.post(ctx, "/api/v2/licenses/validate", body)
	if err != nil {
		return nil, err
	}
	data := resp.body
	switch resp.status {
	case http.StatusOK:
		var out ValidateResult
		if err := json.Unmarshal(data, &out); err != nil || out.Token == "" {
			return nil, &ErrUnavailable{Status: resp.status, Err: errors.New("ACTIV.8: Antwort ohne Token")}
		}
		return &out, nil
	case http.StatusForbidden:
		var e struct {
			Error   string `json:"error"`
			Message string `json:"message"`
		}
		_ = json.Unmarshal(data, &e)
		if e.Error == "license_invalid" {
			return nil, &ErrInvalid{Message: e.Message}
		}
		return nil, &ErrUnavailable{Status: resp.status}
	case http.StatusUnprocessableEntity:
		return nil, &ErrUnavailable{Status: resp.status, Err: fmt.Errorf("ACTIV.8 lehnt die Anfrage ab (422): %s", truncate(string(data), 300))}
	default:
		return nil, &ErrUnavailable{Status: resp.status, RetryAfter: retryAfter(resp)}
	}
}

// Deactivate releases this installation (POST /api/v2/licenses/deactivate).
// A 404 (no activation here) counts as done.
func (c *Client) Deactivate(ctx context.Context, key, fingerprint string) error {
	resp, err := c.post(ctx, "/api/v2/licenses/deactivate", map[string]any{"license_key": key, "hardware_fingerprint": fingerprint})
	if err != nil {
		return err
	}
	if resp.status == http.StatusOK || resp.status == http.StatusNotFound {
		return nil
	}
	return &ErrUnavailable{Status: resp.status, RetryAfter: retryAfter(resp)}
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}
