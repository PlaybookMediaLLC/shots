let users = 0
let original: typeof console.error | null = null
const nativeError = console.error.bind(console)

const diagnostic = (...args: unknown[]) => {
  const message = args.map(String).join(' ')
  // Native informational logs must retain their real severity rather than appear as failures.
  if (/^INFO: Created TensorFlow Lite XNNPACK delegate for CPU\.?$/.test(message) || /^I\d+ .*gl_context/.test(message) || /GL error checking is disabled/.test(message)) {
    // eslint-disable-next-line no-console
    console.info(...args)
    return
  }
  const sink = original ?? (console.error !== diagnostic ? console.error : nativeError)
  sink(...args)
}

/** MediaPipe sends native INFO to stderr. Reclassify only known diagnostics during scans. */
export async function withMediaPipeDiagnostics<T>(run: () => Promise<T>): Promise<T> {
  if (users === 0 && console.error !== diagnostic) {
    original = console.error
    console.error = diagnostic
  }
  users += 1
  try {
    return await run()
  } finally {
    users = Math.max(0, users - 1)
    if (users === 0) {
      const restore = original
      original = null
      if (console.error === diagnostic && restore) {
        console.error = restore
      }
    }
  }
}
