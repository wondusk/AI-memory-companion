<script setup>
import { inject } from 'vue'
import AppIcon from '../components/AppIcon.vue'
import PageHeader from '../components/PageHeader.vue'

const navigate = inject('navigate', null)

const timeline = [
  { title: '白天采集', text: '手动记录、前台窗口 OCR、录音、文档导入，以及微信 / QQ 聊天读取（滚动 OCR、文件导入、微信直连）。' },
  { title: '本地脱敏', text: '手机号 / 邮箱 / 身份证 / 姓名 → 稳定占位符；密码、令牌、卡号整行丢弃。' },
  { title: '夜间整合', text: '每日摘要 subagent → 记忆管理 agent（简略索引 + 按需详情）→ 写入记忆图。' },
  { title: '次日复习', text: '桌宠读本地缓存卡片；按记得 / 模糊 / 不记得调整下次出现时间。' },
]

const shortcuts = [
  { label: '配置云端模型', key: 'settings', icon: 'key' },
  { label: '管理本地模型', key: 'settings', icon: 'chip' },
  { label: '记录一条记忆', key: 'dashboard', icon: 'pen' },
  { label: '查看采集状态', key: 'capture', icon: 'scan' },
  { label: '打开记忆日历', key: 'calendar', icon: 'calendar' },
  { label: '查看通知中心', key: 'notifications', icon: 'bell' },
]

function go(key) {
  if (navigate) navigate(key)
}
</script>

<template>
  <div class="page">
    <PageHeader title="功能说明" subtitle="一天怎么用、数据在哪里、以及背后的多智能体管线。">
      <button class="btn sm" @click="go('settings')"><AppIcon name="settings" :size="13" /> 打开设置</button>
    </PageHeader>

    <div class="guide-timeline">
      <div v-for="(item, i) in timeline" :key="item.title" class="timeline-item">
        <div class="timeline-num">{{ i + 1 }}</div>
        <h4>{{ item.title }}</h4>
        <p>{{ item.text }}</p>
      </div>
    </div>

    <div class="quick-links">
      <button v-for="s in shortcuts" :key="s.label" class="quick-link" @click="go(s.key)">
        <AppIcon :name="s.icon" :size="16" /> {{ s.label }}
      </button>
    </div>

    <div class="panel" style="margin-bottom:18px">
      <div class="panel-head">
        <h3><AppIcon name="moon" :size="15" /> 外观与常驻</h3>
      </div>
      <ul class="guide-list">
        <li>设置页可选择浅色 / 深色 / 跟随系统；标题栏的月亮按钮也能快速切换，选择会保存。</li>
        <li>关闭窗口只会隐藏到托盘；右键托盘图标可打开控制中心、开关屏幕采集 / 录音，或退出应用。</li>
        <li>在设置 → 自动化里开启「开机自启」后，登录 Windows 会静默启动到托盘。</li>
        <li>每天 22:00（可改）自动运行夜间整合，完成后弹出系统通知；待办到期或明天到期也会提醒。</li>
        <li>安装版可在设置 → 关于里检查并安装新版本；便携版会跳转 Releases 下载页。安装前会等旧进程完全退出，避免文件占用导致失败。</li>
        <li>按 <b>Ctrl+K</b>（或点顶栏搜索框）打开全局搜索：记忆、精选、热榜、聊天片段、文档与页面跳转都在一处。</li>
      </ul>
    </div>

    <div class="guide-grid">
      <div class="panel">
        <div class="panel-head">
          <h3><AppIcon name="chip" :size="15" /> 本地模型</h3>
        </div>
        <ul class="guide-list">
          <li><b>语义检索</b>：下载 llama.cpp 运行时与 bge-small-zh（约 26 MB），搜索与助手使用「0.6 语义 + 0.4 关键词」混合排序；未安装自动回退关键词。</li>
          <li><b>OCR 引擎</b>：Rapid / Paddle 可选安装；未安装时回退 Windows 系统 OCR。</li>
          <li><b>语音转写</b>：Vosk 模型与运行时内嵌，首次启动自动解压。</li>
          <li>设置 → 模型与存储会显示每项的路径与占用，可随时卸载；卸载语义模型会同时清空已生成的向量。</li>
        </ul>
      </div>

      <div class="panel">
        <div class="panel-head">
          <h3><AppIcon name="spark" :size="15" /> 多智能体</h3>
        </div>
        <ul class="guide-list">
          <li><b>每日摘要 subagent</b>：只压缩当天片段，不接触记忆图。</li>
          <li><b>文档阅读 agent</b>：一份文档由一个逻辑 agent 读完；超长时分段摘要再综合。</li>
          <li><b>记忆管理 agent</b>：初始只看 id/type/title/summary/importance，需要时请求完整内容与边，再决定 create/merge/link/ignore/supersede。</li>
          <li><b>写作</b>：按需求把记忆写成总结 / 报告 / 提纲 / 手记，预览支持 Markdown 渲染与 LaTeX 公式，并可导出 A4 手写笔记。</li>
          <li><b>MemoryCopilot</b>：对话式检索，回答带节点引用；修改或删除必须先提议，由你确认后才写库。</li>
        </ul>
      </div>

      <div class="panel">
        <div class="panel-head">
          <h3><AppIcon name="lock" :size="15" /> 隐私边界</h3>
        </div>
        <ul class="guide-list">
          <li>原始截图、音频、OCR 原文、真实姓名不出本机。</li>
          <li>云端只接收脱敏文本；占位符映射只存在本机 placeholder_map。</li>
          <li>默认只读前台窗口；排除密码管理器、网银、无痕浏览、登录页。</li>
          <li>截图只在内存处理，不落盘；采集 → 排除规则里可查看并编辑。</li>
          <li>删除的节点先进回收站，可以恢复；设置 → 数据里支持一键备份与整库导出。</li>
        </ul>
      </div>

      <div class="panel">
        <div class="panel-head">
          <h3><AppIcon name="chat" :size="15" /> 聊天读取与备份</h3>
        </div>
        <ul class="guide-list">
          <li><b>滚动读取</b>：采集 → 聊天读取 →「预览当前聊天」，3 秒内切到微信 / QQ 会话窗口。程序模拟滚轮 + 截图 OCR 上翻历史，本地按重要度筛选、勾选后写入；本方式不读进程内存、不碰数据库。</li>
          <li><b>微信直连（高风险）</b>：侧栏「微信直连」直接读取本机微信 4.x 本地库——读取微信进程内存取 SQLCipher 密钥、解密 db_storage 副本后离线查询，可选生成 AI 摘要。只读、不注入、不改微信库、不联网；解密副本在断开或退出时删除，密钥不落盘；写入记忆仍走脱敏与指纹去重。启用前需在红色确认框里明确同意。</li>
          <li><b>QQ 直连（高风险）</b>：侧栏「QQ 直连」以同样方式读取本机 QQ(NTQQ) 的 nt_msg.db——读取 QQ.exe 内存提取密钥、剥离 1024 字节头后解密副本再离线查询，可选生成 AI 摘要。同样只读、不注入、不改 QQ 库、不联网；解密副本与密钥不留存，写入记忆走脱敏与指纹去重。启用前同样需在红色确认框里明确同意。</li>
          <li><b>导入聊天记录文件</b>：微信 / QQ「导出聊天记录」得到的 txt / html / mht，用「导入聊天记录文件」一次解析完整历史（比滚动 OCR 更全）。</li>
          <li><b>去重</b>：同一消息反复读取也只入库一次（按指纹）。</li>
          <li><b>WebDAV 备份</b>：设置 → 数据与备份 → 填地址 / 用户 / 密码，「备份并上传」把备份传到坚果云 / Nextcloud / ownCloud；密码用 DPAPI 本机加密。</li>
          <li><b>口令加密备份</b>：勾选「口令加密备份」后生成 .amcbackup（Argon2id 派生 + AES-256-GCM 分块加密），云端副本不含明文记忆；恢复时填同一口令。</li>
          <li><b>通知中心</b>：夜间整合、待办到期、精选推送与更新提醒都会留档，可按未读筛选、全部已读或跳到来源页。</li>
          <li><b>记忆日历</b>：按月查看每天新增的记忆、到期待办与复习卡片密度，点日期查看当天节点。</li>
          <li><b>存储管理</b>：设置 → 模型与存储里按类统计数据库 / 备份 / 日志 / 模型占用，可手动清理或设置每次启动 / 每天 / 每周自动清理（只清日志归档和超出 7 份的自动备份）。</li>
        </ul>
      </div>

      <div class="panel">
        <div class="panel-head">
          <h3><AppIcon name="settings" :size="15" /> 命令行</h3>
        </div>
        <pre class="code-block mono">amc ingest --text "…"
