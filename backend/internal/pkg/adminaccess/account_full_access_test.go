//go:build unit && !red_old

package adminaccess

import (
	"context"
	"encoding/json"
	"testing"
)

func TestAccountFullAccessContractRequiresAuthenticatedDomain(t *testing.T) {
	base := context.Background()
	p := &Principal{KeyID: "fixture-key", Policy: Policy{Rules: []Rule{{Permissions: []string{AccountFullPermission}, GroupIDs: []int64{7}, AccountTypes: []string{"apikey"}}}}}
	identity := WithPrincipal(base, p)
	domain := WithAccountDomain(identity)
	for _, ctx := range []context.Context{identity, domain, WithAccountFullAccess(identity)} {
		if AccountFullAccessFromContext(ctx) || AccountRestrictedFromContext(ctx) != p {
			t.Fatal("policy or domain alone must not select the standard contract")
		}
	}
	authorized := WithAccountFullAccess(domain)
	if !AccountFullAccessFromContext(authorized) || AccountRestrictedFromContext(authorized) != nil {
		t.Fatal("authenticated account domain must select the standard contract")
	}
	if RestrictedFromContext(authorized) != p || FromContext(authorized) != p {
		t.Fatal("global restriction and principal must remain intact")
	}
	if AccountFullAccessFromContext(WithAccountFullAccess(WithAccountDomain(base))) {
		t.Fatal("requests without a scoped key principal must not gain the new mode")
	}
	p.Policy.FullAccess = true
	if AccountFullAccessFromContext(authorized) || AccountRestrictedFromContext(authorized) != nil {
		t.Fatal("site-wide full access must keep its original contract")
	}
}

func TestAccountFullAccessPolicyDefaultKeepsLegacyJSON(t *testing.T) {
	var p Policy
	legacy := `{"rules":[],"global_permissions":[]}`
	if err := json.Unmarshal([]byte(legacy), &p); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(p)
	if err != nil || string(raw) != legacy {
		t.Fatalf("legacy policy serialization changed: %s, %v", raw, err)
	}
	p.Rules = []Rule{{Permissions: []string{AccountFullPermission}, GroupIDs: []int64{7}, AccountTypes: []string{"apikey"}}}
	raw, err = json.Marshal(p)
	if err != nil || string(raw) == legacy {
		t.Fatal("new policy must have a distinct idempotency digest")
	}
}
