import mainConfig from '../tailwind.config.js'
import partnerTheme from '../tailwind-partner-theme.js'

/** 主站样式加上分站颜色。阶段 1 有正式页面用到时，再把颜色插件接进主站配置。 */
export default {
  ...mainConfig,
  content: {
    relative: true,
    files: ['./partner-preview.html', './PreviewPage.vue', '../src/components/partner-ui/**/*.{vue,ts}', '../src/components/common/Select.vue'],
  },
  plugins: [...mainConfig.plugins, partnerTheme],
}
