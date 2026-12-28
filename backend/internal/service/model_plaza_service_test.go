//go:build unit

package service

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/claude"
	"github.com/stretchr/testify/require"
)

// newPlazaService 构造 ListGroups 测试用的 ModelPlazaService（不接计费服务：展示定价原样透传）。
func newPlazaService(channels []Channel, groups []Group, pricing *PricingService) *ModelPlazaService {
	repo := &mockChannelRepository{
		listAllFn: func(ctx context.Context) ([]Channel, error) { return channels, nil },
	}
	return NewModelPlazaService(repo, &stubGroupRepoForAvailable{activeGroups: groups}, pricing, nil, nil)
}

func plazaPricedChannel(id int64, name string, groupIDs []int64, platform string, models ...string) Channel {
	return Channel{
		ID:       id,
		Name:     name,
		Status:   StatusActive,
		GroupIDs: groupIDs,
		ModelPricing: []ChannelModelPricing{{
			Platform:    platform,
			Models:      models,
			BillingMode: BillingModeToken,
			InputPrice:  testPtrFloat64(3e-6),
			OutputPrice: testPtrFloat64(1.5e-5),
		}},
	}
}

type plazaCatalogRepo struct {
	*stubGroupRepoForAvailable
	accounts map[int64][]Account
	routes   map[int64][]CompositeModelRoute
	reads    [][]int64
	err      error
}

func (r *plazaCatalogRepo) ListActiveForPlaza(ctx context.Context) ([]Group, error) {
	return r.ListActive(ctx)
}

func (r *plazaCatalogRepo) ListPlazaModels(_ context.Context, ids []int64) (map[int64][]Account, map[int64][]CompositeModelRoute, error) {
	r.reads = append(r.reads, ids)
	return r.accounts, r.routes, r.err
}

func TestPlazaDefaultCatalogAndAllowlist(t *testing.T) {
	group := Group{ID: 10, Platform: PlatformAnthropic, RateMultiplier: 1,
		ModelAllowlist: GroupModelAllowlist{Enabled: true, Models: []string{"claude-sonnet-4-6"}}}
	catalog := newStubPricingServiceFromMap(map[string]*LiteLLMModelPricing{
		"claude-sonnet-4-6": {Mode: "chat", InputCostPerToken: 3e-6, OutputCostPerToken: 15e-6},
	})
	svc := newPlazaServiceWithBilling(nil, []Group{group}, nil, catalog)
	reader := &plazaCatalogRepo{stubGroupRepoForAvailable: &stubGroupRepoForAvailable{activeGroups: []Group{group}},
		accounts: map[int64][]Account{10: {{Platform: PlatformAnthropic, Type: AccountTypeAPIKey}}}}
	svc.groupRepo = reader
	out, err := svc.ListGroups(context.Background())
	require.NoError(t, err)
	require.Len(t, out, 1)
	require.Len(t, out[0].Models, 1)
	m := out[0].Models[0]
	require.Equal(t, "claude-sonnet-4-6", m.Name)
	require.NotNil(t, m.Pricing)
	require.NotNil(t, m.Pricing.InputPrice)
	require.InDelta(t, 3e-6, *m.Pricing.InputPrice, 1e-12)

	ch := plazaPricedChannel(1, "ch", []int64{10}, PlatformAnthropic, "private-only", "claude-sonnet-4-6")
	svc = newPlazaService([]Channel{ch}, []Group{group}, nil)
	svc.groupRepo = reader
	out, err = svc.ListGroups(context.Background())
	require.NoError(t, err)
	require.Len(t, out, 1)
	require.Len(t, out[0].Models, 1)
	require.Equal(t, "claude-sonnet-4-6", out[0].Models[0].Name)
}

func TestPlazaFollowsPublicModelList(t *testing.T) {
	g := Group{ID: 1, Platform: PlatformOpenAI, RateMultiplier: 1}
	g.ModelPricing = []ChannelModelPricing{{Platform: g.Platform, Models: []string{"price-only"}, BillingMode: BillingModePerRequest, PerRequestPrice: testPtrFloat64(1)}}
	ch := plazaPricedChannel(1, "ch", []int64{g.ID}, g.Platform, "channel-only")
	ch.ModelMapping = map[string]map[string]string{g.Platform: {"alias-only": "public"}}
	a := Account{Platform: g.Platform, Type: AccountTypeAPIKey, Credentials: map[string]any{
		"model_mapping": map[string]any{"public": "internal", "internal": "internal", "old-name": "new-name", "custom-*": "custom-*"},
	}}
	svc := newPlazaServiceWithBilling([]Channel{ch}, []Group{g}, map[int64]string{1: g.Platform}, newStubPricingServiceFromMap(nil))
	svc.groupRepo = &plazaCatalogRepo{stubGroupRepoForAvailable: &stubGroupRepoForAvailable{activeGroups: []Group{g}}, accounts: map[int64][]Account{1: {a}}}
	out, err := svc.ListGroups(context.Background())
	require.NoError(t, err)
	require.Len(t, out, 1)
	require.Equal(t, []string{"custom-*", "internal", "old-name", "public"}, slices.Sorted(maps.Keys(plazaModelsByName(out[0].Models))))
}

func TestPlazaImageEndpointUsesBilledTiers(t *testing.T) {
	const name = "gpt-image-2.6-flare"
	g := Group{ID: 8, Platform: PlatformComposite, RateMultiplier: 1, AllowImageGeneration: true,
		ImagePrice1K: testPtrFloat64(0.045), ImagePrice2K: testPtrFloat64(0.055), ImagePrice4K: testPtrFloat64(0.085),
		ModelAllowlist: GroupModelAllowlist{Enabled: true, Models: []string{name}}}
	a := Account{Type: AccountTypeAPIKey, Platform: PlatformOpenAI, Credentials: map[string]any{"model_mapping": map[string]any{name: name}}}
	svc := newPlazaServiceWithBilling(nil, []Group{g}, nil, newStubPricingServiceFromMap(map[string]*LiteLLMModelPricing{
		name: {Mode: "image_generation", InputCostPerToken: 5e-6, OutputCostPerImageToken: 30e-6},
	}))
	svc.groupRepo = &plazaCatalogRepo{stubGroupRepoForAvailable: &stubGroupRepoForAvailable{activeGroups: []Group{g}}, accounts: map[int64][]Account{g.ID: {a}}}
	out, err := svc.ListGroups(context.Background())
	require.NoError(t, err)
	require.Len(t, out, 1)
	require.Len(t, out[0].Models, 1)
	p := out[0].Models[0].Pricing
	require.NotNil(t, p)
	require.Equal(t, BillingModeImage, p.BillingMode)
	for tier, expected := range map[string]float64{"1K": 0.045, "2K": 0.055, "4K": 0.085} {
		iv := p.GetTierByLabel(tier)
		require.NotNil(t, iv)
		require.NotNil(t, iv.PerRequestPrice)
		require.InDelta(t, expected, *iv.PerRequestPrice, 1e-12)
	}
}

func TestPlazaMappedImageUsesRequestPrice(t *testing.T) {
	const source, target = "gpt-image-2", "gpt-image-2.6-flare"
	g := Group{ID: 1, Platform: PlatformOpenAI, AllowImageGeneration: true, RateMultiplier: 1,
		ImagePrice1K: testPtrFloat64(0.02), ModelPricing: []ChannelModelPricing{{
			Platform: PlatformOpenAI, BillingMode: BillingModePerRequest, Models: []string{source}, PerRequestPrice: testPtrFloat64(0.4),
		}}}
	a := Account{Type: AccountTypeAPIKey, Platform: PlatformOpenAI, Credentials: map[string]any{"model_mapping": map[string]any{source: target}}}
	svc := newPlazaServiceWithBilling(nil, []Group{g}, nil, newStubPricingServiceFromMap(map[string]*LiteLLMModelPricing{
		target: {Mode: "image_generation", InputCostPerToken: 5e-6},
	}))
	svc.groupRepo = &plazaCatalogRepo{stubGroupRepoForAvailable: &stubGroupRepoForAvailable{activeGroups: []Group{g}}, accounts: map[int64][]Account{g.ID: {a}}}
	out, err := svc.ListGroups(context.Background())
	require.NoError(t, err)
	require.Len(t, out[0].Models, 1)
	m := out[0].Models[0]
	require.Equal(t, source, m.Name)
	require.NotNil(t, m.Pricing)
	require.Equal(t, BillingModeImage, m.Pricing.BillingMode)
	require.NotNil(t, m.Pricing.PerRequestPrice)
	require.InDelta(t, 0.4, *m.Pricing.PerRequestPrice, 1e-12)
	gateway := &OpenAIGatewayService{billingService: svc.billingService, resolver: svc.resolver}
	cost := gateway.calculateOpenAIImageCost(context.Background(), source, &APIKey{Group: &g},
		&OpenAIForwardResult{ImageCount: 2, ImageSize: "1K", ImageEndpoint: true}, 1)
	require.InDelta(t, cost.ActualCost, 2*(*m.Pricing.PerRequestPrice), 1e-12)
}

