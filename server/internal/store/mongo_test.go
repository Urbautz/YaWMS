package store

import (
	"errors"
	"testing"
)

func TestRedactURI(t *testing.T) {
	cases := []struct{ in, want string }{
		{"mongodb://127.0.0.1:27017/?directConnection=true", "mongodb://127.0.0.1:27017/?directConnection=true"},
		{"mongodb://yawms:s3cr%40t@h1:27017,h2:27017/YaWMS?authSource=admin&replicaSet=rs0",
			"mongodb://yawms:xxxxx@h1:27017,h2:27017/YaWMS?authSource=admin&replicaSet=rs0"},
		{"mongodb+srv://user:pw@cluster.example.net", "mongodb+srv://user:xxxxx@cluster.example.net"},
		{"mongodb://user@h", "mongodb://user@h"},
		{"mongodb://h/?tlsCertificateKeyFilePassword=abc&w=majority", "mongodb://h/?tlsCertificateKeyFilePassword=xxxxx&w=majority"},
		{"not a uri", "<invalid URI>"},
	}
	for _, c := range cases {
		if got := RedactURI(c.in); got != c.want {
			t.Errorf("RedactURI(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestScrub(t *testing.T) {
	uri := "mongodb://u:topsecret@h:27017"
	err := scrub(errors.New("failed for u:topsecret@h"), uri)
	if err.Error() != "failed for u:xxxxx@h" {
		t.Errorf("got %q", err)
	}
}
