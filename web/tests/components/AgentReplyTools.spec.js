import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { NButton, NSwitch } from 'naive-ui'
import MockAdapter from 'axios-mock-adapter'
import request from '@/utils/request'
import { getAgentDetail } from '@/api/agent'
import { getCircleAgentDetail } from '@/api/circle'
import AgentFormModal from '@/components/agent/AgentFormModal.vue'
import AgentReplyTools from '@/components/agent/AgentReplyTools.vue'
import enUS from '@/locales/en-US'
import { createTestI18n } from '../helpers/plugins'

const message = vi.hoisted(() => ({ success: vi.fn(), warning: vi.fn(), error: vi.fn() }))
vi.mock('naive-ui', async original => ({ ...(await original()), useMessage: () => message }))
vi.mock('@/composables/useImageUpload', () => ({ useImageUpload: () => ({ uploadOne: vi.fn() }) }))

const caps = {
  can_edit: true, enabled: true, max_calls: 3, max_results: 5, web_daily_quota: 20,
  tools: { site_search: 'available', get_post: 'available', web_search: 'available' }
}
const off = {
  site_search: false, get_post: false, web_search: false,
  scope: 'current_circle', max_calls: 0, max_results: 0, web_daily_quota: 0
}
const agent = { id: 'bot', name: 'bot', model: 'model', trigger_mode: 3 }
const circle = { scope: 'circle', circleId: 'c1' }
const withTools = tools => ({ ...agent, auto_config: { reply_tools: { ...off, ...tools } } })
const success = data => [200, { code: 200, data }]
let mock, wrapper

async function open(props = {}, locale = 'zh-CN') {
  const i18n = createTestI18n()
  i18n.global.setLocaleMessage('en-US', enUS)
  i18n.global.locale.value = locale
  wrapper = mount(AgentFormModal, {
    props: { show: true, canEditReplyTools: true, ...props },
    attachTo: document.body,
    global: { plugins: [i18n], stubs: { ImageCropperModal: true } }
  })
  await flushPromises()
  if (!props.agent) Object.assign(wrapper.vm.formData, { name: 'bot', model: 'model', trigger_mode: 3 })
}

const section = () => wrapper.findComponent(AgentReplyTools)
const switches = () => section().findAllComponents(NSwitch)
const draft = () => wrapper.vm.formData.reply_tools
const submit = async () => {
  wrapper.findAllComponents(NButton).find(b => b.props('type') === 'primary').vm.$emit('click')
  await flushPromises()
}
const sent = method => JSON.parse(mock.history[method].at(-1).data)

beforeEach(() => {
  vi.clearAllMocks()
  mock = new MockAdapter(request)
})
afterEach(() => {
  wrapper?.unmount()
  document.body.innerHTML = ''
  mock.restore()
})

