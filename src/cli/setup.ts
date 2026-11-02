import { password } from '@inquirer/prompts';
import { Vault, vaultPath } from '../security/vault.js';
import { importAccessToken } from '../anilist/token.js';
import { publicError } from '../errors.js';

try {
  let value: string;
  if (process.argv.includes('--stdin')) {
    value = '';
    for await (const chunk of process.stdin) {
      value += chunk;
      if (value.length > 16384) throw new Error('Token input is too large.');
    }
  } else value = await password({ message: 'AniList access token (hidden; not the API client secret):', mask: '*' });
  const profile = await importAccessToken(value, new Vault());
  console.log(`AniList token verified for ${profile.name} and saved securely at ${vaultPath()}`);
  console.log('Next: anilist-mcp connect codex (or claude / pi) registers this server with your harness.');
} catch (error) { console.error(publicError(error).message); process.exitCode = 1; }
