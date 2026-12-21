package list

// The lists that exist, by menu point. A menu point without a list shows
// "not built yet" in the web front end.
//
// Field constraints repeat the collection's $jsonSchema
// (server/schema/collections); TestListsMatchSchema keeps them in step.

const codePattern = "^[A-Z0-9][A-Z0-9_.-]{0,31}$"

// Standard fields of master data, managed by the store.
var (
	createdAtField = Field{Name: "createdAt", Title: "Created", Type: TypeDateTime, ReadOnly: true, Hidden: true}
	updatedAtField = Field{Name: "updatedAt", Title: "Changed", Type: TypeDateTime, ReadOnly: true}
	versionField   = Field{Name: "version", Title: "Version", Type: TypeInt, ReadOnly: true, Hidden: true}
)

var lists = map[string]*List{
	"base.devicetype": {
		ID:         "base.devicetype",
		Collection: "base.devicetype",
		Title:      "Device types",
		Key:        "code",
		Label:      "name",
		Fields: []Field{
			{Name: "code", Title: "Code", Type: TypeCode, Required: true, Immutable: true, Pattern: codePattern, MaxLength: 32,
				Description: "Unique; uppercase letters, digits and _ . -. Cannot be changed later."},
			{Name: "name", Title: "Name", Type: TypeString, Required: true, MinLength: 1, MaxLength: 100},
			{Name: "description", Title: "Description", Type: TypeText, MaxLength: 1000, Hidden: true},
			{Name: "maxWeightKg", Title: "Max. load", Type: TypeNumber, Unit: "kg", Positive: true,
				Description: "Leave empty for types that carry no load."},
			{Name: "active", Title: "Active", Type: TypeBool, Required: true, Default: true,
				Description: "Inactive types cannot be assigned to new devices."},
			createdAtField,
			updatedAtField,
			versionField,
		},
		DefaultSort: []Sort{{Field: "code"}},
		Search:      []string{"code", "name", "description"},
		Unique:      []string{"code"},
		References: []Reference{
			{Collection: "base.device", Field: "deviceType", Title: "Devices"},
			{Collection: "base.role", Field: "allowedDeviceTypes", Title: "Roles"},
		},
	},
}

// Get returns the list of the menu point id.
func Get(id string) (*List, bool) {
	l, ok := lists[id]
	return l, ok
}
