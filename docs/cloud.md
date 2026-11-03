# Host your personal MCP server

This runs on your own Cloudflare account, independently of your computer. It is a standard Streamable HTTP MCP server; the same source still supports local stdio. Each deployment serves one AniList owner. Other people should deploy their own copy and credentials.

The tested deployment uses **Cloudflare for MCP/OAuth and durable approvals**, plus a **private Netlify function for AniList API calls**. AniList explicitly blocked the tested Cloudflare egress IP; the same account token worked locally and through Netlify. Clients still connect to one Cloudflare `/mcp` URL. The Netlify endpoint uses a separate random backend key and accepts no anonymous requests. It is not a general-purpose proxy or a second MCP server.

Cloudflare Workers and SQLite Durable Objects are available on the Free plan, with usage quotas. This setup does not enable a paid plan, buy a domain or require a payment method. Requests stop if your free allowance is exhausted. Check current [Workers limits](https://developers.cloudflare.com/workers/platform/limits/) and [Durable Objects pricing](https://developers.cloudflare.com/durable-objects/platform/pricing/) before changing plans. The HTTPS workers.dev address is provided by Cloudflare.

## Deploy from a source checkout

Requires Node.js 22.19+ and a free Cloudflare account. In the project terminal:

Windows PowerShell: use `npm.cmd` in place of `npm` if PowerShell blocks `npm.ps1`. You do not need to change the execution policy.

```sh
npm ci
npm exec -- wrangler login
npm run cloud:check
npm run cloud:test
npm run cloud:deploy
```

Approve Wrangler in the browser. `cloud:deploy` creates the Worker, a SQLite-backed Durable Object, and random 256-bit MCP authentication secrets. It saves the canonical public URL in ignored `cloud-deployment.json`, protects local keys using the existing OS vault, and uploads credentials through stdin to Workers Secrets. It never prints them. First deployment returns only setup errors until authentication and the canonical URL have been configured. New workers.dev DNS/TLS provisioning can take a few minutes.

If an unexpired AniList token is already saved locally, deployment uploads it. Otherwise run:

```sh
npm run cloud:token
```

Paste your **AniList account access token** at the hidden prompt. This verifies your profile, saves the token locally and uploads it to Workers Secrets. It makes no library changes. The AniList app's numeric client ID and client secret are different credentials and cannot replace the access token. If you need to obtain an account token, run `npm run setup:oauth`, enter your own AniList app credentials privately, then `npm run auth` and approve the browser authorization. The app's redirect URI must be `http://127.0.0.1:8765/callback`. Run `npm run cloud:deploy` afterward to upload the saved token.

The cloud server does not need your AniList application client secret. It only needs the resulting account token. Replace an expired/revoked token with `npm run cloud:token`. Never paste secrets into chat, URL query parameters or shell command arguments.

## Configure the private Netlify backend

If the live smoke check returns `UPSTREAM_IP_BLOCKED`, stop retrying from that host. You can contact AniList support about the blocked hosting IP. The tested alternative is a private backend in your own Netlify account, whose public AniList access was verified before uploading account credentials.

1. Create a free Netlify account, or use your existing free team. Create a **new empty project** in the Netlify dashboard; do not reuse another website. Copy its **Project ID** from Project configuration → General → Project details. Do not attach a Git repository or select a paid plan.
2. Sign in to Netlify's official CLI:

   ```sh
   npm exec --yes --package=netlify-cli@27.16.2 -- netlify login
   ```

3. Run this, replacing `YOUR-PROJECT-ID` with that non-secret ID:

   ```sh
   npm run cloud:deploy -- --relay-site YOUR-PROJECT-ID
   npm run cloud:smoke -- --account
   ```

The helper resolves the project's HTTPS address, generates a separate backend key, uploads both backend credentials as **secret production environment variables**, bundles the function with its dependencies, and deploys it. It then configures Cloudflare to use that private backend. The AniList token is read from Netlify's own environment, rather than forwarded from Cloudflare in relay requests. The backend sends it only to the fixed official AniList GraphQL endpoint. It does not accept a caller-selected destination.

This uses the CLI's existing Netlify login (or NETLIFY_AUTH_TOKEN from a private process environment). Credentials never appear in command arguments or generated config. `.netlify` state, generated bundles and `cloud-deployment.json` are ignored by Git. The helper refuses projects connected to a Git repository to avoid replacing an unrelated site. Subsequent `cloud:deploy` and `cloud:token` commands automatically update both providers. The Netlify project is manually deployed; GitHub pushes alone do not redeploy it.

Netlify's free/legacy Starter plan also has usage limits; this setup does not upgrade it or enable paid services. Monitor the account's usage dashboard. The backend enforces 30 requests per minute, and Cloudflare serializes AniList calls at 2.1-second intervals. Plaintext credentials stay in protected provider environment storage and your local vault, outside source control. Both hosting providers process library data; no private request payloads are logged by the application.

## Add the hosted server to ChatGPT

Use the **Add custom MCP server** dialog shown in ChatGPT Settings → Plugins (or your workspace's equivalent MCP creation screen). The UI calls the connection a plugin; no separate plugin package or npm publication is needed.

1. Name: **AniList Manager**.
2. Connection: **Server URL**. Paste the `Cloud MCP URL` printed by deployment, including `/mcp`.
3. Authentication: **OAuth**. Open **Advanced OAuth settings** and choose a **predefined/configured client**, rather than automatic registration or CIMD.
4. Client ID: `anilist-manager-chatgpt`.
5. Client secret: run `npm run copy-secret -- client` on Windows and paste the clipboard into this field. This is the generated MCP client secret, **not** the AniList token or AniList application secret. Clear your clipboard afterward.
6. Token endpoint authentication method: **client_secret_post** (client secret in POST body). Default scopes: `anilist:read anilist:write`.
7. Use discovery for the remaining settings. If manual fields are displayed, use the values below, replacing `YOUR-ORIGIN` with the HTTPS origin printed by deployment.

| Setting | Value |
| --- | --- |
| Authorization endpoint | `YOUR-ORIGIN/authorize` |
| Token endpoint | `YOUR-ORIGIN/token` |
| Resource / audience | `YOUR-ORIGIN/mcp` |
| Issuer | `YOUR-ORIGIN/` (including trailing slash) |
| PKCE method | `S256` |
| Redirect URI | `https://chatgpt.com/connector_platform_oauth_redirect` |

Accept the trust checkbox and create the connection. Connect/install it for your own account if prompted. At the server's login page, run `npm run copy-secret -- login`, paste the owner key into the **Personal login key** field, review the permissions, and allow. Save that owner key in your password manager so you can approve requests from your phone. Keep the key private; anyone with both the configured client and owner credentials can connect to this personal server.

If ChatGPT displays a different callback URI, allowlist that exact URI using the Cloudflare dashboard: Workers & Pages → anilist-manager-mcp → Settings → Variables and Secrets → add text variable **OAUTH_REDIRECT_URIS** (comma-separated exact URIs). Save/deploy and reconnect. Never use wildcards. The default stable callback is supported because the server advertises and returns RFC 9207 issuer identification. Configuration can vary with ChatGPT plan, workspace permissions and UI version; [official authentication documentation](https://developers.openai.com/plugins/build/auth) explains the supported OAuth options.

Start a new Work conversation, enable the connection and ask: **“Use AniList to show my profile and currently watching list.”** Then try: **“Recommend five anime I have not watched, using my library and scores.”** The agent must fetch all relevant library pages. No computer or local tunnel needs to remain running. Availability of the custom connection in the ChatGPT mobile app depends on that app's current feature support and your account; hosting removes the PC dependency but cannot enable client features that are absent. The same public URL can be used from a compatible web or mobile MCP harness.

Every HTTP write returns a preview and approval link. Open the link, enter your owner key, review and approve. Then tell the agent to repeat the same call with its confirmation ID. This protects writes even if a model tries to send `confirmed:true` without you. Destructive and bulk changes always require this approval. No change occurs just by opening or approving the page; execution requires the matching subsequent tool call. The cloud server allows five outstanding previews at once to bound private snapshot storage; finish/cancel them or let them expire before creating more.

## Verify and inspect

```sh
npm run build
npm run cloud:smoke
# Also require a successful live AniList profile read:
npm run cloud:smoke -- --account
```

The live smoke command verifies public HTTPS, access controls, OAuth/PKCE, discovery of all 19 tools with the real SDK client and temporary-grant revocation. It attempts a profile read and clearly reports if the account token is missing. With `--account`, it also runs the other eight read tools (list checks fetch one small page). It never calls a library write tool. The automated cloud tests use mocked API requests, force Durable Object restarts, and test graceful idle eviction to check durable recovery and single-use approval consumption.

For MCP Inspector, run `npm run inspector:http`, choose Streamable HTTP, enter the hosted `/mcp` URL and the same configured OAuth client settings. Copy Inspector's exact callback into the cloud OAUTH_REDIRECT_URIS variable before connecting. Browser-origin rejection requires allowlisting Inspector's exact origin in **ALLOWED_ORIGINS**, preserving `https://chatgpt.com`. No wildcard origins are supported. Keep Inspector's own authentication enabled.

## Updates, configuration and removal

Run `npm run cloud:deploy` after source updates. It preserves the canonical URL and uses the current local MCP keys. Keep the ignored `cloud-deployment.json` when redeploying from this machine. Set optional custom callbacks/origins through the Cloudflare dashboard; the helper always sets ALLOWED_ORIGINS to `https://chatgpt.com`, so reapply additional allowed origins after helper deployments. `wrangler deploy` by itself intentionally uses the unconfigured placeholder from the checked-in config; use the helper.

The Durable Object persists hashed MCP grants, OAuth tickets/codes, browser review session hashes, previews, single-use approval consumption and upstream rate-limit timing. Login throttling also survives restarts. Plaintext owner/client/AniList credentials reside in Workers Secrets. Preview snapshots contain private library fields such as notes until they expire and are pruned; Cloudflare hosts this personal data. Automatic request logging is disabled. Rotating MCP keys or changing canonical URL/callback configuration invalidates saved connections and previews.

The cloud source is organized as follows: `cloud/worker.ts` handles durable coordination and HTTP; `cloud/store.ts` keeps long-lived secrets out of stored state; `cloud/upstream.ts` selects the private API backend; `hosting/netlify/` contains that backend; `src/cli/cloud-deploy.ts` and `netlify-relay.ts` automate deployment; `scripts/cloud-smoke.mjs` verifies the public server. Local stdio continues to call AniList directly.

To revoke cloud MCP sessions and rotate owner/client keys, run `npm run revoke -- --rotate`, then `npm run cloud:deploy` and update/reconnect ChatGPT with the newly copied values. Local `npm run revoke` without rotation only affects the local vault; it does not revoke cloud sessions. To stop hosting completely, run `npm exec -- wrangler delete`, select this Worker and confirm deletion. Deleting its Durable Object namespace permanently removes persisted cloud grants/previews. Revoke the AniList token in AniList too if it should no longer be usable anywhere.

Implementation references: [Cloudflare native Node HTTP support](https://developers.cloudflare.com/workers/runtime-apis/nodejs/http/), [Workers Vitest testing](https://developers.cloudflare.com/workers/testing/vitest-integration/), [MCP authorization](https://modelcontextprotocol.io/specification/latest/basic/authorization).
