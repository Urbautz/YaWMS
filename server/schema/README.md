# Collection schemas

The definitions of all YaWMS MongoDB collections. They are embedded into the binary (`embed.go`), and **Dad applies them at every start**: it creates missing collections, updates validators and indexes, runs data upgrades, and records versions in `base.schema`.

- `collections/<name>.json`: one file per collection (validator, indexes, version, history settings).
- `types/<name>.json`: shared pieces of schema, such as `address`. A collection uses one with `{ "yawmsType": "address" }`, which the loader replaces with the type's `jsonSchema`.
- `history.json`: the template for every `<name>.history` collection, which is generated for each collection with `"history": true`. It deliberately has no `jsonSchema`: history collections get no validator, so later changes never apply to old entries.
- `schema.lock.json`: version and validator hash of each collection, maintained by a test. It is not embedded.

**Changing a file:**
1. Raise its `version` and add a `changelog` line. A change to a type needs this in every collection that uses the type.
2. If existing documents must change, add an `UpgradeFunc` in `internal/store/upgrades.go`.
3. Record the new validators: `go test ./internal/store -run TestSchemaLock -update-lock` (run from `server/`).
4. Run `go test ./...`.

See [docs/DATA_MODEL.md](../../docs/DATA_MODEL.md) for the format, versioning and history, and the startup sequence.
