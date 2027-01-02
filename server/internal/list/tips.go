package list

import (
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// The tooltips of fields (Field.Tip): what a field means, in words for
// the user, shown on the column title and on the label in the detail
// panel. Unlike Description, a tip is not shown under the input while
// editing. A field gets, in this order: its tip of listTips, its own
// Description (the client shows that), its tip of commonTips, the
// description of its property in the collection's $jsonSchema.

// commonTips are the tips of fields that many lists have, by name.
var commonTips = map[string]string{
	"name":                       "The name shown for the record.",
	"description":                "Optional text that describes the record.",
	"workflowRuns":               "The workflow runs that changes of the record started, oldest first.",
	"createdAt":                  "When the record was created.",
	"updatedAt":                  "When the record was last changed.",
	"version":                    "Counts the changes of the record: 1 when it was created, one more with each change.",
	"address.street":             "The street, without the house number.",
	"address.houseNumber":        "The house number, e.g. 6A or 12-14.",
	"address.postalCode":         "The postal code; not every country has one.",
	"address.locality":           "The city or town.",
	"address.dependentLocality":  "The district or neighbourhood within the city.",
	"address.administrativeArea": "The state, province, county or region; some countries need it.",
	"address.sortingCode":        "An additional sorting code, e.g. CEDEX in France.",
	"address.countryCode":        "The country, by its two-letter ISO code, e.g. DE.",
}

// listTips are the tips of the fields of the system lists, by list and
// field; they come before commonTips.
var listTips = map[string]map[string]string{
	"base.company": {
		"code":      "The company's unique code, e.g. OWN or ACME.",
		"legalName": "The registered legal name, if it differs from the name.",
		"own":       "The operator's own company; exactly one company is the own one.",
		"currency":  "The currency the values of the company's items are in, e.g. EUR.",
		"active":    "Inactive companies cannot receive new stock or orders.",
	},
	"base.country": {
		"name":         "The country's name in English, e.g. Germany.",
		"languages":    "The country's default languages, the main one first, e.g. de, fr, it, rm.",
		"customsUnion": "The customs union the country belongs to, if any.",
		"active":       "Inactive countries are no longer offered, e.g. for addresses or as country of origin.",
	},
	"base.device": {
		"serialNumber": "The manufacturer's serial number.",
		"status":       "What the device can be used for.",
	},
	"base.language": {
		"code":       "The language code in lower case, e.g. de, gsw or de-ch.",
		"name":       "The language's name in English, e.g. German.",
		"nativeName": "The language's name in the language itself, e.g. Deutsch.",
		"active":     "Inactive languages cannot be given to new texts.",
	},
	"base.numberrange": {
		"code":          "The number range's unique code, e.g. WORKFLOW_RUN.",
		"type":          "How the numbers are made: random UUIDs, UUIDs sorted by date, SSCCs with check digit, or flexible numbers of prefix, date and counter.",
		"ssccExtension": "SSCC: the extension digit, the first digit of the number.",
		"prefix":        "Flexible: optional text at the start of each number.",
		"separator":     "Flexible: optional character between the prefix, the date and the counter.",
		"datePart":      "Flexible: optional date after the prefix; the counter starts again at 1 when the date changes.",
		"counter":       "Flexible: the characters the counter uses; safe leaves out I, L, O and Q.",
		"fixedLength":   "Flexible: the counter always has the counter length, padded at the front.",
		"length":        "Flexible with a fixed length: how many characters the counter has.",
		"last":          "The counter of the last number given out; empty if none was given out yet.",
		"period":        "Flexible: the date of the last number given out.",
	},
	"base.role": {
		"code":               "The role's unique code, e.g. ADMIN.",
		"permissions":        "What users in this role may see and do, per function.",
		"allowedDeviceTypes": "The device types users in this role may operate.",
	},
	"base.rule": {
		"code":       "The rule's unique code, e.g. ITEM_GROSS_NET.",
		"title":      "The name shown for the rule.",
		"collection": "The list whose records the rule checks.",
		"severity":   "Error: the save is refused. Warning: the user confirms the save.",
		"when":       "The rule applies only to records that meet this condition; empty: to all.",
		"require":    "What a record must meet where the rule applies.",
		"message":    "What the user is told when a record does not meet the rule, in several languages.",
		"fields":     "The fields at which the message is shown; empty: at the record as a whole.",
		"active":     "Inactive rules are not checked.",
	},
	"base.selector": {
		"code":     "The selector's unique code.",
		"type":     "The process the selector is for.",
		"usableOn": "The selector fields of other lists that may name this selector.",
	},
	"base.strategy": {
		"code":      "The strategy's unique code, e.g. FIFO.",
		"type":      "The process the strategy is for.",
		"condition": "When the strategy applies, as free text for now.",
	},
	"base.user": {
		"username":           "The unique name to log in with, in lower case.",
		"displayName":        "The user's name as others see it.",
		"roles":              "The roles the user may work in.",
		"warehouses":         "The warehouses the user may work in; * for all.",
		"companies":          "The companies the user may work for; * for all.",
		"active":             "Inactive users cannot log in.",
		"mustChangePassword": "The user must set a new password at the next login.",
	},
	"base.warehouse": {
		"code":   "The warehouse's unique code, e.g. WH1.",
		"active": "Inactive warehouses cannot be worked in.",
	},
	"base.workflowdefinition": {
		"code":        "The workflow's unique code, e.g. MAINTAIN_ITEM.",
		"description": "The name shown for the workflow.",
		"active":      "Inactive workflows start no runs.",
	},
	"base.workflowstep": {
		"code":          "The step's unique code, e.g. ITEM_TYPE.",
		"workflow":      "The workflow the step belongs to.",
		"seq":           "The order of the steps in a run; each number once per workflow.",
		"title":         "The name shown for the step, e.g. in My tasks.",
		"type":          "What the step does: a job, a task for a user, a system action, an approval, a loop over records, a copy back to the record, or creating or updating records.",
		"job":           "Job: what it does, e.g. delete old log entries.",
		"list":          "The list of the records the step is about; of a loop, the records it goes through; of an upsert, the records it writes.",
		"parent":        "The loop step this step is in: it is then done for each record of the loop.",
		"onlyIf":        "The step is done only if this answer of an earlier approval was yes; else it is skipped.",
		"condition":     "Task: the step is done when the records meet this condition.",
		"params":        "Approval: the yes/no questions the user answers.",
		"of":            "Loop: whose related records it goes through, those of the run's object or of the record of the loop it is in.",
		"fields":        "Copy: the changed fields of the run it writes to the record.",
		"match":         "Upsert: the fields that identify the record to update; empty: a new record is created.",
		"set":           "System action, upsert: the properties to set.",
		"assignTo":      "The roles whose My tasks show the step; empty: all roles.",
		"cancel":        "Whether the run may still be cancelled or restarted once this step is in progress or done: allowed, allowed after a warning, or not allowed.",
		"cancelWarning": "What the user confirms before cancelling or restarting the run.",
		"active":        "Inactive steps are left out of new runs.",
	},
	"base.workflowtrigger": {
		"code":         "The trigger's unique code, e.g. ITEM_CREATED.",
		"workflow":     "The workflow the trigger starts.",
		"event":        "What starts a run: a record is created, changed or deleted, or time passes (cycle).",
		"list":         "The list whose records the trigger watches; none for a cycle.",
		"fields":       "Change: the properties whose change starts a run, any of them.",
		"queueBy":      "Runs for records with the same values of these fields queue up: their steps, except approvals, run one run after the other, oldest first.",
		"onePerObject": "At most one run of this trigger per record at a time.",
		"when":         "Runs start only for records that meet this condition; empty: for all.",
		"active":       "Inactive triggers start no runs.",
	},
	"mas.hut": {
		"code":               "The handling unit type's unique code, e.g. EUR1.",
		"owner":              "Who owns units of this type, e.g. a pallet pool.",
		"loadType":           "Where the goods go: on top (pallet) or inside (box, crate).",
		"outside.lengthMm":   "The outside length.",
		"outside.widthMm":    "The outside width.",
		"outside.heightMm":   "The outside height.",
		"loadSpace.lengthMm": "The length of the space for the goods.",
		"loadSpace.widthMm":  "The width of the space for the goods.",
		"loadSpace.heightMm": "The height of the space for the goods.",
		"flexible.length":    "The length adapts to the load.",
		"flexible.width":     "The width adapts to the load.",
		"flexible.height":    "The height adapts to the load.",
		"taraMg":             "The weight of an empty unit.",
		"maxLoadMg":          "The most weight a unit may carry.",
		"maxStack":           "How many units of this type may be stacked on each other; 1: not stackable.",
		"deleteWhenEmpty":    "A unit of this type is deleted when it becomes empty.",
		"reusable":           "Units of this type are used again.",
		"storeInSelector":    "The Store-In selectors that can be used for this type.",
		"active":             "Inactive types cannot be used for new handling units.",
	},
	"mas.hutstack": {
		"upper":     "The type placed on or into the carrier.",
		"lower":     "The type that carries the upper type.",
		"perLayer":  "How many units of the upper type fit in one layer.",
		"maxLayers": "The most layers of the upper type on or in the carrier.",
		"sameLayer": "Other upper types that may share a layer with this one.",
		"active":    "Inactive entries are not used.",
	},
	"mas.item": {
		"company":                     "The company the item belongs to.",
		"sku":                         "The company's item number; unique per company, upper and lower case are kept.",
		"description":                 "The item's description, in several languages.",
		"description2":                "A second description, in several languages.",
		"gtin":                        "The EAN, GTIN or UPC of the item; several items may share one.",
		"otherIds":                    "Further IDs of the item, each with a type name, e.g. MPN: A-100.",
		"dataStatus":                  "What the item's data is good enough for.",
		"itemType":                    "The item type; only types that can be assigned.",
		"family":                      "Items of the company with the same family belong together.",
		"abcClass":                    "The item's ABC class, or obsolete.",
		"netWeightMg":                 "The weight of the item without packaging.",
		"grossWeightMg":               "The weight of the item with packaging; never below the net weight.",
		"net.lengthMm":                "The length without packaging.",
		"net.widthMm":                 "The width without packaging.",
		"net.heightMm":                "The height without packaging.",
		"gross.lengthMm":              "The length with packaging.",
		"gross.widthMm":               "The width with packaging.",
		"gross.heightMm":              "The height with packaging.",
		"thisSideUp":                  "The item must stay upright: it may only be turned around its vertical axis.",
		"foldable":                    "The item can be folded; its folded measures are given.",
		"folded":                      "The measures of the folded item, one per way of folding.",
		"nestable":                    "The item can be stacked in itself, e.g. buckets.",
		"nestOverheadMm":              "The height each further nested item adds.",
		"container":                   "Smaller items can be put in it; its inner measures are given.",
		"inner.lengthMm":              "The inner length.",
		"inner.widthMm":               "The inner width.",
		"inner.heightMm":              "The inner height.",
		"customs.commodityCode":       "The commodity code, e.g. HS, CN or TARIC.",
		"customs.supplementaryUnit":   "The supplementary unit of the EU Combined Nomenclature.",
		"customs.supplementaryFactor": "How many supplementary units one item is.",
		"customs.description":         "The description of the goods for customs.",
		"customs.originCountry":       "The country the item usually comes from.",
		"customs.dualUse":             "Dual-use goods, under export control.",
		"customs.dangerousGoods":      "The item is dangerous goods.",
		"customs.excise":              "The item is subject to excise duty.",
		"customs.cbam":                "The item is subject to the Carbon Border Adjustment Mechanism (CBAM).",
		"customs.eudr":                "The item is subject to the EU Deforestation Regulation (EUDR).",
		"values.purchase":             "The value at which the item is bought, in the company's currency.",
		"values.standard":             "The item's standard value, in the company's currency.",
		"values.customs":              "The value declared to customs, in the company's currency.",
		"values.sales":                "The value at which the item is sold, in the company's currency.",
		"values.insurance":            "The value the item is insured for, in the company's currency.",
	},
	"mas.itemhut": {
		"company":    "The company of the item.",
		"sku":        "The item, by its SKU.",
		"hut":        "The handling unit type.",
		"maxQty":     "The most pieces of the item on or in one unit of the type.",
		"calculated": "The maximum quantity was calculated from the measures and weights.",
		"pattern":    "How the pieces are placed, e.g. the calculated layers.",
		"active":     "Inactive entries are not used.",
	},
	"mas.itemtype": {
		"code":                  "The item type's unique code, e.g. BEVERAGES.",
		"description":           "The name shown for the item type.",
		"parent":                "The item type this one belongs under.",
		"assignable":            "Items can be given this type; if not, it only groups the types below it.",
		"skuRules":              "The fields an item of this type must have, as free text for now.",
		"storeInSelector":       "The Store-In selectors that can be used for this type.",
		"replenishmentSelector": "The Replenishment selectors that can be used for this type.",
		"outboundSelector":      "The Outbound selectors that can be used for this type.",
	},
	"sys.logs": {
		"at":           "When the request arrived or the job started.",
		"result":       "Whether it worked; error: refused or failed.",
		"kind":         "A request, or a job of a workflow started by time.",
		"action":       "The method and path of the request, or the code of the trigger.",
		"status":       "The HTTP status of the answer.",
		"error":        "What failed, in short.",
		"user":         "Who made the request; empty if not logged in.",
		"role":         "The role the user worked in.",
		"requestSize":  "The bytes of the request body that were read.",
		"responseSize": "The bytes of the answer.",
		"requestId":    "The ID of the request or job, also in the server's own log.",
		"sessionId":    "The session the request came from.",
		"child":        "The server process that did the work.",
		"remoteAddr":   "The address the request came from.",
		"request":      "The query and body of the request, without secrets.",
		"response":     "The answer, without secrets.",
		"errorDetail":  "The full error messages.",
		"stack":        "Where in the program the error happened.",
		"debug":        "What was logged for the request, one line each, as detailed as the log level says.",
	},
	"workflow.mytask": {
		"key":         "The record the task is about.",
		"list":        "The list of the record.",
		"title":       "What is to be done.",
		"run":         "The workflow run the task belongs to.",
		"workflow":    "The workflow of the run.",
		"status":      "Where the task stands: waiting for an earlier step, active, done, cancelled, skipped or failed.",
		"activatedAt": "Since when the task is to be done.",
		"message":     "Why the last check or action failed.",
		"assignTo":    "The roles the task is assigned to; empty: all roles.",
		"record":      "The record the task is about.",
		"type":        "What kind of step the task is.",
	},
	"workflow.run": {
		"code":        "The run's number.",
		"workflow":    "The workflow that runs.",
		"trigger":     "The trigger that started the run.",
		"event":       "What happened to the record; cycle: started by time, without a record.",
		"list":        "The list of the record; none for a cycle.",
		"key":         "The record the run is about, by its key when the run started, e.g. its SKU.",
		"status":      "Active: steps are left. Done: all steps are done. Cancelled by a user. Failed: a step of a run started by time failed.",
		"doneAt":      "When the last step was done.",
		"cancelledAt": "When the run was cancelled.",
		"failedAt":    "When the run failed.",
		"message":     "Why the run failed.",
		"restartOf":   "The run whose restart started this one.",
		"queue":       "Runs in the same queue do their steps, except approvals, one run after the other, oldest first.",
		"queuedAt":    "When the run joined its queue; a restart keeps its place.",
		"createdAt":   "When the run started.",
	},
	"workflow.runstep": {
		"run":         "The workflow run the step belongs to.",
		"workflow":    "The workflow of the run.",
		"step":        "The workflow step it was made from.",
		"seq":         "The step's place in the run.",
		"title":       "The name of the step.",
		"type":        "What the step does.",
		"job":         "Job: what it does.",
		"list":        "The list of the records the step is about.",
		"parent":      "The loop step this step is in.",
		"status":      "Where the step stands: waiting for an earlier step, active, done, cancelled, skipped or failed.",
		"activatedAt": "When the step became active.",
		"doneAt":      "When the step was done.",
		"cancelledAt": "When the step was cancelled.",
		"failedAt":    "When the job failed.",
		"result":      "Job: what it did.",
		"message":     "Why the last check or action failed.",
		"decision":    "Approval: what the user decided.",
		"decidedBy":   "Approval: who decided.",
		"decidedAt":   "Approval: when it was decided.",
		"loopDone":    "Loop: the records it went through in its last pass.",
		"loopTotal":   "Loop: all records of its last pass.",
	},
}

// addTips gives the fields of l their tips (see above); sch is the
// $jsonSchema of its collection.
func (l *List) addTips(sch bson.D) {
	own := listTips[l.ID]
	for i := range l.Fields {
		f := &l.Fields[i]
		switch {
		case f.Tip != "":
		case own[f.Name] != "":
			f.Tip = own[f.Name]
		case f.Description != "":
		case commonTips[f.Name] != "":
			f.Tip = commonTips[f.Name]
		default:
			f.Tip = schemaDescription(sch, f.Name)
		}
	}
}

// schemaDescription is the description of the property name (a.b: b
// in a) in the $jsonSchema sch, or "".
func schemaDescription(sch bson.D, name string) string {
	ps := sch
	for _, part := range strings.Split(name, ".") {
		props, _ := lookup(ps, "properties").(bson.D)
		if ps, _ = lookup(props, part).(bson.D); ps == nil {
			return ""
		}
	}
	d, _ := lookup(ps, "description").(string)
	return d
}
