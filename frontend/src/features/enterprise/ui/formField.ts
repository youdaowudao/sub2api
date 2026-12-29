import { computed, inject, useAttrs, type ComputedRef, type InjectionKey } from 'vue'
import type { Size } from './theme'

export interface FormFieldContext {
  id: string
  label?: string
  size?: Size
  invalid: boolean
  describedBy?: string
}

export const formFieldKey: InjectionKey<ComputedRef<FormFieldContext>> = Symbol('partner-form-field')

/** 输入类组件从外层 UFormField 取编号、大小和出错状态；单独使用时用自己的。 */
export function useFormField(props: { id?: string; size?: Size }) {
  const field = inject(formFieldKey, undefined)
  const attrs = useAttrs()
  return {
    id: computed(() => props.id ?? field?.value.id),
    size: computed<Size>(() => props.size ?? field?.value.size ?? 'md'),
    label: computed(() => field?.value.label),
    invalid: computed(() => field?.value.invalid ?? false),
    aria: computed(() => ({
      'aria-invalid': field?.value.invalid || undefined,
      'aria-describedby': (attrs['aria-describedby'] as string | undefined) ?? field?.value.describedBy,
    })),
  }
}
