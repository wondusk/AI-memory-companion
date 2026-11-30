<script setup>
import { computed, inject, onBeforeUnmount, onMounted, reactive, ref } from 'vue'
import { api, formatError } from '../api'

const emit = defineEmits(['open-center', 'notify'])
const notify = inject('notify', (msg, kind) => emit('notify', msg, kind))

const cards = ref([])
const index = ref(0)
const revealed = ref(false)
const loading = ref(true)
const busy = ref(false)
const editing = ref(false)
const aiInstruction = ref('')
const form = reactive({ title: '', content: '', type: 'fact', importance: 0.5 })

const today = new Date().toISOString().slice(0, 10)
const card = computed(() => cards.value[index.value] || null)
const progress = computed(() => cards.value.length ? `${index.value + 1} / ${cards.value.length}` : '0 / 0')

const typeLabel = { fact: '事实', event: '事件', person: '人物', concept: '概念', todo: '待办', day: '日期' }
const cardLabel = { clue: '线索回忆', cloze: '填空', scenario: '情景重现', relation: '关联提问' }

async function load() {
  loading.value = true
  try {
    cards.value = (await api.todayQueue()) || []
    index.value = 0
    revealed.value = false
  } catch (err) {
    notify(formatError(err), 'error')
  } finally {
    loading.value = false
  }
}

function next() {
  revealed.value = false
  editing.value = false
  if (index.value + 1 < cards.value.length) index.value += 1
  else cards.value = []
}

async function send(feedback) {
  if (!card.value || busy.value) return
  busy.value = true
  try {
    await api.feedback(card.value.node_id, card.value.card_type, feedback)
    next()
  } catch (err) {
    notify(formatError(err), 'error')
  } finally {
    busy.value = false
  }
}

async function setImportant(level) {
  if (!card.value || busy.value) return
  busy.value = true
  try {
    const result = await api.setImportance(card.value.node_id, level)
    if (level === 'low') {
      notify('已标记为不重要并移出复习', 'ok')
      if (confirm('要把这条记忆从记忆库删除吗？')) {
        await api.deleteNode(card.value.node_id)
        notify('已删除', 'ok')
      }
      next()
    } else {
      card.value.importance = result.importance
      notify(`重要度已更新为 ${result.importance}`, 'ok')
    }
  } catch (err) {
    notify(formatError(err), 'error')
  } finally {
    busy.value = false
  }
}

function startEdit() {
  if (!card.value) return
  form.title = card.value.title
  form.content = card.value.answer || ''
  form.type = card.value.type
  form.importance = card.value.importance
  aiInstruction.value = ''
  editing.value = true
}

async function saveEdit() {
  if (!card.value) return
  busy.value = true
  try {
    await api.updateNode({
      id: card.value.node_id,
      title: form.title,
      content: form.content,
      type: form.type,
      importance: Number(form.importance),
    })
    notify('已保存，缓存卡片已失效', 'ok')
    editing.value = false
    await load()
  } catch (err) {
    notify(formatError(err), 'error')
  } finally {
    busy.value = false
  }
}

async function aiRewrite() {
  if (!card.value || !aiInstruction.value.trim()) return
  busy.value = true
  try {
    const result = await api.editWithLLM(card.value.node_id, aiInstruction.value)
    form.title = result.title
    form.content = result.content
    form.type = result.node_type
    form.importance = result.importance
    notify(result.note || 'AI 已改写，确认后保存', 'ok')
  } catch (err) {
    notify(formatError(err), 'error')
  } finally {
    busy.value = false
  }
}

onMounted(load)
onBeforeUnmount(() => {})
</script>

<template>
  <div class="pet">
    <div class="pet-head">
      <span class="pet-date">{{ today }}</span>
      <span class="pet-progress">{{ loading ? '加载中…' : progress }}</span>
    </div>

    <div v-if="loading" class="pet-empty"><span class="spin"></span></div>

    <div v-else-if="!card" class="pet-empty">
      <div style="font-size:15px;margin-bottom:10px">今天没有到期记忆</div>
      <div class="small" style="margin-bottom:16px">可以运行夜间任务生成次日卡片，或去记忆库看看。</div>
      <div class="row" style="justify-content:center">
        <button class="primary" @click="load">重新加载</button>
        <button @click="$emit('open-center')">打开控制中心</button>
      </div>
    </div>

    <template v-else>
      <div class="pet-card">
        <div class="pet-badges">
          <span class="pill accent">{{ typeLabel[card.type] || card.type }} · {{ card.title }}</span>
          <span class="pill">{{ cardLabel[card.card_type] || card.card_type }}</span>
          <span class="pill">{{ card.source === 'cache' ? '缓存' : card.source === 'llm' ? '云端' : '本地' }}</span>
          <span class="pill">step {{ card.step }}</span>
        </div>

        <div class="pet-question">{{ card.question }}</div>

        <div v-if="!revealed" class="row">
          <button class="primary grow" @click="revealed = true">显示答案</button>
          <button class="ghost" :disabled="busy" @click="next">跳过</button>
        </div>
        <template v-else>
          <div class="pet-answer">{{ card.answer }}</div>
          <div class="pet-actions">
            <button class="primary" :disabled="busy" @click="send('remembered')">记得</button>
            <button :disabled="busy" @click="send('fuzzy')">模糊</button>
            <button class="danger" :disabled="busy" @click="send('forgot')">不记得</button>
            <button class="ghost" :disabled="busy" @click="next">跳过</button>
          </div>
        </template>

        <div v-if="editing" class="col" style="border-top:1px solid var(--line);padding-top:12px">
          <div class="field"><label>标题</label><input v-model="form.title" /></div>
          <div class="field"><label>内容</label><textarea v-model="form.content" style="min-height:110px"></textarea></div>
          <div class="row">
            <div class="field grow">
              <label>类型</label>
              <select v-model="form.type">
                <option value="fact">事实</option><option value="event">事件</option>
                <option value="person">人物</option><option value="concept">概念</option>
                <option value="todo">待办</option>
              </select>
            </div>
            <div class="field grow"><label>重要度</label><input v-model.number="form.importance" type="number" min="0" max="1" step="0.1" /></div>
          </div>
          <div class="field">
            <label>AI 改写要求</label>
            <div class="row">
              <input v-model="aiInstruction" class="grow" placeholder="例如：改得更简洁，只保留结论" />
              <button :disabled="busy || !aiInstruction.trim()" @click="aiRewrite">改写</button>
            </div>
          </div>
          <div class="row" style="justify-content:flex-end">
            <button class="ghost" @click="editing = false">取消</button>
            <button class="primary" :disabled="busy" @click="saveEdit">保存</button>
          </div>
        </div>

        <div class="row wrap" style="border-top:1px solid var(--line);padding-top:10px">
          <span class="small muted">重要度</span>
          <button class="ghost" :disabled="busy" @click="setImportant('very_high')">很重要</button>
          <button class="ghost" :disabled="busy" @click="setImportant('high')">重要</button>
          <button class="ghost" :disabled="busy" @click="setImportant('normal')">一般</button>
          <button class="ghost danger" :disabled="busy" @click="setImportant('low')">不重要</button>
          <span class="grow"></span>
          <button class="ghost" @click="startEdit">修改</button>
        </div>
      </div>

      <div class="pet-footer">
        <span class="pet-progress">{{ progress }}</span>
        <span class="grow"></span>
        <button class="ghost" @click="load">刷新</button>
        <button class="ghost" @click="$emit('open-center')">控制中心</button>
      </div>
    </template>
  </div>
</template>