import { useId, useRef, useState } from 'react'
import { FinanceService, type CardStatementImport, type StageSummary } from '@/services/finance'
import type { DetectedStatement } from '@/lib/statements/detect'
import { pdfFormatsSummary } from '@/lib/statements/formats'
import { FileUp, X } from 'lucide-react'
import { errorText } from '@/lib/useQuery'
import { Button, Callout, IconButton } from './ui'
import { CsvImportDialog } from './CsvImport'

// Outcome of one file of an import run, shown until dismissed or replaced.
type Outcome =
  | { kind: 'done'; file: string; format: string; results: string[]; notes: string[]; warnings: string[] }
  | { kind: 'error'; file: string; message: string }

// readStatement loads pdf.js and the parsers on demand (they are large and only
// needed here) and recognizes the document.
async function readStatement(data: ArrayBuffer): Promise<DetectedStatement> {
  const [{ extractRuns }, { parseStatement }] = await Promise.all([
    import('@/lib/statements/pdfText'),
    import('@/lib/statements/detect'),
  ])
  return parseStatement(await extractRuns(data))
}

// fileHash fingerprints the PDF (SHA-256, hex) so a statement records which
// file it came from; '' where Web Crypto is unavailable (insecure context).
async function fileHash(data: ArrayBuffer): Promise<string> {
  if (!globalThis.crypto?.subtle) return ''
  const digest = await crypto.subtle.digest('SHA-256', data)
  return [...new Uint8Array(digest)].map((b) => b.toString(16).padStart(2, '0')).join('')
}

function plural(n: number, one: string, many: string): string {
  return `${n} ${n === 1 ? one : many}`
}

function stagedText(s: StageSummary, reconciledWith: string): string {
  return (
    `${plural(s.added, 'movimiento nuevo', 'movimientos nuevos')} por revisar` +
    (s.duplicates > 0 ? `, ${plural(s.duplicates, 'ya estaba', 'ya estaban')}` : '') +
    (s.reconciled > 0 ? `, ${plural(s.reconciled, 'conciliado', 'conciliados')} con ${reconciledWith}` : '')
  )
}

function cardStatementText(label: string, r: CardStatementImport): string {
  if (r.alreadyImported) return `${label}: ya estaba importado.`
  return (
    `${label}: ${stagedText(r, 'otras fuentes')}` +
    (r.merged > 0 ? `, ${plural(r.merged, 'compra unida', 'compras unidas')} con gastos que ingresaste a mano (fecha y monto del banco)` : '') +
    (r.linkedInstallments > 0 ? `, ${plural(r.linkedInstallments, 'cuota enlazada', 'cuotas enlazadas')} a gastos que ya tenías` : '') +
    (r.paymentsMatched > 0 ? `, ${plural(r.paymentsMatched, 'pago conciliado', 'pagos conciliados')} con la cartola` : '') +
    '.'
  )
}

// importParsed sends what was read to the backend: a cartola's movements to
// the inbox, each card statement whole. Returns one line per result, or the
// first business error.
async function importParsed(parsed: DetectedStatement, data: ArrayBuffer): Promise<{ results: string[] } | { error: string }> {
  if (parsed.kind === 'batch') {
    const res = await FinanceService.StageImport(parsed.batch)
    if (res.error || !res.data) return { error: res.error?.message ?? 'No se pudo importar.' }
    return { results: [`${parsed.format}: ${stagedText(res.data, 'otras fuentes')}.`] }
  }
  const hash = await fileHash(data)
  const results: string[] = []
  for (const st of parsed.statements) {
    const res = await FinanceService.ImportCardStatement({ ...st, fileHash: hash })
    const label = `Estado ${st.kind} ••${st.cardLastDigits}`
    if (res.error || !res.data) return { error: `${label}: ${res.error?.message ?? 'no se pudo importar.'}` }
    results.push(cardStatementText(label, res.data))
  }
  return { results }
}

// isCsv tells a CSV export (any bank, columns mapped by the user) from a PDF.
function isCsv(file: File): boolean {
  return file.type === 'text/csv' || /\.(csv|txt)$/i.test(file.name)
}

