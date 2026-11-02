import { Client } from '@modelcontextprotocol/sdk/client/index.js';
import { StdioClientTransport, getDefaultEnvironment } from '@modelcontextprotocol/sdk/client/stdio.js';
import { fileURLToPath } from 'node:url';
import { publicError } from '../errors.js';

const client = new Client({ name: 'anilist-smoke-check', version: '1.0.0' });
const transport = new StdioClientTransport({ command: process.execPath, args: [fileURLToPath(new URL('../index.js', import.meta.url))],
  env: { ...getDefaultEnvironment(), ...(process.env.ANILIST_ACCESS_TOKEN ? { ANILIST_ACCESS_TOKEN: process.env.ANILIST_ACCESS_TOKEN } : {}) }, stderr: 'pipe' });
transport.stderr?.on('data', () => {});
try {
  await client.connect(transport);
  const tools = await client.listTools();
  if (tools.tools.length !== 19) throw new Error('Expected 19 tools.');
  console.log('PASS: real stdio MCP initialization and discovery of all 19 tools.');
  const checks: [string, Record<string, unknown>][] = process.argv.includes('--discovery-only') ? [] : [
    ['get_my_anilist_profile', {}], ['get_my_anime_list', { per_page: 5 }], ['get_my_manga_list', { per_page: 5 }],
    ['get_currently_watching', { per_page: 5 }], ['search_anime', { query: 'Cowboy Bebop', per_page: 3 }],
    ['search_manga', { query: 'Berserk', per_page: 3 }], ['get_anime_details', { media_id: 1 }],
    ['get_manga_details', { media_id: 30002 }], ['get_my_anime_statistics', {}]
  ];
  for (const [name, args] of checks) {
    const result = await client.callTool({ name, arguments: args });
    if (result.isError) {
      const payload = result.structuredContent as { error?: { code?: string } } | undefined;
      console.error(`FAIL: ${name} (${payload?.error?.code || 'TOOL_ERROR'}).`);
      if (payload?.error?.code === 'REAUTH_REQUIRED') console.error('Save an AniList access token with npm run setup, then rerun npm run smoke.');
      process.exitCode = 1;
      break;
    }
    console.log(`PASS: ${name} against live AniList.`);
  }
  console.log('This smoke check only reads AniList. It never adds, updates, or deletes entries.');
} catch (error) { console.error(publicError(error).message); process.exitCode = 1; }
finally { await client.close(); }
