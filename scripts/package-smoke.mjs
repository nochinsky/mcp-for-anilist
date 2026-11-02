import { execFileSync } from 'node:child_process';
import { mkdir, mkdtemp, readFile, writeFile, realpath, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { basename, dirname, join, resolve } from 'node:path';
import { pathToFileURL } from 'node:url';
import assert from 'node:assert/strict';

const npmCli = process.env.npm_execpath;
if (!npmCli) throw new Error('Run this check using npm run test:package.');
const root = resolve('.');
const artifacts = join(root, 'artifacts');
await mkdir(artifacts, { recursive: true });
const temp = await mkdtemp(join(tmpdir(), 'anilist-package-'));
let client;
let stage = 'pack';
function npm(args, cwd = root) {
  return execFileSync(process.execPath, [npmCli, ...args], { cwd, encoding: 'utf8', stdio: ['ignore', 'pipe', 'pipe'], maxBuffer: 5_000_000 });
}
try {
  const output = npm(['pack', '--json', '--pack-destination', artifacts]);
  const jsonStart = output.search(/\[\s*\{/);
  const [packed] = JSON.parse(output.slice(jsonStart));
  for (const file of packed.files) {
    assert(!/(^|\/)(\.env(?:\..*)?|node_modules|tests|\.git|mcp-config\.json)(\/|$)/.test(file.path), `Excluded file in package: ${file.path}`);
    assert(!/\.(dpapi|secrets\.json)$/.test(file.path), 'A credential file must never be packaged.');
  }
  assert(packed.files.some(f => f.path === 'dist/cli.js'));
  const archive = join(artifacts, packed.filename);
  stage = 'clean install';
  await writeFile(join(temp, 'package.json'), JSON.stringify({ name: 'anilist-package-check', version: '1.0.0', private: true, type: 'module' }));
  npm(['install', '--ignore-scripts', '--no-audit', '--no-fund', archive], temp);
  const installed = join(temp, 'node_modules', 'anilist-manager-mcp');
  const cli = join(installed, 'dist', 'cli.js');
  stage = 'installed CLI';
  const version = execFileSync(process.execPath, [cli, '--version'], { cwd: temp, encoding: 'utf8' }).trim();
  assert.equal(version, packed.version);
  const config = JSON.parse(execFileSync(process.execPath, [cli, 'config', 'pi'], { cwd: temp, encoding: 'utf8' }));
  // macOS resolves /var to /private/var when importing a module. Compare the
  // actual file identities rather than two spellings of the temporary path.
  assert.equal(await realpath(config.mcpServers.anilist.args[0]), await realpath(join(installed, 'dist', 'index.js')));
  const codex = execFileSync(process.execPath, [cli, 'config', 'codex'], { cwd: temp, encoding: 'utf8' });
  assert(codex.startsWith('[mcp_servers.anilist]'));
  stage = 'installed MCP process';
  const sdk = join(temp, 'node_modules', '@modelcontextprotocol', 'sdk', 'dist', 'esm', 'client');
  const { Client } = await import(pathToFileURL(join(sdk, 'index.js')).href);
  const { StdioClientTransport } = await import(pathToFileURL(join(sdk, 'stdio.js')).href);
  client = new Client({ name: 'clean-package-check', version: '1.0.0' });
  const transport = new StdioClientTransport({ command: process.execPath, args: [cli], cwd: temp, stderr: 'pipe' });
  transport.stderr?.on('data', () => {});
  await client.connect(transport);
  assert.equal((await client.listTools()).tools.length, 19);
  console.log(`PASS: ${packed.filename}: ${packed.files.length} allowed files, clean install without lifecycle scripts, CLI, host configuration, real MCP initialization and 19 tools.`);
  console.log(`Release archive: ${archive}`);
} catch {
  console.error(`Package check failed during ${stage}. No account operations were performed.`);
  process.exitCode = 1;
} finally {
  await client?.close();
  // Resolve and verify the exact generated directory before recursive cleanup.
  const target = await realpath(temp), base = await realpath(tmpdir());
  if (dirname(target) !== base || !basename(target).startsWith('anilist-package-')) throw new Error('Unexpected cleanup path.');
  await rm(target, { recursive: true, force: true, maxRetries: 5, retryDelay: 250 });
}
