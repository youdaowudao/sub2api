import { describe, expect, it, vi } from 'vitest'
import { mount } from '@vue/test-utils'

import AccountBulkActionsBar from '../AccountBulkActionsBar.vue'

vi.mock('vue-i18n', () => ({
  useI18n: () => ({
    t: (key: string) => key
  })
}))

function mountActions(selectedIds: number[]) {
  return mount(AccountBulkActionsBar, {
    props: { selectedIds, totalResults: 45, selectingAll: false, allResultsSelected: false },
    global: { stubs: { Teleport: true } },
  })
}

describe('AccountBulkActionsBar', () => {
  it('shows the all-results action only after an account is selected', async () => {
    const wrapper = mountActions([])
    expect(wrapper.find('button').exists()).toBe(false)
    await wrapper.setProps({ selectedIds: [1] })

    const button = wrapper.findAll('button').find(item =>
      item.text() === 'admin.accounts.bulkActions.selectAllResults'
    )
    expect(button).toBeDefined()
    await button!.trigger('click')
    expect(wrapper.emitted('select-all-results')).toHaveLength(1)
    wrapper.unmount()
  })

  it('keeps upstream billing probe accessible in the selected-actions menu', async () => {
    const wrapper = mountActions([1])
    await wrapper.get('button[aria-label="admin.accounts.moreActions"]').trigger('click')
    const option = wrapper.findAll('[role="option"]').find(item =>
      item.text() === 'admin.accounts.bulkActions.probeUpstreamBilling'
    )
    expect(option).toBeDefined()
    await option!.trigger('click')
    expect(wrapper.emitted('probe-upstream-billing')).toHaveLength(1)
    wrapper.unmount()
  })
})