func TestPlazaChannelImageUsesExactTier(t *testing.T) {
	const name = "gpt-image-2"
	g := Group{ID: 1, Platform: PlatformOpenAI, AllowImageGeneration: true, RateMultiplier: 1, ImagePrice1K: testPtrFloat64(0.02)}
	ch := Channel{ID: 1, Status: StatusActive, GroupIDs: []int64{g.ID}, ModelPricing: []ChannelModelPricing{{
		Platform: g.Platform, Models: []string{name}, BillingMode: BillingModeImage, PerRequestPrice: testPtrFloat64(0.10),
		Intervals: []PricingInterval{{TierLabel: "2k", PerRequestPrice: testPtrFloat64(0.06)}},
	}}}
	a := Account{Type: AccountTypeAPIKey, Platform: g.Platform, Credentials: map[string]any{"model_mapping": map[string]any{name: name}}}
	svc := newPlazaServiceWithBilling([]Channel{ch}, []Group{g}, map[int64]string{g.ID: g.Platform}, newStubPricingServiceFromMap(nil))
	svc.groupRepo = &plazaCatalogRepo{stubGroupRepoForAvailable: &stubGroupRepoForAvailable{activeGroups: []Group{g}}, accounts: map[int64][]Account{g.ID: {a}}}
	out, err := svc.ListGroups(context.Background())
	require.NoError(t, err)
	require.Len(t, out[0].Models, 1)
	p := out[0].Models[0].Pricing
	require.NotNil(t, p)
	require.InDelta(t, 0.02, *p.GetTierByLabel("1K").PerRequestPrice, 1e-12)
	require.InDelta(t, 0.10, *p.GetTierByLabel("2K").PerRequestPrice, 1e-12)
}

func TestPlazaTokenAliasFallsBackToBilledModel(t *testing.T) {
	const name, target = "customer-chat", "gpt-5.4"
	g := Group{ID: 1, Platform: PlatformOpenAI, RateMultiplier: 1}
	ch := Channel{ID: 1, Status: StatusActive, GroupIDs: []int64{g.ID}, BillingModelSource: BillingModelSourceRequested}
	a := Account{Type: AccountTypeAPIKey, Platform: g.Platform, Credentials: map[string]any{"model_mapping": map[string]any{name: target}}}
	svc := newPlazaServiceWithBilling([]Channel{ch}, []Group{g}, map[int64]string{g.ID: g.Platform}, newStubPricingServiceFromMap(map[string]*LiteLLMModelPricing{
		target: {Mode: "chat", InputCostPerToken: 2.5e-6, OutputCostPerToken: 15e-6},
	}))
	svc.groupRepo = &plazaCatalogRepo{stubGroupRepoForAvailable: &stubGroupRepoForAvailable{activeGroups: []Group{g}}, accounts: map[int64][]Account{g.ID: {a}}}
	out, err := svc.ListGroups(context.Background())
	require.NoError(t, err)
	require.Len(t, out[0].Models, 1)
	m := out[0].Models[0]
	require.Equal(t, name, m.Name)
	require.NotNil(t, m.Pricing)
	require.InDelta(t, 2.5e-6, *m.Pricing.InputPrice, 1e-12)
}

func TestPlazaCompositeEndpointPricing(t *testing.T) {
	g := Group{ID: 8, Platform: PlatformComposite, RateMultiplier: 1, AllowImageGeneration: true,
		ModelAllowlist: GroupModelAllowlist{Enabled: true, Models: []string{"front"}},
		ModelPricing: []ChannelModelPricing{
			{Platform: PlatformOpenAI, Models: []string{"picture"}, BillingMode: BillingModeImage, PerRequestPrice: testPtrFloat64(0.25)},
			{Platform: PlatformOpenAI, Models: []string{"text"}, BillingMode: BillingModeToken, InputPrice: testPtrFloat64(3e-6), OutputPrice: testPtrFloat64(5e-6)},
		}}
	a := Account{Type: AccountTypeAPIKey, Platform: PlatformOpenAI, Credentials: map[string]any{"model_mapping": map[string]any{"picture": "picture", "text": "text"}}}
	svc := newPlazaServiceWithBilling(nil, []Group{g}, nil, newStubPricingServiceFromMap(nil))
	svc.groupRepo = &plazaCatalogRepo{stubGroupRepoForAvailable: &stubGroupRepoForAvailable{activeGroups: []Group{g}},
		accounts: map[int64][]Account{g.ID: {a}}, routes: map[int64][]CompositeModelRoute{g.ID: {
			{Enabled: true, PublicModel: "front", MatchType: CompositeRouteMatchExact, Endpoint: CompositeRouteEndpointImages, TargetPlatform: PlatformOpenAI, UpstreamModel: "picture"},
			{Enabled: true, PublicModel: "front", MatchType: CompositeRouteMatchExact, Endpoint: CompositeRouteEndpointResponses, TargetPlatform: PlatformOpenAI, UpstreamModel: "text"},
		}}}
	out, err := svc.ListGroups(context.Background())
	require.NoError(t, err)
	require.Len(t, out[0].Models, 2)
	image, text := out[0].Models[0], out[0].Models[1]
	require.Equal(t, "front", image.Name)
	require.Equal(t, BillingModeImage, image.Pricing.BillingMode)
	require.InDelta(t, 0.25, *image.Pricing.PerRequestPrice, 1e-12)
	require.Equal(t, "front", text.Name)
	require.Equal(t, BillingModeToken, text.Pricing.BillingMode)
	require.InDelta(t, 3e-6, *text.Pricing.InputPrice, 1e-12)
}

func TestPlazaCountRouteKeepsMessagePrice(t *testing.T) {
	const name = "claude-sonnet-4-6"
	g := Group{ID: 8, Platform: PlatformComposite, RateMultiplier: 1,
		ModelPricing: []ChannelModelPricing{{Platform: PlatformAnthropic, Models: []string{name}, BillingMode: BillingModeToken,
			InputPrice: testPtrFloat64(3e-6), OutputPrice: testPtrFloat64(15e-6)}}}
	a := Account{Type: AccountTypeAPIKey, Platform: PlatformAnthropic, Credentials: map[string]any{"model_mapping": map[string]any{name: name}}}
	svc := newPlazaServiceWithBilling(nil, []Group{g}, nil, newStubPricingServiceFromMap(nil))
	svc.groupRepo = &plazaCatalogRepo{stubGroupRepoForAvailable: &stubGroupRepoForAvailable{activeGroups: []Group{g}},
		accounts: map[int64][]Account{g.ID: {a}}, routes: map[int64][]CompositeModelRoute{g.ID: {
			{Enabled: true, PublicModel: name, MatchType: CompositeRouteMatchExact, Endpoint: CompositeRouteEndpointCountTokens, TargetPlatform: PlatformAnthropic},
		}}}
	out, err := svc.ListGroups(context.Background())
	require.NoError(t, err)
	require.Len(t, out[0].Models, 2)
	require.NotNil(t, out[0].Models[0].Pricing)
	require.InDelta(t, 3e-6, *out[0].Models[0].Pricing.InputPrice, 1e-12)
	require.Nil(t, out[0].Models[1].Pricing)
}

func TestPlazaImageContextTiersAndSizeOverride(t *testing.T) {
	const name = "gemini-3-pro-image"
	max := 1000
	g := Group{ID: 1, Platform: PlatformGemini, AllowImageGeneration: true, RateMultiplier: 1, ImagePrice2K: testPtrFloat64(0.20)}
	ch := Channel{ID: 1, Status: StatusActive, GroupIDs: []int64{g.ID}, ModelPricing: []ChannelModelPricing{{
		Platform: g.Platform, Models: []string{name}, BillingMode: BillingModePerRequest,
		Intervals: []PricingInterval{{MaxTokens: &max, PerRequestPrice: testPtrFloat64(0.10)}, {MinTokens: max, PerRequestPrice: testPtrFloat64(0.30)}},
	}}}
	a := Account{Type: AccountTypeAPIKey, Platform: g.Platform, Credentials: map[string]any{"model_mapping": map[string]any{name: name}}}
	svc := newPlazaServiceWithBilling([]Channel{ch}, []Group{g}, map[int64]string{g.ID: g.Platform}, newStubPricingServiceFromMap(nil))
	svc.groupRepo = &plazaCatalogRepo{stubGroupRepoForAvailable: &stubGroupRepoForAvailable{activeGroups: []Group{g}}, accounts: map[int64][]Account{g.ID: {a}}}
	out, err := svc.ListGroups(context.Background())
	require.NoError(t, err)
	require.Len(t, out[0].Models, 1)
	p := out[0].Models[0].Pricing
	require.NotNil(t, p)
	require.Equal(t, BillingModeImage, p.BillingMode)
	require.InDelta(t, 0.20, *p.GetTierByLabel("2K").PerRequestPrice, 1e-12)
	require.InDelta(t, 0.30, *p.GetTierByLabel("1K · >1000 tokens").PerRequestPrice, 1e-12)
}

