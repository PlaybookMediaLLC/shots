import { withRequestReads } from '@/lib/auth/request-reads'
import { initTRPC } from '@trpc/server'
import superjson from 'superjson'
import { ZodError } from 'zod'
import { workflowFieldErrors } from './workflow-field-errors'
import { getDomainTRPCError, platformErrorCode } from './errors'
import type { TRPCContext } from './context'

const t = initTRPC.context<TRPCContext>().create({
  transformer: superjson,
  errorFormatter({ shape, error, path }) {
    return {
      ...shape,
      data: {
        ...shape.data,
        fieldErrors: workflowFieldErrors(error, path),
        platformCode: platformErrorCode(error),
      },
    }
  },
})

export const router = t.router
export const middleware = t.middleware
export const createCallerFactory = t.createCallerFactory

/**
 * Rewrites domain errors (AuthorizationError, workflow errors, dependency
 * failures) into TRPCErrors that carry the equivalent HTTP status. Every
 * procedure must build on this so client callers see the same statuses the
 * REST surface returned.
 */
const domainErrorMiddleware = middleware(async ({ next }) => {
  const result = await next()
  if (!result.ok) {
    // Response validation is a server bug, not a user input error.
    if (result.error.code === 'INTERNAL_SERVER_ERROR' && result.error.cause instanceof ZodError) {
      return result
    }
    // Preserve intentional TRPCErrors thrown by procedures (e.g. CONFLICT with a
    // user-facing message or SERVICE_UNAVAILABLE wrapping an upstream failure);
    // only remap raw domain errors (wrapped by tRPC as INTERNAL_SERVER_ERROR) and
    // tRPC's own input ZodErrors (wrapped as BAD_REQUEST).
    const shouldRemapCause =
      result.error.code === 'INTERNAL_SERVER_ERROR' ||
      (result.error.code === 'BAD_REQUEST' && result.error.cause instanceof ZodError)
    if (!shouldRemapCause) {
      return result
    }
    const mapped = getDomainTRPCError(result.error.cause ?? result.error)
    if (mapped && mapped !== result.error) {
      throw mapped
    }
  }
  return result
})

export const publicProcedure = t.procedure
  .use(domainErrorMiddleware)
  .use(({ ctx, type, next }) =>
    withRequestReads(type === 'query' ? (ctx.reads ?? new Map()) : undefined, next)
  )
