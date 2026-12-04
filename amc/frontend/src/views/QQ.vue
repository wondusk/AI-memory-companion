<script setup>
import { computed, inject, onMounted, ref } from 'vue'
import { api, formatError } from '../api'
import AppIcon from '../components/AppIcon.vue'
import PageHeader from '../components/PageHeader.vue'

const notify = inject('notify')
const confirm = inject('confirm')

const status = ref(null)
const sessions = ref([])
const keyword = ref('')
const active = ref('')
const messages = ref([])
const analysis = ref(null)
const selected = ref([])
const busy = ref('')
const writeInfo = ref('')
const minScore = ref(0.3)
const limit = ref(200)
const useAI = ref(true)

const riskText = '高风险：本功能会读取正在运行的 QQ 进程内存以提取数据库密钥，并解密本机聊天库副本；' +
  '它能读到你的全部 QQ 历史消息。仅限备份与分析你本人账号的数据，请勿用于获取他人聊天记录。' +
  '解密与读取全程不联网；若勾选「生成 AI 摘要」，所选会话文本会发送到你配置的模型服务商。' +
  '解密副本会在断开时删除，密钥不落盘。'

const connected = computed(() => !!status.value?.available)
const activeName = computed(() => {
  const hit = sessions.value.find((s) => s.talker === active.value)
  return hit ? hit.name : active.value
})

async function detect() {
  busy.value = 'detect'
  try {
    status.value = await api.qqDetect('')
  } catch (err) {
    notify(formatError(err), 'error')
  } finally {
    busy.value = ''
  }
}

async function open() {
  const ok = await confirm({
    title: '确认启用高风险 QQ 直连？',
    message: riskText + '\n\n点击「继续」表示你确认此操作并自担风险。',
    confirmText: '我已知晓，继续',
    danger: true,
  })
  if (!ok) return
  busy.value = 'open'
  try {
    status.value = await api.qqOpen('')
    notify('已连接 QQ 本地库（内存副本将在断开时删除）', 'ok')
    await loadSessions()
  } catch (err) {
    notify(formatError(err), 'error')
    status.value = await api.qqDetect('').catch(() => status.value)
  } finally {
    busy.value = ''
  }
}

async function close() {
  busy.value = 'close'
  try {
    status.value = await api.qqClose()
    sessions.value = []
    messages.value = []
    analysis.value = null
    selected.value = []
    active.value = ''
    notify('已断开，解密副本已删除', 'ok')
  } catch (err) {
    notify(formatError(err), 'error')
  } finally {
    busy.value = ''
  }
}

async function loadSessions() {
  if (!connected.value) return
  busy.value = 'sessions'
  try {
    sessions.value = (await api.qqSessions(keyword.value, 300)) || []
  } catch (err) {
    notify(formatError(err), 'error')
  } finally {
    busy.value = ''
  }
}

async function pick(s) {
  if (busy.value) return
  active.value = s.talker
  analysis.value = null
  selected.value = []
  writeInfo.value = ''
  busy.value = 'messages'
  try {
    messages.value = (await api.qqMessages(s.talker, limit.value)) || []
  } catch (err) {
    notify(formatError(err), 'error')
    messages.value = []
  } finally {
    busy.value = ''
  }
}

async function analyze() {
  if (!active.value) return
  busy.value = 'analyze'
  analysis.value = null
  selected.value = []
  try {
    const res = await api.qqAnalyze(active.value, limit.value, minScore.value, useAI.value)
    analysis.value = res
    selected.value = (res.candidates || []).map((c) => c.fingerprint)
    const n = (res.candidates || []).length
    notify(n ? `筛选出 ${n} 条候选` + (res.summary ? '，并生成了摘要' : '') : '没有达到阈值的高价值内容', n ? 'ok' : 'error')
  } catch (err) {
    notify(formatError(err), 'error')
  } finally {
    busy.value = ''
  }
}

function selectAll() {
  selected.value = (analysis.value?.candidates || []).map((c) => c.fingerprint)
}
function selectNone() {
  selected.value = []
}

