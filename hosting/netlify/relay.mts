import { timingSafeEqual } from 'node:crypto';
import { z } from 'zod';

const Body = z.object({ query: z.string().min(1).max(100_000), variables: z.record(z.string(), z.unknown()).default({}) }).strict();
const headers = { 'Cache-Control': 'no-store', 'Content-Type': 'application/json', 'X-Content-Type-Options': 'nosniff' };
const error = (status: number, message: string) => Response.json({ error: message }, { status, headers });
export function createRelay(get: (name: string) => string | undefined, upstream: typeof fetch = (...args) => fetch(...args)) {
  return async (request: Request): Promise<Response> => {
    const expected = get('ANILIST_RELAY_KEY'), token = get('ANILIST_ACCESS_TOKEN');
    if (!expected || expected.length < 43 || !token) return error(503, 'Server setup is incomplete.');
    if (new URL(request.url).search || request.headers.has('origin')) return error(403, 'Only authenticated server requests are accepted.');
    const supplied = request.headers.get('authorization')?.match(/^Bearer (\S+)$/)?.[1] || '';
    const a = Buffer.from(supplied), b = Buffer.from(expected);
    if (a.length !== b.length || !timingSafeEqual(a, b)) return error(401, 'Authentication required.');
    if (request.method !== 'POST') return error(405, 'POST required.');
    if (!request.headers.get('content-type')?.startsWith('application/json')) return error(415, 'JSON required.');
    try {
      const reader = request.body?.getReader();
      if (!reader) return error(400, 'Missing JSON body.');
      const chunks: Uint8Array[] = []; let size = 0;
      for (;;) {
        const next = await reader.read(); if (next.done) break;
        size += next.value.byteLength;
        if (size > 262144) { await reader.cancel(); return error(413, 'Request too large.'); }
        chunks.push(next.value);
      }
      const parsed = Body.safeParse(JSON.parse(Buffer.concat(chunks).toString('utf8')));
      if (!parsed.success || !/^\s*(query (Profile|AnimeStatistics|Library|Search|Details)\b|mutation (Save|Remove)\b)/.test(parsed.data.query)) return error(400, 'Unsupported AniList operation.');
      const response = await upstream('https://graphql.anilist.co', {
        method: 'POST', headers: { Authorization: `Bearer ${token}`, 'Content-Type': 'application/json', Accept: 'application/json', 'User-Agent': 'AniListManagerMCP/1.0 (+https://github.com/nochinsky/anilist-manager-mcp)' },
        body: JSON.stringify(parsed.data), redirect: 'manual', signal: AbortSignal.timeout(20_000)
      });
      if (response.status >= 300 && response.status < 400) return error(502, 'Upstream redirects are prohibited.');
      const forwarded = new Headers(headers);
      for (const name of ['Retry-After', 'X-RateLimit-Limit', 'X-RateLimit-Remaining', 'X-RateLimit-Reset']) {
        const value = response.headers.get(name); if (value) forwarded.set(name, value);
      }
      return new Response(response.body, { status: response.status, headers: forwarded });
    } catch { return error(502, 'AniList response unavailable. Check the entry before retrying a write.'); }
  };
}
