import { beforeEach, afterEach, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { auth } from '@/utils/auth'
import { closeLoginPrompt, useLoginPrompt } from '@/utils/guest-action'
import SearchResults from '@/views/feed/SearchResults.vue'
import SearchBox from '@/components/search/SearchBox.vue'
import { createTestRouter, createTestI18n } from '../helpers/plugins'

const api = vi.hoisted(() => ({ all: vi.fn(), post: vi.fn(), circle: vi.fn(), user: vi.fn() }))
vi.mock('@/api/search', () => ({ searchUnified: api.all }))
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
    { path: '/', name: 'login' }, { path: '/search', name: 'search' },
    { path: '/:kind/:id' }, { path: '/discover' }
  ])
  vi.resetAllMocks()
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
