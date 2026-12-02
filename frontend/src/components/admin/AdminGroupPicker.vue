<template>
  <div class="relative">
    <!-- 收起态与筛选栏其他字段同尺寸（同 .input / Select 触发器：42px、边框、圆角）；展开弹层与用户端一致 -->
    <button
      ref="triggerRef"
      :id="id"
      type="button"
      :disabled="disabled"
      :aria-label="ariaLabel"
      :aria-describedby="($attrs['aria-describedby'] as string | undefined)"
      :aria-invalid="error || ($attrs['aria-invalid'] as boolean | undefined)"
      :aria-expanded="isOpen"
      @click="openGroupSelector"
      :class="[
        'input flex h-[42px] cursor-pointer items-center justify-between gap-2 py-0 text-left hover:border-gray-300 dark:hover:border-dark-500',
        wrapSelectedName && '!h-auto min-h-9 !px-2.5 !py-1.5',
        isOpen && 'border-primary-500 ring-2 ring-primary-500/30',
        error && 'input-error',
        disabled && 'opacity-60',
      ]"
      :title="selectedOption?.label || t('keys.clickToChangeGroup')"
    >
      <span class="flex min-w-0 flex-1 items-center overflow-hidden">
      <GroupBadge
        v-if="selectedOption?.platform && !selectedSpecialOption"
        class="min-w-0 max-w-full"
        :name="selectedOption.label"
        :platform="selectedOption.platform"
        :subscription-type="selectedOption.subscriptionType"
        :rate-multiplier="selectedOption.rate"
        :user-rate-multiplier="selectedOption.userRate"
        :peak-rate-enabled="selectedOption.peakRateEnabled"
        :peak-start="selectedOption.peakStart"
        :peak-end="selectedOption.peakEnd"
        :peak-rate-multiplier="selectedOption.peakRateMultiplier"
        :truncate="!wrapSelectedName"
      />
      <span
        v-else
        :class="[
          wrapSelectedName ? 'min-w-0 whitespace-normal [overflow-wrap:anywhere]' : 'truncate',
          selectedSpecialOption || selectedOption ? 'text-gray-900 dark:text-gray-100' : 'text-gray-400 dark:text-dark-400',
        ]"
      >{{
        selectedSpecialOption?.label ?? selectedOption?.label ?? (/^[1-9]\d*$/.test(String(modelValue)) ? t('admin.accounts.groupIdLabel', { id: modelValue }) : placeholder ?? t('keys.noGroup'))
      }}</span>
      </span>
      <svg
        class="h-4 w-4 flex-shrink-0 text-gray-400 transition-transform duration-200 dark:text-dark-400"
        :class="isOpen && 'rotate-180'"
        fill="none"
        stroke="currentColor"
        viewBox="0 0 24 24"
        stroke-width="2"
        aria-hidden="true"
      >
        <path stroke-linecap="round" stroke-linejoin="round" d="M19.5 8.25l-7.5 7.5-7.5-7.5" />
      </svg>
    </button>
    <!-- Group Selector Dropdown (Teleported to body to avoid overflow clipping) -->
    <Teleport to="body">
      <GroupPickerOverlay v-if="isOpen" :anchor="triggerRef" :columns="columnCount">
        <div ref="dropdownRef" class="rounded-xl bg-white shadow-lg ring-1 ring-black/5 dark:bg-dark-800 dark:ring-white/10">
          <!-- Search box -->
          <div class="border-b border-gray-100 p-2 dark:border-dark-700">
            <div class="relative">
              <svg class="absolute left-2.5 top-1/2 h-4 w-4 -translate-y-1/2 text-gray-400" fill="none" stroke="currentColor" viewBox="0 0 24 24" stroke-width="2">
                <path stroke-linecap="round" stroke-linejoin="round" d="M21 21l-6-6m2-5a7 7 0 11-14 0 7 7 0 0114 0z" />
              </svg>
              <input
                v-model="groupSearchQuery"
                type="text"
                class="w-full rounded-lg border border-gray-200 bg-gray-50 py-1.5 pl-8 pr-3 text-sm text-gray-900 placeholder-gray-400 outline-none focus:border-primary-300 focus:ring-1 focus:ring-primary-300 dark:border-dark-600 dark:bg-dark-700 dark:text-white dark:placeholder-gray-500 dark:focus:border-primary-600 dark:focus:ring-primary-600"
                :placeholder="t('keys.searchGroup')"
                @click.stop
              />
            </div>
          </div>
          <div class="p-1.5">
            <button
              v-for="option in specialOptions"
              :key="`${typeof option.value}:${option.value}`"
              type="button"
              @click="changeGroup(option)"
              :class="[
                'flex w-full items-center justify-between rounded-lg px-3 py-2.5 text-sm transition-colors',
                'border-b border-gray-100 last:border-0 dark:border-dark-700',
                modelValue === option.value
                  ? 'bg-primary-50 dark:bg-primary-900/20'
                  : 'hover:bg-gray-100 dark:hover:bg-dark-700'
              ]"
              :title="option.label"
            >
              <span class="text-sm text-gray-500 dark:text-gray-400">{{ option.label }}</span>
            </button>
            <CategorizedGroupList columns :groups="visibleGroups" #default="{ group: { option } }">
              <button
                type="button"
                :disabled="option.disabled"
                :title="option.description || option.label"
                class="flex w-full items-center rounded-lg border-b border-gray-100 px-3 py-2.5 text-sm last:border-0 dark:border-dark-700"
                :class="modelValue === option.value ? 'bg-primary-50 dark:bg-primary-900/20' : 'hover:bg-gray-100 dark:hover:bg-dark-700'"
                @click="changeGroup(option)"
              >
                <GroupOptionItem
                  v-if="option.platform"
                  :name="option.label"
                  :platform="option.platform"
                  :subscription-type="option.subscriptionType"
                  :rate-multiplier="option.rate"
                  :user-rate-multiplier="option.userRate"
                  :peak-rate-enabled="option.peakRateEnabled"
                  :peak-start="option.peakStart"
                  :peak-end="option.peakEnd"
                  :peak-rate-multiplier="option.peakRateMultiplier"
                  :description="option.description"
                  wrap-name
                  :selected="modelValue === option.value"
                />
                <span v-else class="text-left text-sm">{{ option.label }}</span>
              </button>
            </CategorizedGroupList>
            <button
              v-for="option in fallbackOptions"
              :key="`${typeof option.value}:${option.value}`"
              type="button"
              :disabled="option.disabled"
              :title="option.label"
              class="w-full rounded-lg px-3 py-2.5 text-left text-sm"
              :class="modelValue === option.value ? 'bg-primary-50 dark:bg-primary-900/20' : 'hover:bg-gray-100 dark:hover:bg-dark-700'"
              @click="changeGroup(option)"
            >
              {{ option.label }}
            </button>
            <div v-if="visibleGroups.length === 0 && fallbackOptions.length === 0" class="py-4 text-center text-sm text-gray-400 dark:text-gray-500">
              {{ t('keys.noGroupFound') }}
            </div>
          </div>
        </div>
      </GroupPickerOverlay>
    </Teleport>
  </div>
