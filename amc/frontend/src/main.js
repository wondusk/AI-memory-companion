import {createApp} from 'vue'
import App from './App.vue'
import './style.css'
import './lumen.css'
import { installMock } from './mock'

// 桌面应用不需要网页缩放：禁掉触摸板双指缩放 / Ctrl+滚轮缩放，
// 避免误触把整个界面放大缩小。WebView2(Chromium) 会把 pinch 合成为 ctrl+wheel，
// 因此同时对 wheel(ctrl)、gesture 事件与缩放快捷键做拦截。
function disableZoomGestures() {
  const prevent = (e) => { if (e.cancelable) e.preventDefault() }
  window.addEventListener('wheel', (e) => {
    if (e.ctrlKey || e.metaKey) prevent(e)
  }, { passive: false })
  window.addEventListener('gesturestart', prevent, { passive: false })
  window.addEventListener('gesturechange', prevent, { passive: false })
  window.addEventListener('gestureend', prevent, { passive: false })
  window.addEventListener('keydown', (e) => {
    if ((e.ctrlKey || e.metaKey) && ['+', '-', '=', '0'].includes(e.key)) prevent(e)
  }, { passive: false })
  // 触摸板 pinch 也会走 touch-action；允许平移、禁止缩放。
  document.documentElement.style.touchAction = 'pan-x pan-y'
}
if (typeof window !== 'undefined') disableZoomGestures()

if (typeof window !== 'undefined') {
  const params = new URLSearchParams(window.location.search)
  if (params.has('mock')) {
    // mockDelay 仅用于验证桌面后端较晚注入时的启动等待逻辑。
    const delay = Number(params.get('mockDelay') || 0)
    if (Number.isFinite(delay) && delay > 0) {
      setTimeout(installMock, Math.min(delay, 5000))
    } else {
      installMock()
    }
  }
}

const app = createApp(App)
app.config.errorHandler = (err, _instance, info) => {
  const message = err && err.message ? err.message : String(err)
  document.title = 'ERR: ' + message + ' @ ' + info
  console.error(err)
}
app.mount('#app')