export interface TextModelModifiers {
  trim?: boolean
  number?: boolean
  lazy?: boolean
}

/** 与 Vue 原生 v-model 相同：能转成数字就转，否则保留原文字。 */
export function normalizeText(raw: string, modifiers: TextModelModifiers | undefined, type?: string): string | number {
  const value = modifiers?.trim ? raw.trim() : raw
  if (!modifiers?.number && type !== 'number') return value
  const parsed = Number.parseFloat(value)
  return Number.isNaN(parsed) ? value : parsed
}
