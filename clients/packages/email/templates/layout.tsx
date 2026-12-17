import * as React from 'react'
import { Body, Container, Head, Hr, Html, Link, Preview, Text } from '@react-email/components'
import type { ReactNode } from 'react'

export interface EmailLayoutProps {
  category: string
  children: ReactNode
  preview: string
  unsubscribeUrl?: string
  postalAddress?: string
}

const rule = { borderColor: '#e9e6e0', margin: '0 0 30px' }
const muted = { color: '#645f58', fontSize: '13px', lineHeight: '20px', margin: '8px 0 0' }

// Keep critical styles inline. Narrow clients can opt into the tighter spacing.
export function EmailLayout({
  category,
  children,
  postalAddress,
  preview,
  unsubscribeUrl,
}: EmailLayoutProps) {
  return (
    <Html lang="en">
      <Head>
        <style>{`@media only screen and (max-width:480px) {
          .outer { padding:12px 8px !important }
          .card { padding:24px 20px !important }
          h1 { font-size:30px !important; line-height:35px !important }
        }`}</style>
      </Head>
      <Preview>{preview}</Preview>
      <Body
        className="outer"
        style={{
          backgroundColor: '#f6f4ef',
          color: '#24221f',
          fontFamily: 'Arial, Helvetica, sans-serif',
          margin: 0,
          padding: '36px 12px',
        }}
      >
        <Container
          className="card"
          style={{
            backgroundColor: '#fff',
            margin: '0 auto',
            border: '1px solid #e5e1da',
            borderRadius: '18px',
            padding: '36px 40px',
            maxWidth: '580px',
            tableLayout: 'fixed',
            overflowWrap: 'anywhere',
            wordBreak: 'break-word',
          }}
        >
          <Text
            style={{
              fontFamily: 'Georgia, serif',
              fontWeight: 700,
              fontSize: '30px',
              lineHeight: '36px',
              letterSpacing: '-1.5px',
              margin: '0 0 22px',
            }}
          >
            Dante<span style={{ color: '#df5127' }}>.</span>
          </Text>
          <Hr style={rule} />
          <Text
            style={{
              margin: '0 0 12px',
              color: '#a63a19',
              fontSize: '11px',
              lineHeight: '16px',
              fontWeight: 700,
              letterSpacing: '1.6px',
              textTransform: 'uppercase',
            }}
          >
            {category}
          </Text>
          {children}
          {unsubscribeUrl || postalAddress ? (
            <Hr style={{ ...rule, margin: '32px 0 20px' }} />
          ) : null}
          {unsubscribeUrl ? (
            <Text style={muted}>
              <Link href={unsubscribeUrl} style={{ color: '#514d47', textDecoration: 'underline' }}>
                Unsubscribe from product announcements
              </Link>
            </Text>
          ) : null}
          {postalAddress ? <Text style={muted}>{postalAddress}</Text> : null}
        </Container>
      </Body>
    </Html>
  )
}

export const emailStyles = {
  button: {
    backgroundColor: '#24221f',
    borderRadius: '24px',
    color: '#fff',
    display: 'inline-block',
    fontSize: '15px',
    lineHeight: '20px',
    fontWeight: 700,
    padding: '14px 24px',
    textDecoration: 'none',
  },
  heading: {
    fontFamily: 'Georgia, serif',
    fontSize: '36px',
    fontWeight: 400,
    letterSpacing: '-1px',
    lineHeight: '41px',
    margin: '0 0 16px',
  },
  paragraph: {
    color: '#514d47',
    fontSize: '16px',
    lineHeight: '26px',
    margin: '0 0 16px',
  },
  subtle: { ...muted, margin: '16px 0 0' },
}
