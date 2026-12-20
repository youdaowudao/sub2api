export function sidebarTourId(path: string): string | undefined {
  if (path === '/affiliate') return 'sidebar-affiliate'
  if (path === '/keys') return 'sidebar-my-keys'
  if (path === '/purchase') return 'sidebar-purchase'
  if (path === '/orders') return 'sidebar-orders'
  const match = path.match(/^\/custom\/([A-Za-z0-9_-]+)$/)
  return match ? `sidebar-custom-${match[1]}` : undefined
}
