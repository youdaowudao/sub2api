import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount, shallowMount } from '@vue/test-utils'
import EnterpriseBankTransfer from '@/features/enterprise/EnterpriseBankTransfer.vue'
import UButton from '@/features/enterprise/ui/UButton.vue'
import PaymentView from '../PaymentView.vue'
import { purchaseWallet } from '@/components/payment/paymentFlow'
import { PAYMENT_RECOVERY_STORAGE_KEY } from '@/components/payment/paymentFlow'
import { formatPaymentAmount } from '@/components/payment/currency'
import AmountInput from '@/components/payment/AmountInput.vue'
import SubscriptionPlanCard from '@/components/payment/SubscriptionPlanCard.vue'
import PaymentStatusPanel from '@/components/payment/PaymentStatusPanel.vue'
import en from '@/i18n/locales/en'
import zh from '@/i18n/locales/zh'
import type { CheckoutInfoResponse, MethodLimit, SubscriptionPlan } from '@/types/payment'

describe('PaymentView recharge and existing payment states', () => {
  let wrapper: ReturnType<typeof shallowMount> | undefined
  beforeEach(() => {
    routeState.path = '/purchase'; routeState.query = {}
    window.localStorage.clear(); appStoreState.setPublicSettings({ subscription_enabled: true })
    getCheckoutInfo.mockReset().mockResolvedValue(checkoutInfoFixture())
    createOrder.mockReset(); routerReplace.mockReset(); routerPush.mockReset()
  })
  afterEach(() => { wrapper?.unmount(); wrapper = undefined; appStoreState.setPublicSettings(undefined); companyUser.role = undefined })
  function create() {
    wrapper = shallowMount(PaymentView, { global: { stubs: { AppLayout: { template: '<div><slot /></div>' }, Teleport: true, Transition: false } } })
    return wrapper
  }
  it.each([
    { rate: 80, paid: 12500, extra: 2500, role: 'owner' },
    { rate: 90, paid: 11111.11, extra: 1111.11, role: 'admin' },
    { rate: 100, paid: 10000, extra: 0, role: 'member' },
  ] as const)('uses the site rate in the bank tab for $role at $rate%', async ({ rate, paid, extra, role }) => {
    companyUser.role = role
    getCheckoutInfo.mockResolvedValue(checkoutInfoFixture({ enterprise_billing: { bank_credit_percent: rate, invoice_fee_percent: 7 } }))
    const view = create()
    await flushPromises()
    expect(view.find('[data-tour="recharge-amount"]').exists()).toBe(true)
    const tabs = view.get('[data-tour="recharge-tabs"]').findAll('button')
    expect(tabs[1].text()).toBe('enterprise.transfer')
    await tabs[1].trigger('click')
    const panel = view.getComponent(EnterpriseBankTransfer)
    const rendered = mount(EnterpriseBankTransfer, {
      props: panel.props(),
      global: { stubs: { RouterLink: { props: ['to'], template: '<a><slot /></a>' } } },
    })
    expect(translate).toHaveBeenCalledWith('enterprise.bankTransferExample', expect.objectContaining({
      credit: formatPaymentAmount(10000, 'CNY', 'zh-CN'), paid: formatPaymentAmount(paid, 'CNY', 'zh-CN'),
      extra: formatPaymentAmount(extra, 'CNY', 'zh-CN'),
    }))
    expect(rendered.text().includes('enterprise.bankTransferExtra')).toBe(extra > 0)
    expect(rendered.text().includes('enterprise.applyInvoice')).toBe(role !== 'member')
    if (role !== 'member') {
      expect(rendered.getComponent(UButton).props('to')).toEqual({ path: '/enterprise', query: { tab: 'finance', invoice: 'apply' } })
    }
    expect(getCheckoutInfo).toHaveBeenCalledTimes(1)
    expect(createOrder).not.toHaveBeenCalled()
    rendered.unmount()
  })

  it('keeps a company owner’s site stock purchase separate from the company bank tab', async () => {
    companyUser.role = 'owner'
    routeState.query = { target: 'partner_stock' }
    getCheckoutInfo.mockResolvedValue(checkoutInfoFixture({ target: 'partner_stock', enterprise_billing: { bank_credit_percent: 80, invoice_fee_percent: 6 } }))
    const view = create()
    await flushPromises()
    expect(view.text()).toContain('partner.online.partner_stock')
    expect(view.text()).not.toContain('enterprise.transfer')
    expect(view.findComponent(EnterpriseBankTransfer).exists()).toBe(false)
  })
  it('displays the collection fee as a single deduction and keeps stock separate', async () => {
    getCheckoutInfo.mockResolvedValue(checkoutInfoFixture({ target: 'partner_customer', recharge_fee_rate: 1.6 }))
    create()
    await flushPromises()
    const vm = wrapper!.vm as unknown as { amount: number; creditedAmount: number; totalAmount: number; feeAmount: number }
    vm.amount = 100
    await flushPromises()
    expect(vm.totalAmount).toBe(100)
    expect(vm.creditedAmount).toBe(98.4)
    expect(vm.feeAmount).toBe(1.6)
    vm.amount = 8.75
    await flushPromises()
    expect(vm.creditedAmount).toBe(8.61)
    expect(vm.feeAmount).toBe(0.14)
    vm.amount = 100
    await flushPromises()
    expect(wrapper!.text()).toContain('partner.online.partner_customer')
    expect(wrapper!.text()).toContain('98.40')
    wrapper!.unmount()
    routeState.query = { target: 'partner_stock' }
    getCheckoutInfo.mockResolvedValue(checkoutInfoFixture({ target: 'partner_stock' }))
    create()
    await flushPromises()
    expect(getCheckoutInfo).toHaveBeenLastCalledWith('partner_stock')
    expect(wrapper!.text()).toContain('partner.online.partner_stock')
    const owner = wrapper!.vm as unknown as typeof vm
    owner.amount = 100
    await flushPromises()
    expect(owner.creditedAmount).toBe(100)
    expect(owner.totalAmount).toBe(100)
    const originalKey = purchaseWallet(routeState.query)
    routeState.query = {}
    expect(purchaseWallet(routeState.query)).not.toBe(originalKey)
    wrapper!.unmount()
    getCheckoutInfo.mockResolvedValue(checkoutInfoFixture())
    create()
    await flushPromises()
    expect(getCheckoutInfo.mock.calls.at(-1)).toEqual([])
    expect(wrapper!.text()).not.toContain('partner.online.partner_stock')
  })
  it('stays loading until checkout resolves, then exposes all three normal recharge targets', async () => {
    let done!: (value: ReturnType<typeof checkoutInfoFixture>) => void
    getCheckoutInfo.mockReturnValue(new Promise(resolve => { done = resolve }))
    create(); expect(wrapper!.find('.animate-spin').exists()).toBe(true)
    expect(wrapper!.find('[data-tour="recharge-amount"]').exists()).toBe(false)
    done(checkoutInfoFixture()); await flushPromises(); await flushPromises()
    expect(wrapper!.find('.animate-spin').exists()).toBe(false)
    for (const id of ['recharge-amount', 'recharge-method', 'recharge-submit']) expect(wrapper!.findAll(`[data-tour="${id}"]`)).toHaveLength(1)
    expect(wrapper!.get('[data-tour="recharge-tabs"]').findAll('button')).toHaveLength(2)
    expect(createOrder).not.toHaveBeenCalled()
  })
  it.each([
    { subscriptions: true, balanceDisabled: true, methods: true },
    { subscriptions: false, balanceDisabled: true, methods: true },
    { subscriptions: true, balanceDisabled: false, methods: false },
  ])('reports unavailable when recharge has no usable form: %j', async item => {
    appStoreState.setPublicSettings({ subscription_enabled: item.subscriptions })
    getCheckoutInfo.mockResolvedValue(item.methods
      ? checkoutInfoWithPlansFixture({ checkout: { balance_disabled: item.balanceDisabled } })
      : checkoutInfoFixture({ methods: {}, plans: checkoutInfoWithPlansFixture().data.plans }))
    create(); await flushPromises(); await flushPromises()
    expect(wrapper!.find('[data-tour="recharge-amount"]').exists()).toBe(false)
    expect(wrapper!.find('[data-tour="recharge-submit"]').exists()).toBe(false)
    if (item.balanceDisabled && item.subscriptions) {
      expect(wrapper!.findAllComponents(SubscriptionPlanCard)).toHaveLength(1)
    } else {
      expect(wrapper!.text()).toContain(item.balanceDisabled ? 'payment.billingUnavailable' : 'payment.notAvailable')
    }
    expect(createOrder).not.toHaveBeenCalled()
  })
  it('shows subscription plans and restores the recharge form when switching tabs', async () => {
    routeState.query = { tab: 'subscription' }
    getCheckoutInfo.mockResolvedValue(checkoutInfoWithPlansFixture())
    create(); await flushPromises(); await flushPromises()
    expect(wrapper!.findAllComponents(SubscriptionPlanCard)).toHaveLength(1)
    expect(wrapper!.find('[data-tour="recharge-amount"]').exists()).toBe(false)
    const recharge = wrapper!.findAll('button').find(button => button.text() === 'payment.tabTopUp')!
    await recharge.trigger('click')
    expect(wrapper!.find('[data-tour="recharge-amount"]').exists()).toBe(true)
    expect(wrapper!.findAllComponents(SubscriptionPlanCard)).toHaveLength(0)
    expect(createOrder).not.toHaveBeenCalled()
  })
  it.each([undefined, 'member'] as const)('restores the unpaid order for %s even after new top-ups are disabled', async role => {
    companyUser.role = role
    getCheckoutInfo.mockResolvedValue(checkoutInfoFixture({ balance_disabled: true }))
    const snapshot = { orderId: 901, amount: 10, qrCode: 'isolated-test-qr', expiresAt: '2099-01-01T00:10:00Z', paymentType: 'wxpay', payUrl: '', outTradeNo: 'guide-fixture', clientSecret: '', intentId: '', currency: 'CNY', countryCode: '', paymentEnv: '', payAmount: 10, orderType: 'balance', paymentMode: 'qr', resumeToken: '', createdAt: Date.now() }
    const original = JSON.stringify({ ...snapshot, userId: 7 })
    window.localStorage.setItem(PAYMENT_RECOVERY_STORAGE_KEY, original)
    create(); await flushPromises(); await flushPromises()
    expect(wrapper!.getComponent(PaymentStatusPanel).props('orderId')).toBe(snapshot.orderId)
    expect(wrapper!.find('[data-tour="recharge-submit"]').exists()).toBe(false)
    expect(window.localStorage.getItem(PAYMENT_RECOVERY_STORAGE_KEY)).toBe(original)
    expect(createOrder).not.toHaveBeenCalled()
  })
})

