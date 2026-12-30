package translog

import (
	"encoding/json"
	"regexp"

	"github.com/Urbautz/YaWMS/server/internal/store"
)

// secretValue finds the JSON values that are never stored, by their key, also
// in a text that was cut off in the middle of one. It works on the text, not
// on the parsed JSON, because that may be cut off.
var secretValue = regexp.MustCompile(`(?is)("(?:password|currentPassword|newPassword|secret|token)"\s*:\s*)(?:"(?:[^"\\]|\\.)*\\?"?|[^\s"{\[,}\]]+)`)

// redact replaces the secrets in the JSON text s.
func redact(s string) string { return secretValue.ReplaceAllString(s, `${1}"***"`) }

// sensitive are the paths whose request body is a password: of it only a
// valid username is kept.
var sensitive = map[string]bool{"/login": true, "/api/password": true}

// onlyUsername is what is kept of the body of a sensitive request. Something
// that is no username may be a password typed into the wrong field.
func onlyUsername(body []byte) string {
	var req struct {
		Username string `json:"username"`
	}
	if json.Unmarshal(body, &req) != nil {
		return ""
	}
	name, ok := store.NormalizeUsername(req.Username)
	if !ok {
		return ""
	}
	out, _ := json.Marshal(map[string]string{"username": name})
	return string(out)
}
