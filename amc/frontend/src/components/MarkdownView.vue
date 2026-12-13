<script setup>
import { computed } from 'vue'
import { marked } from 'marked'
import DOMPurify from 'dompurify'
import katex from 'katex'
import 'katex/dist/katex.min.css'
import { api } from '../api'

const props = defineProps({
  source: { type: String, default: '' },
})

marked.setOptions({ gfm: true, breaks: true })

// 先抽取 $$...$$ / $...$ 公式交给 KaTeX，避免被 Markdown 转义破坏。
function renderMath(text) {
  const stash = []
  const keep = (html) => {
    stash.push(html)
    // 使用私有 Unicode 边界，避免普通正文中的占位文本被误替换。
    return `\uE000AMC-MATH-${stash.length - 1}\uE002`
  }
  let out = text.replace(/\$\$([\s\S]+?)\$\$/g, (_, expr) => {
    try {
      return keep(katex.renderToString(expr.trim(), { displayMode: true, throwOnError: false }))
    } catch {
      return keep('')
    }
  })
  out = out.replace(/(^|[^\\$])\$([^$\n]+?)\$/g, (_, pre, expr) => {
    try {
      return pre + keep(katex.renderToString(expr.trim(), { displayMode: false, throwOnError: false }))
    } catch {
      return pre + '$' + expr + '$'
    }
  })
  return { text: out, stash }
}

function onClick(e) {
  const link = e.target && e.target.closest ? e.target.closest('a[href]') : null
  if (!link) return
  e.preventDefault()
  const href = link.getAttribute('href') || ''
  if (/^https?:\/\//i.test(href)) api.openURL(href).catch(() => {})
}

const html = computed(() => {
  const src = props.source || ''
  if (!src.trim()) return ''
  const { text, stash } = renderMath(src)
  const raw = marked.parse(text)
  const restored = raw.replace(/\uE000AMC-MATH-(\d+)\uE002/g, (_, i) => stash[Number(i)] || '')
  // 公式 HTML 也必须经过同一白名单，不能先清理 Markdown 再直接注入公式。
  return DOMPurify.sanitize(restored, {
      ADD_ATTR: ['target'],
      // N-27：只允许 http(s)/mailto/tel 与纯锚点，挡掉 data:/javascript:/协议相对等外联。
      ALLOWED_URI_REGEXP: /^(?:https?:\/\/|mailto:|tel:|#)/i,
    })
})
</script>

<template>
  <div class="md-view" v-html="html" @click="onClick"></div>
</template>

<style scoped>
.md-view {
  font-size: 14px;
  line-height: 1.7;
  color: var(--text);
  word-break: break-word;
}
.md-view :deep(h1),
.md-view :deep(h2),
.md-view :deep(h3),
.md-view :deep(h4) {
  margin: 1.1em 0 0.5em;
  font-weight: 750;
  line-height: 1.3;
}
.md-view :deep(h1) { font-size: 22px; }
.md-view :deep(h2) { font-size: 18px; }
.md-view :deep(h3) { font-size: 15.5px; }
.md-view :deep(p) { margin: 0.6em 0; }
.md-view :deep(ul),
.md-view :deep(ol) { margin: 0.5em 0; padding-left: 22px; }
.md-view :deep(li) { margin: 0.24em 0; }
.md-view :deep(a) { color: var(--accent); text-decoration: underline; }
.md-view :deep(code) {
  font-family: var(--mono, ui-monospace, monospace);
  font-size: 0.9em;
  background: color-mix(in srgb, var(--surface) 72%, var(--accent) 14%);
  padding: 1px 5px;
  border-radius: 5px;
}
.md-view :deep(pre) {
  background: color-mix(in srgb, var(--surface) 60%, #000 22%);
  color: var(--text);
  padding: 12px 14px;
  border-radius: 10px;
  overflow-x: auto;
  margin: 0.7em 0;
}
.md-view :deep(pre code) { background: none; padding: 0; }
.md-view :deep(blockquote) {
  border-left: 3px solid color-mix(in srgb, var(--accent) 60%, transparent);
  margin: 0.7em 0;
  padding: 2px 0 2px 12px;
  color: var(--muted);
}
.md-view :deep(table) {
  border-collapse: collapse;
  margin: 0.7em 0;
  width: 100%;
}
.md-view :deep(th),
.md-view :deep(td) {
  border: 1px solid var(--line);
  padding: 6px 10px;
  text-align: left;
}
.md-view :deep(th) { background: color-mix(in srgb, var(--surface) 78%, var(--accent) 8%); }
.md-view :deep(hr) { border: 0; border-top: 1px solid var(--line); margin: 1.2em 0; }
.md-view :deep(img) { max-width: 100%; border-radius: 8px; }
.md-view :deep(.katex) { font-size: 1.02em; }
.md-view :deep(.katex-display) { overflow-x: auto; overflow-y: hidden; padding: 4px 0; }
</style>
