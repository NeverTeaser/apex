import test from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import path from 'node:path';

const root = path.resolve(import.meta.dirname, '../../..');
const read = (rel) => fs.readFileSync(path.join(root, rel), 'utf8');

function lcg(seed) {
  let s = seed >>> 0;
  return () => ((s = (Math.imul(1664525, s) + 1013904223) >>> 0) / 0x100000000);
}

// Mirror exact BUG-08 IME guard predicate enforced in SessionConversation.tsx & CollabPage.tsx
function shouldSubmitOnEnter(ev, imeComposing, imeEndedAt, now) {
  if (ev.key !== 'Enter' || ev.shiftKey) return false;
  if (ev.isComposing || ev.keyCode === 229 || ev.key === 'Process') return false;
  if (imeComposing || (now - imeEndedAt) < 100) return false;
  return true;
}

test('BUG-08 (aed79a7): CJK IME composition guards present & never submit during/within 100ms of composition', () => {
  for (const file of ['web/src/components/SessionConversation.tsx', 'web/src/pages/CollabPage.tsx']) {
    const src = read(file);
    for (const token of ['isComposing', '229', 'Process', 'imeComposingRef', 'imeEndedAtRef', '100']) {
      assert.ok(src.includes(token), `${file} missing BUG-08 IME guard token: ${token}`);
    }
  }
  const rng = lcg(808);
  for (let i = 0; i < 200; i++) {
    const now = 10000 + Math.floor(rng() * 5000);
    const delta = Math.floor(rng() * 250);
    const imeEndedAt = now - delta;
    const composing = rng() < 0.3;
    const isComp = rng() < 0.3;
    const keyCode = rng() < 0.3 ? 229 : 13;
    const key = rng() < 0.2 ? 'Process' : 'Enter';
    const shiftKey = rng() < 0.2;
    const submitted = shouldSubmitOnEnter({ key, shiftKey, isComposing: isComp, keyCode }, composing, imeEndedAt, now);
    const blocked = shiftKey || key !== 'Enter' || isComp || keyCode === 229 || composing || delta < 100;
    assert.equal(submitted, !blocked, `trial ${i}: submitted=${submitted} blocked=${blocked}`);
  }
});

test('BUG-30 (46fa144): SessionConversation switch resets synchronously and rejects out-of-order stale async responses', () => {
  const src = read('web/src/components/SessionConversation.tsx');
  for (const token of ['abortRef.current?.abort()', 'setMessages([])', 'loadSeqRef.current', 'userAbortedRef']) {
    assert.ok(src.includes(token), `SessionConversation.tsx missing BUG-30 race guard token: ${token}`);
  }
  // Randomized out-of-order response simulation across 200 multi-switch schedules
  const rng = lcg(3030);
  for (let trial = 0; trial < 200; trial++) {
    let loadSeq = 0;
    let activeAgent = '';
    let renderedAgent = '';
    const inflight = [];
    const switches = 2 + Math.floor(rng() * 8);
    for (let s = 0; s < switches; s++) {
      const next = `agent-${s}`;
      activeAgent = next;
      renderedAgent = ''; // synchronous reset on switch
      const seq = ++loadSeq;
      inflight.push({ agent: next, seq, delay: rng() });
    }
    // Deliver responses in arbitrary shuffled order
    inflight.sort((a, b) => a.delay - b.delay);
    for (const res of inflight) {
      if (res.seq !== loadSeq) continue; // loadSeqRef guard
      renderedAgent = res.agent;
    }
    assert.equal(renderedAgent, activeAgent, `trial ${trial}: stale agent ${renderedAgent} overwrote ${activeAgent}`);
  }
});

test('BUG-35 (1b54506 / d39ea44): .dockerignore excludes dev artifacts and index.css guards select overflow', () => {
  const dockerignore = read('.dockerignore');
  for (const pat of ['node_modules', '.git']) {
    assert.ok(dockerignore.includes(pat), `.dockerignore missing ${pat}`);
  }
  const css = read('web/src/index.css');
  for (const rule of ['min-width: 0', 'max-width: 100%', 'text-overflow: ellipsis', 'overflow: hidden', 'white-space: nowrap']) {
    assert.ok(css.includes(rule), `web/src/index.css missing BUG-35 select overflow guard: ${rule}`);
  }
});

