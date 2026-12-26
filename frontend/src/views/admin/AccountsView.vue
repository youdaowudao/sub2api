<template>
  <AppLayout>
    <TablePageLayout class="account-page-layout">
      <template #filters>
        <VideoPriceWarnings :warnings="videoPriceWarnings" :replayed="videoPriceReplayed" :total="videoPriceWarningTotal" :truncated="videoPriceTruncated" @close="clearVideoPriceWarnings" />
        <div class="flex flex-wrap items-center gap-2" :inert="listPreparationPending" :aria-busy="listPreparationPending">
          <AccountTableFilters
            v-model:searchQuery="params.search"
            :filters="params"
            :groups="groups"
            :group-options-loading="groupOptionsLoading" :group-options-error="groupOptionsError" @retry-groups="loadGroups"
            :default-group="defaultGroup" :located="!!locatedAccountID" :disabled="listPreparationPending"
            @set-default-group="setDefaultGroup"
            @update:filters="(newFilters) => Object.assign(params, newFilters)"
            @change="debouncedReload"
            @update:searchQuery="debouncedReload"
          >
            <template #group-status>
              <button
                v-if="isColumnVisible('capacity') && actualGroupID(params.group)"
                data-testid="account-group-running-count"
                class="btn btn-secondary btn-sm shrink-0 whitespace-nowrap"
                type="button"
                :disabled="!currentRunningSample || !Number.isFinite(currentRunningSample.server)"
                :title="t('admin.running.groupCurrent')"
                @click="openAccountRunning()"
              >{{ t('admin.accounts.runningNow', { count: currentRunningSample?.count ?? '—' }) }}</button>
            </template>
          </AccountTableFilters>
          <div class="flex items-center gap-2">
            <span class="shrink-0 text-sm">{{ t('admin.usageTableStats.time') }}</span>
            <Select :model-value="statsPreset" :options="statsPresets" :disabled="listPreparationPending"
              :aria-label="t('admin.usageTableStats.time')" class="w-40" data-testid="account-stats-time"
              @change="changeStatsTime" />
          </div>
          <AccountTableActions @create="showCreate = true">
            <template #after>
              <!-- Auto Refresh Dropdown -->
              <div class="relative" ref="autoRefreshDropdownRef">
                <button
                  @click="
                    showAutoRefreshDropdown = !showAutoRefreshDropdown;
                    showAccountToolsDropdown = false
                  "
                  type="button"
                  class="btn btn-secondary btn-sm min-h-9"
                  data-testid="account-refresh-trigger"
                  :title="t('common.refresh')"
                  :aria-expanded="showAutoRefreshDropdown"
                >
                  <Icon name="refresh" size="sm" :class="[autoRefreshEnabled ? 'animate-spin' : '']" />
                  <span>{{ t('common.refresh') }}</span>
                  <Icon name="chevronDown" size="xs" aria-hidden="true" />
                </button>
                <div
                  v-if="showAutoRefreshDropdown"
                  class="absolute left-0 z-50 mt-2 w-56 rounded-lg border border-gray-200 bg-white shadow-lg dark:border-dark-700 dark:bg-dark-800 sm:left-auto sm:right-0"
                >
                  <div class="p-2" @keydown.esc.stop="showAutoRefreshDropdown = false">
                    <button
                      type="button"
                      class="account-tools-menu-item"
                      data-test="manual-refresh"
                      :disabled="loading"
                      @click="showAutoRefreshDropdown = false; handleManualRefresh()"
                    >{{ t('common.refresh') }}</button>
                    <div class="my-1 border-t border-gray-100 dark:border-dark-700"></div>
                    <div class="px-3 py-1 text-xs text-gray-500 dark:text-gray-400">
                      <span v-if="autoRefreshEnabled">{{ t('admin.accounts.autoRefreshCountdown', { seconds: autoRefreshCountdown }) }}</span>
                      <span v-else>{{ t('admin.running.paused') }}</span>
                      <div v-if="avoidanceSample?.collected_at">{{ t('admin.accounts.avoidance.sample', { time: new Date(avoidanceSample.collected_at).toLocaleTimeString() }) }}</div>
                      <div v-if="avoidanceConfirmed">{{ t('admin.accounts.avoidance.confirmed', { time: new Date(avoidanceConfirmed).toLocaleTimeString() }) }}</div>
                      <div v-if="!avoidanceSample?.available" class="text-amber-700 dark:text-amber-300">{{ t('admin.accounts.avoidance.' + (avoidanceSample?.reason === 'not_authorized' ? 'deniedHint' : 'missing')) }}</div>
                      <template v-if="isColumnVisible('capacity') && currentRunningSample">
                        <div>{{ t('admin.running.updatedAt', { time: currentRunningSample.updated }) }}</div>
                        <div v-if="!Number.isFinite(currentRunningSample.server)">{{ t('admin.running.unavailable') }}</div>
                      </template>
                    </div>
                    <button
                      type="button"
                      @click="setAutoRefreshEnabled(!autoRefreshEnabled)"
                      class="flex w-full items-center justify-between rounded-md px-3 py-2 text-sm text-gray-700 hover:bg-gray-100 dark:text-gray-200 dark:hover:bg-dark-700"
                    >
                      <span>{{ t('admin.accounts.enableAutoRefresh') }}</span>
                      <Icon v-if="autoRefreshEnabled" name="check" size="sm" class="text-primary-500" />
                    </button>
                    <div class="my-1 border-t border-gray-100 dark:border-dark-700"></div>
                    <button
                      v-for="sec in autoRefreshIntervals"
                      :key="sec"
                      @click="setAutoRefreshInterval(sec)"
                      class="flex w-full items-center justify-between rounded-md px-3 py-2 text-sm text-gray-700 hover:bg-gray-100 dark:text-gray-200 dark:hover:bg-dark-700"
                    >
                      <span>{{ autoRefreshIntervalLabel(sec) }}</span>
                      <Icon v-if="autoRefreshIntervalSeconds === sec" name="check" size="sm" class="text-primary-500" />
                    </button>
                  </div>
                </div>
              </div>

              <!-- More Tools Dropdown -->
              <div class="relative" ref="accountToolsDropdownRef">
                <button
                  ref="accountToolsTriggerRef"
                  @click="toggleAccountToolsDropdown"
                  type="button"
                  class="btn btn-secondary btn-sm min-h-9"
                  data-testid="account-tools-trigger"
                  :title="t('admin.accounts.moreActions')"
                  :aria-expanded="showAccountToolsDropdown"
                >
                  <span>{{ t('common.more') }}</span>
                  <Icon name="chevronDown" size="xs" aria-hidden="true" />
                </button>
                <Teleport to="body">
                  <div
                    v-if="showAccountToolsDropdown"
                    ref="accountToolsMenuRef"
                    class="fixed z-[9999] origin-top-right overflow-hidden rounded-lg border border-gray-200 bg-white shadow-xl dark:border-dark-700 dark:bg-dark-800"
                    :style="accountToolsDropdownStyle"
                    @click.stop
                    @keydown.esc.stop="closeAccountToolsDropdown(); accountToolsTriggerRef?.focus()"
                  >
                    <div class="overflow-y-auto p-2" :style="{ maxHeight: `${accountToolsDropdownPosition.maxHeight}px` }">
                      <button
                        v-if="!bulkActionsUnavailable && pagination.total > 0"
                        type="button"
                        class="account-tools-menu-item"
                        data-testid="account-bulk-edit-filtered"
                        @click="closeAccountToolsDropdown(); openBulkEditFiltered()"
                      >{{ t('admin.accounts.filteredBulkUpdate', { count: pagination.total }) }}</button>
                      <div class="px-2 py-2">
                        <div class="text-xs font-semibold uppercase tracking-wide text-gray-400 dark:text-gray-500">
                          {{ t('admin.accounts.dataActions') }}
                        </div>
                      </div>
                      <button class="account-tools-menu-item" @click="openSyncFromCrs">
                        <span class="account-tools-menu-icon bg-blue-50 text-blue-600 dark:bg-blue-900/30 dark:text-blue-300">
                          <Icon name="sync" size="sm" />
                        </span>
                        <span class="flex-1 text-left">{{ t('admin.accounts.syncFromCrs') }}</span>
                      </button>
                      <button class="account-tools-menu-item" @click="openImportData">
                        <span class="account-tools-menu-icon bg-emerald-50 text-emerald-600 dark:bg-emerald-900/30 dark:text-emerald-300">
                          <Icon name="upload" size="sm" />
                        </span>
                        <span class="flex-1 text-left">{{ t('admin.accounts.dataImport') }}</span>
                      </button>
                      <button class="account-tools-menu-item" @click="openExportDataDialogFromMenu">
                        <span class="account-tools-menu-icon bg-violet-50 text-violet-600 dark:bg-violet-900/30 dark:text-violet-300">
                          <Icon name="download" size="sm" />
                        </span>
                        <span class="flex-1 text-left">
                          {{ selIds.length ? t('admin.accounts.dataExportSelected') : t('admin.accounts.dataExport') }}
                        </span>
                        <span
                          v-if="selIds.length"
                          class="rounded-full bg-primary-100 px-2 py-0.5 text-xs font-medium text-primary-700 dark:bg-primary-900/40 dark:text-primary-300"
                        >
                          {{ t('admin.accounts.selectedCount', { count: selIds.length }) }}
                        </span>
                      </button>

                      <div class="my-2 border-t border-gray-100 dark:border-dark-700"></div>
                      <div class="px-2 py-2">
                        <div class="text-xs font-semibold uppercase tracking-wide text-gray-400 dark:text-gray-500">
                          {{ t('admin.accounts.toolActions') }}
                        </div>
                      </div>
                      <button class="account-tools-menu-item" @click="openErrorPassthrough">
                        <span class="account-tools-menu-icon bg-amber-50 text-amber-600 dark:bg-amber-900/30 dark:text-amber-300">
                          <Icon name="shield" size="sm" />
                        </span>
                        <span class="flex-1 text-left">{{ t('admin.errorPassthrough.title') }}</span>
                      </button>
                      <button class="account-tools-menu-item" @click="openTLSFingerprintProfiles">
                        <span class="account-tools-menu-icon bg-slate-100 text-slate-600 dark:bg-slate-700 dark:text-slate-200">
                          <Icon name="lock" size="sm" />
                        </span>
                        <span class="flex-1 text-left">{{ t('admin.tlsFingerprintProfiles.title') }}</span>
                      </button>

                      <div class="my-2 border-t border-gray-100 dark:border-dark-700"></div>
                      <div class="px-2 py-2">
                        <div class="flex items-center justify-between gap-3">
                          <span class="text-xs font-semibold uppercase tracking-wide text-gray-400 dark:text-gray-500">
                            {{ t('admin.accounts.viewColumns') }}
                          </span>
                          <Icon name="grid" size="sm" class="text-gray-400" />
                        </div>
                        <button type="button" class="mt-2 text-xs text-primary-600 dark:text-primary-400" @click="dataTableRef?.resetLayout()">{{ t('common.resetColumnLayout') }}</button>
                      </div>
                      <div class="grid grid-cols-1 gap-1">
                        <button
                          v-for="col in toggleableColumns"
                          :key="col.key"
                          @click="toggleColumn(col.key)"
                          class="flex w-full items-center justify-between rounded-md px-3 py-2 text-sm text-gray-700 transition-colors hover:bg-gray-100 dark:text-gray-200 dark:hover:bg-dark-700"
                        >
                          <span class="truncate">{{ col.label }}</span>
                          <Icon v-if="isColumnVisible(col.key)" name="check" size="sm" class="text-primary-500" />
                        </button>
                      </div>
                    </div>
                  </div>
                </Teleport>
              </div>
            </template>
          </AccountTableActions>
        </div>
        <p v-if="isColumnVisible('capacity') && currentRunningSample?.failed" role="status" class="mt-1 text-xs text-amber-700 dark:text-amber-400">
          {{ t('admin.running.refreshFailed') }} {{ currentRunningSample.updated }}
        </p>
        <div
          v-if="hasPendingListSync"
          class="mt-2 flex items-center justify-between rounded-lg border border-amber-200 bg-amber-50 px-3 py-2 text-sm text-amber-800 dark:border-amber-700/40 dark:bg-amber-900/20 dark:text-amber-200"
        >
          <span>{{ t('admin.accounts.listPendingSyncHint') }}</span>
          <button
            class="btn btn-secondary px-2 py-1 text-xs"
            @click="syncPendingListChanges"
          >
            {{ t('admin.accounts.listPendingSyncAction') }}
          </button>
        </div>
      </template>
      <template #table>
        <div v-if="locatedAccountID" class="mb-2 flex items-center gap-2 text-sm">
          <span>{{ t('admin.accounts.locatedAccount', { id: locatedAccountID }) }}</span>
          <button class="btn btn-secondary btn-sm" type="button" @click="clearLocatedAccount">{{ t('common.clear') }}</button>
          <span v-if="locatedAccountMissing" class="text-gray-500">{{ t('admin.accounts.locateMissing') }}</span>
        </div>
        <AccountBulkActionsBar v-if="!bulkActionsUnavailable && selIds.length"
          :selected-ids="selIds"
          :schedule-busy="selIds.some(isScheduleOperationPending)"
          :total-results="pagination.total"
          :selecting-all="selectingAllResults"
          :all-results-selected="allResultsSelected"
          @delete="handleBulkDelete"
          @reset-status="handleBulkResetStatus"
          @refresh-token="handleBulkRefreshToken"
          @probe-upstream-billing="handleBulkProbeUpstreamBilling"
          @edit-selected="openBulkEditSelected"
          @clear="clearSelection"
          @select-page="selectPage"
          @select-all-results="handleSelectAllResults"
          @toggle-schedulable="handleBulkToggleSchedulable"
        />
        <div ref="accountTableRef" class="flex min-h-0 flex-1 flex-col overflow-hidden" :aria-busy="listPreparationPending || loading" :inert="listPreparationPending || loading && accounts.length > 0">
        <div v-if="!isDesktopViewport && isColumnVisible('cache_hit_rate')" class="flex px-2 py-1">
          <AccountTableSortMenu
            :label="t('admin.accounts.columns.cacheHitRate')"
            :options="cacheInfoOptions"
            :detail="statsWindowLabel"
            :warning="windowStatsError || ''"
          />
        </div>
        <p v-if="statsScopeLabel" class="px-3 py-1 text-xs text-gray-500">{{ statsScopeLabel }}</p>
        <div v-if="metricListError || windowStatsError" role="alert" class="flex items-center gap-2 px-3 py-2 text-sm text-rose-600">
          <span>{{ t('admin.usageTableStats.failed', { range: statsPresetLabel }) }} {{ metricListError || windowStatsError }}</span>
          <button type="button" class="btn btn-secondary btn-sm" :disabled="loading || windowStatsLoading"
            data-testid="retry-account-stats" @click="retryWindowStats">{{ t('common.retry') }}</button>
        </div>
        <DataTable admin-layout-key="accounts"
          class="accounts-table"
          ref="dataTableRef"
          :columns="cols"
          :data="locallySortedAccounts"
          :loading="listPreparationPending || loading && accounts.length === 0"
          row-key="id"
          :server-side-sort="true"
          @sort="handleSort"
          :controlled-sort="displayedAccountSort"
          :sort-summary="accountSortSummary"
          top-horizontal-scroll
          hide-top-horizontal-scroll-hint
          :estimate-row-height="156"
          :overscan="5"
          :virtualize-threshold="50"
        >
          <template #header-select>
            <input
              type="checkbox"
              class="h-4 w-4 cursor-pointer rounded border-gray-300 text-primary-600 focus:ring-primary-500"
              :checked="allVisibleSelected"
              @click.stop
              @change="toggleSelectAllVisible($event)"
            />
          </template>
          <template #cell-select="{ row }">
            <input type="checkbox" :checked="isSelected(row.id)" @change="toggleSel(row.id)" class="rounded border-gray-300 text-primary-600 focus:ring-primary-500" />
          </template>
          <template #cell-id="{ value }">
            <span class="font-mono text-xs text-gray-500 dark:text-gray-400">#{{ value }}</span>
          </template>
          <template #cell-name="{ row, value }">
            <div class="account-name-stack flex min-w-0 flex-col">
              <div data-testid="account-name-primary" class="account-name-primary flex min-w-0 items-center gap-1">
                <HelpTooltip
                  v-if="accountHomepageUrl(row)"
                  :content="accountHomepageUrl(row)"
                  width-class="w-max max-w-sm break-all"
                  class="admin-wrap-text -ml-1 min-w-0"
                >
                  <template #trigger>
                    <a
                      :href="accountHomepageUrl(row)"
                      target="_blank"
                      rel="noopener noreferrer"
                      :title="value"
                      class="admin-wrap-text border-b border-dotted border-gray-300 font-medium text-gray-900 dark:border-dark-600 dark:text-white"
                    >
                      {{ value }}
                    </a>
                  </template>
                </HelpTooltip>
                <span v-else class="admin-wrap-text min-w-0 font-medium text-gray-900 dark:text-white" :title="value">{{ value }}</span>
                <button v-if="row.scheduled_test_enabled" type="button" data-testid="scheduled-test-indicator" class="inline-flex h-6 w-6 shrink-0 items-center justify-center rounded text-primary-600 hover:bg-primary-50 dark:text-primary-400 dark:hover:bg-primary-900/30" :title="t('admin.scheduledTests.enabledIndicator')" :aria-label="t('admin.scheduledTests.enabledIndicator')" @click.stop="handleSchedule(row)">
                  <Icon name="clock" size="xs" />
                </button>
                <button
                  v-if="!hasNewAPIGroup(row.extra) && (row.type === 'apikey' || (row.platform === 'antigravity' && row.type === 'upstream'))"
                  type="button"
                  class="inline-flex h-6 w-6 shrink-0 items-center justify-center rounded text-blue-600 hover:bg-blue-50 disabled:opacity-50 dark:text-blue-400 dark:hover:bg-blue-900/30"
                  :title="t('admin.accounts.upstreamBilling.saveGroup')"
                  :aria-label="t('admin.accounts.upstreamBilling.saveGroup')"
                  :disabled="syncingUpstreamGroup.has(row.id)"
                  @click.stop="syncUpstreamGroup(row)"
                >
                  <Icon name="refresh" size="xs" :class="{ 'animate-spin': syncingUpstreamGroup.has(row.id) }" />
                </button>
              </div>
              <div v-if="newAPIUpstreamSource(row) || accountDisplayEmail(row)" class="account-name-secondary flex min-w-0 items-center gap-1 text-xs text-gray-500 dark:text-gray-400">
                <span v-if="newAPIUpstreamSource(row)" class="shrink-0" :title="t('admin.accounts.newAPIUpstream.listHint')">New API</span>
                <span v-if="accountDisplayEmail(row)" class="min-w-0 truncate max-w-[200px]" :title="accountDisplayEmail(row) + (row.parent_chatgpt_account_id ? ' · ' + row.parent_chatgpt_account_id : '')">{{ accountDisplayEmail(row) }}</span>
              </div>
            </div>
          </template>
          <template #cell-notes="{ value }">
            <span v-if="value" :title="value" class="block max-w-xs truncate text-sm text-gray-600 dark:text-gray-300">{{ value }}</span>
            <span v-else class="text-sm text-gray-400 dark:text-dark-500">-</span>
          </template>
          <template #cell-platform_type="{ row }">
            <div class="flex min-w-0 flex-col gap-1">
              <div class="flex flex-wrap items-center gap-1">
                <PlatformTypeBadge :platform="row.platform" :type="row.type"
                  :auth-mode="getOpenAIAuthMode(row)"
                  :plan-type="getAccountPlanType(row)"
                  :privacy-mode="row.extra?.privacy_mode || row.parent_privacy_mode"
                  :subscription-expires-at="row.credentials?.subscription_expires_at || row.parent_subscription_expires_at" />
                <span
                  v-if="getAntigravityTierLabel(row)"
                  :class="['inline-block rounded px-1.5 py-0.5 text-[10px] font-medium', getAntigravityTierClass(row)]"
                >
                  {{ getAntigravityTierLabel(row) }}
                </span>
              </div>
              <div
                v-if="getOpenAICompactMeta(row)"
                :class="[
                  'inline-flex items-center gap-1.5 pl-0.5 text-[11px] font-medium leading-4',
                  getOpenAICompactMeta(row)?.className
                ]"
                :title="getOpenAICompactTitle(row)"
              >
                <span :class="['h-1.5 w-1.5 rounded-full', getOpenAICompactMeta(row)?.dotClass]" />
                <span>{{ getOpenAICompactMeta(row)?.label }}</span>
              </div>
            </div>
          </template>
          <template #mobile-sort>
            <AdminSortHeader v-if="!hiddenColumns.has('capacity')" :label="t('admin.sort.pickMetric')" sort-key="" :active-key="capacitySort.key.value" :order="capacitySort.order.value" :options="capacitySortOptions" page-only @sort="capacitySort.select" />
          </template>
          <template #header-capacity="{ column }">
            <AccountTableSortMenu
              :label="column.label"
              :active-key="capacitySort.key.value"
              :order="capacitySort.order.value"
              :options="capacityMenuOptions"
              @sort="capacitySort.select"
            />
          </template>
          <template #cell-capacity="{ row }">
            <AccountCapacityCell
              :account="row"
              :hide-concurrency="actualGroupID(params.group) > 0"
              :running-detail-disabled="!currentRunningSample || !Number.isFinite(currentRunningSample.server) || row.running_summary?.count == null"
              @open="openAccountRunning(row.id)"
            />
            <RunningCapacityBadge v-if="actualGroupID(params.group) > 0" data-testid="account-running-count" :count="currentRunningSample ? row.running_summary?.count : null" :max="row.concurrency" :disabled="!currentRunningSample || !Number.isFinite(currentRunningSample.server)" @open="openAccountRunning(row.id)" />
            <div v-if="currentRunningSample && row.running_summary?.count" class="max-w-48 space-y-0.5 text-xs text-gray-500">
              <div v-for="item in row.running_summary.models" :key="item.model" class="truncate" :title="item.model">{{ item.model || t('admin.running.unknownModel') }} × {{ item.count }}</div>
              <div v-if="row.running_summary.other_model_count">{{ t('admin.running.otherModels', { count: row.running_summary.other_model_count }) }}</div>
              <div>{{ t('admin.running.longest') }} {{ formatRunningElapsed(row.running_summary.oldest_started_at, runningNow, row.running_summary.oldest_started_at_approximate) }}</div>
            </div>
          </template>
          <template #cell-status="{ row }">
            <div class="flex items-center gap-1.5">
              <AccountStatusIndicator :account="row" :avoidance="avoidance.forRow(row)" :expanded="avoidanceID === row.id"
                @open-avoidance="openAvoidance" @leave="avoidancePanel?.leave()" :now="upstreamBillingNow" @show-temp-unsched="handleShowTempUnsched" />
            </div>
          </template>
          <template #cell-schedulable="{ row }">
            <div class="flex flex-col items-center gap-0.5">
              <AccountScheduleTimer :account="row" :busy="pendingScheduleTimers.has(row.id)" :disabled="isScheduleOperationPending(row.id)" @start="handleStartScheduleTimer(row, $event)" />
              <button @click="handleToggleSchedulable(row)" :disabled="isScheduleOperationPending(row.id)" class="relative inline-flex h-5 w-9 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none focus:ring-2 focus:ring-primary-500 focus:ring-offset-2 disabled:cursor-not-allowed disabled:opacity-50 dark:focus:ring-offset-dark-800" :class="[row.schedulable ? 'bg-primary-500 hover:bg-primary-600' : 'bg-gray-200 hover:bg-gray-300 dark:bg-dark-600 dark:hover:bg-dark-500']" :title="row.schedulable ? t('admin.accounts.schedulableEnabled') : t('admin.accounts.schedulableDisabled')">
                <span class="pointer-events-none inline-block h-4 w-4 transform rounded-full bg-white shadow ring-0 transition duration-200 ease-in-out" :class="[row.schedulable ? 'translate-x-4' : 'translate-x-0']" />
              </button>
            </div>
          </template>
          <template #header-cache_hit_rate="{ column }">
            <AccountTableSortMenu
              :label="column.label"
              :active-key="displayedAccountSort.key === 'cache_hit_rate' ? 'cache_hit_rate' : ''"
              :order="displayedAccountSort.order"
              :options="cacheMenuOptions"
              :detail="statsWindowLabel"
              :warning="windowStatsError || ''"
              @sort="changeCacheSort"
            />
          </template>
          <template #cell-cache_hit_rate="{ row }">
            <CacheHitRateCell :item="windowStatsByAccountId[row.id]" :show-requests="!isColumnVisible('today_stats')" :loading="windowStatsLoading" :error="windowStatsError" />
          </template>
          <template #header-today_stats="{ column }">
            <AccountTableSortMenu
              :label="column.label"
              :active-key="isTodaySort(displayedAccountSort.key) ? displayedAccountSort.key : ''"
              :order="displayedAccountSort.order"
              :options="todayMenuOptions"
              @sort="changeTodaySort"
            />
          </template>
          <template #cell-today_stats="{ row }">
            <AccountTodayStatsCell
              :link-enabled="!!errorWindow"
              @history="viewUpstreamErrors(row.id)"
              :stats="windowStatsByAccountId[row.id] ?? null"
              :loading="windowStatsLoading"
              :error="windowStatsError"
              :grouped="!!actualGroupID(params.group)"
            />
          </template>
          <template #cell-groups="{ row }">
            <AccountGroupsCell  :groups="accountGroupsForRow(row)" :max-display="4" stable />
          </template>
          <template #header-usage="{ column }">
            <div class="flex items-center">
              <span>{{ column.label }}</span>
              <HelpTooltip :content="t('admin.accounts.usageWindowsHint')" width-class="w-72" />
            </div>
          </template>
          <template #cell-usage="{ row }">
            <AccountUsageCell
              :account="row"
              :today-stats="windowStatsByAccountId[row.id] ?? null"
              :today-stats-loading="windowStatsLoading"
              :manual-refresh-token="usageManualRefreshToken"
              :batched-usage="usageBatchByAccountId[String(row.id)] ?? null"
              :batched-usage-error="usageBatchErrorByAccountId[String(row.id)] ?? null"
              :batched-usage-loading="usageBatchLoadingByAccountId[String(row.id)] === true"
              :request-batched-usage="isDesktopViewport ? queueBatchedUsage : null"
              @account-updated="handleAccountUpdated"
              @account-error="handleAccountError"
              @usage-loaded="handleAccountUsageLoaded(row.id, $event)"
            />
          </template>
          <template #cell-proxy="{ row }">
            <div class="flex flex-col gap-1">
              <div v-if="row.proxy" class="flex items-center gap-2">
                <span class="text-sm text-gray-700 dark:text-gray-300">{{ row.proxy.name }}</span>
                <span v-if="row.proxy.country_code" class="text-xs text-gray-500 dark:text-gray-400">
                  ({{ row.proxy.country_code }})
                </span>
              </div>
              <span v-else class="text-sm text-gray-400 dark:text-dark-500">-</span>
              <div v-if="row.proxy && row.proxy.expires_at" class="flex items-center gap-2 text-xs">
                <span class="text-gray-600 dark:text-gray-300">{{ formatDateTime(row.proxy.expires_at) }}</span>
                <span :class="proxyExpiryBadge(row.proxy)">{{ proxyExpiryText(row.proxy) }}</span>
              </div>
              <div v-if="row.proxy_fallback_origin_id" class="flex items-center gap-1">
                <span class="inline-flex items-center px-1.5 py-0.5 rounded text-xs font-medium bg-yellow-100 text-yellow-800 dark:bg-yellow-900 dark:text-yellow-200" :title="t('admin.accounts.fallbackActiveTip', { origin: row.proxy_fallback_origin_name })">
                  {{ t('admin.accounts.fallbackActive') }}
                </span>
                <button class="text-xs px-1.5 py-0.5 rounded border border-gray-300 dark:border-dark-600 text-gray-600 dark:text-gray-300 hover:bg-gray-100 dark:hover:bg-dark-700" @click="onRevertFallback(row)">{{ t('admin.accounts.revertProxy') }}</button>
              </div>
            </div>
          </template>
          <template #cell-rate_multiplier="{ row }">
            <span class="admin-cell-flex inline-flex items-center gap-1 text-sm font-mono text-gray-700 dark:text-gray-300">
              <span class="admin-cell-number" :title="formatMultiplier(row.rate_multiplier ?? 1) + 'x'">{{ formatMultiplier(row.rate_multiplier ?? 1) }}x</span>
              <span
                v-if="!hasNewAPIGroup(row.extra) && row.extra?.upstream_billing_rate_sync_enabled === true"
                class="inline-flex cursor-help text-emerald-600 dark:text-emerald-400"
                :aria-label="t('admin.accounts.upstreamBilling.syncedRateTooltip')"
                :title="t('admin.accounts.upstreamBilling.syncedRateTooltip')"
                data-testid="account-rate-sync-indicator"
              >
                <Icon name="sync" size="xs" />
              </span>
            </span>
          </template>
          <template #header-upstream_billing_rate="{ column }">
            <div class="flex items-center gap-1">
              <span>{{ column.label }}</span>
              <span @click.stop>
                <HelpTooltip :content="t('admin.accounts.upstreamBilling.trustWarning')" width-class="w-80" />
              </span>
            </div>
          </template>
          <template #cell-upstream_billing_rate="{ row }">
            <UpstreamBillingRateCell
              :account="row"
              :global-probe-enabled="upstreamBillingProbeGloballyEnabled"
              :now="upstreamBillingNow"
              :probing="probingUpstreamBilling.has(row.id)"
              @probe="handleProbeUpstreamBilling(row)"
            />
          </template>
          <template #cell-priority="{ row }">
            <AccountPriorityCell
              :account="row"
              @updated="handleAccountUpdated"
              @error="(message: string) => appStore.showError(message)"
            />
          </template>
          <template #header-scheduler_score="{ column }">
            <div class="flex items-center">
              <span>{{ column.label }}</span>
              <HelpTooltip :content="t('admin.accounts.schedulerScore.hint')" width-class="w-80" />
            </div>
          </template>
          <template #cell-scheduler_score="{ row }">
            <div v-if="getSchedulerScoreRows(row).length" class="flex min-w-[7rem] flex-col gap-0.5 font-mono text-[11px] leading-4">
              <div
                v-for="score in getSchedulerScoreRows(row)"
                :key="String(score.group_id)"
                class="flex items-center gap-1 whitespace-nowrap text-gray-700 dark:text-gray-300"
                :title="`${formatSchedulerScoreGroup(score)} / ${formatSchedulerScore(score.base_score)} / ${formatStickySchedulerScore(score)}`"
              >
                <span class="max-w-[4.75rem] truncate text-gray-500 dark:text-dark-400">{{ formatSchedulerScoreGroup(score) }}</span>
                <span class="text-gray-300 dark:text-gray-600">/</span>
                <span>{{ formatSchedulerScore(score.base_score) }}</span>
                <span class="text-gray-300 dark:text-gray-600">/</span>
                <span class="text-primary-700 dark:text-primary-300">{{ formatStickySchedulerScore(score) }}</span>
              </div>
            </div>
            <span v-else class="text-sm text-gray-400 dark:text-dark-500">-</span>
          </template>
          <template #cell-last_used_at="{ value }">
            <span class="text-sm text-gray-500 dark:text-dark-400" :title="value ? formatDateTime(value) : undefined">{{ formatRelativeTime(value) }}</span>
          </template>
          <template #cell-created_at="{ value }">
            <span class="text-sm text-gray-500 dark:text-dark-400">{{ formatDateTime(value) }}</span>
          </template>
          <template #cell-expires_at="{ row, value }">
            <div class="flex flex-col items-start gap-1">
              <span class="text-sm text-gray-500 dark:text-dark-400">{{ formatExpiresAt(value) }}</span>
              <div v-if="isExpired(value) || (row.auto_pause_on_expired && value)" class="flex items-center gap-1">
                <span
                  v-if="isExpired(value)"
                  class="inline-flex items-center rounded-md bg-amber-100 px-2 py-0.5 text-xs font-medium text-amber-700 dark:bg-amber-900/30 dark:text-amber-300"
                >
                  {{ t('admin.accounts.expired') }}
                </span>
                <span
                  v-if="row.auto_pause_on_expired && value"
                  class="inline-flex items-center rounded-md bg-emerald-100 px-2 py-0.5 text-xs font-medium text-emerald-700 dark:bg-emerald-900/30 dark:text-emerald-300"
                >
                  {{ t('admin.accounts.autoPauseOnExpired') }}
                </span>
              </div>
            </div>
          </template>
          <template #cell-actions="{ row }">
            <div class="flex items-center gap-1">
              <button data-testid="account-edit" @click="handleEdit(row)" class="flex flex-col items-center gap-0.5 rounded-lg p-1.5 text-gray-500 transition-colors hover:bg-gray-100 hover:text-primary-600 dark:hover:bg-dark-700 dark:hover:text-primary-400">
                <svg class="h-4 w-4" fill="none" stroke="currentColor" viewBox="0 0 24 24" stroke-width="1.5"><path stroke-linecap="round" stroke-linejoin="round" d="M16.862 4.487l1.687-1.688a1.875 1.875 0 112.652 2.652L10.582 16.07a4.5 4.5 0 01-1.897 1.13L6 18l.8-2.685a4.5 4.5 0 011.13-1.897l8.932-8.931zm0 0L19.5 7.125M18 14v4.75A2.25 2.25 0 0115.75 21H5.25A2.25 2.25 0 013 18.75V8.25A2.25 2.25 0 015.25 6H10" /></svg>
                <span class="text-xs">{{ t('common.edit') }}</span>
              </button>
              <button data-testid="account-test" @click="handleTest(row)" class="flex flex-col items-center gap-0.5 rounded-lg p-1.5 text-gray-500 transition-colors hover:bg-gray-100 hover:text-primary-600 dark:hover:bg-dark-700 dark:hover:text-primary-400">
                <Icon name="play" size="sm" />
                <span class="text-xs">{{ t('admin.accounts.quickTest.test') }}</span>
              </button>
              <button :data-account-more="row.id" @click="openMenu(row, $event)" class="flex flex-col items-center gap-0.5 rounded-lg p-1.5 text-gray-500 transition-colors hover:bg-gray-100 hover:text-gray-900 dark:hover:bg-dark-700 dark:hover:text-white">
                <svg class="h-4 w-4" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="1.5"><path stroke-linecap="round" stroke-linejoin="round" d="M6.75 12a.75.75 0 11-1.5 0 .75.75 0 011.5 0zM12.75 12a.75.75 0 11-1.5 0 .75.75 0 011.5 0zM18.75 12a.75.75 0 11-1.5 0 .75.75 0 011.5 0z" /></svg>
                <span class="text-xs">{{ t('common.more') }}</span>
              </button>
            </div>
          </template>
        </DataTable>
        </div>
      </template>
      <template #pagination><Pagination v-if="pagination.total > 0" :page="pagination.page" :total="pagination.total" :page-size="pagination.page_size" @update:page="handlePageChange" @update:pageSize="handlePageSizeChange" /></template>
    </TablePageLayout>
    <CreateAccountModal :upstream-billing-schedule-mode="upstreamBillingScheduleMode" :show="showCreate" :proxies="proxies" :groups="groupsForVideoModals" :groups-ready="groupOptionsReady" :groups-loading="groupOptionsLoading" :groups-failed="groupOptionsError" :retry-groups="loadGroups" @close="showCreate = false" @created="handleAccountsCreated" />
    <EditAccountModal :show="showEdit" :account="edAcc" :api-key-suffix="editApiKeySuffix" :proxies="proxies" :groups="groupsForVideoModals" :groups-ready="groupOptionsReady" :groups-loading="groupOptionsLoading" :groups-failed="groupOptionsError" :retry-groups="loadGroups" @close="closeEditModal" @updated="handleAccountUpdated" />
    <ReAuthAccountModal :show="showReAuth" :account="reAuthAcc" @close="closeReAuthModal" @reauthorized="handleAccountUpdated" />
    <AccountTestModal :show="showTest" :account="testingAcc" @close="closeTestModal" />
    <AccountStatsModal :show="showStats" :account="statsAcc" @close="closeStatsModal" />
    <ScheduledTestsPanel :show="showSchedulePanel" :account-id="scheduleAcc?.id ?? null" :model-options="scheduleModelOptions" :whitelist-count="scheduleAcc?.saved_whitelist_testable_count" @close="closeSchedulePanel" @schedule-changed="handleScheduleChanged" />
    <AccountAvoidancePopover ref="avoidancePanel" :account="avoidanceAccount"
      :state="avoidanceAccount && avoidance.forRow(avoidanceAccount)" :collected-at="avoidanceSample?.collected_at"
      @select="selectAvoidance" @navigate="accountRouter.push($event)" @stats="handleViewStats" />
    <AccountActionMenu :allow-avoidance="!!(menu.acc && avoidance.forRow(menu.acc)?.accessible)" @avoidance="openMenuAvoidance" :show="menu.show" :account="menu.acc" :anchor-rect="menu.anchorRect" @close="menu.show = false" @delete="handleDelete" @stats="handleViewStats" @schedule="handleSchedule" @duplicate="handleDuplicateAccount" @reauth="handleReAuth" @refresh-token="handleRefresh" @recover-state="handleRecoverState" @reset-quota="handleResetQuota" @set-privacy="handleSetPrivacy" @create-spark-shadow="handleCreateSparkShadow" />
    <SyncFromCrsModal :show="showSync" @close="showSync = false" @synced="reload" />
    <ImportDataModal :show="showImportData" @close="showImportData = false" @imported="handleDataImported" />
    <BulkEditAccountModal
      :show="showBulkEdit"
      :account-ids="selIds"
      :selected-platforms="selPlatforms"
      :selected-types="selTypes"
      :target="bulkEditTarget ?? undefined"
      :allow-media-capability-add="authStore.isAdmin && !authStore.isSimpleMode"
      :proxies="proxies"
      :groups="groups" :groups-ready="groupOptionsReady" :groups-loading="groupOptionsLoading" :groups-failed="groupOptionsError" :retry-groups="loadGroups"
      @close="showBulkEdit = false"
      @updated="handleBulkUpdated"
    />
    <TempUnschedStatusModal :show="showTempUnsched" :account="tempUnschedAcc" @close="showTempUnsched = false" @reset="handleTempUnschedReset" />
    <ConfirmDialog :show="showDeleteDialog" :title="t('admin.accounts.deleteAccount')" :message="t('admin.accounts.deleteConfirm', { name: deletingAcc?.name })" :confirm-text="t('common.delete')" :cancel-text="t('common.cancel')" :danger="true" @confirm="confirmDelete" @cancel="showDeleteDialog = false" />
    <ConfirmDialog :show="showCreateShadowDialog" :title="t('admin.accounts.createSparkShadow')" :message="t('admin.accounts.createSparkShadowConfirm', { name: creatingShadowAcc?.name })" @confirm="confirmCreateSparkShadow" @cancel="showCreateShadowDialog = false" />
    <ConfirmDialog :show="showExportDataDialog" :title="t('admin.accounts.dataExport')" :message="t('admin.accounts.dataExportConfirmMessage')" :confirm-text="t('admin.accounts.dataExportConfirm')" :cancel-text="t('common.cancel')" @confirm="handleExportData" @cancel="showExportDataDialog = false">
      <label class="flex items-center gap-2 text-sm text-gray-700 dark:text-gray-300">
        <input type="checkbox" class="h-4 w-4 rounded border-gray-300 text-primary-600 focus:ring-primary-500" v-model="includeProxyOnExport" />
        <span>{{ t('admin.accounts.dataExportIncludeProxies') }}</span>
      </label>
    </ConfirmDialog>
    <ErrorPassthroughRulesModal :show="showErrorPassthrough" @close="showErrorPassthrough = false" />
    <TLSFingerprintProfilesModal :show="showTLSFingerprintProfiles" @close="showTLSFingerprintProfiles = false" />
    <TotpStepUpDialog :controller="accountExportStepUp" />
    <RunningRequestsDialog :show="runningDialog" :filters="runningFilter" @close="runningDialog = false" />
  </AppLayout>
