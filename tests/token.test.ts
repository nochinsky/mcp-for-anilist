import { describe, expect, it, vi } from 'vitest';
import { importAccessToken, parseAccessToken, resolveTokenStore, tokenStore } from '../src/anilist/token.js';
import { AniListClient } from '../src/anilist/client.js';
import { memoryStore, secrets, profile } from './helpers.js';

const access = 'synthetic-access-token-for-unit-tests';
describe('direct AniList token configuration', () => {
  it('validates a token against Viewer before saving it', async () => {
    const store = memoryStore();
    const fetcher = vi.fn(async (_input, init) => {
      expect(init.headers.Authorization).toBe(`Bearer ${access}`);
      return Response.json({ data: { Viewer: profile } });
    });
    expect(await importAccessToken(access, store, fetcher)).toEqual({ id: 42, name: 'Test Owner' });
    expect((await store.read()).anilistToken?.accessToken).toBe(access);
    expect(fetcher).toHaveBeenCalledOnce();
  });
  it('preserves saved credentials when the replacement token is rejected', async () => {
    const store = memoryStore(secrets());
    await expect(importAccessToken(access, store, async () => Response.json({ errors: [{ status: 401 }] }, { status: 401 }))).rejects.toMatchObject({ code: 'REAUTH_REQUIRED' });
    expect((await store.read()).anilistToken?.accessToken).toBe('fake-anilist-token');
  });
  it('reads JWT expiry without treating decoding as authentication', () => {
    const payload = Buffer.from(JSON.stringify({ exp: 2000000000 })).toString('base64url');
    const value = `header.${payload}.signature`;
    expect(parseAccessToken(value)).toEqual({ accessToken: value, expiresAt: 2000000000000 });
    expect(parseAccessToken(`Bearer ${access}`).accessToken).toBe(access);
  });
  it('rejects malformed and missing tokens without printing their contents', () => {
    for (const value of ['', '12345', 'some token with whitespace', 'header.not-json.signature']) expect(() => parseAccessToken(value)).toThrow();
  });
  it('uses the harness token and never modifies/falls back to a saved account on 401', async () => {
    const saved = memoryStore(secrets());
    const selected = resolveTokenStore(saved, { ANILIST_ACCESS_TOKEN: access });
    const client = new AniListClient(selected, async () => Response.json({ errors: [{ status: 401 }] }, { status: 401 }));
    await expect(client.request('query Profile { Viewer { id } }')).rejects.toMatchObject({ code: 'REAUTH_REQUIRED' });
    expect((await selected.read()).anilistToken).toBeUndefined();
    expect((await saved.read()).anilistToken?.accessToken).toBe('fake-anilist-token');
    expect(resolveTokenStore(saved, {})).toBe(saved);
  });
  it('supports in-memory token storage without OAuth client credentials', async () => {
    expect(await tokenStore(access).read()).toEqual({ anilistToken: parseAccessToken(access) });
  });
});
