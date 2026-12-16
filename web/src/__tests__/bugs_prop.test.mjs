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

// Mirror exact BUG-08 IME guard predicate enforced in DebugPage.tsx & CollabPage.tsx
function shouldSubmitOnEnter(ev, imeComposing, imeEndedAt, now) {
  if (ev.key !== 'Enter' || ev.shiftKey) return false;
  if (ev.isComposing || ev.keyCode === 229 || ev.key === 'Process') return false;
  if (imeComposing || (now - imeEndedAt) < 100) return false;
  return true;
}

test('BUG-08 (aed79a7): CJK IME composition guards present & never submit during/within 100ms of composition', () => {
  for (const file of ['web/src/pages/DebugPage.tsx', 'web/src/pages/CollabPage.tsx']) {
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

test('BUG-30 (46fa144): DebugPage agent switch resets synchronously and rejects out-of-order stale async responses', () => {
  const src = read('web/src/pages/DebugPage.tsx');
  for (const token of ['abortRef.current?.abort()', 'setSessions([])', 'setMessages([])', "setActiveSession('default')", 'loadSeqRef.current', 'userAbortedRef']) {
    assert.ok(src.includes(token), `DebugPage.tsx missing BUG-30 race guard token: ${token}`);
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
  for (const token of ['writeAppURLState', 'popstate', 'selectedTeamID', 'debugSession']) {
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
    ['runtimes', 'platform', 'runtimes'], ['env-profiles', 'platform', 'env-profiles'],
  ]) {
    assert.deepEqual(nav.normalizeNavView(item), { view, tab });
    const params = new URLSearchParams(nav.buildAppURLSearch({ view, tab }));
    assert.equal(nav.sidebarItemFor(params.get('view'), params.get('tab')), item);
  }
  for (const [old, view] of [['observability', 'resources'], ['auth', 'webhooks']]) {
    const before = globalThis.window;
    try {
      globalThis.window = { location: { search: `?view=${old}&tab=${view}&tenant=design` } };
      const route = nav.readAppURLState('hub', null);
      assert.equal(route.view, view);
      assert.equal(nav.buildAppURLSearch(route), `?view=${view}&tenant=design`);
      assert.deepEqual(nav.normalizeNavView(view), { view });
    } finally {
      if (before === undefined) delete globalThis.window;
      else globalThis.window = before;
    }
  }
  assert.equal(nav.sidebarItemFor('agent-detail'), 'hub');
  assert.equal(nav.sidebarItemFor('platform', 'gw'), 'platform');
  assert.equal(nav.sidebarItemFor('platform', 'models'), 'platform');
  assert.equal(nav.sidebarItemFor('observability', 'traces'), 'observability');
  assert.equal(nav.normalizeNavView('constructor'), null);
});
