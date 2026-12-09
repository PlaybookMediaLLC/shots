'use client'

import { createLibrary, defineComponent } from '@openuidev/react-lang'
import { safeExternalHttpUrl } from '@/lib/openui/detect'
import {
  emailButtonSpec,
  emailCalloutSpec,
  emailDividerSpec,
  emailDocSpec,
  emailHeadingSpec,
  emailHighlightItemSpec,
  emailHighlightListSpec,
  emailMetricSpec,
  emailMetricStripSpec,
  emailParagraphSpec,
  emailSectionSpec,
  SHOTS_EMAIL_OPENUI_LIBRARY_ID,
  shotsEmailOpenUiGroups,
} from '@/lib/openui/email-spec'
import { cn } from '@/lib/utils'

/**
 * Interactive inbox-preview React library for `shots-email@1.0.0`, sharing the
 * exact Zod v4 schemas with the server-side email HTML compiler.
 */

const EmailHeading = defineComponent({
  component: ({ props }) => (
    <h2
      className={cn(
        'font-semibold tracking-tight text-zinc-900',
        props.size === 'sm' ? 'text-sm' : props.size === 'md' ? 'text-base' : 'text-lg'
      )}
    >
      {props.text ?? ''}
    </h2>
  ),
  description: emailHeadingSpec.description,
  name: emailHeadingSpec.name,
  props: emailHeadingSpec.props,
})

const EmailParagraph = defineComponent({
  component: ({ props }) => (
    <p
      className={cn(
        'leading-relaxed',
        props.tone === 'muted' ? 'text-xs text-zinc-500' : 'text-sm text-zinc-700'
      )}
    >
      {props.text ?? ''}
    </p>
  ),
  description: emailParagraphSpec.description,
  name: emailParagraphSpec.name,
  props: emailParagraphSpec.props,
})

const EmailHighlightItem = defineComponent({
  component: ({ props }) => (
    <li className="text-sm leading-relaxed text-zinc-700">
      <strong className="font-semibold text-zinc-900">{props.title ?? ''}</strong>
      {props.detail ? ` — ${props.detail}` : ''}
    </li>
  ),
  description: emailHighlightItemSpec.description,
  name: emailHighlightItemSpec.name,
  props: emailHighlightItemSpec.props,
})

const EmailHighlightList = defineComponent({
  component: ({ props, renderNode }) => (
    <ul className="list-disc space-y-2 ps-5">
      {Array.isArray(props.items) ? renderNode(props.items) : null}
    </ul>
  ),
  description: emailHighlightListSpec.description,
  name: emailHighlightListSpec.name,
  props: emailHighlightListSpec.props,
})

const EmailMetric = defineComponent({
  component: ({ props }) => (
    <div className="space-y-0.5 rounded-md bg-white px-3 py-2 ring-1 ring-zinc-200">
      <p className="text-base font-semibold tracking-tight text-zinc-900 tabular-nums">
        {props.value ?? ''}
      </p>
      <p className="text-xs text-zinc-500">{props.label ?? ''}</p>
    </div>
  ),
  description: emailMetricSpec.description,
  name: emailMetricSpec.name,
  props: emailMetricSpec.props,
})

const EmailMetricStrip = defineComponent({
  component: ({ props, renderNode }) => (
    <div className="grid gap-2 rounded-lg bg-zinc-50 p-3 ring-1 ring-zinc-200/80 sm:grid-cols-3">
      {Array.isArray(props.metrics) ? renderNode(props.metrics) : null}
    </div>
  ),
  description: emailMetricStripSpec.description,
  name: emailMetricStripSpec.name,
  props: emailMetricStripSpec.props,
})

const EmailCallout = defineComponent({
  component: ({ props }) => {
    const toneClass =
      props.tone === 'warning'
        ? 'border-amber-400 bg-amber-50 text-amber-950'
        : props.tone === 'success'
          ? 'border-emerald-400 bg-emerald-50 text-emerald-950'
          : 'border-sky-400 bg-sky-50 text-sky-950'
    return (
      <div className={cn('space-y-1 rounded-md border-s-4 px-3.5 py-2.5', toneClass)}>
        <p className="text-xs font-semibold">{props.title ?? ''}</p>
        <p className="text-xs leading-relaxed opacity-90">{props.body ?? ''}</p>
      </div>
    )
  },
  description: emailCalloutSpec.description,
  name: emailCalloutSpec.name,
  props: emailCalloutSpec.props,
})

const EmailButton = defineComponent({
  component: ({ props }) => {
    const safeHref = safeExternalHttpUrl(props.href, { requireHttps: true })
    if (!safeHref || typeof props.label !== 'string' || !props.label.trim()) return null
    return (
      <div className="pt-2">
        <a
          className="inline-block rounded-md bg-zinc-900 px-4 py-2 text-xs font-medium text-white no-underline hover:bg-zinc-800"
          href={safeHref}
          rel="noopener noreferrer"
          target="_blank"
        >
          {props.label}
        </a>
      </div>
    )
  },
  description: emailButtonSpec.description,
  name: emailButtonSpec.name,
  props: emailButtonSpec.props,
})

const EmailDivider = defineComponent({
  component: () => <hr className="border-zinc-200" />,
  description: emailDividerSpec.description,
  name: emailDividerSpec.name,
  props: emailDividerSpec.props,
})

const EmailSection = defineComponent({
  component: ({ props, renderNode }) => (
    <section className="space-y-2.5">{renderNode(props.children)}</section>
  ),
  description: emailSectionSpec.description,
  name: emailSectionSpec.name,
  props: emailSectionSpec.props,
})

const EmailDoc = defineComponent({
  component: ({ props, renderNode }) => (
    <div className="space-y-4 rounded-lg border border-zinc-200 bg-white p-5 text-zinc-900 shadow-xs">
      <div className="space-y-1 border-b border-zinc-100 pb-3">
        {props.eyebrow ? (
          <p className="text-[0.6875rem] font-medium tracking-wide text-zinc-500 uppercase">
            {props.eyebrow}
          </p>
        ) : null}
        <p className="text-base font-semibold tracking-tight text-zinc-900">{props.subject}</p>
        <p className="text-xs text-zinc-500">{props.preview}</p>
      </div>
      <div className="space-y-4">{renderNode(props.children)}</div>
      <div className="border-t border-zinc-100 pt-3 text-[0.6875rem] text-zinc-400">
        Sent via Shots · 1-click unsubscribe footer included automatically.
      </div>
    </div>
  ),
  description: emailDocSpec.description,
  name: emailDocSpec.name,
  props: emailDocSpec.props,
})

/** Module-scoped React Email preview library for `<Renderer />`. */
export const shotsEmailOpenUiLibrary = createLibrary({
  componentGroups: shotsEmailOpenUiGroups,
  components: [
    EmailDoc,
    EmailSection,
    EmailDivider,
    EmailHeading,
    EmailParagraph,
    EmailHighlightList,
    EmailHighlightItem,
    EmailMetricStrip,
    EmailMetric,
    EmailCallout,
    EmailButton,
  ],
  id: SHOTS_EMAIL_OPENUI_LIBRARY_ID,
  root: 'EmailDoc',
})
