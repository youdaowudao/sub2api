import vue from '@vitejs/plugin-vue'
import autoprefixer from 'autoprefixer'
import { readFileSync } from 'fs'
import { resolve } from 'path'
import tailwindcss from 'tailwindcss'
import { defineConfig } from 'vite'

const license = resolve(__dirname, '../src/components/partner-ui/LUCIDE-LICENSE.txt')

/** 只生成分站组件样例页。放在 src 外面，正式程序不会带上它。输出目录由命令行指定。 */
export default defineConfig({
  root: __dirname,
  plugins: [
    vue(),
    {
      name: 'lucide-license',
      generateBundle() {
        this.emitFile({ type: 'asset', fileName: 'LUCIDE-LICENSE.txt', source: readFileSync(license) })
      },
    },
  ],
  publicDir: false,
  resolve: {
    alias: {
      '@': resolve(__dirname, '../src'),
      'vue-i18n': 'vue-i18n/dist/vue-i18n.runtime.esm-bundler.js',
    },
  },
  css: { postcss: { plugins: [tailwindcss({ config: resolve(__dirname, 'tailwind.config.js') }), autoprefixer()] } },
  build: {
    emptyOutDir: true,
    rollupOptions: { input: resolve(__dirname, 'partner-preview.html') },
  },
})