const routeState = vi.hoisted(() => ({
  path: '/purchase',
  query: {} as Record<string, unknown>,
}))

const routerReplace = vi.hoisted(() => vi.fn())
const routerPush = vi.hoisted(() => vi.fn())
const routerResolve = vi.hoisted(() => vi.fn(() => ({ href: '/payment/stripe?mock=1' })))
const createOrder = vi.hoisted(() => vi.fn())
const refreshUser = vi.hoisted(() => vi.fn())
const companyUser = vi.hoisted(() => ({ role: undefined as 'owner' | 'admin' | 'member' | undefined }))
const fetchActiveSubscriptions = vi.hoisted(() => vi.fn().mockResolvedValue(undefined))
const showError = vi.hoisted(() => vi.fn())
const showInfo = vi.hoisted(() => vi.fn())
const showWarning = vi.hoisted(() => vi.fn())
const getCheckoutInfo = vi.hoisted(() => vi.fn())
const bridgeInvoke = vi.hoisted(() => vi.fn())
const translate = vi.hoisted(() => vi.fn((key: string, _params?: Record<string, unknown>) => key))
// Public settings live in a reactive holder so tests can flip feature flags after mount
// and exercise the watchers that react to them.
const appStoreState = vi.hoisted(() => ({
  setPublicSettings: (_value: Record<string, unknown> | undefined) => {},
}))

