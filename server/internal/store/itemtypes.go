package store

import "go.mongodb.org/mongo-driver/v2/bson"

// The item types created at the first start (Bootstrap): a starting tree
// for the structure of the items. A type that is not assignable only groups
// the types below it.

// itemTypeSeed is a seeded item type and the types below it.
type itemTypeSeed struct {
	code, description string
	below             []itemTypeSeed
	storeInSelectors  bson.A // Store-In selectors
}

// itemGroup is a type that only groups; itemLeaf a type that items can be given.
func itemGroup(code, description string, below ...itemTypeSeed) itemTypeSeed {
	return itemTypeSeed{code: code, description: description, below: below}
}

func itemLeaf(code, description string) itemTypeSeed {
	return itemTypeSeed{code: code, description: description}
}

// storeIn returns t with the Store-In selectors codes.
func (t itemTypeSeed) storeIn(codes ...string) itemTypeSeed {
	for _, c := range codes {
		t.storeInSelectors = append(t.storeInSelectors, c)
	}
	return t
}

// seedItemTypeTree is the tree of the seeded item types.
var seedItemTypeTree = []itemTypeSeed{
	itemGroup("HU_TYPES", "HU types",
		itemLeaf("PALLET", "Pallets"),
		itemLeaf("LOAD_CARRIER", "Load carriers (boxes, crates)"),
	),
	itemGroup("GOODS", "Goods",
		itemGroup("FOOD", "Food",
			itemGroup("BEVERAGES", "Beverages",
				itemLeaf("BEV_NONALCOHOLIC", "Non-alcoholic beverages"),
				itemLeaf("BEV_ALCOHOLIC", "Alcoholic beverages"),
			),
			itemLeaf("PROCESSED_FOOD", "Processed food (canned, dried, packaged)"),
			itemLeaf("FRESH_PRODUCE", "Fruit and vegetables").storeIn(CooledSelector),
			itemLeaf("DAIRY", "Dairy and eggs").storeIn(CooledSelector),
			itemLeaf("MEAT_FISH", "Meat, poultry and fish").storeIn(CooledSelector),
			itemLeaf("BAKERY", "Bread and bakery"),
			itemLeaf("FROZEN_FOOD", "Frozen food").storeIn(FrozenSelector),
			itemLeaf("CONFECTIONERY", "Confectionery and snacks"),
		),
		itemGroup("CLOTHING", "Clothing",
			itemLeaf("CLOTHING_WOMEN", "Women's clothing"),
			itemLeaf("CLOTHING_MEN", "Men's clothing"),
			itemLeaf("CLOTHING_CHILDREN", "Children's clothing"),
			itemLeaf("WORKWEAR", "Workwear and protective clothing"),
			itemLeaf("FOOTWEAR", "Footwear"),
			itemLeaf("FASHION_ACCESSORIES", "Bags, belts and accessories"),
		),
		itemGroup("ELECTRONICS", "Electronics",
			itemLeaf("CONSUMER_ELECTRONICS", "Consumer electronics (TV, audio)").storeIn(HighValueSelector),
			itemLeaf("COMPUTERS", "Computers and accessories").storeIn(HighValueSelector),
			itemLeaf("MOBILE_DEVICES", "Mobile phones and tablets").storeIn(HighValueSelector),
			itemLeaf("LARGE_APPLIANCES", "Large household appliances"),
			itemLeaf("SMALL_APPLIANCES", "Small household appliances"),
			itemLeaf("BATTERIES", "Batteries"),
		),
		itemGroup("HARDGOODS", "Hard goods",
			itemLeaf("SPORTING", "Sporting goods"),
			itemLeaf("BOOKS", "Books and media"),
			itemLeaf("TOYS", "Toys and games"),
			itemLeaf("FURNITURE", "Furniture"),
			itemLeaf("HOME_GARDEN", "Home and garden"),
			itemLeaf("TOOLS_DIY", "Tools and DIY"),
			itemLeaf("OFFICE_SUPPLIES", "Office and stationery"),
		),
		itemLeaf("GLASSWARE", "Glassware and ceramics"),
		itemGroup("HEALTHCARE", "Healthcare",
			itemLeaf("PHARMA", "Pharmaceuticals").storeIn(HighValueSelector),
			itemLeaf("MEDICAL_DEVICES", "Medical devices"),
			itemLeaf("PERSONAL_CARE", "Personal care and cosmetics"),
		),
		itemGroup("CHEMICALS", "Chemicals",
			itemLeaf("CLEANING_AGENTS", "Cleaning agents"),
			itemLeaf("PAINTS", "Paints and coatings"),
			itemLeaf("INDUSTRIAL_CHEMICALS", "Industrial chemicals"),
		),
		itemGroup("PRODUCTION", "Production components",
			itemLeaf("RAW_MATERIALS", "Raw materials"),
			itemLeaf("SEMI_FINISHED", "Semi-finished goods"),
			itemLeaf("PURCHASED_PARTS", "Purchased parts"),
			itemLeaf("SMALL_PARTS", "Small parts and fasteners"),
			itemLeaf("SPARE_PARTS", "Spare parts"),
		),
		itemLeaf("AUTOMOTIVE", "Automotive parts"),
		itemLeaf("PET_SUPPLIES", "Pet supplies"),
	),
	itemGroup("SUPPLIES", "Operating supplies",
		itemLeaf("PACKAGING", "Packaging material"),
		itemLeaf("CONSUMABLES", "Consumables (labels, tape, film)"),
	),
	// For items whose type is not known yet.
	itemLeaf("UNKNOWN", "Unknown"),
}

// seedItemTypes returns the seeded item types, each after its parent.
func seedItemTypes() []seededItemType {
	var out []seededItemType
	var walk func(parent string, ts []itemTypeSeed)
	walk = func(parent string, ts []itemTypeSeed) {
		for _, t := range ts {
			out = append(out, seededItemType{code: t.code, description: t.description, parent: parent, assignable: len(t.below) == 0, storeIn: t.storeInSelectors})
			walk(t.code, t.below)
		}
	}
	walk("", seedItemTypeTree)
	return out
}

// seededItemType is one seeded item type, as it is stored.
type seededItemType struct {
	code, description, parent string
	assignable                bool
	storeIn                   bson.A
}

// SeedItemType is an item type of the starting tree, for test tooling that
// creates the tree through the lists (cmd/yawmstest).
type SeedItemType struct {
	Code, Description, Parent string
	Assignable                bool
	StoreInSelector           []string
}

// SeedItemTypeList returns the item types of the starting tree, each after
// its parent.
func SeedItemTypeList() []SeedItemType {
	var out []SeedItemType
	for _, t := range seedItemTypes() {
		st := SeedItemType{Code: t.code, Description: t.description, Parent: t.parent, Assignable: t.assignable}
		for _, c := range t.storeIn {
			st.StoreInSelector = append(st.StoreInSelector, c.(string))
		}
		out = append(out, st)
	}
	return out
}
