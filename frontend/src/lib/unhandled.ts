// Last-resort handling of promise rejections no handler caught — typically a
// save whose service call rejected with a system error (mutation handlers use
// try/finally to reset their spinners and let the rejection escape). Loads
// never get here: useQuery turns a rejected load into its QueryError state.
import { notify } from '@/lib/notify'

export type ErrorReporter = (message: string, stack: string) => Promise<void>

// errorText turns a rejection reason (Error, a Wails call error, a string…)
// into one readable line.
export function errorText(reason: unknown): string {
  if (reason instanceof Error) return reason.message
  if (typeof reason === 'string') return reason
  if (typeof reason === 'object' && reason !== null && 'message' in reason && typeof reason.message === 'string') {
    return reason.message
  }
  return String(reason)
}

// onUnhandledRejection tells the user the action failed (a toast: the app keeps
// running, on desktop and iPad alike) and logs it through report.
export function onUnhandledRejection(reason: unknown, report: ErrorReporter): void {
  const message = errorText(reason)
  notify(`No se pudo completar la acción: ${message}`)
  const stack = reason instanceof Error ? (reason.stack ?? '') : ''
  report(`unhandled rejection: ${message}`, stack).catch((err: unknown) => {
    console.error('could not report the error:', err)
  })
}

// startUnhandledReporting installs the window listener once, at startup.
export function startUnhandledReporting(report: ErrorReporter): void {
  window.addEventListener('unhandledrejection', (e) => {
    e.preventDefault() // handled here: no "Uncaught (in promise)" noise
    onUnhandledRejection(e.reason, report)
  })
}
