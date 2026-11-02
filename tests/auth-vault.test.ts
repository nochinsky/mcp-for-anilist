import { describe, expect, it, vi } from 'vitest';
import { mkdtemp, readFile, unlink, rmdir, stat } from 'node:fs/promises';
import { join } from 'node:path';
import { tmpdir } from 'node:os';
import { Vault } from '../src/security/vault.js';
import { authenticateAniList, CALLBACK } from '../src/anilist/auth.js';
import { memoryStore } from './helpers.js';

describe('credential protection', () => {
  it('round-trips credentials outside source and serializes updates', async () => {
    const dir = await mkdtemp(join(tmpdir(), 'anilist-vault-test-'));
    const path = join(dir, process.platform === 'win32' ? 'test.dpapi' : 'test.secrets.json');
    try {
      const store = new Vault(path);
      await Promise.all([store.update(s => { s.loginKey = 'fake-private-key'; }), new Vault(path).update(s => { s.mcpClientSecret = 'fake-client-secret'; })]);
      expect(await new Vault(path).read()).toMatchObject({ loginKey: 'fake-private-key', mcpClientSecret: 'fake-client-secret' });
      if (process.platform === 'win32') expect(await readFile(path, 'utf8')).not.toContain('fake-private-key');
      else expect((await stat(path)).mode & 0o777).toBe(0o600);
    } finally { await unlink(path); await rmdir(dir); }
  });
});
describe('AniList authorization callback', () => {
  it('starts the loopback listener, rejects invalid state, exchanges once and saves privately', async () => {
    const store = memoryStore({ anilistClientId: '123', anilistClientSecret: 'fake-client-secret' });
    const localFetch = globalThis.fetch;
    const requests: string[] = [];
    const spy = vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init) => {
      const url = String(input);
      if (url === 'https://anilist.co/api/v2/oauth/token') {
        requests.push(url);
        expect(JSON.parse(String(init?.body)).code).toBe('fake-authorization-code');
        return Response.json({ access_token: 'fake-access-token', expires_in: 3600 });
      }
      return localFetch(input, init);
    });
    let launchResult: Promise<void> | undefined;
    try {
      await authenticateAniList(store, async (url) => {
        launchResult = (async () => {
          const authorization = new URL(String(url));
          expect(authorization.origin + authorization.pathname).toBe('https://anilist.co/api/v2/oauth/authorize');
          expect(authorization.searchParams.get('redirect_uri')).toBe(CALLBACK);
          expect(authorization.searchParams.has('client_secret')).toBe(false);
          expect((await localFetch(`${CALLBACK}?state=wrong&code=invalid`)).status).toBe(400);
          expect(requests).toHaveLength(0);
          const p = new URLSearchParams({ state: authorization.searchParams.get('state')!, code: 'fake-authorization-code' });
          expect((await localFetch(`${CALLBACK}?${p}`)).status).toBe(200);
        })();
        // Match open()'s launcher contract without opening a real browser.
        return {} as never;
      });
      await launchResult;
      expect(requests).toHaveLength(1);
      expect((await store.read()).anilistToken?.accessToken).toBe('fake-access-token');
    } finally { spy.mockRestore(); }
  });
});
