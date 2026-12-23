<script setup lang="ts">
import { reactive, ref, watchEffect } from 'vue'
import {
  UAlert, UBadge, UButton, UCheckbox, UForm, UFormField, UIcon, UInput, USelect, USwitch, UTabs, UTextarea,
} from '@/components/partner-ui'
import type { Color, Size, Variant } from '@/components/partner-ui/theme'

const colors: Array<[Color, string]> = [
  ['primary', '主要'], ['neutral', '普通'], ['success', '成功'], ['warning', '注意'], ['error', '危险'], ['info', '说明'],
]
const variants: Array<[Variant, string]> = [
  ['solid', '实心'], ['outline', '描边'], ['subtle', '浅底带边'], ['soft', '浅底'], ['ghost', '无底'],
]
const sizes: Size[] = ['xs', 'sm', 'md', 'lg']

const dark = ref(false)
watchEffect(() => document.documentElement.classList.toggle('dark', dark.value))

const tab = ref<string | number>('customers')
const tabs = [
  { value: 'customers', label: '客户', icon: 'i-lucide-users', badge: 3 },
  { value: 'brand', label: '品牌', icon: 'i-lucide-palette' },
  { value: 'log', label: '操作记录', icon: 'i-lucide-history' },
  { value: 'later', label: '还没开放', disabled: true },
]

const search = ref('')
const customers = [
  { email: 'wang@example.com', balance: '¥128.50', status: '正常', color: 'success' as Color },
  { email: 'li.very.long.address.for.testing@example.com', balance: '¥0.00', status: '余额不足', color: 'warning' as Color },
  { email: 'zhang@example.com', balance: '¥36.20', status: '已停用', color: 'error' as Color },
]

const brand = reactive({ name: '老李 AI', site: 'laoli.com', markup: 20 as number | string, note: '', plan: 'www', open: true, agree: false })
const plans = [{ value: 'www', label: '用 api.laoli.com' }, { value: 'split', label: '接口另用一个域名' }]
const saving = ref(false)
const saved = ref(0)
function save() {
  saving.value = true
  setTimeout(() => {
    saving.value = false
    saved.value += 1
  }, 1200)
}
</script>

