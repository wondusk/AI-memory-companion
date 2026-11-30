<template>
  <div>
    <div class="page-title">
      <h1>功能说明</h1>
      <span class="sub">Wails + Go + Vue 重写版</span>
    </div>

    <div class="grid cols-2">
      <div class="card">
        <h3>每日流程</h3>
        <ol class="small" style="line-height:2;padding-left:18px;margin:0">
          <li>白天采集：手动文字、前台窗口 OCR、文档导入。</li>
          <li>本地脱敏：手机号 / 邮箱 / 身份证 / 姓名 → 稳定占位符；密码、令牌、卡号整行丢弃。</li>
          <li>夜间整合：每日摘要 subagent → 记忆管理 agent（简略索引 + 按需详情）→ 写图。</li>
          <li>次日复习：桌宠读本地缓存卡片；缓存缺失才回云端补题。</li>
          <li>反馈驱动：记得 / 模糊 / 不记得，按 1/3/7/14/30/60/120 天阶梯调度。</li>
        </ol>
      </div>

      <div class="card">
        <h3>隐私边界</h3>
        <ul class="small" style="line-height:1.9;padding-left:18px;margin:0">
          <li>原始截图、音频、OCR 原文、真实姓名不出本机。</li>
          <li>云端只接收脱敏文本；占位符映射只存在本机 placeholder_map。</li>
          <li>默认只读前台窗口；排除密码管理器、网银、无痕浏览、登录页。</li>
          <li>截图只在内存处理，不落盘。</li>
        </ul>
      </div>
    </div>

    <div class="section grid cols-2">
      <div class="card">
        <h3>多智能体</h3>
        <div class="col small" style="line-height:1.8">
          <div><b>每日摘要 subagent</b>：只压缩当天片段，不接触记忆图。</div>
          <div><b>文档阅读 agent</b>：一份文档由一个逻辑 agent 读完；超长时分段摘要再综合。</div>
          <div><b>记忆管理 agent</b>：初始只看 id/type/title/summary/importance，需要时请求完整内容与边，再决定 create/merge/link/ignore/supersede。</div>
          <div><b>MemoryCopilot</b>：只读对话，search_nodes / get_node / list_due / list_recent 工具循环，回答带节点引用。</div>
        </div>
      </div>

      <div class="card">
        <h3>命令行</h3>
        <pre class="small mono" style="margin:0;white-space:pre-wrap;line-height:1.8">amc ingest --text "…"
amc list / show --id 3
amc edit --id 3 --instruction "改简洁"
amc import notes.pdf --defer [--legacy]
amc index --date 2026-11-30 [--backfill]
amc nightly --date 2026-11-30 [--legacy] [--offline]
amc review --offline [--limit 8]
amc chat --question "我最近学了什么"
amc screen --once [--full-screen] [--ocr-backend local|umi|windows]
amc ocr --install --paddle-from "D:/Umi-OCR/plugins/…"
amc audio --list-devices      # 需 ASR 构建
amc transcribe --wav a.wav    # 需 ASR 构建
amc logs --lines 40
amc stats / demo</pre>
        <p class="small muted">CLI 与桌面端共用同一份 SQLite 与同一套写入逻辑。</p>
      </div>
    </div>

    <div class="section card">
      <h3>技术栈</h3>
      <div class="row wrap small">
        <span class="pill accent">Wails v2</span>
        <span class="pill accent">Go 1.26+</span>
        <span class="pill accent">Vue 3 + Vite</span>
        <span class="pill">modernc.org/sqlite（纯 Go）</span>
        <span class="pill">RapidOCR / PaddleOCR sidecar</span>
        <span class="pill">Umi-OCR HTTP</span>
        <span class="pill">Windows 系统 OCR</span>
        <span class="pill">Vosk（内嵌模型）</span>
        <span class="pill">WebView2</span>
      </div>
      <p class="small muted" style="margin-bottom:0">发布版是单个 exe：模型与 Vosk 运行时全部内嵌，首启自动释放；OCR 引擎可选外置或改用系统 OCR。</p>
    </div>
  </div>
</template>