import { execFileSync } from 'node:child_process'
import { existsSync, readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { expect, it } from 'vitest'

/** Follow the actual admin route/component graph, including the existing account barrel. */
it('enables column layout for every tracked admin table with a real header', () => {
  const src = resolve(process.cwd(), 'src')
  // Ignore another task's untracked draft components; on checkout all delivered components are tracked.
  let tracked: Set<string> | undefined
  try {
    tracked = new Set(execFileSync('git', ['ls-files', '--', 'src'], { encoding: 'utf8' }).split('\n').map(path => resolve(process.cwd(), path)))
  } catch { /* Source distribution: inspect all existing linked files. */ }
  const router = readFileSync(resolve(src, 'router/index.ts'), 'utf8')
  const visited = new Set<string>()
  const files: { file: string; source: string }[] = []
  function visit(file: string) {
    if (visited.has(file) || !existsSync(file) || (tracked && !tracked.has(file))) return
    visited.add(file)
    const source = readFileSync(file, 'utf8')
    files.push({ file, source })
    for (const match of source.matchAll(/['"]((?:@\/|\.{1,2}\/)[^'"]+\.vue)['"]/g)) {
      visit(match[1].startsWith('@/') ? resolve(src, match[1].slice(2)) : resolve(file, '..', match[1]))
    }
  }
  for (const match of router.matchAll(/path:\s*'\/admin[^']*'\s*,\s*name:\s*'[^']+'\s*,\s*component:\s*\(\)\s*=>\s*import\('(@\/[^']+\.vue)'\)/g)) {
    visit(resolve(src, match[1].slice(2)))
  }
  for (const name of ['CreateAccountModal', 'EditAccountModal', 'BulkEditAccountModal', 'SyncFromCrsModal', 'TempUnschedStatusModal']) {
    visit(resolve(src, 'components/account', name + '.vue'))
  }
  const missing: string[] = []
  let common = 0, native = 0
  const forwarded = /<(UsageTable|OpsErrorLogTable|OpsErrorRecordMembersDialog|OrderTable|AccountPerformanceTable|AccountPerformancePanel|ModelDistributionChart|GroupDistributionChart|EndpointDistributionChart)\b[^>]*>/g
  for (const { file, source } of files) {
    if (file.endsWith('/DataTable.vue')) continue
    for (const tag of source.matchAll(/<DataTable\b[^>]*>/g)) {
      common++
      if (!/\badmin-layout-key=/.test(tag[0])) missing.push(file + ': DataTable')
    }
    for (const tag of source.matchAll(/<table\b[^>]*>[\s\S]*?<\/table>/g)) {
      if (/<thead\b/.test(tag[0])) missing.push(file + ': native table')
    }
    for (const region of source.matchAll(/<AdminColumnTable\b[^>]*>[\s\S]*?<\/AdminColumnTable>/g)) {
      native++
      const head = region[0].match(/<thead\b[\s\S]*?<\/thead>/)?.[0] ?? ''
      if (!/\blayout-key=/.test(region[0].split('>')[0]) || !head) missing.push(file + ': native identity/header')
      for (const cell of head.matchAll(/<th\b[^>]*>/g)) {
        if (!/\bdata-column-key=/.test(cell[0])) missing.push(file + ': semantic header key')
      }
    }
    for (const tag of source.matchAll(forwarded)) {
      if (!/\badmin-layout-key=/.test(tag[0])) missing.push(file + ': ' + tag[1])
    }
  }
  expect(missing).toEqual([])
  expect(common).toBeGreaterThanOrEqual(21)
  expect(native).toBeGreaterThanOrEqual(33)
})