<template>
  <main class="mx-auto max-w-5xl space-y-6 px-4 py-6">
    <header class="flex flex-wrap items-center justify-between gap-3">
      <div>
        <h1 class="text-xl font-semibold text-highlighted">分站组件样例</h1>
        <p class="mt-1 text-sm text-muted">数据都是假的，点了不会保存。看按钮、颜色、大小合不合适。</p>
      </div>
      <UButton
        color="neutral"
        variant="outline"
        :label="dark ? '换成浅色' : '换成深色'"
        data-testid="theme"
        @click="dark = !dark"
      />
    </header>

    <section class="card p-4 sm:p-6">
      <h2 class="mb-1 font-semibold text-highlighted">放在一起的样子</h2>
      <p class="mb-4 text-sm text-muted">大概就是以后站长后台里一页的感觉。</p>
      <div class="overflow-x-auto"><UTabs v-model="tab" :items="tabs" :content="false" class="w-max min-w-full" /></div>

      <div v-if="tab === 'customers'" class="pt-4">
        <div class="mb-3 flex flex-wrap items-center gap-2">
          <UInput v-model.trim="search" icon="i-lucide-search" placeholder="搜邮箱" class="w-full sm:w-60" size="sm" />
          <UButton icon="i-lucide-user-plus" size="sm" label="新建客户" />
          <UButton icon="i-lucide-refresh-cw" size="sm" color="neutral" variant="outline" aria-label="刷新" />
        </div>
        <ul class="divide-y divide-default rounded-xl border border-default">
          <li
            v-for="row in customers.filter(item => item.email.includes(search))"
            :key="row.email"
            class="flex flex-wrap items-center gap-x-4 gap-y-2 px-4 py-3 text-sm"
          >
            <span class="wrap-anywhere min-w-0 flex-1 basis-48 text-default">{{ row.email }}</span>
            <span class="w-20 text-right tabular-nums text-highlighted">{{ row.balance }}</span>
            <span class="w-20"><UBadge :label="row.status" :color="row.color" size="xs" /></span>
            <span class="flex gap-1.5">
              <UButton size="xs" variant="soft" label="加款" />
              <UButton size="xs" variant="soft" color="error" label="停用" />
            </span>
          </li>
        </ul>
      </div>

      <UForm v-else-if="tab === 'brand'" id="brand" :state="brand" class="grid gap-4 pt-4 sm:grid-cols-2" @submit="save">
        <UFormField label="网站名称" required><UInput v-model.trim="brand.name" class="w-full" maxlength="20" /></UFormField>
        <UFormField label="域名" :error="brand.site.includes('.') ? undefined : '域名要像 laoli.com 这样'" help="一天最多改一次">
          <UInput v-model.trim="brand.site" class="w-full" icon="i-lucide-globe" />
        </UFormField>
        <UFormField label="加价" hint="默认 20%">
          <UInput v-model="brand.markup" type="number" min="0" class="w-full"><template #trailing>%</template></UInput>
        </UFormField>
        <UFormField v-slot="{ id }" label="接口地址"><USelect :id="id" v-model="brand.plan" :items="plans" /></UFormField>
        <UFormField label="网站公告" class="sm:col-span-2"><UTextarea v-model="brand.note" class="w-full" placeholder="客户登录后能看到" /></UFormField>
        <USwitch v-model="brand.open" label="开放注册" description="关掉后，新客户不能注册" />
        <UCheckbox v-model="brand.agree" label="改价后马上生效" />
        <div class="flex items-center gap-3 sm:col-span-2">
          <UButton type="submit" label="保存" icon="i-lucide-save" :loading="saving" :disabled="!brand.name" data-testid="save" />
          <span class="text-sm text-muted" data-testid="saved">已保存 {{ saved }} 次</span>
        </div>
      </UForm>

      <UAlert v-else class="mt-4" icon="i-lucide-history" color="neutral" title="还没有记录" />
    </section>

    <section class="card space-y-3 p-4 sm:p-6">
      <h2 class="font-semibold text-highlighted">按钮</h2>
      <div v-for="[variant, name] in variants" :key="variant" class="flex flex-wrap items-center gap-2">
        <span class="w-20 text-xs text-muted">{{ name }}</span>
        <UButton v-for="[color, label] in colors" :key="color" :color="color" :variant="variant" :label="label" size="sm" />
      </div>
      <div class="flex flex-wrap items-center gap-2">
        <span class="w-20 text-xs text-muted">大小</span>
        <UButton v-for="size in sizes" :key="size" :size="size" label="保存" icon="i-lucide-check" />
      </div>
      <div class="flex flex-wrap items-center gap-2">
        <span class="w-20 text-xs text-muted">状态</span>
        <UButton size="sm" label="加载中" loading />
        <UButton size="sm" label="不能点" disabled />
        <UButton size="sm" color="neutral" variant="outline" icon="i-lucide-copy" aria-label="复制" />
        <UButton size="sm" variant="link" label="文字链接" />
      </div>
    </section>

    <section class="card space-y-3 p-4 sm:p-6">
      <h2 class="font-semibold text-highlighted">小标签</h2>
      <div v-for="variant in (['subtle', 'outline', 'solid'] as const)" :key="variant" class="flex flex-wrap items-center gap-2">
        <UBadge v-for="[color, label] in colors" :key="color" :color="color" :variant="variant" :label="label" />
        <UBadge v-for="[color, label] in colors" :key="`${color}-xs`" :color="color" :variant="variant" :label="label" size="xs" />
      </div>
    </section>

    <section class="card space-y-3 p-4 sm:p-6">
      <h2 class="font-semibold text-highlighted">提示框</h2>
      <UAlert color="info" icon="i-lucide-info" title="解析还没生效" description="域名解析一般几分钟生效，最长可能要一天。" />
      <UAlert color="success" icon="i-lucide-check-circle-2" title="网站已经打开" />
      <UAlert color="warning" icon="i-lucide-triangle-alert" description="分站钱包余额不多了，记得去充值。">
        <template #actions><UButton size="xs" color="warning" variant="outline" label="去充值" /></template>
      </UAlert>
      <UAlert color="error" icon="i-lucide-ban" title="网站已暂停" description="客户现在打不开网站，也不能调用接口。你仍然可以提现。" />
    </section>

    <section class="card p-4 sm:p-6">
      <h2 class="mb-3 font-semibold text-highlighted">图标</h2>
      <div class="flex flex-wrap gap-3 text-default">
        <UIcon v-for="name in ['wallet', 'banknote-arrow-up', 'store', 'ticket', 'megaphone', 'shield-check', 'key-round', 'trending-up', 'gift', 'server', 'lock', 'trash-2']" :key="name" :name="`i-lucide-${name}`" class="size-5" />
      </div>
    </section>
  </main>
</template>