vi.mock('vue-router', async () => {
  const actual = await vi.importActual<typeof import('vue-router')>('vue-router')
  return {
    ...actual,
    useRoute: () => routeState,
    useRouter: () => ({
      replace: routerReplace,
      push: routerPush,
      resolve: routerResolve,
    }),
  }
})

vi.mock('vue-i18n', async () => {
  const actual = await vi.importActual<typeof import('vue-i18n')>('vue-i18n')
  return {
    ...actual,
    useI18n: () => ({
      locale: { value: 'zh-CN' },
      t: translate,
    }),
  }
})

vi.mock('@/composables/useClipboard', () => ({
  useClipboard: () => ({ copyToClipboard: vi.fn() }),
}))

vi.mock('@/stores/auth', () => ({
  useAuthStore: () => ({
    user: {
      id: 7,
      username: 'demo-user',
      balance: 0,
      enterprise_id: companyUser.role ? 1 : undefined,
      enterprise_role: companyUser.role,
    },
    refreshUser,
  }),
}))

vi.mock('@/stores/payment', () => ({
  usePaymentStore: () => ({
    createOrder,
  }),
}))

vi.mock('@/stores/subscriptions', () => ({
  useSubscriptionStore: () => ({
    activeSubscriptions: [],
    fetchActiveSubscriptions,
  }),
}))

vi.mock('@/stores', async () => {
  const { reactive } = await import('vue')
  const state = reactive({ cachedPublicSettings: undefined as Record<string, unknown> | undefined })
  appStoreState.setPublicSettings = (value) => {
    state.cachedPublicSettings = value
  }
  return {
    useAppStore: () => ({
      showError,
      showInfo,
      showWarning,
      get cachedPublicSettings() {
        return state.cachedPublicSettings
      },
    }),
  }
})

vi.mock('@/api/payment', () => ({
  paymentAPI: {
    getCheckoutInfo,
  },
}))

vi.mock('@/utils/device', () => ({
  isMobileDevice: () => true,
}))

function checkoutInfoFixture(overrides: Partial<CheckoutInfoResponse> = {}) {
  const wxpayMethod: MethodLimit = {
    daily_limit: 0,
    daily_used: 0,
    daily_remaining: 0,
    single_min: 0,
    single_max: 0,
    fee_rate: 0,
    available: true,
  }
  const data: CheckoutInfoResponse = {
    methods: {
      wxpay: wxpayMethod,
    },
    global_min: 0,
    global_max: 0,
    plans: [],
    balance_disabled: false,
    balance_recharge_multiplier: 1,
    subscription_usd_to_cny_rate: 0,
    recharge_fee_rate: 0,
    help_text: '',
    help_image_url: '',
    stripe_publishable_key: '',
  }

  return {
    data: { ...data, ...overrides },
  }
}

function checkoutInfoWithPlansFixture(options: {
  checkout?: Partial<CheckoutInfoResponse>
  method?: Partial<MethodLimit>
  plan?: Partial<SubscriptionPlan>
} = {}) {
  const base = checkoutInfoFixture(options.checkout).data
  const plan: SubscriptionPlan = {
    id: 7,
    group_id: 3,
    name: 'Starter',
    description: '',
    price: 128,
    original_price: 0,
    validity_days: 30,
    validity_unit: 'day',
    rate_multiplier: 1,
    daily_limit_usd: null,
    weekly_limit_usd: null,
    monthly_limit_usd: null,
    features: [],
    group_platform: 'openai',
    sort_order: 1,
    for_sale: true,
    group_name: 'OpenAI',
    ...options.plan,
  }

  return {
    data: {
      ...base,
      methods: {
        ...base.methods,
        wxpay: {
          ...base.methods.wxpay,
          ...options.method,
        },
      },
      plans: [plan],
    },
  }
}

function jsapiOrderFixture(resumeToken: string) {
  return {
    order_id: 123,
    amount: 88,
    pay_amount: 88,
    fee_rate: 0,
    expires_at: '2099-01-01T00:10:00.000Z',
    payment_type: 'wxpay',
    out_trade_no: 'sub2_jsapi_123',
    result_type: 'jsapi_ready' as const,
    resume_token: resumeToken,
    jsapi: {
      appId: 'wx123',
      timeStamp: '1712345678',
      nonceStr: 'nonce',
      package: 'prepay_id=wx123',
      signType: 'RSA',
      paySign: 'signed',
    },
  }
}

function oauthOrderFixture() {
  return {
    order_id: 456,
    amount: 128,
    pay_amount: 128,
    fee_rate: 0,
    expires_at: '2099-01-01T00:10:00.000Z',
    payment_type: 'wxpay',
    result_type: 'oauth_required' as const,
    oauth: {
      authorize_url: '/api/v1/auth/oauth/wechat/payment/start?payment_type=wxpay&redirect=%2Fpurchase%3Ffrom%3Dwechat',
      appid: 'wx123',
      scope: 'snsapi_base',
      redirect_url: '/auth/wechat/payment/callback',
    },
  }
}

async function mountSubscriptionConfirm(options: Parameters<typeof checkoutInfoWithPlansFixture>[0] = {}) {
  vi.useRealTimers()
  routeState.path = '/purchase'
  routeState.query = {
    tab: 'subscription',
    group: '3',
  }
  routerReplace.mockReset().mockResolvedValue(undefined)
  routerPush.mockReset().mockResolvedValue(undefined)
  routerResolve.mockClear()
  createOrder.mockReset()
  refreshUser.mockReset()
  fetchActiveSubscriptions.mockReset().mockResolvedValue(undefined)
  showError.mockReset()
  showInfo.mockReset()
  showWarning.mockReset()
  getCheckoutInfo.mockReset().mockResolvedValue(checkoutInfoWithPlansFixture(options))
  bridgeInvoke.mockReset()
  window.localStorage.clear()
  ;(window as Window & { WeixinJSBridge?: { invoke: typeof bridgeInvoke } }).WeixinJSBridge = undefined

  const wrapper = shallowMount(PaymentView, {
    global: {
      stubs: {
        AppLayout: {
          template: '<div><slot /></div>',
        },
        Teleport: true,
        Transition: false,
      },
    },
  })
  await flushPromises()
  await flushPromises()
  return wrapper
}

