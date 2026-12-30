import { beforeEach, afterEach, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { auth } from '@/utils/auth'
import { closeLoginPrompt, useLoginPrompt } from '@/utils/guest-action'
import SearchResults from '@/views/feed/SearchResults.vue'
import SearchBox from '@/components/search/SearchBox.vue'
import { createTestRouter, createTestI18n } from '../helpers/plugins'

const api = vi.hoisted(() => ({ post: vi.fn(), circle: vi.fn(), user: vi.fn() }))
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
