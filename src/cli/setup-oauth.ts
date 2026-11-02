// Optional OAuth client setup for the HTTP transport.
import { input, password } from '@inquirer/prompts';
import { Vault, secret, vaultPath } from '../security/vault.js';
import { publicError } from '../errors.js';

try {
  const vault = new Vault();
  await vault.update(s => { s.loginKey ||= secret(); s.mcpClientSecret ||= secret(); });
  if (!process.argv.includes('--generate-only')) {
    const existing = await vault.read();
    const clientId = await input({ message: 'AniList client ID (from https://anilist.co/settings/developer):', default: existing.anilistClientId, validate: v => /^\d+$/.test(v) || 'Enter the numeric client ID.' });
    const clientSecret = await password({ message: 'AniList client secret (input hidden):', mask: '*' });
    if (!clientSecret.trim()) throw new Error('A client secret is required.');
    await vault.update(s => { s.anilistClientId = clientId; s.anilistClientSecret = clientSecret.trim(); delete s.anilistToken; });
  }
  console.log(`Credentials protected outside this project at: ${vaultPath()}`);
  console.log('OAuth client ID for an HTTP MCP harness: anilist-manager-chatgpt');
  console.log('Use npm run copy-secret -- client or npm run copy-secret -- login to copy a secret without printing it.');
} catch (error) { console.error(publicError(error).message); process.exitCode = 1; }
