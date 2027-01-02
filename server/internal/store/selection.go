package store

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"
	"unicode/utf8"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"github.com/Urbautz/YaWMS/server/internal/password"
)

// What a logged-in user works with: after login the user chooses a
// warehouse (or, with more than one, all of the user's warehouses), a role
// and a company (or any of the user's companies), and a device if the role
// operates devices. The
// choice is recorded in the session (sys.session) and, as the next login's
// preselection, in the user (base.user lastSelection).

// User holds the fields of a base.user document that a session needs.
type User struct {
	ID                 bson.ObjectID     `bson:"_id"`
	Username           string            `bson:"username"`
	DisplayName        string            `bson:"displayName,omitempty"`
	PasswordHash       string            `bson:"passwordHash"`
	MustChangePassword bool              `bson:"mustChangePassword,omitempty"`
	Roles              []string          `bson:"roles"`
	Warehouses         []string          `bson:"warehouses"`
	Companies          []string          `bson:"companies"`
	LastSelection      *LastSelection    `bson:"lastSelection,omitempty"`
	Preferences        *Preferences      `bson:"preferences,omitempty"`
	Favorites          []string          `bson:"favorites,omitempty"`
	Scratchpad         []ScratchpadEntry `bson:"scratchpad,omitempty"`
	ListDefaults       []ListDefault     `bson:"listDefaults,omitempty"`
	Active             bool              `bson:"active"`
	Version            int64             `bson:"version"`
}

// LastSelection is base.user lastSelection.
type LastSelection struct {
	// Warehouse is a warehouse code, or AllWarehouses.
	Warehouse string `bson:"warehouse"`
	Role      string `bson:"role"`
	Device    string `bson:"device,omitempty"`
	// Company is a company code, or AnyCompany; "": not chosen yet (before
	// companies were chosen), which counts as AnyCompany.
	Company string    `bson:"company,omitempty"`
	At      time.Time `bson:"at"`
}

// AnyCompany as the chosen company: the user works for all of the companies
// the user may work for, not for one of them.
const AnyCompany = AccessAll

// AllWarehouses as the chosen warehouse: the user works in all of the
// user's warehouses. Only with more than one.
const AllWarehouses = AccessAll

// FindUserByID reads a user, or returns ErrNotFound.
func FindUserByID(ctx context.Context, db *mongo.Database, id bson.ObjectID) (User, error) {
	var u User
	err := db.Collection(CollUser).FindOne(ctx, bson.D{e("_id", id)}).Decode(&u)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return u, ErrNotFound
	}
	if err != nil {
		return u, fmt.Errorf("read user %s: %w", id.Hex(), err)
	}
	return u, nil
}

// RoleOption is a role the user can choose.
type RoleOption struct {
	Code        string   `json:"code"`
	Name        string   `json:"name"`
	DeviceTypes []string `json:"deviceTypes"` // allowedDeviceTypes
}

// DeviceOption is a device the user can choose.
type DeviceOption struct {
	Code       string `json:"code"`
	Name       string `json:"name"`
	DeviceType string `json:"deviceType"`
	// InUseBy is the user whose active session has the device: it cannot be
	// chosen (devices.go). "": it can.
	InUseBy string `json:"inUseBy,omitempty"`
}

// SelectionOptions are the choices a user has after login.
type SelectionOptions struct {
	Warehouses []CodeName     `json:"warehouses"` // active warehouses the user may work in (with two or more AllWarehouses is possible too)
	Companies  []CodeName     `json:"companies"`  // active companies the user may work for (AnyCompany is always possible too)
	Roles      []RoleOption   `json:"roles"`      // the user's roles
	Devices    []DeviceOption `json:"devices"`    // parked devices and those in use, of active types that any of the roles may operate
}