async function writeSelected() {
  const cands = analysis.value?.candidates || []
  const texts = cands.filter((c) => selected.value.includes(c.fingerprint)).map((c) => c.text)
  if (!texts.length) {
    notify('请至少勾选一条', 'error')
    return
  }
  const ok = await confirm({
    title: '写入记忆确认',
    message: `将把 ${texts.length} 条聊天内容经脱敏、指纹去重后写入记忆库。原始聊天不会入库，解密副本不受影响。`,
    confirmText: '写入',
  })
  if (!ok) return
  busy.value = 'write'
  try {
    const out = await api.chatWriteCandidates(texts)
    const skip = out.skipped || 0
    writeInfo.value = `新增 ${out.written} 条` + (skip ? `，跳过 ${skip} 条（重复或过短）` : '') + '；整合后可在记忆库查看'
    notify(`已写入 ${out.written} 条` + (skip ? `，跳过 ${skip} 条` : ''), 'ok')
    if (out.written > 0) selected.value = []
  } catch (err) {
    notify(formatError(err), 'error')
  } finally {
    busy.value = ''
  }
}

async function copySummary() {
  const text = analysis.value?.summary
  if (!text) return
  try {
    await navigator.clipboard.writeText(text)
    notify('摘要已复制', 'ok')
  } catch {
    notify('复制失败，可手动选中', 'error')
  }
}

// 进入页面自动探测目录。探测只做文件系统扫描（见模板中的说明文案），
// 不读进程内存、不解密、不联网；真正的敏感操作在「连接并解密」的二次确认之后。
onMounted(detect)
</script>

