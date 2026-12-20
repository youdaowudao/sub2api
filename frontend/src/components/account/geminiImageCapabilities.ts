export const GEMINI_IMAGE_CAPABILITIES_EXTRA_KEY = 'gemini_image_capabilities'

export const GEMINI_IMAGE_CAPABILITIES = [
  'output_4k', 'output_8k', 'multi_reference', 'transparent_generate',
  'transparent_edit', 'transparent_cutout', 'transparent_recolor',
  'upscale', 'upscale_8k', 'mask_edit', 'svg_from_text', 'svg_from_image',
  'mask_8k', 'svg_text_id', 'svg_embedded_image_id', 'svg_image_id',
  'svg_xml_edit', 'transparent_8k_input', 'png_layers'
] as const

export type GeminiImageCapabilityConfig = Record<string, Record<string, boolean>>

export const isGeminiImageCapabilityID = (id: string): boolean => /^[a-z0-9_]+$/.test(id)

export function readGeminiImageCapabilities(extra: unknown): GeminiImageCapabilityConfig {
  const raw = (extra as Record<string, unknown> | undefined)?.[GEMINI_IMAGE_CAPABILITIES_EXTRA_KEY]
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return {}
  const entries: [string, Record<string, boolean>][] = []
  for (const [model, capabilities] of Object.entries(raw)) {
    if (!model.trim() || !capabilities || typeof capabilities !== 'object' || Array.isArray(capabilities)) continue
    const values = Object.entries(capabilities).filter(
      (entry): entry is [string, boolean] => isGeminiImageCapabilityID(entry[0]) && typeof entry[1] === 'boolean'
    )
    if (values.length) entries.push([model, Object.fromEntries(values)])
  }
  return Object.fromEntries(entries)
}

export function applyGeminiImageCapabilities(extra: Record<string, unknown>, config: GeminiImageCapabilityConfig): void {
  if (Object.keys(config).length) {
    extra[GEMINI_IMAGE_CAPABILITIES_EXTRA_KEY] = config
  } else {
    delete extra[GEMINI_IMAGE_CAPABILITIES_EXTRA_KEY]
  }
}
