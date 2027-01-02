# YaWMS – Tech Stack

> Status: **Draft v0.6** · Last updated: 2026-12-24
>
> v0.6: Icons are Google's Material Symbols font (npm `material-symbols`, Apache-2.0) instead of Material Icons: it has the icons of a warehouse (pallet, forklift, stacks …). Still a font asset only, with the list of its icon names for the icon picker.
>
> v0.5: Icons are Google's Material Icons font (npm `material-icons`, Apache-2.0) instead of an SVG sprite. Text font is Chocolate Classical Sans (OFL-1.1). Both are font assets only, with no runtime code; see §9 and the License section of the README.
>
> v0.4: Tenancy clarified: one operator with many warehouses, serving many 3PL clients (stock-owning companies). Users are scoped to warehouses and companies.
>
> v0.3: Process model added: Dad / Mum / Child processes, see [PROCESS_MODEL.md](PROCESS_MODEL.md).
>
> v0.2: Tabulator replaced by the in-house data grid `<yawms-grid>` (see §5.3). The web app now has **zero runtime npm dependencies**.
>
> This document records the technology decisions for YaWMS (Yet Another Warehouse Management System).
> Every decision lists *what*, *why*, and the alternatives that were rejected. Changes to this document
> should be made via pull request so the history explains how decisions evolved.

---

## 1. Guiding principles

