import { mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import { describe, expect, it } from 'vitest'
import VideoBillingEvidenceProfileField from '../VideoBillingEvidenceProfileField.vue'
import en from '@/i18n/locales/en/admin/videoTasks'

describe('billing evidence profile', () => {
  it('keeps independent model lists and sends only an explicit confirmation, never proof fields', async () => {
    const profile={id:'newapi_token_log_v1',expected_version:'fixture-v1',expected_qpu:'500000',unit_factor:'1',quota_source:'status',
      models:{dynamic:['720p']},fixed_net_models:{fixed:['480p']},initial_reference_seconds_final:true,verified:true,proof_note:'fixture bill',verified_config_hash:'forged-value'}
    const view=mount(VideoBillingEvidenceProfileField,{props:{modelValue:profile,busy:false},global:{plugins:[createI18n({legacy:false,locale:'en',messages:{en:{admin:en}}})]}})
    await view.get('[data-testid="save-video-profile"]').trigger('click')
    const draft=view.emitted('save')![0][0] as Record<string,unknown>
    expect(draft.confirm_verified).toBe(false)
    expect(draft.models).toEqual({dynamic:['720p']})
    expect(draft.fixed_net_models).toEqual({fixed:['480p']})
    expect(draft).not.toHaveProperty('verified_config_hash')
    expect(draft).not.toHaveProperty('verified')
    await view.get('[data-testid="video-profile-confirm"]').setValue(true)
    await view.get('[data-testid="save-video-profile"]').trigger('click')
    expect((view.emitted('save')![1][0] as Record<string,unknown>).confirm_verified).toBe(true)
  })
})
