import { beforeEach, afterEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { RouterView } from 'vue-router'
import { completeSearchLogin, rememberSearchLogin, SMART_LOGIN_KEY } from '@/utils/search'
import { auth } from '@/utils/auth'
import { closeLoginPrompt, useLoginPrompt } from '@/utils/guest-action'
import SearchResults from '@/views/feed/SearchResults.vue'
import SearchBox from '@/components/search/SearchBox.vue'
import { createTestRouter, createTestI18n } from '../helpers/plugins'

const api = vi.hoisted(() => ({ all: vi.fn(), post: vi.fn(), circle: vi.fn(), user: vi.fn() }))
const ai = vi.hoisted(() => ({ status: vi.fn(), rewrite: vi.fn() }))
vi.mock('@/api/search', () => ({ searchUnified: api.all, smartStatus: ai.status, rewriteSearch: ai.rewrite }))
vi.mock('@/api/post', () => ({ searchPosts: api.post }))
vi.mock('@/api/circle', () => ({ searchCircles: api.circle }))
vi.mock('@/api/user', () => ({ searchUsers: api.user }))
vi.mock('@/components/layout/AppShell.vue', () => ({ default: { render: () => null } }))
vi.mock('@/composables/useAppShell', async () => {
  const { ref } = await import('vue')
  return { useAppShell: () => ({ offset: ref(0), mobileShell: ref(true) }) }
})
let router, wrapper

beforeEach(() => {
  router = createTestRouter([
    { path: '/', name: 'login' }, { path: '/search', name: 'search', component: SearchResults },
    { path: '/:kind/:id' }, { path: '/discover', component: SearchBox }, { path: '/home' }
  ])
  vi.resetAllMocks()
  ai.status.mockResolvedValue({ data: { available: true } })
  ai.rewrite.mockResolvedValue({ data: { mode: 'smart', rewrite_id: 'plan', expanded_terms: ['Sony', '无反'] } })
  for (const fn of Object.values(api)) fn.mockResolvedValue({ data: {} })
})
afterEach(() => {
  wrapper?.unmount()
  closeLoginPrompt()
})

async function render(url, component = SearchResults) {
  await router.push(url)
  wrapper = mount(component, {
    attachTo: document.body,
    global: { plugins: [router, createTestI18n()], stubs: { CircleList: true, PostList: true, UserList: true } }
  })
  await flushPromises()
}

it('访客选择分类，取消后仍在原页面。按登录目标回跳只请求一次', async () => {
  await render('/discover', SearchBox)
  await wrapper.get('input').setValue('C++')
  const { showPrompt, returnPath } = useLoginPrompt()
  expect(showPrompt.value).toBe(false)
  await wrapper.get('a[href*="tab=user"]').trigger('click')
  expect(showPrompt.value).toBe(true)
  const path = returnPath.value
  expect(router.resolve(path).query).toEqual({ q: 'C++', tab: 'user' })
  closeLoginPrompt()
  expect(router.currentRoute.value.path).toBe('/discover')
  expect(wrapper.get('input').element.value).toBe('C++')
  expect(api.user).not.toHaveBeenCalled()
  wrapper.unmount()
  auth.setToken('session')
  await render(path)
  expect(api.user).toHaveBeenCalledTimes(1)
  expect(api.user).toHaveBeenCalledWith(expect.objectContaining({ keyword: 'C++' }))
})

it('匿名直达与移动端提交保留原圈且不发起搜索', async () => {
  await render('/search?q=Go+1.26&circle_id=scope')
  const { showPrompt, returnPath } = useLoginPrompt()
  expect(showPrompt.value).toBe(true)
  closeLoginPrompt()
  await wrapper.get('input').setValue('小米 15 12800 毫安')
  await wrapper.get('form').trigger('submit')
  expect(router.resolve(returnPath.value).query).toMatchObject({ q: '小米 15 12800 毫安', circle_id: 'scope' })
  for (const fn of Object.values(api)) expect(fn).not.toHaveBeenCalled()
})

it('圈内搜索失权后保留范围，只有显式清除后才执行全站搜索', async () => {
  auth.setToken('session')
  api.post.mockRejectedValueOnce({ status: 403 })
  await render('/search?q=Go+1.26&circle_id=scope&tab=post')
  expect(wrapper.text()).toContain('已保留搜索范围')
  expect(api.post).toHaveBeenCalledWith(expect.objectContaining({ circle_id: 'scope' }))
  expect(router.currentRoute.value.query.circle_id).toBe('scope')
  expect(api.circle).not.toHaveBeenCalled()
})

it('换词和退出都丢弃迟到的分类结果', async () => {
  auth.setToken('session')
  let resolve
  api.user.mockReturnValueOnce(new Promise(r => { resolve = r }))
  await render('/search?q=Alice&tab=user')
  await router.push('/search?q=Bob&tab=user')
  await flushPromises()
  resolve({ data: { data: [{ id: 'old' }], search_after: 'old' } })
  await flushPromises()
  expect(wrapper.text()).toContain('没有找到相关结果')
  expect(wrapper.find('user-list-stub').exists()).toBe(false)
  auth.clearToken()
  await flushPromises()
  expect(useLoginPrompt().showPrompt.value).toBe(true)
  expect(wrapper.text()).not.toContain('没有找到相关结果')
})

const results = [
  { type: 'circle', id: 'same', title: '风光摄影' },
  { type: 'user', id: 'same', title: '风光摄影' },
  { type: 'post', id: 'p1', title: '山顶摄影' }
]
const unified = (items, more = {}) => ({ data: { items, ...more } })

it.each(['风光摄影', 'C++', 'Go 1.26', 'RTX 5090', '小米 15 12800 毫安', 'API Key 配置教程', '如何找回邮箱'])(
  '移动端直接提交 %s 只请求一次普通综合，保留技术符号', async q => {
    auth.setToken('session')
    await render('/search')
    await wrapper.get('input').setValue(q)
    expect(api.all).not.toHaveBeenCalled()
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(api.all).toHaveBeenCalledTimes(1)
    expect(ai.rewrite).not.toHaveBeenCalled()
    expect(api.all.mock.calls[0][0]).toEqual({ keyword: q, size: 20 })
    expect(router.currentRoute.value.query).toEqual({ q, tab: 'all' })
    expect(api.post).not.toHaveBeenCalled()
  }
)

it('综合卡片按响应顺序直达，同 ID 跨类型不丢，续页透传唯一游标', async () => {
  auth.setToken('session')
  api.all.mockResolvedValueOnce(unified(results, { cursor: 'opaque', has_more: true }))
    .mockResolvedValueOnce(unified([{ type: 'post', id: 'p2', title: '另一张' }]))
  await render('/search?q=风光摄影')
  expect(wrapper.findAll('.result').map(a => a.attributes('href'))).toEqual(['/circle/same', '/user/same', '/post/p1'])
  await wrapper.get('.status button').trigger('click')
  await flushPromises()
  expect(api.all.mock.calls[1][0].cursor).toBe('opaque')
  expect(wrapper.findAll('.result')).toHaveLength(4)
  expect(wrapper.find('.status button').exists()).toBe(false)
  auth.setToken('other')
  await flushPromises()
  expect(wrapper.find('.result').exists()).toBe(false)
})

it('部分失败有卡片及提示，重试只保留新排序，服务失败与无结果分开', async () => {
  auth.setToken('session')
  api.all.mockResolvedValueOnce(unified(results, { failed_types: ['user'] }))
    .mockRejectedValueOnce({ status: 503 }).mockResolvedValueOnce(unified([]))
  await render('/search?q=风光摄影')
  expect(wrapper.get('[role=alert]').text()).toContain('部分结果')
  expect(wrapper.find('.result').exists()).toBe(true)
  await wrapper.get('[role=alert] button').trigger('click')
  await flushPromises()
  expect(wrapper.find('.result').exists()).toBe(false)
  expect(wrapper.get('[role=alert]').text()).toContain('搜索失败')
  await wrapper.get('[role=alert] button').trigger('click')
  await flushPromises()
  expect(wrapper.text()).toContain('没有找到相关结果')
})

it('过期重搜后从头开始，翻页时登录失效立即隐藏旧卡片', async () => {
  auth.setToken('session')
  const first = unified(results, { has_more: true, cursor: 'opaque' })
  api.all.mockResolvedValueOnce(first).mockRejectedValueOnce({ status: 400 })
    .mockResolvedValueOnce(first).mockRejectedValueOnce({ status: 401 })
  await render('/search?q=Go+1.26')
  await wrapper.get('.status button').trigger('click')
  await flushPromises()
  expect(wrapper.get('[role=alert]').text()).toContain('已过期')
  await wrapper.get('[role=alert] button').trigger('click')
  await flushPromises()
  expect(api.all.mock.calls[2][0]).not.toHaveProperty('cursor')
  await wrapper.get('.status button').trigger('click')
  await flushPromises()
  expect(wrapper.find('.result').exists()).toBe(false)
  expect(useLoginPrompt().showPrompt.value).toBe(true)
  expect(router.currentRoute.value.path).toBe('/search')
})

async function chooseSmart(q = '适合新手的索尼微单') {
  await wrapper.get('input').setValue(q)
  await flushPromises()
  expect(wrapper.get('.search-suggestions').element.firstElementChild.textContent).toContain('智能搜索')
  await wrapper.get('.smart-option').trigger('click')
  await flushPromises()
}

it.each(['Go%201.26', 'Go+1.26'])('分享链接 %s 同词主动选择才改写一次，普通回车和重访不续用', async encoded => {
  auth.setToken('session')
  const path = '/search?q=' + encoded + '&tab=all'
  await render(path)
  expect(ai.rewrite).not.toHaveBeenCalled()
  await chooseSmart('Go 1.26')
  expect(ai.rewrite).toHaveBeenCalledTimes(1)
  expect(api.all).toHaveBeenCalledTimes(2)
  expect(api.all.mock.calls[1][0]).toMatchObject({ keyword: 'Go 1.26', mode: 'smart', rewrite_id: 'plan' })
  await wrapper.get('form').trigger('submit')
  await flushPromises()
  expect(api.all.mock.calls[2][0]).toEqual({ keyword: 'Go 1.26', size: 20 })
  expect(wrapper.find('.smart-status').exists()).toBe(false)
  await router.push('/discover')
  await router.push('/search?q=Go+1.26&tab=all')
  await flushPromises()
  expect(ai.rewrite).toHaveBeenCalledTimes(1)
  expect(api.all.mock.calls[3][0]).toEqual({ keyword: 'Go 1.26', size: 20 })
})

it('智能导航取消后直接打开同一目标不会补发改写', async () => {
  auth.setToken('session')
  await render('/search')
  const stop = router.beforeEach(() => false)
  await chooseSmart('C++')
  stop()
  expect(ai.rewrite).not.toHaveBeenCalled()
  await router.push('/search?q=C%2B%2B&tab=all')
  await flushPromises()
  expect(ai.rewrite).not.toHaveBeenCalled()
  expect(api.all.mock.calls[0][0]).toEqual({ keyword: 'C++', size: 20 })
})

it('从桌面搜索框进入结果页只改写一次，离开后直接打开同一地址只做普通搜索', async () => {
  auth.setToken('session')
  await render('/discover', RouterView)
  await chooseSmart('C++')
  const path = router.currentRoute.value.fullPath
  expect(wrapper.get('.smart-status').text()).toContain('智能搜索')
  expect(api.all.mock.calls[0][0]).toMatchObject({ keyword: 'C++', rewrite_id: 'plan' })
  await router.push('/discover')
  await router.push(path)
  await flushPromises()
  expect(ai.rewrite).toHaveBeenCalledTimes(1)
  expect(api.all).toHaveBeenCalledTimes(2)
  expect(api.all.mock.calls[1][0]).toEqual({ keyword: 'C++', size: 20 })
  expect(wrapper.find('.smart-status').exists()).toBe(false)
})

it('智能导航未完成又用同词普通搜索时，只执行最后的选择', async () => {
  auth.setToken('session')
  await render('/search')
  let resume
  const stop = router.beforeEach(() => new Promise(resolve => { resume = resolve }))
  await chooseSmart('Go 1.26')
  stop()
  await wrapper.get('.search-icon').trigger('click')
  await flushPromises()
  resume(true)
  await flushPromises()
  expect(ai.rewrite).not.toHaveBeenCalled()
  expect(api.all).toHaveBeenCalledTimes(1)
  expect(api.all.mock.calls[0][0]).toEqual({ keyword: 'Go 1.26', size: 20 })
})

it('共同匹配的核心词可包含原型号，展开补词时只展示新词且去重', async () => {
  auth.setToken('session')
  ai.rewrite.mockResolvedValueOnce({ data: {
    mode: 'smart', rewrite_id: 'plan', core_terms: ['rtx 5090', '显卡'], phrases: ['显卡'], expanded_terms: ['GPU']
  } })
  await render('/search')
  await chooseSmart('RTX 5090')
  expect(wrapper.get('h1').text()).toContain('RTX 5090')
  const terms = wrapper.get('details').text()
  expect(terms).not.toMatch(/RTX 5090/i)
  expect(terms.match(/显卡/g)).toHaveLength(1)
  expect(terms).toContain('GPU')
})

it.each(['改写', '翻页'])('私圈%s被拒后清空旧结果和计划，重试只在原圈用普通搜索重新核权', async stage => {
  auth.setToken('session')
  const post = { type: 'post', id: 'p1', title: '本圈帖子' }
  if (stage === '改写') ai.rewrite.mockRejectedValueOnce({ status: 403 })
  else api.all.mockResolvedValueOnce(unified([post], { has_more: true, cursor: 'next' })).mockRejectedValueOnce({ status: 403 })
  await render('/search?circle_id=scope')
  await chooseSmart('C++')
  if (stage === '翻页') {
    expect(wrapper.text()).toContain('本圈帖子')
    await wrapper.get('.status button').trigger('click')
    await flushPromises()
  }
  expect(api.all).toHaveBeenCalledTimes(stage === '改写' ? 0 : 2)
  expect(wrapper.find('.result').exists()).toBe(false)
  expect(wrapper.find('.smart-status').exists()).toBe(false)
  expect(wrapper.get('[role=alert]').text()).toContain('普通搜索')
  expect(router.currentRoute.value.query.circle_id).toBe('scope')
  api.all.mockResolvedValueOnce(unified([post]))
  await wrapper.get('[role=alert] button').trigger('click')
  await flushPromises()
  expect(ai.rewrite).toHaveBeenCalledTimes(1)
  expect(api.all.mock.calls.at(-1)[0]).toEqual({ keyword: 'C++', circle_id: 'scope', size: 20 })
  expect(wrapper.get('.result').text()).toContain('本圈帖子')
  expect(wrapper.find('[role=alert]').exists()).toBe(false)
})

it.each(['首屏', '翻页'])('智能搜索%s暂时不可用时，重试沿用计划且不再改写', async stage => {
  auth.setToken('session')
  ai.rewrite.mockResolvedValueOnce({ data: { mode: 'smart', rewrite_id: 'plan', expanded_terms: ['Golang 1.26'] } })
  const next = stage === '翻页'
  const first = { type: 'post', id: 'p1', title: 'Go 1.26 新特性' }
  const second = { type: 'post', id: 'p2', title: 'Go 1.26 迁移指南' }
  if (next) api.all.mockResolvedValueOnce(unified([first], { has_more: true, cursor: 'next' }))
  api.all.mockRejectedValueOnce({ status: 503 }).mockResolvedValueOnce(unified([next ? second : first]))
  await render('/search')
  await chooseSmart('Go 1.26')
  if (next) {
    await wrapper.get('.status button').trigger('click')
    await flushPromises()
    expect(wrapper.get('.result').text()).toContain(first.title)
  }
  expect(wrapper.get('[role=alert]').text()).toContain('搜索失败')
  expect(wrapper.get('details').text()).toContain('Golang 1.26')
  const failedRequest = api.all.mock.calls.at(-1)[0]
  expect(failedRequest).toMatchObject({ keyword: 'Go 1.26', mode: 'smart', rewrite_id: 'plan' })
  expect(failedRequest.cursor).toBe(next ? 'next' : undefined)
  await wrapper.get('[role=alert] button').trigger('click')
  await flushPromises()
  expect(ai.rewrite).toHaveBeenCalledTimes(1)
  expect(api.all).toHaveBeenCalledTimes(next ? 3 : 2)
  expect(api.all.mock.calls.at(-1)[0]).toEqual(failedRequest)
  const links = wrapper.findAll('.result').map(a => a.attributes('href'))
  expect(links).toEqual(next ? ['/post/p1', '/post/p2'] : ['/post/p1'])
  expect(wrapper.find('[role=alert]').exists()).toBe(false)
})

it('访客点智能可取消，显式登录后只执行一次原范围改写，刷新和分享均为普通', async () => {
  await render('/search?circle_id=scope')
  await chooseSmart('C++')
  const { promptAction, returnPath } = useLoginPrompt()
  expect(promptAction.value).toBe('smartSearch')
  closeLoginPrompt()
  expect(wrapper.get('input').element.value).toBe('C++')
  expect(sessionStorage.getItem(SMART_LOGIN_KEY)).toBeNull()
  await chooseSmart('C++ 内存模型怎么理解')
  const path = returnPath.value
  expect(ai.rewrite).not.toHaveBeenCalled()
  expect(api.all).not.toHaveBeenCalled()
  rememberSearchLogin(path, true)
  closeLoginPrompt()
  wrapper.unmount()
  await render('/', RouterView)
  auth.setToken('session')
  await completeSearchLogin(router, path, 'session')
  await flushPromises()
  expect(sessionStorage.getItem(SMART_LOGIN_KEY)).toBeNull()
  expect(router.currentRoute.value.fullPath).toBe(path)
  expect(ai.rewrite).toHaveBeenCalledTimes(1)
  expect(ai.rewrite.mock.calls[0][0]).toMatchObject({ keyword: 'C++ 内存模型怎么理解', circle_id: 'scope' })
  expect(api.all.mock.calls[0][0]).toMatchObject({ mode: 'smart', rewrite_id: 'plan', circle_id: 'scope' })
  wrapper.unmount()
  await render(path)
  wrapper.unmount()
  await render(path + '&mode=smart&rewrite_id=wrong')
  expect(ai.rewrite).toHaveBeenCalledTimes(1)
  for (const [params] of api.all.mock.calls.slice(1)) expect(params).not.toHaveProperty('rewrite_id')
})

it('OAuth 完成到回跳之间换号，原词与模型动作都不得交给新账号', async () => {
  const path = '/search?q=private&tab=all'
  rememberSearchLogin(path, true)
  auth.setToken('other')
  await completeSearchLogin(router, path, 'oauth-login')
  expect(router.currentRoute.value.fullPath).toBe('/home')
  expect(sessionStorage.getItem(SMART_LOGIN_KEY)).toBeNull()
  await render(path)
  expect(ai.rewrite).not.toHaveBeenCalled()
})

describe.each([
  ['智能回跳', true, true], ['普通回跳', true, false],
  ['智能提交', false, true], ['普通提交', false, false]
])('%s等待异步结果页时', (_, login, smart) => {
  const path = '/search?q=Go+1.26&tab=all'
  let resolve
  beforeEach(async () => {
    const page = new Promise(done => { resolve = done })
    router = createTestRouter([
      { path: '/success', name: 'success' }, { path: '/discover', component: SearchBox },
      { path: '/search', name: 'search', component: () => page }, { path: '/home' }
    ])
    auth.setToken('A')
    await render(login ? '/success' : '/discover', RouterView)
    if (login) {
      rememberSearchLogin(path, smart)
      completeSearchLogin(router, path, 'A')
    } else if (smart) {
      await chooseSmart('Go 1.26')
    } else {
      await wrapper.get('input').setValue('Go 1.26')
      await wrapper.get('form').trigger('submit')
    }
    await flushPromises()
  })

  it('换号后不交接旧词，新账号仍可主动访问同一地址', async () => {
    auth.setToken('B')
    resolve(SearchResults)
    await flushPromises()
    expect(ai.rewrite).not.toHaveBeenCalled()
    for (const fn of Object.values(api)) expect(fn).not.toHaveBeenCalled()
    expect(router.currentRoute.value.fullPath).toBe('/home')
    expect(wrapper.text()).not.toContain('Go 1.26')
    await router.push(path)
    await flushPromises()
    expect(ai.rewrite).not.toHaveBeenCalled()
    expect(api.all).toHaveBeenCalledTimes(1)
    expect(api.all).toHaveBeenCalledWith({ keyword: 'Go 1.26', size: 20 }, 'B')
  })

  it('同一账号只执行一次所选搜索', async () => {
    resolve(SearchResults)
    await flushPromises()
    expect(router.currentRoute.value.fullPath).toBe(path)
    expect(ai.rewrite).toHaveBeenCalledTimes(smart ? 1 : 0)
    expect(api.all).toHaveBeenCalledTimes(1)
    expect(api.all).toHaveBeenCalledWith(expect.objectContaining({ keyword: 'Go 1.26' }), 'A')
    expect(api.all.mock.calls[0][0].rewrite_id).toBe(smart ? 'plan' : undefined)
  })
})

it('帖子与综合分享改写，用户和圈子用原词，续页不重计，切回普通清游标', async () => {
  auth.setToken('session')
  api.all.mockResolvedValue(unified(results, { has_more: true, cursor: 'next' }))
  await render('/search')
  await chooseSmart()
  expect(wrapper.get('details').text()).toContain('无反')
  await wrapper.get('.status button').trigger('click')
  await flushPromises()
  expect(api.all.mock.calls[1][0]).toMatchObject({ cursor: 'next', mode: 'smart', rewrite_id: 'plan' })
  for (const i of [1, 2, 3, 0]) {
    await wrapper.findAll('.search-tabs button')[i].trigger('click')
    await flushPromises()
  }
  expect(ai.rewrite).toHaveBeenCalledTimes(1)
  expect(api.all.mock.calls[2][0]).toMatchObject({ tab: 'post', rewrite_id: 'plan' })
  expect(api.all.mock.calls[3][0]).toMatchObject({ tab: 'all', rewrite_id: 'plan' })
  expect(api.user).toHaveBeenCalledWith({ keyword: '适合新手的索尼微单', size: 20 })
  expect(api.circle).toHaveBeenCalledWith({ keyword: '适合新手的索尼微单', size: 20 })
  await wrapper.get('.regular').trigger('click')
  await flushPromises()
  expect(api.all.mock.calls.at(-1)[0]).toEqual({ keyword: '适合新手的索尼微单', size: 20 })
  expect(wrapper.find('.smart-status').exists()).toBe(false)
})

it.each(['timeout', 'ordinary'])('模型降级 %s 显示轻提示，下一页传普通游标', async kind => {
  auth.setToken('session')
  if (kind === 'timeout') ai.rewrite.mockRejectedValueOnce({ code: 'ECONNABORTED' })
  else ai.rewrite.mockResolvedValueOnce({ data: { mode: 'normal' } })
  api.all.mockResolvedValueOnce(unified(results, { has_more: true, cursor: 'plain' }))
  await render('/search')
  await chooseSmart('如何找回邮箱')
  expect(wrapper.text()).toContain('已切换为普通搜索')
  await wrapper.get('.status button').trigger('click')
  await flushPromises()
  expect(ai.rewrite).toHaveBeenCalledTimes(1)
  expect(api.all.mock.calls[1][0]).toEqual({ cursor: 'plain', keyword: '如何找回邮箱', size: 20 })
})

it('改写 401 立即清会话，不降级或进入任何检索', async () => {
  auth.setToken('session')
  ai.rewrite.mockRejectedValueOnce({ status: 401 })
  await render('/search')
  await chooseSmart()
  expect(auth.getToken()).toBeNull()
  expect(useLoginPrompt().showPrompt.value).toBe(true)
  for (const fn of Object.values(api)) expect(fn).not.toHaveBeenCalled()
})

it('快速换词、换号时旧改写不再启动检索', async () => {
  auth.setToken('session')
  let resolve
  ai.rewrite.mockReturnValueOnce(new Promise(r => { resolve = r }))
  await render('/search')
  await chooseSmart()
  await wrapper.get('input').setValue('RTX 5090')
  await wrapper.get('.search-icon').trigger('click')
  await flushPromises()
  auth.setToken('other')
  resolve({ data: { mode: 'smart', rewrite_id: 'stale' } })
  await flushPromises()
  expect(api.all).toHaveBeenCalledTimes(1)
  expect(api.all.mock.calls[0][0]).toEqual({ keyword: 'RTX 5090', size: 20 })
  expect(wrapper.text()).not.toContain('查看扩展词')
})

it('后端关闭时保留普通分类选项，不出现智能首项', async () => {
  ai.status.mockResolvedValueOnce({ data: { available: false } })
  await render('/search')
  await wrapper.get('input').setValue('API Key 配置教程')
  expect(wrapper.find('.smart-option').exists()).toBe(false)
  expect(wrapper.findAll('.suggestion-item')).toHaveLength(3)
  expect(ai.rewrite).not.toHaveBeenCalled()
})

it('只有主动选择后回车才启动模型，过期时明确提示并清空旧计划', async () => {
  auth.setToken('session')
  await render('/search')
  await wrapper.get('input').setValue('Go 1.26')
  await wrapper.get('input').trigger('keydown.down')
  api.all.mockRejectedValueOnce({ status: 400 })
  await wrapper.get('form').trigger('submit')
  await flushPromises()
  expect(ai.rewrite).toHaveBeenCalledTimes(1)
  expect(wrapper.get('[role=alert]').text()).toContain('已过期')
  await wrapper.get('[role=alert] button').trigger('click')
  await flushPromises()
  expect(api.all.mock.calls.at(-1)[0]).not.toHaveProperty('rewrite_id')
  expect(ai.rewrite).toHaveBeenCalledTimes(1)
})
