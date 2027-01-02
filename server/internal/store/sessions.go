package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

// Logged-in browser sessions (sys.session, docs/DATA_MODEL.md). Mum creates
// a document at login and deletes it at logout and expiry; MongoDB deletes
// it too once expiresAt has passed (TTL index). The session's Child records
// the password change and the selection of warehouse, role and device.
//
// sys.session is runtime state, not master data: it has no history and is
// written directly.

// Session is one document in sys.session.
type Session struct {
	TokenHash          string        `bson:"_id"` // HashSessionToken of the cookie value
	SessionID          string        `bson:"sessionId"`
	UserID             bson.ObjectID `bson:"userId"`
	Username           string        `bson:"username"`
	DisplayName        string        `bson:"displayName,omitempty"`
	MustChangePassword bool          `bson:"mustChangePassword"`
	Warehouse          *CodeName     `bson:"warehouse,omitempty"`
	Role               *CodeName     `bson:"role,omitempty"`
	Device             *CodeName     `bson:"device,omitempty"`
	// Company is the company chosen; code AnyCompany (with no name) for any
	// of the user's. nil: chosen before companies were, counts as any.
	Company    *CodeName  `bson:"company,omitempty"`
	SelectedAt *time.Time `bson:"selectedAt,omitempty"`
	Host       string     `bson:"host"`
	RemoteAddr string     `bson:"remoteAddr"`
	UserAgent  string     `bson:"userAgent,omitempty"`
	CreatedAt  time.Time  `bson:"createdAt"`
	LastSeenAt time.Time  `bson:"lastSeenAt"`
	ExpiresAt  time.Time  `bson:"expiresAt"`
}

// CodeName names a master data document by its code, with the name it had
// when it was chosen.
type CodeName struct {
	Code string `bson:"code" json:"code"`
	Name string `bson:"name" json:"name"`
}

// Selection is what the user works with in a session.
type Selection struct {
	// Warehouse is the warehouse the user works in; code AllWarehouses (name
	// ""): all the user may work in.
	Warehouse CodeName
	Role      CodeName
	Device    *CodeName // nil: no device
	// Company is the company the user works for; code AnyCompany (name ""):
	// all the user may work for.
	Company CodeName
}

// AnyCompany reports whether the user works for any of the user's
// companies, not for one.
func (s Selection) AnyCompany() bool { return s.Company.Code == "" || s.Company.Code == AnyCompany }

// HashSessionToken returns the _id under which a session token is stored.
// Only the hash is stored, so read access to the database does not reveal
// usable tokens.
func HashSessionToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// maxUserAgent is the longest User-Agent stored (the schema allows 500).
const maxUserAgent = 500

// CreateSession inserts s. CreatedAt, LastSeenAt and ExpiresAt must be set.
func CreateSession(ctx context.Context, db *mongo.Database, s Session) error {
	if len(s.UserAgent) > maxUserAgent {
		s.UserAgent = s.UserAgent[:maxUserAgent]
	}
	s.CreatedAt, s.LastSeenAt, s.ExpiresAt = millis(s.CreatedAt), millis(s.LastSeenAt), millis(s.ExpiresAt)
	if _, err := db.Collection(CollSession).InsertOne(ctx, s); err != nil {
		return fmt.Errorf("create session %s: %w", s.SessionID, err)
	}
	return nil
}

// FindSessionByToken returns the session with the given token hash, or
// ErrNotFound if there is none or it has expired. (The TTL monitor deletes
// expired documents only about once a minute.)
func FindSessionByToken(ctx context.Context, db *mongo.Database, tokenHash string) (Session, error) {
	return findSession(ctx, db, bson.D{e("_id", tokenHash)})
}

// FindSessionByID returns the session with the given public id, or
// ErrNotFound if there is none or it has expired.
func FindSessionByID(ctx context.Context, db *mongo.Database, sessionID string) (Session, error) {
	return findSession(ctx, db, bson.D{e("sessionId", sessionID)})
}

func findSession(ctx context.Context, db *mongo.Database, filter bson.D) (Session, error) {
	var s Session
	filter = append(filter, e("expiresAt", bson.D{e("$gt", nowMillis())}))
	err := db.Collection(CollSession).FindOne(ctx, filter).Decode(&s)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return s, ErrNotFound
	}
	if err != nil {
		return s, fmt.Errorf("read session: %w", err)
	}
	return s, nil
}

// TouchSession records activity: lastSeenAt and the new expiresAt.
func TouchSession(ctx context.Context, db *mongo.Database, tokenHash string, lastSeen, expires time.Time) error {
	_, err := db.Collection(CollSession).UpdateOne(ctx, bson.D{e("_id", tokenHash)},
		bson.D{e("$set", bson.D{e("lastSeenAt", millis(lastSeen)), e("expiresAt", millis(expires))})})
	if err != nil {
		return fmt.Errorf("touch session: %w", err)
	}
	return nil
}

// DeleteSession removes a session (logout, expiry). A missing session is not an error.
func DeleteSession(ctx context.Context, db *mongo.Database, tokenHash string) error {
	if _, err := db.Collection(CollSession).DeleteOne(ctx, bson.D{e("_id", tokenHash)}); err != nil {
		return fmt.Errorf("delete session: %w", err)
	}
	return nil
}

// SetSessionPasswordChanged clears mustChangePassword of a session.
func SetSessionPasswordChanged(ctx context.Context, db *mongo.Database, sessionID string) error {
	return updateSession(ctx, db, sessionID, bson.D{e("$set", bson.D{e("mustChangePassword", false)})})
}

// SetSessionSelection records the session's warehouse, role and device.
func SetSessionSelection(ctx context.Context, db *mongo.Database, sessionID string, sel Selection) error {
	company := sel.Company
	if company.Code == "" {
		company = CodeName{Code: AnyCompany}
	}
	set := bson.D{e("warehouse", sel.Warehouse), e("role", sel.Role), e("company", company), e("selectedAt", nowMillis())}
	update := bson.D{}
	if sel.Device != nil {
		set = append(set, e("device", *sel.Device))
	} else {
		update = append(update, e("$unset", bson.D{e("device", "")}))
	}
	return updateSession(ctx, db, sessionID, append(bson.D{e("$set", set)}, update...))
}

func updateSession(ctx context.Context, db *mongo.Database, sessionID string, update bson.D) error {
	res, err := db.Collection(CollSession).UpdateOne(ctx, bson.D{e("sessionId", sessionID)}, update)
	if err != nil {
		return fmt.Errorf("update session %s: %w", sessionID, err)
	}
	if res.MatchedCount == 0 {
		return ErrNotFound
	}
	return nil
}

// millis truncates t to what MongoDB stores, so values read back compare equal.
func millis(t time.Time) time.Time { return t.UTC().Truncate(time.Millisecond) }

// Warehouses returns the warehouses a session with sel works in, for the
// user's warehouses (base.user warehouses): the one chosen, if the user may
// still work in it; with AllWarehouses all of the user's. [AccessAll]: all.
func (sel Selection) Warehouses(user []string) []string {
	all := slices.Equal(user, []string{AccessAll})
	switch {
	case sel.Warehouse.Code == AllWarehouses:
		return append([]string{}, user...)
	case all || slices.Contains(user, sel.Warehouse.Code):
		return []string{sel.Warehouse.Code}
	}
	return []string{}
}
