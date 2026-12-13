import { test, expect } from '@playwright/test'

const views = [
  ['dashboard', '概览'],
  ['memory', '记忆库'],
  ['graph', '图谱'],
  ['calendar', '日历'],
  ['chat', '记忆助手'],
  ['doc', '写作'],
  ['feed', '精选'],
  ['hot', '热榜'],
  ['capture', '采集'],
  ['chat-import', '聊天导入'],
  ['notifications', '通知'],
  ['settings', '设置'],
]

test('全部页签可打开且无控制台错误', async ({ page }) => {
  const errors = []
  page.on('console', (msg) => {
    if (msg.type() === 'error') errors.push(msg.text())
  })
  page.on('pageerror', (err) => errors.push('pageerror: ' + err.message))

  await page.goto('/?mock=1')
  await expect(page.locator('.sidebar')).toBeVisible()

  for (const [key, label] of views) {
    await page.locator('.nav-item', { hasText: label }).first().click()
    await expect(page.locator('.main')).toBeVisible()
    await page.waitForTimeout(250)
    const errorsNow = errors.filter((e) => !e.includes('favicon'))
    expect(errorsNow, `页签 ${label} 出现控制台错误`).toEqual([])
  }
})

test('命令面板 Ctrl+K 搜索与键盘选择', async ({ page }) => {
  await page.goto('/?mock=1')
  await page.locator('.search-trigger').focus()
  await page.keyboard.press('Control+k')
  await expect(page.locator('.palette')).toBeVisible()
  await expect(page.locator('.palette-input input')).toBeFocused()
  await page.keyboard.press('Tab')
  await expect(page.locator('.palette-input input')).toBeFocused()
  await page.locator('.palette-input input').fill('记忆')
  await expect(page.locator('.palette-item').first()).toBeVisible()
  await page.keyboard.press('Escape')
  await expect(page.locator('.palette')).toHaveCount(0)
  await expect(page.locator('.search-trigger')).toBeFocused()
})

test('通知中心筛选与全部已读', async ({ page }) => {
  await page.goto('/?mock=1')
  await page.locator('.nav-item', { hasText: '通知' }).first().click()
  await expect(page.locator('.page')).toBeVisible()
  await page.getByRole('button', { name: /未读/ }).click()
  await expect(page.locator('.panel.unread').first()).toBeVisible()
  await page.getByRole('button', { name: /全部已读/ }).click()
})

test('日历可切月并点选某天', async ({ page }) => {
  await page.goto('/?mock=1')
  await page.locator('.nav-item', { hasText: '日历' }).first().click()
  await expect(page.locator('.cal-grid')).toBeVisible()
  await page.getByRole('button', { name: '下个月' }).click()
  await page.getByRole('button', { name: '今天' }).click()
  await page.locator('.cal-cell').nth(10).click()
  await expect(page.locator('.cal-cell.selected')).toHaveCount(1)
})

test('概览与记忆库默认展示最新记忆', async ({ page }) => {
  await page.goto('/?mock=1')
  await expect(page.locator('.recent-item').first()).toContainText('#5')
  await page.locator('.nav-item', { hasText: '记忆库' }).first().click()
  await expect(page.locator('.memory-item-id').first()).toHaveText('#5')
})

test('存储页隐藏 0B 的旧版本行', async ({ page }) => {
  await page.goto('/?mock=1')
  await page.locator('.nav-item.nav-settings').click()
  await page.locator('.settings-nav-item', { hasText: '模型与连接' }).click()
  await expect(page.locator('.table')).toBeVisible()
  await expect(page.locator('.table tr', { hasText: '旧版本安装文件' })).toHaveCount(0)
})

test('写作页 Markdown 可渲染', async ({ page }) => {
  await page.goto('/?mock=1')
  await page.locator('.nav-item', { hasText: '写作' }).first().click()
  await expect(page.locator('.page')).toBeVisible()
})