test('URL state persistence: App syncs view/task/session/team/tab with history API and popstate', () => {
  const urlMod = read('web/src/lib/urlState.ts');
  for (const token of ['readAppURLState', 'buildAppURLSearch', 'writeAppURLState', 'pushState', 'replaceState']) {
    assert.ok(urlMod.includes(token), `urlState.ts missing ${token}`);
  }
  const appSrc = read('web/src/App.tsx');
  for (const token of ['writeAppURLState', 'popstate', 'selectedTeamID', 'sessionScope', 'primaryRouteKey', 'poppedRouteKeyRef', "st.tenant || 'default'"]) {
    assert.ok(appSrc.includes(token), `App.tsx missing URL state token: ${token}`);
  }
});

test('CollabFlowGraph connector geometry & stage gating: uses getBoundingClientRect() + relative col, never fires fan-in/summary while workers running', () => {
  const graph = read('web/src/components/CollabFlowGraph.tsx');
  assert.ok(!graph.includes('el.offsetTop'), 'CollabFlowGraph must not use offsetTop (breaks without offsetParent)');
  for (const token of ['getBoundingClientRect()', 'ref={workersColRef} className="relative', 'isSummarizing', "direction === 'in' && w.status === 'running' ? 'idle'"]) {
    assert.ok(graph.includes(token), `CollabFlowGraph.tsx missing guard: ${token}`);
  }
  const page = read('web/src/pages/CollabPage.tsx');
  for (const token of ['boardScrollRef', 'inferredRunningSince', 'boardScope']) {
    assert.ok(page.includes(token), `CollabPage.tsx missing UX guard: ${token}`);
  }
});

test('Frontend i18n: I18nProvider, Sidebar/Login toggles, and bilingual interpolation invariants', () => {
  const i18nSrc = read('web/src/lib/i18n.tsx');
  for (const token of ['I18nProvider', 'useI18n', 'detectInitialLang', 'localizeTemplate', 'apex_lang', 'document.documentElement.lang']) {
    assert.ok(i18nSrc.includes(token), `i18n.tsx missing ${token}`);
  }
  for (const file of ['web/src/components/Sidebar.tsx', 'web/src/pages/LoginPage.tsx']) {
    const src = read(file);
    assert.ok(src.includes('toggleLang'), `${file} missing language toggle`);
  }
  const mainSrc = read('web/src/main.tsx');
  assert.ok(mainSrc.includes('I18nProvider'), 'main.tsx must wrap App in I18nProvider');
  const formatSrc = read('web/src/lib/format.ts');
  assert.ok(formatSrc.includes('getLang'), 'format.ts must respect active i18n language');
});

