# YaWMS – Data Model

> Status: **Draft v0.1** · Last updated: 2026-12-19 · Source of truth: [server/internal/store/collections.go](../server/internal/store/collections.go)

This document gives an overview. The Go definitions are authoritative: every collection is validated by a strict `$jsonSchema`, so the database rejects anything that doesn't match.

## 1. Conventions

- **Collection names:** lowercase `<area>.<entity>` in the singular, e.g. `base.user`. Names must never differ only in case (Dad warns about such collections).
- **Strict validation:** every collection uses `validationLevel: strict`, `validationAction: error` and `additionalProperties: false`. Unknown fields are rejected.
- **Standard fields on master data:** `_id` (ObjectId), `createdAt`, `updatedAt`, `version` (optimistic locking, ≥ 1).
- **Business keys:** a unique `code`, uppercase (`^[A-Z0-9][A-Z0-9_.-]{0,31}$`), e.g. `FORKLIFT`, `FL-01`, `ADMIN`. References between collections use these codes.
- **References are checked in the domain layer.** `$jsonSchema` cannot check that a referenced role or device type exists.
- **No floating point** for quantities or weights: only `int`, `long` or `decimal`.

## 2. Collections

### `base.schema` (managed by Dad)
The applied schema version of each collection.

| Field | Type | Notes |
|-------|------|-------|
| `_id` | string | Collection name |
| `version` | int | Applied version |
| `appliedAt` | date | |
| `appliedBy` | string | e.g. `yawms dad 1.4.0` |

### `base.config`
A single document, `_id: "system"`. Dad creates it with defaults if it is missing and never overwrites existing values.

| Field | Type | Default | Notes |
|-------|------|---------|-------|
| `purgeAllowed` | bool | **false** | Test tooling may purge the database only when this is true. It must stay false in production; Dad warns if it is true while `YAWMS_ENV=production`. |
| `maxChildren.dad` | int 1–1,000 | 8 | Max Job Children run by Dad at once |
| `maxChildren.mum` | int 1–100,000 | 500 | Max session/API-key Children run by Mum at once |
| `updatedAt`, `updatedBy`, `version` | | | Who changed it last; optimistic locking |

### `base.user`
| Field | Type | Notes |
|-------|------|-------|
| `username` | string | Unique, **lowercase** `^[a-z0-9][a-z0-9._@-]{0,63}$`, so uniqueness is case-insensitive |
| `displayName` | string | optional |
| `passwordHash` | string | **argon2id hash in PHC format only** (`internal/password`, RFC 9106 parameters: 64 MiB, t=3, p=4). The validator rejects anything else, so a plaintext password cannot be stored |
| `mustChangePassword` | bool | optional; the user must set a new password at the next login (v2) |
| `roles` | string[] | Role codes (`base.role`), no duplicates |
| `active` | bool | Inactive users cannot log in |

Indexes: `username_unique`, `roles`.

### `base.role`
| Field | Type | Notes |
|-------|------|-------|
| `code` | string | Unique, e.g. `ADMIN` |
| `name`, `description` | string | `description` optional |
| `permissions` | string[] | Access rights. **The model is still to be defined**; for now e.g. `inventory.read`, `inventory.*`, `*` |
| `allowedDeviceTypes` | string[] | Device type codes (`base.devicetype`) that users with this role may operate |

Indexes: `code_unique`.

### `base.devicetype`
Kinds of clients and warehouse equipment, e.g. web client, forklift, pallet jack, reach truck.

| Field | Type | Notes |
|-------|------|-------|
| `code` | string | Unique, e.g. `WEB`, `FORKLIFT` |
| `name`, `description` | string | `description` optional |
| `maxWeightKg` | int / long / decimal, > 0 | Maximum load in kg. Optional since v2: omitted for types that carry no load, like `WEB` |
| `active` | bool | |

Indexes: `code_unique`.

### `base.device`
The individual pieces of equipment.

| Field | Type | Notes |
|-------|------|-------|
| `code` | string | Unique, e.g. `FL-01` |
| `name`, `description` | string | `description` optional |
| `deviceType` | string | Device type code (`base.devicetype`) |
| `serialNumber` | string | optional |
| `active` | bool | |

Indexes: `code_unique`, `deviceType`.

## 3. Initial data

After the schema check, Dad creates the following on every start, **but only if it is missing** (`store.Bootstrap`). Existing documents are never changed, so an administrator's edits are kept.

| Collection | Document | Content |
|------------|----------|---------|
| `base.devicetype` | `WEB` | Web client (browser on desktop, tablet or handheld), no `maxWeightKg` |
| `base.role` | `ADMIN` | permissions `["*"]`, allowedDeviceTypes `["WEB"]` |
| `base.user` | `admin` | role `ADMIN`, password **`wms`** (or `YAWMS_ADMIN_INITIAL_PASSWORD`), `mustChangePassword: true` |

**Security:**
- While `admin` still has its initial password, Dad logs a warning at every start, and an **error** in production.
- `YAWMS_ADMIN_INITIAL_PASSWORD` replaces the publicly known default before the first start.
- **Deactivate** `admin` (`active: false`) instead of deleting it. A deleted `admin` is recreated with the initial password on the next start.

## 4. How the schema is maintained

On every start, **Dad** runs `store.EnsureSchema`:

1. It compares each definition with the database: does the collection exist, does the validator match byte for byte, and what version is recorded in `base.schema`?
2. If any collection's recorded version is **higher** than the binary's, Dad **refuses to start** and changes nothing. An old binary can never downgrade a database.
3. Missing collections are created. Outdated validators are updated with `collMod`, and indexes are created.
4. If the version increased, the collection's `Upgrade` function migrates existing data, and the new version is recorded.
5. Seeds run, for example the default `base.config` document.

A validator that was changed by hand while the version is unchanged ("drift") is restored, with a warning.

`yawms dad -check` shows the same comparison without changing anything. It exits with code `1` if the database is newer than the binary.

### Changing a collection

1. Edit its definition in `collections.go` and **increase `Version`**.
2. If existing documents no longer fit (a new required field, a rename, a changed index), write an `Upgrade` function that brings them in line. It runs after the new validator is in place.
3. Run `go test ./...`. The definition test checks that every required field is declared and every pattern compiles.
