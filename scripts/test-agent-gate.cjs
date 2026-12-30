// 直接运行工作流内联脚本。所有 GitHub 读取、写入和合并开关均由内存替身接收。
const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const read = name => fs.readFileSync(path.join(__dirname, '../.github', name), 'utf8');
const yaml = read('workflows/pr-gate.yml');
const signal = read('workflows/pr-gate-signal.yml');
const rules = read('labeler.yml');
const AsyncFunction = (async () => {}).constructor;
const [gate, automerge, confirm] = yaml.split('          script: |\n').slice(1).map(block =>
  new AsyncFunction('github', 'context', 'core', 'process', block.split(/\n  (?:automerge|confirm):/)[0]));
const sha = 'a'.repeat(40);
const base = 'b'.repeat(40);
const main = 'c'.repeat(40);
const repository = { id: 12, default_branch: 'main', full_name: 'org/repo' };
const head = { ref: 'fix/test', sha, repo: repository };
const target = { ref: 'develop', sha: base, repo: repository };
const link = { number: 42, head, base: target };
const workflow = { id: 123, path: '.github/workflows/pr-gate-signal.yml' };
const approval = { user: { login: 'alice', type: 'User' }, body: '/approve aaaaaaa' };
const dispatch = { eventName: 'workflow_dispatch', env: { PR_INPUT: '42' } };
const agent = { ...dispatch, labels: ['risk:high'], env: { ...dispatch.env, AGENT_SHA: sha, SOURCE: 'chat:ref1' } };

function fixture(options = {}) {
  const { actor = 'alice', permission = 'write', labels = [], pr = {}, env = {}, eventName = 'workflow_run',
    ref = 'refs/heads/main', diff = 'ahead', comments = [], sender = 'User', files = [{ filename: 'go.mod' }] } = options;
  const run = { repository, head_repository: repository, head_branch: head.ref, head_sha: sha, pull_requests: [link],
    event: 'pull_request', status: 'completed', conclusion: 'success', workflow_id: workflow.id, path: workflow.path,
    display_title: 'PR#999', ...options.run };
  const payload = { repository, sender: { type: sender, login: actor } };
  if (eventName === 'workflow_run') Object.assign(payload, { workflow, workflow_run: run });
  if (eventName === 'issue_comment') payload.issue = { number: 42, pull_request: {} };
  const context = { actor, ref, eventName, runId: 123, sha: main, payload, repo: { owner: 'org', repo: 'repo' } };
  const state = { ...link, node_id: 'node42', state: 'open', draft: false, changed_files: files.length,
    labels: labels.map(name => ({ name })), ...pr };
  const result = { statuses: [], labels: [], mutations: [], outputs: {}, state };
  const summary = { addHeading: () => summary, addCodeBlock: value => { result.audit = JSON.parse(value); return summary; },
    write: async () => {} };
  const core = { summary, info() {}, setOutput: (k, v) => { result.outputs[k] = String(v); } };
  const github = { rest: {
    pulls: { list: 'list', listFiles: 'files', get: async params => {
      assert.equal(params.pull_number, 42);
      return { data: structuredClone(state) };
    } },
    issues: { listComments: 'comments', addLabels: async data => {
      assert.equal(data.issue_number, 42);
      result.labels.push(...data.labels);
      if (!options.loseLabel) state.labels.push(...data.labels.map(name => ({ name })));
    } },
    repos: {
      getContent: async params => {
        assert.deepEqual(params, { ...context.repo, path: '.github/labeler.yml', ref: main });
        return { data: { content: Buffer.from(options.config ?? rules).toString('base64') } };
      },
      getCollaboratorPermissionLevel: async params => {
        assert.equal(params.username, 'alice');
        options.onPermission?.(state);
        return { data: { permission } };
      },
      compareCommitsWithBasehead: async () => ({ data: { status: diff } }),
      createCommitStatus: async status => {
        assert.equal(status.context, 'risk-gate');
        result.statuses.push(status);
        result.status = status;
      }
    }
  }, paginate: async (api, params) => {
    assert.equal(params.per_page, 100);
    if (api === 'list') {
      assert.deepEqual(params, { ...context.repo, head: 'org:fix/test', state: 'open', per_page: 100 });
      return options.matches ?? [link];
    }
    if (api === 'comments') {
      assert.equal(params.issue_number, 42);
      return [...comments];
    }
    assert.equal(api, 'files');
    assert.equal(params.pull_number, 42);
    options.onFiles?.(state);
    return files;
  }, graphql: async (query, values) => {
    assert.equal(values.id, 'node42');
    if (query.includes('enablePullRequestAutoMerge')) {
      assert.match(query, /expectedHeadOid: \$sha/);
      assert.equal(values.sha, state.head.sha);
      assert.equal(result.status.state, 'pending');
      result.mutations.push('enable');
      if (options.mutationFails) throw new Error('自动合并失败');
      state.auto_merge = {};
    } else {
      assert.match(query, /disablePullRequestAutoMerge/);
      result.mutations.push('disable');
      state.auto_merge = null;
    }
  } };
  result.execute = async () => {
    let success = false;
    try {
      await gate(github, context, core, { env: { GITHUB_RUN_ATTEMPT: '1', GITHUB_SERVER_URL: 'https://github.com', ...env } });
      success = true;
    } finally {
      if (eventName === 'workflow_run' && result.outputs.number) {
        options.beforeMerge?.(state);
        const { number, sha: checked, base: checkedBase, eligible } = result.outputs;
        const checkedEnv = { PR: number, HEAD_SHA: checked, BASE_SHA: checkedBase };
        await automerge(github, context, core, { env: { ...checkedEnv, ENABLE: String(success && eligible === 'true') } });
        if (success && eligible === 'true') {
          options.beforeConfirm?.(state);
          await confirm(github, context, core, { env: checkedEnv });
        }
      }
    }
    return result;
  };
  return result;
}

