import type { User } from '@/types'
import manifest from '@/data/avatarPresets.json'

const urls = import.meta.glob<string>('@/assets/avatars/presets/*.webp', { eager: true, query: '?url', import: 'default' })
const byFile = new Map(Object.entries(urls).map(([path, url]) => [path.split('/').at(-1), url]))
export const avatarPresets = manifest.map(item => ({ ...item, url: byFile.get(item.file.split('/').at(-1))! }))
const animals = avatarPresets.filter(item => item.cat === 'animal')
const oldDefault = animals.find(item => item.id === 'animal-02')!
const cutoff = Date.parse('2026-11-29T00:00:00+08:00')
export function fnv1a(s: string): number {
  let h = 0x811c9dc5
  for (const ch of s) {
    h ^= ch.charCodeAt(0)
    h = Math.imul(h, 0x01000193) >>> 0
  }
  return h
}
export function defaultAvatar(user: Pick<User, 'id' | 'created_at'> | null | undefined) {
  const created = Date.parse(user?.created_at ?? '')
  return !user || !Number.isFinite(created) || created < cutoff ? oldDefault : animals[fnv1a(String(user.id)) % animals.length]
}
export function resolveAvatar(user: Pick<User, 'id' | 'created_at' | 'avatar_url'> | null | undefined): string {
  return user?.avatar_url?.trim() || defaultAvatar(user).url
}
