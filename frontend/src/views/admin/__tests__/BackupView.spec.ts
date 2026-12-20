import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'

import BackupView from '../BackupView.vue'
import zhOverview from '@/i18n/locales/zh/admin/overview'
import enOverview from '@/i18n/locales/en/admin/overview'

const {
  appSettings,
  getS3Config,
  getImageStorageConfig,
  updateImageStorageConfig,
  getReferenceMediaConfig,
  updateReferenceMediaConfig,
  testReferenceMediaConnection,
  getSchedule,
  updateSchedule,
  deleteBackup,
  listBackups,
  getDownloadURL,
} = vi.hoisted(() => ({
  appSettings: { apiBaseUrl: '' },
  getS3Config: vi.fn(),
  getImageStorageConfig: vi.fn(),
  updateImageStorageConfig: vi.fn(),
  getReferenceMediaConfig: vi.fn(),
  updateReferenceMediaConfig: vi.fn(),
  testReferenceMediaConnection: vi.fn(),
  getSchedule: vi.fn(),
  updateSchedule: vi.fn(),
  deleteBackup: vi.fn(),
  listBackups: vi.fn(),
  getDownloadURL: vi.fn(),
}))

vi.mock('@/api', () => ({
  adminAPI: {
    backup: {
      getS3Config,
      updateS3Config: vi.fn(),
      testS3Connection: vi.fn(),
      getImageStorageConfig,
      updateImageStorageConfig,
      testImageStorageConnection: vi.fn(),
      getReferenceMediaConfig,
      updateReferenceMediaConfig,
      testReferenceMediaConnection,
      getSchedule,
      updateSchedule,
      createBackup: vi.fn(),
      listBackups,
      getBackup: vi.fn(),
      deleteBackup,
      getDownloadURL,
      restoreBackup: vi.fn(),
    },
  },
}))

vi.mock('@/stores', () => ({
  useAppStore: () => ({
    ...appSettings,
    showError: vi.fn(),
    showSuccess: vi.fn(),
    showWarning: vi.fn(),
  }),
}))

vi.mock('@/composables/useStepUp', () => ({
  useStepUp: () => ({ run: (fn: () => unknown) => fn() }),
  isStepUpBlocked: () => false,
  isStepUpCancelled: () => false,
  stepUpBlockReason: () => '',
}))

vi.mock('@/i18n', () => ({ i18n: {}, getLocale: () => 'zh' }))

vi.mock('vue-i18n', () => ({
  useI18n: () => ({
    t: (key: string, params?: Record<string, unknown>) => {
      const field = key.replace('admin.backup.referenceMedia.', '')
      if (field.startsWith('max_') || field === 'usage' || field === 'confirmed') {
        return zhOverview.backup.referenceMedia[field as keyof typeof zhOverview.backup.referenceMedia]
          .replace(/\{(\w+)\}/g, (_, name: string) => String(params?.[name]))
      }
      return params?.index !== undefined ? `${key}:${params.index}` : params?.day !== undefined ? `${key}:${params.day}` : key
    },
  }),
}))

const referenceMediaConfig = {
  revision: 0, enabled: false, endpoint: 'https://synthetic.r2.cloudflarestorage.com',
  region: 'auto', bucket: 'synthetic-bucket', prefix: 'reference-media', access_key_id: 'synthetic',
  force_path_style: true, max_video_bytes: 220000000, max_audio_bytes: 60000000,
  max_batch_bytes: 3000000000, max_user_bytes: 4000000000, max_site_bytes: 8000000000,
  max_user_items: 60, max_site_items: 1000,
}
const referenceMediaResponse = {
  config: referenceMediaConfig, secret_configured: true,
  usage: { site_bytes: 2800000000, site_items: 20, active_batches: 1, confirmed_bytes: 60000000, confirmed_items: 1, anomaly_batches: 0 },
}

const baseRecord = (id: string, parts?: unknown[]) => ({
  id,
  status: 'completed',
  backup_type: 'postgres',
  file_name: `${id}.sql.gz`,
  s3_key: `backups/${id}.sql.gz`,
  parts,
  size_bytes: 10,
  triggered_by: 'manual',
  started_at: '2026-08-09T00:00:00Z',
})

const wrappers: ReturnType<typeof mount>[] = []

function mountBackupView() {
  const wrapper = mount(BackupView, {
    global: {
      stubs: {
        TotpStepUpDialog: true,
      },
    },
  })
  wrappers.push(wrapper)
  return wrapper
}

