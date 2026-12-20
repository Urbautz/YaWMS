// Package schema holds the JSON definitions of all YaWMS collections. They are
// embedded into the binary; Dad applies them at startup
// (store.LoadDefinitions, store.EnsureSchema). The file format is described in
// README.md in this directory.
package schema

import "embed"

// FS contains collections/*.json (one file per collection), types/*.json
// (shared field types such as address, referenced from collection files) and
// history.json (the template for every <collection>.history collection).
//
//go:embed collections/*.json types/*.json history.json
var FS embed.FS
