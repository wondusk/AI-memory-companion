<script setup>
import { inject, nextTick, onMounted, ref } from 'vue'
import { api, formatError } from '../api'
import AppIcon from '../components/AppIcon.vue'
import PageHeader from '../components/PageHeader.vue'

const notify = inject('notify')
const navigate = inject('navigate', null)
const focusNode = inject('focusNode', null)

function openCitation(id) {
  if (focusNode) focusNode.value = id
  if (navigate) navigate('memory')
}
const messages = ref([])
const input = ref('')
const busy = ref(false)
const listEl = ref(null)

const suggestions = [
  '我最近学了哪些线性代数内容？',
  '上周记过的那个模型叫什么？',
  '帮我找一下和洛必达法则有关的记忆',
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

async function applyProposal(message, index) {
  const proposal = message.proposals[index]
  if (!proposal) return
  try {
    await api.applyProposal(proposal)
    notify(proposal.action === 'delete' ? '已删除该记忆' : '已应用修改', 'ok')
    message.proposals.splice(index, 1)
  } catch (err) {
    notify(formatError(err), 'error')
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
    <PageHeader title="记忆助手" subtitle="基于你的记忆库回答，并标注依据节点">
      <button class="btn ghost sm" @click="reset">清空对话</button>
    </PageHeader>

    <div ref="listEl" class="chat-scroll scroll">
      <div class="chat-list">
        <div v-if="!messages.length" class="empty" style="padding-top:32px">
          <span class="empty-icon"><AppIcon name="chat" :size="22" /></span>
          <div style="font-size:15px;font-weight:800;color:var(--text)">问我关于你记忆库里的任何内容</div>
          <div class="small">回答会引用具体记忆节点，方便你核对。</div>
          <div class="suggestions">
            <button v-for="q in suggestions" :key="q" class="suggestion" :disabled="busy" @click="ask(q)">{{ q }}</button>
          </div>
        </div>

        <div v-for="(m, i) in messages" :key="i" class="chat-msg" :class="m.role">
          <div class="chat-bubble" :style="m.error ? 'border-color:rgba(176,76,69,.5)' : ''">{{ m.content }}</div>
          <div v-if="m.citations && m.citations.length" class="chat-citations">
            <span>依据</span>
            <button v-for="c in m.citations" :key="c.id" class="cite" title="在记忆库里打开" @click="openCitation(c.id)">
            #{{ c.id }} {{ c.title }}
          </button>
            <span v-if="m.mode === 'fast'">（快速模式）</span>
          </div>
          <div v-if="m.proposals && m.proposals.length" class="col" style="gap:8px;margin-top:4px">
            <div v-for="(p, j) in m.proposals" :key="j" class="proposal-card">
              <div class="row between">
                <span class="pill warn">{{ p.action === 'delete' ? '提议删除' : '提议修改' }} #{{ p.node_id }}</span>
                <span class="small muted">{{ p.reason }}</span>
              </div>
              <div v-if="p.title" class="small" style="margin-top:6px">标题：{{ p.title }}</div>
              <div v-if="p.content" class="small muted" style="margin-top:4px">{{ p.content }}</div>
              <div class="row" style="margin-top:8px">
                <button class="btn primary sm" @click="applyProposal(m, j)">应用</button>
                <button class="btn ghost sm" @click="dismissProposal(m, j)">忽略</button>
              </div>
            </div>
          </div>
        </div>

        <div v-if="busy" class="chat-msg assistant">
          <div class="chat-bubble"><span class="spin"></span> 正在检索记忆…</div>
        </div>
      </div>
    </div>

    <div class="chat-composer">
      <AppIcon name="chat" :size="18" class="muted" />
      <input v-model="input" class="grow" placeholder="输入问题，Enter 发送…" @keyup.enter="send" :disabled="busy" />
      <button class="btn primary" :disabled="busy || !input.trim()" @click="send">
        <AppIcon name="arrow" :size="15" /> 发送
      </button>
    </div>
  </div>
</template>