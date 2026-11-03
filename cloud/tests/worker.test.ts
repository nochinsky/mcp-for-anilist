import { env } from 'cloudflare:workers';
import { SELF, reset, abortAllDurableObjects, evictDurableObject, runInDurableObject } from 'cloudflare:test';
import { afterEach, beforeEach, describe, it, expect, vi } from 'vitest';
import { createHash } from 'node:crypto';
import { Client } from '@modelcontextprotocol/sdk/client/index.js';
import { StreamableHTTPClientTransport } from '@modelcontextprotocol/sdk/client/streamableHttp.js';
import { apiMock } from '../../tests/helpers.js';
import worker, { type Env } from '../worker.js';

const base = 'https://anilist.test', callback = 'https://chatgpt.com/connector_platform_oauth_redirect';
const bindings = env as unknown as Env;
const stub = () => bindings.OWNER.getByName('owner');
const restart = () => abortAllDurableObjects();
const state = () => runInDurableObject(stub(), async (_instance, ctx) => ctx.storage.get<any>('state'));
let mock: ReturnType<typeof apiMock>;
beforeEach(async () => { await reset(); mock = apiMock(); vi.stubGlobal('fetch', mock.fetcher); });
afterEach(async () => { await reset(); vi.unstubAllGlobals(); });
const fetchCloud = (url: string | URL | Request, init?: RequestInit) => SELF.fetch(url, init);
const cookies = (r: Response) => r.headers.getSetCookie().map(v => v.split(';')[0]).join('; ');
async function review(path: string) {
  const page = await fetchCloud(new URL(path, base));
  expect(page.status).toBe(200);
  expect(page.headers.get('referrer-policy')).toBe('same-origin');
  const csrf = /name="csrf" value="([^"]+)"/.exec(await page.text())![1]!;
  const cookie = cookies(page);
  const reviewed = await fetchCloud(new URL(path, base), { method: 'POST', headers: { 'content-type': 'application/x-www-form-urlencoded', Cookie: cookie, Origin: base }, body: new URLSearchParams({ csrf, action: 'review', key: 'test-owner-key' }), redirect: 'manual' });
  expect(reviewed.status).toBe(200);
  await reviewed.text();
  return { csrf, cookie: `${cookie}; ${cookies(reviewed)}` };
}
async function approve(path: string, session: Awaited<ReturnType<typeof review>>) {
  return fetchCloud(new URL(path, base), { method: 'POST', headers: { 'content-type': 'application/x-www-form-urlencoded', Cookie: session.cookie, Origin: base }, body: new URLSearchParams({ csrf: session.csrf, action: 'approve' }), redirect: 'manual' });
}
async function login(evict = false) {
  const verifier = 'a'.repeat(43), challenge = createHash('sha256').update(verifier).digest('base64url');
  const params = new URLSearchParams({ client_id: 'anilist-manager-chatgpt', redirect_uri: callback, response_type: 'code', code_challenge: challenge, code_challenge_method: 'S256', scope: 'anilist:read anilist:write', resource: `${base}/mcp`, state: 'state-test' });
  const start = await fetchCloud(`${base}/authorize?${params}`, { redirect: 'manual' });
  expect(start.status).toBe(303);
  const path = start.headers.get('location')!;
  await start.text();
  if (evict) await restart();
  const session = await review(path);
  if (evict) await restart();
  const approved = await approve(path, session);
  expect(approved.status).toBe(303);
  const redirect = new URL(approved.headers.get('location')!);
  await approved.text();
  expect(redirect.searchParams.get('iss')).toBe(`${base}/`);
  expect(redirect.searchParams.get('state')).toBe('state-test');
  if (evict) await restart();
  const body = new URLSearchParams({ grant_type: 'authorization_code', client_id: 'anilist-manager-chatgpt', client_secret: 'test-client-secret', code: redirect.searchParams.get('code')!, code_verifier: verifier, redirect_uri: callback, resource: `${base}/mcp` });
  const response = await fetchCloud(`${base}/token`, { method: 'POST', headers: { 'content-type': 'application/x-www-form-urlencoded' }, body });
  expect(response.status, await response.clone().text()).toBe(200);
  const tokens = await response.json() as { access_token: string; refresh_token: string };
  if (evict) await restart();
  const client = new Client({ name: 'cloud-test', version: '1' });
  await client.connect(new StreamableHTTPClientTransport(new URL(`${base}/mcp`), { fetch: fetchCloud as typeof fetch, requestInit: { headers: { Authorization: `Bearer ${tokens.access_token}` } } }));
  return { client, tokens };
}
const payload = (r: Awaited<ReturnType<Client['callTool']>>) => JSON.parse((r.content as { text: string }[])[0]!.text);

