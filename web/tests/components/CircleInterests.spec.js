import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { NButton, NInput, NRadioGroup, NSelect } from 'naive-ui'
import MockAdapter from 'axios-mock-adapter'
import { auth } from '@/utils/auth'
import request from '@/utils/request'
import { createTestI18n } from '../helpers/plugins'
import CreateCircleModal from '@/components/circle/CreateCircleModal.vue'
import AgentModelSettings from '@/views/admin/AgentModelSettings.vue'

vi.mock('naive-ui', async original => ({
  ...(await original()), useMessage: () => ({ success: vi.fn(), error: vi.fn(), warning: vi.fn() })
}))

let mock, wrapper
const global = { plugins: [createTestI18n()], stubs: { ImageCropperModal: true } }
const url = '/admin/circle-classification'
const success = data => [200, { code: 200, data }]

beforeEach(() => {
  auth.setToken('admin')
  mock = new MockAdapter(request)
})
afterEach(() => {
  wrapper?.unmount()
  mock.restore()
})

it.each([0, 2])('中文建圈不依赖目录，确认预览保留加入方式 %s', async joinType => {
  mock.onGet('/category/get').reply(503)
  mock.onPost('/circle/create').reply(...success(null))
  wrapper = mount(CreateCircleModal, { props: { show: false }, global, attachTo: document.body })
  await wrapper.setProps({ show: true })
  await flushPromises()
  const next = async () => {
    const button = wrapper.findAllComponents(NButton).find(b => b.props('type') === 'primary')
    await button.trigger('click')
    await flushPromises()
  }
  const [name, slug, description, rule] = wrapper.findAllComponents(NInput)
  await name.get('input').setValue('后端夜谈')
  await description.get('textarea').setValue('大家聊聊 Go 1.26、C++、C# 和 .NET 的坑')
  expect(slug.get('input').element.value).toBe('')
  await next()
  await rule.get('textarea').setValue('请围绕技术话题友善地交流。')
  await next()
  wrapper.getComponent(NRadioGroup).vm.$emit('update:value', joinType)
  await next()
  expect(document.querySelector('.review-summary').textContent).toContain(joinType ? '私密圈子' : '直接加入')
  expect(document.body.textContent).not.toContain('圈子分类')
  await next()
  expect(mock.history.get).toHaveLength(0)
  expect(mock.history.post).toHaveLength(1)
  const data = JSON.parse(mock.history.post[0].data)
  expect(data).toMatchObject({ name: '后端夜谈', join_type: joinType })
  expect(data).not.toHaveProperty('category_id')
  expect(wrapper.emitted('success')).toHaveLength(1)
})

it('草稿测试只用固定样例，展示三组结果，修改模型或协议清除结果且换址不带旧密钥', async () => {
  const cfg = { protocol: 'openai', base_url: 'https://example.org/v1', model: 'class', enabled: true, has_api_key: true }
  mock.onGet(url).reply(...success(cfg))
  mock.onPost(url + '/test').reply(...success({ result: 'ok', primary: '艺术设计', secondary: ['科技数码'], tags: ['AI 绘画', 'Stable Diffusion'] }))
  mock.onPut(url).reply(...success({ ...cfg, enabled: false, has_api_key: false }))
  wrapper = mount(AgentModelSettings, { props: { classification: true }, global })
  await flushPromises()
  expect(wrapper.text()).toContain('AI 绘画交流')
  expect(wrapper.text()).toContain('调用模型一次')
  const test = () => wrapper.findAll('button').find(b => b.text() === '测试模型').trigger('click')
  const model = wrapper.get('input[aria-label="模型名"]')
  await model.setValue('draft')
  await test()
  await flushPromises()
  expect(JSON.parse(mock.history.post[0].data)).toEqual({ protocol: 'openai', base_url: cfg.base_url, model: 'draft', enabled: true })
  expect(mock.history.put).toHaveLength(0)
  expect(wrapper.findAll('dd').map(el => el.text())).toEqual(['艺术设计', '科技数码', 'AI 绘画Stable Diffusion'])
  await model.setValue('different')
  expect(wrapper.find('dl').exists()).toBe(false)
  await test()
  await flushPromises()
  await wrapper.get('input[type=password]').setValue('fixture')
  wrapper.getComponent(NSelect).vm.$emit('update:value', 'anthropic')
  await flushPromises()
  expect(wrapper.get('input[type=password]').element.value).toBe('')
  expect(wrapper.find('dl').exists()).toBe(false)
  await wrapper.get('form').trigger('submit')
  await flushPromises()
  expect(JSON.parse(mock.history.put[0].data)).toMatchObject({ enabled: false, api_key: '' })
})
