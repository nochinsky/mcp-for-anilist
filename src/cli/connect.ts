import spawn from 'cross-spawn';
import { fileURLToPath } from 'node:url';
import { AppError } from '../errors.js';

export function harnessCommand(harness: string, entry = fileURLToPath(new URL('../index.js', import.meta.url))) {
  const launch = [process.execPath, entry];
  if (harness === 'codex') return { command: 'codex', args: ['mcp', 'add', 'anilist', '--', ...launch] };
  if (harness === 'claude') return { command: 'claude', args: ['mcp', 'add', '--transport', 'stdio', '--scope', 'user', 'anilist', '--', ...launch] };
  if (harness === 'pi') return { command: 'pi', args: ['mcp', 'add', 'anilist', '--', ...launch] };
  throw new AppError('USAGE', 'Use: anilist-mcp connect codex | claude | pi');
}

export function connectHarness(harness: string) {
  const { command, args } = harnessCommand(harness);
  // cross-spawn resolves .cmd launchers safely on Windows without string-built
  // shell commands. Credentials never appear in these arguments/config entries.
  const result = spawn.sync(command, args, { stdio: 'inherit', windowsHide: true });
  if (result.error) throw new AppError('HARNESS_UNAVAILABLE', `Could not launch ${command}. Install its CLI and reopen the terminal, or use anilist-mcp config ${harness}.`);
  if (result.status !== 0) throw new AppError('HARNESS_SETUP_FAILED', `${command} could not register the server. Check its message above; use anilist-mcp config ${harness} for manual setup.`);
  console.log(`AniList MCP registered with ${harness}. Restart/reload that harness to discover its tools.`);
}
