export const DEFAULT_SENDER = 'Dante <noreply@usedante.app>'

// Recognize the same product mailboxes as server/internal/email.Sender.
// Custom addresses belong to self-hosted deployments.
export function isProductMailbox(address: string): boolean {
  return ['noreply@oppulence.app', 'noreply@playbookmedia.io', 'noreply@usedante.app'].includes(
    address.toLowerCase()
  )
}