| # | Principle | Consequence |
|---|-----------|-------------|
| P1 | **Few dependencies** | Prefer the standard library and the web platform. Each new third-party dependency must pass the [dependency policy](#9-dependency-policy). |
| P2 | **Information density** | The UI is a work tool for warehouse staff. It should look modern while showing as much as possible: compact rows, small but readable type, little decorative whitespace. |
| P3 | **One API for everything** | The web UI, the mobile wrappers and third-party integrations all use the same GraphQL API. There is no private backdoor API. |
| P4 | **Web-first, wrap for mobile** | Every feature is built once, as web. The mobile apps are thin native shells that add only what the browser can't do (hardware scanner intents, camera scanning on iOS, printing). |
| P5 | **Simple to operate** | One server binary plus MongoDB. Nothing else is needed to run it. The binary runs as several cooperating processes (Dad, Mum, Children) that it starts and supervises itself. |

---

## 2. Architecture overview

```
┌─────────────────────────┐ ┌─────────────────┐  ┌─────────────────┐  ┌──────────────────┐
│ Browser (desktop/tablet)│ │ Android shell   │  │ iOS shell       │  │ 3rd-party systems│
│ TS + Web Components     │ │ Kotlin WebView  │  │ Swift WKWebView │  │ (ERP, carriers…) │
│ in-house <yawms-grid>   │ │ + scan bridge   │  │ + scan bridge   │  │                  │
└───────────┬─────────────┘ └───────┬─────────┘  └───────┬─────────┘  └────────┬─────────┘
            │   HTTPS: GraphQL (queries/mutations) · WSS: GraphQL subscriptions  │ API key
            └──────────────────────────────┬──────────────────────────────────────┘
                    ┌──────────────────────▼──────────────────────┐
                    │ YaWMS: one Go binary, several processes     │
                    │                                             │
                    │  Mum ◄──── watch each other ────► Dad       │
                    │  login, HTTP,                schedules,     │
                    │  request routing             job queue      │
                    │   │ spawns + proxies          │ spawns      │
                    │   ▼                           ▼             │
                    │  Session / API-key Children  Job Children   │
                    └──────────────────────┬──────────────────────┘
                                           │ mongo-driver v2
                                ┌──────────▼───────────┐
                                │ MongoDB (replica set)│  transactions + change streams
                                └──────────────────────┘
```

**Tenancy:** one deployment serves **one operator** with **many warehouses/sites**. The operator stores goods for **many companies**: 3PL clients, plus one "own company" for the operator's own stock (`base.company`, see [DATA_MODEL.md](DATA_MODEL.md)).
Warehouse and company scoping is part of the data model and of authorization, not a separate tenant layer.

---

## 3. Backend (server)

| Area | Choice | Notes |
|------|--------|-------|
| Language | **Go** (latest stable, pinned via `go` / `toolchain` in `go.mod`) | Static binary, strong stdlib, easy cross-compilation. |
| HTTP | **`net/http`** (stdlib) | Use the method/path routing patterns built into Go (1.22+). No router framework. |
| GraphQL | **[gqlgen](https://github.com/99designs/gqlgen)** | Schema-first: the `.graphql` SDL files are the source of truth, and type-safe resolver stubs are generated from them. Handles queries, mutations, and subscriptions (WebSocket, `graphql-transport-ws` protocol). |
| Database driver | **`go.mongodb.org/mongo-driver/v2`** | The official driver. No ODM; repositories are written by hand. |
| Logging | **`log/slog`** (stdlib) | Structured JSON logs in production, text in development. |
| Configuration | Environment variables, optionally pre-filled from a `.env` file (in-house parser, stdlib only) | `.env.example` is checked in and documents every variable. `.env` is git-ignored and holds real values and secrets. Real environment variables override `.env`. See [DEV_SETUP.md](DEV_SETUP.md). |
| Password hashing | **argon2id** via `golang.org/x/crypto` | `x/*` packages are treated as near-stdlib. |
| OIDC (optional) | `github.com/coreos/go-oidc/v3` + `golang.org/x/oauth2` | Only active when SSO is configured. |
| Metrics | Hand-written Prometheus text format on `/metrics` | A few counters and histograms don't need the full client library. Revisit if the needs grow. |
| Process model | **Dad / Mum / Child** OS processes from one binary | Mum is the HTTP front door and runs one Child per session or API key. Dad schedules recurring jobs and runs Job Children for the queue. Children do the actual processing. See [PROCESS_MODEL.md](PROCESS_MODEL.md). |
| Background jobs | MongoDB-backed `jobs` and `schedules` collections, processed by Dad's Job Children | Leases and at-least-once execution. No external queue. |
| IPC | stdin/stdout JSON control channel; HTTP over Unix domain sockets (`httputil.ReverseProxy`) | All stdlib, and works on Windows too. |
| Schema management | JSON schema files (`server/schema`, embedded), applied by Dad at startup (`store.EnsureSchema`) | Dad brings collections, `$jsonSchema` validators and indexes up to date, runs data upgrades (Go), and records versions in `base.schema`. See [DATA_MODEL.md](DATA_MODEL.md). |
| Testing | `testing` (stdlib) | Integration tests run against a real MongoDB (docker compose in CI). No mocking framework. |
| Lint | `go vet` + `golangci-lint` (dev tool only) | |

### 3.1 Server package layout (proposal)

```
server/
  cmd/yawms/            main: dispatches on role (start | stop | dad | mum | child)
  graph/                *.graphql schema files, gqlgen config, generated code, resolvers
  internal/proc/        spawning, control channel, heartbeats, leases
  internal/mum/         HTTP front door, session ↔ Child routing, reverse proxy
  internal/dad/         Mum supervision, scheduler, job queue, Job Child pools
  internal/child/       Child runtime: serves GraphQL for its principal, runs jobs
  internal/auth/        sessions, API keys, OIDC, permission checks
  internal/domain/      domain types and business rules (no DB/GraphQL imports)
  internal/store/       MongoDB access: schema engine, versioned writes + history, upgrades, bootstrap
  internal/password/    argon2id password hashing
  internal/jobs/        job type registry and job handlers
  schema/               JSON collection schemas (embedded; applied by Dad at startup)
  internal/scan/        barcode parsing (GS1-128, SSCC, GTIN, custom labels)
  web/                  go:embed target for the built frontend (filled at build time)
```

Resolvers stay thin: they call into `internal/domain` and keep no business logic of their own.

---

## 4. API – GraphQL

| Topic | Decision |
|-------|----------|
| Endpoint | A single `/graphql` endpoint (HTTP POST, plus WebSocket for subscriptions). The web UI and the public API use **the same schema**. |
| Schema style | Schema-first SDL in `server/graph/schema/*.graphql`, split by domain (inventory, inbound, outbound, master data, …). |
| IDs | Opaque global IDs (`base64("Type:ObjectID")`), exposed as `ID!`. Clients never parse them. |
| Pagination | Cursor-based Relay-style connections (`first/after`, `edges`, `pageInfo`, `totalCount`). The grid's remote data source maps sorting and filtering onto these arguments and loads pages as the user scrolls (see §5.3). |
| Filtering/sorting | Typed `input` objects per entity (e.g. `ArticleFilter`, `ArticleSort`). Arbitrary Mongo queries are never passed through. |
| Mutations | One input object and one payload object per mutation (`createArticle(input:) → CreateArticlePayload`). Payloads carry typed `userErrors` for validation problems. |
| Errors | Validation and domain errors go in `userErrors` with stable **error codes**, not translated text. System errors use GraphQL `errors` with an `extensions.code`. |
| Concurrency | Optimistic locking: every mutable document has a `version` field, and updates must send the version they expect. |
| Real-time | Subscriptions (e.g. stock changes, task assignments) are fed by **MongoDB change streams**. |
| Evolution | No versioned endpoints. Fields are only added, and removals go through `@deprecated` with a deprecation period. |
| Public API protection | Query depth and complexity limits (gqlgen extensions), per-key rate limiting (in-house token bucket), and introspection allowed for authenticated clients. |
| Own client optimisation | Automatic Persisted Queries (APQ, built into gqlgen) to cut request size on mobile networks. |
| Docs | A schema reference generated from the SDL, plus a small built-in GraphQL playground (dev and admin only). |

---

## 5. Frontend (web)

| Area | Choice | Notes |
|------|--------|-------|
| Language | **TypeScript** (strict mode) | |
| UI model | **Native Web Components** (Custom Elements, plain DOM) | No UI framework. A small in-house base class handles attribute/property sync, rendering and cleanup. |
| Diagrams | **In-house SVG drawing** of workflows and runs (`components/workflowdiagram.ts`: model and layout as plain data, unit-tested; `workflowdiagramview.ts`: the SVG) | Workflows are sequences with nested loops, so they need no general graph layout. Every node is an element of our own, so the drawing can become an editor. A diagram library (Mermaid: about 3 MB with d3 and dagre) would need inline styles, which the Content-Security-Policy does not allow. |
| Tables | **In-house data grid `<yawms-grid>`** | **Every** tabular view uses this one component. It is built in-house as a standalone module with no dependencies; see §5.3. |
| GraphQL client | In-house: a thin `fetch` wrapper plus a native `WebSocket` client for `graphql-transport-ws` | Roughly a few hundred lines. No Apollo or urql. |
| TS types from schema | Small Go generator (in `tools/`) built on `gqlparser`, which gqlgen already depends on | Generates TS types for the schema and operations. Avoids the large `graphql-codegen` dependency tree. |
| Routing | In-house hash/History-API router | |
| State | Module-level stores with a small observable/event API | No state library. |
| Styling | Plain CSS with **custom properties** (design tokens) and native CSS nesting | No CSS framework or preprocessor. Light and dark theme via tokens. |
| Icons | **Material Symbols** icon font (the Outlined family, a variable font, drawn filled) from the npm package `material-symbols` (Apache-2.0) | Only `material-symbols-outlined.woff2` is shipped (as `material-symbols.woff2`, about 4 MB); the build copies it and its license to `dist/assets/fonts/`, and writes the names of all its icons, which the package has only as a TypeScript type, to `material-symbols-names.json` there, for the **icon picker** (`src/grid/iconpicker.ts`): a dialog with every icon as a tile with its name, a search (every word must be part of the name), suggested icons first; Collections chooses a collection's icon with it. Markup: `<span class="icon" aria-hidden="true" translate="no">name</span>` (`src/styles/icons.css`); `.icon-outline` draws an icon as an outline (e.g. a star that is not set). In TypeScript, icon names can be typed with the package's `MaterialSymbol` type, so a misspelled name fails the type check. Names are those of fonts.google.com/icons: some of the older Material Icons are renamed (`push_pin` → `keep`, `expand_more` → `keyboard_arrow_down`, `people` → `group`). |
| Text font | **Chocolate Classical Sans** (OFL-1.1), self-hosted from `public/assets/fonts/`, with the system font stack as fallback | `font-display: swap`: pages render at once with the system font. The file is ~12 MB (it covers CJK); a Latin-only WOFF2 subset would be far smaller if download size matters on handhelds. Only a Regular weight exists, so bold text is synthesized. |
| i18n | In-house `t(key, params)` with JSON message catalogs; numbers, amounts, dates, times and units follow the **user's settings** (`base.user preferences`, DATA_MODEL §4), formatted by `src/grid/prefs.ts` | **Ships English only**, but every string is externalized from day one. Numbers are formatted and parsed as decimal strings (no binary floating point), unit conversions are exact; the `Intl` API supplies time zones, currency symbols and the browser's conventions (the defaults until the user saves settings). |
| Build | **esbuild** (dev dependency) + `tsc --noEmit` for type checking | esbuild is a single binary with no transitive dependencies. Its serve mode provides the dev server. |
| Lint/format | **Biome** (dev dependency) | One tool instead of ESLint + Prettier and their plugin trees. |
| Unit tests | **`node:test`** (built into Node.js; runs TS natively through type stripping) | |
| Runtime deps | **No runtime code**; font assets only (`material-symbols`) | Anything at runtime needs an approved exception (see §9). |

### 5.1 Design guidelines (information density)

- Base font size **13px**, Chocolate Classical Sans with the system font stack as fallback, and `font-variant-numeric: tabular-nums` for numbers.
- Table row height about **26–28px**. Compact form controls (about 28px), with labels inline or above in small caps.
- An 8-step spacing scale starting at **2px**, so most gaps are 4–8px instead of 16–24px.
- Persistent left navigation that can collapse to icons, and a dense header with a warehouse selector, global search and a scan input.
- Use colour for meaning (status, alerts), not decoration. Theme tokens meet WCAG AA contrast.
- **Keyboard-first:** global shortcuts, tables navigable by keyboard, and every action reachable without the mouse.
- Responsive breakpoints for desktop, tablet and handheld (about 480px wide). Handheld screens get task-focused layouts with large tap targets. Density applies to desktop and tablet, not to screens used for scanning.

### 5.2 Frontend layout (proposal)

```
web/
  src/
    core/        component base class, router, store, i18n, graphql client
    grid/        the data grid (§5.3): standalone, imports nothing from the rest of the app
    components/  shared UI (forms, dialogs, toasts, scan-input …)
    features/    one folder per domain (inventory, inbound, outbound, masterdata …)
    styles/      tokens.css, base.css, grid.css
    i18n/        en.json
    generated/   TS types generated from the GraphQL schema
  public/        index.html, icons, manifest
  build.mjs      esbuild script
```

**Current state:** the login page and the pages of the steps after login exist, as plain TypeScript without a framework: `public/login.html`; `public/password.html`, `select.html`, `home.html` (Go `html/template`s, filled by the session's Child, sharing `partials.html`); one script per page in `src/<page>/`; in `src/components/` the find-as-you-type `<yawms-combobox>` custom element, the main menu (`menu.ts`, `menu.css`; its markup is the `menu` partial), the tabs with the work area (`tabs.ts`, `tabs.css`), browser Back and Reload handled inside the app (`backnav.ts`), the new tab page with the main menu and a function's tab (`newtab.ts`, `funcview.ts`, `menuload.ts`, `newtab.css`; templates `tab-start`, `tab-function` and `tab-record` in `home.html`) and the message bar (`messagebar.ts`, `messagebar.css`; the `messagebar` partial); the generic object list of a function's tab (`listview.ts`, `listview.css`: toolbar, filter bar, grid and detail panel, built from the list's metadata; the first list is Device types) on top of the data grid module `src/grid/` (§5.3); helpers in `src/core/` (DOM, the interim JSON API until GraphQL exists, sign out, the session's workplace, the main menu, text matching); the stylesheets `src/login/login.css` (card pages: login, password, select) and `src/app/app.css` (app pages, with the main menu); and the shared `src/styles/` (`tokens.css`, `fonts.css`, `icons.css`, `base.css`). Fonts are in `dist/assets/fonts/`, each with its license text. The theme is dark with a light-green accent (`--c-accent`). `build.mjs` bundles them into `web/dist/` (git-ignored), which is the `go:embed` target. `web/` is also a tiny Go module (`web/embed.go`, required by `server/go.mod` through a `replace` directive), because `go:embed` cannot reach outside the server module. The session Child serves `dist/`: the login page at `/` while the session is not logged in, otherwise the page of the current step, and `dist/assets/` under `/assets/`. Biome is not set up yet.

### 5.3 Data grid (`<yawms-grid>`)

Tables are the core of a WMS UI: stock lists, movements, orders and tasks. We build our own grid instead of adopting one:

- **Full control over density and behaviour.** Scanning workflows, keyboard-first entry and WMS-specific cells (quantities with units, statuses, locations) are first-class, not adapted onto someone else's model.
- **No dependency** to track for breaking changes, licensing, bundle size or CSS conflicts.
- **One data model end to end.** The grid speaks GraphQL connections natively; there is no adapter layer in between.

The cost is real: a good grid is one of the larger pieces of frontend work. We limit that cost by building in phases and building only what WMS screens actually need.

**Design**

| Aspect | Decision |
|--------|----------|
| Packaging | `web/src/grid/`: a standalone module with **no imports from the rest of the app** and its own tests, so it could become a separate package later. App-specific behaviour is plugged in through renderers and data sources. |
| Rendering | Plain DOM with **row virtualization** (only visible rows plus a buffer exist in the DOM) and **row recycling** (row elements are reused while scrolling, not recreated). **Fixed row height** (from the density token), which keeps the scroll maths simple and fast. Column virtualization only if wide tables need it. |
| Layout | CSS Grid for the header and rows. Column widths are CSS custom properties, so a resize is one style change and needs no re-render. Sticky header; frozen left/right columns via `position: sticky`. |
| Data sources | One interface (`getRows(range, sort, filter) → {rows, total}`) with two implementations. *Local:* an in-memory array that is sorted and filtered on the client. *Remote:* a GraphQL connection that loads pages on demand as the user scrolls, with a page cache and request cancellation via `AbortController`. |
| Columns | Declarative column definitions: field, title, type, width, align, `sortable`, `filter`, `renderer`, `editor`, `format`. Built-in types: text, number, quantity+UoM, date/time, boolean, status badge, link, actions. Formatting uses `Intl`. |
| Accessibility & keyboard | Follows the WAI-ARIA **grid pattern**: `role="grid"`, cell focus with arrow keys, Home/End, PgUp/PgDn, Enter/F2 to edit, Esc to cancel, Space to select. `aria-rowcount`/`aria-rowindex` stay correct while rows are virtualized. |
| Persistence | The tab keeps the grid's state (sessionStorage). Layouts and filters can be **saved under a name on the server** (`sys.view`), for the user or shared with all users, and chosen as the list's default, so they follow the user to any device. |
| Theming | Uses only the design tokens from `tokens.css`, so light/dark and density come for free. |

**Feature phases**

| Phase | Features |
|-------|----------|
| **G1 – MVP** (enough for the first screens) | Virtualized rendering, local and remote data sources, column definitions with built-in types and renderers, single-column sort, a quick filter per column (header row), row selection (single/multi with checkboxes), keyboard navigation, sticky header, column resize, empty/loading/error states, row click/double-click events. |
| **G2 – Productivity** | Column reorder (drag), show/hide menu, frozen columns, multi-column sort, persisted layouts, **copy to clipboard as TSV** (pastes straight into Excel), CSV export, footer aggregates (sum/count), live row updates from GraphQL subscriptions. |
| **G3 – Editing & structure** | Inline cell editing with validation and editors (text, number, select, date), row grouping with group headers/aggregates, tree rows (e.g. handling units inside handling units), master–detail rows. |

**Current state (first draft; the lists of companies, warehouses, users, roles, device types, devices, collections and individual collections):** `web/src/grid/` holds the grid (`grid.ts`), the filter bar (`filterbar.ts`, `filter.ts`, `filterexpr.ts`), the detail panel (`record.ts`), the row model with lazy groups (`model.ts`), a data source for rows in the page (`local.ts`) and `grid.css`. Done from the phases: virtualized rendering with recycled rows, remote data source, typed columns formatted by the user's settings (`prefs.ts`), single and multi-column sort (Shift+click), row selection (click, Ctrl/Shift+click, checkboxes, select all), WAI-ARIA keyboard navigation (`treegrid` with `aria-activedescendant`), sticky header and footer, column resize, a column dialog (show/hide, reorder by drag and drop, aggregate per column, frozen first columns), copy as TSV, a context menu on rows (copy the cell, **Add to filter**: the cell's value as a condition, by AND, a date-time as its day, codes each, `conditionsFor` and `withConditions` in `filter.ts`; view, edit …) and on column titles (the column's ⋮ menu: sort, group by, hide, freeze), a tooltip on column titles and on the labels of the detail panel with what the field means (`Field.Tip`, `tip`: the texts of the system lists in `server/internal/list/tips.go`, else the field's description, else its property's description in the collection's schema; unlike the description, a tip is not shown under the input), footer and group aggregates chosen per column (distinct count, min and max of texts and dates; sum, average, min and max of numbers; yes and no counts), grouping up to 3 levels with lazily loaded groups, and a filter of AND/OR groups with brackets and NOT, edited as a visual builder or as a formula with syntax highlighting (both round-trip), search history in its own tab, with chips, quick search (**Ctrl+F**: the search of the list the focus is in, else of the list shown) and a multi-value picker with counts. A date or date-time value can be **relative to today** (`src/grid/reldate.ts`, `server/internal/list/reldate.go`): `today`, `today-7d`, `today+2w`, or the start or end of the week (from Monday), month or year, shifted too (`monthStart-1m`, `monthEnd-1m`: last month); units `d`, `w`, `m`, `y`. The server resolves it at each query in the request's time zone, so a saved filter moves with the calendar; the builder switches each date between a fixed date and a relative one, and the date presets (Today, Yesterday, Last 7 days, This month, Last month) set relative days. The detail panel shows a row and, with write permission, edits it (optimistic locking, server field errors shown at the field). **Coloring rules** (the **Colors** button in the group bar, or a column's menu; `colorrules.ts`, `colors.ts`): an ordered list of conditions, each a filter edited in the filter bar (comparisons with other fields of the list allowed; no counts, no paths), with a color of a fixed palette (`--c-mark-*` in `tokens.css`: red, orange, yellow, green, blue, purple, grey: text in the color on a soft background of it) and optionally bold, on the whole row or on chosen columns only. The first row rule that holds colors the row; for a cell, the first rule that names its column, over the row's color. The browser evaluates them on the rows it has loaded (`match.ts`, the semantics of the server's rule evaluator `rules.go`), so saved and live-updated rows are colored again at once. For a short list whose order matters, e.g. the properties of a collection, the option `fixedOrder` with a local source shows the rows in the order given, without sorting, grouping and totals. Not built yet: sorting and filtering a local source, CSV export, inline editing, live updates. Layout and filters persist per tab (sessionStorage), and can be **saved** as named views (the layout: columns, widths, sort, grouping, aggregates, frozen columns, coloring rules, panel width, auto-refresh) and filters (conditions and quick search) on the server (`sys.view`, `/api/views/{list}`; `src/components/viewmenu.ts`: the Views button and the arrow next to Filter). A user's own ones need only read; sharing them with all users, and the default for everyone, need the `views` right of the list. A list opens with the user's own default view and filter, else the defaults for everyone. The command bar names them: `base.device -v compact -f open`, in any order, with completion of the names; `-e` runs a function of the list (`ListMeta.actions`, or the standard `set`, `src/components/setvalue.ts`) on objects named by the values of the list's key fields (`ListMeta.keyFields`, `List.KeyFields` in the server; `base.user -e setPassword ANNA`, `mas.itemhut -e set maxQty=12 [A,BOX;B,BOX]`), with completion of the functions, of the fields to set (with the preferred unit or the date format they are typed in, `valueHint`) and of choice values; `set` reads numbers in the preferred unit or with a unit of their own, dates and times in the preferred format (`parseDate`, `parseDateTime` in `prefs.ts`), and keeps in the history what does not depend on the settings (`12kg`, `2027-01-31`): the command bar looks the objects up (`findObjects` in `listview.ts`) and hands the records to the list once (`ListHost.run`, not kept with the tab); it keeps a history of the commands run (`sys.commandhistory`), offered while typing, and saving a view or saving or loading a filter adds the command that opens the list that way.

