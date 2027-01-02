# YaWMS – Process Model

> Status: **Draft v0.2** · Last updated: 2026-12-30 · Related: [TECH_STACK.md](TECH_STACK.md)

YaWMS ships as **one Go binary**, but at runtime it runs as a small family of OS processes with fixed roles:

| Role | Count | Job in one sentence |
|------|-------|---------------------|
| **Dad** | 1 | Watches Mum, creates recurring jobs, and spawns Children to work through the background job queue. |
| **Mum** | 1 per host | Watches Dad, handles login, spawns one Child per session / API key, and forwards web requests to it. |
| **Child** | many | Does the real data processing: GraphQL requests for one session or API key, or background jobs. Sleeps when idle; gets new work or is terminated. |
| Launcher | 1 | Technical helper (`yawms start`): starts Dad, reaps orphaned processes, forwards shutdown signals. No business logic. |

All roles come from the same binary and are selected by subcommand: `yawms start | dad | mum | child`.

---

## 1. Why processes, not just goroutines

- **Isolation.** A crash, memory leak or runaway query in one user's Child cannot take down other users or the background jobs.
- **Killable work.** A stuck session or job can be terminated cleanly. Go cannot kill a goroutine from outside.
- **Clear accounting.** CPU and memory are visible per session, per API client and per job queue (admin screen, OS tools).
- **Hard limits.** Each Child can get its own memory limit (`GOMEMLIMIT`, later cgroups / Windows Job Objects).
- **Least privilege.** A session Child serves exactly **one** principal, so a bug cannot mix up two users' data inside one process.

The cost is more memory and more database connections than a single process would need; see §9.

---

## 2. Overview

```
                        ┌────────────────────┐
                        │ Launcher           │  yawms start: starts Dad,
                        │ (PID 1 in Docker)  │  reaps orphans, forwards signals
                        └─────────┬──────────┘
                                  │ starts
              ┌─────────────┐     ▼     ┌─────────────┐
   HTTPS ────►│     Mum     │◄─────────►│     Dad     │
              │ login, HTTP │  watch    │ schedules,  │
              │ routing     │  each     │ job queue   │
              └──────┬──────┘  other    └──────┬──────┘
     spawns, proxies │                         │ spawns, assigns jobs
        ┌────────────┼────────────┐           ┌┴───────────┐
        ▼            ▼            ▼           ▼            ▼
   ┌─────────┐  ┌─────────┐  ┌─────────┐ ┌─────────┐  ┌─────────┐
   │ Child   │  │ Child   │  │ Child   │ │ Child   │  │ Child   │
   │ session │  │ session │  │ API key │ │ queue:  │  │ queue:  │
   │ A       │  │ B       │  │ ERP     │ │ default │  │ print   │
   └─────────┘  └─────────┘  └─────────┘ └─────────┘  └─────────┘
        all processes ──► MongoDB (data, sessions, jobs, heartbeats, leases)
```

At startup the Launcher starts **Dad**. Dad finds no Mum and starts one. From then on the two keep each other alive.

**Implemented so far:** Dad ⇄ Mum supervision with heartbeats and leases (§6), `yawms stop`, and Mum's HTTP front door with one session Child per browser session, reached through the reverse proxy. Login with local accounts (password, argon2id) and logout (§4). Cyclic workflow triggers with job Children (§7.2), and the transaction log (§8.4). Not yet implemented: the Launcher (`yawms start`), OIDC and API keys, the warm pool, the job queue (§7.1), `/readyz`, `/metrics`.

---

## 3. Dad

