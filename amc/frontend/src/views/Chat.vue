<script setup>
import { inject, nextTick, onMounted, ref } from 'vue'
import { api, formatError } from '../api'

const notify = inject('notify')
const messages = ref([])
const input = ref('')
const busy = ref(false)
const listEl = ref(null)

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
  <div style="display:flex;flex-direction:column;height:calc(100vh - 38px)">
    <div class="page-title" style="flex:0 0 auto">
      <h1>记忆助手</h1>
      <span class="sub">只读 · 回答带节点引用</span>
      <span class="grow"></span>
      <button class="ghost" @click="reset">清空对话</button>
    </div>

    <div ref="listEl" class="scroll grow" style="padding-right:6px">
      <div class="chat-list">
        <div v-if="!messages.length" class="empty">
          <div style="font-size:15px;margin-bottom:8px">问我关于你记忆库里的任何内容</div>
          <div class="small">例如：我最近学了哪些线性代数内容？上周记过的那个模型叫什么？</div>
        </div>
        <div v-for="(m, i) in messages" :key="i" class="chat-msg" :class="m.role">
          <div class="chat-bubble" :style="m.error ? 'border-color:rgba(239,107,115,.5)' : ''">{{ m.content }}</div>
          <div v-if="m.citations && m.citations.length" class="chat-citations">
            依据记忆：<span v-for="(c, j) in m.citations" :key="c.id">[{{ c.id }}] {{ c.title }}<span v-if="j < m.citations.length - 1">、</span></span>
            <span v-if="m.mode === 'fast'">（快速模式）</span>
          </div>
          <div v-if="m.proposals && m.proposals.length" class="col" style="gap:6px;margin-top:4px">
            <div v-for="(p, j) in m.proposals" :key="j" class="card" style="padding:10px 12px">
              <div class="row between">
                <span class="pill warn">{{ p.action === 'delete' ? '提议删除' : '提议修改' }} #{{ p.node_id }}</span>
                <span class="small muted grow" style="text-align:right">{{ p.reason }}</span>
              </div>
              <div v-if="p.title" class="small" style="margin-top:6px">标题：{{ p.title }}</div>
              <div v-if="p.content" class="small muted" style="margin-top:4px">{{ p.content }}</div>
              <div class="row" style="margin-top:8px">
                <button class="primary" @click="applyProposal(m, j)">应用</button>
                <button class="ghost" @click="dismissProposal(m, j)">忽略</button>
              </div>
            </div>
          </div>
        </div>
        <div v-if="busy" class="chat-msg assistant">
          <div class="chat-bubble"><span class="spin"></span> 正在检索记忆…</div>
        </div>
      </div>
    </div>

    <div class="row" style="flex:0 0 auto;padding-top:12px;border-top:1px solid var(--line)">
      <input v-model="input" class="grow" placeholder="输入问题，Enter 发送…" @keyup.enter="send" :disabled="busy" />
      <button class="primary" :disabled="busy || !input.trim()" @click="send">发送</button>
    </div>
  </div>
</template>