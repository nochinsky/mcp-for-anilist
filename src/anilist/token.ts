import { z } from 'zod';
import { AppError } from '../errors.js';
import type { Secrets, SecretStore } from '../security/vault.js';
import { AniListClient } from './client.js';
import { AniListService } from './service.js';

export function parseAccessToken(value: string): NonNullable<Secrets['anilistToken']> {
  const accessToken = value.trim().replace(/^Bearer\s+/i, '');
  if (accessToken.length < 20 || accessToken.length > 16384 || /\s/.test(accessToken)) throw new AppError('INVALID_TOKEN', 'Enter an AniList access token, not the application client ID or client secret.');
  // exp is a local expiry hint, never a substitute for AniList validation.
  let expiresAt = Number.MAX_SAFE_INTEGER;
  const parts = accessToken.split('.');
  if (parts.length === 3) {
    try {
      const payload = JSON.parse(Buffer.from(parts[1]!, 'base64url').toString('utf8'));
      if (typeof payload.exp === 'number' && Number.isFinite(payload.exp) && payload.exp > 0 && payload.exp * 1000 < Number.MAX_SAFE_INTEGER) expiresAt = payload.exp * 1000;
    } catch { throw new AppError('INVALID_TOKEN', 'The supplied JWT access token is malformed.'); }
  }
  return { accessToken, expiresAt };
}

export function tokenStore(value: string): SecretStore {
  let data: Secrets = { anilistToken: parseAccessToken(value) };
  return {
    read: async () => structuredClone(data),
    update: async change => { const next = structuredClone(data); change(next); data = next; }
  };
}

export function resolveTokenStore(fallback: SecretStore, env: NodeJS.ProcessEnv = process.env): SecretStore {
  // Never fall back to a different account after an explicit harness token fails.
  return env.ANILIST_ACCESS_TOKEN?.trim() ? tokenStore(env.ANILIST_ACCESS_TOKEN) : fallback;
}

export async function importAccessToken(value: string, store: SecretStore, fetcher: typeof fetch = fetch) {
  const temporary = tokenStore(value);
  const profile = await new AniListService(new AniListClient(temporary, fetcher)).profile();
  const verified = z.object({ id: z.number().int().positive(), name: z.string().min(1) }).safeParse(profile);
  if (!verified.success) throw new AppError('INVALID_RESPONSE', 'AniList did not return a valid account. The existing saved token was preserved.');
  const token = (await temporary.read()).anilistToken!;
  await store.update(s => { s.anilistToken = token; });
  return verified.data;
}
