import { redirect } from 'next/navigation'
import { getLocalizedPath } from '@/lib/auth/page-access'

type ActivityPageProps = {
  params: Promise<{ locale: string }>
}

/** Legacy read-only activity feed retired in favor of Home and Notifications. */
export default async function ActivityPage({ params }: ActivityPageProps) {
  const { locale } = await params
  redirect(getLocalizedPath(locale, '/home'))
}