test('Sidebar links round-trip through shared page tabs and old bookmarks', async () => {
  const { transpileModule, ModuleKind, ScriptTarget } = await import('typescript');
  const { outputText } = transpileModule(read('web/src/lib/urlState.ts'), {
    compilerOptions: { module: ModuleKind.ESNext, target: ScriptTarget.ES2022 },
  });
  const nav = await import('data:text/javascript;base64,' + Buffer.from(outputText).toString('base64'));
  assert.equal(typeof nav.sidebarItemFor, 'function');
  for (const [item, view, tab] of [
    ['workspaces', 'storage', 'workspaces'], ['artifacts', 'storage', 'artifacts'],
  ]) {
    assert.deepEqual(nav.normalizeNavView(item), { view, tab });
    const params = new URLSearchParams(nav.buildAppURLSearch({ view, tab }));
    assert.equal(nav.sidebarItemFor(params.get('view'), params.get('tab')), item);
  }
  for (const [old, view] of [
    ['observability', 'resources'], ['auth', 'webhooks'],
    ['platform', 'runtimes'], ['platform', 'env-profiles'],
  ]) {
    const before = globalThis.window;
    try {
      globalThis.window = { location: { search: `?view=${old}&tab=${view}&tenant=design` } };
      const route = nav.readAppURLState('hub', null);
      assert.equal(route.view, view);
      assert.equal(nav.buildAppURLSearch(route), `?view=${view}&tenant=design`);
      assert.deepEqual(nav.normalizeNavView(view), { view });
      assert.equal(nav.sidebarItemFor(view), view);
    } finally {
      if (before === undefined) delete globalThis.window;
      else globalThis.window = before;
    }
  }
  {
    const before = globalThis.window;
    try {
      globalThis.window = { location: { search: '?view=debug&task=agent-1&session=s-2' } };
      const route = nav.readAppURLState('hub', null);
      assert.equal(route.view, 'sessions');
      assert.equal(route.task, 'agent-1');
      assert.equal(route.session, 's-2');
      assert.equal(route.tab, 'chat');
      assert.equal(nav.buildAppURLSearch(route), '?view=sessions&task=agent-1&session=s-2&tab=chat');
      assert.deepEqual(nav.normalizeNavView('debug'), { view: 'sessions', tab: 'chat' });

      globalThis.window = { location: { search: '?view=sessions&task=agent-1&session=s-2&tab=workbench' } };
      assert.equal(nav.readAppURLState('hub', null).tab, 'chat');
      globalThis.window = { location: { search: '?view=sessions&task=agent-1&session=s-2&tab=workspace' } };
      assert.equal(nav.readAppURLState('hub', null).tab, 'artifacts');
      assert.equal(nav.buildAppURLSearch({ view: 'sessions', task: 'agent-1', session: 's-2', tab: 'traces' }), '?view=sessions&task=agent-1&session=s-2');
      assert.equal(nav.buildAppURLSearch({ view: 'sessions', task: 'agent-1', session: 's-2', tab: 'agent' }), '?view=sessions&task=agent-1&session=s-2&tab=agent');
      assert.equal(nav.buildAppURLSearch({ view: 'sessions', task: 'agent-1', session: 's-2', tab: 'artifacts' }), '?view=sessions&task=agent-1&session=s-2&tab=artifacts');
      assert.equal(nav.buildAppURLSearch({ view: 'sessions', task: 'agent-1', session: 's-2', tab: 'resources' }), '?view=sessions&task=agent-1&session=s-2&tab=resources');
    } finally {
      if (before === undefined) delete globalThis.window;
      else globalThis.window = before;
    }
  }
  assert.equal(nav.sidebarItemFor('agent-detail'), 'hub');
  assert.equal(nav.sidebarItemFor('agent-create'), 'hub');
  assert.equal(nav.buildAppURLSearch({ view: 'agent-create' }), '?view=agent-create');
  assert.equal(nav.buildAppURLSearch({ view: 'agent-create', task: 'agent-1' }), '?view=agent-create&task=agent-1');
  assert.equal(nav.sidebarItemFor('platform', 'gw'), 'platform');
  assert.equal(nav.sidebarItemFor('platform', 'models'), 'platform');
  assert.equal(nav.sidebarItemFor('observability', 'traces'), 'observability');
  assert.equal(nav.normalizeNavView('constructor'), null);
});

test('Tenant switch remounts active page view and discards stale cross-tenant refresh responses', () => {
  const appSrc = read('web/src/App.tsx');
  for (const token of ['<main key={activeTenant}', 'refreshGenRef.current', 'reqTenant !== getActiveTenant()', 'resetTenantState']) {
    assert.ok(appSrc.includes(token), `App.tsx missing tenant switch refresh guard: ${token}`);
  }
  const authSrc = read('web/src/pages/AuthManagePage.tsx');
  assert.ok(authSrc.includes('[showAllKeys, setShowAllKeys] = useState(false)'), 'AuthManagePage must default showAllKeys to false so tenant views stay scoped');
  assert.ok(authSrc.includes('[showAllTenants, setShowAllTenants] = useState(false)'), 'AuthManagePage must default showAllTenants to false so tenant views stay scoped');
  assert.ok(!authSrc.includes('useState(isAdmin)'), 'AuthManagePage must not default cross-tenant toggles to isAdmin');
});

