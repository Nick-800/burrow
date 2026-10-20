// Package protocol defines burrow's control-channel messages.
//
// After the client upgrades its connection at ConnectPath, the first yamux
// stream it opens is the control stream. Messages on it are JSON objects, one
// per line.
package protocol

// Version is the control protocol version spoken by this build.
const Version = 1

const (
	// UpgradeToken is the value of the Upgrade header on the connect request.
	UpgradeToken = "burrow/1"
	// ConnectPath is the apex path clients upgrade on.
	ConnectPath = "/_burrow/connect"
)

// Message types.
const (
	TypeHello   = "hello"
	TypeWelcome = "welcome"
	TypeError   = "error"
	TypePing    = "ping"
	TypePong    = "pong"
)

// Error codes carried in TypeError messages.
const (
	CodeBadToken    = "bad_token"
	CodeBadVersion  = "bad_version"
	CodeTaken       = "subdomain_taken"
	CodeInvalid     = "invalid_subdomain"
	CodeLimit       = "limit"
	CodeReplaced    = "replaced"
	CodeRateLimited = "rate_limited"
	// CodeShuttingDown tells clients the server is restarting; reconnect.
	CodeShuttingDown = "shutting_down"
)

// Msg is the single envelope for every control message; unused fields are
// omitted on the wire.
type Msg struct {
	Type      string `json:"type"`
	Version   int    `json:"version,omitempty"`
	Token     string `json:"token,omitempty"`
	Subdomain string `json:"subdomain,omitempty"`
	Resume    string `json:"resume,omitempty"`
	URL       string `json:"url,omitempty"`
	Session   string `json:"session,omitempty"`
	Code      string `json:"code,omitempty"`
	Message   string `json:"message,omitempty"`
	// Probe asks the server to check the hello (version, token) and answer
	// without claiming a subdomain; used by `burrow login`.
	Probe bool `json:"probe,omitempty"`
}