</template>

<script setup lang="ts">
import { ref, reactive, computed, nextTick, onMounted, onUnmounted, toRaw, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useDebounceFn, useIntervalFn } from '@vueuse/core'
import { useI18n } from 'vue-i18n'
import { useAppStore } from '@/stores/app'
import { useAuthStore } from '@/stores/auth'
import { adminAPI } from '@/api/admin'
import type { AccountAdminWindowStats, AdminStatsWindow } from '@/types'
import CacheHitRateCell from '@/components/admin/usage/CacheHitRateCell.vue'
import { formatAdminTableStatsWindow, useAdminTableStatsWindow, type AdminTableStatsRange } from '@/composables/useAdminTableStatsWindow'
import { CONCRETE_PLATFORM_OPTIONS } from '@/constants/platforms'
import { useTableLoader } from '@/composables/useTableLoader'
import { useSwipeSelect, type SwipeSelectVirtualContext } from '@/composables/useSwipeSelect'
import { useTableSelection } from '@/composables/useTableSelection'
import { useStepUp, isStepUpBlocked, isStepUpCancelled, stepUpBlockReason } from '@/composables/useStepUp'
import TotpStepUpDialog from '@/components/auth/TotpStepUpDialog.vue'
import AppLayout from '@/components/layout/AppLayout.vue'
import TablePageLayout from '@/components/layout/TablePageLayout.vue'
import DataTable from '@/components/common/DataTable.vue'
import HelpTooltip from '@/components/common/HelpTooltip.vue'
import Pagination from '@/components/common/Pagination.vue'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
import VideoPriceWarnings from '@/components/admin/channel/VideoPriceWarnings.vue'
import type { VideoPriceSaveResult, VideoRelayPriceWarning, VideoRelayQuoteGroup } from '@/types/videoRelay'
import { CreateAccountModal, EditAccountModal, BulkEditAccountModal, SyncFromCrsModal, TempUnschedStatusModal } from '@/components/account'
import AccountTableActions from '@/components/admin/account/AccountTableActions.vue'
import AccountTableFilters from '@/components/admin/account/AccountTableFilters.vue'
import AccountTableSortMenu from '@/components/admin/account/AccountTableSortMenu.vue'
import AccountBulkActionsBar from '@/components/admin/account/AccountBulkActionsBar.vue'
import AccountActionMenu from '@/components/admin/account/AccountActionMenu.vue'
import ImportDataModal from '@/components/admin/account/ImportDataModal.vue'
import ReAuthAccountModal from '@/components/admin/account/ReAuthAccountModal.vue'
import AccountTestModal from '@/components/admin/account/AccountTestModal.vue'
import AccountStatsModal from '@/components/admin/account/AccountStatsModal.vue'
import ScheduledTestsPanel from '@/components/admin/account/ScheduledTestsPanel.vue'
import Select, { type SelectOption } from '@/components/common/Select.vue'
import AccountAvoidancePopover from '@/components/account/AccountAvoidancePopover.vue'
import { accountHistoryRoute, useAccountAvoidance } from '@/composables/useAccountAvoidance'
import AccountStatusIndicator from '@/components/account/AccountStatusIndicator.vue'
import AccountUsageCell from '@/components/account/AccountUsageCell.vue'
import AccountTodayStatsCell from '@/components/account/AccountTodayStatsCell.vue'
import AccountGroupsCell from '@/components/account/AccountGroupsCell.vue'
import RunningRequestsDialog from '@/components/admin/usage/RunningRequestsDialog.vue'
import { formatRunningElapsed, type RunningFilter } from '@/api/admin/runningRequests'
import type { AccountListPage } from '@/api/admin/accounts'
import AdminSortHeader from '@/components/admin/AdminSortHeader.vue'
import { useAdminLocalSort } from '@/composables/useAdminLocalSort'
import RunningCapacityBadge from '@/components/admin/RunningCapacityBadge.vue'
import AccountCapacityCell from '@/components/account/AccountCapacityCell.vue'
import AccountScheduleTimer from '@/components/account/AccountScheduleTimer.vue'
import { billingResponseExtra, captureBillingRows, hasNewAPIGroup, newAPIUpstreamSource, mergeBillingProjection, mergeBillingEdit, type BillingProjectionCapture, type BillingEditAction } from '@/utils/upstreamBillingProjection'
import UpstreamBillingRateCell from '@/components/account/UpstreamBillingRateCell.vue'
import AccountPriorityCell from '@/components/account/AccountPriorityCell.vue'
import PlatformTypeBadge from '@/components/common/PlatformTypeBadge.vue'
import Icon from '@/components/icons/Icon.vue'
import ErrorPassthroughRulesModal from '@/components/admin/ErrorPassthroughRulesModal.vue'
import TLSFingerprintProfilesModal from '@/components/admin/TLSFingerprintProfilesModal.vue'
import { fetchAllAccountIds } from '@/utils/accountSelection'
import { buildGrokUsageRefreshKey, buildAccountUsageRefreshKey, showsAccountLocalWindowStats } from '@/utils/accountUsageRefresh'
import { formatDateTime, formatRelativeTime } from '@/utils/format'
import { proxyExpiryBadgeClass, proxyExpiryLabelKey } from '@/utils/proxyExpiry'
import { extractApiErrorMessage } from '@/utils/apiError'
import { sanitizeUrl } from '@/utils/url'
import { getFloatingPanelPosition } from '@/utils/floatingPanel'
import { formatMultiplier } from '@/utils/formatters'
import type { Account, AccountListItem, BasePaginationResponse, AccountPlatform, AccountSchedulerGroupScore, AccountType, AccountUsageInfo, Proxy as AccountProxy, AdminGroupOption, ClaudeModel, UpstreamBillingProbeResult, UpstreamBillingScheduleMode } from '@/types'

