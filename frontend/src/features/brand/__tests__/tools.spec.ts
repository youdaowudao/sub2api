import { describe, expect, it } from 'vitest'
import { helperInstallCommand, siteGuide, toolAddress } from '../tools'

describe('site-specific distribution addresses', () => {
  it('uses the configured tutorial base and never guesses a shared default', () => {
    expect(siteGuide(null)).toBe('')
    expect(siteGuide({ doc_url: ' ' })).toBe('')
    expect(siteGuide({ doc_url: 'https://docs.example/guide/?lang=zh#first' })).toBe('https://docs.example/guide/')
  })

  it('substitutes the current host only when configured and leaves the common binary alone', () => {
    const script = 'https://cdn.example/install/[host]/helper.ps1'
    expect(helperInstallCommand(script, 'site.example')).toBe("irm 'https://cdn.example/install/site.example/helper.ps1' | iex")
    expect(helperInstallCommand(script, 'other.example')).toContain('/other.example/')
    expect(toolAddress('https://cdn.example/helper.zip', 'site.example')).toBe('https://cdn.example/helper.zip')
    expect(toolAddress('https://cdn.example/[host]/helper.exe', '')).toBe('')
  })

  it('keeps an apostrophe in the site script address inside a single shell argument', () => {
    const script = "https://cdn.example/owner's/[host]/setup.sh"
    expect(helperInstallCommand(script, 'site.example', true))
      .toBe("curl -fsS 'https://cdn.example/owner'\\''s/site.example/setup.sh' | bash")
    expect(helperInstallCommand(script, 'site.example'))
      .toBe("irm 'https://cdn.example/owner''s/site.example/setup.sh' | iex")
  })

  it.each(['', ' ', 'https://{missing}/a', 'https://cdn.example/[wrong]', 'javascript:alert(1)', 'http://cdn.example/install'])('hides unusable addresses %s', value => {
    expect(helperInstallCommand(value)).toBe('')
    expect(toolAddress(value)).toBe('')
  })
})
