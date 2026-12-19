# Collection schemas

The definitions of all YaWMS MongoDB collections. They are embedded into the binary (`embed.go`), and **Dad applies them at every start**: it creates missing collections, updates validators and indexes, runs data upgrades, and records versions in `base.schema`.

- `collections/<name>.json`: one file per collection (validator, indexes, version, history settings).
- `history.json`: the template for every `<name>.history` collection, which is generated for each collection with `"history": true`.

**Changing a file:**
1. Raise its `version` and add a `changelog` line.
2. If existing documents must change, add an `UpgradeFunc` in `internal/store/upgrades.go`.
3. Run `go test ./...`.

See [docs/DATA_MODEL.md](../../docs/DATA_MODEL.md) for the format, versioning and history, and the startup sequence.