describe('Workers deployment', () => {
  it('runs the native HTTP MCP server and blocks anonymous requests', async () => {
    const health = await SELF.fetch('https://anilist.test/health');
    expect(health.status, await health.clone().text()).toBe(200);
    expect(await health.json()).toMatchObject({ mcpAuthRequired: true });
    const response = await SELF.fetch('https://anilist.test/mcp', { method: 'POST' });
    expect(response.status).toBe(401);
    expect(response.headers.get('www-authenticate')).toContain('resource_metadata');
    const discovery = await SELF.fetch('https://anilist.test/.well-known/oauth-authorization-server');
    expect(discovery.status).toBe(200);
    expect(await discovery.json()).toMatchObject({ issuer: 'https://anilist.test/', code_challenge_methods_supported: ['S256'] });
    const preflight = await SELF.fetch(`${base}/mcp`, { method: 'OPTIONS', headers: { Origin: base, 'Access-Control-Request-Method': 'POST' } });
    expect(preflight.status).toBe(204);
    expect(preflight.headers.get('access-control-allow-origin')).toBe(base);
  });
  it('rejects hostile Host, Origin, URL credentials and incomplete setup', async () => {
    expect((await fetchCloud('https://evil.test/health')).status).toBe(403);
    expect((await fetchCloud(`${base}/health`, { headers: { Host: 'evil.test' } })).status).toBe(403);
    expect((await fetchCloud(`${base}/mcp`, { headers: { Origin: 'https://evil.test' } })).status).toBe(403);
    expect((await fetchCloud(`${base}/mcp`, { method: 'POST', headers: { Origin: 'null', Referer: `${base}/login/example` } })).status).toBe(403);
    expect((await fetchCloud(`${base}/mcp?access_token=private`)).status).toBe(400);
    expect((await worker.fetch(new Request(`${base}/health`), { ...bindings, OWNER_LOGIN_KEY: '' })).status).toBe(503);
    expect(mock.requests).toHaveLength(0);
  });
  it('uses a Workers-compatible fetch receiver and blocks redirect forwarding', async () => {
    vi.stubGlobal('fetch', function(this: unknown, input: RequestInfo | URL, init?: RequestInit) {
      expect(this === undefined || this === globalThis).toBe(true);
      // Construct the actual Workers Request: redirect:error is unsupported here.
      const request = new Request(input, init);
      expect(request.redirect).toBe('manual');
      return Promise.resolve(new Response(null, { status: 302, headers: { location: 'https://evil.test' } }));
    });
    const { client } = await login();
    expect(payload(await client.callTool({ name: 'get_my_anilist_profile', arguments: {} })).code).toBe('UPSTREAM_REDIRECT');
    await client.close();
  });
  it('preserves OAuth login, browser review, codes and grants across forced restarts; discovers all 19 tools', async () => {
    const { client, tokens } = await login(true);
    expect((await client.listTools()).tools).toHaveLength(19);
    expect((await client.callTool({ name: 'get_my_anilist_profile', arguments: {} })).isError).not.toBe(true);
    const snapshot = JSON.stringify(await state());
    for (const value of ['test-owner-key', 'test-client-secret', 'test-anilist-token-not-real', tokens.access_token, tokens.refresh_token]) expect(snapshot).not.toContain(value);
    const refresh = () => fetchCloud(`${base}/token`, { method: 'POST', headers: { 'content-type': 'application/x-www-form-urlencoded' }, body: new URLSearchParams({ grant_type: 'refresh_token', client_id: 'anilist-manager-chatgpt', client_secret: 'test-client-secret', refresh_token: tokens.refresh_token, resource: `${base}/mcp` }) });
    expect((await refresh()).status).toBe(200);
    await restart();
    expect((await refresh()).status).toBe(400);
    expect((await fetchCloud(`${base}/mcp`, { headers: { Authorization: `Bearer ${tokens.access_token}` } })).status).toBe(401);
    await client.close();
  });
  it('persists exact write previews and approval; commits consumption before the mocked mutation', async () => {
    const { client } = await login();
    const args = { media_id: 1, progress: 4 };
    const preview = payload(await client.callTool({ name: 'update_anime_progress', arguments: args }));
    expect(preview.requires_confirmation).toBe(true);
    expect(mock.requests.some(r => r.query.startsWith('mutation'))).toBe(false);
    await restart();
    const session = await review(preview.approval_url);
    await restart();
    expect((await approve(preview.approval_url, session)).status).toBe(200);
    await restart();
    // Read durable state during the upstream call, before the HTTP response is saved.
    const original = mock.fetcher;
    vi.stubGlobal('fetch', async (input: RequestInfo | URL, init?: RequestInit) => {
      if (String(init?.body).includes('mutation Save')) {
        const snapshot = await state();
        expect(snapshot.approvals).toHaveLength(0);
      }
      return original(input, init);
    });
    // Reload so the client captures the new mocked fetch function.
    await restart();
    const result = payload(await client.callTool({ name: 'update_anime_progress', arguments: { ...args, confirmation_id: preview.confirmation_id } }));
    expect(result.completed).toBe(true);
    expect(mock.requests.filter(r => r.query.startsWith('mutation'))).toHaveLength(1);
    await restart();
    expect((await client.callTool({ name: 'update_anime_progress', arguments: { ...args, confirmation_id: preview.confirmation_id } })).isError).toBe(true);
    expect(mock.requests.filter(r => r.query.startsWith('mutation'))).toHaveLength(1);
    await client.close();
  });
  it('persists rejected AniList credentials and rate-limit timing across forced restarts', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => Response.json({ errors: [{ status: 401 }] }, { status: 401 })));
    const { client } = await login();
    expect(payload(await client.callTool({ name: 'get_my_anilist_profile', arguments: {} })).code).toBe('REAUTH_REQUIRED');
    const before = await state();
    expect(before.nextAt).toBeGreaterThan(Date.now());
    expect(before.credentials.rejectedTokenHash).toHaveLength(64);
    await restart();
    expect(payload(await client.callTool({ name: 'get_my_anilist_profile', arguments: {} })).code).toBe('REAUTH_REQUIRED');
    expect((await state()).credentials.rejectedTokenHash).toBe(before.credentials.rejectedTokenHash);
    await client.close();
  });
  it('keeps login throttling across forced restarts', async () => {
    for (let i = 0; i < 30; i++) await fetchCloud(`${base}/login/unknown`);
    await restart();
    expect((await fetchCloud(`${base}/login/unknown`)).status).toBe(429);
  });
  it('allows an idle actor to evict without losing OAuth state', async () => {
    const { client } = await login();
    await evictDurableObject(stub());
    expect((await client.listTools()).tools).toHaveLength(19);
    await client.close();
  });
});
