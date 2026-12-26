package service

import (
	"encoding/json"
	"testing"
)

func TestSiteBrandRoundTripAndClear(t *testing.T) {
	original := &SiteBrand{Kind: "wechat", QRURL: " /assets/wechat.png ", GroupFileURL: "/old.png", Welcome: " hello "}
	b, err := NormalizeSiteBrand(original)
	if err != nil || b == nil || b.QRURL != "/assets/wechat.png" || b.Welcome != "hello" || b.GroupFileURL != "" {
		t.Fatalf("wrong normalized contact: %+v, %v", b, err)
	}
	encoded, err := json.Marshal(b)
	if err != nil {
		t.Fatal(err)
	}
	if got := parseSiteBrand(string(encoded)); got == nil || *got != *b {
		t.Fatalf("lost site brand: %+v", got)
	}
	for _, raw := range []string{"", "null", "{}", "{\"kind\":\"other\"}", "bad", `{"kind":"qq_group","account":" ","help":"old"}`, `{"kind":"wechat","link":"javascript:alert(1)"}`} {
		if got := parseSiteBrand(raw); got != nil {
			t.Fatalf("unexpected public brand: %+v", got)
		}
	}
	solo := parseSiteBrand(`{"kind":"qq_group","reward":"old","signup":"new"}`)
	if solo == nil || *solo != (SiteBrand{Signup: "new"}) {
		t.Fatalf("unexpected signup: %+v", solo)
	}
}

func TestSiteBrandInvalidLinksRejected(t *testing.T) {
	for _, raw := range []string{"//example.org/qr", "javascript:alert(1)", "https://", "data:text/html,abc"} {
		if _, err := NormalizeSiteBrand(&SiteBrand{Kind: "qq", Link: raw}); err == nil {
			t.Fatalf("accepted unsafe link: %s", raw)
		}
	}
}
