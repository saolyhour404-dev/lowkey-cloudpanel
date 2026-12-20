package authz

import "testing"

func TestRoleMatrix(t *testing.T) {
	if !RoleCan("owner", PermAdmin) || !RoleCan("admin", PermAdmin) {
		t.Fatal("owner and admin must have the admin permission")
	}
	if RoleCan("operator", PermAdmin) {
		t.Fatal("operator must not have the admin permission")
	}
	for _, p := range []string{PermRead, PermDeploy, PermOperate, PermManage} {
		if !RoleCan("operator", p) {
			t.Fatalf("operator should have %q", p)
		}
	}
	if !RoleCan("viewer", PermRead) {
		t.Fatal("viewer must be able to read")
	}
	for _, p := range []string{PermDeploy, PermOperate, PermManage, PermAdmin} {
		if RoleCan("viewer", p) {
			t.Fatalf("viewer must not have %q", p)
		}
	}
	if RoleCan("nonexistent", PermRead) {
		t.Fatal("unknown roles must not grant permissions")
	}
	for _, r := range []string{"owner", "admin", "operator", "viewer"} {
		if !ValidRole(r) {
			t.Fatalf("ValidRole(%q) = false", r)
		}
	}
	if ValidRole("superuser") || ValidRole("") {
		t.Fatal("ValidRole accepted an unknown role")
	}
}

func TestTokenScopes(t *testing.T) {
	// read: read only
	if !ScopesCan([]string{"read"}, PermRead) {
		t.Fatal("read scope must grant read")
	}
	for _, p := range []string{PermDeploy, PermOperate, PermManage, PermAdmin} {
		if ScopesCan([]string{"read"}, p) {
			t.Fatalf("read scope must not grant %q", p)
		}
	}
	// deploy: read, deploy and operate — but not manage or admin
	for _, p := range []string{PermRead, PermDeploy, PermOperate} {
		if !ScopesCan([]string{"deploy"}, p) {
			t.Fatalf("deploy scope should grant %q", p)
		}
	}
	for _, p := range []string{PermManage, PermAdmin} {
		if ScopesCan([]string{"deploy"}, p) {
			t.Fatalf("deploy scope must not grant %q", p)
		}
	}
	// admin: everything
	for _, p := range []string{PermRead, PermDeploy, PermOperate, PermManage, PermAdmin} {
		if !ScopesCan([]string{"admin"}, p) {
			t.Fatalf("admin scope should grant %q", p)
		}
	}
	if ScopesCan([]string{"operate"}, PermOperate) {
		t.Fatal("unknown scope names must never grant permissions")
	}
	if ScopesCan(nil, PermRead) {
		t.Fatal("empty scopes must not grant read")
	}
	for _, s := range []string{"read", "deploy", "admin"} {
		if !ValidScope(s) {
			t.Fatalf("ValidScope(%q) = false", s)
		}
	}
	for _, s := range []string{"", "operate", "manage", "root"} {
		if ValidScope(s) {
			t.Fatalf("ValidScope(%q) = true for an unsupported scope", s)
		}
	}
}
