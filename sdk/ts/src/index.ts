import { ApexClient } from './client.js';
import { SandboxClient } from './sandbox.js';
import type { ApexClientOptions } from './types.js';

export { ApexClient, ApexError, verifyWebhookSignature } from './client.js';
export { SandboxClient } from './sandbox.js';
export type * from './sandbox.js';
export type * from './types.js';

/** Creates a standalone SandboxClient without needing to interact with Agent APIs. */
export function createSandboxClient(options: ApexClientOptions): SandboxClient {
  return new SandboxClient(new ApexClient(options));
}
