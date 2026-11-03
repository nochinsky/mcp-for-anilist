import { afterEach, beforeEach, describe, expect, it } from 'vitest';
import { createServer, request, type Server } from 'node:http';
import { createHash } from 'node:crypto';
import { Client } from '@modelcontextprotocol/sdk/client/index.js';
import { StreamableHTTPClientTransport } from '@modelcontextprotocol/sdk/client/streamableHttp.js';
import { createApp } from '../src/app.js';
import { loadConfig, CHATGPT_CALLBACK } from '../src/config.js';
import { AniListClient } from '../src/anilist/client.js';
import { AniListService } from '../src/anilist/service.js';
import { CLIENT_ID } from '../src/security/oauth.js';
import { apiMock, memoryStore, secrets, media, entry } from './helpers.js';

let http: Server, base: string, runtime: Awaited<ReturnType<typeof createApp>>, mock: ReturnType<typeof apiMock>;
const clients: Client[] = [];
beforeEach(async () => {
  http = createServer();
  await new Promise<void>(resolve => http.listen(0, '127.0.0.1', resolve));
  base = `http://127.0.0.1:${(http.address() as { port: number }).port}`;
  mock = apiMock();
  const store = memoryStore(secrets());
  runtime = await createApp(loadConfig({ PUBLIC_URL: base }), store, new AniListService(new AniListClient(store, mock.fetcher, async () => {})));
  http.on('request', runtime.app);
});
afterEach(async () => { await Promise.all(clients.splice(0).map(c => c.close())); http.closeAllConnections(); await new Promise<void>(resolve => http.close(() => resolve())); });
const getCookies = (r: Response) => r.headers.getSetCookie().map(v => v.split(';')[0]).join('; ');
async function formReview(path: string, login = 'test-login-key') {
  const page = await fetch(new URL(path, base));
  // HTML navigation POSTs suppress Origin under no-referrer. The forms must
  // preserve their own origin while keeping cross-origin callbacks referrer-free.
  expect(page.headers.get('referrer-policy')).toBe('same-origin');
  const text = await page.text();
  const csrf = /name="csrf" value="([^"]+)"/.exec(text)?.[1] || '';
  const cookie = getCookies(page);
  const reviewed = await fetch(new URL(path, base), { method: 'POST', headers: { 'Content-Type': 'application/x-www-form-urlencoded', Cookie: cookie, Origin: base }, body: new URLSearchParams({ csrf, action: 'review', key: login }), redirect: 'manual' });
  return { reviewed, csrf, cookie: `${cookie}; ${getCookies(reviewed)}` };
}
async function approve(path: string) {
  const review = await formReview(path);
  expect(review.reviewed.status).toBe(200);
  return fetch(new URL(path, base), { method: 'POST', headers: { 'Content-Type': 'application/x-www-form-urlencoded', Cookie: review.cookie, Origin: base }, body: new URLSearchParams({ csrf: review.csrf, action: 'approve' }), redirect: 'manual' });
}
async function authorizationCode() {
  const verifier = 'a'.repeat(43);
  const challenge = createHash('sha256').update(verifier).digest('base64url');
  const params = new URLSearchParams({ client_id: CLIENT_ID, redirect_uri: CHATGPT_CALLBACK, response_type: 'code', code_challenge: challenge, code_challenge_method: 'S256', scope: 'anilist:read anilist:write', state: 'test-state', resource: `${base}/mcp` });
  const response = await fetch(`${base}/authorize?${params}`, { redirect: 'manual' });
  expect(response.status).toBe(303);
  const loginPath = response.headers.get('location')!;
  const result = await approve(loginPath);
  expect(result.status).toBe(303);
  const redirect = new URL(result.headers.get('location')!);
  expect(redirect.origin + redirect.pathname).toBe(CHATGPT_CALLBACK);
  expect(redirect.searchParams.get('state')).toBe('test-state');
  expect(redirect.searchParams.get('iss')).toBe(`${base}/`);
  return { code: redirect.searchParams.get('code')!, verifier };
}
async function exchange(code: string, verifier: string, resource = `${base}/mcp`) {
  return fetch(`${base}/token`, { method: 'POST', headers: { 'Content-Type': 'application/x-www-form-urlencoded' }, body: new URLSearchParams({ grant_type: 'authorization_code', client_id: CLIENT_ID, client_secret: 'test-client-secret', code, code_verifier: verifier, redirect_uri: CHATGPT_CALLBACK, resource }) });
}
async function connect() {
  const c = await authorizationCode();
  const response = await exchange(c.code, c.verifier);
  expect(response.status).toBe(200);
  const tokens = await response.json();
  const client = new Client({ name: 'integration-test', version: '1.0.0' });
  clients.push(client);
  await client.connect(new StreamableHTTPClientTransport(new URL(`${base}/mcp`), { requestInit: { headers: { Authorization: `Bearer ${tokens.access_token}` } } }));
  return { client, tokens };
}
const payload = (result: Awaited<ReturnType<Client['callTool']>>) => JSON.parse((result.content as { text: string }[])[0]!.text);

