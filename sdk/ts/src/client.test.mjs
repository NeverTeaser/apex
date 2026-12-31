import assert from 'node:assert/strict';
import crypto from 'node:crypto';
import http from 'node:http';
import test from 'node:test';
import { ApexClient, ApexError, createSandboxClient, verifyWebhookSignature } from '../dist/index.js';

test('ApexClient sends end-user headers, invokes tasks, streams SSE, and verifies webhooks', async () => {
  const seen = {};
  const srv = http.createServer((req, res) => {
    seen.auth = req.headers['authorization'];
    seen.tenant = req.headers['x-tenant-id'];
    seen.endUser = req.headers['x-end-user-id'];
    seen.trace = req.headers['x-trace-id'];

    if (req.method === 'POST' && req.url === '/rpc/v1/agent.invoke') {
      res.writeHead(200, { 'Content-Type': 'application/json' });
      res.end(JSON.stringify({ ok: true, data: { task: 'coder', run_id: 'req-ts-1', session_id: 's1', end_user_id: 'alice', content: 'ok', status: 'completed', duration_ms: 100, runner: 'builtin-react', atespace: 'team-a', req_id: 'req-ts-1', steps: [], artifacts: [] } }));
      return;
    }
    if (req.method === 'POST' && req.url === '/rpc/v1/agent.invokeStream') {
      res.writeHead(200, { 'Content-Type': 'text/event-stream' });
      res.write('event: run_started\ndata: {"run_id":"req-ts-2","session_id":"s1"}\n\n');
      res.write('event: delta\ndata: {"type":"delta","content":"hi "}\n\n');
      res.write('event: delta\ndata: {"type":"delta","content":"ts"}\n\n');
      res.write('event: done\ndata: {"type":"done"}\n\n');
      res.end();
      return;
    }
    if (req.method === 'POST' && req.url === '/rpc/v1/run.stats') {
      res.writeHead(200, { 'Content-Type': 'application/json' });
      res.end(JSON.stringify({ ok: true, data: { atespace: 'team-a', end_user_id: 'alice', range: '7d', total_runs: 3, completed_runs: 3, failed_runs: 0, canceled_runs: 0, running_runs: 0, success_rate: 1, avg_duration_ms: 200, p50_duration_ms: 200, p95_duration_ms: 200, avg_first_token_ms: 50, input_tokens: 100, output_tokens: 50, total_tokens: 150, estimated_cost: 0.01, cost_currency: 'CNY' } }));
      return;
    }
    if (req.method === 'POST' && req.url === '/rpc/v1/approval.list') {
      res.writeHead(200, { 'Content-Type': 'application/json' });
      res.end(JSON.stringify({ ok: true, data: { approvals: [{ id: 'apr-ts-1', run_id: 'req-ts-1', atespace: 'team-a', task_name: 'coder', tool_name: 'run_shell', status: 'pending', created_at: '2026-12-16T00:00:00Z', expires_at: '2026-12-16T00:10:00Z' }] } }));
      return;
    }
    if (req.method === 'POST' && req.url === '/rpc/v1/approval.decide') {
      res.writeHead(200, { 'Content-Type': 'application/json' });
      res.end(JSON.stringify({ ok: true, data: { id: 'apr-ts-1', run_id: 'req-ts-1', atespace: 'team-a', task_name: 'coder', tool_name: 'run_shell', status: 'approved', decision_reason: 'lgtm', created_at: '2026-12-16T00:00:00Z', expires_at: '2026-12-16T00:10:00Z' } }));
      return;
    }
    res.writeHead(404, { 'Content-Type': 'application/json', 'X-Request-ID': 'req-404' });
    res.end(JSON.stringify({ ok: false, error: { code: 'not_found', message: 'not found' } }));
  });

  await new Promise((resolve) => srv.listen(0, '127.0.0.1', resolve));
  const { port } = srv.address();
  try {
    const client = new ApexClient({
      baseUrl: `http://127.0.0.1:${port}`,
      apiKey: 'axk_ts_key',
      tenantId: 'team-a',
    });

    const invokeRes = await client.invokeTask(
      'coder',
      { message: 'hello', session_id: 's1' },
      { endUserId: 'alice', traceId: 'trc-ts-1' },
    );
    assert.equal(invokeRes.content, 'ok');
    assert.equal(invokeRes.end_user_id, 'alice');
    assert.equal(seen.auth, 'Bearer axk_ts_key');
    assert.equal(seen.tenant, 'team-a');
    assert.equal(seen.endUser, 'alice');
    assert.equal(seen.trace, 'trc-ts-1');

    let text = '';
    let runId = '';
    for await (const ev of client.streamChat('coder', { message: 'stream' }, { endUserId: 'alice' })) {
      if (ev.event === 'run_started') runId = ev.run_id ?? '';
      if (ev.event === 'delta') text += ev.content ?? '';
    }
    assert.equal(runId, 'req-ts-2');
    assert.equal(text, 'hi ts');

    const stats = await client.getRunStats({ end_user_id: 'alice', range: '7d' });
    assert.equal(stats.total_runs, 3);

    const approvals = await client.listApprovals({ status: 'pending' });
    assert.equal(approvals.length, 1);
    assert.equal(approvals[0].id, 'apr-ts-1');
    const decided = await client.decideApproval('apr-ts-1', true, 'lgtm');
    assert.equal(decided.status, 'approved');
    assert.equal(decided.decision_reason, 'lgtm');

    await assert.rejects(
      () => client.getTask('missing'),
      (err) => err instanceof ApexError && err.status === 404 && err.requestId === 'req-404',
    );

    const secret = 'whsec_demo';
    const ts = '1734000000';
    const rawBody = '{"event":"run.completed"}';
    const sig = 'sha256=' + crypto.createHmac('sha256', secret).update(`${ts}.${rawBody}`).digest('hex');
    assert.equal(await verifyWebhookSignature(secret, ts, rawBody, sig), true);
    assert.equal(await verifyWebhookSignature(secret, ts, rawBody, 'sha256=bad'), false);
  } finally {
    srv.close();
  }
});

