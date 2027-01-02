package store

import (
	"testing"

	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestCurrentNames(t *testing.T) {
	for in, want := range map[string]string{
		"mas.location": CollLocation, "mas.locationgroup": CollLocationGroup, "base.locationdefinition": CollLocationDefinition,
		"base.locationranking": CollLocationRanking, "base.view": CollView, "base.device": "base.device", "ind.Repair": "ind.Repair",
	} {
		if got := CurrentList(in); got != want {
			t.Errorf("CurrentList(%s) = %s, want %s", in, got, want)
		}
	}
	for in, want := range map[string]string{
		"mas.location:read": "top.location:read", "topology.*:write": "top.*:write", "base.*:read": "base.*:read",
		"mas.locationgroup:write.x": "top.locationgroup:write.x", "*": "*", "base.user:read": "base.user:read",
	} {
		if got := currentPermission(in); got != want {
			t.Errorf("currentPermission(%s) = %s, want %s", in, got, want)
		}
	}
	for in, want := range map[string]string{
		"base.locationdefinition.storeInSelector": "top.locationdefinition.storeInSelector",
		"mas.hut.storeInSelector":                 "mas.hut.storeInSelector",
		"mas.locationgroup.x":                     "top.locationgroup.x",
	} {
		if got := currentListField(in); got != want {
			t.Errorf("currentListField(%s) = %s, want %s", in, got, want)
		}
	}
	in := `{"op":"and","items":[{"op":"count","ref":"mas.location:definition","cmp":"eq","value":0},{"field":"code","op":"eq","value":"mas.location:x"}]}`
	want := `{"op":"and","items":[{"op":"count","ref":"top.location:definition","cmp":"eq","value":0},{"field":"code","op":"eq","value":"mas.location:x"}]}`
	if got := currentConditionRefs(in); got != want {
		t.Errorf("currentConditionRefs = %s", got)
	}
}

func TestRenamedSets(t *testing.T) {
	d := bson.D{
		e("list", "mas.location"),
		e("favorites", bson.A{"base.user", "mas.location"}),
		e("scratchpad", bson.A{bson.D{e("list", "mas.locationgroup"), e("id", "1"), e("code", "G1")}, bson.D{e("list", "base.device"), e("id", "2")}}),
	}
	set := renamedAll(renamedValue("list", CurrentList), renamedStrings("favorites", CurrentList), renamedInItems("scratchpad", "list", CurrentList))(d)
	want := bson.D{
		e("list", CollLocation),
		e("favorites", bson.A{"base.user", CollLocation}),
		e("scratchpad", bson.A{bson.D{e("list", CollLocationGroup), e("id", "1"), e("code", "G1")}, bson.D{e("list", "base.device"), e("id", "2")}}),
	}
	if got, exp := bsonString(set), bsonString(want); got != exp {
		t.Errorf("set = %s, want %s", got, exp)
	}
	if set := renamedAll(renamedValue("list", CurrentList), renamedStrings("favorites", CurrentList))(want); len(set) != 0 {
		t.Errorf("nothing to rename, but %v", set)
	}
}

func TestPurgedLocations(t *testing.T) {
	for name, purged := range map[string]bool{
		CollLocationDefinition: false, HistoryOf(CollLocationDefinition): false, CollLocationRanking: false,
		CollLocation: true, HistoryOf(CollLocation): true, CollLocationGroup: true, "base.user": false, "mas.item": true,
	} {
		if PurgedByObjects(name) != purged {
			t.Errorf("PurgedByObjects(%s) = %v", name, !purged)
		}
	}
}

func bsonString(d bson.D) string {
	b, err := bson.MarshalExtJSON(d, false, false)
	if err != nil {
		return err.Error()
	}
	return string(b)
}