test('设置各分区可切换', async ({ page }) => {
  await page.goto('/?mock=1')
  await page.locator('.nav-item.nav-settings').click()
  const sections = ['外观', '模型与连接', '自动化与提醒', '信息源与偏好', '数据与备份', '关于与更新']
  for (const label of sections) {
    await page.locator('.settings-nav-item', { hasText: label }).click()
    await expect(page.locator('.settings-content')).toBeVisible()
  }
})
test('写作生成后 Markdown 与公式渲染', async ({ page }) => {
  await page.goto('/?mock=1')
  await page.locator('.nav-item', { hasText: '写作' }).first().click()
  await page.locator('textarea').first().fill('总结一下混合检索')
  await page.getByRole('button', { name: /生成学习总结/ }).click()
  await expect(page.locator('.md-view h1')).toContainText('学习总结')
  await expect(page.locator('.md-view table')).toBeVisible()
  await expect(page.locator('.md-view .katex').first()).toBeVisible()
})

test('微信直连：高风险横幅、二次确认与分析', async ({ page }) => {
  await page.goto('/?mock=1')
  await page.locator('.nav-item', { hasText: '聊天导入' }).first().click()
  await page.getByRole('tab', { name: '微信' }).click()
  await expect(page.locator('.risk-banner')).toBeVisible()
  await expect(page.locator('.risk-banner')).toContainText('高风险')

  // 点击连接应弹出二次确认（danger 文案），而不是直接连。
  await page.getByRole('button', { name: /连接并解密/ }).click()
  await expect(page.locator('.modal-card[role="dialog"]')).toBeVisible()
  await page.getByRole('button', { name: /我已知晓，继续/ }).click()

  // 连接后列出会话，选中会话并分析。
  await expect(page.locator('.session-item').first()).toBeVisible()
  await page.locator('.session-item').first().click()
  await page.getByRole('button', { name: /读取并分析/ }).click()
  await expect(page.locator('.summary-box')).toBeVisible()
  await expect(page.locator('.cand-row').first()).toBeVisible()
})

test('QQ 直连：高风险横幅、二次确认与分析', async ({ page }) => {
  await page.goto('/?mock=1')
  await page.locator('.nav-item', { hasText: '聊天导入' }).first().click()
  await page.getByRole('tab', { name: 'QQ' }).click()
  await expect(page.locator('.risk-banner')).toBeVisible()
  await expect(page.locator('.risk-banner')).toContainText('高风险')

  await page.getByRole('button', { name: /连接并解密/ }).click()
  await expect(page.locator('.modal-card[role="dialog"]')).toBeVisible()
  await page.getByRole('button', { name: /我已知晓，继续/ }).click()

  await expect(page.locator('.session-item').first()).toBeVisible()
  await page.locator('.session-item').first().click()
  await page.getByRole('button', { name: /读取并分析/ }).click()
  await expect(page.locator('.summary-box')).toBeVisible()
  await expect(page.locator('.cand-row').first()).toBeVisible()
})

test('微信直连：群聊筛选与多选批量分析', async ({ page }) => {
  await page.goto('/?mock=1')
  await page.locator('.nav-item', { hasText: '聊天导入' }).first().click()
  await page.getByRole('tab', { name: '微信' }).click()
  await page.getByRole('button', { name: /连接并解密/ }).click()
  await page.getByRole('button', { name: /我已知晓，继续/ }).click()
  await expect(page.locator('.session-item').first()).toBeVisible()

  // 仅群聊：私聊被过滤，只显示群会话。
  await page.locator('.seg-btn', { hasText: '仅群聊' }).click()
  await expect(page.locator('.session-item')).toHaveCount(2)
  await expect(page.locator('.session-item', { hasText: 'Alice' })).toHaveCount(0)

  // 多选：勾选特定群聊并批量分析，只读取所选会话。
  await page.locator('.multi-toggle input').check()
  await page.locator('.session-item', { hasText: '项目群' }).click()
  await page.locator('.session-item', { hasText: '产品研发群' }).click()
  await page.getByRole('button', { name: /批量分析所选/ }).click()
  await expect(page.locator('.summary-box')).toBeVisible()
  await expect(page.locator('.cand-src').first()).toBeVisible()

  // 回到全部：私聊重新出现。
  await page.locator('.seg-btn', { hasText: '全部' }).click()
  await expect(page.locator('.session-item', { hasText: 'Alice' })).toBeVisible()
})

