package supportlink

import (
	"bufio"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"math/big"
	"strings"
	"time"
)

// ProtocolVersion is the version of the installation ↔ relay protocol.
const ProtocolVersion = 1

// Paths and headers of the relay.
const (
	// InstallPath is the WebSocket endpoint installations dial (on the relay's own host).
	InstallPath = "/v1/installations/connect"
	// VendorConnectPath takes the shop's form POST with a connect token.
	VendorConnectPath = "/v1/vendor/connect"
	// GrantsPath lists the registered grants for the shop (list token).
	GrantsPath = "/v1/grants"
	// EnterPath on a session host turns a one-time nonce into the session cookie.
	EnterPath = "/.c10-relay/enter"
	// HeaderProtocol carries ProtocolVersion on the installation's WebSocket request.
	HeaderProtocol = "X-C10-Relay-Protocol"
	// HeaderSession carries the vendor session secret on requests the relay
	// forwards to an installation. The relay removes it from browser requests.
	HeaderSession = "X-C10-Support-Session"
	// HeaderVendorIP carries the vendor browser's address to the installation.
	HeaderVendorIP = "X-C10-Support-Ip"
)

// Message types on the control stream.
const (
	MsgHello         = "hello"          // installation → relay: register a grant
	MsgRegistered    = "registered"     // relay → installation: the code
	MsgVendorConnect = "vendor_connect" // relay → installation: someone with a token wants in
	MsgVendorAccept  = "vendor_accept"  // installation → relay: yes, with a session secret
	MsgVendorReject  = "vendor_reject"  // installation → relay: no
	MsgVendorEnd     = "vendor_end"     // installation → relay: this vendor session is over
	MsgGrantUpdate   = "grant_update"   // installation → relay: new end or scope
	MsgError         = "error"          // relay → installation: registration refused
)

// GrantInfo is what the relay learns about a grant (and shows the shop).
// It carries no data of the installation beyond these fields.
type GrantInfo struct {
	InstallationID string    `json:"installationId"`
	Name           string    `json:"name"`             // the installation's host name
	Edition        string    `json:"edition"`          // e.g. pro
	Plan           string    `json:"plan,omitempty"`   // e.g. "Pro monatlich"
	Version        string    `json:"version"`          // CON10ER version
	Mode           string    `json:"mode"`             // read or write
	Tenants        []string  `json:"tenants"`          // names of the granted tenants
	ExpiresAt      time.Time `json:"expiresAt"`        // the grant ends
	GrantedBy      string    `json:"grantedBy"`        // display name of the person who granted it
	Vendor         string    `json:"vendor,omitempty"` // bound support person (after the first connection)
}

// Message is one line on the control stream (JSON, at most MaxMessage bytes).
type Message struct {
	Type string `json:"type"`
	// hello
	Protocol int        `json:"protocol,omitempty"`
	Grant    *GrantInfo `json:"grant,omitempty"`
	// registered
	Code string `json:"code,omitempty"`
	// vendor_connect / vendor_accept / vendor_reject (ID pairs them)
	ID    string `json:"id,omitempty"`
	Token string `json:"token,omitempty"`
	// Assist is the assist token the shop signed with the connect token
	// (optional, 0.8.0): the installation calls the shop's assistant
	// endpoint with it for this support person.
	Assist string `json:"assist,omitempty"`
	Origin string `json:"origin,omitempty"` // the session host's origin, e.g. https://k3….support.con10er.com
	IP     string `json:"ip,omitempty"`
	// vendor_accept / vendor_end: the secret the relay adds as HeaderSession
	Session string `json:"session,omitempty"`
	// vendor_reject / error / vendor_end
	Error  string `json:"error,omitempty"`
	Reason string `json:"reason,omitempty"`
}

// MaxMessage bounds one control message.
const MaxMessage = 64 << 10

// Writer writes messages, one JSON object per line.
type Writer struct{ w io.Writer }

// NewWriter returns a writer on w (callers serialise writes).
func NewWriter(w io.Writer) *Writer { return &Writer{w: w} }

// Write sends one message.
func (w *Writer) Write(m Message) error {
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	if len(b) >= MaxMessage {
		return errors.New("control message too large")
	}
	_, err = w.w.Write(append(b, '\n'))
	return err
}

// Reader reads messages.
type Reader struct{ s *bufio.Scanner }

// NewReader returns a reader on r.
func NewReader(r io.Reader) *Reader {
	s := bufio.NewScanner(r)
	s.Buffer(make([]byte, 4096), MaxMessage)
	return &Reader{s: s}
}

// Read returns the next message.
func (r *Reader) Read() (Message, error) {
	if !r.s.Scan() {
		if err := r.s.Err(); err != nil {
			return Message{}, err
		}
		return Message{}, io.EOF
	}
	var m Message
	if err := json.Unmarshal(r.s.Bytes(), &m); err != nil {
		return Message{}, err
	}
	return m, nil
}

// Support codes look like C10-4827-KQ: four digits and two letters (no I
// or O). The relay hands them out; a code alone opens nothing, the
// connect token of the shop is needed as well.
const (
	codeDigits  = "0123456789"
	codeLetters = "ABCDEFGHJKLMNPQRSTUVWXYZ"
)

// NewCode returns a random support code.
func NewCode() (string, error) {
	var b strings.Builder
	b.WriteString("C10-")
	for i := range 6 {
		if i == 4 {
			b.WriteByte('-')
		}
		set := codeDigits
		if i >= 4 {
			set = codeLetters
		}
		n, err := rand.Int(rand.Reader, big.NewInt(int64(len(set))))
		if err != nil {
			return "", err
		}
		b.WriteByte(set[n.Int64()])
	}
	return b.String(), nil
}

// NormalizeCode accepts a code with any case, spaces or dashes ("c10 4827kq")
// and returns its canonical form.
func NormalizeCode(s string) (string, bool) {
	var raw []byte
	for _, r := range strings.ToUpper(s) {
		switch {
		case r == '-' || r == ' ':
		case r < 0x80:
			raw = append(raw, byte(r)) //nolint:gosec // G115: r < 0x80
		default:
			return "", false
		}
	}
	str := strings.TrimPrefix(string(raw), "C10")
	if len(str) != 6 {
		return "", false
	}
	for i := range 6 {
		set := codeDigits
		if i >= 4 {
			set = codeLetters
		}
		if !strings.ContainsRune(set, rune(str[i])) {
			return "", false
		}
	}
	return "C10-" + str[:4] + "-" + str[4:], true
}
