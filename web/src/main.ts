import { createApp } from 'vue'
import { createPinia } from 'pinia'

import App from './App.vue'
import router from './router'
import i18n from './i18n'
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
app.use(i18n)

app.mount('#app')
