package assistant

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// DefaultBaseURL is the Anthropic API.
const DefaultBaseURL = "https://api.anthropic.com"

// apiVersion is sent as anthropic-version.
const apiVersion = "2023-06-01"

// Client talks to an Anthropic-compatible Messages API (POST /v1/messages).
// It is a plain HTTP client so that every connection goes through the
// caller's HTTP client (the server passes one guarded by netguard).
type Client struct {
	BaseURL   string
	APIKey    string
	Model     string
	MaxTokens int
	HTTP      *http.Client
}

// Message is one turn of the conversation. Content is the JSON array of
// content blocks, kept verbatim so that blocks this package does not
// interpret (e.g. thinking) are sent back unchanged.
type Message struct {
	Role    string          `json:"role"`
	Content json.RawMessage `json:"content"`
}

// Tool describes a tool the model may call.
type Tool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"input_schema"`
}

// Block is the part of a content block this package reads.
type Block struct {
	Type      string          `json:"type"`
	Text      string          `json:"text,omitempty"`
	ID        string          `json:"id,omitempty"`
	Name      string          `json:"name,omitempty"`
	Input     json.RawMessage `json:"input,omitempty"`
	ToolUseID string          `json:"tool_use_id,omitempty"`
	Content   json.RawMessage `json:"content,omitempty"`
	IsError   bool            `json:"is_error,omitempty"`
}

// Response is the answer of the model.
type Response struct {
	Content    json.RawMessage
	Blocks     []Block
	StopReason string
	Model      string
	// Usage counts the tokens of this request (from the provider's answer).
	Usage Usage
}

// Usage is the token count of one request.
type Usage struct {
	InputTokens  int `json:"input_tokens"`
	OutputTokens int `json:"output_tokens"`
}

// APIError is an error answer of the provider.
type APIError struct {
	Status  int
	Type    string
	Message string
}

func (e *APIError) Error() string {
	if e.Message == "" {
		return fmt.Sprintf("Modellanbieter antwortet mit HTTP %d", e.Status)
	}
	return fmt.Sprintf("Modellanbieter antwortet mit HTTP %d: %s", e.Status, e.Message)
}

// maxResponse bounds the size of a provider answer.
const maxResponse = 4 << 20

// Create sends one request to the Messages API.
func (c *Client) Create(ctx context.Context, system string, messages []Message, tools []Tool) (Response, error) {
	if c.HTTP == nil {
		return Response{}, errors.New("no HTTP client")
	}
	model := c.Model
	if model == "" {
		return Response{}, errors.New("no model configured")
	}
	maxTokens := c.MaxTokens
	if maxTokens <= 0 {
		maxTokens = 16000
	}
	body := map[string]any{"model": model, "max_tokens": maxTokens, "messages": messages}
	if system != "" {
		body["system"] = system
	}
	if len(tools) > 0 {
		body["tools"] = tools
	}
	b, err := json.Marshal(body)
	if err != nil {
		return Response{}, err
	}
	base := strings.TrimRight(c.BaseURL, "/")
	if base == "" {
		base = DefaultBaseURL
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/v1/messages", bytes.NewReader(b))
	if err != nil {
		return Response{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("anthropic-version", apiVersion)
	req.Header.Set("x-api-key", c.APIKey)
	req.Header.Set("User-Agent", "con10er")
	start := time.Now()
	res, err := c.HTTP.Do(req)
	if err != nil {
		return Response{}, fmt.Errorf("modellanbieter nicht erreichbar: %w", err)
	}
	defer func() { _ = res.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(res.Body, maxResponse))
	if err != nil {
		return Response{}, err
	}
	if res.StatusCode != http.StatusOK {
		var e struct {
			Error struct {
				Type    string `json:"type"`
				Message string `json:"message"`
			} `json:"error"`
		}
		_ = json.Unmarshal(data, &e)
		return Response{}, &APIError{Status: res.StatusCode, Type: e.Error.Type, Message: truncate(e.Error.Message, 300)}
	}
	var out struct {
		Content    json.RawMessage `json:"content"`
		StopReason string          `json:"stop_reason"`
		Model      string          `json:"model"`
		Usage      Usage           `json:"usage"`
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return Response{}, fmt.Errorf("antwort des Modellanbieters unlesbar (nach %s): %w", time.Since(start).Round(time.Millisecond), err)
	}
	r := Response{Content: out.Content, StopReason: out.StopReason, Model: out.Model, Usage: out.Usage}
	if len(r.Content) == 0 || string(r.Content) == "null" {
		r.Content = json.RawMessage("[]")
	}
	if err := json.Unmarshal(r.Content, &r.Blocks); err != nil {
		return Response{}, fmt.Errorf("antwort des Modellanbieters unlesbar: %w", err)
	}
	return r, nil
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

// TextBlock returns a JSON content array with one text block.
func TextBlock(text string) json.RawMessage {
	b, _ := json.Marshal([]map[string]any{{"type": "text", "text": text}})
	return b
}

// ToolResult is the answer to one tool_use block.
type ToolResult struct {
	ToolUseID string
	Content   string
	IsError   bool
}

// ToolResults returns a JSON content array of tool_result blocks.
func ToolResults(results []ToolResult) json.RawMessage {
	list := make([]map[string]any, 0, len(results))
	for _, r := range results {
		blk := map[string]any{"type": "tool_result", "tool_use_id": r.ToolUseID, "content": r.Content}
		if r.IsError {
			blk["is_error"] = true
		}
		list = append(list, blk)
	}
	b, _ := json.Marshal(list)
	return b
}
