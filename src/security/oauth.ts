import type { Response } from 'express';
import type { AuthorizationParams, OAuthServerProvider } from '@modelcontextprotocol/sdk/server/auth/provider.js';
import type { OAuthClientInformationFull, OAuthTokens, OAuthTokenRevocationRequest } from '@modelcontextprotocol/sdk/shared/auth.js';
import type { AuthInfo } from '@modelcontextprotocol/sdk/server/auth/types.js';
import { InvalidGrantError, InvalidScopeError, InvalidTargetError, InvalidTokenError } from '@modelcontextprotocol/sdk/server/auth/errors.js';
import type { SecretStore, StoredGrant } from './vault.js';
import { secret, hash, equal } from './crypto.js';
import { AppError } from '../errors.js';
import type { Config } from '../config.js';

interface PendingAuth { client: OAuthClientInformationFull; params: AuthorizationParams; expiresAt: number }
interface Code extends PendingAuth { challenge: string }
interface SavedPending { clientId: string; params: Omit<AuthorizationParams, 'resource'> & { resource?: string }; expiresAt: number; challenge?: string }
export interface OAuthState { pending: [string, SavedPending][]; codes: [string, SavedPending][] }
export const CLIENT_ID = 'anilist-manager-chatgpt';
export const SCOPES = ['anilist:read', 'anilist:write'];
export class PersonalOAuth implements OAuthServerProvider {
  private pending = new Map<string, PendingAuth>();
  private codes = new Map<string, Code>();
  readonly resource: string;
  readonly issuer: string;
  readonly clientsStore;
  constructor(readonly config: Config, private store: SecretStore, private loginKey: string, clientSecret: string) {
    this.resource = `${config.publicUrl}/mcp`;
    this.issuer = new URL(config.publicUrl).href;
    const client: OAuthClientInformationFull = { client_id: CLIENT_ID, client_secret: clientSecret, client_secret_expires_at: 0,
      client_name: 'Personal AniList Manager', redirect_uris: config.redirectUris, token_endpoint_auth_method: 'client_secret_post',
      grant_types: ['authorization_code', 'refresh_token'], response_types: ['code'], scope: SCOPES.join(' ') };
    this.clientsStore = { getClient: (id: string) => id === CLIENT_ID ? client : undefined };
  }
  checkLogin(key: string): boolean { return equal(key, this.loginKey); }
  exportState(): OAuthState {
    const save = (p: PendingAuth | Code): SavedPending => ({ clientId: p.client.client_id, params: { ...p.params, resource: p.params.resource?.href }, expiresAt: p.expiresAt, ...('challenge' in p ? { challenge: p.challenge } : {}) });
    return { pending: [...this.pending].filter(([,p]) => p.expiresAt > Date.now()).map(([k,p]) => [k, save(p)]), codes: [...this.codes].filter(([,p]) => p.expiresAt > Date.now()).map(([k,p]) => [k, save(p)]) };
  }
  restoreState(state?: OAuthState): void {
    this.pending.clear(); this.codes.clear();
    const restore = (p: SavedPending): PendingAuth | undefined => {
      const client = this.clientsStore.getClient(p.clientId);
      if (!client || p.expiresAt <= Date.now()) return;
      return { client, expiresAt: p.expiresAt, params: { ...p.params, resource: p.params.resource ? new URL(p.params.resource) : undefined } };
    };
    for (const [key,p] of state?.pending || []) { const restored = restore(p); if (restored) this.pending.set(key, restored); }
    for (const [key,p] of state?.codes || []) { const restored = restore(p); if (restored && p.challenge) this.codes.set(key, { ...restored, challenge: p.challenge }); }
  }
  private checkResource(resource?: URL): void { if (!resource || resource.href !== this.resource) throw new InvalidTargetError('Use the exact resource from protected resource metadata.'); }
  async authorize(client: OAuthClientInformationFull, params: AuthorizationParams, res: Response): Promise<void> {
    this.checkResource(params.resource);
    const scopes = params.scopes?.length ? params.scopes : SCOPES;
    if (scopes.some(s => !SCOPES.includes(s))) throw new InvalidScopeError('Unsupported scope.');
    if (!/^[A-Za-z0-9_-]{43}$/.test(params.codeChallenge)) throw new InvalidGrantError('Invalid S256 code challenge.');
    for (const [k, p] of this.pending) if (p.expiresAt <= Date.now()) this.pending.delete(k);
    for (const [k, p] of this.codes) if (p.expiresAt <= Date.now()) this.codes.delete(k);
    if (this.pending.size >= 100) throw new InvalidGrantError('Too many pending authorization requests.');
    const ticket = secret();
    this.pending.set(ticket, { client, params: { ...params, scopes }, expiresAt: Date.now() + 300_000 });
    // Ticket cannot issue tokens on its own. Browser login + CSRF + PKCE are required.
    res.redirect(303, `${this.config.publicUrl}/login/${ticket}`);
  }
  getPending(ticket: string): PendingAuth {
    const p = this.pending.get(ticket);
    if (!p || p.expiresAt <= Date.now()) { this.pending.delete(ticket); throw new AppError('AUTH_EXPIRED', 'Authorization expired. Reconnect from your MCP harness.'); }
    return p;
  }
  complete(ticket: string, allow: boolean): string {
    const p = this.getPending(ticket);
    this.pending.delete(ticket);
    const redirect = new URL(p.params.redirectUri);
    if (p.params.state !== undefined) redirect.searchParams.set('state', p.params.state);
    redirect.searchParams.set('iss', this.issuer);
    if (!allow) redirect.searchParams.set('error', 'access_denied');
    else {
      const code = secret();
      this.codes.set(hash(code), { ...p, challenge: p.params.codeChallenge, expiresAt: Date.now() + 60_000 });
      redirect.searchParams.set('code', code);
    }
    return redirect.href;
  }
  private getCode(client: OAuthClientInformationFull, code: string): Code {
    const c = this.codes.get(hash(code));
    if (!c || c.client.client_id !== client.client_id || c.expiresAt <= Date.now()) throw new InvalidGrantError('Invalid or expired authorization code.');
    return c;
  }
  async challengeForAuthorizationCode(client: OAuthClientInformationFull, code: string): Promise<string> { return this.getCode(client, code).challenge; }
  async exchangeAuthorizationCode(client: OAuthClientInformationFull, code: string, _verifier?: string, redirectUri?: string, resource?: URL): Promise<OAuthTokens> {
    this.checkResource(resource);
    const c = this.getCode(client, code);
    if (redirectUri !== c.params.redirectUri) throw new InvalidGrantError('Redirect URI mismatch.');
    this.codes.delete(hash(code));
    return this.issue(client.client_id, c.params.scopes!);
  }
  private async issue(clientId: string, scopes: string[], replaceHash?: string): Promise<OAuthTokens> {
    const access = secret(), refresh = secret(), now = Math.floor(Date.now() / 1000);
    const grant: StoredGrant = { clientId, scopes, resource: this.resource, accessHash: hash(access), refreshHash: hash(refresh), accessExpiresAt: now + 3600, refreshExpiresAt: now + 30 * 86400 };
    await this.store.update(s => {
      const grants = (s.grants || []).filter(g => g.refreshExpiresAt > now && g.resource === this.resource);
      if (replaceHash && !grants.some(g => g.refreshHash === replaceHash)) throw new InvalidGrantError('Refresh token was already used or revoked.');
      s.grants = [...grants.filter(g => g.refreshHash !== replaceHash), grant].slice(-100);
    });
    return { access_token: access, refresh_token: refresh, token_type: 'Bearer', expires_in: 3600, scope: scopes.join(' ') };
  }
  async exchangeRefreshToken(client: OAuthClientInformationFull, token: string, scopes?: string[], resource?: URL): Promise<OAuthTokens> {
    this.checkResource(resource);
    const h = hash(token);
    const grant = (await this.store.read()).grants?.find(g => g.refreshHash === h && g.clientId === client.client_id && g.resource === this.resource);
    if (!grant || grant.refreshExpiresAt <= Date.now() / 1000) throw new InvalidGrantError('Invalid or expired refresh token.');
    if (scopes?.some(s => !grant.scopes.includes(s))) throw new InvalidScopeError('Scope escalation is not allowed.');
    return this.issue(client.client_id, scopes?.length ? scopes : grant.scopes, h);
  }
  async verifyAccessToken(token: string): Promise<AuthInfo> {
    const g = (await this.store.read()).grants?.find(g => g.accessHash === hash(token) && g.resource === this.resource);
    if (!g || g.accessExpiresAt <= Date.now() / 1000) throw new InvalidTokenError('Invalid or expired access token.');
    return { token, clientId: g.clientId, scopes: g.scopes, expiresAt: g.accessExpiresAt, resource: new URL(g.resource) };
  }
  async revokeToken(client: OAuthClientInformationFull, request: OAuthTokenRevocationRequest): Promise<void> {
    const h = hash(request.token);
    await this.store.update(s => { s.grants = (s.grants || []).filter(g => g.clientId !== client.client_id || (g.accessHash !== h && g.refreshHash !== h)); });
  }
}
