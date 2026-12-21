import { describe, expect, it, vi } from 'vitest'
import { mount } from '@vue/test-utils'
import RequestObservationDetails from '../RequestObservationDetails.vue'

vi.mock('vue-i18n', () => ({
  useI18n: () => ({ t: (key: string) => key }),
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
})
