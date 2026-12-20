<template>
  <AppLayout>
    <div v-if="!authStore.isSimpleMode" class="mb-4 flex gap-2 border-b border-gray-200 dark:border-dark-700" role="tablist">
      <button type="button" role="tab" :aria-selected="activeTab==='tasks'" :class="activeTab==='tasks'?'border-primary-500 text-primary-600':'border-transparent text-gray-500'" class="border-b-2 px-4 py-3 text-sm font-medium" @click="switchTab('tasks')">{{ t('videoSpecs.adminTasks') }}</button>
      <button type="button" role="tab" data-testid="video-models-tab" :aria-selected="activeTab==='models'" :class="activeTab==='models'?'border-primary-500 text-primary-600':'border-transparent text-gray-500'" class="border-b-2 px-4 py-3 text-sm font-medium" @click="switchTab('models')">{{ t('videoSpecs.title') }}</button>
    </div>
    <VideoModelSpecsTable v-if="activeTab==='models' && !authStore.isSimpleMode" ref="specTable" admin />
    <TablePageLayout v-else>
      <template #filters>
        <div class="card min-w-0 space-y-4 p-4 sm:p-6">
          <div class="flex min-w-0 flex-wrap items-end gap-3" data-testid="video-time-filter">
            <div v-if="rangeMode === 'today' || rangeMode === 'dates'" class="video-task-date-picker min-w-0 w-full sm:w-auto">
              <span class="input-label">{{ t('admin.videoTasks.dateRange') }}</span>
              <DateRangePicker v-model:start-date="startDate" v-model:end-date="endDate" @change="applyDateRange" />
            </div>
            <button v-else type="button" class="btn btn-secondary" @click="resetDate">{{ t('dates.today') }}</button>
            <div v-if="rangeMode === 'exact'" class="flex min-w-0 flex-wrap gap-2">
              <label class="min-w-0 w-full sm:w-auto"><span class="input-label">{{ t('admin.videoTasks.startTime') }}</span><input v-model="startTime" type="datetime-local" class="input min-w-0 w-full" data-testid="video-start-time" /><span v-if="localTime(startTime)" class="text-xs text-gray-500">{{ localTime(startTime)?.toISOString() }}</span></label>
              <label class="min-w-0 w-full sm:w-auto"><span class="input-label">{{ t('admin.videoTasks.endTime') }}</span><input v-model="endTime" type="datetime-local" class="input min-w-0 w-full" data-testid="video-end-time" /><span v-if="localTime(endTime)" class="text-xs text-gray-500">{{ localTime(endTime)?.toISOString() }}</span></label>
            </div>
            <button type="button" class="btn btn-secondary" data-testid="video-exact-range" @click="rangeMode = 'exact'">{{ t('admin.videoTasks.exactRange') }}</button>
            <button type="button" class="btn btn-secondary" data-testid="video-all-time" @click="allTime">{{ t('admin.videoTasks.allTime') }}</button>
            <button type="button" class="btn btn-secondary" data-testid="video-active-all" @click="quickRange('active')">{{ t('admin.videoTasks.activeAll') }}</button>
            <button type="button" class="btn btn-secondary" data-testid="video-risk-all" @click="quickRange('risk')">{{ t('admin.videoTasks.riskAll') }}</button>
          </div>
          <p class="text-xs break-words text-gray-500" data-testid="video-applied-range">{{ t('admin.videoTasks.appliedRange', { range: appliedRange }) }} · {{ browserTimeZone }}</p>
          <form class="space-y-4" @submit.prevent="search">
          <div class="flex flex-wrap items-end gap-4">
            <label class="w-full sm:w-48">
              <span class="input-label">{{ t('admin.videoTasks.columns.status') }}</span>
              <Select v-model="status" :options="statuses" />
            </label>
            <label class="w-full sm:w-40">
              <span class="input-label">{{ t('admin.videoTasks.userId') }}</span>
              <input
                v-model.trim="userId" class="input" type="text" inputmode="numeric"
                :aria-invalid="filterError === 'invalidUserId' || undefined"
                :aria-describedby="filterError === 'invalidUserId' ? 'video-filter-error' : undefined"
              />
            </label>
            <label class="w-full sm:w-72">
              <span class="input-label">{{ t('admin.videoTasks.columns.task_id') }}</span>
              <input
                v-model.trim="taskId" class="input font-mono" type="text"
                :aria-invalid="filterError === 'invalidTaskId' || undefined"
                :aria-describedby="filterError === 'invalidTaskId' ? 'video-filter-error' : undefined"
              />
            </label>
            <label class="w-full sm:w-40"><span class="input-label">{{ t('admin.videoTasks.accountId') }}</span><input v-model.trim="accountId" class="input" type="text" inputmode="numeric" data-testid="video-filter-account" /></label>
            <label class="w-full sm:w-40"><span class="input-label">{{ t('admin.videoTasks.groupId') }}</span><input v-model.trim="groupId" class="input" type="text" inputmode="numeric" data-testid="video-filter-group" /></label>
            <label class="w-full sm:w-40"><span class="input-label">{{ t('admin.videoTasks.keyId') }}</span><input v-model.trim="keyId" class="input" type="text" inputmode="numeric" data-testid="video-filter-key" /></label>
            <label class="w-full sm:w-56"><span class="input-label">{{ t('admin.videoTasks.columns.model') }}</span><input v-model.trim="model" class="input" type="text" data-testid="video-filter-model" /></label>
            <label class="w-full sm:w-40"><span class="input-label">{{ t('admin.videoTasks.columns.billing_state') }}</span><Select v-model="billing" :options="billingOptions" /></label>
            <label class="w-full sm:w-48"><span class="input-label">{{ t('admin.videoTasks.columns.failure_reason') }}</span><Select v-model="reason" :options="reasonOptions" /></label>
            <label v-if="!authStore.isSimpleMode" class="w-full sm:w-52" :title="t('admin.videoTasks.net.filterHint')"><span class="input-label">{{ t('admin.videoTasks.net.filter') }}</span><Select v-model="netFilter" :options="netOptions" /></label>
            <label class="flex items-center gap-2 self-center text-sm">
              <input v-model="riskOnly" type="checkbox" class="rounded border-gray-300 text-primary-600 dark:border-dark-600" />
              {{ t(authStore.isSimpleMode ? 'admin.videoTasks.riskFilter' : 'admin.videoTasks.checkedRiskFilter') }}
            </label>
            <button class="btn btn-primary" type="submit">{{ t('common.search') }}</button>
            <button class="btn btn-secondary" type="button" :disabled="loading" @click="refresh()">{{ t('common.refresh') }}</button>
            <button class="btn btn-secondary" type="button" @click="resetFilters">{{ t('common.reset') }}</button>
            <button v-if="taskId" class="btn btn-secondary" type="button" @click="allTime">{{ t('admin.videoTasks.taskAllTime') }}</button>
            <div ref="columnDropdownRef" class="relative">
              <button type="button" class="btn btn-secondary" :aria-expanded="showColumnDropdown"
                :title="t('admin.videoTasks.columnSettings')" @click="showColumnDropdown = !showColumnDropdown">
                <Icon name="grid" size="md" class="mr-2" />
                {{ t('admin.videoTasks.columnSettings') }}
              </button>
              <div v-if="showColumnDropdown" class="absolute right-0 top-full z-50 mt-1 max-h-80 w-48 overflow-y-auto rounded-lg border border-gray-200 bg-white py-1 shadow-lg dark:border-dark-600 dark:bg-dark-800">
                <button v-for="col in toggleableColumns" :key="col.key" type="button"
                  :aria-pressed="!hiddenColumns.has(col.key)" @click="toggleColumn(col.key)"
                  class="flex w-full items-center justify-between px-4 py-2 text-left text-sm text-gray-700 hover:bg-gray-100 dark:text-gray-300 dark:hover:bg-dark-700">
                  <span>{{ col.label }}</span>
                  <Icon v-if="!hiddenColumns.has(col.key)" name="check" size="sm" class="text-primary-500" :stroke-width="2" />
                </button>
              </div>
            </div>
          </div>
          <p v-if="filterError" id="video-filter-error" class="text-sm text-red-600 dark:text-red-400" role="alert">
            {{ t(`admin.videoTasks.${filterError}`) }}
          </p>
          <p class="text-sm text-gray-500 dark:text-gray-400">{{ t('admin.videoTasks.riskExplanation') }}</p>
          <p v-if="checkNotice" class="break-words text-sm text-gray-700 dark:text-gray-300" role="status">{{ checkNotice }}</p>
          </form>
          <p v-if="snapshotAt && hasSnapshot" class="text-xs text-gray-500" data-testid="video-list-updated">{{ t('admin.videoTasks.updated', { time: formatDateTime(new Date(snapshotAt)) }) }}</p>
          <p v-if="stale" role="alert" class="text-sm text-amber-700 dark:text-amber-400" data-testid="video-list-stale">{{ t('admin.videoTasks.stale') }}</p>
        </div>
      </template>

      <template #table>
        <div v-if="failed" class="card py-8 text-center" role="alert">
          <p class="mb-3">{{ t('admin.videoTasks.loadFailed') }}</p>
          <button class="btn btn-secondary" type="button" data-test="retry-video-tasks" @click="refresh()">
            {{ t('common.tryAgain') }}
          </button>
        </div>
        <DataTable admin-layout-key="video-tasks" v-else :columns="columns" :data="sortedTasks" :loading="loading && !hasSnapshot" row-key="task_id" data-testid="video-task-data">
          <template #mobile-sort>
            <AdminSortHeader :label="t('admin.sort.pickMetric')" sort-key="" :active-key="localSort.key.value" :order="localSort.order.value" :options="columns" page-only @sort="localSort.select" />
          </template>
          <template v-for="column in columns" :key="column.key" #[`header-${column.key}`]>
            <AdminSortHeader :label="column.label" :sort-key="column.key" :active-key="localSort.key.value" :order="localSort.order.value" page-only @sort="localSort.select" />
          </template>
          <template #cell-task_id="{ value, row }">
            <span class="font-mono text-xs break-all md:break-normal">{{ value }}</span>
            <button v-if="row.has_upstream_diagnostic" type="button" class="btn btn-secondary mt-1 text-xs" data-testid="video-diagnostic-open" @click="openDiagnostic(row.task_id)">{{ t('admin.videoTasks.diagnostic.open') }}</button>
            <p v-else-if="row.status === 'failed'" class="mt-1 text-xs text-gray-500" data-testid="video-diagnostic-missing">{{ t('admin.videoTasks.diagnostic.missing') }}</p>
          </template>
          <template #cell-user_id="{ row }">
            <span class="break-all md:break-normal">{{ row.user_email || (!row.user_name ? '—' : '') }}</span>
            <span v-if="row.user_name" class="block text-xs text-gray-500 dark:text-gray-400">{{ row.user_name }}</span>
            <button v-if="safeID(row.user_id)" type="button" class="block text-xs text-primary-600" @click="filterRow('user', String(row.user_id))">#{{ row.user_id }} · {{ t('admin.videoTasks.filterThis') }}</button>
            <button v-if="row.api_key_id && isValidUserId(row.api_key_id)" type="button" class="block text-xs text-primary-600 break-all" @click="filterRow('key', row.api_key_id)">Key #{{ row.api_key_id }} · {{ t('admin.videoTasks.filterThis') }}</button>
          </template>
          <template #cell-group_id="{ row }"><span class="break-all md:break-normal">{{ row.group_name || '—' }}</span><button v-if="safeID(row.group_id)" type="button" class="block text-xs text-primary-600" @click="filterRow('group', String(row.group_id))">#{{ row.group_id }} · {{ t('admin.videoTasks.filterThis') }}</button></template>
          <template #cell-account_id="{ row }">
            <span class="break-all md:break-normal">{{ row.account_name || t('admin.videoTasks.deletedAccount') }}</span>
            <span v-if="row.account_name && row.account_deleted" class="ml-1 text-xs text-gray-500 dark:text-gray-400">{{ t('admin.videoTasks.deleted') }}</span>
            <button v-if="safeID(row.account_id)" type="button" class="block text-xs text-primary-600" data-testid="video-account-shortcut" @click="filterRow('account', String(row.account_id))">#{{ row.account_id }} · {{ t('admin.videoTasks.filterThis') }}</button>
          </template>
          <template #cell-model="{ value }"><span class="break-all md:break-normal">{{ value }}</span><button v-if="value" type="button" class="block text-xs text-primary-600" @click="filterRow('model', value)">{{ t('admin.videoTasks.filterThis') }}</button></template>
          <template #cell-upstream_model="{ value }"><span class="break-all md:break-normal">{{ value }}</span></template>
          <template #cell-seconds="{ value }">{{ t('admin.videoTasks.duration', { seconds: value }) }}</template>
          <template #cell-hold_amount="{ row, value }">
            <div v-if="row.billing" class="whitespace-normal break-all" data-testid="video-task-billing">
              <span class="block">¥{{ row.billing.maximum_amount }}</span>
              <span class="block text-xs">{{ t('myVideos.actualCharge') }} {{ row.billing.charged_amount === null ? '—' : '¥'+row.billing.charged_amount }}</span>
              <span class="block text-xs">{{ t('myVideos.actualRefund') }} {{ row.billing.refunded_amount === null ? '—' : '¥'+row.billing.refunded_amount }}</span>
            </div>
            <span v-else>¥{{ formatCostFixed(value) }}</span>
          </template>
          <template #cell-upstream_cost="{ value, row }"><span v-if="row.billing_check?.settlement" data-testid="video-task-cost" class="break-all"><span>{{ netDisplayCost(row.billing_check.settlement) }}</span><span class="block text-xs text-gray-500">{{ netCostSource(row.billing_check.settlement) }}</span></span><span v-else data-testid="video-task-cost" class="break-all md:break-normal">{{ value == null ? '—' : '¥'+formatCostFixed(value,8) }}</span></template>
          <template #cell-profit="{ value, row }"><span v-if="row.billing_check?.settlement" data-testid="video-task-profit" class="break-all" :class="netProfitNegative(row.billing_check.settlement, value) ? 'text-red-600' : ''"><span>{{ netDisplayProfit(row.billing_check.settlement, value) }}</span><span class="block text-xs text-gray-500">{{ netProfitSource(row.billing_check.settlement) }}</span></span><span v-else data-testid="video-task-profit" class="break-all md:break-normal" :class="value != null && value < 0 ? 'text-red-600' : ''">{{ value == null ? '—' : '¥'+formatCostFixed(value,8) }}</span></template>
          <template #cell-status="{ row, value }">
            <span>{{ row.display_stage ? t('myVideos.stages.' + row.display_stage) : t(`admin.videoTasks.statuses.${value}`) }}</span>
            <p class="mt-1 text-xs text-gray-500" data-testid="video-task-progress">{{ typeof row.progress === 'number' ? t('myVideos.progress', { value: row.progress }) : '—' }}</p>
          </template>
          <template #cell-billing_state="{ value }">{{ t(`admin.videoTasks.billing.${value}`) }}</template>
          <template #cell-failure_reason="{ row }">
            <span>{{ row.failure_reason ? t(`admin.videoTasks.reasons.${row.failure_reason}`) : '—' }}</span>
            <p v-if="row.billing_state === 'refunded' && row.failure_message" class="admin-wrap-text mt-1 max-w-[18rem] whitespace-normal break-words text-xs text-red-600" data-testid="video-task-failure-message" :title="row.failure_message">{{ row.failure_message }}</p>

            <span v-if="row.risk && (authStore.isSimpleMode || !row.upstream_charge_check)" class="badge badge-warning mt-1 block w-fit">
              {{ t('admin.videoTasks.providerCostBadge') }}
            </span>
            <div v-if="!authStore.isSimpleMode && (row.risk || row.upstream_charge_check)" class="mt-1 min-w-0 space-y-1 text-xs">
              <template v-if="row.upstream_charge_check">
                <p data-testid="upstream-charge-quota" class="break-all font-medium">
                  {{ row.upstream_charge_check.quota === '0'
                    ? t('admin.videoTasks.chargeZero')
                    : t('admin.videoTasks.chargeQuota', { quota: row.upstream_charge_check.quota }) }}
                </p>
                <template v-if="row.upstream_charge_check.quota !== '0'">
                  <p data-testid="upstream-charge-amount" class="break-all">
                    {{ row.upstream_charge_check.quota_per_unit
                      ? t('admin.videoTasks.chargeAmount', { amount: row.upstream_charge_check.below_display_precision ? '<0.00000001' : row.upstream_charge_check.amount })
                      : t('admin.videoTasks.chargeConversionUnknown') }}
                  </p>
                  <p v-if="row.upstream_charge_check.quota_per_unit" class="break-all text-gray-500 dark:text-gray-400">
                    {{ t('admin.videoTasks.chargeRatio', { ratio: row.upstream_charge_check.quota_per_unit, time: row.upstream_charge_check.ratio_checked_at ? formatDateTime(row.upstream_charge_check.ratio_checked_at) : '—' }) }}
                    <span v-if="row.upstream_charge_check.display_type">{{ t('admin.videoTasks.chargeDisplayType', { type: row.upstream_charge_check.display_type }) }}</span>
                  </p>
                  <p class="break-words text-gray-500 dark:text-gray-400">{{ t('admin.videoTasks.chargeGrossNote') }}</p>
                </template>
                <p class="break-words text-gray-500 dark:text-gray-400">{{ t('admin.videoTasks.chargeCheckedAt', { time: formatDateTime(row.upstream_charge_check.checked_at) }) }}</p>
              </template>
              <button type="button" class="btn btn-secondary max-w-full whitespace-normal break-words px-2 py-1 text-xs"
                data-testid="check-upstream-charge" :disabled="checking.has(row.task_id)" @click="checkCharge(row)">
                {{ t(checking.has(row.task_id) ? 'admin.videoTasks.chargeChecking' : 'admin.videoTasks.chargeCheck') }}
              </button>
              <p v-if="checkMessages.get(row.task_id)" data-testid="upstream-charge-message" role="status"
                class="break-words text-gray-600 dark:text-gray-300">{{ checkMessages.get(row.task_id) }}</p>
            </div>
            <VideoBillingCheckDetails v-if="!authStore.isSimpleMode && row.billing_check" :check="row.billing_check" :checking="checking.has(row.task_id)" :message="netMessages.get(row.task_id)" @check="checkNet(row)" />
          </template>
          <template #cell-storage_state="{ row }">
            <div class="max-w-[15rem] min-w-0 space-y-1 whitespace-normal break-words text-xs" data-testid="video-task-storage">
              <p class="font-medium" data-testid="video-storage-state">{{ t('admin.videoTasks.storage.states.' + storageDisplayState(row)) }}</p>
              <template v-if="row.storage_state">
                <p v-if="row.retention_expires_at != null">{{ t('admin.videoTasks.storage.expiresAt', { time: formatDateTime(new Date(row.retention_expires_at * 1000)) }) }}</p>
                <p v-if="row.storage_size != null">{{ t('admin.videoTasks.storage.size', { size: formatBytes(row.storage_size) }) }}</p>
                <p>{{ t('admin.videoTasks.storage.attempts', { count: row.storage_attempts }) }}</p>
                <p v-if="row.storage_error" class="text-amber-700 dark:text-amber-400" data-testid="video-storage-reason">{{ storageReason(row) }}</p>
                <p v-if="row.storage_versioned" class="text-amber-700 dark:text-amber-400" data-testid="video-storage-versioned">{{ t('admin.videoTasks.storage.versioned') }}</p>
              </template>
            </div>
          </template>
          <template #cell-upstream_task_id="{ row, value }">
            <div class="max-w-[15rem] min-w-0 whitespace-normal text-xs">
              <span class="font-mono break-all" data-testid="video-original-query-id">{{ value || '—' }}</span>
              <div v-if="row.upstream_status_ids?.id || row.upstream_status_ids?.task_id" class="mt-1 space-y-2" data-testid="video-status-ids">
                <template v-for="source in statusIDSources" :key="source">
                  <div v-if="row.upstream_status_ids?.[source]" :data-testid="`video-status-id-${source}`" class="space-y-1">
                    <p class="font-medium">{{ t('admin.videoTasks.statusIDs.' + source) }}</p>
                    <p class="break-all">{{ t('admin.videoTasks.statusIDs.first') }}: <span class="font-mono" data-testid="video-status-id-first">{{ row.upstream_status_ids[source].first }}</span></p>
                    <p v-if="row.upstream_status_ids[source].latest !== row.upstream_status_ids[source].first" class="break-all">{{ t('admin.videoTasks.statusIDs.latest') }}: <span class="font-mono" data-testid="video-status-id-latest">{{ row.upstream_status_ids[source].latest }}</span></p>
                  </div>
                </template>
                <p class="break-words text-gray-500 dark:text-gray-400">{{ t('admin.videoTasks.statusIDs.help') }}</p>
              </div>
            </div>
          </template>
          <template #cell-created_at="{ row, value }">
            <div class="whitespace-normal break-words text-xs">{{ formatDateTime(value) }}
              <p v-if="row.sent_at !== undefined">{{ t('admin.videoTasks.sendAuthorized') }}: {{ row.sent_at ? formatDateTime(row.sent_at) : t('admin.videoTasks.notAuthorized') }}</p>
              <p v-if="row.updated_at">{{ t('admin.videoTasks.recordUpdated') }}: {{ formatDateTime(row.updated_at) }}</p>
              <p v-if="row.billing_state === 'held' && snapshotAt">{{ t('admin.videoTasks.elapsedEstimate', { time: elapsed(row.created_at, snapshotAt) }) }}</p>
            </div>
          </template>
          <template #cell-settled_at="{ row, value }"><div class="whitespace-normal text-xs">{{ value ? formatDateTime(value) : '—' }}<p v-if="value">{{ t('admin.videoTasks.elapsedTotal', { time: elapsed(row.created_at, Date.parse(value)) }) }}</p></div></template>
          <template #empty>
            <p class="py-8 text-center text-sm text-gray-500 dark:text-gray-400">{{ t('admin.videoTasks.emptyFiltered') }}</p>
            <button v-if="page > 1" data-testid="video-tasks-first-page" type="button" class="btn btn-secondary mx-auto block" @click="changePage(1)">{{ t('myVideos.firstPage') }}</button>
          </template>
        </DataTable>
      </template>

      <template #pagination>
        <Pagination
          v-if="!failed && total > 0"
          :total="total"
          :page="page"
          :page-size="pageSize"
          @update:page="changePage"
          @update:page-size="changePageSize"
        />
      </template>
    </TablePageLayout>
    <BaseDialog :show="!!diagnosticTaskId" :title="t('admin.videoTasks.diagnostic.title')" width="wide" @close="closeDiagnostic">
      <div data-testid="video-diagnostic-dialog" class="space-y-3 break-words">
        <p class="font-mono text-xs">{{ diagnosticTaskId }}</p>
        <p v-if="diagnosticLoading" role="status">{{ t('common.loading') }}</p>
        <template v-else-if="diagnosticError">
          <p role="alert">{{ t(diagnosticError) }}</p>
          <button v-if="diagnosticError === 'admin.videoTasks.diagnostic.failed'" type="button" class="btn btn-secondary" data-testid="video-diagnostic-retry" @click="openDiagnostic(diagnosticTaskId)">{{ t('common.tryAgain') }}</button>
        </template>
        <template v-else-if="diagnosticRow?.upstream_diagnostic">
          <p v-if="diagnosticRow.status === 'completed'">{{ t('admin.videoTasks.diagnostic.history') }}</p>
          <p v-if="diagnosticRow.failure_message">{{ diagnosticRow.failure_message }}</p>
          <dl class="grid grid-cols-2 gap-2 text-sm">
            <dt>{{ t('admin.videoTasks.diagnostic.phase') }}</dt><dd>{{ t('admin.videoTasks.diagnostic.' + diagnosticRow.upstream_diagnostic.phase) }}</dd>
            <dt>{{ t('admin.videoTasks.diagnostic.observed') }}</dt><dd>{{ formatDateTime(diagnosticRow.upstream_diagnostic.observed_at) }}</dd>
            <dt>HTTP</dt><dd>{{ diagnosticRow.upstream_diagnostic.http_status }}</dd>
            <dt>{{ t('admin.videoTasks.diagnostic.integrity') }}</dt><dd>{{ t('admin.videoTasks.diagnostic.' + diagnosticRow.upstream_diagnostic.body_read) }}</dd>
            <dt>{{ t('admin.videoTasks.diagnostic.redaction') }}</dt><dd>{{ t('admin.videoTasks.diagnostic.' + (diagnosticRow.upstream_diagnostic.redacted ? 'redacted' : 'noRedaction')) }}</dd>
          </dl>
          <p v-if="diagnosticRow.upstream_diagnostic.headers_truncated">{{ t('admin.videoTasks.diagnostic.headersTruncated') }}</p>
          <h4>{{ t('admin.videoTasks.diagnostic.headers') }}</h4>
          <pre class="max-h-52 overflow-auto whitespace-pre-wrap break-all rounded bg-gray-50 p-3 text-xs dark:bg-dark-900">{{ diagnosticHeaders }}</pre>
          <h4>{{ t('admin.videoTasks.diagnostic.body') }}</h4>
          <pre data-testid="video-diagnostic-body" class="max-h-96 overflow-auto whitespace-pre-wrap break-all rounded bg-gray-50 p-3 text-xs dark:bg-dark-900">{{ diagnosticRow.upstream_diagnostic.body }}</pre>
        </template>
      </div>
    </BaseDialog>
  </AppLayout>
