<template>
    <div class="space-y-6">
      <!-- S3 Storage Config -->
      <div class="card p-6">
        <div class="mb-4 flex flex-wrap items-center justify-between gap-3">
          <div>
            <h3 class="text-base font-semibold text-gray-900 dark:text-white">
              {{ t('admin.backup.s3.title') }}
            </h3>
            <p class="mt-1 text-sm text-gray-500 dark:text-gray-400">
              {{ t('admin.backup.s3.descriptionPrefix') }}
              <button type="button" class="text-primary-600 underline hover:text-primary-700 dark:text-primary-400 dark:hover:text-primary-300" @click="showR2Guide = true">Cloudflare R2</button>
              {{ t('admin.backup.s3.descriptionSuffix') }}
            </p>
          </div>
        </div>
        <div class="grid grid-cols-1 gap-3 md:grid-cols-2">
          <div>
            <label class="mb-1 block text-xs font-medium text-gray-600 dark:text-gray-400">{{ t('admin.backup.s3.endpoint') }}</label>
            <input v-model="s3Form.endpoint" class="input w-full" placeholder="https://<account_id>.r2.cloudflarestorage.com" />
          </div>
          <div>
            <label class="mb-1 block text-xs font-medium text-gray-600 dark:text-gray-400">{{ t('admin.backup.s3.region') }}</label>
            <input v-model="s3Form.region" class="input w-full" placeholder="auto" />
          </div>
          <div>
            <label class="mb-1 block text-xs font-medium text-gray-600 dark:text-gray-400">{{ t('admin.backup.s3.bucket') }}</label>
            <input v-model="s3Form.bucket" class="input w-full" />
          </div>
          <div>
            <label class="mb-1 block text-xs font-medium text-gray-600 dark:text-gray-400">{{ t('admin.backup.s3.prefix') }}</label>
            <input v-model="s3Form.prefix" class="input w-full" placeholder="backups/" />
          </div>
          <div>
            <label class="mb-1 block text-xs font-medium text-gray-600 dark:text-gray-400">{{ t('admin.backup.s3.accessKeyId') }}</label>
            <input v-model="s3Form.access_key_id" class="input w-full" />
          </div>
          <div>
            <label class="mb-1 block text-xs font-medium text-gray-600 dark:text-gray-400">{{ t('admin.backup.s3.secretAccessKey') }}</label>
            <input v-model="s3Form.secret_access_key" type="password" class="input w-full" :placeholder="s3SecretConfigured ? t('admin.backup.s3.secretConfigured') : ''" />
          </div>
          <label class="inline-flex items-center gap-2 text-sm text-gray-700 dark:text-gray-300 md:col-span-2">
            <input v-model="s3Form.force_path_style" type="checkbox" />
            <span>{{ t('admin.backup.s3.forcePathStyle') }}</span>
          </label>
        </div>
        <div class="mt-4 flex flex-wrap gap-2">
          <button type="button" class="btn btn-secondary btn-sm" :disabled="testingS3" @click="testS3">
            {{ testingS3 ? t('common.loading') : t('admin.backup.s3.testConnection') }}
          </button>
          <button type="button" class="btn btn-primary btn-sm" :disabled="savingS3" @click="saveS3Config">
            {{ savingS3 ? t('common.loading') : t('common.save') }}
          </button>
        </div>
      </div>

      <!-- Image and video object storage -->
      <div class="card min-w-0 p-3 sm:p-6" data-testid="media-storage-settings">
        <div class="mb-4 flex flex-wrap items-center justify-between gap-3">
          <div class="min-w-0">
            <h3 class="text-base font-semibold text-gray-900 dark:text-white">
              {{ t('admin.backup.imageStorage.title') }}
            </h3>
            <p class="mt-1 text-sm text-gray-500 dark:text-gray-400">
              {{ t('admin.backup.imageStorage.description') }}
            </p>
          </div>
        </div>
        <div class="mb-2 flex min-w-0 flex-wrap items-center justify-between gap-3">
          <h4 class="text-sm font-semibold text-gray-900 dark:text-white" data-testid="image-storage-section-title">{{ t('admin.backup.imageStorage.imageTitle') }}</h4>
          <label class="inline-flex min-w-0 items-center gap-2 text-sm text-gray-700 dark:text-gray-300">
            <input v-model="imageStorageForm.enabled" data-testid="image-storage-enabled" type="checkbox" />
            <span>{{ t('admin.backup.imageStorage.enabled') }}</span>
          </label>
        </div>
        <fieldset v-if="imageStorageSelection" class="mb-4 min-w-0 space-y-2">
          <legend class="mb-2 text-sm font-medium text-gray-700 dark:text-gray-300">
            {{ t('admin.backup.imageStorage.method') }}
          </legend>
          <div class="flex flex-wrap gap-4">
            <label class="inline-flex items-center gap-2 text-sm text-gray-700 dark:text-gray-300">
              <input v-model="imageStorageSelection.mode" data-testid="image-storage-local" name="image-storage-mode" type="radio" value="local" />
              <span>{{ t('admin.backup.imageStorage.local') }}</span>
            </label>
            <label class="inline-flex items-center gap-2 text-sm text-gray-700 dark:text-gray-300">
              <input v-model="imageStorageSelection.mode" data-testid="image-storage-s3" name="image-storage-mode" type="radio" value="s3" />
              <span>S3</span>
            </label>
          </div>
          <template v-if="imageStorageSelection.mode === 'local'">
            <p class="break-words text-sm text-gray-600 dark:text-gray-300">{{ t('admin.backup.imageStorage.localInfo') }}</p>
            <div class="grid min-w-0 grid-cols-1 gap-3 md:grid-cols-2">
              <label class="block min-w-0 text-sm text-gray-700 dark:text-gray-300">
                {{ t('admin.backup.imageStorage.localDir') }}
                <input v-model="imageStorageSelection.local_dir" data-testid="local-image-directory" class="input mt-1 w-full min-w-0" spellcheck="false" />
              </label>
              <label class="block min-w-0 text-sm text-gray-700 dark:text-gray-300">
                {{ t('admin.backup.imageStorage.localAddress') }}
                <input v-model="imageStorageSelection.local_base_url" data-testid="local-image-address" class="input mt-1 w-full min-w-0" type="url" aria-describedby="local-image-address-hint" spellcheck="false" />
                <span id="local-image-address-hint" class="mt-1 block break-words text-xs text-gray-500 dark:text-gray-400">
                  {{ t('admin.backup.imageStorage.localAddressHint') }}
                </span>
              </label>
            </div>
          </template>
        </fieldset>
        <label class="mb-4 block min-w-0 text-sm text-gray-700 dark:text-gray-300">
          {{ t('admin.backup.imageStorage.maxDownloadMiB') }}
          <input
            v-model.number="imageDownloadLimitMiB"
            data-testid="image-storage-max-download-mib"
            type="number"
            min="1"
            step="1"
            class="input mt-1 w-full min-w-0"
          />
          <span class="mt-1 block text-xs text-gray-500 dark:text-gray-400">{{ t('admin.backup.imageStorage.maxDownloadHint') }}</span>
        </label>
        <section class="my-5 border-y border-gray-200 py-4 dark:border-gray-700" data-testid="video-storage-section">
          <h4 class="text-sm font-semibold text-gray-900 dark:text-white">
            {{ t('admin.backup.imageStorage.videoTitle') }}
          </h4>
          <p class="mt-2 text-sm text-gray-600 dark:text-gray-300" data-testid="video-storage-description">
            {{ t('admin.backup.imageStorage.videoDescription') }}
          </p>
          <p v-if="imageStorageLoaded" class="mt-2 text-sm text-gray-700 dark:text-gray-300" data-testid="video-storage-saved-state">
            {{ t(savedImageStorageForm?.video_storage_enabled ? 'admin.backup.imageStorage.videoSavedOn' : 'admin.backup.imageStorage.videoSavedOff') }}
          </p>
          <p v-else class="mt-2 text-sm text-gray-500 dark:text-gray-400" data-testid="video-storage-load-state">
            {{ t('admin.backup.imageStorage.videoNotLoaded') }}
          </p>
          <div class="mt-3 flex flex-wrap gap-2" role="group" :aria-label="t('admin.backup.imageStorage.videoTitle')">
            <button type="button" data-testid="video-storage-no-archive"
              :class="['btn btn-sm', !imageStorageForm.video_storage_enabled ? 'btn-primary' : 'btn-secondary']"
              :aria-pressed="!imageStorageForm.video_storage_enabled" :disabled="!imageStorageLoaded || savingImageStorage"
              @click="imageStorageForm.video_storage_enabled = false">
              {{ t('admin.backup.imageStorage.videoNoArchive') }}
            </button>
            <button type="button" data-testid="video-storage-archive-s3"
              :class="['btn btn-sm', imageStorageForm.video_storage_enabled ? 'btn-primary' : 'btn-secondary']"
              :aria-pressed="imageStorageForm.video_storage_enabled" :disabled="!imageStorageLoaded || savingImageStorage"
              @click="imageStorageForm.video_storage_enabled = true">
              {{ t('admin.backup.imageStorage.videoArchiveS3') }}
            </button>
          </div>
          <p class="mt-2 text-sm text-gray-600 dark:text-gray-300" data-testid="video-storage-draft">
            {{ t('admin.backup.imageStorage.videoSaveHint') }}
            <span v-if="imageStorageLoaded && imageStorageForm.video_storage_enabled !== savedImageStorageForm?.video_storage_enabled"
              class="font-medium text-amber-700 dark:text-amber-400" data-testid="video-storage-unsaved">
              {{ t('admin.backup.imageStorage.videoUnsaved') }}
            </span>
          </p>
          <div class="mt-3 space-y-2 break-words text-sm text-gray-600 dark:text-gray-300">
            <p>{{ t('admin.backup.imageStorage.videoRequirements') }}</p>
            <p>{{ t('admin.backup.imageStorage.videoReloadNotice') }}</p>
            <p v-if="imageStorageForm.public_base_url?.trim()" class="text-amber-700 dark:text-amber-400" data-testid="video-storage-public-warning">{{ t('admin.backup.imageStorage.videoPublicWarning') }}</p>
          </div>
        </section>
        <h4 class="text-sm font-semibold text-gray-900 dark:text-white">{{ t('admin.backup.imageStorage.s3ConnectionTitle') }}</h4>
        <p class="mb-2 mt-2 text-sm text-gray-600 dark:text-gray-300">{{ t('admin.backup.imageStorage.s3Usage') }}</p>

        <label class="inline-flex min-w-0 items-center gap-2 text-sm text-gray-700 dark:text-gray-300">
          <input v-model="imageStorageForm.reuse_backup_s3" type="checkbox" />
          <span>{{ t('admin.backup.imageStorage.reuseBackupS3') }}</span>
        </label>

        <div class="mt-3 grid min-w-0 grid-cols-1 gap-3 md:grid-cols-2">
          <div class="min-w-0">
            <label class="mb-1 block text-xs font-medium text-gray-600 dark:text-gray-400">{{ t('admin.backup.imageStorage.bucket') }}</label>
            <input v-model="imageStorageForm.bucket" data-testid="media-storage-bucket" class="input w-full min-w-0" :placeholder="imageStorageForm.reuse_backup_s3 ? t('admin.backup.imageStorage.bucketInherited') : ''" />
          </div>
          <div class="min-w-0">
            <label class="mb-1 block text-xs font-medium text-gray-600 dark:text-gray-400">{{ t('admin.backup.imageStorage.prefix') }}</label>
            <input v-model="imageStorageForm.prefix" class="input w-full min-w-0" placeholder="images/" />
          </div>

          <template v-if="!imageStorageForm.reuse_backup_s3">
            <div class="min-w-0">
              <label class="mb-1 block text-xs font-medium text-gray-600 dark:text-gray-400">{{ t('admin.backup.s3.endpoint') }}</label>
              <input v-model="imageStorageForm.endpoint" class="input w-full min-w-0" placeholder="https://<account_id>.r2.cloudflarestorage.com" />
            </div>
            <div class="min-w-0">
              <label class="mb-1 block text-xs font-medium text-gray-600 dark:text-gray-400">{{ t('admin.backup.s3.region') }}</label>
              <input v-model="imageStorageForm.region" class="input w-full min-w-0" placeholder="auto" />
            </div>
            <div class="min-w-0">
              <label class="mb-1 block text-xs font-medium text-gray-600 dark:text-gray-400">{{ t('admin.backup.s3.accessKeyId') }}</label>
              <input v-model="imageStorageForm.access_key_id" class="input w-full min-w-0" />
            </div>
            <div class="min-w-0">
              <label class="mb-1 block text-xs font-medium text-gray-600 dark:text-gray-400">{{ t('admin.backup.s3.secretAccessKey') }}</label>
              <input v-model="imageStorageForm.secret_access_key" type="password" class="input w-full min-w-0" :placeholder="imageStorageSecretConfigured ? t('admin.backup.s3.secretConfigured') : ''" />
            </div>
            <label class="inline-flex min-w-0 items-center gap-2 text-sm text-gray-700 dark:text-gray-300 md:col-span-2">
              <input v-model="imageStorageForm.force_path_style" type="checkbox" />
              <span>{{ t('admin.backup.s3.forcePathStyle') }}</span>
            </label>
          </template>

          <div class="min-w-0">
            <label class="mb-1 block text-xs font-medium text-gray-600 dark:text-gray-400">{{ t('admin.backup.imageStorage.publicBaseUrl') }}</label>
            <input v-model="imageStorageForm.public_base_url" data-testid="image-storage-public-url" class="input w-full min-w-0" :placeholder="t('admin.backup.imageStorage.publicBaseUrlPlaceholder')" />
          </div>
          <div class="min-w-0">
            <label class="mb-1 block text-xs font-medium text-gray-600 dark:text-gray-400">{{ t('admin.backup.imageStorage.presignExpiryHours') }}</label>
            <input v-model.number="imageStorageForm.presign_expiry_hours" type="number" min="1" class="input w-full min-w-0" />
          </div>
        </div>

        <div class="mt-4 flex flex-wrap gap-2">
          <button type="button" class="btn btn-secondary btn-sm" :disabled="testingImageStorage || !imageStorageLoaded" @click="testImageStorage">
            {{ testingImageStorage ? t('common.loading') : t('admin.backup.imageStorage.testS3') }}
          </button>
          <button type="button" class="btn btn-primary btn-sm" data-testid="media-storage-save" :disabled="savingImageStorage || !imageStorageLoaded" @click="saveImageStorageConfig">
            {{ savingImageStorage ? t('common.loading') : t('admin.backup.imageStorage.saveMediaSettings') }}
          </button>
          <button v-if="imageStorageLoadFailed" type="button" class="btn btn-secondary btn-sm" @click="loadImageStorageConfig">
            {{ t('admin.backup.imageStorage.reload') }}
          </button>
        </div>
        <!-- Reference media uploads, using the same saved S3 connection -->
        <section class="mt-5 border-t border-gray-200 pt-4 min-w-0 dark:border-gray-700" data-testid="reference-media-card">
          <h4 class="text-sm font-semibold text-gray-900 dark:text-white">{{ t('admin.backup.referenceMedia.title') }}</h4>
          <p class="mt-1 text-sm text-gray-500 dark:text-gray-400">{{ t('admin.backup.referenceMedia.description') }}</p>
          <p class="my-2 text-sm text-gray-600 dark:text-gray-300">{{ t('admin.backup.referenceMedia.hint') }}</p>
          <p v-if="referenceMediaLoadFailed" role="alert" class="mb-2 text-sm text-red-600 dark:text-red-400">{{ t('admin.backup.referenceMedia.loadFailed') }}</p>
          <fieldset :disabled="!referenceMediaLoaded || savingReferenceMedia || testingReferenceMedia" class="min-w-0">
            <label class="inline-flex items-center gap-2 text-sm text-gray-700 dark:text-gray-300">
              <input v-model="referenceMediaForm.enabled" type="checkbox" data-testid="reference-media-enabled" />
              {{ t('admin.backup.referenceMedia.enabled') }}
            </label>
            <div class="mt-3 grid grid-cols-1 gap-3 md:grid-cols-2">
              <label v-for="field in referenceMediaLimitFields" :key="field" class="min-w-0 text-xs font-medium text-gray-600 dark:text-gray-400">
                {{ t('admin.backup.referenceMedia.' + field) }}
                <input v-if="isReferenceMediaByteField(field)" :value="referenceMediaForm[field]" @input="referenceMediaForm[field] = ($event.target as HTMLInputElement).value" :data-testid="'reference-media-' + field" type="number" min="0.000001" step="0.000001" class="input mt-1 w-full min-w-0" />
                <input v-else v-model.number="referenceMediaForm[field]" :data-testid="'reference-media-' + field" type="number" min="1" step="1" class="input mt-1 w-full min-w-0" />
              </label>
            </div>
          </fieldset>
          <p class="mt-3 text-sm text-gray-600 dark:text-gray-300">{{ t('admin.backup.referenceMedia.fixedLimits') }}</p>
          <div v-if="referenceMediaUsage" class="mt-3 rounded-lg bg-gray-50 p-3 text-sm text-gray-700 dark:bg-dark-800 dark:text-gray-300" data-testid="reference-media-usage">
            {{ t('admin.backup.referenceMedia.usage', { bytes: formatBytes(referenceMediaUsage.site_bytes, 2, 1000), items: referenceMediaUsage.site_items, batches: referenceMediaUsage.active_batches }) }}
            <br />{{ t('admin.backup.referenceMedia.confirmed', { bytes: formatBytes(referenceMediaUsage.confirmed_bytes, 2, 1000), items: referenceMediaUsage.confirmed_items, anomalies: referenceMediaUsage.anomaly_batches }) }}
          </div>
          <p v-if="referenceMediaConnection" role="status" class="mt-3 text-sm text-gray-600 dark:text-gray-300">{{ referenceMediaConnection }}</p>
          <div class="mt-4 flex flex-wrap gap-2">
            <button type="button" class="btn btn-secondary btn-sm" :disabled="!referenceMediaLoaded || testingReferenceMedia || savingReferenceMedia" @click="testReferenceMedia">{{ testingReferenceMedia ? t('common.loading') : t('admin.backup.referenceMedia.testConnection') }}</button>
            <button type="button" class="btn btn-primary btn-sm" data-testid="reference-media-save" :disabled="!referenceMediaLoaded || !referenceMediaLimitsValid || savingReferenceMedia || testingReferenceMedia" @click="saveReferenceMedia">{{ savingReferenceMedia ? t('common.loading') : t('common.save') }}</button>
            <button type="button" class="btn btn-secondary btn-sm" :disabled="loadingReferenceMedia || savingReferenceMedia || testingReferenceMedia" @click="loadReferenceMedia">{{ t('admin.backup.imageStorage.reload') }}</button>
          </div>
        </section>
      </div>

      <!-- Schedule Config -->
      <div class="card p-6" data-testid="backup-schedule">
        <div class="mb-4">
          <h3 class="text-base font-semibold text-gray-900 dark:text-white">
            {{ t('admin.backup.schedule.title') }}
          </h3>
          <p class="mt-1 text-sm text-gray-500 dark:text-gray-400">
            {{ t('admin.backup.schedule.description') }}
          </p>
        </div>
        <div class="grid grid-cols-1 gap-3 md:grid-cols-2">
          <label class="inline-flex items-center gap-2 text-sm text-gray-700 dark:text-gray-300 md:col-span-2">
            <input v-model="scheduleForm.enabled" type="checkbox" />
            <span>{{ t('admin.backup.schedule.enabled') }}</span>
          </label>
          <div>
            <label class="mb-1 block text-xs font-medium text-gray-600 dark:text-gray-400">{{ t('admin.backup.schedule.cronExpr') }}</label>
            <input v-model="scheduleForm.cron_expr" class="input w-full" placeholder="0 2 * * *" />
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">{{ t('admin.backup.schedule.cronHint') }}</p>
          </div>
          <h4 class="mt-2 text-sm font-medium text-gray-900 dark:text-white md:col-span-2">{{ t('admin.backup.schedule.ordinaryRetention') }}</h4>
          <div>
            <label class="mb-1 block text-xs font-medium text-gray-600 dark:text-gray-400">{{ t('admin.backup.schedule.retainDays') }}</label>
            <input v-model.number="scheduleForm.retain_days" data-testid="backup-retain-days" type="number" min="0" step="1" class="input w-full" />
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">{{ t('admin.backup.schedule.retainDaysHint') }}</p>
          </div>
          <div>
            <label class="mb-1 block text-xs font-medium text-gray-600 dark:text-gray-400">{{ t('admin.backup.schedule.retainCount') }}</label>
            <input v-model.number="scheduleForm.retain_count" data-testid="backup-retain-count" type="number" min="0" step="1" class="input w-full" />
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">{{ t('admin.backup.schedule.retainCountHint') }}</p>
          </div>
        </div>
        <p class="mt-2 text-xs text-gray-500 dark:text-gray-400">{{ t('admin.backup.schedule.ordinaryHint') }}</p>
        <BackupArchiveSettings v-model="archiveForm" />
        <p v-if="scheduleValidationError" class="mt-3 text-sm text-red-600 dark:text-red-400" role="alert">{{ scheduleValidationError }}</p>
        <div class="mt-4 rounded-lg bg-gray-50 p-3 text-sm text-gray-700 dark:bg-dark-800 dark:text-gray-300" aria-live="polite">
          <p class="font-medium">{{ t('admin.backup.schedule.preview') }}</p>
          <p>{{ retentionPreview }}</p>
        </div>
        <div class="mt-4">
          <button type="button" class="btn btn-primary btn-sm" :disabled="savingSchedule || !!scheduleValidationError" @click="saveSchedule">
            {{ savingSchedule ? t('common.loading') : t('common.save') }}
          </button>
        </div>
      </div>

      <!-- Backup Operations -->
      <div class="card p-6">
        <div class="mb-4 flex flex-wrap items-center justify-between gap-3">
          <div>
            <h3 class="text-base font-semibold text-gray-900 dark:text-white">
              {{ t('admin.backup.operations.title') }}
            </h3>
            <p class="mt-1 text-sm text-gray-500 dark:text-gray-400">
              {{ t('admin.backup.operations.description') }}
            </p>
          </div>
          <div class="flex flex-wrap items-center gap-2">
            <div class="flex items-center gap-1">
              <label class="text-xs text-gray-600 dark:text-gray-400">{{ t('admin.backup.operations.expireDays') }}</label>
              <input v-model.number="manualExpireDays" type="number" min="0" class="input w-20 text-xs" />
            </div>
            <button type="button" class="btn btn-primary btn-sm" :disabled="creatingBackup" @click="createBackup">
              {{ creatingBackup ? t('admin.backup.operations.backing') : t('admin.backup.operations.createBackup') }}
            </button>
            <button type="button" class="btn btn-secondary btn-sm" :disabled="loadingBackups" @click="loadBackups">
              {{ loadingBackups ? t('common.loading') : t('common.refresh') }}
            </button>
          </div>
        </div>

        <div class="overflow-x-auto">
          <AdminColumnTable layout-key="backup-records" class="w-full min-w-[800px] text-sm">
            <thead>
              <tr class="border-b border-gray-200 text-left text-xs uppercase tracking-wide text-gray-500 dark:border-dark-700 dark:text-gray-400">
                <th data-column-key="id" class="py-2 pr-4">ID</th>
                <th data-column-key="status" class="py-2 pr-4">{{ t('admin.backup.columns.status') }}</th>
                <th data-column-key="file" class="py-2 pr-4">{{ t('admin.backup.columns.fileName') }}</th>
                <th data-column-key="size" class="py-2 pr-4">{{ t('admin.backup.columns.size') }}</th>
                <th data-column-key="parts" class="py-2 pr-4">{{ t('admin.backup.columns.parts') }}</th>
                <th data-column-key="expires" class="py-2 pr-4">{{ t('admin.backup.columns.expiresAt') }}</th>
                <th data-column-key="trigger" class="py-2 pr-4">{{ t('admin.backup.columns.triggeredBy') }}</th>
                <th data-column-key="started" class="py-2 pr-4">{{ t('admin.backup.columns.startedAt') }}</th>
                <th data-column-key="actions" class="py-2">{{ t('admin.backup.columns.actions') }}</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="record in backups" :key="record.id" class="border-b border-gray-100 align-top dark:border-dark-800">
                <td class="py-3 pr-4 font-mono text-xs">{{ record.id }}</td>
                <td class="py-3 pr-4">
                  <span
                    class="rounded px-2 py-0.5 text-xs"
                    :class="statusClass(record.status)"
                  >
                    {{ record.status === 'running' && record.progress
                      ? t(`admin.backup.progress.${record.progress}`)
                      : t(`admin.backup.status.${record.status}`) }}
                  </span>
                </td>
                <td class="py-3 pr-4 text-xs">
                  {{ record.file_name }}
                  <span v-if="record.monthly_archive" class="ml-1 inline-block rounded bg-primary-50 px-1.5 py-0.5 text-primary-700 dark:bg-primary-900/30 dark:text-primary-300">{{ t('admin.backup.archive.badge') }}</span>
                  <div v-if="record.monthly_archive" class="mt-1 text-gray-500 dark:text-gray-400">{{ record.monthly_archive.dates.join(' / ') }}</div>
                </td>
                <td class="py-3 pr-4 text-xs">{{ formatSize(record.size_bytes) }}</td>
                <td class="py-3 pr-4 text-xs">{{ record.parts?.length || (record.status === 'running' ? '-' : 1) }}</td>
                <td class="py-3 pr-4 text-xs">
                  {{ record.monthly_archive
                    ? record.monthly_archive.retain_count === 0 ? t('admin.backup.archive.forever') : t('admin.backup.archive.retainLatest', { count: record.monthly_archive.retain_count })
                    : record.expires_at ? formatDate(record.expires_at) : t('admin.backup.neverExpire') }}
                </td>
                <td class="py-3 pr-4 text-xs">
                  {{ record.triggered_by === 'scheduled' ? t('admin.backup.trigger.scheduled') : t('admin.backup.trigger.manual') }}
                </td>
                <td class="py-3 pr-4 text-xs">{{ formatDate(record.started_at) }}</td>
                <td class="py-3 text-xs">
                  <div class="flex flex-wrap gap-1">
                    <button
                      v-if="record.status === 'completed'"
                      type="button"
                      class="btn btn-secondary btn-xs"
                      @click="downloadBackup(record.id)"
                    >
                      {{ t('admin.backup.actions.download') }}
                    </button>
                    <button
                      v-if="record.status === 'completed'"
                      type="button"
                      class="btn btn-secondary btn-xs"
                      :disabled="restoringId === record.id"
                      @click="restoreBackup(record.id)"
                    >
                      {{ restoringId === record.id ? t('common.loading') : t('admin.backup.actions.restore') }}
                    </button>
                    <button
                      v-if="record.status !== 'running'"
                      type="button"
                      class="btn btn-danger btn-xs"
                      @click="removeBackup(record.id)"
                    >
                      {{ t('common.delete') }}
                    </button>
                  </div>
                </td>
              </tr>
              <tr v-if="backups.length === 0">
                <td colspan="9" class="py-6 text-center text-sm text-gray-500 dark:text-gray-400">
                  {{ t('admin.backup.empty') }}
                </td>
              </tr>
            </tbody>
          </AdminColumnTable>
        </div>
      </div>
    </div>

    <!-- Cloudflare R2 Setup Guide Modal -->
    <teleport to="body">
      <transition name="modal">
        <div v-if="showR2Guide" class="fixed inset-0 z-50 flex items-center justify-center p-4" @mousedown.self="showR2Guide = false">
          <div class="fixed inset-0 bg-black/50" @click="showR2Guide = false"></div>
          <div class="relative max-h-[85vh] w-full max-w-2xl overflow-y-auto rounded-xl bg-white p-6 shadow-2xl dark:bg-dark-800">
            <button type="button" class="absolute right-4 top-4 text-gray-400 hover:text-gray-600 dark:hover:text-gray-200" @click="showR2Guide = false">
              <svg class="h-5 w-5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2"><path stroke-linecap="round" stroke-linejoin="round" d="M6 18L18 6M6 6l12 12" /></svg>
            </button>

            <h2 class="mb-4 text-lg font-bold text-gray-900 dark:text-white">{{ t('admin.backup.r2Guide.title') }}</h2>
            <p class="mb-4 text-sm text-gray-500 dark:text-gray-400">{{ t('admin.backup.r2Guide.intro') }}</p>

            <!-- Step 1 -->
            <div class="mb-5">
              <h3 class="mb-2 flex items-center gap-2 text-sm font-semibold text-gray-900 dark:text-white">
                <span class="flex h-6 w-6 items-center justify-center rounded-full bg-primary-100 text-xs font-bold text-primary-700 dark:bg-primary-900/40 dark:text-primary-300">1</span>
                {{ t('admin.backup.r2Guide.step1.title') }}
              </h3>
              <ol class="ml-8 list-decimal space-y-1 text-sm text-gray-600 dark:text-gray-300">
                <li>{{ t('admin.backup.r2Guide.step1.line1') }}</li>
                <li>{{ t('admin.backup.r2Guide.step1.line2') }}</li>
                <li>{{ t('admin.backup.r2Guide.step1.line3') }}</li>
              </ol>
            </div>

            <!-- Step 2 -->
            <div class="mb-5">
              <h3 class="mb-2 flex items-center gap-2 text-sm font-semibold text-gray-900 dark:text-white">
                <span class="flex h-6 w-6 items-center justify-center rounded-full bg-primary-100 text-xs font-bold text-primary-700 dark:bg-primary-900/40 dark:text-primary-300">2</span>
                {{ t('admin.backup.r2Guide.step2.title') }}
              </h3>
              <ol class="ml-8 list-decimal space-y-1 text-sm text-gray-600 dark:text-gray-300">
                <li>{{ t('admin.backup.r2Guide.step2.line1') }}</li>
                <li>{{ t('admin.backup.r2Guide.step2.line2') }}</li>
                <li>{{ t('admin.backup.r2Guide.step2.line3') }}</li>
                <li>{{ t('admin.backup.r2Guide.step2.line4') }}</li>
              </ol>
              <div class="mt-2 rounded-lg bg-amber-50 p-3 text-xs text-amber-700 dark:bg-amber-900/20 dark:text-amber-300">
                {{ t('admin.backup.r2Guide.step2.warning') }}
              </div>
            </div>

            <!-- Step 3 -->
            <div class="mb-5">
              <h3 class="mb-2 flex items-center gap-2 text-sm font-semibold text-gray-900 dark:text-white">
                <span class="flex h-6 w-6 items-center justify-center rounded-full bg-primary-100 text-xs font-bold text-primary-700 dark:bg-primary-900/40 dark:text-primary-300">3</span>
                {{ t('admin.backup.r2Guide.step3.title') }}
              </h3>
              <p class="ml-8 text-sm text-gray-600 dark:text-gray-300">{{ t('admin.backup.r2Guide.step3.desc') }}</p>
              <code class="ml-8 mt-1 block rounded bg-gray-100 px-3 py-2 text-xs text-gray-800 dark:bg-dark-700 dark:text-gray-200">https://&lt;{{ t('admin.backup.r2Guide.step3.accountId') }}&gt;.r2.cloudflarestorage.com</code>
            </div>

            <!-- Step 4: Fill form -->
            <div class="mb-5">
              <h3 class="mb-2 flex items-center gap-2 text-sm font-semibold text-gray-900 dark:text-white">
                <span class="flex h-6 w-6 items-center justify-center rounded-full bg-primary-100 text-xs font-bold text-primary-700 dark:bg-primary-900/40 dark:text-primary-300">4</span>
                {{ t('admin.backup.r2Guide.step4.title') }}
              </h3>
              <div class="ml-8 overflow-hidden rounded-lg border border-gray-200 dark:border-dark-600">
                <table class="w-full text-sm">
                  <tbody>
                    <tr v-for="(row, i) in r2ConfigRows" :key="i" class="border-b border-gray-100 dark:border-dark-700 last:border-0">
                      <td class="whitespace-nowrap bg-gray-50 px-3 py-2 font-medium text-gray-700 dark:bg-dark-700 dark:text-gray-300">{{ row.field }}</td>
                      <td class="px-3 py-2 text-gray-600 dark:text-gray-400"><code class="text-xs">{{ row.value }}</code></td>
                    </tr>
                  </tbody>
                </table>
              </div>
            </div>

            <!-- Free tier note -->
            <div class="rounded-lg bg-green-50 p-3 text-xs text-green-700 dark:bg-green-900/20 dark:text-green-300">
              {{ t('admin.backup.r2Guide.freeTier') }}
            </div>

            <div class="mt-4 text-right">
              <button type="button" class="btn btn-primary btn-sm" @click="showR2Guide = false">{{ t('common.close') }}</button>
            </div>
          </div>
        </div>
      </transition>
    </teleport>
    <!-- 分卷下载链接 -->
    <teleport to="body">
      <transition name="modal">
        <div
          v-if="downloadPartsModalOpen"
          class="fixed inset-0 z-50 flex items-center justify-center p-4"
          @mousedown.self="closeDownloadParts"
        >
          <div class="fixed inset-0 bg-black/50" @click="closeDownloadParts"></div>
          <div class="relative max-h-[85vh] w-full max-w-lg overflow-y-auto rounded-xl bg-white p-6 shadow-2xl dark:bg-dark-800">
            <button
              type="button"
              class="absolute right-4 top-4 text-gray-400 hover:text-gray-600 dark:hover:text-gray-200"
              :aria-label="t('common.close')"
              @click="closeDownloadParts"
            >
              <svg class="h-5 w-5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2"><path stroke-linecap="round" stroke-linejoin="round" d="M6 18L18 6M6 6l12 12" /></svg>
            </button>
            <h2 class="mb-1 text-lg font-bold text-gray-900 dark:text-white">{{ t('admin.backup.actions.downloadParts') }}</h2>
            <p class="mb-4 text-sm text-gray-500 dark:text-gray-400">{{ t('admin.backup.actions.downloadPartsHint') }}</p>
            <div class="space-y-2">
              <div
                v-for="part in downloadParts"
                :key="part.index"
                class="flex items-center justify-between gap-3 rounded-lg border border-gray-200 px-3 py-2 dark:border-dark-600"
              >
                <span class="text-sm text-gray-700 dark:text-gray-300">
                  {{ t('admin.backup.actions.partLabel', { index: part.index }) }}
                  <span class="ml-2 text-xs text-gray-500 dark:text-gray-400">{{ formatSize(part.size_bytes) }}</span>
                </span>
                <a :href="part.url" class="btn btn-secondary btn-xs" rel="noopener">
                  {{ t('admin.backup.actions.download') }}
                </a>
              </div>
            </div>
            <div class="mt-4 text-right">
              <button type="button" class="btn btn-primary btn-sm" @click="closeDownloadParts">{{ t('common.close') }}</button>
            </div>
          </div>
        </div>
      </transition>
    </teleport>
    <TotpStepUpDialog :controller="backupStepUp" />
