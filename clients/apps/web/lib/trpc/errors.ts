import { TRPCError, type TRPC_ERROR_CODE_KEY } from '@trpc/server'
import { type PlatformErrorCode, toApiFailure } from '@/lib/api/platform-errors'

const statusCodes: Partial<Record<number, TRPC_ERROR_CODE_KEY>> = {
  400: 'BAD_REQUEST',
  401: 'UNAUTHORIZED',
  403: 'FORBIDDEN',
  404: 'NOT_FOUND',
  409: 'CONFLICT',
  413: 'PAYLOAD_TOO_LARGE',
  422: 'UNPROCESSABLE_CONTENT',
  429: 'TOO_MANY_REQUESTS',
  500: 'INTERNAL_SERVER_ERROR',
  502: 'BAD_GATEWAY',
  503: 'SERVICE_UNAVAILABLE',
  504: 'GATEWAY_TIMEOUT',
}

/**
 * Map a thrown domain error to the TRPCError that carries the same HTTP
 * status the REST routes return. Both surfaces resolve errors through
 * `toApiFailure`, so they cannot disagree. Returns null when the error is not
 * a recognized domain error.
 */
export function getDomainTRPCError(error: unknown): TRPCError | null {
  if (error instanceof TRPCError) {
    return error
  }
  const failure = toApiFailure(error)
  const code = failure && statusCodes[failure.status]
  return code ? new TRPCError({ cause: error, code, message: failure.message }) : null
}

/**
 * The platform error code of a failed procedure, as the REST envelope's
 * `code`, so the browser can tell a plan refusal from a fault. Null when the
 * failure is not a recognized domain error.
 */
export function platformErrorCode(error: TRPCError): PlatformErrorCode | null {
  return toApiFailure(error.cause)?.code ?? null
}
