//go:build unit

package adminaccess

import "testing"

func TestGroupDeletionRequiresFullManagement(t *testing.T) {
	restricted := Policy{GlobalPermissions: []string{"groups.read"}, Rules: []Rule{{Permissions: []string{"groups.list.read", "groups.models.read"}, GroupIDs: []int64{1}}}}
	for _, route := range []struct{ method, path string }{{"GET", "/api/v1/admin/groups/:id/deletion-preview"}, {"DELETE", "/api/v1/admin/groups/:id"}} {
		if RouteAllowed(restricted, route.method, route.path) {
			t.Fatalf("restricted policy allowed %s %s", route.method, route.path)
		}
		if !RouteAllowed(Policy{FullAccess: true}, route.method, route.path) {
			t.Fatalf("full management denied %s %s", route.method, route.path)
		}
	}
}
