import { afterEach, beforeEach, expect, it } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import MockAdapter from 'axios-mock-adapter'
import request from '@/utils/request'
import { auth } from '@/utils/auth'
import SmartSearchSettings from '@/views/admin/SmartSearchSettings.vue'
import { createTestI18n } from '../helpers/plugins'

let mock, wrapper
const url = '/admin/smart-search'
const cfg = { protocol: 'openai', model: 'test', enabled: true, base_url: 'https://gateway.example/v1', has_api_key: true }
const success = data => [200, { code: 200, data }]
const save = async () => {
  await wrapper.get('form').trigger('submit')
  await flushPromises()
}
const key = () => wrapper.get('input[type=password]')
const model = () => wrapper.get('input[aria-label="模型名"]')
const button = text => wrapper.findAll('button').find(b => b.text() === text)
const status = () => wrapper.get('[role=status]').text()
const testModel = async () => {
  await button('测试模型').trigger('click')
  await flushPromises()
}

beforeEach(async () => {
  mock = new MockAdapter(request)
  auth.setToken('admin')
  mock.onGet(url).reply(...success(cfg))
  mock.onPut(url).reply(...success(cfg))
  wrapper = mount(SmartSearchSettings, { global: { plugins: [createTestI18n()] } })
  await flushPromises()
})
afterEach(() => {
  wrapper.unmount()
  mock.restore()
})

it('已配置的密钥不回显，默认保留，明确清除时关闭开关', async () => {
  expect(key().element.value).toBe('')
  await save()
  expect(JSON.parse(mock.history.put[0].data)).not.toHaveProperty('api_key')
  await wrapper.findAll('button').find(b => b.text() === '清除已保存的密钥').trigger('click')
  await save()
  expect(JSON.parse(mock.history.put[1].data)).toMatchObject({ api_key: '', enabled: false })
})

it('换址后必须重新输入密钥，切账号不提交前一账号的表单', async () => {
  await key().setValue('example-input')
  await wrapper.get('input[aria-label^="Base URL"]').setValue('https://other.example/v1')
  expect(key().element.value).toBe('')
  expect(wrapper.text()).toContain('清除旧密钥')
  await save()
  expect(JSON.parse(mock.history.put[0].data)).toMatchObject({ api_key: '', enabled: false })
  auth.setToken('other')
  await save()
  expect(mock.history.put).toHaveLength(1)
})

it.each([['auth', '认证失败'], ['connection', '无法连接'], ['protocol', '不兼容'], ['ok', '测试通过']])(
  '用固定样例检测 %s，不保存、不给用户填写探测文本', async (result, message) => {
    mock.onPost(url + '/test').reply(...success({ result }))
    await testModel()
    expect(status()).toContain(message)
    expect(mock.history.put).toHaveLength(0)
    expect(JSON.parse(mock.history.post[0].data)).not.toHaveProperty('keyword')
  }
)

it('编辑模型、密钥、开关或清除凭据时撤销旧结论', async () => {
  mock.onPost(url + '/test').reply(...success({ result: 'ok' }))
  for (const edit of [
    () => model().setValue('model-b'),
    () => key().setValue('replacement'),
    () => wrapper.get('[role=switch]').trigger('click'),
    () => button('清除已保存的密钥').trigger('click')
  ]) {
    await testModel()
    expect(status()).toContain('测试通过')
    await edit()
    expect(status()).toBe('')
  }
  expect(JSON.parse(mock.history.post[1].data).model).toBe('model-b')
})

it.each(['测试模型', '保存'])('%s在途时禁止更改凭据、启停及重复提交', async action => {
  let resolve
  const pending = new Promise(r => { resolve = r })
  if (action === '测试模型') mock.onPost(url + '/test').reply(() => pending)
  else mock.onPut(url).reply(() => pending)
  await (action === '测试模型' ? testModel() : save())
  expect(wrapper.get('section').attributes('aria-busy')).toBe('true')
  expect(model().element.disabled).toBe(true)
  expect(key().element.disabled).toBe(true)
  expect(wrapper.findAll('button').every(b => b.element.disabled)).toBe(true)
  await wrapper.get('[role=switch]').trigger('click')
  expect(wrapper.get('[role=switch]').attributes('aria-checked')).toBe('true')
  await save()
  expect(mock.history.post.length + mock.history.put.length).toBe(1)
  resolve(success(action === '测试模型' ? { result: 'ok' } : cfg))
  await flushPromises()
  expect(status()).toContain(action === '测试模型' ? '测试通过' : '已保存')
  expect(wrapper.get('section').attributes('aria-busy')).toBe('false')
  expect(key().element.disabled).toBe(false)
})

it.each(['ok', 'error'])('测试请求在途期间输入变化，忽略旧配置的迟到结果 %s', async result => {
  let resolve
  mock.onPost(url + '/test').reply(() => new Promise(r => { resolve = r }))
  await testModel()
  // 模拟控件禁用前已排队的输入事件。
  const input = model().element
  input.value = 'model-b'
  input.dispatchEvent(new Event('input', { bubbles: true }))
  resolve(result === 'ok' ? success({ result }) : [503, { code: 503 }])
  await flushPromises()
  expect(status()).toBe('')
  await save()
  expect(JSON.parse(mock.history.put[0].data).model).toBe('model-b')
})

it('切换账号后不显示上一账号的模型测试结论', async () => {
  let resolve
  mock.onPost(url + '/test').reply(() => new Promise(r => { resolve = r }))
  await testModel()
  auth.setToken('other')
  resolve(success({ result: 'ok' }))
  await flushPromises()
  expect(status()).toBe('')
})
