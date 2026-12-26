/** 分站组件共用的类型和颜色对照。类名必须写全，Tailwind 才能扫描到。 */
export type Color = 'primary' | 'neutral' | 'error' | 'warning' | 'success' | 'info'
export type Variant = 'solid' | 'outline' | 'soft' | 'subtle' | 'ghost' | 'link'
export type Size = 'xs' | 'sm' | 'md' | 'lg' | 'xl'

export const textColor: Record<Color, string> = {
  primary: 'text-primary-700 dark:text-primary-300',
  neutral: 'text-gray-700 dark:text-gray-200',
  error: 'text-red-600 dark:text-red-300',
  warning: 'text-amber-700 dark:text-amber-400',
  success: 'text-emerald-700 dark:text-emerald-400',
  info: 'text-sky-700 dark:text-sky-400',
}

export const softBackground: Record<Color, string> = {
  primary: 'bg-primary-100 dark:bg-primary-900/30',
  neutral: 'bg-gray-100 dark:bg-dark-700',
  error: 'bg-red-100 dark:bg-red-900/30',
  warning: 'bg-amber-100 dark:bg-amber-900/30',
  success: 'bg-emerald-100 dark:bg-emerald-900/30',
  info: 'bg-sky-100 dark:bg-sky-900/30',
}

export const paleBackground: Record<Color, string> = {
  primary: 'bg-primary-50 dark:bg-primary-900/20',
  neutral: 'bg-gray-50 dark:bg-dark-800',
  error: 'bg-red-50 dark:bg-red-900/20',
  warning: 'bg-amber-50 dark:bg-amber-900/20',
  success: 'bg-emerald-50 dark:bg-emerald-900/20',
  info: 'bg-sky-50 dark:bg-sky-900/20',
}

export const softBorder: Record<Color, string> = {
  primary: 'border-primary-200 dark:border-primary-700/50',
  neutral: 'border-gray-200 dark:border-dark-600',
  error: 'border-red-200 dark:border-red-800/50',
  warning: 'border-amber-200 dark:border-amber-800/50',
  success: 'border-emerald-200 dark:border-emerald-800/50',
  info: 'border-sky-200 dark:border-sky-800/50',
}
