package supportlink

import "encoding/json"

// The vendor's assistant in remote support (0.8.0). While a support person
// works in a vendor view with the assistant panel, the installation runs
// the tools itself (with the rights of the grant) but asks the shop for
// every round of the language model: the vendor's provider, key and costs
// stay at the vendor, the key never reaches the installation.
//
//	POST {shop}/api/remote-assist/v1/messages
//	Authorization: Bearer <assist token>
//	X-C10-Installation: <installation ID>
//	Content-Type: application/json
//
// The body is AssistRequest, the answer AssistResponse (200) or an error
// {"error": "<code>", "message": "…"} with 400 (installation header or body
// invalid), 401 (token invalid, expired or its session ended), 403 (the
// token belongs to another installation), 404 (the endpoint is off: no
// provider configured in the shop), 413 (request too large), 429 (rate
// limit; Retry-After) or 502 (the provider failed).
//
//	POST {shop}/api/remote-assist/v1/end   (same headers, empty body)
//
// tells the shop that the vendor view ended (best effort): it records the
// totals of the session once. See docs/fernsupport.md.
const (
	// AssistMessagesPath is the shop's endpoint for one model round.
	AssistMessagesPath = "/api/remote-assist/v1/messages"
	// AssistEndPath ends an assistant session at the shop.
	AssistEndPath = "/api/remote-assist/v1/end"
	// HeaderInstallation carries the installation ID on assistant calls.
	HeaderInstallation = "X-C10-Installation"
	// FormAssist is the field of the shop's connect form with the assist token.
	FormAssist = "assist"
	// MaxAssistRequest bounds the body of one assistant call.
	MaxAssistRequest = 4 << 20
)

// AssistRequest is one round of the model: the system prompt, the
// conversation (Messages API format, content blocks kept verbatim) and the
// tools the support person's assistant may use in the installation. The
// shop chooses the model and the output limit.
type AssistRequest struct {
	System   string            `json:"system"`
	Messages []json.RawMessage `json:"messages"`
	Tools    []json.RawMessage `json:"tools,omitempty"`
}

// AssistResponse is the model's answer.
type AssistResponse struct {
	// Content is the JSON array of content blocks (text, tool_use, …).
	Content json.RawMessage `json:"content"`
	// StopReason is end_turn, tool_use, max_tokens …
	StopReason string `json:"stop_reason"`
	// Usage of this round (informational).
	Usage AssistUsage `json:"usage"`
}

// AssistUsage counts the tokens of one round.
type AssistUsage struct {
	InputTokens  int `json:"input_tokens"`
	OutputTokens int `json:"output_tokens"`
}
