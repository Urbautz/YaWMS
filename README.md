# YaWMS
Yet Another WMS: a warehouse management system. 

AI Built

AI Ready 

Configure as you need 

Low Code Workflow engine 

Minimal depencies

Go. 

Go Fast.

## Getting started

The commands are for Windows PowerShell. On Linux or macOS, use the same commands with `/` instead of `\` and `yawms` instead of `yawms.exe`.

### 1. Install the requirements

| Tool | Version | Needed for | Install (Windows) | Check |
|------|---------|------------|-------------------|-------|
| Git | any | getting the source | `winget install Git.Git` | `git --version` |
| Go | 1.27 or newer | building the server | `winget install GoLang.Go` | `go version` |
| Node.js with npm | 26 LTS | building the web front end (not needed at runtime) | `winget install OpenJS.NodeJS.LTS` | `node --version`, `npm --version` |
| MongoDB | 8.0 or newer | the database; must run as a **replica set** (step 3) | `winget install MongoDB.Server` | `Get-Service MongoDB` |
| mongosh | current | setting up the replica set once | `winget install MongoDB.Shell` | `mongosh --version` |

Open a new terminal after installing, so the tools are on the `PATH`.

### 2. Get the source

```powershell
git clone https://github.com/Urbautz/YaWMS.git
cd YaWMS
```

### 3. Run MongoDB as a replica set

YaWMS uses transactions and change streams, and both work only on a replica set. A single node is enough. Do this once, in an **administrator** PowerShell:

1. Open `C:\Program Files\MongoDB\Server\<version>\bin\mongod.cfg` (Linux: `/etc/mongod.conf`) and add:
   ```yaml
   replication:
     replSetName: rs0
   ```
2. Restart MongoDB: `Restart-Service MongoDB` (Linux: `sudo systemctl restart mongod`).
3. Start the replica set:
   ```powershell
   mongosh "mongodb://127.0.0.1:27017/?directConnection=true" --eval "rs.initiate({_id: 'rs0', members: [{_id: 0, host: '127.0.0.1:27017'}]})"
   ```
4. Check it: `mongosh "mongodb://127.0.0.1:27017/?replicaSet=rs0" --eval "rs.status().ok"` prints `1`.

Existing databases are kept. To run MongoDB with authentication, see [DEV_SETUP.md](docs/DEV_SETUP.md#optional-enable-authentication-locally).

You don't need to create the database or any collections: YaWMS creates everything on its first start with `-init` (step 7).

### 4. Configure YaWMS (`.env`)

Copy the example file in the repository root:

```powershell
Copy-Item .env.example .env
```

Then edit `.env`. `.env.example` explains every variable; these are the ones to look at:

| Variable | What to enter | Example |
|----------|---------------|---------|
| `YAWMS_MONGO_URI` | **Required.** Connection string of your MongoDB, including `replicaSet=rs0`. With authentication, URL-encode the password (`@` becomes `%40`). | `mongodb://127.0.0.1:27017/?replicaSet=rs0` or `mongodb://yawms:<password>@127.0.0.1:27017/?authSource=admin&replicaSet=rs0` |
| `YAWMS_MONGO_DB` | Name of the database YaWMS uses (case-sensitive). It is created if it does not exist. | `YaWMS` |
| `YAWMS_ADMIN_INITIAL_PASSWORD` | Password for the `admin` user, used only when that user is first created. If unset it is `wms`, which is publicly known: **set it before the first start** on anything but a local test machine. | a long random password |
| `YAWMS_HTTP_ADDR` | Address and port the web server listens on. `127.0.0.1` = this machine only; `:8080` = all network interfaces (e.g. for handhelds). | `127.0.0.1:8080` |
| `YAWMS_ENV` | `development` or `production`. Production uses JSON logs and refuses the test tooling that can purge the database. | `development` |
| `YAWMS_LOG_LEVEL` | `debug`, `info`, `warn` or `error`. | `info` |

All other variables have sensible defaults. A minimal `.env` for a local setup:

```ini
YAWMS_ENV=development
YAWMS_MONGO_URI=mongodb://127.0.0.1:27017/?replicaSet=rs0
YAWMS_MONGO_DB=YaWMS
YAWMS_HTTP_ADDR=127.0.0.1:8080
```

`.env` is git-ignored: never commit it. Variables set in the real environment override `.env`.

