/**
 * Common component types
 */

export interface Column {
  key: string
  label: string
  sortable?: boolean
  sortInHeader?: boolean
  class?: string
  formatter?: (value: any, row: any) => string
}
