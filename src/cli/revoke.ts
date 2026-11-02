import { Vault, secret } from '../security/vault.js';
import { publicError } from '../errors.js';
try {
  await new Vault().update(s => {
    s.grants = [];
    if (process.argv.includes('--rotate')) { s.loginKey = secret(); s.mcpClientSecret = secret(); }
  });
  console.log('All MCP access and refresh tokens revoked. AniList credentials are unchanged.');
  if (process.argv.includes('--rotate')) console.log('MCP login key and client secret rotated. Restart the HTTP server and update the harness OAuth client secret.');
} catch (error) { console.error(publicError(error).message); process.exitCode = 1; }
