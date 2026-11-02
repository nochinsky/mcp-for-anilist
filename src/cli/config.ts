import { fileURLToPath } from 'node:url';
import { AppError } from '../errors.js';

export function harnessConfig(harness: string, node = process.execPath, entry = fileURLToPath(new URL('../index.js', import.meta.url))): string {
  const server = { command: node, args: [entry] };
  if (harness === 'codex') return `[mcp_servers.anilist]\ncommand = ${JSON.stringify(node)}\nargs = [${JSON.stringify(entry)}]\ntool_timeout_sec = 120\n`;
  if (['claude', 'pi', 'json'].includes(harness)) return JSON.stringify({ mcpServers: { anilist: server } }, null, 2) + '\n';
  throw new AppError('USAGE', 'Use: anilist-mcp config codex | claude | pi | json');
}
