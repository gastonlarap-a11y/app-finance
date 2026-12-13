import { describe, expect, it } from 'vitest'
import { splitStatements } from '@/engine/db/splitStatements'
import { migrationFiles } from '@/engine/db/migrations'
import { createTestDb } from '@/engine/testing/db'
import { NewerSchemaError, runMigrations } from '@/engine/db/migrator'
import { asString } from '@/engine/db/types'

describe('splitStatements', () => {
  it('separa por líneas --bun:split exactas', () => {
    const sql = 'CREATE TABLE a (id INTEGER);\n--bun:split\nCREATE TABLE b (id INTEGER);\n'
    expect(splitStatements(sql)).toHaveLength(2)
  })
  it('directiva desconocida falla como en bun', () => {
    expect(() => splitStatements('--bun:nope\nSELECT 1;')).toThrow('unknown bun directive')
  })
  it('ignora fragmentos vacíos', () => {
    expect(splitStatements('--bun:split\nSELECT 1;\n')).toHaveLength(1)
  })
})

describe('migrationFiles', () => {
  it('descubre las migraciones reales en orden numérico global', () => {
    const names = migrationFiles().map((f) => f.name)
    expect(names).toEqual([
      '20260628004',
      '20260628005',
      '20260628006',
      '20260630010',
      '20260630011',
      '20260630012',
      '20260702013',
      '20260923014',
      '20260923015',
      '20260924016',
      '20260925018',
      '20260926019', // *.tx.up.sql: bun's transactional suffix, same name rule
      '20260926020',
      '20260926021',
      '20260926022',
      '20260926023',
      '20260926024',
      '20260926025',
      '20260926026',
      '20260926027',
      '20260926028',
      '20260927029',
      '20260927030',
      '20260927031',
      '20260927032',
      '20260927033',
      '20260927034',
      '20260927035',
      '20260928036',
      '20260929038',
      '20260929039',
      '20260929040',
      '20260929041',
      '20260929042',
      '20261201043', // expenses.note
      '20261201044', // expense_splits
      '20261213045', // import_ai_category
    ])
  })

  it('nombra un archivo .tx.up.sql por su prefijo numérico, como bun', () => {
    const files = migrationFiles({ '../x/20990101001_algo.tx.up.sql': 'SELECT 1;' })
    expect(files.map((f) => f.name)).toEqual(['20990101001'])
  })
})

describe('runMigrations', () => {
  it('registra en bun_migrations los mismos nombres que bun y es idempotente', async () => {
    const db = await createTestDb()
    const rows = db.query('SELECT name, group_id FROM bun_migrations ORDER BY id ASC')
    expect(rows.map((r) => asString(r.name))).toEqual(migrationFiles().map((f) => f.name))
    // Todas en un mismo grupo, como un único Migrate() de bun.
    expect(new Set(rows.map((r) => r.group_id)).size).toBe(1)

    // Segunda pasada: no-op (igual que RunMigrations en cada arranque desktop).
    expect(runMigrations(db)).toBe(0)
    expect(db.query('SELECT COUNT(*) AS n FROM bun_migrations')[0]?.n).toBe(rows.length)
  })

  it('rechaza sin escribir una base de una versión más nueva, e ignora migraciones retiradas', async () => {
    const db = await createTestDb()
    // Retiradas (template) o sólo de escritorio: anteriores a la última conocida.
    // 20260929037 borra la tabla del correo en escritorio: tiene que ordenar antes
    // que la última migración de finanzas, o el iPad rechazaría cada base de escritorio.
    db.exec("INSERT INTO bun_migrations (name, group_id) VALUES ('20260628001', 1), ('20260924017', 1), ('20260929037', 1)")
    expect(runMigrations(db)).toBe(0)

    db.exec("INSERT INTO bun_migrations (name, group_id) VALUES ('99991231999', 99)")
    const before = db.query('SELECT COUNT(*) AS n FROM bun_migrations')[0]?.n
    expect(() => runMigrations(db)).toThrow(NewerSchemaError)
    expect(db.query('SELECT COUNT(*) AS n FROM bun_migrations')[0]?.n).toBe(before)
  })

  it('deja el esquema utilizable (tablas y seed)', async () => {
    const db = await createTestDb()
    // Usuario 1 sembrado por la migración 010.
    expect(db.query('SELECT name FROM users WHERE id = 1')[0]?.name).toBe('Gastón')
    // settings sembrada con una única fila id=1.
    expect(db.query('SELECT default_billing_day FROM settings WHERE id = 1')[0]?.default_billing_day).toBe(24)
  })
})
