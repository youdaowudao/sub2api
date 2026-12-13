package adminaccess

import "testing"

func TestScopedConfigPermissionsAreIndependent(t *testing.T) {
	p := Policy{Rules: []Rule{{Permissions: []string{"groups.pricing.read", "groups.pricing.write", "groups.status.write", "accounts.config.read", "accounts.model_config.write", "accounts.videos.write", "groups.list.read", "groups.models.read", "groups.models.write", "accounts.models.write", "accounts.status", "accounts.rate.write"}, GroupIDs: []int64{7}, AccountTypes: []string{"apikey"}, Platforms: []string{"openai"}}}, GlobalPermissions: []string{"models.pricing.defaults.read"}}
	if err := ValidatePolicy(p); err != nil {
		t.Fatal(err)
	}
	for _, target := range [][2]string{{"GET", "/groups/:id"}, {"PATCH", "/groups/:id"}, {"GET", "/accounts"}, {"GET", "/accounts/:id"}, {"PUT", "/accounts/:id"}, {"GET", "/channels/model-pricing"}} {
		if !RouteAllowed(p, target[0], "/api/v1/admin"+target[1]) {
			t.Errorf("expected allowed %v", target)
		}
		if RouteAllowed(Policy{}, target[0], "/api/v1/admin"+target[1]) {
			t.Error("old policy gained access")
		}
	}
	for _, target := range [][2]string{{"GET", "/accounts/:id/models"}, {"GET", "/accounts/data"}, {"GET", "/usage"}, {"GET", "/payment/orders"}, {"GET", "/channels"}, {"PUT", "/channels/:id"}, {"PATCH", "/settings/admin-api-keys/:id/status"}} {
		if RouteAllowed(p, target[0], "/api/v1/admin"+target[1]) {
			t.Errorf("unexpected access %v", target)
		}
	}
	newOnly := Policy{Rules: []Rule{{Permissions: []string{"accounts.config.read", "accounts.model_config.write", "accounts.videos.write"}, AllGroups: true, AccountTypes: []string{"apikey"}}}}
	if RouteAllowed(newOnly, "POST", "/api/v1/admin/accounts") || RouteAllowed(newOnly, "POST", "/api/v1/admin/accounts/bulk-update") {
		t.Fatal("new permissions cannot create or batch update accounts")
	}
	if p.AllowsGroupConfig("groups.pricing.write", 8, "openai") || p.AllowsGroupConfig("groups.pricing.write", 7, "grok") {
		t.Fatal("group scope expanded")
	}
}
func TestDecodeStrictJSON(t *testing.T) {
	var out struct {
		Enabled bool              `json:"enabled"`
		Mapping map[string]string `json:"mapping"`
	}
	for _, bad := range []string{`{"enabled":true,"enabled":false}`, `{"Enabled":true}`, `{"enabled":null}`, `{"mapping":{"a":null}}`, `{"mapping":{"a":"b","a":"c"}}`, `{"unknown":1}`, `{}{}`} {
		if DecodeStrictJSON([]byte(bad), &out) == nil {
			t.Errorf("accepted invalid configuration %s", bad)
		}
	}
	if err := DecodeStrictJSON([]byte(`{"enabled":false,"mapping":{"a":"b"}}`), &out); err != nil {
		t.Fatal(err)
	}
}

func TestEachConfigPermissionDoesNotImplyOtherGrants(t *testing.T) {
	tests := []struct {
		id, method, path string
		global           bool
	}{
		{"groups.pricing.read", "GET", "/groups/:id", false},
		{"groups.pricing.write", "PATCH", "/groups/:id", false},
		{"groups.status.write", "PATCH", "/groups/:id", false},
		{"accounts.config.read", "GET", "/accounts/:id", false},
		{"accounts.model_config.write", "PUT", "/accounts/:id", false},
		{"accounts.videos.write", "PUT", "/accounts/:id", false},
		{"models.pricing.defaults.read", "GET", "/channels/model-pricing", true},
		{"accounts.video_cost.preview", "POST", "/accounts/video-pricing-preview", false},
		{"video_tasks.read", "GET", "/video-tasks", false},
		{"video_tasks.charge_check", "POST", "/video-tasks/:task_id/check-upstream-charge", false},
	}
	for _, test := range tests {
		p := Policy{}
		if test.global {
			p.GlobalPermissions = []string{test.id}
		} else {
			p.Rules = []Rule{{Permissions: []string{test.id}, GroupIDs: []int64{7}, AccountTypes: []string{"apikey"}, Platforms: []string{"openai"}}}
		}
		if !RouteAllowed(p, test.method, "/api/v1/admin"+test.path) {
			t.Errorf("%s missing route", test.id)
		}
		for _, other := range tests {
			if other.id == test.id {
				continue
			}
			if other.method != test.method || other.path != test.path {
				if RouteAllowed(p, other.method, "/api/v1/admin"+other.path) {
					t.Errorf("%s implies route of %s", test.id, other.id)
				}
			}
			if p.AllowsAccount(other.id, Account{GroupIDs: []int64{7}, Type: "apikey", Platform: "openai"}) || p.AllowsGroupConfig(other.id, 7, "openai") {
				t.Errorf("%s implies %s", test.id, other.id)
			}
		}
	}
}

func TestVideoNotesStayInRule(t *testing.T) {
	p := Policy{Rules: []Rule{
		{Permissions: []string{VideoNotesPermission}, GroupIDs: []int64{8}, Platforms: []string{"openai"}, VideoNoteModels: []string{"a"}},
		{Permissions: []string{VideoNotesPermission}, GroupIDs: []int64{9}, VideoNoteModels: []string{"b"}},
		{Permissions: []string{"groups.pricing.write"}, GroupIDs: []int64{8}, VideoNoteModels: []string{"c"}},
	}}
	if err := ValidatePolicy(p); err != nil {
		t.Fatal(err)
	}
	allowed := p.VideoNoteModels(8, "openai")
	if len(allowed) != 1 || !allowed["a"] || len(p.VideoNoteModels(8, "grok")) != 0 {
		t.Fatal("cross-rule authorization")
	}
	p.Rules = p.Rules[:1]
	for _, method := range []string{"GET", "PATCH"} {
		if !RouteAllowed(p, method, "/api/v1/admin/groups/:id") {
			t.Fatal(method)
		}
	}
	if RouteAllowed(p, "PUT", "/api/v1/admin/groups/:id") || RouteAllowed(p, "GET", "/api/v1/admin/video-success") || p.AllowsGroupConfig("groups.pricing.write", 8, "openai") {
		t.Fatal("unexpected privilege")
	}
	p.Rules[0].VideoNoteModels = nil
	if len(p.VideoNoteModels(8, "openai")) != 0 {
		t.Fatal("empty model scope")
	}
	p.Rules[0].VideoNoteModels = []string{"*"}
	if ValidatePolicy(p) == nil {
		t.Fatal("invalid wildcard")
	}
}