async function mountSubscriptionPlanList(planCount: number) {
  vi.useRealTimers()
  routeState.path = '/purchase'
  routeState.query = { tab: 'subscription' }
  routerReplace.mockReset().mockResolvedValue(undefined)
  routerPush.mockReset().mockResolvedValue(undefined)
  routerResolve.mockClear()
  createOrder.mockReset()
  refreshUser.mockReset()
  fetchActiveSubscriptions.mockReset().mockResolvedValue(undefined)
  showError.mockReset()
  showInfo.mockReset()
  showWarning.mockReset()
  const basePlan = checkoutInfoWithPlansFixture().data.plans[0]
  const plans = Array.from({ length: planCount }, (_, index) => ({
    ...basePlan,
    id: index + 1,
    name: `Plan ${index + 1}`,
  }))
  getCheckoutInfo.mockReset().mockResolvedValue(checkoutInfoFixture({ plans }))
  bridgeInvoke.mockReset()
  window.localStorage.clear()
  ;(window as Window & { WeixinJSBridge?: { invoke: typeof bridgeInvoke } }).WeixinJSBridge = undefined

  const wrapper = shallowMount(PaymentView, {
    global: {
      stubs: {
        AppLayout: {
          template: '<div><slot /></div>',
        },
        Teleport: true,
        Transition: false,
      },
    },
  })
  await flushPromises()
  await flushPromises()
  return wrapper
}

describe('PaymentView help text', () => {
  beforeEach(() => {
    vi.useRealTimers()
    routeState.path = '/purchase'
    routeState.query = {}
    createOrder.mockReset()
    window.localStorage.clear()
  })

  async function mountHelp(help_text: string, help_image_url = '') {
    getCheckoutInfo.mockReset().mockResolvedValue(checkoutInfoFixture({ help_text, help_image_url }))
    const wrapper = shallowMount(PaymentView, {
      global: {
        stubs: {
          AppLayout: { template: '<div><slot /></div>' },
          Teleport: true,
          Transition: false,
        },
      },
    })
    await flushPromises()
    return wrapper
  }

  it('renders headings, emphasis, links, and lists in payment help without starting checkout', async () => {
    const wrapper = await mountHelp('## Recharge help\n\n**Read first**\n\n- [Contact support](https://example.com/help)')
    const help = wrapper.get('.markdown-body')
    expect(help.get('h2').text()).toBe('Recharge help')
    expect(help.get('strong').text()).toBe('Read first')
    expect(help.get('li a').attributes('href')).toBe('https://example.com/help')
    expect(createOrder).not.toHaveBeenCalled()
  })

  it('removes scripts, event handlers, and unsafe URLs from rendered help', async () => {
    const wrapper = await mountHelp([
      '<script>alert(1)</script>',
      '<img src="https://example.com/help.png" onerror="alert(1)">',
      '[Unsafe](javascript:alert%281%29)',
      '[Support](https://example.com/help)',
    ].join('\n\n'))
    const help = wrapper.get('.markdown-body')
    expect(help.find('script').exists()).toBe(false)
    expect(help.get('img').attributes('onerror')).toBeUndefined()
    expect(help.findAll('a').map(link => link.attributes('href'))).toEqual([undefined, 'https://example.com/help'])
  })

  it('keeps plain-text soft line breaks and the separate help image preview', async () => {
    const wrapper = await mountHelp('First line\nSecond line', 'https://example.com/help.png')
    const help = wrapper.get('.markdown-body')
    expect(help.get('p').text()).toBe('First line\nSecond line')
    expect(help.find('br').exists()).toBe(false)
    await wrapper.get('img').trigger('click')
    expect(wrapper.findAll('img')).toHaveLength(2)
    expect(wrapper.findAll('img')[1].attributes('src')).toBe('https://example.com/help.png')
  })

  it('keeps image-only help without an empty Markdown container', async () => {
    const wrapper = await mountHelp('', 'https://example.com/help.png')
    expect(wrapper.find('.markdown-body').exists()).toBe(false)
    expect(wrapper.get('img').attributes('src')).toBe('https://example.com/help.png')
  })
})

describe('PaymentView subscription plan grid', () => {
  it.each([3, 4, 6])('keeps %i plans on the existing mobile/tablet/desktop grid', async (planCount) => {
    const wrapper = await mountSubscriptionPlanList(planCount)
    const cards = wrapper.findAllComponents(SubscriptionPlanCard)

    expect(cards).toHaveLength(planCount)
    expect([...(cards[0].element.parentElement?.classList ?? [])]).toEqual(expect.arrayContaining([
      'grid',
      'grid-cols-1',
      'sm:grid-cols-2',
      'lg:grid-cols-3',
    ]))
  })
})

