import { mount, enableAutoUnmount } from '@vue/test-utils'
import { afterEach, describe, expect, it } from 'vitest'
import { createI18n } from 'vue-i18n'
import en from '@/i18n/locales/en/admin/videoRelay'
import zh from '@/i18n/locales/zh/admin/videoRelay'
import VideoRelayBulkEditor from '../VideoRelayBulkEditor.vue'
import type { OpenAIVideoSettings } from '../openAIVideoSettings'
import {
  VIDEO_RELAY_BULK_HEADER, VIDEO_RELAY_BULK_MAX_BYTES, VideoRelayBulkError,
  parseVideoRelayBulk, previewVideoRelayBulk, templateVideoRelayPatch,
  type BulkAction, type BulkField,
} from '../videoRelayBulk'

enableAutoUnmount(afterEach)
const i18n = (locale = 'en') => createI18n({ legacy: false, locale, messages: { en: { admin: en }, zh: { admin: zh } } })
const selected = ['new', 'existing']

function fixture(): OpenAIVideoSettings {
  return {
    resolutions: ['480p'], min_seconds: 5, default_seconds: 5, max_seconds: 10, allowed_seconds: [5, 10],
    status_identity: 'path_bound',
    cost_rules: [{ resolution: '', min_seconds: 5, max_seconds: 10, unit: 'per_item', price: 0, has_reference_video: false }],
    model_overrides: {
      existing: {
        resolutions: ['720p'], max_seconds: 10, allowed_seconds: [5, 10], models_by_seconds: { '10': 'other-upstream' },
        cost_rules: [{ resolution: '720p', min_seconds: 5, max_seconds: 10, unit: 'per_second', price: 0.25, has_reference_video: false }],
        expected_minutes: 2, longest_observed_minutes: 8, timing_note: 'sample conditions',
      },
      untouched: { allowed_seconds: [], cost_rules: [], models_by_seconds: {}, expected_minutes: null, timing_note: '' },
    },
  }
}

