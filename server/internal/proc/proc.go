// Package proc holds what the YaWMS processes share (docs/PROCESS_MODEL.md):
// the process records in sys.process (heartbeat, lease, stop flag), detached
// spawning of Dad and Mum, supervision of the peer, and the control-channel
// messages between Mum and its Children.
package proc

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"strings"
	"time"
)

// Roles that have a record in sys.process. Children have none (yet).
const (
	RoleDad = "dad"
	RoleMum = "mum"
)

// Process states in sys.process.
const (
	StateRunning  = "running"
	StateStopping = "stopping"
	StateStopped  = "stopped"
)

// DadID is the _id of Dad's record. There is one Dad in the whole system.
const DadID = "dad"

// MumID returns the _id of the record of the Mum on host. There is one Mum per host.
func MumID(host string) string { return "mum@" + host }

// Host returns this machine's host name in lower case, as used in MumID and
// in the records' host field.
func Host() (string, error) {
	h, err := os.Hostname()
	if err != nil {
		return "", fmt.Errorf("host name: %w", err)
	}
	return strings.ToLower(h), nil
}

// Record is one document in sys.process.
type Record struct {
	ID          string    `bson:"_id"`
	Role        string    `bson:"role"`
	Host        string    `bson:"host"`
	PID         int       `bson:"pid"`
	Instance    string    `bson:"instance"`
	Version     string    `bson:"version"`
	State       string    `bson:"state"`
	Stop        bool      `bson:"stop"`
	StartedAt   time.Time `bson:"startedAt"`
	HeartbeatAt time.Time `bson:"heartbeatAt"`
}

// Gone reports whether the process of r no longer runs, and why. host is the
// caller's host: only there can the pid be checked. A pid that still exists
// is not proof of life (pids are reused), so a live pid only means "wait for
// the heartbeat timeout"; a missing pid means gone at once.
func (r Record) Gone(now time.Time, timeout time.Duration, host string) (bool, string) {
	switch {
	case r.State == StateStopped:
		return true, "stopped"
	case now.Sub(r.HeartbeatAt) > timeout:
		return true, fmt.Sprintf("no heartbeat for %s", now.Sub(r.HeartbeatAt).Round(time.Second))
	case r.Host == host && !Alive(r.PID):
		return true, fmt.Sprintf("process %d has exited", r.PID)
	}
	return false, ""
}

// NewID returns a random hex id of n bytes (2n characters).
func NewID(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b) // never fails (crypto/rand)
	return hex.EncodeToString(b)
}