</template>

<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { onBeforeRouteLeave, useRoute, useRouter } from 'vue-router'
import VideoModelSpecsTable from '@/components/video/VideoModelSpecsTable.vue'
import { useAuthStore } from '@/stores/auth'
import { adminAPI } from '@/api/admin'
import { videoStorageErrors, type VideoTask, type VideoTasksQuery, type VideoTaskStatus, type VideoTaskBillingState, type VideoTaskFailureReason, type UpstreamChargeCheck } from '@/api/admin/videoTasks'
import Icon from '@/components/icons/Icon.vue'
import AdminSortHeader from '@/components/admin/AdminSortHeader.vue'
import { useAdminLocalSort } from '@/composables/useAdminLocalSort'
import DataTable from '@/components/common/DataTable.vue'
import Pagination from '@/components/common/Pagination.vue'
import Select from '@/components/common/Select.vue'
import VideoBillingCheckDetails from '@/components/admin/VideoBillingCheckDetails.vue'
import { videoBillingFlags, videoBillingStates, type VideoBillingCheck, type VideoBillingCheckEntry } from '@/api/admin/videoTasks'
import DateRangePicker from '@/components/common/DateRangePicker.vue'
import { getTodayRangeDates } from '@/utils/dateRange'
import type { Column } from '@/components/common/types'
import AppLayout from '@/components/layout/AppLayout.vue'
import TablePageLayout from '@/components/layout/TablePageLayout.vue'
import { formatBytes, formatCostFixed, formatDateTime } from '@/utils/format'
import BaseDialog from '@/components/common/BaseDialog.vue'
import { captureCanvasIdentity } from '@/features/canvas/session'
import { getAuthToken } from '@/api/auth'

