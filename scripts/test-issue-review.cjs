// 直接执行工作流三个内联脚本。GitHub、上下文文件和模型输出都用内存替身，未调用真实模型。
const { test } = require('node:test');
const assert = require('node:assert/strict');
const { readFileSync } = require('node:fs');
const { join } = require('node:path');
const read = file => readFileSync(join(__dirname, '..', file), 'utf8');
const yaml = read('.github/workflows/issue-review.yml');
const AsyncFunction = (async () => {}).constructor;
const [prepare, collect, post] = yaml.split('          script: |\n').slice(1).map(block =>
  new AsyncFunction('github', 'context', 'core', 'process', 'require', block.split(/\n(?= {0,11}\S)/)[0]));
// 将当前入口条件里的标签投影和 contains 对应到本地数组及字符串操作。
const gate = new Function('github', 'contains', 'return ' + yaml.split('  prepare:\n    if: >-\n')[1]
  .split('    runs-on:')[0].trim().replace('labels.*.name', 'labels.map(l => l.name)'));
const triage = { name: 'agent:triage' };
const user = { login: 'maintainer', type: 'User' };
const issue = { number: 420, state: 'open', title: '全站默认综合搜索', labels: [triage], user,
  body: '访客搜索 C++ 时弹窗引导登录。\n取消后保留原页面和查询词。' };
const dimensions = ['ux', 'codebase', 'scope', 'testability'];
// 根据 #426 对历史 #420 的走查构造结构化返回，只验证渲染和分流，不冒充实时审查。
const review = { verdict: 'ready', suggested_mode: 'agent:local',
  dimensions: Object.fromEntries(dimensions.map(k => [k, { status: 'pass', notes: '已核对 ' + k }])),
  summary: 'web/src/utils/request.js:58 全局 401 会跳转，建议让访客取消后继续浏览。' };

async function run({ event = 'issues', action = 'opened', label = triage, current = issue, sender = user,
  command = '/review-issue', permission = 'write', comments = [], runs = [], env = {}, output = JSON.stringify(review),
  main = 'same', workflow = 'same' } = {}) {
  const payload = event === 'workflow_dispatch' ? {} : { issue: current, action, label, sender, comment: { user: sender, body: command } };
  const result = { comments: [], outputs: {}, warnings: [] };
  if (!gate({ event_name: event, event: payload }, (a, b) => a.includes(b))) return result;
  const repo = { owner: 'org', repo: 'example' };
  const context = { repo, payload, runId: 99, serverUrl: 'https://github.com' };
  const summary = { addHeading: () => summary, addRaw: () => summary, write: async () => {} };
  const core = { summary, info() {}, warning: text => result.warnings.push(text), setOutput: (k, v) => { result.outputs[k] = v; } };
  const github = { rest: {
    issues: {
      get: async params => { assert.equal(params.issue_number, 420); return { data: structuredClone(current) }; },
      listComments: 'comments',
      createComment: async ({ issue_number, body }) => { assert.equal(issue_number, 420); result.comments.push(body); }
    },
    repos: {
      getCollaboratorPermissionLevel: async ({ username }) => {
        assert.equal(username, sender.login);
        return { data: { permission } };
      },
      getContent: async ({ ref }) => ({ data: { sha: ref === 'main' ? main : workflow } })
    },
    actions: { listWorkflowRuns: async ({ workflow_id, created }) => {
      assert.equal(workflow_id, 'issue-review.yml');
      assert.match(created, /^>=\d{4}-/);
      return { data: { workflow_runs: runs } };
    } }
  }, paginate: async method => { assert.equal(method, 'comments'); return comments; } };
  const modules = { crypto: require('node:crypto'), fs: { mkdirSync() {}, writeFileSync(file, text) {
    assert.equal(file, 'tmp/issue-review/issue.md');
    result.context = text;
  } } };
  const execute = (step, env) => step(github, context, core, { env }, name => modules[name]);
  await execute(prepare, { EVENT_NAME: event, ISSUE_INPUT: '420', HAS_TOKEN: 'true', ...env });
  if (result.outputs.run !== 'true') return result;
  const NUMBER = result.outputs.number;
  await execute(collect, { NUMBER });
  await execute(post, { NUMBER, HASH: result.outputs.hash, OUTPUT: output, STEP_OUTCOME: 'success', GITHUB_WORKFLOW_SHA: 'head' });
  return result;
}

test('独立事件与只读模型权限，四维契约和共用审查规则保持一致', () => {
  assert.match(yaml, /issues:\n    types: \[opened, labeled\]\n  issue_comment:\n    types: \[created\]\n  workflow_dispatch:/);
  assert.match(yaml, /group: issue-review-.*issue.number.*inputs.issue.*\n  cancel-in-progress: false/);
  assert.match(yaml, /needs.prepare.outputs.run == 'true'/);
  assert.match(yaml, /ref: develop/);
  assert.deepEqual(yaml.match(/[\w-]+: write/g), ['issues: write', 'id-token: write']);
  assert.doesNotMatch(yaml, /createCommitStatus|createWorkflowDispatch|issues\.(update|addLabels|removeLabel)|gh (issue edit|workflow run)/);
  const args = yaml.split('claude_args: >-\n')[1].split('\n\n')[0];
  assert.deepEqual(args.match(/--[\w-]+/g), ['--model', '--max-turns', '--allowedTools', '--json-schema']);
  assert.match(args, /--model claude-opus-5-6\s/);
  assert.equal(args.match(/--allowedTools "([^"]+)"/)[1], 'Read,Glob,Grep,Bash(gh issue view:*),Bash(git log:*),Bash(git show:*)');
  const schema = JSON.parse(args.match(/--json-schema '([^']+)'/)[1]);
  assert.deepEqual(schema.required, Object.keys(review));
  assert.deepEqual(schema.properties.dimensions.required, dimensions);
  const skill = '.agents/skills/issue-review/SKILL.md';
  assert.ok(yaml.includes(skill));
  for (const key of dimensions) {
    assert.ok(read(skill).includes('`' + key + '`'));
    const dim = schema.properties.dimensions.properties[key];
    assert.deepEqual(dim.required, ['status', 'notes']);
    assert.deepEqual(dim.properties.status.enum, ['pass', 'warn', 'revise']);
  }
});

