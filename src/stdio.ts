import type { SecretStore } from './security/vault.js';
import { Vault } from './security/vault.js';
import { resolveTokenStore } from './anilist/token.js';
import { AniListClient } from './anilist/client.js';
import { AniListService } from './anilist/service.js';
import { Approvals } from './security/approvals.js';
import { buildMcpServer } from './mcp.js';

export function createStdioServer(store: SecretStore = resolveTokenStore(new Vault()), service = new AniListService(new AniListClient(store))) {
  // Local child process: access is controlled by the OS user/harness.
  // No HTTP endpoint is exposed in this mode.
  return buildMcpServer(service, new Approvals('', Date.now, 'harness'), {
    token: '', clientId: 'local-process', scopes: ['anilist:read', 'anilist:write']
  });
}