func TestPlazaGeminiImageAlias(t *testing.T) {
	const public, upstream = "nano-banana-3", "gemini-nano-banana-3"
	g := Group{ID: 1, Platform: PlatformGemini, AllowImageGeneration: true, RateMultiplier: 1, ImagePrice2K: testPtrFloat64(0.23)}
	a := Account{Platform: g.Platform, Type: AccountTypeAPIKey, Credentials: map[string]any{"model_mapping": map[string]any{public: upstream}}}
	svc := newPlazaServiceWithBilling(nil, []Group{g}, nil, newStubPricingServiceFromMap(map[string]*LiteLLMModelPricing{
		public: {Mode: "image_generation", InputCostPerToken: 2e-6},
	}))
	svc.groupRepo = &plazaCatalogRepo{stubGroupRepoForAvailable: &stubGroupRepoForAvailable{activeGroups: []Group{g}}, accounts: map[int64][]Account{g.ID: {a}}}
	out, err := svc.ListGroups(context.Background())
	require.NoError(t, err)
	require.Len(t, out[0].Models, 1)
	m := out[0].Models[0]
	require.Equal(t, public, m.Name)
	require.NotNil(t, m.Pricing)
	require.Equal(t, BillingModeImage, m.Pricing.BillingMode)
	require.InDelta(t, 0.23, *m.Pricing.GetTierByLabel("2K").PerRequestPrice, 1e-12)
}

func (r *plazaCatalogRepo) ListPlazaModelsWithSharedPool(ctx context.Context, ids []int64, platforms []string) (map[int64][]Account, map[int64][]CompositeModelRoute, error) {
	if !slices.Equal(platforms, []string{PlatformOpenAI}) {
		return nil, nil, errors.New("unexpected shared platform scope")
	}
	return r.ListPlazaModels(ctx, ids)
}

func TestPlazaSharedPoolUsesGatewayScope(t *testing.T) {
	groups := []Group{{ID: 1, Platform: PlatformOpenAI}, {ID: 2, Platform: PlatformComposite}, {ID: 3, Platform: PlatformOpenAI, IsExclusive: true}}
	account := func(name string) Account {
		return Account{Type: AccountTypeAPIKey, Platform: PlatformOpenAI, Credentials: map[string]any{"model_mapping": map[string]any{name: name}}}
	}
	repo := &plazaCatalogRepo{stubGroupRepoForAvailable: &stubGroupRepoForAvailable{activeGroups: groups},
		accounts: map[int64][]Account{0: {account("shared")}, 1: {account("bound")}, 2: {account("composite")}}}
	svc := newPlazaService(nil, groups, nil)
	svc.groupRepo = repo
	svc.videoGateway = &OpenAIGatewayService{cfg: &config.Config{RunMode: config.RunModeSimple}}
	out, err := svc.ListGroupsForViewer(context.Background(), func(_ int64, exclusive bool) bool { return !exclusive }, nil)
	require.NoError(t, err)
	require.Equal(t, [][]int64{{1, 2}}, repo.reads)
	require.Len(t, out, 2)
	require.Equal(t, []string{"shared"}, slices.Sorted(maps.Keys(plazaModelsByName(out[0].Models))))
	require.Equal(t, []string{"composite"}, slices.Sorted(maps.Keys(plazaModelsByName(out[1].Models))))
}

func TestPlazaPublicAliasAndMappedPrice(t *testing.T) {
	const groupID = 10
	group := Group{ID: groupID, Platform: PlatformAnthropic, RateMultiplier: 1}
	account := Account{Platform: PlatformAnthropic, Type: AccountTypeAPIKey,
		Credentials: map[string]any{"model_mapping": map[string]any{"billing-key": "internal-model"}}}
	ch := plazaPricedChannel(1, "ch", []int64{groupID}, PlatformAnthropic, "billing-key", "internal-model")
	ch.ModelMapping = map[string]map[string]string{PlatformAnthropic: {"public-sonnet": "billing-key"}}
	ch.BillingModelSource = BillingModelSourceUpstream
	ch.RestrictModels = true
	ch.ModelPricing[0].Models = []string{"internal-model"}
	svc := newPlazaServiceWithBilling([]Channel{ch}, []Group{group}, map[int64]string{groupID: PlatformAnthropic}, newStubPricingServiceFromMap(nil))
	repo := &plazaCatalogRepo{stubGroupRepoForAvailable: &stubGroupRepoForAvailable{activeGroups: []Group{group}}, accounts: map[int64][]Account{groupID: {account}}}
	svc.groupRepo = repo
	out, err := svc.ListGroups(context.Background())
	require.NoError(t, err)
	require.Len(t, out, 1)
	require.Len(t, out[0].Models, 1)
	m := out[0].Models[0]
	require.Equal(t, "billing-key", m.Name)
	require.NotNil(t, m.Pricing)
	require.NotNil(t, m.Pricing.InputPrice)
	require.InDelta(t, 3e-6, *m.Pricing.InputPrice, 1e-12)
	require.Equal(t, "internal-model", repo.accounts[groupID][0].GetMappedModel("billing-key"))
}

func TestPlazaPublicChannelChain(t *testing.T) {
	g := Group{ID: 10, Platform: PlatformAnthropic, RateMultiplier: 1}
	ch := plazaPricedChannel(1, "ch", []int64{10}, g.Platform, "middle", "last")
	ch.ModelMapping = map[string]map[string]string{g.Platform: {"first": "middle", "middle": "last"}}
	a := Account{Platform: g.Platform, Type: AccountTypeAPIKey, Credentials: map[string]any{"model_mapping": map[string]any{"middle": "middle", "last": "last"}}}
	svc := newPlazaServiceWithBilling([]Channel{ch}, []Group{g}, map[int64]string{10: g.Platform}, newStubPricingServiceFromMap(nil))
	svc.groupRepo = &plazaCatalogRepo{stubGroupRepoForAvailable: &stubGroupRepoForAvailable{activeGroups: []Group{g}}, accounts: map[int64][]Account{10: {a}}}
	out, err := svc.ListGroups(context.Background())
	require.NoError(t, err)
	require.Len(t, out, 1)
	rows := plazaModelsByName(out[0].Models)
	require.Len(t, rows, 2)
	require.NotContains(t, rows, "first")
	require.NotNil(t, rows["middle"].Pricing)
	require.NotNil(t, rows["last"].Pricing)
}

func TestPlazaAccountPriceAgreement(t *testing.T) {
	g := Group{ID: 10, Platform: PlatformOpenAI, RateMultiplier: 1}
	account := func(dest string) Account {
		return Account{Type: AccountTypeAPIKey, Platform: g.Platform, Credentials: map[string]any{"model_mapping": map[string]any{"gpt-5.4": dest}}}
	}
	svc := newPlazaServiceWithBilling(nil, []Group{g}, nil, newStubPricingServiceFromMap(map[string]*LiteLLMModelPricing{
		"gpt-5.4":       {Mode: "chat", InputCostPerToken: 2.5e-6, OutputCostPerToken: 15e-6},
		"gpt-5.5":       {Mode: "chat", InputCostPerToken: 5e-6, OutputCostPerToken: 30e-6},
		"gpt-5.5-codex": {Mode: "chat", InputCostPerToken: 5e-6, OutputCostPerToken: 30e-6},
		"gpt-5.6":       {Mode: "chat", InputCostPerToken: 5e-6, OutputCostPerToken: 30e-6},
	}))
	r := &plazaCatalogRepo{stubGroupRepoForAvailable: &stubGroupRepoForAvailable{activeGroups: []Group{g}}}
	svc.groupRepo = r
	quote := func(accounts ...Account) *ChannelModelPricing {
		t.Helper()
		r.accounts = map[int64][]Account{10: accounts}
		out, err := svc.ListGroups(context.Background())
		require.NoError(t, err)
		require.Len(t, out, 1)
		require.Len(t, out[0].Models, 1)
		require.Equal(t, "gpt-5.4", out[0].Models[0].Name)
		return out[0].Models[0].Pricing
	}
	for _, p := range []*ChannelModelPricing{quote(account("gpt-5.5")), quote(account("gpt-5.5"), account("gpt-5.5-codex"))} {
		require.NotNil(t, p)
		require.NotNil(t, p.InputPrice)
		require.InDelta(t, 5e-6, *p.InputPrice, 1e-12)
	}
	// GPT-5.6 has the same input and output rates here, but its cache writes cost more.
	gpt56 := quote(account("gpt-5.6"))
	require.NotNil(t, gpt56)
	require.NotNil(t, gpt56.CacheWritePrice)
	require.InDelta(t, 6.25e-6, *gpt56.CacheWritePrice, 1e-12)
	require.Nil(t, quote(account("gpt-5.5"), account("gpt-5.6")))
	require.Nil(t, quote(account("gpt-5.5"), account("gpt-5.4")))
}