const accountRoute = useRoute()
const accountRouter = useRouter()
const parseLocatedAccount = (value: unknown) => typeof value === 'string' && /^[1-9]\d*$/.test(value) && Number.isSafeInteger(Number(value)) ? Number(value) : undefined
const routeGroup = computed(() => parseLocatedAccount(accountRoute?.query.group_id))
const runningDialog = ref(false)
const runningFilter = ref<RunningFilter>({})
const runningSample = ref<{ key: string; server: number; local: number; count: number | null; failed: boolean; updated: string } | null>(null)
const runningClock = ref(Date.now())
function acceptRunningSample(key: string, data: AccountListPage) {
  runningSample.value = { key, server: data.running_available && data.running_collected_at ? Date.parse(data.running_collected_at) : NaN, local: Date.now(), count: data.group_running_count ?? null, failed: false, updated: new Date().toLocaleTimeString() }
  runningClock.value = Date.now()
}
function failRunningSample(key: string) {
  if (runningSample.value?.key === key) runningSample.value = { ...runningSample.value, failed: true }
}
function openAccountRunning(accountID?: number) {
  runningFilter.value = { group_id: actualGroupID(params.group) || undefined, account_id: accountID }
  runningDialog.value = true
}
const locatedAccountID = ref(parseLocatedAccount(accountRoute?.query.account_id))
const accountTargetAllowed = (id: number) => !listPreparationPending.value && (!locatedAccountID.value || locatedAccountID.value === id)
const { t } = useI18n()
const appStore = useAppStore()
const authStore = useAuthStore()
const videoPriceWarnings=ref<VideoRelayPriceWarning[]>([])
const videoPriceReplayed=ref(false)
const videoPriceWarningTotal=ref(0)
const videoPriceTruncated=ref(false)
function keepVideoPriceWarnings(result?:VideoPriceSaveResult){
  if(authStore.isSimpleMode)return
  videoPriceWarningTotal.value+=result?.video_price_warning_total??result?.video_price_warnings?.length??0
  if(result?.video_price_warning_truncated)videoPriceTruncated.value=true
  if(result?.video_price_warnings?.length) videoPriceWarnings.value.push(...result.video_price_warnings)
  if(result?.video_price_replayed)videoPriceReplayed.value=true
}
function clearVideoPriceWarnings(){videoPriceWarnings.value=[];videoPriceReplayed.value=false;videoPriceWarningTotal.value=0;videoPriceTruncated.value=false}

const proxies = ref<AccountProxy[]>([])
const groups = ref<AdminGroupOption[]>([])
const groupOptionsReady = ref(false)
const groupOptionsError = ref(false)
const groupOptionsLoading = ref(false)
const loadGroups = async () => {
  if (groupOptionsLoading.value) return
  groupOptionsLoading.value = true
  groupOptionsError.value = false
  try {
    const result = await adminAPI.groups.getAllOptions({ withAccountCount: true })
    if (disposed) return
    groups.value = result
    groupOptionsReady.value = true
  } catch (error) {
    if (!disposed) groupOptionsError.value = true
    console.error('Failed to load groups:', error)
  } finally {
    groupOptionsLoading.value = false
  }
}
// Keep the lightweight selector load on the first screen. The video quote
// snapshot is needed only by the create/edit dialogs in standard mode.
const videoQuotes = ref(new Map<number, VideoRelayQuoteGroup>())
let videoQuotesPromise: Promise<void> | undefined
const loadVideoQuotes = () => {
  if (authStore.isSimpleMode || disposed || videoQuotesPromise) return
  videoQuotesPromise = Promise.resolve()
    .then(() => adminAPI.groups.getAll(undefined, true))
    .then(rows => {
      if (disposed || authStore.isSimpleMode) return
      videoQuotes.value = new Map(rows.flatMap(group => group.video_pricing_comparison
        ? [[group.id, group.video_pricing_comparison] as const] : []))
    })
    .catch(error => {
      videoQuotesPromise = undefined
      console.error('Failed to load video pricing comparison:', error)
    })
}
const groupsForVideoModals = computed(() => authStore.isSimpleMode ? groups.value : groups.value.map(group => {
  const quote = videoQuotes.value.get(group.id)
  return quote ? { ...group, video_pricing_comparison: quote } : group
}))
const groupsByID = computed(() => new Map(groups.value.map(group => [group.id, group])))
const accountGroupsForRow = (account: Pick<AccountListItem, 'group_ids'>): (Pick<AdminGroupOption, 'id' | 'name'> & Partial<AdminGroupOption> & { unresolved?: boolean })[] => {
  const groupIDs = account.group_ids ?? []
  if (groupIDs.length === 0) return []
  return groupIDs.map(id => groupsByID.value.get(id) ?? { id, name: t('admin.accounts.groupIdLabel', { id }), unresolved: true })
}
const accountTableRef = ref<HTMLElement | null>(null)
const dataTableRef = ref<InstanceType<typeof DataTable> | null>(null)
type AccountBulkEditTarget =
  | {
      mode: 'selected'
      accountIds: number[]
      selectedPlatforms: AccountPlatform[]
      selectedTypes: AccountType[]
    }
  | {
      mode: 'filtered'
      filters: {
        platform?: string
        type?: string
        status?: string
        group?: string
        search?: string
        privacy_mode?: string
        sort_by?: string
        sort_order?: AccountSortOrder
      }
      previewCount: number
      selectedPlatforms: AccountPlatform[]
      selectedTypes: AccountType[]
    }
const selPlatforms = computed<AccountPlatform[]>(() => {
  const platforms = new Set(
    accounts.value
      .filter(a => isSelected(a.id))
      .map(a => a.platform)
  )
  return [...platforms]
})
const selTypes = computed<AccountType[]>(() => {
  const types = new Set(
    accounts.value
      .filter(a => isSelected(a.id))
      .map(a => a.type)
  )
  return [...types]
})
const showCreate = ref(false)
const showEdit = ref(false)
const showSync = ref(false)
const showImportData = ref(false)
const showExportDataDialog = ref(false)
const includeProxyOnExport = ref(true)
const showBulkEdit = ref(false)
const bulkEditTarget = ref<AccountBulkEditTarget | null>(null)
const showTempUnsched = ref(false)
const showDeleteDialog = ref(false)
const showCreateShadowDialog = ref(false)
const showReAuth = ref(false)
const showTest = ref(false)
const showStats = ref(false)
const showErrorPassthrough = ref(false)
const showTLSFingerprintProfiles = ref(false)

// Proxy account counts change whenever accounts are created, deleted, imported
// or rebound, so reload them each time a proxy-picking dialog opens. Only a
// response newer than the last applied one is used, so a slow older response
// never overwrites fresher counts, while a failed newer request does not
// discard an older success; a failed refresh keeps the previous list.
let proxiesLoadSeq = 0
let proxiesAppliedSeq = 0
const loadProxies = async (): Promise<void> => {
  const seq = ++proxiesLoadSeq
  try {
    const list: AccountProxy[] = await adminAPI.proxies.getAllWithCount()
    if (!disposed && seq > proxiesAppliedSeq) {
      proxiesAppliedSeq = seq
      proxies.value = list
    }
  } catch (error: unknown) {
    console.error('Failed to load proxies:', error)
  }
}
watch([showCreate, showEdit, showBulkEdit], (open: boolean[], wasOpen: boolean[] | undefined) => {
  if (open.some((isOpen: boolean, i: number) => isOpen && !wasOpen?.[i])) void loadProxies()
  if (open.slice(0, 2).some((isOpen, i) => isOpen && !wasOpen?.[i])) loadVideoQuotes()
})
// Batch creation can partially succeed and keep the dialog open for the
// remaining items, so refresh counts on every successful creation too.
const handleAccountsCreated = (result?:VideoPriceSaveResult): void => {
  keepVideoPriceWarnings(result)
  void reload()
  void loadProxies()
}

const edAcc = ref<Account | null>(null)
const editApiKeySuffix = ref<string | undefined>()
const closeEditModal = () => { showEdit.value = false; editApiKeySuffix.value = undefined }
const tempUnschedAcc = ref<Account | null>(null)
const deletingAcc = ref<Account | null>(null)
const creatingShadowAcc = ref<Account | null>(null)
const reAuthAcc = ref<Account | null>(null)
const testingAcc = ref<Account | null>(null)
const statsAcc = ref<Account | null>(null)
const showSchedulePanel = ref(false)
const scheduleAcc = ref<Account | null>(null)
const scheduleModelOptions = ref<SelectOption[]>([])
const pendingScheduleTimers = reactive(new Set<number>())
const pendingScheduleSwitches = reactive(new Set<number>())
const isScheduleOperationPending = (id: number) => pendingScheduleTimers.has(id) || pendingScheduleSwitches.has(id)
let scheduleRevision = 0
type ScheduleFields = Pick<Account, 'schedulable' | 'schedule_resume_at'>
const scheduleRevisionByID = new Map<number, { revision: number; schedulable: boolean; timer?: { revision: number; value: string | null } }>()
const scheduledTestRevisionByID = new Map<number, { revision: number; enabled: boolean }>()
const markScheduleSaved = (ids: number[], fields: ScheduleFields) => {
  scheduleRevision++
  ids.forEach(id => scheduleRevisionByID.set(id, {
    revision: scheduleRevision,
    schedulable: fields.schedulable,
    timer: fields.schedule_resume_at !== undefined
      ? { revision: scheduleRevision, value: fields.schedule_resume_at }
      : scheduleRevisionByID.get(id)?.timer
  }))
}
const preserveSavedSchedule = <T extends AccountListItem>(row: T, revision: number): T => {
  const saved = scheduleRevisionByID.get(row.id)
  const savedTest = scheduledTestRevisionByID.get(row.id)
  const preserveAvailability = saved && saved.revision > revision
  const preserveTestIndicator = savedTest && savedTest.revision > revision
  if (!preserveAvailability && !preserveTestIndicator) return row
  return {
    ...row,
    ...(preserveAvailability ? { schedulable: saved.schedulable, ...(saved.timer && saved.timer.revision > revision ? { schedule_resume_at: saved.timer.value } : {}) } : {}),
    ...(preserveTestIndicator ? { scheduled_test_enabled: savedTest.enabled } : {})
  }
}
const menu = reactive<{show:boolean, acc:Account|null, anchorRect:DOMRect|null}>({ show: false, acc: null, anchorRect: null })
const exportingData = ref(false)
const probingUpstreamBilling = reactive(new Set<number>())
const syncingUpstreamGroup = reactive(new Set<number>())
const upstreamBillingScheduleMode = ref<UpstreamBillingScheduleMode>()
const upstreamBillingProbeGloballyEnabled = ref<boolean | undefined>(undefined)
const upstreamBillingNow = ref(Date.now())
const upstreamBillingRateETag = ref<string | null>(null)
const upstreamBillingRateRefreshing = ref(false)
let upstreamBillingRateAbortController: AbortController | null = null
useIntervalFn(() => { upstreamBillingNow.value = Date.now() }, 60_000)

// Account tools dropdown
const showAccountToolsDropdown = ref(false)
const accountToolsDropdownRef = ref<HTMLElement | null>(null)
const accountToolsTriggerRef = ref<HTMLElement | null>(null)
const accountToolsMenuRef = ref<HTMLElement | null>(null)
const accountToolsDropdownPosition = reactive({
  top: null as number | null,
  bottom: null as number | null,
  left: 16,
  width: 320,
  maxHeight: 0
})
const accountToolsDropdownStyle = computed(() => ({
  top: accountToolsDropdownPosition.top == null ? 'auto' : `${accountToolsDropdownPosition.top}px`,
  bottom: accountToolsDropdownPosition.bottom == null ? 'auto' : `${accountToolsDropdownPosition.bottom}px`,
  left: `${accountToolsDropdownPosition.left}px`,
  width: `${accountToolsDropdownPosition.width}px`
}))
const hiddenColumns = reactive<Set<string>>(new Set())
const DEFAULT_HIDDEN_COLUMNS = ['today_stats', 'proxy', 'notes', 'scheduler_score', 'rate_multiplier']
const HIDDEN_COLUMNS_KEY = 'account-hidden-columns'
// One-time migration: hide scheduler score for existing admins too, because showing it opt-ins to heavy backend scoring.
const HIDDEN_COLUMNS_VERSION_KEY = 'account-hidden-columns-version'
const HIDDEN_COLUMNS_CURRENT_VERSION = 'scheduler-score-hidden-by-default'

// Account filter settings
const ACCOUNT_FILTER_STORAGE_KEY = 'account-filter-values'
type AccountFilterValues = {
  platform: string
  status: string
  default_group: string
}
const loadInitialAccountFilterValues = (): AccountFilterValues => {
  const fallback: AccountFilterValues = { platform: '', status: '', default_group: '' }
  try {
    const raw = localStorage.getItem(ACCOUNT_FILTER_STORAGE_KEY)
    if (!raw) return fallback
    const parsed: unknown = JSON.parse(raw)
    if (typeof parsed !== 'object' || parsed === null || Array.isArray(parsed)) return fallback
    const values = parsed as Record<string, unknown>
    return {
      platform: typeof values.platform === 'string' && CONCRETE_PLATFORM_OPTIONS.some(option => option.value === values.platform)
        ? values.platform : '',
      status: typeof values.status === 'string' && ['active', 'inactive', 'error', 'rate_limited', 'temp_unschedulable', 'unschedulable'].includes(values.status)
        ? values.status : '',
      default_group: typeof values.default_group === 'string' && (values.default_group === 'ungrouped' || /^[1-9]\d*$/.test(values.default_group) && Number.isSafeInteger(Number(values.default_group))) ? values.default_group : ''
    }
  } catch {
    return fallback
  }
}

const initialFilters = loadInitialAccountFilterValues()
const defaultGroup = ref(initialFilters.default_group)
const setDefaultGroup = (value: string) => { if (listPreparationPending.value) return; defaultGroup.value = value === defaultGroup.value ? '' : value; saveAccountFilterValues() }

// Sorting settings
const ACCOUNT_SORT_STORAGE_KEY = 'account-table-sort-v2'
const OLD_ACCOUNT_SORT_STORAGE_KEY = 'account-table-sort'
const isTodaySort = (key: string) => ['today_requests', 'today_tokens', 'today_account_cost', 'today_user_cost'].includes(key)
const isMetricSort = (key: string) => key === 'cache_hit_rate' || isTodaySort(key)
const todaySortOptions = computed(() => [
  { key: 'today_requests', label: t('admin.accounts.stats.requests') },
  { key: 'today_tokens', label: t('admin.accounts.stats.tokens') },
  { key: 'today_account_cost', label: t('usage.accountBilled') },
  { key: 'today_user_cost', label: t('usage.userBilled') }
])
const todayMenuOptions = computed(() => [
  ...todaySortOptions.value.map(({ key, label }) => ({ value: key, label })),
  ...(isTodaySort(sortState.sort_by) ? [{ value: 'reverse', label: t('admin.accounts.reverseSort') }] : []),
])
const changeTodaySort = (key: string) => {
  if (key === 'reverse' && isTodaySort(sortState.sort_by)) {
    handleSort(sortState.sort_by, sortState.sort_order === 'asc' ? 'desc' : 'asc')
  } else if (isTodaySort(key) && key !== sortState.sort_by) {
    handleSort(key, 'desc')
  }
}
type AccountSortOrder = 'asc' | 'desc'
type AccountSortState = {
  sort_by: string
  sort_order: AccountSortOrder
}
const ACCOUNT_SORTABLE_KEYS = new Set([
  'id',
  'name',
  'status',
  'schedulable',
  'priority',
  'rate_multiplier',
  'upstream_billing_rate',
  'last_used_at',
  'created_at',
  'expires_at', 'cache_hit_rate', 'today_requests', 'today_tokens', 'today_account_cost', 'today_user_cost'
])
const loadInitialAccountSortState = (): AccountSortState => {
  const fallback: AccountSortState = { sort_by: 'cache_hit_rate', sort_order: 'desc' }
  try {
    const saved = localStorage.getItem(ACCOUNT_SORT_STORAGE_KEY)
    const raw = saved ?? localStorage.getItem(OLD_ACCOUNT_SORT_STORAGE_KEY)
    if (!raw) return fallback
    const parsed = JSON.parse(raw) as { key?: string; order?: string }
    const key = typeof parsed.key === 'string' ? parsed.key : ''
    if (!ACCOUNT_SORTABLE_KEYS.has(key) || !saved && key === 'name' && parsed.order !== 'desc') return fallback
    return {
      sort_by: key,
      sort_order: parsed.order === 'desc' ? 'desc' : 'asc'
    }
  } catch {
    return fallback
  }
}
const sortState = reactive<AccountSortState>(loadInitialAccountSortState())
const saveSortState = () => { try { localStorage.setItem(ACCOUNT_SORT_STORAGE_KEY, JSON.stringify({ key: sortState.sort_by, order: sortState.sort_order })) } catch { /* Browser storage unavailable. */ } }
const sortColumnHidden = (key: string) => hiddenColumns.has(isTodaySort(key) ? 'today_stats' : key)
const fallbackVisibleSort = (): AccountSortState => hiddenColumns.has('cache_hit_rate') ? { sort_by: 'name', sort_order: 'asc' } : { sort_by: 'cache_hit_rate', sort_order: 'desc' }
const metricFailure = ref<{ key: string; message: string; force: boolean } | null>(null)
const metricListError = computed(() => metricFailure.value?.key === accountListKey() ? metricFailure.value.message : '')
const lastListKey = ref('')
const appliedAccountSort = ref({ key: sortState.sort_by, order: sortState.sort_order })
watch(lastListKey, key => {
  if (key) appliedAccountSort.value = { key: sortState.sort_by, order: sortState.sort_order }
}, { flush: 'sync' })
const initialListPending = ref(true)
const listPreparationPending = computed(() => initialListPending.value)
const bulkActionsUnavailable = computed(() => listPreparationPending.value || !!locatedAccountID.value || lastListKey.value !== JSON.stringify([pagination.page, pagination.page_size, params]))
let locationRevision = 0
let disposed = false