describe('admin BackupView', () => {
  beforeEach(() => {
    appSettings.apiBaseUrl = ''
    getS3Config.mockResolvedValue({})
    getImageStorageConfig.mockReset().mockResolvedValue({ config: {}, secret_configured: false })
    updateImageStorageConfig.mockReset().mockResolvedValue({})
    getReferenceMediaConfig.mockReset().mockResolvedValue(referenceMediaResponse)
    updateReferenceMediaConfig.mockReset().mockResolvedValue(referenceMediaResponse)
    testReferenceMediaConnection.mockReset().mockResolvedValue({ ok: true, message: "synthetic" })
    getSchedule.mockResolvedValue({ enabled: false, cron_expr: '', retain_days: 14, retain_count: 10 })
    updateSchedule.mockReset().mockResolvedValue({})
    deleteBackup.mockReset().mockResolvedValue(undefined)
    listBackups.mockResolvedValue({ items: [] })
    getDownloadURL.mockReset()
    vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {})
  })


  it('reads and saves reference media limits within the original media settings without changing existing storage', async () => {
    const wrapper = mountBackupView()
    await flushPromises()
    const card = wrapper.get('[data-testid="reference-media-card"]')
    const expectedInputs = {
      max_video_bytes: '220', max_audio_bytes: '60', max_batch_bytes: '3000',
      max_user_bytes: '4000', max_site_bytes: '8000', max_user_items: '60', max_site_items: '1000',
    }
    for (const [field, expected] of Object.entries(expectedInputs)) {
      expect(card.get<HTMLInputElement>('[data-testid="reference-media-' + field + '"]').element.value).toBe(expected)
      if (field.endsWith('_bytes')) {
        const key = field as keyof typeof zhOverview.backup.referenceMedia
        expect(card.text()).toContain(zhOverview.backup.referenceMedia[key])
        expect(zhOverview.backup.referenceMedia[key]).toMatch(/（MB）$/)
        expect(enOverview.backup.referenceMedia[key]).toMatch(/\(MB\)$/)
      }
    }
    const usage = card.get('[data-testid="reference-media-usage"]').text()
    expect(usage).toContain('未清理预留 2.8 GB、20 份、1 批')
    expect(usage).toContain('已确认 60 MB、1 份；异常批次 0')
    expect(usage).not.toContain('GB B')
    expect(usage).not.toContain('MB B')
    expect(wrapper.get('[data-testid="media-storage-settings"]').element.contains(card.element)).toBe(true)
    expect(wrapper.get('[data-testid="image-storage-section-title"]').exists()).toBe(true)
    expect(wrapper.get('[data-testid="video-storage-section"]').exists()).toBe(true)
    for (const field of ['endpoint', 'region', 'bucket', 'prefix', 'access_key_id', 'secret']) {
      expect(card.find('[data-testid="reference-media-' + field + '"]').exists()).toBe(false)
    }
    await card.get('[data-testid="reference-media-max_video_bytes"]').setValue('221')
    updateReferenceMediaConfig.mockResolvedValueOnce({ ...referenceMediaResponse, config: { ...referenceMediaConfig, revision: 1, max_video_bytes: 222000001 } })
    await card.get('[data-testid="reference-media-save"]').trigger('click')
    await flushPromises()
    expect(updateReferenceMediaConfig).toHaveBeenCalledTimes(1)
    expect(updateReferenceMediaConfig.mock.calls[0][0]).toEqual({
      revision: 0, enabled: false, max_video_bytes: 221000000, max_audio_bytes: 60000000,
      max_batch_bytes: 3000000000, max_user_bytes: 4000000000, max_site_bytes: 8000000000,
      max_user_items: 60, max_site_items: 1000,
    })
    for (const field of ['endpoint', 'region', 'bucket', 'prefix', 'access_key_id', 'secret_access_key', 'force_path_style']) {
      expect(updateReferenceMediaConfig.mock.calls[0][0]).not.toHaveProperty(field)
    }
    expect(updateImageStorageConfig).not.toHaveBeenCalled()
    expect(getReferenceMediaConfig).toHaveBeenCalledTimes(1)
    expect((card.get('[data-testid="reference-media-max_video_bytes"]').element as HTMLInputElement).value).toBe('222.000001')
    await card.get('[data-testid="reference-media-save"]').trigger('click')
    await flushPromises()
    expect(updateReferenceMediaConfig).toHaveBeenCalledTimes(2)
    expect(updateReferenceMediaConfig.mock.calls[1][0]).toEqual({
      revision: 1, enabled: false, max_video_bytes: 222000001, max_audio_bytes: 60000000,
      max_batch_bytes: 3000000000, max_user_bytes: 4000000000, max_site_bytes: 8000000000,
      max_user_items: 60, max_site_items: 1000,
    })
    expect(getReferenceMediaConfig).toHaveBeenCalledTimes(1)
  })
  it('preserves byte precision for fractional MB and the largest valid byte limit', async () => {
    const preciseConfig = { ...referenceMediaConfig, max_video_bytes: 220000001, max_audio_bytes: 1, max_site_bytes: Number.MAX_SAFE_INTEGER }
    getReferenceMediaConfig.mockResolvedValueOnce({ ...referenceMediaResponse, config: preciseConfig })
    updateReferenceMediaConfig.mockResolvedValueOnce({ ...referenceMediaResponse, config: { ...preciseConfig, revision: 1, max_batch_bytes: 3000500001 } })
    const wrapper = mountBackupView()
    await flushPromises()
    const card = wrapper.get('[data-testid="reference-media-card"]')
    expect(card.get<HTMLInputElement>('[data-testid="reference-media-max_video_bytes"]').element.value).toBe('220.000001')
    expect(card.get<HTMLInputElement>('[data-testid="reference-media-max_audio_bytes"]').element.value).toBe('0.000001')
    expect(card.get<HTMLInputElement>('[data-testid="reference-media-max_site_bytes"]').element.value).toBe('9007199254.740991')
    await card.get('[data-testid="reference-media-max_batch_bytes"]').setValue('3000.500001')
    await card.get('[data-testid="reference-media-save"]').trigger('click')
    await flushPromises()
    expect(updateReferenceMediaConfig).toHaveBeenCalledTimes(1)
    expect(updateReferenceMediaConfig.mock.calls[0][0]).toMatchObject({
      max_video_bytes: 220000001, max_audio_bytes: 1, max_batch_bytes: 3000500001,
      max_site_bytes: Number.MAX_SAFE_INTEGER, revision: 0,
    })
    expect(card.get<HTMLInputElement>('[data-testid="reference-media-max_batch_bytes"]').element.value).toBe('3000.500001')
  })

  it('tests the saved shared connection without writing and clears a stale result after editing', async () => {
    const wrapper = mountBackupView()
    await flushPromises()
    const card = wrapper.get('[data-testid="reference-media-card"]')
    const testButton = card.findAll('button').find(button => button.text().includes('testConnection'))
    expect(testButton).toBeDefined()
    await card.get('[data-testid="reference-media-max_video_bytes"]').setValue('220.5')
    await testButton!.trigger('click')
    await flushPromises()
    expect(testReferenceMediaConnection).toHaveBeenCalledTimes(1)
    expect(testReferenceMediaConnection.mock.calls[0][0]).toMatchObject({ max_video_bytes: 220500000, max_site_bytes: 8000000000 })
    expect(updateReferenceMediaConfig).not.toHaveBeenCalled()
    expect(card.get('[role="status"]').text()).toContain('connectionSuccess')
    await wrapper.get('[data-testid="media-storage-bucket"]').setValue('other')
    await flushPromises()
    expect(card.find('[role="status"]').exists()).toBe(false)
    testReferenceMediaConnection.mockResolvedValueOnce({ ok: false, message: 'synthetic connection error' })
    await card.get('[data-testid="reference-media-max_video_bytes"]').setValue('0.0000001')
    expect(card.get('[data-testid="reference-media-save"]').attributes('disabled')).toBeDefined()
    expect(testButton!.attributes('disabled')).toBeUndefined()
    await testButton!.trigger('click')
    await flushPromises()
    expect(testReferenceMediaConnection).toHaveBeenCalledTimes(2)
    expect(testReferenceMediaConnection.mock.calls[1][0]).toMatchObject({ max_video_bytes: 0, max_site_bytes: 8000000000 })
    expect(card.get('[role="status"]').text()).toContain('synthetic connection error')
    expect(updateReferenceMediaConfig).not.toHaveBeenCalled()
  })

  it('cannot save an unread or invalid reference media configuration', async () => {
    getReferenceMediaConfig.mockRejectedValueOnce(new Error('synthetic read failure'))
    const wrapper = mountBackupView()
    await flushPromises()
    const card = wrapper.get('[data-testid="reference-media-card"]')
    expect(card.get('[data-testid="reference-media-save"]').attributes('disabled')).toBeDefined()
    expect(card.get('[role="alert"]').text()).toContain('loadFailed')
    await card.get('[data-testid="reference-media-save"]').trigger('click')
    expect(updateReferenceMediaConfig).not.toHaveBeenCalled()
    const reload = card.findAll('button').find(button => button.text().includes('reload'))
    expect(reload).toBeDefined()
    await reload!.trigger('click')
    await flushPromises()
    expect(card.get('[data-testid="reference-media-save"]').attributes('disabled')).toBeUndefined()
    const audio = card.get('[data-testid="reference-media-max_audio_bytes"]')
    for (const invalid of ['', '0', '-1', '0.0000001', '9007199254.740992']) {
      await audio.setValue(invalid)
      expect(card.get('[data-testid="reference-media-save"]').attributes('disabled')).toBeDefined()
      await card.get('[data-testid="reference-media-save"]').trigger('click')
      expect(updateReferenceMediaConfig).not.toHaveBeenCalled()
    }
    await audio.setValue('0.000001')
    expect(card.get('[data-testid="reference-media-save"]').attributes('disabled')).toBeUndefined()
    await card.get('[data-testid="reference-media-max_user_items"]').setValue('1.5')
    expect(card.get('[data-testid="reference-media-save"]').attributes('disabled')).toBeDefined()
  })

  afterEach(() => {
    wrappers.splice(0).forEach(wrapper => wrapper.unmount())
    vi.restoreAllMocks()
    document.body.innerHTML = ''
  })

  it('edits the existing image download limit in MiB for either storage mode', async () => {
    const config = { enabled: true, max_download_bytes: 32 * 1024 * 1024 }
    const image_storage = { mode: 'local', local_dir: '/app/data/results', local_base_url: 'https://api.example.invalid' }
    getImageStorageConfig.mockResolvedValueOnce({ config, image_storage })
      .mockResolvedValueOnce({ config: { ...config, max_download_bytes: 200 * 1024 * 1024 }, image_storage })
    const view = mountBackupView()
    await flushPromises()
    const limit = view.get<HTMLInputElement>('[data-testid="image-storage-max-download-mib"]')
    expect(limit.element.value).toBe('32')
    await limit.setValue('200')
    await view.get('[data-testid="media-storage-save"]').trigger('click')
    await flushPromises()
    expect(updateImageStorageConfig).toHaveBeenCalledWith(expect.objectContaining({ enabled: true, max_download_bytes: 200 * 1024 * 1024 }))
    expect(limit.element.value).toBe('200')
  })

  it('keeps video and image switches independent, defaults legacy settings off, and saves then reloads the original config', async () => {
    const config = { enabled: false, reuse_backup_s3: false, bucket: 'fixture-bucket', prefix: 'media/',
      region: 'auto', endpoint: 'https://objects.example.invalid', access_key_id: 'fixture-id',
      public_base_url: 'https://images.example.invalid', presign_expiry_hours: 24, force_path_style: false }
    getImageStorageConfig.mockResolvedValueOnce({ config, secret_configured: true })
      .mockResolvedValueOnce({ config: { ...config, video_storage_enabled: true }, secret_configured: true })
    const view = mountBackupView()
    await flushPromises()
    const image = view.get<HTMLInputElement>('[data-testid="image-storage-enabled"]')
    const videoOn = view.get<HTMLButtonElement>('[data-testid="video-storage-archive-s3"]')
    const videoOff = view.get<HTMLButtonElement>('[data-testid="video-storage-no-archive"]')
    expect(image.element.checked).toBe(false)
    expect(videoOn.attributes('aria-pressed')).toBe('false')
    expect(videoOff.attributes('aria-pressed')).toBe('true')
    expect(view.get('[data-testid="video-storage-description"]').text()).toContain('admin.backup.imageStorage.videoDescription')
    expect(view.get('[data-testid="video-storage-public-warning"]').text()).toContain('admin.backup.imageStorage.videoPublicWarning')
    expect(view.get('[data-testid="video-storage-saved-state"]').text()).toContain('videoSavedOff')
    await videoOn.trigger('click')
    expect(view.get('[data-testid="video-storage-saved-state"]').text()).toContain('videoSavedOff')
    expect(view.find('[data-testid="video-storage-unsaved"]').exists()).toBe(true)
    expect(updateImageStorageConfig).not.toHaveBeenCalled()
    expect(image.element.checked).toBe(false)
    await view.get('[data-testid="media-storage-save"]').trigger('click')
    await flushPromises()
    expect(updateImageStorageConfig).toHaveBeenCalledWith(expect.objectContaining({ ...config, video_storage_enabled: true, secret_access_key: '' }))
    expect(getImageStorageConfig).toHaveBeenCalledTimes(2)
    expect(image.element.checked).toBe(false)
    expect(videoOn.attributes('aria-pressed')).toBe('true')
    expect(videoOff.attributes('aria-pressed')).toBe('false')
    await image.setValue(true)
    expect(view.get('[data-testid="video-storage-saved-state"]').text()).toContain('videoSavedOn')
    expect(view.find('[data-testid="video-storage-unsaved"]').exists()).toBe(false)
    await videoOff.trigger('click')
    expect(image.element.checked).toBe(true)
    expect(videoOn.attributes('aria-pressed')).toBe('false')
    expect(videoOff.attributes('aria-pressed')).toBe('true')
  })

  it('keeps the saved archive state unchanged after a failed save and does not enable archiving when editing S3 alone', async () => {
    const config = { enabled: true, video_storage_enabled: false, reuse_backup_s3: false, bucket: 'old-bucket' }
    getImageStorageConfig.mockResolvedValueOnce({ config })
    updateImageStorageConfig.mockRejectedValueOnce(new Error('Save failed'))
    const view = mountBackupView()
    await flushPromises()
    const on = view.get<HTMLButtonElement>('[data-testid="video-storage-archive-s3"]')
    const off = view.get<HTMLButtonElement>('[data-testid="video-storage-no-archive"]')
    await view.get('[data-testid="media-storage-bucket"]').setValue('new-bucket')
    expect(off.attributes('aria-pressed')).toBe('true')
    expect(updateImageStorageConfig).not.toHaveBeenCalled()
    await on.trigger('click')
    await view.get('[data-testid="media-storage-save"]').trigger('click')
    await flushPromises()
    expect(updateImageStorageConfig).toHaveBeenCalledWith(expect.objectContaining({ video_storage_enabled: true }))
    expect(view.get('[data-testid="video-storage-saved-state"]').text()).toContain('videoSavedOff')
    expect(view.find('[data-testid="video-storage-unsaved"]').exists()).toBe(true)
    expect(getImageStorageConfig).toHaveBeenCalledTimes(1)
  })

  it('only submits edited settings when changing image storage in either direction', async () => {
    const config = { enabled: true, video_storage_enabled: true, bucket: 'existing-video-bucket' }
    const local = { local_dir: '/app/data/async-images', local_base_url: 'https://api.example.test' }
    getImageStorageConfig.mockResolvedValueOnce({ config, image_storage: { mode: 's3', ...local } })
      .mockResolvedValueOnce({ config, image_storage: { mode: 'local', ...local, local_dir: '/app/data/results' } })
    const view = mountBackupView()
    await flushPromises()
    expect(view.find('[data-testid="local-image-directory"]').exists()).toBe(false)
    await view.get('[data-testid="image-storage-local"]').setValue()
    expect(view.get<HTMLInputElement>('[data-testid="image-storage-s3"]').element.checked).toBe(false)
    expect(view.get<HTMLInputElement>('[data-testid="local-image-address"]').element.value).toBe(local.local_base_url)
    await view.get('[data-testid="local-image-directory"]').setValue('/app/data/results')
    expect(updateImageStorageConfig).not.toHaveBeenCalled()
    await view.get('[data-testid="media-storage-save"]').trigger('click')
    await flushPromises()
    expect(updateImageStorageConfig).toHaveBeenNthCalledWith(1, {
      image_storage_patch: { mode: 'local', ...local, local_dir: '/app/data/results' },
    })
    await view.get('[data-testid="image-storage-s3"]').setValue()
    await view.get('[data-testid="video-storage-no-archive"]').trigger('click')
    await view.get('[data-testid="media-storage-save"]').trigger('click')
    await flushPromises()
    expect(updateImageStorageConfig).toHaveBeenNthCalledWith(2, {
      video_storage_enabled: false,
      image_storage_patch: { mode: 's3' },
    })
  })

  it('saves the suggested API address for an already selected local directory with no address', async () => {
    appSettings.apiBaseUrl = 'https://api.example.test/'
    const image_storage = { mode: 'local', local_dir: '/app/data/async-images', local_base_url: '' }
    getImageStorageConfig.mockResolvedValueOnce({ config: { enabled: false }, image_storage })
    const view = mountBackupView()
    await flushPromises()
    expect(view.get<HTMLInputElement>('[data-testid="local-image-address"]').element.value).toBe('https://api.example.test')
    await view.get('[data-testid="image-storage-enabled"]').setValue(true)
    await view.get('[data-testid="media-storage-save"]').trigger('click')
    await flushPromises()
    expect(updateImageStorageConfig).toHaveBeenCalledWith({
      enabled: true,
      image_storage_patch: { ...image_storage, local_base_url: 'https://api.example.test' },
    })
  })

  it.each(['https://api.example.test/', 'https://api_name.example'])(
    'saves a video-only change without persisting the suggested image address from %s',
    async (baseUrl) => {
      appSettings.apiBaseUrl = baseUrl
      getImageStorageConfig.mockResolvedValueOnce({
        config: { enabled: false, video_storage_enabled: false },
        image_storage: { mode: 'local', local_dir: '/app/data/async-images', local_base_url: '' },
      })
      const view = mountBackupView()
      await flushPromises()
      expect(view.get<HTMLInputElement>('[data-testid="local-image-address"]').element.value)
        .toBe(baseUrl.includes('_') ? '' : 'https://api.example.test')
      await view.get('[data-testid="video-storage-archive-s3"]').trigger('click')
      await view.get('[data-testid="media-storage-save"]').trigger('click')
      await flushPromises()
      expect(updateImageStorageConfig).toHaveBeenCalledWith(expect.objectContaining({ video_storage_enabled: true }))
      expect(updateImageStorageConfig.mock.calls[0][0]).not.toHaveProperty('image_storage_patch')
    },
  )

  it('passes an empty local address to save validation when directly saving local settings', async () => {
    const image_storage = { mode: 'local', local_dir: '/app/data/async-images', local_base_url: '' }
    getImageStorageConfig.mockResolvedValueOnce({ config: { enabled: true }, image_storage })
    updateImageStorageConfig.mockRejectedValueOnce(new Error('Enter a valid HTTPS API address'))
    const view = mountBackupView()
    await flushPromises()
    await view.get('[data-testid="media-storage-save"]').trigger('click')
    await flushPromises()
    expect(updateImageStorageConfig).toHaveBeenCalledWith({ image_storage_patch: image_storage })
    expect(getImageStorageConfig).toHaveBeenCalledTimes(1)
  })

  it('keeps a failed local draft and prevents saving when settings have not loaded', async () => {
    getImageStorageConfig.mockRejectedValueOnce(new Error('Load failed'))
      .mockResolvedValueOnce({
        config: {},
        image_storage: { mode: 'local', local_dir: '/app/data/async-images', local_base_url: 'https://api.example.test' },
      })
    updateImageStorageConfig.mockRejectedValueOnce(new Error('Directory is not writable'))
    const view = mountBackupView()
    await flushPromises()
    const save = view.get<HTMLButtonElement>('[data-testid="media-storage-save"]')
    expect(save.element.disabled).toBe(true)
    const retry = view.findAll('button').find(button => button.text() === 'admin.backup.imageStorage.reload')
    expect(retry).toBeDefined()
    await retry?.trigger('click')
    await flushPromises()
    await view.get('[data-testid="local-image-directory"]').setValue('/app/data/invalid')
    await save.trigger('click')
    await flushPromises()
    expect(getImageStorageConfig).toHaveBeenCalledTimes(2)
    expect(view.get<HTMLInputElement>('[data-testid="local-image-directory"]').element.value).toBe('/app/data/invalid')
    expect(save.element.disabled).toBe(false)
  })

  it.each(['backup', 'restore'])('does not resume %s polling after navigation during initial loading', async (operation) => {
    vi.useFakeTimers()
    let finish!: (value: object) => void
    listBackups.mockImplementationOnce(() => new Promise(resolve => { finish = resolve }))
    const wrapper = mountBackupView()
    try {
      await flushPromises()
      wrapper.unmount()
      finish({ items: [{ ...baseRecord('pending'),
        status: operation === 'backup' ? 'running' : 'completed',
        restore_status: operation === 'restore' ? 'running' : undefined,
      }] })
      await flushPromises()
      expect(vi.getTimerCount()).toBe(0)
    } finally {
      wrapper.unmount()
      vi.clearAllTimers()
      vi.useRealTimers()
    }
  })

  it('显示分卷数并在下载时列出每个分卷链接', async () => {
    listBackups.mockResolvedValue({
      items: [baseRecord('split', [{ index: 1 }, { index: 2 }, { index: 3 }])],
    })
    getDownloadURL.mockResolvedValue({
      parts: [
        { index: 1, size_bytes: 5, url: 'https://example.test/part-1' },
        { index: 2, size_bytes: 6, url: 'https://example.test/part-2' },
        { index: 3, size_bytes: 7, url: 'https://example.test/part-3' },
      ],
    })

    const wrapper = mountBackupView()
    await flushPromises()

    expect(wrapper.text()).toContain('3')
    const downloadButton = wrapper.findAll('button').find(button =>
      button.text().includes('admin.backup.actions.download'),
    )
    expect(downloadButton).toBeDefined()
    await downloadButton!.trigger('click')
    await flushPromises()

    expect(document.body.textContent).toContain('admin.backup.actions.partLabel:1')
    expect(document.body.textContent).toContain('admin.backup.actions.partLabel:3')
    expect(document.body.querySelector('a[href="https://example.test/part-2"]')).not.toBeNull()
  })

  it('旧单文件记录仍使用单个下载地址', async () => {
    listBackups.mockResolvedValue({ items: [baseRecord('legacy')] })
    getDownloadURL.mockResolvedValue({ url: 'https://example.test/legacy.sql.gz' })

    const wrapper = mountBackupView()
    await flushPromises()
    const downloadButton = wrapper.findAll('button').find(button =>
      button.text().includes('admin.backup.actions.download'),
    )
    await downloadButton!.trigger('click')
    await flushPromises()

    expect(getDownloadURL).toHaveBeenCalledWith('legacy')
    expect(document.body.textContent).not.toContain('admin.backup.actions.downloadParts')
  })

  it('运行中的备份不显示删除入口', async () => {
    listBackups.mockResolvedValue({
      items: [{ ...baseRecord('running'), status: 'running', progress: 'uploading' }],
    })

    const wrapper = mountBackupView()
    await flushPromises()

    expect(wrapper.find('tbody tr td:nth-child(5)').text()).toBe('-')
    expect(wrapper.findAll('button').some(button => button.text() === 'common.delete')).toBe(false)
  })

  it('兼容旧配置并保留 0 值，不自动启用月度归档', async () => {
    getSchedule.mockResolvedValue({ enabled: true, cron_expr: '0 4 * * *', retain_days: 0, retain_count: 0 })
    const wrapper = mountBackupView()
    await flushPromises()
    expect((wrapper.get('[data-testid="backup-retain-days"]').element as HTMLInputElement).value).toBe('0')
    expect((wrapper.get('[data-testid="backup-retain-count"]').element as HTMLInputElement).value).toBe('0')
    expect((wrapper.get('[data-testid="archive-enabled"]').element as HTMLInputElement).checked).toBe(false)
    await wrapper.get('[data-testid="backup-schedule"] .btn-primary').trigger('click')
    await flushPromises()
    expect(updateSchedule).toHaveBeenCalledWith(expect.objectContaining({ retain_days: 0, retain_count: 0, monthly_archive: expect.objectContaining({ enabled: false }) }))
  })

  it('多选日期，手填份数；永久保留隐藏数量并在取消后恢复', async () => {
    const wrapper = mountBackupView()
    await flushPromises()
    await wrapper.get('[data-testid="archive-enabled"]').setValue(true)
    await wrapper.get('#backup-archive-dates').trigger('click')
    await wrapper.get('#backup-archive-options input[value="15"]').setValue(true)
    await wrapper.get('#backup-archive-options input[value="last"]').setValue(true)
    expect(wrapper.get('#backup-archive-dates').attributes('aria-expanded')).toBe('true')
    expect(wrapper.find('[data-testid="archive-count"]').exists()).toBe(false)
    await wrapper.get('[data-testid="archive-forever"]').setValue(false)
    await wrapper.get('[data-testid="archive-count"]').setValue(17)
    await wrapper.get('[data-testid="archive-forever"]').setValue(true)
    expect(wrapper.find('[data-testid="archive-count"]').exists()).toBe(false)
    expect(wrapper.findComponent({ name: 'BackupArchiveSettings' }).text()).not.toContain('admin.backup.archive.copies')
    await wrapper.get('[data-testid="archive-forever"]').setValue(false)
    expect((wrapper.get('[data-testid="archive-count"]').element as HTMLInputElement).value).toBe('17')
    await wrapper.get('[data-testid="backup-schedule"] .btn-primary').trigger('click')
    await flushPromises()
    expect(updateSchedule).toHaveBeenLastCalledWith(expect.objectContaining({ monthly_archive: { enabled: true, days: [1, 15], include_month_end: true, retain_count: 17 } }))
    await wrapper.get('[data-testid="archive-forever"]').setValue(true)
    await wrapper.get('[data-testid="backup-schedule"] .btn-primary').trigger('click')
    expect(updateSchedule).toHaveBeenLastCalledWith(expect.objectContaining({ monthly_archive: expect.objectContaining({ retain_count: 0 }) }))
  })

  it('空日期和非法份数不可保存，输入 0 不会误选永久保留', async () => {
    const wrapper = mountBackupView()
    await flushPromises()
    await wrapper.get('[data-testid="archive-enabled"]').setValue(true)
    await wrapper.get('#backup-archive-dates').trigger('click')
    await wrapper.get('#backup-archive-options input[value="1"]').setValue(false)
    const save = wrapper.get('[data-testid="backup-schedule"] .btn-primary')
    expect(save.attributes('disabled')).toBeDefined()
    await wrapper.get('#backup-archive-options input[value="15"]').setValue(true)
    await wrapper.get('[data-testid="archive-forever"]').setValue(false)
    for (const value of ['0', '-1', '1.5', '']) {
      await wrapper.get('[data-testid="archive-count"]').setValue(value)
      expect(save.attributes('disabled')).toBeDefined()
      expect((wrapper.get('[data-testid="archive-forever"]').element as HTMLInputElement).checked).toBe(false)
    }
    await save.trigger('click')
    expect(updateSchedule).not.toHaveBeenCalled()
  })

  it('关闭月度归档后不提交隐藏的归档参数，重新启用时保留编辑值', async () => {
    getSchedule.mockResolvedValue({ enabled: true, cron_expr: '0 4 * * *', retain_days: 14, retain_count: 10,
      monthly_archive: { enabled: true, days: [1, 15], include_month_end: false, retain_count: 12 } })
    const wrapper = mountBackupView()
    await flushPromises()
    await wrapper.get('[data-testid="archive-count"]').setValue(1)
    await wrapper.get('[data-testid="archive-enabled"]').setValue(false)
    expect(wrapper.find('[data-testid="archive-count"]').exists()).toBe(false)
    const save = wrapper.get('[data-testid="backup-schedule"] .btn-primary')
    await save.trigger('click')
    await flushPromises()
    expect(updateSchedule).toHaveBeenLastCalledWith(expect.objectContaining({ monthly_archive: { enabled: false, days: [1, 15], include_month_end: false, retain_count: 12 } }))
    await wrapper.get('[data-testid="archive-enabled"]').setValue(true)
    expect((wrapper.get('[data-testid="archive-count"]').element as HTMLInputElement).value).toBe('1')
    // A hidden invalid count neither blocks saving nor reaches the request.
    await wrapper.get('[data-testid="archive-count"]').setValue('')
    expect(save.attributes('disabled')).toBeDefined()
    await wrapper.get('[data-testid="archive-enabled"]').setValue(false)
    expect(save.attributes('disabled')).toBeUndefined()
    await save.trigger('click')
    await flushPromises()
    expect(updateSchedule).toHaveBeenLastCalledWith(expect.objectContaining({ monthly_archive: { enabled: false, days: [1, 15], include_month_end: false, retain_count: 12 } }))
    await wrapper.get('[data-testid="archive-enabled"]').setValue(true)
    await wrapper.get('[data-testid="archive-count"]').setValue(1)
    await save.trigger('click')
    await flushPromises()
    expect(updateSchedule).toHaveBeenLastCalledWith(expect.objectContaining({ monthly_archive: { enabled: true, days: [1, 15], include_month_end: false, retain_count: 1 } }))
  })

  it('加载归档设置并支持键盘关闭日期选择器', async () => {
    getSchedule.mockResolvedValue({ enabled: true, cron_expr: '0 4 * * *', retain_days: 14, retain_count: 10,
      monthly_archive: { enabled: true, days: [1, 15], include_month_end: true, retain_count: 23 } })
    const wrapper = mountBackupView()
    await flushPromises()
    expect((wrapper.get('[data-testid="archive-count"]').element as HTMLInputElement).value).toBe('23')
    await wrapper.get('#backup-archive-dates').trigger('keydown', { key: 'ArrowDown' })
    await flushPromises()
    expect(wrapper.find('#backup-archive-options').exists()).toBe(true)
    expect((wrapper.get('#backup-archive-options input[value="15"]').element as HTMLInputElement).checked).toBe(true)
    await wrapper.get('#backup-archive-options').trigger('keydown', { key: 'Escape' })
    expect(wrapper.find('#backup-archive-options').exists()).toBe(false)
  })

  it('归档删除需要单独确认，有限归档不会显示永不过期', async () => {
    listBackups.mockResolvedValue({ items: [{ ...baseRecord('archived'), monthly_archive: { dates: ['2026-09-01', '2026-09-15'], retain_count: 12 } }] })
    const confirm = vi.spyOn(window, 'confirm').mockReturnValue(false)
    const wrapper = mountBackupView()
    await flushPromises()
    expect(wrapper.text()).toContain('admin.backup.archive.badge')
    expect(wrapper.get('tbody tr td:nth-child(6)').text()).toBe('admin.backup.archive.retainLatest')
    const button = wrapper.findAll('button').find(button => button.text() === 'common.delete')!
    await button.trigger('click')
    expect(confirm).toHaveBeenCalledWith('admin.backup.archive.deleteConfirm')
    expect(deleteBackup).not.toHaveBeenCalled()
    confirm.mockReturnValue(true)
    await button.trigger('click')
    await flushPromises()
    expect(deleteBackup).toHaveBeenCalledWith('archived', true)
  })
})
