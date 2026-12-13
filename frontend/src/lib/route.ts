// The app's screens as a typed route, kept in the URL hash (#/importar/estados,
// #/config/tarjetas…): the URL is the single source of truth for navigation,
// so a reload or the browser/iPad back gesture keeps the user where they were.
// Pure — parsing and formatting only; lib/useRoute.ts binds it to the window.

export const CONFIG_SECTIONS = [
  'tarjetas',
  'cuentas',
  'categorias',
  'etiquetas',
  'comercios',
  'reglas',
  'correo',
  'respaldo',
  'perfiles',
  'papelera',
  'apariencia',
  'actualizaciones',
] as const

export type ConfigSection = (typeof CONFIG_SECTIONS)[number]

// Sections that only exist on the desktop build (purchase emails read by the installed AI, the
// native updater).
export const DESKTOP_ONLY_SECTIONS: ReadonlySet<ConfigSection> = new Set(['correo', 'actualizaciones'])

export type ImportTab = 'bandeja' | 'estados'

// Screens whose content depends on the selected month (the period navigator in
// their header): their URL carries it, #/resumen?mes=2026-03, so a reload, a
// pasted link or back/forward reopens that month (lib/periodUrl.ts).
export const PERIOD_PAGES = ['resumen', 'anio', 'proyeccion', 'fijos'] as const
export type PeriodPage = (typeof PERIOD_PAGES)[number]

export type Route =
  | { page: PeriodPage; mes?: string } // mes: YYYY-MM; absent = whatever month is selected
  | { page: 'importar'; tab: ImportTab }
  | { page: 'buscar'; q: string }
  | { page: 'ahorro' }
  | { page: 'config'; section: ConfigSection | null }

export type PeriodRoute = Extract<Route, { page: PeriodPage }>

export type Page = Route['page']

export const HOME: Route = { page: 'resumen' }

function isConfigSection(s: string | undefined): s is ConfigSection {
  return (CONFIG_SECTIONS as readonly string[]).includes(s ?? '')
}

export function isPeriodRoute(route: Route): route is PeriodRoute {
  return (PERIOD_PAGES as readonly string[]).includes(route.page)
}

// A valid ?mes= value: YYYY-MM within the app's years (2000–2099, like the
// backend's minYear/maxYear). Anything else is ignored.
const MES = /^20\d{2}-(0[1-9]|1[0-2])$/

// withPeriod / withoutPeriod set or drop the month of a month screen's route;
// other routes come back unchanged.
export function withPeriod(route: Route, mes: string): Route {
  return isPeriodRoute(route) ? { page: route.page, mes } : route
}

export function withoutPeriod(route: Route): Route {
  return isPeriodRoute(route) ? { page: route.page } : route
}

// parseHash reads a location hash. Anything unknown lands on the home screen;
// a desktop-only section on the web build lands on the Configuración list.
export function parseHash(hash: string, isWeb: boolean): Route {
  const [path = '', query = ''] = hash.replace(/^#\/?/, '').split('?')
  const [page, sub] = path.split('/')
  switch (page) {
    case 'importar':
      return { page: 'importar', tab: sub === 'estados' ? 'estados' : 'bandeja' }
    case 'buscar':
      return { page: 'buscar', q: new URLSearchParams(query).get('q') ?? '' }
    case 'anio':
    case 'proyeccion':
    case 'fijos':
    case 'resumen': {
      const mes = new URLSearchParams(query).get('mes') ?? ''
      return MES.test(mes) ? { page, mes } : { page }
    }
    case 'ahorro':
      return { page }
    case 'config': {
      if (!isConfigSection(sub) || (isWeb && DESKTOP_ONLY_SECTIONS.has(sub))) return { page: 'config', section: null }
      return { page: 'config', section: sub }
    }
    default:
      return HOME
  }
}

export function formatHash(route: Route): string {
  switch (route.page) {
    case 'importar':
      return route.tab === 'estados' ? '#/importar/estados' : '#/importar'
    case 'buscar':
      return route.q === '' ? '#/buscar' : `#/buscar?${new URLSearchParams({ q: route.q }).toString()}`
    case 'config':
      return route.section ? `#/config/${route.section}` : '#/config'
    case 'ahorro':
      return '#/ahorro'
    default:
      return route.mes ? `#/${route.page}?${new URLSearchParams({ mes: route.mes }).toString()}` : `#/${route.page}`
  }
}
