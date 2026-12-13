// 前端模块可见性开关（与本机后端抓取开关解耦）。
// 默认全部开启，保持既有体验；用户可在「设置 → 信息源」关闭边缘模块。
import { getStored, setStored } from './storage'

const KEY = 'amc-modules'
const DEFAULTS = { feed: true, hot: true, chatdirect: true }

export const MODULE_DEFS = [
  { key: 'feed', label: '精选', desc: '订阅源与每日精选' },
  { key: 'hot', label: '热榜', desc: '各平台实时热榜' },
  { key: 'chatdirect', label: '聊天导入', desc: '微信 / QQ 直连读取' },
]

export function loadModules() {
  try {
    const raw = getStored(KEY)
    if (!raw) return { ...DEFAULTS }
    const parsed = JSON.parse(raw)
    return { ...DEFAULTS, ...(parsed && typeof parsed === 'object' ? parsed : {}) }
  } catch {
    return { ...DEFAULTS }
  }
}

export function saveModules(mods) {
  try {
    setStored(KEY, JSON.stringify(mods))
  } catch {
    /* 存储不可用只影响持久化，不影响本次会话 */
  }
}