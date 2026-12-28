import { mount } from '@vue/test-utils'
import { it, expect, vi } from 'vitest'
import SiteDirectoryEditor from '../components/SiteDirectoryEditor.vue'
import type { VerifiedSite } from '@/types'

vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (name: string) => name }) }))

it('keeps multiple web and API addresses distinct and never binds the owner form directly', async () => {
  sessionStorage.setItem('partner-review', JSON.stringify({
    name: 'A', id: '104', web: ['https://owner.example'], api: []
  }))
  function update(rows: VerifiedSite[]): void { void view.setProps({ modelValue: rows }) }
  const view = mount(SiteDirectoryEditor, { props: { modelValue: [],
    website: 'https://main.example', endpoint: 'https://gateway.example',
    'onUpdate:modelValue': update
  } })
  await view.get('button').trigger('click')
  expect(view.findAll('textarea').map(e => (e.element as HTMLTextAreaElement).value)).toEqual([
    'https://main.example', 'https://gateway.example'
  ])
  await view.findAll('button').at(-1)!.trigger('click')
  expect(view.find('input').exists()).toBe(false)
  expect(view.text()).toContain('#104')
  expect(sessionStorage.getItem('partner-review')).toBeNull()
  expect((view.findAll('textarea')[2].element as HTMLTextAreaElement).value).toBe('https://owner.example')
  const fields = view.findAll('textarea')
  await fields[2].setValue('https://a.example\nhttps://www.a.example')
  await fields[3].setValue('https://gateway.example.net\nhttps://api.a.example')
  expect((fields[0].element as HTMLTextAreaElement).value).toBe('https://main.example')
  expect((fields[1].element as HTMLTextAreaElement).value).toBe('https://gateway.example')
  expect(view.props('modelValue')?.[1]).toEqual({
    site_id: '104', web: ['https://a.example', 'https://www.a.example'],
    api: ['https://gateway.example.net', 'https://api.a.example']
  })
  await fields[3].setValue('')
  expect(view.props('modelValue')?.[1]?.api).toEqual([])
  await fields[2].setValue('https://one.example\n\n')
  expect(view.props('modelValue')?.[1]?.web).toEqual(['https://one.example', '', ''])
  await view.get('article:nth-of-type(2) button').trigger('click')
  expect(view.props('modelValue')?.map(site => site.site_id)).toEqual(['main'])
  expect(view.findAll('textarea')).toHaveLength(2)
  expect((view.get('textarea').element as HTMLTextAreaElement).value).toBe('https://main.example')
  view.unmount()
})
