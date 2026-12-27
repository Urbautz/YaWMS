package yawmstest

import (
	"context"
	"fmt"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/Urbautz/YaWMS/server/internal/config"
	"github.com/Urbautz/YaWMS/server/internal/store"
)

// DropDatabases drops the databases that the tests left (yawmstest_<test>
// and yawmstest_<test>_<step>), each only if it is purgeable. It returns the
// names of those dropped.
func DropDatabases(ctx context.Context, cfg *config.Config, uri string, tests []*Test) ([]string, error) {
	if cfg.Env == config.EnvProduction {
		return nil, fmt.Errorf("refusing to drop while YAWMS_ENV=production")
	}
	client, err := store.Connect(ctx, uri, "yawmstest", cfg.MongoConnectTimeout)
	if err != nil {
		return nil, err
	}
	defer client.Disconnect(context.Background())
	names, err := client.ListDatabaseNames(ctx, bson.D{})
	if err != nil {
		return nil, err
	}
	var dropped []string
	locked, unlocks := map[*Test]error{}, map[*Test]func(){}
	defer func() {
		for t, err := range locked {
			if err == nil {
				unlocks[t]()
			}
		}
	}()
	for _, n := range names {
		var of *Test
		for _, t := range tests {
			if db := t.DatabaseName(""); n == db || strings.HasPrefix(n, db+"_") {
				of = t
			}
		}
		if of == nil {
			continue
		}
		if _, ok := locked[of]; !ok {
			unlock, err := lockTest(of)
			locked[of], unlocks[of] = err, unlock
		}
		if err := locked[of]; err != nil {
			return dropped, err
		}
		if err := checkNoInstance(ctx, client.Database(n), cfg.HeartbeatTimeout); err != nil {
			return dropped, err
		}
		if err := dropTestDatabase(ctx, client.Database(n), of.ownsDatabase()); err != nil {
			return dropped, fmt.Errorf("%s: %w", n, err)
		}
		dropped = append(dropped, n)
	}
	return dropped, nil
}
