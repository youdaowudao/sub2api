//go:build unit && red_old

package service

import "context"

// The main baseline predates sites. Provide only the input and the repository
// context reader so the same test can observe the old singleflight callback.
type PartnerHost struct{ ID int64 }

type partnerHostKey struct{}

func WithPartnerHost(ctx context.Context, site *PartnerHost) context.Context {
	return context.WithValue(ctx, partnerHostKey{}, site)
}

func PartnerFromContext(ctx context.Context) *PartnerHost {
	site, _ := ctx.Value(partnerHostKey{}).(*PartnerHost)
	return site
}

func PartnerSiteID(ctx context.Context) int64 {
	if site := PartnerFromContext(ctx); site != nil {
		return site.ID
	}
	return 0
}