describe('PaymentView recharge currencies and rate preview', () => {
  beforeEach(() => {
    vi.useRealTimers()
    routeState.path = '/purchase'
    routeState.query = {}
    window.localStorage.clear()
    createOrder.mockReset().mockRejectedValue(new Error('isolated checkout stops after payload'))
    translate.mockClear()
  })
  afterEach(() => { translate.mockImplementation((key: string) => key) })

  async function recharge(overrides: Partial<CheckoutInfoResponse> = {}, realAmountInput = false) {
    getCheckoutInfo.mockReset().mockResolvedValue(checkoutInfoFixture(overrides))
    const wrapper = shallowMount(PaymentView, { global: { stubs: {
      AppLayout: { template: '<div><slot /></div>' }, Teleport: true, Transition: false,
      AmountInput: !realAmountInput,
    } } })
    await flushPromises()
    return wrapper
  }
  const rowValue = (wrapper: ReturnType<typeof shallowMount>, key: string) =>
    wrapper.findAll('span').find(span => span.text() === key)!.element.parentElement!.lastElementChild!.textContent!

  it.each([1, 5])('submits the real shortcut value %i through the existing recharge action', async amount => {
    const method = { ...checkoutInfoFixture().data.methods.wxpay, single_min: 1, currency: 'CNY' }
    const wrapper = await recharge({ methods: { wxpay: method } }, true)
    expect(wrapper.find('[data-testid="quick-amount-2000"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="quick-amount-5000"]').exists()).toBe(false)
    await wrapper.get(`[data-testid="quick-amount-${amount}"]`).trigger('click')
    expect(wrapper.get<HTMLButtonElement>('[data-tour="recharge-submit"]').element.disabled).toBe(false)
    await wrapper.get('[data-tour="recharge-submit"]').trigger('click')
    await flushPromises()
    expect(createOrder).toHaveBeenCalledOnce()
    expect(createOrder).toHaveBeenCalledWith(expect.objectContaining({ amount, order_type: 'balance', payment_type: 'wxpay' }))
    wrapper.unmount()
  })

  it.each([
    ['zh', 1, '充值倍率 1:1'], ['zh', 0.5, '充值倍率 1:0.5'],
    ['en', 1, 'Recharge rate 1:1'], ['en', 0.5, 'Recharge rate 1:0.5'],
    ['zh', 0.140845, '充值倍率 1:0.140845'], ['en', 0.140845, 'Recharge rate 1:0.140845'],
  ] as const)('RMB rate %s %s uses compact configured numbers', async (language, rate, text) => {
    const template = (language === 'zh' ? zh : en).payment.rechargeRatePreview
    translate.mockImplementation((key: string, params?: Record<string, unknown>) =>
      key === 'payment.rechargeRatePreview' ? template.replace(/\{(\w+)\}/g, (_, name: string) => String(params?.[name])) : key)
    const wrapper = await recharge({ balance_recharge_multiplier: rate })
    expect.soft(wrapper.text()).not.toContain('1:')
    wrapper.getComponent(AmountInput).vm.$emit('update:modelValue', 10)
    await flushPromises()
    expect.soft(translate).toHaveBeenCalledWith('payment.rechargeRatePreview', { rate: String(rate) })
    expect.soft(wrapper.text()).toContain(text)
    expect.soft(wrapper.text()).not.toContain('1:1.00')
    expect.soft(wrapper.text()).not.toContain('1:0.50')
    expect.soft(wrapper.text()).not.toContain('USD')
    wrapper.getComponent(AmountInput).vm.$emit('update:modelValue', null)
    await flushPromises()
    expect.soft(wrapper.text()).not.toContain(text)
    wrapper.unmount()
  })

  it('RMB rate locale templates match the specification', () => {
    expect.soft(en.payment.rechargeRatePreview).toBe('Recharge rate 1:{rate}')
    expect.soft(zh.payment.rechargeRatePreview).toBe('充值倍率 1:{rate}')
  })

  it('RMB recharge bonus and credited balance exclude dollars', async () => {
    const wrapper = await recharge({ balance_recharge_multiplier: 0.5, recharge_bonus_tiers: [{ min_amount: 100, bonus_percent: 20 }] })
    wrapper.getComponent(AmountInput).vm.$emit('update:modelValue', 100)
    await flushPromises()
    const bonus = wrapper.get('[data-testid="recharge-bonus-row"]').text()
    const credited = wrapper.get('[data-testid="recharge-credited-row"]').text()
    expect.soft(bonus).toContain('+¥10.00')
    expect.soft(credited).toContain('¥60.00')
    expect.soft(bonus).not.toContain('$')
    expect.soft(credited).not.toContain('$')
    wrapper.unmount()
  })

  it.each(['USD', 'HKD', 'CNY'])('preserves %s payment amounts and selected balance order amount', async currency => {
    for (const mode of ['bonus', 'discount']) {
      const wrapper = await recharge({
        balance_recharge_multiplier: 0.5, recharge_fee_rate: 3, recharge_bonus_mode: mode,
        recharge_bonus_tiers: [{ min_amount: 100, bonus_percent: 20 }],
        methods: { stripe: { ...checkoutInfoFixture().data.methods.wxpay, currency } },
      })
      wrapper.getComponent(AmountInput).vm.$emit('update:modelValue', 100)
      await flushPromises()
      const base = rowValue(wrapper, 'payment.paymentAmount')
      expect(base).toBe(formatPaymentAmount(100, currency))
      const paid = rowValue(wrapper, 'payment.actualPay')
      expect(paid).toBe(formatPaymentAmount(mode === 'discount' ? 82.4 : 103, currency))
      const fee = wrapper.findAll('span').find(span => span.text() === 'payment.fee (3%)')!.element.parentElement!.lastElementChild!.textContent!
      expect(fee).toBe(formatPaymentAmount(mode === 'discount' ? 2.4 : 3, currency))
      if (currency !== 'CNY') {
        for (const value of [base, paid, fee]) expect.soft(value).not.toContain('¥')
      } else {
        for (const value of [base, paid, fee]) expect(value).not.toContain('$')
      }
      if (mode === 'discount') {
        const discount = wrapper.get('[data-testid="recharge-discount-row"]').element.lastElementChild!.textContent!
        expect(discount).toBe('-' + formatPaymentAmount(20, currency))
        if (currency !== 'CNY') expect.soft(discount).not.toContain('¥')
        expect(wrapper.find('[data-testid="recharge-bonus-row"]').exists()).toBe(false)
      }
      const submit = wrapper.get('[data-tour="recharge-submit"]')
      expect(submit.attributes('disabled')).toBeUndefined()
      await submit.trigger('click')
      await flushPromises()
      expect(createOrder).toHaveBeenLastCalledWith(expect.objectContaining({ amount: 100, order_type: 'balance', payment_type: 'stripe' }))
      expect(createOrder.mock.calls.at(-1)![0].amount).not.toBe(mode === 'discount' ? 50 : 60)
      wrapper.unmount()
    }
  })

  it('preserves default hidden bonus and credited rows at rate one', async () => {
    const wrapper = await recharge()
    wrapper.getComponent(AmountInput).vm.$emit('update:modelValue', 100)
    await flushPromises()
    expect(wrapper.find('[data-testid="recharge-bonus-row"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="recharge-credited-row"]').exists()).toBe(false)
    wrapper.unmount()
  })
})

