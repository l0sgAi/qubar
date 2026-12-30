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
export function openSearch(router, target, mode = 'normal') {
  const path = router.resolve(target).fullPath
  if (!auth.isAuthenticated()) {
    requireLogin(mode === 'smart' ? 'smartSearch' : 'search', path)
    return
  }
  if (mode !== 'tab') submission = { path, token: auth.getToken(), mode }
  // Vue Router 会忽略到同一路径的导航。主动再搜时也要清除旧游标。
  if (router.currentRoute.value.fullPath === path) searchRevision.value++
  else router.push(target)
}

// 选择动作只在同标签页交接一次。分享地址、刷新、历史导航都不能凭路由触发模型。
export const SMART_LOGIN_KEY = 'qubar_smart_search_login'
let submission

export function rememberSearchLogin(path, smart) {
  sessionStorage.removeItem(SMART_LOGIN_KEY)
  if (smart) sessionStorage.setItem(SMART_LOGIN_KEY, JSON.stringify({ path, until: Date.now() + 10 * 60_000 }))
}

// 仅邮箱登录、注册和 OAuth 的成功回调可恢复主动选择。离开登录流程就丢弃未消费记录。
export function completeSearchLogin(path, loginToken) {
  const raw = sessionStorage.getItem(SMART_LOGIN_KEY)
  sessionStorage.removeItem(SMART_LOGIN_KEY)
  // OAuth 成功页有短暂的欢迎动画，期间另一标签页可能已经切换账号。
  submission = undefined
  if (!loginToken || loginToken !== auth.getToken() || !auth.isAuthenticated()) return '/home'
  if (!raw) return path
  try {
    const pending = JSON.parse(raw)
    if (pending.path === path && pending.until > Date.now()) {
      submission = { path, token: loginToken, mode: 'smart' }
    }
  } catch {
    // 过期或无效的交接信息不影响普通搜索。
  }
  return path
}

export function takeSearchMode(path) {
  const action = submission
  submission = undefined
  if (action?.path === path && action.token === auth.getToken()) return action.mode
}
