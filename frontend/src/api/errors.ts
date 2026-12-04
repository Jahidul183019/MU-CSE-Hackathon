import type { ApiErrorBody } from './types'

/** An error answered by the platform API, carrying the statement's error body shape. */
export class ApiError extends Error {
  readonly status: number
  readonly body: ApiErrorBody

  constructor(status: number, body: ApiErrorBody) {
    super(body.message)
    this.name = 'ApiError'
    this.status = status
    this.body = body
  }

  get code() {
    return this.body.error
  }
}

export function describeError(err: unknown): { title: string; detail?: string; code?: string } {
  if (err instanceof ApiError) return { title: err.body.message, detail: err.body.detail, code: err.body.error }
  if (err instanceof Error) return { title: err.message }
  return { title: 'Unexpected error' }
}
