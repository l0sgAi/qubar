// 直接执行 Claude Review 工作流中的脚本。只替换 GitHub I/O，不连接模型或写远端。
const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const root = path.join(__dirname, '../.github');
const yaml = fs.readFileSync(path.join(root, 'workflows/claude-review.yml'), 'utf8');
const AsyncFunction = (async () => {}).constructor;
const [prepare, policy, , report] = yaml.split('          script: |\n').slice(1).map(block =>
  new AsyncFunction('github', 'context', 'core', 'process', block.split(/\n(?= {0,11}\S)/)[0]));
const head = 'a'.repeat(40), develop = 'b'.repeat(40), tree = 'c'.repeat(40), prev = 'd'.repeat(40);
const bot = { login: 'github-actions[bot]', type: 'Bot' };
const config = { model: 'claude-sonnet-4-5', max_turns: 15 };
const policyFiles = { 'config.json': JSON.stringify(config), 'prompt.md': '核对需求', 'rules.md': '检查旧接口' };
const verdict = { verdict: 'pass', blocking: 0, summary: '通过', dimensions: Object.fromEntries(
  ['requirement', 'implementation', 'system'].map(name => [name, { status: 'pass', notes: '已验证' }])) };

function fixture(options = {}) {
  const repo = { owner: 'org', repo: 'example' };
  const context = { repo, actor: options.actor ?? bot.login, payload: { pull_request: { number: 12 } },
    runId: 1, serverUrl: 'https://github.com' };
  const pr = { state: 'open', head: { ref: 'feature/change', sha: head, repo: { full_name: 'org/example' } }, ...options.pr };
  const result = { outputs: {}, statuses: [], comments: [], fixes: [], logs: [] };
  const core = { setOutput: (k, v) => { result.outputs[k] = String(v); }, info: msg => result.logs.push(msg), warning() {} };
  const source = options.source ?? develop;
  const object = { oid: options.tree ?? tree, entries: Object.entries(options.files ?? policyFiles).map(([name, text]) =>
    ({ name, mode: 0o100644, object: { text, byteSize: Buffer.byteLength(text), isTruncated: false, isBinary: false } })) };
  options.edit?.(object);
  const github = {
    rest: {
      pulls: { get: async () => ({ data: pr }), listCommits: 'commits', listFiles: 'files' },
      issues: { listComments: 'comments', createComment: async c => result.comments.push(c.body) },
      actions: { createWorkflowDispatch: async run => result.fixes.push(run) },
      repos: {
        getBranch: async params => {
          assert.deepEqual(params, { ...repo, branch: 'develop' });
          return { data: { name: 'develop', protected: true, commit: { sha: source }, ...options.branch } };
        },
        getCommit: async ({ ref }) => {
          assert.equal(ref, head);
          return { data: { parents: [{ sha: prev }, { sha: options.parent ?? source }] } };
        },
        listCommitStatusesForRef: async ({ ref }) => {
          assert.equal(ref, prev);
          return { data: options.history ?? [] };
        },
        createCommitStatus: async status => {
          assert.equal(status.sha, head);
          assert.equal(status.context, 'claude-review');
          result.statuses.push(status);
        },
        getContent: async () => ({ data: { sha: head } })
      }
    },
    graphql: async (query, vars) => {
      assert.match(query, /object\(expression: \$path\)/);
      assert.deepEqual(vars, { ...repo, path: source + ':.github/claude-review' });
      if (options.unavailable) throw Error('读取失败');
      return { repository: { object } };
    },
    paginate: async kind => ({
      comments: options.comments ?? [],
      commits: [{ parents: [{}], author: { login: 'dependabot[bot]' }, commit: { verification: { verified: true } } }],
      files: [{ filename: options.file ?? 'go.mod', status: 'modified', patch: '+example.org/db v2.0.0' }]
    })[kind]
  };
  const run = (script, env) => script(github, context, core, { env: { SHA: head, NUMBER: '12', REF: pr.head.ref, ...env } });
  result.prepare = () => run(prepare, {});
  result.load = () => run(policy, { CARRY: String(options.carry ?? false) });
  result.report = (out = verdict, env = {}) => run(report, { POLICY_OUTCOME: 'success', STEP_OUTCOME: 'success',
    POLICY_TREE: object.oid, POLICY_SHA: source, HAS_TOKEN: 'true', OUTPUT: JSON.stringify(out), ...env });
  return result;
}

