import { ref } from 'vue'
import { isNavigationFailure, NavigationFailureType } from 'vue-router'
import { auth } from './auth'
import { requireLogin } from './guest-action'

export const searchRevision = ref(0)
const navigating = new WeakMap()
const submissions = new WeakMap()

export function searchTarget(q, tab, circleId) {
  const query = { q: q.trim(), tab }
  if (circleId) query.circle_id = circleId
  return { path: '/search', query }
}

// 登录前保持页面和草稿，只有确认登录才把预期目标交给登录页。
export async function openSearch(router, target, mode = 'normal') {
  const path = router.resolve(target).fullPath
  if (!auth.isAuthenticated()) {
    requireLogin(mode === 'smart' ? 'smartSearch' : 'search', path)
    return
  }
  const token = auth.getToken()
  const action = { path }
  navigating.set(router, action)
  // 异步加载结果页期间可能换号。必须在地址生效前拦住旧词，否则新账号会发起普通检索。
  const stop = router.beforeResolve(to => {
    if (navigating.get(router) !== action || to.fullPath !== path) return
    if (token !== auth.getToken() || !auth.isAuthenticated()) return '/home'
  })
  try {
    action.navigation = router.push(target)
    const failure = await action.navigation
    if (navigating.get(router) !== action || token !== auth.getToken()) return
    const route = router.currentRoute.value
    // 同一查询的空格可能写成 %20 或 +，由路由器判断重复，再通知当前页重新搜索。
    const duplicate = isNavigationFailure(failure, NavigationFailureType.duplicated)
    if (duplicate) {
      if (failure.from !== route || failure.to.redirectedFrom) return
    } else if (failure || route.redirectedFrom || route.fullPath !== path) return
    if (mode !== 'tab') submissions.set(route, { token, mode })
    if (duplicate) searchRevision.value++
  } finally {
    stop()
    if (navigating.get(router) === action) navigating.delete(router)
  }
}

// 选择动作只在同标签页交接一次。分享地址、刷新、历史导航都不能凭路由触发模型。
export const SMART_LOGIN_KEY = 'qubar_smart_search_login'

export function rememberSearchLogin(path, smart) {
  sessionStorage.removeItem(SMART_LOGIN_KEY)
  if (smart) sessionStorage.setItem(SMART_LOGIN_KEY, JSON.stringify({ path, until: Date.now() + 10 * 60_000 }))
}

// 仅邮箱登录、注册和 OAuth 的成功回调可恢复主动选择。离开登录流程就丢弃未消费记录。
export function completeSearchLogin(router, path, loginToken) {
  const raw = sessionStorage.getItem(SMART_LOGIN_KEY)
  sessionStorage.removeItem(SMART_LOGIN_KEY)
  // OAuth 成功页有短暂的欢迎动画，期间另一标签页可能已经切换账号。
  if (!loginToken || loginToken !== auth.getToken() || !auth.isAuthenticated()
    || typeof path !== 'string' || !path.startsWith('/') || path === '/') return router.push('/home')
  if (router.resolve(path).name !== 'search') return router.push(path)
  try {
    const pending = JSON.parse(raw)
    if (pending?.path === path && pending.until > Date.now()) {
      return openSearch(router, path, 'smart')
    }
  } catch {
    // 过期或无效的交接信息不影响普通搜索。
  }
  return openSearch(router, path)
}

export async function takeSearchMode(router) {
  const route = router.currentRoute.value
  // 路由变更可能先于 push 完成。仅交接给本次实际到达的路由对象，同地址重访无法复用。
  const pending = navigating.get(router)
  if (pending?.path === route.fullPath) await pending.navigation
  const action = submissions.get(route)
  submissions.delete(route)
  if (action && action.token === auth.getToken()) return action.mode
}