test('新建、打标与手动派发，仅处理符合条件的开放 Issue', async () => {
  for (const opts of [{}, { action: 'labeled' }, { event: 'workflow_dispatch', current: { ...issue, labels: [] } }]) {
    assert.equal((await run(opts)).comments.length, 1);
  }
  for (const opts of [{ action: 'labeled', label: { name: 'bug' } }, { action: 'edited' },
    { current: { ...issue, labels: [] } }, { current: { ...issue, labels: [triage, { name: 'hold' }] } },
    { current: { ...issue, state: 'closed' } }, { event: 'workflow_dispatch', current: { ...issue, pull_request: {} } },
    { event: 'workflow_dispatch', env: { ISSUE_INPUT: '0' } }, { env: { HAS_TOKEN: 'false' } }]) {
    assert.equal((await run(opts)).context, undefined);
  }
});

test('评论重跑仅接受有写权限真人在代码块外的独立指令', async () => {
  const trigger = { event: 'issue_comment', action: 'created' };
  for (const permission of ['admin', 'maintain', 'write']) {
    assert.equal((await run({ ...trigger, permission, command: '请复查\n/review-issue' })).comments.length, 1);
  }
  for (const opts of [{ permission: 'read' }, { permission: 'triage' }, { sender: { type: 'Bot' } },
    { current: { ...issue, pull_request: {} } }, { command: '/review-issue-extra' },
    { command: '`/review-issue`' }, { command: '```\n/review-issue\n```' }]) {
    assert.equal((await run({ ...trigger, ...opts })).context, undefined);
  }
});

test('标题正文规范化后连续触发只发一次，修订或显式重审可重发，历史评语不进入上下文', async () => {
  const first = await run();
  const comments = [{ body: first.comments[0] }, { body: '还要保留圈内范围', user }];
  assert.match(comments[0].body, /^<!-- issue-review:[0-9a-f]{16} -->/);
  const normalized = { ...issue, body: issue.body.replace('\n', '\r\n') + '  ' };
  assert.match((await run({ comments, action: 'labeled', current: normalized })).outputs.skip_reason, /already reviewed/);
  const changed = await run({ comments, current: { ...issue, body: issue.body + '登录仅恢复一次。' } });
  assert.notEqual(changed.outputs.hash, first.outputs.hash);
  assert.equal(changed.comments.length, 1);
  assert.match(changed.context, /登录仅恢复一次。/);
  assert.match(changed.context, /还要保留圈内范围/);
  assert.doesNotMatch(changed.context, /<!-- issue-review:/);
  assert.equal((await run({ comments, event: 'issue_comment' })).comments.length, 1);
});

test('单 Issue 与每日独立限额，排除当前运行和跳过项，强制派发可重跑', async () => {
  const comments = Array(5).fill({ body: '<!-- issue-review:0000000000000000 -->' });
  assert.match((await run({ comments, event: 'issue_comment' })).outputs.skip_reason, /per-issue/);
  const runs = Array.from({ length: 30 }, (_, id) => ({ id, conclusion: 'success' }));
  assert.match((await run({ runs })).outputs.skip_reason, /daily limit/);
  assert.equal((await run({ runs: [...runs.slice(1), { id: 99 }, { id: 100, conclusion: 'skipped' }] })).comments.length, 1);
  assert.equal((await run({ comments, runs, event: 'workflow_dispatch', env: { FORCE_INPUT: 'true' } })).comments.length, 1);
  assert.match((await run({ env: { DAILY_LIMIT: 'bad' } })).outputs.skip_reason, /invalid/);
});

test('四维建议与历史走查依据写入评论，任一修订维度覆盖放行，异常结果不发评', async () => {
  assert.match((await run()).comments[0], /建议放行/);
  for (const key of dimensions) {
    const out = structuredClone(review);
    out.dimensions[key] = { status: 'revise', notes: '访客 | 取消\n保留原词' };
    const { comments: [body] } = await run({ output: JSON.stringify(out) });
    assert.match(body, /建议微调后开工/);
    assert.match(body, /agent:local/);
    assert.equal(body.split('\n').filter(line => /^\| .* \| (✅|⚠️|❌)/.test(line)).length, 4);
    assert.ok(body.includes('访客 \\| 取消 保留原词') && body.includes(review.summary));
  }
  for (const [output, main, reason] of [['{', 'same', /no structured output/], ['', 'different', /differs from main/],
    ['{"verdict":"ready","summary":" "}', null, /not on main/]]) {
    const result = await run({ output, main });
    assert.equal(result.comments.length, 0);
    assert.match(result.warnings[0], reason);
  }
});