const { t, te } = useI18n()
const statusIDSources = ['id', 'task_id'] as const
const authStore=useAuthStore()
const diagnosticTaskId = ref('')
const diagnosticRow = ref<VideoTask | null>(null)
const diagnosticLoading = ref(false)
const diagnosticError = ref('')
let diagnosticController: AbortController | undefined
let diagnosticIdentity: ReturnType<typeof captureCanvasIdentity> | undefined
const diagnosticHeaders = computed(() => Object.entries(diagnosticRow.value?.upstream_diagnostic?.headers ?? {}).flatMap(([name, values]) => values.map(value => `${name}: ${value}`)).join('\n'))
function closeDiagnostic() {
  diagnosticController?.abort()
  diagnosticController = undefined
  diagnosticIdentity = undefined
  diagnosticTaskId.value = ''
  diagnosticRow.value = null
  diagnosticLoading.value = false
  diagnosticError.value = ''
}
function checkDiagnosticIdentity() {
  if (diagnosticIdentity && !diagnosticIdentity.isCurrent(getAuthToken())) closeDiagnostic()
}
async function openDiagnostic(id: string) {
  closeDiagnostic()
  const guard = captureCanvasIdentity(authStore)
  const request = new AbortController()
  diagnosticTaskId.value = id
  diagnosticIdentity = guard
  diagnosticController = request
  diagnosticLoading.value = true
  const current = () => diagnosticController === request && !request.signal.aborted && diagnosticTaskId.value === id && guard.isCurrent(getAuthToken())
  try {
    if (!current()) { closeDiagnostic(); return }
    const result = await adminAPI.videoTasks.list({task_id: id, page: 1, page_size: 20, include_upstream_diagnostic: true}, {signal: request.signal, sessionGuard: guard.isCurrent, passthroughUnauthorized: true})
    if (!current()) return
    const row = result.items.find(item => item.task_id === id)
    if (!row) diagnosticError.value = 'admin.videoTasks.diagnostic.deleted'
    else if (row.upstream_diagnostic_unreadable) diagnosticError.value = 'admin.videoTasks.diagnostic.unreadable'
    else if (!row.upstream_diagnostic) diagnosticError.value = 'admin.videoTasks.diagnostic.missing'
    else diagnosticRow.value = row
  } catch (error) {
    if (!current()) return
    diagnosticError.value = (error as {status?: number})?.status === 401 ? 'admin.videoTasks.diagnostic.unauthorized' : 'admin.videoTasks.diagnostic.failed'
  } finally {
    if (diagnosticController === request) {
      if (!guard.isCurrent(getAuthToken())) closeDiagnostic()
      else diagnosticLoading.value = false
    }
  }
}
watch(() => [authStore.user?.id, authStore.logoutVersion, authStore.isLoggingOut, authStore.isAuthenticated, authStore.token], checkDiagnosticIdentity, {flush: 'sync'})
const route = useRoute()
const router = useRouter()
const activeTab = ref<'tasks'|'models'>(!authStore.isSimpleMode && route?.query?.tab==='models'?'models':'tasks')
const specTable = ref<InstanceType<typeof VideoModelSpecsTable>|null>(null)
function switchTab(tab:'tasks'|'models', updateURL=true) {
  if (authStore.isSimpleMode) tab='tasks'
  if (tab===activeTab.value) return
  if (specTable.value && !specTable.value.canLeave()) {
    if (!updateURL && router && route) void router.replace({query:{...route.query,tab:'models'}})
    return
  }
  activeTab.value=tab
  if (tab==='models') {
    closeDiagnostic()
    ++latestRequest; loading.value=false
  } else {
    refresh()
  }
  if (updateURL&&router&&route) {
    const query={...route.query}
    if(tab==='models')query.tab='models';else delete query.tab
    void router.replace({query})
  }
}
watch(() => route?.query?.tab, value=>switchTab(value==='models'?'models':'tasks',false))
watch(() => authStore.isSimpleMode, simple=>{if(simple){switchTab('tasks');netFilter.value=''}})
if(route)onBeforeRouteLeave(()=>!specTable.value||specTable.value.canLeave())

