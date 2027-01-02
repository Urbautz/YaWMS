package list

import (
	"slices"
	"time"

	"github.com/Urbautz/YaWMS/server/internal/auth"
	"github.com/Urbautz/YaWMS/server/internal/store"
)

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

// Fields that many lists have.
var (
	codeField        = Field{Name: "code", Title: "Code", Type: TypeCode, Required: true, Immutable: true, Pattern: codePattern, MaxLength: 32}
	nameField        = Field{Name: "name", Title: "Name", Type: TypeString, Required: true, MinLength: 1, MaxLength: 100}
	descriptionField = Field{Name: "description", Title: "Description", Type: TypeText, MaxLength: 1000, Hidden: true}
	activeField      = Field{Name: "active", Title: "Active", Type: TypeBool, Required: true, Default: true}
	glnField         = Field{Name: "gln", Title: "GLN", Type: TypeString, Pattern: "^[0-9]{13}$", Hidden: true, Description: "13 digits"}
)

// addressFields are the fields of an embedded address (the schema type
// address, docs/DATA_MODEL.md §4.1). Its addressLines and location are not
// shown yet: a document that has them keeps them.
var addressFields = []Field{
	{Name: "address.street", Title: "Street", Type: TypeString, Required: true, MinLength: 1, MaxLength: 100, Group: "Address", Hidden: true},
	{Name: "address.houseNumber", Title: "House number", Type: TypeString, MinLength: 1, MaxLength: 20, Group: "Address", Hidden: true},
	{Name: "address.postalCode", Title: "Postal code", Type: TypeString, MinLength: 1, MaxLength: 16, Pattern: "^[A-Za-z0-9][A-Za-z0-9 -]*$", Group: "Address", Hidden: true},
	{Name: "address.locality", Title: "City", Type: TypeString, Required: true, MinLength: 1, MaxLength: 100, Group: "Address"},
	{Name: "address.dependentLocality", Title: "District", Type: TypeString, MinLength: 1, MaxLength: 100, Group: "Address", Hidden: true},
	{Name: "address.administrativeArea", Title: "State or region", Type: TypeString, MinLength: 1, MaxLength: 100, Group: "Address", Hidden: true},
	{Name: "address.sortingCode", Title: "Sorting code", Type: TypeString, MinLength: 1, MaxLength: 20, Group: "Address", Hidden: true},
	{Name: "address.countryCode", Title: "Country", Type: TypeCode, Required: true, Pattern: countryPattern, MaxLength: 2, Group: "Address",
		RefersTo: store.CollCountry},
}

// addressOmitted are the parts of the address the lists leave out.
var addressOmitted = []string{"address.addressLines", "address.location"}

// fields joins groups of fields into the fields of a list.
func fields(groups ...[]Field) []Field { return slices.Concat(groups...) }

// standardFields are the fields managed by the store, at the end of a list.
var standardFields = []Field{createdAtField, updatedAtField, versionField}

// accessField is a list of codes that a user may work with: roles,
// warehouses, companies; assigning them needs write.access.
func accessField(name, title, list string, all bool) Field {
	return Field{Name: name, Title: title, Type: TypeCodes, RefersTo: list, All: all, Pattern: codePattern, MaxLength: 32,
		Default: []string{}, Right: "write.access"}
}

// validTimeZone checks an IANA time zone name.
func validTimeZone(s string) string {
	if _, err := time.LoadLocation(s); err != nil || s == "Local" {
		return ReasonInvalid
	}
	return ""
}

