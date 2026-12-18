"use client"

import { CheckCircleIcon as CheckmarkCircle02Icon } from '@phosphor-icons/react/dist/ssr/CheckCircle'
import { InfoIcon as InformationCircleIcon } from '@phosphor-icons/react/dist/ssr/Info'
import { SpinnerGapIcon as Loading03Icon } from '@phosphor-icons/react/dist/ssr/SpinnerGap'
import { WarningCircleIcon as AlertCircleIcon } from '@phosphor-icons/react/dist/ssr/WarningCircle'
import { WarningIcon as Alert02Icon } from '@phosphor-icons/react/dist/ssr/Warning'
import { Toaster as Sonner, type ToasterProps } from "sonner"

const Toaster = ({ ...props }: ToasterProps) => {
  return (
    <Sonner
      theme="dark"
      position="bottom-left"
      closeButton
      expand
      visibleToasts={2}
      className="toaster group"
      toastOptions={{
        unstyled: true,
        classNames: {
          toast: `
            group toast
            flex items-start gap-3 p-3.5 pr-4
            bg-card
            border border-border
            rounded-[var(--radius-card)]
            shadow-[var(--shadow-float)]
            w-[360px] max-w-[calc(100vw-32px)]
          `,
          title: `
            text-sm font-medium text-foreground leading-snug tracking-tight
          `,
          description: `
            text-xs text-muted-foreground leading-relaxed mt-0.5
          `,
          actionButton: `
            shrink-0 whitespace-nowrap text-xs font-medium px-2.5 py-1.5 rounded-md
            bg-primary text-primary-foreground
            hover:bg-foreground/90
            transition-colors duration-150
          `,
          cancelButton: `
            shrink-0 whitespace-nowrap text-xs font-medium text-muted-foreground hover:text-foreground transition-colors
          `,
          closeButton: `
            absolute top-2.5 right-2.5 p-1 rounded-md
            text-muted-foreground hover:text-foreground hover:bg-foreground/[0.06]
            transition-colors duration-150
          `,
          icon: `
            mt-0.5 shrink-0
            [&>svg]:size-[18px]
          `,
        },
      }}
      icons={{
        success: (
          <div className="flex items-center justify-center size-7 rounded-md bg-surface-active">
            <CheckmarkCircle02Icon className="size-4 text-foreground" />
          </div>
        ),
        info: (
          <div className="flex items-center justify-center size-7 rounded-md bg-surface-active">
            <InformationCircleIcon className="size-4 text-foreground" />
          </div>
        ),
        warning: (
          <div className="flex items-center justify-center size-7 rounded-md bg-warning-subtle">
            <Alert02Icon className="size-4 text-warning" />
          </div>
        ),
        error: (
          <div className="flex items-center justify-center size-7 rounded-md bg-danger-subtle">
            <AlertCircleIcon className="size-4 text-danger" />
          </div>
        ),
        loading: (
          <div className="flex items-center justify-center size-7 rounded-md bg-surface-active">
            <Loading03Icon className="size-4 text-muted-foreground animate-spin" />
          </div>
        ),
      }}
      offset={24}
      gap={10}
      duration={4000}
      {...props}
    />
  )
}

export { Toaster }
