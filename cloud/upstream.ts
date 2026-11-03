export interface RelayConfig { ANILIST_RELAY_URL?: string; ANILIST_RELAY_KEY?: string }
export function upstreamFetch(env: RelayConfig): typeof fetch {
  if (!env.ANILIST_RELAY_URL && !env.ANILIST_RELAY_KEY) return (...args) => fetch(...args);
  const url = new URL(env.ANILIST_RELAY_URL || '');
  if (url.protocol !== 'https:' || url.username || url.password || url.search || url.hash || url.pathname !== '/anilist' || !url.hostname.endsWith('.netlify.app') || !env.ANILIST_RELAY_KEY || env.ANILIST_RELAY_KEY.length < 43) throw new Error('Invalid private AniList backend configuration.');
  return async (input, init) => {
    if (String(input) !== 'https://graphql.anilist.co' || init?.method !== 'POST') throw new Error('Unsupported upstream destination.');
    // The AniList token is never forwarded to this secondary host in requests.
    // Netlify reads its own copy from a secret environment variable.
    return fetch(url, { method: 'POST', headers: { Authorization: `Bearer ${env.ANILIST_RELAY_KEY}`, 'Content-Type': 'application/json' }, body: init.body, signal: init.signal, redirect: 'manual' });
  };
}