// systemLists are the lists of YaWMS itself. A Catalog (catalog.go) adds what
// the schema files and the admins define.
var systemLists = map[string]*List{
	store.CollHUType:   huTypeList(),
	store.CollRule:     ruleList(),
	store.CollHUStack:  huStackList(),
	store.CollItemType: itemTypeList(),
	store.CollItem:     itemList(),
	store.CollItemHUT:  itemHUTList(),
	store.CollLanguage: languageList(),
	store.CollCountry:  countryList(),
	store.CollStrategy: strategyList(),
	store.CollSelector: selectorList(),
	// location.go
	store.CollLocationDefinition: locationDefinitionList(),
	store.CollLocationRanking:    locationRankingList(),
	store.CollLocationGroup:      locationGroupList(),
	store.CollLocation:           locationList(),
	// workflow.go
	store.CollWorkflow:        workflowList(),
	store.CollWorkflowTrigger: workflowTriggerList(),
	store.CollWorkflowStep:    workflowStepList(),
	store.CollWorkflowRun:     workflowRunList(),
	store.CollWorkflowRunStep: workflowRunStepList(),
	ListMyTasks:               myTaskList(),
	store.CollNumberRange:     numberRangeList(),
	store.CollLogs:            logsList(),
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
			{Collection: "base.device", Field: "deviceType", Title: "Devices", List: "base.device"},
			{Collection: "base.role", Field: "allowedDeviceTypes", Title: "Roles", List: "base.role"},
		},
	},
	"base.device": {
		ID:         "base.device",
		Collection: "base.device",
		Title:      "Devices",
		Key:        "code",
		Label:      "name",
		Fields: []Field{
			{Name: "code", Title: "Code", Type: TypeCode, Required: true, Immutable: true, Pattern: codePattern, MaxLength: 32,
				Description: "Unique; uppercase letters, digits and _ . -. Cannot be changed later."},
			{Name: "name", Title: "Name", Type: TypeString, Required: true, MinLength: 1, MaxLength: 100},
			{Name: "deviceType", Title: "Device type", Type: TypeCode, Required: true, Pattern: codePattern, MaxLength: 32,
				RefersTo: "base.devicetype", Description: "Code of an existing device type, e.g. FORKLIFT."},
			{Name: "serialNumber", Title: "Serial number", Type: TypeString, MinLength: 1, MaxLength: 100},
			{Name: "description", Title: "Description", Type: TypeText, MaxLength: 1000, Hidden: true},
			// The values and rules come from the schema file (catalog.go).
			{Name: "status", Title: "Status", Type: TypeChoice, Required: true},
			createdAtField,
			updatedAtField,
			versionField,
		},
		DefaultSort: []Sort{{Field: "code"}},
		Search:      []string{"code", "name", "serialNumber", "description"},
		Unique:      []string{"code"},
	},
	"base.company": {
		ID:         "base.company",
		Collection: "base.company",
		Title:      "Companies",
		Key:        "code",
		Label:      "name",
		Fields: fields(
			[]Field{codeField, nameField,
				{Name: "legalName", Title: "Legal name", Type: TypeString, MinLength: 1, MaxLength: 200, Hidden: true},
				descriptionField,
				// Set for the company YaWMS creates (store.Bootstrap): exactly one.
				{Name: "own", Title: "Own company", Type: TypeBool, ReadOnly: true, Default: false},
			},
			addressFields,
			[]Field{
				{Name: "currency", Title: "Currency", Type: TypeCode, Required: true, Pattern: "^[A-Z]{3}$", MaxLength: 3,
					Default: store.DefaultCurrency, Hidden: true},
				{Name: "vatId", Title: "VAT ID", Type: TypeString, Pattern: "^[A-Z]{2}[A-Za-z0-9+*.]{2,13}$", Hidden: true, Description: "e.g. DE123456789"},
				glnField, activeField,
			},
			standardFields,
		),
		DefaultSort: []Sort{{Field: "code"}},
		Search:      []string{"code", "name", "legalName", "address.locality", "vatId"},
		Unique:      []string{"code"},
		Omitted:     addressOmitted,
		References: []Reference{
			{Collection: "base.user", Field: "companies", Title: "Users", List: "base.user"},
			{Collection: store.CollItem, Field: "company", Title: "Items", List: store.CollItem},
			{Collection: store.CollItemHUT, Field: "company", Title: "Item HU types", List: store.CollItemHUT},
		},
		// Without its own company, YaWMS would create a new one at the next start.
		Locks:  []Lock{{Field: "own", Values: []any{true}, DeleteOnly: true}},
		verify: verifyCompany,
	},
	"base.warehouse": {
		ID:         "base.warehouse",
		Collection: "base.warehouse",
		Title:      "Warehouses",
		Key:        "code",
		Label:      "name",
		Fields: fields(
			[]Field{codeField, nameField, descriptionField},
			addressFields,
			[]Field{
				{Name: "timeZone", Title: "Time zone", Type: TypeString, MaxLength: 64, Pattern: "^[A-Za-z][A-Za-z0-9_+-]*(/[A-Za-z0-9_+-]+)*$",
					Hidden: true, Description: "e.g. Europe/Berlin", check: validTimeZone},
				glnField, activeField,
			},
			standardFields,
		),
		DefaultSort: []Sort{{Field: "code"}},
		Search:      []string{"code", "name", "address.locality", "description"},
		Unique:      []string{"code"},
		Omitted:     addressOmitted,
		References: []Reference{
			{Collection: "base.user", Field: "warehouses", Title: "Users", List: "base.user"},
			{Collection: store.CollLocationDefinition, Field: "warehouse", Title: "Location definitions", List: store.CollLocationDefinition},
			{Collection: store.CollLocationRanking, Field: "warehouse", Title: "Location rankings", List: store.CollLocationRanking},
			{Collection: store.CollLocationGroup, Field: "warehouse", Title: "Location groups", List: store.CollLocationGroup},
			{Collection: store.CollLocation, Field: "warehouse", Title: "Locations", List: store.CollLocation},
		},
	},
	"base.user": {
		ID:         "base.user",
		Collection: "base.user",
		Title:      "Users",
		Key:        "username",
		Label:      "displayName",
		Fields: fields(
			[]Field{
				{Name: "username", Title: "Username", Type: TypeString, Required: true, Immutable: true, Lowercase: true, MaxLength: 64,
					Pattern: "^[a-z0-9][a-z0-9._@-]{0,63}$"},
				{Name: "displayName", Title: "Name", Type: TypeString, MinLength: 1, MaxLength: 100},
				accessField("roles", "Roles", "base.role", false),
				accessField("warehouses", "Warehouses", "base.warehouse", true),
				accessField("companies", "Companies", "base.company", true),
				activeField,
				// Set with a temporary password, cleared when the user changes it.
				{Name: "mustChangePassword", Title: "Must change password", Type: TypeBool, ReadOnly: true},
			},
			standardFields,
		),
		DefaultSort: []Sort{{Field: "username"}},
		Search:      []string{"username", "displayName", "roles"},
		Unique:      []string{"username"},
		// The password is set only through the action; the rest is the user's own.
		Omitted: []string{"passwordHash", "lastSelection", "preferences", "favorites", "scratchpad", "listDefaults"},
		References: []Reference{
			{Collection: store.CollLocationGroup, Field: "responsibleUser", Title: "Location groups", List: store.CollLocationGroup},
		},
		// A deleted admin would come back at the next start with the initial password.
		Locks: []Lock{{Field: "username", Values: []any{store.AdminUsername}, DeleteOnly: true}},
		Actions: []Action{{Name: "setPassword", Title: "Set password", Icon: "password", Right: "write.password",
			Confirm: "Give %s a new password? The current one stops working.", run: setTemporaryPassword}},
		onCreate: newUserPassword,
		guard:    keepAdmin,
	},
	"base.role": {
		ID:         "base.role",
		Collection: "base.role",
		Title:      "Roles",
		Key:        "code",
		Label:      "name",
		Fields: fields(
			[]Field{codeField, nameField, descriptionField,
				// The values offered are set by the catalog (permissionOptions).
				{Name: "permissions", Title: "Permissions", Type: TypeCodes, Pattern: auth.PermissionPattern, MaxLength: auth.MaxPermissionLength,
					Default: []string{}, Right: "write.permissions"},
				{Name: "allowedDeviceTypes", Title: "Device types", Type: TypeCodes, RefersTo: "base.devicetype", Pattern: codePattern, MaxLength: 32,
					Default: []string{}},
			},
			standardFields,
		),
		DefaultSort: []Sort{{Field: "code"}},
		Search:      []string{"code", "name", "description"},
		Unique:      []string{"code"},
		References: []Reference{
			{Collection: "base.user", Field: "roles", Title: "Users", List: "base.user"},
			{Collection: store.CollWorkflowStep, Field: "assignTo", Title: "Workflow steps", List: store.CollWorkflowStep},
		},
		// Changing ADMIN could leave nobody who can change roles.
		Locks: []Lock{{Field: "code", Values: []any{store.AdminRole}}},
	},
}
