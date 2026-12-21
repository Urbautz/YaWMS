package store

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// LoginUser holds the fields of a base.user document that login needs.
type LoginUser struct {
	ID                 bson.ObjectID `bson:"_id"`
	Username           string        `bson:"username"`
	DisplayName        string        `bson:"displayName,omitempty"`
	PasswordHash       string        `bson:"passwordHash"`
	MustChangePassword bool          `bson:"mustChangePassword,omitempty"`
	Active             bool          `bson:"active"`
}

// usernamePattern is the pattern of base.user.username (schema/collections/base.user.json).
var usernamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._@-]{0,63}$`)

// NormalizeUsername returns s as it is stored (trimmed, lowercase), and
// whether that is a valid username at all.
func NormalizeUsername(s string) (string, bool) {
	u := strings.ToLower(strings.TrimSpace(s))
	return u, usernamePattern.MatchString(u)
}

// FindLoginUser reads the user with the given (normalized) username. It
// returns ErrNotFound if there is none.
func FindLoginUser(ctx context.Context, db *mongo.Database, username string) (LoginUser, error) {
	var u LoginUser
	err := db.Collection(CollUser).FindOne(ctx, bson.D{e("username", username)},
		options.FindOne().SetProjection(bson.D{
			e("username", 1), e("displayName", 1), e("passwordHash", 1),
			e("mustChangePassword", 1), e("active", 1),
		})).Decode(&u)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return u, ErrNotFound
	}
	if err != nil {
		return u, fmt.Errorf("read user %s: %w", username, err)
	}
	return u, nil
}