**At startup** (implemented; details in [DATA_MODEL.md §6](DATA_MODEL.md#6-startup)):
1. Load the embedded schema files.
2. Connect to MongoDB.
3. Bring the database schema up to date. Dad refuses to start if the database is newer than the binary.
4. Create the initial documents (configuration, `WEB`, `ADMIN`, `admin`).
5. Load the system configuration. Dad is the **only** process that changes the schema.

**Responsibilities while running**

1. **Watch Mum.** Start Mum after startup; if Mum is gone, start a new one (§6). *(implemented)*
2. **Recurring jobs.** Start the cyclic workflow triggers that are due, each in a job Child (§7.2). *(implemented)*
3. **Background job queue.** Watch `jobs` for queued work. For each queue, spawn Job Children up to that queue's limit, assign jobs to sleeping Children, and terminate Children that have been idle too long (§7.1).
4. **Housekeeping.** Purge expired sessions, finished jobs past retention, and stale process records.

Dad does **not** serve HTTP or run business logic itself.

---

## 4. Mum

**Responsibilities**

1. **Watch Dad**, mirroring Dad's check on Mum (§6). *(implemented)*
2. **HTTP front door.** Mum owns the public port. It serves the embedded web app, `/login`, `/logout`, the OIDC callback, `/healthz`, `/readyz` and `/metrics` itself.
3. **Authentication.** Mum checks passwords (argon2id), OIDC and API keys, and creates and ends sessions. Sessions are stored in MongoDB, so a Mum restart logs nobody out.
4. **Child per session / API key**
   - **On login:** bind a Child to the new session, taking a pre-started spare from the warm pool so login stays fast.
   - **On an API key's first request:** bind a Child to that key. An idle API-key Child is terminated after `YAWMS_APIKEY_CHILD_IDLE`; the next request binds a new one.
   - **On logout, session expiry or admin revoke:** terminate the session's Child.
5. **Request forwarding.** Every authenticated `/graphql` request (HTTP and WebSocket) is reverse-proxied to the principal's Child using stdlib `httputil.ReverseProxy`. If the Child has died, Mum binds a new one and the request is retried once if it is safe to retry (§8.3).
6. **Warm pool.** Mum keeps `YAWMS_WARM_CHILDREN` (default 2) unbound Children started and sleeping, ready to be bound.

**Current state** (`server/internal/mum`): Mum listens on `YAWMS_HTTP_ADDR` and serves `/healthz`, `/login` and `/logout` itself. For any other request it looks up the session by the `yawms_session` cookie (HttpOnly, SameSite=Lax). An unknown or missing cookie creates a new, **anonymous** session. Mum starts a Child for the session on its first request, or again if the Child has died, then forwards the request to that Child. An anonymous session's Child serves only the login page. A session idle for `YAWMS_SESSION_IDLE_TIMEOUT` expires and its Child is stopped. When `maxChildren.mum` Children are running, a new session gets `503`.

**Login** (`login.go`): `POST /login` with JSON `{username, password}`.
- Only same-origin JSON requests are accepted (Go's `http.CrossOriginProtection`, plus `Content-Type: application/json`, which an HTML form on another site cannot send).
- Mum reads the user from `base.user` (the username is trimmed and lowercased) and verifies the argon2id hash. At most 4 checks run at once, because each needs 64 MiB.
- An unknown user, a wrong password and an inactive user all get the same `401`. They take the same time too: for an unknown user Mum checks a dummy hash. So neither the answer nor its timing shows which usernames exist.
- Failed attempts are limited per username (5) and per client address (20) within 15 minutes (`429` with `Retry-After`). A successful login clears the username's count.
- On success Mum creates a **new** session with a new token, bound to the user, and ends the anonymous session and its Child. A token known before login is worthless afterwards (no session fixation), and a Child that served anonymous requests never serves a user. The next request starts a Child bound to the user (`bind` carries `userId`, `username`, `displayName`).
- Before the cookie is set, Mum stores the session in **`sys.session`** (only the SHA-256 of the token, plus user, `mustChangePassword`, client and expiry; DATA_MODEL.md). If MongoDB cannot store it, the login fails with `503` and no cookie.
- `POST /logout` (same rules) deletes the session document, parks the session's device, then ends the session and its Child.

**Sessions** (`session.go`): Mum keeps the logged-in sessions in memory and in `sys.session`.
- Every request refreshes the session's idle time; the document's `lastSeenAt`/`expiresAt` is written at most once a minute, in the background. A TTL index deletes expired documents even if no Mum is running.
- After a Mum restart, a cookie that is not in memory is looked up in `sys.session` by its hash. The session is restored only if the user still exists and is active; otherwise the document is deleted and the client gets a new anonymous session. So a Mum restart logs nobody out.
- When a session ends (logout, expiry), its device goes back to `parked`, if it is still in use (DATA_MODEL.md, *base.device*).
- A Child can end **another** session: choosing a device that a session has held for more than an hour without a request deletes that session's document. Mum notices missing documents at its next heartbeat and ends those sessions with their Children (`dropEnded`).
- Every forwarded request passes the same cross-origin check as `/login`, so the Child's JSON API needs no CSRF token.

**After login** (the session's Child, §5): the user may have to change the password (`mustChangePassword`), then chooses warehouse, role and device, and only then gets the app.
---

## 5. Child

The Child contains all domain logic: GraphQL resolvers, domain rules, MongoDB access and job handlers. There is one implementation, which runs in one of three **kinds** set when the Child is bound:

| Kind | Bound to | Spawned by | Work | Ends when |
|------|----------|------------|------|-----------|
| `session` | exactly one login session | Mum | GraphQL requests and subscriptions of that session (parallel requests from the same browser are fine) | logout, session expiry, admin kill, Mum gone |
| `apikey` | exactly one API key | Mum | GraphQL requests of that integration | idle timeout, key revoked, admin kill, Mum gone |
| `job` | one queue (e.g. `default`, `print`, `reports`) | Dad | one job at a time, then the next | idle longer than the queue keep-alive, admin kill, Dad gone |

**Lifecycle**

```
 spawn ──► starting ──► sleeping ◄──────► busy
                        (unbound or idle)   (request / job)
                            │
                            └──► stopping ──► exit
             (shutdown message, idle timeout, parent gone, fatal error)
```

- **Sleeping** means the Child is blocked waiting for work. It holds no locks, and its MongoDB pool shrinks to its minimum (`maxIdleTime`).
- **A Child never outlives its parent.** If the control channel (stdin) reaches EOF, the Child stops at once. Children are disposable: all state lives in MongoDB.
- **A bound Child serves only its principal.** It loads the user/key and permissions itself from MongoDB using the ID it was bound to. It rejects any request whose forwarded session/key ID does not match.

**Current state** (`server/internal/child`): `session` and `job` Children exist. A **job** Child is started by Dad for one run of a cyclic workflow trigger (§7.2), connects to MongoDB at bind, does the steps when `run` arrives, answers `done` and is shut down. For a `session` Child the `bind` message says whether the session is logged in:
- **Anonymous:** `/` is the login page; `/api/*` answers `401`. The Child does not connect to MongoDB.
- **Logged in:** at bind the Child connects to MongoDB and loads its session from `sys.session` by the `sessionId` it was bound to, checking that the session belongs to the bound `userId`. If that fails (no database, session gone, other user), the Child exits with an error and Mum answers `503`; the next request starts a new Child. The Child then walks the user through two steps before the app:
  1. **Change the password**, while `mustChangePassword` is set: `/` is the password page. The user enters the current password and a new one of at least `passwordMinLength` characters (`base.config`, default 5) that differs from the current one. On success the user's `passwordHash` is replaced, `mustChangePassword` is cleared in the user and the session (versioned, actor `user:<username>`). After 5 wrong current passwords the session refuses further attempts; only a new login helps.
  2. **Choose warehouse, role, company and device**, until chosen: `/` is the selection page, each choice a find-as-you-type combobox. Offered are the user's active warehouses (all active ones for `["*"]`), the user's roles, and **Any** and the user's active companies (all active ones for `["*"]`); Any is preselected unless there is a last choice or only one company. Any means all of the user's companies; a chosen company presets the filter of the lists that have records of companies (DATA_MODEL.md, *Access to companies*). If the chosen role has `allowedDeviceTypes`, the devices of those types (if the type is active) that are parked or in use are offered, and one must be chosen; if there are none, no device is needed. A device of another user's active session is shown with that user's name and cannot be chosen. Choosing a device sets it to `in_use` (DATA_MODEL.md, *base.device*). The last choice (`base.user lastSelection`) is preselected. The choice is checked again by the server and stored in the session and, if it changed, in the user. `/select` changes it later.
- Then `/` is the app: the **main menu** on top (logo, command bar, warehouse/role/company/device showing only their codes, with the names in the list and the tooltip, settings, user menu; the **command bar**, Ctrl+E, opens a function by its id, e.g. `base.device`, optionally with a search text that fills the list's simple search, `base.device scanner`, in the shown tab if it is a new tab page, else in a new one; `-e <function> <object>` or `-e <function> [<object>; <object>]` runs a function of the list (one of its actions the role may run, or the standard function `set`, `-e set <field>=<value> …`, which saves values like Save for all: a number in the user's preferred unit, shown with the field, or with a unit of its own (`12kg`, `600 mm`), a date or date-time in the user's date and time format, as `YYYY-MM-DD`, or `today`, `now`, a field of a group named with a dot (`outer.length`); suggested while typing, with the fields and choices of `set`) on the objects, each named by the values of the list's key fields separated by commas (`SKU-1,BOX` for an item HU type), in the company chosen, after the command bar has found them: one record in the detail panel, a function for several records on all of them; such a command goes into the history too; Tab completes, Enter opens, a command that is not clear is reported in the message bar and stays; before anything is typed it offers the latest 5 objects of the scratchpad and 5 favorites), the **tabs** on the left with the **work area** on the right, and the **message bar** at the bottom (ok, error and info messages, colour-coded, with a history; then the instance, the MongoDB database, and the version of the build). The tabs live in the browser only (per browser tab, in `sessionStorage`). A new tab shows the **main menu** (the user's **favorites** on top, then the areas with their menu points, filtered by the permissions of the session's role; see DATA_MODEL.md, *Permissions*; the star behind a menu point adds it to the favorites or takes it away, saved for the user in `base.user` `favorites`), the **scratchpad** (the objects the user put aside with **Share › Add to scratchpad** on a record, with an optional remark; saved for the user in `base.user` `scratchpad`; a click opens the object in its current version, or the history of a deleted one) and dashboard tiles (a placeholder); a menu point opens in its tab (for now a placeholder). A change of role reloads the menu in every tab. Each tab has its own history: the browser's Back goes back within the shown tab rather than leaving the app, and F5/Ctrl+R reload the tabs' content rather than the page. A change of warehouse, role, company or device in the menu is saved at once, like on the selection page; switching to a role that needs a device asks for the device first. The user menu offers **Change password** (`/password`: the same page as step 1, but voluntary and with Cancel) and **Sign out**.
- **Workflows** (DATA_MODEL.md, *Workflows*) run in the session Child for now, in the request that saves the record: starting runs in the same transaction as the record, advancing them right after it. They will move to job Children once the job queue (§7) exists.
- The pages call a small **interim JSON API** (`GET /api/session/options`, `POST /api/session/selection`, `POST /api/password`, `GET /api/menu`; documented in `child/session.go`). It will move to GraphQL once that exists.

---

## 6. Mutual supervision (Mum ⇄ Dad)

| Mechanism | Detail |
|-----------|--------|
| **Process record** | Dad and each Mum own one document in `sys.process`: `dad` (global) or `mum@<host>` (fields: [DATA_MODEL.md](DATA_MODEL.md#sysprocess)). It is the process's heartbeat, its lease and its stop switch in one. |
| **Heartbeat** | Each one writes `heartbeatAt` every `YAWMS_HEARTBEAT_INTERVAL` (2 s). A heartbeat older than `YAWMS_HEARTBEAT_TIMEOUT` (10 s) means the process is gone. On the same host, a pid that no longer exists also means gone at once. A pid that does exist proves nothing, because pids are reused, so the watcher then waits for the timeout. |
| **Lease** | The record names the owning process instance (a random `instance` id). A process takes the record only if it is missing, `stopped`, or its owner is gone, with a write conditional on the previous `instance`. Every heartbeat is conditional on the own `instance` too. This guarantees there is **never more than one Dad, or more than one Mum per host**, even if both try to restart the other at the same moment. A process whose heartbeat finds another instance in the record has lost its lease and exits at once. A process that finds the lease held by a live owner exits with an error. Dad takes its lease before it touches the schema. |
| **Check** | After each successful heartbeat, each one reads the other's record. If the other is gone and no stop was requested, it spawns a replacement (`yawms mum -spawned` / `yawms dad -spawned`), then waits one heartbeat timeout before it would spawn again. |
| **Database down** | A watcher acts **only if its own heartbeat write just succeeded**. If MongoDB is unreachable, nobody restarts anybody and both keep running (later: `/readyz` reports not ready). |
| **Detached spawn** | When Mum spawns Dad (or Dad spawns Mum), the new process is detached (Unix: own session via `Setsid`; Windows: own process group), so the spawner's death does not take it down. It shares the spawner's stdout/stderr, so all logs end up in one stream. Children are deliberately **not** detached. |
| **Stop** | `yawms stop` sets `stop: true` on every record. Each process sees it at its next heartbeat and shuts down, and neither restarts the other. Ctrl+C or SIGTERM to Dad or Mum does the same for the whole system, because otherwise the peer would just restart the interrupted process. A start by an operator (`yawms dad`, `yawms mum`) clears the flag; Dad clears it for its host's Mum too. A spawned process keeps it, so a stop requested in the meantime wins. |
| **Not yet** | Killing a **hung** peer (alive but not writing heartbeats): the replacement takes the lease over, and the hung process exits as soon as it wakes up and finds the lease lost. But until then it may still hold resources such as Mum's port. Killing it safely needs a check that the pid really is a YaWMS process. |

---

## 7. Background jobs

### 7.1 Job queue

- **Collection `jobs`**: `type`, `queue`, `params`, `priority`, `state` (queued → assigned → running → succeeded | failed | dead), `runAfter`, `attempts`/`maxAttempts`, `lease {childId, until}`, `createdBy`, `scheduleId?`, `result`/`error`, and timestamps.
- **Enqueuing**: anything may enqueue a job. A Child enqueues from domain code (e.g. "release wave"), Dad from schedules, and API clients through a GraphQL mutation.
- **Wake-up**: Dad watches a change stream on `jobs` and also polls every 5 s as a fallback.
- **Queues**: each job type belongs to a queue. Each queue has `minChildren`, `maxChildren`, a keep-alive and a per-job timeout. This keeps slow work (reports) from blocking urgent work (label printing). Queues are defined in code with defaults that can be overridden in configuration.
- **Assignment**:
  1. Dad atomically claims the next job (`queued → assigned`, with a lease) and sends `run{jobId}` to a sleeping Child of that queue. If none is sleeping and the queue is below `maxChildren`, Dad spawns one.
  2. The Child sets the job to `running`, renews the lease while it works, writes the result, reports `done`, and goes back to sleep.
  3. Dad assigns the next job, or terminates the Child once it has been idle past the keep-alive (never going below `minChildren`).
- **Failures**:
  - *Child crash* (pipe EOF) or *expired lease*: the job is requeued with exponential backoff.
  - *Too many attempts*: the job becomes `dead` and shows up in the admin UI.
  - *Per-job timeout exceeded*: Dad kills the Child.
- **Handler contract**: job handlers must be **idempotent** (or fully transactional), because the queue guarantees *at-least-once* execution.

### 7.2 Recurring jobs

*(implemented: `dad/scheduler.go`, `internal/jobs`)*

- **What**: a workflow trigger with the event `cycle` and `everyMinutes` (DATA_MODEL.md, *base.workflowtrigger*). Its workflow has only steps of the type *System job*, which name a job built into YaWMS. Admins change them in Base › Workflow triggers.
- **When**: Dad reads the active triggers every 5 s, in a goroutine of its own, so a job never delays the heartbeat and a change needs no restart. `sys.schedule` holds the next start of each. A changed interval counts from the last start.
- **How**: Dad records the start, creates the run (`workflow.run`) with its steps, starts a job Child, and sends `run{trigger, run}`. The Child does the steps of the run in order, records each, stops at the first failure, and answers `done`.
- **Runs always end**: Dad ends a run as `failed` if its Child could not be started, died or was killed, or if Dad stops meanwhile. Runs that a Dad which died left active are ended the same way at the next start.
- **Overlap**: a trigger never runs twice at once. At most `maxChildren.dad` jobs run at once; the others wait, the longest due first.
- **Catch-up after downtime**: missed runs are made up by one run at Dad's start.
- **Limit**: after 5 minutes Dad kills the Child. When Dad stops, it stops running jobs (5 s, then kill).
- **Log**: each run has an entry in `sys.logs`, written by its Child, or by Dad if the Child could not be started, died or was killed.
- **Jobs of runs with an object**: a workflow of a list can also have a system job (e.g. `MAINTAIN_LOCATIONS`, DATA_MODEL.md *Workflows*). The engine leaves the step `active`; Dad's poll (every 5 s, and again as soon as one of these jobs ends) finds it, makes it `wip` (versioned, so only one Dad gets it) and sends `run{trigger, run}` to a new job Child. The Child does the job and records it: done, and the run goes on; failed, `active` again with the error as `message`, until *Retry workflow* or the next change. One job per object at a time, within `maxChildren.dad`; runs of a queue wait for the older ones. If the Child could not be started, died or was killed, Dad gives the step back with the reason; if Dad stops, without one, and the step is done again, as are steps left `wip` at Dad's next start.
- **Without the binary** (`cmd/testreset`) Dad runs no triggers.

Later: cron expressions with time zones, and jobs that go through the queue (§7.1).

---

## 8. Communication

### 8.1 Control channel (parent ⇄ Child)

The Child's **stdin/stdout** pipes carry newline-delimited JSON (stdlib `encoding/json`). The Child's **stderr** is its structured `slog` output; the parent tags it with the Child ID and merges it into its own log stream.

| Direction | Messages |
|-----------|----------|
| parent → Child | `bind{kind, principalId, token, userId?, username?, displayName?}` · `run{trigger, run, requestId, waitMs}` · `ping` · `shutdown{graceMs}` |
| Child → parent | `ready{socket}` · `bound{principalId}` · `busy` · `sleeping` · `pong{rssBytes, goroutines, inFlight}` · `done{trigger, error?}` |

Implemented: `ready`, `bind`, `bound`, `run`, `done`, `shutdown`. `internal/proc` has the parent's side, for Mum and Dad. The start sequence is: spawn → `ready{socket}` (serving, unbound) → `bind` → `bound` → Mum forwards requests. The `token` travels only over the pipe, never on the command line, where other users could read it.

This works the same on Linux, macOS and Windows: it needs no signals and no extra ports.

### 8.2 Data channel (Mum → Child)

- **Socket**: each Child serves HTTP (GraphQL over POST and WebSocket) on a **Unix domain socket** in a private runtime directory (`0700`). Go supports these on Windows 10+ as well.
- **Proxy**: Mum proxies to the socket with `httputil.ReverseProxy` and a custom `DialContext`. WebSocket upgrades are supported by the stdlib proxy.
- **Request headers**: on every request Mum adds `X-YaWMS-Principal` and `X-YaWMS-Token` (the `token` from the `bind` message), after removing any `X-YaWMS-*` header the client sent. The Child rejects any request where either does not match. Mum also removes its session cookie, which the Child does not need. For the transaction log, `X-YaWMS-Request-Id` and `X-YaWMS-Wait` (milliseconds) go along.

### 8.3 Retries and idempotency

If a Child dies mid-request, Mum returns `503` with `Retry-After`, unless it can safely retry the request itself (queries only).
Every **mutation** carries a client-generated `idempotencyKey`. Mutations record it, so a retried mutation (for example a scanner resending a booking after a timeout) is applied only once.

### 8.4 Transaction log

Every request and job has one entry in `sys.logs` (fields and what is never stored: [DATA_MODEL.md](DATA_MODEL.md#syslogs)). `internal/translog` collects it: a recorder in the context of the request takes its body, answer and everything logged with that context (`slog`'s `…Context` functions), so **log with the context of the request**, or the line is missing in its entry. The same context tells the store which request makes a change: the history entry gets its `requestId`, and the log entry the changed records once the transaction is committed (`store/logobjects.go`). Who writes it:

| Process | Entries |
|---------|---------|
| Child | requests of its logged-in session; jobs. A panic is answered with `500` and logged with its stack |
| Mum | login, logout, requests without a login, no Child available, and a Child that failed during a request. If the Child had written its entry before it failed, there are two with the same `requestId` |
| Dad | a job whose Child could not be started, died or took too long |

Entries are written in the background in batches. If 1,000 wait, or MongoDB cannot be reached, entries are dropped and the terminal log says how many. At shutdown the rest is written before the connection closes.

---

## 9. Capacity and cost

These are planning estimates. They will be measured in the first prototype and replaced with real numbers.

| Item | Estimate |
|------|----------|
| Idle Child RSS | ~15–30 MB (Go runtime + MongoDB driver + schema) |
| Example: 200 sessions + 10 API keys + 8 job Children + spares | ~220 processes → **~3–7 GB RAM** |
| MongoDB connections | `maxPoolSize` 4 per Child → ~900 connections (fine for MongoDB, but each uses ~1 MB on the DB server) |
| Child spawn time | ~50–150 ms including the MongoDB connection; the warm pool hides it at login |

**Limits** (configurable; when one is hit, Mum returns `503` with a clear message):
- `maxChildren.mum` in `base.config` (default 500): session and API-key Children in total.
- `maxChildren.dad` in `base.config` (default 8): Job Children in total, across all queues.
- `maxChildren`: per queue (§7.1). Must stay within `maxChildren.dad`.
- `YAWMS_MAX_SESSIONS_PER_USER`: sessions per user.

The process limits live in the database rather than in env vars, so every process and host uses the same values. See [DATA_MODEL.md](DATA_MODEL.md).

**Per-Child budget**: each Child gets `GOMEMLIMIT` (default 256 MiB) and `GOMAXPROCS` (default 2) through its environment.

---

## 10. Operations

- **Admin view**: an admin screen (built with `<yawms-grid>`) lists every process from `processes` (role, kind, principal, state, RSS, uptime, current request/job). It also shows `jobs` and `schedules`, with actions to kill a Child, retry a job, and pause or resume a queue.
- **Health**:
  - `/healthz`: Mum itself is alive.
  - `/readyz`: MongoDB is reachable, the database schema matches this binary (`store.CheckSchema`), and Dad's heartbeat is fresh.
- **Schema ownership**: only **Dad** changes the database schema, at startup (`store.EnsureSchema`). Mum and Children only check it, and refuse to serve if it doesn't match their binary.
- **Metrics**: Mum collects Children's `pong` stats and serves them on `/metrics`, alongside its own counters.
- **Graceful shutdown** (`SIGTERM` to the Launcher, Ctrl+C or SIGTERM to Dad or Mum, or `yawms stop [-timeout 60s]`, which waits until all processes are gone):
  1. `stop: true` is set on every record in `sys.process` (§6).
  2. Mum stops accepting new requests, drains in-flight requests (grace 30 s), and shuts down its Children (`shutdown{graceMs}`, 10 s, then kill). Meanwhile it keeps writing its heartbeat with state `stopping`.
  3. Dad stops assigning jobs and waits for running jobs up to their grace period. Unfinished jobs are requeued automatically when their leases expire.
- **Upgrade**: stop, replace the binary, start. Rolling upgrades come with multi-host support (§11).

### 10.1 Configuration

| Variable | Default | Meaning |
|----------|---------|---------|
| `YAWMS_WARM_CHILDREN` | 2 | Spare unbound Children kept by Mum |
| `YAWMS_MAX_SESSIONS_PER_USER` | 5 | Concurrent sessions per user |
| `YAWMS_SESSION_IDLE_TIMEOUT` | 8h | A session without requests expires, which logs it out and ends its Child |
| `YAWMS_APIKEY_CHILD_IDLE` | 10m | An API-key Child with no requests is terminated |
| `YAWMS_CHILD_MEMLIMIT` | 256MiB | `GOMEMLIMIT` per Child |
| `YAWMS_HEARTBEAT_INTERVAL` / `_TIMEOUT` | 2s / 10s | Mum ⇄ Dad supervision |
| `YAWMS_HTTP_ADDR` | `127.0.0.1:8080` | Mum's listen address (`:8080` = all interfaces) |
| `YAWMS_RUNTIME_DIR` | OS temp dir + `/yawms` | Location of Child sockets |

Implemented so far: `YAWMS_HEARTBEAT_INTERVAL`, `YAWMS_HEARTBEAT_TIMEOUT`, `YAWMS_HTTP_ADDR`, `YAWMS_RUNTIME_DIR`, `YAWMS_SESSION_IDLE_TIMEOUT`.

---

## 11. Multi-host (later)

The design avoids anything that would block a multi-host setup:

- Heartbeats, leases, sessions and jobs already live in MongoDB rather than in memory.
- **Dad** keeps a **global** lease, so there is exactly one Dad in the whole cluster. **Mum** leases are per host.
- A load balancer routes users with **sticky sessions** (by session cookie) to the host that runs their Child. If that host is lost, the next request lands on another Mum, which simply binds a new Child.
- Job Children on other hosts: either a per-host "Dad helper", or Dad asks each host's Mum to spawn Job Children. This is decided when multi-host is built.

---

## 12. Server packages

```
server/
  cmd/yawms/          main: dispatches on subcommand (start | stop | dad | mum | child)
  internal/proc/      process records in sys.process (heartbeat, lease, stop), detached spawning,
                      peer watcher, main loop of Dad and Mum, control channel and start of Children
  internal/mum/       HTTP front door, auth, session ↔ Child routing, reverse proxy, warm pool
  internal/dad/       Mum supervision, scheduler of the cyclic triggers, queue manager, Job Child pools
  internal/child/     Child runtime: bind, serve GraphQL on the socket, run jobs
  internal/auth/      access rights: permissions, the main menu and the menu filtered by a role
  internal/jobs/      system jobs, running the steps of a cyclic workflow and the job step of a run with an object
  internal/location/  location definitions: generating locations, groups, check codes and ranks; Create and update locations
  internal/translog/  transaction log (sys.logs): recorder, redaction, background writer
```

No new dependencies are needed. Everything uses the stdlib (`os/exec`, `net`, `net/http/httputil`, `encoding/json`) plus the MongoDB driver.

---

## 13. Open decisions

| ID | Topic | Options / notes |
|----|-------|-----------------|
| PM1 | Reclaim sleeping session Children | Today a logged-in but idle session keeps its Child until logout or expiry (8 h). Option: terminate a session's Child after e.g. 30 min without requests or open subscriptions, **keeping the session valid**; the next request binds a fresh Child from the warm pool in ~ms. This saves a lot of RAM on shift-long logins. Recommended. |
| PM2 | Live updates (subscriptions) at scale | Should every Child open its own MongoDB change streams, or should Mum watch once and fan events out to the Children? Fan-out saves DB load when there are many sessions. Decide once the subscription load is known. |
| PM3 | OS-level resource limits | `GOMEMLIMIT` is only a soft limit. Should we add hard limits via cgroups v2 (Linux) / Job Objects (Windows) per Child? |
| PM4 | Job Child concurrency | One job at a time per Child (current design, simple and isolated) vs. N concurrent jobs per Child for lightweight queues. |
