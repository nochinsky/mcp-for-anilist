import { afterEach, describe, expect, it, vi } from 'vitest';
import { createRelay } from '../hosting/netlify/relay.mjs';
import { upstreamFetch } from '../cloud/upstream.js';
const key = 'r'.repeat(43), token = 'private-anilist-test-token';
const env: Record<string, string> = { ANILIST_RELAY_KEY: key, ANILIST_ACCESS_TOKEN: token };
const request = (options: RequestInit = {}, query = 'query Profile { Viewer { id } }') => new Request('https://backend.netlify.app/anilist', { method: 'POST', headers: { Authorization: `Bearer ${key}`, 'Content-Type': 'application/json' }, body: JSON.stringify({ query, variables: {} }), ...options });
afterEach(() => vi.unstubAllGlobals());
describe('private Netlify AniList backend', () => {
  it('fails closed without setup and rejects anonymous writes before reading the body', async () => {
    const api = vi.fn();
    expect((await createRelay(() => undefined, api)(request())).status).toBe(503);
    expect((await createRelay(name => env[name], api)(request({ headers: { 'Content-Type': 'application/json' } }, 'mutation Remove { DeleteMediaListEntry(id:1) { deleted } }'))).status).toBe(401);
    expect(api).not.toHaveBeenCalled();
  });
  it('rejects browser requests, unsupported operations and oversized bodies', async () => {
    const api = vi.fn(), handler = createRelay(name => env[name], api);
    expect((await handler(request({ headers: { Authorization: `Bearer ${key}`, Origin: 'https://evil.test', 'Content-Type': 'application/json' } }))).status).toBe(403);
    expect((await handler(request({}, 'query Other { User { id } }'))).status).toBe(400);
    expect((await handler(request({ body: JSON.stringify({ query: 'x'.repeat(270000) }) }))).status).toBe(413);
    expect(api).not.toHaveBeenCalled();
  });
  it('uses only the fixed AniList destination, private token and requested GraphQL arguments', async () => {
    const api = vi.fn(async () => Response.json({ data: { Viewer: { id: 42 } } }, { headers: { 'X-RateLimit-Remaining': '5', 'Retry-After': '10', 'Set-Cookie': 'never-forward' } }));
    const result = await createRelay(name => env[name], api)(request());
    expect(result.status).toBe(200);
    expect(result.headers.get('retry-after')).toBe('10');
    expect(result.headers.has('set-cookie')).toBe(false);
    const [url, init] = api.mock.calls[0] as unknown as [string, RequestInit];
    expect(url).toBe('https://graphql.anilist.co');
    expect((init.headers as Record<string,string>).Authorization).toBe(`Bearer ${token}`);
    expect(init.redirect).toBe('manual');
    expect(JSON.parse(String(init.body))).toEqual({ query: 'query Profile { Viewer { id } }', variables: {} });
  });
  it('never follows redirects or logs sensitive network errors', async () => {
    const redirect = createRelay(name => env[name], async () => new Response(null, { status: 302, headers: { Location: 'https://evil.test' } }));
    expect((await redirect(request())).status).toBe(502);
    const failure = createRelay(name => env[name], async () => { throw new Error(token); });
    const response = await failure(request());
    expect(response.status).toBe(502); expect(await response.text()).not.toContain(token);
  });
  it('replaces the upstream token with a separate backend key in cloud requests', async () => {
    const api = vi.fn(async () => Response.json({ data: {} })); vi.stubGlobal('fetch', api);
    const relay = upstreamFetch({ ANILIST_RELAY_URL: 'https://backend.netlify.app/anilist', ANILIST_RELAY_KEY: key });
    await relay('https://graphql.anilist.co', { method: 'POST', headers: { Authorization: `Bearer ${token}` }, body: '{}' });
    const [url, init] = api.mock.calls[0] as unknown as [URL, RequestInit];
    expect(url.href).toBe('https://backend.netlify.app/anilist');
    expect(JSON.stringify(init)).not.toContain(token);
    expect((init.headers as Record<string,string>).Authorization).toBe(`Bearer ${key}`);
    expect(init.redirect).toBe('manual');
    await expect(relay('https://evil.test', { method: 'POST' })).rejects.toThrow('Unsupported upstream');
    expect(() => upstreamFetch({ ANILIST_RELAY_URL: 'http://evil.test/anilist', ANILIST_RELAY_KEY: key })).toThrow('Invalid private');
  });
});
