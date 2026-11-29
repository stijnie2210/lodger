import { createRouter, createWebHistory } from 'vue-router'
import MachinesView from './views/MachinesView.vue'
import NewMachineView from './views/NewMachineView.vue'
import MachineView from './views/MachineView.vue'
import { takeTokenFromLink } from './token'

takeTokenFromLink()

export const router = createRouter({
  history: createWebHistory(),
  routes: [
    { path: '/', name: 'machines', component: MachinesView, meta: { title: 'Machines' } },
    { path: '/new', name: 'new', component: NewMachineView, meta: { title: 'New machine' } },
    { path: '/machines/:id', name: 'machine', component: MachineView, props: true, meta: { title: 'Machine' } },
    { path: '/:rest(.*)', redirect: '/' },
  ],
  scrollBehavior: () => ({ top: 0 }),
})

router.afterEach((to) => {
  document.title = `${String(to.meta.title ?? 'Lodger')} | Lodger`
})
