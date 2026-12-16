# Apex TypeScript SDK

Zero-dependency TypeScript/JavaScript client for Apex REST & SSE APIs (Node 20+, Deno, Bun, edge, browsers).

## Quick Start

```ts
import { ApexClient, verifyWebhookSignature } from '@apex-agent/sdk';

const apex = new ApexClient({ baseUrl: 'http://127.0.0.1:30080', apiKey: process.env.APEX_API_KEY, tenantId: 'default' });
const res = await apex.invokeTask('my-agent', { message: 'Summarize repo', session_id: 'chat-1' }, { endUserId: 'user_42', traceId: 'trc-1' });
for await (const ev of apex.streamChat('my-agent', { message: 'Draft tests', session_id: 'chat-1' }, { endUserId: 'user_42' })) {
  if (ev.event === 'delta') process.stdout.write(ev.content ?? '');
}
const stats = await apex.getRunStats({ end_user_id: 'user_42', range: '7d' });
const ok = await verifyWebhookSignature(process.env.WEBHOOK_SECRET!, req.headers['x-apex-timestamp'], rawBody, req.headers['x-apex-signature-256']);
```

## Build & Test

`npm run build && npm test`
