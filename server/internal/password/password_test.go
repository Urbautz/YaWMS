package password

import (
	"errors"
	"strings"
	"testing"
)

func TestHashAndVerify(t *testing.T) {
	h, err := Hash("wms")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(h, "$argon2id$v=19$m=65536,t=3,p=4$") {
		t.Errorf("unexpected hash format: %s", h)
	}
	if ok, err := Verify("wms", h); err != nil || !ok {
		t.Errorf("Verify(correct) = %v, %v", ok, err)
	}
	for _, wrong := range []string{"WMS", "wms ", "", strings.Repeat("x", MaxLength+1)} {
		if ok, err := Verify(wrong, h); err != nil || ok {
			t.Errorf("Verify(%.10q) = %v, %v; want false, nil", wrong, ok, err)
		}
	}

	h2, _ := Hash("wms")
	if h == h2 {
		t.Error("two hashes of the same password are equal; salt missing?")
	}
}

func TestHashRejects(t *testing.T) {
	if _, err := Hash(""); !errors.Is(err, ErrEmpty) {
		t.Errorf("empty: %v", err)
	}
	if _, err := Hash(strings.Repeat("x", MaxLength+1)); !errors.Is(err, ErrTooLong) {
		t.Errorf("too long: %v", err)
	}
}

func TestVerifyInvalidHash(t *testing.T) {
	for _, h := range []string{
		"",
		"wms",
		"$2b$10$abcdefghijklmnopqrstuuABCDEFGHIJKLMNOPQRSTUVWXYZ01234",
		"$argon2i$v=19$m=65536,t=3,p=4$c29tZXNhbHQ$c29tZWtleXNvbWVrZXlzb21la2V5",
		"$argon2id$v=16$m=65536,t=3,p=4$c29tZXNhbHQ$c29tZWtleXNvbWVrZXlzb21la2V5",
		"$argon2id$v=19$m=999999999,t=3,p=4$c29tZXNhbHQ$c29tZWtleXNvbWVrZXlzb21la2V5", // absurd memory
		"$argon2id$v=19$m=65536,t=3,p=4$!!!$c29tZWtleXNvbWVrZXlzb21la2V5",
	} {
		if _, err := Verify("wms", h); !errors.Is(err, ErrInvalidHash) {
			t.Errorf("Verify(%q) error = %v, want ErrInvalidHash", h, err)
		}
	}
}

func TestCode(t *testing.T) {
	seen := map[string]bool{}
	for range 50 {
		c, err := Code(6)
		if err != nil {
			t.Fatal(err)
		}
		if len(c) != 6 || strings.Trim(c, "0123456789") != "" {
			t.Fatalf("Code(6) = %q", c)
		}
		seen[c] = true
	}
	if len(seen) < 45 {
		t.Errorf("only %d different codes of 50", len(seen))
	}
}