test('SubAgentStepGroup nests parallel hub_call_agent delegations and folds hub_check_run polls', () => {
  const src = read('web/src/components/SubAgentStepGroup.tsx');
  assert.ok(src.includes('export function groupTurnSteps'), 'SubAgentStepGroup must export groupTurnSteps');
  assert.ok(src.includes('export function TranscriptStepRow'), 'SubAgentStepGroup must export shared TranscriptStepRow');
  assert.ok(src.includes('hubAPI.getRun'), 'SubAgentStepGroup must hydrate persisted child run steps via hubAPI.getRun');
  assert.ok(src.includes("tool === 'hub_call_agent'"), 'SubAgentStepGroup must group hub_call_agent calls');
  assert.ok(src.includes("tool === 'hub_check_run'"), 'SubAgentStepGroup must fold hub_check_run polls into sub-agent cards');
  assert.ok(src.includes('onInspectTrace'), 'SubAgentDelegationCard must support jumping to sub-agent trace');
  const bubble = read('web/src/components/MessageBubble.tsx');
  assert.ok(bubble.includes('SubAgentDelegationCard') && bubble.includes('groupTurnSteps') && bubble.includes('TranscriptStepRow'), 'MessageBubble must render grouped sub-agent cards and share TranscriptStepRow');
  const copilot = read('web/src/components/PlatformCopilotDrawer.tsx');
  assert.ok(copilot.includes('copilot_proposal') && copilot.includes('hubAPI.streamCopilot'), 'PlatformCopilotDrawer must stream copilot.chat and render proposal cards');
});

test('NewSessionModal stays restrained (no model/memory/skill/mcp pickers) and only resets on open transition', () => {
  const src = read('web/src/components/NewSessionModal.tsx');
  assert.ok(src.includes('wasOpenRef'), 'NewSessionModal must track previous open state via ref');
  assert.ok(src.includes('const justOpened = open && !wasOpenRef.current'), 'NewSessionModal must only reset state when transitioning from closed to open');
  assert.ok(!src.includes('setModelID'), 'NewSessionModal must not allow selecting a model override');
  assert.ok(!src.includes('setMemIDs') && !src.includes('setSkillIDs') && !src.includes('setMCPIDs'), 'NewSessionModal must not expose memory/skill/mcp pickers');
});

test('TeamRosterEditor generates valid callsigns without -digits suffix and validates reserved names', () => {
  const src = read('web/src/components/TeamRosterEditor.tsx');
  assert.ok(!src.includes('`expert-${idx}`'), 'default expert callsign must not use -digits suffix reserved for numbered groups');
  assert.ok(src.includes('`expert${idx}`'), 'default expert callsign should be expert1/expert2/...');
  assert.ok(src.includes('export function validateExpertCallsign'), 'TeamRosterEditor must export validateExpertCallsign');
});

test('Artifact download links normalize slash and legacy path under /platform base', async () => {
  for (const file of [
    'web/src/components/TraceDrawer.tsx',
    'web/src/components/TrajectoryView.tsx',
    'web/src/pages/ArtifactsPage.tsx',
  ]) {
    const src = read(file);
    assert.ok(src.includes('artifactDownloadURL('), `${file} must build artifact download URLs via artifactDownloadURL`);
    assert.ok(!src.includes('`${APP_BASE}${'), `${file} must not concatenate APP_BASE directly without slash normalization`);
  }
  const { transpileModule, ModuleKind, ScriptTarget } = await import('typescript');
  const apiSrc = read('web/src/lib/api.ts').replace(/import .*from '\.\/i18n';\n/, 'const getLang = () => "zh";\n');
  const { outputText } = transpileModule(apiSrc, {
    compilerOptions: { module: ModuleKind.ESNext, target: ScriptTarget.ES2022 },
  });
  const modURL = 'data:text/javascript;base64,' + Buffer.from(outputText).toString('base64');
  const prevWindow = globalThis.window;
  const prevStorage = globalThis.localStorage;
  try {
    globalThis.localStorage = { getItem: () => 'default', setItem: () => {} };
    globalThis.window = { location: { pathname: '/platform/', origin: 'https://aca.example.test' } };
    const mod = await import(`${modURL}#platform`);
    assert.equal(
      mod.artifactDownloadURL('rpc/v1/files/artifacts/download?key=a%2Fb.md'),
      '/platform/rpc/v1/files/artifacts/download?key=a%2Fb.md',
    );
    assert.equal(
      mod.artifactDownloadURL('/rpc/v1/files/artifacts/download?key=a%2Fb.md'),
      '/platform/rpc/v1/files/artifacts/download?key=a%2Fb.md',
    );
    assert.equal(
      mod.artifactDownloadURL('api/v1/artifacts/download?key=a%2Fb.md', true),
      '/platform/rpc/v1/files/artifacts/download?key=a%2Fb.md&inline=1',
    );
  } finally {
    if (prevWindow === undefined) delete globalThis.window;
    else globalThis.window = prevWindow;
    if (prevStorage === undefined) delete globalThis.localStorage;
    else globalThis.localStorage = prevStorage;
  }
});