// Auto refresh settings
const showAutoRefreshDropdown = ref(false)
const autoRefreshDropdownRef = ref<HTMLElement | null>(null)
const AUTO_REFRESH_STORAGE_KEY = 'account-auto-refresh'
const autoRefreshIntervals = [5, 10, 15, 30] as const
const autoRefreshEnabled = ref(false)
const autoRefreshIntervalSeconds = ref<(typeof autoRefreshIntervals)[number]>(30)
const autoRefreshCountdown = ref(0)
const autoRefreshETag = ref<string | null>(null)
const avoidance = useAccountAvoidance(() => { autoRefreshETag.value = null })
const { sample: avoidanceSample, confirmed: avoidanceConfirmed } = avoidance
const avoidancePanel = ref<InstanceType<typeof AccountAvoidancePopover>>()
const avoidanceID = ref<number>()
let menuTrigger: HTMLElement | undefined
function selectAvoidance(id?: number) {
  if (id) avoidance.checkTime()
  avoidanceID.value = id
}
function openAvoidance(id: number, anchor: HTMLElement, pinned: boolean) {
  avoidancePanel.value?.open?.(id, anchor, pinned)
}
function openMenuAvoidance(row: AccountListItem) {
  if (menuTrigger?.dataset.accountMore === String(row.id)) openAvoidance(row.id, menuTrigger, true)
}
const autoRefreshFetching = ref(false)
const AUTO_REFRESH_SILENT_WINDOW_MS = 15000
const autoRefreshSilentUntil = ref(0)
const hasPendingListSync = ref(false)
const pendingWindowStatsRefresh = ref(false)
const usageManualRefreshToken = ref(0)

const desktopViewportQuery = '(min-width: 768px)'
const isDesktopViewport = ref(
  typeof window === 'undefined' ? true : window.matchMedia(desktopViewportQuery).matches
)
let desktopViewportMediaQuery: MediaQueryList | null = null
let desktopViewportListener: ((event: MediaQueryListEvent) => void) | null = null

const usageBatchByAccountId = ref<Record<string, AccountUsageInfo | null>>({})
const usageBatchErrorByAccountId = ref<Record<string, string | null>>({})
const usageBatchLoadingByAccountId = ref<Record<string, boolean>>({})
const usageBatchRequestTokenByAccountId = ref<Record<string, number>>({})
const usageBatchCache = new Map<number, { data: AccountUsageInfo; ts: number; refreshKey: string }>()
const USAGE_BATCH_CACHE_TTL = 5 * 60 * 1000
const pendingForcedUsageBatchIds = new Set<number>()
const pendingUsageBatchIds = new Set<number>()
let usageBatchFlushTimer: ReturnType<typeof setTimeout> | null = null
let usageBatchRequestToken = 0

const accountSupportsBatchUsage = (account: Account) => {
  if (account.platform === 'anthropic') {
    return account.type === 'oauth' || account.type === 'setup-token'
  }
  if (account.platform === 'gemini') return true
  if (account.platform === 'antigravity') return account.type === 'oauth'
  if (account.platform === 'openai') return account.type === 'oauth'
  if (account.platform === 'grok') return account.type === 'oauth'
  return false
}

const setUsageBatchLoading = (accountID: number, loadingState: boolean) => {
  usageBatchLoadingByAccountId.value = {
    ...usageBatchLoadingByAccountId.value,
    [String(accountID)]: loadingState
  }
}

const setUsageBatchState = (accountID: number, usage: AccountUsageInfo | null, error: string | null) => {
  const key = String(accountID)
  usageBatchByAccountId.value = {
    ...usageBatchByAccountId.value,
    [key]: usage
  }
  usageBatchErrorByAccountId.value = {
    ...usageBatchErrorByAccountId.value,
    [key]: error
  }
}

const handleAccountUsageLoaded = (accountID: number, usage: AccountUsageInfo) => {
  if (usageBatchByAccountId.value[String(accountID)] === usage) return
  setUsageBatchState(accountID, usage, null)
}

const flushUsageBatchGroup = async (
  accountIDs: number[],
  force: boolean,
  refreshKeys: Map<number, string>
) => {
  if (accountIDs.length === 0) return

  const requestTokensByAccount = accountIDs.reduce<Record<string, number>>((acc, accountID) => {
    acc[String(accountID)] = usageBatchRequestTokenByAccountId.value[String(accountID)] ?? 0
    return acc
  }, {})

  try {
    const result = await adminAPI.accounts.getBatchUsage(accountIDs, force)

    const usageMap = result.usage ?? {}
    const errorMap = result.errors ?? {}
    const now = Date.now()
    const nextUsage = { ...usageBatchByAccountId.value }
    const nextErrors = { ...usageBatchErrorByAccountId.value }
    const nextLoading = { ...usageBatchLoadingByAccountId.value }

    for (const accountID of accountIDs) {
      const key = String(accountID)
      if ((usageBatchRequestTokenByAccountId.value[key] ?? 0) !== requestTokensByAccount[key]) {
        continue
      }
      const usage = usageMap[key] ?? null
      nextUsage[key] = usage
      nextErrors[key] = errorMap[key] ?? null
      nextLoading[key] = false
      if (usage) {
        usageBatchCache.set(accountID, { data: usage, ts: now, refreshKey: refreshKeys.get(accountID) ?? '' })
      } else {
        usageBatchCache.delete(accountID)
      }
    }

    usageBatchByAccountId.value = nextUsage
    usageBatchErrorByAccountId.value = nextErrors
    usageBatchLoadingByAccountId.value = nextLoading
  } catch (error) {
    const nextErrors = { ...usageBatchErrorByAccountId.value }
    const nextLoading = { ...usageBatchLoadingByAccountId.value }
    for (const accountID of accountIDs) {
      const key = String(accountID)
      if ((usageBatchRequestTokenByAccountId.value[key] ?? 0) !== requestTokensByAccount[key]) {
        continue
      }
      nextErrors[key] = 'Failed'
      nextLoading[key] = false
    }
    usageBatchErrorByAccountId.value = nextErrors
    usageBatchLoadingByAccountId.value = nextLoading
    console.error('Failed to load account usage batch:', error)
  }
}

const flushQueuedUsageBatch = async () => {
  usageBatchFlushTimer = null
  const normalIDs = Array.from(pendingUsageBatchIds)
  const forcedIDs = Array.from(pendingForcedUsageBatchIds)
  const refreshKeys = new Map(accounts.value.map(account => [account.id, buildAccountUsageRefreshKey(account)]))
  pendingUsageBatchIds.clear()
  pendingForcedUsageBatchIds.clear()

  const tasks: Promise<void>[] = []
  if (normalIDs.length > 0) {
    tasks.push(flushUsageBatchGroup(normalIDs, false, refreshKeys))
  }
  if (forcedIDs.length > 0) {
    tasks.push(flushUsageBatchGroup(forcedIDs, true, refreshKeys))
  }
  await Promise.all(tasks)
}

const queueBatchedUsage = (account: Account, options?: { force?: boolean }) => {
  if (!isDesktopViewport.value) return
  if (!accountSupportsBatchUsage(account)) return

  const force = options?.force === true
  const cacheKey = account.id
  const key = String(cacheKey)

  if (force) {
    usageBatchCache.delete(cacheKey)
  } else if (!pendingForcedUsageBatchIds.has(cacheKey)) {
    const cached = usageBatchCache.get(cacheKey)
    if (cached && cached.refreshKey === buildAccountUsageRefreshKey(account) && Date.now() - cached.ts < USAGE_BATCH_CACHE_TTL) {
      setUsageBatchState(cacheKey, cached.data, null)
      setUsageBatchLoading(cacheKey, false)
      return
    }
  }

  usageBatchErrorByAccountId.value = {
    ...usageBatchErrorByAccountId.value,
    [key]: null
  }
  usageBatchRequestTokenByAccountId.value = {
    ...usageBatchRequestTokenByAccountId.value,
    [key]: ++usageBatchRequestToken
  }
  setUsageBatchLoading(cacheKey, true)
  if (force) {
    pendingUsageBatchIds.delete(cacheKey)
    pendingForcedUsageBatchIds.add(cacheKey)
  } else if (!pendingForcedUsageBatchIds.has(cacheKey)) {
    pendingUsageBatchIds.add(cacheKey)
  }

  if (usageBatchFlushTimer !== null) return
  usageBatchFlushTimer = setTimeout(() => {
    void flushQueuedUsageBatch()
  }, 0)
}

const statsTime = useAdminTableStatsWindow()
const { preset: statsPreset, options: statsPresets, presetLabel: statsPresetLabel } = statsTime
const windowStatsByAccountId = ref<Record<number, AccountAdminWindowStats>>({})
const windowStatsLoading = ref(false)
const windowStatsError = ref<string | null>(null)
const acceptedStatsWindow = ref<AdminStatsWindow>()
let windowStatsSeq = 0
let windowStatsRequestKey = ''
let acceptedBatchKey = ''
const actualGroupID = (value: unknown) => { const id = Number(value); return Number.isSafeInteger(id) && id > 0 ? id : 0 }
const statsWindowLabel = computed(() => acceptedStatsWindow.value ? formatAdminTableStatsWindow(acceptedStatsWindow.value) : '')
const statsScopeLabel = computed(() => {
  const window = acceptedStatsWindow.value
  if (!window || !statsWindowLabel.value || window.group_id !== actualGroupID(params.group)) return ''
  const group = window.group_id
  const scope = group ? t('usage.cacheRateSelectedGroup', { name: groups.value.find(g => g.id === group)?.name || '#' + group }) : t('usage.cacheRateAllGroups')
  return statsWindowLabel.value + ' · ' + scope
})
const cacheInfoOptions = computed(() => [
  { value: 'window', label: statsScopeLabel.value || windowStatsError.value || t('admin.accounts.cacheRangeLoading'), kind: 'group' }
])
const cacheMenuOptions = computed(() => [
  ...cacheInfoOptions.value,
  {
    value: 'cache_hit_rate',
    label: sortState.sort_by === 'cache_hit_rate' ? t('admin.accounts.reverseSort') : t('admin.accounts.sortCacheRate'),
  },
])
const changeCacheSort = () => {
  handleSort('cache_hit_rate', sortState.sort_by === 'cache_hit_rate' && sortState.sort_order === 'desc' ? 'asc' : 'desc')
}

const accountListKey = () => JSON.stringify([pagination.page, pagination.page_size, params])
const accountWindowStatsIDs = (rows: readonly Pick<AccountListItem, 'id'>[]) =>
  rows.map(row => row.id).sort((a, b) => a - b).join(',')
const hasStatsConsumer = () => isColumnVisible('today_stats') || isColumnVisible('cache_hit_rate') ||
  (isColumnVisible('usage') && accounts.value.some(showsAccountLocalWindowStats))

const invalidateWindowStats = () => {
  windowStatsSeq++
  windowStatsRequestKey = ''
  acceptedBatchKey = ''
  acceptedStatsWindow.value = undefined
  windowStatsByAccountId.value = {}
  windowStatsLoading.value = false
  windowStatsError.value = null
}

const showStatisticsDateChanged = () => {
  invalidateWindowStats()
  windowStatsError.value = t('admin.usageTableStats.dateChanged')
}

const acceptSortedWindowStats = (result: AccountListPage, sortBy: string) => {
  if (!isMetricSort(sortBy)) return
  windowStatsSeq++
  windowStatsRequestKey = ''
  windowStatsLoading.value = false
  windowStatsError.value = null
  acceptedBatchKey = ''
  acceptedStatsWindow.value = result.stats_window
  windowStatsByAccountId.value = Object.fromEntries(result.items.flatMap(row =>
    row.window_stats ? [[row.id, row.window_stats]] : []
  ))
}

const refreshWindowStats = async () => {
  if (disposed || listPreparationPending.value || isMetricSort(sortState.sort_by) || lastListKey.value !== accountListKey()) return
  const ids = accountWindowStatsIDs(accounts.value)
  if (!ids || !hasStatsConsumer()) {
    invalidateWindowStats()
    return
  }
  const range = statsTime.range()
  const listKey = lastListKey.value
  const groupID = actualGroupID(params.group)
  const includeErrors = isColumnVisible('today_stats')
  const requestKey = JSON.stringify([listKey, range, ids, includeErrors])
  if (requestKey === windowStatsRequestKey) return
  const dataKey = JSON.stringify([listKey, range, ids])
  if (acceptedBatchKey !== dataKey) invalidateWindowStats()
  const seq = ++windowStatsSeq
  windowStatsRequestKey = requestKey
  const stillCurrent = () => !disposed && seq === windowStatsSeq && listKey === lastListKey.value &&
    listKey === accountListKey() && ids === accountWindowStatsIDs(accounts.value)
  windowStatsLoading.value = true
  windowStatsError.value = null
  try {
    const result = await adminAPI.usage.getCacheHitRate({
      dimension: 'account', include_window_stats: 1, account_ids: ids, ...range,
      ...(groupID ? { group_id: groupID } : {}),
      ...(includeErrors ? { include_upstream_errors: 1 } : {})
    })
    if (!stillCurrent()) return
    if (!statsTime.isCurrent(range)) {
      showStatisticsDateChanged()
      return
    }
    if (!result.stats || !result.stats_window) {
      windowStatsError.value = t('admin.usageTableStats.unavailable')
      return
    }
    acceptedBatchKey = dataKey
    acceptedStatsWindow.value = result.stats_window
    windowStatsByAccountId.value = result.stats
  } catch (error) {
    if (!stillCurrent()) return
    if (!statsTime.isCurrent(range)) showStatisticsDateChanged()
    else windowStatsError.value = extractApiErrorMessage(error)
  } finally {
    if (seq === windowStatsSeq) {
      windowStatsRequestKey = ''
      windowStatsLoading.value = false
    }
  }
}

const changeStatsTime = (value: string | number | boolean | null) => {
  if (!statsTime.select(value)) return
  invalidateWindowStats()
  if (isMetricSort(sortState.sort_by)) void reload()
  else void refreshWindowStats()
}

const retryWindowStats = () => {
  if (!isMetricSort(sortState.sort_by)) {
    void refreshWindowStats()
    return
  }
  const failure = metricFailure.value
  const range = listStatsRange(params)
  const force = failure?.key === accountListKey() && failure.force && !!range && statsTime.isCurrent(range)
  void load({ forceMetric: force })
}

const clearMetricFailure = (key: string, force: boolean) => {
  if (force || !metricFailure.value?.force || metricFailure.value.key !== key) metricFailure.value = null
}
const recordMetricFailure = (key: string, force: boolean, message: string) => {
  if (force || !metricFailure.value?.force || metricFailure.value.key !== key) metricFailure.value = { key, force, message }
}

const autoRefreshIntervalLabel = (sec: number) => {
  if (sec === 5) return t('admin.accounts.refreshInterval5s')
  if (sec === 10) return t('admin.accounts.refreshInterval10s')
  if (sec === 15) return t('admin.accounts.refreshInterval15s')
  if (sec === 30) return t('admin.accounts.refreshInterval30s')
  return `${sec}s`
}

const formatSchedulerScore = (value: unknown): string => {
  const num = Number(value)
  if (!Number.isFinite(num)) return '-'
  return num.toFixed(6).replace(/\.?0+$/, '')
}

const formatStickySchedulerScore = (score: AccountSchedulerGroupScore): string => {
  if (!score) return '-'
  if (score.sticky_score_infinity) return '+∞'
  return formatSchedulerScore(score.sticky_score)
}

const getSchedulerScoreRows = (account: Account): AccountSchedulerGroupScore[] => {
  const groupRows = Array.isArray(account.scheduler_scores)
    ? account.scheduler_scores.filter(score => score.group_id != null)
    : []
  if (groupRows.length) return groupRows
  // 未分组账号没有分组维度分数，回退展示后端返回的基础分
  if (account.scheduler_score) {
    return [{ group_id: null, ...account.scheduler_score }]
  }
  return []
}

const formatSchedulerScoreGroup = (score: AccountSchedulerGroupScore): string => {
  if ('group_name' in score && score.group_name) return score.group_name
  if ('group_id' in score && score.group_id != null) return `#${score.group_id}`
  return t('admin.accounts.schedulerScore.ungrouped')
}

const loadSavedColumns = () => {
  try {
    const saved = localStorage.getItem(HIDDEN_COLUMNS_KEY)
    if (saved) {
      const parsed = JSON.parse(saved) as string[]
      parsed.forEach(key => {
        hiddenColumns.add(key)
      })
      // Older saved column layouts may have scheduler_score visible; migrate them to the new safe default once.
      if (localStorage.getItem(HIDDEN_COLUMNS_VERSION_KEY) !== HIDDEN_COLUMNS_CURRENT_VERSION) {
        hiddenColumns.add('scheduler_score')
        localStorage.setItem(HIDDEN_COLUMNS_KEY, JSON.stringify([...hiddenColumns]))
        localStorage.setItem(HIDDEN_COLUMNS_VERSION_KEY, HIDDEN_COLUMNS_CURRENT_VERSION)
      }
    } else {
      DEFAULT_HIDDEN_COLUMNS.forEach(key => {
        hiddenColumns.add(key)
      })
      localStorage.setItem(HIDDEN_COLUMNS_VERSION_KEY, HIDDEN_COLUMNS_CURRENT_VERSION)
    }
  } catch (e) {
    console.error('Failed to load saved columns:', e)
    DEFAULT_HIDDEN_COLUMNS.forEach(key => {
      hiddenColumns.add(key)
    })
  }
}

const saveColumnsToStorage = () => {
  try {
    localStorage.setItem(HIDDEN_COLUMNS_KEY, JSON.stringify([...hiddenColumns]))
    localStorage.setItem(HIDDEN_COLUMNS_VERSION_KEY, HIDDEN_COLUMNS_CURRENT_VERSION)
  } catch (e) {
    console.error('Failed to save columns:', e)
  }
}

const loadSavedAutoRefresh = () => {
  try {
    const saved = localStorage.getItem(AUTO_REFRESH_STORAGE_KEY)
    if (!saved) return
    const parsed = JSON.parse(saved) as { enabled?: boolean; interval_seconds?: number }
    autoRefreshEnabled.value = parsed.enabled === true
    const interval = Number(parsed.interval_seconds)
    if (autoRefreshIntervals.includes(interval as any)) {
      autoRefreshIntervalSeconds.value = interval as any
    }
  } catch (e) {
    console.error('Failed to load saved auto refresh settings:', e)
  }
}

const saveAutoRefreshToStorage = () => {
  try {
    localStorage.setItem(
      AUTO_REFRESH_STORAGE_KEY,
      JSON.stringify({
        enabled: autoRefreshEnabled.value,
        interval_seconds: autoRefreshIntervalSeconds.value
      })
    )
  } catch (e) {
    console.error('Failed to save auto refresh settings:', e)
  }
}

if (typeof window !== 'undefined') {
  loadSavedColumns()
  if (sortColumnHidden(sortState.sort_by)) Object.assign(sortState, fallbackVisibleSort())
  saveSortState()
  loadSavedAutoRefresh()
}

const setAutoRefreshEnabled = (enabled: boolean) => {
  autoRefreshEnabled.value = enabled
  saveAutoRefreshToStorage()
  if (enabled) {
    autoRefreshCountdown.value = autoRefreshIntervalSeconds.value
    resumeAutoRefresh()
  } else {
    pauseAutoRefresh()
    autoRefreshCountdown.value = 0
  }
}

const setAutoRefreshInterval = (seconds: (typeof autoRefreshIntervals)[number]) => {
  autoRefreshIntervalSeconds.value = seconds
  saveAutoRefreshToStorage()
  if (autoRefreshEnabled.value) {
    autoRefreshCountdown.value = seconds
  }
}

const toggleColumn = (key: string) => {
  const wasHidden = hiddenColumns.has(key)
  if (hiddenColumns.has(key)) {
    hiddenColumns.delete(key)
  } else {
    hiddenColumns.add(key)
    if (key === 'capacity') capacitySort.clear()
  }
  saveColumnsToStorage()
  if (!wasHidden && sortColumnHidden(sortState.sort_by)) { const next = fallbackVisibleSort(); handleSort(next.sort_by, next.sort_order); return }
  if (['cache_hit_rate', 'today_stats', 'usage'].includes(key)) {
    if (!hasStatsConsumer()) invalidateWindowStats()
    if (wasHidden && sortState.sort_by === 'cache_hit_rate' && key === 'today_stats') void load().catch(() => {})
    else if (wasHidden && (!acceptedStatsWindow.value || key === 'today_stats')) void refreshWindowStats()
  }
  if (key === 'scheduler_score') {
    // The server only returns scheduler scores when this column is visible, so reload the current page immediately.
    syncAccountListDerivedParams()
    load().catch((error) => {
      console.error('Failed to reload accounts after toggling scheduler score column:', error)
    })
  }
}

