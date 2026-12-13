import { describe, expect, it } from 'vitest'
import { CONFIG_SECTIONS, formatHash, isPeriodRoute, parseHash, withPeriod, withoutPeriod, type Route } from './route'

describe('parseHash', () => {
  it.each([
    ['', { page: 'resumen' }],
    ['#', { page: 'resumen' }],
    ['#/', { page: 'resumen' }],
    ['#/resumen', { page: 'resumen' }],
    ['#/anio', { page: 'anio' }],
    ['#/proyeccion', { page: 'proyeccion' }],
    ['#/fijos', { page: 'fijos' }],
    ['#/ahorro', { page: 'ahorro' }],
    ['#/importar', { page: 'importar', tab: 'bandeja' }],
    ['#/importar/estados', { page: 'importar', tab: 'estados' }],
    ['#/importar/otra', { page: 'importar', tab: 'bandeja' }],
    ['#/buscar', { page: 'buscar', q: '' }],
    ['#/buscar?q=caf%C3%A9%20jumbo', { page: 'buscar', q: 'café jumbo' }],
    ['#/config', { page: 'config', section: null }],
    ['#/config/tarjetas', { page: 'config', section: 'tarjetas' }],
    ['#/config/nada', { page: 'config', section: null }],
    ['#/config/correo', { page: 'config', section: 'correo' }],
    ['#/mes', { page: 'resumen' }],
    ['#/no-existe/x', { page: 'resumen' }],
  ] as const)('%s', (hash, want) => {
    expect(parseHash(hash, false)).toEqual(want)
  })

  it('sends desktop-only sections to the Configuración list on the web build', () => {
    expect(parseHash('#/config/actualizaciones', true)).toEqual({ page: 'config', section: null })
    expect(parseHash('#/config/actualizaciones', false)).toEqual({ page: 'config', section: 'actualizaciones' })
    expect(parseHash('#/config/correo', true)).toEqual({ page: 'config', section: null })
    expect(parseHash('#/config/respaldo', true)).toEqual({ page: 'config', section: 'respaldo' })
  })
})

describe('formatHash', () => {
  const routes: Route[] = [
    { page: 'resumen' },
    { page: 'importar', tab: 'bandeja' },
    { page: 'importar', tab: 'estados' },
    { page: 'buscar', q: '' },
    { page: 'buscar', q: 'café & jumbo' },
    { page: 'anio' },
    { page: 'proyeccion' },
    { page: 'fijos' },
    { page: 'ahorro' },
    { page: 'config', section: null },
    ...CONFIG_SECTIONS.map((section): Route => ({ page: 'config', section })),
  ]

  it.each(routes)('round-trips %o', (route) => {
    expect(parseHash(formatHash(route), false)).toEqual(route)
  })

  it('writes readable hashes', () => {
    expect(formatHash({ page: 'importar', tab: 'bandeja' })).toBe('#/importar')
    expect(formatHash({ page: 'config', section: 'tarjetas' })).toBe('#/config/tarjetas')
    expect(formatHash({ page: 'buscar', q: 'café' })).toBe('#/buscar?q=caf%C3%A9')
  })
})

describe('month screens carry their month in the URL', () => {
  it.each<[string, Route]>([
    ['#/resumen?mes=2026-03', { page: 'resumen', mes: '2026-03' }],
    ['#/anio?mes=2025-12', { page: 'anio', mes: '2025-12' }],
    ['#/proyeccion?mes=2026-01', { page: 'proyeccion', mes: '2026-01' }],
    ['#/fijos?mes=2026-11', { page: 'fijos', mes: '2026-11' }],
  ])('%s round-trips', (hash, route) => {
    expect(parseHash(hash, false)).toEqual(route)
    expect(formatHash(route)).toBe(hash)
  })

  it.each(['2026-13', '2026-00', '1999-12', '2100-01', '2026-3', 'marzo', ''])('ignores an invalid month (%s)', (mes) => {
    expect(parseHash(`#/resumen?mes=${mes}`, false)).toEqual({ page: 'resumen' })
  })

  it('screens without a month ignore ?mes=', () => {
    expect(parseHash('#/ahorro?mes=2026-03', false)).toEqual({ page: 'ahorro' })
  })

  it('withPeriod / withoutPeriod touch month screens only', () => {
    expect(withPeriod({ page: 'resumen' }, '2026-05')).toEqual({ page: 'resumen', mes: '2026-05' })
    expect(withoutPeriod({ page: 'fijos', mes: '2026-05' })).toEqual({ page: 'fijos' })
    const search: Route = { page: 'buscar', q: 'uber' }
    expect(withPeriod(search, '2026-05')).toBe(search)
    expect(withoutPeriod(search)).toBe(search)
    expect(isPeriodRoute({ page: 'anio' })).toBe(true)
    expect(isPeriodRoute({ page: 'config', section: null })).toBe(false)
  })
})
