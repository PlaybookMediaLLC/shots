import type { Metadata } from 'next'
import { headers } from 'next/headers'
import { redirect } from 'next/navigation'
import { OnboardingProduct } from '@/components/auth/OnboardingProduct'
import { ONBOARDING_STEPS, OnboardingShell } from '@/components/auth/OnboardingShell'
import { SignOutButton } from '@/components/auth/SignOutButton'
import { getLocalizedPath, getPageAccess } from '@/lib/auth/page-access'
import { accessAllows } from '@/lib/auth/permissions'
import { ONBOARDING_PRODUCT_PATH, pageTenant } from '@/lib/onboarding/next-step'
import { getIdealCustomerProfile } from '@/lib/tenant/ideal-customer-profile'
import { getLatestOnboardingRun } from '@/lib/tenant/onboarding-runs'
import { getProductProfile } from '@/lib/tenant/product-profile'

export const metadata: Metadata = { title: 'Your product' }

type OnboardingProductPageProps = {
  params: Promise<{ locale: string }>
}

/**
 * The product onboarding step: paste a URL to build the product profile and
 * ideal customer profile, or use the audience-growth track to connect social
 * accounts and publish immediately on the Starter Free Sandbox.
 */
export default async function OnboardingProductPage({ params }: OnboardingProductPageProps) {
  const [{ locale }, requestHeaders] = await Promise.all([params, headers()])
  const access = await getPageAccess(requestHeaders)
  if (!access) {
    redirect(
      getLocalizedPath(
        locale,
        `/sign-in?callbackURL=${encodeURIComponent(ONBOARDING_PRODUCT_PATH)}`
      )
    )
  }
  if (!access.hasOrganization) redirect(getLocalizedPath(locale, '/onboarding'))
  const tenant = pageTenant(access, requestHeaders)
  // Only owners and admins edit the product profile; everyone else goes to the app.
  if (!tenant || !accessAllows(access, 'brand:manage')) {
    redirect(getLocalizedPath(locale, '/'))
  }
  const [profile, icp, run] = await Promise.all([
    getProductProfile(tenant),
    getIdealCustomerProfile(tenant),
    access.onboardingAgentEnabled ? getLatestOnboardingRun(tenant) : null,
  ])
  return (
    <OnboardingShell
      current={3}
      footer={
        <div className="flex flex-col gap-1">
          <span className="truncate">
            Signed in as <span className="text-neutral-300">{access.session.user.email}</span>
          </span>
          <SignOutButton className="h-auto w-fit p-0 text-xs text-neutral-400" variant="link" />
        </div>
      }
      steps={ONBOARDING_STEPS}
    >
      <OnboardingProduct
        agentEnabled={access.onboardingAgentEnabled}
        campaignsEnabled={access.campaignWorkflowEnabled}
        initialIcp={icp}
        initialProfile={profile}
        initialRun={run}
      />
    </OnboardingShell>
  )
}