const tasks = ref<VideoTask[]>([])
const loading = ref(false)
const failed = ref(false)
const total = ref(0)
const page = ref(1)
const pageSize = ref(20)
const status = ref<VideoTaskStatus | ''>('')
const userId = ref('')
const taskId = ref('')
const riskOnly = ref(false)
const validNetFilter = (v: unknown) => typeof v === 'string' && [...videoBillingFlags, ...videoBillingStates].some(x => x === v) ? v : ''
const netFilter = ref(authStore.isSimpleMode ? '' : validNetFilter(route?.query?.billing_check))
watch(() => route?.query?.billing_check, value => { const next=authStore.isSimpleMode?'':validNetFilter(value); if(next!==netFilter.value)netFilter.value=next })
const netMessages = ref(new Map<string,string>())
const netOptions = computed(() => [{label:t('common.all'), value:''}, ...videoBillingStates.map(value=>({label:t('admin.videoTasks.net.states.'+value),value})), ...videoBillingFlags.map(value=>({label:t('admin.videoTasks.net.flags.'+value),value}))])
const checking = ref(new Set<string>())
const checkMessages = ref(new Map<string, string>())
const checkNotice = ref('')
const filterError = ref('')
const accountId = ref(''), groupId = ref(''), keyId = ref(''), model = ref('')
const billing = ref<VideoTaskBillingState | ''>(''), reason = ref<VideoTaskFailureReason>('')
type RangeMode = 'today' | 'dates' | 'exact' | 'all'
const rangeMode = ref<RangeMode>('today')
const today = getTodayRangeDates()
const startDate = ref(today.start), endDate = ref(today.end)
const startTime = ref(''), endTime = ref('')
const browserTimeZone = Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC'
const hasSnapshot = ref(false), stale = ref(false), snapshotAt = ref(0)
let appliedMode: RangeMode = 'today'
let suppressFilterWatch = false

