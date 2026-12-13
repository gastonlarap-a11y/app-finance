// Web-build stand-in for '@/services/mailsync' (aliased by vite --mode web). Reading mail needs
// IMAP and an AI installed on a computer, which a browser has neither of: only the desktop app
// reads purchase emails. Their expenses still reach the iPad through the synced database.
import type { AppError, MailSyncEvent, MailSyncServiceContract } from '@/services/contract'

export type { EngineStatus, EngineTest, MailAccountInput, MailState, MailSyncEvent, MailSyncSummary } from '@/services/contract'

export const MAIL_AVAILABLE = false

const DESKTOP_ONLY: AppError = {
  code: 'VALIDATION_ERROR',
  message: 'Leer correos con IA solo funciona en la app de escritorio.',
}

export const MailSyncService: MailSyncServiceContract = {
  GetMailState: async () => ({ error: DESKTOP_ONLY }),
  SaveMailAccount: async () => ({ error: DESKTOP_ONLY }),
  TestMailConnection: async () => ({ error: DESKTOP_ONLY }),
  SyncNow: async () => ({ error: DESKTOP_ONLY }),
  ResyncMailFrom: async () => ({ error: DESKTOP_ONLY }),
  DisconnectMail: async () => ({ error: DESKTOP_ONLY }),
  ListAIEngines: async () => ({ data: [], error: DESKTOP_ONLY }),
  TestAIEngine: async () => ({ error: DESKTOP_ONLY }),
}

export function onMailSynced(_callback: (ev: MailSyncEvent) => void): () => void {
  return () => {}
}

export async function openExternal(url: string): Promise<void> {
  window.open(url, '_blank', 'noopener')
}
