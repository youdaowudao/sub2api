import {
  normalizeVideoResolution,
  OPENAI_VIDEO_MAX_SECONDS,
  type OpenAIVideoSettings,
  type VideoRelayModelOverride,
  type VideoRelaySpecFields,
} from './openAIVideoSettings'

export const VIDEO_RELAY_BULK_FIELDS = [
  'resolutions', 'min_seconds', 'default_seconds', 'max_seconds', 'allowed_seconds',
] as const
export const VIDEO_RELAY_BULK_HEADER = ['model', ...VIDEO_RELAY_BULK_FIELDS].join('\t')
export const VIDEO_RELAY_BULK_MAX_ROWS = 500
export const VIDEO_RELAY_BULK_MAX_BYTES = 2 * 1024 * 1024

export type BulkField = typeof VIDEO_RELAY_BULK_FIELDS[number]
export type BulkPatch = { [K in BulkField]?: NonNullable<VideoRelaySpecFields[K]> | null }
export type BulkAction = 'keep' | 'set' | 'inherit' | 'clear'
export interface RowPatch { model: string; patch: BulkPatch }

type ErrorCode = 'inputTooLarge' | 'tooManyRows' | 'badJson' | 'badRow' | 'unknownField' |
  'badHeader' | 'badColumns' | 'badModel' | 'duplicateModel' | 'badResolution' |
  'badSeconds' | 'tooManySeconds' | 'tooManyOverrides' | 'noSelection'

export class VideoRelayBulkError extends Error {
  constructor(public code: ErrorCode, public line?: number, public field?: string) {
    super(code)
  }
}

const own = (value: object, key: string): boolean => Object.prototype.hasOwnProperty.call(value, key)
const validSeconds = (value: unknown): value is number => typeof value === 'number' &&
  Number.isInteger(value) && value >= 1 && value <= OPENAI_VIDEO_MAX_SECONDS

function exactModel(value: unknown, line?: number): string {
  if (typeof value !== 'string') throw new VideoRelayBulkError('badModel', line, 'model')
  const name = value.trim()
  if (!name || [...name].length > 100) throw new VideoRelayBulkError('badModel', line, 'model')
  return name
}

// Validate both pasted formats and the template here, not in their separate editors.
function readField(patch: BulkPatch, field: BulkField, value: unknown, line?: number): void {
  if (value === null) {
    patch[field] = null
    return
  }
  if (field === 'resolutions') {
    if (!Array.isArray(value) || !value.length) throw new VideoRelayBulkError('badResolution', line, field)
    const resolutions: string[] = []
    for (const item of value) {
      const resolution = typeof item === 'string' ? normalizeVideoResolution(item) : null
      if (typeof resolution !== 'string' || !/^[1-9][0-9]{2,3}p$/.test(resolution)) {
        throw new VideoRelayBulkError('badResolution', line, field)
      }
      resolutions.push(resolution)
    }
    patch.resolutions = [...new Set(resolutions)].sort((a, b) => parseInt(a) - parseInt(b))
  } else if (field === 'allowed_seconds') {
    if (!Array.isArray(value) || !value.every(validSeconds)) throw new VideoRelayBulkError('badSeconds', line, field)
    if (value.length > 32) throw new VideoRelayBulkError('tooManySeconds', line, field)
    patch.allowed_seconds = [...new Set(value)].sort((a, b) => a - b)
  } else {
    if (!validSeconds(value)) throw new VideoRelayBulkError('badSeconds', line, field)
    patch[field] = value
  }
}

function numericText(value: string): number {
  // TSV/template cells are integer text, not JS numeric expressions.
  return /^[0-9]+$/.test(value.trim()) ? Number(value.trim()) : NaN
}

function readTextField(field: BulkField, text: string): unknown {
  if (field === 'resolutions') return text.split(',').map(value => value.trim())
  if (field === 'allowed_seconds') return text.trim() === '[]' ? [] : text.split(',').map(numericText)
  return numericText(text)
}

export function templateVideoRelayPatch(actions: Record<BulkField, BulkAction>, values: Record<BulkField, string>): BulkPatch {
  const patch: BulkPatch = {}
  for (const field of VIDEO_RELAY_BULK_FIELDS) {
    const action = actions[field]
    if (action === 'keep') continue
    if (action === 'inherit') readField(patch, field, null)
    else if (action === 'clear' && field === 'allowed_seconds') readField(patch, field, [])
    else readField(patch, field, readTextField(field, values[field]))
  }
  return patch
}

