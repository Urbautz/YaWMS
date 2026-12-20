package auth

// The main menu: areas, each with its menu points. Every menu point is a
// resource for permissions (permission.go): "base.user:write" etc.
//
// Menu points have the standard rights read, history and write, plus
// detailed rights where part of a right needs to be granted on its own.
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
	ID    string `json:"id"` // resource name, "<area>.<name>", e.g. "base.user"
	Title string `json:"title"`
	Icon  string `json:"icon"` // Material Icons name
	// Details are the item's detailed rights, beyond read, history and write.
	Details []Right `json:"-"`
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
		{ID: "base.config", Title: "System configuration", Icon: "tune"},
	}},
	{ID: "topology", Title: "Topology", Icon: "account_tree"},
	{ID: "yard", Title: "Yard", Icon: "local_shipping"},
	{ID: "inbound", Title: "Inbound", Icon: "move_to_inbox"},
	{ID: "inventory", Title: "Inventory", Icon: "inventory_2"},
	{ID: "outbound", Title: "Outbound", Icon: "outbox"},
	{ID: "workflow", Title: "Workflow", Icon: "schema"},
}

// Rights returns all rights of the menu point: the standard ones, then its
// detailed ones.
func (it Item) Rights() []Right {
	return append(append([]Right(nil), StandardRights...), it.Details...)
}

// ItemByID returns the menu point with the given id.
func ItemByID(id string) (Item, bool) {
	for _, a := range Menu {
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
// Areas without visible menu points are left out, except planned ones.
func MenuFor(p Permissions) []UserArea {
	out := []UserArea{}
	for _, a := range Menu {
		ua := UserArea{ID: a.ID, Title: a.Title, Icon: a.Icon, Items: []UserItem{}, Planned: len(a.Items) == 0}
		for _, it := range a.Items {
			if !p.Allows(it.ID, Read) {
				continue
			}
			ui := UserItem{Item: it, Rights: []Right{}}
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
