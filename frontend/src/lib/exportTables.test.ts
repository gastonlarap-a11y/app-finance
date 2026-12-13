import { describe, expect, it } from 'vitest'
import { exportBasename, forecastTable, monthTable, searchTable, toCsv } from '@/lib/exportTables'
import { formatCLP } from '@/lib/format'
import type { CashFlow, ExpenseHit, ExportTable, MonthlySummary, Movimiento } from '@/services/contract'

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

// Only the fields monthTable / searchTable read; the casts keep the fixtures short.
const movOf = (over: Partial<Movimiento>) =>
  ({ source: 'cuota', date: '2026-02-10T00:00:00Z', description: 'Perfume', category: '', merchant: '', cardName: '', number: 1,
    total: 1, status: 'pendiente', amount: '45000', references: [], note: '', splits: [], ...over }) as unknown as Movimiento
const hitOf = (expense: Partial<ExpenseHit['expense']>, over: Partial<ExpenseHit> = {}) =>
  ({ expense: { date: '2026-02-10T00:00:00Z', description: 'Perfume', merchant: '', category: '', installmentsTotal: 1,
    installmentAmount: '45000', note: '', ...expense }, cardName: '', paidCount: 0, total: '45000', firstPeriod: '2026-02',
    lastPeriod: '2026-02', tags: [], references: [], splits: [], ...over }) as unknown as ExpenseHit
const month = (...movimientos: Movimiento[]) => ({ period: '2026-02', movimientos }) as unknown as MonthlySummary

describe('the note column', () => {
  it('is exported with the month', () => {
    expect(noteCell(monthTable(month(movOf({ note: 'Regalo Cami' }))))).toBe('Regalo Cami')
  })

  it('is exported with a search', () => {
    expect(noteCell(searchTable([hitOf({ note: 'Regalo Cami' })]))).toBe('Regalo Cami')
  })
})

describe('the category column of a split expense', () => {
  const categoryCell = (t: ExportTable) => t.rows[0]?.[t.columns.findIndex((c) => c.title === 'Categoría')]

  it('names each category with its part of the month’s cuota', () => {
    const split = movOf({ category: 'Comida', splits: [{ category: 'Comida', total: '6000' }, { category: 'Farmacia', total: '4000' }] })
    expect(categoryCell(monthTable(month(split)))).toBe(`Comida ${formatCLP('6000')} · Farmacia ${formatCLP('4000')}`)
    expect(categoryCell(monthTable(month(movOf({ category: 'Comida' }))))).toBe('Comida')
  })

  it('names each category with its part of the purchase in a search', () => {
    const hit = hitOf({ category: 'Hogar' }, { splits: [{ category: 'Hogar', amount: '20000' }, { category: 'Regalos', amount: '10000' }] })
    expect(categoryCell(searchTable([hit]))).toBe(`Hogar ${formatCLP('20000')} · Regalos ${formatCLP('10000')}`)
  })
})

describe('exportBasename', () => {
  it('deja un nombre de archivo seguro', () => {
    expect(exportBasename('mes', '2026-09')).toBe('app-finance-mes-2026-09')
    expect(exportBasename('búsqueda', 'a/b c')).toBe('app-finance-b-squeda-a-b-c')
  })
})

describe('the forecast table', () => {
  it('exports every month with every column, money as decimal strings', () => {
    const cash = {
      months: [
        { period: '2026-12', cuotas: '100000', fijos: '50000', comprometido: '150000', ahorro: '0', ingresos: '2000000', ingresoEstimado: true,
          libre: '1850000', saldoProyectado: '1850000', gastoVariable: '300000', porCobrar: '0', saldoEstimado: '1550000' },
      ],
      variable: { average: '300000', from: '2026-09', to: '2026-11', months: 3 },
      porCobrar: '0',
      porCobrarEn: '',
    } as CashFlow
    const t = forecastTable(cash)
    expect(t.sheet).toBe('Proyección 2026-12')
    expect(t.rows).toEqual([['Diciembre de 2026', '100000', '50000', '0', '2000000', 'Sí', '1850000', '300000', '0', '1850000', '1550000']])
  })
})

