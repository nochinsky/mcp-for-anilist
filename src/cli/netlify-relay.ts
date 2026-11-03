import { readFile } from 'node:fs/promises';
import { homedir } from 'node:os';
import { join } from 'node:path';
import { spawn } from 'node:child_process';
import { fileURLToPath } from 'node:url';
import { build } from 'esbuild';
import type { Secrets } from '../security/vault.js';
import { AppError } from '../errors.js';

export interface RelaySettings { siteId: string; url: string }
async function netlifyToken(): Promise<string> {
  if (process.env.NETLIFY_AUTH_TOKEN) return process.env.NETLIFY_AUTH_TOKEN;
  const path = process.platform === 'win32' ? join(process.env.APPDATA || join(homedir(), 'AppData', 'Roaming'), 'netlify', 'Config', 'config.json') : process.platform === 'darwin' ? join(homedir(), 'Library', 'Preferences', 'netlify', 'config.json') : join(process.env.XDG_CONFIG_HOME || join(homedir(), '.config'), 'netlify', 'config.json');
  try {
    const config = JSON.parse(await readFile(path, 'utf8'));
    const token = config.users?.[config.userId]?.auth?.token;
    if (typeof token === 'string' && token) return token;
  } catch { /* The CLI owns this file; never print its contents. */ }
  throw new AppError('NETLIFY_LOGIN_REQUIRED', 'Run npm exec --yes --package=netlify-cli@27.16.2 -- netlify login, then retry.');
}
export async function uploadRelaySecrets(siteId: string, secrets: Secrets): Promise<RelaySettings> {
  if (!/^[a-f0-9-]{36}$/i.test(siteId)) throw new AppError('CLOUD_CONFIG', 'Use the Netlify project ID from its dashboard.');
  if (!secrets.cloudRelayKey || !secrets.anilistToken) throw new AppError('SETUP_REQUIRED', 'Save an AniList token before configuring the private cloud backend.');
  const credential = await netlifyToken();
  const api = async (path: string, method = 'GET', body?: unknown) => {
    const response = await fetch(`https://api.netlify.com/api/v1${path}`, { method, headers: { Authorization: `Bearer ${credential}`, 'Content-Type': 'application/json' }, body: body ? JSON.stringify(body) : undefined, redirect: 'error', signal: AbortSignal.timeout(30_000) });
    if (response.status === 404 && method === 'GET') return undefined;
    if (!response.ok) {
      const problem = await response.json().catch(() => ({})) as { message?: unknown };
      let reason = typeof problem.message === 'string' ? problem.message : 'Check CLI sign-in, project access and plan support.';
      for (const value of [credential, secrets.cloudRelayKey!, secrets.anilistToken!.accessToken]) reason = reason.replaceAll(value, '[redacted]');
      reason = reason.replace(/[A-Za-z0-9_./+-]{30,}/g, '[redacted]').slice(0, 350);
      throw new AppError('NETLIFY_CONFIG_FAILED', `Netlify configuration failed (HTTP ${response.status}): ${reason}`);
    }
    return response.json() as Promise<any>;
  };
  const site = await api(`/sites/${siteId}`);
  if (!site?.account_id || !site?.ssl_url) throw new AppError('CLOUD_CONFIG', 'Cannot resolve the Netlify project.');
  if (site.build_settings?.repo_url) throw new AppError('CLOUD_CONFIG', 'Use a separate empty Netlify project for this backend, not a project already connected to another Git repository.');
  const url = new URL('/anilist', site.ssl_url);
  if (url.protocol !== 'https:' || !url.hostname.endsWith('.netlify.app')) throw new AppError('CLOUD_CONFIG', 'Use the project\'s canonical HTTPS netlify.app address.');
  for (const [key, value] of Object.entries({ ANILIST_RELAY_KEY: secrets.cloudRelayKey, ANILIST_ACCESS_TOKEN: secrets.anilistToken.accessToken })) {
    const path = `/accounts/${site.account_id}/env/${key}?site_id=${siteId}`;
    const prior = await api(path);
    const body = { key, scopes: ['builds', 'functions', 'runtime'], is_secret: true, values: [{ context: 'production', value }] };
    const result = prior ? await api(path, 'PUT', body) : await api(`/accounts/${site.account_id}/env?site_id=${siteId}`, 'POST', [body]);
    const saved = Array.isArray(result) ? result[0] : result;
    if (!saved?.is_secret) throw new AppError('NETLIFY_CONFIG_FAILED', 'Netlify did not confirm secret storage. The cloud backend was not deployed.');
  }
  return { siteId, url: url.href };
}
export async function deployRelay(siteId: string): Promise<void> {
  const npmCli = process.env.npm_execpath;
  if (!npmCli) throw new AppError('USAGE', 'Use npm run cloud:deploy for cloud deployment.');
  // Bundle from the repository root so the nested Netlify project receives all
  // runtime dependencies, instead of external imports pointing outside its base.
  await build({ entryPoints: [fileURLToPath(new URL('../../hosting/netlify/functions/anilist.mts', import.meta.url))], outfile: fileURLToPath(new URL('../../artifacts/netlify-functions/anilist.mjs', import.meta.url)), bundle: true, platform: 'node', format: 'esm', target: 'node22', logLevel: 'silent' });
  await new Promise<void>((resolve, reject) => {
    const child = spawn(process.execPath, [npmCli, 'exec', '--yes', '--package=netlify-cli@27.16.2', '--', 'netlify', 'deploy', '--cwd', fileURLToPath(new URL('../../hosting/netlify/', import.meta.url)), '--site', siteId, '--prod', '--no-build'], { windowsHide: true, stdio: ['ignore', 'pipe', 'pipe'] });
    // Deploy CLI output contains public URLs and filenames only. Secret values
    // are sent separately to the API in HTTPS bodies, never to this process.
    child.stdout.on('data', value => process.stdout.write(value)); child.stderr.on('data', value => process.stderr.write(value));
    child.on('error', () => reject(new AppError('NETLIFY_DEPLOY_FAILED', 'Could not start the official Netlify CLI.')));
    child.on('close', code => code === 0 ? resolve() : reject(new AppError('NETLIFY_DEPLOY_FAILED', 'The private backend deployment failed. Review the Netlify CLI message above.')));
  });
}