// SelectionOptions reads the choices of u in the session sessionID, each
// sorted by code.
func (s *Store) SelectionOptions(ctx context.Context, u User, sessionID string) (SelectionOptions, error) {
	db := s.db
	var o SelectionOptions
	byCode := options.Find().SetSort(bson.D{e("code", 1)})

	whFilter := bson.D{e("active", true)}
	if !slices.Equal(u.Warehouses, []string{AccessAll}) {
		whFilter = append(whFilter, e("code", bson.D{e("$in", nonNil(u.Warehouses))}))
	}
	if err := findAll(ctx, db, CollWarehouse, whFilter, byCode.SetProjection(bson.D{e("code", 1), e("name", 1)}), &o.Warehouses); err != nil {
		return o, err
	}
	coFilter := bson.D{e("active", true)}
	if !slices.Equal(u.Companies, []string{AccessAll}) {
		coFilter = append(coFilter, e("code", bson.D{e("$in", nonNil(u.Companies))}))
	}
	if err := findAll(ctx, db, CollCompany, coFilter, byCode, &o.Companies); err != nil {
		return o, err
	}

	var roles []struct {
		Code        string   `bson:"code"`
		Name        string   `bson:"name"`
		DeviceTypes []string `bson:"allowedDeviceTypes"`
	}
	if err := findAll(ctx, db, CollRole, bson.D{e("code", bson.D{e("$in", nonNil(u.Roles))})},
		options.Find().SetSort(bson.D{e("code", 1)}), &roles); err != nil {
		return o, err
	}
	var types []string
	for _, r := range roles {
		o.Roles = append(o.Roles, RoleOption{Code: r.Code, Name: r.Name, DeviceTypes: nonNil(r.DeviceTypes)})
		for _, t := range r.DeviceTypes {
			if !slices.Contains(types, t) {
				types = append(types, t)
			}
		}
	}

	if len(types) > 0 {
		var activeTypes []struct {
			Code string `bson:"code"`
		}
		if err := findAll(ctx, db, CollDeviceType, bson.D{e("code", bson.D{e("$in", types)}), e("active", true)},
			options.Find().SetProjection(bson.D{e("code", 1)}), &activeTypes); err != nil {
			return o, err
		}
		codes := make([]string, 0, len(activeTypes))
		for _, t := range activeTypes {
			codes = append(codes, t.Code)
		}
		if len(codes) > 0 {
			rules := s.deviceStatus()
			statuses := []string{}
			for _, v := range rules.Keys() {
				if _, ok := claimable(rules, v); ok {
					statuses = append(statuses, v)
				}
			}
			if err := findAll(ctx, db, CollDevice, bson.D{e("deviceType", bson.D{e("$in", codes)}), e("status", bson.D{e("$in", statuses)})},
				options.Find().SetSort(bson.D{e("code", 1)}).SetProjection(bson.D{e("code", 1), e("name", 1), e("deviceType", 1)}),
				&o.Devices); err != nil {
				return o, err
			}
			if err := markBusy(ctx, db, u, sessionID, o.Devices); err != nil {
				return o, err
			}
		}
	}
	o.Warehouses, o.Companies, o.Roles, o.Devices = nonNil(o.Warehouses), nonNil(o.Companies), nonNil(o.Roles), nonNil(o.Devices)
	return o, nil
}

// markBusy sets InUseBy of the devices that another user's session has.
func markBusy(ctx context.Context, db *mongo.Database, u User, sessionID string, devices []DeviceOption) error {
	codes := make([]string, len(devices))
	for i, d := range devices {
		codes[i] = d.Code
	}
	sessions, err := deviceSessions(ctx, db, sessionID, codes)
	if err != nil {
		return err
	}
	now := time.Now()
	for _, ses := range sessions {
		if ses.yields(u.ID, now) {
			continue
		}
		for i := range devices {
			if devices[i].Code == ses.Device.Code {
				devices[i].InUseBy = ses.Username
			}
		}
	}
	return nil
}

func findAll(ctx context.Context, db *mongo.Database, coll string, filter bson.D, opts *options.FindOptionsBuilder, out any) error {
	cur, err := db.Collection(coll).Find(ctx, filter, opts)
	if err != nil {
		return fmt.Errorf("read %s: %w", coll, err)
	}
	if err := cur.All(ctx, out); err != nil {
		return fmt.Errorf("read %s: %w", coll, err)
	}
	return nil
}

