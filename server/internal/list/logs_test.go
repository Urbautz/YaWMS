package list

import (
	"slices"
	"testing"

	"github.com/Urbautz/YaWMS/server/internal/store"
)

// TestLogKeys: the log can name the records of every list.
func TestLogKeys(t *testing.T) {
	for id, l := range systemLists {
		if id != store.CollLogs && !slices.Contains(store.LogKeys(), l.Key) {
			t.Errorf("%s: its key %s is not among store.LogKeys", id, l.Key)
		}
	}
}
