import plugin from 'tailwindcss/plugin.js'

/**
 * 分站页面从 kiss-kedaya/sub2api 搬来，用的是 Nuxt UI 的语义颜色名（text-muted、bg-elevated 等）
 * 和少量 Tailwind 4 写法。这里把它们对应到本站现有的浅色、深色配色。
 *
 * 只新增名字，不改已有的。主站页面没有使用这些名字，所以样式不变。
 */
const light = {
  '--pt-text': '55 65 81',
  '--pt-text-dimmed': '156 163 175',
  '--pt-text-muted': '107 114 128',
  '--pt-text-toned': '75 85 99',
  '--pt-text-highlighted': '17 24 39',
  '--pt-text-inverted': '255 255 255',
  '--pt-bg': '255 255 255',
  '--pt-bg-muted': '249 250 251',
  '--pt-bg-elevated': '243 244 246',
  '--pt-bg-accented': '229 231 235',
  '--pt-bg-inverted': '17 24 39',
  '--pt-border': '229 231 235',
  '--pt-border-accented': '209 213 219',
  '--pt-primary': 'var(--p600)',
  '--pt-error': '220 38 38',
  '--pt-success': '5 150 105',
  '--pt-warning': '217 119 6',
  '--pt-info': '2 132 199',
}

const dark = {
  '--pt-text': '229 231 235',
  '--pt-text-dimmed': '100 116 139',
  '--pt-text-muted': '148 163 184',
  '--pt-text-toned': '203 213 225',
  '--pt-text-highlighted': '255 255 255',
  '--pt-text-inverted': '15 23 42',
  '--pt-bg': '30 41 59',
  '--pt-bg-muted': '39 52 71',
  '--pt-bg-elevated': '51 65 85',
  '--pt-bg-accented': '71 85 105',
  '--pt-bg-inverted': '255 255 255',
  '--pt-border': '51 65 85',
  '--pt-border-accented': '71 85 105',
  '--pt-primary': 'var(--p400)',
  '--pt-error': '248 113 113',
  '--pt-success': '52 211 153',
  '--pt-warning': '251 191 36',
  '--pt-info': '56 189 248',
}

const color = (name) => `rgb(var(--pt-${name}) / <alpha-value>)`

const status = {
  error: color('error'),
  success: color('success'),
  warning: color('warning'),
  info: color('info'),
}

const border = {
  default: color('border'),
  muted: color('border'),
  accented: color('border-accented'),
  neutral: { DEFAULT: color('border-accented') },
}

export default plugin(
  ({ addBase, addUtilities, addVariant }) => {
    addBase({ ':root': light, '.dark': dark })
    addUtilities({ '.wrap-anywhere': { 'overflow-wrap': 'anywhere' } })
    addVariant('pointer-coarse', '@media (pointer: coarse)')
  },
  {
    theme: {
      extend: {
        colors: { ...status, primary: { DEFAULT: color('primary') } },
        textColor: {
          default: color('text'),
          dimmed: color('text-dimmed'),
          muted: color('text-muted'),
          toned: color('text-toned'),
          highlighted: color('text-highlighted'),
          inverted: color('text-inverted'),
        },
        backgroundColor: {
          default: color('bg'),
          muted: color('bg-muted'),
          elevated: color('bg-elevated'),
          accented: color('bg-accented'),
          inverted: color('bg-inverted'),
        },
        borderColor: border,
        divideColor: border,
        ringColor: border,
        spacing: { 4.5: '1.125rem', 18: '4.5rem' },
        opacity: { 8: '0.08', 12: '0.12' },
        boxShadow: { xs: '0 1px 2px 0 rgb(0 0 0 / 0.05)' },
      },
    },
  },
)
