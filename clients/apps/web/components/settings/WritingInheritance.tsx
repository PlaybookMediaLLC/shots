import Link from 'next/link'

/** The actual writing precedence; visual tokens and product facts have separate jobs. */
export function WritingInheritance() {
  return (
    <aside className="rounded-card border border-border p-4 text-sm">
      <p className="font-medium">
        Brand voice (canonical default) → Optional profile override → Draft instructions
      </p>
      <p className="mt-2 text-muted-foreground">
        <Link className="underline" href="/settings/product">
          Product brief
        </Link>{' '}
        supplies product facts for release content.{' '}
        <Link className="underline" href="/settings/brand-kit">
          Brand voice
        </Link>{' '}
        is the single workspace default for tone and audience, while{' '}
        <Link className="underline" href="/library?view=brand">
          Brand kits
        </Link>{' '}
        set visual style. Leave a publishing profile&apos;s Writing Assistant blank to inherit Brand
        voice, or enter an optional per-profile override. Prohibited terms always apply.
      </p>
    </aside>
  )
}
