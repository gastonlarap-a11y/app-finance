// The selected month (periodAtom, read by every month screen) and the URL of
// the month screens (#/resumen?mes=2026-03) kept in step, both ways:
// - the URL wins when it names a month: a reload, a pasted link, back/forward;
// - turning the month (PeriodNav, ←/→, a swipe…) rewrites ?mes= in place
//   (replace: months do not pile up in the history; back leaves the screen).
// Screens without a month (Buscar, Ahorro, Configuración) are left alone.
import { getDefaultStore } from 'jotai'
import { periodAtom } from '@/atoms/finance'
import { IS_WEB } from '@/lib/platform'
import { isPeriodRoute, parseHash, withPeriod } from '@/lib/route'
import { navigate } from '@/lib/useRoute'

type Store = ReturnType<typeof getDefaultStore>

// syncFromUrl applies the URL's month to the atom, or writes the atom's month
// into a month screen's URL that lacks one (#/resumen from a link).
function syncFromUrl(store: Store): void {
  const route = parseHash(window.location.hash, IS_WEB)
  if (!isPeriodRoute(route)) return
  if (route.mes) {
    if (route.mes !== store.get(periodAtom)) store.set(periodAtom, route.mes)
    return
  }
  navigate(withPeriod(route, store.get(periodAtom)), { replace: true })
}

// syncToUrl rewrites a month screen's URL after the atom changed.
function syncToUrl(store: Store): void {
  const route = parseHash(window.location.hash, IS_WEB)
  const mes = store.get(periodAtom)
  if (isPeriodRoute(route) && route.mes !== mes) navigate(withPeriod(route, mes), { replace: true })
}

// startPeriodSync binds the two; call once at startup, after startRouteMemory.
// Returns the unsubscribe (tests).
export function startPeriodSync(store: Store = getDefaultStore()): () => void {
  syncFromUrl(store)
  const onHash = () => syncFromUrl(store)
  window.addEventListener('hashchange', onHash)
  const unsub = store.sub(periodAtom, () => syncToUrl(store))
  return () => {
    window.removeEventListener('hashchange', onHash)
    unsub()
  }
}
