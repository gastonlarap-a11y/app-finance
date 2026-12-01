import React from 'react'
import ReactDOM from 'react-dom/client'
import App from '@/App'
import '@fontsource-variable/inter/wght.css'
import '@/index.css'
import { ErrorBoundary } from '@/components/ErrorBoundary'
import { FatalScreen } from '@/components/FatalScreen'
import { startPeriodSync } from '@/lib/periodUrl'
import { startThemeSync } from '@/lib/theme'
import { startUnhandledReporting } from '@/lib/unhandled'
import { errorText } from '@/lib/useQuery'
import { startRouteMemory } from '@/lib/useRoute'
import { reportError } from '@/services/diagnostics'

// Fatal replaces the app with a message; the way out is a reload.
function Fatal({ title, children }: { title: string; children: React.ReactNode }) {
  return (
    <FatalScreen title={title} actionLabel="Recargar" onAction={() => window.location.reload()}>
      {children}
    </FatalScreen>
  )
}

function AlreadyOpen() {
  return (
    <Fatal title="La app ya está abierta">
      App Finance está abierta en otra pestaña o ventana, y sólo una puede usar tus datos a la vez.
      Ciérrala y toca «Recargar».
    </Fatal>
  )
}

function UnsupportedStorage() {
  return (
    <Fatal title="Almacenamiento no disponible">
      Este navegador no permite guardar datos de forma persistente en este modo. Sal de la
      navegación privada, o abre la app en Safari y usa «Compartir → Añadir a pantalla de inicio»
      para instalarla.
    </Fatal>
  )
}

function renderFatal(root: ReactDOM.Root, screen: React.ReactNode) {
  root.render(<React.StrictMode>{screen}</React.StrictMode>)
}

async function start(root: ReactDOM.Root) {
  startThemeSync()
  startRouteMemory()
  startPeriodSync()
  // A rejection no handler caught (a failed save, a background call) becomes a
  // toast plus a log line, and the app keeps running. Only a failure to start
  // replaces it (below, and the catch around start()).
  startUnhandledReporting(reportError)
  // Literal (via define) so the bundler drops the web-only import on desktop.
  if (import.meta.env.VITE_TARGET === 'web') {
    // The web build stores everything in OPFS; without it (e.g. Safari private
    // browsing) refuse to start instead of silently losing data.
    const { detectOpfsSupport } = await import('@/engine/db/support')
    if (!(await detectOpfsSupport())) {
      renderFatal(root, <UnsupportedStorage />)
      return
    }
    const { acquireDbLock, whenEngineReady } = await import('@/services/web/worker-client')
    if (!(await acquireDbLock())) {
      renderFatal(root, <AlreadyOpen />)
      return
    }
    // Loaded dynamically so the desktop bundle and dev server never see the PWA's virtual module.
    const { startWebPlatform } = await import('@/lib/webPlatform')
    startWebPlatform()
    // The engine boots in its worker while the app renders its skeletons. If it
    // cannot start, every screen would fail on its own: say why once instead
    // (on a tablet there is no console to check).
    whenEngineReady().catch((err: unknown) => {
      renderFatal(root, <Fatal title="La app no pudo cargar tus datos">{errorText(err)}</Fatal>)
    })
  }
  root.render(
    <React.StrictMode>
      <ErrorBoundary>
        <App />
      </ErrorBoundary>
    </React.StrictMode>,
  )
}

const root = ReactDOM.createRoot(document.getElementById('root')!)
start(root).catch((err: unknown) => {
  renderFatal(root, <Fatal title="La app no pudo iniciar">{errorText(err)}</Fatal>)
})
