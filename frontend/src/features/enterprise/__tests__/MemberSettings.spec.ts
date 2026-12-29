import { flushPromises, mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import MemberSettings from '../MemberSettings.vue'
import { formatQuotaAmount, remainingQuota } from '../quota'
import type { Member } from '../api'

const { saveMember, saveMemberDefaults } = vi.hoisted(() => ({ saveMember: vi.fn(), saveMemberDefaults: vi.fn() }))
vi.mock('../api', () => ({ enterprise: { saveMember, saveMemberDefaults }, errorText: vi.fn() }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))

describe('enterprise member settings', () => {
  it('replaces an unavailable default group without granting access to all company groups', async () => {
    const defaults = {
      name: 'Example', items: [], total: 0, remaining: 200, member_default: 50, concurrency_limit: 500,
      site_daily_limit: 100, site_total_limit: 3000,
      member_defaults: { daily_limit: 10, total_limit: null, monthly_reset: true, concurrency: 0, group_ids: [4] },
    }
    const dialog = mount(MemberSettings, {
      props: { defaults, remaining: 200, memberDefault: 50, groups: [{ id: 5, name: 'Current', platform: 'openai' }] },
      global: { stubs: { BaseDialog: { template: '<div><slot /></div>' } } },
    })
    expect(dialog.text()).toContain('#4')
    const boxes = dialog.findAll('input[type="checkbox"]')
    await boxes[1]!.setValue(false)
    await boxes[2]!.setValue(true)
    await dialog.get('form').trigger('submit')
    await flushPromises()
    expect(saveMemberDefaults).toHaveBeenLastCalledWith(expect.objectContaining({ group_ids: [5] }))
    dialog.unmount()
  })

  it('saves a zero daily limit and inherits the monthly limit for future employees only', async () => {
    const defaults = {
      name: 'Example', items: [], total: 0, remaining: 20, member_default: 50, concurrency_limit: 500,
      site_daily_limit: 100, site_total_limit: 3000,
      member_defaults: { daily_limit: null, total_limit: 500, monthly_reset: true, concurrency: 0, group_ids: null },
    }
    const dialog = mount(MemberSettings, {
      props: { defaults, remaining: 20, memberDefault: 50, groups: [] },
      global: { stubs: { BaseDialog: { template: '<div><slot /></div>' } } },
    })
    const inputs = dialog.findAll('input[type="number"]')
    await inputs[0]!.setValue('')
    await inputs[1]!.setValue('0')
    await inputs[2]!.setValue('30')
    await dialog.get('input[type="checkbox"]').setValue(false)
    expect(dialog.find('select').exists()).toBe(true)
    await dialog.get('form').trigger('submit')
    await flushPromises()
    const expected = { total_limit: null, daily_limit: 0, monthly_reset: true, concurrency: 30, group_ids: [] }
    expect(saveMemberDefaults).toHaveBeenCalledWith(expected)
    expect(dialog.emitted('defaultsSaved')?.[0]?.[0]).toEqual(expected)
    expect(dialog.emitted('saved')).toBeUndefined()
    expect(dialog.emitted('suspend')).toBeUndefined()
    dialog.unmount()
  })

  it('keeps sub-cent limits and spending distinct from zero', () => {
    expect(formatQuotaAmount(0.001)).toBe('¥0.001')
    expect(formatQuotaAmount(0.0005)).toBe('¥0.0005')
    expect(formatQuotaAmount(0)).toBe('¥0.00')
    expect(formatQuotaAmount(0.999)).toBe('¥0.999')
    expect(remainingQuota(10.3, 10.1, 0.2)).toBe(0)
    expect(formatQuotaAmount(remainingQuota(1.1, 1, 0.1))).toBe('¥0.00')
  })

  it('uses the committed amounts even when the member spent more while the dialog was open', async () => {
    const member: Member = {
      id: 9, email: 'employee@example.com', role: 'member', status: 'active',
      daily_limit: 15, daily_used: 14, total_limit: 200, total_used: 30, held: 1.2,
      monthly_reset: true, concurrency: 3, effective: 3, group_ids: null,
    }
    saveMember.mockResolvedValueOnce({ daily_limit: 20, daily_used: 15.2, total_limit: 200, total_used: 31.2 })
    const dialog = mount(MemberSettings, {
      props: { member, remaining: 10, memberDefault: 3 },
      global: { stubs: { BaseDialog: { template: '<div><slot /></div>' } } },
    })
    expect(dialog.text()).toContain('enterprise.held ¥1.20')
    await dialog.findAll('input[type="number"]')[1]!.setValue('20')
    await dialog.get('form').trigger('submit')
    await flushPromises()
    expect(saveMember).toHaveBeenCalledOnce()
    expect(saveMember).toHaveBeenCalledWith(member.id, expect.objectContaining({ daily_limit: 20 }))
    expect(dialog.emitted('saved')?.[0]?.[0]).toMatchObject({
      id: member.id, daily_limit: 20, daily_used: 15.2, total_limit: 200, total_used: 31.2, held: 0,
    })
    dialog.unmount()
  })

  it('changes a manual limit without resetting the amount already spent', async () => {
    const member: Member = {
      id: 9, email: 'employee@example.com', role: 'member', status: 'active',
      daily_limit: 15, daily_used: 14, total_limit: 200, total_used: 150,
      monthly_reset: false, concurrency: 3, effective: 3, group_ids: null,
    }
    saveMember.mockClear()
    saveMember.mockResolvedValueOnce({ daily_limit: 15, daily_used: 14, total_limit: 300, total_used: 150 })
    const dialog = mount(MemberSettings, {
      props: { member, remaining: 10, memberDefault: 3 },
      global: { stubs: { BaseDialog: { template: '<div><slot /></div>' } } },
    })
    expect(dialog.text()).toContain('enterprise.manualLimitHint')
    expect(dialog.text()).toContain('¥150.00')
    await dialog.findAll('input[type="number"]')[0]!.setValue('300')
    await dialog.get('form').trigger('submit')
    await flushPromises()
    expect(saveMember).toHaveBeenCalledOnce()
    expect(saveMember).toHaveBeenCalledWith(member.id, { total_limit: 300, daily_limit: 15, monthly_reset: false, concurrency: 3 })
    expect(dialog.emitted('saved')?.[0]?.[0]).toMatchObject({ total_used: 150, daily_used: 14, total_limit: 300 })
    dialog.unmount()
  })

  it('retains the manual policy when removing and restoring a total limit', async () => {
    const member: Member = {
      id: 9, email: 'employee@example.com', role: 'member', status: 'active',
      daily_limit: null, daily_used: 0, total_limit: 200, total_used: 150,
      monthly_reset: false, concurrency: 3, effective: 3, group_ids: null,
    }
    const open = (member: Member) => mount(MemberSettings, {
      props: { member, remaining: 10, memberDefault: 3 },
      global: { stubs: { BaseDialog: { template: '<div><slot /></div>' } } },
    })
    saveMember.mockClear()
    saveMember.mockResolvedValueOnce({ total_limit: null, total_used: 150, daily_limit: null, daily_used: 0 })
    const dialog = open(member)
    await dialog.get('select').setValue('true')
    expect(dialog.text()).not.toContain('enterprise.manualLimitHint')
    await dialog.findAll('input[type="number"]')[0]!.setValue('')
    expect(dialog.find('select').exists()).toBe(false)
    await dialog.get('form').trigger('submit')
    await flushPromises()
    expect(saveMember).toHaveBeenCalledWith(member.id, expect.objectContaining({ total_limit: null, monthly_reset: false }))
    const saved = dialog.emitted('saved')?.[0]?.[0] as Member
    dialog.unmount()
    const reopened = open(saved)
    await reopened.findAll('input[type="number"]')[0]!.setValue('200')
    expect(reopened.text()).toContain('enterprise.manualLimitHint')
    expect(reopened.text()).toContain('¥150.00')
    reopened.unmount()
  })
})
