<script setup>
import { inject, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { api, formatError } from '../api'
import { getStored, setStored } from '../storage'
import AppIcon from '../components/AppIcon.vue'
import PageHeader from '../components/PageHeader.vue'

const notify = inject('notify')
const confirm = inject('confirm')
const navigate = inject('navigate', null)
const focusNode = inject('focusNode', null)

function openCitation(id) {
  if (focusNode) focusNode.value = id
  if (navigate) navigate('memory')
}

const CHAT_KEY = 'amc-chat-messages'
function loadMessages() {
  try {
    const v = JSON.parse(getStored(CHAT_KEY, '[]', 'sessionStorage'))
    return Array.isArray(v) ? v : []
  } catch (_) {
    return []
  }
}

const messages = ref(loadMessages())
let saveTimer = null
function persistMessages() {
  setStored(CHAT_KEY, JSON.stringify(messages.value), 'sessionStorage')
}
watch(messages, () => {
  if (saveTimer) clearTimeout(saveTimer)
  saveTimer = setTimeout(persistMessages, 400)
}, { deep: true })
onBeforeUnmount(() => {
  if (saveTimer) clearTimeout(saveTimer)
  persistMessages()
})
const input = ref('')
const busy = ref(false)
const applying = ref(false)
const listEl = ref(null)

const suggestions = [
  '我最近学了哪些线性代数内容？',
  '上周记过的那个模型叫什么？',
  '帮我找一下和洛必达法则有关的记忆',
  '我这周还有哪些待办？',
]

async function scrollBottom() {
  await nextTick()
  if (listEl.value) listEl.value.scrollTop = listEl.value.scrollHeight
}

async function send() {
  const question = input.value.trim()
  if (!question || busy.value) return
  messages.value.push({ role: 'user', content: question })
  input.value = ''
  busy.value = true
  await scrollBottom()
  try {
    const result = await api.chat(question)
    messages.value.push({
      role: 'assistant',
      content: result.answer,
      citations: result.citations || [],
      proposals: result.proposals || [],
      mode: result.mode,
    })
  } catch (err) {
    messages.value.push({ role: 'assistant', content: '出错：' + formatError(err), error: true })
  } finally {
    busy.value = false
    await scrollBottom()
  }
}

async function ask(question) {
  input.value = question
  await send()
}

function onKeydown(e) {
  if (e.isComposing || e.keyCode === 229) return
  if (e.key === 'Enter' && !e.shiftKey) {
    e.preventDefault()
    send()
  }
}

async function applyProposal(message, index) {
  const proposal = message.proposals[index]
  if (!proposal || applying.value) return
  // 提议内容（标题/正文/理由）来自模型输出，属于不可信数据：必须让用户看着
  // 「目标记忆的真实标题」和「将要写入的内容」再确认，而不是只点「应用」。
  const target = proposal.target_title || `#${proposal.node_id}`
  if (proposal.action === 'delete') {
    const ok = await confirm({
      title: '删除这条记忆？',
      message: `将把「${target}」（#${proposal.node_id}）移入回收站。\n\n` +
        `边、复习记录与卡片会一并移出，可在「回收站」恢复。\n\n` +
        `模型给的理由：${proposal.reason || '（无）'}\n\n` +
        `请确认这条记忆确实应该删除——模型可能被记忆正文里的文字误导。`,
      danger: true,
      confirmText: '移入回收站',
    })
    if (!ok) return
  } else if (proposal.action === 'update') {
    // update 会直接覆盖标题/正文/摘要，同样不可回退（旧实现只对 delete 确认）。
    const changed = []
    if (proposal.title) changed.push(`标题 → ${proposal.title}`)
    if (proposal.content) changed.push(`正文 → ${proposal.content}`)
    if (proposal.summary) changed.push(`摘要 → ${proposal.summary}`)
    if (proposal.importance != null) changed.push(`重要度 → ${proposal.importance}`)
    const ok = await confirm({
      title: '修改这条记忆？',
      message: `将覆盖「${target}」（#${proposal.node_id}）的以下字段：\n\n` +
        (changed.length ? changed.join('\n') : '（模型没有给出具体字段）') + `\n\n` +
        `模型给的理由：${proposal.reason || '（无）'}\n\n` +
        `原内容会被覆盖，请确认——模型可能被记忆正文里的文字误导。`,
      confirmText: '确认修改',
    })
    if (!ok) return
  }
  applying.value = true
  try {
    const applied = await api.applyProposal(proposal)
    // 后端可能「没报错但什么都没改」（例如目标是每日卡片、内容与现有记忆一致）。
    // 这时不能提示成功并把提议删掉，否则用户以为改掉了。
    if (applied === false) {
      notify('后端没有应用这条提议（目标可能不可修改），请核对后再试', 'error')
      return
    }
    notify(proposal.action === 'delete' ? '已移入回收站' : '已应用修改', 'ok')
    message.proposals.splice(index, 1)
  } catch (err) {
    // 失败时必须保留提议：旧实现在 catch 里也 splice，网络抖动或后端拒绝
    // 都会让这条提议凭空消失，用户既看不到原因也无法重试。
    notify(formatError(err), 'error')
  } finally {
    applying.value = false
  }
}

function dismissProposal(message, index) {
  message.proposals.splice(index, 1)
}

async function reset() {
  try {
    await api.resetChat()
  } catch (err) {
    notify(formatError(err), 'error')
  }
  messages.value = []
}

onMounted(scrollBottom)
</script>

<template>
  <div class="page chat-page">
    <PageHeader title="记忆助手" subtitle="基于你的记忆库回答，并标注依据节点；修改与删除需要你确认。">
      <span class="pill"><AppIcon name="lock" :size="12" /> 本地检索</span>
      <button class="btn ghost sm" :disabled="!messages.length" @click="reset">清空对话</button>
    </PageHeader>

    <div ref="listEl" class="chat-scroll scroll">
      <div class="chat-list">
        <div v-if="!messages.length" class="chat-empty">
          <span class="chat-empty-icon"><AppIcon name="chat" :size="26" /></span>
          <h2>问我关于你记忆库里的任何内容</h2>
          <p class="small muted">回答会引用具体记忆节点，点引用可直接跳转核对；涉及修改或删除时会先征求确认。</p>
          <div class="suggestions">
            <button v-for="q in suggestions" :key="q" class="suggestion" :disabled="busy" @click="ask(q)">
              <AppIcon name="search" :size="13" /> {{ q }}
            </button>
          </div>
          <div class="chat-empty-tips small muted">
            <span><b>Enter</b> 发送</span>
            <span><b>Shift + Enter</b> 换行</span>
          </div>
        </div>

        <div v-for="(m, i) in messages" :key="i" class="chat-msg" :class="m.role">
          <div class="chat-role">
            <span v-if="m.role === 'assistant'"><AppIcon name="spark" :size="11" /> 记忆助手</span>
            <span v-else>我</span>
          </div>
          <div class="chat-bubble" :class="{ failed: m.error }">{{ m.content }}</div>
          <div v-if="m.citations && m.citations.length" class="chat-citations">
            <span class="cite-label">依据</span>
            <button v-for="c in m.citations" :key="c.id" class="cite" title="在记忆库里打开" @click="openCitation(c.id)">
              #{{ c.id }} {{ c.title }}
            </button>
            <span v-if="m.mode === 'fast'" class="muted">（快速模式）</span>
          </div>
          <div v-if="m.proposals && m.proposals.length" class="col" style="gap:8px;margin-top:4px">
            <div v-for="(p, j) in m.proposals" :key="j" class="proposal-card">
              <div class="row between">
                <span class="pill warn">{{ p.action === 'delete' ? '提议删除' : '提议修改' }} #{{ p.node_id }}</span>
                <span class="small muted">{{ p.reason }}</span>
              </div>
              <div v-if="p.target_title" class="small" style="margin-top:6px">
                目标记忆：<b>{{ p.target_title }}</b>
                <span v-if="p.target_status && p.target_status !== 'active'" class="muted">（{{ p.target_status }}）</span>
              </div>
              <div v-if="p.target_summary" class="small muted" style="margin-top:2px">{{ p.target_summary }}</div>
              <div class="small muted" style="margin-top:6px">
                以下内容由模型生成，可能被记忆正文误导；请核对目标记忆后再决定。
              </div>
              <div v-if="p.title" class="small" style="margin-top:6px">新标题：{{ p.title }}</div>
              <div v-if="p.content" class="small muted" style="margin-top:4px">{{ p.content }}</div>
              <div class="row" style="margin-top:8px">
                <button class="btn primary sm" :disabled="applying" @click="applyProposal(m, j)">应用</button>
                <button class="btn ghost sm" @click="dismissProposal(m, j)">忽略</button>
              </div>
            </div>
          </div>
        </div>

        <div v-if="busy" class="chat-msg assistant">
          <div class="chat-role"><AppIcon name="spark" :size="11" /> 记忆助手</div>
          <div class="chat-bubble thinking"><span class="spin"></span> 正在检索记忆…</div>
        </div>
      </div>
    </div>

    <div class="chat-composer">
      <textarea
        v-model="input"
        rows="1"
        class="grow"
        placeholder="输入问题，Enter 发送，Shift + Enter 换行…"
        :disabled="busy"
        @keydown="onKeydown"
      ></textarea>
      <button class="btn primary" :disabled="busy || !input.trim()" @click="send">
        <AppIcon name="arrow" :size="15" /> 发送
      </button>
    </div>
  </div>
</template>