const check = options => fixture(options).execute();

test('只读 PR 通知覆盖打开、同步、标签与草稿切换，特权入口从 main 复核且不执行 PR 内容', () => {
  assert.match(signal, /^name: pr-gate-signal$/m);
  assert.match(signal, /pull_request:\n    types:/);
  assert.match(signal, /types: \[opened, synchronize, reopened, labeled, unlabeled, ready_for_review, converted_to_draft, edited\]/);
  assert.match(signal, /^permissions: \{\}$/m);
  assert.match(signal, /steps:\n      - run: 'true'\s*$/);
  assert.doesNotMatch(signal, /uses:|: write|secrets\./);
  assert.match(yaml, /workflow_run:\n    workflows: \[pr-gate-signal\]\n    types: \[completed\]/);
  assert.match(yaml, /issue_comment:\n    types: \[created\]/);
  assert.match(yaml, /github\.ref == 'refs\/heads\/main'/);
  assert.match(yaml, /github\.event\.issue\.pull_request && startsWith\(github\.event\.comment\.body, '\/approve'\)/);
  assert.match(yaml, /github\.event_name == 'workflow_run' && needs\.gate\.outputs\.number != ''/);
  assert.match(yaml, /needs\.gate\.result == 'success' && needs\.gate\.outputs\.eligible == 'true'/);
  assert.match(yaml, /needs: \[gate, automerge\]\n    if: github\.event_name == 'workflow_run' && needs\.gate\.outputs\.eligible == 'true'/);
  assert.doesNotMatch(yaml, /^\s*(pull_request_target|pull_request|run):|actions\/(?:checkout|download-artifact)|secrets\./m);
  assert.deepEqual(yaml.match(/[\w-]+: write/g), ['pull-requests: write', 'statuses: write', 'contents: write', 'pull-requests: write', 'statuses: write']);
});

test('同仓普通 PR 只对已检查提交开启自动合并，草稿、补跑和已开启的 PR 不重复开启', async () => {
  const normal = await check();
  assert.equal(normal.status.state, 'success');
  assert.equal(normal.status.sha, sha);
  assert.deepEqual(normal.mutations, ['enable']);
  for (const change of [dispatch, { pr: { draft: true } }, { pr: { auto_merge: {} } }]) {
    const result = await check(change);
    assert.equal(result.status.state, 'success');
    assert.deepEqual(result.mutations, []);
  }
});

test('同名伪通知、失败、非 PR、跨仓、已关闭、目标改变、旧提交和多重关联均不能写入', async () => {
  const fork = { ...repository, id: 13 };
  for (const change of [
    { run: { path: '.github/workflows/other.yml' } }, { run: { workflow_id: 999 } }, { run: { event: 'push' } },
    { run: { conclusion: 'failure' } }, { run: { head_repository: fork } }, { run: { repository: fork } },
    { run: { head_sha: base } }, { run: { head_branch: 'other' } }, { run: { pull_requests: [link, link] } },
    { run: { pull_requests: [{ ...link, base: { ...target, ref: 'main' } }] } },
    { pr: { state: 'closed' } }, { pr: { base: { ...target, ref: 'main' } } },
    { pr: { head: { ...head, repo: fork } } }, { pr: { head: { ...head, ref: 'other' } } },
    { pr: { head: { ...head, sha: base } } }
  ]) {
    const result = await check(change);
    assert.deepEqual([result.labels, result.statuses, result.mutations], [[], [], []]);
  }
});

