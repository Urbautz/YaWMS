package store

import (
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// Collection names. Lowercase "<area>.<entity>" in the singular.
const (
	CollSchema     = "base.schema"
	CollConfig     = "base.config"
	CollUser       = "base.user"
	CollRole       = "base.role"
	CollDeviceType = "base.devicetype"
	CollDevice     = "base.device"
)

// Patterns for business keys.
const (
	// codePattern: role, device type and device codes, e.g. "ADMIN", "FORKLIFT", "FL-01".
	codePattern = `^[A-Z0-9][A-Z0-9_.-]{0,31}$`
	// usernamePattern: lowercase, so uniqueness is case-insensitive; e-mail style names are allowed.
	usernamePattern = `^[a-z0-9][a-z0-9._@-]{0,63}$`
	// passwordHashPattern accepts only an argon2id hash in PHC format, so a
	// plaintext password can never be stored by mistake.
	passwordHashPattern = `^\$argon2id\$v=19\$m=[0-9]+,t=[0-9]+,p=[0-9]+\$[A-Za-z0-9+/]+={0,2}\$[A-Za-z0-9+/]+={0,2}$`
	// permissionPattern is deliberately loose until the permission model is
	// defined, e.g. "inventory.read", "inventory.*", "*".
	permissionPattern = `^[a-z*][a-zA-Z0-9.*:_-]{0,99}$`
)

// Collections returns every collection Dad maintains, in the order they are
// ensured. base.schema comes first because it records the versions of all
// the others. The rest follow their references: devices refer to device
// types, roles refer to device types, and users refer to roles.
func Collections() []Collection {
	return []Collection{
		schemaRegistry(),
		configCollection(),
		deviceTypeCollection(),
		deviceCollection(),
		roleCollection(),
		userCollection(),
	}
}

func schemaRegistry() Collection {
	return Collection{
		Name:    CollSchema,
		Version: 1,
		Schema: object("Applied schema version of each YaWMS collection (written by Dad only)",
			[]string{"_id", "version", "appliedAt", "appliedBy"},
			e("_id", str("Collection name", 1, 120)),
			e("version", integer("Applied schema version", 1, 1_000_000)),
			e("appliedAt", date("When this version was applied")),
			e("appliedBy", str("Process and binary version that applied it", 1, 200)),
		),
	}
}

func configCollection() Collection {
	return Collection{
		Name:    CollConfig,
		Version: 1,
		Schema: object("System-wide configuration: a single document with _id \"system\"",
			[]string{"_id", "purgeAllowed", "maxChildren", "updatedAt", "updatedBy", "version"},
			e("_id", enum("Always \"system\"", SystemConfigID)),
			e("purgeAllowed", boolean("Whether test tooling may purge this database. Must be false in production.")),
			e("maxChildren", object("Upper limits for Child processes (docs/PROCESS_MODEL.md)",
				[]string{"dad", "mum"},
				e("dad", integer("Max Job Children run by Dad at once", 1, 1_000)),
				e("mum", integer("Max session/API-key Children run by Mum at once", 1, 100_000)),
			)),
			e("updatedAt", date("When the configuration was last changed")),
			e("updatedBy", str("Who changed it last", 1, 200)),
			e("version", integer("Optimistic-locking counter", 1, 1<<62)),
		),
		Seed: seedSystemConfig,
	}
}

func roleCollection() Collection {
	return Collection{
		Name:    CollRole,
		Version: 1,
		Schema: object("Role: a set of access rights and the device types its users may operate",
			required("code", "name", "permissions", "allowedDeviceTypes"),
			props(
				e("code", pattern("Unique role code, e.g. ADMIN", codePattern)),
				e("name", str("Display name", 1, 100)),
				e("description", str("Optional description", 0, 1000)),
				e("permissions", set("Access rights (model to be defined)", pattern("Permission", permissionPattern))),
				e("allowedDeviceTypes", set("Codes of device types (base.devicetype) users with this role may operate",
					pattern("Device type code", codePattern))),
			)...,
		),
		Indexes: []mongo.IndexModel{
			{Keys: bson.D{e("code", 1)}, Options: options.Index().SetName("code_unique").SetUnique(true)},
		},
	}
}

// userCollection history:
//
//	v1: initial
//	v2: optional mustChangePassword (set for the bootstrapped admin user)
func userCollection() Collection {
	return Collection{
		Name:    CollUser,
		Version: 2,
		Schema: object("User account for local login",
			required("username", "passwordHash", "roles", "active"),
			props(
				e("username", pattern("Unique login name, lowercase", usernamePattern)),
				e("displayName", str("Optional display name", 1, 100)),
				e("passwordHash", pattern("argon2id hash in PHC format; never plaintext", passwordHashPattern)),
				e("mustChangePassword", boolean("The user must set a new password at the next login")),
				e("roles", set("Codes of the user's roles (base.role)", pattern("Role code", codePattern))),
				e("active", boolean("Inactive users cannot log in")),
			)...,
		),
		Indexes: []mongo.IndexModel{
			{Keys: bson.D{e("username", 1)}, Options: options.Index().SetName("username_unique").SetUnique(true)},
			{Keys: bson.D{e("roles", 1)}, Options: options.Index().SetName("roles")},
		},
	}
}

// deviceTypeCollection history:
//
//	v1: initial
//	v2: maxWeightKg optional, for device types that carry no load (e.g. WEB)
func deviceTypeCollection() Collection {
	return Collection{
		Name:    CollDeviceType,
		Version: 2,
		Schema: object("Warehouse device type, e.g. web client, forklift, pallet jack, reach truck",
			required("code", "name", "active"),
			props(
				e("code", pattern("Unique device type code, e.g. FORKLIFT", codePattern)),
				e("name", str("Display name", 1, 100)),
				e("description", str("Optional description", 0, 1000)),
				e("maxWeightKg", positiveNumber("Maximum load in kg (int, long or decimal; no double); omitted for types that carry no load")),
				e("active", boolean("Inactive types cannot be assigned to new devices")),
			)...,
		),
		Indexes: []mongo.IndexModel{
			{Keys: bson.D{e("code", 1)}, Options: options.Index().SetName("code_unique").SetUnique(true)},
		},
	}
}

func deviceCollection() Collection {
	return Collection{
		Name:    CollDevice,
		Version: 1,
		Schema: object("A physical warehouse device, e.g. forklift FL-01",
			required("code", "name", "deviceType", "active"),
			props(
				e("code", pattern("Unique device code, e.g. FL-01", codePattern)),
				e("name", str("Display name", 1, 100)),
				e("deviceType", pattern("Code of the device type (base.devicetype)", codePattern)),
				e("serialNumber", str("Optional manufacturer serial number", 1, 100)),
				e("description", str("Optional description", 0, 1000)),
				e("active", boolean("Inactive devices cannot be used")),
			)...,
		),
		Indexes: []mongo.IndexModel{
			{Keys: bson.D{e("code", 1)}, Options: options.Index().SetName("code_unique").SetUnique(true)},
			{Keys: bson.D{e("deviceType", 1)}, Options: options.Index().SetName("deviceType")},
		},
	}
}
