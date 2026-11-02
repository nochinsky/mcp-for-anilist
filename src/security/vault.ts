import { spawn } from 'node:child_process';
import { mkdir, readFile, rename, writeFile, chmod } from 'node:fs/promises';
import { homedir } from 'node:os';
import { dirname, join } from 'node:path';
import { randomBytes } from 'node:crypto';
import lockfile from 'proper-lockfile';
import { AppError } from '../errors.js';

export interface StoredGrant {
  accessHash: string; refreshHash: string; clientId: string; scopes: string[];
  resource: string; accessExpiresAt: number; refreshExpiresAt: number;
}
export interface Secrets {
  loginKey?: string; mcpClientSecret?: string;
  anilistClientId?: string; anilistClientSecret?: string;
  anilistToken?: { accessToken: string; expiresAt: number };
  grants?: StoredGrant[];
}
export interface SecretStore { read(): Promise<Secrets>; update(change: (s: Secrets) => void): Promise<void> }
export const secret = () => randomBytes(32).toString('base64url');
export function vaultPath(): string {
  return process.platform === 'win32'
    ? join(process.env.LOCALAPPDATA || join(homedir(), 'AppData', 'Local'), 'AniListManagerMCP', 'credentials.dpapi')
    : join(homedir(), '.config', 'anilist-manager-mcp', 'credentials.secrets.json');
}

// Secrets travel over stdin/stdout pipes, never command-line arguments or logs.
export function powershellPipe(script: string, input: string): Promise<string> {
  return new Promise((resolve, reject) => {
    const p = spawn('powershell.exe', ['-NoProfile', '-NonInteractive', '-Command', script], { windowsHide: true, stdio: ['pipe', 'pipe', 'pipe'] });
    let output = '';
    p.stdout.setEncoding('utf8');
    p.stdout.on('data', (s: string) => { output += s; });
    p.stderr.resume();
    p.on('error', () => reject(new AppError('VAULT_ERROR', 'Windows credential protection could not start.')));
    p.on('close', code => code === 0 ? resolve(output.trim()) : reject(new AppError('VAULT_ERROR', 'Windows credential protection failed.')));
    p.stdin.on('error', () => {});
    p.stdin.end(input);
  });
}
async function protect(text: string, decrypt = false): Promise<string> {
  if (process.platform !== 'win32') return text;
  const operation = decrypt ? 'Unprotect' : 'Protect';
  const script = `Add-Type -AssemblyName System.Security; $b=[Convert]::FromBase64String([Console]::In.ReadToEnd()); $r=[Security.Cryptography.ProtectedData]::${operation}($b,$null,[Security.Cryptography.DataProtectionScope]::CurrentUser); [Console]::Write([Convert]::ToBase64String($r))`;
  const result = await powershellPipe(script, decrypt ? text : Buffer.from(text).toString('base64'));
  return decrypt ? Buffer.from(result, 'base64').toString('utf8') : result;
}

export class Vault implements SecretStore {
  private queue: Promise<void> = Promise.resolve();
  constructor(readonly path = vaultPath()) {}
  async read(): Promise<Secrets> {
    try { return JSON.parse(await protect(await readFile(this.path, 'utf8'), true)) as Secrets; }
    catch (error) {
      if ((error as NodeJS.ErrnoException).code === 'ENOENT') return {};
      throw new AppError('VAULT_ERROR', 'Cannot read credentials. Use the same OS account that ran setup; see README recovery instructions.');
    }
  }
  update(change: (s: Secrets) => void): Promise<void> {
    const job = this.queue.then(async () => {
      await mkdir(dirname(this.path), { recursive: true, mode: 0o700 });
      if (process.platform !== 'win32') await chmod(dirname(this.path), 0o700);
      // setup/auth/revoke are separate processes: guard the read-modify-write cycle,
      // not just the final rename, so they cannot overwrite each other's changes.
      const release = await lockfile.lock(this.path, { realpath: false, retries: { retries: 30, minTimeout: 50, maxTimeout: 250 }, stale: 10_000 });
      try {
        const data = await this.read();
        change(data);
        const temp = `${this.path}.${randomBytes(8).toString('hex')}.tmp`;
        await writeFile(temp, await protect(JSON.stringify(data)), { mode: 0o600, flag: 'wx' });
        await rename(temp, this.path);
        if (process.platform !== 'win32') await chmod(this.path, 0o600);
      } finally { await release(); }
    });
    this.queue = job.catch(() => {});
    return job;
  }
}
