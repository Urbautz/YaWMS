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
go run ./cmd/yawms dad -check     # test the MongoDB connection, report, exit
go run ./cmd/yawms dad            # run Dad until Ctrl+C
go test ./...
go build -o bin/yawms.exe ./cmd/yawms
```

Exit codes: `0` ok · `1` runtime error (e.g. MongoDB unreachable with `-check`) · `2` usage or configuration error.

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

## Database schema and dev settings

On first start, Dad creates all collections, their validators and indexes, plus the default `base.config` document (see [DATA_MODEL.md](DATA_MODEL.md)).

A new database always starts with `purgeAllowed: false`. On a **local development database only**, enable purging for the test tooling with:

```javascript
// mongosh "mongodb://127.0.0.1:27017/YaWMS?replicaSet=rs0"
db.getCollection("base.config").updateOne(
  { _id: "system" },
  { $set: { purgeAllowed: true, updatedAt: new Date(), updatedBy: "dev setup" }, $inc: { version: 1 } })
```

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