amc list / show --id 3
amc edit --id 3 --instruction "改简洁"
amc import notes.pdf --defer [--legacy]
amc index --date 2026-11-30 [--backfill]
amc nightly --date 2026-11-30 [--legacy] [--offline]
amc review --offline [--limit 8]
amc chat --question "我最近学了什么"
amc chatcap [--min 0.3] [--max-pages 30] [--write]   # 滚动读取前台聊天窗口
amc doctor --restore 备份.amcbackup                       # 加密备份需 AMC_BACKUP_PASSPHRASE
amc importchat wxchat.txt [--min 0.3] [--write]       # 导入微信/QQ 导出记录(txt/html/mht)
amc wechat detect                                     # 探测微信数据目录（不读内存）
amc wechat sessions --yes                             # ⚠ 高风险：读内存取密钥并解密，列会话（--yes 确认）
amc wechat messages wxid_xxx --yes [--min 0.3] [--write]  # ⚠ 高风险：读会话并本地筛选/写入
amc qq detect / sessions --yes / messages --yes       # ⚠ 高风险：QQ 直连，同微信
amc screen --once [--full-screen] [--ocr-backend local|umi|windows]
amc ocr --install --paddle-from "D:/Umi-OCR/plugins/…"
amc embed [--download] [--status] [--backfill]
amc audio --list-devices      # 需 ASR 构建
amc transcribe --wav a.wav    # 需 ASR 构建
amc logs --lines 40
amc stats / demo</pre>
        <p class="small muted" style="margin:10px 0 0">CLI 与桌面端共用同一份 SQLite 与同一套写入逻辑。</p>
      </div>
    </div>

    <div class="panel section">
      <div class="panel-head">
        <h3><AppIcon name="cards" :size="15" /> 技术栈</h3>
      </div>
      <div class="tech-pills">
        <span class="pill accent">Wails v2</span>
        <span class="pill accent">Go 1.26+</span>
        <span class="pill accent">Vue 3 + Vite</span>
        <span class="pill">modernc.org/sqlite（纯 Go）</span>
        <span class="pill">RapidOCR / PaddleOCR sidecar</span>
        <span class="pill">Umi-OCR HTTP</span>
        <span class="pill">Windows 系统 OCR</span>
        <span class="pill">Vosk（内嵌模型）</span>
        <span class="pill accent">llama.cpp（语义检索）</span>
        <span class="pill">bge-small-zh-v1.5</span>
        <span class="pill">WebView2</span>
      </div>
      <p class="small muted" style="margin-top:12px;margin-bottom:0">
        发布版是单个 exe：模型与 Vosk 运行时全部内嵌，首启自动释放；OCR 与语义模型可按需下载、随时卸载。
      </p>
    </div>
  </div>
</template>