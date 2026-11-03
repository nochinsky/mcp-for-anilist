import { cloudflareTest } from '@cloudflare/vitest-plugin';
import { defineConfig } from 'vitest/config';
export default defineConfig({
  plugins: [cloudflareTest({ wrangler: { configPath: './wrangler.jsonc' }, miniflare: { bindings: {
    PUBLIC_URL: 'https://anilist.test', OWNER_LOGIN_KEY: 'test-owner-key', MCP_CLIENT_SECRET: 'test-client-secret', ANILIST_ACCESS_TOKEN: 'test-anilist-token-not-real'
  } } })],
  test: { include: ['cloud/tests/**/*.test.ts'], testTimeout: 60_000, hookTimeout: 30_000 }
});