### 5. Build the web front end

The server binary embeds the built web front end, so build it **first**. The server does not compile without it.

```powershell
cd web
npm ci            # install the build tools and icons (once, and after package.json changes)
npm run build     # type check the TypeScript, then bundle everything into web\dist
cd ..
```

### 6. Build the server

```powershell
cd server
go build -o bin\yawms.exe ./cmd/yawms
```

Test the database connection and configuration. This changes nothing:

```powershell
.\bin\yawms.exe dad -check
```

Its log line `MongoDB server` should show `topology="replica set rs0"`. If it shows `standalone` or cannot connect, check `YAWMS_MONGO_URI` and step 3.

### 7. Start the server

The **first time** on a new database, start it with `-init`:

```powershell
.\bin\yawms.exe dad -init
```

`-init` writes the initial data: the `admin` user, the system configuration, a first company and warehouse, and the master data to start with (device types, handling unit types, item types, languages, countries, plausibility rules). Every later start is without it:

```powershell
.\bin\yawms.exe dad
```

Without `-init`, Dad writes no initial data, and on a database that has none it stops with *the database has no initial data*. Running `-init` again later is safe: it creates what is missing and resets the seeded master data that was changed, but never touches the system configuration, the company and warehouse, or `admin`'s password (DATA_MODEL.md §5).

On every start YaWMS brings the database schema up to date, then starts the web server. Open **http://127.0.0.1:8080** (or the address from `YAWMS_HTTP_ADDR`) in a browser: you see the login page.

