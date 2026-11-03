import { DurableObject } from 'cloudflare:workers';
import { httpServerHandler } from 'cloudflare:node';
import { createServer } from 'node:http';
import type { Express } from 'express';
import type { Config } from '../src/config.js';
import { createApp } from '../src/app.js';
import { PersonalOAuth, type OAuthState } from '../src/security/oauth.js';
import { Approvals, type Approval, type ApprovalGate } from '../src/security/approvals.js';
import type { PageSessions } from '../src/security/pages.js';
import { hash } from '../src/security/crypto.js';
import { AniListClient } from '../src/anilist/client.js';
import { AniListService } from '../src/anilist/service.js';
import { CloudStore, type CloudSecrets, type StoredCredentials } from './store.js';
import { upstreamFetch, type RelayConfig } from './upstream.js';

export interface Env extends CloudSecrets, RelayConfig {
  PUBLIC_URL: string;
  OAUTH_REDIRECT_URIS?: string;
  ALLOWED_ORIGINS?: string;
  OWNER: DurableObjectNamespace<AniListOwner>;
}
interface Snapshot {
  fingerprint: string; credentials: StoredCredentials; oauth?: OAuthState; approvals: Approval[];
  sessions: [string, { keyHash: string; expires: number }][]; nextAt: number;
  traffic: { start: number; count: number }; login: { start: number; count: number };
}
const failure = (status: number, text: string) => new Response(text, { status, headers: { 'Cache-Control': 'no-store', 'X-Content-Type-Options': 'nosniff' } });
const list = (s = '') => s.split(',').map(x => x.trim()).filter(Boolean);
// Keep the native Node HTTP listener outside actor instances. Request handlers
// are registered only for the lifetime of a request, allowing idle actors to evict.
const applications = new Map<string, Express>();
const bridgeServer = createServer((req, res) => {
  const id = req.headers['x-anilist-internal-route'];
  const app = typeof id === 'string' ? applications.get(id) : undefined;
  delete req.headers['x-anilist-internal-route'];
  if (!app) { res.writeHead(503).end(); return; }
  app(req, res);
});
bridgeServer.listen(0);
const bridgeAddress = bridgeServer.address();
if (!bridgeAddress || typeof bridgeAddress === 'string') throw new Error('Native HTTP bridge failed to initialize.');
const bridge = httpServerHandler(bridgeAddress.port);
function config(env: Env): Config {
  const u = new URL(env.PUBLIC_URL);
  if (u.protocol !== 'https:' || u.origin !== env.PUBLIC_URL || u.hostname.endsWith('.invalid')) throw new Error('PUBLIC_URL must be configured.');
  const allowedOrigins = [u.origin, ...list(env.ALLOWED_ORIGINS)];
  for (const origin of allowedOrigins) if (new URL(origin).origin !== origin) throw new Error('Invalid origin.');
  const redirectUris = ['https://chatgpt.com/connector_platform_oauth_redirect', ...list(env.OAUTH_REDIRECT_URIS)];
  for (const uri of redirectUris) {
    const r = new URL(uri);
    if (r.username || r.password || r.hash || (r.protocol !== 'https:' && !(r.protocol === 'http:' && ['127.0.0.1', 'localhost'].includes(r.hostname)))) throw new Error('Invalid redirect URI.');
  }
  return { publicUrl: u.origin, allowedOrigins, redirectUris };
}