const isColumnVisible = (key: string) => !hiddenColumns.has(key)
const shouldIncludeSchedulerScore = () => isColumnVisible('scheduler_score')
const listStatsRange = (request: { start_time?: string; end_time?: string; start_date?: string; end_date?: string }): AdminTableStatsRange | undefined => {
  if (request.start_time && request.end_time) return { start_time: request.start_time, end_time: request.end_time }
  if (request.start_date && request.end_date) return { start_date: request.start_date, end_date: request.end_date }
}

const syncAccountListDerivedParams = (refreshStats = true) => {
  const previous = accountListKey()
  const range = statsTime.range()
  const window = acceptedStatsWindow.value
  if (window && refreshStats) {
    const sameWindow = 'start_time' in range
      ? Date.parse(window.window_start) === Date.parse(range.start_time) && Date.parse(window.window_end) === Date.parse(range.end_time)
      : window.start_date === range.start_date && window.end_date === range.end_date
    if (!sameWindow) invalidateWindowStats()
  }
  const requestParams = params as Record<string, unknown>
  requestParams.include_avoidance = '1'
  requestParams.include_running = isColumnVisible('capacity') ? '1' : '0'
  requestParams.include_scheduler_score = shouldIncludeSchedulerScore() ? '1' : '0'
  if (isMetricSort(sortState.sort_by)) {
    if ('start_time' in range) {
      delete requestParams.start_date
      delete requestParams.end_date
    } else {
      delete requestParams.start_time
      delete requestParams.end_time
    }
    Object.assign(requestParams, range, { include_window_stats: 1 })
    if (sortState.sort_by === 'cache_hit_rate' && isColumnVisible('today_stats')) requestParams.include_upstream_errors = 1
    else delete requestParams.include_upstream_errors
  } else {
    delete requestParams.start_date
    delete requestParams.end_date
    delete requestParams.start_time
    delete requestParams.end_time
    delete requestParams.include_window_stats
    delete requestParams.include_upstream_errors
  }
  if (previous !== accountListKey()) autoRefreshETag.value = null
}


const fullBillingCaptures = new WeakMap<AccountListItem[], Map<number, BillingProjectionCapture>>()

const {
  items: accounts,
  loading,
  params,
  pagination,
  load: baseLoad,
  reload: baseReload,
  handlePageChange: baseHandlePageChange,
  handlePageSizeChange: baseHandlePageSizeChange
} = useTableLoader<AccountListItem, any>({
  mergeItems: (rows, current) => {
    const captures = fullBillingCaptures.get(rows)
    if (!captures) return rows
    const byID = new Map(current.map(row => [row.id, row]))
    return rows.map(row => {
      const merged = mergeBillingProjection(byID.get(row.id), row, captures.get(row.id))
      if (merged.changed || merged.discarded) invalidateBillingETags()
      return merged.row
    })
  },
  fetchFn: async (page, size, filters, options): Promise<BasePaginationResponse<AccountListItem>> => {
    if (listPreparationPending.value) throw new DOMException('Aborted', 'AbortError')
    const billingCaptures = captureBillingRows(accounts.value)
    const revision = scheduleRevision
    const sampleVersion = avoidance.capture()
    const version = autoRefreshVersion
    const routeRevision = locationRevision
    const request = { ...filters }
    const key = JSON.stringify([page, size, request])
    if (key !== lastListKey.value) invalidateWindowStats()
    const stillCurrent = () => !listPreparationPending.value && routeRevision === locationRevision && !options?.signal?.aborted && key === JSON.stringify([pagination.page, pagination.page_size, toRaw(params)])
    const requestedRange = listStatsRange(request)
    const force = forceNextMetricLoad && request.sort_by === 'cache_hit_rate'
    forceNextMetricLoad = false
    let result
    try {
      result = await adminAPI.accounts.list(page, size, force ? { ...request, nocache: 1 } : request, options)
      if (requestedRange && !statsTime.isCurrent(requestedRange)) throw new Error(t('admin.usageTableStats.dateChanged'))
    } catch (error) {
      if (!stillCurrent()) throw new DOMException('Aborted', 'AbortError')
      if (version === autoRefreshVersion && revision === scheduleRevision) avoidance.fail(sampleVersion)
      failRunningSample(key)
      if (isMetricSort(request.sort_by)) {
        const hasPreviousResult = key === lastListKey.value
        if (requestedRange && !statsTime.isCurrent(requestedRange)) showStatisticsDateChanged()
        else recordMetricFailure(key, force, t(hasPreviousResult ? 'admin.accounts.metricSortFailedPrevious' : 'admin.accounts.metricSortFailed') + ' ' + extractApiErrorMessage(error))
        if (hasPreviousResult) return {items: accounts.value, total: pagination.total, pages: pagination.pages, page, page_size: size}
        lastListKey.value = ''
        return {items: [], total: 0, pages: 0, page, page_size: size}
      }
      lastListKey.value = ''
      throw error
    }
    if (!stillCurrent()) throw new DOMException('Aborted', 'AbortError')
    if (acceptedStatsWindow.value && !isMetricSort(request.sort_by) &&
      accountWindowStatsIDs(result.items) !== accountWindowStatsIDs(accounts.value)) {
      invalidateWindowStats()
    }
    lastListKey.value = key
    clearMetricFailure(key, force)
    if (version === autoRefreshVersion && (revision === scheduleRevision || result.avoidance_snapshot?.reason === 'not_authorized')) {
      avoidance.accept(sampleVersion, result.avoidance_snapshot, result.items)
    }
    acceptRunningSample(key, result)
    acceptSortedWindowStats(result, request.sort_by)
    if (revision === scheduleRevision) { fullBillingCaptures.set(result.items, billingCaptures); return result }
    // An already in-flight list must not put a successfully cancelled timer back.
    const rows = result.items.flatMap(row => {
      const saved = preserveSavedSchedule(row, revision)
      return saved !== row && !accountMatchesCurrentFilters(saved) ? [] : [saved]
    })
    fullBillingCaptures.set(rows, billingCaptures)
    const total = Math.max(0, result.total - (result.items.length - rows.length))
    return { ...result, items: rows, total, pages: Math.ceil(total / size) }
  },
  initialParams: {
    platform: routeGroup.value ? '' : initialFilters.platform, status: routeGroup.value ? '' : initialFilters.status,
    ...(locatedAccountID.value ? { platform:'', status:'', account_id: locatedAccountID.value } : {}),
    type: '',
    privacy_mode: '',
    group: routeGroup.value ? String(routeGroup.value) : locatedAccountID.value ? '' : defaultGroup.value,
    search: '',
    lite: '1',
    include_scheduler_score: shouldIncludeSchedulerScore() ? '1' : '0',
    include_avoidance: '1',
    include_running: isColumnVisible('capacity') ? '1' : '0',
    sort_by: sortState.sort_by,
    sort_order: sortState.sort_order
  }
})

const avoidanceAccount = computed(() => avoidanceID.value ? accounts.value.find(a => a.id === avoidanceID.value) : undefined)
const errorWindow = computed(() => {
  const w = acceptedStatsWindow.value
  if (!w || !statsScopeLabel.value || metricListError.value || windowStatsError.value || windowStatsLoading.value ||
    lastListKey.value !== accountListKey() || !isColumnVisible('today_stats')) return undefined
  const range = statsTime.range()
  const matches = 'start_time' in range
    ? Date.parse(w.window_start) === Date.parse(range.start_time) && Date.parse(w.window_end) === Date.parse(range.end_time)
    : w.start_date === range.start_date && w.end_date === range.end_date
  return matches && Date.parse(w.window_start) < Date.parse(w.window_end) ? w : undefined
})
function viewUpstreamErrors(id: number) {
  const w = errorWindow.value
  if (w && (windowStatsByAccountId.value[id]?.upstream_errors ?? 0) > 0) {
    void accountRouter.push(accountHistoryRoute(id, w.window_start, w.window_end, w.group_id))
  }
}

const capacitySort = useAdminLocalSort()
const capacitySortOptions = computed(() => [
  { key: 'running', label: t('admin.sort.running') },
  { key: 'capacity', label: t('admin.sort.capacity') },
])
const displayedAccountSort = computed(() => loading.value ? { key: sortState.sort_by, order: sortState.sort_order } : appliedAccountSort.value)
const accountSortSummary = computed(() => {
  const sort = displayedAccountSort.value
  const globalLabel = todaySortOptions.value.find(option => option.key === sort.key)?.label
    ?? cols.value.find(column => column.key === sort.key)?.label
  const local = capacitySortOptions.value.find(option => option.key === capacitySort.key.value)
  const page = globalLabel && local ? t('admin.sort.pageAndGlobal', {
    local: local.label, localArrow: capacitySort.order.value === 'asc' ? '↑' : '↓',
    global: globalLabel, globalArrow: sort.order === 'asc' ? '↑' : '↓'
  }) : ''
  const failed = !loading.value && !lastListKey.value && accounts.value.length > 0 &&
    (sort.key !== sortState.sort_by || sort.order !== sortState.sort_order)
  return [failed ? t('admin.sort.loadFailed') : '', page].filter(Boolean).join(' · ')
})
const capacityMenuOptions = computed(() => [
  { value: 'scope', label: t('admin.sort.currentPage'), kind: 'group' },
  ...capacitySortOptions.value.map(({ key, label }) => ({
    value: key,
    label: key === capacitySort.key.value ? `${label} · ${t('admin.accounts.reverseSort')}` : label,
  })),
  ...(capacitySort.key.value ? [{ value: '', label: t('admin.sort.reset') }] : []),
])
const locallySortedAccounts = computed(() => capacitySort.rows(accounts.value, (row, key) => key === 'capacity' ? row.concurrency : currentRunningSample.value ? row.running_summary?.count : null))
const currentRunningSample = computed(() => runningSample.value?.key === JSON.stringify([pagination.page, pagination.page_size, params]) ? runningSample.value : null)
const runningNow = computed(() => {
  const sample = currentRunningSample.value
  if (!sample) return NaN
  return sample.server + (sample.failed ? 0 : Math.max(0, runningClock.value - sample.local))
})

watch(() => groupOptionsReady.value && !locatedAccountID.value && !routeGroup.value && defaultGroup.value !== 'ungrouped' && !!defaultGroup.value && params.group === defaultGroup.value && !groupsByID.value.has(Number(defaultGroup.value)), (missing) => {
  if (missing && !disposed) appStore.showWarning(t('admin.accounts.defaultGroupUnavailable'))
})

watch(() => params.group, () => { invalidateWindowStats(); runningDialog.value = false }, { flush: 'sync' })
watch(accountListKey, key => {
  avoidance.reset()
  avoidancePanel.value?.close?.()
  if (metricFailure.value && metricFailure.value.key !== key) metricFailure.value = null
}, { flush: 'sync' })

const locatedAccountMissing = computed(() => !!locatedAccountID.value && !listPreparationPending.value && !loading.value && accounts.value.length === 0 && !metricListError.value && lastListKey.value === JSON.stringify([pagination.page, pagination.page_size, toRaw(params)]))

const {
  selectedSet,
  selectedIds: selIds,
  allVisibleSelected,
  isSelected,
  setSelectedIds,
  select,
  deselect,
  toggle: toggleSel,
  clear: clearSelectedIds,
  removeMany: removeSelectedAccounts,
  toggleVisible,
  selectVisible: selectCurrentPage,
  batchUpdate
} = useTableSelection<AccountListItem>({
  rows: accounts,
  getId: (account) => account.id
})

const selectingAllResults = ref(false)
const selectedAllResultIDs = ref<Set<number> | null>(null)
const selectionRequestVersion = ref(0)
const allResultsSelected = computed(() => {
  const snapshot = selectedAllResultIDs.value
  if (!snapshot || snapshot.size === 0 || snapshot.size !== selectedSet.value.size) return false
  return Array.from(snapshot).every(id => selectedSet.value.has(id))
})

const clearSelection = () => {
  selectionRequestVersion.value++
  selectingAllResults.value = false
  selectedAllResultIDs.value = null
  clearSelectedIds()
}

const selectPage = () => {
  if (bulkActionsUnavailable.value) return
  selectCurrentPage()
}

const swipeVirtualContext: SwipeSelectVirtualContext = {
  getVirtualizer: () => dataTableRef.value?.virtualizer ?? null,
  getSortedData: () => dataTableRef.value?.sortedData ?? accounts.value,
  getRowId: (row: any) => row.id,
}

useSwipeSelect(accountTableRef, {
  isSelected,
  select,
  deselect,
  batchUpdate
}, swipeVirtualContext)

let autoRefreshVersion = 0
const invalidateBillingETags = () => {
  autoRefreshETag.value = null
  upstreamBillingRateETag.value = null
}
const resetAutoRefreshCache = () => {
  autoRefreshVersion++
  autoRefreshETag.value = null
  upstreamBillingRateETag.value = null
}

let forceNextMetricLoad = false
type AccountLoadOptions = {
  forceMetric?: boolean
  refreshStats?: boolean
}

const load = async (options: AccountLoadOptions = {}) => {
  if (listPreparationPending.value) return
  const requestParams = params as any
  syncAccountListDerivedParams(options.refreshStats !== false)
  hasPendingListSync.value = false
  resetAutoRefreshCache()
  pendingWindowStatsRefresh.value = false
  requestParams.lite = '1'
  forceNextMetricLoad = options.forceMetric === true
  const revision = autoRefreshVersion
  await baseLoad()
  if (revision === autoRefreshVersion && options.refreshStats !== false) await refreshWindowStats()
}

const reload = async () => {
  if (listPreparationPending.value) return
  syncAccountListDerivedParams()
  hasPendingListSync.value = false
  resetAutoRefreshCache()
  pendingWindowStatsRefresh.value = false
  const revision = autoRefreshVersion
  await baseReload()
  if (revision === autoRefreshVersion) await refreshWindowStats()
}

const buildUpstreamBillingRateFilters = () => {
  if (isMetricSort(sortState.sort_by)) return { account_ids: accounts.value.map(row => row.id).join(',') }
  const rawParams = toRaw(params) as Record<string, unknown>
  return {
    platform: typeof rawParams.platform === 'string' ? rawParams.platform : '',
    type: typeof rawParams.type === 'string' ? rawParams.type : '',
    status: typeof rawParams.status === 'string' ? rawParams.status : '',
    group: typeof rawParams.group === 'string' ? rawParams.group : '',
    search: typeof rawParams.search === 'string' ? rawParams.search : '',
    privacy_mode: typeof rawParams.privacy_mode === 'string' ? rawParams.privacy_mode : '',
    sort_by: sortState.sort_by,
    sort_order: sortState.sort_order
  }
}

const sameAccountIDOrder = (left: number[], right: number[]) =>
  left.length === right.length && left.every((id, index) => id === right[index])

const upstreamBillingRateContextKey = () => JSON.stringify({
  page: pagination.page,
  pageSize: pagination.page_size,
  filters: buildUpstreamBillingRateFilters()
})

const applyUpstreamBillingRateSnapshots = async (
  result: NonNullable<Awaited<ReturnType<typeof adminAPI.accounts.getUpstreamBillingRatesWithEtag>>['data']>,
  captures: Map<number, BillingProjectionCapture>,
  etag: string | null
) => {
  const nextIDs = result.items.map(item => item.account_id)
  const currentIDs = accounts.value.map(account => account.id)

  // The compact response cannot fill a row that crossed a page boundary.
  // Only that case needs the expensive, full account-list request.
  if (!isMetricSort(sortState.sort_by) && (result.total !== pagination.total || !sameAccountIDOrder(nextIDs, currentIDs))) {
    try {
      await load({ refreshStats: false })
    } catch (error) {
      console.error('Failed to reconcile upstream billing sort:', error)
    }
    upstreamBillingRateETag.value = null
    return
  }

  if (isMetricSort(sortState.sort_by) && currentIDs.some(id => !nextIDs.includes(id))) hasPendingListSync.value = true
  const itemsByID = new Map(result.items.map(item => [item.account_id, item]))
  let changed = false
  let discarded = false
  const nextAccounts = accounts.value.map(account => {
    const item = itemsByID.get(account.id)
    if (!item) return account
    const snapshot = item.snapshot ?? null
    const extra = billingResponseExtra(account.extra, snapshot, item.upstream_newapi_group)
    const merged = mergeBillingProjection(account, { ...account, extra }, captures.get(account.id))
    discarded ||= merged.discarded
    if (merged.changed) autoRefreshETag.value = null
    if (JSON.stringify(account.extra) === JSON.stringify(merged.row.extra)) return account
    const nextAccount = {
      ...merged.row,
      ...(!hasNewAPIGroup(merged.row.extra) && !merged.discarded && typeof snapshot?.synced_rate_multiplier === 'number'
        ? { rate_multiplier: snapshot.synced_rate_multiplier }
        : {})
    }
    syncAccountRefs(nextAccount)
    changed = true
    return nextAccount
  })

  if (changed) {
    accounts.value = nextAccounts
    upstreamBillingNow.value = Date.now()
  }
  upstreamBillingRateETag.value = discarded ? null : etag
}

const refreshUpstreamBillingRates = async (force = false) => {
  if (locatedAccountID.value) return
  if (upstreamBillingRateRefreshing.value || loading.value || accounts.value.length === 0) return
  if (!force && (
    probingUpstreamBilling.size > 0 ||
    isAnyModalOpen.value ||
    menu.show ||
    showAccountToolsDropdown.value ||
    showAutoRefreshDropdown.value ||
    (typeof document !== 'undefined' && document.hidden)
  )) return

  const controller = new AbortController()
  upstreamBillingRateAbortController = controller
  upstreamBillingRateRefreshing.value = true
  try {
    const requestContextKey = upstreamBillingRateContextKey()
    const captures = captureBillingRows(accounts.value)
    const result = await adminAPI.accounts.getUpstreamBillingRatesWithEtag(
      pagination.page,
      pagination.page_size,
      buildUpstreamBillingRateFilters(),
      { etag: force ? null : upstreamBillingRateETag.value, signal: controller.signal }
    )
    if (locatedAccountID.value || loading.value || requestContextKey !== upstreamBillingRateContextKey()) return
    if (!result.notModified && result.data) {
      await applyUpstreamBillingRateSnapshots(result.data, captures, result.etag ?? null)
    }
  } catch (error) {
    const refreshError = error as { name?: string; code?: string }
    if (refreshError.name !== 'AbortError' && refreshError.name !== 'CanceledError' && refreshError.code !== 'ERR_CANCELED') {
      console.error('Failed to refresh upstream billing rates:', error)
    }
  } finally {
    if (upstreamBillingRateAbortController === controller) upstreamBillingRateAbortController = null
    upstreamBillingRateRefreshing.value = false
  }
}

const refreshUpstreamBillingSortedList = async (force = false) => {
  if (!force && sortState.sort_by !== 'upstream_billing_rate') return
  await refreshUpstreamBillingRates(force)
}

useIntervalFn(() => { void refreshUpstreamBillingRates() }, 5 * 60_000, { immediate: false })

const saveAccountFilterValues = () => {
  if (bulkActionsUnavailable.value) return
  try {
    localStorage.setItem(ACCOUNT_FILTER_STORAGE_KEY, JSON.stringify({
      platform: params.platform,
      status: params.status, default_group: defaultGroup.value
    }))
  } catch {
    // Filtering must remain available when browser storage is unavailable.
  }
}

const delayedListReload = useDebounceFn((revision: number) => {
  if (!disposed && !listPreparationPending.value && revision === locationRevision) {
    syncAccountListDerivedParams()
    return baseReload()
  }
}, 300)
const debouncedReload = () => {
  if (listPreparationPending.value) return
  saveAccountFilterValues()
  invalidateWindowStats()
  clearSelection()
  syncAccountListDerivedParams()
  hasPendingListSync.value = false
  resetAutoRefreshCache()
  pendingWindowStatsRefresh.value = true
  void delayedListReload(locationRevision)
}

const handlePageChange = (page: number) => {
  syncAccountListDerivedParams()
  hasPendingListSync.value = false
  resetAutoRefreshCache()
  pendingWindowStatsRefresh.value = true
  baseHandlePageChange(page)
}

const handlePageSizeChange = (size: number) => {
  syncAccountListDerivedParams()
  hasPendingListSync.value = false
  resetAutoRefreshCache()
  pendingWindowStatsRefresh.value = true
  baseHandlePageSizeChange(size)
}

const handleSort = (key: string, order: AccountSortOrder) => {
  capacitySort.clear()
  if (key !== sortState.sort_by && isMetricSort(key)) order = 'desc'
  sortState.sort_by = key
  sortState.sort_order = order
  saveSortState()
  const requestParams = params as any
  requestParams.sort_by = key
  requestParams.sort_order = order
  syncAccountListDerivedParams()
  pagination.page = 1
  hasPendingListSync.value = false
  resetAutoRefreshCache()
  pendingWindowStatsRefresh.value = true
  load()
}

watch(loading, (isLoading, wasLoading) => {
  if (wasLoading && !isLoading) {
    upstreamBillingNow.value = Date.now()
  }
  if (wasLoading && !isLoading && pendingWindowStatsRefresh.value) {
    pendingWindowStatsRefresh.value = false
    refreshWindowStats().catch((error) => {
      console.error('Failed to refresh account today stats after table load:', error)
    })
  }
})

