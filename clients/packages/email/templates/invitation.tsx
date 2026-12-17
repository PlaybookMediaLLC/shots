import * as React from 'react'
import { Button, Heading, Section, Text } from '@react-email/components'
import { EmailLayout, emailStyles } from './layout'

export interface InvitationEmailProps {
  acceptUrl: string
  inviterName: string
  organizationName: string
}

/**
 * Organization invitation.
 *
 * Transactional: the recipient has no account yet and is reachable only
 * by email, so this carries no unsubscribe link. The raw URL is repeated
 * beneath the button because clients that strip anchors otherwise leave
 * the recipient with no way to act.
 */
export function InvitationEmail({
  acceptUrl,
  inviterName,
  organizationName,
}: InvitationEmailProps) {
  return (
    <EmailLayout category="Workspace invitation" preview={`Join ${organizationName} on Dante`}>
      <Heading as="h1" style={emailStyles.heading}>
        Join {organizationName}
      </Heading>
      <Text style={emailStyles.paragraph}>
        {inviterName} invited you to the {organizationName} workspace on Dante. Accept the
        invitation to start working together.
      </Text>
      <Section style={{ margin: '24px 0' }}>
        <Button href={acceptUrl} style={emailStyles.button}>
          Accept invitation
        </Button>
      </Section>
      <Text style={emailStyles.subtle}>
        If the button does not work, paste this link into your browser. {acceptUrl}
      </Text>
    </EmailLayout>
  )
}

export default InvitationEmail