test('候选目录在 CI 中按工作流的真实校验规则解析，调用参数仅开放模型与轮次', async () => {
  const folder = path.join(root, 'claude-review');
  const files = Object.fromEntries(fs.readdirSync(folder).map(name => {
    const file = path.join(folder, name);
    assert.equal(fs.lstatSync(file).mode & 0o170111, 0o100000);
    return [name, fs.readFileSync(file, 'utf8')];
  }));
  const f = fixture({ files });
  await f.load();
  const config = JSON.parse(files['config.json']);
  assert.equal(f.outputs.prompt, [files['prompt.md'].trim(), files['rules.md'].trim()].join('\n\n'));
  assert.equal(f.outputs.model, config.model);
  assert.equal(+f.outputs.turns, config.max_turns);
  assert.ok(yaml.indexOf('- id: policy') < yaml.indexOf('actions/checkout'));
  assert.match(yaml, /\$\{\{ steps\.policy\.outputs\.prompt \}\}/);
  const args = yaml.split('claude_args: >-')[1].split('\n\n')[0];
  assert.deepEqual(args.match(/\$\{\{.*?\}\}/g), ['${{ steps.policy.outputs.model }}', '${{ steps.policy.outputs.turns }}']);
  assert.match(args, /--allowedTools "Read,Glob,Grep,/);
  assert.match(args, /--json-schema/);
  assert.equal(yaml.match(/if: steps.policy.outputs.carried != 'true'/g).length, 4);
  assert.match(yaml, /if: always\(\) && steps.policy.outputs.carried != 'true'/);
});

test('同一 PR 的配置修改在合入 develop 后重审才生效，策略变更可另发总结', async () => {
  const first = fixture();
  await first.prepare();
  await first.load();
  await first.report();
  assert.deepEqual(first.statuses.map(s => s.state), ['pending', 'success']);
  assert.equal(first.outputs.source, develop);
  assert.equal(first.outputs.prompt, '核对需求\n\n检查旧接口');
  assert.ok(first.logs.some(msg => msg.includes(develop) && msg.includes(tree)));
  assert.match(first.statuses[1].description, /^no blocking issues · req=pass impl=pass sys=pass policy=/);
  const comments = [{ body: first.comments[0], user: bot }];
  const retry = fixture({ comments });
  await retry.report();
  assert.equal(retry.comments.length, 0);
  const next = fixture({ comments, source: 'e'.repeat(40), tree: 'f'.repeat(40),
    files: { ...policyFiles, 'rules.md': '新增反误杀检查', 'config.json': '{"model":"claude-opus-4-5-20251101","max_turns":1}' } });
  await next.load();
  await next.report();
  assert.equal(next.outputs.prompt, '核对需求\n\n新增反误杀检查');
  assert.equal(next.outputs.model, 'claude-opus-4-5-20251101');
  assert.equal(next.outputs.turns, '1');
  assert.ok(next.comments[0].includes(next.outputs.source));
});

test('策略来源、配置类型、参数边界或读取异常均阻断且不复用状态', async () => {
  const invalid = [{ unavailable: true }, { branch: { protected: false } }, { branch: { name: 'main' } },
    { source: 'develop' }, { tree: '' }, { edit: t => t.entries.pop() },
    { edit: t => { t.entries[1].mode = 0o120000; } }, { edit: t => { t.entries[1].object.isTruncated = true; } },
    { files: { ...policyFiles, 'rules.md': '\n' } }, { files: { ...policyFiles, 'config.json': '{' } }];
  for (const value of [{ model: 'claude-opus-4 --allowedTools Bash' }, { model: ['claude-opus-4'] },
    { tools: '*' }, ...[0, 101, '60', 1.5, null].map(max_turns => ({ max_turns }))]) {
    invalid.push({ files: { ...policyFiles, 'config.json': JSON.stringify({ ...config, ...value }) } });
  }
  for (const options of invalid) {
    const f = fixture({ carry: true, ...options });
    await f.prepare();
    await assert.rejects(f.load());
    await f.report(verdict, { POLICY_OUTCOME: 'failure' });
    assert.deepEqual(f.statuses.map(s => s.state), ['pending', 'error']);
    assert.equal(f.outputs.carried, undefined);
  }
});

test('自动同步只沿用相同策略在第一父提交上的可信最新成功结论', async () => {
  const original = fixture();
  await original.report();
  const previous = { ...original.statuses[0], url: '/statuses/' + prev, creator: bot };
  const sync = { history: [previous], carry: true };
  const current = fixture(sync);
  await current.load();
  assert.equal(current.outputs.carried, 'true');
  assert.ok(current.statuses[0].description.endsWith(' policy=' + tree));
  for (const options of [{ tree: head }, { parent: prev }, { actor: 'maintainer' }, { carry: false },
    { history: [{ ...previous, state: 'error' }, previous] },
    ...[{ creator: { login: 'another[bot]', type: 'Bot' } }, { url: '/statuses/' + head },
      { description: 'no blocking issues' }, { description: 'dependabot: dependency-only PR' }]
      .map(diff => ({ history: [{ ...previous, ...diff }] }))]) {
    const retry = fixture({ ...sync, ...options });
    await retry.load();
    assert.equal(retry.outputs.carried, undefined);
    assert.equal(retry.statuses.length, 0);
  }
});

test('无结论和不完整输出不能写成功，任一维度失败仍派发 agent 修复', async () => {
  for (const out of [null, {}, { ...verdict, dimensions: {} }, { ...verdict, summary: '' }]) {
    const f = fixture();
    await f.report(out);
    assert.equal(f.statuses[0].state, 'error');
  }
  const f = fixture({ pr: { head: { ref: 'agent/1-example' } } });
  await f.report({ ...verdict, dimensions: { ...verdict.dimensions, implementation: { status: 'fail', notes: '需补用例' } } });
  assert.equal(f.statuses[0].state, 'failure');
  assert.equal(f.fixes[0].workflow_id, 'agent-fix.yml');
});

test('草稿、外部 PR 与 Dependabot 的原有分流继续生效', async () => {
  for (const pr of [{ draft: true }, { state: 'closed' }, { head: { repo: { full_name: 'other/repo' } } }]) {
    const f = fixture({ pr });
    await f.prepare();
    assert.equal(f.outputs.review, 'false');
    assert.equal(f.statuses.length, 0);
  }
  for (const [file, expected] of [['go.mod', 'success'], ['.github/claude-review/rules.md', 'failure']]) {
    const f = fixture({ file, pr: { user: { login: 'dependabot[bot]' } } });
    await f.prepare();
    assert.equal(f.outputs.review, 'false');
    assert.equal(f.statuses[0].state, expected);
  }
});
