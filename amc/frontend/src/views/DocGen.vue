<script setup>
import { computed, inject, reactive, ref } from 'vue'
import { api, formatError } from '../api'
import { localDate } from '../date'
import AppIcon from '../components/AppIcon.vue'
import PageHeader from '../components/PageHeader.vue'
import MarkdownView from '../components/MarkdownView.vue'

const notify = inject('notify')

const kinds = [
  { key: 'summary', label: '学习总结', desc: '把一段时间的学习内容收拢成一篇' },
  { key: 'report', label: '主题报告', desc: '围绕一个主题梳理来龙去脉' },
  { key: 'outline', label: '复习提纲', desc: '层级清楚，便于考前快速过一遍' },
  { key: 'blog', label: '手记', desc: '偏叙述的个人记录' },
  { key: 'faq', label: '问答整理', desc: '把零散知识整理成问答' },
]

const form = reactive({
  kind: 'summary',
  requirement: '',
  query: '',
  date_from: '',
  date_to: '',
  max_nodes: 30,
})
const advanced = ref(false)
const paper = ref('lined')
const mdRaw = ref(false)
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
      date: localDate(),
    })
    if (path) notify('手写笔记已导出，浏览器打印可存成 PDF', 'ok')
  } catch (err) {
    notify(formatError(err), 'error')
  } finally {
    busy.value = ''
  }
}
</script>

<template>
  <div class="page">
    <PageHeader title="写作" subtitle="按一句需求，把相关记忆写成文档；也可导出成 A4 手写笔记。">
      <span v-if="usage" class="pill">本次 {{ usage.total_tokens }} tokens</span>
    </PageHeader>

    <div class="docgen-grid">
      <section class="panel docgen-form">
        <div class="panel-head">
          <div><h3>写什么</h3><p class="panel-sub">选一个体裁，再写一句需求即可。</p></div>
        </div>

        <div class="kind-grid">
          <button
            v-for="k in kinds"
            :key="k.key"
            class="kind-card"
            :class="{ active: form.kind === k.key }"
            @click="form.kind = k.key"
          >
            <b>{{ k.label }}</b>
            <small>{{ k.desc }}</small>
          </button>
        </div>

        <div class="field" style="margin-top:14px">
          <label>写作需求</label>
          <textarea
            v-model="form.requirement"
            rows="5"
            placeholder="例如：把最近两周的线性代数整理成复习提纲，重点写洛必达法则和矩阵的秩"
          />
        </div>
        <div class="field" style="margin-top:10px">
          <label>关键词（可选）</label>
          <input v-model="form.query" placeholder="只挑相关的记忆，例如：线性代数" />
        </div>

        <button class="advanced-toggle" :aria-expanded="advanced" @click="advanced = !advanced">
          <AppIcon name="chevron" :size="14" :style="advanced ? 'transform:rotate(180deg)' : ''" />
          时间范围与节点上限
        </button>
        <div v-if="advanced" class="row wrap" style="margin-top:8px">
          <div class="field"><label>从</label><input v-model="form.date_from" type="date" /></div>
          <div class="field"><label>到</label><input v-model="form.date_to" type="date" /></div>
          <div class="field" style="width:130px"><label>最多节点</label><input v-model.number="form.max_nodes" type="number" min="1" max="80" /></div>
        </div>

        <p class="small muted" style="margin:12px 0">
          只会把最多 {{ form.max_nodes }} 个最相关节点（已脱敏）发给云端；生成内容不会自动写入记忆库。
        </p>
        <button class="btn primary block" :disabled="!!busy || !form.requirement.trim()" @click="generate">
          <AppIcon name="spark" :size="15" />
          {{ busy === 'gen' ? `正在生成${kindLabel}…` : `生成${kindLabel}` }}
        </button>
      </section>

      <section class="panel docgen-preview">
        <div class="panel-head">
          <div>
            <h3>预览</h3>
            <p class="panel-sub" v-if="result">{{ result.node_ids.length }} 个节点 · 上下文 {{ result.context_chars }} 字</p>
            <p class="panel-sub" v-else>生成后在这里预览 Markdown。</p>
          </div>
          <div class="row wrap" style="gap:6px">
            <button class="btn sm" :disabled="!result || !!busy" @click="saveMarkdown">
              <AppIcon name="download" :size="13" /> Markdown
            </button>
            <button class="btn sm" :disabled="!result || !!busy" @click="exportHandwriting">
              <AppIcon name="pen" :size="13" /> 手写笔记
            </button>
            <select v-model="paper" style="width:104px;padding:6px 8px" :disabled="!result">
              <option value="lined">横线纸</option>
              <option value="grid">方格纸</option>
              <option value="plain">空白纸</option>
            </select>
          </div>
        </div>

        <template v-if="result">
          <div class="doc-preview-title">{{ result.title }}</div>
          <div class="md-toggle" style="margin-bottom:8px">
            <button class="btn ghost sm" :class="{ 'is-on': !mdRaw }" @click="mdRaw = false">渲染</button>
            <button class="btn ghost sm" :class="{ 'is-on': mdRaw }" @click="mdRaw = true">源码</button>
          </div>
          <MarkdownView v-if="!mdRaw" :source="result.markdown" />
          <pre v-else class="doc-preview mono">{{ result.markdown }}</pre>
          <p class="small muted" style="margin:10px 0 0">
            手写笔记会导出成 A4 HTML，浏览器「打印 → 另存为 PDF」即可；也可交给
            <a href="https://github.com/saurabhdaware/text-to-handwriting" target="_blank" rel="noreferrer">text-to-handwriting</a>
            继续美化。
          </p>
        </template>
        <div v-else class="empty" style="padding:80px 20px">
          <span class="empty-icon"><AppIcon name="pen" :size="22" /></span>
          <div>还没有生成内容</div>
          <div class="small">写一句需求，点左侧按钮开始。</div>
        </div>
      </section>
    </div>
  </div>
</template>