<template>
  <div class="page">
    <PageHeader title="QQ 直连" subtitle="直接读取并分析本机 QQ(NTQQ) 聊天记录：读进程内存取密钥、解密本地库副本，再做本地筛选与摘要。">
      <span class="pill danger"><AppIcon name="lock" :size="12" /> 高风险</span>
      <button v-if="connected" class="btn ghost sm" :disabled="!!busy" @click="close">
        {{ busy === 'close' ? '断开中…' : '断开并删除副本' }}
      </button>
    </PageHeader>

    <div class="risk-banner" role="alert">
      <div class="risk-icon"><AppIcon name="lock" :size="18" /></div>
      <div class="grow">
        <strong>高风险能力</strong>
        <p>{{ riskText }}</p>
      </div>
    </div>

    <div class="capture-grid">
      <section class="panel">
        <div class="panel-head">
          <div><h3>连接 QQ 本地库</h3><p class="panel-sub">读取当前登录 QQ 的加密消息库；需 QQ 正在运行并已登录。</p></div>
          <span class="pill" :class="connected ? 'ok' : 'warn'">{{ connected ? '已连接' : '未连接' }}</span>
        </div>

        <div class="config-list">
          <div class="config-row"><span class="config-key">数据目录</span><span class="config-value mono">{{ status?.db_dir || '未找到' }}</span></div>
          <div class="config-row"><span class="config-key">账号</span><span class="config-value mono">{{ status?.account || '—' }}</span></div>
          <div class="config-row"><span class="config-key">目录探测</span><span class="config-value">{{ status?.found ? '已找到' : '未找到' }}</span></div>
          <div class="config-row"><span class="config-key">会话数</span><span class="config-value mono">{{ status?.sessions ?? '—' }}</span></div>
          <div class="config-row"><span class="config-key">最近连接</span><span class="config-value mono">{{ status?.last_open_at || '—' }}</span></div>
        </div>
        <div v-if="status?.detail" class="small muted" style="margin-top:8px">{{ status.detail }}</div>
        <div class="small muted" style="margin-top:6px">
          自动探测只检查本机常见位置是否存在 QQ 数据库文件（仅读取目录与文件名，
          不读取任何聊天内容、不联网、不触碰 QQ 进程）；解密需在下方二次确认后才会发生。
        </div>

        <div class="row wrap" style="margin-top:12px">
          <button class="btn ghost" :disabled="!!busy" @click="detect">
            {{ busy === 'detect' ? '探测中…' : '重新探测目录' }}
          </button>
          <button class="btn danger" :disabled="!!busy || connected" @click="open">
            <span v-if="busy === 'open'" class="spin"></span>
            <AppIcon v-else name="lock" :size="14" />
            {{ busy === 'open' ? '连接中…' : '连接并解密（高风险）' }}
          </button>
        </div>

        <details v-if="(status?.log || []).length" class="log-box">
          <summary>连接日志（{{ status.log.length }} 行）</summary>
          <pre>{{ (status.log || []).join('\n') }}</pre>
        </details>

        <div class="notice" style="margin-top:12px">
          <AppIcon name="lock" :size="14" />
          <span class="grow">只读：不注入、不改 QQ 库；解密与读取全程不联网，密钥仅在内存中使用，解密副本在断开或关闭应用时删除。勾选「生成 AI 摘要」时，所选会话文本会发送到你配置的模型服务商。</span>
        </div>
      </section>

      <section class="panel">
        <div class="panel-head">
          <div><h3>选择会话</h3><p class="panel-sub">从私聊与群聊消息表聚合，按最近活跃排序。</p></div>
          <span class="pill">{{ sessions.length }} 个</span>
        </div>
        <div class="row" style="margin-bottom:8px">
          <input v-model="keyword" class="grow" placeholder="按会话/最近消息搜索" :disabled="!connected" @keyup.enter="loadSessions" />
          <button class="btn sm" :disabled="!connected || !!busy" @click="loadSessions">刷新</button>
        </div>
        <div v-if="!connected" class="empty" style="padding:36px 12px">
          <span class="empty-icon"><AppIcon name="chat" :size="20" /></span>
          <div class="small">先在上方「连接并解密」后再选择会话。</div>
        </div>
        <div v-else class="session-list scroll">
          <button
            v-for="s in sessions"
            :key="s.talker"
            class="session-item"
            :class="{ active: s.talker === active }"
            @click="pick(s)"
          >
            <span class="session-name">{{ s.name }} <span v-if="s.is_group" class="pill" style="font-size:10px;padding:0 5px">群</span></span>
            <span class="session-sub small muted">{{ s.last_message || '（无文本）' }}</span>
            <span class="session-time small muted">{{ s.last_time }}</span>
          </button>
          <div v-if="!sessions.length" class="empty" style="padding:24px 12px"><div class="small">没有会话</div></div>
        </div>
      </section>
    </div>

    <section v-if="active" class="panel" style="margin-top:16px">
      <div class="panel-head">
        <div><h3>分析：{{ activeName }}</h3><p class="panel-sub">读取最近 {{ limit }} 条，本地打分筛选；可选生成摘要。</p></div>
        <span class="pill danger">读取内存</span>
      </div>
      <div class="row wrap" style="align-items:flex-end;gap:12px">
        <div class="field" style="width:120px"><label>条数</label><input v-model.number="limit" type="number" min="10" max="500" /></div>
        <div class="field" style="width:130px"><label>最低重要度</label><input v-model.number="minScore" type="number" min="0" max="1" step="0.05" /></div>
        <label class="row" style="gap:6px;padding-bottom:6px"><input type="checkbox" v-model="useAI" /> 生成 AI 摘要</label>
        <span class="small muted" style="padding-bottom:6px">勾选后会把所选会话文本发送到你配置的模型服务（如 DeepSeek）；取消勾选则全程本地处理。</span>
        <button class="btn primary" :disabled="!!busy" @click="analyze">
          <span v-if="busy === 'analyze'" class="spin"></span>
          <AppIcon v-else name="spark" :size="14" />
          {{ busy === 'analyze' ? '分析中…' : '读取并分析' }}
        </button>
      </div>

      <div v-if="messages.length" class="msg-preview">
        <div class="msg-preview-head small muted">原始消息预览（仅展示，不直接入库）· {{ messages.length }} 条</div>
        <div class="msg-scroll scroll">
          <div v-for="m in messages" :key="m.seq" class="msg-row" :class="{ self: m.is_self }">
            <span class="msg-time">{{ m.time }}</span>
            <span class="msg-sender">{{ m.is_self ? '我' : m.sender }}</span>
            <span class="msg-text">{{ m.content }}</span>
          </div>
        </div>
      </div>

      <div v-if="analysis" style="margin-top:14px">
        <div v-if="analysis.warning" class="notice warn" style="margin-bottom:10px">
          <AppIcon name="spark" :size="14" /><span class="grow">{{ analysis.warning }}</span>
        </div>
        <div v-if="analysis.summary" class="summary-box">
          <div class="row between">
            <strong>会话摘要</strong>
            <button class="btn ghost sm" @click="copySummary">复制</button>
          </div>
          <p class="summary-text">{{ analysis.summary }}</p>
        </div>

        <div class="row between wrap" style="margin:14px 0 8px">
          <strong>本地筛选候选（{{ (analysis.candidates || []).length }}）</strong>
          <div class="row" style="gap:6px">
            <button class="btn ghost sm" @click="selectAll">全选</button>
            <button class="btn ghost sm" @click="selectNone">全不选</button>
            <button class="btn sm" :disabled="!!busy || !selected.length" @click="writeSelected">
              写入已选（{{ selected.length }}）
            </button>
          </div>
        </div>
        <div v-if="writeInfo" class="small" style="color:var(--accent);margin-bottom:8px">{{ writeInfo }}</div>
        <div v-if="(analysis.candidates || []).length" class="cand-list">
          <label v-for="c in analysis.candidates" :key="c.fingerprint" class="cand-row">
            <input type="checkbox" :value="c.fingerprint" v-model="selected" />
            <span class="cand-score">{{ c.importance.toFixed(2) }}</span>
            <span class="cand-text">{{ c.text }}</span>
          </label>
        </div>
        <div v-else class="empty" style="padding:22px"><div class="small">没有达到阈值的高价值内容，可调低「最低重要度」重试。</div></div>
      </div>
    </section>
  </div>