let latestRequest = 0
let viewGeneration = 0
let checkRevision = 0
// Only keep results that raced with a list fetch. A user navigation discards
// the previous view, but a zero-charge-triggered refresh does not.
type ChargeChange = { revision: number; risk: boolean; evidence?: UpstreamChargeCheck }
const recentChargeChanges = new Map<string, ChargeChange>()
const recentNetChanges = new Map<string,{revision:number; check:VideoBillingCheck}>()
const applied = ref<Omit<VideoTasksQuery, 'page' | 'page_size'>>({ start_date: today.start, end_date: today.end, ...(netFilter.value ? {billing_check:netFilter.value} : {}) })
const appliedRange = computed(() => applied.value.start_date ? `${applied.value.start_date} – ${applied.value.end_date}` : applied.value.start_time ? `${formatDateTime(applied.value.start_time)} – ${formatDateTime(applied.value.end_time!)}` : t('admin.videoTasks.allTime'))

const statuses = computed(() => [
  { label: t('common.all'), value: '' },
  ...(['processing', 'confirmation', 'completed', 'failed'] as const).map(value => ({
    label: t(`admin.videoTasks.statuses.${value}`), value
  }))
])

const billingOptions = computed(() => [{ label: t('common.all'), value: '' }, ...(['held','charged','refunded'] as const).map(value => ({ label: t(`admin.videoTasks.billing.${value}`), value }))])
const reasonOptions = computed(() => [{ label: t('common.all'), value: '' }, ...(['not_sent','upstream_rejected','upstream_failed','unconfirmed_unresolvable','tracking_expired','account_deleted','api_key_deleted','user_deleted'] as const).map(value => ({ label: t(`admin.videoTasks.reasons.${value}`), value }))])

