import { publicImageUrl } from '@/lib/assets/public-image'
import { CheckIcon as Check } from '@phosphor-icons/react/dist/ssr/Check'
import Image from 'next/image'
import type { ReactNode } from 'react'
import { cn } from '@/lib/utils'

export type OnboardingStep = { description: string; title: string }

/** The onboarding steps, in order: account, workspace, plan, starting mode / product. */
export const ONBOARDING_STEPS: OnboardingStep[] = [
  { description: 'Your sign-in details.', title: 'Create your account' },
  { description: "Name your team's shared home.", title: 'Create your workspace' },
  { description: 'Founder Hub ($14), Pro, or Business — cancel any time.', title: 'Choose a plan' },
  { description: 'Studio visuals or team launches.', title: 'Your product' },
]

/**
 * Framed split-screen onboarding shell: connected vertical step rail on the
 * left and the focused current step on the right. Steps before `current` show
 * a subtle completed check so only the active step draws focus. On mobile, a
 * compact header shows the current step label above segmented progress bars.
 */
export function OnboardingShell({
  children,
  current,
  footer,
  steps,
}: {
  children: ReactNode
  current: number
  footer?: ReactNode
  steps: OnboardingStep[]
}) {
  const safeIndex = Number.isFinite(current)
    ? Math.min(Math.max(0, Math.trunc(current)), Math.max(0, steps.length - 1))
    : 0
  const activeStep = steps[safeIndex]

  return (
    <main className="flex min-h-dvh items-center justify-center bg-[#080809] p-2 text-white md:p-6">
      <div className="flex min-h-[calc(100dvh-1rem)] w-full overflow-hidden rounded-2xl border border-white/[0.08] bg-[#101012] p-2 shadow-[0_24px_80px_rgba(0,0,0,0.6)] md:h-[min(88dvh,800px)] md:min-h-[640px] md:w-full md:max-w-[1160px]">
        <aside
          aria-label="Onboarding steps"
          className="relative hidden w-72 shrink-0 flex-col justify-between overflow-hidden rounded-xl p-6 md:flex"
        >
          <div
            aria-hidden="true"
            className="pointer-events-none absolute inset-x-0 top-0 h-44 bg-gradient-to-b from-white/[0.03] to-transparent"
          />
          <div className="relative flex flex-col gap-10">
            <div className="flex items-center gap-2.5">
              <Image
                alt=""
                className="size-7 rounded-lg ring-1 ring-white/10"
                height={28}
                src={publicImageUrl('/logo-mark.png')}
                width={28}
              />
              <span className="text-ui-lg font-semibold tracking-tight text-white">Shots</span>
            </div>

            <ol className="flex flex-col">
              {steps.map((step, index) => {
                const done = index < safeIndex
                const active = index === safeIndex
                const isLast = index === steps.length - 1
                return (
                  <li
                    aria-current={active ? 'step' : undefined}
                    className={cn('relative flex gap-3.5', !isLast && 'pb-7')}
                    key={step.title}
                  >
                    {!isLast ? (
                      <span
                        aria-hidden="true"
                        className={cn(
                          'absolute top-8 bottom-1 left-[15px] w-px transition-colors',
                          done ? 'bg-emerald-400/35' : 'bg-white/[0.08]'
                        )}
                      />
                    ) : null}
                    <span
                      aria-hidden="true"
                      className={cn(
                        'relative z-10 grid size-8 shrink-0 place-items-center rounded-full text-xs font-medium transition-colors',
                        active
                          ? 'bg-white text-black shadow-[0_0_0_4px_rgba(255,255,255,0.08)]'
                          : done
                            ? 'border border-emerald-400/35 bg-emerald-500/15 text-emerald-300'
                            : 'border border-white/[0.14] bg-[#101012] text-[#8e8e93]'
                      )}
                    >
                      {done ? <Check className="size-3.5" weight="bold" /> : index + 1}
                    </span>
                    <span className="pt-0.5">
                      <span
                        className={cn(
                          'block text-ui-lg font-medium leading-snug',
                          active ? 'text-white' : done ? 'text-neutral-200' : 'text-[#8e8e93]'
                        )}
                      >
                        {step.title}
                        <span className="sr-only">
                          {done ? ' (done)' : active ? ' (current step)' : ''}
                        </span>
                      </span>
                      <span
                        className={cn(
                          'mt-0.5 block text-xs leading-relaxed',
                          active ? 'text-neutral-300' : 'text-[#8e8e93]'
                        )}
                      >
                        {step.description}
                      </span>
                    </span>
                  </li>
                )
              })}
            </ol>
          </div>
          {footer ? (
            <div className="relative border-t border-white/[0.06] pt-4 text-xs text-neutral-400">
              {footer}
            </div>
          ) : null}
        </aside>

        <section className="flex min-w-0 flex-1 flex-col overflow-y-auto rounded-xl border border-white/[0.08] bg-[#09090b]">
          <div className="flex flex-col gap-3 border-b border-white/[0.06] px-4 py-3.5 md:hidden">
            <div className="flex items-center justify-between gap-3">
              <div className="flex items-center gap-2">
                <Image
                  alt=""
                  className="size-6 rounded-md ring-1 ring-white/10"
                  height={24}
                  src={publicImageUrl('/logo-mark.png')}
                  width={24}
                />
                <span className="text-sm font-semibold tracking-tight text-white">Shots</span>
              </div>
              {activeStep ? (
                <span className="text-xs text-neutral-400 tabular-nums">
                  Step {safeIndex + 1} of {steps.length} ·{' '}
                  <span className="text-neutral-200">{activeStep.title}</span>
                </span>
              ) : null}
            </div>
            <div aria-hidden="true" className="flex gap-1.5">
              {steps.map((step, index) => (
                <span
                  className={cn(
                    'h-1 flex-1 rounded-full transition-colors',
                    index < safeIndex
                      ? 'bg-emerald-400/70'
                      : index === safeIndex
                        ? 'bg-white'
                        : 'bg-white/[0.1]'
                  )}
                  key={step.title}
                />
              ))}
            </div>
            {footer ? <div className="text-xs text-neutral-400">{footer}</div> : null}
          </div>
          {children}
        </section>
      </div>
    </main>
  )
}