test('关联为空时仅接受 API 中唯一匹配的开放 PR，不能从标题猜测', async () => {
  const run = { pull_requests: [] };
  assert.deepEqual((await check({ run })).mutations, ['enable']);
  for (const matches of [[], [link, link], [{ ...link, head: { ...head, sha: base } }]]) {
    const result = await check({ run, matches });
    assert.deepEqual(result.statuses, []);
    assert.deepEqual(result.mutations, []);
  }
});

test('保留全部路径规则，重命名前后都判定，精确文件和目录边界不能误报', async () => {
  const patterns = ['migrations/**', 'deploy/**', '.github/**', 'Dockerfile', 'pkg/domains/auth/**',
    'pkg/server/auth/**', 'pkg/util/netguard/**', 'pkg/util/crypto/**', 'pkg/conf/**', 'configs/**',
    'CLAUDE.md', 'AGENTS.md', '.claude/**', '.agents/**', 'Makefile', '.golangci.yml', '.gitleaks.toml',
    '.squawk.toml', 'scripts/**'];
  assert.deepEqual(JSON.parse(rules)['risk:high'][0]['changed-files'][0]['any-glob-to-any-file'], patterns);
  const paths = patterns.map(p => p.replace('/**', '/.hidden/nested/file'));
  for (const filename of [...paths, '.github/claude-review/prompt.md', '.github/claude-review/rules.md', '.github/claude-review/config.json']) {
    const risk = await check({ files: [{ filename }] });
    assert.deepEqual(risk.labels, ['risk:high']);
    assert.equal(risk.status.state, 'pending');
    assert.deepEqual(risk.mutations, []);
  }
  const files = [{ filename: 'docs/new', previous_filename: 'scripts/old', status: 'renamed' }];
  for (const event of [{}, dispatch, { eventName: 'issue_comment' }]) {
    const result = await check({ ...event, files });
    assert.deepEqual(result.labels, ['risk:high']);
    assert.equal(result.status.state, 'pending');
    assert.deepEqual(result.mutations, []);
  }
  const low = ['scripts-old/demo', '.github2/test', 'Makefile.md', 'web/Dockerfile', 'pkg/domains/author/file'];
  assert.deepEqual((await check({ files: low.map(filename => ({ filename })) })).mutations, ['enable']);
});

test('已有风险和暂停标签只增不减，已开自动合并须关闭，新标签覆盖旧状态', async () => {
  const files = [{ filename: 'AGENTS.md' }];
  const risk = await check({ labels: ['risk:high'], pr: { auto_merge: {} }, comments: [approval] });
  assert.deepEqual(risk.labels, []);
  assert.equal(risk.status.state, 'pending');
  assert.deepEqual(risk.mutations, ['disable']);
  const hold = await check({ files, labels: ['hold'], pr: { auto_merge: {} }, comments: [approval] });
  assert.deepEqual(hold.state.labels.map(l => l.name), ['hold', 'risk:high']);
  assert.equal(hold.status.description, 'hold');
  assert.deepEqual(hold.mutations, ['disable']);
});

test('文件截断、规则格式错误、标签未写入和查询期间 PR 变化均阻断放行', async () => {
  for (const change of [
    { pr: { changed_files: 3001 } }, { files: [{ filename: 'a' }, { filename: 'a' }] },
    { files: [{ filename: 'a', status: 'renamed' }] },
    { config: '{}' }, { config: rules.replace('scripts/**', 'scripts/*.py') },
    { files: [{ filename: 'Dockerfile' }], loseLabel: true },
    { onFiles: pr => { pr.head = { ...head, sha: base }; } },
    { onFiles: pr => { pr.base = { ...target, sha: main }; } },
    { onFiles: pr => { pr.labels.push({ name: 'hold' }); } },
    { labels: ['risk:high'], comments: [approval], onPermission: pr => { pr.labels = []; } }
  ]) {
    const result = fixture(change);
    await assert.rejects(result.execute(), /不完整|风险配置|匹配规则|PR 发生变化/);
    assert.equal(result.status.state, 'pending');
    assert.deepEqual(result.mutations, []);
  }
  const failing = fixture({ config: '{}', pr: { auto_merge: {} } });
  await assert.rejects(failing.execute(), /风险配置/);
  assert.deepEqual(failing.mutations, ['disable']);
});

