import { afterEach, describe, expect, it, vi } from 'vitest'
import { groupPickerPosition } from '../groupPickerPosition'

afterEach(() => vi.unstubAllGlobals())

describe('group picker dimensions', () => {
  it('uses a 600px width and 60% height limit, including when opening above a lower-right trigger', () => {
    vi.stubGlobal('innerWidth', 1200)
    vi.stubGlobal('innerHeight', 900)
    expect(groupPickerPosition({ left: 1050, top: 800, bottom: 840 })).toEqual({
      left: '592px', top: '256px', width: '600px', maxHeight: '540px',
    })
  })

  it('positions a wider measured category panel without changing the height limit', () => {
    vi.stubGlobal('innerWidth', 1200)
    vi.stubGlobal('innerHeight', 900)
    expect(groupPickerPosition({ left: 1050, top: 800, bottom: 840 }, 760)).toEqual({
      left: '432px', top: '256px', width: '760px', maxHeight: '540px',
    })
  })

  it('clamps both dimensions on a narrow viewport with limited space', () => {
    vi.stubGlobal('innerWidth', 390)
    vi.stubGlobal('innerHeight', 640)
    expect(groupPickerPosition({ left: 300, top: 300, bottom: 340 })).toEqual({
      left: '8px', top: '344px', width: '374px', maxHeight: '288px',
    })
  })
})
