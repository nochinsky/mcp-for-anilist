import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import { createHash } from 'node:crypto';
import { Client } from '@modelcontextprotocol/sdk/client/index.js';
import { StreamableHTTPClientTransport } from '@modelcontextprotocol/sdk/client/streamableHttp.js';
import { Vault } from '../dist/security/vault.js';

// Read-only live verification. Secrets are loaded from the OS-protected vault,
// used in HTTPS POST bodies, and never printed. The temporary MCP grant is revoked.
const { publicUrl: base } = JSON.parse(await readFile(new URL('../cloud-deployment.json', import.meta.url), 'utf8'));
const s = await new Vault().read();
const callback = 'https://chatgpt.com/connector_platform_oauth_redirect';
let tokens, client;
const cookies = r => r.headers.getSetCookie().map(v => v.split(';')[0]).join('; ');
const post = (path, body, cookie) => fetch(new URL(path, base), { method: 'POST', headers: { 'Content-Type': 'application/x-www-form-urlencoded', ...(cookie ? { Cookie: cookie, Origin: base } : {}) }, body: new URLSearchParams(body), redirect: 'manual', signal: AbortSignal.timeout(30_000) });
try {
  assert.ok(s.loginKey && s.mcpClientSecret, 'Cloud setup keys are required.');
  assert.equal((await fetch(`${base}/health`)).status, 200, 'HTTPS health');
  assert.equal((await fetch(`${base}/mcp`)).status, 401, 'Anonymous MCP blocked');
  assert.equal((await fetch(`${base}/mcp`, { headers: { Origin: 'https://evil.invalid' } })).status, 403, 'Hostile Origin blocked');
  const metadata = await (await fetch(`${base}/.well-known/oauth-authorization-server`)).json();
  assert.equal(metadata.issuer, `${base}/`);
  assert.deepEqual(metadata.code_challenge_methods_supported, ['S256']);
  console.log('PASS: public HTTPS, OAuth discovery and anonymous/Origin protections.');
  const verifier = createHash('sha256').update(crypto.randomUUID()).digest('base64url');
  const challenge = createHash('sha256').update(verifier).digest('base64url');
  const query = new URLSearchParams({ client_id: 'anilist-manager-chatgpt', redirect_uri: callback, response_type: 'code', code_challenge: challenge, code_challenge_method: 'S256', resource: `${base}/mcp`, scope: 'anilist:read anilist:write', state: 'cloud-smoke' });
  const auth = await fetch(`${base}/authorize?${query}`, { redirect: 'manual' });
  assert.equal(auth.status, 303);
  const login = auth.headers.get('location');
  assert.equal(new URL(login).origin, base);
  const page = await fetch(login);
  const csrf = /name="csrf" value="([^"]+)"/.exec(await page.text())?.[1];
  assert.ok(csrf, 'CSRF form');
  const reviewed = await post(login, { csrf, action: 'review', key: s.loginKey }, cookies(page));
  assert.equal(reviewed.status, 200, 'Owner login');
  const approved = await post(login, { csrf, action: 'approve' }, `${cookies(page)}; ${cookies(reviewed)}`);
  assert.equal(approved.status, 303);
  const redirect = new URL(approved.headers.get('location'));
  assert.equal(redirect.origin + redirect.pathname, callback);
  assert.equal(redirect.searchParams.get('iss'), `${base}/`);
  assert.equal(redirect.searchParams.get('state'), 'cloud-smoke');
  const token = await post('/token', { grant_type: 'authorization_code', client_id: 'anilist-manager-chatgpt', client_secret: s.mcpClientSecret, code: redirect.searchParams.get('code'), code_verifier: verifier, redirect_uri: callback, resource: `${base}/mcp` });
  assert.equal(token.status, 200, 'PKCE exchange');
  tokens = await token.json();
  client = new Client({ name: 'live-cloud-smoke', version: '1' });
  await client.connect(new StreamableHTTPClientTransport(new URL(`${base}/mcp`), { requestInit: { headers: { Authorization: `Bearer ${tokens.access_token}` } } }));
  const { tools } = await client.listTools();
  assert.equal(tools.length, 19);
  assert.equal(tools.filter(t => t.annotations?.readOnlyHint).length, 9);
  console.log('PASS: real HTTPS OAuth, PKCE and MCP SDK discovery of all 19 tools.');
  const profile = await client.callTool({ name: 'get_my_anilist_profile', arguments: {} });
  if (profile.isError) {
    const data = JSON.parse(profile.content[0].text);
    if (typeof data.code === 'string' && /^[A-Z_]{1,60}$/.test(data.code)) console.log(`Account read error code: ${data.code}.`);
    if (Number.isInteger(data.details?.httpStatus)) console.log(`Upstream HTTP status: ${data.details.httpStatus}.`);
    if (typeof data.details?.networkReason === 'string' && /^[A-Z_]{1,40}$/.test(data.details.networkReason)) console.log(`Network diagnostic: ${data.details.networkReason}.`);
    assert.equal(data.code, 'REAUTH_REQUIRED', 'Account read failed unexpectedly');
    console.log('NOT CONFIGURED: AniList access token. Run npm run cloud:token. No live library changes were made.');
    if (process.argv.includes('--account')) process.exitCode = 1;
  } else {
    console.log('PASS: live AniList profile read.');
    if (process.argv.includes('--account')) {
      const reads = [
        ['get_my_anime_list', { page: 1, per_page: 5 }], ['get_my_manga_list', { page: 1, per_page: 5 }],
        ['get_currently_watching', { page: 1, per_page: 5, include_repeating: true }],
        ['search_anime', { query: 'Cowboy Bebop', per_page: 5 }], ['search_manga', { query: 'Berserk', per_page: 5 }],
        ['get_anime_details', { media_id: 1 }], ['get_manga_details', { media_id: 30002 }], ['get_my_anime_statistics', {}]
      ];
      for (const [name, args] of reads) {
        const result = await client.callTool({ name, arguments: args });
        assert.notEqual(result.isError, true, 'Live read tool failed');
        console.log(`PASS: live ${name}.`);
      }
    }
    console.log('No live library changes were made.');
  }
} catch {
  console.error('FAIL: live cloud verification did not complete. No secrets or response payloads were logged.');
  process.exitCode = 1;
} finally {
  await client?.close().catch(() => {});
  if (tokens) {
    try {
      const revoked = await post('/revoke', { client_id: 'anilist-manager-chatgpt', client_secret: s.mcpClientSecret, token: tokens.access_token });
      assert.equal(revoked.status, 200);
      assert.equal((await fetch(`${base}/mcp`, { headers: { Authorization: `Bearer ${tokens.access_token}` } })).status, 401);
      console.log('PASS: temporary MCP grant revoked.');
    } catch { console.error('FAIL: could not verify revocation of the temporary MCP grant.'); process.exitCode = 1; }
  }
}
