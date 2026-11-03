import type { Express, Request, Response } from 'express';
import express from 'express';
import { rateLimit } from 'express-rate-limit';
import { secret, hash, equal } from './crypto.js';
import type { ApprovalGate } from './approvals.js';
import { PersonalOAuth } from './oauth.js';

const escape = (s: string) => s.replace(/[&<>"']/g, c => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c]!));
function page(res: Response, title: string, body: string) {
  res.type('html').send(`<!doctype html><html lang="en"><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>${escape(title)}</title><body><main><h1>${escape(title)}</h1>${body}</main></body></html>`);
}
function cookies(req: Request): Record<string, string> {
  return Object.fromEntries((req.headers.cookie || '').split(';').map(x => x.trim().split('=').slice(0, 2)).filter(p => p.length === 2) as [string, string][]);
}
export type PageSessions = Map<string, { keyHash: string; expires: number }>;
export function installPages(app: Express, oauth: PersonalOAuth, approvals: ApprovalGate, sessions: PageSessions = new Map(), cloud = false) {
  const secure = oauth.config.publicUrl.startsWith('https:');
  if (!cloud) app.use(['/login', '/confirm'], rateLimit({ windowMs: 15 * 60_000, limit: 30, standardHeaders: true, legacyHeaders: false, message: 'Too many login attempts. Wait 15 minutes.' }));
  app.use(['/login', '/confirm'], express.urlencoded({ extended: false, limit: '16kb' }));
  for (const kind of ['login', 'confirm'] as const) {
    const route = `/${kind}/:id`;
    const context = (id: string) => kind === 'login' ? oauth.getPending(id) : approvals.get(id);
    const names = (id: string) => ({ csrf: `am_csrf_${hash(kind + id).slice(0, 24)}`, session: `am_review_${hash(kind + id).slice(0, 24)}` });
    const opts = { httpOnly: true, secure, sameSite: 'strict' as const, maxAge: 300_000, path: `/${kind}` };
    app.get(route, (req, res) => {
      const id = String(req.params.id);
      try { context(id); } catch { res.status(404).send('Expired or unknown request. Return to your MCP harness and request a new preview or login.'); return; }
      const csrf = secret();
      res.cookie(names(id).csrf, csrf, opts);
      page(res, 'Personal AniList Manager', `<p>Paste your personal login key to review this ${kind === 'login' ? 'connection request' : 'library change'}. ${cloud ? 'Use the owner login key saved during cloud setup.' : 'Run <code>npm run copy-secret -- login</code> in your project terminal.'} Never share the key in chat.</p><form method="post"><input type="hidden" name="csrf" value="${csrf}"><input type="hidden" name="action" value="review"><label>Personal login key <input type="password" name="key" required autocomplete="off"></label><button>Review</button></form>`);
    });
    app.post(route, (req, res) => {
      const id = String(req.params.id), key = `${kind}:${id}`, n = names(id);
      try { context(id); } catch { res.status(404).send('Request expired. Request a new preview or login.'); return; }
      const csrf = typeof req.body.csrf === 'string' ? req.body.csrf : '';
      if (!csrf || !equal(cookies(req)[n.csrf] || '', csrf)) { res.status(403).send('Invalid form session. Reload the page.'); return; }
      if (req.body.action === 'review') {
        if (typeof req.body.key !== 'string' || !oauth.checkLogin(req.body.key)) { res.status(403).send('Incorrect login key. Reload the page and try again.'); return; }
        for (const [k, s] of sessions) if (s.expires <= Date.now()) sessions.delete(k);
        const session = secret();
        sessions.set(key, { keyHash: hash(session), expires: Date.now() + 300_000 });
        res.cookie(n.session, session, opts);
        const preview = kind === 'login' ? { client: 'Personal AniList Manager', redirect_uri: oauth.getPending(id).params.redirectUri, permissions: oauth.getPending(id).params.scopes, warning: 'This client can read this owner account and request library changes. Each change requires separate approval.' } : approvals.get(id).preview;
        page(res, kind === 'login' ? 'Allow this MCP connection?' : 'Approve these exact changes?', `<pre>${escape(JSON.stringify(preview, null, 2))}</pre><form method="post"><input type="hidden" name="csrf" value="${csrf}"><button name="action" value="approve">${kind === 'login' ? 'Allow connection' : 'Approve changes'}</button> <button name="action" value="deny">Cancel</button></form><p>Approval expires soon. No library change happens until your MCP harness repeats the approved tool call.</p>`);
        return;
      }
      const session = sessions.get(key);
      if (!session || session.expires <= Date.now() || !equal(session.keyHash, hash(cookies(req)[n.session] || ''))) { res.status(403).send('Login session expired. Reload and sign in again.'); return; }
      if (!['approve', 'deny'].includes(req.body.action)) { res.status(400).end(); return; }
      sessions.delete(key);
      res.clearCookie(n.session, { ...opts, maxAge: undefined });
      if (kind === 'login') res.redirect(303, oauth.complete(id, req.body.action === 'approve'));
      else {
        if (req.body.action === 'approve') approvals.approve(id);
        else approvals.deny(id);
        page(res, req.body.action === 'approve' ? 'Approved' : 'Cancelled', '<p>Return to your MCP harness. Tell it whether you approved the change. This page did not modify AniList.</p>');
      }
    });
  }
}