describe('PaymentView subscription confirmation amounts', () => {
  it('shows converted CNY pay amount using the subscription rate, not the balance multiplier', async () => {
    const wrapper = await mountSubscriptionConfirm({
      checkout: {
        balance_recharge_multiplier: 0.14,
        subscription_usd_to_cny_rate: 7.15,
      },
      method: {
        currency: 'CNY',
      },
      plan: {
        price: 9.99,
        original_price: 12.99,
      },
    })

    const text = wrapper.text()
    const convertedPrice = formatPaymentAmount(71.43, 'CNY')
    const convertedOriginalPrice = formatPaymentAmount(92.88, 'CNY')

    expect(text).toContain(convertedPrice)
    expect(text).toContain(convertedOriginalPrice)
    expect(text).not.toContain(formatPaymentAmount(9.99, 'CNY'))
    // 换算必须使用订阅汇率（×7.15），而不是余额倍率（÷0.14 = 71.36）
    expect(text).not.toContain(formatPaymentAmount(71.36, 'CNY'))
    expect(wrapper.findAll('button').some(button => button.text().includes(convertedPrice))).toBe(true)
  })

  it('keeps plan price when the subscription rate is not configured or payment currency is not CNY', async () => {
    // opt-in 回归锁：即使余额倍率已配置，未配置订阅汇率时 CNY 订阅仍按 price 直付
    const cnyWrapper = await mountSubscriptionConfirm({
      checkout: {
        balance_recharge_multiplier: 0.14,
        subscription_usd_to_cny_rate: 0,
      },
      method: {
        currency: 'CNY',
      },
      plan: {
        price: 7.99,
      },
    })

    expect(cnyWrapper.text()).toContain(formatPaymentAmount(7.99, 'CNY'))
    expect(cnyWrapper.text()).not.toContain(formatPaymentAmount(57.07, 'CNY'))
    expect(cnyWrapper.text()).not.toContain(formatPaymentAmount(57.13, 'CNY'))

    const usdWrapper = await mountSubscriptionConfirm({
      checkout: {
        subscription_usd_to_cny_rate: 7.15,
      },
      method: {
        currency: 'USD',
      },
      plan: {
        price: 7.99,
        original_price: 9.99,
      },
    })

    expect(usdWrapper.text()).toContain(formatPaymentAmount(7.99, 'USD'))
    expect(usdWrapper.text()).toContain(formatPaymentAmount(9.99, 'USD'))
  })

  it('adds fee rate after CNY rate conversion to match backend pay_amount', async () => {
    const wrapper = await mountSubscriptionConfirm({
      checkout: {
        subscription_usd_to_cny_rate: 7.15,
        recharge_fee_rate: 2.5,
      },
      method: {
        currency: 'CNY',
      },
      plan: {
        price: 9.99,
      },
    })

    const text = wrapper.text()
    const convertedPrice = formatPaymentAmount(71.43, 'CNY')
    const fee = formatPaymentAmount(1.79, 'CNY')
    const total = formatPaymentAmount(73.22, 'CNY')

    expect(text).toContain(convertedPrice)
    expect(text).toContain(fee)
    expect(text).toContain(total)
    expect(wrapper.findAll('button').some(button => button.text().includes(total))).toBe(true)
  })
})

describe('PaymentView payment recovery', () => {
  beforeEach(() => {
    vi.useRealTimers()
    routeState.path = '/purchase'
    routeState.query = {}
    routerReplace.mockReset().mockResolvedValue(undefined)
    routerPush.mockReset().mockResolvedValue(undefined)
    routerResolve.mockClear()
    createOrder.mockReset()
    refreshUser.mockReset()
    fetchActiveSubscriptions.mockReset().mockResolvedValue(undefined)
    showError.mockReset()
    showInfo.mockReset()
    showWarning.mockReset()
    bridgeInvoke.mockReset()
    window.localStorage.clear()
    ;(window as Window & { WeixinJSBridge?: { invoke: typeof bridgeInvoke } }).WeixinJSBridge = undefined
  })

  it('restores a custom EasyPay method as the selected payment method', async () => {
    getCheckoutInfo.mockResolvedValue(checkoutInfoFixture({
      methods: {
        wxpay: checkoutInfoFixture().data.methods.wxpay,
        ldc: {
          daily_limit: 0,
          daily_used: 0,
          daily_remaining: 0,
          single_min: 0,
          single_max: 0,
          fee_rate: 0,
          available: true,
          display_name: 'LDC Pay',
        },
      },
    }))
    window.localStorage.setItem(PAYMENT_RECOVERY_STORAGE_KEY, JSON.stringify({
      orderId: 888,
      amount: 66,
      qrCode: 'ldc-qr',
      expiresAt: '2099-01-01T00:10:00.000Z',
      paymentType: 'ldc',
      payUrl: 'https://pay.example.com/ldc',
      outTradeNo: 'sub2_ldc_888',
      clientSecret: '',
      intentId: '',
      currency: '',
      countryCode: '',
      paymentEnv: '',
      payAmount: 66,
      orderType: 'balance',
      paymentMode: 'popup',
      resumeToken: '',
      createdAt: Date.now(),
    }))

    const wrapper = shallowMount(PaymentView, {
      global: {
        stubs: {
          AppLayout: {
            template: '<div><slot /></div>',
          },
          PaymentStatusPanel: {
            template: '<button data-test="payment-done" @click="$emit(\'done\')" />',
          },
          PaymentMethodSelector: {
            props: ['selected'],
            template: '<div data-test="method-selector">{{ selected }}</div>',
          },
          Teleport: true,
          Transition: false,
        },
      },
    })
    await flushPromises()
    await flushPromises()
    await wrapper.find('[data-test="payment-done"]').trigger('click')
    await flushPromises()

    expect(wrapper.find('[data-test="method-selector"]').text()).toBe('ldc')
  })
})

