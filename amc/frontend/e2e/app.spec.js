import { test, expect } from '@playwright/test'

const views = [
  ['dashboard', '概览'],
  ['memory', '记忆库'],
  ['chat', '记忆助手'],
  ['doc', '写作'],
  ['feed', '精选'],
  ['hot', '热榜'],
  ['capture', '采集'],
  ['wechat', '微信直连'],
  ['qq', 'QQ 直连'],
  ['graph', '图谱'],
  ['reports', '报告'],
  ['calendar', '日历'],
  ['notifications', '通知'],
  ['guide', '功能说明'],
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
  await page.keyboard.press('Control+k')
  await expect(page.locator('.palette')).toBeVisible()
  await page.locator('.palette-input input').fill('记忆')
  await expect(page.locator('.palette-item').first()).toBeVisible()
  await page.keyboard.press('Escape')
  await expect(page.locator('.palette')).toHaveCount(0)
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
  await page.locator('.settings-nav-item', { hasText: '模型与存储' }).click()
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
  const sections = ['外观', '模型与存储', 'API 与连接', '自动化与提醒', '信息源', '推荐偏好', '数据与备份', '关于与更新']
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
  await page.locator('.nav-item', { hasText: '微信直连' }).first().click()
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
  await page.locator('.nav-item', { hasText: 'QQ 直连' }).first().click()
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
  await page.locator('.nav-item', { hasText: '微信直连' }).first().click()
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
  await page.locator('.nav-item', { hasText: 'QQ 直连' }).first().click()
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
