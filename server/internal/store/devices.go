package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// Which session works with which device (docs/DATA_MODEL.md, base.device).
//
// Choosing a device claims it: its status becomes in_use. Signing out,
// choosing another device and the end of the session release it: it becomes
// parked, unless someone changed its status meanwhile.
//
// Only one session has a device at a time. A device that another session
// has can be taken over if that session belongs to the same user, or had no
// request for DeviceIdleLimit: that session is ended. Otherwise the device
// is busy. A device that is in use without a session (the session expired,
// or the status was set by hand) is free.

// The system values of base.device status (schema/collections/base.device.json).
const (
	DeviceParked      = "parked"
	DeviceInUse       = "in_use"
	DeviceDefective   = "defective"
	DeviceMaintenance = "maintenance"
)

// DeviceIdleLimit is how long a session must have been idle before another
// user can take its device.
const DeviceIdleLimit = time.Hour

// ActorMum identifies changes made by Mum: devices released when a session ends.
const ActorMum = "system:mum"

// deviceStatus returns the rules of base.device status.
func (s *Store) deviceStatus() StatusRules { return s.defs[CollDevice].Statuses["status"] }

// claimable reports whether a device with this status can be chosen, and
// which status it gets then.
func claimable(rules StatusRules, status string) (next string, ok bool) {
	switch rules.Behaves(status) {
	case DeviceInUse:
		return status, true
	case DeviceParked:
		return DeviceInUse, rules.Allows(status, DeviceInUse)
	}
	return "", false
}

// deviceSessions returns the sessions other than sessionID that have one of
// the devices.
func deviceSessions(ctx context.Context, db *mongo.Database, sessionID string, devices []string) ([]Session, error) {
	if len(devices) == 0 {
		return nil, nil
	}
	var out []Session
	err := findAll(ctx, db, CollSession, bson.D{
		e("device.code", bson.D{e("$in", devices)}),
		e("sessionId", bson.D{e("$ne", sessionID)}),
		e("expiresAt", bson.D{e("$gt", nowMillis())}),
	}, options.Find(), &out)
	return out, err
}

// yields reports whether the session gives its device up to the user.
func (s Session) yields(userID bson.ObjectID, now time.Time) bool {
	return s.UserID == userID || now.Sub(s.LastSeenAt) >= DeviceIdleLimit
}

// SelectWorkplace records sel in the session. It releases the device the
// session had and claims the new one, ending the sessions that yield it, all
// in one transaction.
//
// Errors: ErrNotFound if the session is gone, a *SelectionError if the
// device is busy or can no longer be chosen.
func (s *Store) SelectWorkplace(ctx context.Context, sessionID string, userID bson.ObjectID, sel Selection, actor string) error {
	if _, err := s.versioned(CollDevice, actor); err != nil {
		return err
	}
	return s.inTransaction(ctx, func(ctx context.Context) error {
		cur, err := FindSessionByID(ctx, s.db, sessionID)
		if err != nil {
			return err
		}
		had := ""
		if cur.Device != nil {
			had = cur.Device.Code
		}
		want := ""
		if sel.Device != nil {
			want = sel.Device.Code
		}
		if had != "" && had != want {
			if err := s.releaseDevice(ctx, sessionID, had, actor); err != nil {
				return err
			}
		}
		if want != "" {
			if err := s.claimDevice(ctx, sessionID, userID, want, had == want, actor); err != nil {
				return err
			}
		}
		return SetSessionSelection(ctx, s.db, sessionID, sel)
	})
}

type deviceState struct {
	ID      bson.ObjectID `bson:"_id"`
	Status  string        `bson:"status"`
	Version int64         `bson:"version"`
}

func (s *Store) findDevice(ctx context.Context, code string) (deviceState, error) {
	var d deviceState
	err := s.db.Collection(CollDevice).FindOne(ctx, bson.D{e("code", code)},
		options.FindOne().SetProjection(bson.D{e("status", 1), e("version", 1)})).Decode(&d)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return d, ErrNotFound
	}
	if err != nil {
		return d, fmt.Errorf("read device %s: %w", code, err)
	}
	return d, nil
}

