import { vi } from 'vitest';
import type { Secrets, SecretStore } from '../src/security/vault.js';
import type { Entry, Media, Profile } from '../src/anilist/service.js';
export function memoryStore(initial: Secrets = {}): SecretStore {
  let state = structuredClone(initial);
  let queue = Promise.resolve();
  return { read: async () => structuredClone(state), update(change) { const p = queue.then(() => { const copy = structuredClone(state); change(copy); state = copy; }); queue = p.catch(() => {}); return p; } };
}
export const secrets = (): Secrets => ({ loginKey: 'test-login-key', mcpClientSecret: 'test-client-secret', anilistToken: { accessToken: 'fake-anilist-token', expiresAt: Date.now() + 86400_000 } });
export const profile: Profile = { id: 42, name: 'Test Owner', mediaListOptions: { scoreFormat: 'POINT_10_DECIMAL' } };
export const entry: Entry = { id: 101, userId: 42, mediaId: 1, status: 'CURRENT', score: 8.5, score100: 85, progress: 3, progressVolumes: 0, repeat: 0, priority: 0, private: false, notes: 'Keep these notes', updatedAt: 123 };
export const media: Media = { id: 1, type: 'ANIME', title: { romaji: 'Example', english: 'Example' }, episodes: 12, chapters: null, volumes: null, genres: ['Drama'], mediaListEntry: entry };
export function apiMock() {
  let currentMedia = structuredClone(media);
  const requests: { query: string; variables: Record<string, unknown> }[] = [];
  const fetcher = vi.fn(async (_input: RequestInfo | URL, init?: RequestInit) => {
    const { query, variables } = JSON.parse(String(init?.body));
    requests.push({ query, variables });
    let data: unknown;
    if (query.includes('mutation Save')) { currentMedia.mediaListEntry = { ...(currentMedia.mediaListEntry || entry), ...variables, mediaId: currentMedia.id }; data = { SaveMediaListEntry: currentMedia.mediaListEntry }; }
    else if (query.includes('mutation Remove')) { currentMedia.mediaListEntry = null; data = { DeleteMediaListEntry: { deleted: true } }; }
    else if (query.includes('query Profile')) data = { Viewer: profile };
    else if (query.includes('query AnimeStatistics')) data = { Viewer: { ...profile, statistics: { anime: { count: 1 } } } };
    else if (query.includes('query Library')) data = { Page: { pageInfo: { currentPage: variables.page, hasNextPage: false }, mediaList: [{ ...entry, media: currentMedia }] } };
    else if (query.includes('query Search')) data = { Page: { pageInfo: { hasNextPage: false }, media: [currentMedia] } };
    else if (query.includes('query Details')) data = { Media: { ...currentMedia, type: variables.type, id: variables.id } };
    else throw new Error('Unexpected mocked GraphQL operation.');
    return Response.json({ data });
  }) as typeof fetch & ReturnType<typeof vi.fn>;
  return { fetcher, requests, setMedia: (value: Media) => { currentMedia = structuredClone(value); } };
}