Choice and status fields are entered with **find as you type** (`src/grid/lookup.ts`, like the suggestions of a reference field): the values a status may not change to are shown greyed out. A function can open parts of what it shows in **sub-tabs of its own** ("part" in `src/components/tabs.ts`): Collections edits a property, or the own values of a status field of YaWMS, there (`renderCollectionPart`); OK hands the result back to the Collections tab, and closing a sub-tab with changes asks first. A list can show its rows in a panel of its own instead of the record form (`ListHost.panel` in `src/components/listview.ts`), and add functions of its own to the toolbar's **Functions** menu (`ListHost.functions`), as Collections does (`src/components/collections.ts`: the panel, Export and Import). Every list has **Functions** (handyman icon) as its last toolbar button: the list's actions for one selected row (run in the detail panel), then the host's functions (disabled when there are none). Ctrl+C copies the selected rows. With one row selected, **New** becomes **Copy**: a new record with that row's values, except its unique fields (`unique` in the meta, e.g. the code or the username), like New as copy in the row menu. The record form marks wrong values at their fields; what went wrong is said in the message bar, with an action where one helps (Reload, Deactivate), not in the form. Not on the grid yet, because it needs editing in cells: the access rights and the values of a status.

The detail panel also deletes a record (with the `delete` right; refused while other documents refer to it, with "deactivate instead" offered) and shows its history as a timeline of changes (with the `history` right); **Changed field** above it limits the timeline to the changes of one field, chosen from the fields that changed in it. With the `history` right the filter can also **search the history**: the list then shows the data as it was at a chosen time, rebuilt from the `.history` collections, read-only. The list view refreshes by hand or automatically every 1, 5 or 15 minutes, and deletes the selected rows. While several rows are selected, the detail panel steps through them ("Details (2/5)") and **Save for all** writes the changed fields to every selected record, after a confirmation. **View** and **Edit** in the toolbar open the selected rows that way. A record can also open in a **sub-tab** of the list's tab (`recordview.ts`; template `tab-record`): by the panel's pop-out button, or always, by the user's setting (settings tab UI Settings), with the selected rows. **Share** offers **Get link**, which copies a deep link (`/?open=<list>&id=<_id>`, `src/core/deeplink.ts`) that opens the record in its current version, also through the login, password and selection steps, and **Add to scratchpad** (optionally with a remark; `src/components/scratchpad.ts`), which puts the record on the user's scratchpad on the new tab page. A record tab of a record that no longer exists shows its history, read-only, with its last state (with the `history` right). Under the fields, the detail panel has a **tab bar of related lists**: the lists whose records refer to the shown record by its key (`list.Reference` with a `List`, offered in the meta as `related` when the role may read them; e.g. the Devices of a device type). The tabs start closed and nothing is loaded until one is opened (`src/components/related.ts`); an open tab shows the related list's grid limited to the record (the scope, e.g. `deviceType = FORKLIFT`, added to every request on top of the user's own search and filter), stays open for the next record shown, opens a row in a sub-tab, and pops out into a **sub-tab of its own** with the filter, search, history time, sort, grouping and columns it had: the full list view, limited to the record, where New starts with the scope's field set. The tab has the buttons of a list too, as far as the role's rights on the related list allow: **View** and **Edit** open the selected rows in a sub-tab (the panel already shows the record); **New**, or **Copy** with one row selected, opens that sub-tab with the new record already started (e.g. a stacking entry with the carrier set); **Delete** deletes the selected rows (`deleteRows` in `listview.ts`, shared with the list view); **Functions** runs the list's actions on the selected row, with the same confirmation and secret dialog as the detail panel. Before the related lists are two tabs for every record, **Comments** and **Documents**, with their number (`src/components/notes.ts`): they are added with the `comment` right and deleted with `write`, and both show in the record's history. Images over 5 MB are scaled down in the browser before the upload (`src/core/imagescale.ts`): PNG, JPEG and WebP keep their format, GIF and BMP, which browsers cannot write, become PNG. While editing, an input shows what it takes (`addTypeHint` in `src/grid/record.ts`): a choice or a reference always a list caret; other inputs, while empty, the icon of their type (text, long text, code, a whole number, a number with decimals, also a whole number of mm typed in cm, an amount, a link); dates have the browser's calendar. A field that refers to another list (`Field.RefersTo`, e.g. a device's type) is checked on save: a code that names no record is refused at the field; its input suggests the records that may be chosen (`src/grid/lookup.ts`). A **list of codes** (field type `codes`, e.g. a user's roles, warehouses and companies, a role's permissions) is shown and edited as chips (more than 9: "n entries", in the list's cell too, with all of them as tooltip; in the form a click shows them all, or while editing opens the picker), with the same suggestions (or the values offered, for permissions) and, where the schema allows `["*"]`, "All"; every code is checked like a reference. The field's list button opens a **picker** (`src/grid/codepicker.ts`): a dialog with everything that may be chosen as checkboxes (up to 500 records, `targets?limit=`; values titled "Group: Name", such as the permissions, under a heading per group), a search, Select shown / Clear shown, All, and the chosen codes that are no longer offered. In a filter, `=` on such a field means "contains", and the value picker counts each code. Parts of an **embedded object**, such as the address of a company or warehouse, are fields of their own with a dotted name (`address.locality`): columns, filters, grouping and search as usual, stored nested; the form shows them under a heading (`Field.Group`). A list whose records belong to a company (`list.List.CompanyField`, in the meta as `companyField`) shows only those of the user's companies, and its filter starts with the company chosen in the main menu (`presetCompany` in `src/core/session.ts`, applied by `funcview.ts` when the list opens and when the company changes; the tab remembers which company it preset, so a removed condition stays removed). Records can be **locked** (`list.Lock`, sent in the meta as `locks`): the `ADMIN` role cannot be changed or deleted, the own company and the `admin` user cannot be deleted; the form then offers no Edit or Delete, and the server refuses with `409 locked`. **Actions** (`list.Action`, in the meta as `actions`, only those the role may run) are offered under **Functions** in the detail panel's bar and in the list's Functions menu, e.g. Set password of a user (`POST /api/list/{id}/action/{name}`); a secret that an action or a save gives (a temporary password) is shown once in a dialog (`src/grid/secret.ts`) and nowhere else. The tab rail can be collapsed to its icons; it then opens over the work area while hovered.

Until GraphQL exists, lists use the session Child's interim JSON API (`server/internal/child/lists.go`: `/api/list/{id}/meta|query|values|row/{rowId}[?asOf=]|history/{rowId}|targets/{field}|save|delete|action/{name}`; the definitions of individual collections: `collections.go`, `/api/collections`; comments and documents: `notes.go`, `/api/notes/{list}/{rowId}/…`) with **offset paging**; GraphQL connections replace it later. The server compiles queries in `server/internal/list` from a whitelisted list definition (fields, operators per type) into a MongoDB aggregation; filters are never passed through as raw MongoDB.

**Performance targets:** smooth scrolling (60 fps) through 100,000 local rows on a mid-range laptop. Any remote dataset size, through paging. First render of a typical screen (50 visible rows × 15 columns) under 16 ms.

**Testing:** unit tests (`node:test`, run by `npm test` and `npm run build`) for the filter model, the text expression parser, the row model and the coloring rules' evaluation. They run on Node's type stripping, so tested files avoid TypeScript-only syntax such as parameter properties; minimal declarations for `node:test` in `src/types/node-test.d.ts` replace `@types/node`. DOM behaviour (virtualization, keyboard) is tested in a real browser; the tool depends on open decision D3.

---

## 6. Barcode scanning

All three input types are supported. One **`ScanService`** in the frontend combines them into a single stream of `ScanEvent { code, symbology?, source }` and passes it to the active screen, so screens never need to know which hardware produced a scan.

| Source | Mechanism |
|--------|-----------|
| **Industrial handhelds** (Zebra, Honeywell…) | Preferred: in the native shell, receive DataWedge / Honeywell **intents** and forward them over the JS bridge (reliable, includes the symbology). Fallback: keyboard-wedge mode with a configured prefix/suffix, detected by `ScanService`. |
| **Bluetooth/USB HID scanners** | Keyboard-wedge detection: rapid keystroke bursts that end with Enter or a configured suffix, plus the focused `<scan-input>` field. |
| **Phone camera** | In the native shells: Android **ML Kit** and iOS **VisionKit `DataScannerViewController`**, exposed through the bridge. In a plain browser: the **`BarcodeDetector`** Web API where it is available (see open decision D1). |

Barcode *interpretation* (GS1 Application Identifiers, SSCC, GTIN check digits, internal location and handling-unit labels) happens **on the server** in `internal/scan`, and the server exposes it through a `resolveBarcode` query, so the web UI, mobile apps and integrations all get the same rules.

---

## 7. Mobile apps (later phase)

| Platform | Choice |
|----------|--------|
| Android | **Thin native shell**: Kotlin with Android `WebView` and a `@JavascriptInterface` bridge. Gradle with as few libraries as possible; only ML Kit barcode scanning is planned. |
| iOS | **Thin native shell**: Swift with `WKWebView` and a `WKScriptMessageHandler` bridge. VisionKit for camera scanning. No third-party pods. |
| Bridge contract | One small versioned JS interface (`window.YaWMSNative`) defined in `docs/` and implemented by both shells: `scan` events, `startCameraScan()`, `print()`, `deviceInfo()`, `haptics()`. The web app detects the bridge and degrades gracefully when it isn't there. |
| Content | The shells load the server URL configured at first start. No bundled web assets, so updates need no app-store release. |

Location: `mobile/android/` and `mobile/ios/` (created when that phase starts).

---

## 8. Data – MongoDB

| Topic | Decision |
|-------|----------|
| Version | **MongoDB 8.0 or newer** (development uses 9.0) |
| Topology | **Replica set is required**, even in development (single-node replica set), because transactions and change streams depend on it. |
| Schema enforcement | Strict `$jsonSchema` validators on every collection (`additionalProperties: false`), defined in versioned JSON files and applied by Dad. Exception: `.history` collections have no validator, so later schema changes never apply to old entries. See [DATA_MODEL.md](DATA_MODEL.md). |
| Naming | Collections are lowercase `<area>.<entity>` in the singular, e.g. `base.user`. Business keys (`code`) are uppercase; usernames are lowercase. |
| IDs | `ObjectID` internally; global IDs in the API (see §4). |
| Quantities | Integer amounts in the **smallest unit of measure** per article, plus a UoM conversion table. This avoids floating-point errors. `Decimal128` only where fractional base units are truly needed (weight, volume). |
| Multi-document writes | Transactions for stock movements (e.g. a source and a target bin in one booking). |
| Stock ledger | Stock changes are written as **immutable movement records**. Current stock per bin/handling unit is a maintained projection that can be rebuilt from the movements. |
| Versioning & audit | Master data keeps only its current state, plus a `version` for optimistic locking. Every change writes a full snapshot (who, when, op, data) to `<collection>.history` in the same transaction. Secrets such as `passwordHash` are excluded. See [DATA_MODEL.md](DATA_MODEL.md) §3. |
| Warehouse & company scoping | Every warehouse-bound document carries the warehouse code, and every stock-owning document the company code. Both are indexed and enforced in the store layer by authorization, against the user's `warehouses` and `companies` lists (`["*"]` = all). |
| Addresses | Embedded in the owning document using one shared schema type (`server/schema/types/address.json`), not a separate collection. See [DATA_MODEL.md](DATA_MODEL.md) §4.1. |
| Files | GridFS for attachments (delivery notes, photos) until an external store is needed. Done for documents on records: bucket `sys.file`, at most 25 MB per file and 5 MB per image. The server only checks the limits; it does not scale images, because Go's standard library can neither resize them nor read WebP. |

---

## 9. Dependency policy

A new third-party dependency (Go module or npm package) is accepted only if **all** of these hold:

1. It solves a problem that is substantial or security-critical (crypto, protocols, complex parsing). Convenience alone is not enough.
2. It is actively maintained, widely used, and has a small transitive dependency tree.
3. Its license is permissive and compatible with the project's Unlicense (MIT, BSD, ISC, Apache-2.0).
4. It is recorded in the table below with a reason.

**Approved dependencies**

| Dependency | Side | Kind | Reason |
|------------|------|------|--------|
| `github.com/99designs/gqlgen` (+ `vektah/gqlparser`) | server | runtime | GraphQL server, schema-first codegen |
| `go.mongodb.org/mongo-driver/v2` | server | runtime | Official MongoDB driver |
| `golang.org/x/crypto` | server | runtime | argon2id |
| `github.com/coreos/go-oidc/v3`, `golang.org/x/oauth2` | server | runtime | Optional OIDC SSO |
| `typescript` | web | dev | Type checking |
| `esbuild` | web | dev | Bundling, dev server |
| `@biomejs/biome` | web | dev | Lint and format |
| `material-symbols` (Apache-2.0) | web | runtime (font asset, no code) | Material Symbols font, self-hosted; its `MaterialSymbol` type checks icon names |
| Chocolate Classical Sans (OFL-1.1) | web | runtime (font asset, checked in) | Text font; not an npm package, the file lives in `web/public/assets/fonts/` |
| `golangci-lint` | server | dev tool | Lint |

Transitive dependencies are accepted as part of the dependency that brings them in:
- **gqlgen** brings e.g. `gorilla/websocket`.
- **The MongoDB driver** brings `klauspost/compress`, `xdg-go/scram`/`stringprep`, `youmark/pkcs8`, and `golang.org/x/{crypto,net,sync,text}`.
- **`golang.org/x/crypto/argon2`** (used directly for password hashing) brings `golang.org/x/sys`.
Run `go mod why` / `npm ls` before each release to check for creep.

---

## 10. Security

- **Authentication**
  - *Interactive users:* built-in local accounts (argon2id) with **server-side sessions** (opaque token in an `HttpOnly`, `Secure`, `SameSite=Strict` cookie).
  - *Optional SSO:* OIDC (Keycloak, Entra ID, …).
  - *API clients:* **API keys** (`Authorization: Bearer …`), stored hashed and scoped to permissions, warehouses and companies.
  - *Mobile shells:* use the same cookie session inside the WebView.
- **Authorization:** role-based permissions, scoped to the warehouses a user may work in and the companies (3PL clients) a user may work for. Checked in the domain/service layer, with GraphQL directives (`@hasPermission`) as the declarative layer on top.
- **CSRF:** `SameSite=Strict` cookies, plus requiring `Content-Type: application/json` on `/graphql`. Rejecting simple form posts closes CSRF via GraphQL GET/form requests.
- **Transport:** TLS terminated at the server or at a reverse proxy. HSTS.
- **Headers:** a strict Content-Security-Policy is possible because there are no third-party CDNs and no inline scripts.

---

## 11. Build, deployment, operations

| Topic | Decision |
|-------|----------|
| Artifact | **A single Go binary** that embeds the built web app via `go:embed`. It runs in the roles Launcher, Dad, Mum and Child (see [PROCESS_MODEL.md](PROCESS_MODEL.md)). |
| Container | Multi-stage `Dockerfile`: Node stage builds the web app, Go stage builds the binary, final stage is distroless/static. The entrypoint is `yawms start`, which acts as PID 1: it reaps orphaned processes and forwards signals. |
| Local / simple prod | `docker-compose.yml` with YaWMS and MongoDB (single-node replica set). |
| Config | Environment variables (`YAWMS_*`, documented in `.env.example`). In production they are injected through the service manager or container secrets. A `.env` file is allowed, but must be readable only by the service user. Secrets are never logged: the MongoDB URI is always masked. |
| Health | Served by Mum: `/healthz` (liveness) and `/readyz` (MongoDB reachable, migrations applied, Dad's heartbeat fresh). |
| Observability | `slog` JSON logs with request IDs, and Prometheus metrics on `/metrics`. |
| CI | GitHub Actions: lint, test (with a MongoDB service), build the image, and generate the schema docs. |
| Versioning | SemVer for releases. The GraphQL schema evolves without breaking changes (see §4). |

### 11.1 Toolchain versions (development)

| Tool | Version |
|------|---------|
| Go | 1.27 (latest stable, pinned in `go.mod`) |
| Node.js | 26 LTS (build time only, never at runtime) |
| MongoDB | 8.0+ (development: 9.0) |
| Docker | any current version with Compose v2 |

---

## 12. Repository layout

```
YaWMS/
  docs/            architecture & decision documents (this file)
  server/          Go module (see §3.1)
  web/             frontend (see §5.2)
  mobile/          android/, ios/ (later phase)
  tools/           code generators (GraphQL → TS types)
  deploy/          Dockerfile, docker-compose.yml, example configs
```

---

## 13. Open decisions

| ID | Topic | Options / notes |
|----|-------|-----------------|
| D1 | Camera scanning in plain browsers without `BarcodeDetector` (iOS Safari, Firefox) | (a) camera scanning only through the native shells; (b) add `zxing-wasm` as an approved exception. |
| D2 | Label printing | Zebra ZPL is the de-facto standard. Options: (a) send ZPL over raw TCP port 9100 from the server; (b) print through the native shell bridge; (c) browser print as PDF. A PDF library would be a new dependency. |
| D3 | End-to-end testing | Playwright (dev dependency, large but standard) vs. no E2E framework at first. |
| D4 | Offline capability for handhelds | Online-only (simpler, the WMS is the source of truth) vs. queued offline scans with conflict handling. |
| D5 | Integrations (ERP, carriers) | Outbound webhooks with HMAC signatures plus the GraphQL API? Or file-based EDI (CSV/XML) import/export as well? |
| D6 | Reporting/exports | The grid covers CSV and clipboard export (§5.3, G2). Is **XLSX** export needed? It could be generated on the server with only Go's stdlib (`archive/zip` + `encoding/xml`), with no new dependency. Are PDF documents needed (delivery notes, pick lists)? |
| D8 | Grid scope | **Answered:** the first list needed multi-column sort, grouping with aggregates, footer aggregates, copy as TSV and a filter builder with text mode early; these are built (§5.3). Inline editing waits for a screen that needs it. |
| D7 | Search | MongoDB text and regex indexes vs. Atlas Search / an external search engine later. |
