// Toasts the outcome of each read of the purchase-email mailbox (desktop; a no-op on the web
// build, whose stand-in never fires) and refetches what it may have changed. Kept apart from
// lib/mailsetup.ts because it reaches the bound services.
import { useEffect } from 'react'
import { useInvalidate } from '@/atoms/refresh'
import { notify } from '@/lib/notify'
import { syncToast } from '@/lib/mailsetup'
import { onMailSynced } from '@/services/mailsync'
import { UsersService } from '@/services/users'

export function useMailSyncNotices(): void {
  const invalidate = useInvalidate()
  useEffect(
    () =>
      onMailSynced((ev) => {
        void (async () => {
          // Automatic reads cover every profile: tell only the one on screen.
          const active = await UsersService.ActiveUser()
          if (active.data?.id !== ev.userId) return
          invalidate('ledger', 'imports', 'settings')
          const toast = syncToast(ev)
          if (toast) notify(toast.text, toast.tone)
        })()
      }),
    [invalidate],
  )
}