func (s *Store) setDeviceStatus(ctx context.Context, d *deviceState, status, actor string) error {
	if d.Status == status {
		return nil
	}
	v, err := s.updateOne(ctx, s.defs[CollDevice], d.ID, d.Version, bson.D{e("status", status)}, nil, nowMillis(), actor)
	if err != nil {
		return err
	}
	d.Status, d.Version = status, v
	return nil
}

// claimDevice is part of SelectWorkplace, inside its transaction. mine: the
// session has the device already.
func (s *Store) claimDevice(ctx context.Context, sessionID string, userID bson.ObjectID, code string, mine bool, actor string) error {
	d, err := s.findDevice(ctx, code)
	if errors.Is(err, ErrNotFound) {
		return &SelectionError{Field: "device", Reason: "invalid"}
	}
	if err != nil {
		return err
	}
	others, err := deviceSessions(ctx, s.db, sessionID, []string{code})
	if err != nil {
		return err
	}
	now := time.Now()
	for _, o := range others {
		if !o.yields(userID, now) {
			return &SelectionError{Field: "device", Reason: "inUse", By: o.Username}
		}
	}
	for _, o := range others {
		if err := DeleteSession(ctx, s.db, o.TokenHash); err != nil {
			return err
		}
	}
	rules := s.deviceStatus()
	next, ok := claimable(rules, d.Status)
	if !ok {
		return &SelectionError{Field: "device", Reason: "invalid"}
	}
	if d.Status == DeviceInUse && !mine {
		// Left over from another session: reset it first, so the history
		// shows that it changed hands.
		if err := s.setDeviceStatus(ctx, &d, DeviceParked, actor); err != nil {
			return err
		}
	}
	return s.setDeviceStatus(ctx, &d, next, actor)
}

// releaseDevice parks the device that the session gives up, inside a
// transaction. A device whose status is no longer in_use, that another
// session has, or that is gone stays as it is.
func (s *Store) releaseDevice(ctx context.Context, sessionID, code, actor string) error {
	d, err := s.findDevice(ctx, code)
	if errors.Is(err, ErrNotFound) || err == nil && d.Status != DeviceInUse {
		return nil
	}
	if err != nil {
		return err
	}
	others, err := deviceSessions(ctx, s.db, sessionID, []string{code})
	if err != nil || len(others) > 0 {
		return err
	}
	return s.setDeviceStatus(ctx, &d, DeviceParked, actor)
}

// EndSession removes a session (logout, expiry) and releases its device. A
// missing session is not an error.
func (s *Store) EndSession(ctx context.Context, tokenHash, actor string) error {
	err := s.inTransaction(ctx, func(ctx context.Context) error {
		var ses Session
		err := s.db.Collection(CollSession).FindOneAndDelete(ctx, bson.D{e("_id", tokenHash)}).Decode(&ses)
		if errors.Is(err, mongo.ErrNoDocuments) {
			return nil
		}
		if err != nil {
			return err
		}
		if ses.Device == nil {
			return nil
		}
		return s.releaseDevice(ctx, ses.SessionID, ses.Device.Code, actor)
	})
	if err != nil {
		return fmt.Errorf("end session: %w", err)
	}
	return nil
}

// EndedSessions returns those of the token hashes that have no session any
// more: another user or session took over their device, or they expired.
func EndedSessions(ctx context.Context, db *mongo.Database, hashes []string) ([]string, error) {
	if len(hashes) == 0 {
		return nil, nil
	}
	var found []struct {
		ID string `bson:"_id"`
	}
	if err := findAll(ctx, db, CollSession, bson.D{e("_id", bson.D{e("$in", hashes)})},
		options.Find().SetProjection(bson.D{e("_id", 1)}), &found); err != nil {
		return nil, err
	}
	alive := make(map[string]bool, len(found))
	for _, f := range found {
		alive[f.ID] = true
	}
	var out []string
	for _, h := range hashes {
		if !alive[h] {
			out = append(out, h)
		}
	}
	return out, nil
}
