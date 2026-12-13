import { FolderOpen } from 'lucide-react'
import type { ReactNode } from 'react'
import type { AppFolder } from '@/services/contract'
import { SettingsService } from '@/services/settings'
import { failed } from '@/lib/result'
import { Button } from './ui'

// OpenFolderButton shows one of the app's folders in Finder or Explorer. Only desktop screens use
// it (the web app keeps its data inside the browser, with no folder to show; its stand-in refuses).
export function OpenFolderButton({ which, children = 'Abrir carpeta' }: { which: AppFolder; children?: ReactNode }) {
  return (
    <Button variant="quiet" size="sm" icon={FolderOpen} onClick={async () => void failed(await SettingsService.OpenFolder(which))}>
      {children}
    </Button>
  )
}