test('QQ 直连：群聊筛选与多选批量分析', async ({ page }) => {
  await page.goto('/?mock=1')
  await page.locator('.nav-item', { hasText: '聊天导入' }).first().click()
  await page.getByRole('tab', { name: 'QQ' }).click()
  await page.getByRole('button', { name: /连接并解密/ }).click()
  await page.getByRole('button', { name: /我已知晓，继续/ }).click()
  await expect(page.locator('.session-item').first()).toBeVisible()

  // 仅群聊：私聊被过滤。
  await page.locator('.seg-btn', { hasText: '仅群聊' }).click()
  await expect(page.locator('.session-item')).toHaveCount(2)
  await expect(page.locator('.session-item', { hasText: 'u_friend' })).toHaveCount(0)

  // 多选：勾选特定群聊并批量分析。
  await page.locator('.multi-toggle input').check()
  await page.locator('.session-item', { hasText: '123456789' }).click()
  await page.locator('.session-item', { hasText: '产品研发群' }).click()
  await page.getByRole('button', { name: /批量分析所选/ }).click()
  await expect(page.locator('.summary-box')).toBeVisible()
  await expect(page.locator('.cand-src').first()).toBeVisible()
})

test('Web Storage 不可用时应用与主要页面仍可使用', async ({ page }) => {
  const errors = []
  page.on('pageerror', (err) => errors.push(err.message))
  await page.addInitScript(() => {
    for (const method of ['getItem', 'setItem']) {
      Object.defineProperty(Storage.prototype, method, {
        configurable: true,
        value() { throw new DOMException('storage disabled', 'SecurityError') },
      })
    }
  })
  await page.goto('/?mock=1')
  await expect(page.locator('.sidebar')).toBeVisible()
  await page.locator('.appearance-trigger').click()
  await page.locator('.theme-card').nth(1).click()
  await expect(page.locator('html')).toHaveAttribute('data-theme', 'sky')
  await page.locator('.nav-item', { hasText: '记忆助手' }).first().click()
  await expect(page.locator('.chat-empty')).toBeVisible()
  await page.locator('.nav-item', { hasText: '热榜' }).first().click()
  await expect(page.locator('.hot-title').first()).toBeVisible()
  expect(errors).toEqual([])
})

test('热榜保留平台返回的非数字热度文本', async ({ page }) => {
  await page.goto('/?mock=1')
  await page.locator('.nav-item', { hasText: '热榜' }).first().click()
  await expect(page.locator('.hot-title')).toHaveText('示例热榜条目')
  await expect(page.locator('.heat')).toHaveText('120万')
})

test('热榜快速切换时慢响应不会覆盖当前平台', async ({ page }) => {
  await page.goto('/?mock=1')
  await page.evaluate(() => {
    window.__hotPending = {}
    window.go.main.App.HotItems = (platform) => new Promise((resolve) => {
      window.__hotPending[platform] = (title) => resolve([{
        platform, rank: 1, external_id: platform, title, url: '', summary: '', heat: '热度飙升', score: 0.7,
      }])
    })
  })
  await page.locator('.nav-item', { hasText: '热榜' }).first().click()
  await expect.poll(() => page.evaluate(() => Boolean(window.__hotPending.weibo))).toBe(true)
  await page.locator('.plat-name', { hasText: '知乎' }).click()
  await expect.poll(() => page.evaluate(() => Boolean(window.__hotPending.zhihu))).toBe(true)
  await page.evaluate(() => window.__hotPending.zhihu('当前知乎结果'))
  await expect(page.locator('.hot-title')).toHaveText('当前知乎结果')
  await page.evaluate(() => window.__hotPending.weibo('过期微博结果'))
  await expect(page.locator('.hot-title')).toHaveText('当前知乎结果')
  await expect(page.locator('.plat-chip.active .plat-name')).toHaveText('知乎')
})

