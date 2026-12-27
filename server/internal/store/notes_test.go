package store

import (
	"testing"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// TestCommentLimit: MaxComment is the schema's.
func TestCommentLimit(t *testing.T) {
	for _, d := range loadDefs(t) {
		if d.Name != CollComment {
			continue
		}
		props, _ := lookup(d.Schema, "properties").(bson.D)
		text, _ := lookup(props, "text").(bson.D)
		if got := lookup(text, "maxLength"); got != int32(MaxComment) {
			t.Errorf("maxLength = %v, want %d", got, MaxComment)
		}
		return
	}
	t.Error("no " + CollComment)
}
