<script setup>
import { computed, inject, reactive, ref } from 'vue'
import { api, formatError } from '../api'
import PageHeader from '../components/PageHeader.vue'

const notify = inject('notify')

const kinds = [
  { key: 'summary', label: '学习总结' },
  { key: 'report', label: '主题报告' },
  { key: 'outline', label: '复习提纲' },
  { key: 'blog', label: '手记' },
  { key: 'faq', label: '问答整理' },
]

const form = reactive({
  kind: 'summary',
  requirement: '',
  query: '',
  date_from: '',
  date_to: '',
  max_nodes: 30,
})
const paper = ref('lined')
const busy = ref('')
const result = ref(null)
const usage = ref(null)

const kindLabel = computed(() => (kinds.find(k => k.key === form.kind) || kinds[0]).label)

async function generate() {
  if (!form.requirement.trim()) {
    notify('先写一句你要什么文档', 'error')
    return
  }
  busy.value = 'gen'
  try {
    result.value = await api.generateDoc({
      kind: form.kind,
      requirement: form.requirement.trim(),
      query: form.query.trim(),
      date_from: form.date_from,
      date_to: form.date_to,
      max_nodes: Number(form.max_nodes) || 30,
    })
    notify(`已生成「${result.value.title}」`, 'ok')
    usage.value = await api.usage().catch(() => null)
  } catch (err) {
    notify(formatError(err), 'error')
  } finally {
    busy.value = ''
  }
}

async function saveMarkdown() {
  if (!result.value) return
  busy.value = 'save'
  try {
    const name = `${result.value.title || 'amc-document'}.md`
    const path = await api.saveDocument(name, result.value.markdown)
    if (path) notify(`已保存：${path}`, 'ok')
  } catch (err) {
    notify(formatError(err), 'error')
  } finally {
    busy.value = ''
  }
}

async function exportHandwriting() {
  if (!result.value) return
  busy.value = 'hand'
  try {
    const path = await api.exportHandwriting({
      title: result.value.title,
      markdown: result.value.markdown,
      paper: paper.value,
      date: new Date().toISOString().slice(0, 10),
    })
    if (path) {
      notify('手写笔记已导出，浏览器打印可存成 PDF', 'ok')
    }
  } catch (err) {
    notify(formatError(err), 'error')
  } finally {
    busy.value = ''
  }
}
</script>

<template>
  <section class="view">
    <PageHeader title="写作" desc="按你的需求，把记忆库写成文档；也可以导出成手写笔记" />

    <div class="grid cols-2">
      <div class="card">
        <h3>{{ kindLabel }}</h3>
        <div class="field">
          <label>写作需求</label>
          <textarea
            v-model="form.requirement"
            rows="4"
            placeholder="例如：把最近两周的线性代数整理成复习提纲，重点写洛必达法则和矩阵的秩"
          />
        </div>
        <div class="row wrap">
          <div class="field">
            <label>类型</label>
            <select v-model="form.kind">
              <option v-for="k in kinds" :key="k.key" :value="k.key">{{ k.label }}</option>
            </select>
          </div>
          <div class="field grow">
            <label>关键词（可选）</label>
            <input v-model="form.query" placeholder="只挑相关的记忆，例如：线性代数" />
          </div>
        </div>
        <div class="row wrap">
          <div class="field"><label>从</label><input v-model="form.date_from" type="date" /></div>
          <div class="field"><label>到</label><input v-model="form.date_to" type="date" /></div>
          <div class="field"><label>最多节点</label><input v-model="form.max_nodes" type="number" min="1" max="80" /></div>
        </div>
        <p class="small muted">
          只会把最多 {{ form.max_nodes }} 个最相关的节点（已脱敏）发给云端；生成的内容不会自动写入记忆库。
        </p>
        <div class="row wrap">
          <button class="primary" :disabled="!!busy" @click="generate">
            {{ busy === 'gen' ? '生成中…' : '生成文档' }}
          </button>
          <button :disabled="!result || !!busy" @click="saveMarkdown">保存 Markdown</button>
          <button :disabled="!result || !!busy" @click="exportHandwriting">导出手写笔记</button>
        </div>
        <p v-if="usage" class="small muted">
          本次运行已用：{{ usage.calls }} 次调用 / 输入 {{ usage.input_tokens }} + 输出 {{ usage.output_tokens }} tokens
        </p>
      </div>

      <div class="card">
        <h3>预览</h3>
        <template v-if="result">
          <div class="row between small muted">
            <span>{{ result.title }}</span>
            <span>{{ result.node_ids.length }} 个节点 · 上下文 {{ result.context_chars }} 字</span>
          </div>
          <pre class="mono small scroll" style="white-space: pre-wrap; max-height: 420px">{{ result.markdown }}</pre>
        </template>
        <div v-else class="empty">还没有生成内容</div>
      </div>
    </div>

    <div v-if="result" class="card">
      <h3>手写笔记</h3>
      <p class="small muted">
        导出为 A4 横线/方格纸 + 楷体手写风的 HTML，在浏览器里「打印 → 另存为 PDF」就是一页手写笔记。
        想要更像真人的笔迹，可以把导出的文本交给开源项目
        <a href="https://github.com/saurabhdaware/text-to-handwriting" target="_blank" rel="noreferrer">text-to-handwriting</a>
        生成图片。
      </p>
      <div class="row wrap">
        <div class="field">
          <label>纸张</label>
          <select v-model="paper">
            <option value="lined">横线纸</option>
            <option value="grid">方格纸</option>
            <option value="plain">空白纸</option>
          </select>
        </div>
        <button :disabled="!!busy" @click="exportHandwriting">
          {{ busy === 'hand' ? '导出中…' : '导出 HTML' }}
        </button>
      </div>
    </div>
  </section>
</template>
