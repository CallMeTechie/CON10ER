// Package mcp implements the server side of the Model Context Protocol over
// Streamable HTTP, limited to what CON10ER offers: tools. Every POST
// carries one JSON-RPC 2.0 message (or a batch) and is answered with a
// JSON body; the server never opens an event stream and keeps no session
// state, which the transport allows. Authentication, permissions and the
// tools themselves are the caller's business (Backend).
package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"slices"
	"strings"
)

// SupportedVersions are the protocol revisions this server speaks, newest
// first. All of them define initialize, ping, tools/list and tools/call the
// same way for the subset used here.
var SupportedVersions = []string{"2025-11-25", "2025-06-18", "2025-03-26"}

// LatestVersion is offered to clients asking for an unknown revision.
const LatestVersion = "2025-06-18"

// JSON-RPC error codes.
const (
	CodeParseError     = -32700
	CodeInvalidRequest = -32600
	CodeMethodNotFound = -32601
	CodeInvalidParams  = -32602
	CodeInternalError  = -32603
)

// maxBody bounds one request.
const maxBody = 1 << 20

// Annotations are hints about a tool's behaviour.
type Annotations struct {
	Title           string `json:"title,omitempty"`
	ReadOnlyHint    bool   `json:"readOnlyHint"`
	DestructiveHint bool   `json:"destructiveHint"`
	IdempotentHint  bool   `json:"idempotentHint"`
	OpenWorldHint   bool   `json:"openWorldHint"`
}