</template>

<script setup lang="ts">
import AdminColumnTable from '@/components/common/AdminColumnTable.vue'
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { adminAPI } from '@/api'
import { useAppStore } from '@/stores'
import type {
  BackupS3Config,
  BackupScheduleConfig,
  BackupMonthlyArchiveConfig,
  BackupRecord,
  BackupDownloadPart,
  ImageStorageConfig,
  ImageStorageConfigUpdate,
  ImageStorageSelection,
  ReferenceMediaConfig,
  ReferenceMediaUsage,
} from '@/api/admin/backup'
import { useStepUp, isStepUpBlocked, isStepUpCancelled, stepUpBlockReason } from '@/composables/useStepUp'
import TotpStepUpDialog from '@/components/auth/TotpStepUpDialog.vue'
import BackupArchiveSettings from '@/components/admin/BackupArchiveSettings.vue'
import { formatBytes } from '@/utils/format'

const { t } = useI18n()
const appStore = useAppStore()
const backupStepUp = useStepUp()

// 敏感操作被 2FA 门控拦截时的统一提示。
function reportStepUpBlocked(error: unknown): boolean {
  if (!isStepUpBlocked(error)) return false
  appStore.showError(
    stepUpBlockReason(error) === 'STEP_UP_ADMIN_API_KEY_FORBIDDEN'
      ? t('stepUp.adminApiKeyForbidden')
      : t('stepUp.notEnabled')
  )
  return true
}

