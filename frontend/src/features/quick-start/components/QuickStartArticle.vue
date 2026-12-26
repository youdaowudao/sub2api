<script setup lang="ts">
import { computed } from 'vue'
import { siteGuide, toolAddress } from '@/features/brand/tools'
import type { PublicSettings } from '@/types'
import { Marked, Renderer } from 'marked'
import DOMPurify from 'dompurify'
import markdown from '../content/quick-start/quick-start.md?raw'
import '../content/quick-start/quick-start.css'

const images = import.meta.glob('../content/quick-start/images/*.jpg', { eager: true, query: '?url', import: 'default' }) as Record<string, string>
const escape = (value: string) => value.replace(/[&<>"']/g, character => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' })[character]!)

const props = defineProps<{ settings?: PublicSettings | null }>()

function render(): string {
  const guide = siteGuide(props.settings)
  const source = props.settings?.partner_customer ? '' : toolAddress(props.settings?.codex_scripts)
  const install = /^https:\/\/(?:[a-z0-9./:_-]|%[0-9a-f]{2})+$/i.test(source) ? source.replace(/\/?$/, '/') : ''
  try {
    const marked = new Marked()
    // Keep the original article and packaged images intact. Never treat a guide as an executable source.
    let article = markdown.replace(/^---\r?\n[\s\S]*?\r?\n---\r?\n/, '').replace(/UseGoodAI/g, '本站')
    if (!install) {
      article = [
        '# 快速开始',
        '打开本站 **API 密钥** 页面，选择密钥所在的分组，然后按客户端选择接入方式。',
        '## 接入 Codex',
        guide ? '[Codex 接入](/clients/codex)、[CC Switch 接入](/codex-cc-switch) 或 [手动接入](/clients/codex-manual-config)。' : '打开密钥旁的使用说明，按所选软件填写本站接口地址和密钥。',
        '完成后重新打开软件，选择模型并发送一条测试消息。'
      ].join('\n\n')
    }
    const tokens = marked.lexer(article)
    const renderer = new Renderer()
    const commandBox = (text: string) => '<label class="command-label" for="windows-command">Windows PowerShell 配置命令</label><textarea id="windows-command" aria-label="Windows PowerShell 配置命令" readonly spellcheck="false" rows="2">' + escape(text.trim()) + '</textarea><p class="manual-copy-hint">双击命令行选中整条命令 → Ctrl+C 复制。</p>\n'
    const renderCode = renderer.code
    renderer.code = function (token) {
      const bundledBase = 'https://docs.usegoodai.com/install/'
      if (token.text.includes(bundledBase)) {
        token = { ...token, text: token.text.replace(bundledBase, install) }
        if (token.lang === 'powershell' && token.text.includes('/codex.ps1')) {
          return commandBox(token.text)
        }
      }
      return renderCode.call(this, token)
    }
    marked.use({ renderer })
    const clean = DOMPurify.sanitize(marked.parser(tokens), { ADD_ATTR: ['data-onboarding', 'readonly', 'target'], ADD_TAGS: ['textarea'] })
    const template = document.createElement('template')
    template.innerHTML = clean
    const imageUrl = (value: string) => {
      const name = value.match(/^\/images\/quick-start\/([^/]+\.jpg)$/)?.[1]
      return name ? images[`../content/quick-start/images/${name}`] : undefined
    }
    for (const image of template.content.querySelectorAll('img')) {
      const url = imageUrl(image.getAttribute('src') || '')
      if (url) image.setAttribute('src', url)
    }
    for (const link of template.content.querySelectorAll('a')) {
      const href = link.getAttribute('href') || ''
      const localImage = imageUrl(href)
      if (!localImage && href.startsWith('/') && !guide) {
        link.replaceWith(link.textContent || '')
        continue
      }
      const url = localImage || (href.startsWith('/') ? guide + href.slice(1) : href)
      link.setAttribute('href', url)
      if (/^https?:/.test(url) || localImage) { link.target = '_blank'; link.rel = 'noopener noreferrer' }
    }
    return template.innerHTML
  } catch { return '<p>请向站长获取本站接入教程。</p>' }
}
const html = computed(render)
function selectCommand(event: MouseEvent) {
  const input = event.target
  if (!(input instanceof HTMLTextAreaElement) || input.id !== 'windows-command' || !input.readOnly) return
  event.preventDefault()
  input.select()
}
</script>

<template>
  <div class="s2o-quick-start" @dblclick="selectCommand">
    <article v-html="html"></article>
  </div>
</template>
