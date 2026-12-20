package config

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// envFileVar names a variable in the real environment that points to the
// .env file to load, instead of searching for one.
const envFileVar = "YAWMS_ENV_FILE"

// findEnvFile returns the path of the .env file to load, or "" if there is none.
//
// If YAWMS_ENV_FILE is set, that file must exist. Otherwise the current
// directory is searched first. Parent directories are searched only up to the
// root of a git checkout (a directory containing .git), so that in development
// `go run` works from server/ and the .env in the repository root is found,
// while in production a stray .env higher up the tree is never picked up.
func findEnvFile() (string, error) {
	if p, ok := os.LookupEnv(envFileVar); ok && p != "" {
		if _, err := os.Stat(p); err != nil {
			return "", fmt.Errorf("%s: %w", envFileVar, err)
		}
		return p, nil
	}

	cwd, err := os.Getwd()
	if err != nil {
		return "", err
	}
	if isFile(filepath.Join(cwd, ".env")) {
		return filepath.Join(cwd, ".env"), nil
	}

	var candidates []string
	for dir := cwd; ; {
		parent := filepath.Dir(dir)
		if exists(filepath.Join(dir, ".git")) {
			// dir is the repository root: the parents visited so far are inside the checkout.
			for _, c := range candidates {
				if isFile(c) {
					return c, nil
				}
			}
			return "", nil
		}
		if parent == dir {
			return "", nil // reached the filesystem root without finding a checkout
		}
		candidates = append(candidates, filepath.Join(parent, ".env"))
		dir = parent
	}
}

// applyDotEnv loads the file and sets every variable that is not already set
// in the process environment, so the real environment always wins.
func applyDotEnv(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()

	vars, err := parseDotEnv(f)
	if err != nil {
		return err
	}
	for k, v := range vars {
		if _, set := os.LookupEnv(k); set {
			continue
		}
		if err := os.Setenv(k, v); err != nil {
			return fmt.Errorf("set %s: %w", k, err)
		}
	}
	return nil
}

// envFilePermissionWarning reports a .env file that other users can read.
// Windows ACLs are not inspected.
func envFilePermissionWarning(path string) string {
	if runtime.GOOS == "windows" {
		return ""
	}
	info, err := os.Stat(path)
	if err != nil {
		return ""
	}
	if info.Mode().Perm()&0o077 != 0 {
		return fmt.Sprintf("%s is readable by other users (mode %v); restrict it with: chmod 600 %s",
			path, info.Mode().Perm(), path)
	}
	return ""
}

// parseDotEnv parses KEY=VALUE lines. Supported syntax:
//
//   - blank lines and lines starting with '#'
//   - an optional "export " prefix
//   - unquoted values: trimmed; a " #" starts an inline comment
//   - 'single quoted' values: taken literally
//   - "double quoted" values: the escapes \n \r \t \" \\ are interpreted
//
// Not supported: multi-line values and ${VAR} expansion.
// Error messages never contain values, because values may be secrets.
func parseDotEnv(r io.Reader) (map[string]string, error) {
	vars := map[string]string{}
	sc := bufio.NewScanner(r)
	for n := 1; sc.Scan(); n++ {
		line := sc.Text()
		if n == 1 {
			line = strings.TrimPrefix(line, "\ufeff") // UTF-8 BOM written by some Windows editors
		}
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimPrefix(line, "export ")

		key, raw, ok := strings.Cut(line, "=")
		key = strings.TrimSpace(key)
		if !ok || !validKey(key) {
			return nil, fmt.Errorf("line %d: expected KEY=VALUE", n)
		}
		val, err := parseValue(strings.TrimSpace(raw))
		if err != nil {
			return nil, fmt.Errorf("line %d (%s): %w", n, key, err)
		}
		vars[key] = val
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	return vars, nil
}

func parseValue(raw string) (string, error) {
	if raw == "" {
		return "", nil
	}
	switch raw[0] {
	case '\'':
		end := strings.IndexByte(raw[1:], '\'')
		if end < 0 {
			return "", errors.New("unterminated single quote")
		}
		if err := checkTrailing(raw[end+2:]); err != nil {
			return "", err
		}
		return raw[1 : end+1], nil

	case '"':
		var b strings.Builder
		for i := 1; i < len(raw); i++ {
			switch c := raw[i]; c {
			case '\\':
				if i+1 >= len(raw) {
					return "", errors.New("unterminated double quote")
				}
				i++
				switch e := raw[i]; e {
				case 'n':
					b.WriteByte('\n')
				case 'r':
					b.WriteByte('\r')
				case 't':
					b.WriteByte('\t')
				case '"', '\\':
					b.WriteByte(e)
				default:
					b.WriteByte('\\')
					b.WriteByte(e)
				}
			case '"':
				if err := checkTrailing(raw[i+1:]); err != nil {
					return "", err
				}
				return b.String(), nil
			default:
				b.WriteByte(c)
			}
		}
		return "", errors.New("unterminated double quote")

	default:
		if i := strings.Index(raw, " #"); i >= 0 {
			raw = raw[:i]
		}
		if i := strings.Index(raw, "\t#"); i >= 0 {
			raw = raw[:i]
		}
		return strings.TrimSpace(raw), nil
	}
}

// checkTrailing allows only whitespace or a comment after a closing quote.
func checkTrailing(rest string) error {
	rest = strings.TrimSpace(rest)
	if rest != "" && !strings.HasPrefix(rest, "#") {
		return errors.New("unexpected text after closing quote")
	}
	return nil
}

func validKey(k string) bool {
	if k == "" {
		return false
	}
	for i, c := range k {
		switch {
		case c == '_', c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z':
		case c >= '0' && c <= '9' && i > 0:
		default:
			return false
		}
	}
	return true
}

func exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

func isFile(p string) bool {
	info, err := os.Stat(p)
	return err == nil && info.Mode().IsRegular()
}
