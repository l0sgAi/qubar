// 仅在 --network=none 的共享命名空间运行。静态站点和 TLS 网关只监听回环。
const { chromium } = require('playwright-core')
const fs = require('node:fs')
const http = require('node:http')
const https = require('node:https')
const path = require('node:path')
const assert = require('node:assert/strict')
const { execFileSync } = require('node:child_process')
const { randomUUID } = require('node:crypto')
const input = JSON.parse(fs.readFileSync(0, 'utf8'))
const [a, b] = input.users
let step = 'boot'
let callback = 0
let site = '/site'
const events = new Set()
let external = 0
let blockedEditorAssets = 0
let auxiliaryErrors = 0
let requiredErrors = 0
function listen(server, port) {
  return new Promise(resolve => server.listen(port, '127.0.0.1', resolve))
}
function serve(req, res) {
  let file = path.resolve(site, '.' + new URL(req.url, 'http://localhost').pathname)
  if (!file.startsWith(site + '/') || !fs.existsSync(file) || !fs.statSync(file).isFile()) file = site + '/index.html'
  const types = { '.js': 'application/javascript', '.css': 'text/css', '.html': 'text/html', '.svg': 'image/svg+xml' }
  res.setHeader('Content-Type', types[path.extname(file)] || 'application/octet-stream')
  fs.createReadStream(file).pipe(res)
}
function proxy(req, res) {
  const cors = { 'access-control-allow-origin': 'http://127.0.0.1:8090',
    'access-control-allow-headers': req.headers['access-control-request-headers'] || 'content-type,satoken',
    'access-control-allow-methods': 'GET,POST,PUT,PATCH,DELETE,OPTIONS' }
  if (req.method === 'OPTIONS') return res.writeHead(204, cors).end()
  if (req.url === '/auth/google/callback') {
    callback++
    return res.writeHead(200, { ...cors, 'content-type': 'application/json' }).end(
      JSON.stringify({ code: 200, data: { token: a.token, expire: 600 } }))
  }
  const upstream = http.request({ host: '127.0.0.1', port: 8888, method: req.method, path: req.url,
    headers: { ...req.headers, host: '127.0.0.1:8888' } }, response => {
    if (response.statusCode >= 500) {
      // 没有业务索引时旁路推荐接口可能不可用，独立列为未验证，不能隐去错误。
      const pathname = new URL(req.url, 'http://localhost').pathname
      if (/^\/(circle\/(random|active|my|user)|post\/(home|user|list)|trending)(\/|$)/.test(pathname)) auxiliaryErrors++
      else requiredErrors++
    }
    res.writeHead(response.statusCode, { ...response.headers, ...cors })
    if (req.url.startsWith('/notice/stream')) {
      response.on('data', chunk => {
        for (const name of ['dm-message', 'dm-unread']) if (chunk.toString().includes(name)) events.add(name)
      })
    }
    response.pipe(res)
  })
  upstream.on('error', () => res.destroy())
  res.on('close', () => upstream.destroy())
  req.pipe(upstream)
}
async function api(user, url, body) {
  const response = await fetch('http://127.0.0.1:8888' + url, { method: body ? 'POST' : 'GET',
    headers: { satoken: user.token, 'content-type': 'application/json' },
    body: body && JSON.stringify(body), redirect: 'error' })
  const value = await response.json()
  assert.equal(value.code, 200)
  return value.data
}
async function until(fn) {
  for (let i = 0; i < 50; ++i) {
    if (await fn()) return
    await new Promise(resolve => setTimeout(resolve, 200))
  }
  throw Error('等待断言超时')
}
// 仅给独立的界面用例提供只读夹具，不覆盖原有账号流程和旧版兼容检查。
async function fixtureAPI(page, routes) {
  await page.route(url => url.origin === 'https://api.qubar.site' && Object.hasOwn(routes, url.pathname), route => {
    if (route.request().method() !== 'GET') return route.fallback()
    const url = new URL(route.request().url())
    const data = routes[url.pathname](url)
    if (data === undefined) return route.fallback()
    return route.fulfill({ json: { code: 200, data }, headers: { 'access-control-allow-origin': 'http://127.0.0.1:8090' } })
  })
}
async function checkCitations(page, base) {
  // 采用回复服务生成的 Markdown 格式，站内跳转落到隔离 API 的真实帖子。
  const post = await api(a, '/post/detail/' + input.post)
  const id = randomUUID()
  const url = base + '/post/' + id
  const web = 'https://source.example.invalid/exhibit?k=1&v=2'
  const comment = {
    id: randomUUID(), post_id: id, author_id: b.id, author_name: '展讯机器人', mentions: [],
    create_time: new Date().toISOString(), like_count: 0, reply_count: 0,
    content: '周六开幕。\n\n来源：\n- 网页：[展讯详情](' + web.replace('&', '&amp;') +
      ')\n- 站内帖子：[夜景 &#91;入门&#93; &amp; 对焦](/post/' + input.post + ')'
  }
  await fixtureAPI(page, {
    ['/post/detail/' + id]: () => ({ ...post, id, title: '展讯问答', comment_count: 1 }),
    '/comment/list': u => u.searchParams.get('post_id') === id ? { items: [comment], has_more: false } : undefined
  })
  // 仅响应该网址的顶层导航，子资源请求仍由网络白名单拦截并计为失败。
  await page.context().route(u => u.href === web, route => {
    const req = route.request()
    if (!req.isNavigationRequest() || req.method() !== 'GET') return route.fallback()
    return route.fulfill({ contentType: 'text/html', body: '<p>source-fixture</p>' })
  })
  for (const width of [1440, 390]) {
    await page.setViewportSize({ width, height: 844 })
    for (const [label, href, landing] of [
      ['夜景 [入门] & 对焦', base + '/post/' + input.post, 'acceptance389'],
      ['展讯详情', web, 'source-fixture']
    ]) {
      if (page.url() !== url) await page.goto(url)
      await page.locator(width === 390 ? 'html.mobile-shell' : 'html:not(.mobile-shell)').waitFor()
      await page.locator('.comment-list-card').scrollIntoViewIfNeeded()
      const item = page.locator('#comment-' + comment.id)
      const author = item.getByRole('link', { name: comment.author_name, exact: true })
      assert.equal(await author.getAttribute('href'), '/user/' + b.id)
      const link = item.getByRole('link', { name: label, exact: true })
      await link.scrollIntoViewIfNeeded()
      assert.equal(await link.evaluate(el => el.href), href)
      assert.equal(await link.evaluate(el => parseFloat(getComputedStyle(el).fontSize) >= 12 &&
        Array.from(el.getClientRects()).every(r => r.width > 0 && r.left >= 0 && r.right <= innerWidth)), true)
      const popup = await link.getAttribute('target') === '_blank' ? page.context().waitForEvent('page') : null
      await link.click()
      const destination = popup ? await popup : page
      await destination.waitForURL(href)
      await destination.getByText(landing, { exact: true }).first().waitFor()
      if (popup) await destination.close()
    }
  }
  await page.context().close()
}
async function checkAgentForm(page, base, circle) {
  const locale = circle ? 'en-US' : 'zh-CN'
  const path = circle ? '/circle/' + input.circle + '/agents' : '/admin/agents'
  const prefix = circle ? '/circle/agent' : '/agent'
  const user = await api(a, '/user/get')
  await page.addInitScript(({ token, locale }) => {
    localStorage.setItem('qubar_token', token)
    localStorage.setItem('qubar_token_expire', String(Date.now() + 600000))
    localStorage.setItem('qubar_locale', locale)
  }, { token: a.token, locale })
  await fixtureAPI(page, {
    '/user/get': () => ({ ...user, role: circle ? 0 : 1 }),
    [prefix + '/list']: () => [],
    [prefix + '/reply-tools']: u => circle && u.searchParams.get('circle_id') !== input.circle ? undefined : {
      enabled: true, can_edit: true, max_calls: 4, max_results: 5, web_daily_quota: 20,
      tools: { site_search: 'available', get_post: 'available', web_search: 'available' }
    }
  })
  // 两个管理路由均声明 mobile.supported=false。核对手机提示，再在最窄支持宽度操作真实弹窗。
  await page.setViewportSize({ width: 390, height: 844 })
  await page.goto(base + path)
  const mobile = page.locator('.mobile-unsupported-page')
  await mobile.getByText(circle ? 'Not available on mobile web yet' : '该功能暂未支持手机网页版').waitFor()
  assert.equal(await page.locator('.agent-form').count(), 0)
  await page.setViewportSize({ width: 769, height: 844 })
  await page.locator('.create-btn').click()
  const tools = page.locator('.agent-form .reply-tools')
  await tools.locator('[role="switch"][tabindex="0"]').nth(2).waitFor()
  assert.equal(await tools.getAttribute('aria-label'), circle ? 'Reply tools' : '回复工具')
  assert.equal(await tools.locator('input[type="radio"]').count(), circle ? 0 : 2)
  assert.equal(await tools.locator('.tool-limits input[inputmode="numeric"]').count(), 3)
  assert.equal(await tools.evaluate(el => {
    const r = el.getBoundingClientRect()
    return r.left >= 0 && r.right <= innerWidth && el.scrollWidth <= el.clientWidth + 1
  }), true)
  const quota = tools.getByLabel(circle ? 'Daily web searches' : '联网日限额', { exact: true })
  assert.equal(await quota.inputValue(), '3')
  const switches = [
    [circle ? 'Site search' : '站内搜索', true],
    [circle ? 'Get post details' : '获取帖子详情', false],
    [circle ? 'Web search' : '联网搜索', true]
  ]
  for (const [name, expected] of switches) {
    const control = tools.getByRole('switch', { name, exact: true })
    await control.scrollIntoViewIfNeeded()
    assert.equal(await control.getAttribute('aria-checked'), String(expected))
    await control.press('Space')
    await until(async () => await control.getAttribute('aria-checked') === String(!expected))
    await control.press('Space')
    await until(async () => await control.getAttribute('aria-checked') === String(expected))
  }
  await page.context().close()
}
async function main() {
  execFileSync('openssl', ['req', '-x509', '-newkey', 'rsa:2048', '-nodes', '-subj', '/CN=api.qubar.site',
    '-keyout', '/tmp/k', '-out', '/tmp/c', '-days', '1'], { stdio: 'ignore' })
  await listen(http.createServer(serve), 8090)
  await listen(https.createServer({ key: fs.readFileSync('/tmp/k'), cert: fs.readFileSync('/tmp/c') }, proxy), 4443)
  const { default: binary } = await import('@sparticuz/chromium')
  const browser = await chromium.launch({ executablePath: await binary.executablePath(), args: [
    ...binary.args.filter(arg => !['--single-process', '--disable-web-security', '--allow-running-insecure-content',
      '--disable-site-isolation-trials'].includes(arg)), '--no-proxy-server', '--host-resolver-rules=MAP api.qubar.site 127.0.0.1:4443, EXCLUDE 127.0.0.1, MAP * ~NOTFOUND'] })
  const base = 'http://127.0.0.1:8090'
  async function session() {
    const ctx = await browser.newContext({ serviceWorkers: 'block', ignoreHTTPSErrors: true, viewport: { width: 1440, height: 900 } })
    ctx.setDefaultTimeout(15000)
    await ctx.route('**/*', route => {
      const origin = new URL(route.request().url()).origin
      if (origin === base || origin === 'https://api.qubar.site') return route.continue()
      // 编辑器默认请求的 CDN 资源始终拦截。它们不属于本轮账号流程，报告记录未实测。
      if (origin === 'https://unpkg.com' && ['script', 'stylesheet'].includes(route.request().resourceType())) {
        blockedEditorAssets++
        return route.abort()
      }
      external++
      return route.abort()
    })
    return ctx.newPage()
  }
  const page = await session()
  step = 'oauth'
  await page.goto(base + '/success?code=fixture&provider=google')
  await page.waitForFunction(() => !!localStorage.getItem('qubar_token'))
  assert.equal(callback, 1)
  await page.waitForURL('**/home')
  step = 'follow'
  await page.goto(base + '/user/' + b.id)
  await page.locator('.follow-button').first().click()
  await until(async () => (await api(a, '/follow/stats/' + b.id)).relation === 1)
  await page.reload()
  await page.locator('.follow-button.is-following').first().click()
  await until(async () => (await api(a, '/follow/stats/' + b.id)).relation === 0)
  step = 'message'
  const peer = await session()
  await peer.addInitScript(token => { localStorage.setItem('qubar_token', token)
    localStorage.setItem('qubar_token_expire', String(Date.now() + 600000)) }, b.token)
  await peer.goto(base + '/user/' + a.id)
  await peer.locator('.follow-button').first().waitFor()
  await page.goto(base + '/messages/' + b.id)
  await page.locator('.composer-input textarea').first().fill('acceptance389')
  await page.locator('.send-btn').click()
  await until(async () => (await api(b, '/message/unread-count')).unread_count === 1)
  await until(() => events.has('dm-unread') || events.has('dm-message'))
  await peer.goto(base + '/messages/' + a.id)
  await peer.getByText('acceptance389', { exact: true }).first().waitFor()
  await until(async () => (await api(b, '/message/unread-count')).unread_count === 0)
  step = 'share'
  await page.goto(base + '/post/' + input.post)
  await page.locator('.share-action').first().click()
  await page.locator('.share-wrap.is-shared').first().waitFor()
  await page.reload()
  await page.locator('.share-wrap.is-shared').first().waitFor()
  const again = await api(a, '/post/share', { post_id: input.post })
  assert.equal(again.first_share, false)
  assert.equal(again.share_count, 1)
  step = 'invite'
  const invite = await api(a, '/circle/invite/link/create', { circle_id: input.circle, expire_hours: 1 })
  await peer.goto(base + '/invite/' + invite.token)
  await peer.locator('.join-btn').click()
  await peer.waitForURL(url => !url.pathname.startsWith('/invite/'))
  assert.equal((await api(b, '/circle/invite/accept', { token: invite.token })).already_member, true)
  await peer.reload()
  step = 'citations'
  await checkCitations(await session(), base)
  step = 'agent-form'
  for (const circle of [false, true]) await checkAgentForm(await session(), base, circle)
  // 复用上一正式版的原始字节和全新的浏览器上下文，核对旧客户端能消费候选 API。
  step = 'compat'
  await page.close()
  await peer.close()
  site = '/previous'
  const prior = await session()
  const detail = prior.waitForResponse(r => new URL(r.url()).pathname === '/post/detail/' + input.post)
  await prior.goto(base + '/post/' + input.post)
  assert.equal((await detail).status(), 200)
  await prior.getByText('acceptance389', { exact: true }).first().waitFor()
  await browser.close()
  step = 'network'
  assert.equal(external, 0)
  assert.equal(requiredErrors, 0)
  console.log(JSON.stringify({ oauth_stub: true, follow: true, message: true, share: true, invite: true, old_client: true, auxiliary_errors: auxiliaryErrors, blocked_editor_assets: blockedEditorAssets }))
}
main().then(() => process.exit(0)).catch(error => {
  console.error(step, error.name)
  process.exit(1)
})
