import { useState } from 'react'
import { Download } from 'lucide-react'
import type { ExportTable } from '@/services/contract'
import { saveTable } from '@/services/reports'
import { notify } from '@/lib/notify'
import { errorText } from '@/lib/useQuery'
import { IS_WEB } from '@/lib/platform'
import { Button } from './ui'

// ExportButton exports what the view shows: an .xlsx via the native Save dialog
// on desktop, a CSV through the Share Sheet on the web/iPad build. build may be
// async when the table needs more than what is on screen (Buscar exports every
// match); on the web, a slow build can outlive the tap's user activation, and
// saveTable then falls back to a plain download.
export function ExportButton({ build, basename }: { build: () => ExportTable | Promise<ExportTable>; basename: string }) {
  const [busy, setBusy] = useState(false)

  async function run() {
    setBusy(true)
    try {
      const outcome = await saveTable(await build(), basename)
      if (outcome.status === 'saved' && !IS_WEB) notify(`Exportado a ${outcome.where}`, 'success')
    } catch (err) {
      notify(`No se pudo exportar: ${errorText(err)}`)
    } finally {
      setBusy(false)
    }
  }

  return (
    <Button variant="secondary" size="sm" icon={Download} onClick={() => void run()} loading={busy}>
      {busy ? 'Exportando…' : IS_WEB ? 'CSV' : 'Excel'}
    </Button>
  )
}
