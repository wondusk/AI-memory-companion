// WebView 在隐私策略、磁盘异常或浏览器测试中可能禁用 Web Storage。
// 所有偏好读写都经过这里，存储不可用只影响持久化，不应阻止应用启动。
function storageArea(area) {
  try {
    return window[area]
  } catch {
    return null
  }
}

export function getStored(key, fallback = null, area = 'localStorage') {
  try {
    const storage = storageArea(area)
    if (!storage) return fallback
    const value = storage.getItem(key)
    return value === null || value === undefined ? fallback : value
  } catch {
    return fallback
  }
}

export function setStored(key, value, area = 'localStorage') {
  try {
    const storage = storageArea(area)
    if (!storage) return false
    storage.setItem(key, String(value))
    return true
  } catch {
    return false
  }
}
