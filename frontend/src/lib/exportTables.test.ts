import { describe, expect, it } from 'vitest'
import { exportBasename, monthTable, searchTable, toCsv } from '@/lib/exportTables'
import type { ExpenseHit, ExportTable, MonthlySummary, Movimiento } from '@/services/contract'

describe('toCsv', () => {
  it('usa ; como separador, BOM y comillas RFC 4180', () => {
    const t: ExportTable = {
      sheet: 'x',
      columns: [
        { title: 'Descripción', kind: 'text' },
        { title: 'Monto', kind: 'money' },
      ],
      rows: [
        ['Pan; leche', '1500'],
        ['Dice "hola"', '9007199254740993'],
        ['Multi\nlínea', ''],
      ],
    }
    expect(toCsv(t)).toBe(
      '﻿Descripción;Monto\r\n"Pan; leche";1500\r\n"Dice ""hola""";9007199254740993\r\n"Multi\nlínea";\r\n',
    )
  })

  it('neutraliza celdas que una planilla leería como fórmula (OWASP), sin tocar números', () => {
    const t: ExportTable = {
      sheet: 'x',
      columns: [
        { title: 'Descripción', kind: 'text' },
        { title: 'Monto', kind: 'money' },
      ],
      rows: [
        ['=HYPERLINK("http://x")', '-5000'],
        ['+56 9 1234', '15000.5'],
        ['@SUM(A1)', '0'],
        ['－1+1', '1'],
        ['\tTAB', '2'],
      ],
    }
    expect(toCsv(t).split('\r\n').slice(1, 6)).toEqual([
      `"'=HYPERLINK(""http://x"")";-5000`,
      `'+56 9 1234;15000.5`,
      `'@SUM(A1);0`,
      `'－1+1;1`,
      `"'\tTAB";2`,
    ])
  })
})

// noteCell is the «Nota» cell of a table's only row, checking it lines up
// with its header (every row as wide as the columns).
function noteCell(t: ExportTable): string | undefined {
  const at = t.columns.findIndex((c) => c.title === 'Nota')
  expect(at).toBeGreaterThanOrEqual(0)
  expect(t.rows.every((r) => r.length === t.columns.length)).toBe(true)
  return t.rows[0]?.[at]
}

describe('the note column', () => {
  it('is exported with the month', () => {
    // Only the fields monthTable reads; the cast keeps the fixture short.
    const mov = { source: 'cuota', date: '2026-02-10T00:00:00Z', description: 'Perfume', category: '', merchant: '',
      cardName: '', number: 1, total: 1, status: 'pendiente', amount: '45000', references: [], note: 'Regalo Cami' } as unknown as Movimiento
    const summary = { period: '2026-02', movimientos: [mov] } as unknown as MonthlySummary
    expect(noteCell(monthTable(summary))).toBe('Regalo Cami')
  })

  it('is exported with a search', () => {
    // Only the fields searchTable reads; the cast keeps the fixture short.
    const hit = { expense: { date: '2026-02-10T00:00:00Z', description: 'Perfume', merchant: '', category: '',
      installmentsTotal: 1, installmentAmount: '45000', note: 'Regalo Cami' }, cardName: '', paidCount: 0, total: '45000',
      firstPeriod: '2026-02', lastPeriod: '2026-02', tags: [], references: [] } as unknown as ExpenseHit
    expect(noteCell(searchTable([hit]))).toBe('Regalo Cami')
  })
})

describe('exportBasename', () => {
  it('deja un nombre de archivo seguro', () => {
    expect(exportBasename('mes', '2026-09')).toBe('app-finance-mes-2026-09')
    expect(exportBasename('búsqueda', 'a/b c')).toBe('app-finance-b-squeda-a-b-c')
  })
})
