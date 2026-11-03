import { randomBytes } from 'node:crypto';
import { AppError } from '../errors.js';
import type { Prepared } from '../anilist/service.js';

import { hash } from './crypto.js';
export { hash } from './crypto.js';
function canonical(value: unknown): string {
  if (Array.isArray(value)) return `[${value.map(canonical).join(',')}]`;
  if (value && typeof value === 'object') return `{${Object.entries(value).sort(([a], [b]) => a.localeCompare(b)).map(([k,v]) => `${JSON.stringify(k)}:${canonical(v)}`).join(',')}}`;
  return JSON.stringify(value) ?? 'null';
}
function snapshot(plans: Prepared[]): string {
  return hash(canonical(plans.map(p => ({ kind: p.kind, userId: p.userId, mediaId: p.media.id, type: p.media.type, before: p.before, patch: p.patch, scoreFormat: p.scoreFormat, episodes: p.media.episodes, chapters: p.media.chapters, volumes: p.media.volumes }))));
}
export function summarize(plans: Prepared[]) {
  return plans.map(p => ({ action: p.kind, media_id: p.media.id, title: p.media.title, type: p.media.type,
    score_format: p.scoreFormat, existing_entry: p.before,
    requested_changes: p.patch, warning: p.kind === 'remove' ? 'Permanently removes the list entry, score, progress and notes.' : 'Only the requested fields will be submitted. AniList may apply its own server-side rules.' }));
}
export interface Approval { id: string; owner: string; tool: string; digest: string; preview: unknown; expiresAt: number; approved: boolean }
export type ApprovalResult = { ready: true } | Record<string, unknown>;
export interface ApprovalGate {
  readonly mode: 'browser' | 'harness';
  get(id: string): Approval;
  approve(id: string): void;
  deny(id: string): void;
  authorize(tool: string, owner: string, plans: Prepared[], id?: string, confirmed?: boolean, dryRun?: boolean): ApprovalResult | Promise<ApprovalResult>;
}
export class Approvals {
  private pending = new Map<string, Approval>();
  constructor(private publicUrl: string, private now: () => number = Date.now, readonly mode: 'browser' | 'harness' = 'browser', private maxPending = 100) {}
  exportState(): Approval[] { return [...this.pending.values()].filter(p => p.expiresAt > this.now()); }
  restoreState(values: Approval[] = []): void { this.pending = new Map(values.filter(p => p.expiresAt > this.now()).map(p => [p.id, p])); }
  get(id: string): Approval {
    const p = this.pending.get(id);
    if (!p || p.expiresAt <= this.now()) { this.pending.delete(id); throw new AppError('APPROVAL_EXPIRED', 'Preview expired or unavailable. Request a new preview.'); }
    return p;
  }
  approve(id: string): void { this.get(id).approved = true; }
  deny(id: string): void { this.pending.delete(id); }
  authorize(tool: string, owner: string, plans: Prepared[], id?: string, confirmed = false, dryRun = false): { ready: true } | Record<string, unknown> {
    const digest = snapshot(plans);
    const sensitive = tool === 'bulk_update_entries' || plans.length > 1 || plans.some(p => p.kind === 'remove' ||
      (p.before && p.patch && (
        (p.patch.progress !== undefined && p.patch.progress < p.before.progress) ||
        (p.patch.progressVolumes !== undefined && p.patch.progressVolumes < p.before.progressVolumes) ||
        p.patch.status === 'DROPPED' ||
        (p.patch.score === 0 && p.before.score > 0) ||
        (p.patch.private === false && p.before.private) ||
        (p.before.notes && p.patch.notes !== undefined && p.patch.notes !== p.before.notes)
      )));
    if (dryRun) return { dry_run: true, requires_confirmation: this.mode === 'browser' || sensitive, preview: summarize(plans), instruction: 'This was a dry run. No entries were changed.' };
    if (this.mode === 'harness' && !sensitive) {
      if (id) throw new AppError('APPROVAL_MISMATCH', 'This operation does not need a confirmation ID.');
      return { ready: true };
    }
    if (!id) {
      for (const [key, p] of this.pending) if (p.expiresAt <= this.now()) this.pending.delete(key);
      if (this.pending.size >= this.maxPending) throw new AppError('TOO_MANY_PREVIEWS', 'Too many pending previews. Approve/cancel outstanding previews or wait ten minutes before trying again.');
      const newId = randomBytes(16).toString('hex');
      const record: Approval = { id: newId, owner, tool, digest, preview: summarize(plans), expiresAt: this.now() + 600_000, approved: false };
      this.pending.set(newId, record);
      return { requires_confirmation: true, confirmation_id: newId, ...(this.mode === 'browser' ? { approval_url: `${this.publicUrl}/confirm/${newId}` } : {}), preview: record.preview,
        instruction: this.mode === 'browser'
          ? 'Ask the user to open approval_url, paste their personal login key, review, and approve. After they approve, call this same tool with the exact same arguments plus confirmation_id. This preview made no changes.'
          : 'Show the exact preview to the user and ask for explicit confirmation in this harness. Only after they confirm, repeat the same arguments with confirmation_id and confirmed:true. Do not confirm on their behalf. This preview made no changes.', expires_in_seconds: 600 };
    }
    const p = this.get(id);
    if (p.owner !== owner || p.tool !== tool) throw new AppError('APPROVAL_MISMATCH', 'Approval belongs to another tool or authenticated client.');
    if (p.digest !== digest) { this.pending.delete(id); throw new AppError('ENTRY_CHANGED', 'The entry, account settings, or requested changes differ from the preview. Request and approve a new preview.'); }
    if (this.mode === 'harness' && confirmed) p.approved = true;
    if (!p.approved) throw new AppError('CONFIRMATION_REQUIRED', this.mode === 'browser' ? 'The human has not approved this preview in the browser. No changes were made.' : 'Ask the user to confirm the preview, then resend with confirmed:true. No changes were made.');
    this.pending.delete(id); // Consume before the first mutation; one use even if a response is lost.
    return { ready: true };
  }
}
