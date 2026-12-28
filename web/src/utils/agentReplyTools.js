// 能力与实际生效值只读。表单和请求均只取保存值中的七个白名单字段。
export const TOOL_KEYS = ['site_search', 'get_post', 'web_search']
export const LIMIT_KEYS = ['max_results', 'max_calls', 'web_daily_quota']

export const normalizeReplyTools = saved => ({
  site_search: saved?.site_search === true,
  get_post: saved?.get_post === true,
  web_search: saved?.web_search === true,
  scope: saved?.scope || 'current_circle',
  max_results: saved?.max_results ?? 0,
  max_calls: saved?.max_calls ?? 0,
  web_daily_quota: saved?.web_daily_quota ?? 0
})

// 旧服务或不完整的能力响应不能用于授权或推断上限。
export const validCapabilities = data =>
  typeof data?.can_edit === 'boolean' && typeof data.enabled === 'boolean' &&
  TOOL_KEYS.every(key => ['available', 'disabled', 'not_configured'].includes(data.tools?.[key])) &&
  LIMIT_KEYS.every(key => Number.isSafeInteger(data[key]) && data[key] >= 0)

export function replyToolsError(draft, limits, circle) {
  if (draft.scope !== 'current_circle' && (circle || draft.scope !== 'all_public')) {
    return { field: 'scope', key: 'invalidScope' }
  }
  for (const field of LIMIT_KEYS) {
    const min = field === 'web_daily_quota' && draft.web_search ? 1 : 0
    const max = limits[field]
    if (min > max) return { field, key: 'noQuota' }
    if (!Number.isSafeInteger(draft[field]) || draft[field] < min || draft[field] > max) {
      return { field, key: 'invalidLimit', min, max }
    }
  }
  return null
}
