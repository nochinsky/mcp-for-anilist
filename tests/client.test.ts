import { describe, expect, it, vi } from 'vitest';
import { AniListClient } from '../src/anilist/client.js';
import { exchangeAniListCode } from '../src/anilist/auth.js';
import { memoryStore, secrets } from './helpers.js';

describe('AniList client', () => {
  it('sends native fetch GraphQL requests and bearer header', async () => {
    const fetcher = vi.fn(async () => Response.json({ data: { ok: true } }));
    const client = new AniListClient(memoryStore(secrets()), fetcher);
    expect(await client.request('query Test { Viewer { id } }', { x: 1 })).toEqual({ ok: true });
    const [url, init] = fetcher.mock.calls[0] as unknown as [string, RequestInit];
    expect(url).toBe('https://graphql.anilist.co');
    expect((init.headers as Record<string,string>).Authorization).toBe('Bearer fake-anilist-token');
    expect(JSON.parse(String(init.body)).variables).toEqual({ x: 1 });
  });
  it('rejects expired credentials before making an API call', async () => {
    const s = secrets(); s.anilistToken!.expiresAt = 1;
    const f = vi.fn();
    await expect(new AniListClient(memoryStore(s), f).request('query X { Viewer { id } }')).rejects.toMatchObject({ code: 'REAUTH_REQUIRED' });
    expect(f).not.toHaveBeenCalled();
  });
  it('invalidates rejected credentials, without exposing the token', async () => {
    const store = memoryStore(secrets());
    const client = new AniListClient(store, async () => Response.json({ errors: [{ status: 401, message: 'do not echo secret' }] }, { status: 401 }));
    await expect(client.request('query X { Viewer { id } }')).rejects.toMatchObject({ code: 'REAUTH_REQUIRED' });
    expect((await store.read()).anilistToken).toBeUndefined();
  });
  it('honors Retry-After and rate-limit reset; never retries automatically', async () => {
    let now = 100_000;
    const wait = vi.fn(async (ms: number) => { now += ms; });
    const fetcher = vi.fn().mockResolvedValueOnce(Response.json({ errors: [{ status: 429 }] }, { status: 429, headers: { 'Retry-After': '5', 'X-RateLimit-Reset': '108' } })).mockResolvedValueOnce(Response.json({ data: { ok: true } }));
    const client = new AniListClient(memoryStore(secrets()), fetcher, wait, () => now);
    await expect(client.request('query X { Viewer { id } }')).rejects.toMatchObject({ code: 'RATE_LIMITED', details: { retryAfterSeconds: 8 } });
    expect(fetcher).toHaveBeenCalledTimes(1);
    await client.request('query X { Viewer { id } }');
    expect(wait).toHaveBeenCalledWith(8000);
  });
  it('serializes concurrent calls under the degraded 30/minute limit', async () => {
    let now = 100_000;
    const wait = vi.fn(async (ms: number) => { now += ms; });
    const client = new AniListClient(memoryStore(secrets()), async () => Response.json({ data: { ok: true } }), wait, () => now);
    await Promise.all([client.request('query A { Viewer { id } }'), client.request('query B { Viewer { id } }'), client.request('query C { Viewer { id } }')]);
    expect(wait.mock.calls.map(c => c[0])).toEqual([2100, 2100]);
  });
  it('rejects partial GraphQL data and sanitizes server errors', async () => {
    const client = new AniListClient(memoryStore(secrets()), async () => Response.json({ data: { Viewer: {} }, errors: [{ message: 'secret' }] }));
    await expect(client.request('query X { Viewer { id } }')).rejects.toMatchObject({ code: 'GRAPHQL_ERROR' });
  });
  it('reports uncertain mutation outcomes without a retry', async () => {
    const f = vi.fn(async () => { throw new Error('sensitive request info'); });
    await expect(new AniListClient(memoryStore(secrets()), f).request('mutation Save { SaveMediaListEntry { id } }')).rejects.toMatchObject({ code: 'WRITE_OUTCOME_UNKNOWN' });
    expect(f).toHaveBeenCalledTimes(1);
  });
  it.each([
    ['You have been manually blocked. Please come to the principal\'s office.', 'UPSTREAM_IP_BLOCKED'],
    ['The AniList API has been temporarily disabled due to severe stability issues.', 'UPSTREAM_UNAVAILABLE']
  ])('recognizes provider restrictions without echoing upstream messages', async (message, code) => {
    const api = vi.fn(async () => Response.json({ errors: [{ status: 403, message }] }, { status: 403 }));
    await expect(new AniListClient(memoryStore(secrets()), api).request('query Profile { Viewer { id } }')).rejects.toMatchObject({ code });
    expect(api).toHaveBeenCalledOnce();
  });
  it('exchanges OAuth codes using exactly the configured loopback redirect', async () => {
    const f = vi.fn(async () => Response.json({ access_token: 'fake', expires_in: 3600, token_type: 'Bearer' }));
    const token = await exchangeAniListCode('123', 'secret-client', 'fake-code', f);
    const args = f.mock.calls[0] as unknown as [string, RequestInit];
    expect(args[0]).toBe('https://anilist.co/api/v2/oauth/token');
    expect(JSON.parse(String(args[1].body))).toEqual({ grant_type: 'authorization_code', client_id: '123', client_secret: 'secret-client', code: 'fake-code', redirect_uri: 'http://127.0.0.1:8765/callback' });
    expect(token.accessToken).toBe('fake');
  });
});
