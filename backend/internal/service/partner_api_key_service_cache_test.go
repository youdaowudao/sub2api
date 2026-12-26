//go:build unit && !red_old

package service

import (
	"context"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/require"
)

func TestPartnerKeySiteScope(t *testing.T) {
	main := context.Background()
	a := WithPartnerHost(main, &PartnerHost{ID: 7})
	b := WithPartnerHost(main, &PartnerHost{ID: 9})
	for _, tc := range []struct {
		name         string
		site         int64
		match, other context.Context
	}{
		{"main", 0, main, a}, {"A", 7, a, b}, {"B", 9, b, main},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var reads int
			repo := &authRepoStub{getByKeyForAuth: func(ctx context.Context, key string) (*APIKey, error) {
				reads++
				k := &APIKey{ID: 9, UserID: 42, User: &User{ID: 42}, PartnerSiteID: tc.site}
				if tc.site > 0 {
					g := &Group{ID: 30, Status: StatusActive, PartnerQuote: &PartnerQuote{DefaultVisible: true, SiteID: tc.site, GroupID: 30}}
					k.Group, k.GroupID = g, &g.ID
				}
				return k, nil
			}}
			cfg := &config.Config{APIKeyAuth: config.APIKeyAuthCacheConfig{L1Size: 100, L1TTLSeconds: 60}}
			svc := NewAPIKeyService(repo, nil, nil, nil, nil, &authCacheStub{}, cfg)
			require.NotNil(t, svc.authCacheL1)
			t.Cleanup(svc.authCacheL1.Close)
			const fixture = "partner-test-fixture"
			for _, ctx := range []context.Context{tc.other, tc.match, tc.other, tc.match} {
				key, err := svc.GetByKey(ctx, fixture)
				if ctx == tc.other {
					require.ErrorIs(t, err, ErrAPIKeyNotFound)
					require.Nil(t, key)
				} else {
					require.NoError(t, err)
					require.Equal(t, tc.site, key.PartnerSiteID)
				}
				svc.authCacheL1.Wait()
			}
			// A foreign host cannot supply the site's quote. After that cold
			// miss only the owner's first request needs to load it.
			if tc.site > 0 {
				blocked := WithPartnerHost(main, &PartnerHost{ID: tc.site, GroupOffers: map[int64]bool{30: false}})
				_, err := svc.GetByKey(blocked, fixture)
				require.ErrorIs(t, err, ErrAPIKeyNotFound)
				restored, err := svc.GetByKey(tc.match, fixture)
				require.NoError(t, err)
				require.Equal(t, tc.site, restored.PartnerSiteID)
			}
			wantReads := 1
			if tc.site != 0 {
				wantReads++
			}
			require.Equal(t, wantReads, reads)
		})
	}
}

func TestPartnerAuthRepricesAfterOwnerSave(t *testing.T) {
	host := &PartnerHost{ID: 57}
	ctx := WithPartnerHost(context.Background(), host)
	hits := 0
	repo := &authRepoStub{getByKeyForAuth: func(ctx context.Context, key string) (*APIKey, error) {
		hits++
		offer := PartnerGroupRow{PartnerGroupEdit: PartnerGroupEdit{GroupID: 71, Enabled: hits < 3, Mode: PartnerPricePercent, Amount: decimal.NewFromInt(int64(hits))}}
		group, err := PublicPartnerGroup(ctx, offer, &Group{ID: 71, Status: StatusActive, RateMultiplier: 1})
		if err != nil && hits < 3 {
			return nil, err
		}
		gid := int64(71)
		return &APIKey{ID: 9, UserID: 42, User: &User{ID: 42}, PartnerSiteID: 57, PartnerRevision: PartnerFromContext(ctx).PriceRevision, Group: group, GroupID: &gid}, nil
	}}
	cfg := &config.Config{APIKeyAuth: config.APIKeyAuthCacheConfig{L1Size: 100, L1TTLSeconds: 60}}
	svc := NewAPIKeyService(repo, nil, nil, nil, nil, &authCacheStub{}, cfg)
	t.Cleanup(svc.authCacheL1.Close)
	const fixture = "synthetic-customer-offer"
	for _, generation := range []int64{0, 0, 1, 1, 2, 2} {
		scope := WithPartnerHost(ctx, &PartnerHost{ID: 57, PriceRevision: generation})
		k, err := svc.GetByKey(scope, fixture)
		if generation < 2 {
			require.NoError(t, err)
			require.Equal(t, float64(2+generation), k.Group.RateMultiplier)
		} else {
			require.ErrorIs(t, err, ErrAPIKeyNotFound)
		}
		svc.authCacheL1.Wait()
		require.Equal(t, int(generation)+1, hits)
	}
}
