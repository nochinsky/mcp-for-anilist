import { afterEach, describe, expect, it } from 'vitest';
import { Client } from '@modelcontextprotocol/sdk/client/index.js';
import { InMemoryTransport } from '@modelcontextprotocol/sdk/inMemory.js';
import { StdioClientTransport, getDefaultEnvironment } from '@modelcontextprotocol/sdk/client/stdio.js';
import { resolve } from 'node:path';
import { tmpdir } from 'node:os';
import { pathToFileURL } from 'node:url';
import { createStdioServer } from '../src/stdio.js';
import { AniListClient } from '../src/anilist/client.js';
import { AniListService } from '../src/anilist/service.js';
import { apiMock, memoryStore, secrets, media } from './helpers.js';

const clients: Client[] = [];
afterEach(async () => { await Promise.all(clients.splice(0).map(c => c.close())); });
const payload = (r: Awaited<ReturnType<Client['callTool']>>) => JSON.parse((r.content as { text: string }[])[0]!.text);
async function connect() {
  const store = memoryStore(secrets()); const mock = apiMock();
  const server = createStdioServer(store, new AniListService(new AniListClient(store, mock.fetcher, async () => {})));
  const [local, remote] = InMemoryTransport.createLinkedPair();
  await server.connect(remote);
  const client = new Client({ name: 'local-harness-test', version: '1' }); clients.push(client);
  await client.connect(local);
  return { client, mock };
}

describe('plain local MCP harness', () => {
  it('exposes all 19 tools with no OAuth metadata or browser dependency', async () => {
    const { client } = await connect();
    const tools = (await client.listTools()).tools;
    expect(tools).toHaveLength(19);
    expect(tools.every(t => !t._meta?.securitySchemes)).toBe(true);
  });
  it.each([
    ['add_anime_to_list', { media_id: 1, status: 'PLANNING' }, true],
    ['add_manga_to_list', { media_id: 1, status: 'PLANNING' }, true],
    ['update_anime_progress', { media_id: 1, progress: 4 }, false],
    ['update_manga_progress', { media_id: 1, progress: 4 }, false],
    ['update_anime_status', { media_id: 1, status: 'PAUSED' }, false],
    ['update_anime_score', { media_id: 1, score: 9.5 }, false],
    ['update_manga_score', { media_id: 1, score: 9.5 }, false],
    ['update_list_entry', { type: 'MANGA', media_id: 1, changes: { priority: 1 } }, false]
  ] as const)('executes ordinary %s requests directly', async (name, args, add) => {
    const { client, mock } = await connect();
    if (add) mock.setMedia({ ...media, mediaListEntry: null });
    const r = await client.callTool({ name, arguments: args });
    expect(r.isError).not.toBe(true); expect(payload(r).completed).toBe(true);
    expect(mock.requests.filter(r => r.query.startsWith('mutation'))).toHaveLength(1);
  });
  it.each([
    ['remove_list_entry', { type: 'ANIME', media_id: 1 }],
    ['bulk_update_entries', { entries: [{ type: 'ANIME', media_id: 1, changes: { progress: 4 } }] }],
    ['update_anime_progress', { media_id: 1, progress: 1 }]
  ] as const)('requires the exact preview and harness confirmation for %s', async (name, args) => {
    const { client, mock } = await connect();
    const p = payload(await client.callTool({ name, arguments: { ...args, confirmed: true } }));
    expect(p.requires_confirmation).toBe(true); expect(p.approval_url).toBeUndefined();
    expect(mock.requests.some(r => r.query.startsWith('mutation'))).toBe(false);
    expect((await client.callTool({ name, arguments: { ...args, confirmation_id: p.confirmation_id } })).isError).toBe(true);
    const r = await client.callTool({ name, arguments: { ...args, confirmation_id: p.confirmation_id, confirmed: true } });
    expect(r.isError).not.toBe(true); expect(payload(r).completed).toBe(true);
    expect(mock.requests.filter(r => r.query.startsWith('mutation'))).toHaveLength(1);
  });
  it('supports dry runs without changing AniList', async () => {
    const { client, mock } = await connect();
    const r = await client.callTool({ name: 'update_anime_progress', arguments: { media_id: 1, progress: 5, dry_run: true } });
    expect(payload(r).dry_run).toBe(true);
    expect(mock.requests.some(r => r.query.startsWith('mutation'))).toBe(false);
  });
  it('starts a real stdio child process from an unrelated working directory', async () => {
    const transport = new StdioClientTransport({ command: process.execPath, cwd: tmpdir(),
      args: ['--import', pathToFileURL(resolve('node_modules/tsx/dist/loader.mjs')).href, '--import', pathToFileURL(resolve('tests/fixtures/stdio-fetch.mjs')).href, resolve('src/index.ts')],
      env: { ...getDefaultEnvironment(), ANILIST_ACCESS_TOKEN: 'synthetic-stdio-test-access-token' }, stderr: 'pipe' });
    let stderr = ''; transport.stderr?.on('data', chunk => { stderr += chunk; });
    const client = new Client({ name: 'spawned-harness-test', version: '1' }); clients.push(client);
    await client.connect(transport);
    expect((await client.listTools()).tools).toHaveLength(19);
    expect(payload(await client.callTool({ name: 'get_my_anilist_profile', arguments: {} })).id).toBe(42);
    const changed = payload(await client.callTool({ name: 'update_anime_progress', arguments: { media_id: 1, progress: 4 } }));
    expect(changed.completed).toBe(true);
    expect(changed.results[0].result.entry.progress).toBe(4);
    expect(stderr).not.toContain('synthetic-stdio-test-access-token');
    expect(stderr).not.toContain('SyntaxError');
  }, 20000);
});
