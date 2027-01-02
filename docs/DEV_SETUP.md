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
.\bin\yawms.exe dad -init        # once on a new database: update schema, write the initial data, start Mum
.\bin\yawms.exe dad              # every later start: update schema, start Mum, run until Ctrl+C
.\bin\yawms.exe stop             # from a second terminal: stop Dad, Mum and all Children
go run ./cmd/testreset            # purge the database, then run Dad only, without Mum (see "Dev settings")
go test ./...                     # unit tests (no database needed)
```

Exit codes: `0` ok · `1` runtime error (e.g. MongoDB unreachable, or the database is newer than the binary) · `2` usage or configuration error.

### Running the whole system

`yawms dad` starts **Mum**, which serves HTTP on `YAWMS_HTTP_ADDR` (default `http://127.0.0.1:8080`). Every browser session gets its own **Child** process. The Child serves the web front end from `web/dist` (embedded into the binary): while the session is not logged in, that is the login page. Sign in as `admin` (password: `YAWMS_ADMIN_INITIAL_PASSWORD`, default `wms`). After login the user changes the password if `mustChangePassword` is set, then chooses warehouse, role, company and device (PROCESS_MODEL.md §5); then the app opens, with the main menu on top. A private window or `curl` without cookies gets a new session and a new Child. Logged-in sessions are stored in `sys.session`, so restarting YaWMS keeps them.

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
- All processes log to the terminal where Dad was started (`role=dad|mum|child`). Every request and job also has an entry in the database, with its request, response, times and errors: **System › Logs** in the app (`sys.logs`, DATA_MODEL.md). The `requestId` of a terminal line finds its entry. With `YAWMS_LOG_LEVEL=debug`, the entries also have the MongoDB commands.
- Use the **built binary** rather than `go run` for this: Dad and Mum restart each other from the binary's path, and `go run` deletes its temporary binary when it exits.
- A second `yawms dad` or `yawms mum` refuses to start while one is running (lease in `sys.process`).

### What happens at startup

On every start, Dad applies the schema files from `server/schema` to the database:
- it creates collections, validators, indexes and history collections;
- it runs data upgrades;
- it creates the initial documents (`base.config`, the `WEB` device type, the `ADMIN` role, the own company `OWN`, the warehouse `WH1` "Warehouse 1", and the `admin` user with password `wms` and access to all warehouses and companies). `OWN` and `WH1` get a placeholder address (country `ZZ`); Dad warns until the real one is entered.

