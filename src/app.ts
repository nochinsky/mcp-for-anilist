import express, { type ErrorRequestHandler } from 'express';
import { rateLimit } from 'express-rate-limit';
import { createMcpExpressApp } from '@modelcontextprotocol/sdk/server/express.js';
import { StreamableHTTPServerTransport } from '@modelcontextprotocol/sdk/server/streamableHttp.js';
import { mcpAuthRouter, createOAuthMetadata, getOAuthProtectedResourceMetadataUrl } from '@modelcontextprotocol/sdk/server/auth/router.js';
import { requireBearerAuth } from '@modelcontextprotocol/sdk/server/auth/middleware/bearerAuth.js';
import type { Config } from './config.js';
import type { SecretStore } from './security/vault.js';
import { PersonalOAuth, SCOPES } from './security/oauth.js';
import { Approvals, type ApprovalGate } from './security/approvals.js';
import { installPages, type PageSessions } from './security/pages.js';
import { AniListClient } from './anilist/client.js';
import { AniListService } from './anilist/service.js';
import { resolveTokenStore } from './anilist/token.js';
import { buildMcpServer } from './mcp.js';
import { AppError } from './errors.js';

export interface AppRuntime { oauth?: PersonalOAuth; approvals?: ApprovalGate; sessions?: PageSessions; cloud?: boolean }
export async function createApp(config: Config, store: SecretStore, service = new AniListService(new AniListClient(resolveTokenStore(store))), runtime: AppRuntime = {}) {
  const secrets = await store.read();
  if (!secrets.loginKey || !secrets.mcpClientSecret) throw new AppError('SETUP_REQUIRED', 'Run npm run setup:oauth -- --generate-only before starting the HTTP server.');
  const oauth = runtime.oauth || new PersonalOAuth(config, store, secrets.loginKey, secrets.mcpClientSecret);
  const approvals = runtime.approvals || new Approvals(config.publicUrl);
  const publicHost = new URL(config.publicUrl).hostname;
  const app = createMcpExpressApp({ host: '127.0.0.1', allowedHosts: ['127.0.0.1', 'localhost', publicHost] });
  app.disable('x-powered-by');
  app.set('trust proxy', false);
  app.use((req, res, next) => {
    const hosts = new Set(['127.0.0.1:8787', 'localhost:8787', new URL(config.publicUrl).host]);
    if (!hosts.has(req.headers.host || '')) { res.status(403).send('Unrecognized Host header.'); return; }
    const origin = req.headers.origin;
    if (origin && !config.allowedOrigins.includes(origin)) { res.status(403).send('Unrecognized Origin header.'); return; }
    res.setHeader('Cache-Control', 'no-store');
    // no-referrer turns navigation-mode HTML form POST origins into "null".
    // Preserve same-origin form authentication while suppressing cross-origin
    // referrers, including the OAuth callback. Opaque origins remain rejected.
    res.setHeader('Referrer-Policy', 'same-origin');
    res.setHeader('X-Content-Type-Options', 'nosniff');
    const callbackOrigins = [...new Set(config.redirectUris.map(uri => new URL(uri).origin))].join(' ');
    res.setHeader('Content-Security-Policy', `default-src 'none'; form-action 'self' ${callbackOrigins}; frame-ancestors 'none'; base-uri 'none'`);
    if (origin) { res.setHeader('Access-Control-Allow-Origin', origin); res.setHeader('Vary', 'Origin'); }
    res.setHeader('Access-Control-Allow-Headers', 'Authorization, Content-Type, MCP-Protocol-Version, MCP-Session-Id');
    res.setHeader('Access-Control-Allow-Methods', 'GET, POST, DELETE, OPTIONS');
    res.setHeader('Access-Control-Expose-Headers', 'WWW-Authenticate, MCP-Session-Id');
    if (req.method === 'OPTIONS') { res.status(204).end(); return; }
    // Access tokens/client secrets must only be sent in headers or POST bodies.
    if (Object.keys(req.query).some(k => ['access_token', 'client_secret', 'token', 'key'].includes(k))) { res.status(400).send('Credentials in URLs are prohibited.'); return; }
    next();
  });
  if (!runtime.cloud) app.use(rateLimit({ windowMs: 60_000, limit: 180, standardHeaders: true, legacyHeaders: false, validate: { xForwardedForHeader: false }, message: 'Too many requests. Retry later.' }));
  // The cloud Durable Object applies durable rate limits. Node memory-store
  // cleanup timers would unnecessarily keep a Durable Object active.
  const cloudLimits = runtime.cloud ? { authorizationOptions: { rateLimit: false as const }, tokenOptions: { rateLimit: false as const }, revocationOptions: { rateLimit: false as const } } : {};
  const options = { provider: oauth, issuerUrl: new URL(config.publicUrl), resourceServerUrl: new URL(oauth.resource), scopesSupported: SCOPES, resourceName: 'Personal AniList library', ...cloudLimits };
  const metadata = { ...createOAuthMetadata(options), authorization_response_iss_parameter_supported: true };
  app.get('/.well-known/oauth-authorization-server', (_req, res) => res.json(metadata));
  // SDK returns early validation errors directly/with redirects. Add RFC 9207 issuer to all authorization redirects.
  app.use('/authorize', (_req, res, next) => {
    const original = res.redirect.bind(res);
    res.redirect = ((statusOrUrl: number | string, url?: string) => {
      const target = new URL(typeof statusOrUrl === 'string' ? statusOrUrl : url!, config.publicUrl);
      // The SDK has validated redirect_uri before redirecting. Preserve the issuer
      // even on error responses and callbacks that have a pre-existing query.
      if (!(target.origin === config.publicUrl && target.pathname.startsWith('/login/'))) target.searchParams.set('iss', oauth.issuer);
      return original(typeof statusOrUrl === 'number' ? statusOrUrl : 302, target.href);
    }) as typeof res.redirect;
    next();
  });
  app.use(mcpAuthRouter(options));
  installPages(app, oauth, approvals, runtime.sessions, runtime.cloud);
  app.get('/health', (_req, res) => res.json({ status: 'ok', transport: 'streamable-http', mcpAuthRequired: true }));
  app.use('/mcp', requireBearerAuth({ verifier: oauth, requiredScopes: ['anilist:read'], expectedResource: new URL(oauth.resource), resourceMetadataUrl: getOAuthProtectedResourceMetadataUrl(new URL(oauth.resource)) }));
  app.post('/mcp', express.json({ limit: '256kb' }), async (req, res) => {
    const server = buildMcpServer(service, approvals, req.auth!);
    const transport = new StreamableHTTPServerTransport({ sessionIdGenerator: undefined, enableJsonResponse: true });
    res.on('close', () => { void transport.close(); void server.close(); });
    try { await server.connect(transport); await transport.handleRequest(req, res, req.body); }
    catch { if (!res.headersSent) res.status(500).json({ jsonrpc: '2.0', error: { code: -32603, message: 'Internal MCP transport error.' }, id: null }); }
  });
  app.all('/mcp', (_req, res) => res.status(405).set('Allow', 'POST').json({ error: 'Stateless Streamable HTTP accepts POST requests only.' }));
  const errors: ErrorRequestHandler = (_error, _req, res, _next) => { if (!res.headersSent) res.status(400).json({ error: 'Request failed. Check JSON syntax, size, and parameters.' }); };
  app.use(errors);
  return { app, oauth, approvals };
}
