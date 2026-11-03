import type { Secrets, SecretStore, StoredGrant } from '../src/security/vault.js';
import { parseAccessToken } from '../src/anilist/token.js';
import { hash } from '../src/security/crypto.js';

export interface CloudSecrets { OWNER_LOGIN_KEY: string; MCP_CLIENT_SECRET: string; ANILIST_ACCESS_TOKEN?: string }
export interface StoredCredentials { grants: StoredGrant[]; rejectedTokenHash?: string }

// Long-lived plaintext credentials stay in Workers Secrets. Durable storage contains
// only MCP token hashes and the hash of a rejected upstream token.
export class CloudStore implements SecretStore {
  constructor(private env: CloudSecrets, private state: StoredCredentials, private persist: () => Promise<void>) {}
  async read(): Promise<Secrets> {
    const token = this.env.ANILIST_ACCESS_TOKEN ? parseAccessToken(this.env.ANILIST_ACCESS_TOKEN) : undefined;
    return { loginKey: this.env.OWNER_LOGIN_KEY, mcpClientSecret: this.env.MCP_CLIENT_SECRET,
      grants: structuredClone(this.state.grants),
      ...(token && hash(token.accessToken) !== this.state.rejectedTokenHash ? { anilistToken: token } : {}) };
  }
  async update(change: (s: Secrets) => void): Promise<void> {
    const value = await this.read();
    const oldToken = value.anilistToken?.accessToken;
    change(value);
    this.state.grants = value.grants || [];
    if (oldToken && !value.anilistToken) this.state.rejectedTokenHash = hash(oldToken);
    await this.persist();
  }
}