const allColumns = computed<Column[]>(() => [
  'task_id', 'user_id', 'group_id', 'account_id', 'model', 'upstream_model', 'seconds',
  'resolution', 'hold_amount', ...(!authStore.isSimpleMode?['upstream_cost','profit']:[]), 'status', 'billing_state', 'failure_reason', 'upstream_task_id',
  'created_at', 'settled_at', 'storage_state'
].map(key => ({ key, label: t(`admin.videoTasks.columns.${key}`), ...(['user_id', 'group_id', 'account_id'].includes(key) ? { wrapText: true } : {}) })))

const localSort = useAdminLocalSort({ user_id: 'asc', group_id: 'asc', account_id: 'asc' })
const sortedTasks = computed(() => localSort.rows(tasks.value, (row, key) => {
  if (key === 'user_id') return row.user_email || row.user_name || null
  if (key === 'group_id') return row.group_name || null
  if (key === 'account_id') return row.account_name || null
  if (key === 'storage_state') return storageDisplayState(row)
  if (key === 'created_at' || key === 'settled_at') return row[key] ? Date.parse(row[key]!) : null
  if (key === 'upstream_cost' || key === 'profit') {
    const entry = row.billing_check?.settlement
    const amount = entry ? (key === 'upstream_cost' ? netCostValue(entry) : netProfitValue(entry, row.profit)) : legacyMoneyValue(row[key])
    return moneySortKey(amount)
  }
  const value = row[key as keyof typeof row]
  return typeof value === 'number' || typeof value === 'string' || typeof value === 'boolean' ? value : null
}))
const HIDDEN_COLUMNS_KEY = 'video-tasks-hidden-columns'
const COLUMN_SETTINGS_VERSION_KEY = 'video-tasks-column-settings-version'
const COLUMN_SETTINGS_VERSION = 1
const hiddenColumns = ref(new Set<string>())
const showColumnDropdown = ref(false)
const columnDropdownRef = ref<HTMLElement | null>(null)
const toggleableColumns = computed(() => allColumns.value.filter(col => col.key !== 'task_id'))
const columns = computed(() => allColumns.value.filter(col => !hiddenColumns.value.has(col.key)))
watch(columns, visible => { if (localSort.key.value && !visible.some(column => column.key === localSort.key.value)) localSort.clear() })

function loadSavedColumns() {
  try {
    const saved = localStorage.getItem(HIDDEN_COLUMNS_KEY)
    if (saved === null) {
      saveColumns()
      return
    }
    const parsed: unknown = JSON.parse(saved)
    if (Array.isArray(parsed)) {
      const validKeys = new Set(toggleableColumns.value.map(col => col.key))
      hiddenColumns.value = new Set(parsed.filter((key): key is string => typeof key === 'string' && validKeys.has(key)))
      if (localStorage.getItem(COLUMN_SETTINGS_VERSION_KEY) === null) saveColumns()
    }
  } catch {
    // Keep the default column visibility when storage is unavailable.
  }
}

function saveColumns() {
  try {
    localStorage.setItem(HIDDEN_COLUMNS_KEY, JSON.stringify([...hiddenColumns.value]))
    localStorage.setItem(COLUMN_SETTINGS_VERSION_KEY, String(COLUMN_SETTINGS_VERSION))
  } catch {
    // The current page remains usable even when storage is unavailable.
  }
}

function toggleColumn(key: string) {
  if (!toggleableColumns.value.some(col => col.key === key)) return
  if (hiddenColumns.value.has(key)) hiddenColumns.value.delete(key)
  else hiddenColumns.value.add(key)
  saveColumns()
}

function handleClickOutside(event: MouseEvent) {
  if (columnDropdownRef.value && !columnDropdownRef.value.contains(event.target as Node)) {
    showColumnDropdown.value = false
  }
}

function storageDisplayState(row: VideoTask) {
  switch (row.storage_state) {
    case 'deleted': return 'deleted'
    case 'failed':
      return row.storage_due_at != null ? 'cleanupPending' : 'failed'
    case 'stored':
      if (!row.storage_expired) return 'stored'
      return row.storage_error || row.storage_due_at == null ? 'expiredCleanupFailed' : 'expiredCleanupPending'
    case 'pending':
      if (row.storage_expired) return 'expiredPending'
      return row.storage_attempts > 0 || row.storage_error ? 'retry' : 'pending'
    default: return 'legacy'
  }
}
function storageReason(row: VideoTask) {
  // Only render the known reason vocabulary, never raw provider/storage errors.
  return t(row.storage_error && videoStorageErrors.includes(row.storage_error)
    ? 'admin.videoTasks.storage.reasons.' + row.storage_error : 'admin.videoTasks.storage.unknownReason')
}

function applyChargeChange(row: VideoTask, change: ChargeChange) {
  row.risk = change.risk
  if (change.evidence) row.upstream_charge_check = change.evidence
  else delete row.upstream_charge_check
}

async function loadPage(mode: 'replace' | 'refresh' | 'charge' = 'replace') {
  if(activeTab.value!=='tasks')return
  if (mode === 'refresh' && loading.value) return
  if (mode === 'replace') {
    hasSnapshot.value = false
    tasks.value = []
    total.value = 0
    ++viewGeneration
    recentChargeChanges.clear()
    recentNetChanges.clear()
    checkMessages.value.clear()
    netMessages.value.clear()
    checkNotice.value = ''
  }
  if (mode === 'charge') hasSnapshot.value = false
  const request = ++latestRequest
  const revisionAtStart = checkRevision
  loading.value = true
  failed.value = false
  stale.value = false
  try {
    const result = await adminAPI.videoTasks.list({ page: page.value, page_size: pageSize.value, ...applied.value })
    if (request === latestRequest) {
      // A different row may finish its POST while the zero-triggered GET
      // is in flight. Preserve the newer result instead of replacing it with
      // the GET's older snapshot. A newer zero result already starts a newer GET.
      for (const row of result.items) {
        const change = recentChargeChanges.get(row.task_id)
        if (change && change.revision > revisionAtStart) applyChargeChange(row, change)
        const net = recentNetChanges.get(row.task_id)
        if(net && net.revision>revisionAtStart) row.billing_check=net.check
      }
      recentChargeChanges.clear()
      recentNetChanges.clear()
      tasks.value = result.items
      total.value = result.total
      snapshotAt.value = Date.now()
      hasSnapshot.value = true
    }
  } catch {
    if (request === latestRequest) {
      if (mode === 'refresh' && hasSnapshot.value) stale.value = true
      else {
        failed.value = true
        hasSnapshot.value = false
        tasks.value = []
        total.value = 0
      }
    }
  } finally {
    if (request === latestRequest) loading.value = false
  }
}