The exact sequence is in [DATA_MODEL.md §6](DATA_MODEL.md#6-startup). On an empty database, the first start with `-init` sets everything up; nothing has to be prepared by hand.

### Tests

`go test ./...` runs the unit tests. They need no database.

Every test that needs MongoDB is a step of a `yawmstest` test (next section):
- `Test1`: item master data end to end, through a test instance: 5 customers, 3 warehouses with a user each, 3000 items seeded by 6 seeders at once, and 3 master data clerks working through the tasks in parallel.
- `Proc`: the process records (leases, stop flag, loop signal).
- `Store`: versioned writes, history, upgrades, the initial data, own collections, and the users' own data.
- `Logs`: the transaction log and its cleanup, with an instance.
- `Lists`: the list engine, the system lists, rules, scope and workflows.

`Proc`, `Store` and `Lists` run in-process, and each of their steps gets a new database. Run all of them before a commit:

```powershell
.\server\bin\yawmstest.exe -test all
```

### Scenario tests: `yawmstest`

`server\bin\yawmstest.exe` (built by `build.ps1`) runs the scenario tests in `server/yawmstest/tests/*.json`. Each test gets a database of its own, `yawmstest_<test>`. Most tests also get an instance of `server\bin\yawms.exe` on that database, on port 8793. The steps work through that instance's HTTP API, as the users and roles they name, the way the browser does. Your own instance and database are never touched.

```powershell
.\server\bin\yawmstest.exe -list                    # the tests
.\server\bin\yawmstest.exe -list Test1              # the steps of Test1
.\server\bin\yawmstest.exe -test Test1              # run one test (or -test all)
.\server\bin\yawmstest.exe -test Test1 -b step3     # pause before step3
.\server\bin\yawmstest.exe -drop -test all          # drop the databases kept by failed runs
```

Flags:
- `-b <step>`: a breakpoint. Repeat the flag or give a comma list; `setup` is a step too.
- `-port`: another port for the test instance.
- `-keep`: never drop the database.
- `-noopen`: do not open the report.
- `-dir`: the folder of the test files.
- `-out`: the folder of the reports.
- `-yawms`: another `yawms.exe`.

The MongoDB URI is `YAWMS_TEST_MONGO_URI` if set, else `YAWMS_MONGO_URI` from `.env`. The runner refuses to work when `YAWMS_ENV=production`.

A test runs only once at a time. A second run of it, and `-drop`, are refused while it runs (a lock file in the temp folder, with the pid of the run), and so is a run on a database where a yawms instance is still alive.

**A run**:
1. The test database is dropped if it is there, then created with the schema and the initial data. It is purgeable.
2. `yawms.exe dad` starts on it.
3. The step `setup` changes `admin`'s password to the test's one, and creates the test's roles and users. Each user logs in with its temporary password and sets its own.
4. The steps run in order.
5. The report `server/testresults/<test>-<time>/report.html` opens in the browser. It has the runtime, checks and metrics of every step, and the error with the request and the answer. The instance's log is next to it.
6. Every user of the test gets the password `yawms`. The instance keeps running, so you can sign in to it (the report links it, with the logins), until you answer *Delete database … and stop the instance? [y/n]*. Then it is stopped, and the database is dropped (`y`) or kept (`n`). With `-keep`, Enter stops it and the database is kept. Without a terminal (input piped), nothing is asked: the instance stops at once, and the database of a passed test is dropped if the test says `dropOnSuccess`; after a failure it is kept.

**Breakpoints**: before a breakpoint step the run pauses and shows the instance's URL and the test logins. At the prompt:
- Enter runs on to the next breakpoint.
- A later step's name runs on to that step.
- `q` aborts; the database is kept.

**A test file**:

```json
{ "name": "Test1", "description": "…", "dropOnSuccess": true,
  "records": [{ "list": "base.warehouse", "values": { "code": "WH2", "name": "Warehouse 2", "address.locality": "Hamburg", … } }],
  "roles": [{ "code": "MASTERDATA", "name": "Master data", "permissions": ["mas.*:*"], "allowedDeviceTypes": ["WEB"] }],
  "users": [{ "username": "admin", "password": "Test-admin-1" },
            { "username": "wh2clerk", "password": "Test-wh2-1", "roles": ["MASTERDATA"], "warehouses": ["WH2"], "companies": ["CUST2", "CUST3"] }],
  "steps": [{ "name": "step3", "title": "Seed items", "action": "seedItems",
              "params": { "files": ["Test1-items/WH2-1.json"], "workers": 2 } }] }
```

- `instance` (default `true`): `false` runs the steps in-process on the database, without yawms.exe.
- `freshDatabase: "step"` (only without an instance): every step gets a new database of its own, `yawmstest_<test>_<step>`.
- `database`: what a new database holds. `initial` (the default) has the schema and the initial data, `schema` only the schema, and `empty` nothing. A step of a test with `schema` or `empty` sets up what it needs.
- `records` are created by `admin` in the step `setup`, before the roles and users, so users can name the warehouses and companies among them.
- Users other than `admin` get all warehouses and companies unless `warehouses` or `companies` say otherwise.
- A session selects the warehouse *All* for a user of more than one warehouse (`WH1` while it is the only one), otherwise the user's warehouse, then the step's role and the company *Any* (all companies the user may work for). The session of `admin` selects again after `records`.

**Item files** (`tests/Test1-items/*.json`) hold the items to create, one per line: `{"user", "role", "items": [{"case", "nesting", "huts", "values", "measures"}]}`. `case` is `full`, `noMeasures` (the measures are saved later, by the client task) or `noHU` (the HU types are assigned later); `huts` are the HU types the item gets; `values` are saved at creation, `measures` at creation too unless the case is `noMeasures`. `checkItems` compares every item with its file.

**Actions** are Go code in `server/yawmstest` (`register` in `actions_*.go`). The order of the steps, their users, roles and params are in the file and need no rebuild. Actions so far:

| Action | Does |
|---|---|
| `purge` | `store.PurgeObjects`, then checks that `base.*` is unchanged and everything else is empty |
| `addProperty` | Adds an own property to a collection (`params`: `collection`, `property` as in `base.collection`) |
| `configureWorkflow` | Assigns steps of a workflow to roles (`assign`), changes steps (`change`), adds steps (`addSteps`) |
| `createRecords` | Creates records (`records: [{list, values}]`) and checks each as stored |
| `seedItemTypes` | The starting tree of the item types, through the list |
| `seedItems` | Creates the items of the item files (`files`, relative to the test file), and assigns the HU types of the full ones. Each file has a seeder of its own with `workers` sessions, as the file's `user` and `role`; all seeders start at the same moment |
| `checkItems` | The items and their HU types as generated |
| `checkWorkflows`, `checkWorkflowsDone` | The run of every item and its steps, as `expect` says per case; no tasks left (`noTasks`) |
| `completeMeasures`, `assignHUTypes` | Work through the client tasks of My tasks: save the measures, assign the HU types. The `users` (with `workers` sessions each) work at once, down the same list, so they race for the tasks; every task must be completed exactly once |
| `waitAutomatic` | Waits until no automatic (*Update object*) step of the workflow is open, then checks as `checkWorkflows` |
| `logs.requests`, `logs.rights`, `logs.cleanup` | The transaction log: what is logged and that no password is in it, the menu point and its right, the cyclic cleanup (takes up to 90 s, as it waits for a cycle of 1 minute) |
| `proc.*`, `store.*`, `list.*` | The former Go integration tests, one step each (`actions_proc.go`, `store_*.go`, `list_*.go`). They use the testing API of Go (`t.Errorf`, `t.Run` …) through `TB`. A failed assertion is a failed check of the step. |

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

`testreset` **drops the whole configured database** (`YAWMS_MONGO_DB`), then runs Dad on it with `-init`, which creates the schema and the initial data again and keeps running until Ctrl+C.

- It purges only if `base.config` says `purgeAllowed: true`, and never when `YAWMS_ENV=production`. Otherwise it stops with an error and deletes nothing.
- A database it purged is created purgeable again, so you can run it repeatedly. A database that was already empty is created with `purgeAllowed: false`, as by `yawms dad -init`; allow it once with the command above.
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
