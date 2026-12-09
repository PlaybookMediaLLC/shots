'use client'

import { Component, type ReactNode } from 'react'

type ErrorBoundaryState = { hasError: boolean }

/**
 * Resetting error boundary so transient streaming parse errors recover
 * automatically whenever `fallbackCode` advances. Kept in its own leaf module
 * so lightweight consumers (like `EmailOpenUiDesigner`) do not pull the
 * 36-component workspace library into their lazy chunk.
 */
export class OpenUiErrorBoundary extends Component<
  { children: ReactNode; fallbackCode: string },
  ErrorBoundaryState
> {
  override state: ErrorBoundaryState = { hasError: false }

  static getDerivedStateFromError(): ErrorBoundaryState {
    return { hasError: true }
  }

  override componentDidUpdate(prevProps: { fallbackCode: string }) {
    if (this.state.hasError && prevProps.fallbackCode !== this.props.fallbackCode) {
      this.setState({ hasError: false })
    }
  }

  override render() {
    if (this.state.hasError) {
      return (
        <div className="space-y-1.5 rounded-xl border border-destructive/25 bg-destructive/[0.06] p-2.5 text-xs">
          <p className="font-medium text-destructive">
            Could not render this interactive UI block.
          </p>
          <pre className="overflow-x-auto rounded bg-background/80 p-2 font-mono text-[0.6875rem] text-muted-foreground">
            <code>{this.props.fallbackCode}</code>
          </pre>
        </div>
      )
    }
    return this.props.children
  }
}
