import { ref } from 'vue'
import { auth } from './auth'
import { requireLogin } from './guest-action'

export const searchRevision = ref(0)

export function searchTarget(q, tab, circleId) {
  const query = { q: q.trim(), tab }
  if (circleId) query.circle_id = circleId
  return { path: '/search', query }
}

// 登录前保持页面和草稿，只有确认登录才把预期目标交给登录页。
export function openSearch(router, target) {
  const path = router.resolve(target).fullPath
  if (!auth.isAuthenticated()) {
    requireLogin('search', path)
    return
  }
  // Vue Router 会忽略到同一路径的导航。主动再搜时也要清除旧游标。
  if (router.currentRoute.value.fullPath === path) searchRevision.value++
  else router.push(target)
}
