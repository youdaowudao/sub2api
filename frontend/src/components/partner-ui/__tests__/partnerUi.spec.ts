import { mount } from '@vue/test-utils'
import { defineComponent, nextTick, ref } from 'vue'
import { createMemoryHistory, createRouter } from 'vue-router'
import { describe, expect, it, vi } from 'vitest'
import { createI18n } from 'vue-i18n'
import { UAlert, UBadge, UButton, UCheckbox, UForm, UFormField, UIcon, UInput, USelect, USwitch, UTabs, UTextarea } from '..'
import { lucideIcons } from '../lucideIcons'

const i18n = createI18n({ legacy: false, locale: 'zh', missingWarn: false, messages: { zh: {} } })

describe('UButton', () => {
  it('禁用和加载中都点不动', async () => {
    const onClick = vi.fn()
    const button = mount(UButton, { props: { label: '保存' }, attrs: { onClick } })
    await button.trigger('click')
    expect(onClick).toHaveBeenCalledTimes(1)

    for (const state of [{ disabled: true }, { disabled: false, loading: true }]) {
      await button.setProps(state)
      expect((button.element as HTMLButtonElement).disabled).toBe(true)
      await button.trigger('click')
      button.element.dispatchEvent(new MouseEvent('click', { bubbles: true }))
    }
    expect(onClick).toHaveBeenCalledTimes(1)
  })

  it('默认不是提交按钮，加载时换成转圈图标', async () => {
    const button = mount(UButton, { props: { icon: 'i-lucide-plus' }, attrs: { 'aria-label': '新增' } })
    expect(button.attributes('type')).toBe('button')
    expect(button.find('svg').attributes('data-icon')).toBe('i-lucide-plus')
    await button.setProps({ loading: true })
    expect(button.find('svg').attributes('data-icon')).toBe('i-lucide-loader-circle')
    expect(button.attributes('aria-busy')).toBe('true')
  })

  it('trailing 把图标放到文字后面，加载时转圈也在后面', async () => {
    const button = mount(UButton, { props: { label: '进入', icon: 'i-lucide-arrow-right', trailing: true } })
    expect(button.element.lastElementChild?.getAttribute('data-icon')).toBe('i-lucide-arrow-right')
    expect(button.findAll('svg')).toHaveLength(1)
    await button.setProps({ loading: true })
    expect(button.element.lastElementChild?.getAttribute('data-icon')).toBe('i-lucide-loader-circle')
    expect(button.findAll('svg')).toHaveLength(1)
  })

  it('带网址时是链接，禁用后点了不跳转', async () => {
    const router = createRouter({
      history: createMemoryHistory(),
      routes: ['/', '/a'].map(path => ({ path, component: { template: '<i />' } })),
    })
    await router.push('/')
    const link = mount(UButton, { props: { label: '去', to: '/a', disabled: true }, global: { plugins: [router] } })
    expect(link.element.tagName).toBe('A')
    await link.trigger('click')
    await new Promise(resolve => setTimeout(resolve))
    expect(router.currentRoute.value.path).toBe('/')
    await link.setProps({ disabled: false })
    await link.trigger('click')
    await vi.waitFor(() => expect(router.currentRoute.value.path).toBe('/a'))
  })
})

