# YaWMS – Data Model

> Status: **Draft v0.24** · Last updated: 2027-01-02

> v0.24: **area top**. The collections of the locations are the area `top` (menu Topology, formerly `topology`): `top.locationdefinition` and `top.locationranking` (configuration: a purge of the objects keeps them), `top.locationgroup` and `top.location` (formerly `base.locationdefinition`, `base.locationranking`, `mas.locationgroup`, `mas.location`). Dad renames them with their history; the upgrades rename them wherever lists are named: permissions (`topology.*` becomes `top.*`, `base.role` v6), favorites, scratchpad and personal defaults (`base.user` v18), saved views, comments, documents (`sys.view`, `sys.comment`, `sys.document` v4), the command history (`sys.commandhistory` v6), rules and their counts (`base.rule` v3), selector uses (`base.selector` v5), own properties and their references (`base.collection` v9) and workflows (`base.workflowstep` v7, `base.workflowtrigger` v4, `workflow.run` and `workflow.runstep` v6). The collections of `top` can have own properties, like those of `base` and `mas`.
>
> v0.23: **warehouse of the session**. A user with more than one warehouse can choose **All** (`sys.session` v3 and `base.user` v17 `lastSelection.warehouse` `*`). The chosen warehouse limits every list with a **warehouse field** (`list.List.WarehouseField`): only its records are there, with *All* those of the user's warehouses (§`base.user`, *Access to warehouses*). Location definitions get **derived dimensions** (`base.locationdefinition` v2), e.g. the walkway of the rows, for group patterns (one device-exclusive group per walkway) and rankings; a sort key can **alternate** the next one (`base.locationranking` v2: a serpentine path through the walkways); a ranking has the warehouse of its definition (v3), so it is limited by the warehouse too; a location keeps their values with its dimensions (`mas.location` v2). Number ranges have dates with dashes (`base.numberrange` v6 `YYYY-MM`, `YYYY-MM-DD`); `WORKFLOW_RUN` gives `YYYY-MM-xxxxxx` (alphanumeric counter), also by the upgrade if it was never changed.
>
> v0.22: **locations**. A location definition (`base.locationdefinition`, menu Topology) describes a block of locations by up to 8 dimensions, a code and a display format, exceptions, a check code and group patterns; *Create and update locations* makes its location groups (`mas.locationgroup`) and locations (`mas.location`), copies the values of the groups to the locations, ranks them by the location rankings (`base.locationranking`: sorting or weighted) and sets locations it no longer makes inactive, never deleting them. The workflow `MAINTAIN_LOCATIONS` does it in the background after every change: a system job can now be a step of a workflow of a list (`base.workflowstep` v6, `workflow.runstep` v5 `wip → active`), which a job Child of Dad does.
>
> v0.21: **transaction log**. Every request and every job has an entry in `sys.logs`, with its request, response, times and, for a failure, the error and a stack trace (menu point System › Logs). `base.config` v6 says how long the entries are kept. A change and its log entry lead to each other: a history entry names its request (`requestId`, history template v5), and the log entry the records it changed (`objects`, `changes`). Workflows can start **by time** (`base.workflowtrigger` v3, event `cycle`) and then run **system jobs** (`base.workflowstep` v5, type `job`); `sys.schedule` remembers when, and each start is a run (`workflow.run` v5, `workflow.runstep` v4) without an object, which can end as `failed`. The first one is *Clean up the logs*, every 10 minutes.
>
> v0.20: **item families**. An item can belong to a **family** (`mas.item` v5 `family`): the items of a company with the same family code. The detail panel of an item has the tab *Family* with the other items of its family. Workflows get **approval** steps (approve or reject, with yes/no questions), **loops** over related records with steps inside (**Copy changed fields**, **Create or update record**, *Update object*), values taken from the object or the record of a loop (`set.from`) and steps done only if an approval answered yes (`onlyIf`) (`base.workflowstep` v4). A change trigger watches several properties (`base.workflowtrigger` v2 `fields`, replacing `field`; the upgrade moves it) and can put its runs in a **queue** (`queueBy`): the runs of a queue run their steps after the approval oldest first. A run keeps the changes that started it (`workflow.run` v4 `changes`, `queue`); run steps can be `skipped` and keep the decision and the progress of a loop (`workflow.runstep` v3). The workflow **Maintain item family** is part of the initial data: a change of the weights or measures of an item of a family, once approved, goes to the other items of the family, and their handling unit types too if the approver says so.
>
> v0.19: **number ranges** have a type (`base.numberrange` v2 to v5): a random UUID (v4), a date sorted UUID (v7), an **SSCC** of the extension digit, the GS1 company prefix, the serial reference and the check digit, or a **flexible** number of an optional prefix, an optional date (`YYYY`, `YYYYMM`, `YYYYMMDD`, in the server's time zone; the counter starts again with each new date) and a counter: numeric, hexadecimal, alphanumeric or safe alphanumeric, padded to a fixed length if one is chosen, with an optional separator between the parts (`WF-202612-A0DF3C`). The last counter value is kept and entered in the counter's characters (`A3F`). The upgrade makes the existing ranges flexible with a numeric counter, so `WORKFLOW_RUN` goes on as before (v3: the time zone of v2 goes; v4: `last` replaces `number`, `fixedLength`).
>
> v0.18: **My tasks**. A client task can be assigned to roles (`base.workflowstep` v3 `assignTo`; none: all roles). Menu point Workflow › My tasks, which every role has, shows the open run steps of the session's role with the object of their run, and opening one opens the object; a bell in the main menu counts them. A save or function that completes run steps says so in the message bar. A cancelled or restarted run is taken out of its object's `workflowRuns` (`workflow.run` v3; the upgrade does so for runs cancelled before).
>
> v0.17: a workflow run can be **cancelled** and **restarted** (functions *Cancel workflow*, *Restart workflow*): runs and run steps get the status `cancelled` (`workflow.run` v2, `workflow.runstep` v2), a restart starts the workflow again for the same object (`restartOf`). A step says whether that is allowed once it is in progress or done: always, after a warning, or not at all (`base.workflowstep` v2 `cancel`, `cancelWarning`; the upgrade gives existing steps `allowed`).
>
> v0.16: **workflows**. A workflow (`base.workflowdefinition`) has triggers (`base.workflowtrigger`: one list, created, changed in one property, or deleted, with an optional condition and *Only one per object*) and steps in order (`base.workflowstep`: **client tasks**, done when their condition holds, and **Update object** steps, which set properties of the object or of its related records). A trigger that fires starts a **run** (`workflow.run`) with its **run steps** (`workflow.runstep`); every versioned collection names the runs its documents started (`workflowRuns`, shared type), and a history entry names the run whose *Update object* step made the change (`history.json` v4 `workflowRun`, actor `workflow:<code>`). Runs are numbered by the **number range** `WORKFLOW_RUN` (`base.numberrange`). The workflow **Maintain item masterdata** is part of the initial data: a new item gets its item type, its measures and its handling unit types. Conditions can count relations with more than one key field (e.g. the handling unit types of an item, by company and SKU).
>
> v0.15: the **handling unit types of an item** (`mas.itemhut`): per item (company and SKU) and handling unit type the max. quantity, whether it was calculated, and a pattern. The item's function **Assign handling unit types** sets them all at once and can calculate the max. quantity from the measures and weights; **Recalculate max. quantity** calculates the selected entries again. Items have **This side up** (`mas.item` v3 `thisSideUp`; the upgrade gives existing items `false`).
>
> v0.14: **countries** (`base.country`): ISO 3166-1 alpha-2, alpha-3 and numeric code, English name, default languages (`base.language` codes) and customs union (EU, EAEU, Switzerland and Liechtenstein, GCC, SACU). The 249 countries of ISO 3166-1 are part of the initial data. The country of an address and the country of origin of an item name one (`noReference` otherwise), and a country in use cannot be deleted.
>
> v0.13: **items** (`mas.item`), the master data of the goods of a company by SKU: EAN/GTIN and other IDs, descriptions in several languages, a data check status, the ABC class, weights, net, gross, folded and inner measures, nesting, customs data and values. **Languages** (`base.language`, the ISO 639-1 codes are part of the initial data), the type **Text (Multi-Language)** (`mltext`, §4.2; also for own properties, `base.collection` v6), own properties of type **Table** (`rows`, `base.collection` v7, §8) and the user's **content language** (`base.user` v15 `preferences.contentLanguage`). A company has a **currency** (`base.company` v3; the upgrade gives existing companies `EUR`), in which the values of its items are kept.
>
> v0.12: a selector names the **selector fields** it can be used on (`base.selector` v3 `usableOn`, e.g. `mas.itemtype.storeInSelector`), not whole collections; the upgrade gives it all selector fields of its former collections. The Store-In selectors `COOLED`, `FROZEN` and `HIGHVALUE` are part of the initial data, on the item types of chilled and frozen food and of goods of high value.
>
> v0.11: item types (`mas.itemtype`), a tree with a parent per type, the SKU rules (free text for now) and Store-In, Replenishment and Outbound selectors. A starting tree of 58 types (HU types, goods, operating supplies) is part of the initial data. The initial data is written only by **`yawms dad -init`**, which creates what is missing and gives changed seeded documents their values back; a plain `yawms dad` writes none and refuses a database without it.
>
> v0.10: strategies (`base.strategy`) and selectors (`base.selector`), placeholders for now: their logic (where to store stock, how picking works …) comes later. A selector names the collections it can be used on; the property type `selector` (`base.collection` v5) and `mas.hut storeInSelector` name any number of such selectors. The Store-In selectors `PALLETRACK` and `PICKSHELF` are created at the first start, for `EUR1` and `PB6440`.
>
> v0.9: the area `mas.` (master data) with the handling unit types (`mas.hut`) and their stacking (`mas.hutstack`); the EUR pallet is created at the first start. Own properties are possible on `mas.*` too (`base.collection` v4).
>
> v0.8: the session also has a company (`sys.session` v2, `base.user` v14 `lastSelection.company`), or "any" (`*`); records of companies the user may not work for are not shown (§`base.user`, *Access to companies*). At least one administrator always remains; a temporary password ends the user's sessions.
>
> v0.7: lists for companies, warehouses, users and roles (no schema change). Passwords are set only as temporary passwords (§`base.user`); the ADMIN role cannot be changed, the own company and `admin` cannot be deleted; `write.access` and `write.permissions` limit what can be changed.
>
> v0.6: individual collections (`ind.<name>`), own properties and status values (`base.collection`, §8); status fields with rules (§2.1); `base.device` has a `status` instead of `active`, and choosing a device claims it.
>
> v0.5: comments and documents on records (`sys.comment`, `sys.document`, the file store `sys.file`) and the `comment` right. `base.view` is now `sys.view`: `base.` is only for the configuration.
>
> v0.4: saved views and filters (`sys.view`), the user's own defaults (`base.user listDefaults`), the command bar history (`sys.commandhistory`) and the `views` right.
> Source of truth: the JSON schema files in [server/schema/](../server/schema/). This document gives an overview.

---

## 1. Conventions

- **Collection names:** lowercase `<area>.<entity>` in the singular, e.g. `base.user`. Names must never differ only in case (Dad warns about such collections).
- **Area `base.`:** the configuration: users, roles, devices, companies, … Always versioned.
- **Area `mas.`:** the master data of goods and their handling: handling unit types, … Always versioned; admins can add own properties (§8).
- **Area `ind.`:** the collections that admins create (§8). Their names are `ind.<name>`, in lower case: a letter, then letters, digits, `_` or `-`, at most 40 characters (older ones may keep capitals). YaWMS itself never uses this area.
- **Area `workflow.`:** the runs of the workflows and their steps. Written only by the workflow engine (§*Workflows*), never through their lists; versioned.
- **Area `sys.`:** everything else that YaWMS keeps for itself. What users produce while they work (comments, documents, saved views and filters) is versioned like master data. Runtime state (heartbeats, leases, logged-in sessions) changes often, so it is **not versioned** and has no history.
- **Strict validation:** every collection except the `.history` collections (§2) has a `$jsonSchema` validator with `validationLevel: strict`, `validationAction: error` and `additionalProperties: false`. The database rejects unknown fields and wrong types.
- **Standard fields on master data:** `_id` (ObjectId), `createdAt`, `updatedAt`, `version`. The store sets these; callers never do.
- **Business keys:** a unique `code`, uppercase (`^[A-Z0-9][A-Z0-9_.-]{0,31}$`), e.g. `FORKLIFT`, `FL-01`, `ADMIN`. References between collections use these codes.
- **References are checked in the domain layer.** `$jsonSchema` cannot check that a referenced role, warehouse or company exists.
- **Access lists:** `["*"]` means *all*, including ones created later; `[]` means *none*. `*` must be the only entry.
- **Addresses are embedded** in the document that owns them, using the shared `address` type (§4.1). They are not a separate collection: a change of address then shows up in the owner's history, and documents such as delivery notes keep a copy of the address as it was.
- **No floating point** for quantities or weights: only `int`, `long` or `decimal`.
- **Measures and weights of master data** (`mas.*`) are whole numbers in **mm** and **mg** (`long`), with the unit in the field name (`lengthMm`, `taraMg`). Users see and type them in their preferred units (§`base.user`, `preferences`).

---

## 2. Schema files

Every collection is defined by a JSON file in `server/schema/collections/<name>.json`. The files are embedded into the binary, and Dad applies them at startup (§6).

```json
{
  "name": "base.device",                 // must equal the file name
  "version": 3,                          // raise on every change
  "changelog": ["v1: initial", "v2: …", "v3: status instead of active"],
  "history": true,                       // versioned: changes recorded in base.device.history
  "historyExclude": [],                  // fields never copied into the history (e.g. passwordHash)
  "statuses": { "status": { … } },       // rules of the status fields (§2.1)
  "jsonSchema": { "bsonType": "object", "required": [ … ], "additionalProperties": false, "properties": { … } },
  "indexes": [
    { "name": "code_unique", "keys": { "code": 1 }, "unique": true }
  ]
}
```
(Real JSON files have no comments; they are shown here for explanation only.)

- **Format:** the files are parsed as MongoDB Extended JSON (relaxed). Key order is kept exactly as written, which matters for compound index keys.
- **Typos fail:** unknown keys in a file or an index (e.g. `"histroy"`, `"uniqe"`) are rejected.
- **Index options:** `name`, `keys`, `unique`, `sparse`, `partialFilterExpression`, `expireAfterSeconds` (a TTL index: MongoDB deletes a document once the date in its single key field is that many seconds in the past; used by `sys.session`).
- **Shared types:** `server/schema/types/<name>.json` holds a reusable piece of `jsonSchema` (`name`, `version`, `changelog`, `description`, `jsonSchema`). A collection uses it with `{ "yawmsType": "address" }` in place of a property schema; the loader replaces it with a copy of the type's schema, because MongoDB's `$jsonSchema` has no `$ref`. A reference must be the only key of its object, and types cannot reference other types.
- **History collections** are *not* defined one by one. `server/schema/history.json` is the single template for every `<name>.history` collection, which is generated for each file with `"history": true`. The template has only a version, a changelog, a description and indexes. It has **no `jsonSchema`, on purpose**: history collections get no validator, so a later schema change never applies to old entries. Each entry keeps the shape it was written with. A `jsonSchema` in the template is rejected.
- **Lock file:** `server/schema/schema.lock.json` records each collection's version and a SHA-256 of its full validator, after type expansion. `go test` fails when a validator changed but its version did not, including when a shared type changed: then every collection that uses it needs a new version. After raising versions, record them with `go test ./internal/store -run TestSchemaLock -update-lock`.
- **Checked by `go test`:**
  - every required field is declared, also inside `anyOf`/`oneOf`/`allOf`;
  - every pattern compiles;
  - every master-data collection is versioned and requires the standard fields;
  - every excluded field exists;
  - every type is used, and no reference is left unexpanded;
  - every validator matches the lock file.

### 2.1 Status fields

A status field has a fixed set of values, and rules for which value may follow which. The rules are in the schema file under `statuses`, next to `jsonSchema`:

```json
"statuses": {
  "status": {
    "values": [ { "value": "parked", "title": "Parked" }, { "value": "in_use", "title": "In use" }, … ],
    "initial": ["parked"],
    "transitions": { "parked": ["in_use", "defective", "maintenance"], … }
  }
}
```

- `values` must equal the field's `enum`; `initial` holds the values a new document may have (the first one is the default); `transitions` lists, per value, the values it may change to.
- The **store** checks the rules in every write (`InsertVersioned`, `UpdateVersioned`; `*StatusError`), so lists, jobs and later GraphQL all obey them. Only Dad's upgrades are exempt.
- A document that has no value yet (the field was added later) may get only an initial value.
- Admins can add values and transitions of their own (§8). Transitions between two values of YaWMS stay as they are.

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
| `UpdateVersionedUnset(coll, id, expectedVersion, set, unset, actor)` | Like `UpdateVersioned`, and also removes the fields in `unset` (e.g. an optional field the user cleared); they count as changed fields |
| `DeleteVersioned(coll, id, expectedVersion, actor)` | Removes the document; history entry `op: "delete"` with its last state |
| `DeleteRecord(record, expectedVersion, actor)` | For records of the lists: `DeleteVersioned`, and the same for every comment and document of the record, all in one transaction with the same time (`notes.go`) |

- **One transaction:** the change and its history entry are written together. Either both happen or neither does; this is covered by an integration test. Transactions are why MongoDB must run as a replica set.
- **`actor`** says who made the change: `user:<name>`, `apikey:<code>`, `system:dad`, `cli:<os user>`, `workflow:<workflow code>` (an *Update object* step of a workflow; the entry then also names the run, `workflowRun`). It always comes from the authenticated session, never from client input.
- **Excluded fields** (`historyExclude`, e.g. `passwordHash`) are never copied into the history. Instead, `redacted: ["passwordHash"]` records that the change set them.
- **The history is append-only.** The application never updates or deletes history entries.
- **Never edit versioned collections by hand** (mongosh, Compass). That bypasses the history, and nobody can detect it afterwards. Use the application or the `yawms` CLI.
- **Schema upgrades are versioned too:** an `UpgradeFunc` that changes documents of a versioned collection uses `UpdateVersioned` with actor `system:dad`, so the change gets a new version and an `update` entry like any other.
- **Baseline:** when history recording starts on a collection that already holds documents, Dad writes one `op: "baseline"` entry per document, recording the state found at that moment.
- **No validator:** the database does not check history entries (see §2). Their correctness rests on the store being their only writer.

**Entry format** (as written by the store; older entries may differ):

| Field | Type | Notes |
|-------|------|-------|
| `_id` | objectId | Primary key of the entry |
| `docId` | objectId or string | `_id` of the document in the main collection |
| `version` | long | Document version this entry represents; unique per `docId` |
| `op` | string | `create`, `update`, `delete`, or `baseline` (state found when history recording started) |
| `changedAt` | date | When the change happened (equals the document's `updatedAt`) |
| `changedBy` | string | Actor, e.g. `user:admin`, `system:dad` |
| `data` | object | Full state after the change (for `delete`, the last state), without `_id` and without excluded fields |
| `redacted` | array of strings | Optional: excluded fields that this change set; their values are not recorded |
| `workflowRun` | string | Optional (v4): the code of the workflow run (`workflow.run`) whose *Update object* step made the change |
| `requestId` | string | Optional (v5): the request or job that made the change; `sys.logs.find({ requestId })` is its log entry, while it is kept. Older changes and those of the command line have none. The server sends it only to roles with `sys.logs:read`; the history then shows *Show log* |

### 3.2 Reading the history

| Question | Query |
|----------|-------|
| Current version | `base.device.findOne({ code: "FL-01" })` |
| Version *n* | `base.device.history.findOne({ docId, version: n })` |
| State at time *t* | `base.device.history.find({ docId, changedAt: { $lte: t } }).sort({ version: -1 }).limit(1)` |
| Everything a user changed | `….history.find({ changedBy: "user:admin" }).sort({ changedAt: -1 })` |
| Comments ever added to or deleted from a record | `sys.comment.history.find({ "data.record": id, "data.list": "base.device" })`; documents likewise |

History indexes: `docId_version_unique`, `changedAt`, `changedBy_changedAt`, and `data_record` (sparse: only entries that have a `data.record`).

### 3.3 What is not versioned this way

- `base.schema` is managed by Dad itself.
- `sys.*` collections with runtime state, which changes often (§1).
- `sys.file.files` and `sys.file.chunks` hold the content of files. It is written once and never changed or deleted; what the files belong to is versioned in `sys.document`.
- Stock and other transactional data will use an **immutable ledger** of movements instead (TECH_STACK §8), so there the history *is* the data.

---

## 4. Collections

| Collection | Versioned | Schema version |
|------------|-----------|----------------|
| `base.schema` | no (managed by Dad) | 2 |
| `base.collection` | yes | 9 |
| `base.company` | yes | 4 |
| `base.config` | yes | 6 |
| `base.devicetype` | yes | 4 |
| `base.language` | yes | 2 |
| `base.country` | yes | 2 |
| `base.device` | yes | 4 |
| `base.role` | yes | 6 |
| `base.rule` | yes | 3 |
| `base.numberrange` | yes | 6 |
| `base.workflowdefinition` | yes | 1 |
| `base.workflowtrigger` | yes | 4 |
| `base.workflowstep` | yes | 7 |
| `base.selector` | yes | 5 |
| `base.strategy` | yes | 3 |
| `base.user` | yes, `passwordHash` excluded | 18 |
| `base.warehouse` | yes | 3 |
| `mas.hut` | yes | 5 |
| `mas.hutstack` | yes | 2 |
| `mas.item` | yes | 5 |
| `mas.itemhut` | yes | 2 |
| `mas.itemtype` | yes | 2 |
| `top.locationdefinition` | yes | 3 |
| `top.locationranking` | yes | 4 |
| `top.locationgroup` | yes | 2 |
| `top.location` | yes | 3 |
| `workflow.run` | yes | 6 |
| `workflow.runstep` | yes | 6 |
| `sys.commandhistory` | no (runtime state) | 6 |
| `sys.comment` | yes | 4 |
| `sys.document` | yes | 4 |
| `sys.file.files`, `sys.file.chunks` | no (file content, written once) | 1 |
| `sys.logs` | no (deleted after a time, `base.config`) | 2 |
| `sys.process` | no (runtime state) | 1 |
| `sys.schedule` | no (runtime state) | 1 |
| `sys.session` | no (runtime state) | 3 |
| `sys.view` | yes | 4 |
| `ind.<name>` | yes; history as chosen (§8) | 3 |
| `<each versioned>.history` | (template `history.json`, no validator) | 5 |

**`workflowRuns`** (shared type `types/workflowRuns.json`): every versioned collection, the individual ones (`ind.<name>`) included, has this optional field: the codes of the workflow runs (`workflow.run`) that the document started and that are not cancelled, oldest first, at most 1000. Only the workflow engine writes it, in the same version as the change that started the run; *Cancel workflow* and *Restart workflow* take the run out (§ `workflow.run`). Lists show it read-only. A test (`TestWorkflowRuns`) fails for a versioned collection without it, so new collections get it too. v8 of `base.collection`, v4 of `base.company` … and v3 of `ind.<name>` added it; existing documents need no upgrade.

### 4.1 Type `address`

Embedded wherever a document has an address (`server/schema/types/address.json`). The fields follow Google's `PostalAddress`, which is built on the CLDR region data, with street and house number kept separate because carriers such as DHL Parcel DE require that. For printing, the parts are joined in each country's order.

| Field | Type | Required | Notes |
|-------|------|----------|-------|
| `countryCode` | string `^[A-Z]{2}$` | yes | ISO 3166-1 alpha-2, a code of `base.country` (checked in Go, `noReference`) |
| `street` | string ≤ 100 | `street` or `addressLines` | Street name only |
| `houseNumber` | string ≤ 20 | no | Text, e.g. `6A`, `12-14` |
| `addressLines` | 1–3 strings ≤ 100 | `street` or `addressLines` | Further lines in envelope order (building, floor, c/o), or the whole street part where there are no street names (e.g. Japan) |
| `postalCode` | string ≤ 16 | no | Not every country has one |
| `locality` | string ≤ 100 | yes | City or town |
| `dependentLocality` | string ≤ 100 | no | District or neighbourhood |
| `administrativeArea` | string ≤ 100 | no | State, province, county or region |
| `sortingCode` | string ≤ 20 | no | E.g. CEDEX in France |
| `location` | GeoJSON Point | no | `{ type: "Point", coordinates: [longitude, latitude] }`, ranges checked |

Rules that differ by country (postal code format, whether a state is required) will be checked in Go with per-country data; the validator checks only the shape. Recipient, contact person, phone and email are not part of an address.

**Placeholder address:** where an address is required but not yet known (the initial company and warehouse, documents upgraded from before the address became required), the store uses `{ countryCode: "ZZ", street: "Address not set", locality: "Unknown" }`. `ZZ` is the CLDR code for "unknown region" and never a real country, so it is not in `base.country`: a save that sets it is refused, and the placeholder stays only until the country is changed. Dad warns at every start while an active company or warehouse still has it.

### 4.2 Type `mltext` (Text (Multi-Language))

A text kept in several languages, e.g. the description of an item (`server/schema/types/mltext.json`): an array of at most 50 entries `{ lang, text }`.

| Field | Type | Notes |
|-------|------|-------|
| `lang` | string `^[a-z]{2,3}(-[a-z0-9]{2,8})*$`, ≤ 35 | Code of a language (`base.language`), e.g. `de`, `en`, `pt-br` |
| `text` | string 1–1,000 | The text in that language; a field can allow less (the description of an item: 200) |

- A language appears **once** per text (`duplicate`) and must exist in `base.language` (`noReference`), checked in Go; inactive languages are not offered. An entry needs both its language and its text (`required`, e.g. at `description.1.text`); the form leaves out entries without a text. Without any entry the field is removed.
- A language cannot be deleted while a text uses it (`list/catalog.go` adds the reference for every `mltext` field, own properties included).
- **Shown** in the user's content language (`base.user preferences.contentLanguage`), else in the browser's language, else in English, else the first one there is. The detail panel shows every language; the editor has a row per language, with a list of the languages.
- **Sorted** by the text in the content language, with the same fallback (`Query.lang`). Filters (`like`, `notLike`, `empty`, `notEmpty`) and the quick search look in every language. It cannot be grouped and has no aggregates.

### `base.schema`
The applied schema version of each collection: `_id` (collection name), `version`, `appliedAt`, `appliedBy`.

### `base.config`
A single document, `_id: "system"`.

| Field | Type | Default | Notes |
|-------|------|---------|-------|
| `purgeAllowed` | bool | **false** | Test tooling may purge the database only when this is true. Change it with `yawms config purge-allowed true\|false`; `true` is refused when `YAWMS_ENV=production`, and Dad warns if it is ever true in production. |
| `maxChildren.dad` | int 1–1,000 | 8 | Max Job Children run by Dad at once |
| `maxChildren.mum` | int 1–100,000 | 500 | Max session/API-key Children run by Mum at once |
| `passwordMinLength` | int 1–1,024 | 5 | Minimum length of a **new** password, in characters (Unicode code points). Checked when a user changes the password; existing passwords are not affected. (The upper limit is fixed at 1,024 bytes.) |
| `logKeepGoodMinutes` | int 1–5,256,000 | 30 | v5. How long the log entries of successful transactions without changes are kept (`sys.logs`), in minutes |
| `logKeepErrorMinutes` | int 1–5,256,000 | 9,999 | v5. The same for failed transactions without changes (just under 7 days) |
| `logKeepChangeMinutes` | int 1–5,256,000 | 43,200 | v6. The same for transactions that changed records, successful or not (30 days) |

The upgrade to v5 gives an existing database the defaults. There is no screen for this document yet, so the two retention settings cannot be changed in a supported way until it exists.

### `base.company`
A company that owns stock: a **3PL client**, or the operator itself.

| Field | Type | Notes |
|-------|------|-------|
| `code` | string | Unique, e.g. `OWN`, `ACME` |
| `name` | string | Display name |
| `legalName` | string | optional; registered name, if it differs |
| `description` | string | optional |
| `own` | bool | `true` for the operator's own company; a unique partial index allows **exactly one**. Read-only in the list, and the own company cannot be deleted there |
| `address` | address | **required**; the placeholder address (§4.1) until the real one is entered |
| `vatId` | string | optional, e.g. `DE123456789` |
| `gln` | string | optional GS1 Global Location Number, 13 digits |
| `currency` | string `^[A-Z]{3}$` | **required** (v3), ISO 4217, e.g. `EUR`. The values of the company's items are in it; the upgrade and new companies start with `EUR`. It cannot change while an item of the company has a value (`inUse`) |
| `active` | bool | Inactive companies cannot receive new stock or orders |

The detail panel shows the items of a company (*Items*); a company cannot be deleted while it has items.

### `base.warehouse`
A warehouse run by the operator. Any company can have stock in any warehouse, so a warehouse does not belong to a company.

| Field | Type | Notes |
|-------|------|-------|
| `code` | string | Unique, e.g. `WH1` |
| `name` | string | Display name |
| `description` | string | optional |
| `address` | address | **required**; the placeholder address (§4.1) until the real one is entered |
| `timeZone` | string | optional IANA name, e.g. `Europe/Berlin` (format checked here, existence in Go) |
| `gln` | string | optional GS1 Global Location Number, 13 digits |
| `active` | bool | Inactive warehouses cannot be worked in |

### `base.user`
| Field | Type | Notes |
|-------|------|-------|
| `username` | string | Unique, **lowercase** `^[a-z0-9][a-z0-9._@-]{0,63}$` |
| `displayName` | string | optional |
| `passwordHash` | string | **argon2id hash in PHC format only** (RFC 9106 parameters); a plaintext password cannot be stored. Never copied into the history. Not a field of the list: see below |
| `mustChangePassword` | bool | optional; the user must set a new password at the next login. Set with a temporary password, cleared when the user changes the password; read-only in the list |
| `roles` | string[] | Role codes (`base.role`), no duplicates |
| `warehouses` | string[] | Warehouse codes the user may work in; `["*"]` = all, `[]` = none |
| `companies` | string[] | Company codes the user may work for; `["*"]` = all, `[]` = none |
| `active` | bool | Inactive users cannot log in |
| `lastSelection` | object | optional; what the user chose at the last login, preselected at the next: `warehouse` (code, or `*` for all of the user's warehouses; since v17), `role` (codes), `device` (code, optional), `company` (code, or `*` for any; optional, since v14), `at` (date). Written only when the choice differs from the stored one |
| `preferences` | object | optional; the user's settings (gear in the main menu): how values are shown and typed. Missing until first saved; until then the browser's conventions apply. Written by the user, only when changed. See below |
| `favorites` | string[] | optional; ids of the menu points the user starred (e.g. `base.user`), in the order they were starred, at most 50, no duplicates. Shown at the top of the menu, as far as the role may read them. Only menu points of the menu can be starred; any id can be taken away. Written by the user, only when changed |
| `scratchpad` | object[] | optional; the objects the user put aside (record panel, Share › Add to scratchpad), newest first, at most 100, one entry per object: `list` (menu point id of its list), `id` (record id), `code` and `name` (optional) as they were then, `remark` (optional, up to 500 characters), `at` (date). Adding an object again moves it to the top (keeping its remark unless a new one is given). An entry stays when its object is deleted. Written by the user |
| `listDefaults` | object[] | optional; the user's own defaults: what a list opens with, at most 200, one per list and kind: `list` (menu point id), `kind` (`view` or `filter`), `view` (the `sys.view` _id; missing: the standard layout, or no filter, even if there is a default for everyone). A list and kind without an entry opens with the default for everyone. An entry whose view was deleted falls back the same way. Written by the user |

**Passwords in the list** (menu point Users): a password is never typed in or shown there. A new user gets a **temporary password**, a random code of 6 digits, which is shown once to who created the user; **Functions › Set password** (right `write.password`) gives an existing user a new one the same way. Either way only its hash is stored (`store.TemporaryPassword`), `mustChangePassword` is set, and the old password stops working. The code is never logged, and the history records only that the hash changed (`redacted`). `lastSelection`, `preferences`, `favorites`, `scratchpad` and `listDefaults` belong to the user and are not in the list either. `username` is typed in lower case and cannot change after creation; `admin` cannot be deleted (see §5).

**`preferences`** (all fields but `openInSubTab` required once the object exists; the browser formats with them, `web/src/grid/prefs.ts`):

| Field | Values | Notes |
|-------|--------|-------|
| `decimalSeparator` | `.` `,` | |
| `thousandsSeparator` | `""` (none), `" "`, `'`, `.`, `,` | Never equal to `decimalSeparator` (checked in Go) |
| `currencyPosition` | `before`, `after` | €1.12 or 1.12 € |
| `currencySpace` | bool | A space between amount and symbol |
| `currencyDecimals` | `currency`, `all` | The currency's minor units (1.12 €), or every stored decimal (1.1200000111 €) |
| `currencyNegative` | `leading`, `trailing`, `parentheses` | -1.12 €, 1.12 €-, (1.12 €) |
| `dateFormat` | `YYYY-MM-DD`, `DD.MM.YYYY`, `DD/MM/YYYY`, `MM/DD/YYYY`, `DD-MM-YYYY`, `YYYY/MM/DD` | |
| `timeFormat` | `24h`, `12h` | |
| `showSeconds` | bool | |
| `timeZone` | IANA name, or `""` | `""` = the browser's. Also the zone of days in list filters and grouping. Existence checked in Go |
| `weightUnit` | `mg`, `g`, `kg`, `lb` | Weights are shown, filtered and typed in this unit |
| `lengthUnit` | `mm`, `cm`, `m`, `in`, `yd` | Lengths likewise |
| `volumeUnit` | `ml`, `l`, `m³`, `gal`, `ft³` | Volumes likewise; optional (v13), missing: the browser's convention |
| `openInSubTab` | bool, optional (since v7) | Records opened from a list open in a sub-tab instead of the detail panel. Missing = false; not stored while false |
| `contentLanguage` | language code, optional (since v15) | The language texts in several languages (§4.2) are shown and sorted in. Missing or `""`: the browser's. Checked for its format only, so a language deleted later falls back the same way |

Units only change what the user sees and types: a field keeps its stored unit (e.g. `maxWeightKg` in kg), and typed values are converted to it exactly (1 lb = 0.45359237 kg, 1 in = 0.0254 m). The filter's text expression keeps the stored units.

The database enforces the shape of `warehouses` and `companies`: either exactly `["*"]`, or a list of distinct codes. The application has to check that the codes exist and that the access is honoured.

**Access to companies** (`list` `scope.go`): for a user who may not work for all companies, records of the other companies are not there. Not in a list, its values, totals or history, not as a row (404), not among the records a reference may name, and they cannot be changed, deleted or chosen (reason `filtered`). This applies to `base.company` itself (by its code) and to every list with a **company field** (`list.List.CompanyField`): the company a record belongs to. Records without a company are there for everyone. A collection gets a company field from its only own reference property to `base.company`; with two or more it has none, since it is not clear which one is meant. Such a user can also not give anyone `companies: ["*"]`. The access is read anew for every request, so a change applies at once.

**Access to warehouses** (`list` `scope.go`): the **warehouse chosen for the session** limits every list with a **warehouse field** (`list.List.WarehouseField`): the warehouse a record belongs to, e.g. `top.location`, `top.locationdefinition`, `top.locationranking`. Only the records of that warehouse are there; with **All** (offered to a user with more than one warehouse) those of all of the user's warehouses. The other records are not there, as with the companies: not in a list, its values, totals or history, not as a row (404), not among the records a reference may name, and a record cannot be saved with another warehouse (reason `filtered`). Records without a warehouse are there for everyone. A collection gets a warehouse field from its only own reference to `base.warehouse`; `base.warehouse` itself is not limited. A new record gets the chosen warehouse, unless it is *All*. Workflows and system jobs are not limited.

The **company chosen for the session** (or **Any**: all of the user's companies) does not limit anything by itself. When a list with a company field opens, its filter starts with *company = the chosen one*, and so do new records. A change of the company in the main menu changes that condition in the open lists, unless the user has removed it.

**At least one administrator** always remains: a change that would leave no user who is active, has the `ADMIN` role and at least one warehouse is refused at the field (reason `lastAdmin`), and so is the delete (`409 lastAdmin`). Two administrators who take each other's role at the same moment are not caught (the check runs before the write).

**Set password** also ends the user's sessions (`store.EndUserSessions`, releasing their devices): Mum notices within a heartbeat, and the next request of such a browser goes to the login page.

### `base.role`
| Field | Type | Notes |
|-------|------|-------|
| `code` | string | Unique, e.g. `ADMIN` |
| `name`, `description` | string | `description` optional |
| `permissions` | string[] | Access rights, each `*` or `<resource>:<right>` (see *Permissions* below), at most 100 characters |
| `allowedDeviceTypes` | string[] | Device type codes that users with this role may operate |

The **`ADMIN` role cannot be changed or deleted**, neither in the list (menu point Roles) nor through the rights of a collection (§8): changing it could leave nobody who may change roles. Its comments and documents can still be added.

#### Permissions

Access is granted per **menu point** of the main menu. The menu is defined in code (`server/internal/auth/menu.go`): areas (Base, Masterdata, Topology, Yard, Inbound, Inventory, Outbound, Workflow, System), each with menu points such as `base.user`. The area **Individual** (`ind`) is added to it, with a menu point for every individual collection that is enabled (§8); it shows only when there is one. A permission is

| Form | Meaning |
|------|---------|
| `*` | everything (the `ADMIN` role) |
| `<menu point>:<right>` | one right on one menu point, e.g. `base.user:write` |
| `<area>.*:<right>` | the right on all menu points of an area, e.g. `base.*:read` |
| `*:<right>` | the right on all menu points, e.g. `*:history` |

The rights are `read` (see the list and the details), `history` (see the change history, and lists as they were at a past time), `write` (create, change, deactivate; also delete comments and documents), `delete` (remove for good, with its comments and documents; refused while other documents still refer to the document, and the history keeps its last state), `comment` (add comments and documents to records; it does not allow deleting them, not even one's own) and `views` (share saved views and filters of the list with all users, change and delete shared ones, and set the defaults for everyone; saving one's own views and filters needs only `read`), plus **detailed rights** that a menu point may define under them, such as `write.password` on `base.user`. `*` as the right means all rights. Rules:

- A right includes its detailed rights: `write` includes `write.password`.
- **Any** right on a menu point includes `read`: nobody can work with what they cannot see. So `base.user:write.password` alone shows the user list and allows setting passwords, nothing more.
- The menu shows only the menu points the role may read, with the rights it holds.
- **Workflow › My tasks** is every role's, with `read` only, whatever its permissions; it has no rights to grant.
- A menu point belongs to its area, as its name says: the points of Topology (`top`) are `top.locationdefinition`, `top.locationranking`, `top.locationgroup` and `top.location`, so `top.*:write` grants them, and `base.*` or `mas.*` do not. `base.role` v6 renamed `topology.*` and the former names of these lists in the permissions.

Detailed rights so far: `base.user` has `write.password` (set passwords of other users) and `write.access` (assign roles, warehouses and companies); `base.role` has `write.permissions` (change access rights). A list field can name the detailed right that is enough to change it (`list.Field.Right`): with `base.user:write.access` alone, a role may change `roles`, `warehouses` and `companies` of users and nothing else (the other fields come read-only, and it cannot create users); with `write.password` alone it may only run Set password. Creating a record always needs `write`.

What counts is the role chosen for the session (`sys.session`), not every role of the user. A role that is no longer assigned to the user, or no longer exists, grants nothing. The validator checks only the format (`auth.PermissionPattern`, kept equal to the schema by a test); unknown menu points simply match nothing. The upgrade to v3 removed entries in the earlier format (e.g. `inventory.read`).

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
| `status` | string | `parked`, `in_use`, `defective` or `maintenance`; a status field (§2.1) |

A new device is `parked`. `parked` and `in_use` may change to every other status, `defective` only to `maintenance`, and `maintenance` to `defective` or `parked`. The upgrade to v3 set active devices to `parked` and inactive ones to `maintenance`; older history entries keep `active`.

Choosing a device for a session **claims** it (`store.ClaimDevice`): it becomes `in_use`, and `parked` again when the session ends or takes another device, unless somebody changed its status meanwhile. Offered are devices whose status is, or behaves like (§8), `parked` or `in_use`. A device of another user's session that was used within the last hour is refused, whatever its status; after an hour without a request that session is ended and the device is free. The user's own older session with the device ends at once.

### `base.strategy`
How a process decides, e.g. where to store stock. A placeholder for now: the logic of the strategies comes later. Menu point Base › Strategies.

| Field | Type | Notes |
|-------|------|-------|
| `code` | string | Unique, e.g. `FIFO` |
| `name`, `description` | string | `description` optional |
| `type` | `storeIn` \| `replenishment` \| `supply` \| `huType` \| `report` | The process the strategy is for (Store-In, Replenishment, Supply, HU-Type, Report) |
| `condition` | string | optional, long text (up to 10,000 characters); free text for now |

### `base.selector`
Decides for a process. A placeholder for now: its logic comes later. Menu point Base › Selectors.

| Field | Type | Notes |
|-------|------|-------|
| `code` | string | Unique |
| `name`, `description` | string | `description` optional |
| `type` | as `base.strategy type` | The process the selector is for |
| `usableOn` | string[] | **Can be used on**: the selector fields that may name it, each as `<collection>.<field>`, e.g. `mas.itemtype.storeInSelector` or `base.device.ind_chargeSelector` (up to 100 characters). Offered are all selector fields of the lists, titled *list › field*, e.g. *Item types › Store-In selector* |

Indexes: `code_unique`, `usableOn`.

A **selector field** names any number of selectors by their codes, and only those that can be used on that field: others are refused (`filtered`) and not offered. So a selector for `mas.itemtype storeInSelector` cannot be chosen as an Outbound selector of the same item type. Selector fields are `mas.hut storeInSelector`, `mas.itemtype storeInSelector`, `replenishmentSelector` and `outboundSelector`, `top.locationdefinition storeInSelector` (`store.SelectorFields`), and the own properties of the type `selector` (§8). A selector cannot be deleted while a selector field names it.

Upgrades: v2 removed `sorting` and `strategy`. v3 replaced `collections` by `usableOn`: each collection became all its selector fields at the time of the upgrade, those of YaWMS and the own properties of the type `selector`; a collection without any was left out. The index `collections` was dropped.

### `mas.hut`
A **handling unit type**: a kind of pallet, box, crate … that goods are kept and moved on or in. Menu point Masterdata › Handling unit types.

| Field | Type | Notes |
|-------|------|-------|
| `code` | string | Unique, e.g. `EUR1` |
| `name`, `description` | string | `description` optional |
| `owner` | string | optional, free text (e.g. a pallet pool); returnables come later |
| `loadType` | `onTop` \| `inside` | Where the goods go: on top (pallet) or inside (box, crate); new types start with `inside` |
| `outside` | `{lengthMm, widthMm, heightMm}` | Outside measures in mm, each ≥ 1 |
| `loadSpace` | `{lengthMm, widthMm, heightMm}` | In mm, each ≥ 1. Inside: the inner measures. On top: the usable area and the maximum load height above the unit |
| `flexible` | `{length, width, height}` bool | Dimensions that can be smaller than stored, e.g. with cardboard reducers: the stored measures are then the maximum |
| `taraMg` | int / long ≥ 0 | Tare weight in mg |
| `maxLoadMg` | int / long ≥ 1 | Maximum load in mg (2 t = 2,000,000,000 mg: a `long`) |
| `maxStack` | int / long ≥ 1 | How many units of this type may be stacked on each other; 1: not stackable |
| `deleteWhenEmpty` | bool | A unit of this type is deleted when it becomes empty |
| `reusable` | bool | Units of this type are used again |
| `storeInSelector` | string[] | optional; **Store-In selector**: codes of selectors that can be used on `mas.hut.storeInSelector` (`base.selector`). Called `huTypeSelector` before v4. The upgrade to v3 made a code of v2 a list, and gave `EUR1` and `PB6440` without one their seeded selector (`PALLETRACK`, `PICKSHELF`); the upgrade to v4 renamed it and dropped its old index |
| `active` | bool | Inactive types cannot be used for new handling units |

**Checks** (plausibility rules of the initial data, `base.rule` `HUT_LOAD_*`): the length and width of the load space never exceed the outside ones; with `inside`, the height neither. On top, the load height may be larger than the unit (a pallet is 144 mm high, its load 1,800 mm).

A type cannot be deleted while a stacking entry names it (as upper, lower or same-layer type).

### `mas.hutstack`
Which handling unit type goes on or into which, and how many. Menu point Masterdata › HU type stacking. Units of the **same** type on each other are `mas.hut maxStack`, not an entry here.

| Field | Type | Notes |
|-------|------|-------|
| `upper` | string | Code of the type put on or into the lower one (`mas.hut`) |
| `lower` | string | The **carrier**: code of the type that carries the upper one (`mas.hut`) |
| `perLayer` | int / long ≥ 1 | Units of the upper type per layer, e.g. 4 boxes on an EUR pallet |
| `maxLayers` | int / long ≥ 1 | Layers at most |
| `sameLayer` | string[] | Codes of other upper types that may share a layer of the carrier with this one. The relation is symmetric: an entry on either side is enough. How many of each fit in a mixed layer is not stored |
| `active` | bool | |

- **The pair is unique:** one entry per `upper` and `lower` (index `upper_lower_unique`), so one box type can go on several carriers, one entry each. A duplicate is refused at `lower`; a record made from another one starts without `lower`.
- `upper` and `lower` differ, and `sameLayer` names neither of them (plausibility rules `HUSTACK_SAME_TYPE`, `HUSTACK_SAME_LAYER`).
- Every type in `sameLayer` has its own entry for the same carrier (`notOnLower`).
- On a handling unit type the detail panel shows the entries as *Carries* (it is the carrier), *Placed on* (`upper`) and *Same layer*.

### `mas.itemtype`
An **item type**: a node of the tree that structures the items, e.g. *Goods › Food › Beverages*. Menu point Masterdata › Item types.

| Field | Type | Notes |
|-------|------|-------|
| `code` | string | Unique, e.g. `BEVERAGES` |
| `description` | string | 1–100 characters; shown beside the code |
| `parent` | string | optional; code of the parent item type (`mas.itemtype`). Without one, the type is at the top of the tree |
| `assignable` | bool | **Can be assigned**: items can be given this type; `false`: it only groups the types below it. New types start with `true` |
| `skuRules` | string | optional, long text (up to 10,000 characters); the fields an item of this type must have in the inventory. Free text until the inventory comes |
| `storeInSelector` | string[] | optional; **Store-In selector**: codes of selectors that can be used on `mas.itemtype.storeInSelector` (`base.selector`) |
| `replenishmentSelector` | string[] | optional; **Replenishment selector**: those that can be used on `mas.itemtype.replenishmentSelector` |
| `outboundSelector` | string[] | optional; **Outbound selector**: those that can be used on `mas.itemtype.outboundSelector` |

Indexes: `code_unique`, `parent`, `storeInSelector`, `replenishmentSelector`, `outboundSelector`.

- The parent is never the type itself or a type below it (`cycle`, at `parent`, `list/itemtype.go`); a tree deeper than 64 levels is refused the same way.
- A type cannot be deleted while types are below it; the detail panel shows them as *Subtypes*. A selector cannot be deleted while an item type names it (*Item types (Store-In)*, *(Replenishment)*, *(Outbound)*).
- Which selectors a type passes on to the types below it comes with their logic.

### `mas.item`
An **item**: the master data of goods of a company, by SKU. Menu point Masterdata › Items. Weights are stored in mg, measures in mm; both are shown and typed in the user's units.

| Field | Type | Notes |
|-------|------|-------|
| `company` | string | Code of the company the item belongs to (`base.company`); never changes. The company field of the list (§`base.user`, *Access to companies*) |
| `sku` | string 1–40 | **Stock keeping unit**, unique per company (index `company_sku_unique`); never changes. No spaces at the start or end; case is kept |
| `gtin` | string 1–20 | optional; the **EAN/GTIN/UPC**, as text (its digits are not checked). The same GTIN can be on several items; further codes are other IDs. v1 had a list: the upgrade keeps the first, the others become other IDs of type `GTIN` |
| `otherIds` | object[] | optional; at most 50 further IDs `{ type, value }`: `type` (1–40) is free text that only says what kind of ID it is (e.g. `MPN`), `value` 1–100. Not unique. Shown as `MPN:A-100` |
| `description`, `description2` | mltext (§4.2) | optional; texts of up to 200 and 1,000 characters. `description` is shown beside the SKU |
| `family` | string | optional (v5); a code (like the codes of the other lists, at most 32 characters): the **family** of the item, the items of the company with the same code (index `company_family`). There is no list of families. The detail panel has the tab *Family*: the other items of the family (a relation of the item to its own list, `list.Reference.Siblings`; it never prevents a delete). The workflow *Maintain item family* (§5) keeps their weights and measures the same |
| `dataStatus` | string | **Data check status**: `new` *New*, `receivable` *Can be received*, `storable` *Can be stored in*, `shippable` *Can be shipped*. New items start with `new`, or any of the others; every value can change to every other. What an item needs for each comes later with workflows |
| `itemType` | string | Code of an item type that can be assigned (`mas.itemtype assignable`, else `filtered`); default `UNKNOWN` |
| `abcClass` | string | optional; `A`, `B`, `C`, `obsolete` |
| `netWeightMg`, `grossWeightMg` | int / long ≥ 0 | optional; the gross weight is never below the net weight (rule `ITEM_GROSS_NET`) |
| `net`, `gross` | object | optional; **net** and **gross measures** `{ lengthMm, widthMm, heightMm }`, each ≥ 1: all three or none (rules `ITEM_NET_MEASURES`, `ITEM_GROSS_MEASURES`) |
| `thisSideUp` | bool | **This side up** (v3): the item stays upright; it may only be turned around its vertical axis. The upgrade to v3 gave the items of before `false` |
| `foldable` | bool | The item can be folded |
| `folded` | object[] | optional, only while `foldable`; 1–10 **folded measures** `{ lengthMm, widthMm, heightMm }` |
| `nestable` | bool | **Can be stacked in itself** |
| `nestOverheadMm` | int / long ≥ 0 | optional, only while `nestable`; **height overhead**: what each further item nested in it adds to the height |
| `container` | bool | **Smaller items can be put in it** |
| `inner` | object | optional, only while `container`; **inner measures**, all three or none (rule `ITEM_INNER_MEASURES`). None exceeds the net measure, or without net measures the gross one (rules `ITEM_INNER_LENGTH`, `_WIDTH`, `_HEIGHT`) |
| `customs` | object | `commodityCode` (6–14 digits: HS, CN or TARIC), `supplementaryUnit` (a supplementary unit of the EU Combined Nomenclature, e.g. `p/st`, `l alc. 100 %`), `supplementaryFactor` (> 0, supplementary units per item), `description` (≤ 512), `originCountry` (default **country of origin**, a code of `base.country`), all optional; the control flags `dualUse`, `dangerousGoods`, `excise`, `cbam`, `eudr` (bool, required) |
| `values` | object | optional; `purchase`, `standard`, `customs`, `sales`, `insurance` (int / long / decimal ≥ 0, per piece) in the currency of the company. Lists show them with that currency (the row gets `company@currency`, `list.CurrencyKey`); they have no sum or average |
| `active` | bool | |

Indexes: `company_sku_unique`, `company_gtin`, `otherIds_value`, `itemType`, `dataStatus`, `company_family`.

- A field that is used **only while** a yes/no field is yes (`folded`, `nestOverheadMm`, `inner`; `list.Field.ShownIf`) is hidden in the form while it is no, and saving removes its value then. With `ShownFor` the field depends on the values of a choice field instead (`base.workflowstep` `condition` and `set` on its `type`).
- Removing all three values of a set of measures removes the object (`net`, not an empty `{}`).
- Quick search: SKU, the descriptions in every language, the GTIN and the values of the other IDs.
- The form shows the nesting and container fields together, under *Nesting*.
- An item is **either foldable or nested**: `foldable` excludes `nestable` and `container` (`list.Field.Excludes`). The form disables the others while one is ticked; a save that has both is refused at the field it sets (`excludes`), or at both for an item from before.
- An item type, a company, a language and a country cannot be deleted while an item uses it; the item type, the company and the country show the items as *Items*.
- An item cannot be deleted while it has handling unit types (`mas.itemhut`); the detail panel shows them as *HU types*.
- **Functions › Assign handling unit types** (right `write` on `mas.itemhut`): see `mas.itemhut`.

### `mas.itemhut`
The **handling unit types of an item**: which types an item goes on or into, with how many pieces at most. Menu point Masterdata › Item HU types. An entry has no code of its own: it is the item and the type.

| Field | Type | Notes |
|-------|------|-------|
| `company` | string | Code of the company of the item (`base.company`); never changes. The company field of the list |
| `sku` | string 1–40 | SKU of the item; never changes. Together with `company` it must name an item (`noReference` at `sku`): no single reference field can check that |
| `hut` | string | Code of the handling unit type (`mas.hut`) |
| `maxQty` | int / long ≥ 1 | **Max. quantity**: pieces on or in one unit of the type |
| `calculated` | bool | The max. quantity was calculated. Read-only in the list: only the function sets it; a new entry, or a changed `maxQty` or `hut`, is not calculated |
| `pattern` | string 1–500 | optional; how the pieces are placed: the text of the calculation, or what the user typed |
| `active` | bool | |

Indexes: `company_sku_hut_unique` (the item has a type once; `duplicate` at `hut`), `hut`.

- A handling unit type cannot be deleted while an entry names it; its detail panel shows them as *Items*. The company shows them as *Item HU types*.
- The item's *HU types* tab is limited to the item's company and SKU: a reference with further fields (`list.Reference.With`), which the delete check uses too.

**Assign handling unit types** (a function of the item, `list/itemhut.go`) shows every active handling unit type (and inactive ones the item has), the item's types ticked; a search above them shows only the types whose code or name has each of its words. For each ticked type the user either ticks **Calculate max quantity** or types a max. quantity and, optionally, a pattern. Unticking a type removes its entry. Save writes all new, changed and removed entries in one transaction (`store.WriteVersioned`), and only those that change. If an entry changed meanwhile (another version, added or removed by someone else), nothing is written (`versionConflict`). Refused rows come back at `rows.<i>.<field>`: `required`, `tooSmall` (max. quantity), `tooLong` (pattern), `duplicate`, `noReference`, `filtered` (an inactive type that is new), `noMeasures`, `doesNotFit`. A new type comes `active`.

**The calculation** (`list/fit.go`), all in mm and mg:

- **Space**: the load space of the type (`loadSpace`; where flexible, its maximum), and its max. load.
- **Measures** of the item: the gross measures, else the net ones; without either the item has `noMeasures`. A foldable item is also tried with each of its folded measures.
- **Turning**: with *This side up* a piece only turns around its vertical axis; else it may stand on any side.
- **Layers**: a layer is filled by the best guillotine cutting of the floor on its raster points (Herz 1972, Beasley 1985), so the pieces of one layer may be turned differently. Beyond 20,000 states (pieces small against the floor) the better of the plain grids and the splits into two grids is taken. The layers, each with the piece on another side, are combined to the most pieces within the height (an unbounded knapsack), so layers of different heights can be mixed.
- **Nesting**: a nestable item with a height overhead is also placed in columns of pieces nested along their height: a column of *n* pieces is *height + (n − 1) × overhead* high. Columns stand upright, or, unless this side is up, lie along the length or the width of the space. A nestable item without an overhead is not nested. With an overhead of 0 a column is limited only by the weight, and is not used without one.
- **Weight**: the gross weight, else the net weight, of a piece: at most *max. load ÷ weight* pieces. Without a weight, only the space limits.
- The most pieces of all these ways is saved; if not one fits, the row has `doesNotFit`. The pattern says how, e.g. `Gross 300 × 200 × 100 mm · 18 layers × 16 (height up, 4 × 4) · limited by weight (288 → 150)`, or `Folded 1 …`, `nested upright: 4 columns of 11 (2 × 2)`. A layer that is not a plain grid is `mixed`.
- Not tried: patterns that a guillotine cutting cannot make (such as the pinwheel), and parts of the space with different heights side by side. The quantity is then less than the most possible, never more.
- There is no automatic recalculation: when measures, weights or the load space change, the item's function, or the function of the entries below, calculates again.

**Recalculate max. quantity** (a function of the entries, right `write` on `mas.itemhut`) runs on each selected entry, one after the other (`list.Action.Multi`): a calculated entry gets the quantity and the pattern the calculation gives now, and is written only if they change; an entry typed in stays as it is. The message bar shows the progress, with *Stop*, and then the result, e.g. *12 updated, 30 unchanged*, with the entries that failed and why: `noMeasures` or `doesNotFit` at `maxQty`, `noReference` at `sku` or `hut`, or `versionConflict` if it changed since the list loaded it.

### `top.locationdefinition`
A **location definition** describes a block of storage locations of a warehouse by its dimensions (aisle, column, level …), e.g. a high rack. Menu point Topology › Location definitions. Its groups and locations are made from it (*Create and update locations*, below); a create or a change starts the workflow `MAINTAIN_LOCATIONS`, which does that in the background.

| Field | Type | Notes |
|-------|------|-------|
| `code` | string | Unique across all warehouses, e.g. `WH1-HR` |
| `warehouse` | string | The warehouse (`base.warehouse`); cannot change |
| `description` | string | optional |
| `type` | `device` \| `buffer` \| `yard` \| `dock` \| `inbound` \| `transferManual` \| `transferAutomation` \| `palletRack` \| `pickingRack` \| `automaticStorage` \| `packing` \| `loading` | The type of its locations |
| `dimensions` | `[{name, charset, from, to}]` | 1–8. `name`: one letter `A`–`Z`, unique. `charset`: `numeric` (*0-9*) or `alpha` (*A-Z*). `from`, `to`: the range, of the charset's characters only, both of the same length (1–32), `from` ≤ `to`, e.g. `001`–`027` |
| `format` | string | The dimension letters in the order of the code, each dimension once, e.g. `ABC`: the code is their values, joined (at most 32 characters) |
| `displayFormat` | string 1–64 | How the code is shown: a letter of a dimension or a derived dimension is replaced by its value, any other character is kept, e.g. `A-B-C` gives `01-003-02` |
| `storeInSelector` | string[] | optional; **Store-In selection**: codes of selectors that can be used on `top.locationdefinition.storeInSelector` |
| `checkCode` | `num3` \| `alnum6` | The **check code** of each location: 3 digits, or 6 characters of the safe alphabet of the number ranges (no I, L, O, Q). Both from SHA-256 of `<warehouse>/<code>`, so they never change |
| `exceptions` | `[{pattern}]` | optional, at most 100: codes **not** to create, of the code's length, `*` for any one character, e.g. `L0**07*` |
| `derivedDimensions` | `[{name, of, from, to, value}]` | optional, at most 100 ranges (v2): **derived dimensions**, e.g. the walkways `W` of the rows `A`: `W A 01 02 01`, `W A 03 04 02` … give the rows 01–02 the walkway 01. `name`: a letter that is no dimension, at most 4 such letters; `of`: the dimension, the same for all ranges of a letter; `from`, `to`: a range of its values; `value`: the value of the derived dimension, equally long for all ranges of a letter. The ranges of a letter cover every value of the dimension (`required` otherwise), without overlaps (`duplicate`); they may reach beyond it. Not part of the code: `displayFormat`, `groupBy` and the rankings use the letter like a dimension |
| `groupPatterns` | `[{groupType, groupBy}]` | optional, at most 20, one per group type: the **logical groups** (`top.locationgroup`). `groupType`: `measurements`, `dynamicWidth`, `weightLimit`, `deviceExclusive`, `organisational`, `costing`. `groupBy`: letters of dimensions or derived dimensions, e.g. `AC` or `W` (a device-exclusive group per walkway): a group per combination of their values; none: one group for the definition |
| `active` | bool | An inactive definition has no active locations |

Indexes: `code_unique`, `warehouse`, `storeInSelector`.

**Checks** (`location.Definition.Check`, on save): the letters and ranges as above, every letter of `format` a dimension and of `groupBy` a (derived) dimension, the derived dimensions as above, the patterns of the code's length, a group code of at most 32 characters, and at most 100,000 locations. A definition cannot be deleted while a ranking, a group or a location names it.

**Create and update locations** (`upsertLocations`, `internal/location`; a function of the definitions, right `write`, on each selected one, `list.Action.Multi`; also the job of `MAINTAIN_LOCATIONS`):

1. The locations the definition makes now: every combination of the values of its dimensions, the last letter of `format` counting fastest, without the exceptions; none if it is inactive.
2. **Groups**: a missing group is created (code, warehouse, definition, type, active); a group without active locations becomes inactive, and active again when it has some. What users typed into a group is never changed.
3. **Locations**: a new one is created; an existing one is updated only where it differs (display code, check code, type, selectors, groups, the values copied from the groups, the ranks). A location the definition no longer makes is **never deleted**: it becomes inactive and loses its ranks. A location of another definition of the warehouse with the same code fails the run while it is active, and is taken over while it is inactive.
4. The **ranks** of the active rankings of the definition (`top.locationranking`).

The writes go in transactions of 1,000 documents (`store.InsertVersionedMany`, `UpdateVersionedMany`), versioned as the user or `workflow:MAINTAIN_LOCATIONS`; a run that stopped halfway is made good by the next. The message bar reports what it did, e.g. *WH1-HR: locations: 4980 created, 0 updated, 0 unchanged, 0 deactivated; groups: 610 created.* (`list.Action.Reports`).

### `top.locationgroup`
A **location group**, made by a group pattern of a definition: e.g. the measurements of all locations of an aisle and level. Menu point Topology › Location groups; groups are never created by hand (`list.List.NoCreate`).

| Field | Type | Notes |
|-------|------|-------|
| `code` | string | Unique: `<definition>-<letter of the type>-<values of groupBy>`, e.g. `WH1-HR-M-01-03`; the letters are `M` measurements, `W` dynamic width, `L` weight limit, `D` device exclusive, `O` organisational, `C` costing |
| `warehouse`, `definition`, `groupType` | string | As made; read-only |
| `lengthMm`, `widthMm`, `heightMm` | int / long ≥ 1 | optional; measurements only |
| `groupWidthMm` | int / long ≥ 1 | optional; dynamic width only: the width of the group |
| `maxWeightMg` | int / long ≥ 1 | optional; weight limit only |
| `maxDevices` | int / long ≥ 1 | optional; device exclusive only: how many devices may be in it at once |
| `responsibleUser` | string | optional; organisational only (`base.user`) |
| `costCenter`, `costValue` | string 1–40; decimal ≥ 0 | optional; costing only |
| `active` | bool | Read-only: whether active locations belong to it |

Indexes: `code_unique`, `definition`, `responsibleUser` (sparse). Its values are copied to its locations (`MAINTAIN_LOCATIONS`, trigger `LOCGROUP_CHANGED`).

### `top.location`
A **storage location**. Menu point Topology › Locations; read-only, only *Create and update locations* writes it.

| Field | Type | Notes |
|-------|------|-------|
| `warehouse`, `code` | string | Unique together (`warehouse_code_unique`); `code` as `format` makes it |
| `displayCode` | string | As `displayFormat` makes it |
| `checksum` | string | The check code (`checkCode` of the definition) |
| `definition`, `type`, `storeInSelector` | | Of the definition |
| `dimensions` | `[{name, value}]` | The values of the dimensions, then of the derived dimensions (v2: up to 12) |
| `groups` | `[{groupType, group}]` | Its groups (`top.locationgroup`) |
| `lengthMm` … `costValue` | | Copied from its groups, as they have them |
| `ranks` | `{abcA, abcB, abcC, inventory, pick}` | optional, each ≥ 1: its rank in each active ranking of the definition |
| `active` | bool | Inactive: the definition no longer makes it |

Indexes: `warehouse_code_unique`, `definition`, `groups_group`, `storeInSelector`, `responsibleUser` (sparse).

### `top.locationranking`
The **order** of the locations of a definition for a purpose. Menu point Topology › Location rankings.

| Field | Type | Notes |
|-------|------|-------|
| `definition` | string | The definition; cannot change |
| `warehouse` | string | The warehouse of the definition, set from it on create; read-only (v3; the upgrade sets it). The warehouse field of the list: a session sees only the rankings of its warehouses (§`base.user`, *Access to warehouses*) |
| `rankingType` | `abcA` \| `abcB` \| `abcC` \| `inventory` \| `pick` | ABC class A, B, C, physical inventory count, pick order; unique per definition; cannot change |
| `description` | string | optional |
| `method` | `sorting` \| `weighted` | |
| `sorting` | `[{dimension, min, max, desc, alternate}]` | Sorting only, at most 8: the keys (dimensions or derived dimensions), in order, each ascending or descending. With `min` or `max`, only the locations whose value is in the range are ranked. With `alternate` (v2, optional), the next key changes its direction with each value of this one, in the order ranked: a **serpentine** path, e.g. `W` alternate, `B`, `A`, `C`: the columns of walkway 01 up, of 02 down, of 03 up …, in each column both rows, level by level |
| `weighted` | `[{property, weight}]` | Weighted only, at most 20: a dimension letter (the position of the value in its range; of a derived dimension, among its values) or a numeric property of the location (e.g. `heightMm`), times its weight (whole, −1,000,000 to 1,000,000). Lowest sum first |
| `active` | bool | |

Ties go by the code. The ranks run 1…n over the active locations that qualify. Indexes `definition_rankingType_unique`, `warehouse`.

### `base.language`
A **language** that texts can be kept in (§4.2). Menu point Base › Languages. The codes are an exception to the uppercase codes elsewhere: ISO 639 and BCP 47 codes are lowercase, and the browser uses them so.

| Field | Type | Notes |
|-------|------|-------|
| `code` | string `^[a-z]{2,3}(-[a-z0-9]{2,8})*$`, ≤ 35 | Unique, e.g. `de`, or with a region or script, e.g. `pt-br`, `zh-hant` |
| `name` | string 1–100 | English name, e.g. `German` |
| `nativeName` | string ≤ 100 | optional, e.g. `Deutsch` |
| `active` | bool | Inactive languages are not offered for texts |

Index: `code_unique`. A language cannot be deleted while a text or a country uses it; set it inactive instead.

### `base.country`
A **country** by its ISO 3166-1 codes. Menu point Base › Countries. Addresses (`countryCode`) and items (`customs.originCountry`) name it by its alpha-2 code.

| Field | Type | Notes |
|-------|------|-------|
| `code` | string `^[A-Z]{2}$` | Unique, set once: ISO 3166-1 alpha-2, e.g. `DE` |
| `name` | string 1–100 | English short name, e.g. `Germany` |
| `alpha3` | string `^[A-Z]{3}$` | Unique: ISO 3166-1 alpha-3, e.g. `DEU` |
| `numericCode` | string `^[0-9]{3}$` | optional, unique where given: ISO 3166-1 numeric, with leading zeros, e.g. `004`. User-assigned codes such as `XK` (Kosovo) have none |
| `languages` | string[] | **Default languages**, codes of `base.language` (`noReference` otherwise), the main one first, e.g. `de`, `fr`, `it`, `rm`; `[]` for none. Stored in lower case |
| `customsUnion` | enum | optional: `EU` (European Union), `EAEU` (Eurasian Economic Union), `CH_LI` (Switzerland and Liechtenstein), `GCC` (Gulf Cooperation Council), `SACU` (Southern African Customs Union) |
| `active` | bool | Inactive countries are not offered any more |

Indexes: `code_unique`, `alpha3_unique`, `numericCode_unique` (only where there is one).

- A country cannot be deleted while a company, a warehouse or an item uses it; the detail panel shows them as *Companies*, *Warehouses* and *Items*.
- The **EU** customs union holds the 27 member states, Monaco, and the parts of the EU that have codes of their own: Åland (`AX`), French Guiana (`GF`), Guadeloupe (`GP`), Martinique (`MQ`), Mayotte (`YT`), Réunion (`RE`) and Saint Martin (`MF`). Andorra, San Marino and Türkiye have separate customs unions with the EU for some goods and are not in it.

### `base.rule`
A **plausibility rule**: a condition that the records of a list must meet when they are saved. Menu point Base › Plausibility rules. The checks built into YaWMS that rules can express are rules of the initial data (§5); the others stay in Go (`List.verify`, `guard`, the field checks).

| Field | Type | Notes |
|-------|------|-------|
| `code` | string | Unique, e.g. `ITEM_GROSS_NET` |
| `title` | string 1–100 | |
| `description` | string | optional |
| `collection` | string | The list it checks, e.g. `mas.item`: one whose records are saved through the list; never changes |
| `severity` | `error` \| `warning` | `error`: the save is refused. `warning`: the user is asked and saves anyway |
| `when` | string | optional; the condition under which the rule applies (a filter tree as JSON); none: always |
| `require` | string | The condition a record must meet where the rule applies |
| `message` | mltext (§4.2) | What the user is shown: in the content language, else English, else the first text |
| `fields` | string[] | Fields of the list the message is shown at; `[]`: the record as a whole |
| `active` | bool | Inactive rules are not checked |

Indexes: `code_unique`, `collection`.

**Conditions** are filter trees of the rule's list (`list/filter.go`), with the semantics of the filter (like, empty, in …), evaluated on the record as it would be saved (`list/rules.go`). They can also:

- use the **fields of related records**: `itemType.assignable` is `assignable` of the item type the item names, up to 3 references away (each a field with `RefersTo`). A step takes the longest name that is a field, so `net.lengthMm` stays one field;
- **compare a field with another** (`valueField`; `=`, `≠`, `<`, `≤`, `>`, `≥`; formula `grossWeightMg >= [netWeightMg]`). A side without a value makes the comparison false, but `=` of two empty sides and `≠` of one;
- **count records that refer to the record** (`{"op": "count", "ref": "<list>:<field>", "where": {…}, "cmp": "gt", "value": 0}`; formula `count([Items] where abcClass = A) = 0`): one of the list's relations, filtered by `where` like that list. A relation with more than one key field counts the records that match all of them, e.g. `mas.itemhut:sku` of an item: the entries with its SKU and its company.

The editor is the filter bar with these additions. A rule is checked against its list when it is saved (`unknownField` … at `when`, `require`, `fields`); one that no longer fits, e.g. after a property was removed, is left out until it is corrected.

**When**: on every save through a list (create, change, each record of *Save for all*), after the checks built in, before the write. Not on actions (e.g. *Assign handling unit types*), upgrades or the initial data. Errors come with `422 {"error": "invalid", "fields": {…: "rule"}, "rules": [{code, title, severity, message, fields}]}`; warnings, only where there are no errors, with `422 {"error": "warnings", "rules": […]}`, and the save again with `"confirmed": [codes]` goes through.

**Not as rules** (they stay in Go): the currency of a company while its items have values (needs the value before the change), the item type tree without cycles (any depth), each stacking pair once and the same-layer types each with an entry of their own (records of the same list compared with this one), an item HU type naming an existing item and each type once (keys of two fields), the last administrator, and the checks of single fields (required, pattern, lengths, limits, time zone, references, status transitions, `excludes`).

### `base.numberrange`
A **number range**: gives out numbers, e.g. the codes of the workflow runs. Menu point Base › Number ranges.

| Field | Type | Notes |
|-------|------|-------|
| `code` | string | Unique, e.g. `WORKFLOW_RUN` |
| `description` | string 1–100 | optional |
| `type` | `uuid` \| `uuid7` \| `sscc` \| `flexible` | UUID (random, v4), UUID (date sorted, v7), SSCC, Flexible. A new range is `flexible` |
| `ssccExtension` | int 0–9 | SSCC: the extension digit; none: 0 |
| `ssccCompanyPrefix` | string, 7–10 digits | SSCC: the GS1 company prefix; required |
| `prefix` | string ≤ 12 | Flexible, optional: in front, `A-Z 0-9 _ . -` |
| `separator` | `-` \| `_` \| `.` \| `/` | Flexible, optional: between the prefix, the date and the counter (v3) |
| `datePart` | `YYYY` \| `YYYYMM` \| `YYYYMMDD` \| `YYYY-MM` \| `YYYY-MM-DD` | Flexible, optional: the date after the prefix, in the server's time zone (the last two v6) |
| `counter` | `numeric` \| `hex` \| `alphanumeric` \| `safe` | Flexible: `0-9`; `0-9 A-F`; `0-9 A-Z`; safe: `0-9` and `A-Z` without `I`, `L`, `O`, `Q`, the letters easily mistaken for `0` and `1` (32 characters; v5, before also without `0` and `1`). Required; a new range: `numeric` |
| `fixedLength` | bool | Flexible: the counter has `length` characters (v4) |
| `length` | int 1–12 | With a fixed length, required: the counter is padded in front to it with `0` and can count no further. With the prefix, the separators and the date at most 32 characters (`tooLarge`) |
| `last` | string | SSCC, flexible: the counter of the last number given out, in the counter's characters (of an SSCC digits) as in that number, e.g. `000A3F`; none: none yet. Entered with or without the padding; refused with a character the counter does not have (`invalid`) or beyond what the range can count to (`tooLarge`). v4; before, `number` (long) |
| `period` | string | Flexible with a date, read-only: the date of the last number given out, as in the number (`2026-12`) |

Index: `code_unique`. The fields of the other types are removed with a save (`shownIf`), `period` with the date, `length` with the fixed length. v3 removed `timeZone` (v2), the upgrade takes it out of the ranges. The upgrade to v6 gives `WORKFLOW_RUN` the format `YYYY-MM-xxxxxx` if it is still as YaWMS created it (numeric, nothing else set); its counter starts again at 1.

`store.NextNumber(code)` gives out the next number:

- **UUID**: a new UUID as 32 hex digits in upper case, without the dashes, so that it is a code: `3D0F1B9E6C1A4F8E9B7D2A5C8E4F1A60`; the range does not change. A v7 UUID starts with the milliseconds since 1970, so later ones sort after earlier ones. The client shows it with the dashes, in lower case (`3d0f1b9e-6c1a-4f8e-9b7d-2a5c8e4f1a60`): in the fields that hold the numbers of a range (`numberRange` of the field: the run codes, `workflowRuns`), in the title of a record and in messages; a filter value typed with the dashes is looked for without (`store.StoredUUID`).
- **SSCC**: 18 digits: the extension digit, the company prefix, `last + 1` as the serial reference (16 digits minus the company prefix, padded with `0`) and the GS1 check digit (modulo 10), e.g. `106141411234567897`.
- **Flexible**: the prefix, the date of today in the server's time zone and the counter `last + 1`, with the separator between those that are there, e.g. `WF-202612-A0DF3C` (prefix `WF`, separator `-`, `YYYYMM`, hexadecimal, fixed length 6); with a date that is not the `period` of the last number, the counter starts again at 1. A last counter value that is entered (saved through the list) loses its `period`: it counts for today, so the next number goes on from it.

A counting range (SSCC, flexible) gets the new `last` (and `period`) with a new version and its history entry, in a transaction of its own; two at once never get the same number. A number is never given out twice; one taken by a save that then fails stays unused (a gap). A flexible number has at most 32 characters: without a fixed length, the counter has what the prefix, the separators and the date leave. A range whose counter has reached the most it can be (by the serial reference of an SSCC, the length of a flexible counter or the 32 characters) gives out none (`ErrRangeExhausted`); a save that sets `last` beyond it is refused (`tooLarge`).

The ranges YaWMS draws codes from (`store.CodeRanges`: `WORKFLOW_RUN`) must give codes, of `A-Z 0-9 _ . -` and at most 32 characters: no separator `/` (`notForCodes`). UUIDs are codes, without their dashes. They cannot be deleted (a new one would start again at 1).

### `base.workflowdefinition`
A **workflow**. Menu point Base › Workflows.

| Field | Type | Notes |
|-------|------|-------|
| `code` | string | Unique, e.g. `MAINTAIN_ITEM` |
| `description` | string 1–100 | |
| `active` | bool | An inactive workflow starts no runs; its open runs go on |

Index: `code_unique`. A workflow named by a trigger, a step or a run cannot be deleted.

### `base.workflowtrigger`
What **starts a run** of a workflow. Menu point Base › Workflow triggers. A trigger watches one list and, for a change, some of its properties, or it starts its workflow by time.

| Field | Type | Notes |
|-------|------|-------|
| `code` | string | Unique, e.g. `ITEM_CREATED` |
| `description` | string | optional |
| `workflow` | string | The workflow (`base.workflowdefinition`) |
| `list` | string | The list it watches, e.g. `mas.item`: one whose records are saved through the list; never changes. Required, but not for `cycle`, which has none |
| `event` | `create` \| `change` \| `delete` \| `cycle` | `cycle` (v3, *Every N minutes*): Dad starts the workflow by time (§Workflows) |
| `everyMinutes` | int 1–525,600 | For `cycle` only, and required there (v3): the minutes from one start to the next |
| `fields` | string[] | For `change` only, and required there (1–50): the properties whose change fires it, any of them; properties of the list that can be changed. v2; v1 had one (`field`), which the upgrade moves here |
| `queueBy` | string[] | optional (v2), at most 10: properties of the list. The runs it starts for records with the same values of them (all set) form a **queue** (`workflow.run.queue`): after their approval steps, they do their steps in the order they were started (§Workflows) |
| `onePerObject` | bool | **Only one per object**: it fires at most once per record (no run of this trigger for the record yet) |
| `when` | string | optional; a condition of the list (§`base.rule`) the record must meet: as saved, or its last state for `delete` |
| `active` | bool | |

Indexes: `code_unique`, `workflow`, `list_event`.

### `base.workflowstep`
A **step** of a workflow. Menu point Base › Workflow steps. A run does its steps one after the other, by `seq`; the steps in a loop (`parent`) are done for each record of the loop, by `seq` too.

| Field | Type | Notes |
|-------|------|-------|
| `code` | string | Unique, e.g. `ITEM_TYPE` |
| `workflow` | string | The workflow |
| `seq` | int 1–999999 | The order; unique per workflow |
| `title` | string 1–100 | |
| `description` | string | optional |
| `type` | `clientTask` (*Client task*) \| `systemAction` (*Update object*) \| `approval` (*Approval*) \| `loop` (*Loop*) \| `copy` (*Copy changed fields*) \| `upsert` (*Create or update record*) \| `job` (*System job*) | v4 added four, v5 `job`. The steps of a cyclic workflow are all system jobs: checked when a trigger or a step is saved. Since v6 a workflow of a list can have system jobs too, but not in a loop. A step with steps in it stays a loop. Warehouse tasks, system decisions and system calls come later |
| `parent` | string | optional (v4); the loop step of the same workflow the step is in (at most 10 levels; no cycles). Copy and upsert steps are always in a loop, client tasks and approvals never. The form of a loop has the tab *Steps in the loop* |
| `job` | `cleanupLogs` \| `upsertLocations` | *System job* only, required there (v5): what it does, one of the jobs built into YaWMS (`internal/jobs`). `cleanupLogs` deletes the entries of `sys.logs` that are older than `base.config` allows. `upsertLocations` (v6) does *Create and update locations* for the definition of the run's object: the definition itself, or that of a location group or ranking (of a deleted ranking, as it was) |
| `list` | string | Required, but not for a system job. The records the step is about: the run's object if it is the object's list, else its related records of this list. In a loop: for *Update object* and *Copy changed fields*, the list of the loop (they change its record); for a loop, the records it goes through; for *Create or update record*, the list it writes |
| `of` | `object` \| `parent` | **Records of**, loop only (v4, default `object`): whose records the loop goes through: *The run's object* (`object`), or *The record of the enclosing loop* (`parent`, only in a loop). They are the related records of `list` (exactly one relation); a loop over the list of that record goes through its **family** (siblings, e.g. the items of the family), the record itself included. More than 1,000 records are an error |
| `onlyIf` | string | optional (v4); `<APPROVAL_STEP>:<param>`: an earlier approval step and one of its questions. Unless it was answered yes, the step (and a loop with all its steps) is `skipped` |
| `params` | `[{name, title}]` | Approval only (v4), at most 10: the **questions** of the approval, yes or no (no unless the approver ticks them). `name` (letters, digits, `_`; unique) names it in `onlyIf` |
| `fields` | string[] | *Copy changed fields* only, required there (v4): the properties copied to the record of the loop, of those the run's changes hold (`workflow.run.changes`); changes of others are not copied |
| `match` | string[] | *Create or update record* only, required there (v4): the properties of `list` that find the record to update (all of them in `set`); without one it is created |
| `condition` | string | **Done when** (client task only, required there; the form shows it only then, and a save of another type removes it): a condition of `list` |
| `set` | `[{field, value, from}]` | *Update object* and *Create or update record* only, required there (shown and kept only then, like `condition`), at most 20: the properties of `list` to set. The value is typed as in a filter: a number, `true`, a JSON array, or text; empty clears the property. Instead of a value, `from` (v4) takes it from the object or the record of an enclosing loop: `object:<property>` or `<LOOP_STEP>:<property>`. A record that is created can get properties that never change (e.g. the company); an update leaves them and the `match` properties as they are |
| `assignTo` | string[] | **Assign to**, client task and approval only (shown and kept only then): the roles (`base.role` codes) whose **My tasks** show the step while it is to be done; for an approval, also the roles that may decide. Empty or missing: all roles. v3. A role named here cannot be deleted |
| `cancel` | `allowed` \| `warning` \| `forbidden` | **Cancelling once in progress or done**: whether a run whose step is in progress (`wip`) or done may be cancelled or restarted: always, after the user confirmed `cancelWarning`, or not at all. v2; the upgrade gave existing steps `allowed` |
| `cancelWarning` | string 1–1000 | **Warning**, for `warning` only and required there (shown and kept only then) |
| `active` | bool | An inactive step is not part of new runs |

Indexes: `code_unique`, `workflow_seq_unique`.

### `workflow.run`
A **run** of a workflow, started by a trigger: for a record (the object), or by time (event `cycle`), without an object. Menu point Workflow › Runs; read-only, with its run steps as a tab.

| Field | Type | Notes |
|-------|------|-------|
| `code` | string | The next number of the number range `WORKFLOW_RUN`: `2026-12-000001`, `2026-12-000002`, … |
| `workflow`, `trigger` | string | |
| `event` | string | What fired: `create`, `change`, `delete`, `cycle` (v5, *Scheduled*) |
| `list`, `record` | string, objectId | The object the run is about; missing for `cycle` (v5) |
| `key` | string | optional; the object's key (e.g. the SKU), which stays when it is deleted |
| `status` | `active` → `done`; `active` → `cancelled`; `active` → `failed` | Status field (§2.1); `cancelled` (v2) by *Cancel workflow* or *Restart workflow*; `failed` (v5) only for `cycle` |
| `doneAt`, `cancelledAt`, `failedAt` | date | optional |
| `message` | string | optional (v5); why it failed |
| `restartOf` | string | optional (v2); the run that the restart which started this one cancelled. That run shows this one as *Restarted as* |
| `changes` | `[{field, before, after}]` | optional (v4), at most 50; for a change trigger: the properties of `fields` that changed, as stored before and after the save; a property of a group whose properties go together (e.g. `gross.lengthMm`) brings the others of `fields` in its group. What the approval shows and *Copy changed fields* copies |
| `queue` | string | optional (v4); the trigger's queue: the workflow and the values of `queueBy` (`MAINTAIN_FAMILY/OWN/F1`) |
| `queuedAt` | date | optional (v4); when the run joined the queue; a restart keeps it, and the place in the queue |

Indexes: `code_unique`, `record_status`, `trigger_record`, `list_status`, `workflow`, `restartOf` (sparse), `queue_status` (sparse), `event_status`.

**Functions** (`list/workflow_cancel.go`), for an active run, with the right `write` on Workflow › Runs:

- **Cancel workflow**: the run and its steps that are not done become `cancelled` (`cancelledAt`), and the run is taken out of the object's `workflowRuns` (if the object still exists), in one transaction. The object's history names the run (`workflowRun`); the run itself keeps `list`, `record` and `key`. v3; the upgrade took the runs cancelled before out of their objects.
- **Restart workflow**: the same, and in the same transaction a new run of the workflow for the same object, with the trigger and event of the old one, its steps as the workflow has them now and `restartOf`; the object has it in its `workflowRuns` instead of the old one. Steps that hold already are done at once. Refused if the object no longer exists (`objectGone`).

- **Retry workflow** (`list/workflow_approval.go`): checks the active step again now, e.g. a loop that stopped at a record that has been fixed since.

Cancel and restart first ask the steps of the run that are in progress or done (`cancel` of their step; a step that is gone allows it): with one that forbids it, the dialog names those steps and the function is refused (`cancelForbidden`); with warnings, the dialog shows them and the user confirms (`confirmed`, else `required`). A run that is not active is refused (`notActive`), and so are all three functions for an active run of a cycle (`jobRun`): a Child is doing it.

### `workflow.runstep`
A **step of a run**, copied from the active steps of the workflow when the run starts. Menu point Workflow › Run steps; read-only.

| Field | Type | Notes |
|-------|------|-------|
| `run` | string | The run's code |
| `workflow`, `step`, `seq`, `title`, `type`, `list`, `parent`, `job` | | As in the step when the run started (`parent` v3; `job` v4, a system job has no `list`) |
| `result` | string | optional (v4), system job only: what it did, e.g. how many entries it deleted |
| `status` | `waiting` → `active` → `wip` → `done`; `active` → `done`; `wip` → `active`; `waiting`, `active`, `wip` → `cancelled`; `waiting`, `active` → `skipped`; `active` → `failed` | Status field; `failed` (v4) is a system job of a cycle that failed, and the steps after it are `cancelled`; the first step not in a loop starts `active`, the others `waiting`. `wip` (*Work in progress*): a system job of a run with an object while a job Child does it; `wip → active` (v5) gives it back; `cancelled` (v2) with its run; `skipped` (v3): not done, its `onlyIf` was answered no. The steps in a loop keep their status while the loop runs, and get the loop's at its end |
| `decision`, `decidedBy`, `decidedAt`, `params` | | Approval only (v3): `approved` or `rejected`, by whom (`user:<name>`), when, and the answers to the questions (`{name: bool}`) |
| `loopDone`, `loopTotal` | int | Loop only (v3): how many of its records are done |
| `activatedAt`, `doneAt`, `cancelledAt` | date | optional |
| `message` | string | optional; why the step could not be done, e.g. an update of the object that a check refused |

Indexes: `run_seq`, `status_type`, `step`.

### Workflows
The engine (`list/workflow_engine.go`) runs in the session Child, in the request that saves the record.

- **Start**: on a save through a list (create, change) the triggers of the list and event are checked against the record as it will be saved; a change trigger only fires when one of its properties changes, and keeps their changes in the run (`changes`). Each trigger that fires takes a run code and adds the run, its run steps and the run code in the record's `workflowRuns` to the record's write, **in one transaction**: the record never exists without its runs. A delete trigger starts its run after the delete. Triggers whose workflow is inactive, or that no longer fit their list, are left out.
- **Advance**: after every save, delete and function (e.g. *Assign handling unit types*), the active runs of the record and of the records it is a relation of (saving an item HU type advances its item's runs) are checked. The active step is done when it holds: a **client task** when its condition holds for the object, or for all its related records of the step's list (at least one); an **Update object** step when it has set its properties on each of them. Then the next step is activated; with none left, the run is `done`. A new run is advanced at once, so steps that already hold are done right away.
- **Update object** steps go through the checks of the target's list (field checks, references, rules, status transitions; warnings count as confirmed) and are written as the actor `workflow:<code>`, with `workflowRun` in the history entry. Their writes start and advance runs in turn, at most 5 levels deep. A step that fails gets a `message` and is tried again at the next change of the object.
- **Related records** of a step's list: those that refer to the object (its relations) or that it names (a property with a reference). There must be exactly one such relation, else the step stays active with a message.
- **Approval** (`list/workflow_approval.go`): an approval step is done when it is approved. My tasks has the function **Approve** for it (with read on My tasks; only for a role of `assignTo`, or any role if it has none): its dialog shows the run's changes (each property, before and after, in the user's units), the records of each later loop over the object's records (e.g. 2 items of the family, 3 handling unit types of the item) and the questions. *Approve* stores the decision and the answers and advances the run; *Reject* cancels the run (its steps, and its place in the object's `workflowRuns`) at once, whatever the steps' `cancel` say. Either takes the task out of My tasks. A step that is not an active approval is refused (`notApproval`).
- **Loops** (`list/workflow_loop.go`): a loop step goes through its records (by `_id`) and for each does its steps by `seq`: **Copy changed fields** writes the run's `after` of its `fields` to the record (unchanged values are left out), *Update object* sets its `set`, **Create or update record** finds the record of its list by `match` and updates it, or creates it, and an inner loop goes through its records. Values with `from` come from the object as it is now, or from the record of the loop. Writes go through the checks of their list, as *Update object* does, and are written as `workflow:<code>`. At the **first error** the loop stops: the step stays active with the message `<list> <key>: <error>` and `loopDone`; the next change of the object, or *Retry workflow*, starts it again from its first record (the records done already do not change again). A loop over the object's own list goes through its family, the object included, so an older run never undoes what the object holds now.
- **Queue**: runs of the same `queue` do their steps after the approval in the order they joined the queue: a run whose step is not an approval waits while an older run of its queue is active (*Waits for run 12.*). Approvals can be made in any order. When a run is done, cancelled, rejected or restarted, the next run of its queue is advanced in the same request.
- **No cascades into themselves**: the writes of a workflow (actor `workflow:<code>`) start no runs of the triggers of that workflow: copying a change to the other items of the family starts no family runs for them.
- **On the object**: the detail panel of every record has, as its first tab, **Workflows** with the runs it started and that are not cancelled (its `workflowRuns`, the newest 50), each with its workflow, status and steps (done, active, waiting, skipped, the message of a step that could not be done, the decision of an approval and the progress of a loop, with the steps in a loop under it). It loads again when the record or a record related to it is saved, and a run opens in a sub-tab.
- **Diagram**: the detail panel of a workflow (Base › Workflows) and of a run (Workflow › Runs) has the tab *Diagram*, a drawing of its triggers and steps from top to bottom (`components/workflowdiagram.ts`, drawn as SVG by `workflowdiagramview.ts`). The shape of a step says its type (approval, loop, copy, create or update, client task, *Update object*). A loop is a box around its steps, with an arrow back from the last to the first; its header says whose records it goes through and, with `onlyIf`, the question it depends on. In a workflow's drawing, inactive steps and triggers are dashed, and a click on a step or a trigger opens it. In a run's drawing, each step has the colour of its status, an approval names who decided, and a loop shows how far it got.
- **My tasks** (menu point Workflow › My tasks, `list/workflow_tasks.go`): the run steps that are `active` or `wip`, whose step is assigned to the role the session works as, or to no role (`assignTo`, as the step has it now), with the object of their run (its list and key). Every role has the menu point, with read only: there is no right to grant for it (`auth.Item.Everyone`). The list is read-only and computed (`List.Derived`: stages over `workflow.runstep`); opening a task opens its object in a sub-tab (`List.Opens`).
- **Bell**: the main menu shows the number of the role's open tasks (`99+` above 99). It counts them when the page loads, every 5 minutes, when the role changes, when a save completes a step, and when it is clicked; a click opens My tasks.
- **Completed steps**: a save or function that completes run steps answers them (`completed`: run, workflow, step, title, `runDone`), and the message bar says so, e.g. *4711 saved, workflow 123 step "Select Item Type" is completed.*
- **Cycles** (`dad/scheduler.go`, `store/schedule.go`): Dad starts the active triggers with the event `cycle` when they are due, and a job Child does the active steps of the workflow in order, up to the first that fails ([PROCESS_MODEL.md §7.2](PROCESS_MODEL.md#72-recurring-jobs)). Each start is a run without an object, whose steps say what they did (`result`) or why they failed (`store/jobruns.go`). System jobs are nobody's task: they are not in My tasks. Runs are never deleted (archiving comes later); a cycle of 10 minutes adds 144 a day. Each also has an entry in `sys.logs` (kind *Job*), which names its run and, as it changed records, is kept as long as other changes.
- **System jobs of runs with an object** (v6, `store/jobruns.go`, `list/workflow_jobs.go`): the engine leaves such a step `active`. Dad looks for them every 5 s, and at once when one of them ends: the active job steps without a `message` of active runs that have no older active run in their queue. It makes the step `wip` and has a job Child do it ([PROCESS_MODEL.md §7.2](PROCESS_MODEL.md#72-recurring-jobs)), one per object at a time. Done, the step gets its `result` and the run goes on (the next run of its queue too); failed, it is `active` again with the error as `message`, and *Retry workflow* or the next change of the object starts it again. The job's writes go through the store, as `workflow:<code>`, and start no runs. A step that a stopping or dead Dad left `wip` is given back without a message and done again.
- **Not yet**: the writes inside functions (e.g. *Assign handling unit types*) start no runs, but they advance them. A run whose object is deleted stays as it is (it can be cancelled). Errors after the save are logged and never fail it.

### `base.collection`
What admins add: one document per individual collection, and one per collection of YaWMS that has own properties or status values. Written only by `store.Live.SaveCustom`; see §8.

| Field | Type | Notes |
|-------|------|-------|
| `collection` | string | Unique ignoring case, e.g. `ind.pallet` or `base.device`; never changes |
| `title`, `description`, `icon` | string | Individual collections only: shown in the menu |
| `active` | bool | `false`: the collection is disabled |
| `history` | bool | Changes of its documents are kept |
| `properties` | object[] | Own properties, at most 50: `name`, `title`, `type` (v6: also `mltext`; v7: also `rows`), `active`, `required`, `hidden`, optional `index` and `unique`, and the settings of the type (§8); a table (`rows`) also `columns` (at most 10, schema type `propertyColumn`) and `maxRows` |
| `statuses` | object[] | Own values and transitions of the status fields of YaWMS: `field`, `values`, `transitions` |

### `sys.comment`
A comment on a record of any list. It is added and deleted, never changed. Read and written through the notes API (`server/internal/child/notes.go`, `server/internal/store/notes.go`).

| Field | Type | Notes |
|-------|------|-------|
| `list` | string | The record's list (menu point id), e.g. `base.device` |
| `record` | objectId | The record's `_id` |
| `text` | string | 1–4,000 characters, plain text |
| `author` | string | Username of who added it |

Index: `list_record_createdAt`.

### `sys.document`
A file attached to a record of any list. Also added and deleted, never changed.

| Field | Type | Notes |
|-------|------|-------|
| `list`, `record`, `author` | | As in `sys.comment` |
| `name` | string | File name with its extension, up to 200 characters |
| `type` | string | `doc`, `docx`, `xls`, `xlsx`, `ppt`, `pptx`, `odt`, `ods`, `odp`, `pdf`, `zpl`, `jpg`, `png`, `gif`, `webp` or `bmp` |
| `size` | int / long | Bytes: at most 25 MB, images 5 MB (1 MB = 1024 × 1024 bytes) |
| `file` | objectId | The content: `_id` in `sys.file.files` |

Index: `list_record_createdAt`. The server checks that the content matches the file type, and refuses Office files with macros and password-protected `docx`, `xlsx` and `pptx` files, which it cannot check (`server/internal/document`).

**Who may do what** (rights on the record's list): `read` sees comments and documents, `comment` adds them, `write` deletes them, whoever added them, and `history` sees added and deleted ones in the record's history. Deleting a record deletes its comments and documents.

**Deleted documents can still be opened** from the record's history, with the `history` right: their content stays in `sys.file`. Deleting a document therefore frees no storage.

### `sys.file.files`, `sys.file.chunks`
The content of the documents: the [GridFS](https://www.mongodb.com/docs/manual/core/gridfs/) bucket `sys.file`, in the format of the MongoDB driver. Dad creates the collections with the indexes the driver expects, so the driver creates none itself.

### `sys.view`
A saved **view** (the layout of an object list: visible columns in order, widths, sort, grouping, aggregates, frozen columns, the detail panel's width, the auto-refresh interval) or **filter** (its filter conditions and quick search) of an object list. The open record and the history time are never saved. Personal ones belong to their owner; shared ones have no owner and are seen by everyone whose role may read the list. Written through the views API (`server/internal/child/views.go`).

| Field | Type | Notes |
|-------|------|-------|
| `list` | string | The list (menu point id), e.g. `base.device` |
| `kind` | `view` \| `filter` | |
| `name` | string | As typed; no spaces (`^[A-Za-z0-9][A-Za-z0-9_.-]{0,39}$`), so the command bar can name it: `base.device -v compact -f open` |
| `key` | string | `name` in lowercase: names are unique per list, kind and owner, ignoring case |
| `owner` | string | optional; username of the owner. Missing: shared with all users (needs the `views` right) |
| `state` | string | The saved part of the list view's state as JSON, at most 16,000 characters. Checked against the list before it is stored (`list.ValidateSaved`: the same rules as a list request); widths and aggregates of fields the list no longer has are dropped |
| `default` | bool | optional, shared ones only: the default for everyone of its list and kind (at most one) |

A list opens (from the menu, or from the command bar) with the view and filter the command names, else the user's own default (`base.user listDefaults`), else the default for everyone, else the standard layout and no filter. Indexes: `list_kind_owner_key_unique`, `list_owner`.

### `sys.commandhistory`
The command bar history of one user (`_id`: the user's `base.user` _id): `entries`, the latest 50 commands, newest first, each once, and `updatedAt`. A command is kept in its parts, not as the text typed: `{fn, search?, view?, filter?, at}` (`fn` the function, a menu point id; `search` up to 200 characters; `view` and `filter` the names of saved views and filters, `sys.view`; e.g. `{fn: "base.device", search: "scanner", view: "compact", filter: "open"}`, which the command bar shows as `base.device scanner -v compact -f open`). Two entries are the same command when all four parts are; one run again moves to the top. Runtime data, not versioned: it changes with every command, and a new `base.user` version with a history snapshot each time would bury the real changes. Written by the session's Child (`/api/commandhistory`) when the command bar opens a function, and when the user saves a view or saves or loads a filter of a list. v2 replaced v1's `{text, at}` entries; the upgrade splits the texts into their parts and drops those that are not a valid command. Since v5 a command can run a function of the list instead (`-e`): `exec` (an action's name, or `set`), with `set` the values set (`[{field, value}]`, at most 10; `field` of a group with a dot, `outer.length`; `value` "" clears the field; a number with the unit it was typed in, `600mm`, a date as `YYYY-MM-DD`, so the command means the same under other settings) and `objects`, the objects it runs on, each the values of the list's key fields in their order (`[["SKU-1", "BOX"], …]`, at most 100), without `search`; e.g. `{fn: "mas.itemhut", exec: "set", set: [{field: "maxQty", value: "12"}], objects: [["SKU-1", "BOX"]]}`, shown as `mas.itemhut -e set maxQty=12 SKU-1,BOX`. A command beyond these limits is not kept.

### `sys.logs`
The **transaction log**: an entry for every request and every job, successful or not. Menu point System › Logs, read-only, newest first. Not logged: static files (`/assets/`), `/healthz` and `/favicon.ico`. Not versioned: *Clean up the logs* deletes the entries after the time in `base.config`. Written in the background (`internal/translog`), so no request waits for its entry; while MongoDB cannot be reached, entries are lost, and the terminal says how many.

An entry may hold data of **all companies**. `ADMIN` sees the log; grant `sys.logs:read` to other roles sparingly.

| Field | Type | Notes |
|-------|------|-------|
| `at` | date | When it arrived (a job: when it could have started) |
| `result` | `ok` \| `error` | `error`: an HTTP status of 400 or more, a panic, a failed job, or a client that left before the answer |
| `kind` | `request` \| `job` | |
| `action` | string | Method and path, e.g. `POST /api/list/mas.item/save`; for a job, the code of its trigger |
| `requestId` | string | Also in the lines of the terminal log |
| `sessionId`, `user`, `role`, `child`, `remoteAddr` | string | Who, in which Child, and from where |
| `status` | int | HTTP status; missing for a job and when the client left |
| `waitMs` | int | Milliseconds until a Child was there, including starting one |
| `processMs` | int | Milliseconds of the work itself |
| `request`, `response` | string | Query and body as text, at most 16 KB and 64 KB; for a job, what its steps did. `requestSize` and `responseSize` are the full sizes, `truncated` says that something was cut off |
| `error` | string | The reason in short |
| `errorDetail`, `stack` | string | The chain of errors with their types, and a stack trace: of a panic, where it happened; of another error, where it was reported. A refusal (4xx) has its reason in `response` and no stack |
| `objects` | array | v2. The records it changed, at most 1,000: `list`, `record` (its `_id`), `key` (its code, as it was then), `op` (`create`, `update`, `delete`; `note`: a comment or document was added or deleted) and `version` after the change. Only what was committed. A refused or failed save, delete or action names its record with `op` `failed` |
| `changes` | int | v2. How many changes it made, also those beyond the 1,000; missing if none |
| `debug` | string | What was logged for it, as `YAWMS_LOG_LEVEL` allows, all lines. At `debug` this includes the MongoDB commands (name, collection, duration; never values). Only an entry that MongoDB would refuse as too large loses its oldest lines, and says how many |

Indexes: `at`, `result_at` and `changes_at` (cleanup), `user_at`, `requestId`, `objects_record` (all entries of a record).

**Never stored:** cookies, session tokens and the token between Mum and Child; the body of `/login` and `/api/password` except a valid username; JSON values named `password`, `currentPassword`, `newPassword`, `secret` or `token` (replaced by `***`); the content of uploaded and downloaded files; responses that list `sys.logs` themselves. A secret in another place, e.g. typed into a remark, is stored like any text.

### `sys.process`
One document per Dad (`_id: "dad"`) and per Mum (`_id: "mum@<host>"`). It is the process's heartbeat, its lease and its stop switch ([PROCESS_MODEL.md §6](PROCESS_MODEL.md#6-mutual-supervision-mum--dad)). Written by Dad, Mum and `yawms stop` only.

| Field | Type | Notes |
|-------|------|-------|
| `role` | `dad` \| `mum` | |
| `host`, `pid` | string, int | Where the process runs |
| `instance` | string | Random id of the process instance that holds the lease; every heartbeat is conditional on it |
| `version` | string | Binary version |
| `state` | `running` \| `stopping` \| `stopped` | |
| `stop` | bool | Stop requested: the process stops, and its peer does not restart it |
| `startedAt`, `heartbeatAt` | date | A heartbeat older than `YAWMS_HEARTBEAT_TIMEOUT` means the process is gone |

### `sys.schedule`
One document per cyclic workflow trigger that ever ran (`_id`: its code), written by Dad only: `everyMinutes`, `nextAt`, `startedAt`, `endedAt` and `result` (`ok` or `error`) of the last run. So a restart of Dad does not start the cycles anew.

### `sys.session`
One document per **logged-in** browser session ([PROCESS_MODEL.md §4](PROCESS_MODEL.md#4-mum-the-front-door)). Mum creates it at login and deletes it at logout or when the session expires; the session's Child records the password change and the choice of warehouse, role, company and device. A temporary password set by someone else deletes all sessions of the user. Anonymous sessions (the login page) are not stored.

| Field | Type | Notes |
|-------|------|-------|
| `_id` | string | SHA-256 (hex) of the session token in the cookie. The token itself is never stored, so read access to the database does not give access to sessions |
| `sessionId` | string | Public id (hex), unique; used in logs and in the Child binding |
| `userId`, `username`, `displayName` | objectId, string, string | The user at login; `displayName` optional |
| `mustChangePassword` | bool | The user has to set a new password before anything else in this session |
| `warehouse`, `role`, `device` | `{code, name}` | The current choice; `warehouse` can be code `*` with name `""`: all of the user's warehouses (v3); missing until chosen. `device` is missing when the role operates no devices. The name is kept as it was when chosen |
| `company` | `{code, name}` | optional (v2); the company the user works for, or code `*` with name `""`: any of the user's companies. Missing in sessions chosen before v2: counts as any |
| `selectedAt` | date | optional; when the choice was last made |
| `host` | string | Host of the Mum that created the session |
| `remoteAddr`, `userAgent` | string | Client at login; `userAgent` truncated to 500 characters, optional |
| `createdAt`, `lastSeenAt` | date | Login time; last request (written at most once a minute) |
| `expiresAt` | date | `lastSeenAt` + `YAWMS_SESSION_IDLE_TIMEOUT` (+ 1 minute). A **TTL index** makes MongoDB delete the document after this, even if no Mum is running; readers also ignore expired documents, because the TTL monitor runs only once a minute |

Indexes: `sessionId_unique`, `userId` (to find a user's sessions, e.g. to end them), `expiresAt_ttl`.

---

## 5. Initial data

The initial data is written only by **`yawms dad -init`** (`store.Bootstrap`), after the schema step. **A new database needs it once:** without it there is no `admin` user and no system configuration, and a plain `yawms dad` refuses to start (*the database has no initial data*). `yawms dad -check` warns about it. `cmd/testreset` always uses `-init`; Dad started by Mum never does.

With `-init`, Dad goes through the documents below:

- A **missing** document is created.
- An **existing** document gets the seeded values of its seeded fields back, where they differ (e.g. a renamed `EUR1`, a changed `allowedDeviceTypes` of `ADMIN`, an item type moved elsewhere; a type at the top of the tree loses a parent it was given). Its other fields, such as own properties or an `owner` of a handling unit type, stay.
- Never overwritten, as they hold what the admin enters: `base.config`, the own company and the first warehouse are only created; `admin` keeps its password and `mustChangePassword`.

All writes are versioned (actor `system:dad`), so each gets a `create` or `update` history entry. Dad logs every document it created or updated, and the totals.

| Collection | Document | Created when | Content |
|------------|----------|--------------|---------|
| `base.config` | `system` | missing; never updated | `purgeAllowed: false` (`true` only when `testreset` has just purged a purgeable database), `maxChildren: { dad: 8, mum: 500 }`, `passwordMinLength: 5`, `logKeepGoodMinutes: 30`, `logKeepErrorMinutes: 9999`, `logKeepChangeMinutes: 43200` |
| `base.devicetype` | `WEB` | missing | Web client (browser on desktop, tablet or handheld), no `maxWeightKg` |
| `base.devicetype` | `FORKLIFT` "Forklift" | missing | Counterbalance forklift; lifts pallets to rack levels. `maxWeightKg: 2500` |
| `base.devicetype` | `PALLET_JACK` "Pallet jack" | missing | Manual or electric pallet jack; moves pallets at floor level only. `maxWeightKg: 2000` |
| `base.devicetype` | `MANUAL` "Manual transport" | missing | By hand or with a trolley or cart, without powered equipment. `maxWeightKg: 25` |
| `base.role` | `ADMIN` | missing | permissions `["*"]`, allowedDeviceTypes `["WEB"]` |
| `base.company` | `OWN` "Own Company" | no company has `own: true`; never updated | `own: true`, placeholder address, currency `EUR` |
| `base.language` | the 183 languages of ISO 639-1 (`store/languages.go`) | missing, each by code | code and English name, `active: true`; a language the admin made inactive stays inactive |
| `base.country` | the 249 countries of ISO 3166-1 (`store/countries.go`) | missing, each by code | codes, English name, default languages, customs union, `active: true`; a country the admin made inactive stays inactive; one outside the customs unions loses a union it was given |
| `base.warehouse` | `WH1` "Warehouse 1" | no warehouse exists; never updated | placeholder address, no time zone yet |
| `base.selector` | `PALLETRACK` "Pallet rack" | missing | Store-In, can be used on `mas.hut.storeInSelector` and `top.locationdefinition.storeInSelector` (the latter also by the upgrade that creates `top.locationdefinition`) |
| `base.selector` | `PICKSHELF` "Picking shelf" | missing | Store-In, can be used on `mas.hut.storeInSelector` and `top.locationdefinition.storeInSelector` (as `PALLETRACK`) |
| `base.selector` | `COOLED` "Cooled" | missing | Store-In of goods kept cooled (e.g. 2–8 °C), can be used on `mas.itemtype.storeInSelector` |
| `base.selector` | `FROZEN` "Frozen" | missing | Store-In of goods kept frozen (e.g. −18 °C or below), can be used on `mas.itemtype.storeInSelector` |
| `base.selector` | `HIGHVALUE` "High value" | missing | Store-In of goods of high value, kept in a secured area, can be used on `mas.itemtype.storeInSelector` |
| `mas.hut` | `EUR1` "EUR pallet" | missing | EN 13698-1: on top, outside 1200 × 800 × 144 mm, load space 1200 × 800 × 1800 mm, flexible height, tara 25 kg, max. load 1,500 kg, `maxStack: 1`, reusable, selector `PALLETRACK` |
| `mas.hut` | `PB6440` "Plastic box" | missing | inside, a quarter of the EUR pallet: outside 600 × 400 × 400 mm, inside 595 × 395 × 395 mm, tara 2.5 kg, max. load 50 kg, `maxStack: 5`, reusable, selector `PICKSHELF` |
| `mas.hutstack` | `PB6440` on `EUR1` | missing | 4 per layer, 4 layers (1,600 mm within the load height of 1,800 mm) |
| `mas.itemtype` | the starting tree (`store/itemtypes.go`) | missing, each by code | 58 types; groups are not assignable, the types without types below them are. Store-In selectors as marked below |
| `base.rule` | the plausibility rules of YaWMS (`store/rules.go`): `ITEM_NET_MEASURES`, `ITEM_GROSS_MEASURES`, `ITEM_INNER_MEASURES`, `ITEM_GROSS_NET`, `ITEM_INNER_LENGTH`/`_WIDTH`/`_HEIGHT`, `HUT_LOAD_LENGTH`/`_WIDTH`/`_HEIGHT`, `HUSTACK_SAME_TYPE`, `HUSTACK_SAME_LAYER` | missing, each by code; also by the upgrade that creates `base.rule` | severity `error`, English message; a rule keeps being active or not and keeps its severity |
| `base.numberrange` | `WORKFLOW_RUN` "Codes of the workflow runs" | missing; never updated | flexible, separator `-`, date `YYYY-MM`, alphanumeric counter of fixed length 6, no `last` (runs `2026-12-000001`, …); also by the upgrade that creates `base.numberrange` |
| `base.workflowdefinition` | `MAINTAIN_ITEM` "Maintain item masterdata" (`store/workflows.go`) | missing; also by the upgrade that creates it | its trigger and steps below; each keeps being active or not |
| `base.workflowtrigger` | `ITEM_CREATED` | missing | `mas.item`, `create`, *Only one per object* |
| `base.workflowstep` | `ITEM_TYPE` (10) "Select Item Type", `ITEM_MEASURES` (20) "Set measures", `ITEM_HU_TYPES` (30) "Assign Handling Unit types" | missing | client tasks on `mas.item`: `itemType` is not `UNKNOWN`; the gross length, width and height are all above 0; at least one handling unit type of the item (`mas.itemhut`) |
| `base.workflowdefinition` | `MAINTAIN_FAMILY` "Maintain item family" (`store/workflows.go`) | missing; also by the upgrade to `base.workflowstep` v4 | its trigger and steps below |
| `base.workflowtrigger` | `FAMILY_CHANGED` | missing | `mas.item`, `change` of `netWeightMg`, `grossWeightMg`, `net.lengthMm`, `net.widthMm`, `net.heightMm`, `gross.lengthMm`, `gross.widthMm`, `gross.heightMm`, when `family` is not empty, queue by `company`, `family` |
| `base.workflowstep` | `FAMILY_APPROVE` (10) "Approve family change", `FAMILY_ITEMS` (20) "Update family items", in it `FAMILY_COPY` (21) "Copy measures and weights", `FAMILY_HUTS` (22) "HU types of the item", in that `FAMILY_HUT_UPSERT` (23) "Assign or update HU type" | missing | an approval with the question `huts` "Also assign / update HU types" (its `assignTo` is kept); a loop over the items of the family; copy of the trigger's fields; only if `FAMILY_APPROVE:huts`, a loop over the handling unit types of the object (`mas.itemhut`) and for each a create or update of the item HU type of the family item (match `company`, `sku`, `hut`; `company`, `sku` from `FAMILY_ITEMS`, `hut`, `maxQty`, `pattern`, `active` from `FAMILY_HUTS`). Handling unit types only the family item has stay |
| `base.workflowdefinition` | `LOG_CLEANUP` "Clean up the logs" (`store/workflows.go`) | missing; also by the upgrade to `base.workflowtrigger` v3 | its trigger and step below |
| `base.workflowtrigger` | `LOG_CLEANUP_CYCLE` | missing | `cycle`, every 10 minutes. Set another interval or `active: false` in Base › Workflow triggers; the next `-init` sets the interval back to 10 |
| `base.workflowstep` | `LOG_CLEANUP_DELETE` (10) "Delete old log entries" | missing | system job `cleanupLogs` |
| `base.workflowdefinition` | `MAINTAIN_LOCATIONS` "Maintain locations" (`store/workflows.go`) | missing; also by the upgrade to `base.workflowstep` v6 | its triggers and step below |
| `base.workflowtrigger` | `LOCDEF_CREATED`, `LOCDEF_CHANGED`, `LOCGROUP_CHANGED`, `LOCRANK_CREATED`, `LOCRANK_CHANGED`, `LOCRANK_DELETED` | missing | `top.locationdefinition` `create`, and `change` of `type`, `dimensions`, `format`, `displayFormat`, `storeInSelector`, `checkCode`, `exceptions`, `derivedDimensions` (also by the upgrade to v2 of `top.locationdefinition`), `groupPatterns`, `active`, queue by `code`; `top.locationgroup` `change` of its values; `top.locationranking` `create`, `change` of `method`, `sorting`, `weighted`, `active`, and `delete`; these queue by `definition` |
| `base.workflowstep` | `LOCATIONS_UPSERT` (10) "Create and update locations" | missing | system job `upsertLocations` |
| `base.user` | `admin` | missing | role `ADMIN`, warehouses and companies `["*"]`, password **`wms`** (or `YAWMS_ADMIN_INITIAL_PASSWORD`), `mustChangePassword: true`; the password and `mustChangePassword` only when created |

The own company and the first warehouse may be renamed and recoded; they are not recreated as long as an own company or any warehouse exists.

The starting tree of the item types; the Store-In selector in brackets:

- `HU_TYPES` HU types: `PALLET`, `LOAD_CARRIER` (boxes, crates)
- `GOODS` Goods
  - `FOOD` Food: `BEVERAGES` (`BEV_NONALCOHOLIC`, `BEV_ALCOHOLIC`), `PROCESSED_FOOD`, `FRESH_PRODUCE` [`COOLED`], `DAIRY` [`COOLED`], `MEAT_FISH` [`COOLED`], `BAKERY`, `FROZEN_FOOD` [`FROZEN`], `CONFECTIONERY`
  - `CLOTHING` Clothing: `CLOTHING_WOMEN`, `CLOTHING_MEN`, `CLOTHING_CHILDREN`, `WORKWEAR`, `FOOTWEAR`, `FASHION_ACCESSORIES`
  - `ELECTRONICS` Electronics: `CONSUMER_ELECTRONICS` [`HIGHVALUE`], `COMPUTERS` [`HIGHVALUE`], `MOBILE_DEVICES` [`HIGHVALUE`], `LARGE_APPLIANCES`, `SMALL_APPLIANCES`, `BATTERIES`
  - `HARDGOODS` Hard goods: `SPORTING`, `BOOKS`, `TOYS`, `FURNITURE`, `HOME_GARDEN`, `TOOLS_DIY`, `OFFICE_SUPPLIES`
  - `GLASSWARE` Glassware and ceramics
  - `HEALTHCARE` Healthcare: `PHARMA` [`HIGHVALUE`], `MEDICAL_DEVICES`, `PERSONAL_CARE`
  - `CHEMICALS` Chemicals: `CLEANING_AGENTS`, `PAINTS`, `INDUSTRIAL_CHEMICALS`
  - `PRODUCTION` Production components: `RAW_MATERIALS`, `SEMI_FINISHED`, `PURCHASED_PARTS`, `SMALL_PARTS`, `SPARE_PARTS`
  - `AUTOMOTIVE` Automotive parts, `PET_SUPPLIES` Pet supplies
- `SUPPLIES` Operating supplies: `PACKAGING`, `CONSUMABLES`
- `UNKNOWN` Unknown: for items whose type is not known yet

**Warnings at every start** (with and without `-init`):
- While `admin` still has its initial password: a warning, and an **error** in production.
- While an active company or warehouse still has the placeholder address.

**Purging** (test tooling only): `store.PurgeDatabase` drops a database only if its `base.config` says `purgeAllowed: true`; callers also refuse when `YAWMS_ENV=production`. A database with collections but no readable `base.config` is refused. `cmd/testreset` uses it, then starts Dad (DEV_SETUP.md). `store.PurgeObjects`, with the same guard, empties the collections outside `base.*` and keeps the configuration, its history, `sys.process`, `sys.session`, `sys.logs` and `sys.schedule`. It deletes the master data, workflow runs, individual collections, comments, documents, files, views and command history, with their history, so a running instance goes on with the same users and logins. The scenario tests use it (`yawmstest`, action `purge`).

**Deactivate** `admin` instead of deleting it: a deleted `admin` is recreated with the initial password by the next `-init`, so the list refuses to delete it. The same goes for the other seeded documents: a deleted one comes back with the next `-init`, so set `active: false` on a device type or handling unit type that is not used. Without `-init`, nothing comes back.

---

## 6. Startup

Dad runs these steps in order (`server/internal/dad`):

1. **Load the definitions** embedded from `server/schema`, expanding shared types. A broken file stops Dad before it touches the database.
2. **Connect to MongoDB**, retrying with backoff while it is unreachable.
   - Then Dad **takes its lease** in `sys.process`, so that two Dads never update the schema at once. If another Dad is running, it exits with an error.
3. **Check the schema** (`store.CheckSchema`): does each collection exist, does its validator match the definition byte for byte, and which version is recorded in `base.schema`?
   - If any collection is **newer** than the binary, Dad **refuses to start** and changes nothing. An old binary can never downgrade a database.
4. **Update the schema** (`store.EnsureSchema`) in two passes:
   1. **Structure**, for every collection (`base.schema` first, then by name): rename it if it still has a former name (§7), create it if missing, or update its validator (`collMod`; history collections: remove any validator); create its indexes.
   2. **Data**, for every collection whose version increased: run its `UpgradeFunc` (§7) and record the new version. History collections go first, so a new history collection gets its baseline entries before an upgrade of the main collection adds `update` entries.
   - A validator that differs at the *same* version (edited by hand, or a file edited without raising its version) is replaced, with a warning.
5. **Initial data** (§5): with `-init`, write it; without, refuse a database that has none (no `base.config`).
6. **Load the system configuration** and log it, with warnings for `purgeAllowed` in production, the default admin password and placeholder addresses.
7. **Run:** start Mum, write the heartbeat, and restart Mum whenever it is gone ([PROCESS_MODEL.md §6](PROCESS_MODEL.md#6-mutual-supervision-mum--dad)). It also starts the cyclic workflow triggers when they are due (§Workflows).

`yawms dad -check` runs steps 1–3 and the configuration log, **without changing anything**; it warns if there is no initial data yet. It exits with code `1` if the database is newer than the binary. `-init` and `-check` cannot be combined.

The definitions Dad works with are the **effective** ones: the schema files merged with `base.collection` (`store.EffectiveDefinitions`, §8). The merge never fails: whatever makes no sense in a document of `base.collection` is left out, so YaWMS always starts.

Only Dad changes the schema, with one exception: when an admin saves a definition of `base.collection`, the session's Child applies it to that collection at once (validator, indexes, history). If this fails, the definition stays saved, and the next save or Dad's next start applies it. Other commands, such as `yawms config`, and Mum check the schema and refuse to work on a database that is not up to date; definitions of `base.collection` that are not applied yet do not stop them.

---

## 7. Changing a collection

1. Edit `server/schema/collections/<name>.json`, **raise `version`**, and add a `changelog` line. For a change to a shared type (`types/*.json`), do this in **every** collection that uses it.
2. If existing documents no longer fit (a new required field, a rename, a removed field, a changed index), add an `UpgradeFunc` for the collection in `server/internal/store/upgrades.go`:
   - it runs after the new validator is in place, with `from` = the old version;
   - it must leave every document valid;
   - it must be safe to run twice;
   - it changes documents of versioned collections only through `UpdateVersioned` (actor `system:dad`).
   Example: `upgradeUser` (v4: adds `warehouses` and `companies`; `["*"]` for ADMIN users, `[]` for everyone else, so an upgrade never grants access nobody gave).
3. Record the new validators: `go test ./internal/store -run TestSchemaLock -update-lock`.
4. Run `go test ./...` (and the integration tests, see DEV_SETUP.md).
5. Start Dad, or run `yawms dad -check` first to see what will change.

**Renaming a collection:** rename its file, change its `name`, and enter the former name in `formerNames` (`upgrades.go`). Dad then renames the collection, its history and its record in `base.schema` at the next start; documents, history and indexes stay as they are.

A **new collection** is a new file, normally with `"history": true`. A **new history format** is a change to `history.json`, which applies to all history collections.

---

## 8. Individual collections and properties

Admins (roles with `write` on the menu point `base.collection`, "Collections") adapt YaWMS without a new build. Code: `server/internal/store/custom.go` (definitions, checks, merge), `customize.go` (reading, saving, applying), `server/internal/list/catalog.go` (their lists), `web/src/components/collections.ts` (the screen).

The menu point is a list like the others, with filter, grouping and saved views (`server/internal/list/collections.go`). It is **derived**: the query adds the collections of YaWMS that nobody has added anything to yet, which have no document. The list API only reads it; definitions are saved through `/api/collections/save`, and never deleted.

**Individual collections** (`ind.<name>`) always have `code` (unique, set once) and the standard fields, plus their own properties. A new one starts with the property `name` (text, not required), which lists and references show beside the code; it can be changed and removed like the others, but its name and type stay. Collections from before `base.collection` v2 got it as a required property (`upgradeCustom`). Each one is a full list: filter, grouping, saved views, comments, documents, links, scratchpad, command bar. They are **disabled, never deleted**: a disabled one is gone from the menu and its API answers as for an unknown list, but its documents, history, views and rights stay, and enabling it brings everything back.

**Own properties of collections of YaWMS** are possible for the collections with a list: `base.company`, `base.warehouse`, `base.user`, `base.role`, `base.devicetype`, `base.device`, `base.strategy`, `base.selector`, `base.language`, `base.country`, `mas.hut`, `mas.hutstack`, `mas.item`, `mas.itemhut` and `mas.itemtype`. They are stored as `ind_<name>`, so a field that YaWMS adds later cannot collide.

| Type | Settings | Stored as |
|------|----------|-----------|
| `text`, `longtext` | min. and max. length (at most 1,000 and 10,000) | string |
| `mltext` | min. and max. length of each text (at most 1,000) | `{ lang, text }[]` (§4.2); no index |
| `rows` (Table) | rows at most (1–100, default 20); 1–10 columns, each with name, title, type (`text`, `int`, `number`, `currency`, `date`, `bool`, `choice`, `link`), Required and the settings of its type | object[]: a row has a value per column, under the column's name; no index |
| `int` | min, max, kind of unit | long |
| `number` | min, max, decimals, kind of unit | decimal |
| `currency` | currency (ISO 4217, fixed per property), min, max | decimal |
| `date` | earliest, latest | string `YYYY-MM-DD` (no time zone) |
| `datetime` | – | date |
| `bool` | default | bool |
| `choice` | values, default | string (key) |
| `status` | values, start values, transitions (§2.1) | string (key) |
| `reference` | target list, filter | string (code of the target) |
| `selector` | – | string[] (codes of selectors that can be used on the property, `base.selector usableOn`) |
| `link` | max. length | string (http and https only) |

- **Name and type never change** after the first save; neither do a reference's target and the key of a value.
- **Tables** (`rows`): each row is checked against the columns when a record is saved, a required column in every row (errors at `<property>.<row>.<column>`); a yes/no column stores only yes, so it is never required and has no default, nor has a choice column. Columns are always active and shown and have no index. The quick search looks in the text columns, and the filter offers *like* and *empty* on the whole table. A column can be added at any time; removing or narrowing it (fewer rows, a shorter text, fewer values, fewer decimals, other day limits, another currency) is refused while records are in the way, with their number, like a property. The name, type and unit of a saved column never change.
- **Units**: a number is a weight, a length or a volume, or has no unit. Its values are stored in kg, m or l and shown, filtered and entered in each user's preferred unit (settings, Units). Like the type, the unit never changes after the first save; units from before stay as they are.
- **Index and Unique**: a property can get an index (`idx_<field>`), e.g. to filter fast; a reference or selector always has one (`ref_<field>`). The quick search looks in own texts and in indexed properties, except yes/no and date-times: a choice or status by the titles of its values, a number by its digits as stored (in the base unit; a decimal comma counts as a point), a date as `YYYY-MM-DD`, a reference or selector by the code. **Unique** needs the index and makes it unique (`uniq_<field>`, partial: records without a value do not count), so no two records have the same value; a duplicate is refused at the field. It cannot be switched on while records share a value (with their number). Long texts cannot have an index; yes/no, choices, statuses and selectors cannot be unique. Switched off, the index is dropped.
- **Required** means shown and in use: a required property is neither hidden by default nor inactive. A status is required unless the admin unticks it.
- **Required**, a reference's filter and the limits of decimals and dates are checked when a record is saved, not by the validator: records from before stay valid.
- **Narrowing** a property (shorter, smaller range, fewer values, another currency) or **deleting** it or a value is refused while documents are in the way, with their number. A property can be set inactive instead: lists and forms no longer show it, its values stay.
- **References** and **selectors** get an index, a tab with the related list on the target's records, and count when a target record is deleted. A disabled target keeps existing values, but no new ones can be chosen.
- **Own values of a status field of YaWMS** name the value they **behave like** (e.g. `reserved` like `parked`), so that code such as the login knows how to treat them. Transitions from and to own values are free.
- **History** is chosen per individual collection (default yes). Without it, nothing is recorded and there is no history right, button or "as of" view, but `version` still protects against overwriting changes. Switched on (again), every document gets a `baseline` entry, and documents deleted meanwhile a `delete` entry, so past states are right from then on.
- **Rights** are the standard rights on the menu point `ind.<name>`, kept in `base.role` as usual. A new collection has none, except where a wildcard covers it (`*`, `ind.*:read`). The screen shows and changes them for all roles; this also needs `write.permissions` on `base.role`.
- **Export and import**: the screen saves the definition of a collection as a file (`{"kind": "yawms.collection", "format": 1, "definition"}`, without id and version) and imports such a file through `/api/collections/import`: it replaces the definition of the same collection as it is now, or creates the collection (an individual one in lower case), with all the checks of saving. Rights are not part of it.
- **Other sessions** see a change with their next request: every process compares `_id` and `version` of the documents of `base.collection` (`store.Live.Current`). An open page gets the new menu when it reloads its tabs.
