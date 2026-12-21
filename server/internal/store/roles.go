package store

import (
	"context"
	"errors"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// RolePermissions reads the permissions of the role with the given code, or
// returns ErrNotFound. The format is checked by the schema (auth package).
func RolePermissions(ctx context.Context, db *mongo.Database, code string) ([]string, error) {
	var r struct {
		Permissions []string `bson:"permissions"`
	}
	err := db.Collection(CollRole).FindOne(ctx, bson.D{e("code", code)},
		options.FindOne().SetProjection(bson.D{e("permissions", 1)})).Decode(&r)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("read role %s: %w", code, err)
	}
	return r.Permissions, nil
}