describe('表单', () => {
  it('用提交按钮提交一次；加载中不会重复提交；表单外的按钮用 form 属性也能提交', async () => {
    const submit = vi.fn()
    const page = mount(defineComponent({
      components: { UForm, UButton },
      setup: () => ({ submit, loading: ref(false) }),
      template: `<div><UForm id="f" @submit="submit"><UButton type="submit" label="提交" :loading="loading" data-testid="in" /></UForm>
        <UButton type="submit" form="f" label="外面" data-testid="out" /></div>`,
    }), { attachTo: document.body })
    const inside = page.get('[data-testid="in"]').element as HTMLButtonElement
    inside.click()
    expect(submit).toHaveBeenCalledTimes(1)
    expect((submit.mock.calls[0][0] as Event).defaultPrevented).toBe(true)
    ;(page.vm as unknown as { loading: boolean }).loading = true
    await nextTick()
    inside.click()
    expect(submit).toHaveBeenCalledTimes(1)
    ;(page.get('[data-testid="out"]').element as HTMLButtonElement).click()
    expect(submit).toHaveBeenCalledTimes(2)
    page.unmount()
  })

  it('标签、说明和报错都关联到输入框', async () => {
    const field = mount(defineComponent({
      components: { UFormField, UInput },
      props: { error: String },
      template: '<UFormField label="邮箱" help="填常用的" :error="error" required><UInput model-value="" /></UFormField>',
    }))
    const input = field.get('input')
    expect(field.get('label').attributes('for')).toBe(input.attributes('id'))
    expect(field.get(`[id="${input.attributes('aria-describedby')}"]`).text()).toBe('填常用的')
    expect(input.attributes('aria-invalid')).toBeUndefined()
    await field.setProps({ error: '格式不对' })
    expect(input.attributes('aria-invalid')).toBe('true')
    expect(field.get(`[id="${input.attributes('aria-describedby')}"]`).text()).toBe('格式不对')
    expect(field.text()).not.toContain('填常用的')
  })
})

describe('输入值', () => {
  function model(template: string, value: unknown) {
    const page = mount(defineComponent({
      components: { UInput, UTextarea },
      setup: () => ({ value: ref(value) }),
      template,
    }))
    return { page, get: () => (page.vm as unknown as { value: unknown }).value }
  }

  it('数字框得到数字，清空得到空文字，0 不会丢', async () => {
    const { page, get } = model('<UInput v-model="value" type="number" />', 3)
    await page.get('input').setValue('12.5')
    expect(get()).toBe(12.5)
    await page.get('input').setValue('0')
    expect(get()).toBe(0)
    expect((page.get('input').element as HTMLInputElement).value).toBe('0')
    await page.get('input').setValue('')
    expect(get()).toBe('')
  })

  it('.number 和 .trim 修饰符有效，普通文字原样保留', async () => {
    const number = model('<UInput v-model.number="value" />', '')
    await number.page.get('input').setValue('7')
    expect(number.get()).toBe(7)
    const trim = model('<UInput v-model.trim="value" />', '')
    await trim.page.get('input').setValue('  a b ')
    expect(trim.get()).toBe('a b')
    const plain = model('<UInput v-model="value" />', '')
    await plain.page.get('input').setValue('007 ')
    expect(plain.get()).toBe('007 ')
    const area = model('<UTextarea v-model.trim="value" />', '')
    await area.page.get('textarea').setValue(' 第一行\n第二行 ')
    expect(area.get()).toBe('第一行\n第二行')
  })

  it('样式类给外层，其他属性给输入框本身', () => {
    const input = mount(UInput, {
      props: { modelValue: null, class: 'w-40' },
      attrs: { 'data-testid': 'x', min: 1, maxlength: 5 },
    })
    expect(input.classes()).toContain('w-40')
    const native = input.get('[data-testid="x"]')
    expect(native.element.tagName).toBe('INPUT')
    expect(native.classes()).not.toContain('w-40')
    expect(native.attributes()).toMatchObject({ min: '1', maxlength: '5' })
    expect((native.element as HTMLInputElement).value).toBe('')
  })
})

