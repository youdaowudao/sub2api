//go:build integration && red_old

package repository

import (
	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
)

// RED compiles the same business tests against the old constructor, which
// predates only the BillingService argument. The callers pass nil for it.
func newAdminServiceForTest(
	cfg *config.Config,
	userRepo service.UserRepository,
	groupRepo service.AdminGroupRepository,
	accountRepo service.AdminAccountRepository,
	proxyRepo service.ProxyRepository,
	apiKeyRepo service.APIKeyRepository,
	redeemCodeRepo service.RedeemCodeRepository,
	userGroupRateRepo service.UserGroupRateRepository,
	userRPMCache service.UserRPMCache,
	billingCacheService *service.BillingCacheService,
	proxyProber service.ProxyExitInfoProber,
	proxyLatencyCache service.ProxyLatencyCache,
	authCacheInvalidator service.APIKeyAuthCacheInvalidator,
	entClient *dbent.Client,
	settingService *service.SettingService,
	defaultSubAssigner service.DefaultSubscriptionAssigner,
	userSubRepo service.UserSubscriptionRepository,
	privacyClientFactory service.PrivacyClientFactory,
	runtimeBlocker service.AccountRuntimeBlocker,
	affiliateService *service.AffiliateService,
	compositeRouteRepo service.CompositeModelRouteRepository,
	compositeResolver *service.CompositeRouteResolver,
	channelCacheInvalidator service.ChannelCacheInvalidator,
	billingService *service.BillingService,
	userPlatformQuotaRepo service.UserPlatformQuotaRepository,
) service.AdminService {
	return service.NewAdminService(
		cfg,
		userRepo,
		groupRepo,
		accountRepo,
		proxyRepo,
		apiKeyRepo,
		redeemCodeRepo,
		userGroupRateRepo,
		userRPMCache,
		billingCacheService,
		proxyProber,
		proxyLatencyCache,
		authCacheInvalidator,
		entClient,
		settingService,
		defaultSubAssigner,
		userSubRepo,
		privacyClientFactory,
		runtimeBlocker,
		affiliateService,
		compositeRouteRepo,
		compositeResolver,
		channelCacheInvalidator,
		userPlatformQuotaRepo,
	)
}
