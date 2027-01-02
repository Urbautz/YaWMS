package store

// Names of the collections that Go code refers to. The definitions themselves
// (validators, indexes, versions) are JSON files in server/schema/collections.
//
// base.* holds the configuration, mas.* the master data of the goods and
// their handling (handling unit types …), workflow.* the runs of the
// workflows, sys.* what users produce while they work, and runtime state.
const (
	CollSchema     = "base.schema"
	CollCustom     = "base.collection" // individual collections, properties and status values (custom.go)
	CollConfig     = "base.config"
	CollUser       = "base.user"
	CollRole       = "base.role"
	CollDeviceType = "base.devicetype"
	CollDevice     = "base.device"
	CollCompany    = "base.company"
	CollWarehouse  = "base.warehouse"
	CollStrategy   = "base.strategy" // strategies: where to store stock, how to pick … (logic comes later)
	CollSelector   = "base.selector" // which strategy a process uses
	CollLanguage   = "base.language" // the languages of Multi Language Texts (languages.go)
	CollCountry    = "base.country"  // the countries of ISO 3166-1 (countries.go)
	CollRule       = "base.rule"     // plausibility rules checked when records are saved (rules.go)
	CollHUType     = "mas.hut"       // handling unit types (pallets, boxes …)
	CollHUStack    = "mas.hutstack"  // which handling unit types go on or into which
	CollItemType   = "mas.itemtype"  // the tree of item types (goods, handling unit types …)
	CollItem       = "mas.item"      // the items: master data of the goods of a company (SKU)
	CollItemHUT    = "mas.itemhut"   // the handling unit types of an item, with how many pieces fit
	// The locations (internal/location), the area top (menu Topology):
	// their definitions and rankings (configuration), and the groups and
	// locations created from them.
	CollLocationDefinition = "top.locationdefinition"
	CollLocationRanking    = "top.locationranking"
	CollLocationGroup      = "top.locationgroup"
	CollLocation           = "top.location"
	CollView               = "sys.view"     // saved views and filters of the lists (views.go)
	CollComment            = "sys.comment"  // comments on records (notes.go)
	CollDocument           = "sys.document" // files attached to records (notes.go)
	CollProcess            = "sys.process"  // runtime state of Dad and Mum (internal/proc)
	CollSession            = "sys.session"  // logged-in browser sessions (sessions.go)
	// CollCommandHistory is the command bar history of each user (commandhistory.go).
	CollCommandHistory = "sys.commandhistory"
	// CollLogs is the transaction log (internal/translog), CollSchedule when
	// the cyclic workflow triggers run (schedule.go).
	CollLogs     = "sys.logs"
	CollSchedule = "sys.schedule"
)

// The workflows (workflows.go): definitions, their triggers and steps, and
// the runs with their steps; the number ranges give the runs their codes
// (numberranges.go).
const (
	CollNumberRange     = "base.numberrange"
	CollWorkflow        = "base.workflowdefinition"
	CollWorkflowTrigger = "base.workflowtrigger"
	CollWorkflowStep    = "base.workflowstep"
	CollWorkflowRun     = "workflow.run"
	CollWorkflowRunStep = "workflow.runstep"
)

// SelectorFields are the selector fields (they name codes of base.selector)
// of the collections of YaWMS, by collection; own properties of the type
// selector come on top. The lists define them (list.selectorField), a test
// keeps both in step.
var SelectorFields = map[string][]string{
	CollHUType:             {"storeInSelector"},
	CollItemType:           {"storeInSelector", "replenishmentSelector", "outboundSelector"},
	CollLocationDefinition: {"storeInSelector"},
}

// SelectorUse is how base.selector usableOn names the selector field of a
// collection: "<collection>.<field>", e.g. mas.itemtype.storeInSelector.
func SelectorUse(coll, field string) string { return coll + "." + field }

// AccessAll in a user's warehouses or companies list grants access to all of
// them, including ones created later. It must be the only entry of the list.
const AccessAll = "*"