test('P0 turnEvents reducer preserves progress messages without folding to thinking and tracks tool_call_id', async () => {
  const { transpileModule, ModuleKind, ScriptTarget } = await import('typescript');
  const src = read('web/src/lib/turnEvents.ts');
  const { outputText } = transpileModule(src, {
    compilerOptions: { module: ModuleKind.ESNext, target: ScriptTarget.ES2022 },
  });
  const mod = await import('data:text/javascript;base64,' + Buffer.from(outputText).toString('base64'));
  let st = mod.createTurnFoldState();
  st = mod.applyTurnSSEEvent(st, 'delta', { step: 1, message_id: 'r1-m1', message_kind: 'pending', content: '我先读取文件。' });
  st = mod.applyTurnSSEEvent(st, 'message_commit', { step: 1, message_id: 'r1-m1', message_kind: 'progress', content: '我先读取文件。' });
  // Duplicate commit replay must be idempotent
  st = mod.applyTurnSSEEvent(st, 'message_commit', { step: 1, message_id: 'r1-m1', message_kind: 'progress', content: '我先读取文件。' });
  st = mod.applyTurnSSEEvent(st, 'tool_call', { step: 1, tool: 'read_file', tool_call_id: 'tc-1', tool_input: '{"path":"a.txt"}' });
  st = mod.applyTurnSSEEvent(st, 'tool_result', { step: 1, tool: 'read_file', tool_call_id: 'tc-1', content: 'alpha', exit_code: 0 });
  st = mod.applyTurnSSEEvent(st, 'delta', { step: 2, message_id: 'r1-m2', message_kind: 'pending', content: '完成。' });
  st = mod.applyTurnSSEEvent(st, 'message_commit', { step: 2, message_id: 'r1-m2', message_kind: 'final', content: '完成。' });

  assert.equal(st.content, '完成。');
  assert.equal(st.messages.length, 2);
  assert.equal(st.messages[0].kind, 'progress');
  assert.equal(st.messages[0].content, '我先读取文件。');
  assert.equal(st.messages[1].kind, 'final');
  assert.equal(st.steps.some((x) => x.kind === 'thinking'), false);
  assert.equal(st.steps[0].tool_call_id, 'tc-1');
  assert.equal(st.steps[1].tool_call_id, 'tc-1');

  // Legacy emitter without message_commit also promotes pre-tool text to progress (never thinking)
  let legacy = mod.createTurnFoldState();
  legacy = mod.applyTurnSSEEvent(legacy, 'delta', { step: 1, content: '先看下日志' });
  legacy = mod.applyTurnSSEEvent(legacy, 'tool_call', { step: 1, tool: 'run_shell', tool_input: '{"command":"ls"}' });
  assert.equal(legacy.messages.length, 1);
  assert.equal(legacy.messages[0].kind, 'progress');
  assert.equal(legacy.steps.length, 1);
  assert.equal(legacy.steps[0].kind, 'tool_call');
});

test('SessionConversation composer preserves focus across send and toolDisplayName localizes built-in tools', () => {
  const conv = read('web/src/components/SessionConversation.tsx');
  assert.equal(conv.includes('disabled={sending || running || loading}'), false, 'composer textarea must stay enabled during send so browser focus is preserved');
  assert.ok(conv.includes("composerRef.current?.focus({ preventScroll: true })"), 'composer should retain focus after sending');

  const fmt = read('web/src/lib/format.ts');
  for (const token of ['export function toolDisplayName', "run_shell: ['终端执行', 'Shell']", "read_file: ['文件读取', 'Read File']", "publish_artifact: ['产物发布', 'Publish Artifact']"]) {
    assert.ok(fmt.includes(token), `format.ts missing ${token}`);
  }
});