func TestPlazaMixedClaudeAndTypeSafeDefaults(t *testing.T) {
	groups := []Group{{ID: 10, Platform: PlatformAnthropic}, {ID: 11, Platform: PlatformTypeSafe}}
	r := &plazaCatalogRepo{stubGroupRepoForAvailable: &stubGroupRepoForAvailable{activeGroups: groups},
		accounts: map[int64][]Account{10: {{Platform: PlatformAntigravity, Type: AccountTypeOAuth, Extra: map[string]any{"mixed_scheduling": true},
			Credentials: map[string]any{"model_mapping": map[string]any{"claude-sonnet-4-5": "claude-sonnet-4-5"}}}},
			11: {{Platform: PlatformTypeSafe, Type: AccountTypeAPIKey}}}}
	svc := newPlazaService(nil, groups, nil)
	svc.groupRepo = r
	out, err := svc.ListGroups(context.Background())
	require.NoError(t, err)
	require.Len(t, out, 2)
	// The ordinary Anthropic catalogue does not include Antigravity mapping
	// keys. With no Anthropic account it falls back to the native IDs.
	require.ElementsMatch(t, claude.DefaultModelIDs(), slices.Sorted(maps.Keys(plazaModelsByName(out[0].Models))))
	require.NotContains(t, plazaModelsByName(out[0].Models), "claude-sonnet-4-5")
	require.Contains(t, plazaModelsByName(out[0].Models), "claude-sonnet-4-5-20250929")
	require.Len(t, out[1].Models, 1)
	require.Contains(t, plazaModelsByName(out[1].Models), "jev-latest")
}

func TestPlazaGeminiImagePermissionAndPricing(t *testing.T) {
	const name = "gemini-nano-banana-3"
	group := Group{ID: 10, Platform: PlatformGemini, RateMultiplier: 1, ModelAllowlist: GroupModelAllowlist{Enabled: true, Models: []string{name}}}
	svc := newPlazaServiceWithBilling(nil, []Group{group}, nil, newStubPricingServiceFromMap(nil))
	repo := &plazaCatalogRepo{stubGroupRepoForAvailable: &stubGroupRepoForAvailable{activeGroups: []Group{group}}, accounts: map[int64][]Account{10: {{Platform: PlatformGemini, Type: AccountTypeAPIKey}}}}
	svc.groupRepo = repo
	out, err := svc.ListGroups(context.Background())
	require.NoError(t, err)
	require.Len(t, out, 1)
	require.Len(t, out[0].Models, 1)
	require.Equal(t, name, out[0].Models[0].Name)
	require.Nil(t, out[0].Models[0].Pricing)
	repo.activeGroups[0].AllowImageGeneration = true
	out, err = svc.ListGroups(context.Background())
	require.NoError(t, err)
	require.Len(t, out, 1)
	require.Len(t, out[0].Models, 1)
	m := out[0].Models[0]
	require.Equal(t, name, m.Name)
	require.NotNil(t, m.Pricing)
	require.Equal(t, BillingModeImage, m.Pricing.BillingMode)
	for _, tier := range []string{"1K", "2K", "4K"} {
		price := m.Pricing.GetTierByLabel(tier)
		require.NotNil(t, price, tier)
		require.NotNil(t, price.PerRequestPrice)
		require.InDelta(t, svc.billingService.getDefaultImagePrice(name, tier), *price.PerRequestPrice, 1e-12)
	}
}

func TestPlazaDomesticAliasFollowsBilledModel(t *testing.T) {
	const id, upstream = "claude-sonnet-4-5", "kimi-k2-0905-preview"
	g := Group{ID: 10, Platform: PlatformKimi, RateMultiplier: 1}
	a := Account{Type: AccountTypeAPIKey, Platform: PlatformKimi, Credentials: map[string]any{"model_mapping": map[string]any{id: upstream}}}
	prices := newStubPricingServiceFromMap(map[string]*LiteLLMModelPricing{
		id:       {Mode: "chat", InputCostPerToken: 3e-6, OutputCostPerToken: 15e-6},
		upstream: {Mode: "chat", InputCostPerToken: 0.6e-6, OutputCostPerToken: 2.5e-6},
	})
	repo := &plazaCatalogRepo{stubGroupRepoForAvailable: &stubGroupRepoForAvailable{activeGroups: []Group{g}}, accounts: map[int64][]Account{10: {a}}}
	check := func(public string, price float64, channels ...Channel) {
		svc := newPlazaServiceWithBilling(channels, []Group{g}, map[int64]string{10: g.Platform}, prices)
		svc.groupRepo = repo
		repo.accounts[10][0].Credentials = map[string]any{"model_mapping": map[string]any{public: upstream}}
		t.Helper()
		out, err := svc.ListGroups(context.Background())
		require.NoError(t, err)
		require.Len(t, out, 1)
		require.Len(t, out[0].Models, 1)
		m := out[0].Models[0]
		require.Equal(t, public, m.Name)
		require.NotNil(t, m.Pricing)
		require.NotNil(t, m.Pricing.InputPrice)
		require.InDelta(t, price, *m.Pricing.InputPrice, 1e-12)
	}
	check(id, 0.6e-6)
	repo.activeGroups[0].ModelPricing = []ChannelModelPricing{{Platform: g.Platform, Models: []string{id}, BillingMode: BillingModeToken, InputPrice: testPtrFloat64(1.2e-6)}}
	check(id, 0.6e-6) // Account mapping wins by default, even if the request name has a group price.
	ch := plazaPricedChannel(1, "domestic", []int64{10}, g.Platform, id)
	ch.BillingModelSource = BillingModelSourceRequested
	ch.ModelPricing[0].InputPrice = testPtrFloat64(1.8e-6)
	check(id, 1.2e-6, ch)
	repo.activeGroups[0].ModelPricing = nil
	check(id+":latest", 1.8e-6, ch)
}

func TestPlazaGrokAliasAgreesAcrossChatAndResponses(t *testing.T) {
	const alias, target = "grok-4.5-latest", "grok-4.5"
	g := Group{ID: 10, Platform: PlatformGrok, RateMultiplier: 1,
		ModelAllowlist: GroupModelAllowlist{Enabled: true, Models: []string{alias}},
		ModelPricing: []ChannelModelPricing{
			{Platform: PlatformGrok, Models: []string{alias}, BillingMode: BillingModeToken, InputPrice: testPtrFloat64(1e-6), OutputPrice: testPtrFloat64(4e-6)},
			{Platform: PlatformGrok, Models: []string{target}, BillingMode: BillingModeToken, InputPrice: testPtrFloat64(2e-6), OutputPrice: testPtrFloat64(8e-6)},
		}}
	a := Account{Type: AccountTypeAPIKey, Platform: g.Platform}
	require.Equal(t, target, a.GetMappedModel(alias))
	svc := newPlazaServiceWithBilling(nil, []Group{g}, nil, newStubPricingServiceFromMap(nil))
	repo := &plazaCatalogRepo{stubGroupRepoForAvailable: &stubGroupRepoForAvailable{activeGroups: []Group{g}}, accounts: map[int64][]Account{10: {a}}}
	svc.groupRepo = repo
	quote := func() *ChannelModelPricing {
		t.Helper()
		out, err := svc.ListGroups(context.Background())
		require.NoError(t, err)
		require.Len(t, out, 1)
		require.Len(t, out[0].Models, 1)
		m := out[0].Models[0]
		require.Equal(t, alias, m.Name)
		return m.Pricing
	}
	// Responses is priced at 1, raw Chat at 2. Never promise either as a common price.
	require.Nil(t, quote())
	repo.activeGroups[0].ModelPricing[1].InputPrice = testPtrFloat64(1e-6)
	repo.activeGroups[0].ModelPricing[1].OutputPrice = testPtrFloat64(4e-6)
	p := quote()
	require.NotNil(t, p)
	require.NotNil(t, p.InputPrice)
	require.InDelta(t, 1e-6, *p.InputPrice, 1e-12)
}

