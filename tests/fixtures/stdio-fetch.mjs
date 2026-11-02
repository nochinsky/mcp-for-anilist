// Test-only Node preload. It cannot reach any network endpoint.
const entry = { id: 101, userId: 42, mediaId: 1, status: 'CURRENT', score: 8.5, progress: 3, progressVolumes: 0, repeat: 0, priority: 0, private: false, notes: null, updatedAt: 123 };
globalThis.fetch = async (url, init) => {
  if (String(url) !== 'https://graphql.anilist.co') throw new Error('External network forbidden in stdio test.');
  if (init.headers.Authorization !== 'Bearer synthetic-stdio-test-access-token') throw new Error('Expected synthetic test token.');
  const { query, variables } = JSON.parse(init.body);
  if (query.includes('query Profile')) return Response.json({ data: { Viewer: { id: 42, name: 'Test Owner', mediaListOptions: { scoreFormat: 'POINT_10_DECIMAL' } } } });
  if (query.includes('query Details')) return Response.json({ data: { Media: { id: variables.id, type: variables.type, title: { romaji: 'Example' }, episodes: 12, chapters: null, volumes: null, mediaListEntry: entry } } });
  if (query.startsWith('mutation Save')) { Object.assign(entry, variables); return Response.json({ data: { SaveMediaListEntry: entry } }); }
  throw new Error('Unexpected operation in stdio process test.');
};
