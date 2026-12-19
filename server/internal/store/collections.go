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
)
