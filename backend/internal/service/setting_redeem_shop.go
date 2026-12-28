package service

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
)

// One settings entry keeps the selected shop and its original rate together.
const SettingKeyRedeemShops = "redeem_shops"

type RedeemShop struct {
	URL     string  `json:"url"`
	FeeRate float64 `json:"fee_rate"`
}

type RedeemShops struct {
	Active int        `json:"active"` // 1 or 2; zero only for a site not configured yet
	First  RedeemShop `json:"first"`
	Second RedeemShop `json:"second"`
}

func (shops *RedeemShops) Normalize() error {
	for _, shop := range []*RedeemShop{&shops.First, &shops.Second} {
		shop.URL = strings.TrimSpace(shop.URL)
		if shop.FeeRate < 0 || shop.FeeRate >= 100 {
			return fmt.Errorf("shop fee must be between 0 (inclusive) and 100 (exclusive)")
		}
		if shop.URL == "" {
			continue
		}
		u, err := url.Parse(shop.URL)
		if err != nil || u.Hostname() == "" || u.User != nil || (u.Scheme != "https" && u.Scheme != "http") || strings.Contains(shop.URL, "\\") {
			return fmt.Errorf("use a public HTTP(S) shop URL without credentials")
		}
	}
	if shops.First.URL == "" && shops.Second.URL == "" {
		shops.Active = 0
		return nil
	}
	if shops.Active == 0 && shops.First.URL != "" {
		shops.Active = 1
	}
	if shops.ActiveURL() == "" {
		return fmt.Errorf("select a configured shop")
	}
	return nil
}

func (shops RedeemShops) ActiveURL() string {
	switch shops.Active {
	case 1:
		return shops.First.URL
	case 2:
		return shops.Second.URL
	}
	return ""
}

func parseRedeemShops(raw string) RedeemShops {
	var shops RedeemShops
	if raw == "" || json.Unmarshal([]byte(raw), &shops) != nil || shops.Normalize() != nil {
		return RedeemShops{}
	}
	return shops
}
