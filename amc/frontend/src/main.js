import {createApp} from 'vue'
import App from './App.vue'
import './style.css'
import './lumen.css'

const app = createApp(App)
app.config.errorHandler = (err, _instance, info) => {
  const message = err && err.message ? err.message : String(err)
  document.title = 'ERR: ' + message + ' @ ' + info
  console.error(err)
}
app.mount('#app')