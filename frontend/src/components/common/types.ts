/**
 * Common component types
 */

export interface Column {
  key: string
  label: string
  sortable?: boolean
  firstSortOrder?: 'asc' | 'desc'
  wrapText?: boolean
  sortInHeader?: boolean
  class?: string
  formatter?: (value: any, row: any) => string
}
