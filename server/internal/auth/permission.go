// Package auth holds the access rights model: permissions, the menu points
// they apply to (menu.go), and the checks.
//
// A permission, as stored in base.role permissions, is
//
//	"*"                   everything
//	<resource>:<right>    one right on a resource
//
// where <resource> is a menu point ("base.user"), all menu points of an area
// ("base.*", also those of the area whose names start otherwise, such as
// mas.location in topology.*) or all menu points ("*"), and <right> is
//
//	read        see the list and the details
//	history     see the change history
//	write       create, change and deactivate
//	delete      remove for good (the history keeps the last state)
//	comment     add comments and documents to records (deleting them, also
//	            one's own, needs write)
//	views       share saved views and filters of the list with all users,
//	            and set the default ones for everyone (saving one's own
//	            views and filters needs only read)
//	<right>.<detail>   a detailed part of a right, e.g. write.password
//	*           every right
//
// Rules:
//   - A right includes its detailed rights: write grants write.password.
//   - Any right on a menu point includes read on it: nobody can work with
//     what they cannot see.
//
// The resource of an individual collection is its name, e.g. "ind.Pallet:write".
//
// Examples: "base.user:write.password" (only set passwords), "base.*:read"
// (read all of Base), "*:history" (every history), "*" (the ADMIN role).
package auth

import (
	"regexp"
	"strings"
)

// The standard rights of every menu point.
const (
	Read    = "read"
	History = "history"
	Write   = "write"
	Delete  = "delete"
	Views   = "views"
	Comment = "comment"
)

// PermissionPattern is the format of one permission. The schema of
// base.role (server/schema/collections/base.role.json) uses the same pattern;
// a test keeps them equal.
const PermissionPattern = `^(\*|(\*|[a-z][a-zA-Z0-9]{0,39}\.(\*|[a-zA-Z][a-zA-Z0-9_-]{0,39})):(\*|[a-z][a-zA-Z0-9]{0,39}(\.[a-z][a-zA-Z0-9]{0,39}){0,3}))$`

// MaxPermissionLength is the longest permission, in bytes.
const MaxPermissionLength = 100

var permissionRE = regexp.MustCompile(PermissionPattern)

// ValidPermission reports whether p has the permission format.
func ValidPermission(p string) bool {
	return len(p) <= MaxPermissionLength && permissionRE.MatchString(p)
}

// grant is a parsed permission.
type grant struct {
	resource string // "*", "base.*" or "base.user"
	right    string // "*", "read", "write.password", ...
}

// Permissions is what a principal may do: the parsed permissions of its role.
type Permissions struct {
	grants []grant
}

// NewPermissions parses permissions; invalid ones are skipped (the schema
// keeps them out of the database).
func NewPermissions(perms []string) Permissions {
	var p Permissions
	for _, s := range perms {
		if !ValidPermission(s) {
			continue
		}
		if s == "*" {
			p.grants = append(p.grants, grant{"*", "*"})
			continue
		}
		res, right, _ := strings.Cut(s, ":")
		p.grants = append(p.grants, grant{res, right})
	}
	return p
}

// Allows reports whether the permissions grant right on resource (a menu
// point such as "base.user"). Any right on the resource includes read. A
// menu point that everyone may read (Item.Everyone) grants read, and nothing
// else, whatever the permissions.
func (p Permissions) Allows(resource, right string) bool {
	if everyone[resource] {
		return right == Read
	}
	for _, g := range p.grants {
		if !g.coversResource(resource) {
			continue
		}
		if right == Read || g.coversRight(right) {
			return true
		}
	}
	return false
}

func (g grant) coversResource(resource string) bool {
	if g.resource == "*" || g.resource == resource {
		return true
	}
	area, ok := strings.CutSuffix(g.resource, ".*")
	if !ok {
		return false
	}
	// A menu point belongs to its area, whatever its name (the lists of
	// Topology are base.* and mas.* collections); others, e.g. individual
	// collections, by the name.
	if a, inMenu := menuArea[resource]; inMenu {
		return a == area
	}
	return strings.HasPrefix(resource, area+".")
}

func (g grant) coversRight(right string) bool {
	return g.right == "*" || g.right == right || strings.HasPrefix(right, g.right+".")
}