describe('video relay bulk specification parsing and preview', () => {
  it('shares JSON, TSV and template patch semantics without losing trailing empty cells', () => {
    const json = JSON.stringify([
      { model: ' new ', resolutions: ['4k', 'HD', '2160p'], min_seconds: null, default_seconds: 5 },
      { model: 'existing', allowed_seconds: [], max_seconds: null },
    ])
    const tsv = '\uFEFF' + [
      VIDEO_RELAY_BULK_HEADER,
      ' new \t4k, HD, 2160p\tinherit\t5\t\t',
      'existing\t\t\t\tinherit\t[]',
    ].join('\r\n') + '\r\n'
    const parsed = parseVideoRelayBulk(json)
    expect(parseVideoRelayBulk(tsv)).toEqual(parsed)
    expect(parsed).toEqual([
      { model: 'new', patch: { resolutions: ['720p', '2160p'], min_seconds: null, default_seconds: 5 } },
      { model: 'existing', patch: { allowed_seconds: [], max_seconds: null } },
    ])
    const actions: Record<BulkField, BulkAction> = {
      resolutions: 'set', min_seconds: 'inherit', default_seconds: 'set', max_seconds: 'keep', allowed_seconds: 'keep',
    }
    const values = { resolutions: '4k, HD, 2160p', min_seconds: '', default_seconds: '5', max_seconds: '', allowed_seconds: '' }
    expect(templateVideoRelayPatch(actions, values)).toEqual(parsed[0].patch)
    expect(() => templateVideoRelayPatch(actions, { ...values, default_seconds: '1e1' })).toThrow('badSeconds')
  })

  it('applies each selected model independently and previews the true inherited discrete boundary', () => {
    const initial = fixture()
    const snapshot = JSON.stringify(initial)
    const patches = parseVideoRelayBulk(JSON.stringify([
      { model: 'new', resolutions: ['4k'], min_seconds: 4, max_seconds: null },
      { model: 'existing', resolutions: null, min_seconds: 4, max_seconds: null },
    ]))
    const result = previewVideoRelayBulk(initial, selected, patches)
    expect(JSON.stringify(initial)).toBe(snapshot)
    expect(result.changedCount).toBe(2)
    for (const row of result.rows) {
      expect(row.fields.find(item => item.field === 'min_seconds')).toMatchObject({
        changed: true,
        before: { explicit: false, value: 5, effective: 5, fromAllowedSeconds: true },
        after: { explicit: true, value: 4, effective: 5, fromAllowedSeconds: true },
      })
      expect(row.fields.find(item => item.field === 'max_seconds')?.after.explicit).toBe(false)
    }
    expect(result.next?.model_overrides?.new).toEqual({ resolutions: ['2160p'], min_seconds: 4 })
    const oldRow = initial.model_overrides!.existing
    const nextRow = result.next!.model_overrides!.existing
    expect(nextRow).toEqual({
      min_seconds: 4, allowed_seconds: [5, 10], models_by_seconds: oldRow.models_by_seconds,
      cost_rules: oldRow.cost_rules, expected_minutes: 2, longest_observed_minutes: 8, timing_note: 'sample conditions',
    })
    expect(result.next?.model_overrides?.untouched).toEqual(initial.model_overrides?.untouched)
    expect(result.next?.cost_rules).toEqual(initial.cost_rules)
    expect(result.next?.status_identity).toBe('path_bound')
    expect(result.next?.allowed_seconds).toEqual(initial.allowed_seconds)
    // Each array/map is detached, including defaults, old cost and switch data.
    expect(nextRow.cost_rules).not.toBe(oldRow.cost_rules)
    expect(nextRow.models_by_seconds).not.toBe(oldRow.models_by_seconds)
    expect(result.next?.model_overrides?.untouched?.allowed_seconds).not.toBe(initial.model_overrides?.untouched?.allowed_seconds)
    expect(result.next?.allowed_seconds).not.toBe(initial.allowed_seconds)
    expect(result.next?.model_overrides?.new?.resolutions).not.toBe(patches[0].patch.resolutions)
  })

  it('distinguishes clearing, inheritance and keeping allowed seconds; never removes a conflicting model switch', () => {
    const settings = fixture()
    const clear = previewVideoRelayBulk(settings, selected, parseVideoRelayBulk('[{"model":"existing","allowed_seconds":[],"max_seconds":7}]'))
    expect(clear.next?.model_overrides?.existing?.allowed_seconds).toEqual([])
    expect(clear.next?.model_overrides?.existing?.models_by_seconds).toEqual({ '10': 'other-upstream' })
    expect(clear.rows[0].switchConflict).toEqual(['10'])
    expect(clear.rows[0].fields.find(item => item.field === 'allowed_seconds')?.after).toMatchObject({ explicit: true, value: [], effective: [] })
    const inherit = previewVideoRelayBulk(settings, selected, parseVideoRelayBulk('[{"model":"existing","allowed_seconds":null}]'))
    expect(inherit.next?.model_overrides?.existing).not.toHaveProperty('allowed_seconds')
    expect(inherit.rows[0].fields.find(item => item.field === 'allowed_seconds')?.after).toMatchObject({ explicit: false, effective: [5, 10] })
    const untouched = previewVideoRelayBulk(settings, selected, parseVideoRelayBulk('[{"model":"new","allowed_seconds":null}]'))
    expect(untouched.next).toBeNull()
    expect(untouched.rows[0].status).toBe('unchanged')
    const invalid = previewVideoRelayBulk(settings, ['existing'], parseVideoRelayBulk('[{"model":"existing","default_seconds":7}]'))
    expect(invalid.rows[0].invalidDuration).toBe(true)
    expect(invalid.next?.model_overrides?.existing?.default_seconds).toBe(7)
  })

  it('lists unknown and unselected models without applying them or inferring by name', () => {
    const result = previewVideoRelayBulk(fixture(), selected, parseVideoRelayBulk(JSON.stringify([
      { model: 'NEW', default_seconds: 10 },
      { model: 'untouched', allowed_seconds: [10] },
      { model: 'new', default_seconds: 10 },
    ])))
    expect(result.rows.map(row => [row.model, row.status])).toEqual([
      ['NEW', 'notSelected'], ['untouched', 'notSelected'], ['new', 'changed'], ['existing', 'notPasted'],
    ])
    expect(result.changedCount).toBe(1)
    expect(result.next?.model_overrides?.NEW).toBeUndefined()
    expect(result.next?.model_overrides?.untouched?.allowed_seconds).toEqual([])
    expect(result.next?.model_overrides?.existing).toEqual(fixture().model_overrides?.existing)
  })

  it.each([
    ['{"model":"new"}', 'badJson'],
    ['[null]', 'badRow'],
    ['[{"model":"new","cost_rules":[]}]', 'unknownField'],
    ['[{"model":"new","status_identity":"path_bound"}]', 'unknownField'],
    ['[{"model":"new","reference_format":"single_video_url"}]', 'unknownField'],
    ['[{"model":"new","resolutions":[]}]', 'badResolution'],
    ['[{"model":"new","resolutions":["bad resolution"]}]', 'badResolution'],
    ['[{"model":"new","default_seconds":"5"}]', 'badSeconds'],
    ['[{"model":"new","min_seconds":0}]', 'badSeconds'],
    ['[{"model":"new","max_seconds":2147483648}]', 'badSeconds'],
    ['[{"model":"new","default_seconds":2.5}]', 'badSeconds'],
    ['[{"model":"new","allowed_seconds":["5"]}]', 'badSeconds'],
    ['[{"model":"new"},{"model":" new "}]', 'duplicateModel'],
    ['model\tallowed_seconds\nnew\t5', 'badHeader'],
    [VIDEO_RELAY_BULK_HEADER + '\nnew\t720p\t5\t5\t10', 'badColumns'],
    [VIDEO_RELAY_BULK_HEADER + '\nnew\t720p\t1e1\t\t\t', 'badSeconds'],
    [VIDEO_RELAY_BULK_HEADER + '\nnew\t720p\t\t\t\t5,', 'badSeconds'],
    [VIDEO_RELAY_BULK_HEADER + '\nnew\t[]\t\t\t\t', 'badResolution'],
  ])('rejects malformed batch content with a fixed error (%s)', (text, code) => {
    expect(() => parseVideoRelayBulk(text)).toThrow(code)
  })

  it('enforces the byte, row, discrete-value and stored override caps before applying', () => {
    expect(() => parseVideoRelayBulk('中'.repeat(Math.floor(VIDEO_RELAY_BULK_MAX_BYTES / 3) + 1))).toThrow('inputTooLarge')
    expect(() => parseVideoRelayBulk(JSON.stringify(Array.from({ length: 501 }, (_, i) => ({ model: `model-${i}` }))))).toThrow('tooManyRows')
    expect(() => parseVideoRelayBulk(JSON.stringify([{ model: 'new', allowed_seconds: Array.from({ length: 33 }, (_, i) => i + 1) }]))).toThrow('tooManySeconds')
    const settings = { ...fixture(), model_overrides: Object.fromEntries(Array.from({ length: 500 }, (_, i) => [`old-${i}`, {}])) }
    expect(() => previewVideoRelayBulk(settings, ['new'], parseVideoRelayBulk('[{"model":"new","default_seconds":10}]'))).toThrow('tooManyOverrides')
    expect(Object.keys(settings.model_overrides)).toHaveLength(500)
    expect(Object.keys(settings.model_overrides)).not.toContain('new')
    expect(parseVideoRelayBulk('[{"model":"new","max_seconds":2147483647}]')[0].patch.max_seconds).toBe(2147483647)
  })

  it('reports the failing source row and field', () => {
    try {
      parseVideoRelayBulk(VIDEO_RELAY_BULK_HEADER + '\nnew\t\t\t\t\t\nexisting\t\t\twrong\t\t')
      throw new Error('expected parse failure')
    } catch (err) {
      expect(err).toBeInstanceOf(VideoRelayBulkError)
      expect(err).toMatchObject({ code: 'badSeconds', line: 3, field: 'default_seconds' })
    }
  })
})