// S3 config
const s3Form = ref<BackupS3Config>({
  endpoint: '',
  region: 'auto',
  bucket: '',
  access_key_id: '',
  secret_access_key: '',
  prefix: 'backups/',
  force_path_style: false,
})
const s3SecretConfigured = ref(false)
const savingS3 = ref(false)
const testingS3 = ref(false)

// Image and video object storage. Shares the S3 client with backups, so the default is
// to reuse the credentials configured above and only differ by prefix.
const imageStorageForm = ref<ImageStorageConfig>({
  enabled: false,
  video_storage_enabled: false,
  reuse_backup_s3: true,
  bucket: '',
  prefix: 'images/',
  public_base_url: '',
  presign_expiry_hours: 24,
  max_download_bytes: 209715200,
  endpoint: '',
  region: 'auto',
  access_key_id: '',
  secret_access_key: '',
  force_path_style: false,
})
const imageDownloadLimitMiB = computed({
  get: () => imageStorageForm.value.max_download_bytes / (1024 * 1024),
  set: (value: number) => {
    if (Number.isFinite(value) && value > 0) {
      imageStorageForm.value.max_download_bytes = Math.round(value * 1024 * 1024)
    }
  },
})

const imageStorageSelection = ref<ImageStorageSelection | null>(null)
const imageStorageLoaded = ref(false)
const imageStorageLoadFailed = ref(false)
let savedImageStorageForm: ImageStorageConfig | undefined
let savedImageStorageSelection: ImageStorageSelection | null = null
let initialLocalDownloadAddress = ''
const imageStorageSecretConfigured = ref(false)
const savingImageStorage = ref(false)
const testingImageStorage = ref(false)