test('记忆库深搜不会被较早的列表请求覆盖', async ({ page }) => {
  await page.goto('/?mock=1')
  await page.evaluate(() => {
    window.go.main.App.ListNodes = () => new Promise((resolve) => {
      window.__resolveMemoryList = () => resolve([{
        id: 99, type: 'fact', title: '过期列表结果', summary: '', status: 'active', importance: 0.5,
      }])
    })
    window.go.main.App.SearchNodes = async () => [{
      id: 5, type: 'concept', title: '当前深搜结果', summary: '最新', status: 'active', importance: 0.8,
    }]
  })
  await page.locator('.nav-item', { hasText: '记忆库' }).first().click()
  const input = page.locator('.memory-toolbar input')
  await input.fill('洛必达')
  await input.press('Enter')
  await expect(page.locator('.memory-item-title')).toHaveText('当前深搜结果')
  await page.evaluate(() => window.__resolveMemoryList())
  await expect(page.locator('.memory-item-title')).toHaveText('当前深搜结果')
  await expect(page.locator('.search-hint')).toBeVisible()
  await expect(page.locator('.detail-head')).toHaveCount(0)
})

test('Markdown 保留字面占位文本并清理最终 HTML', async ({ page }) => {
  await page.goto('/?mock=1')
  await page.evaluate(() => {
    window.go.main.App.GenerateDocument = async () => ({
      title: '边界验证',
      markdown: '# 边界验证\n\nAMCMATHSPANX0X 是普通字面量。\n\n$E=mc^2$\n\n<img src=x onerror="window.__markdownXss = true">',
      node_ids: [], context_chars: 20,
    })
  })
  await page.locator('.nav-item', { hasText: '写作' }).first().click()
  await page.locator('textarea').first().fill('验证渲染边界')
  await page.getByRole('button', { name: /生成学习总结/ }).click()
  await expect(page.locator('.md-view')).toContainText('AMCMATHSPANX0X 是普通字面量。')
  await expect(page.locator('.md-view .katex')).toBeVisible()
  await expect(page.locator('.md-view img')).toHaveCount(1)
  expect(await page.locator('.md-view img').getAttribute('onerror')).toBeNull()
  expect(await page.evaluate(() => window.__markdownXss)).toBeUndefined()
})

test('桌面后端延迟注入时首屏会等待并自动完成加载', async ({ page }) => {
  const errors = []
  page.on('pageerror', (err) => errors.push(err.message))
  await page.goto('/?mock=1&mockDelay=500')
  await expect(page.locator('.sidebar')).toBeVisible()
  await expect(page.locator('.recent-item').first()).toContainText('#5')
  await expect(page.locator('.toast.error')).toHaveCount(0)
  expect(errors).toEqual([])
})

test('日历快速切换日期时只展示当前选择', async ({ page }) => {
  await page.goto('/?mock=1')
  await page.locator('.nav-item', { hasText: '日历' }).first().click()
  await expect(page.locator('.day-node').first()).toBeVisible()
  await page.evaluate(() => {
    window.__calendarPending = {}
    window.go.main.App.CalendarDayNodes = (iso) => new Promise((resolve) => {
      window.__calendarPending[iso] = (title) => resolve([{ id: 5, type: 'concept', title, summary: '', status: 'active' }])
    })
  })
  await page.locator('.cal-cell').nth(10).click()
  await expect.poll(() => page.evaluate(() => Object.keys(window.__calendarPending).length)).toBe(1)
  await page.locator('.cal-cell').nth(11).click()
  await expect.poll(() => page.evaluate(() => Object.keys(window.__calendarPending).length)).toBe(2)
  await page.evaluate(() => {
    const keys = Object.keys(window.__calendarPending)
    window.__calendarPending[keys[1]]('当前日期节点')
  })
  await expect(page.locator('.day-node-title')).toHaveText('当前日期节点')
  await page.evaluate(() => {
    const keys = Object.keys(window.__calendarPending)
    window.__calendarPending[keys[0]]('过期日期节点')
  })
  await expect(page.locator('.day-node-title')).toHaveText('当前日期节点')
})

