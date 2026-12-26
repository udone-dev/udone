import { lazy } from 'solid-js'
import { createRouter } from '@solidjs/router'

export const Router = createRouter({
  routes: [
    { path: '/', component: lazy(() => import('./pages/Home.tsx')) },
    { path: '/about', component: lazy(() => import('./pages/About.tsx')) },
  ],
})

export const { paths } = Router
