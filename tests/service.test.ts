import { describe, expect, it, vi } from 'vitest';
import { AniListClient } from '../src/anilist/client.js';
import { AniListService } from '../src/anilist/service.js';
import { validateScore, Status, Patch } from '../src/anilist/schema.js';
import { Approvals } from '../src/security/approvals.js';
import { apiMock, memoryStore, secrets, media, entry } from './helpers.js';

function setup() {
  const mock = apiMock();
  const service = new AniListService(new AniListClient(memoryStore(secrets()), mock.fetcher, async () => {}));
  return { mock, service };
}
describe('library behavior', () => {
  it('never silently chooses an ambiguous title', async () => {
    const f = vi.fn(async () => Response.json({ data: { Page: { pageInfo: { hasNextPage: false }, media: [media, { ...media, id: 2 }] } } }));
    const service = new AniListService(new AniListClient(memoryStore(secrets()), f));
    await expect(service.resolve('ANIME', { title: 'Example' })).rejects.toMatchObject({ code: 'AMBIGUOUS_TITLE' });
    expect(f).toHaveBeenCalledTimes(1);
  });
  it('requires exactly one selector', async () => {
    const { service } = setup();
    await expect(service.resolve('ANIME', { media_id: 1, title: 'Example' })).rejects.toMatchObject({ code: 'INVALID_SELECTOR' });
    await expect(service.resolve('ANIME', {})).rejects.toMatchObject({ code: 'INVALID_SELECTOR' });
  });
  it('refuses add over an existing entry and update of a missing entry', async () => {
    const { service, mock } = setup();
    await expect(service.prepare('add', 'ANIME', { media_id: 1 }, { status: 'PLANNING' })).rejects.toMatchObject({ code: 'ALREADY_IN_LIST' });
    mock.setMedia({ ...media, mediaListEntry: null });
    await expect(service.prepare('update', 'ANIME', { media_id: 1 }, { progress: 4 })).rejects.toMatchObject({ code: 'NOT_IN_LIST' });
    expect(mock.requests.some(r => r.query.startsWith('mutation'))).toBe(false);
  });
  it('verifies entry ownership', async () => {
    const { service, mock } = setup(); mock.setMedia({ ...media, mediaListEntry: { ...entry, userId: 99 } });
    await expect(service.prepare('remove', 'ANIME', { media_id: 1 }, null)).rejects.toMatchObject({ code: 'OWNERSHIP_ERROR' });
  });
  it('rejects progress beyond known episode/chapter/volume counts and invalid anime volumes', async () => {
    const { service, mock } = setup();
    await expect(service.prepare('update', 'ANIME', { media_id: 1 }, { progress: 13 })).rejects.toMatchObject({ code: 'INVALID_PROGRESS' });
    await expect(service.prepare('update', 'ANIME', { media_id: 1 }, { progressVolumes: 1 })).rejects.toMatchObject({ code: 'INVALID_PROGRESS' });
    mock.setMedia({ ...media, type: 'MANGA', episodes: null, chapters: 30, volumes: 3 });
    await expect(service.prepare('update', 'MANGA', { media_id: 1 }, { progress: 31 })).rejects.toMatchObject({ code: 'INVALID_PROGRESS' });
    await expect(service.prepare('update', 'MANGA', { media_id: 1 }, { progressVolumes: 4 })).rejects.toMatchObject({ code: 'INVALID_PROGRESS' });
  });
  it('sends only requested fields with the actual existing entry ID', async () => {
    const { service, mock } = setup();
    const plan = await service.prepare('update', 'ANIME', { media_id: 1 }, { progress: 4 });
    const result = await service.execute(plan);
    const mutation = mock.requests.find(r => r.query.startsWith('mutation'))!;
    expect(mutation.variables).toEqual({ id: 101, progress: 4 });
    expect(mutation.query.split(') { SaveMediaListEntry')[0]).not.toMatch(/score|notes|status|mediaId/);
    expect((result as { entry: typeof entry }).entry.notes).toBe('Keep these notes');
  });
  it('adds with mediaId and deletes with entry ID', async () => {
    const { service, mock } = setup();
    await service.execute(await service.prepare('remove', 'ANIME', { media_id: 1 }, null));
    expect(mock.requests.at(-1)!.variables).toEqual({ id: 101 });
    await service.execute(await service.prepare('add', 'ANIME', { media_id: 1 }, { status: 'PLANNING' }));
    expect(mock.requests.at(-1)!.variables).toEqual({ mediaId: 1, status: 'PLANNING' });
  });
  it('preserves pagination and filters when reading', async () => {
    const { service, mock } = setup();
    await service.list('MANGA', 2, 25, 'REPEATING');
    expect(mock.requests.at(-1)!.variables).toMatchObject({ userId: 42, type: 'MANGA', page: 2, perPage: 25, status: 'REPEATING' });
  });
});
describe('input validation', () => {
  it.each(['CURRENT', 'PLANNING', 'COMPLETED', 'PAUSED', 'DROPPED', 'REPEATING'])('accepts actual AniList status %s', value => { expect(Status.parse(value)).toBe(value); });
  it.each([['POINT_100', 99, 9.5], ['POINT_10_DECIMAL', 8.5, 8.55], ['POINT_10', 8, 8.5], ['POINT_5', 4, 6], ['POINT_3', 2, 4]] as const)('validates %s without guessing a conversion', (format, good, bad) => { expect(() => validateScore(good, format)).not.toThrow(); expect(() => validateScore(bad, format)).toThrow(); expect(() => validateScore(0, format)).not.toThrow(); });
  it('rejects empty patches, unknown fields, negative/fractional progress', () => {
    for (const p of [{}, { foo: 1 }, { progress: -1 }, { progress: 1.5 }, { score: null }]) expect(Patch.safeParse(p).success).toBe(false);
  });
});
describe('human approval', () => {
  it('requires human approval, binds to owner/tool/snapshot, and consumes once', async () => {
    const { service } = setup();
    const plans = [await service.prepare('remove', 'ANIME', { media_id: 1 }, null)];
    const approvals = new Approvals('https://example.test');
    const preview = approvals.authorize('remove', 'owner', plans);
    const id = preview.confirmation_id as string;
    expect(() => approvals.authorize('remove', 'owner', plans, id)).toThrow(/not approved/);
    approvals.approve(id);
    expect(() => approvals.authorize('remove', 'attacker', plans, id)).toThrow(/another tool/);
    expect(approvals.authorize('remove', 'owner', plans, id)).toEqual({ ready: true });
    expect(() => approvals.authorize('remove', 'owner', plans, id)).toThrow(/expired|unavailable/i);
  });
  it('invalidates approval when an entry changed after preview', async () => {
    const { service } = setup(); const plans = [await service.prepare('update', 'ANIME', { media_id: 1 }, { progress: 4 })];
    const approvals = new Approvals('https://example.test'); const p = approvals.authorize('update', 'owner', plans);
    approvals.approve(p.confirmation_id as string);
    plans[0]!.before = { ...entry, updatedAt: 999 };
    expect(() => approvals.authorize('update', 'owner', plans, p.confirmation_id as string)).toThrow(/differ from the preview/);
  });
  it('expires pending approvals', async () => {
    const { service } = setup(); let now = 0;
    const approvals = new Approvals('https://example.test', () => now);
    const p = approvals.authorize('remove', 'owner', [await service.prepare('remove', 'ANIME', { media_id: 1 }, null)]);
    now = 600001; expect(() => approvals.approve(p.confirmation_id as string)).toThrow(/expired/i);
  });
});
