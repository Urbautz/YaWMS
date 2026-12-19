# YaWMS – Data Model

> Status: **Draft v0.2** · Last updated: 2026-12-19
> Source of truth: the JSON schema files in [server/schema/](../server/schema/). This document gives an overview.

---

## 1. Conventions

- **Collection names:** lowercase `<area>.<entity>` in the singular, e.g. `base.user`. Names must never differ only in case (Dad warns about such collections).
- **Strict validation:** every collection has a `$jsonSchema` validator with `validationLevel: strict`, `validationAction: error` and `additionalProperties: false`. The database rejects unknown fields and wrong types.
- **Standard fields on master data:** `_id` (ObjectId), `createdAt`, `updatedAt`, `version`. The store sets these; callers never do.
- **Business keys:** a unique `code`, uppercase (`^[A-Z0-9][A-Z0-9_.-]{0,31}$`), e.g. `FORKLIFT`, `FL-01`, `ADMIN`. References between collections use these codes.
- **References are checked in the domain layer.** `$jsonSchema` cannot check that a referenced role or device type exists.
- **No floating point** for quantities or weights: only `int`, `long` or `decimal`.

---

## 2. Schema files

Every collection is defined by a JSON file in `server/schema/collections/<name>.json`. The files are embedded into the binary, and Dad applies them at startup (§6).

```json
{
  "name": "base.device",                 // must equal the file name
  "version": 2,                          // raise on every change
  "changelog": ["v1: initial", "v2: JSON schema file; history enabled"],
  "history": true,                       // versioned: changes recorded in base.device.history
  "historyExclude": [],                  // fields never copied into the history (e.g. passwordHash)
  "jsonSchema": { "bsonType": "object", "required": [ … ], "additionalProperties": false, "properties": { … } },
  "indexes": [
    { "name": "code_unique", "keys": { "code": 1 }, "unique": true }
  ]
}
```
(Real JSON files have no comments; they are shown here for explanation only.)

- **Format:** the files are parsed as MongoDB Extended JSON (relaxed). Key order is kept exactly as written, which matters for compound index keys.
- **Typos fail:** unknown keys in a file or an index (e.g. `"histroy"`, `"uniqe"`) are rejected.
- **Index options:** `name`, `keys`, `unique`, `sparse`, `partialFilterExpression`.
- **History collections** are *not* defined one by one. `server/schema/history.json` is the single template for every `<name>.history` collection, which is generated for each file with `"history": true`.
- **Checked by `go test`:**
  - every required field is declared;
  - every pattern compiles;
  - every master-data collection is versioned and requires the standard fields;
  - every excluded field exists.

---

## 3. Versioning and history

Master data keeps **only the current state** in its collection, plus a full **history** next to it:

```
base.device           { _id: X, code: "FL-01", name: "Forklift 1", …, version: 6 }   ← always the current version
base.device.history   { docId: X, version: 1, op: "create", changedAt, changedBy, data: {…} }
                      …
                      { docId: X, version: 6, op: "update", changedAt, changedBy, data: {…} }
```

- **`version`:** 1 when created, +1 on every change. The unique `code` index guarantees exactly one current document per code.
- **The current version** is simply `base.device.findOne({ code: "FL-01" })`. Old versions exist only in the history collection.
- **Optimistic locking:** every update names the version it expects. If someone else changed the document in the meantime, the update fails with `ErrVersionConflict`; the client reloads and retries.

### 3.1 How history is recorded

All writes to versioned collections go through the store (`server/internal/store/versioned.go`):

| Method | Effect |
|--------|--------|
| `InsertVersioned(coll, doc, actor)` | Creates the document with version 1; history entry `op: "create"` |
| `UpdateVersioned(coll, id, expectedVersion, set, actor)` | `$set` + `version+1` + `updatedAt`, only if the version still matches; history entry `op: "update"` |
| `DeleteVersioned(coll, id, expectedVersion, actor)` | Removes the document; history entry `op: "delete"` with its last state |

- **One transaction:** the change and its history entry are written together. Either both happen or neither does; this is covered by an integration test. Transactions are why MongoDB must run as a replica set.
- **`actor`** says who made the change: `user:<name>`, `apikey:<code>`, `system:dad`, `cli:<os user>`. It always comes from the authenticated session, never from client input.
- **Excluded fields** (`historyExclude`, e.g. `passwordHash`) are never copied into the history. Instead, `redacted: ["passwordHash"]` records that the change set them.
- **The history is append-only.** The application never updates or deletes history entries.
- **Never edit versioned collections by hand** (mongosh, Compass). That bypasses the history, and nobody can detect it afterwards. Use the application or the `yawms` CLI.
- **Baseline:** when history recording starts on a collection that already holds documents, Dad writes one `op: "baseline"` entry per document, recording the state found at that moment.

### 3.2 Reading the history

| Question | Query |
|----------|-------|
| Current version | `base.device.findOne({ code: "FL-01" })` |
| Version *n* | `base.device.history.findOne({ docId, version: n })` |
| State at time *t* | `base.device.history.find({ docId, changedAt: { $lte: t } }).sort({ version: -1 }).limit(1)` |
| Everything a user changed | `….history.find({ changedBy: "user:admin" }).sort({ changedAt: -1 })` |

History indexes: `docId_version_unique`, `changedAt`, `changedBy_changedAt`.

### 3.3 What is not versioned this way

- `base.schema` is managed by Dad itself.
- Stock and other transactional data will use an **immutable ledger** of movements instead (TECH_STACK §8), so there the history *is* the data.

---

## 4. Collections

