import { describe, expect, it } from 'vitest';
import { harnessConfig } from '../src/cli/config.js';

describe('portable MCP harness configuration', () => {
  it('escapes Windows paths in Codex TOML', () => {
    const value = harnessConfig('codex', 'C:\\Program Files\\nodejs\\node.exe', 'C:\\Users\\Example Person\\anilist\\dist\\index.js');
    expect(value).toContain('command = "C:\\\\Program Files\\\\nodejs\\\\node.exe"');
    expect(value).toContain('tool_timeout_sec = 120');
    expect(value).not.toContain('ANILIST_ACCESS_TOKEN');
  });
  it.each(['claude', 'pi', 'json'])('generates valid %s MCP JSON using the actual installed path', harness => {
    expect(JSON.parse(harnessConfig(harness, '/usr/bin/node', '/opt/anilist/dist/index.js'))).toEqual({ mcpServers: { anilist: { command: '/usr/bin/node', args: ['/opt/anilist/dist/index.js'] } } });
  });
  it('rejects an unknown harness', () => { expect(() => harnessConfig('unknown')).toThrow(/config codex/); });
});
