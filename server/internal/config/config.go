// Package config loads YaWMS settings from environment variables, optionally
// pre-filled from a .env file (see .env.example in the repository root).
package config

import (
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	EnvDevelopment = "development"
	EnvProduction  = "production"
)

// DefaultAdminInitialPassword is used for the admin user created at first
// start, unless YAWMS_ADMIN_INITIAL_PASSWORD is set.
const DefaultAdminInitialPassword = "wms"

// Config holds the settings shared by all YaWMS processes.
type Config struct {
	Env       string     // development | production
	LogLevel  slog.Level // YAWMS_LOG_LEVEL
	LogFormat string     // text | json

	MongoURI            string // secret: may contain credentials, log only via store.RedactURI
	MongoDatabase       string
	MongoConnectTimeout time.Duration

	// Process model (docs/PROCESS_MODEL.md)
	HeartbeatInterval  time.Duration // how often Dad and Mum write their heartbeat and check each other
	HeartbeatTimeout   time.Duration // a heartbeat older than this means the process is gone
	HTTPAddr           string        // Mum's listen address
	RuntimeDir         string        // private directory for the Children's sockets
	SessionIdleTimeout time.Duration // a session without requests expires and its Child is stopped

	// AdminInitialPassword is the password given to the admin user when Dad
	// creates it. Secret: never log it.
	AdminInitialPassword string

	EnvFile  string   // the .env file that was loaded, "" if none
	Warnings []string // non-fatal findings, for the caller to log once a logger exists
}

// Load reads the configuration. All problems are collected and returned
// together, so a broken setup can be fixed in one pass.
func Load() (*Config, error) {
	c := &Config{}

	path, err := findEnvFile()
	if err != nil {
		return nil, err
	}
	if path != "" {
		if err := applyDotEnv(path); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		c.EnvFile = path
		if w := envFilePermissionWarning(path); w != "" {
			c.Warnings = append(c.Warnings, w)
		}
	}

	var errs []error
	fail := func(format string, args ...any) { errs = append(errs, fmt.Errorf(format, args...)) }

	c.Env = get("YAWMS_ENV", EnvDevelopment)
	if c.Env != EnvDevelopment && c.Env != EnvProduction {
		fail("YAWMS_ENV must be %q or %q", EnvDevelopment, EnvProduction)
	}

	if err := c.LogLevel.UnmarshalText([]byte(get("YAWMS_LOG_LEVEL", "info"))); err != nil {
		fail("YAWMS_LOG_LEVEL must be debug, info, warn or error")
	}

	defaultFormat := "text"
	if c.Env == EnvProduction {
		defaultFormat = "json"
	}
	c.LogFormat = get("YAWMS_LOG_FORMAT", defaultFormat)
	if c.LogFormat != "text" && c.LogFormat != "json" {
		fail("YAWMS_LOG_FORMAT must be text or json")
	}

	c.MongoURI = get("YAWMS_MONGO_URI", "")
	switch {
	case c.MongoURI == "":
		fail("YAWMS_MONGO_URI is required (see .env.example)")
	case !strings.HasPrefix(c.MongoURI, "mongodb://") && !strings.HasPrefix(c.MongoURI, "mongodb+srv://"):
		// Deliberately does not echo the value: it may contain a password.
		fail("YAWMS_MONGO_URI must start with mongodb:// or mongodb+srv://")
	case c.Env == EnvProduction && !strings.Contains(c.MongoURI, "@"):
		c.Warnings = append(c.Warnings, "YAWMS_MONGO_URI has no credentials; MongoDB should require authentication in production")
	}

	c.MongoDatabase = get("YAWMS_MONGO_DB", "YaWMS")
	if c.MongoDatabase == "" || strings.ContainsAny(c.MongoDatabase, `/\. "$`) {
		fail("YAWMS_MONGO_DB must be a valid MongoDB database name")
	}

	c.MongoConnectTimeout = duration("YAWMS_MONGO_CONNECT_TIMEOUT", 10*time.Second, fail)
	c.HeartbeatInterval = duration("YAWMS_HEARTBEAT_INTERVAL", 2*time.Second, fail)
	c.HeartbeatTimeout = duration("YAWMS_HEARTBEAT_TIMEOUT", 10*time.Second, fail)
	if c.HeartbeatTimeout < 2*c.HeartbeatInterval {
		fail("YAWMS_HEARTBEAT_TIMEOUT must be at least twice YAWMS_HEARTBEAT_INTERVAL")
	}

	c.HTTPAddr = get("YAWMS_HTTP_ADDR", "127.0.0.1:8080")
	if _, _, err := net.SplitHostPort(c.HTTPAddr); err != nil {
		fail("YAWMS_HTTP_ADDR must be host:port, such as 127.0.0.1:8080 or :8080")
	}

	c.RuntimeDir = get("YAWMS_RUNTIME_DIR", filepath.Join(os.TempDir(), "yawms"))
	if !filepath.IsAbs(c.RuntimeDir) {
		fail("YAWMS_RUNTIME_DIR must be an absolute path")
	}

	c.SessionIdleTimeout = duration("YAWMS_SESSION_IDLE_TIMEOUT", 8*time.Hour, fail)

	// Not trimmed: spaces may be part of a password.
	c.AdminInitialPassword = DefaultAdminInitialPassword
	if v, ok := os.LookupEnv("YAWMS_ADMIN_INITIAL_PASSWORD"); ok && v != "" {
		c.AdminInitialPassword = v
	}
	if len(c.AdminInitialPassword) > 1024 {
		fail("YAWMS_ADMIN_INITIAL_PASSWORD must not be longer than 1024 bytes")
	}

	if len(errs) > 0 {
		return nil, errors.Join(errs...)
	}
	return c, nil
}

func get(key, def string) string {
	if v, ok := os.LookupEnv(key); ok && strings.TrimSpace(v) != "" {
		return strings.TrimSpace(v)
	}
	return def
}

func duration(key string, def time.Duration, fail func(string, ...any)) time.Duration {
	raw := get(key, "")
	if raw == "" {
		return def
	}
	d, err := time.ParseDuration(raw)
	if err != nil || d <= 0 {
		fail("%s must be a positive duration such as 500ms, 10s or 1m", key)
		return def
	}
	return d
}