async function checkCharge(row: VideoTask) {
  if (authStore.isSimpleMode || (!row.risk && !row.upstream_charge_check) || checking.value.has(row.task_id)) return
  const taskId = row.task_id
  const generation = viewGeneration
  checking.value.add(taskId)
  checkMessages.value.delete(taskId)
  checkNotice.value = ''
  try {
    const result = await adminAPI.videoTasks.checkUpstreamCharge(taskId)
    if (generation !== viewGeneration) return
    const current = tasks.value.find(task => task.task_id === taskId)
    if (result.outcome === 'confirmed' && result.upstream_charge_check) {
      const wasRisk = current?.risk === true
      const change = { revision: ++checkRevision, risk: result.risk, evidence: result.upstream_charge_check }
      if (current) applyChargeChange(current, change)
      if (loading.value) recentChargeChanges.set(taskId, change)
      if (applied.value.risk_only && !result.risk) {
        checkNotice.value = t('admin.videoTasks.chargeZeroRemoved', { task: taskId })
        if (wasRisk) total.value = Math.max(0, total.value - 1)
        page.value = Math.min(page.value, Math.max(1, Math.ceil(total.value / pageSize.value)))
        await loadPage('charge')
      }
    } else if (result.outcome === 'invalidated') {
      const change = { revision: ++checkRevision, risk: true }
      if (current) applyChargeChange(current, change)
      if (loading.value) recentChargeChanges.set(taskId, change)
      checkMessages.value.set(taskId, t('admin.videoTasks.chargeInvalidated'))
    } else {
      const message = t(`admin.videoTasks.chargeReasons.${result.reason ?? 'read_failed'}`)
      checkMessages.value.set(taskId, (current ?? row).upstream_charge_check
        ? t('admin.videoTasks.chargePreviousKept', { reason: message }) : message)
    }
  } catch (error: unknown) {
    if (generation !== viewGeneration) return
    const code = typeof error === 'object' && error !== null && 'status' in error ? error.status : undefined
    const message = t(code === 409 || code === 404
      ? 'admin.videoTasks.chargeChanged'
      : code === 403 || code === 423 || code === 401
        ? 'admin.videoTasks.chargeNotAllowed'
        : code === 429 ? 'admin.videoTasks.chargeRateLimited' : 'admin.videoTasks.chargeSaveFailed')
    const current = tasks.value.find(task => task.task_id === taskId)
    checkMessages.value.set(taskId, (current ?? row).upstream_charge_check
      ? t('admin.videoTasks.chargePreviousKept', { reason: message }) : message)
  } finally {
    checking.value.delete(taskId)
  }
}

type DisplayMoney = { text: string | null | undefined; micro?: string }
function legacyMoneyValue(value: number | null | undefined): DisplayMoney {
  return { text: value == null || !Number.isFinite(value) ? null : formatCostFixed(value, 8) }
}
function netCostValue(entry: VideoBillingCheckEntry): DisplayMoney {
  const key=entry.net_cost!=null?'net_cost':entry.estimated_at_quantity!=null?'estimated_at_quantity':entry.maximum_estimate!=null?'maximum_estimate':'fixed_estimate'
  return { text: entry[key], micro: entry[key] == null ? undefined : entry.micro?.[key] }
}
function netDisplayCost(entry: VideoBillingCheckEntry) {
  const amount = netCostValue(entry)
  return amount.text == null ? '—' : amount.micro ? '¥<0.00000001' : '¥' + amount.text
}
function netCostSource(entry: VideoBillingCheckEntry) {
  const key = 'admin.videoTasks.net.sources.' + entry.cost_source
  return t(te(key) ? key : 'admin.videoTasks.net.sources.unknown')
}
function netProfitValue(entry: VideoBillingCheckEntry, legacy: number | null | undefined): DisplayMoney {
  const key=entry.actual_profit!=null?'actual_profit':'estimated_profit'
  return entry[key]!=null ? { text: entry[key], micro: entry.micro?.[key] } : legacyMoneyValue(entry.maximum_estimate!=null ? legacy : null)
}
function netDisplayProfit(entry: VideoBillingCheckEntry, legacy: number | null | undefined) {
  const amount = netProfitValue(entry, legacy)
  return amount.text == null ? '—' : amount.micro ? (amount.micro === '-' ? '−' : '+') + '¥<0.00000001' : '¥' + amount.text
}
function netProfitNegative(entry: VideoBillingCheckEntry, legacy: number | null | undefined) {
  const amount = netProfitValue(entry, legacy)
  return amount.text != null && (amount.micro ? amount.micro === '-' : amount.text.startsWith('-') && amount.text !== '-0.00000000')
}
// Sort the precise amount that the cell displays, not the legacy Cmax.
// Integer offset allows lexicographic ordering of signed fixed-point text;
// a microscopic value sorts between zero and the first display unit.
function moneySortKey(amount: DisplayMoney): string | null {
  const parts = amount.text?.match(/^(-?)([0-9]{1,90})\.([0-9]{8})$/)
  if (!parts) return null
  const magnitude = BigInt(parts[2] + parts[3]) * 2n
  const value = amount.micro === '-' ? -1n : amount.micro === '+' ? 1n : parts[1] ? -magnitude : magnitude
  return (10n ** 100n + value).toString().padStart(101, '0')
}
function netProfitSource(entry: VideoBillingCheckEntry) { return t('admin.videoTasks.net.sources.'+(entry.actual_profit!=null?'final_net':entry.estimated_profit!=null?(entry.basis==='fixed'?'fixed_estimate':'seconds_estimate'):entry.maximum_estimate!=null?'maximum_estimate':'unknown')) }
async function checkNet(row: VideoTask) {
  if(authStore.isSimpleMode||!row.billing_check?.can_review||checking.value.has(row.task_id))return
  const id=row.task_id,generation=viewGeneration
  checking.value.add(id); netMessages.value.delete(id)
  try {
    const result=await adminAPI.videoTasks.checkUpstreamCharge(id,'net_v1')
    if(generation!==viewGeneration)return
    const current=tasks.value.find(x=>x.task_id===id)
    if(result.billing_check) {
      const before=current?.billing_check||row.billing_check, next=result.billing_check
      if(current)current.billing_check=next
      if(loading.value)recentNetChanges.set(id,{revision:++checkRevision,check:next})
      else ++checkRevision
      const filter=applied.value.billing_check
      if(filter){
        const matches=(x:VideoBillingCheck)=>x.state===filter||x.flags.includes(filter)
        if(matches(before)!==matches(next)){
          if(matches(before)&&!matches(next))total.value=Math.max(0,total.value-1)
          page.value=Math.min(page.value,Math.max(1,Math.ceil(total.value/pageSize.value)))
          await loadPage('charge')
        }
      }
    }else{
      const reason = 'admin.videoTasks.chargeReasons.' + (result.reason ?? '')
      netMessages.value.set(id, t('admin.videoTasks.net.notQueried') + (te(reason) ? ' ' + t(reason) : ''))
    }
  }catch(error:unknown){
    if(generation===viewGeneration){
      const code=typeof error==='object'&&error!==null&&'status' in error?error.status:undefined
      netMessages.value.set(id,t(code===409||code===404?'admin.videoTasks.chargeChanged':'admin.videoTasks.chargeSaveFailed'))
    }
  }finally{checking.value.delete(id)}
}
function isValidUserId(value: string) {
  if (!/^\+?[0-9]+$/.test(value)) return false
  const id = BigInt(value)
  return id > 0n && id <= 9223372036854775807n
}

