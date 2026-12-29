// 能力与实际生效值只读。表单和请求均只取保存值中的七个白名单字段。
export const TOOL_KEYS = ['site_search', 'get_post', 'web_search']
export const LIMIT_KEYS = ['max_results', 'max_calls', 'web_daily_quota']

export const normalizeReplyTools = (saved, limits) => ({
  site_search: saved?.site_search ?? true,
  get_post: saved?.get_post === true,
  web_search: saved?.web_search ?? true,
  scope: saved?.scope || 'current_circle',
  max_results: saved?.max_results ?? 0,
  max_calls: saved?.max_calls ?? 0,
  web_daily_quota: saved?.web_daily_quota ?? Math.min(3, limits?.web_daily_quota ?? 3)
})

// 只发有改动的字段。未配置的日限额可能因平台限制显示为 0，不能把它存成永久禁用。
export function replyToolsChanges(draft, saved, limits) {
  const initial = normalizeReplyTools(saved, limits)
  return Object.fromEntries(Object.keys(initial)
    .filter(key => draft[key] !== initial[key])
    .map(key => [key, draft[key]]))
}

// 旧服务或不完整的能力响应不能用于授权或推断上限。
export const validCapabilities = data =>
  typeof data?.can_edit === 'boolean' && typeof data.enabled === 'boolean' &&
  TOOL_KEYS.every(key => ['available', 'disabled', 'not_configured', 'no_quota'].includes(data.tools?.[key])) &&
  LIMIT_KEYS.every(key => Number.isSafeInteger(data[key]) && data[key] >= 0)

export function replyToolsError(changes, limits, circle) {
  if ('scope' in changes && changes.scope !== 'current_circle' && (circle || changes.scope !== 'all_public')) {
    return { field: 'scope', key: 'invalidScope' }
  }
  for (const field of LIMIT_KEYS) {
    if (!(field in changes)) continue
    const max = limits[field]
    if (!Number.isSafeInteger(changes[field]) || changes[field] < 0 || changes[field] > max) {
      return { field, key: 'invalidLimit', min: 0, max }
    }
  }
  return null
}