</template>

<script setup lang="ts">
import { computed, ref, watch, onMounted, onUnmounted } from 'vue'
import { useI18n } from 'vue-i18n'
import { groupCategory, groupIconPlatform } from '@/utils/groupDisplay'
import type { Group, GroupPlatform, SubscriptionType } from '@/types'
import type { SelectOption } from '@/components/common/Select.vue'
import GroupBadge from '@/components/common/GroupBadge.vue'
import GroupOptionItem from '@/components/common/GroupOptionItem.vue'
import CategorizedGroupList from '@/components/common/CategorizedGroupList.vue'
import GroupPickerOverlay from '@/components/common/GroupPickerOverlay.vue'

type PickerValue = number | string | null
type PickerGroup = Pick<Group, 'id'> & { platform: string } & Partial<Pick<Group,
  'display_category' | 'display_icon' | 'sort_order' | 'description' | 'subscription_type' |
  'rate_multiplier' | 'peak_rate_enabled' | 'peak_start' | 'peak_end' | 'peak_rate_multiplier'>>
interface PickerOption extends SelectOption {
  value: PickerValue
  platform?: GroupPlatform
  subscriptionType?: SubscriptionType
  rate?: number
  userRate?: number | null
  peakRateEnabled?: boolean
  peakStart?: string
  peakEnd?: string
  peakRateMultiplier?: number
  description?: string | null
}