describe('video relay bulk editor interaction', () => {
  const get = (wrapper: ReturnType<typeof mount>, id: string) => wrapper.get(`[data-testid="video-relay-bulk-${id}"]`)

  it('previews template changes without editing the form, and applies only on confirmation', async () => {
    const settings = fixture()
    const original = JSON.stringify(settings)
    const wrapper = mount(VideoRelayBulkEditor, { props: { settings, selectedModels: selected }, global: { plugins: [i18n()] } })
    await get(wrapper, 'action-min_seconds').setValue('set')
    await get(wrapper, 'value-min_seconds').setValue('4')
    await get(wrapper, 'action-resolutions').setValue('set')
    await get(wrapper, 'value-resolutions').setValue('4k')
    await get(wrapper, 'action-max_seconds').setValue('inherit')
    await get(wrapper, 'preview').trigger('click')
    expect(get(wrapper, 'result').text()).toContain('Effective value (from allowed seconds): 5')
    expect(get(wrapper, 'result').text()).toContain('normalized to 5')
    expect(get(wrapper, 'result').text()).toContain('2160p')
    expect(wrapper.emitted('apply')).toBeUndefined()
    expect(JSON.stringify(settings)).toBe(original)
    await get(wrapper, 'apply').trigger('click')
    const applied = wrapper.emitted('apply')?.[0]?.[0] as OpenAIVideoSettings
    expect(applied.model_overrides?.new).toEqual({ resolutions: ['2160p'], min_seconds: 4 })
    expect(applied.model_overrides?.existing?.max_seconds).toBeUndefined()
    expect(applied.model_overrides?.existing?.cost_rules).toEqual(settings.model_overrides?.existing?.cost_rules)
    expect(applied.model_overrides?.existing?.models_by_seconds).toEqual(settings.model_overrides?.existing?.models_by_seconds)
    expect(JSON.stringify(settings)).toBe(original)
  })

  it('shows parse errors and non-applicable rows, cancels without editing, and exposes explicit clear', async () => {
    const settings = fixture()
    const wrapper = mount(VideoRelayBulkEditor, { props: { settings, selectedModels: selected }, global: { plugins: [i18n()] } })
    await get(wrapper, 'mode-paste').trigger('click')
    await get(wrapper, 'paste').setValue('[{"model":"new","resolutions":[]}]')
    await get(wrapper, 'preview').trigger('click')
    expect(get(wrapper, 'error').text()).toContain('Row 1')
    expect(get(wrapper, 'error').text()).toContain('Resolutions')
    expect(get(wrapper, 'apply').attributes('disabled')).toBeDefined()
    await get(wrapper, 'paste').setValue('[{"model":"existing","allowed_seconds":[]},{"model":"unknown","max_seconds":10}]')
    await get(wrapper, 'preview').trigger('click')
    expect(get(wrapper, 'result').text()).toContain('Continuous range')
    expect(get(wrapper, 'result').text()).toContain('Not selected; will not be applied')
    expect(get(wrapper, 'result').text()).toContain('No pasted row')
    await get(wrapper, 'cancel').trigger('click')
    expect(wrapper.emitted('cancel')).toHaveLength(1)
    expect(wrapper.emitted('apply')).toBeUndefined()
    expect(settings).toEqual(fixture())
    await get(wrapper, 'mode-template').trigger('click')
    await get(wrapper, 'action-allowed_seconds').setValue('clear')
    await get(wrapper, 'preview').trigger('click')
    await get(wrapper, 'apply').trigger('click')
    const applied = wrapper.emitted('apply')?.[0]?.[0] as OpenAIVideoSettings
    expect(applied.model_overrides?.existing?.allowed_seconds).toEqual([])
    expect(applied.model_overrides?.new?.allowed_seconds).toEqual([])
  })

  it('rejects a stale preview after draft, input or selection changes', async () => {
    const settings = fixture()
    const wrapper = mount(VideoRelayBulkEditor, { props: { settings, selectedModels: selected }, global: { plugins: [i18n()] } })
    await get(wrapper, 'mode-paste').trigger('click')
    await get(wrapper, 'paste').setValue('[{"model":"existing","allowed_seconds":[]}]')
    await get(wrapper, 'preview').trigger('click')
    await wrapper.setProps({ settings: { ...settings, default_seconds: 10 } })
    expect(get(wrapper, 'stale').exists()).toBe(true)
    expect(get(wrapper, 'apply').attributes('disabled')).toBeDefined()
    await get(wrapper, 'apply').trigger('click')
    expect(wrapper.emitted('apply')).toBeUndefined()
    await get(wrapper, 'preview').trigger('click')
    await wrapper.setProps({ selectedModels: ['new'] })
    expect(get(wrapper, 'apply').attributes('disabled')).toBeDefined()
    await get(wrapper, 'preview').trigger('click')
    expect(get(wrapper, 'result').text()).toContain('No specification changes to apply')
    await wrapper.setProps({ selectedModels: selected })
    await get(wrapper, 'preview').trigger('click')
    await get(wrapper, 'paste').setValue('[{"model":"new","default_seconds":10}]')
    expect(get(wrapper, 'stale').exists()).toBe(true)
    expect(wrapper.emitted('apply')).toBeUndefined()
  })

  it('uses the Chinese locale for template and confirmation controls', () => {
    const wrapper = mount(VideoRelayBulkEditor, { props: { settings: fixture(), selectedModels: selected }, global: { plugins: [i18n('zh')] } })
    expect(wrapper.text()).toContain('批量填写规格')
    expect(wrapper.text()).toContain('允许秒数')
    expect(get(wrapper, 'preview').text()).toBe('预览变更')
    expect(get(wrapper, 'apply').text()).toBe('应用到当前表单')
  })
})
