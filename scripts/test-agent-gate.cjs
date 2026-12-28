// 直接运行工作流的内联脚本，伪造 GitHub API，禁止网络写入。
const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const yaml = fs.readFileSync(path.join(__dirname, '../.github/workflows/pr-gate.yml'), 'utf8');
const script = yaml.split('          script: |\n')[1].split('\n  automerge:')[0];
const AsyncFunction = (async () => {}).constructor;
const gate = new AsyncFunction('github', 'context', 'core', 'process', script);
const sha = 'a'.repeat(40);

async function run(overrides = {}) {
  const { actor = 'alice', permission = 'write', labels = ['risk:high'], pr = {}, env = {},
    ref = 'refs/heads/main', diff = 'ahead', comments = [], sender = 'User' } = overrides;
  const repository = { default_branch: 'main', full_name: 'org/repo' };
  const context = { actor, ref, eventName: 'workflow_dispatch', runId: 123,
    payload: { repository, sender: { type: sender, login: actor } }, repo: { owner: 'org', repo: 'repo' } };
  const statuses = [];
  let audit;
  const summary = { addHeading: () => summary, addCodeBlock: value => { audit = JSON.parse(value); return summary; },
    write: async () => {} };
  const github = { paginate: async () => comments, rest: {
    pulls: { get: async () => ({ data: { state: 'open', draft: false, labels: labels.map(name => ({ name })), head: { sha, repo: repository },
      base: { ref: 'develop', sha: 'b'.repeat(40) }, ...pr } }) },
    issues: {},
    repos: { getCollaboratorPermissionLevel: async () => ({ data: { permission } }),
      compareCommitsWithBasehead: async () => ({ data: { status: diff } }),
      createCommitStatus: async status => statuses.push(status) }
  } };
  await gate(github, context, { summary }, { env: { PR_INPUT: '42', AGENT_SHA: sha, SOURCE: 'chat:ref1',
    GITHUB_RUN_ATTEMPT: '1', GITHUB_SERVER_URL: 'https://github.com', ...env } });
  return { audit, status: statuses[0] };
}

test('授权记录绑定对话、身份、时间、PR、提交和运行', async () => {
  const { audit, status } = await run();
  assert.equal(status.state, 'success');
  assert.equal(status.sha, sha);
  assert.equal(status.description, `agent PR#42 ${sha} by alice`);
  assert.equal(status.target_url, 'https://github.com/org/repo/actions/runs/123');
  assert.deepEqual([audit.actor, audit.source, audit.pr, audit.sha], ['alice', 'chat:ref1', 42, sha]);
  assert.ok(Date.parse(audit.time));
});

test('拒绝越权、重放、错误来源、旧提交和不合格 PR', async () => {
  for (const change of [{ permission: 'read' }, { sender: 'Bot' }, { ref: 'refs/heads/feature' },
    { env: { GITHUB_RUN_ATTEMPT: '2' } }, { env: { SOURCE: '' } }, { env: { AGENT_SHA: 'b'.repeat(40) } },
    { pr: { draft: true } }, { pr: { base: { ref: 'main' } } }, { pr: { head: { sha, repo: null } } },
    { pr: { state: 'closed' } }, { labels: ['hold', 'risk:high'] }, { labels: [] }, { diff: 'diverged' }]) {
    await assert.rejects(run(change), /授权来源|写权限|同步/);
  }
});

test('普通补跑不能代批，真人评论仍按当前提交与权限核验', async () => {
  const env = { SOURCE: '', AGENT_SHA: '' };
  const comments = [{ user: { login: 'alice', type: 'User' }, body: '/approve aaaaaaa' }];
  assert.equal((await run({ env })).status.state, 'pending');
  assert.equal((await run({ env, comments })).status.state, 'success');
  assert.equal((await run({ env, comments, permission: 'read' })).status.state, 'pending');
  assert.equal((await run({ env, labels: ['hold'] })).status.state, 'pending');
  assert.equal((await run({ env, labels: [] })).status.state, 'success');
});
