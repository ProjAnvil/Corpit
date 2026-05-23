import { createApp } from 'vue'
import { createPinia } from 'pinia'

import App from './App.vue'
import router from './router'
import './style.css'
import 'markstream-vue/index.css'
import { enableMermaid } from 'markstream-vue'

enableMermaid()

const app = createApp(App)

app.config.errorHandler = (err, instance, info) => {
  console.error('[Vue Error]', info, err)
}

app.use(createPinia())
app.use(router)

app.mount('#app')
