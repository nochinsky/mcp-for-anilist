import type { SecretStore } from '../security/vault.js';
import { AppError } from '../errors.js';

interface Envelope<T> { data?: T; errors?: { message?: string; status?: number }[] }
export class AniListClient {
  private queue: Promise<unknown> = Promise.resolve();
  private nextAt = 0;
  constructor(private store: SecretStore, private fetcher: typeof fetch = (...args) => fetch(...args),
    private wait: (ms: number) => Promise<void> = ms => new Promise(r => setTimeout(r, ms)),
    private now: () => number = Date.now) {}
  nextRequestAt(): number { return this.nextAt; }
  restoreRateLimit(nextAt: number): void { this.nextAt = Math.max(this.nextAt, nextAt); }

  request<T>(query: string, variables: Record<string, unknown> = {}): Promise<T> {
    // Serialize across all MCP requests. Default 2.1s spacing stays below 30/minute.
    const result = this.queue.then(() => this.execute<T>(query, variables));
    this.queue = result.catch(() => {});
    return result;
  }
  private async execute<T>(query: string, variables: Record<string, unknown>): Promise<T> {
    if (this.nextAt > this.now()) await this.wait(this.nextAt - this.now());
    const token = (await this.store.read()).anilistToken;
    if (!token || token.expiresAt <= this.now() + 30_000) throw new AppError('REAUTH_REQUIRED', 'AniList access token is missing or expired. Run npm run setup to save a token, or set ANILIST_ACCESS_TOKEN in your MCP harness.');
    this.nextAt = this.now() + 2100;
    let response: Response;
    const mutation = /^\s*mutation\b/.test(query);
    try {
      response = await this.fetcher('https://graphql.anilist.co', {
        method: 'POST', headers: { Authorization: `Bearer ${token.accessToken}`, 'Content-Type': 'application/json', Accept: 'application/json', 'User-Agent': 'AniListManagerMCP/1.0 (+https://github.com/nochinsky/anilist-manager-mcp)' },
        body: JSON.stringify({ query, variables }), signal: AbortSignal.timeout(20_000), redirect: 'manual'
      });
    } catch (error) {
      const message = error instanceof Error ? error.message : '';
      // Return only a fixed diagnostic category, never raw fetch errors/URLs.
      const networkReason = /redirect/i.test(message) ? 'REDIRECT_POLICY' : /different request|I\/O|global scope/i.test(message) ? 'RUNTIME_CONTEXT' : /illegal invocation|receiver/i.test(message) ? 'FETCH_BINDING' : /abort|timeout|timed out/i.test(message) ? 'TIMEOUT' : /tls|ssl|certificate/i.test(message) ? 'TLS' : 'CONNECTION';
      throw new AppError(mutation ? 'WRITE_OUTCOME_UNKNOWN' : 'NETWORK_ERROR', mutation
        ? 'The response was lost. The change may have reached AniList. Read the entry before retrying; writes are never retried automatically.'
        : 'Could not reach AniList. Retry later.', { networkReason });
    }
    if (response.status >= 300 && response.status < 400) throw new AppError(mutation ? 'WRITE_OUTCOME_UNKNOWN' : 'UPSTREAM_REDIRECT', 'AniList returned a redirect. It was not followed; credentials were not forwarded. Read the entry before retrying any write.');
    let body: Envelope<T>;
    try { body = await response.json() as Envelope<T>; }
    catch { throw new AppError(mutation ? 'WRITE_OUTCOME_UNKNOWN' : 'INVALID_RESPONSE', 'AniList returned a non-JSON response. Check the entry before retrying any write.'); }
    const status = body.errors?.find(e => e.status)?.status || response.status;
    if (status === 403) {
      const messages = body.errors?.map(e => e.message || '').join(' ') || '';
      if (/manually blocked|principal.s office|ip address.*block/i.test(messages)) throw new AppError('UPSTREAM_IP_BLOCKED', 'AniList is blocking this server IP address. Contact AniList support before retrying from this host. No automatic retry was made.');
      if (/temporarily disabled|stability issues|unavailable/i.test(messages)) throw new AppError('UPSTREAM_UNAVAILABLE', 'AniList reports that its API is temporarily unavailable. Retry later.');
    }
    if (response.status === 401 || status === 401) {
      await this.store.update(s => { if (s.anilistToken?.accessToken === token.accessToken) delete s.anilistToken; });
      throw new AppError('REAUTH_REQUIRED', 'AniList rejected the access token. Replace it with npm run setup or update ANILIST_ACCESS_TOKEN in your harness.');
    }
    if (response.status === 429 || status === 429 || response.headers.get('X-RateLimit-Remaining') === '0') {
      const retry = response.headers.get('Retry-After');
      const seconds = retry && /^\d+(\.\d+)?$/.test(retry) ? Number(retry) : retry ? Math.max(0, (Date.parse(retry) - this.now()) / 1000) : 60;
      const reset = Number(response.headers.get('X-RateLimit-Reset')) * 1000;
      this.nextAt = Math.max(this.nextAt, this.now() + (Number.isFinite(seconds) ? seconds : 60) * 1000, Number.isFinite(reset) ? reset : 0);
      if (response.status === 429 || status === 429) throw new AppError('RATE_LIMITED', 'AniList rate limit reached. Wait before retrying; nothing was retried automatically.', { retryAfterSeconds: Math.ceil((this.nextAt - this.now()) / 1000) });
    }
    if (!response.ok || body.errors?.length || !body.data) {
      throw new AppError(mutation ? 'WRITE_REJECTED_OR_PARTIAL' : 'GRAPHQL_ERROR', mutation
        ? 'AniList returned an error. Check the affected entry before retrying; no automatic retry was made.'
        : 'AniList could not complete the query. Check the media ID, permissions, and filters.', { httpStatus: response.status, errorStatuses: body.errors?.map(e => e.status).filter(Boolean) });
    }
    return body.data;
  }
}
