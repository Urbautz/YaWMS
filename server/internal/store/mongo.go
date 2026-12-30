// Package store contains all MongoDB access.
package store

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// Connect opens a client and verifies the connection with a ping.
// appName identifies the process in MongoDB's logs and currentOp output.
func Connect(ctx context.Context, uri, appName string, timeout time.Duration) (*mongo.Client, error) {
	opts := options.Client().
		ApplyURI(uri).
		SetAppName(appName).
		SetConnectTimeout(timeout).
		SetServerSelectionTimeout(timeout)

	if slog.Default().Enabled(ctx, slog.LevelDebug) {
		opts.SetMonitor(commandMonitor())
	}

	client, err := mongo.Connect(opts)
	if err != nil {
		return nil, scrub(fmt.Errorf("invalid MongoDB URI or options: %w", err), uri)
	}

	pctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if err := client.Ping(pctx, nil); err != nil {
		_ = client.Disconnect(context.Background())
		return nil, scrub(err, uri)
	}
	return client, nil
}

// ConnectRetry calls Connect until it succeeds or ctx ends, with exponential
// backoff (1 s up to 30 s): at boot, MongoDB may come up after YaWMS.
func ConnectRetry(ctx context.Context, uri, appName string, timeout time.Duration, log *slog.Logger) (*mongo.Client, error) {
	const maxBackoff = 30 * time.Second
	backoff := time.Second
	for attempt := 1; ; attempt++ {
		start := time.Now()
		client, err := Connect(ctx, uri, appName, timeout)
		if err == nil {
			log.Info("connected to MongoDB", "attempt", attempt, "took", time.Since(start).Round(time.Millisecond))
			return client, nil
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		log.Warn("MongoDB not reachable, retrying", "attempt", attempt, "retryIn", backoff, "err", err)
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(backoff):
		}
		backoff = min(backoff*2, maxBackoff)
	}
}

// ServerInfo describes the MongoDB deployment that a client is connected to.
type ServerInfo struct {
	Version         string
	ReplicaSet      string // "" when MongoDB runs standalone
	WritablePrimary bool
	DatabaseExists  bool
	Collections     []string
}

// Inspect collects ServerInfo, including whether the database dbName exists.
func Inspect(ctx context.Context, client *mongo.Client, dbName string) (ServerInfo, error) {
	var info ServerInfo
	admin := client.Database("admin")

	var build struct {
		Version string `bson:"version"`
	}
	if err := admin.RunCommand(ctx, bson.D{{Key: "buildInfo", Value: 1}}).Decode(&build); err != nil {
		return info, fmt.Errorf("buildInfo: %w", err)
	}
	info.Version = build.Version

	var hello struct {
		SetName           string `bson:"setName"`
		IsWritablePrimary bool   `bson:"isWritablePrimary"`
	}
	if err := admin.RunCommand(ctx, bson.D{{Key: "hello", Value: 1}}).Decode(&hello); err != nil {
		return info, fmt.Errorf("hello: %w", err)
	}
	info.ReplicaSet = hello.SetName
	info.WritablePrimary = hello.IsWritablePrimary

	names, err := client.ListDatabaseNames(ctx, bson.D{{Key: "name", Value: dbName}})
	if err != nil {
		return info, fmt.Errorf("listDatabases: %w", err)
	}
	info.DatabaseExists = len(names) > 0

	if info.DatabaseExists {
		colls, err := client.Database(dbName).ListCollectionNames(ctx, bson.D{})
		if err != nil {
			return info, fmt.Errorf("listCollections: %w", err)
		}
		info.Collections = colls
	}
	return info, nil
}

// RedactURI returns the URI with the password and any password- or
// token-like query parameter replaced, so it can be logged.
func RedactURI(uri string) string {
	scheme, rest, ok := strings.Cut(uri, "://")
	if !ok {
		return "<invalid URI>"
	}

	authority, tail := rest, ""
	if i := strings.IndexAny(rest, "/?"); i >= 0 {
		authority, tail = rest[:i], rest[i:]
	}
	if at := strings.LastIndex(authority, "@"); at >= 0 {
		user, _, hasPassword := strings.Cut(authority[:at], ":")
		if hasPassword {
			user += ":xxxxx"
		}
		authority = user + authority[at:]
	}

	if path, query, hasQuery := strings.Cut(tail, "?"); hasQuery {
		params := strings.Split(query, "&")
		for i, p := range params {
			k, _, _ := strings.Cut(p, "=")
			lk := strings.ToLower(k)
			if strings.Contains(lk, "password") || strings.Contains(lk, "token") || strings.Contains(lk, "secret") {
				params[i] = k + "=xxxxx"
			}
		}
		tail = path + "?" + strings.Join(params, "&")
	}
	return scheme + "://" + authority + tail
}

// scrub removes the URI's password from an error message, in case a driver
// error ever echoes it.
func scrub(err error, uri string) error {
	if err == nil {
		return nil
	}
	pw := uriPassword(uri)
	if pw == "" || !strings.Contains(err.Error(), pw) {
		return err
	}
	return errors.New(strings.ReplaceAll(err.Error(), pw, "xxxxx"))
}

func uriPassword(uri string) string {
	_, rest, ok := strings.Cut(uri, "://")
	if !ok {
		return ""
	}
	if i := strings.IndexAny(rest, "/?"); i >= 0 {
		rest = rest[:i]
	}
	at := strings.LastIndex(rest, "@")
	if at < 0 {
		return ""
	}
	_, pw, _ := strings.Cut(rest[:at], ":")
	return pw
}