describe('PaymentView WeChat JSAPI flow', () => {
  beforeEach(() => {
    routeState.path = '/purchase'
    routeState.query = {
      wechat_resume: '1',
      wechat_resume_token: 'resume-token-123',
    }
    routerReplace.mockReset().mockResolvedValue(undefined)
    routerPush.mockReset().mockResolvedValue(undefined)
    routerResolve.mockClear()
    createOrder.mockReset()
    refreshUser.mockReset()
    fetchActiveSubscriptions.mockReset().mockResolvedValue(undefined)
    showError.mockReset()
    showInfo.mockReset()
    showWarning.mockReset()
    getCheckoutInfo.mockReset().mockResolvedValue(checkoutInfoFixture())
    bridgeInvoke.mockReset()
    window.localStorage.clear()
    ;(window as Window & { WeixinJSBridge?: { invoke: typeof bridgeInvoke } }).WeixinJSBridge = {
      invoke: bridgeInvoke,
    }
  })

  it('resets payment state and redirects to /payment/result after JSAPI reports success', async () => {
    createOrder.mockResolvedValue(jsapiOrderFixture('resume-token-123'))
    bridgeInvoke.mockImplementation((_action, _payload, callback) => {
      callback({ err_msg: 'get_brand_wcpay_request:ok' })
    })

    shallowMount(PaymentView, {
      global: {
        stubs: {
          Teleport: true,
          Transition: false,
        },
      },
    })
    await flushPromises()
    await flushPromises()

    expect(routerReplace).toHaveBeenCalledWith({ path: '/purchase', query: {} })
    expect(routerPush).toHaveBeenCalledWith({
      path: '/payment/result',
      query: {
        order_id: '123',
        out_trade_no: 'sub2_jsapi_123',
        resume_token: 'resume-token-123',
      },
    })
    expect(window.localStorage.getItem(PAYMENT_RECOVERY_STORAGE_KEY)).toBeNull()
  })

  it('resets payment state when JSAPI reports cancellation', async () => {
    createOrder.mockResolvedValue(jsapiOrderFixture('resume-token-cancel'))
    bridgeInvoke.mockImplementation((_action, _payload, callback) => {
      callback({ err_msg: 'get_brand_wcpay_request:cancel' })
    })

    shallowMount(PaymentView, {
      global: {
        stubs: {
          Teleport: true,
          Transition: false,
        },
      },
    })
    await flushPromises()
    await flushPromises()

    expect(showInfo).toHaveBeenCalledWith('payment.qr.cancelled')
    expect(routerPush).not.toHaveBeenCalled()
    expect(window.localStorage.getItem(PAYMENT_RECOVERY_STORAGE_KEY)).toBeNull()
  })

  it('clears stale recovery state when JSAPI never becomes available', async () => {
    vi.useFakeTimers()
    createOrder.mockResolvedValue(jsapiOrderFixture('resume-token-missing-bridge'))
    ;(window as Window & { WeixinJSBridge?: { invoke: typeof bridgeInvoke } }).WeixinJSBridge = undefined

    const wrapper = shallowMount(PaymentView, {
      global: {
        stubs: {
          Teleport: true,
          Transition: false,
        },
      },
    })

    await flushPromises()
    await vi.advanceTimersByTimeAsync(4000)
    await flushPromises()
    await flushPromises()

    expect(showError).toHaveBeenCalledWith(
      'payment.errors.wechatJsapiUnavailable payment.errors.wechatOpenInWeChatHint',
    )
    expect(routerPush).not.toHaveBeenCalled()
    expect(window.localStorage.getItem(PAYMENT_RECOVERY_STORAGE_KEY)).toBeNull()
    expect(wrapper.html()).not.toContain('payment-status-panel-stub')
  })

  it('clears a stale recovery snapshot before handling wechat resume callback params', async () => {
    createOrder.mockRejectedValueOnce(new Error('resume failed'))
    window.localStorage.setItem(PAYMENT_RECOVERY_STORAGE_KEY, JSON.stringify({
      orderId: 999,
      amount: 66,
      qrCode: 'stale-qr',
      expiresAt: '2099-01-01T00:10:00.000Z',
      paymentType: 'alipay',
      payUrl: 'https://pay.example.com/stale',
      outTradeNo: 'stale-out-trade-no',
      clientSecret: '',
      intentId: '',
      currency: '',
      countryCode: '',
      paymentEnv: '',
      payAmount: 66,
      orderType: 'balance',
      paymentMode: 'popup',
      resumeToken: '',
      createdAt: Date.UTC(2099, 0, 1, 0, 0, 0),
    }))

    shallowMount(PaymentView, {
      global: {
        stubs: {
          Teleport: true,
          Transition: false,
        },
      },
    })
    await flushPromises()
    await flushPromises()

    expect(createOrder).toHaveBeenCalledWith(expect.objectContaining({
      wechat_resume_token: 'resume-token-123',
    }))
    expect(window.localStorage.getItem(PAYMENT_RECOVERY_STORAGE_KEY)).toBeNull()
  })

  it('keeps subscription resume context for token-only WeChat callbacks', async () => {
    routeState.query = {
      wechat_resume: '1',
      wechat_resume_token: 'resume-subscription-7',
      payment_type: 'wxpay_direct',
      order_type: 'subscription',
      plan_id: '7',
    }
    getCheckoutInfo.mockResolvedValue(checkoutInfoWithPlansFixture())
    createOrder.mockResolvedValue(oauthOrderFixture())

    const originalLocation = window.location
    const locationState = {
      href: 'http://localhost/purchase',
      origin: 'http://localhost',
    }
    Object.defineProperty(window, 'location', {
      configurable: true,
      value: locationState,
    })

    shallowMount(PaymentView, {
      global: {
        stubs: {
          Teleport: true,
          Transition: false,
        },
      },
    })
    await flushPromises()
    await flushPromises()

    expect(routerReplace).toHaveBeenCalledWith({ path: '/purchase', query: {} })
    expect(createOrder).toHaveBeenCalledWith(expect.objectContaining({
      payment_type: 'wxpay',
      order_type: 'subscription',
      plan_id: 7,
      wechat_resume_token: 'resume-subscription-7',
    }))
    expect(locationState.href).toContain('/api/v1/auth/oauth/wechat/payment/start?')
    expect(new URL(locationState.href, 'http://localhost').searchParams.get('redirect')).toBe(
      '/purchase?from=wechat&payment_type=wxpay&order_type=subscription&plan_id=7',
    )

    Object.defineProperty(window, 'location', {
      configurable: true,
      value: originalLocation,
    })
  })

  it('falls back to QR flow when mobile WeChat payment is unavailable', async () => {
    routeState.query = {
      wechat_resume: '1',
      wechat_resume_token: 'resume-token-h5',
      payment_type: 'wxpay_direct',
    }
    createOrder
      .mockRejectedValueOnce({ reason: 'WECHAT_H5_NOT_AUTHORIZED' })
      .mockResolvedValueOnce({
        order_id: 778,
        amount: 88,
        pay_amount: 88,
        fee_rate: 0,
        expires_at: '2099-01-01T00:10:00.000Z',
        payment_type: 'wxpay',
        qr_code: 'weixin://wxpay/bizpayurl?pr=fallback-native',
        out_trade_no: 'sub2_qr_778',
      })

    shallowMount(PaymentView, {
      global: {
        stubs: {
          Teleport: true,
          Transition: false,
        },
      },
    })
    await flushPromises()
    await flushPromises()

    expect(createOrder).toHaveBeenNthCalledWith(1, expect.objectContaining({
      payment_type: 'wxpay',
      is_mobile: true,
      wechat_resume_token: 'resume-token-h5',
    }))
    expect(createOrder).toHaveBeenNthCalledWith(2, expect.objectContaining({
      payment_type: 'wxpay',
      is_mobile: false,
      payment_source: 'hosted_redirect',
    }))
    expect(showWarning).toHaveBeenCalledWith('payment.errors.mobilePaymentFallbackToQr')
    expect(showError).not.toHaveBeenCalled()
    expect(window.localStorage.getItem(PAYMENT_RECOVERY_STORAGE_KEY)).toContain('weixin://wxpay/bizpayurl?pr=fallback-native')
  })
})

