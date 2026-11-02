import { vi } from 'vitest';
const realFetch = globalThis.fetch;
// A hard network guard: automatic tests cannot reach live AniList (even on mistakes).
vi.stubGlobal('fetch', (input: RequestInfo | URL, init?: RequestInit) => {
  const url = new URL(typeof input === 'string' ? input : input instanceof URL ? input.href : input.url);
  if (!['127.0.0.1', 'localhost'].includes(url.hostname)) throw new Error('Live network requests are forbidden in tests.');
  return realFetch(input, init);
});
