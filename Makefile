.PHONY: build build-backend build-frontend test test-backend test-frontend test-frontend-critical

FRONTEND_CRITICAL_VITEST := \
	src/api/__tests__/settings.authSourceDefaults.spec.ts \
	src/components/account/__tests__/AccountUsageCell.spec.ts \
	src/components/account/__tests__/OllamaCloudUsageCell.spec.ts \
	src/components/account/__tests__/credentialsBuilder.cnAdaptive.spec.ts \
	src/views/admin/__tests__/ChannelMonitorView.grok.spec.ts \
	src/views/admin/__tests__/channelPlatformOptions.spec.ts \
	src/api/__tests__/codex.spec.ts \
	src/utils/__tests__/ccswitchImport.spec.ts \
	src/components/keys/__tests__/UseKeyModal.spec.ts \
	src/utils/__tests__/codexCatalogConfig.spec.ts \
	src/utils/__tests__/accountTextProbe.pool.spec.ts \
	src/composables/__tests__/useAccountQuickTestSession.spec.ts \
	src/composables/__tests__/useAccountTextBatch.lifecycle.spec.ts \
	src/composables/__tests__/useManualWhitelistRun.spec.ts \
	src/utils/__tests__/accountTestEditPatch.spec.ts \
	src/components/video/__tests__/videoSpecDisplay.spec.ts \
	src/components/video/__tests__/VideoModelSpecsTable.spec.ts \
	src/views/admin/__tests__/VideoTasksView.spec.ts \
	src/components/modelPlaza/__tests__/PlazaModelPricingTable.spec.ts \
	src/components/modelPlaza/__tests__/PlazaGroupSection.spec.ts \
	src/components/admin/usage/__tests__/RunningRequestsPanel.spec.ts \
	src/components/admin/usage/__tests__/UsageCleanupDialog.spec.ts \
	src/components/admin/usage/__tests__/UsageCleanupPreview.spec.ts \
	src/views/__tests__/KeyUsageView.spec.ts \
	src/router/__tests__/payment-result-title.spec.ts \
	src/views/admin/ops/components/__tests__/OpsConcurrencyCard.running.spec.ts \
	src/components/admin/settings/__tests__/AdminAccessKeysSettings.spec.ts \
	src/components/admin/settings/__tests__/AdminAccessKeysSettings.i18n.spec.ts \
	src/api/__tests__/admin.groups.options.spec.ts \
	src/views/admin/__tests__/AnnouncementsView.spec.ts \
	src/components/account/__tests__/BulkEditAccountModal.spec.ts \
	src/components/account/__tests__/TempUnschedStatusModal.spec.ts \
	src/components/account/__tests__/longContextBilling.spec.ts \
	src/components/admin/__tests__/AdminGroupPicker.spec.ts \
	src/components/common/__tests__/GroupBadge.iconPlatform.spec.ts \
	src/components/common/__tests__/GroupBadge.content.spec.ts \
	src/components/common/__tests__/GroupOptionItem.spec.ts \
	src/components/common/__tests__/GroupSelector.spec.ts \
	src/components/common/__tests__/Select.spec.ts \
	src/components/common/__tests__/Select.groupSearch.spec.ts \
	src/components/common/__tests__/disabledSelectors.spec.ts \
	src/features/channel-monitor-v2/__tests__/FilterMultiSelect.groupSelection.spec.ts \
	src/components/admin/user/__tests__/UserAllowedGroupsModal.spec.ts \
	src/components/admin/user/__tests__/UserApiKeysModal.spec.ts \
	src/components/charts/__tests__/EndpointDistributionChart.spec.ts \
	src/components/charts/__tests__/ModelDistributionChart.spec.ts \
	src/composables/__tests__/useCacheHitRateDefaultRange.spec.ts \
	src/features/channel-monitor-v2/__tests__/MonitorSettingsPanel.spec.ts \
	src/features/prompt-audit/__tests__/PromptAuditView.spec.ts \
	src/stores/__tests__/adminSettings.cacheHitRate.spec.ts \
	src/views/admin/__tests__/AccountsView.bulkEdit.spec.ts \
	src/views/admin/__tests__/AccountsView.priorityColumn.spec.ts \
	src/views/admin/__tests__/AccountsView.schedulerScore.spec.ts \
	src/views/admin/__tests__/AccountsView.selectAllResults.spec.ts \
	src/views/admin/__tests__/AccountsView.sparkShadow.spec.ts \
	src/views/admin/__tests__/AccountsView.usageWindowsHint.spec.ts \
	src/views/admin/__tests__/ChannelsView.bedrockCompat.spec.ts \
	src/views/admin/__tests__/ChannelsView.exposeResponseModel.spec.ts \
	src/views/admin/__tests__/ChannelsView.modelSync.spec.ts \
	src/views/admin/__tests__/ChannelsView.ultrafastPricing.spec.ts \
	src/views/admin/__tests__/ChannelsView.videoReadBridge.spec.ts \
	src/views/admin/__tests__/ChannelsView.webSearchEmulation.spec.ts \
	src/views/admin/__tests__/RedeemView.batchUpdate.spec.ts \
	src/views/admin/__tests__/RiskControlView.spec.ts \
	src/views/admin/__tests__/SubscriptionsView.bulkActions.spec.ts \
	src/views/admin/__tests__/SubscriptionsView.userUsageLink.spec.ts \
	src/views/admin/__tests__/UsersView.groupDisplay.spec.ts \
	src/views/admin/ops/components/__tests__/OpsAlertRulesCard.duration.spec.ts \
	src/views/admin/orders/__tests__/AdminPaymentPlansView.spec.ts \
	src/views/admin/orders/__tests__/PlanEditDialog.spec.ts \
	src/features/guide/__tests__/GuideHost.spec.ts \
	src/features/guide/__tests__/GuideSettingsCard.spec.ts \
	src/features/guide/__tests__/QuickStartArticle.spec.ts \
	src/features/guide/__tests__/attention.spec.ts \
	src/features/guide/__tests__/businessEvents.spec.ts \
	src/features/guide/__tests__/config.spec.ts \
	src/features/guide/__tests__/controller.spec.ts \
	src/features/guide/__tests__/driver.spec.ts \
	src/features/guide/__tests__/flow.spec.ts \
	src/features/guide/__tests__/integrationSurface.spec.ts \
	src/features/guide/__tests__/quickStartContent.spec.ts \
	src/features/guide/__tests__/registration.spec.ts \
	src/features/guide/__tests__/sharedComponents.contract.spec.ts \
	src/features/guide/__tests__/steps.spec.ts \
	src/features/guide/__tests__/tourSession.spec.ts \
	src/views/auth/__tests__/RegisterView.spec.ts \
	src/components/auth/__tests__/PendingOAuthCreateAccountForm.spec.ts \
	src/views/auth/__tests__/EmailVerifyView.spec.ts \
	src/views/user/__tests__/CustomPageView.spec.ts \
	src/features/canvas/__tests__/connection.spec.ts \
	src/features/canvas/__tests__/groupDiscovery.spec.ts \
	src/features/canvas/__tests__/groupHost.spec.ts \
	src/views/user/__tests__/UserOrdersView.guide.spec.ts \
	src/components/common/__tests__/DataTable.spec.ts \
	src/components/common/__tests__/ProxySelector.testing.spec.ts \
	src/views/admin/__tests__/ProxiesView.filters.spec.ts \
	src/components/common/__tests__/AdminColumnLayout.spec.ts \
	src/components/common/__tests__/AdminColumnLayoutCoverage.spec.ts \
	src/views/admin/ops/components/__tests__/OpsAlertEventsCard.pagination.spec.ts \
	src/components/layout/__tests__/TablePageLayout.spec.ts \
	src/composables/__tests__/useSwipeSelect.spec.ts \
	src/components/layout/__tests__/AppSidebar.spec.ts \
	src/components/layout/__tests__/AppSidebar.interaction.spec.ts \
	src/router/__tests__/feature-access.spec.ts \
	src/utils/__tests__/featureFlags.spec.ts \
	src/i18n/__tests__/localeKeyCompleteness.spec.ts \
	src/api/__tests__/client.spec.ts \
	src/api/__tests__/tokenRefresh.spec.ts \
	src/api/__tests__/keys.bulkUpdate.spec.ts \
	src/composables/__tests__/useModelWhitelist.spec.ts \
	src/components/account/__tests__/OpenAIReferralCell.spec.ts \
	src/components/account/__tests__/OpenAIReferralCell.transport.spec.ts \
	src/components/account/__tests__/OpenAIQuotaResetCell.spark_shadow.spec.ts \
	src/constants/__tests__/platforms.spec.ts \
	src/components/account/__tests__/credentialsBuilder.platformCatalog.spec.ts \
	src/components/account/__tests__/CNProviderQuotaCell.spec.ts \
	src/components/account/__tests__/CreateAccountModal.spec.ts \
	src/components/account/__tests__/UpstreamBillingRateCell.spec.ts \
	src/utils/__tests__/upstreamBillingProjection.spec.ts \
	src/components/account/__tests__/EditAccountModal.spec.ts \
	src/components/account/__tests__/openaiServiceTierBilling.spec.ts \
	src/components/account/__tests__/VideoBillingEvidenceProfileField.spec.ts \
	src/components/account/__tests__/AccountQuickModelTest.spec.ts \
	src/components/account/__tests__/ModelWhitelistSelector.spec.ts \
	src/components/admin/group/__tests__/ReasoningEffortPolicyFields.spec.ts \
	src/views/admin/__tests__/groupsReasoningEffort.spec.ts \
	src/components/admin/account/__tests__/AccountTestModal.spec.ts \
	src/components/admin/account/__tests__/AccountActionMenu.spark_shadow.spec.ts \
	src/components/admin/account/__tests__/ScheduledTestsPanel.results.spec.ts \
	src/components/account/__tests__/credentialsBuilder.spec.ts \
	src/components/account/__tests__/OpenCodeGoProtocolRulesEditor.spec.ts \
	src/components/keys/__tests__/BulkEditKeysModal.spec.ts \
	src/components/admin/user/__tests__/UserPlatformQuotaModal.spec.ts \
	src/components/admin/user/__tests__/UserInviterManagement.spec.ts \
	src/api/__tests__/admin.inviterResponses.spec.ts \
	src/views/user/__tests__/KeysView.spec.ts \
	src/api/__tests__/channelMonitorV2.spec.ts \
	src/views/auth/__tests__/LinuxDoCallbackView.spec.ts \
	src/views/auth/__tests__/OidcCallbackView.spec.ts \
	src/views/auth/__tests__/OAuthCallbackView.spec.ts \
	src/views/auth/__tests__/DingTalkRegistrationIP.spec.ts \
	src/views/auth/__tests__/WechatCallbackView.spec.ts \
	src/views/user/__tests__/PaymentView.spec.ts \
	src/views/user/__tests__/PaymentResultView.spec.ts \
	src/views/user/__tests__/ChannelStatusView.mode.spec.ts \
	src/components/user/profile/__tests__/ProfileInfoCard.spec.ts \
	src/components/user/profile/__tests__/ProfileBalanceNotifyCard.spec.ts \
	src/views/user/__tests__/ProfileView.spec.ts \
	src/components/user/profile/__tests__/ProfileIdentityBindingsSection.spec.ts \
	src/views/admin/__tests__/SettingsView.spec.ts \
	src/views/auth/__tests__/MCPLoginRedirect.spec.ts \
	src/views/user/__tests__/AutoConnectView.spec.ts \
	src/router/__tests__/auto-connect.spec.ts \
	src/views/admin/settings/__tests__/UserAccountBlockSettings.spec.ts \
	src/views/admin/ops/components/__tests__/OpsErrorLogTable.blockAccount.spec.ts \
	src/components/admin/usage/__tests__/UsageTable.spec.ts \
	src/components/admin/settings/__tests__/AutoUpstreamCooldownCard.spec.ts \
	src/components/admin/settings/__tests__/UpstreamFailureRulesCard.spec.ts \
	src/components/admin/settings/__tests__/GlobalAccessIPBlacklistEditor.spec.ts \
	src/views/admin/__tests__/UsersView.spec.ts \
	src/components/user/__tests__/PlatformUsageBreakdown.spec.ts \
	src/views/admin/__tests__/DashboardView.spec.ts \
	src/views/admin/__tests__/GroupsView.displayOrder.spec.ts \
	src/views/admin/__tests__/GroupsView.deletion.spec.ts \
	src/components/admin/group/__tests__/GroupModelTestModal.spec.ts \
	src/api/__tests__/admin.groups.displayOrder.spec.ts \
	src/components/common/__tests__/Select.keyboard.spec.ts \
	src/utils/__tests__/adminRecentRange.spec.ts \
	src/views/admin/__tests__/UsageView.spec.ts \
	src/views/admin/__tests__/AccountsView.lite.spec.ts \
	src/views/admin/__tests__/AccountsView.cacheHitRate.spec.ts \
	src/components/admin/usage/__tests__/UsageStatsCards.spec.ts \
	src/views/admin/ops/components/__tests__/OpsErrorDetailModal.spec.ts \
	src/views/admin/ops/components/__tests__/OpsErrorLogTable.spec.ts \
	src/views/admin/ops/utils/__tests__/adminErrorExplanation.spec.ts \
	src/components/user/__tests__/UserErrorDetailModal.spec.ts \
	src/i18n/__tests__/opsLocaleKeys.spec.ts \
	src/components/account/__tests__/AccountScheduleTimer.spec.ts \
	src/components/account/__tests__/AccountStatusIndicator.spec.ts \
	src/components/account/__tests__/AccountAvoidancePopover.spec.ts \
	src/components/account/__tests__/AccountTodayStatsCell.spec.ts \
	src/api/__tests__/accounts.scheduleTimer.spec.ts \
	src/api/__tests__/accounts.apiKeySuffix.spec.ts \
	src/components/admin/usage/__tests__/UsageFilters.spec.ts \
	src/components/admin/usage/__tests__/AccountPerformancePanel.spec.ts \
	src/views/admin/ops/components/__tests__/OpsOpenAITokenStatsCard.spec.ts \
	src/composables/__tests__/useAdminUserHistory.spec.ts \
	src/views/admin/ops/__tests__/OpsDashboard.spec.ts \
	src/views/admin/ops/components/__tests__/OpsErrorRecordsPanel.interactions.spec.ts \
	src/views/admin/ops/components/__tests__/OpsRequestDetailsModal.spec.ts \
	src/components/admin/dashboard/__tests__/AdminDashboardUserRanking.spec.ts \
	src/components/admin/dashboard/__tests__/AdminDashboardGroupCacheRate.spec.ts \
	src/components/charts/__tests__/TokenUsageTrend.spec.ts \
	src/views/user/__tests__/UsageView.spec.ts \
	src/views/user/__tests__/MyVideosView.spec.ts \
	src/views/admin/__tests__/BackupView.spec.ts \
	src/components/charts/__tests__/GroupDistributionChart.spec.ts \
	src/views/admin/__tests__/GroupsView.columnSettings.spec.ts \
	src/features/channel-monitor-v2/__tests__/RelayPulseMatrix.spec.ts \
	src/features/channel-monitor-v2/__tests__/MonitorTrendChart.spec.ts \
	src/views/user/__tests__/ChannelStatusV2View.cacheRate.spec.ts \
	src/features/channel-monitor-v2/__tests__/designSystem.structure.spec.ts \
	src/features/channel-monitor-v2/__tests__/monitorFormat.spec.ts \
	src/features/channel-monitor-v2/__tests__/monitorZoom.spec.ts \
	src/components/admin/channel/__tests__/PricingEntryCard.modelDefaultPrice.spec.ts \
	src/views/admin/__tests__/GroupsView.compositePlatforms.spec.ts \
	src/components/admin/channel/__tests__/PricingEntryCard.videoMode.spec.ts \
	src/components/admin/channel/__tests__/VideoRelayRules.spec.ts \
	src/components/account/__tests__/VideoRelaySettings.spec.ts \
	src/components/account/__tests__/VideoRelayBulk.spec.ts \
	src/components/account/__tests__/VideoRelayCostImport.spec.ts \
	src/components/admin/channel/__tests__/IntervalRow.spec.ts \
	src/views/admin/__tests__/VideoTasksView.spec.ts \
	src/views/admin/__tests__/ChannelsView.mappingOrder.spec.ts \
	src/views/admin/__tests__/GroupsView.routingOrder.spec.ts \
	src/utils/__tests__/checkinCalendar.spec.ts \
	src/utils/__tests__/captchaScenes.spec.ts \
	src/utils/__tests__/dashboardMetrics.spec.ts \
	src/utils/__tests__/profileRedesign.spec.ts \
	src/composables/__tests__/useDashboardCheckin.redesign.spec.ts \
	src/components/user/profile/__tests__/ProfileAvatarCard.spec.ts \
	src/components/user/profile/__tests__/ProfileRechargeRecords.spec.ts \
	src/components/user/profile/__tests__/ProfileCheckinRecords.spec.ts \
	src/components/plugins/__tests__/PluginHost.navigation.spec.ts \
	src/router/__tests__/ops-scroll.spec.ts \
	src/components/user/dashboard/__tests__/DashboardModelCard.spec.ts \
	src/components/user/dashboard/__tests__/DashboardTrendCard.spec.ts \
	src/components/user/dashboard/__tests__/UserDashboardQuickStart.spec.ts \
	src/components/user/dashboard/__tests__/UserDashboardCheckin.spec.ts \
	src/views/admin/__tests__/CheckinView.spec.ts \
	src/views/admin/__tests__/UsersView.routeSearch.spec.ts \
	src/stores/__tests__/auth.spec.ts \
	src/views/user/__tests__/DashboardView.spec.ts \
	src/components/user/dashboard/__tests__/UserDashboardStats.spec.ts \
	src/components/__tests__/TurnstileWidget.spec.ts \
	src/components/__tests__/AliyunCaptchaWidget.spec.ts \
	src/components/__tests__/TencentCaptchaGate.spec.ts

# 一键编译前后端
build: build-backend build-frontend

# 编译后端（复用 backend/Makefile）
build-backend:
	@$(MAKE) -C backend build

# 编译前端（需要已安装依赖）
build-frontend:
	@pnpm --dir frontend run build

# 运行测试（后端 + 前端）
test: test-backend test-frontend

test-backend:
	@$(MAKE) -C backend test

test-frontend:
	@pnpm --dir frontend run lint:check
	@pnpm --dir frontend run typecheck
	@$(MAKE) test-frontend-critical

test-frontend-critical:
	@pnpm --dir frontend exec vitest run $(FRONTEND_CRITICAL_VITEST)