function readJsonRows(text: string): RowPatch[] {
  let data: unknown
  try { data = JSON.parse(text) } catch { throw new VideoRelayBulkError('badJson') }
  if (!Array.isArray(data)) throw new VideoRelayBulkError('badJson')
  if (data.length > VIDEO_RELAY_BULK_MAX_ROWS) throw new VideoRelayBulkError('tooManyRows')
  return data.map((row, index) => {
    const line = index + 1
    if (!row || typeof row !== 'object' || Array.isArray(row)) throw new VideoRelayBulkError('badRow', line)
    const model = exactModel(row.model, line)
    const patch: BulkPatch = {}
    for (const key of Object.keys(row)) {
      if (key === 'model') continue
      const field = VIDEO_RELAY_BULK_FIELDS.find(item => item === key)
      if (!field) throw new VideoRelayBulkError('unknownField', line, key)
      readField(patch, field, row[field], line)
    }
    return { model, patch }
  })
}

function readTsvRows(text: string): RowPatch[] {
  const lines = text.replace(/\r\n/g, '\n').split('\n')
  // Excel/Sheets may add a final newline, but never trim a trailing TAB.
  if (lines[lines.length - 1] === '') lines.pop()
  if (lines[0] !== VIDEO_RELAY_BULK_HEADER) throw new VideoRelayBulkError('badHeader', 1)
  if (lines.length - 1 > VIDEO_RELAY_BULK_MAX_ROWS) throw new VideoRelayBulkError('tooManyRows')
  return lines.slice(1).map((text, index) => {
    const line = index + 2
    const cells = text.split('\t')
    if (cells.length !== VIDEO_RELAY_BULK_FIELDS.length + 1) throw new VideoRelayBulkError('badColumns', line)
    const model = exactModel(cells[0], line)
    const patch: BulkPatch = {}
    VIDEO_RELAY_BULK_FIELDS.forEach((field, i) => {
      const cell = cells[i + 1].trim()
      if (!cell) return
      readField(patch, field, cell === 'inherit' ? null : readTextField(field, cell), line)
    })
    return { model, patch }
  })
}

export function parseVideoRelayBulk(text: string): RowPatch[] {
  if (text.length > VIDEO_RELAY_BULK_MAX_BYTES || new TextEncoder().encode(text).byteLength > VIDEO_RELAY_BULK_MAX_BYTES) {
    throw new VideoRelayBulkError('inputTooLarge')
  }
  const source = text.replace(/^\uFEFF/, '')
  const first = source.trimStart()[0]
  const json = first === '[' || first === '{'
  const rows = json ? readJsonRows(source) : readTsvRows(source)
  const seen = new Set<string>()
  for (const [index, row] of rows.entries()) {
    if (seen.has(row.model)) throw new VideoRelayBulkError('duplicateModel', index + (json ? 1 : 2), 'model')
    seen.add(row.model)
  }
  return rows
}

type FieldValue = VideoRelaySpecFields[BulkField]
export interface BulkFieldState {
  explicit: boolean
  value: FieldValue
  effective: FieldValue
  fromAllowedSeconds: boolean
}
export interface BulkFieldDiff { field: BulkField; before: BulkFieldState; after: BulkFieldState; changed: boolean }
export interface BulkRowPreview {
  model: string
  status: 'changed' | 'unchanged' | 'notSelected' | 'notPasted'
  fields: BulkFieldDiff[]
  switchConflict: string[]
  invalidDuration: boolean
}
export interface BulkPreview { rows: BulkRowPreview[]; next: OpenAIVideoSettings | null; changedCount: number }

// Keep the exact saved shape, including absent/explicit values. Detach all
// nested JSON-like fields from the original form and from the template arrays.
function copy<T>(value: T): T {
  if (Array.isArray(value)) return value.map(item => copy(item)) as T
  if (value !== null && typeof value === 'object') {
    return Object.fromEntries(Object.entries(value).map(([key, item]) => [key, copy(item)])) as T
  }
  return value
}

function modelRow(settings: OpenAIVideoSettings, model: string): VideoRelayModelOverride {
  return settings.model_overrides && own(settings.model_overrides, model) ? settings.model_overrides[model] : {}
}

function hasField<K extends keyof VideoRelaySpecFields>(row: Partial<VideoRelaySpecFields>, field: K): boolean {
  // An undefined value is omitted by the existing JSON save and thus inherits.
  return own(row, field) && row[field] !== undefined
}

function fieldValue<K extends BulkField>(settings: VideoRelaySpecFields, row: Partial<VideoRelaySpecFields>, field: K): VideoRelaySpecFields[K] | undefined {
  return hasField(row, field) ? row[field] : settings[field]
}

