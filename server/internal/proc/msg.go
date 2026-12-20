package proc

// Control channel between Mum and a Child (docs/PROCESS_MODEL.md §8.1): one
// JSON object per line on the Child's stdin (parent → Child) and stdout
// (Child → parent). The Child's stderr is its log. If its stdin reaches EOF,
// the Child stops at once: a Child never outlives its parent.

// Message types.
const (
	MsgReady    = "ready"    // Child → parent: serving on Socket, not bound yet
	MsgBind     = "bind"     // parent → Child: serve only PrincipalID, authenticated by Token
	MsgBound    = "bound"    // Child → parent: bind done, ready for requests
	MsgShutdown = "shutdown" // parent → Child: finish open requests within GraceMs, then exit
)

// Child kinds.
const (
	KindSession = "session"
	KindAPIKey  = "apikey"
	KindJob     = "job"
)

// Message is one line on the control channel. Only the fields of its type are set.
type Message struct {
	Type        string `json:"type"`
	Socket      string `json:"socket,omitempty"`      // ready
	Kind        string `json:"kind,omitempty"`        // bind
	PrincipalID string `json:"principalId,omitempty"` // bind, bound
	Token       string `json:"token,omitempty"`       // bind; secret, never log it
	GraceMs     int64  `json:"graceMs,omitempty"`     // shutdown

	// bind of a logged-in session: the user. All empty for a session that
	// is not logged in, whose Child serves only the login page.
	UserID      string `json:"userId,omitempty"`
	Username    string `json:"username,omitempty"`
	DisplayName string `json:"displayName,omitempty"`
}

// Headers Mum adds to every request it forwards to a Child (§8.2). Mum
// removes any client-supplied header with this prefix first.
const (
	HeaderPrefix    = "X-Yawms-" // canonical form
	HeaderPrincipal = "X-Yawms-Principal"
	HeaderToken     = "X-Yawms-Token"
)
