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
    await wrapper.findAll('button').find(b => b.text() === '测试模型').trigger('click')
    await flushPromises()
    expect(wrapper.get('[role=status]').text()).toContain(message)
    expect(mock.history.put).toHaveLength(0)
    expect(JSON.parse(mock.history.post[0].data)).not.toHaveProperty('keyword')
  }
)