func TestPlazaVisibleGroupsBatchAndFailure(t *testing.T) {
	groups := []Group{{ID: 3, Platform: PlatformGrok}, {ID: 9, Platform: PlatformAnthropic, IsExclusive: true}, {ID: 16, Platform: PlatformAntigravity}}
	repo := &plazaCatalogRepo{stubGroupRepoForAvailable: &stubGroupRepoForAvailable{activeGroups: groups},
		accounts: map[int64][]Account{3: {{Platform: PlatformGrok, Type: AccountTypeAPIKey}}, 16: {{Platform: PlatformAntigravity, Type: AccountTypeAPIKey}}}}
	svc := newPlazaService(nil, groups, nil)
	svc.groupRepo = repo
	ctx := context.Background()
	visible := func(id int64, exclusive bool) bool { return !exclusive }
	out, err := svc.ListGroupsForViewer(ctx, visible, nil)
	require.NoError(t, err)
	require.Equal(t, [][]int64{{3, 16}}, repo.reads)
	require.Len(t, out, 2)
	for _, g := range out {
		require.NotEmpty(t, g.Models)
		// The gateway publishes the account's effective mapping, including aliases.
		allowed := repo.accounts[g.ID][0].GetModelMapping()
		require.Equal(t, slices.Sorted(maps.Keys(allowed)), slices.Sorted(maps.Keys(plazaModelsByName(g.Models))))
	}
	repo.accounts = nil
	out, err = svc.ListGroupsForViewer(ctx, visible, nil)
	require.NoError(t, err)
	require.Len(t, out, 2)
	// The gateway uses the platform catalogue for unmapped and empty pools.
	require.ElementsMatch(t, defaultModelsListCandidateIDs(PlatformGrok), slices.Sorted(maps.Keys(plazaModelsByName(out[0].Models))))
	for _, m := range out[0].Models {
		require.Nil(t, m.Pricing)
	}
	repo.err = errors.New("unavailable")
	out, err = svc.ListGroupsForViewer(ctx, visible, nil)
	require.ErrorIs(t, err, repo.err)
	require.Empty(t, out)
}

func TestPlazaAccountAliasDoesNotExposeBillingTarget(t *testing.T) {
	group := Group{ID: 3, Platform: PlatformAnthropic, RateMultiplier: 1}
	group.ModelPricing = []ChannelModelPricing{{Models: []string{"only-public"}, Platform: group.Platform, BillingMode: BillingModePerRequest, PerRequestPrice: testPtrFloat64(0.4)}}
	account := Account{Type: AccountTypeAPIKey, Platform: group.Platform,
		Credentials: map[string]any{"model_mapping": map[string]any{"only-public": "internal-only"}}}
	repo := &plazaCatalogRepo{stubGroupRepoForAvailable: &stubGroupRepoForAvailable{activeGroups: []Group{group}}, accounts: map[int64][]Account{3: {account}}}
	svc := newPlazaService(nil, []Group{group}, nil)
	svc.groupRepo = repo
	out, err := svc.ListGroups(context.Background())
	require.NoError(t, err)
	require.Len(t, out, 1)
	require.Len(t, out[0].Models, 1)
	m := out[0].Models[0]
	require.Equal(t, "only-public", m.Name)
	require.NotNil(t, m.Pricing)
	require.NotNil(t, m.Pricing.PerRequestPrice)
	require.InDelta(t, 0.4, *m.Pricing.PerRequestPrice, 1e-12)
}

func TestPlazaGrokDefaultMediaUnits(t *testing.T) {
	group := Group{ID: 8, Platform: PlatformGrok, RateMultiplier: 1, AllowImageGeneration: true}
	svc := newPlazaServiceWithBilling(nil, []Group{group}, nil, newStubPricingServiceFromMap(nil))
	svc.groupRepo = &plazaCatalogRepo{stubGroupRepoForAvailable: &stubGroupRepoForAvailable{activeGroups: []Group{group}}, accounts: map[int64][]Account{8: {{Platform: PlatformGrok, Type: AccountTypeAPIKey}}}}
	out, err := svc.ListGroups(context.Background())
	require.NoError(t, err)
	require.Len(t, out, 1)
	byName := plazaModelsByName(out[0].Models)
	for _, tc := range []struct {
		name, tier string
		mode       BillingMode
		price      float64
	}{
		{"grok-imagine-image", "1K", BillingModeImage, svc.billingService.getDefaultImagePrice("grok-imagine-image", "1K")},
		{"grok-imagine-video", "720p", BillingModeVideo, svc.billingService.getDefaultVideoPrice("grok-imagine-video", "720p")},
	} {
		p := byName[tc.name].Pricing
		require.NotNil(t, p, tc.name)
		require.Equal(t, tc.mode, p.BillingMode)
		tier := p.GetTierByLabel(tc.tier)
		require.NotNil(t, tier)
		require.NotNil(t, tier.PerRequestPrice)
		require.InDelta(t, tc.price, *tier.PerRequestPrice, 1e-12)
	}
	group.AllowImageGeneration = false
	svc.groupRepo.(*plazaCatalogRepo).activeGroups[0] = group
	out, err = svc.ListGroups(context.Background())
	require.NoError(t, err)
	require.Len(t, out, 1)
	require.NotEmpty(t, out[0].Models)
	for _, m := range out[0].Models {
		if strings.HasPrefix(m.Name, "grok-imagine") {
			require.Nil(t, m.Pricing, m.Name)
		}
	}

}

func TestListPlazaGroups_GroupCentricAggregation(t *testing.T) {
	// 两个渠道挂同一分组:模型并入同一 PlazaGroup;无模型的分组不返回。
	channels := []Channel{
		plazaPricedChannel(1, "chA", []int64{10}, "anthropic", "claude-sonnet"),
		plazaPricedChannel(2, "chB", []int64{10}, "anthropic", "claude-opus"),
	}
	groups := []Group{
		{ID: 10, Name: "g-main", Description: "desc", Platform: "anthropic", RateMultiplier: 1, SortOrder: -10},
		{ID: 20, Name: "g-empty", Platform: "anthropic", RateMultiplier: 0.5},
	}
	svc := newPlazaService(channels, groups, nil)
	out, err := svc.ListGroups(context.Background())
	require.NoError(t, err)
	require.Len(t, out, 1, "无模型的分组不应返回")
	require.Equal(t, int64(10), out[0].ID)
	require.Equal(t, "desc", out[0].Description)
	require.Equal(t, -10, out[0].SortOrder)
	require.Len(t, out[0].Models, 2)
	// 组内模型按名称排序
	require.Equal(t, "claude-opus", out[0].Models[0].Name)
	require.Equal(t, "claude-sonnet", out[0].Models[1].Name)
}

func TestListPlazaGroups_Fable51HasNoImplicitReasoningMultiplier(t *testing.T) {
	ch := plazaPricedChannel(1, "ch", []int64{10}, "anthropic", "claude-fable-5-1")
	svc := newPlazaService([]Channel{ch}, []Group{{ID: 10, Platform: "anthropic"}}, nil)
	groups, err := svc.ListGroups(context.Background())
	require.NoError(t, err)
	require.Len(t, groups, 1)
	require.Len(t, groups[0].Models, 1)
	require.Empty(t, groups[0].Models[0].Pricing.ReasoningEffortMultipliers)
}

func TestListPlazaGroups_DedupFirstWinsWithPricingUpgrade(t *testing.T) {
	// 同名模型:先见者胜;仅当已存条目无定价而新条目有定价时升级替换。
	unpriced := Channel{
		ID: 1, Name: "alpha", Status: StatusActive, GroupIDs: []int64{10},
		// mapping-only → SupportedModels 产出无定价条目
		ModelMapping: map[string]map[string]string{
			"anthropic": {"claude-sonnet": "claude-sonnet"},
		},
	}
	priced := plazaPricedChannel(2, "beta", []int64{10}, "anthropic", "claude-sonnet")
	groups := []Group{{ID: 10, Name: "g", Platform: "anthropic", RateMultiplier: 1}}

	// alpha(无价)按名称序先于 beta(有价):先见者无价,应被有价条目升级。
	svc := newPlazaService([]Channel{priced, unpriced}, groups, nil)
	out, err := svc.ListGroups(context.Background())
	require.NoError(t, err)
	require.Len(t, out, 1)
	require.Len(t, out[0].Models, 1)
	require.NotNil(t, out[0].Models[0].Pricing, "无价条目应被有价条目升级")
	require.NotNil(t, out[0].Models[0].Pricing.InputPrice)
}

func TestListPlazaGroups_PlatformIsolation(t *testing.T) {
	// 渠道同时有 anthropic/openai 定价,anthropic 分组只应看到 anthropic 模型。
	ch := Channel{
		ID: 1, Name: "multi", Status: StatusActive, GroupIDs: []int64{10, 20},
		ModelPricing: []ChannelModelPricing{
			{Platform: "anthropic", Models: []string{"claude-sonnet"}, InputPrice: testPtrFloat64(3e-6)},
			{Platform: "openai", Models: []string{"gpt-5"}, InputPrice: testPtrFloat64(2e-6)},
		},
	}
	groups := []Group{
		{ID: 10, Name: "g-claude", Platform: "anthropic", RateMultiplier: 1},
		{ID: 20, Name: "g-gpt", Platform: "openai", RateMultiplier: 1},
	}
	svc := newPlazaService([]Channel{ch}, groups, nil)
	out, err := svc.ListGroups(context.Background())
	require.NoError(t, err)
	require.Len(t, out, 2)
	byName := map[string][]PlazaModel{}
	for _, g := range out {
		byName[g.Name] = g.Models
	}
	require.Len(t, byName["g-claude"], 1)
	require.Equal(t, "claude-sonnet", byName["g-claude"][0].Name)
	require.Len(t, byName["g-gpt"], 1)
	require.Equal(t, "gpt-5", byName["g-gpt"][0].Name)
}

