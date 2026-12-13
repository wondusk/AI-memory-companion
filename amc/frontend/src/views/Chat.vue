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
  // 删除是不可逆的（级联删边/复习记录/卡片），而且提议来自模型输出：
  // 必须让用户看着「目标记忆的真实标题」再确认一次，而不是只点「应用」。
  if (proposal.action === 'delete') {
    const target = proposal.target_title || `#${proposal.node_id}`
    const ok = await confirm({
      title: '删除这条记忆？',
      message: `将永久删除「${target}」（#${proposal.node_id}）。\n\n` +
        `边、复习记录与卡片会一并删除，无法恢复。\n\n` +
        `模型给的理由：${proposal.reason || '（无）'}\n\n` +
        `请确认这条记忆确实应该删除——模型可能被记忆正文里的文字误导。`,
      danger: true,
      confirmText: '确认删除',
    })
    if (!ok) return
  }
  applying.value = true
  try {
    await api.applyProposal(proposal)
    notify(proposal.action === 'delete' ? '已删除该记忆' : '已应用修改', 'ok')
    message.proposals.splice(index, 1)
  } catch (err) {
    notify(formatError(err), 'error')
    message.proposals.splice(index, 1)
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