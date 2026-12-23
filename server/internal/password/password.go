// Package password hashes and verifies passwords with argon2id. Hashes use the
// PHC string format, e.g. $argon2id$v=19$m=65536,t=3,p=4$<salt>$<key>, so the
// parameters are stored with each hash and can be raised later without
// breaking existing passwords.
package password

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"math/big"
	"strings"

	"golang.org/x/crypto/argon2"
)

// Parameters for new hashes: the second recommended option of RFC 9106
// (64 MiB memory, 3 passes, 4 lanes), with a 128-bit salt and a 256-bit key.
const (
	memoryKiB = 64 * 1024
	passes    = 3
	lanes     = 4
	saltLen   = 16
	keyLen    = 32
)

// MaxLength caps password input, so huge inputs cannot be used to burn CPU.
const MaxLength = 1024

var (
	ErrEmpty       = errors.New("password must not be empty")
	ErrTooLong     = fmt.Errorf("password must not be longer than %d bytes", MaxLength)
	ErrInvalidHash = errors.New("invalid argon2id hash")
)

var b64 = base64.RawStdEncoding.Strict()

// Hash returns a new argon2id hash of pw with a random salt.
func Hash(pw string) (string, error) {
	switch {
	case pw == "":
		return "", ErrEmpty
	case len(pw) > MaxLength:
		return "", ErrTooLong
	}
	salt := make([]byte, saltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key := argon2.IDKey([]byte(pw), salt, passes, memoryKiB, lanes, keyLen)
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version, memoryKiB, passes, lanes, b64.EncodeToString(salt), b64.EncodeToString(key)), nil
}

// Code returns a random code of n decimal digits (leading zeros included,
// e.g. "048213"), for a temporary password.
func Code(n int) (string, error) {
	b := make([]byte, n)
	for i := range b {
		d, err := rand.Int(rand.Reader, big.NewInt(10))
		if err != nil {
			return "", err
		}
		b[i] = byte('0' + d.Int64())
	}
	return string(b), nil
}

// Verify reports whether pw matches the hash. The comparison runs in constant
// time. An error means the hash itself is malformed.
func Verify(pw, hash string) (bool, error) {
	h, err := decode(hash)
	if err != nil {
		return false, err
	}
	if pw == "" || len(pw) > MaxLength {
		return false, nil
	}
	key := argon2.IDKey([]byte(pw), h.salt, h.passes, h.memoryKiB, h.lanes, uint32(len(h.key)))
	return subtle.ConstantTimeCompare(key, h.key) == 1, nil
}

type decoded struct {
	memoryKiB, passes uint32
	lanes             uint8
	salt, key         []byte
}

// decode parses a PHC string. Its limits stop a tampered hash from requesting
// absurd amounts of memory or time.
func decode(s string) (decoded, error) {
	var d decoded
	parts := strings.Split(s, "$") // "", "argon2id", "v=19", "m=…,t=…,p=…", salt, key
	if len(parts) != 6 || parts[0] != "" || parts[1] != "argon2id" {
		return d, ErrInvalidHash
	}
	var version int
	if n, err := fmt.Sscanf(parts[2], "v=%d", &version); err != nil || n != 1 || version != argon2.Version {
		return d, fmt.Errorf("%w: unsupported version", ErrInvalidHash)
	}
	var m, t, p int
	if n, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &m, &t, &p); err != nil || n != 3 {
		return d, fmt.Errorf("%w: bad parameters", ErrInvalidHash)
	}
	if p < 1 || p > 255 || t < 1 || t > 100 || m < 8*p || m > 4*1024*1024 {
		return d, fmt.Errorf("%w: parameters out of range", ErrInvalidHash)
	}
	salt, err := b64.DecodeString(parts[4])
	if err != nil || len(salt) < 8 {
		return d, fmt.Errorf("%w: bad salt", ErrInvalidHash)
	}
	key, err := b64.DecodeString(parts[5])
	if err != nil || len(key) < 16 || len(key) > 1024 {
		return d, fmt.Errorf("%w: bad key", ErrInvalidHash)
	}
	return decoded{memoryKiB: uint32(m), passes: uint32(t), lanes: uint8(p), salt: salt, key: key}, nil
}
