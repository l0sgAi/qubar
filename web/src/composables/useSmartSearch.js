import { computed, shallowRef } from 'vue'
import { rewriteSearch } from '@/api/search'
import { auth, randomUUID } from '@/utils/auth'

// 同一查询只有一个改写 Promise。切换页签不会重新发起改写，普通查询也不等待旧请求。
export function useSmartSearch() {
  const plan = shallowRef(null)
  const result = shallowRef(null)
  const active = computed(() => !!plan.value && result.value?.mode !== 'normal')
  const fallback = computed(() => result.value?.mode === 'normal')
  const terms = computed(() => {
    const { core_terms = [], phrases = [], expanded_terms = [] } = result.value || {}
    const original = plan.value?.keyword.toLowerCase()
    const terms = new Set([...core_terms, ...phrases, ...expanded_terms])
    return [...terms].filter(term => term.toLowerCase() !== original)
  })

  function clear() {
    plan.value = null
    result.value = null
  }

  function sync(mode, keyword, circle) {
    const token = auth.getToken()
    const current = plan.value
    if (mode || current?.keyword !== keyword || current?.circle !== circle || current?.token !== token) clear()
    if (mode !== 'smart' || !keyword || !auth.isAuthenticated()) return
    const input = { keyword, request_id: randomUUID() }
    if (circle) input.circle_id = circle
    const state = { token, keyword, circle }
    plan.value = state
    state.promise = rewriteSearch(input, token).then(({ data }) => {
      if (data?.mode === 'smart' && data.rewrite_id) return data
      return { mode: 'normal' }
    }).catch(err => {
      // 鉴权与范围错误由结果页处理，不能触发普通搜索。仅对改写故障降级。
      const status = err.status || err.code
      if ([400, 401, 403].includes(status) || err.code === 'ERR_CANCELED') return { error: err }
      return { mode: 'normal' }
    })
  }

  async function resolve() {
    const current = plan.value
    if (!current) return
    const data = await current.promise
    if (current !== plan.value || auth.getToken() !== current.token || !auth.isAuthenticated()) return
    if (data.error) throw data.error
    result.value = data
    return data.rewrite_id
  }
  return { active, fallback, terms, sync, clear, resolve }
}
