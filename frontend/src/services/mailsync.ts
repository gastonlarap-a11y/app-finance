// Wrapper around the generated MailSyncService bindings (purchase emails read by the AI installed
// on this computer; desktop only). Typed as the hand-written contract, so tsc proves the bindings
// match.
import { Browser, Events } from '@wailsio/runtime'
import { Service as Bound } from '@/../bindings/github.com/gastonlarap-a11y/app-finance/backend/mailsync'
import { MailsyncDone } from '@/../bindings/events'
import type { MailSyncEvent, MailSyncServiceContract } from '@/services/contract'

export const MailSyncService: MailSyncServiceContract = Bound

// MAIL_AVAILABLE: this build can read mail (the PWA cannot).
export const MAIL_AVAILABLE = true

// onMailSynced calls back after every read of the mailbox (manual or automatic). Returns the
// unsubscribe.
export function onMailSynced(callback: (ev: MailSyncEvent) => void): () => void {
  return Events.On(MailsyncDone, (ev) => callback(ev.data as MailSyncEvent))
}

// openExternal opens a web page (a provider's settings, an install guide) in the system browser.
export function openExternal(url: string): Promise<void> {
  return Browser.OpenURL(url)
}

export type {
  EngineStatus,
  EngineTest,
  MailAccountInput,
  MailState,
  MailSyncEvent,
  MailSyncSummary,
} from '@/services/contract'