// Tool is a tool as listed by tools/list.
type Tool struct {
	Name        string         `json:"name"`
	Title       string         `json:"title,omitempty"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
	Annotations *Annotations   `json:"annotations,omitempty"`
}

// CallResult is the outcome of a tool call. IsError marks a failure the
// model should see (e.g. missing permission), as opposed to a protocol
// error.
type CallResult struct {
	Text       string
	Structured any
	IsError    bool
}

// ErrUnknownTool is returned by Backend.Call for tools it does not know.
var ErrUnknownTool = errors.New("unknown tool")

// Backend provides the tools of one authenticated client.
type Backend interface {
	Tools(ctx context.Context) []Tool
	Call(ctx context.Context, name string, args json.RawMessage) (CallResult, error)
}

// Server answers MCP requests.
type Server struct {
	Name         string
	Title        string
	Version      string
	Instructions string
}

type rpcMessage struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	// A response from the client (we never send requests) has result or error.
	Result json.RawMessage `json:"result,omitempty"`
	Error  json.RawMessage `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

// WriteError writes a JSON-RPC error without id, for failures before a
// message could be read (authentication, rate limit, switched off).
func WriteError(w http.ResponseWriter, status, code int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(rpcResponse{JSONRPC: "2.0", ID: json.RawMessage("null"), Error: &rpcError{Code: code, Message: msg}})
}

// ServeHTTP handles one HTTP request of the Streamable HTTP transport with
// the given backend.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request, b Backend) {
	switch r.Method {
	case http.MethodPost:
	case http.MethodGet, http.MethodDelete:
		// No server-initiated stream and no sessions to end.
		w.Header().Set("Allow", "POST")
		WriteError(w, http.StatusMethodNotAllowed, CodeInvalidRequest, "only POST is supported")
		return
	default:
		w.Header().Set("Allow", "POST")
		WriteError(w, http.StatusMethodNotAllowed, CodeInvalidRequest, "method not allowed")
		return
	}
	if mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mt != "application/json" {
		WriteError(w, http.StatusUnsupportedMediaType, CodeInvalidRequest, "Content-Type must be application/json")
		return
	}
	if v := r.Header.Get("MCP-Protocol-Version"); v != "" && !slices.Contains(SupportedVersions, v) {
		WriteError(w, http.StatusBadRequest, CodeInvalidRequest, "unsupported MCP-Protocol-Version "+v)
		return
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
	if err != nil {
		WriteError(w, http.StatusRequestEntityTooLarge, CodeInvalidRequest, "request too large")
		return
	}
	data = bytes.TrimSpace(data)
	var (
		msgs  []rpcMessage
		batch bool
	)
	if len(data) > 0 && data[0] == '[' {
		batch = true
		if err := json.Unmarshal(data, &msgs); err != nil || len(msgs) == 0 {
			WriteError(w, http.StatusBadRequest, CodeParseError, "invalid JSON-RPC batch")
			return
		}
	} else {
		var m rpcMessage
		if err := json.Unmarshal(data, &m); err != nil {
			WriteError(w, http.StatusBadRequest, CodeParseError, "invalid JSON")
			return
		}
		msgs = []rpcMessage{m}
	}
	var out []rpcResponse
	for _, m := range msgs {
		if res, ok := s.handle(r.Context(), m, b); ok {
			out = append(out, res)
		}
	}
	if len(out) == 0 {
		// Only notifications or responses: accepted, no body.
		w.WriteHeader(http.StatusAccepted)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	enc := json.NewEncoder(w)
	if batch {
		_ = enc.Encode(out)
		return
	}
	_ = enc.Encode(out[0])
}

// handle processes one message; ok is false when no response is due.
func (s *Server) handle(ctx context.Context, m rpcMessage, b Backend) (rpcResponse, bool) {
	isRequest := len(m.ID) > 0 && string(m.ID) != "null"
	if m.Method == "" {
		if m.Result != nil || m.Error != nil {
			return rpcResponse{}, false // a response from the client
		}
		return errResponse(m.ID, CodeInvalidRequest, "missing method"), true
	}
	if !isRequest {
		// Notifications (notifications/initialized, notifications/cancelled, …) need no answer.
		return rpcResponse{}, false
	}
	if m.JSONRPC != "2.0" {
		return errResponse(m.ID, CodeInvalidRequest, "jsonrpc must be \"2.0\""), true
	}
	switch m.Method {
	case "initialize":
		var p struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(m.Params, &p)
		v := LatestVersion
		if slices.Contains(SupportedVersions, p.ProtocolVersion) {
			v = p.ProtocolVersion
		}
		res := map[string]any{
			"protocolVersion": v,
			"capabilities":    map[string]any{"tools": map[string]any{"listChanged": false}},
			"serverInfo":      map[string]any{"name": s.Name, "title": s.Title, "version": s.Version},
		}
		if s.Instructions != "" {
			res["instructions"] = s.Instructions
		}
		return okResponse(m.ID, res), true
	case "ping":
		return okResponse(m.ID, map[string]any{}), true
	case "tools/list":
		tools := b.Tools(ctx)
		if tools == nil {
			tools = []Tool{}
		}
		return okResponse(m.ID, map[string]any{"tools": tools}), true
	case "tools/call":
		var p struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal(m.Params, &p); err != nil || strings.TrimSpace(p.Name) == "" {
			return errResponse(m.ID, CodeInvalidParams, "params.name is required"), true
		}
		if len(p.Arguments) == 0 || string(p.Arguments) == "null" {
			p.Arguments = json.RawMessage("{}")
		}
		res, err := b.Call(ctx, p.Name, p.Arguments)
		if errors.Is(err, ErrUnknownTool) {
			return errResponse(m.ID, CodeInvalidParams, "unknown tool: "+p.Name), true
		}
		if err != nil {
			return errResponse(m.ID, CodeInternalError, "tool call failed"), true
		}
		out := map[string]any{
			"content": []map[string]any{{"type": "text", "text": res.Text}},
			"isError": res.IsError,
		}
		if res.Structured != nil {
			out["structuredContent"] = res.Structured
		}
		return okResponse(m.ID, out), true
	}
	return errResponse(m.ID, CodeMethodNotFound, "method not found: "+m.Method), true
}

func okResponse(id json.RawMessage, result any) rpcResponse {
	return rpcResponse{JSONRPC: "2.0", ID: id, Result: result}
}

func errResponse(id json.RawMessage, code int, msg string) rpcResponse {
	if len(id) == 0 {
		id = json.RawMessage("null")
	}
	return rpcResponse{JSONRPC: "2.0", ID: id, Error: &rpcError{Code: code, Message: msg}}
}