describe('回复工具表单与管理接口', () => {
  it.each(['site_search', 'get_post', 'web_search'])('全局新建，键盘单开 %s', async key => {
    mock.onGet('/agent/reply-tools').reply(...success(caps))
    mock.onPost('/agent').reply(...success(agent))
    await open({}, 'en-US')
    expect(draft()).toEqual(off)
    expect(section().text()).toContain('third party')
    expect(section().text()).toContain('manual replies')
    const toggle = switches()[['site_search', 'get_post', 'web_search'].indexOf(key)]
    expect(toggle.attributes('aria-label')).toBe(enUS.agent.replyTools[key])
    await toggle.trigger('keydown', { key: ' ' })
    await toggle.trigger('keyup', { key: ' ' })
    if (key === 'web_search') draft().web_daily_quota = 1
    await submit()
    expect(sent('post').auto_config).toEqual({
      reply_tools: { ...off, [key]: true, web_daily_quota: key === 'web_search' ? 1 : 0 }
    })
  })

  it.each([
    ['/agent', {}, getAgentDetail],
    ['/circle/agent', circle, getCircleAgentDetail]
  ])('%s 组合、重读、全关，仅替换工具子对象', async (prefix, props, detail) => {
    const config = { ...off, site_search: true, get_post: true, web_search: true,
      max_results: 5, max_calls: 1, web_daily_quota: 20 }
    if (!props.scope) config.scope = 'all_public'
    const url = prefix + '/bot'
    const original = { ...agent, auto_config: { auto_post: { enabled: false }, auto_reply: { enabled: false } } }
    mock.onGet(prefix + '/reply-tools').reply(...success(caps))
    mock.onPut(url).reply(req => success({ ...original, ...JSON.parse(req.data) }))
    mock.onGet(url).reply(() => success({ ...original, ...sent('put') }))
    await open({ ...props, agent: original })
    expect(mock.history.get[0].params).toEqual(props.scope ? { circle_id: 'c1' } : undefined)
    expect(section().findAll('input[type=radio]')).toHaveLength(props.scope ? 0 : 2)
    expect(section().text()).toContain('公开圈发帖 @')
    expect(section().text()).toContain('资料不足时可能不附引用')
    Object.assign(draft(), config)
    await submit()
    expect(sent('put')).toEqual({ auto_config: { reply_tools: config } })
    expect(wrapper.emitted('success')).toHaveLength(1)
    await wrapper.setProps({ show: false })
    await wrapper.setProps({ show: true, agent: (await detail('bot')).data })
    await flushPromises()
    expect(draft()).toEqual(config)
    for (const toggle of switches()) await toggle.trigger('click')
    await submit()
    expect(sent('put')).toEqual({ auto_config: { reply_tools: { ...config,
      site_search: false, get_post: false, web_search: false } } })
  })

  it('圈主创建固定当前圈，拒绝越界范围', async () => {
    mock.onGet('/circle/agent/reply-tools').reply(...success(caps))
    mock.onPost('/circle/agent').reply(...success(agent))
    await open(circle)
    draft().scope = 'all_public'
    await submit()
    expect(mock.history.post).toHaveLength(0)
    draft().scope = 'current_circle'
    draft().get_post = true
    await submit()
    expect(sent('post')).toMatchObject({ circle_id: 'c1', auto_config: { reply_tools: { ...off, get_post: true } } })
  })

  it.each([true, false])('普通圈管理员只读，创建与编辑均不混提，服务端 can_edit=%s', async canEdit => {
    mock.onGet('/circle/agent/reply-tools').reply(...success({ ...caps, can_edit: canEdit }))
    mock.onPost('/circle/agent').reply(...success(agent))
    mock.onPut('/circle/agent/bot').reply(...success(agent))
    await open({ ...circle, canEditCredentials: false, canEditReplyTools: !canEdit })
    expect(section().text()).toContain('仅圈主')
    expect(switches().every(s => s.props('disabled'))).toBe(true)
    wrapper.vm.formData.api_key = 'fixture'
    draft().get_post = true
    await submit()
    expect(sent('post').api_key).toBe('fixture')
    expect(sent('post')).not.toHaveProperty('auto_config')
    await wrapper.setProps({ agent: withTools({ get_post: true }) })
    await flushPromises()
    expect(switches()[1].props('value')).toBe(true)
    draft().get_post = false
    Object.assign(wrapper.vm.formData, { name: 'new', new_api_key: 'fixture' })
    await submit()
    expect(sent('put')).toEqual({ name: 'new' })
  })

  it('能力加载中、旧版接口和切换机器人时丢弃过期结果，取消重开恢复保存值', async () => {
    let resolve
    mock.onGet('/agent/reply-tools').replyOnce(() => new Promise(done => { resolve = done }))
    mock.onGet('/agent/reply-tools').replyOnce(404).onGet('/agent/reply-tools').reply(...success(caps))
    mock.onPut('/agent/next').reply(...success(agent))
    await open({ agent: withTools({ site_search: true }) })
    expect(section().text()).toContain('正在查询')
    expect(switches()[0].props('disabled')).toBe(true)
    await wrapper.setProps({ agent: { ...agent, id: 'next' } })
    resolve(success(caps))
    await flushPromises()
    expect(draft()).toEqual(off)
    expect(section().text()).toContain('暂时只读')
    wrapper.vm.formData.name = 'new'
    draft().web_search = true
    await submit()
    expect(sent('put')).toEqual({ name: 'new' })
    await wrapper.setProps({ show: false })
    await wrapper.setProps({ show: true })
    await flushPromises()
    expect(draft()).toEqual(off)
    expect(switches()[0].props('disabled')).toBe(false)
    await switches()[0].trigger('click')
    await wrapper.setProps({ show: false })
    await wrapper.setProps({ show: true })
    expect(draft()).toEqual(off)
  })

  it('区分平台限制和联网服务缺失，保留已保存值，收紧上限不影响改名', async () => {
    mock.onGet('/agent/reply-tools').reply(...success({
      ...caps, tools: { ...caps.tools, site_search: 'disabled', web_search: 'not_configured' }
    }))
    mock.onPut('/agent/bot').reply(...success(agent))
    const saved = withTools({ site_search: true, web_search: true, web_daily_quota: 50 })
    await open({ agent: { ...saved, effective_reply_tools: off } })
    expect(section().text()).toContain('平台已停用')
    expect(section().text()).toContain('未配置联网服务')
    expect(section().text()).toContain('已保存开启，当前不可用')
    expect(draft()).toEqual(saved.auto_config.reply_tools)
    wrapper.vm.formData.name = 'new'
    await submit()
    expect(sent('put')).toEqual({ name: 'new' })
  })

  it.each([
    [403, { code: 203, message: 'Forbidden' }, '仅平台超管'],
    [200, { code: 200, data: { ...caps, tools: {} } }, '暂时只读'],
    [200, { code: 200, data: { ...caps, max_calls: -1 } }, '暂时只读']
  ])('权限拒绝或不完整的能力响应保持只读 %s', async (status, response, hint) => {
    mock.onGet('/agent/reply-tools').reply(status, response)
    await open({ agent })
    expect(section().text()).toContain(hint)
    expect(switches().every(s => s.props('disabled'))).toBe(true)
  })

  it('平台关闭可预存，零预算不能开启联网', async () => {
    mock.onGet('/agent/reply-tools').reply(...success({ ...caps, enabled: false, web_daily_quota: 0 }))
    mock.onPut('/agent/bot').reply(...success(agent))
    await open({ agent })
    expect(section().text()).toContain('平台已关闭')
    draft().web_search = true
    await submit()
    expect(section().text()).toContain('请关闭联网搜索')
    expect(mock.history.put).toHaveLength(0)
    Object.assign(draft(), { web_search: false, get_post: true })
    await submit()
    expect(sent('put').auto_config.reply_tools.get_post).toBe(true)
  })

  it.each([
    ['max_calls', -1], ['max_calls', 4], ['max_results', 6], ['max_results', 1.5],
    ['web_daily_quota', 21], ['web_daily_quota', 0], ['web_daily_quota', null]
  ])('拦截非法值 %s=%s', async (field, value) => {
    mock.onGet('/agent/reply-tools').reply(...success(caps))
    await open({ agent })
    Object.assign(draft(), { web_search: true, web_daily_quota: 1, [field]: value })
    await submit()
    expect(message.warning).toHaveBeenCalledWith(expect.stringContaining('整数'))
    expect(mock.history.put).toHaveLength(0)
  })

  it.each([400, 403, 'network'])('保存失败 %s 不清空或误报成功，可重试', async status => {
    mock.onGet('/agent/reply-tools').reply(...success(caps))
    const update = mock.onPut('/agent/bot')
    if (status === 'network') update.networkErrorOnce()
    else update.replyOnce(status, { code: status === 403 ? 203 : 201, message: 'rejected' })
    mock.onPut('/agent/bot').reply(...success(agent))
    await open({ agent })
    draft().site_search = true
    await submit()
    expect(message.error).toHaveBeenCalledWith(status === 'network' ? 'Network Error' : 'rejected')
    expect(message.success).not.toHaveBeenCalled()
    expect(wrapper.emitted('success')).toBeUndefined()
    expect(wrapper.emitted('update:show')).toBeUndefined()
    expect(draft().site_search).toBe(true)
    await submit()
    expect(sent('put')).toEqual(JSON.parse(mock.history.put[0].data))
    expect(message.success).toHaveBeenCalledTimes(1)
  })
})