func nonNil[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

// DevicesFor returns the devices that the role with the given code may operate.
func (o SelectionOptions) DevicesFor(role string) []DeviceOption {
	i := slices.IndexFunc(o.Roles, func(r RoleOption) bool { return r.Code == role })
	if i < 0 {
		return nil
	}
	var out []DeviceOption
	for _, d := range o.Devices {
		if slices.Contains(o.Roles[i].DeviceTypes, d.DeviceType) {
			out = append(out, d)
		}
	}
	return out
}

// SelectionError says which choice is not allowed.
type SelectionError struct {
	Field  string // "warehouse", "role", "device" or "company"
	Reason string // "invalid" (not one of the options), "required" or "inUse"
	By     string // inUse: the user who has the device
}

func (e *SelectionError) Error() string { return e.Field + ": " + e.Reason }

// Resolve checks a choice against the options and returns it with names.
// A device is required if the role may operate devices and at least one
// such device is free; otherwise there must be none.
func (o SelectionOptions) Resolve(warehouse, role, device string) (Selection, error) {
	var sel Selection
	i := slices.IndexFunc(o.Warehouses, func(w CodeName) bool { return w.Code == warehouse })
	switch {
	case warehouse == AllWarehouses && len(o.Warehouses) > 1:
		sel.Warehouse = CodeName{Code: AllWarehouses}
	case i < 0:
		return sel, &SelectionError{Field: "warehouse", Reason: reason(warehouse)}
	default:
		sel.Warehouse = o.Warehouses[i]
	}
	j := slices.IndexFunc(o.Roles, func(r RoleOption) bool { return r.Code == role })
	if j < 0 {
		return sel, &SelectionError{Field: "role", Reason: reason(role)}
	}
	sel.Role = CodeName{Code: o.Roles[j].Code, Name: o.Roles[j].Name}

	devices := o.DevicesFor(role)
	free := slices.ContainsFunc(devices, func(d DeviceOption) bool { return d.InUseBy == "" })
	switch {
	case device == "" && free:
		return sel, &SelectionError{Field: "device", Reason: "required"}
	case device != "":
		k := slices.IndexFunc(devices, func(d DeviceOption) bool { return d.Code == device })
		if k < 0 {
			return sel, &SelectionError{Field: "device", Reason: "invalid"}
		}
		if by := devices[k].InUseBy; by != "" {
			return sel, &SelectionError{Field: "device", Reason: "inUse", By: by}
		}
		sel.Device = &CodeName{Code: devices[k].Code, Name: devices[k].Name}
	}
	return sel, nil
}

// Company checks the chosen company: one of the options, or AnyCompany (also
// for "": nothing chosen).
func (o SelectionOptions) Company(code string) (CodeName, error) {
	if code == "" || code == AnyCompany {
		return CodeName{Code: AnyCompany}, nil
	}
	i := slices.IndexFunc(o.Companies, func(c CodeName) bool { return c.Code == code })
	if i < 0 {
		return CodeName{}, &SelectionError{Field: "company", Reason: "invalid"}
	}
	return o.Companies[i], nil
}

func reason(code string) string {
	if code == "" {
		return "required"
	}
	return "invalid"
}

// SaveLastSelection records sel as the user's lastSelection (versioned, with
// history), unless it is the same as the stored one.
func (s *Store) SaveLastSelection(ctx context.Context, userID bson.ObjectID, sel Selection, actor string) error {
	last := LastSelection{Warehouse: sel.Warehouse.Code, Role: sel.Role.Code, Company: sel.Company.Code, At: nowMillis()}
	if last.Company == "" {
		last.Company = AnyCompany
	}
	if sel.Device != nil {
		last.Device = sel.Device.Code
	}
	return s.updateUser(ctx, userID, actor, func(u User) (bson.D, error) {
		if p := u.LastSelection; p != nil && p.Warehouse == last.Warehouse && p.Role == last.Role && p.Device == last.Device && p.Company == last.Company {
			return nil, nil
		}
		return bson.D{e("lastSelection", last)}, nil
	})
}

// ErrWrongPassword means the current password given for a change is wrong.
var ErrWrongPassword = errors.New("the current password is wrong")

// PasswordPolicyError means a new password is not allowed.
type PasswordPolicyError struct {
	Reason    string // "tooShort", "tooLong" or "unchanged"
	MinLength int
}

func (e *PasswordPolicyError) Error() string {
	switch e.Reason {
	case "tooShort":
		return fmt.Sprintf("the new password must have at least %d characters", e.MinLength)
	case "tooLong":
		return fmt.Sprintf("the new password must not be longer than %d bytes", password.MaxLength)
	}
	return "the new password must differ from the current one"
}

// CheckNewPassword applies the password policy: at least minLength
// characters, at most password.MaxLength bytes, different from current.
func CheckNewPassword(current, next string, minLength int) error {
	switch {
	case utf8.RuneCountInString(next) < minLength:
		return &PasswordPolicyError{Reason: "tooShort", MinLength: minLength}
	case len(next) > password.MaxLength:
		return &PasswordPolicyError{Reason: "tooLong", MinLength: minLength}
	case next == current:
		return &PasswordPolicyError{Reason: "unchanged", MinLength: minLength}
	}
	return nil
}

// ChangePassword sets a new password for the user and clears
// mustChangePassword (versioned; the hash never enters the history). It
// returns ErrWrongPassword or a *PasswordPolicyError if the change is refused.
func (s *Store) ChangePassword(ctx context.Context, userID bson.ObjectID, current, next string, actor string) error {
	cfg, err := LoadSystemConfig(ctx, s.db)
	if err != nil {
		return err
	}
	return s.updateUser(ctx, userID, actor, func(u User) (bson.D, error) {
		ok, err := password.Verify(current, u.PasswordHash)
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, ErrWrongPassword
		}
		if err := CheckNewPassword(current, next, cfg.PasswordMinLength); err != nil {
			return nil, err
		}
		hash, err := password.Hash(next)
		if err != nil {
			return nil, err
		}
		return bson.D{e("passwordHash", hash), e("mustChangePassword", false)}, nil
	})
}

// updateUser reads the user, lets change compute the fields to set (nil: no
// change) and writes them versioned. On a version conflict it reads again
// and retries a few times.
func (s *Store) updateUser(ctx context.Context, id bson.ObjectID, actor string, change func(User) (bson.D, error)) error {
	for attempt := 0; ; attempt++ {
		u, err := FindUserByID(ctx, s.db, id)
		if err != nil {
			return err
		}
		set, err := change(u)
		if err != nil || len(set) == 0 {
			return err
		}
		_, err = s.UpdateVersioned(ctx, CollUser, id, u.Version, set, actor)
		if !errors.Is(err, ErrVersionConflict) || attempt == 2 {
			return err
		}
	}
}