test('自动合并前复读 SHA、目标、标签和草稿，过期决定不能生效', async () => {
  for (const patch of [{ head: { ...head, sha: base } }, { base: { ...target, ref: 'main' } },
    { base: { ...target, sha: main } }, { draft: true }, { labels: [{ name: 'hold' }] },
    { labels: [{ name: 'risk:high' }] }]) {
    const result = fixture({ beforeMerge: pr => Object.assign(pr, patch) });
    await assert.rejects(result.execute(), /保留等待/);
    assert.deepEqual(result.mutations, []);
    assert.equal(result.status.state, 'pending');
  }
});

test('改投 main 只关闭遗留的自动合并，不写状态，重新改回 develop 后拒绝旧目标的通知', async () => {
  const other = { ...target, ref: 'main' };
  const run = { pull_requests: [{ ...link, base: other }] };
  const switched = await check({ run, pr: { base: other, auto_merge: {} } });
  assert.deepEqual(switched.mutations, ['disable']);
  assert.deepEqual(switched.statuses, []);
  assert.deepEqual((await check({ run })).statuses, []);
});

test('切换自动合并失败或确认前状态改变，不能发布低风险通过状态', async () => {
  for (const options of [{ mutationFails: true }, { beforeConfirm: pr => { pr.labels = [{ name: 'hold' }]; } },
    { beforeConfirm: pr => { pr.auto_merge = null; } }, { beforeConfirm: pr => { pr.head = { ...head, sha: base }; } }]) {
    const result = fixture(options);
    await assert.rejects(result.execute(), /自动合并失败|保留等待/);
    assert.deepEqual(result.statuses.map(s => s.state), ['pending']);
  }
});

test('真人评论须有写权限并匹配当前提交，更新后重新等待，普通补跑不能代批', async () => {
  const high = { eventName: 'issue_comment', labels: ['risk:high'], comments: [approval] };
  const ok = await check(high);
  assert.equal(ok.status.description, 'risk:high approved by alice at aaaaaaa');
  assert.deepEqual(ok.mutations, []);
  for (const change of [{ permission: 'read' }, { labels: ['hold', 'risk:high'] }, { comments: [] },
    { comments: [{ ...approval, user: { type: 'Bot' } }] }, { comments: [{ ...approval, body: '/approve aaaaaa' }] },
    { ...dispatch, comments: [] }]) {
    assert.equal((await check({ ...high, ...change })).status.state, 'pending');
  }
  const next = { ...head, sha: 'd'.repeat(40) };
  const updated = await check({ ...high, eventName: 'workflow_run', pr: { head: next },
    run: { head_sha: next.sha, pull_requests: [{ ...link, head: next }] } });
  assert.equal(updated.status.sha, next.sha);
  assert.equal(updated.status.state, 'pending');
  assert.deepEqual(updated.mutations, []);
});

test('授权记录绑定对话、身份、时间、PR、提交和运行', async () => {
  const { audit, status } = await check(agent);
  assert.equal(status.state, 'success');
  assert.equal(status.sha, sha);
  assert.equal(status.description, `agent PR#42 ${sha} by alice`);
  assert.equal(status.target_url, 'https://github.com/org/repo/actions/runs/123');
  assert.deepEqual([audit.actor, audit.source, audit.pr, audit.sha], ['alice', 'chat:ref1', 42, sha]);
  assert.ok(Date.parse(audit.time));
});

test('拒绝越权、重放、错误来源、旧提交和不合格 PR', async () => {
  for (const change of [{ permission: 'read' }, { sender: 'Bot' }, { ref: 'refs/heads/feature' },
    { eventName: 'workflow_run' }, { eventName: 'issue_comment' }, { pr: { auto_merge: {} } },
    { env: { GITHUB_RUN_ATTEMPT: '2' } }, { env: { SOURCE: '' } }, { env: { AGENT_SHA: 'b'.repeat(40) } },
    { pr: { draft: true } }, { pr: { base: { ...target, ref: 'main' } } }, { pr: { head: { sha, repo: null } } },
    { pr: { state: 'closed' } }, { labels: ['hold', 'risk:high'] }, { labels: [] }, { diff: 'diverged' }]) {
    const result = fixture({ ...agent, ...change, env: { ...agent.env, ...change.env } });
    await assert.rejects(result.execute(), /授权来源|写权限|同步/);
    assert.deepEqual(result.statuses, []);
  }
});
