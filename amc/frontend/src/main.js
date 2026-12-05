import {createApp} from 'vue'
import App from './App.vue'
import './style.css'
import './lumen.css'
import { installMock } from './mock'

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