# YaWMS – Development Setup

## Prerequisites

| Tool | Version | Notes |
|------|---------|-------|
| Go | 1.27+ | `go version` |
| MongoDB | 8.0+ (dev machine: 9.0) | Must run as a **replica set** (see below) |
| mongosh | current | Only needed for the one-time replica set setup: `winget install MongoDB.Shell` |
| Node.js | 26 LTS | Builds the web front end (`web/`); not needed at runtime |

## Configuration (.env)

```powershell
Copy-Item .env.example .env   # in the repository root, then edit .env
```

- `.env` is git-ignored and holds your real settings and secrets. `.env.example` is checked in, documents every variable, and **must never contain secrets**.
- Variables set in the real environment override `.env`. This is handy for a quick test: `$env:YAWMS_LOG_LEVEL='debug'`.
- The binary looks for `.env` in the current directory, then in parent directories up to the repository root. `YAWMS_ENV_FILE` points it to a different file.
- The MongoDB URI is treated as a secret: it is only ever logged with the password masked.

## Run

The binary embeds the built web front end, so build `web/` first: once after cloning, and again after every change in `web/`. Without it the server does not compile (`pattern dist: no matching files found`).

```powershell
cd web
npm ci                            # once, and after package.json changes
npm run build                     # type check (tsc), then bundle into web/dist (esbuild)
cd ..
```

```powershell
cd server
go run ./cmd/yawms dad -check     # report connection and schema status, change nothing
go build -o bin/yawms.exe ./cmd/yawms
.\bin\yawms.exe dad              # update schema + initial data, start Mum, run until Ctrl+C
.\bin\yawms.exe stop             # from a second terminal: stop Dad, Mum and all Children
go run ./cmd/testreset            # purge the database, then run Dad only, without Mum (see "Dev settings")
go test ./...                     # unit tests (no database needed)
```

Exit codes: `0` ok · `1` runtime error (e.g. MongoDB unreachable, or the database is newer than the binary) · `2` usage or configuration error.

### Running the whole system

`yawms dad` starts **Mum**, which serves HTTP on `YAWMS_HTTP_ADDR` (default `http://127.0.0.1:8080`). Every browser session gets its own **Child** process. The Child serves the web front end from `web/dist` (embedded into the binary): while the session is not logged in, that is the login page. Sign in as `admin` (password: `YAWMS_ADMIN_INITIAL_PASSWORD`, default `wms`). After login the user changes the password if `mustChangePassword` is set, then chooses warehouse, role and device (PROCESS_MODEL.md §5); then the app opens, with the main menu on top. A private window or `curl` without cookies gets a new session and a new Child. Logged-in sessions are stored in `sys.session`, so restarting YaWMS keeps them.

Login from the command line (the cookie jar keeps the session):

```powershell
curl.exe -c jar.txt -b jar.txt -H "Content-Type: application/json" -d '{\"username\":\"admin\",\"password\":\"wms\"}' http://127.0.0.1:8080/login
curl.exe -b jar.txt http://127.0.0.1:8080/
# the steps after login, through the interim JSON API (until GraphQL exists)
curl.exe -b jar.txt -H "Content-Type: application/json" -d '{\"currentPassword\":\"wms\",\"newPassword\":\"<new password>\"}' http://127.0.0.1:8080/api/password
curl.exe -b jar.txt http://127.0.0.1:8080/api/session/options
curl.exe -b jar.txt -H "Content-Type: application/json" -d '{\"warehouse\":\"WH1\",\"role\":\"ADMIN\"}' http://127.0.0.1:8080/api/session/selection
```

### Web front end

- `web/src/`: TypeScript (strict) and CSS. `web/public/`: files copied as is (HTML, icons). The HTML of a logged-in session's pages are Go templates (`{{.Name}}` etc.), filled by the Child. `web/build.mjs` bundles both into `web/dist/` (git-ignored).
- `npm run build` type checks with `tsc --noEmit`, then builds minified. `npm run check` only type checks. `npm run watch` rebuilds `dist/` on every change in `src/` (readable, with source maps), but the binary still has to be rebuilt to pick it up.
- `web/` is also a tiny Go module (`web/embed.go`) only so the server can embed `dist/`: `go:embed` cannot reach outside the server module. `server/go.mod` points to it with a `replace` directive.

- Dad and Mum keep each other alive: kill either one (Task Manager, `Stop-Process`) and the other restarts it within one heartbeat. Mum's Children stop when Mum dies.
- **Ctrl+C** in Dad's terminal stops everything, exactly like `yawms stop`. Mum runs detached, so stopping only Dad is not possible: Mum would restart it.
- All processes log to the terminal where Dad was started (`role=dad|mum|child`).
- Use the **built binary** rather than `go run` for this: Dad and Mum restart each other from the binary's path, and `go run` deletes its temporary binary when it exits.
- A second `yawms dad` or `yawms mum` refuses to start while one is running (lease in `sys.process`).

### What happens at startup

On every start, Dad applies the schema files from `server/schema` to the database:
- it creates collections, validators, indexes and history collections;
- it runs data upgrades;
- it creates the initial documents (`base.config`, the `WEB` device type, the `ADMIN` role, the own company `OWN`, the warehouse `WH1` "Warehouse 1", and the `admin` user with password `wms` and access to all warehouses and companies). `OWN` and `WH1` get a placeholder address (country `ZZ`); Dad warns until the real one is entered.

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

### Fresh start: `testreset`

```powershell
go run ./cmd/testreset
```

`testreset` **drops the whole configured database** (`YAWMS_MONGO_DB`), then runs Dad on it, which creates the schema and the initial data again and keeps running until Ctrl+C.

- It purges only if `base.config` says `purgeAllowed: true`, and never when `YAWMS_ENV=production`. Otherwise it stops with an error and deletes nothing.
- A database it purged is created purgeable again, so you can run it repeatedly. A database that was already empty is created with `purgeAllowed: false`, as by plain `yawms dad`; allow it once with the command above.
- To reset a different database for a test, override the name for one run: `$env:YAWMS_MONGO_DB = "yawms_test_x"; go run ./cmd/testreset`.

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
