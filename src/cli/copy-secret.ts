import { Vault, powershellPipe } from '../security/vault.js';
import { AppError, publicError } from '../errors.js';
try {
  const kind = process.argv[2];
  if (!['login', 'client'].includes(kind || '')) throw new AppError('USAGE', 'Run npm run copy-secret -- login OR npm run copy-secret -- client.');
  if (process.platform !== 'win32') throw new AppError('UNSUPPORTED', 'This clipboard helper supports Windows. Use your OS credential tooling to retrieve the protected local value without sharing it in chat.');
  const s = await new Vault().read();
  const value = kind === 'login' ? s.loginKey : s.mcpClientSecret;
  if (!value) throw new AppError('SETUP_REQUIRED', 'Run npm run setup:oauth -- --generate-only to create HTTP MCP credentials.');
  await powershellPipe('$s=[Text.Encoding]::UTF8.GetString([Convert]::FromBase64String([Console]::In.ReadToEnd())); Set-Clipboard -Value $s', Buffer.from(value).toString('base64'));
  console.log('Secret copied to clipboard. Paste only into the intended login or OAuth settings field. Clear your clipboard afterward.');
} catch (error) { console.error(publicError(error).message); process.exitCode = 1; }
