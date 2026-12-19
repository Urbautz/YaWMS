# YaWMS – Development Setup

## Prerequisites

| Tool | Version | Notes |
|------|---------|-------|
| Go | 1.27+ | `go version` |
| MongoDB | 8.0+ (dev machine: 9.0) | Must run as a **replica set** (see below) |
| mongosh | current | Only needed for the one-time replica set setup: `winget install MongoDB.Shell` |
| Node.js | 26 LTS | Later, for the web build |

## Configuration (.env)

```powershell
Copy-Item .env.example .env   # in the repository root, then edit .env
```

- `.env` is git-ignored and holds your real settings and secrets. `.env.example` is checked in, documents every variable, and **must never contain secrets**.
- Variables set in the real environment override `.env`. This is handy for a quick test: `$env:YAWMS_LOG_LEVEL='debug'`.
- The binary looks for `.env` in the current directory, then in parent directories up to the repository root. `YAWMS_ENV_FILE` points it to a different file.
- The MongoDB URI is treated as a secret: it is only ever logged with the password masked.

## Run

```powershell
cd server
go run ./cmd/yawms dad -check     # report connection and schema status, change nothing
go run ./cmd/yawms dad            # update schema + initial data, then run until Ctrl+C
go test ./...                     # unit tests (no database needed)
go build -o bin/yawms.exe ./cmd/yawms
```

Exit codes: `0` ok · `1` runtime error (e.g. MongoDB unreachable, or the database is newer than the binary) · `2` usage or configuration error.

### What happens at startup

On every start, Dad applies the schema files from `server/schema` to the database:
- it creates collections, validators, indexes and history collections;
- it runs data upgrades;
- it creates the initial documents (`base.config`, the `WEB` device type, the `ADMIN` role, the `admin` user with password `wms`).

The exact sequence is in [DATA_MODEL.md §6](DATA_MODEL.md#6-startup). On an empty database, the first start sets everything up; nothing has to be prepared by hand.

### Integration tests

The tests for versioned writes and history need a real MongoDB replica set. They run only when `YAWMS_TEST_MONGO_URI` is set. Each test creates its own throwaway database (`yawms_test_<n>`) and drops it afterwards, so the `YaWMS` database is never touched.

```powershell
$env:YAWMS_TEST_MONGO_URI = "mongodb://127.0.0.1:27017/?replicaSet=rs0"
go test ./...
```

## Convert the local MongoDB to a single-node replica set

Transactions and change streams only work on a replica set. A single node is enough for development. Run these steps once, in an **administrator** PowerShell:

1. Add this to `C:\Program Files\MongoDB\Server\9.0\bin\mongod.cfg`:
   ```yaml
   replication:
     replSetName: rs0
   ```
2. Restart the service:
   ```powershell
   Restart-Service MongoDB
   ```
3. Initiate the replica set:
   ```powershell
   mongosh "mongodb://127.0.0.1:27017/?directConnection=true" --eval "rs.initiate({_id: 'rs0', members: [{_id: 0, host: '127.0.0.1:27017'}]})"
   ```
4. In `.env`, set `YAWMS_MONGO_URI=mongodb://127.0.0.1:27017/?replicaSet=rs0`
5. Check it: `go run ./cmd/yawms dad -check` should now report `topology="replica set rs0"`.

Existing data (e.g. the `YaWMS` database) is kept.

## Dev settings

A new database always starts with `purgeAllowed: false`. On a **local development database only**, allow the test tooling to purge it:

```powershell
go run ./cmd/yawms config purge-allowed true    # recorded in base.config.history as cli:<your user>
```

`true` is refused when `YAWMS_ENV=production`.

> **Do not edit YaWMS collections by hand** (mongosh, Compass). Changes made that way bypass the history and version checks. Use the application or the `yawms` CLI.

## Optional: enable authentication locally

Development works without auth because MongoDB only listens on `127.0.0.1`. To mirror production:

1. Create the users:
   ```javascript
   // mongosh
   use admin
   db.createUser({ user: "admin", pwd: passwordPrompt(), roles: ["root"] })
   db.createUser({ user: "yawms", pwd: passwordPrompt(), roles: [{ role: "readWrite", db: "YaWMS" }] })
   ```
2. A replica set with auth needs a keyfile. Create one and set `security.keyFile` and `security.authorization: enabled` in `mongod.cfg`.
3. Put the credentials in `.env` only, with the password URL-encoded:
   `mongodb://yawms:<password>@127.0.0.1:27017/?authSource=admin&replicaSet=rs0`
