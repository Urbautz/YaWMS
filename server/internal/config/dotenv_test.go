package config

import (
	"strings"
	"testing"
)

func TestParseDotEnv(t *testing.T) {
	in := "\ufeff# comment\n" +
		"\n" +
		"PLAIN=value\n" +
		"  SPACED  =  padded value  \n" +
		"export EXPORTED=yes\n" +
		"INLINE=abc # trailing comment\n" +
		"HASH=abc#def\n" +
		"SINGLE='lit # \\n $X'\n" +
		`DOUBLE="a\"b\\c\nd # not a comment" # comment` + "\n" +
		"EMPTY=\n" +
		"URI=mongodb://u:p@h:27017/?a=1&b=2\n"

	got, err := parseDotEnv(strings.NewReader(in))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"PLAIN":    "value",
		"SPACED":   "padded value",
		"EXPORTED": "yes",
		"INLINE":   "abc",
		"HASH":     "abc#def",
		"SINGLE":   `lit # \n $X`,
		"DOUBLE":   "a\"b\\c\nd # not a comment",
		"EMPTY":    "",
		"URI":      "mongodb://u:p@h:27017/?a=1&b=2",
	}
	if len(got) != len(want) {
		t.Errorf("got %d vars, want %d: %v", len(got), len(want), got)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %q, want %q", k, got[k], v)
		}
	}
}

func TestParseDotEnvErrors(t *testing.T) {
	cases := map[string]string{
		"no equals":         "JUSTAKEY\n",
		"bad key":           "1KEY=x\n",
		"key with dash":     "MY-KEY=x\n",
		"open single quote": "K='abc\n",
		"open double quote": "K=\"abc\n",
		"text after quote":  "K=\"abc\" def\n",
	}
	for name, in := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := parseDotEnv(strings.NewReader(in)); err == nil {
				t.Errorf("expected an error for %q", in)
			}
		})
	}
}

func TestParseDotEnvErrorHidesValue(t *testing.T) {
	_, err := parseDotEnv(strings.NewReader("SECRET=\"s3cr3t-value\n"))
	if err == nil {
		t.Fatal("expected an error")
	}
	if strings.Contains(err.Error(), "s3cr3t") {
		t.Errorf("error message leaks the value: %v", err)
	}
}