const props = defineProps<{
  modelValue: PickerValue
  groups: PickerGroup[]
  specialOptions: { value: null | string; label: string }[]
  options: SelectOption[]
  disabled?: boolean
  id?: string
  ariaLabel?: string
  wrapSelectedName?: boolean
  /** 未选中任何项时的提示文字 */
  placeholder?: string
  /** 校验失败时显示红色边框 */
  error?: boolean
}>()
const emit = defineEmits<{
  'update:modelValue': [value: PickerValue]
  change: [value: PickerValue, option: SelectOption]
}>()
const { t } = useI18n()
const isSpecialOption = (option: { value: PickerValue }) => props.specialOptions.some(special => special.value === option.value)
const groupOptions = computed<PickerOption[]>(() => {
  const groupsByID = new Map(props.groups.map(group => [String(group.id), group]))
  return props.options.filter((option): option is PickerOption =>
    typeof option.value !== 'boolean' && option.kind !== 'group' && !isSpecialOption(option as PickerOption)
  ).map(option => {
    const group = groupsByID.get(String(option.value))
    if (!group) return option
    return {
      ...option,
      platform: option.platform ?? groupIconPlatform(group) as GroupPlatform,
      subscriptionType: option.subscriptionType ?? group.subscription_type,
      rate: option.rate ?? group.rate_multiplier,
      description: option.description ?? group.description,
      peakRateEnabled: option.peakRateEnabled ?? group.peak_rate_enabled,
      peakStart: option.peakStart ?? group.peak_start,
      peakEnd: option.peakEnd ?? group.peak_end,
      peakRateMultiplier: option.peakRateMultiplier ?? group.peak_rate_multiplier,
    }
  })
})
const selectedOption = computed(() => groupOptions.value.find(option => option.value === props.modelValue))
const selectedSpecialOption = computed(() => props.specialOptions.find(option => option.value === props.modelValue))
const isOpen = ref(false)
const triggerRef = ref<HTMLElement | null>(null)
const dropdownRef = ref<HTMLElement | null>(null)
const groupSearchQuery = ref('')

const filteredGroupOptions = computed(() => {
  const query = groupSearchQuery.value.trim().toLowerCase()
  if (!query) return groupOptions.value
  return groupOptions.value.filter((opt) => {
    return opt.label.toLowerCase().includes(query) ||
      (opt.description && opt.description.toLowerCase().includes(query))
  })
})

const visibleGroups = computed(() => {
  const optionsByID = new Map(filteredGroupOptions.value.map(option => [String(option.value), option]))
  return props.groups.flatMap(group => {
    const option = optionsByID.get(String(group.id))
    return option ? [{ ...group, option }] : []
  })
})
const columnCount = computed(() => new Set(visibleGroups.value.map(groupCategory)).size)
const fallbackOptions = computed(() => {
  const knownIDs = new Set(props.groups.map(group => String(group.id)))
  return filteredGroupOptions.value.filter(option => !knownIDs.has(String(option.value)))
})

const openGroupSelector = () => {
  if (props.disabled) return
  isOpen.value = !isOpen.value
  if (isOpen.value) groupSearchQuery.value = ''
}

const closeGroupSelector = () => {
  isOpen.value = false
}

const changeGroup = (option: PickerOption) => {
  if (option.disabled) return
  emit('update:modelValue', option.value)
  emit('change', option.value, props.options.find(original => original.value === option.value) ?? option)
  closeGroupSelector()
  triggerRef.value?.focus()
}

const onDocumentClick = (event: MouseEvent) => {
  const target = event.target as Node
  if (!triggerRef.value?.contains(target) && !dropdownRef.value?.contains(target)) {
    closeGroupSelector()
  }
}

const onKeyDown = (event: KeyboardEvent) => {
  if (isOpen.value && event.key === 'Escape') {
    event.stopImmediatePropagation()
    closeGroupSelector()
    triggerRef.value?.focus()
  }
}

const onScroll = (event: Event) => {
  const viewport = dropdownRef.value?.closest('.group-picker-viewport')
  if (isOpen.value && event.target !== viewport) closeGroupSelector()
}

watch(() => props.disabled, disabled => { if (disabled) closeGroupSelector() })

onMounted(() => {
  document.addEventListener('click', onDocumentClick, true)
  document.addEventListener('keydown', onKeyDown, true)
  window.addEventListener('scroll', onScroll, true)
  window.addEventListener('resize', closeGroupSelector)
})

onUnmounted(() => {
  document.removeEventListener('click', onDocumentClick, true)
  document.removeEventListener('keydown', onKeyDown, true)
  window.removeEventListener('scroll', onScroll, true)
  window.removeEventListener('resize', closeGroupSelector)
})
</script>