// Schedule config
const scheduleForm = ref<BackupScheduleConfig>({
  enabled: false,
  cron_expr: '0 2 * * *',
  retain_days: 14,
  retain_count: 10,
})
const savingSchedule = ref(false)
const archiveForm = ref<BackupMonthlyArchiveConfig>({ enabled: false, days: [1], include_month_end: false, retain_count: 0 })
// Disabling hides the archive parameters, so a save while disabled keeps the
// persisted parameters and only turns the rule off.
const savedArchive = ref<BackupMonthlyArchiveConfig>(cloneArchive(archiveForm.value))
const archivePayload = computed<BackupMonthlyArchiveConfig>(() =>
  archiveForm.value.enabled ? cloneArchive(archiveForm.value) : { ...cloneArchive(savedArchive.value), enabled: false },
)
function cloneArchive(config: BackupMonthlyArchiveConfig): BackupMonthlyArchiveConfig {
  return { ...config, days: [...config.days] }
}
const scheduleValidationError = computed(() => {
  const counts = [scheduleForm.value.retain_days, scheduleForm.value.retain_count]
  if (archiveForm.value.enabled) counts.push(archiveForm.value.retain_count)
  if (!counts.every(value => Number.isSafeInteger(value) && value >= 0)) {
    return t('admin.backup.archive.invalidRetention')
  }
  if (archiveForm.value.enabled && !archiveForm.value.days.length && !archiveForm.value.include_month_end) {
    return t('admin.backup.archive.selectDates')
  }
  return ''
})
const retentionPreview = computed(() => {
  if (scheduleValidationError.value) return scheduleValidationError.value
  const { retain_days: days, retain_count: count } = scheduleForm.value
  const ordinary = days > 0 && count > 0
    ? t('admin.backup.schedule.previewBoth', { days, count })
    : days > 0 ? t('admin.backup.schedule.previewDays', { days })
      : count > 0 ? t('admin.backup.schedule.previewCount', { count }) : t('admin.backup.schedule.previewUnlimited')
  if (!archiveForm.value.enabled) return ordinary
  const dates = [
    ...[...archiveForm.value.days].sort((a, b) => a - b).map(day => t('admin.backup.archive.day', { day })),
    ...(archiveForm.value.include_month_end ? [t('admin.backup.archive.monthEnd')] : []),
  ].join(', ')
  const retention = archiveForm.value.retain_count === 0 ? t('admin.backup.archive.forever') : t('admin.backup.archive.retainLatest', { count: archiveForm.value.retain_count })
  return `${ordinary} ${t('admin.backup.archive.preview', { dates, retention })}`
})