describe('搜索框和下拉框', () => {
  it('搜索中显示转圈，但还能继续输入', async () => {
    const input = mount(UInput, { props: { modelValue: '老', icon: 'i-lucide-user', loading: true } })
    expect(input.find('svg').attributes('data-icon')).toBe('i-lucide-loader-circle')
    await input.find('input').setValue('老李')
    expect(input.emitted('update:modelValue')).toEqual([['老李']])
    await input.setProps({ loading: false })
    expect(input.find('svg').attributes('data-icon')).toBe('i-lucide-user')
  })

  it('和输入框放在同一个表单项里：编号不重复，能读出选中的域名，能换一个', async () => {
    const picked = ref('.a.example')
    const page = mount(defineComponent({
      components: { UFormField, UInput, USelect },
      setup: () => ({ picked, items: ['.a.example', '.b.example'].map(value => ({ value, label: value })) }),
      template: `<UFormField label="域名"><UInput model-value="www" /><USelect v-model="picked" :items="items" /></UFormField>`,
    }), { attachTo: document.body, global: { plugins: [i18n] } })
    const trigger = page.find('button')
    expect(page.find('label').attributes('for')).toBe(page.find('input').attributes('id'))
    expect(trigger.attributes('id')).toBeUndefined()
    expect(trigger.attributes('aria-label')).toBe('域名 .a.example')

    await trigger.trigger('click')
    const option = [...document.querySelectorAll<HTMLElement>('[role="option"]')].find(node => node.textContent?.includes('.b.example'))
    option?.click()
    await nextTick()
    expect(picked.value).toBe('.b.example')
    expect(trigger.attributes('aria-label')).toBe('域名 .b.example')
    page.unmount()
  })

  it('下拉框单独使用时，点标题能打开', async () => {
    const page = mount(defineComponent({
      components: { UFormField, USelect },
      template: `<UFormField v-slot="{ id }" label="接口地址"><USelect :id="id" model-value="a" :items="[{ value: 'a', label: 'A' }]" /></UFormField>`,
    }), { attachTo: document.body, global: { plugins: [i18n] } })
    ;(page.get('label').element as HTMLLabelElement).click()
    await nextTick()
    expect(page.get('button').attributes('aria-expanded')).toBe('true')
    page.unmount()
  })
})

describe('USwitch 和 UCheckbox', () => {
  it('开关只报告新值，不自己改；禁用后不变', async () => {
    const control = mount(USwitch, { props: { modelValue: false }, attrs: { 'aria-label': '启用' } })
    const button = control.get('button[role="switch"]')
    expect(button.attributes('aria-label')).toBe('启用')
    await button.trigger('click')
    expect(control.emitted('update:modelValue')).toEqual([[true]])
    expect(button.attributes('aria-checked')).toBe('false')
    await control.setProps({ modelValue: true, disabled: true })
    await button.trigger('click')
    expect(control.emitted('update:modelValue')).toHaveLength(1)
  })

  it('点文字也能勾选', async () => {
    const box = mount(UCheckbox, { props: { modelValue: false, label: '同意' }, attachTo: document.body })
    ;(box.get('label').element as HTMLLabelElement).click()
    await nextTick()
    expect(box.emitted('update:modelValue')).toEqual([[true]])
    box.unmount()
  })
})

describe('UTabs', () => {
  it('左右键跳过禁用项并循环，点当前项不重复通知', async () => {
    const tabs = mount(UTabs, {
      props: { modelValue: 'a', content: false, items: [{ value: 'a', label: '甲' }, { value: 'b', label: '乙', disabled: true }, { value: 'c', label: '丙', badge: 0 }] },
      attachTo: document.body,
    })
    const [a, b, c] = tabs.findAll('[role="tab"]')
    expect(c.text()).toContain('0')
    await a.trigger('click')
    await b.trigger('click')
    expect(tabs.emitted('update:modelValue')).toBeUndefined()
    await a.trigger('keydown', { key: 'ArrowRight' })
    expect(document.activeElement).toBe(c.element)
    expect(tabs.emitted('update:modelValue')).toEqual([['c']])
    await tabs.setProps({ modelValue: 'c' })
    await c.trigger('keydown', { key: 'ArrowRight' })
    expect(tabs.emitted('update:modelValue')).toEqual([['c'], ['a']])
    tabs.unmount()
  })
})

describe('显示类组件', () => {
  it('文字按纯文本显示，不执行里面的标签', () => {
    const alert = mount(UAlert, { props: { title: '<b>标题</b>', description: '<img src=x>', icon: 'i-lucide-info' } })
    expect(alert.find('b, img').exists()).toBe(false)
    expect(alert.text()).toContain('<img src=x>')
    expect(mount(UBadge, { props: { label: 0 } }).text()).toBe('0')
  })

  it('每个图标都有内容', () => {
    for (const [name, nodes] of Object.entries(lucideIcons)) {
      expect(nodes.length, name).toBeGreaterThan(0)
      expect(mount(UIcon, { props: { name: `i-lucide-${name}` } }).element.children.length, name).toBe(nodes.length)
    }
  })
})
