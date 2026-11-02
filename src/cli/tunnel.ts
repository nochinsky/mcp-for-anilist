import { password } from '@inquirer/prompts';
import { spawn } from 'node:child_process';
import { existsSync } from 'node:fs';
import { resolve } from 'node:path';
import { publicError } from '../errors.js';
try {
  const token = await password({ message: 'ngrok authtoken (hidden; not saved by this helper):', mask: '*' });
  if (!token.trim()) throw new Error('An authtoken is required.');
  const localBinary = resolve('ngrok.exe');
  const binary = process.platform === 'win32' && existsSync(localBinary) ? localBinary : 'ngrok';
  const child = spawn(binary, ['http', 'http://127.0.0.1:8787', '--inspect=false'], {
    stdio: 'inherit', windowsHide: true, env: { ...process.env, NGROK_AUTHTOKEN: token.trim() }
  });
  child.on('error', () => { console.error('Could not start ngrok. Install it with: winget install ngrok -s msstore, then reopen the terminal.'); process.exitCode = 1; });
  child.on('close', code => { process.exitCode = code || 0; });
} catch (error) { console.error(publicError(error).message); process.exitCode = 1; }
