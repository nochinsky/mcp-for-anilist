import 'dotenv/config';
import { z } from 'zod';

export interface Config { publicUrl: string; allowedOrigins: string[]; redirectUris: string[] }
export const CHATGPT_CALLBACK = 'https://chatgpt.com/connector_platform_oauth_redirect';
export function loadConfig(env: NodeJS.ProcessEnv = process.env): Config {
  const u = new URL(env.PUBLIC_URL || 'http://127.0.0.1:8787');
  if (u.username || u.password || u.search || u.hash || u.pathname !== '/') throw new Error('PUBLIC_URL must be an origin without credentials, path, query, or fragment.');
  if (u.protocol !== 'https:' && !(u.protocol === 'http:' && ['localhost', '127.0.0.1'].includes(u.hostname))) throw new Error('PUBLIC_URL must use HTTPS except on loopback.');
  const list = (s?: string) => (s || '').split(',').map(x => x.trim()).filter(Boolean);
  const allowedOrigins = [u.origin, ...list(env.ALLOWED_ORIGINS)];
  for (const origin of allowedOrigins) if (new URL(origin).origin !== origin) throw new Error('ALLOWED_ORIGINS must contain exact origins.');
  const redirectUris = [CHATGPT_CALLBACK, ...list(env.OAUTH_REDIRECT_URIS)];
  for (const uri of redirectUris) {
    z.url().parse(uri);
    const r = new URL(uri);
    if (r.username || r.password || r.hash || (r.protocol !== 'https:' && !(r.protocol === 'http:' && ['127.0.0.1', 'localhost'].includes(r.hostname)))) throw new Error('OAuth callbacks require HTTPS or loopback HTTP.');
  }
  return { publicUrl: u.origin, allowedOrigins, redirectUris };
}
