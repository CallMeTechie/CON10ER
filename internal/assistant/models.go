package assistant

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
)

// Model is one model offered by the provider.
type Model struct {
	ID          string
	DisplayName string
	CreatedAt   *time.Time
}

// maxModelPages bounds the pagination of GET /v1/models.
const maxModelPages = 20

// ListModels asks the provider which models it offers: GET {base}/v1/models.
// The answer may follow the Anthropic Models API ({data:[{id,
// display_name, created_at}], has_more, last_id}, paginated with after_id)
// or the OpenAI-compatible list ({data:[{id, created}]}) that many gateways
// and local endpoints serve. Both authentication headers are sent, so
// either kind of endpoint accepts the key. The list is sorted newest first.
func (c *Client) ListModels(ctx context.Context) ([]Model, error) {
	base := strings.TrimRight(c.BaseURL, "/")
	if base == "" {
		base = DefaultBaseURL
	}
	var out []Model
	seen := map[string]bool{}
	after := ""
	for page := 0; page < maxModelPages; page++ {
		q := url.Values{"limit": {"1000"}}
		if after != "" {
			q.Set("after_id", after)
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/v1/models?"+q.Encode(), nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Accept", "application/json")
		req.Header.Set("anthropic-version", apiVersion)
		req.Header.Set("User-Agent", "con10er")
		if c.APIKey != "" {
			req.Header.Set("x-api-key", c.APIKey)
			req.Header.Set("Authorization", "Bearer "+c.APIKey)
		}
		res, err := c.HTTP.Do(req)
		if err != nil {
			return nil, fmt.Errorf("modellanbieter nicht erreichbar: %w", err)
		}
		data, err := io.ReadAll(io.LimitReader(res.Body, maxResponse))
		_ = res.Body.Close()
		if err != nil {
			return nil, err
		}
		if res.StatusCode != http.StatusOK {
			var e struct {
				Error json.RawMessage `json:"error"`
			}
			_ = json.Unmarshal(data, &e)
			return nil, &APIError{Status: res.StatusCode, Message: truncate(errorText(e.Error), 300)}
		}
		var body struct {
			Data []struct {
				ID          string          `json:"id"`
				DisplayName string          `json:"display_name"`
				CreatedAt   string          `json:"created_at"`
				Created     json.RawMessage `json:"created"`
			} `json:"data"`
			HasMore bool   `json:"has_more"`
			LastID  string `json:"last_id"`
		}
		if err := json.Unmarshal(data, &body); err != nil {
			return nil, fmt.Errorf("modellliste des Anbieters unlesbar: %w", err)
		}
		for _, d := range body.Data {
			id := strings.TrimSpace(d.ID)
			if id == "" || len(id) > 200 || seen[id] {
				continue
			}
			seen[id] = true
			m := Model{ID: id, DisplayName: strings.TrimSpace(d.DisplayName)}
			if t, err := time.Parse(time.RFC3339, d.CreatedAt); err == nil {
				t = t.UTC()
				m.CreatedAt = &t
			} else if n, err := json.Number(strings.Trim(string(d.Created), `"`)).Int64(); err == nil && n > 0 {
				t := time.Unix(n, 0).UTC()
				m.CreatedAt = &t
			}
			out = append(out, m)
		}
		if !body.HasMore || body.LastID == "" || body.LastID == after {
			break
		}
		after = body.LastID
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i].CreatedAt, out[j].CreatedAt
		switch {
		case a != nil && b != nil && !a.Equal(*b):
			return a.After(*b)
		case (a == nil) != (b == nil):
			return a != nil
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

// errorText reads the message of an Anthropic ({"type","message"}) or
// OpenAI-style error object, or a plain string.
func errorText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var o struct {
		Message string `json:"message"`
	}
	_ = json.Unmarshal(raw, &o)
	return o.Message
}
