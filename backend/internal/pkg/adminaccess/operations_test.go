package adminaccess

import "testing"

func TestGroupFullOperations(t *testing.T) {
	r := Rule{Permissions: []string{"groups.full"}, GroupIDs: []int64{8}}
	p := Policy{Rules: []Rule{r}}
	if err := ValidatePolicy(p); err != nil {
		t.Fatal(err)
	}
	if !p.AllowsGroupConfig("groups.models.write", 8, "new") || p.AllowsGroupConfig("groups.models.write", 9, "new") || !p.AllowsAccount("accounts.update", Account{Type: "future", GroupIDs: []int64{8}}) || p.AllowsAccount("accounts.update", Account{GroupIDs: []int64{9}}) || p.AllowsAccount("accounts.update", Account{}) {
		t.Fatal("wrong group coverage")
	}
	if RouteAllowed(p, "GET", "/api/v1/admin/users") || RouteAllowed(p, "GET", "/api/v1/admin/settings/admin-api-keys") {
		t.Fatal("global access")
	}
	shared := Account{Type: "apikey", GroupIDs: []int64{8, 9}}
	if !p.AllowsAccount("accounts.groups", shared) || p.AllowsAccount("accounts.delete", shared) || p.AllowsAccount("accounts.status", shared) || p.AllowsAccount("accounts.full", shared) {
		t.Fatal("public fields of shared account")
	}
	for _, mutate := range []func(*Rule){func(r *Rule) { r.AllGroups = true }, func(r *Rule) { r.GroupIDs = nil }, func(r *Rule) { r.IncludeUngrouped = true }, func(r *Rule) { r.AccountTypes = []string{"apikey"} }, func(r *Rule) { r.VideoNoteModels = []string{"old"} }} {
		bad := r
		mutate(&bad)
		if ValidatePolicy(Policy{Rules: []Rule{bad}}) == nil {
			t.Fatal(bad)
		}
	}
}
func TestVideoFullIndependent(t *testing.T) {
	p := Policy{GlobalPermissions: []string{"video.full"}}
	if err := ValidatePolicy(p); err != nil {
		t.Fatal(err)
	}
	if !p.CanAccessVideoGroup(9, "openai") || p.AllowsGroupConfig("groups.pricing.write", 9, "openai") || RouteAllowed(p, "GET", "/api/v1/admin/accounts") {
		t.Fatal("incorrect video scope")
	}
}