func TestListPlazaGroups_CompositeIncludesConfiguredConcretePlatforms(t *testing.T) {
	anthropicPrice := 3e-6
	openAIPrice := 2e-6
	ch := Channel{
		ID: 1, Name: "multi", Status: StatusActive, GroupIDs: []int64{10},
		ModelPricing: []ChannelModelPricing{
			{Platform: PlatformAnthropic, Models: []string{"shared-model"}, InputPrice: &anthropicPrice},
			{Platform: PlatformOpenAI, Models: []string{"shared-model"}, InputPrice: &openAIPrice},
			{Platform: "", Models: []string{"empty-platform"}},
			{Platform: PlatformComposite, Models: []string{"nested-composite"}},
			{Platform: "unknown-platform", Models: []string{"unknown-platform"}},
		},
	}
	groups := []Group{{ID: 10, Name: "composite", Platform: PlatformComposite, RateMultiplier: 1}}

	out, err := newPlazaService([]Channel{ch}, groups, nil).ListGroups(context.Background())

	require.NoError(t, err)
	require.Len(t, out, 1)
	require.Len(t, out[0].Models, 2, "only concrete platforms are included and same-named models remain distinct")
	require.Equal(t, PlatformAnthropic, out[0].Models[0].Platform)
	require.Equal(t, PlatformOpenAI, out[0].Models[1].Platform)
	require.InDelta(t, anthropicPrice, *out[0].Models[0].Pricing.InputPrice, 1e-12)
	require.InDelta(t, openAIPrice, *out[0].Models[1].Pricing.InputPrice, 1e-12)
}

func TestListPlazaGroups_CompositeAndOrdinaryGroupsDoNotLeakPlatforms(t *testing.T) {
	ch := Channel{
		ID: 1, Name: "multi", Status: StatusActive, GroupIDs: []int64{10, 20},
		ModelPricing: []ChannelModelPricing{
			{Platform: PlatformAnthropic, Models: []string{"claude-sonnet"}, InputPrice: testPtrFloat64(3e-6)},
			{Platform: PlatformOpenAI, Models: []string{"gpt-5"}, InputPrice: testPtrFloat64(2e-6)},
		},
	}
	groups := []Group{
		{ID: 10, Name: "anthropic-only", Platform: PlatformAnthropic, RateMultiplier: 1},
		{ID: 20, Name: "composite", Platform: PlatformComposite, RateMultiplier: 1},
	}

	out, err := newPlazaService([]Channel{ch}, groups, nil).ListGroups(context.Background())

	require.NoError(t, err)
	require.Len(t, out, 2)
	byName := map[string]PlazaGroup{}
	for _, group := range out {
		byName[group.Name] = group
	}
	require.Len(t, byName["anthropic-only"].Models, 1)
	require.Equal(t, []PlazaModel{{
		Name: "claude-sonnet", Platform: PlatformAnthropic, Pricing: byName["anthropic-only"].Models[0].Pricing,
	}}, byName["anthropic-only"].Models)
	require.Len(t, byName["composite"].Models, 2)
	require.Equal(t, []string{"claude-sonnet", "gpt-5"}, []string{
		byName["composite"].Models[0].Name,
		byName["composite"].Models[1].Name,
	})
	require.Equal(t, []string{PlatformAnthropic, PlatformOpenAI}, []string{
		byName["composite"].Models[0].Platform,
		byName["composite"].Models[1].Platform,
	})
}

func TestListPlazaGroups_InactiveChannelSkipped(t *testing.T) {
	inactive := plazaPricedChannel(1, "off", []int64{10}, "anthropic", "claude-sonnet")
	inactive.Status = "inactive"
	groups := []Group{{ID: 10, Name: "g", Platform: "anthropic", RateMultiplier: 1}}
	svc := newPlazaService([]Channel{inactive}, groups, nil)
	out, err := svc.ListGroups(context.Background())
	require.NoError(t, err)
	require.Empty(t, out)
}

func TestListPlazaGroups_PreservesRepositoryOrderForDisplay(t *testing.T) {
	channels := []Channel{
		plazaPricedChannel(1, "ch", []int64{10, 20, 30}, "anthropic", "claude-sonnet"),
	}
	groups := []Group{
		{ID: 10, Name: "b-standard", Platform: "anthropic", RateMultiplier: 1},
		{ID: 20, Name: "a-standard", Platform: "anthropic", RateMultiplier: 1},
		{ID: 30, Name: "cheap", Platform: "anthropic", RateMultiplier: 0.5},
	}
	svc := newPlazaService(channels, groups, nil)
	out, err := svc.ListGroups(context.Background())
	require.NoError(t, err)
	require.Len(t, out, 3)
	require.Equal(t, "b-standard", out[0].Name, "展示倍率不能覆盖仓库顺序")
	require.Equal(t, "a-standard", out[1].Name)
	require.Equal(t, "cheap", out[2].Name)
}

func TestListPlazaGroups_OfficialPricingFill(t *testing.T) {
	pricingSvc := newStubPricingServiceFromMap(map[string]*LiteLLMModelPricing{
		"claude-sonnet": {
			Mode:                                "chat",
			InputCostPerToken:                   3e-6,
			OutputCostPerToken:                  1.5e-5,
			CacheCreationInputTokenCost:         3.75e-6,
			CacheCreationInputTokenCostAbove1hr: 6e-6,
			CacheReadInputTokenCost:             3e-7,
		},
		"token-absent": {Mode: "image_generation", TokenPricingAbsent: true, OutputCostPerImage: 0.04},
	})
	channels := []Channel{
		plazaPricedChannel(1, "ch", []int64{10}, "anthropic", "claude-sonnet", "unknown-model", "token-absent"),
	}
	groups := []Group{{ID: 10, Name: "g", Platform: "anthropic", RateMultiplier: 1}}
	svc := newPlazaService(channels, groups, pricingSvc)
	// 官方价与计费同源：需要计费服务与解析器（官方参考不查渠道，解析器无需渠道服务）。
	svc.billingService = NewBillingService(&config.Config{}, pricingSvc)
	svc.resolver = NewModelPricingResolver(nil, svc.billingService)
	out, err := svc.ListGroups(context.Background())
	require.NoError(t, err)
	require.Len(t, out, 1)
	require.Len(t, out[0].Models, 3)

	byName := map[string]PlazaModel{}
	for _, m := range out[0].Models {
		byName[m.Name] = m
	}
	// 命中:填充完整官方价(含 1h 缓存写入)
	official := byName["claude-sonnet"].OfficialPricing
	require.NotNil(t, official)
	require.InDelta(t, 3e-6, *official.InputPrice, 1e-12)
	require.InDelta(t, 6e-6, *official.CacheWrite1hPrice, 1e-12)
	require.InDelta(t, 3e-7, *official.CacheReadPrice, 1e-12)
	// 未命中:nil(GetModelPricing 的 claude 系列模糊匹配对非 claude 名不生效)
	require.Nil(t, byName["unknown-model"].OfficialPricing)
	// TokenPricingAbsent 条目不作为官方 token 价展示
	require.Nil(t, byName["token-absent"].OfficialPricing)
}