describe('PaymentView subscription feature flag', () => {
  afterEach(() => {
    appStoreState.setPublicSettings(undefined)
  })

  function tabLabels(wrapper: Awaited<ReturnType<typeof mountSubscriptionPlanList>>) {
    return wrapper
      .findAll('button')
      .map((button) => button.text())
      .filter((text) => text === 'payment.tabTopUp' || text === 'payment.tabSubscribe')
  }

  it('keeps the top-up / subscribe switcher when subscription_enabled is absent (opt-out default)', async () => {
    const wrapper = await mountSubscriptionPlanList(2)

    expect(tabLabels(wrapper)).toEqual(['payment.tabTopUp', 'payment.tabSubscribe'])
    expect(wrapper.findAllComponents(SubscriptionPlanCard)).toHaveLength(2)
  })

  it('drops the subscribe tab, hides the switcher and ignores ?tab=subscription when subscriptions are disabled', async () => {
    appStoreState.setPublicSettings({ subscription_enabled: false })
    const wrapper = await mountSubscriptionPlanList(2)

    expect(tabLabels(wrapper)).toEqual([])
    expect(wrapper.findAllComponents(SubscriptionPlanCard)).toHaveLength(0)
    expect(wrapper.text()).toContain('payment.rechargeAccount')
  })

  it('shows an unavailable notice instead of a doomed top-up form when balance recharge is disabled too', async () => {
    appStoreState.setPublicSettings({ subscription_enabled: false })
    const wrapper = await mountSubscriptionConfirm({ checkout: { balance_disabled: true } })

    expect(tabLabels(wrapper)).toEqual([])
    expect(wrapper.findAllComponents(SubscriptionPlanCard)).toHaveLength(0)
    expect(wrapper.text()).not.toContain('payment.confirmSubscription')
    expect(wrapper.text()).not.toContain('payment.rechargeAccount')
    expect(wrapper.text()).toContain('payment.billingUnavailable')
    wrapper.unmount()
  })

  it('falls back from the subscribe tab to top-up when the flag flips off after mount', async () => {
    const wrapper = await mountSubscriptionPlanList(2)
    expect(wrapper.findAllComponents(SubscriptionPlanCard)).toHaveLength(2)

    appStoreState.setPublicSettings({ subscription_enabled: false })
    await flushPromises()

    expect(tabLabels(wrapper)).toEqual([])
    expect(wrapper.findAllComponents(SubscriptionPlanCard)).toHaveLength(0)
    expect(wrapper.text()).toContain('payment.rechargeAccount')
    wrapper.unmount()
  })

  it('enters the subscribe tab when a subscription-only site turns subscriptions back on', async () => {
    appStoreState.setPublicSettings({ subscription_enabled: false })
    const wrapper = await mountSubscriptionConfirm({ checkout: { balance_disabled: true } })
    expect(wrapper.text()).toContain('payment.billingUnavailable')

    appStoreState.setPublicSettings({ subscription_enabled: true })
    await flushPromises()

    expect(wrapper.text()).not.toContain('payment.billingUnavailable')
    expect(wrapper.text()).not.toContain('payment.rechargeAccount')
    expect(wrapper.findAllComponents(SubscriptionPlanCard).length).toBeGreaterThan(0)
    wrapper.unmount()
  })
})