function safeID(value: number) { return Number.isSafeInteger(value) && value > 0 }
function elapsed(start: string, end: number) {
  const seconds = Math.max(0, Math.floor((end - Date.parse(start)) / 1000))
  if (!Number.isFinite(seconds)) return '—'
  return `${Math.floor(seconds / 3600)}:${String(Math.floor(seconds / 60) % 60).padStart(2,'0')}:${String(seconds % 60).padStart(2,'0')}`
}
function localTime(value: string) {
  if (!/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}$/.test(value)) return null
  const date = new Date(value)
  if (!Number.isFinite(date.getTime())) return null
  const local = `${date.getFullYear()}-${String(date.getMonth()+1).padStart(2,'0')}-${String(date.getDate()).padStart(2,'0')}T${String(date.getHours()).padStart(2,'0')}:${String(date.getMinutes()).padStart(2,'0')}`
  return local === value ? date : null
}
function search() {
  if (userId.value && !isValidUserId(userId.value)) { filterError.value = 'invalidUserId'; return }
  if (taskId.value && !/^video_[0-9a-f]{32}$/.test(taskId.value)) { filterError.value = 'invalidTaskId'; return }
  for (const [value, key] of [[accountId.value,'invalidAccountId'], [groupId.value,'invalidGroupId'], [keyId.value,'invalidKeyId']] as const) {
    if (value && !isValidUserId(value)) { filterError.value = key; return }
  }
  if (Array.from(model.value).length > 100) { filterError.value = 'invalidModel'; return }
  const range: Omit<VideoTasksQuery, 'page' | 'page_size'> = {}
  if (rangeMode.value === 'today') { const dates = getTodayRangeDates(); startDate.value = dates.start; endDate.value = dates.end }
  if (rangeMode.value === 'today' || rangeMode.value === 'dates') {
    if (!startDate.value || !endDate.value || startDate.value > endDate.value) { filterError.value = 'invalidRange'; return }
    range.start_date = startDate.value; range.end_date = endDate.value
  } else if (rangeMode.value === 'exact') {
    const start = localTime(startTime.value), end = localTime(endTime.value)
    if (!start || !end || start >= end) { filterError.value = 'invalidRange'; return }
    range.start_time = start.toISOString(); range.end_time = end.toISOString()
  }
  filterError.value = ''
  appliedMode = rangeMode.value
  applied.value = {
    ...range, status: status.value || undefined, user_id: userId.value || undefined, task_id: taskId.value || undefined,
    risk_only: riskOnly.value ? true : undefined, billing_check: !authStore.isSimpleMode && netFilter.value ? netFilter.value : undefined, account_id: accountId.value || undefined, group_id: groupId.value || undefined,
    api_key_id: keyId.value || undefined, model: model.value || undefined, billing_state: billing.value || undefined, failure_reason: reason.value || undefined
  }
  if (router && route && (route.query.billing_check || '') !== (applied.value.billing_check || '')) {
    const query = {...route.query}
    if (applied.value.billing_check) query.billing_check=applied.value.billing_check
    else delete query.billing_check
    void router.replace({query})
  }
  page.value = 1
  void loadPage('replace')
}
function applyDateRange(range: { startDate: string; endDate: string; preset: string | null }) {
  rangeMode.value = range.preset === 'today' ? 'today' : 'dates'
  search()
}
function resetDate() { rangeMode.value = 'today'; search() }
function allTime() { rangeMode.value = 'all'; search() }
function restoreAppliedScope() {
  const f = applied.value
  userId.value = f.user_id || ''; taskId.value = f.task_id || ''; accountId.value = f.account_id || ''; groupId.value = f.group_id || ''; keyId.value = f.api_key_id || ''; model.value = f.model || ''
  status.value = f.status || ''; billing.value = f.billing_state || ''; reason.value = f.failure_reason || ''; riskOnly.value = !!f.risk_only; netFilter.value = f.billing_check || ''
  rangeMode.value = appliedMode
  if (f.start_date) { startDate.value = f.start_date; endDate.value = f.end_date! }
  // Exact-range inputs are restored from instants in the browser timezone.
  if (f.start_time) { startTime.value = localMinute(new Date(f.start_time)); endTime.value = localMinute(new Date(f.end_time!)) }
}
function localMinute(date: Date) { return `${date.getFullYear()}-${String(date.getMonth()+1).padStart(2,'0')}-${String(date.getDate()).padStart(2,'0')}T${String(date.getHours()).padStart(2,'0')}:${String(date.getMinutes()).padStart(2,'0')}` }
function changeFilters(change: () => void) {
  suppressFilterWatch = true
  try { change() } finally { suppressFilterWatch = false }
  search()
}
function quickRange(kind: 'active' | 'risk') { changeFilters(() => {
  restoreAppliedScope(); rangeMode.value = 'all'; taskId.value = ''; status.value = ''; reason.value = ''
  billing.value = kind === 'active' ? 'held' : ''; riskOnly.value = kind === 'risk'
}) }
function resetFilters() { changeFilters(() => { userId.value = ''; taskId.value = ''; accountId.value = ''; groupId.value = ''; keyId.value = ''; model.value = ''; status.value = ''; billing.value = ''; reason.value = ''; riskOnly.value = false; netFilter.value = ''; rangeMode.value = 'today' }) }
function filterRow(kind: 'user' | 'group' | 'account' | 'key' | 'model', value: string) { changeFilters(() => {
  restoreAppliedScope()
  switch (kind) { case 'user': userId.value = value; break; case 'group': groupId.value = value; break; case 'account': accountId.value = value; break; case 'key': keyId.value = value; break; case 'model': model.value = value; break }
}) }
function refresh() {
  if (loading.value) return
  if (appliedMode === 'today') {
    const dates = getTodayRangeDates()
    if (dates.start !== applied.value.start_date) {
      applied.value = { ...applied.value, start_date: dates.start, end_date: dates.end }
      if (rangeMode.value === 'today') { startDate.value = dates.start; endDate.value = dates.end }
      page.value = 1; void loadPage('replace'); return
    }
  }
  void loadPage('refresh')
}

function changePage(value: number) {
  checkNotice.value = ''
  page.value = value
  void loadPage()
}

function changePageSize(value: number) {
  checkNotice.value = ''
  pageSize.value = value
  page.value = 1
  void loadPage()
}

watch([status, riskOnly, netFilter], () => { if (!suppressFilterWatch) search() }, { flush: 'sync' })
onMounted(() => {
  window.addEventListener('storage', checkDiagnosticIdentity)
  loadSavedColumns()
  document.addEventListener('click', handleClickOutside)
  void loadPage('replace')
})
onUnmounted(() => {
  closeDiagnostic()
  window.removeEventListener('storage', checkDiagnosticIdentity)
  ++latestRequest
  ++viewGeneration
  document.removeEventListener('click', handleClickOutside)
})
</script>

<style scoped>
@media (max-width: 480px) {
  .video-task-date-picker :deep(.date-picker-trigger) { max-width: 100%; }
  .video-task-date-picker :deep(.date-picker-dropdown) { min-width: 0; width: 100%; }
  .video-task-date-picker :deep(.date-picker-custom) { flex-direction: column; align-items: stretch; }
  .video-task-date-picker :deep(.date-picker-field), .video-task-date-picker :deep(.date-picker-input) { min-width: 0; width: 100%; }
}
</style>
