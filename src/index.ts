import { StdioServerTransport } from '@modelcontextprotocol/sdk/server/stdio.js';
import { config } from 'dotenv';
import { fileURLToPath } from 'node:url';
import { createStdioServer } from './stdio.js';
import { publicError } from './errors.js';

config({ path: fileURLToPath(new URL('../.env', import.meta.url)), quiet: true });
try {
  const server = createStdioServer();
  await server.connect(new StdioServerTransport());
  // stdout is exclusively MCP JSON-RPC. No banners, logs, or tokens.
  process.stdin.on('end', () => { void server.close(); });
  const stop = () => { void server.close().finally(() => process.exit(0)); };
  process.on('SIGINT', stop); process.on('SIGTERM', stop);
} catch (error) { console.error(publicError(error).message); process.exitCode = 1; }
