package store

// Names of the collections that Go code refers to. The definitions themselves
// (validators, indexes, versions) are JSON files in server/schema/collections.
const (
	CollSchema     = "base.schema"
	CollConfig     = "base.config"
	CollUser       = "base.user"
	CollRole       = "base.role"
	CollDeviceType = "base.devicetype"
	CollDevice     = "base.device"
	CollCompany    = "base.company"
	CollWarehouse  = "base.warehouse"
	CollView       = "base.view"     // saved views and filters of the lists (views.go)
	CollComment    = "base.comment"  // comments on records (notes.go)
	CollDocument   = "base.document" // files attached to records (notes.go)
	CollProcess    = "sys.process"   // runtime state of Dad and Mum (internal/proc)
	CollSession    = "sys.session"   // logged-in browser sessions (sessions.go)
	// CollCommandHistory is the command bar history of each user (commandhistory.go).
	CollCommandHistory = "sys.commandhistory"
)

// AccessAll in a user's warehouses or companies list grants access to all of
// them, including ones created later. It must be the only entry of the list.
const AccessAll = "*"
