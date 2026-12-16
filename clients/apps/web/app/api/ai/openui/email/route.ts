import { AssistantRefusal } from '@/lib/ai/assistant/turn'
import { runOpenUiEmailGeneration } from '@/lib/ai/openui/email'
import { openUiEmailGenerateContract } from '@/lib/api/contracts/openui'
import { errorResponse, route } from '@/lib/api/route'
import { organizationAccess } from '@/lib/api/route-auth'
import { streamLines } from '@/lib/api/stream-lines'

/** Allow enough time for streaming OpenUI Lang generation and optional Autofix repair. */
export const maxDuration = 60

/**
 * Generates a release broadcast email in OpenUI Lang (`shots-email@1.0.0`),
 * streaming chunks live and returning validated table-based email HTML + composer fields.
 */
export const POST = route(openUiEmailGenerateContract, {
  auth: organizationAccess('publish:manage'),
  handler: async ({ access, body, request }) => {
    try {
      return await streamLines((send, cancelSignal) =>
        runOpenUiEmailGeneration(access, body, {
          onChunk: (text) => send({ text, type: 'text' }),
          signal: AbortSignal.any([request.signal, cancelSignal]),
        }).then((reply) => send({ reply, type: 'reply' }))
      )
    } catch (error) {
      if (error instanceof AssistantRefusal) return errorResponse(error.status, error.message)
      throw error
    }
  },
})