// Backups
const backups = ref<BackupRecord[]>([])
const loadingBackups = ref(false)
const creatingBackup = ref(false)
const restoringId = ref('')
const manualExpireDays = ref(14)
const downloadParts = ref<BackupDownloadPart[]>([])
const downloadPartsModalOpen = ref(false)

// Polling
const pollingTimer = ref<ReturnType<typeof setInterval> | null>(null)
const restoringPollingTimer = ref<ReturnType<typeof setInterval> | null>(null)
const MAX_POLL_COUNT = 900
let disposed = false

function updateRecordInList(updated: BackupRecord) {
  const idx = backups.value.findIndex(r => r.id === updated.id)
  if (idx >= 0) {
    backups.value[idx] = updated
  }
}

function startPolling(backupId: string) {
  if (disposed) return
  stopPolling()
  let count = 0
  pollingTimer.value = setInterval(async () => {
    if (count++ >= MAX_POLL_COUNT) {
      stopPolling()
      creatingBackup.value = false
      appStore.showWarning(t('admin.backup.operations.backupRunning'))
      return
    }
    try {
      const record = await adminAPI.backup.getBackup(backupId)
      updateRecordInList(record)
      if (record.status === 'completed' || record.status === 'failed') {
        stopPolling()
        creatingBackup.value = false
        if (record.status === 'completed') {
          appStore.showSuccess(t('admin.backup.operations.backupCreated'))
        } else {
          appStore.showError(record.error_message || t('admin.backup.operations.backupFailed'))
        }
        await loadBackups()
      }
    } catch {
      // 轮询失败时不中断
    }
  }, 2000)
}