</template>

<style scoped>
.risk-banner {
  display: flex;
  gap: 12px;
  align-items: flex-start;
  padding: 14px 16px;
  margin-bottom: 16px;
  border: 1px solid var(--danger-line-strong);
  border-radius: var(--card-radius);
  background: var(--danger-soft);
}
.risk-banner .risk-icon { color: var(--danger); flex: none; margin-top: 1px; }
.risk-banner strong { color: var(--danger-ink); }
.risk-banner p { margin: 4px 0 0; font-size: 13px; line-height: 1.6; color: var(--text); }
.btn.danger { background: var(--danger); color: #fff; border-color: transparent; }
.btn.danger:hover:not(:disabled) { background: var(--danger-ink); }
.log-box { margin-top: 12px; }
.log-box summary { cursor: pointer; font-size: 12.5px; color: var(--muted); }
.log-box pre {
  margin: 8px 0 0; max-height: 180px; overflow: auto; padding: 10px 12px;
  font-size: 12px; line-height: 1.5; white-space: pre-wrap; word-break: break-word;
  background: color-mix(in srgb, var(--surface) 60%, #000 22%);
  border-radius: 10px; color: var(--text);
}
.session-list { max-height: 360px; overflow: auto; display: flex; flex-direction: column; gap: 4px; }
.session-item {
  display: grid; grid-template-columns: 1fr auto; grid-template-rows: auto auto;
  gap: 2px 10px; text-align: left; padding: 8px 10px;
  border: 1px solid var(--line); border-radius: var(--control-radius);
  background: var(--surface); cursor: pointer;
}
.session-item:hover { border-color: var(--accent); }
.session-item.active { border-color: var(--accent); background: color-mix(in srgb, var(--surface) 82%, var(--accent) 12%); }
.session-name { font-weight: 650; font-size: 13.5px; }
.session-sub { grid-column: 1; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.session-time { grid-column: 2; grid-row: 1; }
.msg-preview { margin-top: 12px; }
.msg-preview-head { margin-bottom: 6px; }
.msg-scroll { max-height: 260px; overflow: auto; display: flex; flex-direction: column; gap: 4px; padding: 8px; border: 1px solid var(--line); border-radius: var(--control-radius); background: var(--surface); }
.msg-row { display: flex; gap: 8px; font-size: 13px; line-height: 1.5; }
.msg-row.self { color: var(--muted); }
.msg-time { flex: none; color: var(--muted); font-variant-numeric: tabular-nums; }
.msg-sender { flex: none; font-weight: 650; max-width: 120px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.msg-text { flex: 1; word-break: break-word; }
.summary-box { padding: 12px 14px; border: 1px solid var(--line); border-radius: var(--control-radius); background: var(--surface); }
.summary-text { margin: 8px 0 0; white-space: pre-wrap; line-height: 1.7; font-size: 13.5px; }
.cand-list { display: flex; flex-direction: column; gap: 6px; }
.cand-row { display: flex; gap: 10px; align-items: flex-start; padding: 8px 10px; border: 1px solid var(--line); border-radius: var(--control-radius); background: var(--surface); }
.cand-score { flex: none; font-variant-numeric: tabular-nums; color: var(--accent); font-weight: 650; }
.cand-text { flex: 1; word-break: break-word; font-size: 13px; line-height: 1.5; }
</style>
