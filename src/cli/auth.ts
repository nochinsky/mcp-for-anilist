import { authenticateAniList } from '../anilist/auth.js';
import { Vault } from '../security/vault.js';
import { publicError } from '../errors.js';
try { await authenticateAniList(new Vault()); console.log('AniList access token saved securely. No library entries were changed.'); }
catch (error) { console.error(publicError(error).message); process.exitCode = 1; }