func TestListPlazaGroups_GroupImagePriceOverridesChannelPricing(t *testing.T) {
	// 图片计费模型:档位价按实收口径合成(分组图片价 > 渠道档位价 > 渠道默认按次价),
	// 分组独立倍率字段透传;未配图片价的分组保持渠道定价原样。
	perReq := 0.2
	tier4K := 0.3
	imgPrice := 0.02
	channels := []Channel{{
		ID: 1, Name: "img-ch", Status: StatusActive, GroupIDs: []int64{10, 20},
		ModelPricing: []ChannelModelPricing{{
			Platform:        "openai",
			Models:          []string{"gpt-image-2"},
			BillingMode:     BillingModeImage,
			PerRequestPrice: &perReq,
			Intervals:       []PricingInterval{{TierLabel: "4K", PerRequestPrice: &tier4K}},
		}},
	}}
	groups := []Group{
		{ID: 10, Name: "g-media", Platform: "openai", RateMultiplier: 1,
			ImagePrice1K: &imgPrice, ImageRateIndependent: true, ImageRateMultiplier: 1,
			VideoRateIndependent: true, VideoRateMultiplier: 0.7},
		{ID: 20, Name: "g-plain", Platform: "openai", RateMultiplier: 0.1},
	}
	svc := newPlazaService(channels, groups, nil)
	out, err := svc.ListGroups(context.Background())
	require.NoError(t, err)
	require.Len(t, out, 2)
	byName := map[string]PlazaGroup{}
	for _, g := range out {
		byName[g.Name] = g
	}

	media := byName["g-media"]
	require.True(t, media.ImageRateIndependent)
	require.True(t, media.VideoRateIndependent)
	require.InDelta(t, 0.7, media.VideoRateMultiplier, 1e-9)
	require.InDelta(t, 1.0, media.ImageRateMultiplier, 1e-9)
	require.Len(t, media.Models, 1)
	p := media.Models[0].Pricing
	require.NotNil(t, p)
	require.Len(t, p.Intervals, 3)
	tierPrices := map[string]float64{}
	for _, iv := range p.Intervals {
		require.NotNil(t, iv.PerRequestPrice)
		tierPrices[iv.TierLabel] = *iv.PerRequestPrice
	}
	require.InDelta(t, 0.02, tierPrices["1K"], 1e-9, "1K 用分组图片价")
	require.InDelta(t, 0.2, tierPrices["2K"], 1e-9, "2K 分组未配,回落渠道默认按次价")
	require.InDelta(t, 0.3, tierPrices["4K"], 1e-9, "4K 分组未配,回落渠道档位价")

	plain := byName["g-plain"]
	require.False(t, plain.ImageRateIndependent)
	require.False(t, plain.VideoRateIndependent)
	require.Len(t, plain.Models, 1)
	pp := plain.Models[0].Pricing
	require.NotNil(t, pp)
	require.Len(t, pp.Intervals, 1, "未配分组图片价:渠道定价原样")
	require.InDelta(t, 0.2, *pp.PerRequestPrice, 1e-9)

	// 合成为克隆,渠道原始定价不被修改
	require.Len(t, channels[0].ModelPricing[0].Intervals, 1)
}

func TestListPlazaGroups_GroupModelImagePricingWinsOverGroupImageTiers(t *testing.T) {
	groupImage1K, groupImage2K, groupImage4K := 0.05, 0.055, 0.06
	model1K, model2K, model4K := 0.05, 0.075, 0.1
	channels := []Channel{{
		ID: 1, Name: "img-ch", Status: StatusActive, GroupIDs: []int64{10},
		ModelPricing: []ChannelModelPricing{{
			Platform:        "openai",
			Models:          []string{"yeahzi-image"},
			BillingMode:     BillingModeImage,
			PerRequestPrice: testPtrFloat64(0.2),
		}},
	}}
	groups := []Group{{
		ID: 10, Name: "g", Platform: "openai", RateMultiplier: 1,
		ImagePrice1K: &groupImage1K, ImagePrice2K: &groupImage2K, ImagePrice4K: &groupImage4K,
		ModelPricing: []ChannelModelPricing{{
			Platform:        "openai",
			Models:          []string{"yeahzi-image"},
			BillingMode:     BillingModeImage,
			PerRequestPrice: testPtrFloat64(0.1),
			Intervals: []PricingInterval{
				{TierLabel: "1K", PerRequestPrice: &model1K},
				{TierLabel: "2K", PerRequestPrice: &model2K},
				{TierLabel: "4K", PerRequestPrice: &model4K},
			},
		}},
	}}

	out, err := newPlazaService(channels, groups, nil).ListGroups(context.Background())
	require.NoError(t, err)
	require.Len(t, out, 1)
	require.Len(t, out[0].Models, 1)
	p := out[0].Models[0].Pricing
	require.Equal(t, BillingModeImage, p.BillingMode)
	require.Len(t, p.Intervals, 3)
	tierPrices := map[string]float64{}
	for _, iv := range p.Intervals {
		require.NotNil(t, iv.PerRequestPrice)
		tierPrices[iv.TierLabel] = *iv.PerRequestPrice
	}
	require.InDelta(t, 0.05, tierPrices["1K"], 1e-9)
	require.InDelta(t, 0.075, tierPrices["2K"], 1e-9)
	require.InDelta(t, 0.1, tierPrices["4K"], 1e-9)
}

func TestListPlazaGroups_GroupModelFlatImagePriceWinsOverGroupImageTiers(t *testing.T) {
	groupPrice := 0.2
	channels := []Channel{{
		ID: 1, Name: "img-ch", Status: StatusActive, GroupIDs: []int64{10},
		ModelPricing: []ChannelModelPricing{{
			Platform: "openai", Models: []string{"gemini-3.1-flash-lite-image"},
			BillingMode: BillingModeImage, PerRequestPrice: testPtrFloat64(0.2),
		}},
	}}
	groups := []Group{{
		ID: 10, Name: "g", Platform: "openai", RateMultiplier: 1,
		ImagePrice1K: &groupPrice,
		ModelPricing: []ChannelModelPricing{{
			Platform: "openai", Models: []string{"gemini-3.1-flash-lite-image"},
			BillingMode: BillingModeImage, PerRequestPrice: testPtrFloat64(0.1),
		}},
	}}

	out, err := newPlazaService(channels, groups, nil).ListGroups(context.Background())
	require.NoError(t, err)
	require.Len(t, out, 1)
	p := out[0].Models[0].Pricing
	require.Equal(t, BillingModeImage, p.BillingMode)
	require.NotNil(t, p.PerRequestPrice)
	require.InDelta(t, 0.1, *p.PerRequestPrice, 1e-9)
	require.Empty(t, p.Intervals, "模型级固定价不应被分组图片档位覆盖")
}

func TestListPlazaGroups_GroupImagePriceIgnoredForNonImageModes(t *testing.T) {
	// token 模式定价不受分组图片价影响。
	imgPrice := 0.02
	channels := []Channel{plazaPricedChannel(1, "ch", []int64{10}, "openai", "gpt-5")}
	groups := []Group{{ID: 10, Name: "g", Platform: "openai", RateMultiplier: 1, ImagePrice1K: &imgPrice}}
	svc := newPlazaService(channels, groups, nil)
	out, err := svc.ListGroups(context.Background())
	require.NoError(t, err)
	require.Len(t, out, 1)
	p := out[0].Models[0].Pricing
	require.NotNil(t, p)
	require.Empty(t, p.Intervals)
	require.NotNil(t, p.InputPrice)
	require.Nil(t, p.PerRequestPrice)
}

func TestListPlazaGroups_RepoErrorsPropagate(t *testing.T) {
	sentinel := errors.New("boom")
	repo := &mockChannelRepository{
		listAllFn: func(ctx context.Context) ([]Channel, error) { return nil, sentinel },
	}
	svc := NewModelPlazaService(repo, &stubGroupRepoForAvailable{}, nil, nil, nil)
	out, err := svc.ListGroups(context.Background())
	require.Nil(t, out)
	require.ErrorIs(t, err, sentinel)

	svc2 := NewModelPlazaService(
		&mockChannelRepository{listAllFn: func(ctx context.Context) ([]Channel, error) { return nil, nil }},
		&stubGroupRepoForAvailable{listActiveErr: sentinel},
		nil, nil, nil,
	)
	out2, err2 := svc2.ListGroups(context.Background())
	require.Nil(t, out2)
	require.ErrorIs(t, err2, sentinel)
}

// newPlazaServiceWithBilling 构造接入计费服务与解析器的广场服务：解析器的渠道服务与广场共用同一份渠道数据。
func newPlazaServiceWithBilling(channels []Channel, groups []Group, groupPlatforms map[int64]string, catalog *PricingService) *ModelPlazaService {
	repo := &mockChannelRepository{
		listAllFn: func(ctx context.Context) ([]Channel, error) { return channels, nil },
		getGroupPlatformsFn: func(ctx context.Context, _ []int64) (map[int64]string, error) {
			return groupPlatforms, nil
		},
	}
	cs := NewChannelService(repo, nil, nil, nil, nil)
	bs := NewBillingService(&config.Config{}, catalog)
	return NewModelPlazaService(repo, &stubGroupRepoForAvailable{activeGroups: groups}, catalog, bs, NewModelPricingResolver(cs, bs))
}

func plazaModelsByName(models []PlazaModel) map[string]PlazaModel {
	out := make(map[string]PlazaModel, len(models))
	for _, m := range models {
		out[m.Name] = m
	}
	return out
}

