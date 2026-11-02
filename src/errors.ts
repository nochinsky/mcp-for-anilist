export class AppError extends Error {
  constructor(public code: string, message: string, public details?: unknown) { super(message); }
}

export function publicError(error: unknown): { code: string; message: string; details?: unknown } {
  if (error instanceof AppError) return { code: error.code, message: error.message, details: error.details };
  // Unknown fetch/SDK exceptions can contain headers, URLs, or tokens. Never echo them.
  return { code: 'INTERNAL_ERROR', message: 'The operation failed. No sensitive error details were logged.' };
}
