#!/usr/bin/env node
import { publicError, AppError } from './errors.js';

const command = process.argv[2] || 'serve';
try {
  switch (command) {
    case 'serve': await import('./index.js'); break;
    case 'setup': await import('./cli/setup.js'); break;
    case 'smoke': await import('./cli/smoke.js'); break;
    case 'http': await import('./http.js'); break;
    case 'connect': {
      const { connectHarness } = await import('./cli/connect.js');
      connectHarness(process.argv[3] || '');
      break;
    }
    case 'config': {
      const { harnessConfig } = await import('./cli/config.js');
      console.log(harnessConfig(process.argv[3] || 'json'));
      break;
    }
    case '--version': case '-v': console.log('1.0.0'); break;
    case '--help': case '-h': case 'help':
      console.log(`AniList MCP server\n\nUsage:\n  anilist-mcp                     Start the stdio MCP server\n  anilist-mcp setup               Verify and save an AniList token (hidden prompt)\n  anilist-mcp connect codex       Register this installation with Codex\n  anilist-mcp connect claude      Register with Claude Code\n  anilist-mcp connect pi          Register with Pi's built-in MCP\n  anilist-mcp config codex        Print Codex TOML for manual setup\n  anilist-mcp config claude       Print Claude Code MCP JSON\n  anilist-mcp config pi           Print Pi MCP JSON\n  anilist-mcp smoke               Test all read tools against your AniList account\n  anilist-mcp smoke --discovery-only   Test MCP startup without an account\n\nANILIST_ACCESS_TOKEN in your harness environment overrides the saved token.\nNo arguments starts the MCP process; stdout contains protocol messages only.`);
      break;
    default: throw new AppError('USAGE', 'Unknown command. Run anilist-mcp --help.');
  }
} catch (error) { console.error(publicError(error).message); process.exitCode = 1; }