function stopPolling() {
  if (pollingTimer.value) {
    clearInterval(pollingTimer.value)
    pollingTimer.value = null
  }
}

function startRestorePolling(backupId: string) {
  if (disposed) return
  stopRestorePolling()
  let count = 0
  restoringPollingTimer.value = setInterval(async () => {
    if (count++ >= MAX_POLL_COUNT) {
      stopRestorePolling()
      restoringId.value = ''
      appStore.showWarning(t('admin.backup.operations.restoreRunning'))
      return
    }
    try {
      const record = await adminAPI.backup.getBackup(backupId)
      updateRecordInList(record)
      if (record.restore_status === 'completed' || record.restore_status === 'failed') {
        stopRestorePolling()
        restoringId.value = ''
        if (record.restore_status === 'completed') {
          appStore.showSuccess(t('admin.backup.actions.restoreSuccess'))
        } else {
          appStore.showError(record.restore_error || t('admin.backup.operations.restoreFailed'))
        }
        await loadBackups()
      }
    } catch {
      // 轮询失败时不中断
    }
  }, 2000)
}

function stopRestorePolling() {
  if (restoringPollingTimer.value) {
    clearInterval(restoringPollingTimer.value)
    restoringPollingTimer.value = null
  }
}

function handleVisibilityChange() {
  if (document.hidden) {
    stopPolling()
    stopRestorePolling()
  } else {
    // 标签页恢复时刷新列表，检查是否仍有活跃操作
    loadBackups().then(() => {
      const running = backups.value.find(r => r.status === 'running')
      if (running) {
        creatingBackup.value = true
        startPolling(running.id)
      }
      const restoring = backups.value.find(r => r.restore_status === 'running')
      if (restoring) {
        restoringId.value = restoring.id
        startRestorePolling(restoring.id)
      }
    })
  }
}

// R2 guide
const showR2Guide = ref(false)
const r2ConfigRows = computed(() => [
  { field: t('admin.backup.s3.endpoint'), value: 'https://<account_id>.r2.cloudflarestorage.com' },
  { field: t('admin.backup.s3.region'), value: 'auto' },
  { field: t('admin.backup.s3.bucket'), value: t('admin.backup.r2Guide.step4.bucketValue') },
  { field: t('admin.backup.s3.prefix'), value: 'backups/' },
  { field: 'Access Key ID', value: t('admin.backup.r2Guide.step4.fromStep2') },
  { field: 'Secret Access Key', value: t('admin.backup.r2Guide.step4.fromStep2') },
  { field: t('admin.backup.s3.forcePathStyle'), value: t('admin.backup.r2Guide.step4.unchecked') },
])

async function loadS3Config() {
  try {
    const cfg = await adminAPI.backup.getS3Config()
    s3Form.value = {
      endpoint: cfg.endpoint || '',
      region: cfg.region || 'auto',
      bucket: cfg.bucket || '',
      access_key_id: cfg.access_key_id || '',
      secret_access_key: '',
      prefix: cfg.prefix || 'backups/',
      force_path_style: cfg.force_path_style,
    }
    s3SecretConfigured.value = Boolean(cfg.access_key_id)
  } catch (error) {
    appStore.showError((error as { message?: string })?.message || t('errors.networkError'))
  }
}

async function saveS3Config() {
  savingS3.value = true
  try {
    await backupStepUp.run(() => adminAPI.backup.updateS3Config(s3Form.value))
    appStore.showSuccess(t('admin.backup.s3.saved'))
    await loadS3Config()
  } catch (error) {
    if (isStepUpCancelled(error)) {
      savingS3.value = false
      return
    }
    appStore.showError((error as { message?: string })?.message || t('errors.networkError'))
  } finally {
    savingS3.value = false
  }
}

