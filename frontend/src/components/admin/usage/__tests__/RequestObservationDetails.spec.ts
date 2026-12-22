import { describe, expect, it, vi } from 'vitest'
import { mount } from '@vue/test-utils'
import RequestObservationDetails from '../RequestObservationDetails.vue'
import type { RequestObservation } from '@/types'

vi.mock('vue-i18n', () => ({
  useI18n: () => ({ t: (key: string, params?: Record<string, string>) => key + (params ? ':' + Object.values(params).join(',') : '') }),
}))

describe('administrator request observations', () => {
  it('distinguishes an old unobserved record from a known zero image count', () => {
    const unknown = mount(RequestObservationDetails)
    expect(unknown.text()).toContain('admin.usage.observation.unknown')
    const zero = mount(RequestObservationDetails, { props: { observation: {
      client_transport: 'ws', body_bytes: 1024, input_images: 0, inline_images: 0,
      upstream_transport: 'http', send_attempts: 1, upstream_retries: 0, account_switches: 0,
    } } })
    expect(zero.get('summary').text()).toContain('WS → HTTP')
    expect(zero.get('summary').text()).toContain('admin.usage.observation.images 0')
  })

  const http: RequestObservation = {
    client_transport: 'http', send_attempts: 0, upstream_retries: 0, account_switches: 0,
    body_bytes: 24 * 1024 * 1024
  }
  const ns = 'admin.usage.observation.'
  function uploadRow(observation: RequestObservation) {
    const wrapper = mount(RequestObservationDetails, { props: { observation } })
    const label = wrapper.findAll('dt').find(node => node.text() === ns + 'uploadTime')
    const value = label?.element.nextElementSibling?.textContent
    wrapper.unmount()
    return value
  }

  it('uses the received wire size for compressed uploads and partial reads', () => {
    expect(uploadRow({ ...http, body_bytes: 48 * 1024 * 1024, upload_ms: 12300, inbound_encoded_bytes: 24 * 1024 * 1024 }))
      .toBe(ns + 'uploadSeconds:12.3' + ns + 'uploadSpeed:1.95 MiB')
    expect(uploadRow({ ...http, upload_ms: 2000, inbound_encoded_bytes: 8 * 1024 * 1024, bytes_read: 1024 }))
      .toBe(ns + 'uploadSeconds:2.0' + ns + 'uploadSpeed:512 B')
    expect(uploadRow({ ...http, upload_ms: 12000 }))
      .toBe(ns + 'uploadSeconds:12.0' + ns + 'uploadSpeed:2.00 MiB')
  })

  it('distinguishes an unknown upload time, a zero duration and a WS observation', () => {
    expect(uploadRow(http)).toBe(ns + 'unknown')
    expect(uploadRow({ ...http, upload_ms: 0 })).toBe(ns + 'uploadSeconds:0.000')
    expect(uploadRow({ ...http, body_bytes: undefined, upload_ms: 100 })).toBe(ns + 'uploadSeconds:0.100')
    expect(uploadRow({ ...http, client_transport: 'ws', upload_ms: 100 })).toBeUndefined()
  })
})
