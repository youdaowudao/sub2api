import { describe, expect, it, vi } from 'vitest'
import { defineComponent, ref } from 'vue'
import { mount, flushPromises } from '@vue/test-utils'
import PartnerVerificationEditor from '../components/PartnerVerificationEditor.vue'
import PartnerRegistrationEditor from '../components/PartnerRegistrationEditor.vue'
import type { PartnerVerification } from '@/api/partner'
import type { CaptchaScenePolicy } from '@/utils/captchaScenes'

vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (value: string) => value }) }))

const { get, put } = vi.hoisted(() => ({get: vi.fn(), put: vi.fn()}))
vi.mock('@/api/client', () => ({ apiClient: { get, put } }))
vi.mock('@/stores/app', () => ({ useAppStore: () => ({ showSuccess: vi.fn() }) }))
vi.mock('@/utils/apiError', () => ({ extractApiErrorMessage: () => 'save failed' }))

function render() {
  const delivery = ref<PartnerVerification>({ fields: {}, configured: ['smtp_password'] })
  const policy = ref<CaptchaScenePolicy | null>(null)
  const wrapper = mount(defineComponent({
    components: { PartnerVerificationEditor },
    setup: () => ({ delivery, policy }),
    template: '<PartnerVerificationEditor v-model:delivery="delivery" v-model:policy="policy" />'
  }))
  return { delivery, policy, wrapper }
}

describe('partner registration verification', () => {
  it('allows replacing the saved relay password and clears the input on save', async () => {
    const { wrapper, delivery } = render()
    const input = wrapper.get('input[type="password"]')
    expect(input.attributes('placeholder')).toBe('partner.verification.configured')
    expect((input.element as HTMLInputElement).value).toBe('')
    await wrapper.get('input[inputmode="numeric"]').setValue('587')
    await input.setValue('fixture-mail')
    expect(delivery.value.secrets?.smtp_password).toBe('fixture-mail')
    expect(delivery.value.fields.smtp_password).toBeUndefined()
    expect(JSON.parse(JSON.stringify(delivery.value)).fields.smtp_port).toBe('587')
    delivery.value = { fields: { smtp_host: 'smtp.example.org' }, configured: ['smtp_password'] }
    await wrapper.vm.$nextTick()
    expect((input.element as HTMLInputElement).value).toBe('')
    expect(JSON.stringify(delivery.value)).not.toContain('fixture-mail')
    wrapper.unmount()
  })

  it('submits relay settings through the owner registration API using string values', async () => {
    const saved = { fields: { smtp_host: 'smtp.example.org', smtp_from: 'site@example.org' }, configured: [] }
    const form = {
      registration_enabled: false,
      email_verify_enabled: false,
      registration_email_domain_quota_enabled: false,
      registration_overseas_verify_enabled: false,
      registration_overseas_email_verify_enabled: false,
      registration_repeat_ip_verify_enabled: false,
      invitation_code_enabled: false,
      registration_email_suffix_whitelist: [],
      registration_email_blacklist: [],
      registration_ip_blacklist: [],
      default_concurrency: 4, default_user_rpm_limit: 0, verification: saved, captcha_scene_policy: null
    }
    get.mockResolvedValueOnce({ data: form })
    put.mockResolvedValueOnce({ data: { ...form, verification: { fields: { ...saved.fields, smtp_port: '587' }, configured: ['smtp_password'] } } })
    const wrapper = mount(PartnerRegistrationEditor)
    await flushPromises()
    expect(put).not.toHaveBeenCalled()
    await wrapper.get('input[inputmode="numeric"]').setValue('587')
    await wrapper.get('input[type="password"]').setValue('fixture-replacement')
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(put).toHaveBeenCalledTimes(1)
    const [path, data] = put.mock.calls[0]
    expect(path).toBe('/user/partner/registration')
    expect(JSON.parse(JSON.stringify(data)).verification).toMatchObject({
      fields: { smtp_port: '587' }, secrets: { smtp_password: 'fixture-replacement' }
    })
    expect((wrapper.get('input[type="password"]').element as HTMLInputElement).value).toEqual('')
    wrapper.unmount()
  })

  it('changes provider and login/registration scenes without enabling the others', async () => {
    const { wrapper, delivery, policy } = render()
    await wrapper.get('select').setValue('turnstile')
    expect(delivery.value.fields.turnstile_enabled).toEqual('true')
    expect(policy.value).toMatchObject({ provider: 'turnstile', register: true, login: false })
    await wrapper.findAll('input[type="checkbox"]')[2].setValue(true)
    await wrapper.get('select').setValue('tencent')
    expect(policy.value).toMatchObject({ provider: 'tencent', register: true, login: true })
    expect(delivery.value.fields.turnstile_enabled).toBe('false')
    expect(delivery.value.fields.tencent_captcha_enabled).toBe('true')
    await wrapper.get('select').setValue('')
    expect(policy.value).toBeNull()
    expect(delivery.value.fields.tencent_captcha_enabled).toBe('false')
    expect(wrapper.findAll('input[type="password"]')).toHaveLength(1)
    wrapper.unmount()
  })
})