function suggestedImageDownloadOrigin(): string {
  for (const value of [appStore.apiBaseUrl, window.location.origin]) {
    const candidate = value?.trim()
    if (!candidate || !/^https:\/\/[^/?#]+\/?$/i.test(candidate)) continue
    try {
      const url = new URL(candidate)
      const hostname = url.hostname.replace(/\.$/, '')
      const validHost = hostname.startsWith('[') || (
        hostname.length <= 253 && hostname.split('.').every(label => /^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$/i.test(label))
      )
      if (validHost && url.protocol === 'https:' && url.port !== '0' && !url.username && !url.password && url.pathname === '/') {
        return url.origin
      }
    } catch {
      // An invalid suggestion leaves the editable address empty.
    }
  }
  return ''
}


const referenceMediaByteFields = ['max_video_bytes', 'max_audio_bytes', 'max_batch_bytes', 'max_user_bytes', 'max_site_bytes'] as const
const referenceMediaLimitFields = [...referenceMediaByteFields, 'max_user_items', 'max_site_items'] as const
type ReferenceMediaByteField = typeof referenceMediaByteFields[number]
type ReferenceMediaLimitField = typeof referenceMediaLimitFields[number]
type ReferenceMediaForm = Omit<ReferenceMediaConfig, ReferenceMediaByteField> & Record<ReferenceMediaByteField, string>

function isReferenceMediaByteField(field: ReferenceMediaLimitField): field is ReferenceMediaByteField {
  return referenceMediaByteFields.some(byteField => byteField === field)
}

const referenceMediaForm = ref<ReferenceMediaForm>(referenceMediaPolicy({
  revision: 0,
  enabled: false,
  max_video_bytes: 220000000, max_audio_bytes: 60000000, max_batch_bytes: 3000000000,
  max_user_bytes: 4000000000, max_site_bytes: 8000000000, max_user_items: 60, max_site_items: 1000,
}))
const referenceMediaUsage = ref<ReferenceMediaUsage>()
const referenceMediaLoaded = ref(false)
const referenceMediaLoadFailed = ref(false)
const loadingReferenceMedia = ref(false)
const savingReferenceMedia = ref(false)
const testingReferenceMedia = ref(false)
const referenceMediaConnection = ref('')
watch(() => [imageStorageForm.value.endpoint, imageStorageForm.value.region, imageStorageForm.value.bucket,
  imageStorageForm.value.prefix, imageStorageForm.value.access_key_id, imageStorageForm.value.secret_access_key,
  imageStorageForm.value.force_path_style, imageStorageForm.value.reuse_backup_s3,
  s3Form.value.endpoint, s3Form.value.region, s3Form.value.bucket, s3Form.value.access_key_id,
  s3Form.value.secret_access_key, s3Form.value.force_path_style,
], () => { referenceMediaConnection.value = '' })

// Keep exact decimal MB text so even a single byte survives an edit/save round
// trip. Converting through a floating-point MB value can lose bytes near the limit.
function referenceMediaBytesToMB(bytes: number): string {
  const digits = String(bytes).padStart(7, '0')
  const fraction = digits.slice(-6).replace(/0+$/, '')
  return digits.slice(0, -6) + (fraction ? '.' + fraction : '')
}

function referenceMediaMBToBytes(value: string): number {
  const match = /^(\d*)(?:\.(\d{0,6}))?$/.exec(value)
  const bytes = match ? Number(match[1] + (match[2] ?? '').padEnd(6, '0')) : 0
  return Number.isSafeInteger(bytes) ? bytes : 0
}

// Keep only upload policy fields, including when an older server returns its
// former connection fields. Credentials must never be copied to this form.
function referenceMediaPolicy(config: ReferenceMediaConfig): ReferenceMediaForm {
  return {
    revision: config.revision, enabled: config.enabled,
    max_video_bytes: referenceMediaBytesToMB(config.max_video_bytes),
    max_audio_bytes: referenceMediaBytesToMB(config.max_audio_bytes),
    max_batch_bytes: referenceMediaBytesToMB(config.max_batch_bytes),
    max_user_bytes: referenceMediaBytesToMB(config.max_user_bytes),
    max_site_bytes: referenceMediaBytesToMB(config.max_site_bytes),
    max_user_items: config.max_user_items, max_site_items: config.max_site_items,
  }
}

// The API and upload enforcement still use bytes, not MB.
const referenceMediaRequest = computed<ReferenceMediaConfig>(() => ({
  ...referenceMediaForm.value,
  max_video_bytes: referenceMediaMBToBytes(referenceMediaForm.value.max_video_bytes),
  max_audio_bytes: referenceMediaMBToBytes(referenceMediaForm.value.max_audio_bytes),
  max_batch_bytes: referenceMediaMBToBytes(referenceMediaForm.value.max_batch_bytes),
  max_user_bytes: referenceMediaMBToBytes(referenceMediaForm.value.max_user_bytes),
  max_site_bytes: referenceMediaMBToBytes(referenceMediaForm.value.max_site_bytes),
}))
const referenceMediaLimitsValid = computed(() => referenceMediaLimitFields.every(field =>
  Number.isSafeInteger(referenceMediaRequest.value[field]) && referenceMediaRequest.value[field] > 0,
))
async function loadReferenceMedia() {
  loadingReferenceMedia.value = true
  referenceMediaLoaded.value = false
  referenceMediaLoadFailed.value = false
  referenceMediaConnection.value = ''
  try {
    const view = await adminAPI.backup.getReferenceMediaConfig()
    referenceMediaForm.value = referenceMediaPolicy(view.config)
    referenceMediaUsage.value = view.usage
    referenceMediaLoaded.value = true
  } catch (error) {
    referenceMediaLoadFailed.value = true
    appStore.showError((error as { message?: string })?.message || t('errors.networkError'))
  } finally {
    loadingReferenceMedia.value = false
  }
}
async function saveReferenceMedia() {
  if (!referenceMediaLoaded.value || !referenceMediaLimitsValid.value || savingReferenceMedia.value) return
  savingReferenceMedia.value = true
  try {
    const view = await backupStepUp.run(() => adminAPI.backup.updateReferenceMediaConfig(referenceMediaRequest.value))
    referenceMediaForm.value = referenceMediaPolicy(view.config)
    referenceMediaConnection.value = ''
    appStore.showSuccess(t('admin.backup.referenceMedia.saved'))
  } catch (error) {
    if (isStepUpCancelled(error)) return
    appStore.showError((error as { message?: string })?.message || t('errors.networkError'))
  } finally {
    savingReferenceMedia.value = false
  }
}
async function testReferenceMedia() {
  if (!referenceMediaLoaded.value || testingReferenceMedia.value) return
  testingReferenceMedia.value = true
  referenceMediaConnection.value = ''
  try {
    const result = await adminAPI.backup.testReferenceMediaConnection(referenceMediaRequest.value)
    referenceMediaConnection.value = result.ok ? t('admin.backup.referenceMedia.connectionSuccess') : (result.message || t('admin.backup.s3.testFailed'))
  } catch (error) {
    referenceMediaConnection.value = (error as { message?: string })?.message || t('errors.networkError')
  } finally {
    testingReferenceMedia.value = false
  }
}

async function loadImageStorageConfig() {
  imageStorageLoaded.value = false
  imageStorageLoadFailed.value = false
  try {
    const { config, secret_configured, image_storage } = await adminAPI.backup.getImageStorageConfig()
    imageStorageForm.value = {
      ...config,
      video_storage_enabled: config.video_storage_enabled === true,
      prefix: config.prefix || 'images/',
      max_download_bytes: config.max_download_bytes || 209715200,
      region: config.region || 'auto',
      secret_access_key: '',
    }
    savedImageStorageForm = { ...imageStorageForm.value }
    savedImageStorageSelection = image_storage ? { ...image_storage } : null
    imageStorageSelection.value = image_storage
      ? { ...image_storage, local_base_url: image_storage.local_base_url || suggestedImageDownloadOrigin() }
      : null
    initialLocalDownloadAddress = imageStorageSelection.value?.local_base_url || ''
    imageStorageSecretConfigured.value = secret_configured
    imageStorageLoaded.value = true
  } catch (error) {
    imageStorageLoadFailed.value = true
    appStore.showError((error as { message?: string })?.message || t('errors.networkError'))
  }
}

async function saveImageStorageConfig() {
  if (!imageStorageLoaded.value || savingImageStorage.value) return
  savingImageStorage.value = true
  try {
    const form = imageStorageForm.value
    const selection = imageStorageSelection.value
    const previous = savedImageStorageSelection
    let input: ImageStorageConfigUpdate = form
    if (selection && previous) {
      const changes = Object.fromEntries(Object.entries(form).filter(([key, value]) =>
        value !== savedImageStorageForm?.[key as keyof ImageStorageConfig]
      ))
      const localFieldsEdited = selection.mode === 'local' && (
        selection.local_dir !== previous.local_dir || selection.local_base_url !== initialLocalDownloadAddress
      )
      const acceptingSuggestedAddress = selection.mode === 'local' && !previous.local_base_url && (
        changes.enabled === true || Object.keys(changes).length === 0
      )
      if (selection.mode !== previous.mode || localFieldsEdited || acceptingSuggestedAddress) {
        input = {
          ...changes,
          image_storage_patch: selection.mode === 'local' ? { ...selection } : { mode: 's3' },
        }
      }
    }
    await backupStepUp.run(() => adminAPI.backup.updateImageStorageConfig(input))
    appStore.showSuccess(t('admin.backup.imageStorage.saved'))
    await loadImageStorageConfig()
  } catch (error) {
    if (isStepUpCancelled(error)) return
    appStore.showError((error as { message?: string })?.message || t('errors.networkError'))
  } finally {
    savingImageStorage.value = false
  }
}

async function testImageStorage() {
  testingImageStorage.value = true
  try {
    const result = await adminAPI.backup.testImageStorageConnection(imageStorageForm.value)
    if (result.ok) {
      appStore.showSuccess(result.message || t('admin.backup.s3.testSuccess'))
    } else {
      appStore.showError(result.message || t('admin.backup.s3.testFailed'))
    }
  } catch (error) {
    appStore.showError((error as { message?: string })?.message || t('errors.networkError'))
  } finally {
    testingImageStorage.value = false
  }
}

async function testS3() {
  testingS3.value = true
  try {
    const result = await adminAPI.backup.testS3Connection(s3Form.value)
    if (result.ok) {
      appStore.showSuccess(result.message || t('admin.backup.s3.testSuccess'))
    } else {
      appStore.showError(result.message || t('admin.backup.s3.testFailed'))
    }
  } catch (error) {
    appStore.showError((error as { message?: string })?.message || t('errors.networkError'))
  } finally {
    testingS3.value = false
  }
}

async function loadSchedule() {
  try {
    const cfg = await adminAPI.backup.getSchedule()
    scheduleForm.value = {
      enabled: cfg.enabled,
      cron_expr: cfg.cron_expr || '0 2 * * *',
      retain_days: cfg.retain_days ?? 14,
      retain_count: cfg.retain_count ?? 10,
    }
    archiveForm.value = {
      enabled: cfg.monthly_archive?.enabled ?? false,
      days: cfg.monthly_archive?.days ?? [1],
      include_month_end: cfg.monthly_archive?.include_month_end ?? false,
      retain_count: cfg.monthly_archive?.retain_count ?? 0,
    }
    savedArchive.value = cloneArchive(archiveForm.value)
  } catch (error) {
    appStore.showError((error as { message?: string })?.message || t('errors.networkError'))
  }
}

async function saveSchedule() {
  if (scheduleValidationError.value) return
  savingSchedule.value = true
  try {
    const archive = archivePayload.value
    await adminAPI.backup.updateSchedule({ ...scheduleForm.value, monthly_archive: archive })
    savedArchive.value = cloneArchive(archive)
    appStore.showSuccess(t('admin.backup.schedule.saved'))
  } catch (error) {
    appStore.showError((error as { message?: string })?.message || t('errors.networkError'))
  } finally {
    savingSchedule.value = false
  }
}

async function loadBackups() {
  loadingBackups.value = true
  try {
    const result = await adminAPI.backup.listBackups()
    backups.value = result.items || []
  } catch (error) {
    appStore.showError((error as { message?: string })?.message || t('errors.networkError'))
  } finally {
    loadingBackups.value = false
  }
}

async function createBackup() {
  creatingBackup.value = true
  try {
    const record = await backupStepUp.run(() => adminAPI.backup.createBackup({ expire_days: manualExpireDays.value }))
    // 插入到列表顶部
    backups.value.unshift(record)
    startPolling(record.id)
  } catch (error: any) {
    if (isStepUpCancelled(error)) {
      creatingBackup.value = false
      return
    }
    if (reportStepUpBlocked(error)) {
      creatingBackup.value = false
      return
    }
    if (error?.response?.status === 409) {
      appStore.showWarning(t('admin.backup.operations.alreadyInProgress'))
    } else {
      appStore.showError(error?.message || t('errors.networkError'))
    }
    creatingBackup.value = false
  }
}

async function downloadBackup(id: string) {
  try {
    const result = await backupStepUp.run(() => adminAPI.backup.getDownloadURL(id))
    if (result.parts && result.parts.length > 0) {
      downloadParts.value = result.parts
      downloadPartsModalOpen.value = true
      return
    }
    if (!result.url) {
      throw new Error(t('admin.backup.actions.downloadFailed'))
    }
    // 预签名 URL 带 attachment disposition，同页 anchor 导航直接触发下载；
    // 不用 window.open：step-up 弹窗 await 会耗尽瞬态用户激活，新标签页会被浏览器拦截。
    const link = document.createElement('a')
    link.href = result.url
    link.rel = 'noopener'
    link.click()
  } catch (error) {
    if (isStepUpCancelled(error)) return
    if (reportStepUpBlocked(error)) return
    appStore.showError((error as { message?: string })?.message || t('errors.networkError'))
  }
}

function closeDownloadParts() {
  downloadPartsModalOpen.value = false
  downloadParts.value = []
}

async function restoreBackup(id: string) {
  if (!window.confirm(t('admin.backup.actions.restoreConfirm'))) return
  const password = window.prompt(t('admin.backup.actions.restorePasswordPrompt'))
  if (!password) return
  restoringId.value = id
  try {
    const record = await backupStepUp.run(() => adminAPI.backup.restoreBackup(id, password))
    updateRecordInList(record)
    startRestorePolling(id)
  } catch (error: any) {
    restoringId.value = ''
    if (isStepUpCancelled(error)) return
    if (reportStepUpBlocked(error)) return
    // apiClient 拦截器把 HTTP 错误归一化为顶层 { status } 平面对象（无 response 字段）
    if (error?.status === 409 || error?.response?.status === 409) {
      appStore.showWarning(t('admin.backup.operations.restoreRunning'))
    } else {
      appStore.showError(error?.message || t('errors.networkError'))
    }
  }
}

async function removeBackup(id: string) {
  const archived = !!backups.value.find(record => record.id === id)?.monthly_archive
  if (!window.confirm(t(archived ? 'admin.backup.archive.deleteConfirm' : 'admin.backup.actions.deleteConfirm'))) return
  try {
    await adminAPI.backup.deleteBackup(id, archived)
    appStore.showSuccess(t('admin.backup.actions.deleted'))
    await loadBackups()
  } catch (error) {
    appStore.showError((error as { message?: string })?.message || t('errors.networkError'))
  }
}

function statusClass(status: string): string {
  switch (status) {
    case 'completed':
      return 'bg-green-100 text-green-700 dark:bg-green-900/30 dark:text-green-300'
    case 'running':
      return 'bg-blue-100 text-blue-700 dark:bg-blue-900/30 dark:text-blue-300'
    case 'failed':
      return 'bg-red-100 text-red-700 dark:bg-red-900/30 dark:text-red-300'
    default:
      return 'bg-gray-100 text-gray-700 dark:bg-dark-800 dark:text-gray-300'
  }
}

function formatSize(bytes: number): string {
  if (!bytes || bytes <= 0) return '-'
  if (bytes < 1024) return `${bytes} B`
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`
  return `${(bytes / (1024 * 1024)).toFixed(1)} MB`
}

function formatDate(value?: string): string {
  if (!value) return '-'
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) return value
  return date.toLocaleString()
}

onMounted(async () => {
  document.addEventListener('visibilitychange', handleVisibilityChange)
  await Promise.all([loadS3Config(), loadImageStorageConfig(), loadReferenceMedia(), loadSchedule(), loadBackups()])

  // 如果有正在 running 的备份，恢复轮询
  const runningBackup = backups.value.find(r => r.status === 'running')
  if (runningBackup) {
    creatingBackup.value = true
    startPolling(runningBackup.id)
  }
  const restoringBackup = backups.value.find(r => r.restore_status === 'running')
  if (restoringBackup) {
    restoringId.value = restoringBackup.id
    startRestorePolling(restoringBackup.id)
  }
})

onBeforeUnmount(() => {
  disposed = true
  stopPolling()
  stopRestorePolling()
  document.removeEventListener('visibilitychange', handleVisibilityChange)
})
</script>

<style scoped>
.modal-enter-active,
.modal-leave-active {
  transition: opacity 0.2s ease;
}
.modal-enter-from,
.modal-leave-to {
  opacity: 0;
}
</style>
