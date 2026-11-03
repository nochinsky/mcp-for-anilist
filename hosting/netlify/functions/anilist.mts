import type { Config } from '@netlify/functions';
import { createRelay } from '../relay.mjs';
export default createRelay(name => Netlify.env.get(name));
export const config: Config = { path: '/anilist', rateLimit: { windowSize: 60, windowLimit: 30, aggregateBy: ['domain'] } };