func TestListGroups_TokenLadderFollowsGroupToggle(t *testing.T) {
	// 同一渠道挂开启/关闭阶梯的两个分组：实付档位随分组开关，官方阶梯不受影响。
	channels := []Channel{{
		ID: 1, Name: "ch", Status: StatusActive, GroupIDs: []int64{10, 20},
		ModelPricing: []ChannelModelPricing{{Platform: PlatformOpenAI, Models: []string{"gpt-5.4"}, BillingMode: BillingModeToken}},
	}}
	groups := []Group{
		{ID: 10, Name: "on", Platform: PlatformOpenAI, RateMultiplier: 1, LongContextPricingEnabled: true},
		{ID: 20, Name: "off", Platform: PlatformOpenAI, RateMultiplier: 2, LongContextPricingEnabled: false},
	}
	svc := newPlazaServiceWithBilling(channels, groups, map[int64]string{10: PlatformOpenAI, 20: PlatformOpenAI},
		newStubPricingServiceFromJSON(t, openAILadderCatalogJSON))
	out, err := svc.ListGroups(context.Background())
	require.NoError(t, err)
	require.Len(t, out, 2)

	on, off := out[0], out[1]
	require.True(t, on.LongContextPricingEnabled)
	require.False(t, off.LongContextPricingEnabled)

	onModel := on.Models[0]
	require.Equal(t, ContextPricingBasisWholeRequest, onModel.LongContextBasis)
	require.Len(t, onModel.Pricing.Intervals, 2)
	require.Equal(t, "≤272K", onModel.Pricing.Intervals[0].TierLabel)
	require.Equal(t, ">272K", onModel.Pricing.Intervals[1].TierLabel)
	require.InDelta(t, 2.5e-6, *onModel.Pricing.InputPrice, 1e-15)
	require.InDelta(t, 5e-6, *onModel.Pricing.Intervals[1].InputPrice, 1e-15)
	require.InDelta(t, 22.5e-6, *onModel.Pricing.Intervals[1].OutputPrice, 1e-15)
	require.InDelta(t, 5e-6, *onModel.Pricing.Intervals[1].CacheWritePrice, 1e-15)
	require.InDelta(t, 0.5e-6, *onModel.Pricing.Intervals[1].CacheReadPrice, 1e-15)

	offModel := off.Models[0]
	require.Empty(t, offModel.LongContextBasis)
	require.Empty(t, offModel.Pricing.Intervals)
	require.InDelta(t, 2.5e-6, *offModel.Pricing.InputPrice, 1e-15)

	for _, m := range []PlazaModel{onModel, offModel} {
		require.NotNil(t, m.OfficialPricing)
		require.Len(t, m.OfficialPricing.Intervals, 2, "官方阶梯不受分组开关影响")
		require.InDelta(t, 5e-6, *m.OfficialPricing.Intervals[1].InputPrice, 1e-15)
		require.InDelta(t, 2.5e-6, *m.OfficialPricing.InputPrice, 1e-15)
	}
}

func TestListGroups_GeminiCatalogLadderShownWholeRequest(t *testing.T) {
	channels := []Channel{{
		ID: 1, Name: "ch", Status: StatusActive, GroupIDs: []int64{10},
		ModelMapping: map[string]map[string]string{PlatformGemini: {"gemini-2.5-pro": "gemini-2.5-pro"}},
	}}
	groups := []Group{{ID: 10, Name: "g", Platform: PlatformGemini, RateMultiplier: 1, LongContextPricingEnabled: true}}
	svc := newPlazaServiceWithBilling(channels, groups, map[int64]string{10: PlatformGemini},
		newStubPricingServiceFromJSON(t, geminiLadderCatalogJSON))
	out, err := svc.ListGroups(context.Background())
	require.NoError(t, err)
	require.Len(t, out, 1)
	m := out[0].Models[0]
	require.Equal(t, ContextPricingBasisWholeRequest, m.LongContextBasis)
	require.Len(t, m.Pricing.Intervals, 2)
	require.Equal(t, "≤200K", m.Pricing.Intervals[0].TierLabel)
	require.Equal(t, ">200K", m.Pricing.Intervals[1].TierLabel)
	require.InDelta(t, 2.5e-6, *m.Pricing.Intervals[1].InputPrice, 1e-15)
	require.InDelta(t, 15e-6, *m.Pricing.Intervals[1].OutputPrice, 1e-15)
	// 官方参考价与实付同源：都来自目录数据的阶梯字段
	require.NotNil(t, m.OfficialPricing)
	require.Len(t, m.OfficialPricing.Intervals, 2)
}

func TestListGroups_GroupTokenCardOverridesChannelPricing(t *testing.T) {
	channels := []Channel{plazaPricedChannel(1, "ch", []int64{10}, PlatformAnthropic, "claude-sonnet-4")}
	groups := []Group{{
		ID: 10, Name: "g", Platform: PlatformAnthropic, RateMultiplier: 1, LongContextPricingEnabled: true,
		ModelPricing: []ChannelModelPricing{{Models: []string{"claude-sonnet-*"}, BillingMode: BillingModeToken, InputPrice: testPtrFloat64(1e-6)}},
	}}
	svc := newPlazaServiceWithBilling(channels, groups, map[int64]string{10: PlatformAnthropic}, nil)
	out, err := svc.ListGroups(context.Background())
	require.NoError(t, err)
	m := out[0].Models[0]
	require.InDelta(t, 1e-6, *m.Pricing.InputPrice, 1e-15, "分组价卡优先于渠道平价")
	require.InDelta(t, 15e-6, *m.Pricing.OutputPrice, 1e-15, "卡未配置的项回落目录价")
	require.Empty(t, m.Pricing.Intervals)
}

func TestListGroups_ImageModelKeepsTierSynthesisWithBilling(t *testing.T) {
	channels := []Channel{{
		ID: 1, Name: "ch", Status: StatusActive, GroupIDs: []int64{10},
		ModelPricing: []ChannelModelPricing{{
			Platform: PlatformOpenAI, Models: []string{"gpt-image-2"}, BillingMode: BillingModeImage,
			PerRequestPrice: testPtrFloat64(0.04),
		}},
	}}
	groups := []Group{{
		ID: 10, Name: "g", Platform: PlatformOpenAI, RateMultiplier: 1, LongContextPricingEnabled: true,
		ImagePrice1K: testPtrFloat64(0.02),
	}}
	svc := newPlazaServiceWithBilling(channels, groups, map[int64]string{10: PlatformOpenAI}, nil)
	out, err := svc.ListGroups(context.Background())
	require.NoError(t, err)
	m := out[0].Models[0]
	require.Equal(t, BillingModeImage, m.Pricing.BillingMode)
	require.Empty(t, m.LongContextBasis)
	require.Len(t, m.Pricing.Intervals, 3)
	require.InDelta(t, 0.02, *m.Pricing.Intervals[0].PerRequestPrice, 1e-12)
	require.InDelta(t, 0.04, *m.Pricing.Intervals[1].PerRequestPrice, 1e-12)
}

func TestListGroups_CatalogMissingStillShowsChannelFlatPricing(t *testing.T) {
	// 目录查不到的模型：计费按渠道平价（未配置项 $0），广场单档展示渠道平价，官方价为空。
	channels := []Channel{plazaPricedChannel(1, "ch", []int64{10}, PlatformAnthropic, "unknown-model-xyz")}
	groups := []Group{{ID: 10, Name: "g", Platform: PlatformAnthropic, RateMultiplier: 1, LongContextPricingEnabled: true}}
	svc := newPlazaServiceWithBilling(channels, groups, map[int64]string{10: PlatformAnthropic}, nil)
	out, err := svc.ListGroups(context.Background())
	require.NoError(t, err)
	m := out[0].Models[0]
	require.NotNil(t, m.Pricing)
	require.InDelta(t, 3e-6, *m.Pricing.InputPrice, 1e-15)
	require.Empty(t, m.Pricing.Intervals)
	require.Nil(t, m.Pricing.CacheWritePrice, "目录无价且渠道未配置 → 无价")
	require.Nil(t, m.OfficialPricing)
}

func TestListGroups_TimePricingPassthrough(t *testing.T) {
	channels := []Channel{{
		ID: 1, Name: "ch", Status: StatusActive, GroupIDs: []int64{10},
		ModelPricing: []ChannelModelPricing{{
			Platform: PlatformDeepseek, Models: []string{"deepseek-chat"}, BillingMode: BillingModeToken,
			InputPrice: testPtrFloat64(0.28e-6), OutputPrice: testPtrFloat64(0.42e-6),
			TimePricing: &ChannelTimePricing{Timezone: "Asia/Shanghai", Periods: []ChannelTimePricingPeriod{
				{StartTime: "00:30", EndTime: "08:30", Multiplier: 0.5},
			}},
		}},
	}}
	groups := []Group{{ID: 10, Name: "cn", Platform: PlatformDeepseek, RateMultiplier: 1, LongContextPricingEnabled: true}}
	svc := newPlazaServiceWithBilling(channels, groups, map[int64]string{10: PlatformDeepseek}, nil)
	out, err := svc.ListGroups(context.Background())
	require.NoError(t, err)
	m := out[0].Models[0]
	require.NotNil(t, m.TimePricing)
	require.Equal(t, "Asia/Shanghai", m.TimePricing.Timezone)
	require.Len(t, m.TimePricing.Periods, 1)
	require.InDelta(t, 0.5, m.TimePricing.Periods[0].Multiplier, 1e-12)
	// 展示单价为标准时段价
	require.InDelta(t, 0.28e-6, *m.Pricing.InputPrice, 1e-15)
}
