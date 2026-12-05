import { FounderHubPage } from '@/components/platform-landing/pages/FounderHubPage'
import { getFounderHubReleaseMeta } from '@/lib/marketing/founder-hub-downloads'
import { platformMetadata } from '@/lib/marketing/platform-pages'
import { SITE_URL } from '@/lib/seo/metadata'

export const revalidate = 900

export const metadata = platformMetadata('/founder-hub')

function serializeJsonLd(data: unknown): string {
  return JSON.stringify(data).replace(/</g, '\\u003c')
}

export default async function Page() {
  const release = await getFounderHubReleaseMeta()
  const jsonLd = {
    '@context': 'https://schema.org',
    '@type': 'SoftwareApplication',
    name: 'Shots Founder Hub',
    applicationCategory: 'ProductivityApplication',
    operatingSystem: 'macOS, Windows, Linux',
    softwareVersion: release.version,
    url: `${SITE_URL}/founder-hub`,
    downloadUrl: `${SITE_URL}/founder-hub#downloads`,
    publisher: {
      '@type': 'Organization',
      name: 'PlaybookMedia LLC',
      url: SITE_URL,
    },
  }

  return (
    <>
      <script
        type="application/ld+json"
        dangerouslySetInnerHTML={{ __html: serializeJsonLd(jsonLd) }}
      />
      <FounderHubPage release={release} />
    </>
  )
}