| Collection | Versioned | Schema version |
|------------|-----------|----------------|
| `base.schema` | no (managed by Dad) | 2 |
| `base.config` | yes | 2 |
| `base.devicetype` | yes | 3 |
| `base.device` | yes | 2 |
| `base.role` | yes | 2 |
| `base.user` | yes, `passwordHash` excluded | 3 |
| `<each versioned>.history` | (template `history.json`) | 1 |

### `base.schema`
The applied schema version of each collection: `_id` (collection name), `version`, `appliedAt`, `appliedBy`.

### `base.config`
A single document, `_id: "system"`.

| Field | Type | Default | Notes |
|-------|------|---------|-------|
| `purgeAllowed` | bool | **false** | Test tooling may purge the database only when this is true. Change it with `yawms config purge-allowed true\|false`; `true` is refused when `YAWMS_ENV=production`, and Dad warns if it is ever true in production. |
| `maxChildren.dad` | int 1–1,000 | 8 | Max Job Children run by Dad at once |
| `maxChildren.mum` | int 1–100,000 | 500 | Max session/API-key Children run by Mum at once |

### `base.user`
| Field | Type | Notes |
|-------|------|-------|
| `username` | string | Unique, **lowercase** `^[a-z0-9][a-z0-9._@-]{0,63}$` |
| `displayName` | string | optional |
| `passwordHash` | string | **argon2id hash in PHC format only** (RFC 9106 parameters); a plaintext password cannot be stored. Never copied into the history |
| `mustChangePassword` | bool | optional; the user must set a new password at the next login |
| `roles` | string[] | Role codes (`base.role`), no duplicates |
| `active` | bool | Inactive users cannot log in |

### `base.role`
| Field | Type | Notes |
|-------|------|-------|
| `code` | string | Unique, e.g. `ADMIN` |
| `name`, `description` | string | `description` optional |
| `permissions` | string[] | Access rights. **The model is still to be defined**; for now e.g. `inventory.read`, `inventory.*`, `*` |
| `allowedDeviceTypes` | string[] | Device type codes that users with this role may operate |

### `base.devicetype`
| Field | Type | Notes |
|-------|------|-------|
| `code` | string | Unique, e.g. `WEB`, `FORKLIFT` |
| `name`, `description` | string | `description` optional |
| `maxWeightKg` | int / long / decimal, > 0 | optional; omitted for types that carry no load, like `WEB` |
| `active` | bool | |

### `base.device`
| Field | Type | Notes |
|-------|------|-------|
| `code` | string | Unique, e.g. `FL-01` |
| `name`, `description` | string | `description` optional |
| `deviceType` | string | Device type code |
| `serialNumber` | string | optional |
| `active` | bool | |

---

## 5. Initial data

After the schema step, Dad creates these documents if they are missing (`store.Bootstrap`). It uses versioned inserts, so each new document gets a `create` history entry from `system:dad`. Existing documents are never changed.

| Collection | Document | Content |
|------------|----------|---------|
| `base.config` | `system` | `purgeAllowed: false`, `maxChildren: { dad: 8, mum: 500 }` |
| `base.devicetype` | `WEB` | Web client (browser on desktop, tablet or handheld), no `maxWeightKg` |
| `base.role` | `ADMIN` | permissions `["*"]`, allowedDeviceTypes `["WEB"]` |
| `base.user` | `admin` | role `ADMIN`, password **`wms`** (or `YAWMS_ADMIN_INITIAL_PASSWORD`), `mustChangePassword: true` |

**Security:**
- While `admin` still has its initial password, Dad logs a warning at every start, and an **error** in production.
- **Deactivate** `admin` instead of deleting it: a deleted `admin` is recreated with the initial password.

---

## 6. Startup

Dad runs these steps in order (`server/internal/dad`):

1. **Load the definitions** embedded from `server/schema`. A broken file stops Dad before it touches the database.
2. **Connect to MongoDB**, retrying with backoff while it is unreachable.
3. **Check the schema** (`store.CheckSchema`): does each collection exist, does its validator match the definition byte for byte, and which version is recorded in `base.schema`?
   - If any collection is **newer** than the binary, Dad **refuses to start** and changes nothing. An old binary can never downgrade a database.
4. **Update the schema** (`store.EnsureSchema`), in order: `base.schema` first, then by name, so each `.history` follows its main collection. For each collection:
   1. create it if missing, or update its validator (`collMod`);
   2. create its indexes;
   3. if its version increased, run its `UpgradeFunc` (§7) and record the new version.
   - A new history collection is backfilled with baseline entries.
   - A validator that differs at the *same* version (edited by hand, or a file edited without raising its version) is replaced, with a warning.
5. **Initial data** (§5).
6. **Load the system configuration** and log it, with warnings for `purgeAllowed` in production and for the default admin password.
7. **Run:** watch the connection. Later this is where Mum is supervised and jobs are scheduled.

`yawms dad -check` runs steps 1–3 and the configuration log, **without changing anything**. It exits with code `1` if the database is newer than the binary.

Only Dad changes the schema. Other commands, such as `yawms config`, and later Mum and the Children, check it and refuse to work on a database that is not up to date.

---

## 7. Changing a collection

1. Edit `server/schema/collections/<name>.json`, **raise `version`**, and add a `changelog` line.
2. If existing documents no longer fit (a new required field, a rename, a removed field, a changed index), add an `UpgradeFunc` for the collection in `server/internal/store/upgrades.go`:
   - it runs after the new validator is in place, with `from` = the old version;
   - it must leave every document valid;
   - it must be safe to run twice.
   Example: `upgradeConfig` (v2: adds `createdAt`, removes `updatedBy`).
3. Run `go test ./...` (and the integration tests, see DEV_SETUP.md).
4. Start Dad, or run `yawms dad -check` first to see what will change.

A **new collection** is a new file, normally with `"history": true`. A **new history format** is a change to `history.json`, which applies to all history collections.
