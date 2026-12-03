import { describe, expect, it } from 'vitest'
import { formatBytes } from '../format'
import { formatByteRate } from '@/views/admin/ops/utils/opsFormatters'

describe('fractional byte rates', () => {
  it.each([[0.5, '0.5 Bytes'], [0.01, '0.01 Bytes'], [0, '0 Bytes'], [1024, '1 KB']])('formats %s bytes', (value, expected) => {
    expect(formatBytes(value as number)).toBe(expected)
  })

  it('keeps the byte unit when an observation averages less than one byte per second', () => {
    expect(formatByteRate(30, 1)).toBe('0.5 Bytes/s')
  })
})

describe('decimal capacity display', () => {
  it.each([
    [0, '0 B'], [800, '800 B'], [1500, '1.5 KB'],
    [60000000, '60 MB'], [2800000000, '2.8 GB'], [1000000000000, '1 TB'],
  ])('formats %s bytes using decimal units', (value, expected) => {
    expect(formatBytes(value, 2, 1000)).toBe(expected)
  })

  it('keeps binary formatting for existing callers', () => {
    expect(formatBytes(1000)).toBe('1000 Bytes')
    expect(formatBytes(1048576)).toBe('1 MB')
  })
})