watch(accounts, (rows) => {
  const visibleIDs = new Set(rows.map((row) => String(row.id)))
  usageBatchByAccountId.value = Object.fromEntries(
    Object.entries(usageBatchByAccountId.value).filter(([key]) => visibleIDs.has(key))
  )
  usageBatchErrorByAccountId.value = Object.fromEntries(
    Object.entries(usageBatchErrorByAccountId.value).filter(([key]) => visibleIDs.has(key))
  )
  usageBatchLoadingByAccountId.value = Object.fromEntries(
    Object.entries(usageBatchLoadingByAccountId.value).filter(([key]) => visibleIDs.has(key))
  )
  usageBatchRequestTokenByAccountId.value = Object.fromEntries(
    Object.entries(usageBatchRequestTokenByAccountId.value).filter(([key]) => visibleIDs.has(key))
  )
})

const isAnyModalOpen = computed(() => {
  return (
    runningDialog.value ||
    showCreate.value ||
    showEdit.value ||
    showSync.value ||
    showImportData.value ||
    showExportDataDialog.value ||
    showBulkEdit.value ||
    showTempUnsched.value ||
    showDeleteDialog.value ||
    showReAuth.value ||
    showTest.value ||
    showStats.value ||
    showSchedulePanel.value ||
    showErrorPassthrough.value ||
    showTLSFingerprintProfiles.value
  )
})

const enterAutoRefreshSilentWindow = () => {
  autoRefreshSilentUntil.value = Date.now() + AUTO_REFRESH_SILENT_WINDOW_MS
  autoRefreshCountdown.value = autoRefreshIntervalSeconds.value
}

const inAutoRefreshSilentWindow = () => {
  return Date.now() < autoRefreshSilentUntil.value
}

const shouldReplaceAutoRefreshRow = (current: Account, next: Account) => {
  return (
    current.updated_at !== next.updated_at ||
    JSON.stringify(current.running_summary) !== JSON.stringify(next.running_summary) ||
    current.current_concurrency !== next.current_concurrency ||
    current.current_window_cost !== next.current_window_cost ||
    current.active_sessions !== next.active_sessions ||
    current.schedulable !== next.schedulable ||
    current.schedule_resume_at !== next.schedule_resume_at ||
    current.status !== next.status ||
    current.rate_limit_reset_at !== next.rate_limit_reset_at ||
    current.overload_until !== next.overload_until ||
    current.temp_unschedulable_until !== next.temp_unschedulable_until ||
    buildAccountUsageRefreshKey(current) !== buildAccountUsageRefreshKey(next) ||
    buildGrokUsageRefreshKey(current) !== buildGrokUsageRefreshKey(next)
  )
}

const syncAccountRefs = (nextAccount: Account) => {
  if (edAcc.value?.id === nextAccount.id) edAcc.value = nextAccount
  if (reAuthAcc.value?.id === nextAccount.id) reAuthAcc.value = nextAccount
  if (tempUnschedAcc.value?.id === nextAccount.id) tempUnschedAcc.value = nextAccount
  if (deletingAcc.value?.id === nextAccount.id) deletingAcc.value = nextAccount
  if (menu.acc?.id === nextAccount.id) menu.acc = nextAccount
}

const mergeAccountsIncrementally = (nextRows: Account[], captures: Map<number, BillingProjectionCapture>) => {
  let discarded = false
  const currentRows = accounts.value
  const currentByID = new Map(currentRows.map(row => [row.id, row]))
  let changed = nextRows.length !== currentRows.length
  const mergedRows = nextRows.map((nextRow) => {
    const currentRow = currentByID.get(nextRow.id)
    if (!currentRow) {
      changed = true
      return nextRow
    }
    const merged = mergeBillingProjection(currentRow, nextRow, captures.get(nextRow.id))
    discarded ||= merged.discarded
    if (merged.changed) upstreamBillingRateETag.value = null
    if (merged.changed || shouldReplaceAutoRefreshRow(currentRow, merged.row)) {
      changed = true
      syncAccountRefs(merged.row)
      return merged.row
    }
    return currentRow
  })
  if (!changed) {
    for (let i = 0; i < mergedRows.length; i += 1) {
      if (mergedRows[i].id !== currentRows[i]?.id) {
        changed = true
        break
      }
    }
  }
  if (changed) {
    accounts.value = mergedRows
  }
  return !discarded
}

const refreshAccountsIncrementally = async () => {
  if (listPreparationPending.value || autoRefreshFetching.value) return
  syncAccountListDerivedParams()
  autoRefreshFetching.value = true
  const version = autoRefreshVersion
  const revision = scheduleRevision
  const sampleVersion = avoidance.capture()
  const requestPage = pagination.page, requestSize = pagination.page_size
  const requestFilters = { ...toRaw(params) }
  const requestKey = JSON.stringify([requestPage, requestSize, requestFilters])
  const captures = captureBillingRows(accounts.value)
  try {
    const requestedRange = listStatsRange(requestFilters)
    const result = await adminAPI.accounts.listWithEtag(
      requestPage,
      requestSize,
      requestFilters as {
        platform?: string
        type?: string
        status?: string
        privacy_mode?: string
        group?: string
        search?: string
        sort_by?: string
        sort_order?: AccountSortOrder

      },
      { etag: autoRefreshETag.value }
    )

    if (version !== autoRefreshVersion || revision !== scheduleRevision || requestKey !== JSON.stringify([pagination.page,pagination.page_size,toRaw(params)])) return
    if (requestedRange && !statsTime.isCurrent(requestedRange)) {
      showStatisticsDateChanged()
      return
    }
    lastListKey.value = requestKey
    if (!result.notModified && result.data) {
      acceptRunningSample(requestKey, result.data)
      pagination.total = result.data.total || 0
      pagination.pages = result.data.pages || 0
      acceptSortedWindowStats(result.data, requestFilters.sort_by)
      const applied = mergeAccountsIncrementally(result.data.items || [], captures)
      const accepted = avoidance.accept(sampleVersion, result.data.avoidance_snapshot, result.data.items)
      if (accepted) autoRefreshETag.value = applied ? result.etag ?? null : null
      hasPendingListSync.value = false
    }
    if (result.notModified) avoidance.confirm(sampleVersion)
    if (result.notModified && runningSample.value?.key === requestKey) {
      const confirmed = Date.now()
      const previous = runningSample.value
      runningSample.value = { ...previous, server: previous.server + Math.max(0, confirmed - previous.local), local: confirmed, failed: false, updated: new Date(confirmed).toLocaleTimeString() }
      runningClock.value = confirmed
    }
    clearMetricFailure(requestKey, false)
    upstreamBillingNow.value = Date.now()

    await refreshWindowStats()
  } catch (error) {
    if (version === autoRefreshVersion && revision === scheduleRevision && requestKey === JSON.stringify([pagination.page,pagination.page_size,toRaw(params)])) {
      avoidance.fail(sampleVersion)
      failRunningSample(requestKey)
      const failedRange = listStatsRange(requestFilters)
      if (failedRange && !statsTime.isCurrent(failedRange)) showStatisticsDateChanged()
      else if (isMetricSort(requestFilters.sort_by)) {
        recordMetricFailure(requestKey, false, t(requestKey === lastListKey.value ? 'admin.accounts.metricSortFailedPrevious' : 'admin.accounts.metricSortFailed') + ' ' + extractApiErrorMessage(error))
      } else lastListKey.value = ''
    }
    console.error('Auto refresh failed:', error)
  } finally {
    autoRefreshFetching.value = false
  }
}

const handleManualRefresh = async () => {
  statsTime.refreshRecentRange()
  await Promise.all([load({ forceMetric: true }), loadUpstreamBillingProbeGlobalState()])
  // Force usage cells to refetch /usage on explicit user refresh.
  usageManualRefreshToken.value += 1
}

const loadUpstreamBillingProbeGlobalState = async () => {
  try {
    const settings = await adminAPI.accounts.getUpstreamBillingProbeSettings()
    upstreamBillingProbeGloballyEnabled.value = settings.enabled
    upstreamBillingScheduleMode.value = settings.schedule_mode ?? 'interval'
  } catch (error) {
    console.error('Failed to load upstream billing probe settings:', error)
  }
}

const closeAccountToolsDropdown = () => {
  showAccountToolsDropdown.value = false
}

const updateAccountToolsDropdownPosition = () => {
  const trigger = accountToolsTriggerRef.value
  if (!trigger) return

  const position = getFloatingPanelPosition(
    trigger.getBoundingClientRect(),
    document.documentElement.clientWidth || window.innerWidth,
    window.innerHeight
  )
  Object.assign(accountToolsDropdownPosition, position)
}

const toggleAccountToolsDropdown = () => {
  const nextVisible = !showAccountToolsDropdown.value
  showAutoRefreshDropdown.value = false
  if (nextVisible) updateAccountToolsDropdownPosition()
  showAccountToolsDropdown.value = nextVisible
  if (nextVisible) void nextTick(() => accountToolsMenuRef.value?.querySelector('button')?.focus())
}

const openSyncFromCrs = () => {
  closeAccountToolsDropdown()
  showSync.value = true
}

const openImportData = () => {
  closeAccountToolsDropdown()
  showImportData.value = true
}

const openExportDataDialogFromMenu = () => {
  closeAccountToolsDropdown()
  openExportDataDialog()
}

const openErrorPassthrough = () => {
  closeAccountToolsDropdown()
  showErrorPassthrough.value = true
}

const openTLSFingerprintProfiles = () => {
  closeAccountToolsDropdown()
  showTLSFingerprintProfiles.value = true
}

const syncPendingListChanges = async () => {
  hasPendingListSync.value = false
  await load()
  // Keep behavior consistent with manual refresh.
  usageManualRefreshToken.value += 1
}

const { pause: pauseAutoRefresh, resume: resumeAutoRefresh } = useIntervalFn(
  async () => {
    if (document.hidden) return
    runningClock.value = Date.now()
    if (!autoRefreshEnabled.value) return
    if (loading.value || autoRefreshFetching.value) return
    if (isAnyModalOpen.value) return
    if (menu.show || showAccountToolsDropdown.value || showAutoRefreshDropdown.value) return
    if (inAutoRefreshSilentWindow()) {
      autoRefreshCountdown.value = Math.max(
        0,
        Math.ceil((autoRefreshSilentUntil.value - Date.now()) / 1000)
      )
      return
    }

    if (autoRefreshCountdown.value <= 0) {
      autoRefreshCountdown.value = autoRefreshIntervalSeconds.value
      await refreshAccountsIncrementally()
      return
    }

    autoRefreshCountdown.value -= 1
  },
  1000,
  { immediate: false }
)

const GROK_QUOTA_SIGNAL_MAX_AGE_MS = 24 * 60 * 60 * 1000
const GROK_QUOTA_SIGNAL_MAX_FUTURE_SKEW_MS = 5 * 60 * 1000

function firstNonBlankString(...values: unknown[]): string | undefined {
  return values.find((value): value is string => (
    typeof value === 'string' && value.trim().length > 0
  ))
}

function normalizeGrokPlanKey(value: unknown): string {
  if (typeof value !== 'string') return ''
  return value
    .trim()
    .toLowerCase()
    .replace(/[\s_-]+/g, '')
}

function grokPersistedQuotaSnapshot(extra: Record<string, any>): Record<string, any> | undefined {
  const usage = extra.grok_usage_snapshot
  if (usage && typeof usage === 'object' && !Array.isArray(usage)) {
    return usage as Record<string, any>
  }
  const legacy = extra.grok_quota_snapshot
  if (legacy && typeof legacy === 'object' && !Array.isArray(legacy)) {
    return legacy as Record<string, any>
  }
  return undefined
}

function isGrokQuotaTimestampFresh(raw: unknown): boolean {
  const value = String(raw || '').trim()
  if (!value) return false
  const observedAt = Date.parse(value)
  if (!Number.isFinite(observedAt)) return false
  const age = Date.now() - observedAt
  return age <= GROK_QUOTA_SIGNAL_MAX_AGE_MS && age >= -GROK_QUOTA_SIGNAL_MAX_FUTURE_SKEW_MS
}

