//go:build !red_old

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

func TestSiteBrandUploadAndRemove(t *testing.T) {
	const image = "data:image/png;base64,iVBORw0KGgo="
	for _, kind := range []string{"qq_group", "wechat", "other"} {
		brand, err := NormalizeSiteBrand(&SiteBrand{Kind: kind, QRURL: image, GuideURL: " https://guide.example/ "})
		if err != nil || brand == nil || brand.QRURL != image {
			t.Fatalf("%s QR missing: %v", kind, err)
		}
		brand.QRURL = ""
		cleared, err := NormalizeSiteBrand(brand)
		if err != nil || cleared == nil || *cleared != (SiteBrand{GuideURL: "https://guide.example/"}) {
			t.Fatalf("clearing contact did not preserve guide: %v", err)
		}
	}
	for _, raw := range []string{"data:image/png;base64,AAAA", "data:image/svg+xml;base64,AAAA", "data:text/html;base64,AAAA"} {
		if _, err := NormalizeSiteBrand(&SiteBrand{Kind: "wechat", QRURL: raw}); err == nil {
			t.Fatal("accepted non-image QR")
		}
	}
}
