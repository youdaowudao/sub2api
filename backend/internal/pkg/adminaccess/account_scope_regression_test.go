//go:build unit

package adminaccess

import (
	"context"
	"testing"
)

func TestAccountFullAccessPolicyIsRuleScoped(t *testing.T) {
	p := Policy{Rules: []Rule{{Permissions: []string{"accounts.full"}, GroupIDs: []int64{1}, AccountTypes: []string{"apikey"}, Platforms: []string{"openai"}}}}
	if err := ValidatePolicy(p); err != nil {
		t.Fatalf("valid rule grant: %v", err)
	}
	if !p.AllowsAccount("accounts.full", Account{GroupIDs: []int64{1, 2}, Type: "apikey", Platform: "openai"}) {
		t.Fatal("shared account should be in scope")
	}
	for _, a := range []Account{{GroupIDs: []int64{2}, Type: "apikey", Platform: "openai"}, {Type: "apikey", Platform: "openai"}, {GroupIDs: []int64{1}, Type: "oauth", Platform: "openai"}} {
		if p.AllowsAccount("accounts.full", a) {
			t.Fatal("account outside rule scope")
		}
	}
	if RouteAllowed(p, "GET", "/api/v1/admin/video-tasks") {
		t.Fatal("account grant cannot authorize independent domains")
	}
}

func TestObsoleteGlobalAccountGrantHasNoStandardAuthority(t *testing.T) {
	p := &Principal{Policy: Policy{AccountFullAccess: true}}
	ctx := WithAccountFullAccess(WithAccountDomain(WithPrincipal(context.Background(), p)))
	if AccountFullAccessFromContext(ctx) {
		t.Fatal("obsolete global grant must not select the standard contract")
	}
}
