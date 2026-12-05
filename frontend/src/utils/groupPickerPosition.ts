// Group-only dropdown dimensions. Keep the header at the same location when
// changing categories: use a top anchor even when opening above the trigger.
export function groupPickerPosition(rect: Pick<DOMRect, 'left' | 'top' | 'bottom'>, preferredWidth = 600) {
  const inset = 8
  const gap = 4
  const width = Math.max(0, Math.min(preferredWidth, window.innerWidth - inset * 2))
  const heightLimit = Math.max(0, Math.min(window.innerHeight * 0.6, window.innerHeight - inset * 2))
  const below = window.innerHeight - rect.bottom - gap - inset
  const above = rect.top - gap - inset
  const openAbove = below < heightLimit && above > below
  const height = Math.max(0, Math.min(heightLimit, openAbove ? above : below))
  const top = Math.max(inset, Math.min(openAbove ? rect.top - gap - height : rect.bottom + gap, window.innerHeight - height - inset))
  return {
    left: `${Math.max(inset, Math.min(rect.left, window.innerWidth - width - inset))}px`,
    top: `${top}px`,
    width: `${width}px`,
    maxHeight: `${height}px`,
  }
}