function states(settings: OpenAIVideoSettings, row: VideoRelayModelOverride): Record<BulkField, BulkFieldState> {
  // Preview the existing server's discrete endpoints, not a second version
  // of its overall save validation. Keep the actual explicit draft value.
  const allowed = fieldValue(settings, row, 'allowed_seconds')
  const discrete = Array.isArray(allowed) && allowed.length > 0 && allowed.every(validSeconds)
    ? [...new Set(allowed)].sort((a, b) => a - b) : []
  return Object.fromEntries(VIDEO_RELAY_BULK_FIELDS.map(field => {
    const value = fieldValue(settings, row, field)
    const fromAllowedSeconds = discrete.length > 0 && (field === 'min_seconds' || field === 'max_seconds')
    const effective = fromAllowedSeconds ? (field === 'min_seconds' ? discrete[0] : discrete[discrete.length - 1]) : field === 'allowed_seconds' && discrete.length ? discrete : value
    return [field, { explicit: hasField(row, field), value: copy(value), effective: copy(effective), fromAllowedSeconds }]
  })) as Record<BulkField, BulkFieldState>
}

function warnings(settings: OpenAIVideoSettings, row: VideoRelayModelOverride, after: Record<BulkField, BulkFieldState>) {
  const min = after.min_seconds.effective
  const max = after.max_seconds.effective
  const initial = after.default_seconds.effective
  const allowed = after.allowed_seconds.effective
  const allows = (sec: unknown) => validSeconds(sec) && validSeconds(min) && validSeconds(max) &&
    sec >= min && sec <= max && (!Array.isArray(allowed) || !allowed.length || (allowed as number[]).includes(sec))
  const switches = hasField(row, 'models_by_seconds') ? row.models_by_seconds : settings.models_by_seconds
  return { invalidDuration: !allows(initial), switchConflict: Object.keys(switches ?? {}).filter(sec => !allows(Number(sec))) }
}

function updatedRow(row: VideoRelayModelOverride, patch: BulkPatch): VideoRelayModelOverride {
  const next = copy(row)
  for (const field of VIDEO_RELAY_BULK_FIELDS) {
    const value = patch[field]
    if (value === undefined) continue
    if (value === null) delete next[field]
    else if (field === 'resolutions') next.resolutions = [...patch.resolutions!]
    else if (field === 'allowed_seconds') next.allowed_seconds = [...patch.allowed_seconds!]
    else next[field] = patch[field]!
  }
  return next
}

const same = (a: unknown, b: unknown): boolean => JSON.stringify(a) === JSON.stringify(b)

export function previewVideoRelayBulk(settings: OpenAIVideoSettings, selectedModels: readonly string[], patches: readonly RowPatch[]): BulkPreview {
  const selected = new Set(selectedModels)
  if (!selected.size) throw new VideoRelayBulkError('noSelection')
  if (selected.size > VIDEO_RELAY_BULK_MAX_ROWS || patches.length > VIDEO_RELAY_BULK_MAX_ROWS) throw new VideoRelayBulkError('tooManyRows')
  const rows: BulkRowPreview[] = []
  const updates: [string, VideoRelayModelOverride][] = []
  const seen = new Set<string>()
  for (const { model, patch } of patches) {
    if (seen.has(model)) throw new VideoRelayBulkError('duplicateModel')
    seen.add(model)
    if (!selected.has(model)) {
      rows.push({ model, status: 'notSelected', fields: [], switchConflict: [], invalidDuration: false })
      continue
    }
    exactModel(model)
    const beforeRow = modelRow(settings, model)
    const afterRow = updatedRow(beforeRow, patch)
    const before = states(settings, beforeRow)
    const after = states(settings, afterRow)
    const fields = VIDEO_RELAY_BULK_FIELDS.map(field => ({
      field,
      before: before[field],
      after: after[field],
      changed: !same(before[field], after[field]),
    }))
    const changed = fields.some(field => field.changed)
    rows.push({ model, status: changed ? 'changed' : 'unchanged', fields, ...warnings(settings, afterRow, after) })
    if (changed) updates.push([model, afterRow])
  }
  for (const model of selected) {
    if (!seen.has(model)) rows.push({ model, status: 'notPasted', fields: [], switchConflict: [], invalidDuration: false })
  }
  if (!updates.length) return { rows, next: null, changedCount: 0 }
  const overrides = settings.model_overrides ?? {}
  if (Object.keys(overrides).length + updates.filter(([model]) => !own(overrides, model)).length > VIDEO_RELAY_BULK_MAX_ROWS) {
    throw new VideoRelayBulkError('tooManyOverrides')
  }
  const next = copy(settings)
  next.model_overrides = Object.fromEntries([...Object.entries(next.model_overrides ?? {}), ...updates])
  return { rows, next, changedCount: updates.length }
}
