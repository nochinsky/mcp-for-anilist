// Optional HTTP transport. Local harnesses use index.ts (stdio).
import { createApp } from './app.js';
import { loadConfig } from './config.js';
import { Vault } from './security/vault.js';
import { publicError } from './errors.js';

try {
  const config = loadConfig();
  const { app } = await createApp(config, new Vault());
  const http = app.listen(8787, '127.0.0.1', () => {
    console.log('AniList Manager listening at http://127.0.0.1:8787/mcp');
    console.log(`Canonical MCP resource: ${config.publicUrl}/mcp`);
    console.log('All MCP calls require OAuth. No secrets or request URLs are logged.');
  });
  http.requestTimeout = 180_000;
  http.on('error', () => { console.error('Cannot listen on 127.0.0.1:8787. Check whether the port is already in use.'); process.exitCode = 1; });
  const stop = () => { http.close(); setTimeout(() => process.exit(0), 3000).unref(); };
  process.on('SIGINT', stop); process.on('SIGTERM', stop);
} catch (error) { console.error(publicError(error).message); process.exitCode = 1; }