Sign in as **`admin`** with the password from `YAWMS_ADMIN_INITIAL_PASSWORD` (or `wms` if you didn't set one before `dad -init`). After 5 wrong passwords for a username (or 20 from one address), login is refused for 15 minutes. After login:

1. **Change the password.** `admin` must set a new password at the first login: enter the current one and a new one with at least 5 characters (`passwordMinLength` in `base.config`).
2. **Choose your workplace:** warehouse, role and, if the role operates devices and devices of those types exist, a device. Type into a field to search by code or name. YaWMS remembers your choice and preselects it at the next login. The device is then in use; it is parked again when you sign out or take another one. A device that somebody else is using cannot be chosen until they sign out or have been idle for an hour.
3. Then you see the app:
   - the **main menu** on top: logo, the **command bar** (**Ctrl+E** or a click: type a function such as `base.device` to open it, or `base.device scanner` to open it with its search filled in; `base.user -e setPassword ANNA` runs a function of the list on an object, `mas.itemhut -e recalculate [SKU-1,BOX;SKU-2,BOX]` one for several records on several (an object named by its key fields, separated by commas; objects by semicolons), and `mas.itemhut -e set maxQty=12 SKU-1,BOX` sets fields (a value with spaces in quotes: `name="Box 1"`; numbers in your units or with their own, `outer.length=600mm`; dates and times in your format, or `today`, `now`), with the functions, fields and choices suggested as you type; **Tab** completes, **Enter** opens; before you type, it shows your latest scratchpad objects and some favorites), your warehouse, role and device (change them right there, the change is saved at once), settings (no function yet), and your name, which opens **Change password** and **Sign out**;
   - the **tabs** on the left (**New tab** opens one, ✕ or the Delete key closes one) and the **work area** of the selected tab on the right. A new tab shows the **menu** (your **favorites** on top, then Base, Topology, Yard, Inbound, Inventory, Outbound, Workflow; type to filter), your **Scratchpad** and the **Dashboard** (still empty). A record has **Comments** and **Documents** under its fields, where you add notes and attach files (Office, OpenDocument, PDF, ZPL, images; up to 25 MB, larger images are scaled down to 5 MB). On a record, **Share** offers **Get link**, **Add to scratchpad** and **Add to scratchpad with remark**; the scratchpad on the new tab page lists those objects (type, code, name and remark, newest first) and opens one in its current version with a click (Ctrl+click or the middle button: in a new tab), or, if it has been deleted meanwhile, its history (with the history right). ✕ or the Delete key takes an object off the scratchpad; it is saved for your user, on every device. The star behind a menu point puts it into your favorites, or takes it out again; they are saved for your user, on every device. A menu point opens in the same tab, or with Ctrl+click or the middle button in a new one. You see only the menu points your role may read; `admin` (role `ADMIN`) sees all. So far only Base has menu points: **Device types**, **Devices** and **Collections** work, the others only show which function they will be. In **Collections**, admins create their own collections (they appear in the menu under **Individual**), add properties and status values to devices and device types, and set who may use a collection. In a list, **Ctrl+F** jumps to its search field. The browser's **Back** button goes back within the tab (from a function to the menu) instead of leaving YaWMS; **F5** or **Ctrl+R** reloads the tabs' content, **Shift+F5** the whole page;
   - the **message bar** at the bottom: green for ok, red for errors, with the time, then the instance (the database) and the version of YaWMS; the button on its right lists the earlier messages.

All processes log to this terminal. Leave it open while YaWMS runs. Every action is also logged in the database, with its request, response, times and errors: menu **System › Logs**. Those that changed something are kept for 30 days, other failed ones for about 7 days, other successful ones for 30 minutes. In the history of a record, **Show log** opens the log entry of a change (for roles that may read the logs).

### 8. Stop the server

Press **Ctrl+C** in the server's terminal, or run this from a second terminal:

```powershell
.\bin\yawms.exe stop
```

### After a change

Run `build.ps1` in the repository's root folder. It builds the web front end, then the server, because the binary contains the web files:

```powershell
.\build.ps1
```

It always builds `server\bin\yawms.exe`, the one binary everybody runs. It also works while YaWMS is running: Windows does not allow overwriting a running `.exe`, so the running file is moved aside (`server\bin\yawms-old-<time>.exe`, deleted by a later build) and the new one takes its place. The running YaWMS keeps its code until you restart it (`.\bin\yawms.exe stop`, then `.\bin\yawms.exe dad`); until then, the Children it starts for new sessions already run the new build. `.\build.ps1 -SkipWeb` builds only the server. The build gets its version from git (`git describe --tags --always --dirty`, e.g. `4ef4e9a-dirty`; a build with uncommitted changes also gets its time, `4ef4e9a-dirty.20270102-1111`); `yawms version` prints it, and the message bar shows it.

### Troubleshooting

| Message | Cause and fix |
|---------|---------------|
| `pattern dist: no matching files found` (when building the server) | The web front end isn't built yet: do step 5. |
| `MongoDB runs standalone; YaWMS needs a replica set ...` | MongoDB isn't running as a replica set, or `YAWMS_MONGO_URI` lacks `replicaSet=rs0`: see step 3. |
| `listen: ... address already in use` / `Only one usage of each socket address` | Another program uses the port: change `YAWMS_HTTP_ADDR`, e.g. to `127.0.0.1:8081`. |
| `another instance is running` | YaWMS is already running: stop it with `.\bin\yawms.exe stop` first. |
| `database schema is newer than this YaWMS binary` | A newer YaWMS version has already updated this database. Use that version (or a newer one). An older database is fine: `yawms dad` updates it on start. |

More details, tests and development tools (resetting a test database, integration tests): [docs/DEV_SETUP.md](docs/DEV_SETUP.md).

## License

YaWMS's own code and documentation are released into the public domain under the [Unlicense](LICENSE).

It includes third-party components that keep their own licenses (details in [LICENSE](LICENSE)):

| Component | Used for | License | Copyright |
|-----------|----------|---------|-----------|
| [Material Symbols](https://github.com/google/material-design-icons), via the npm package [material-symbols](https://github.com/marella/material-symbols) | Icon font | [Apache License 2.0](LICENSES/Apache-2.0.txt) | Google |
| [Chocolate Classical Sans](https://github.com/MoonlitOwen/ChocolateSans) | Text font | [SIL Open Font License 1.1](LICENSES/OFL-1.1.txt) | The Chocolate Classical Sans Project Authors |

Both fonts are embedded unmodified in the `yawms` binary, together with their license texts (served at `/assets/fonts/`). If you redistribute YaWMS or a build of it, keep those license texts with it.

## Documentation

- [Tech Stack](docs/TECH_STACK.md): technology decisions, dependency policy, open decisions
- [Process Model](docs/PROCESS_MODEL.md): Dad / Mum / Child runtime processes, supervision, job queue
- [Data Model](docs/DATA_MODEL.md): collections, validation, how Dad maintains the schema
- [Development Setup](docs/DEV_SETUP.md): prerequisites, `.env`, running the server, local MongoDB replica set
