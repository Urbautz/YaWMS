package auth

import "slices"

// The main menu: areas, each with its menu points. Every menu point is a
// resource for permissions (permission.go): "base.user:write" etc.
//
// Menu points have the standard rights read, history, write, delete, views
// and comment, plus detailed rights where part of a right needs to be granted on
// its own.
// Detailed rights are always below a standard right (write.password is part
// of write), so granting write grants them too.
//
// Titles are English for now; they move to the message
// catalogs with i18n (docs/TECH_STACK.md §5).

// Right is a right a menu point offers.
type Right struct {
	Name  string `json:"name"`  // "read", "write.password"
	Title string `json:"title"` // "Read", "Set passwords"
}

// Item is a menu point.
type Item struct {
	ID    string `json:"id"` // resource name, "<area>.<name>", e.g. "base.user"; in Topology the collection, e.g. "mas.location"
	Title string `json:"title"`
	Icon  string `json:"icon"` // Material Symbols name
	// Details are the item's detailed rights, beyond the standard ones.
	Details []Right `json:"-"`
	// Everyone: every role may read it, and nothing more; it has no rights to
	// grant (e.g. My tasks, which shows each role its own).
	Everyone bool `json:"-"`
}

// Area is a top-level menu entry.
type Area struct {
	ID    string `json:"id"` // e.g. "base"
	Title string `json:"title"`
	Icon  string `json:"icon"`
	Items []Item `json:"items"`
}

// StandardRights are the rights every menu point has.
var StandardRights = []Right{
	{Read, "Read"},
	{History, "Read history"},
	{Write, "Write"},
	{Delete, "Delete"},
	{Views, "Share views and filters"},
	{Comment, "Add comments and documents"},
}

// Menu is the whole main menu. Areas without items are planned; their menu
// points come with their functions.
var Menu = []Area{
	{ID: "base", Title: "Base", Icon: "dataset", Items: []Item{
		{ID: "base.company", Title: "Companies", Icon: "domain"},
		{ID: "base.warehouse", Title: "Warehouses", Icon: "warehouse"},
		{ID: "base.user", Title: "Users", Icon: "group",
			Details: []Right{
				{"write.password", "Set passwords of other users"},
				{"write.access", "Assign roles, warehouses and companies"},
			}},
		{ID: "base.role", Title: "Roles", Icon: "badge",
			Details: []Right{
				{"write.permissions", "Change access rights"},
			}},
		{ID: "base.devicetype", Title: "Device types", Icon: "category"},
		{ID: "base.device", Title: "Devices", Icon: "devices"},
		{ID: "base.strategy", Title: "Strategies", Icon: "strategy"},
		{ID: "base.selector", Title: "Selectors", Icon: "alt_route"},
		{ID: "base.language", Title: "Languages", Icon: "translate"},
		{ID: "base.country", Title: "Countries", Icon: "flag"},
		{ID: "base.rule", Title: "Plausibility rules", Icon: "rule"},
		{ID: "base.workflowdefinition", Title: "Workflows", Icon: "schema"},
		{ID: "base.workflowtrigger", Title: "Workflow triggers", Icon: "bolt"},
		{ID: "base.workflowstep", Title: "Workflow steps", Icon: "format_list_numbered"},
		{ID: "base.numberrange", Title: "Number ranges", Icon: "pin"},
		{ID: "base.collection", Title: "Collections", Icon: "dataset_linked"},
		{ID: "base.config", Title: "System configuration", Icon: "tune"},
	}},
	{ID: "mas", Title: "Masterdata", Icon: "fact_check", Items: []Item{
		{ID: "mas.item", Title: "Items", Icon: "bookmark_stacks"},
		{ID: "mas.hut", Title: "Handling unit types", Icon: "pallet"},
		{ID: "mas.hutstack", Title: "HU type stacking", Icon: "horizontal_split"},
		{ID: "mas.itemhut", Title: "Item HU types", Icon: "package_2"},
		{ID: "mas.itemtype", Title: "Item types", Icon: "lan"},
	}},
	// The locations: their menu points are lists of base.* and mas.*.
	{ID: "topology", Title: "Topology", Icon: "account_tree", Items: []Item{
		{ID: "base.locationdefinition", Title: "Location definitions", Icon: "grid_view"},
		{ID: "base.locationranking", Title: "Location rankings", Icon: "sort"},
		{ID: "mas.locationgroup", Title: "Location groups", Icon: "workspaces"},
		{ID: "mas.location", Title: "Locations", Icon: "shelves"},
	}},
	{ID: "yard", Title: "Yard", Icon: "local_shipping"},
	{ID: "inbound", Title: "Inbound", Icon: "move_to_inbox"},
	{ID: "inventory", Title: "Inventory", Icon: "inventory_2"},
	{ID: "outbound", Title: "Outbound", Icon: "outbox"},
	{ID: "workflow", Title: "Workflow", Icon: "schema", Items: []Item{
		{ID: "workflow.mytask", Title: "My tasks", Icon: "task_alt", Everyone: true},
		{ID: "workflow.run", Title: "Runs", Icon: "play_circle"},
		{ID: "workflow.runstep", Title: "Run steps", Icon: "checklist"},
	}},
	{ID: "sys", Title: "System", Icon: "settings", Items: []Item{
		// Holds what all users of all companies did.
		{ID: "sys.logs", Title: "Logs", Icon: "receipt_long"},
	}},
}

