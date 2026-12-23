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

	"github.com/Urbautz/YaWMS/server/internal/password"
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

// TemporaryPasswordDigits is the length of a temporary password: a code of
// digits that the user must replace at the next login.
const TemporaryPasswordDigits = 6

// TemporaryPassword returns a new temporary password and the fields of
// base.user that set it: its hash, and mustChangePassword.
func TemporaryPassword() (code string, set bson.D, err error) {
	code, err = password.Code(TemporaryPasswordDigits)
	if err != nil {
		return "", nil, err
	}
	hash, err := password.Hash(code)
	if err != nil {
		return "", nil, err
	}
	return code, bson.D{e("passwordHash", hash), e("mustChangePassword", true)}, nil
}

// SetTemporaryPassword gives the user id (still at version) a new temporary
// password and returns it; only its hash is stored, and it never enters the
// history. Then it ends the user's sessions (EndUserSessions): who had the
// old password must sign in with the new one. Errors: ErrVersionConflict,
// ErrNotFound; an error after the change (no code then) leaves sessions that
// a second try ends.
func (s *Store) SetTemporaryPassword(ctx context.Context, id bson.ObjectID, version int64, actor string) (string, error) {
	code, set, err := TemporaryPassword()
	if err != nil {
		return "", err
	}
	if _, err := s.UpdateVersioned(ctx, CollUser, id, version, set, actor); err != nil {
		return "", err
	}
	// After the change, so that no new session with the old password can
	// start in between.
	if _, err := s.EndUserSessions(ctx, id, actor); err != nil {
		return "", err
	}
	return code, nil
}

// EndUserSessions ends every session of the user, releasing their devices,
// and returns how many it ended. Mum notices within a heartbeat and stops
// the sessions' Children (mum.front.dropEnded); the next request of such a
// browser goes to the login page.
func (s *Store) EndUserSessions(ctx context.Context, userID bson.ObjectID, actor string) (int, error) {
	var sessions []struct {
		ID string `bson:"_id"`
	}
	if err := findAll(ctx, s.db, CollSession, bson.D{e("userId", userID)},
		options.Find().SetProjection(bson.D{e("_id", 1)}), &sessions); err != nil {
		return 0, err
	}
	for _, ses := range sessions {
		if err := s.EndSession(ctx, ses.ID, actor); err != nil {
			return 0, fmt.Errorf("end the sessions of user %s: %w", userID.Hex(), err)
		}
	}
	return len(sessions), nil
}
