package service

import (
	"encoding/json"
	"errors"
	"net/url"
	"strings"
)

// SiteBrand contains only information explicitly published by this site.
type SiteBrand struct {
	Kind         string `json:"kind,omitempty"`
	Label        string `json:"label,omitempty"`
	Account      string `json:"account,omitempty"`
	Link         string `json:"link,omitempty"`
	QRURL        string `json:"qr_url,omitempty"`
	GroupFileURL string `json:"group_file_url,omitempty"`
	Welcome      string `json:"welcome,omitempty"`
	Help         string `json:"help,omitempty"`
	Reward       string `json:"reward,omitempty"`
	Signup       string `json:"signup,omitempty"`
}

func validBrandURL(raw string, image bool) bool {
	if raw == "" {
		return true
	}
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || strings.Contains(raw, "\\") {
		return false
	}
	if image && strings.HasPrefix(raw, "/") && !strings.HasPrefix(raw, "//") {
		return true
	}
	return (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != ""
}

// NormalizeSiteBrand also drops contact-dependent promotions when the contact is cleared.
func NormalizeSiteBrand(input *SiteBrand) (*SiteBrand, error) {
	if input == nil {
		return nil, nil
	}
	b := *input
	b.Signup = strings.TrimSpace(b.Signup)
	b.Kind = strings.TrimSpace(b.Kind)
	b.Label = strings.TrimSpace(b.Label)
	b.Account = strings.TrimSpace(b.Account)
	b.Link = strings.TrimSpace(b.Link)
	b.QRURL = strings.TrimSpace(b.QRURL)
	b.GroupFileURL = strings.TrimSpace(b.GroupFileURL)
	b.Welcome = strings.TrimSpace(b.Welcome)
	b.Help = strings.TrimSpace(b.Help)
	b.Reward = strings.TrimSpace(b.Reward)
	if b.Kind == "" || (b.Account == "" && b.Link == "" && b.QRURL == "") {
		if b.Signup == "" {
			return nil, nil
		}
		return &SiteBrand{Signup: b.Signup}, nil
	}
	switch b.Kind {
	case "qq_group", "qq", "wechat":
	case "other":
		if b.Label == "" {
			return nil, errors.New("site_brand.label is required for a custom contact")
		}
	default:
		return nil, errors.New("invalid site_brand.kind")
	}
	if b.Kind != "qq_group" {
		b.GroupFileURL = ""
	}
	if !validBrandURL(b.Link, false) || !validBrandURL(b.QRURL, true) || !validBrandURL(b.GroupFileURL, true) {
		return nil, errors.New("invalid site_brand URL")
	}
	return &b, nil
}

func parseSiteBrand(value string) *SiteBrand {
	if value == "" {
		return nil
	}
	var b SiteBrand
	if json.Unmarshal([]byte(value), &b) != nil {
		return nil
	}
	brand, _ := NormalizeSiteBrand(&b)
	return brand
}