// StatementImport reads a bank statement (a PDF we have a parser for, or a
// CSV export of any bank) and stages its movements in the inbox, then reports
// exactly what happened: what was added, what was already there, what was
// skipped on purpose and any check that failed.
export function StatementImport({ onImported }: { onImported: () => void }) {
  const inputId = useId()
  const input = useRef<HTMLInputElement>(null)
  const [busy, setBusy] = useState<string | null>(null) // the file being read
  const [dragging, setDragging] = useState(false)
  const [outcomes, setOutcomes] = useState<Outcome[]>([])
  const [csv, setCsv] = useState<{ file: string; rows: string[][] } | null>(null)

  // readCsv parses a CSV for the column-mapping dialog, or says why it cannot.
  async function readCsv(file: File): Promise<{ rows: string[][] } | Outcome> {
    const { decodeText, parseCsv } = await import('@/lib/statements/csv')
    const rows = parseCsv(decodeText(new Uint8Array(await file.arrayBuffer())))
    if (rows.length < 2) return { kind: 'error', file: file.name, message: 'El archivo no tiene filas que leer.' }
    return { rows }
  }

  async function importPdf(file: File): Promise<Outcome> {
    try {
      const data = await file.arrayBuffer()
      // pdf.js may transfer (detach) the buffer it reads: hand it a copy.
      const parsed = await readStatement(data.slice(0))
      const res = await importParsed(parsed, data)
      if ('error' in res) return { kind: 'error', file: file.name, message: res.error }
      return { kind: 'done', file: file.name, format: parsed.format, results: res.results, notes: parsed.notes, warnings: parsed.warnings }
    } catch (err) {
      return { kind: 'error', file: file.name, message: errorText(err) }
    }
  }

  // importFiles reads the PDFs one after another (a later statement of the
  // same card builds on the earlier one); a CSV needs its columns mapped, so
  // only one opens its dialog per run.
  async function importFiles(files: readonly File[]) {
    if (files.length === 0 || busy) return
    const results: Outcome[] = []
    let csvFile: File | null = null
    let imported = false
    try {
      for (const file of files) {
        setBusy(file.name)
        if (isCsv(file)) {
          if (csvFile) {
            results.push({ kind: 'error', file: file.name, message: 'Importa los CSV de a uno: cada uno necesita elegir sus columnas.' })
          } else {
            csvFile = file
          }
          continue
        }
        const out = await importPdf(file)
        if (out.kind === 'done') imported = true
        results.push(out)
      }
      if (csvFile) {
        try {
          const read = await readCsv(csvFile)
          if ('rows' in read) setCsv({ file: csvFile.name, rows: read.rows })
          else results.push(read)
        } catch (err) {
          results.push({ kind: 'error', file: csvFile.name, message: errorText(err) })
        }
      }
    } finally {
      setOutcomes(results)
      setBusy(null)
      if (imported) onImported()
      if (input.current) input.current.value = '' // allow picking the same file again
    }
  }

  return (
    <div className="space-y-3">
      <div
        className={`flex flex-wrap items-center gap-3 rounded-xl border border-dashed p-3 transition-colors ${
          dragging ? 'border-accent bg-accent-soft' : 'border-line-strong'
        }`}
        onDragOver={(e) => {
          if (!e.dataTransfer.types.includes('Files')) return
          e.preventDefault()
          e.dataTransfer.dropEffect = 'copy'
          setDragging(true)
        }}
        onDragLeave={(e) => {
          if (!e.currentTarget.contains(e.relatedTarget as Node | null)) setDragging(false)
        }}
        onDrop={(e) => {
          e.preventDefault()
          setDragging(false)
          void importFiles([...e.dataTransfer.files]) // errors are caught inside importFiles
        }}
      >
        <input
          ref={input}
          id={inputId}
          type="file"
          multiple
          accept="application/pdf,.pdf,text/csv,.csv"
          className="sr-only"
          // Opened by the button below: keep it out of the tab order and the a11y tree.
          tabIndex={-1}
          aria-hidden="true"
          onChange={(e) => void importFiles([...(e.target.files ?? [])])}
        />
        <Button icon={FileUp} onClick={() => input.current?.click()} loading={busy != null}>
          {busy != null ? `Leyendo ${busy}…` : 'Importar cartolas (PDF o CSV)'}
        </Button>
        <span className="text-xs text-fg-subtle">
          O arrástralas aquí; puedes elegir varias a la vez. PDF: {pdfFormatsSummary()}. CSV: la cartola exportada por cualquier
          banco (eliges qué columna es cada dato). Reimportar el mismo archivo no duplica movimientos.
        </span>
      </div>

      {csv && (
        <CsvImportDialog
          fileName={csv.file}
          rows={csv.rows}
          onClose={() => setCsv(null)}
          onImported={(summary, skipped) => {
            setCsv(null)
            setOutcomes((prev) => [
              ...prev,
              {
                kind: 'done',
                file: csv.file,
                format: 'CSV',
                results: [`CSV: ${stagedText(summary, 'otras fuentes')}.`],
                notes: skipped > 0 ? [`${skipped} filas omitidas (títulos, totales o saldos).`] : [],
                warnings: [],
              },
            ])
            onImported()
          }}
        />
      )}

      {outcomes.map((outcome, i) => (
        <Callout
          // Several files may share a name (from different folders); the
          // list is replaced whole per run.
          key={`${i}:${outcome.file}`}
          role="status"
          tone={outcome.kind === 'error' ? 'negative' : outcome.warnings.length > 0 ? 'caution' : 'positive'}
          title={outcome.file}
          action={
            <IconButton
              label={`Cerrar el resultado de ${outcome.file}`}
              icon={X}
              size="sm"
              onClick={() => setOutcomes((prev) => prev.filter((o) => o !== outcome))}
            />
          }
        >
          {outcome.kind === 'error' ? (
            <p>{outcome.message}</p>
          ) : (
            <>
              {outcome.results.map((r) => (
                <p key={r}>{r}</p>
              ))}
              {outcome.warnings.length > 0 && (
                <ul className="list-disc space-y-0.5 pl-5">
                  {outcome.warnings.map((w) => (
                    <li key={w}>{w}</li>
                  ))}
                </ul>
              )}
              {outcome.notes.map((n) => (
                <p key={n} className="text-xs text-fg-muted">
                  {n}
                </p>
              ))}
            </>
          )}
        </Callout>
      ))}
    </div>
  )
}
