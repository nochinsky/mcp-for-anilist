import { z } from 'zod';
export const MediaType = z.enum(['ANIME', 'MANGA']);
export type MediaKind = z.infer<typeof MediaType>;
export const Status = z.enum(['CURRENT', 'PLANNING', 'COMPLETED', 'PAUSED', 'DROPPED', 'REPEATING']);
export const ScoreFormat = z.enum(['POINT_100', 'POINT_10_DECIMAL', 'POINT_10', 'POINT_5', 'POINT_3']);
export type Scoring = z.infer<typeof ScoreFormat>;
export const Id = z.number().int().positive().max(2147483647);
export const Count = z.number().int().min(0).max(2147483647);
export const Patch = z.object({
  status: Status.optional(),
  progress: Count.describe('Absolute episodes watched for anime, chapters read for manga. Never a delta.').optional(),
  progressVolumes: Count.optional(),
  score: z.number().finite().min(0).max(100).describe('In the profile scoreFormat; 0 clears the score. No implicit conversion.').optional(),
  repeat: z.number().int().min(0).max(1000).optional(),
  priority: z.number().int().min(0).max(255).optional(),
  private: z.boolean().optional(),
  notes: z.string().max(6000).optional()
}).strict().refine(p => Object.keys(p).length > 0, 'Specify at least one field to change.');
export type EntryPatch = z.infer<typeof Patch>;
export const SelectorShape = {
  media_id: Id.optional().describe('Verified AniList media ID, not MyAnimeList ID or list-entry ID. Prefer this after search.'),
  title: z.string().trim().min(1).max(200).optional().describe('Resolves only if the search returns exactly one result. Otherwise returns candidates; ask the user to choose a media_id.')
};
export const ConfirmationShape = {
  confirmation_id: z.string().regex(/^[a-f0-9]{32}$/).optional().describe('ID from this exact write preview after explicit human approval. Never fabricate approval.'),
  confirmed: z.boolean().optional().describe('Local stdio only: true after the human explicitly confirmed the displayed destructive/bulk preview in the harness. Ignored by HTTP browser approval.'),
  dry_run: z.boolean().optional().describe('Validate and preview requested changes without executing them.')
};
export const PaginationShape = { page: z.number().int().min(1).max(10000).default(1), per_page: z.number().int().min(1).max(50).default(50) };
export function validateScore(score: number, format: Scoring): void {
  const max = { POINT_100: 100, POINT_10_DECIMAL: 10, POINT_10: 10, POINT_5: 5, POINT_3: 3 }[format];
  if (score < 0 || score > max || (format === 'POINT_10_DECIMAL' ? Math.abs(score * 10 - Math.round(score * 10)) > 1e-8 : !Number.isInteger(score))) throw new Error(`Score must match ${format}: 0–${max}, ${format === 'POINT_10_DECIMAL' ? 'at most one decimal place' : 'integer only'}.`);
}
