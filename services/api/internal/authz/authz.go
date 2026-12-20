// Package authz implements the platform's RBAC-ready permission matrix.
package authz

// Permission names.
const (
	PermRead    = "read"    // view resources
	PermDeploy  = "deploy"  // trigger deployments, rollbacks, cron runs
	PermOperate = "operate" // start/stop/restart workloads, nodes, terminal, files
	PermManage  = "manage"  // create/update/delete resources
	PermAdmin   = "admin"   // platform settings, integrations, administrators
)

var allPerms = []string{PermRead, PermDeploy, PermOperate, PermManage, PermAdmin}

// RolePermissions maps administrator roles to permissions.
var RolePermissions = map[string]map[string]bool{
	"owner":    set(allPerms...),
	"admin":    set(allPerms...),
	"operator": set(PermRead, PermDeploy, PermOperate, PermManage),
	"viewer":   set(PermRead),
}

// TokenScopePermissions maps API token scopes to permissions.
var TokenScopePermissions = map[string]map[string]bool{
	"read":   set(PermRead),
	"deploy": set(PermRead, PermDeploy, PermOperate),
	"admin":  set(allPerms...),
}

func set(items ...string) map[string]bool {
	m := make(map[string]bool, len(items))
	for _, i := range items {
		m[i] = true
	}
	return m
}

// RoleCan reports whether a role grants a permission.
func RoleCan(role, perm string) bool {
	perms, ok := RolePermissions[role]
	if !ok {
		return false
	}
	return perms[perm]
}

// ScopesCan reports whether token scopes grant a permission.
func ScopesCan(scopes []string, perm string) bool {
	for _, sc := range scopes {
		if perms, ok := TokenScopePermissions[sc]; ok && perms[perm] {
			return true
		}
	}
	return false
}

// ValidRole reports whether a role name is known.
func ValidRole(role string) bool {
	_, ok := RolePermissions[role]
	return ok
}

// ValidScope reports whether a token scope name is known.
func ValidScope(scope string) bool {
	_, ok := TokenScopePermissions[scope]
	return ok
}