test('通知筛选切换不会被旧列表响应覆盖', async ({ page }) => {
  await page.goto('/?mock=1')
  await page.evaluate(() => {
    window.__notificationPending = []
    window.go.main.App.ListNotifications = (unreadOnly) => new Promise((resolve) => {
      window.__notificationPending.push({ unreadOnly, resolve })
    })
  })
  await page.locator('.nav-item', { hasText: '通知' }).first().click()
  await expect.poll(() => page.evaluate(() => window.__notificationPending.length)).toBe(1)
  await page.getByRole('button', { name: /^未读/ }).click()
  await expect.poll(() => page.evaluate(() => window.__notificationPending.length)).toBe(2)
  await page.evaluate(() => {
    window.__notificationPending[1].resolve([{ id: 20, kind: 'todo', title: '当前未读通知', body: '', read_at: '', created_at: new Date().toISOString() }])
  })
  await expect(page.locator('.notif-title')).toHaveText('当前未读通知')
  await page.evaluate(() => {
    window.__notificationPending[0].resolve([{ id: 10, kind: 'feed', title: '过期全部通知', body: '', read_at: '', created_at: new Date().toISOString() }])
  })
  await expect(page.locator('.notif-title')).toHaveText('当前未读通知')
})

test('精选搜索不会被较早的按日加载覆盖', async ({ page }) => {
  await page.goto('/?mock=1')
  await page.locator('.nav-item', { hasText: '精选' }).first().click()
  await expect(page.locator('.feed-title')).toHaveText('示例精选条目')
  await page.evaluate(() => {
    window.__feedDayPending = {}
    window.go.main.App.FeedItems = (day) => new Promise((resolve) => {
      window.__feedDayPending[day] = (title) => resolve([{ id: 10, feed_id: 1, title, score: 0.6 }])
    })
    window.go.main.App.SearchFeedItems = async () => [{ id: 20, feed_id: 1, title: '当前精选搜索结果', score: 0.9 }]
  })
  await page.getByRole('button', { name: '‹', exact: true }).click()
  await expect.poll(() => page.evaluate(() => Object.keys(window.__feedDayPending).length)).toBe(1)
  const input = page.locator('input[placeholder="搜索精选标题或正文"]')
  await input.fill('混合检索')
  await input.press('Enter')
  await expect(page.locator('.feed-title')).toHaveText('当前精选搜索结果')
  await page.evaluate(() => {
    const key = Object.keys(window.__feedDayPending)[0]
    window.__feedDayPending[key]('过期按日条目')
  })
  await expect(page.locator('.feed-title')).toHaveText('当前精选搜索结果')
})

test('热键冲突可跳转设置并保存新的快捷键', async ({ page }) => {
  await page.goto('/?mock=1')
  await page.evaluate(() => {
    window.go.main.App.CaptureState = async () => ({
      running: false, engine: 'windows', hotkey: 'Ctrl+Alt+E',
      hotkey_error: '注册热键失败: Hot key is already registered',
    })
  })
  await page.locator('.nav-item', { hasText: '采集' }).first().click()
  await expect(page.locator('.notice.danger')).toContainText('Hot key is already registered')
  await page.getByRole('button', { name: '修改热键' }).click()
  const input = page.getByRole('textbox', { name: '全局截图热键' })
  await expect(input).toBeVisible()
  await input.fill('Ctrl+Shift+F12')
  await input.press('Enter')
  await expect(input).toHaveValue('Ctrl+Shift+F12')
  await expect(page.locator('.toast')).toContainText('设置已保存')
})

test('聊天读取在倒计时期间取消后不会再次启动', async ({ page }) => {
  await page.goto('/?mock=1')
  await page.evaluate(() => {
    window.__scanCalls = 0
    window.__cancelCalls = 0
    window.go.main.App.ChatScanPreview = async () => { window.__scanCalls++; return { candidates: [] } }
    window.go.main.App.CancelChatScan = async () => { window.__cancelCalls++; return true }
  })
  await page.locator('.nav-item', { hasText: '采集' }).first().click()
  await page.locator('.tabs .tab', { hasText: '聊天读取' }).click()
  await page.getByRole('button', { name: '预览当前聊天' }).click()
  await page.getByRole('button', { name: '取消', exact: true }).click()
  await expect(page.locator('.toast')).toContainText('已取消聊天读取')
  await page.waitForTimeout(3300)
  expect(await page.evaluate(() => window.__scanCalls)).toBe(0)
  expect(await page.evaluate(() => window.__cancelCalls)).toBe(1)
  await expect(page.getByRole('button', { name: '预览当前聊天' })).toBeEnabled()
})