export class AniListOwner extends DurableObject<Env> {
  private ready: Promise<void>;
  private queue: Promise<unknown> = Promise.resolve();
  private saved!: Snapshot;
  private oauth!: PersonalOAuth;
  private approvals!: Approvals;
  private sessions: PageSessions = new Map();
  private client!: AniListClient;
  private app!: Express;
  constructor(ctx: DurableObjectState, env: Env) {
    super(ctx, env);
    this.ready = ctx.blockConcurrencyWhile(async () => {
      const cfg = config(env);
      const fingerprint = hash(JSON.stringify([env.PUBLIC_URL, env.OWNER_LOGIN_KEY, env.MCP_CLIENT_SECRET, cfg.redirectUris]));
      const prior = await ctx.storage.get<Snapshot>('state');
      this.saved = prior?.fingerprint === fingerprint ? prior : { fingerprint, credentials: { grants: [] }, approvals: [], sessions: [], nextAt: prior?.nextAt || 0, traffic: { start: 0, count: 0 }, login: { start: 0, count: 0 } };
      const store = new CloudStore(env, this.saved.credentials, () => this.persist());
      this.oauth = new PersonalOAuth(cfg, store, env.OWNER_LOGIN_KEY, env.MCP_CLIENT_SECRET);
      this.oauth.restoreState(this.saved.oauth);
      // Bound private preview snapshots below SQLite's 2 MB value limit, even
      // for bulk entries containing the maximum permitted Unicode notes.
      this.approvals = new Approvals(cfg.publicUrl, Date.now, 'browser', 5);
      this.approvals.restoreState(this.saved.approvals);
      this.sessions = new Map(this.saved.sessions.filter(([,s]) => s.expires > Date.now()));
      this.client = new AniListClient(store, upstreamFetch(env));
      this.client.restoreRateLimit(this.saved.nextAt);
      const gate: ApprovalGate = {
        mode: 'browser', get: id => this.approvals.get(id), approve: id => this.approvals.approve(id), deny: id => this.approvals.deny(id),
        authorize: async (...args) => {
          const result = this.approvals.authorize(...args);
          // Commit single-use consumption BEFORE the upstream mutation. A crash
          // after AniList receives a write must never restore a reusable approval.
          await this.persist();
          return result;
        }
      };
      const { app } = await createApp(cfg, store, new AniListService(this.client), { oauth: this.oauth, approvals: gate, sessions: this.sessions, cloud: true });
      this.app = app;
    });
  }
  private async persist(): Promise<void> {
    this.saved.oauth = this.oauth.exportState();
    this.saved.approvals = this.approvals.exportState();
    this.saved.sessions = [...this.sessions].filter(([,s]) => s.expires > Date.now());
    this.saved.nextAt = this.client.nextRequestAt();
    await this.ctx.storage.put('state', this.saved);
  }
  private limited(name: 'traffic' | 'login', limit: number, window: number): boolean {
    const bucket = this.saved[name];
    if (bucket.start + window <= Date.now()) { bucket.start = Date.now(); bucket.count = 0; }
    return ++bucket.count > limit;
  }
  async fetch(request: Request): Promise<Response> {
    const run = this.queue.then(async () => {
      await this.ready;
      const path = new URL(request.url).pathname;
      if (this.limited('traffic', 180, 60_000) || ((path.startsWith('/login/') || path.startsWith('/confirm/')) && this.limited('login', 30, 900_000))) {
        await this.persist();
        return failure(429, 'Too many requests. Wait before retrying.');
      }
      const route = crypto.randomUUID();
      applications.set(route, this.app);
      const forwarded = new Request(request);
      forwarded.headers.set('x-anilist-internal-route', route);
      try {
        const response = await bridge.fetch!(forwarded as Request<unknown, IncomingRequestCfProperties>, this.env, this.ctx as unknown as ExecutionContext);
        const body = await response.arrayBuffer();
        await this.persist();
        return new Response([204, 205, 304].includes(response.status) ? null : body, { status: response.status, statusText: response.statusText, headers: response.headers });
      } catch {
        // Do not log exceptions: request bodies can contain OAuth credentials.
        await this.persist();
        return failure(503, 'Request failed. Check the entry before retrying a library change.');
      } finally {
        applications.delete(route);
      }
    });
    this.queue = run.then(() => {}, () => {});
    return run;
  }
}

export default {
  async fetch(request: Request, env: Env): Promise<Response> {
    let cfg: Config;
    try { cfg = config(env); } catch { return failure(503, 'Cloud setup is incomplete.'); }
    if (!env.OWNER_LOGIN_KEY || !env.MCP_CLIENT_SECRET) return failure(503, 'Cloud secrets are not configured.');
    const url = new URL(request.url);
    const host = request.headers.get('host');
    if (url.origin !== cfg.publicUrl || (host && host !== new URL(cfg.publicUrl).host)) return failure(403, 'Unrecognized Host header.');
    const origin = request.headers.get('origin');
    if (origin && !cfg.allowedOrigins.includes(origin)) return failure(403, 'Unrecognized Origin header.');
    if (Number(request.headers.get('content-length')) > 262144) return failure(413, 'Request is too large.');
    if (['access_token', 'client_secret', 'token', 'key'].some(key => url.searchParams.has(key))) return failure(400, 'Credentials in URLs are prohibited.');
    const forwarded = new Request(request);
    forwarded.headers.set('host', url.host);
    return env.OWNER.getByName('owner').fetch(forwarded);
  }
} satisfies ExportedHandler<Env>;
