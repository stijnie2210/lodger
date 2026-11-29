import { createApp } from 'vue'
import App from './App.vue'
import { router } from './router'
import './styles.css'
import { takeTokenFromLink } from './token'

takeTokenFromLink()
window.addEventListener('hashchange', () => {
  if (takeTokenFromLink()) location.reload()
})

createApp(App).use(router).mount('#app')
