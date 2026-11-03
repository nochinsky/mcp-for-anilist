import { spawn } from 'node:child_process';
import { readFile, writeFile } from 'node:fs/promises';
import { fileURLToPath } from 'node:url';
import { join } from 'node:path';
import { password } from '@inquirer/prompts';
import { Vault, secret } from '../security/vault.js';
import { importAccessToken } from '../anilist/token.js';
import { AppError, publicError } from '../errors.js';
import { uploadRelaySecrets, deployRelay, type RelaySettings } from './netlify-relay.js';

const root = fileURLToPath(new URL('../../', import.meta.url));
const wrangler = join(root, 'node_modules/wrangler/bin/wrangler.js');
const settings = join(root, 'cloud-deployment.json');
const vault = new Vault();
let redactions: string[] = [];
function run(args: string[], input?: string): Promise<string> {
  return new Promise((resolve, reject) => {
    const child = spawn(process.execPath, [wrangler, ...args], { cwd: root, windowsHide: true, env: { ...process.env, WRANGLER_SEND_METRICS: 'false' }, stdio: ['pipe', 'pipe', 'pipe'] });
    let output = '';
    const show = (data: Buffer) => {
      let value = data.toString();
      for (const sensitive of redactions) value = value.replaceAll(sensitive, '[REDACTED]');
      output += value; process.stdout.write(value);
    };
    child.stdout.on('data', show); child.stderr.on('data', show);
    child.on('error', () => reject(new AppError('CLOUD_DEPLOY_FAILED', 'Could not start Wrangler. Run npm ci first.')));
    child.on('close', code => code === 0 ? resolve(output) : reject(new AppError('CLOUD_DEPLOY_FAILED', 'Wrangler failed. Review its message above; no credentials were printed.')));
    child.stdin.on('error', () => {}); child.stdin.end(input);
  });
}
try {
  let deployment: { publicUrl?: string; relay?: RelaySettings } = {};
  try { deployment = JSON.parse(await readFile(settings, 'utf8')); } catch (error) { if ((error as NodeJS.ErrnoException).code !== 'ENOENT') throw new AppError('CLOUD_CONFIG', 'Cannot read cloud-deployment.json. Repair or rename it before deploying.'); }
  if (process.argv.includes('--token')) {
    const value = await password({ message: 'AniList access token to verify and upload (hidden):', mask: '*' });
    redactions.push(value);
    await importAccessToken(value, vault);
    const token = (await vault.read()).anilistToken!.accessToken;
    redactions.push(token);
    if (deployment.relay) { await uploadRelaySecrets(deployment.relay.siteId, await vault.read()); await deployRelay(deployment.relay.siteId); }
    await run(['secret', 'bulk'], JSON.stringify({ ANILIST_ACCESS_TOKEN: token }));
    console.log('Verified AniList token uploaded to Workers Secrets. The cloud server is ready for account reads.');
  } else {
    await vault.update(s => { s.loginKey ||= secret(); s.mcpClientSecret ||= secret(); });
    const relayFlag = process.argv.indexOf('--relay-site');
    if (relayFlag !== -1) {
      await vault.update(s => { s.cloudRelayKey ||= secret(); });
      deployment.relay = await uploadRelaySecrets(process.argv[relayFlag + 1] || '', await vault.read());
    }
    const s = await vault.read();
    redactions = [s.loginKey!, s.mcpClientSecret!, ...(s.anilistToken ? [s.anilistToken.accessToken] : [])];
    let publicUrl = deployment.publicUrl;
    if (!publicUrl) {
      // Initial deployment is deliberately fail-closed until its canonical URL and
      // authentication secrets are known. Preview URLs are disabled.
      const output = await run(['deploy']);
      publicUrl = /https:\/\/anilist-manager-mcp\.[a-z0-9-]+\.workers\.dev\b/.exec(output)?.[0];
      if (!publicUrl) throw new AppError('CLOUD_CONFIG', 'Wrangler did not return a workers.dev URL. Configure a workers.dev subdomain in the Cloudflare dashboard, then retry.');
      deployment.publicUrl = publicUrl;
    }
    const u = new URL(publicUrl);
    if (u.protocol !== 'https:' || u.origin !== publicUrl || !u.hostname.endsWith('.workers.dev')) throw new AppError('CLOUD_CONFIG', 'cloud-deployment.json must contain this deployment\'s exact HTTPS workers.dev origin.');
    const secrets: Record<string, string> = { OWNER_LOGIN_KEY: s.loginKey!, MCP_CLIENT_SECRET: s.mcpClientSecret! };
    if (s.anilistToken && s.anilistToken.expiresAt > Date.now() + 30_000) secrets.ANILIST_ACCESS_TOKEN = s.anilistToken.accessToken;
    const vars = ['--var', `PUBLIC_URL:${publicUrl}`, '--var', 'ALLOWED_ORIGINS:https://chatgpt.com'];
    if (deployment.relay) {
      deployment.relay = await uploadRelaySecrets(deployment.relay.siteId, s);
      await deployRelay(deployment.relay.siteId);
      secrets.ANILIST_RELAY_KEY = s.cloudRelayKey!;
      redactions.push(s.cloudRelayKey!);
      vars.push('--var', `ANILIST_RELAY_URL:${deployment.relay.url}`);
    }
    await writeFile(settings, JSON.stringify(deployment, null, 2) + '\n', { mode: 0o600 });
    await run(['secret', 'bulk'], JSON.stringify(secrets));
    await run(['deploy', ...vars]);
    console.log(`Cloud MCP URL: ${publicUrl}/mcp`);
    console.log('OAuth client ID: anilist-manager-chatgpt');
    console.log('Copy the MCP client secret: npm run copy-secret -- client');
    console.log('Copy your owner login key: npm run copy-secret -- login');
    if (!secrets.ANILIST_ACCESS_TOKEN) console.log('AniList account token is not saved locally. Run npm run cloud:token to verify and upload one using a hidden prompt.');
  }
} catch (error) { console.error(publicError(error).message); process.exitCode = 1; }
