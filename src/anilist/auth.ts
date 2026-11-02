import { createServer } from 'node:http';
import { randomBytes, timingSafeEqual } from 'node:crypto';
import open from 'open';
import { z } from 'zod';
import type { SecretStore } from '../security/vault.js';
import { AppError } from '../errors.js';

export const CALLBACK = 'http://127.0.0.1:8765/callback';
export function equal(a: string, b: string): boolean {
  const x = Buffer.from(a), y = Buffer.from(b);
  return x.length === y.length && timingSafeEqual(x, y);
}
export async function exchangeAniListCode(clientId: string, clientSecret: string, code: string, fetcher: typeof fetch = fetch) {
  let response: Response;
  try {
    response = await fetcher('https://anilist.co/api/v2/oauth/token', {
      method: 'POST', headers: { 'Content-Type': 'application/json', Accept: 'application/json' },
      body: JSON.stringify({ grant_type: 'authorization_code', client_id: clientId, client_secret: clientSecret, redirect_uri: CALLBACK, code }),
      signal: AbortSignal.timeout(20_000), redirect: 'error'
    });
  } catch { throw new AppError('AUTH_FAILED', 'AniList token exchange could not reach AniList. Run npm run auth again.'); }
  if (!response.ok) throw new AppError('AUTH_FAILED', `AniList rejected the token exchange (HTTP ${response.status}). Check the client settings and reauthenticate.`);
  const parsed = z.object({ access_token: z.string().min(1), token_type: z.string().optional(), expires_in: z.number().positive() }).safeParse(await response.json());
  if (!parsed.success) throw new AppError('AUTH_FAILED', 'AniList returned an invalid token response.');
  return { accessToken: parsed.data.access_token, expiresAt: Date.now() + parsed.data.expires_in * 1000 };
}

export async function authenticateAniList(store: SecretStore, launch = open): Promise<void> {
  const s = await store.read();
  if (!s.anilistClientId || !s.anilistClientSecret) throw new AppError('SETUP_REQUIRED', 'Run npm run setup:oauth before npm run auth, or save an existing access token with npm run setup.');
  const state = randomBytes(32).toString('base64url');
  const authUrl = new URL('https://anilist.co/api/v2/oauth/authorize');
  authUrl.search = new URLSearchParams({ client_id: s.anilistClientId, redirect_uri: CALLBACK, response_type: 'code', state }).toString();
  await new Promise<void>((resolve, reject) => {
    let busy = false;
    const server = createServer(async (req, res) => {
      res.setHeader('Cache-Control', 'no-store');
      res.setHeader('Referrer-Policy', 'no-referrer');
      res.setHeader('Content-Security-Policy', "default-src 'none'; frame-ancestors 'none'");
      if (req.headers.host !== '127.0.0.1:8765' || req.method !== 'GET') { res.writeHead(403).end('Forbidden'); return; }
      const u = new URL(req.url || '/', CALLBACK);
      if (u.pathname !== '/callback') { res.writeHead(404).end(); return; }
      if (!equal(u.searchParams.get('state') || '', state)) { res.writeHead(400).end('Invalid authorization state. Retry npm run auth.'); return; }
      if (busy) { res.writeHead(409).end('Authorization is already processing.'); return; }
      busy = true;
      try {
        if (u.searchParams.has('error')) throw new AppError('AUTH_DENIED', 'AniList authorization was denied.');
        const code = u.searchParams.get('code');
        if (!code) throw new AppError('AUTH_FAILED', 'No authorization code was received.');
        const token = await exchangeAniListCode(s.anilistClientId!, s.anilistClientSecret!, code);
        await store.update(data => { data.anilistToken = token; });
        res.writeHead(200, { 'Content-Type': 'text/plain; charset=utf-8' }).end('AniList connected. Close this tab and return to your terminal.');
        finish();
      } catch (error) { res.writeHead(400).end('Authorization failed. Return to your terminal and try again.'); finish(error); }
    });
    const timer = setTimeout(() => finish(new AppError('AUTH_TIMEOUT', 'Authorization timed out after five minutes. Run npm run auth again.')), 300_000);
    const finish = (error?: unknown) => { clearTimeout(timer); server.close(); error ? reject(error) : resolve(); };
    server.on('error', () => finish(new AppError('CALLBACK_UNAVAILABLE', 'Cannot bind 127.0.0.1:8765. Close any other auth command and retry.')));
    server.listen(8765, '127.0.0.1', () => {
      console.log('Opening AniList authorization in your browser. The callback listener expires in five minutes.');
      void launch(authUrl.href).catch(() => finish(new AppError('BROWSER_FAILED', 'Could not open the browser. Configure a default browser and rerun npm run auth.')));
    });
  });
}