// Rights returns all rights of the menu point: the standard ones, then its
// detailed ones; none for one that everyone may read (Item.Everyone).
func (it Item) Rights() []Right {
	if it.Everyone {
		return nil
	}
	return append(append([]Right(nil), StandardRights...), it.Details...)
}

// menuArea is the area of each menu point of Menu, by its id.
var menuArea = func() map[string]string {
	out := map[string]string{}
	for _, a := range Menu {
		for _, it := range a.Items {
			out[it.ID] = a.ID
		}
	}
	return out
}()

// everyone are the menu points every role may read (Item.Everyone).
var everyone = func() map[string]bool {
	out := map[string]bool{}
	for _, a := range Menu {
		for _, it := range a.Items {
			if it.Everyone {
				out[it.ID] = true
			}
		}
	}
	return out
}()

// ItemByID returns the menu point with the given id, of Menu or of the more areas.
func ItemByID(id string, more ...Area) (Item, bool) {
	for _, a := range slices.Concat(Menu, more) {
		for _, it := range a.Items {
			if it.ID == id {
				return it, true
			}
		}
	}
	return Item{}, false
}

// UserItem is a menu point as a principal sees it: with the rights it holds.
type UserItem struct {
	Item
	Rights []Right `json:"rights"`
}

// UserArea is an area with the menu points a principal may see.
type UserArea struct {
	ID    string     `json:"id"`
	Title string     `json:"title"`
	Icon  string     `json:"icon"`
	Items []UserItem `json:"items"`
	// Planned: the area has no menu points yet.
	Planned bool `json:"planned"`
}

// MenuFor returns the main menu as p sees it: only menu points with read
// access (any right includes read), each with the rights p holds on it.
// Areas without visible menu points are left out, except planned ones. more
// are areas beside those of Menu: the individual collections.
func MenuFor(p Permissions, more ...Area) []UserArea {
	out := []UserArea{}
	for _, a := range slices.Concat(Menu, more) {
		ua := UserArea{ID: a.ID, Title: a.Title, Icon: a.Icon, Items: []UserItem{}, Planned: len(a.Items) == 0}
		for _, it := range a.Items {
			if !p.Allows(it.ID, Read) {
				continue
			}
			ui := UserItem{Item: it, Rights: []Right{}}
			if it.Everyone {
				ui.Rights = append(ui.Rights, StandardRights[0])
			}
			for _, r := range it.Rights() {
				if p.Allows(it.ID, r.Name) {
					ui.Rights = append(ui.Rights, r)
				}
			}
			ua.Items = append(ua.Items, ui)
		}
		if len(ua.Items) > 0 || ua.Planned {
			out = append(out, ua)
		}
	}
	return out
}