describe('authenticated Streamable HTTP', () => {
  it('rejects anonymous reads and writes and advertises OAuth discovery', async () => {
    for (const method of ['GET', 'POST', 'DELETE']) {
      const r = await fetch(`${base}/mcp`, { method, ...(method === 'POST' ? { headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ jsonrpc: '2.0', id: 1, method: 'tools/call', params: { name: 'remove_list_entry', arguments: { type: 'ANIME', media_id: 1 } } }) } : {}) });
      expect(r.status).toBe(401);
      expect(r.headers.get('www-authenticate')).toContain('resource_metadata');
    }
    const metadata = await (await fetch(`${base}/.well-known/oauth-protected-resource/mcp`)).json();
    expect(metadata.resource).toBe(`${base}/mcp`);
    const authMetadata = await (await fetch(`${base}/.well-known/oauth-authorization-server`)).json();
    expect(authMetadata.code_challenge_methods_supported).toEqual(['S256']);
    expect(authMetadata.authorization_response_iss_parameter_supported).toBe(true);
    expect(mock.requests).toHaveLength(0);
  });
  it('rejects hostile Host, Origin, token in URL and bearer token', async () => {
    // Native fetch normalizes Host. Use a raw HTTP request to exercise rebinding protection.
    const status = await new Promise<number | undefined>((resolve, reject) => {
      const req = request(`${base}/health`, { headers: { Host: 'evil.test' } }, res => { res.resume(); resolve(res.statusCode); });
      req.on('error', reject); req.end();
    });
    expect(status).toBe(403);
    expect((await fetch(`${base}/mcp`, { headers: { Origin: 'https://evil.test' } })).status).toBe(403);
    expect((await fetch(`${base}/mcp`, { method: 'POST', headers: { Origin: 'null', Referer: `${base}/login/example` } })).status).toBe(403);
    expect((await fetch(`${base}/mcp?access_token=secret`)).status).toBe(400);
    expect((await fetch(`${base}/mcp`, { headers: { Authorization: 'Bearer wrong' } })).status).toBe(401);
  });
  it('rejects unregistered redirects, missing PKCE and wrong resource', async () => {
    const p = new URLSearchParams({ client_id: CLIENT_ID, redirect_uri: 'https://evil.test/callback', response_type: 'code' });
    expect((await fetch(`${base}/authorize?${p}`, { redirect: 'manual' })).status).toBe(400);
    p.set('redirect_uri', CHATGPT_CALLBACK);
    const badPkce = await fetch(`${base}/authorize?${p}`, { redirect: 'manual' });
    const badRedirect = new URL(badPkce.headers.get('location')!);
    expect(badRedirect.searchParams.get('error')).toBeTruthy();
    expect(badRedirect.searchParams.get('iss')).toBe(`${base}/`);
    p.set('code_challenge', 'a'.repeat(43)); p.set('code_challenge_method', 'S256'); p.set('resource', 'https://evil.test/mcp');
    const wrongResource = await fetch(`${base}/authorize?${p}`, { redirect: 'manual' });
    expect(new URL(wrongResource.headers.get('location')!).searchParams.get('error')).toBe('invalid_target');
  });
  it('checks PKCE, audience and single-use codes', async () => {
    const { code, verifier } = await authorizationCode();
    expect((await exchange(code, 'b'.repeat(43))).status).toBe(400);
    expect((await exchange(code, verifier, 'https://evil.test/mcp')).status).toBe(400);
    expect((await exchange(code, verifier)).status).toBe(200);
    expect((await exchange(code, verifier)).status).toBe(400);
  });
  it('refreshes with rotation and revokes credentials', async () => {
    const { tokens } = await connect();
    const refresh = async () => fetch(`${base}/token`, { method: 'POST', headers: { 'Content-Type': 'application/x-www-form-urlencoded' }, body: new URLSearchParams({ grant_type: 'refresh_token', client_id: CLIENT_ID, client_secret: 'test-client-secret', refresh_token: tokens.refresh_token, resource: `${base}/mcp` }) });
    const next = await refresh(); expect(next.status).toBe(200);
    const rotated = await next.json();
    expect((await refresh()).status).toBe(400);
    expect((await fetch(`${base}/mcp`, { headers: { Authorization: `Bearer ${tokens.access_token}` } })).status).toBe(401);
    await fetch(`${base}/revoke`, { method: 'POST', headers: { 'Content-Type': 'application/x-www-form-urlencoded' }, body: new URLSearchParams({ client_id: CLIENT_ID, client_secret: 'test-client-secret', token: rotated.access_token }) });
    expect((await fetch(`${base}/mcp`, { headers: { Authorization: `Bearer ${rotated.access_token}` } })).status).toBe(401);
  });
  it('discovers exactly 19 tools and calls all nine reads through the real SDK client', async () => {
    const { client } = await connect();
    const tools = await client.listTools();
    expect(tools.tools).toHaveLength(19);
    expect(tools.tools.filter(t => t.annotations?.readOnlyHint)).toHaveLength(9);
    const reads: [string, Record<string, unknown>][] = [
      ['get_my_anilist_profile', {}], ['get_my_anime_list', {}], ['get_my_manga_list', {}], ['get_currently_watching', { include_repeating: true }],
      ['search_anime', { query: 'Example' }], ['search_manga', { genre: 'Drama' }], ['get_anime_details', { media_id: 1 }], ['get_manga_details', { media_id: 1 }], ['get_my_anime_statistics', {}]
    ];
    for (const [name, args] of reads) {
      const r = await client.callTool({ name, arguments: args });
      expect(r.isError, `${name} should succeed`).not.toBe(true);
      expect(r.structuredContent).toBeTruthy();
    }
    expect(mock.requests.some(r => r.query.startsWith('mutation'))).toBe(false);
  });
  it('rejects invalid MCP inputs and preserves required status/patch validation', async () => {
    const { client } = await connect();
    for (const [name, args] of [
      ['update_anime_progress', { media_id: 1, progress: -1 }], ['update_anime_status', { media_id: 1, status: 'WATCHING' }],
      ['update_list_entry', { type: 'ANIME', media_id: 1, changes: {} }], ['get_anime_details', { media_id: 1, unrequested: 'field' }]
    ] as [string, Record<string, unknown>][]) {
      expect((await client.callTool({ name, arguments: args })).isError).toBe(true);
    }
    expect(mock.requests).toHaveLength(0);
  });
  it('reports bulk partial success and stops without executing remaining entries', async () => {
    // Use a separate mocked service so three distinct owned media can be preflighted.
    const store = memoryStore(secrets());
    let writes = 0;
    const f: typeof fetch = async (_input, init) => {
      const { query, variables } = JSON.parse(String(init?.body));
      if (query.startsWith('mutation')) {
        writes++;
        if (writes === 2) return Response.json({ errors: [{ status: 500 }] }, { status: 500 });
        return Response.json({ data: { SaveMediaListEntry: { ...entry, id: variables.id, progress: variables.progress } } });
      }
      if (query.includes('query Profile')) return Response.json({ data: { Viewer: { id: 42, name: 'Test', mediaListOptions: { scoreFormat: 'POINT_10_DECIMAL' } } } });
      return Response.json({ data: { Media: { ...media, id: variables.id, mediaListEntry: { ...entry, id: variables.id + 100, mediaId: variables.id } } } });
    };
    const replacement = await createApp(loadConfig({ PUBLIC_URL: base }), store, new AniListService(new AniListClient(store, f, async () => {})));
    http.removeAllListeners('request'); http.on('request', replacement.app); runtime = replacement;
    const { client } = await connect();
    const args = { entries: [1, 2, 3].map(id => ({ type: 'ANIME', media_id: id, changes: { progress: 4 } })) };
    const p = payload(await client.callTool({ name: 'bulk_update_entries', arguments: args }));
    expect(writes).toBe(0);
    await approve(p.approval_url);
    const result = payload(await client.callTool({ name: 'bulk_update_entries', arguments: { ...args, confirmation_id: p.confirmation_id } }));
    expect(result.completed).toBe(false); expect(result.atomic).toBe(false);
    expect(result.results).toHaveLength(1); expect(result.failed.media_id).toBe(2);
    expect(result.skipped_media_ids).toEqual([3]); expect(writes).toBe(2);
  });
  it('refuses duplicate bulk IDs before contacting AniList', async () => {
    const { client } = await connect();
    const e = { type: 'ANIME', media_id: 1, changes: { progress: 4 } };
    const r = await client.callTool({ name: 'bulk_update_entries', arguments: { entries: [e, e] } });
    expect(r.isError).toBe(true); expect(payload(r).code).toBe('DUPLICATE_ENTRY');
    expect(mock.requests).toHaveLength(0);
  });
  it.each([
    ['add_anime_to_list', { media_id: 1, status: 'PLANNING' }, true],
    ['add_manga_to_list', { media_id: 1, status: 'PLANNING' }, true],
    ['update_anime_progress', { media_id: 1, progress: 4 }, false],
    ['update_manga_progress', { media_id: 1, progress: 4 }, false],
    ['update_anime_status', { media_id: 1, status: 'COMPLETED' }, false],
    ['update_anime_score', { media_id: 1, score: 9.5 }, false],
    ['update_manga_score', { media_id: 1, score: 9.5 }, false],
    ['update_list_entry', { type: 'MANGA', media_id: 1, changes: { status: 'REPEATING', notes: 'Requested note' } }, false],
    ['remove_list_entry', { type: 'ANIME', media_id: 1 }, false],
    ['bulk_update_entries', { entries: [{ type: 'ANIME', media_id: 1, changes: { progress: 5 } }] }, false]
  ] as const)('previews and executes %s only after authenticated human browser approval', async (name, args, add) => {
    const { client } = await connect();
    if (add) mock.setMedia({ ...media, mediaListEntry: null });
    const preview = payload(await client.callTool({ name, arguments: args }));
    expect(preview.requires_confirmation).toBe(true);
    expect(mock.requests.some(r => r.query.startsWith('mutation'))).toBe(false);
    const refused = await client.callTool({ name, arguments: { ...args, confirmation_id: preview.confirmation_id } });
    expect(refused.isError).toBe(true);
    expect(payload(refused).code).toBe('CONFIRMATION_REQUIRED');
    const wrongLogin = await formReview(preview.approval_url, 'wrong-key');
    expect(wrongLogin.reviewed.status).toBe(403);
    const noCsrf = await fetch(preview.approval_url, { method: 'POST', headers: { 'Content-Type': 'application/x-www-form-urlencoded' }, body: new URLSearchParams({ action: 'approve', key: 'test-login-key' }) });
    expect(noCsrf.status).toBe(403);
    expect((await approve(preview.approval_url)).status).toBe(200);
    const executed = payload(await client.callTool({ name, arguments: { ...args, confirmation_id: preview.confirmation_id } }));
    expect(executed.completed).toBe(true);
    expect(mock.requests.filter(r => r.query.startsWith('mutation'))).toHaveLength(1);
    expect((await client.callTool({ name, arguments: { ...args, confirmation_id: preview.confirmation_id } })).isError).toBe(true);
  });
});
