# Optional authenticated HTTP MCP

Use local stdio from the main README unless your harness needs a remote URL. This transport serves the same tools over Streamable HTTP, with separate OAuth protecting all MCP requests. It requires no plugin packaging.

For hosting independently of your computer, use the [Cloudflare deployment guide](cloud.md). That version persists OAuth sessions and approvals in a Durable Object; the local HTTP process described below keeps pending approvals in memory.

These npm script commands are for a source checkout; the default installed command is the simpler stdio server.

1. Save your AniList access token with `npm run setup`, or use ANILIST_ACCESS_TOKEN in the server environment.
2. Run `npm run setup:oauth -- --generate-only` to generate HTTP MCP credentials. This does not ask for AniList application credentials.
3. Configure `.env` from `.env.example`. PUBLIC_URL must be the canonical HTTP loopback origin or public HTTPS origin, with no path/query. For local testing use `http://127.0.0.1:8787`.
4. Add your harness's exact OAuth callback URI to OAUTH_REDIRECT_URIS. Add its browser origin to ALLOWED_ORIGINS if it sends browser requests directly. No wildcards are accepted.
5. Run `npm run start:http`. Connect the harness to `PUBLIC_URL/mcp` using a predefined OAuth client with S256 PKCE.

The existing fixed OAuth client ID is `anilist-manager-chatgpt`; that legacy identifier does not restrict the model provider. Copy its secret locally using `npm run copy-secret -- client`. Never use the AniList token as the MCP client secret.

Discovery endpoints:

- `/.well-known/oauth-protected-resource/mcp`
- `/.well-known/oauth-authorization-server`

Authorization endpoint: `/authorize`. Token endpoint: `/token`. Supported client authentication: client_secret_post. Scopes: anilist:read and anilist:write. Requests must use the resource identifier advertised by discovery. This implementation uses predefined client credentials; automatic client registration and CIMD are not implemented.

At the owner login page, paste the key copied with `npm run copy-secret -- login`, review and allow the connection. Access tokens expire after one hour; refresh tokens rotate and expire after 30 days. The encrypted vault persists their hashes. `npm run revoke` invalidates MCP tokens; `npm run revoke -- --rotate` also replaces the login/client secrets (restart and update harness settings afterward).

HTTP mode retains independent browser approval for every write. The stdio `confirmed:true` argument cannot bypass HTTP approval. A write first returns its preview and approval_url. Open it yourself, log in, review and approve. Repeat the same tool arguments with confirmation_id to execute. Pending approvals expire and do not survive restart. To just preview, set dry_run:true.

For an HTTPS development tunnel, install ngrok using its official Windows instructions (`winget install ngrok -s msstore`), then run `npm run tunnel` in a separate terminal. It prompts for the ngrok token without echoing it and disables request inspection. Set PUBLIC_URL to its actual HTTPS origin and restart the HTTP server. Only tunnel port 8787. Changing PUBLIC_URL requires reauthorization because the OAuth issuer/resource changes.

To test this mode, run `npm run inspector:http`, add an HTTP server, enter its static OAuth credentials in Server Settings → OAuth Settings, copy the displayed callback URI into OAUTH_REDIRECT_URIS and restart the HTTP server before connecting. Follow the Inspector's secret-storage guidance for its own saved credentials.

The server binds to loopback, validates Host and Origin, requires OAuth for initialization and all tools, and never logs secrets or request URLs. Public discovery and `/health` are intentionally available without authentication. Do not weaken these protections when exposing the server through a tunnel.
