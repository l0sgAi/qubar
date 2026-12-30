import { useRoute, useRouter } from 'vue-router'
import { auth } from '@/utils/auth'
import { requireLogin } from '@/utils/guest-action'

// 仅他人主页复用公开浏览端点。回跳时只在请求的页签恢复筛选，其余页签仍按无词浏览。
export function useProfileSearch(props, tab) {
  const router = useRouter()
  const route = useRoute()
  const query = route?.query
  const initial = props.userId && query?.tab === tab && typeof query.q === 'string' ? query.q.trim() : ''

  function allowed(q, role) {
    if (!props.userId || !q || auth.isAuthenticated()) return true
    const target = router.resolve({
      path: '/user/' + encodeURIComponent(props.userId),
      query: { tab, q, role: role || undefined }
    })
    requireLogin('search', target.fullPath)
    return false
  }
  return { initial, allowed, route }
}