test('SandboxClient executes commands, streams SSE, manages files and instances', async () => {
  const srv = http.createServer((req, res) => {
    if (req.method === 'POST' && req.url === '/rpc/v1/sandbox.exec') {
      res.writeHead(200, { 'Content-Type': 'application/json' });
      res.end(JSON.stringify({ ok: true, data: { exec_id: 'exec-ts-1', atespace: 'default', command: ['echo', 'hi'], status: 'succeeded', exit_code: 0, output: 'hi\n', duration_ms: 85, created_at: '2026-12-29T00:00:00Z', updated_at: '2026-12-29T00:00:00Z' } }));
      return;
    }
    if (req.method === 'POST' && req.url === '/rpc/v1/sandbox.stream') {
      res.writeHead(200, { 'Content-Type': 'text/event-stream' });
      res.write('event: output\ndata: {"type":"output","exec_id":"exec-ts-1","stream":"stdout","content":"chunk1","timestamp":"2026-12-30T00:00:00Z"}\n\n');
      res.write('event: done\ndata: {"type":"done","exec_id":"exec-ts-1","status":"succeeded","commit_status":"committed","committed_version":2,"artifacts":[{"key":"default/_sandbox/a.txt","filename":"a.txt"}],"timestamp":"2026-12-30T00:00:01Z"}\n\n');
      res.end();
      return;
    }
    if (req.method === 'POST' && req.url === '/rpc/v1/sandbox.instances') {
      res.writeHead(200, { 'Content-Type': 'application/json' });
      res.end(JSON.stringify({ ok: true, data: { instances: [{ task_name: 'sbx-ts-1', atespace: 'default', kind: 'standalone_warm', state: 'RUNNING', online: true, active_run: false, storage_key: 'u1' }] } }));
      return;
    }
    if (req.method === 'POST' && req.url === '/rpc/v1/sandbox.debugExec') {
      res.writeHead(200, { 'Content-Type': 'application/json' });
      res.end(JSON.stringify({ ok: true, data: { task_name: 'sbx-ts-1', exit_code: 0, output: 'ok', duration_ms: 12 } }));
      return;
    }
    if (req.method === 'POST' && req.url === '/rpc/v1/sandbox/files/upload') {
      res.writeHead(200, { 'Content-Type': 'application/json' });
      res.end(JSON.stringify({ ok: true, data: { file_ref: 'inp-ts-1', filename: 'a.txt', size: 2, sha256: 'abc', content_type: 'text/plain' } }));
      return;
    }
    if (req.method === 'POST' && req.url === '/rpc/v1/files.write') {
      res.writeHead(200, { 'Content-Type': 'application/json' });
      res.end(JSON.stringify({ ok: true, data: { storage_key: 'u1', version: 1, path: 'a.txt', size: 2, sha256: 'abc' } }));
      return;
    }
    if (req.method === 'POST' && req.url === '/rpc/v1/files.read') {
      res.writeHead(200, { 'Content-Type': 'application/json' });
      res.end(JSON.stringify({ ok: true, data: { storage_key: 'u1', version: 1, path: 'a.txt', size: 2, sha256: 'abc', encoding: 'utf8', content: 'hi' } }));
      return;
    }
    res.writeHead(404, { 'Content-Type': 'application/json' });
    res.end(JSON.stringify({ ok: false, error: { code: 'not_found', message: 'not found' } }));
  });

  await new Promise((resolve) => srv.listen(0, '127.0.0.1', resolve));
  const { port } = srv.address();
  try {
    const sb = createSandboxClient({ baseUrl: `http://127.0.0.1:${port}`, apiKey: 'kak_ts' });
    const exec = await sb.exec({ template: 'base', command: ['echo', 'hi'], wait_seconds: 10 });
    assert.equal(exec.exec_id, 'exec-ts-1');
    assert.equal(exec.duration_ms, 85);

    let out = '';
    let doneEv = null;
    for await (const ev of sb.stream('exec-ts-1')) {
      if (ev.event === 'output') {
        assert.equal(ev.exec_id, 'exec-ts-1');
        assert.equal(ev.stream, 'stdout');
        out += ev.content ?? '';
      }
      if (ev.event === 'done') doneEv = ev;
    }
    assert.equal(out, 'chunk1');
    assert.equal(doneEv?.status, 'succeeded');
    assert.equal(doneEv?.commit_status, 'committed');
    assert.equal(doneEv?.committed_version, 2);
    assert.equal(doneEv?.artifacts?.length, 1);

    const instances = await sb.listInstances();
    assert.equal(instances.length, 1);
    assert.equal(instances[0].task_name, 'sbx-ts-1');

    const dbg = await sb.debugExec({ task_name: 'sbx-ts-1', command: ['ls'] });
    assert.equal(dbg.exit_code, 0);

    const up = await sb.uploadInput(new Uint8Array([104, 105]), 'a.txt');
    assert.equal(up.file_ref, 'inp-ts-1');

    const wr = await sb.writeFile({ storage_key: 'u1', path: 'a.txt', content: 'hi' });
    assert.equal(wr.version, 1);
    const rd = await sb.readFile({ storage_id: 'stg-1', path: 'a.txt' });
    assert.equal(rd.content, 'hi');
  } finally {
    srv.close();
  }
});