function isGrok45ResponsesQuotaModel(model: unknown): boolean {
  const value = String(model || '')
    .trim()
    .toLowerCase()
    .replace(/^(x-ai|xai)\//, '')
  return value === 'grok-4.5' || value.startsWith('grok-4.5-')
}

function grokQuotaLooksHeavy(snapshot: Record<string, any> | undefined): boolean {
  const req = Number(snapshot?.requests?.limit ?? 0)
  const tok = Number(snapshot?.tokens?.limit ?? 0)
  return req >= 8300 || tok >= 53_000_000
}

function grok45ResponsesPlanIsHeavy(snapshot: Record<string, any> | undefined): boolean {
  if (!snapshot) return false
  const hint = normalizeGrokPlanKey(snapshot.plan_from_45_responses)
  if (hint === 'supergrokheavy' && isGrokQuotaTimestampFresh(snapshot.plan_from_45_responses_at)) {
    return true
  }
  const observedAt = snapshot.last_headers_seen_at || snapshot.updated_at
  return (
    isGrok45ResponsesQuotaModel(snapshot.model) &&
    isGrokQuotaTimestampFresh(observedAt) &&
    grokQuotaLooksHeavy(snapshot)
  )
}

// JWT / unambiguous credentials outrank snapshots. SuperGrokPro is ambiguous
// (covers SuperGrok and Heavy). 8300/53M only upgrades when the window came
// from grok-4.5 Responses (or a carried 4.5 hint).
function getAccountPlanType(row: any): string | undefined {
  if (!row) return undefined
  if (row.platform === 'grok') {
    const extra = (row.extra || {}) as Record<string, any>
    const billing = extra.grok_billing_snapshot as Record<string, any> | undefined
    const usage = extra.grok_usage_snapshot as Record<string, any> | undefined
    const legacyQuota = extra.grok_quota_snapshot as Record<string, any> | undefined
    const quota = grokPersistedQuotaSnapshot(extra)
    const cred = firstNonBlankString(row.credentials?.subscription_tier)
    const credKey = normalizeGrokPlanKey(cred)
    if (credKey && credKey !== 'supergrokpro') {
      return cred
    }
    if (
      grok45ResponsesPlanIsHeavy(quota) &&
      (credKey === 'supergrokpro' ||
        normalizeGrokPlanKey(billing?.plan) === 'supergrok' ||
        normalizeGrokPlanKey(billing?.plan) === 'supergrokpro')
    ) {
      return 'SuperGrok Heavy'
    }
    if (credKey === 'supergrokpro') {
      return firstNonBlankString(billing?.plan) || 'SuperGrok'
    }
    return firstNonBlankString(
      billing?.plan,
      usage?.subscription_tier,
      legacyQuota?.subscription_tier,
      extra.subscription_tier,
      row.credentials?.plan_type,
      row.parent_plan_type
    )
  }
  return firstNonBlankString(row.credentials?.plan_type, row.parent_plan_type)
}

function getOpenAIAuthMode(row: any): string | undefined {
  if (!row || row.platform !== 'openai' || row.type !== 'oauth') return undefined
  const authMode = row.credentials?.auth_mode
  return typeof authMode === 'string' && authMode.trim() ? authMode : undefined
}

// Antigravity 订阅等级辅助函数
function getAntigravityTierFromRow(row: any): string | null {
  if (row.platform !== 'antigravity') return null
  const extra = row.extra as Record<string, unknown> | undefined
  if (!extra) return null
  const lca = extra.load_code_assist as Record<string, unknown> | undefined
  if (!lca) return null
  const paid = lca.paidTier as Record<string, unknown> | undefined
  if (paid && typeof paid.id === 'string') return paid.id
  const current = lca.currentTier as Record<string, unknown> | undefined
  if (current && typeof current.id === 'string') return current.id
  return null
}

function getAntigravityTierLabel(row: any): string | null {
  const tier = getAntigravityTierFromRow(row)
  switch (tier) {
    case 'free-tier': return t('admin.accounts.tier.free')
    case 'g1-pro-tier': return t('admin.accounts.tier.pro')
    case 'g1-ultra-tier': return t('admin.accounts.tier.ultra')
    default: return null
  }
}

// 账号显示邮箱:优先账号自身(extra/credentials),影子账号回退母账号 parent_email。
// 供名称单元格 v-if/标题/文本三处共用,避免同一回退链在模板里重复三次。
function accountDisplayEmail(row: any): string {
  return row.extra?.email_address || row.extra?.email || row.credentials?.email || row.parent_email || ''
}

function accountHomepageUrl(row: Account): string {
  if (row.type !== 'apikey' || typeof row.credentials?.base_url !== 'string') return ''
  const baseUrl = sanitizeUrl(row.credentials.base_url)
  return baseUrl ? new URL(baseUrl).origin : ''
}

type OpenAICompactBadgeState = 'active' | 'blocked' | 'auto'

function getOpenAICompactState(row: any): OpenAICompactBadgeState | null {
  if (row.platform !== 'openai' || (row.type !== 'oauth' && row.type !== 'apikey')) return null
  const extra = row.extra as Record<string, unknown> | undefined
  const mode = typeof extra?.openai_compact_mode === 'string' ? extra.openai_compact_mode : 'auto'
  if (mode === 'force_on') return 'active'
  if (mode === 'force_off') return 'blocked'
  if (typeof extra?.openai_compact_supported === 'boolean') {
    return extra.openai_compact_supported ? 'active' : 'blocked'
  }
  return 'auto'
}

function getOpenAICompactMeta(row: any): { label: string; className: string; dotClass: string } | null {
  const state = getOpenAICompactState(row)
  if (!state) return null
  switch (state) {
    case 'active':
      return {
        label: t('admin.accounts.openai.compactSupported'),
        className: 'text-emerald-600 dark:text-emerald-300',
        dotClass: 'bg-emerald-500 shadow-[0_0_0_2px_rgba(16,185,129,0.14)]'
      }
    case 'blocked':
      return {
        label: t('admin.accounts.openai.compactUnsupported'),
        className: 'text-rose-600 dark:text-rose-300',
        dotClass: 'bg-rose-500 shadow-[0_0_0_2px_rgba(244,63,94,0.14)]'
      }
    case 'auto':
      return {
        label: t('admin.accounts.openai.compactAuto'),
        className: 'text-slate-500 dark:text-slate-400',
        dotClass: 'bg-slate-300 dark:bg-slate-500'
      }
  }
}

function getOpenAICompactTitle(row: any): string {
  const extra = row.extra as Record<string, unknown> | undefined
  const checkedAt = typeof extra?.openai_compact_checked_at === 'string' ? extra.openai_compact_checked_at : ''
  const label = getOpenAICompactMeta(row)?.label || ''
  if (!checkedAt) return label
  return `${label} | ${t('admin.accounts.openai.compactLastChecked')}: ${formatDateTime(new Date(checkedAt))}`
}

function getAntigravityTierClass(row: any): string {
  const tier = getAntigravityTierFromRow(row)
  switch (tier) {
    case 'free-tier': return 'bg-gray-100 text-gray-600 dark:bg-dark-700 dark:text-gray-300'
    case 'g1-pro-tier': return 'bg-blue-100 text-blue-600 dark:bg-blue-900/40 dark:text-blue-300'
    case 'g1-ultra-tier': return 'bg-purple-100 text-purple-600 dark:bg-purple-900/40 dark:text-purple-300'
    default: return ''
  }
}

// All available columns
const allColumns = computed(() => {
  const c = [
    { key: 'select', label: '', sortable: false },
    { key: 'name', label: t('admin.accounts.columns.name'), sortable: true },
    { key: 'id', label: t('admin.accounts.columns.id'), sortable: true },
    { key: 'platform_type', label: t('admin.accounts.columns.platformType'), sortable: false },
    { key: 'capacity', label: t('admin.accounts.columns.capacity'), sortable: false },
    { key: 'status', label: t('admin.accounts.columns.status'), sortable: true },
    { key: 'schedulable', label: t('admin.accounts.columns.schedulable'), sortable: true },
    { key: 'today_stats', label: t('admin.usageTableStats.column'), sortable: false },
    { key: 'cache_hit_rate', label: t('admin.accounts.columns.cacheHitRate'), sortable: true, sortInHeader: true }
  ]
  if (!authStore.isSimpleMode) {
    c.push({ key: 'groups', label: t('admin.accounts.columns.groups'), sortable: false })
  }
  c.push({ key: 'usage', label: t('admin.accounts.columns.usageWindows'), sortable: false })
  c.push(
    { key: 'proxy', label: t('admin.accounts.columns.proxy'), sortable: false },
    { key: 'priority', label: t('admin.accounts.columns.priority'), sortable: true },
    { key: 'scheduler_score', label: t('admin.accounts.columns.schedulerScore'), sortable: false },
    { key: 'rate_multiplier', label: t('admin.accounts.columns.billingRateMultiplier'), sortable: true },
    { key: 'upstream_billing_rate', label: t('admin.accounts.columns.upstreamBillingRate'), sortable: true },
    { key: 'last_used_at', label: t('admin.accounts.columns.lastUsed'), sortable: true },
    { key: 'created_at', label: t('admin.accounts.columns.createdAt'), sortable: true },
    { key: 'expires_at', label: t('admin.accounts.columns.expiresAt'), sortable: true },
    { key: 'notes', label: t('admin.accounts.columns.notes'), sortable: false },
    { key: 'actions', label: t('admin.accounts.columns.actions'), sortable: false }
  )
  return c
})

// Columns that can be toggled (exclude select, name, and actions)
const toggleableColumns = computed(() =>
  allColumns.value.filter(col => col.key !== 'select' && col.key !== 'name' && col.key !== 'actions')
)

// Filtered columns based on visibility
const cols = computed(() =>
  allColumns.value.filter(col =>
    (col.key !== 'select' || !locatedAccountID.value) && (col.key === 'select' || col.key === 'name' || col.key === 'actions' || !hiddenColumns.has(col.key))
  )
)

const accountDetailLoading = new Set<number>()
const loadAccountDetails = async (account: Pick<AccountListItem, 'id'>, includeVideoQuote = false, includeApiKeySuffix = false): Promise<Account | null> => {
  if (!accountTargetAllowed(account.id) || accountDetailLoading.has(account.id)) return null
  accountDetailLoading.add(account.id)
  try {
    const result = includeApiKeySuffix
      ? await adminAPI.accounts.getById(account.id, includeVideoQuote, true)
      : includeVideoQuote
        ? await adminAPI.accounts.getById(account.id, true)
        : await adminAPI.accounts.getById(account.id)
    return accountTargetAllowed(result.id) ? result : null
  } catch (error) {
    console.error('Failed to load account details:', error)
    appStore.showError(extractApiErrorMessage(error, t('common.error')))
    return null
  } finally {
    accountDetailLoading.delete(account.id)
  }
}

const handleEdit = async (a: AccountListItem) => {
  const account = await loadAccountDetails(a, !authStore.isSimpleMode, true)
  if (!account) return
  const { api_key_suffix, ...editableAccount } = account
  editApiKeySuffix.value = api_key_suffix
  edAcc.value = editableAccount
  showEdit.value = true
}
const openMenu = (a: Account, e: MouseEvent) => {
  if (!accountTargetAllowed(a.id)) return
  menu.acc = a
  const target = e.currentTarget as HTMLElement
  menuTrigger = target
  menu.anchorRect = target.getBoundingClientRect()
  menu.show = true
}
const toggleSelectAllVisible = (event: Event) => {
  if (bulkActionsUnavailable.value) return
  const target = event.target as HTMLInputElement
  toggleVisible(target.checked)
}
const handleBulkDelete = async () => {
  if (bulkActionsUnavailable.value) return
  const accountIds = [...selIds.value]
  if (!confirm(t('admin.accounts.bulkActions.confirmDelete', { count: accountIds.length }))) return
  try {
    const result = await adminAPI.accounts.batchDelete(accountIds)
    if (result.failed > 0) {
      appStore.showError(t('admin.accounts.bulkActions.partialSuccess', {
        success: result.success,
        failed: result.failed
      }))
      setSelectedIds(result.failed_ids?.length ? result.failed_ids : accountIds)
    } else {
      appStore.showSuccess(t('admin.accounts.bulkActions.deleteSuccess', { count: result.success }))
      clearSelection()
    }
    await reload()
  } catch (error) {
    console.error('Failed to bulk delete accounts:', error)
    appStore.showError(String(error))
  }
}
const handleBulkResetStatus = async () => {
  if (bulkActionsUnavailable.value) return
  if (!confirm(t('common.confirm'))) return
  try {
    const result = await adminAPI.accounts.batchClearError(selIds.value)
    if (result.failed > 0) {
      appStore.showError(t('admin.accounts.bulkActions.partialSuccess', { success: result.success, failed: result.failed }))
    } else {
      appStore.showSuccess(t('admin.accounts.bulkActions.resetStatusSuccess', { count: result.success }))
      clearSelection()
    }
    reload()
  } catch (error) {
    console.error('Failed to bulk reset status:', error)
    appStore.showError(String(error))
  }
}
const handleBulkRefreshToken = async () => {
  if (bulkActionsUnavailable.value) return
  if (!confirm(t('common.confirm'))) return
  const accountIds = [...selIds.value]
  try {
    const result = await adminAPI.accounts.batchRefresh(accountIds)
    if (result.failed > 0) {
      appStore.showError(t('admin.accounts.bulkActions.partialSuccess', { success: result.success, failed: result.failed }))
      const failedIds = result.errors?.map(error => error.account_id) ?? []
      setSelectedIds(failedIds.length > 0 ? failedIds : accountIds)
    } else {
      appStore.showSuccess(t('admin.accounts.bulkActions.refreshTokenSuccess', { count: result.success }))
      clearSelection()
    }
    reload()
  } catch (error) {
    console.error('Failed to bulk refresh token:', error)
    appStore.showError(String(error))
  }
}
const handleBulkProbeUpstreamBilling = async () => {
  if (bulkActionsUnavailable.value) return
  const accountIDs = [...selIds.value]
  if (accountIDs.length === 0) {
    appStore.showError(t('admin.accounts.upstreamBilling.noEligibleAccounts'))
    return
  }
  if (accountIDs.length > 20) {
    appStore.showError(t('admin.accounts.upstreamBilling.batchLimit'))
    return
  }
  accountIDs.forEach(id => probingUpstreamBilling.add(id))
  const captures = captureBillingRows(accounts.value)
  try {
    const results = await adminAPI.accounts.probeUpstreamBillingBatch(accountIDs)
    let patched = false
    results.forEach(result => {
      patchUpstreamBillingSnapshot(result, captures)
      if (result.snapshot) patched = true
    })
    if (patched) await refreshAccountsAfterUpstreamBillingProbe()
    const failed = results.filter(result => result.error).length
    if (failed > 0) {
      const summary = t('admin.accounts.upstreamBilling.batchPartial', { success: results.length - failed, failed })
      const unconfirmed = results.some(result => result.upstream_newapi_group === '' && result.error)
      appStore.showError(unconfirmed ? `${summary} ${t('admin.accounts.upstreamBilling.newAPIUnconfirmedAction')}` : summary)
    } else {
      appStore.showSuccess(t('admin.accounts.upstreamBilling.batchCompleted', { count: results.length }))
    }
  } catch (error) {
    console.error('Failed to probe upstream billing in batch:', error)
    appStore.showError(extractApiErrorMessage(error, t('admin.accounts.upstreamBilling.probeFailed')))
  } finally {
    accountIDs.forEach(id => probingUpstreamBilling.delete(id))
  }
}
const updateSchedulableInList = (accountIds: number[], schedulable: boolean) => {
  if (accountIds.length === 0) return
  const idSet = new Set(accountIds)
  accounts.value = accounts.value.map((account) => (idSet.has(account.id) ? { ...account, schedulable, ...(schedulable ? { schedule_resume_at: null } : {}) } : account))
}
const normalizeBulkSchedulableResult = (
  result: {
    success?: number
    failed?: number
    success_ids?: number[]
    failed_ids?: number[]
    results?: Array<{ account_id: number; success: boolean }>
  },
  accountIds: number[]
) => {
  const responseSuccessIds = Array.isArray(result.success_ids) ? result.success_ids : []
  const responseFailedIds = Array.isArray(result.failed_ids) ? result.failed_ids : []
  if (responseSuccessIds.length > 0 || responseFailedIds.length > 0) {
    return {
      successIds: responseSuccessIds,
      failedIds: responseFailedIds,
      successCount: typeof result.success === 'number' ? result.success : responseSuccessIds.length,
      failedCount: typeof result.failed === 'number' ? result.failed : responseFailedIds.length,
      hasIds: true,
      hasCounts: true
    }
  }

  const results = Array.isArray(result.results) ? result.results : []
  if (results.length > 0) {
    const successIds = results.filter(item => item.success).map(item => item.account_id)
    const failedIds = results.filter(item => !item.success).map(item => item.account_id)
    return {
      successIds,
      failedIds,
      successCount: typeof result.success === 'number' ? result.success : successIds.length,
      failedCount: typeof result.failed === 'number' ? result.failed : failedIds.length,
      hasIds: true,
      hasCounts: true
    }
  }

  const hasExplicitCounts = typeof result.success === 'number' || typeof result.failed === 'number'
  const successCount = typeof result.success === 'number' ? result.success : 0
  const failedCount = typeof result.failed === 'number' ? result.failed : 0
  if (hasExplicitCounts && failedCount === 0 && successCount === accountIds.length && accountIds.length > 0) {
    return {
      successIds: accountIds,
      failedIds: [],
      successCount,
      failedCount,
      hasIds: true,
      hasCounts: true
    }
  }

  return {
    successIds: [],
    failedIds: [],
    successCount,
    failedCount,
    hasIds: false,
    hasCounts: hasExplicitCounts
  }
}
const handleBulkToggleSchedulable = async (schedulable: boolean) => {
  if (bulkActionsUnavailable.value) return
  const accountIds = [...selIds.value]
  if (accountIds.some(isScheduleOperationPending)) {
    appStore.showError(t('admin.accounts.scheduleTimer.busyAccounts'))
    return
  }
  accountIds.forEach(id => pendingScheduleSwitches.add(id))
  try {
    const result = await adminAPI.accounts.bulkUpdate(accountIds, { schedulable })
    const { successIds, failedIds, successCount, failedCount, hasIds, hasCounts } = normalizeBulkSchedulableResult(result, accountIds)
    if (!hasIds && !hasCounts) {
      appStore.showError(t('admin.accounts.bulkSchedulableResultUnknown'))
      setSelectedIds(accountIds)
      load().catch((error) => {
        console.error('Failed to refresh accounts:', error)
      })
      return
    }
    if (successIds.length > 0) {
      updateSchedulableInList(successIds, schedulable)
      markScheduleSaved(successIds, { schedulable, ...(schedulable ? { schedule_resume_at: null } : {}) })
      enterAutoRefreshSilentWindow()
    }
    if (successCount > 0 && failedCount === 0) {
      const message = schedulable
        ? t('admin.accounts.bulkSchedulableEnabled', { count: successCount })
        : t('admin.accounts.bulkSchedulableDisabled', { count: successCount })
      appStore.showSuccess(message)
    }
    if (failedCount > 0) {
      const message = hasCounts || hasIds
        ? t('admin.accounts.bulkSchedulablePartial', { success: successCount, failed: failedCount })
        : t('admin.accounts.bulkSchedulableResultUnknown')
      appStore.showError(message)
      setSelectedIds(failedIds.length > 0 ? failedIds : accountIds)
    } else {
      if (hasIds) clearSelection()
      else setSelectedIds(accountIds)
    }
  } catch (error) {
    console.error('Failed to bulk toggle schedulable:', error)
    appStore.showError(t('admin.accounts.scheduleTimer.switchUnknown'))
  } finally {
    accountIds.forEach(id => pendingScheduleSwitches.delete(id))
  }
}
const buildBulkEditFilterSnapshot = () => {
  const rawParams = toRaw(params) as Record<string, unknown>
  const sortOrder: AccountSortOrder = rawParams.sort_order === 'desc' ? 'desc' : 'asc'
  return {
    platform: typeof rawParams.platform === 'string' ? rawParams.platform : '',
    type: typeof rawParams.type === 'string' ? rawParams.type : '',
    status: typeof rawParams.status === 'string' ? rawParams.status : '',
    group: typeof rawParams.group === 'string' ? rawParams.group : '',
    search: typeof rawParams.search === 'string' ? rawParams.search : '',
    privacy_mode: typeof rawParams.privacy_mode === 'string' ? rawParams.privacy_mode : '',
    sort_by: isMetricSort(sortState.sort_by) ? 'id' : typeof rawParams.sort_by === 'string' ? rawParams.sort_by : '',
    sort_order: isMetricSort(sortState.sort_by) ? 'asc' : sortOrder
  }
}

const handleSelectAllResults = async () => {
  if (bulkActionsUnavailable.value) return
  if (selectingAllResults.value || pagination.total === 0) return

  const requestVersion = ++selectionRequestVersion.value
  const filters = buildBulkEditFilterSnapshot()
  selectingAllResults.value = true
  try {
    const ids = await fetchAllAccountIds(
      (page, pageSize, requestFilters) => adminAPI.accounts.list(page, pageSize, requestFilters),
      filters
    )
    if (requestVersion !== selectionRequestVersion.value) return

    setSelectedIds(ids)
    selectedAllResultIDs.value = new Set(ids)
  } catch (error) {
    if (requestVersion !== selectionRequestVersion.value) return
    console.error('Failed to select all account results:', error)
    appStore.showError(t('admin.accounts.bulkActions.selectAllFailed'))
  } finally {
    if (requestVersion === selectionRequestVersion.value) {
      selectingAllResults.value = false
    }
  }
}

const collectSelectionMetadata = (rows: Account[]) => {
  const selectedPlatforms = Array.from(new Set(rows.map(account => account.platform)))
  const selectedTypes = Array.from(new Set(rows.map(account => account.type)))
  return { selectedPlatforms, selectedTypes }
}

const openBulkEditSelected = () => {
  if (bulkActionsUnavailable.value) return
  bulkEditTarget.value = {
    mode: 'selected',
    accountIds: [...selIds.value],
    selectedPlatforms: [...selPlatforms.value],
    selectedTypes: [...selTypes.value]
  }
  showBulkEdit.value = true
}

const openBulkEditFiltered = async () => {
  if (bulkActionsUnavailable.value) return
  const selectionVersion = selectionRequestVersion.value
  const filters = buildBulkEditFilterSnapshot()
  const preview = await adminAPI.accounts.list(1, 100, filters)
  if (bulkActionsUnavailable.value || selectionVersion !== selectionRequestVersion.value) return
  const { selectedPlatforms, selectedTypes } = collectSelectionMetadata(preview.items)
  bulkEditTarget.value = {
    mode: 'filtered',
    filters,
    previewCount: preview.total,
    selectedPlatforms,
    selectedTypes
  }
  showBulkEdit.value = true
}

const handleBulkUpdated = (result?:VideoPriceSaveResult) => {
  keepVideoPriceWarnings(result)
  showBulkEdit.value = false
  bulkEditTarget.value = null
  clearSelection()
  reload()
}
const handleDataImported = () => { showImportData.value = false; reload() }
const ACCOUNT_UNGROUPED_GROUP_QUERY_VALUE = 'ungrouped'
const ACCOUNT_PRIVACY_MODE_UNSET_QUERY_VALUE = '__unset__'
const buildAccountQueryFilters = () => ({
  account_id: locatedAccountID.value,
  platform: params.platform || '',
  type: params.type || '',
  status: params.status || '',
  group: params.group || '',
  privacy_mode: params.privacy_mode || '',
  search: params.search || '',
  sort_by: sortState.sort_by,
  sort_order: sortState.sort_order
})
const accountMatchesCurrentFilters = (account: Account) => {
  const filters = buildAccountQueryFilters()
  if (filters.account_id && account.id !== filters.account_id) return false
  if (filters.platform && account.platform !== filters.platform) return false
  if (filters.type && account.type !== filters.type) return false
  if (filters.status) {
    const now = Date.now()
    const rateLimitResetAt = account.rate_limit_reset_at ? new Date(account.rate_limit_reset_at).getTime() : Number.NaN
    const isRateLimited = Number.isFinite(rateLimitResetAt) && rateLimitResetAt > now
    const tempUnschedUntil = account.temp_unschedulable_until ? new Date(account.temp_unschedulable_until).getTime() : Number.NaN
    const isTempUnschedulable = Number.isFinite(tempUnschedUntil) && tempUnschedUntil > now

    if (filters.status === 'active') {
      if (account.status !== 'active' || isRateLimited || isTempUnschedulable || !account.schedulable) return false
    } else if (filters.status === 'rate_limited') {
      if (account.status !== 'active' || !isRateLimited || isTempUnschedulable) return false
    } else if (filters.status === 'temp_unschedulable') {
      if (account.status !== 'active' || !isTempUnschedulable) return false
    } else if (filters.status === 'unschedulable') {
      if (account.status !== 'active' || account.schedulable || isRateLimited || isTempUnschedulable) return false
    } else if (account.status !== filters.status) {
      return false
    }
  }
  if (filters.group) {
    const groupIds = account.group_ids ?? account.groups?.map((group) => group.id) ?? []
    if (filters.group === ACCOUNT_UNGROUPED_GROUP_QUERY_VALUE) {
      if (groupIds.length > 0) return false
    } else if (!groupIds.includes(Number(filters.group))) {
      return false
    }
  }
  const privacyMode = typeof account.extra?.privacy_mode === 'string' ? account.extra.privacy_mode : ''
  if (filters.privacy_mode) {
    if (filters.privacy_mode === ACCOUNT_PRIVACY_MODE_UNSET_QUERY_VALUE) {
      if (privacyMode.trim() !== '') return false
    } else if (privacyMode !== filters.privacy_mode) {
      return false
    }
  }
  const search = String(filters.search || '').trim().toLowerCase()
  if (search && !account.name.toLowerCase().includes(search)) return false
  return true
}
const mergeRuntimeFields = (oldAccount: Account, updatedAccount: Account): Account => ({
  ...updatedAccount,
  current_concurrency: updatedAccount.current_concurrency ?? oldAccount.current_concurrency,
  current_window_cost: updatedAccount.current_window_cost ?? oldAccount.current_window_cost,
  active_sessions: updatedAccount.active_sessions ?? oldAccount.active_sessions,
  scheduled_test_enabled: updatedAccount.scheduled_test_enabled ?? oldAccount.scheduled_test_enabled,
  saved_whitelist_testable_count: updatedAccount.saved_whitelist_testable_count ?? oldAccount.saved_whitelist_testable_count
})

const syncPaginationAfterLocalRemoval = () => {
  const nextTotal = Math.max(0, pagination.total - 1)
  pagination.total = nextTotal
  pagination.pages = nextTotal > 0 ? Math.ceil(nextTotal / pagination.page_size) : 0

  const maxPage = Math.max(1, pagination.pages || 1)

  if (pagination.page > maxPage) {
    pagination.page = maxPage
  }
  // 行被本地移除后不立刻全量补页，改为提示用户手动同步。
  hasPendingListSync.value = nextTotal > 0
}

const patchAccountInList = (updatedAccount: Account, revision = scheduleRevision, billing?: BillingEditAction, authoritativeBilling = false) => {
  if (!accountTargetAllowed(updatedAccount.id)) return
  const index = accounts.value.findIndex(account => account.id === updatedAccount.id)
  if (index === -1) return
  const mergedProjection = authoritativeBilling ? { row: updatedAccount, changed: false, discarded: false } : mergeBillingEdit(accounts.value[index], updatedAccount, billing)
  if (mergedProjection.changed || mergedProjection.discarded) invalidateBillingETags()
  const mergedAccount = mergeRuntimeFields(accounts.value[index], preserveSavedSchedule(mergedProjection.row, revision))
  avoidance.invalidate(accounts.value[index], mergedAccount)
  if (!accountMatchesCurrentFilters(mergedAccount)) {
    accounts.value = accounts.value.filter(account => account.id !== mergedAccount.id)
    syncPaginationAfterLocalRemoval()
    removeSelectedAccounts([mergedAccount.id])
    if (menu.acc?.id === mergedAccount.id) {
      menu.show = false
      menu.acc = null
    }
    return
  }
  const nextAccounts = [...accounts.value]
  nextAccounts[index] = mergedAccount
  accounts.value = nextAccounts
  syncAccountRefs(mergedAccount)
}
const patchUpstreamBillingSnapshot = (result: UpstreamBillingProbeResult, captures: Map<number, BillingProjectionCapture>) => {
  const account = accounts.value.find(item => item.id === result.account_id)
  if (!account || (!result.snapshot && result.upstream_newapi_group !== '')) return false
  const snapshot = result.snapshot
  const merged = mergeBillingProjection(account, {
    ...account,
    extra: billingResponseExtra(account.extra, snapshot, result.upstream_newapi_group)
  }, captures.get(account.id))
  if (merged.changed || merged.discarded) invalidateBillingETags()
  if (merged.discarded) return false
  upstreamBillingNow.value = Date.now()
  patchAccountInList({
    ...merged.row,
    ...(!hasNewAPIGroup(merged.row.extra) && typeof snapshot?.synced_rate_multiplier === 'number'
      ? { rate_multiplier: snapshot.synced_rate_multiplier }
      : {})
  }, scheduleRevision, undefined, true)
  return true
}
const refreshAccountsAfterUpstreamBillingProbe = async () => {
  await refreshUpstreamBillingSortedList(true)
}
const handleProbeUpstreamBilling = async (account: Account) => {
  if (!accountTargetAllowed(account.id) || probingUpstreamBilling.has(account.id)) return
  probingUpstreamBilling.add(account.id)
  const captures = captureBillingRows(accounts.value)
  try {
    const result = await adminAPI.accounts.probeUpstreamBilling(account.id)
    if (patchUpstreamBillingSnapshot(result, captures) && result.snapshot) await refreshAccountsAfterUpstreamBillingProbe()
    if (result.error) appStore.showError(result.error)
  } catch (error) {
    console.error('Failed to probe upstream billing:', error)
    appStore.showError(extractApiErrorMessage(error, t('admin.accounts.upstreamBilling.probeFailed')))
  } finally {
    probingUpstreamBilling.delete(account.id)
  }
}
const handleAccountUpdated = (updatedAccount?: Account, billing?: BillingEditAction) => {
  if (!updatedAccount) return
  keepVideoPriceWarnings(updatedAccount)
  const current = accounts.value.find(row => row.id === updatedAccount.id)
  if (!current) return
  // Priority, quota and ordinary edit callbacks do not own scheduling. Keep
  // the current switch/deadline instead of accepting their stale snapshot.
  patchAccountInList({ ...updatedAccount, schedulable: current.schedulable, schedule_resume_at: current.schedule_resume_at }, scheduleRevision, billing)
  enterAutoRefreshSilentWindow()
}
const handleAccountError = ({ id, message }: { id: number; message: string }) => {
  const account = accounts.value.find(item => item.id === id)
  if (!account || !accountTargetAllowed(id)) return
  markScheduleSaved([id], { schedulable: false })
  patchAccountInList({ ...account, status: 'error', schedulable: false, error_message: message })
  enterAutoRefreshSilentWindow()
}
const syncUpstreamGroup = async (account: AccountListItem) => {
  if (!accountTargetAllowed(account.id) || hasNewAPIGroup(account.extra) || syncingUpstreamGroup.has(account.id)) return
  syncingUpstreamGroup.add(account.id)
  const revision = scheduleRevision
  try {
    const fields = await adminAPI.accounts.previewUpstreamGroup({ account_id: account.id })
    if (!fields.name && !fields.notes) {
      appStore.showInfo(t('admin.accounts.upstreamBilling.groupUnavailable'))
      return
    }
    if (fields.name === account.name) delete fields.name
    if (fields.notes === account.notes) delete fields.notes
    if (fields.name || fields.notes) {
      if (!accountTargetAllowed(account.id)) return
      patchAccountInList(await adminAPI.accounts.update(account.id, fields), revision)
      enterAutoRefreshSilentWindow()
    }
    appStore.showSuccess(t('admin.accounts.upstreamBilling.groupSynced'))
  } catch (error) {
    appStore.showError(extractApiErrorMessage(error, t('admin.accounts.upstreamBilling.groupFailed')))
  } finally {
    syncingUpstreamGroup.delete(account.id)
  }
}
const formatExportTimestamp = () => {
  const now = new Date()
  const pad2 = (value: number) => String(value).padStart(2, '0')
  return `${now.getFullYear()}${pad2(now.getMonth() + 1)}${pad2(now.getDate())}${pad2(now.getHours())}${pad2(now.getMinutes())}${pad2(now.getSeconds())}`
}
const openExportDataDialog = () => {
  if (listPreparationPending.value) return
  includeProxyOnExport.value = true
  showExportDataDialog.value = true
}
const handleExportData = async () => {
  if (listPreparationPending.value || exportingData.value) return
  exportingData.value = true
  const request = selIds.value.length > 0
    ? { ids: [...selIds.value], includeProxies: includeProxyOnExport.value }
    : { includeProxies: includeProxyOnExport.value, filters: buildAccountQueryFilters() }
  try {
    const dataPayload = await accountExportStepUp.run(() => adminAPI.accounts.exportData(request))
    const timestamp = formatExportTimestamp()
    const filename = `sub2api-account-${timestamp}.json`
    const blob = new Blob([JSON.stringify(dataPayload, null, 2)], { type: 'application/json' })
    const url = URL.createObjectURL(blob)
    const link = document.createElement('a')
    link.href = url
    link.download = filename
    link.click()
    URL.revokeObjectURL(url)
    // spark 影子账号被后端排除出备份(其凭据透传母账号、调度配置不可经凭据型导入重建);
    // 跳过非零时明确提示用户,避免「下载成功但少了账号」的静默丢失。
    if (dataPayload.skipped_shadows && dataPayload.skipped_shadows > 0) {
      appStore.showWarning(t('admin.accounts.dataExportedSkippedShadows', { count: dataPayload.skipped_shadows }))
    } else {
      appStore.showSuccess(t('admin.accounts.dataExported'))
    }
  } catch (error: any) {
    if (isStepUpCancelled(error)) {
      // 用户主动取消 step-up 验证，静默返回，不弹错误提示。
    } else if (isStepUpBlocked(error)) {
      appStore.showError(
        stepUpBlockReason(error) === 'STEP_UP_ADMIN_API_KEY_FORBIDDEN'
          ? t('stepUp.adminApiKeyForbidden')
          : t('stepUp.notEnabled')
      )
    } else {
      appStore.showError(error?.message || t('admin.accounts.dataExportFailed'))
    }
  } finally {
    exportingData.value = false
    showExportDataDialog.value = false
  }
}
const accountExportStepUp = useStepUp()
const closeTestModal = () => { showTest.value = false }
const closeStatsModal = () => { showStats.value = false; statsAcc.value = null }
const closeReAuthModal = () => { showReAuth.value = false; reAuthAcc.value = null }
const handleTest = async (a: AccountListItem) => {
  const account = await loadAccountDetails(a)
  if (!account) return
  testingAcc.value = account
  showTest.value = true
}
const handleViewStats = async (a: AccountListItem) => {
  const account = await loadAccountDetails(a)
  if (!account) return
  statsAcc.value = account
  showStats.value = true
}
function handleScheduleChanged(accountId: number, enabled: boolean) {
  const current = accounts.value.find(row => row.id === accountId)
  if (!current || current.scheduled_test_enabled === enabled) return
  scheduledTestRevisionByID.set(accountId, { revision: ++scheduleRevision, enabled })
  autoRefreshETag.value = null
  accounts.value = accounts.value.map(row => row.id === accountId ? { ...row, scheduled_test_enabled: enabled } : row)
  if (scheduleAcc.value?.id === accountId) scheduleAcc.value = { ...scheduleAcc.value, scheduled_test_enabled: enabled }
}
const handleSchedule = async (a: Account) => {
  if (!accountTargetAllowed(a.id)) return
  scheduleAcc.value = a
  scheduleModelOptions.value = []
  showSchedulePanel.value = true
  try {
    const models = await adminAPI.accounts.getAvailableModels(a.id)
    if (scheduleAcc.value?.id !== a.id || !showSchedulePanel.value) return
    scheduleModelOptions.value = models.map((m: ClaudeModel) => ({ value: m.id, label: m.display_name || m.id }))
  } catch {
    if (scheduleAcc.value?.id === a.id) scheduleModelOptions.value = []
  }
}
const closeSchedulePanel = () => { showSchedulePanel.value = false }
const handleReAuth = (a: Account) => { if (accountTargetAllowed(a.id)) { reAuthAcc.value = a; showReAuth.value = true } }
const duplicatingAccountIDs = new Set<number>()
const handleDuplicateAccount = async (a: Account) => {
  if (!accountTargetAllowed(a.id) || duplicatingAccountIDs.has(a.id)) return
  duplicatingAccountIDs.add(a.id)
  try {
    const duplicate = await adminAPI.accounts.duplicate(a.id)
    keepVideoPriceWarnings(duplicate)
    appStore.showSuccess(t('admin.accounts.duplicateSuccess', { name: duplicate.name }))
    reload()
  } catch (error: any) {
    console.error('Failed to duplicate account:', error)
    appStore.showError(error?.message || t('admin.accounts.duplicateFailed'))
  } finally {
    duplicatingAccountIDs.delete(a.id)
  }
}
const lastManualRefreshAt = new Map<number, number>()
const MANUAL_REFRESH_WARN_INTERVAL_MS = 60_000

const handleRefresh = async (a: Account) => {
  if (!accountTargetAllowed(a.id)) return
  const revision = scheduleRevision
  // 只提醒不阻拦：短时间内反复手动刷新可能与后台自动刷新竞争同一份轮换令牌
  const lastAt = lastManualRefreshAt.get(a.id) ?? 0
  if (Date.now() - lastAt < MANUAL_REFRESH_WARN_INTERVAL_MS) {
    appStore.showWarning(t('admin.accounts.refreshTokenFrequentWarning'))
  }
  lastManualRefreshAt.set(a.id, Date.now())
  try {
    const result = await adminAPI.accounts.refreshCredentials(a.id)
    patchAccountInList(result.account, revision)
    enterAutoRefreshSilentWindow()
    if (result.warning) appStore.showWarning(result.message)
  } catch (error) {
    console.error('Failed to refresh credentials:', error)
  }
}
const handleRecoverState = async (a: Account) => {
  if (!accountTargetAllowed(a.id)) return
  const revision = scheduleRevision
  try {
    const updated = await adminAPI.accounts.recoverState(a.id)
    patchAccountInList(updated, revision)
    enterAutoRefreshSilentWindow()
    appStore.showSuccess(t('admin.accounts.recoverStateSuccess'))
  } catch (error: any) {
    console.error('Failed to recover account state:', error)
    appStore.showError(error?.message || t('admin.accounts.recoverStateFailed'))
  }
}
const handleResetQuota = async (a: Account) => {
  if (!accountTargetAllowed(a.id)) return
  const revision = scheduleRevision
  try {
    const updated = await adminAPI.accounts.resetAccountQuota(a.id)
    patchAccountInList(updated, revision)
    enterAutoRefreshSilentWindow()
    appStore.showSuccess(t('common.success'))
  } catch (error) {
    console.error('Failed to reset quota:', error)
  }
}

const privacyResultMessageKey = (account: Account): { type: 'success' | 'error'; key: string } => {
  const mode = typeof account.extra?.privacy_mode === 'string' ? account.extra.privacy_mode : ''
  if (account.platform === 'openai') {
    switch (mode) {
      case 'training_off':
        return { type: 'success', key: 'admin.accounts.privacyTrainingOff' }
      case 'training_set_cf_blocked':
        return { type: 'error', key: 'admin.accounts.privacyCfBlocked' }
      default:
        return { type: 'error', key: 'admin.accounts.privacyFailed' }
    }
  }
  if (account.platform === 'antigravity') {
    if (mode === 'privacy_set') {
      return { type: 'success', key: 'admin.accounts.privacyAntigravitySet' }
    }
    return { type: 'error', key: 'admin.accounts.privacyAntigravityFailed' }
  }
  return { type: 'error', key: 'admin.accounts.privacyFailed' }
}

const handleSetPrivacy = async (a: Account) => {
  if (!accountTargetAllowed(a.id)) return
  const revision = scheduleRevision
  try {
    const updated = await adminAPI.accounts.setPrivacy(a.id)
    patchAccountInList(updated, revision)
    enterAutoRefreshSilentWindow()
    const result = privacyResultMessageKey(updated)
    if (result.type === 'success') {
      appStore.showSuccess(t(result.key))
    } else {
      appStore.showError(t(result.key))
    }
  } catch (error: any) {
    console.error('Failed to set privacy:', error)
    appStore.showError(error?.response?.data?.message || t('admin.accounts.privacyFailed'))
  }
}
const onRevertFallback = async (a: Account) => {
  if (!accountTargetAllowed(a.id)) return
  try {
    await adminAPI.accounts.revertProxyFallback(a.id)
    appStore.showSuccess(t('admin.accounts.revertProxySuccess'))
    reload()
  } catch (error: any) {
    console.error('Failed to revert proxy fallback:', error)
    appStore.showError(error?.response?.data?.message || t('admin.accounts.revertProxyFailed'))
  }
}
const handleCreateSparkShadow = (a: Account) => {
  if (!accountTargetAllowed(a.id)) return
  creatingShadowAcc.value = a
  showCreateShadowDialog.value = true
}
const confirmCreateSparkShadow = async () => {
  const a = creatingShadowAcc.value
  if (!a || !accountTargetAllowed(a.id)) return
  try {
    await adminAPI.accounts.createSparkShadow(a.id, { name: `${a.name} (Spark)` })
    showCreateShadowDialog.value = false
    creatingShadowAcc.value = null
    appStore.showSuccess(t('admin.accounts.createSparkShadowSuccess'))
    reload()
  } catch (error: any) {
    console.error('Failed to create spark shadow:', error)
    appStore.showError(error?.response?.data?.message || t('admin.accounts.createSparkShadowFailed'))
  }
}
const handleDelete = (a: Account) => { if(accountTargetAllowed(a.id)) { deletingAcc.value = a; showDeleteDialog.value = true } }
const confirmDelete = async () => { if(!deletingAcc.value || !accountTargetAllowed(deletingAcc.value.id)) return; try { await adminAPI.accounts.delete(deletingAcc.value.id); showDeleteDialog.value = false; deletingAcc.value = null; reload() } catch (error) { console.error('Failed to delete account:', error) } }
const handleStartScheduleTimer = async (account: Account, hours: number) => {
  if (!accountTargetAllowed(account.id) || isScheduleOperationPending(account.id)) return
  pendingScheduleTimers.add(account.id)
  try {
    const result = await adminAPI.accounts.startScheduleTimer(account.id, hours)
    const current = accounts.value.find(row => row.id === result.id)
    if (current) patchAccountInList({ ...current, ...result })
    markScheduleSaved([result.id], { schedulable: result.schedulable, schedule_resume_at: result.schedule_resume_at ?? null })
    enterAutoRefreshSilentWindow()
    appStore.showSuccess(t('admin.accounts.scheduleTimer.saved', {
      time: result.schedule_resume_at ? formatDateTime(result.schedule_resume_at) : ''
    }))
  } catch (error: unknown) {
    const failure = error as { status?: number; reason?: string; message?: string } | null
    const knownFailure = (failure?.status != null && failure.status >= 400 && failure.status < 500) ||
      failure?.reason === 'ACCOUNT_SCHEDULE_TIMER_NOT_SAVED'
    appStore.showError(knownFailure
      ? failure?.message || t('admin.accounts.scheduleTimer.failed')
      : t('admin.accounts.scheduleTimer.unknown'))
    await load()
  } finally {
    pendingScheduleTimers.delete(account.id)
  }
}
const handleToggleSchedulable = async (a: Account) => {
  if (!accountTargetAllowed(a.id) || isScheduleOperationPending(a.id)) return
  const nextSchedulable = !a.schedulable
  pendingScheduleSwitches.add(a.id)
  try {
    const updated = await adminAPI.accounts.setSchedulable(a.id, nextSchedulable)
    if (updated) {
      accounts.value = accounts.value.map(row => row.id === a.id ? {
        ...row, schedulable: updated.schedulable, schedule_resume_at: updated.schedule_resume_at ?? null
      } : row)
      markScheduleSaved([a.id], { schedulable: updated.schedulable, schedule_resume_at: updated.schedule_resume_at ?? null })
    }
    enterAutoRefreshSilentWindow()
  } catch (error) {
    console.error('Failed to toggle schedulable:', error)
    appStore.showError(t('admin.accounts.scheduleTimer.switchUnknown'))
  } finally {
    pendingScheduleSwitches.delete(a.id)
  }
}
const handleShowTempUnsched = (a: Account) => { tempUnschedAcc.value = a; showTempUnsched.value = true }
const handleTempUnschedReset = async (updated: Account) => {
  showTempUnsched.value = false
  tempUnschedAcc.value = null
  patchAccountInList(updated)
  enterAutoRefreshSilentWindow()
}
const formatExpiresAt = (value: number | null) => {
  if (!value) return '-'
  return formatDateTime(
    new Date(value * 1000),
    {
      year: 'numeric',
      month: '2-digit',
      day: '2-digit',
      hour: '2-digit',
      minute: '2-digit',
      hour12: false
    },
    'sv-SE'
  )
}
const isExpired = (value: number | null) => {
  if (!value) return false
  return value * 1000 <= Date.now()
}
// 所绑定代理的有效期(逻辑同 /admin/proxies,见 utils/proxyExpiry)
const proxyExpiryBadge = (p: AccountProxy): string => proxyExpiryBadgeClass(p.expires_at, p.status)
const proxyExpiryText = (p: AccountProxy): string => {
  const { key, params } = proxyExpiryLabelKey(p.expires_at, p.status)
  return params ? t(key, params) : t(key)
}

// 表格滚动时关闭行操作菜单，并让顶部工具菜单继续贴紧触发按钮。
const handleScroll = (event: Event) => {
  if (event.target instanceof Element && event.target.closest('.action-menu-content')) return
  menu.show = false
  if (showAccountToolsDropdown.value) updateAccountToolsDropdownPosition()
}

const handleViewportResize = () => {
  if (showAccountToolsDropdown.value) updateAccountToolsDropdownPosition()
}

// 点击外部关闭顶部下拉菜单
const handleClickOutside = (event: MouseEvent) => {
  const target = event.target as HTMLElement
  if (accountToolsDropdownRef.value && !accountToolsDropdownRef.value.contains(target)) {
    showAccountToolsDropdown.value = false
  }
  if (autoRefreshDropdownRef.value && !autoRefreshDropdownRef.value.contains(target)) {
    showAutoRefreshDropdown.value = false
  }
}

const clearLocatedAccount = () => {
  if (!accountRouter) return
  const query = { ...accountRoute.query }
  delete query.account_id
  void accountRouter.replace({ query })
}
watch(() => [accountRoute?.query.account_id, accountRoute?.query.group_id], async ([value, group], previous) => {
  const next = parseLocatedAccount(value)
  const groupID = parseLocatedAccount(group)
  if (next === locatedAccountID.value && group === previous?.[1]) return
  ++locationRevision
  locatedAccountID.value = next
  hasPendingListSync.value = false
  resetAutoRefreshCache()
  closeAccountToolsDropdown(); showAutoRefreshDropdown.value = false; showExportDataDialog.value = false
  clearSelection()
  accounts.value = []
  lastListKey.value = ''; metricFailure.value = null
  pagination.total = 0; pagination.pages = 0
  showBulkEdit.value = false; bulkEditTarget.value = null
  menu.show = false; menu.acc = null
  closeEditModal(); edAcc.value = null
  showReAuth.value = false; reAuthAcc.value = null
  showDeleteDialog.value = false; deletingAcc.value = null
  showCreateShadowDialog.value = false; creatingShadowAcc.value = null
  showTempUnsched.value = false; tempUnschedAcc.value = null
  closeTestModal(); closeStatsModal(); closeSchedulePanel()
  params.account_id = next
  if (next) Object.assign(params, { platform:'', type:'', status:'', group: groupID ? String(groupID) : '', search:'', privacy_mode:'' })
  else Object.assign(params, { platform: groupID ? '' : initialFilters.platform, status: groupID ? '' : initialFilters.status, group: groupID ? String(groupID) : defaultGroup.value, type:'', search:'', privacy_mode:'' })
  if (!initialListPending.value) void reload()
})

onMounted(async () => {
  if (typeof window !== 'undefined') {
    desktopViewportMediaQuery = window.matchMedia(desktopViewportQuery)
    isDesktopViewport.value = desktopViewportMediaQuery.matches
    desktopViewportListener = (event: MediaQueryListEvent) => {
      isDesktopViewport.value = event.matches
    }
    if (typeof desktopViewportMediaQuery.addEventListener === 'function') {
      desktopViewportMediaQuery.addEventListener('change', desktopViewportListener)
    } else {
      desktopViewportMediaQuery.addListener(desktopViewportListener)
    }
  }

  loadUpstreamBillingProbeGlobalState()
  void loadProxies()
  void loadGroups()
  window.addEventListener('scroll', handleScroll, true)
  window.addEventListener('resize', handleViewportResize)
  document.addEventListener('click', handleClickOutside)

  if (autoRefreshEnabled.value) {
    autoRefreshCountdown.value = autoRefreshIntervalSeconds.value
    resumeAutoRefresh()
  } else {
    pauseAutoRefresh()
  }
  if (disposed) return
  initialListPending.value = false
  void load().catch(() => {})

})

onUnmounted(() => {
  disposed = true
  windowStatsSeq++
  upstreamBillingRateAbortController?.abort()
  if (usageBatchFlushTimer !== null) {
    clearTimeout(usageBatchFlushTimer)
    usageBatchFlushTimer = null
  }
  pendingUsageBatchIds.clear()
  pendingForcedUsageBatchIds.clear()
  window.removeEventListener('scroll', handleScroll, true)
  window.removeEventListener('resize', handleViewportResize)
  document.removeEventListener('click', handleClickOutside)
  if (desktopViewportMediaQuery && desktopViewportListener) {
    if (typeof desktopViewportMediaQuery.removeEventListener === 'function') {
      desktopViewportMediaQuery.removeEventListener('change', desktopViewportListener)
    } else {
      desktopViewportMediaQuery.removeListener(desktopViewportListener)
    }
  }
  desktopViewportListener = null
  desktopViewportMediaQuery = null
})
</script>

<style scoped>
.account-page-layout {
  @apply gap-2;
}
.account-page-layout :deep(.accounts-table thead th) {
  @apply py-2 normal-case tracking-normal;
}
@media (pointer: fine), (pointer: none) {
  .account-page-layout :deep(.accounts-table th:not(:hover):not(:focus-within):not(.col-layout-dragging) .col-reorder),
  .account-page-layout :deep(.accounts-table th:not(:hover):not(:focus-within) .col-resizer:not(.is-resizing)::after) {
    opacity: 0;
  }
}
.account-tools-menu-item {
  @apply flex w-full items-center gap-3 rounded-md px-3 py-2 text-sm text-gray-700 transition-colors hover:bg-gray-100 dark:text-gray-200 dark:hover:bg-dark-700;
}

.account-tools-menu-icon {
  @apply inline-flex h-8 w-8 flex-shrink-0 items-center justify-center rounded-md;
}
</style>
