// Supported statement formats: the label each parser reports and what the
// import screen lists. Kept apart from the parser registry (detect.ts, loaded
// lazily with the parsers themselves) so the help text costs nothing to show;
// statements.test.ts checks every parser's label is one of these and back.

interface StatementFormat {
  label: string
  kind: 'account' | 'card' // cartola de cuenta | estado de cuenta de tarjeta
  issuer: string
}

export const STATEMENT_FORMATS = {
  itauAccount: { label: 'Cartola Itaú (cuenta corriente)', kind: 'account', issuer: 'Itaú' },
  bancoChileCard: { label: 'Estado de cuenta tarjeta de crédito Banco de Chile', kind: 'card', issuer: 'Banco de Chile' },
  itauCard: { label: 'Estado de cuenta tarjeta de crédito Itaú', kind: 'card', issuer: 'Itaú' },
  itauWebCard: { label: 'Estado de cuenta tarjeta de crédito Itaú (descargado de la web)', kind: 'card', issuer: 'Itaú' },
  cencosudCard: { label: 'Estado de cuenta tarjeta Cencosud Scotiabank', kind: 'card', issuer: 'Cencosud Scotiabank' },
  cmrCard: { label: 'Estado de cuenta tarjeta CMR Falabella', kind: 'card', issuer: 'CMR Falabella' },
} as const satisfies Record<string, StatementFormat>

const issuersOf = (kind: StatementFormat['kind']): string[] => [
  ...new Set(Object.values(STATEMENT_FORMATS).filter((f) => f.kind === kind).map((f) => f.issuer)),
]

const orList = new Intl.ListFormat('es', { type: 'disjunction' })

// pdfFormatsSummary words the supported PDFs for the import screen, e.g.
// «cartola Itaú, o estado de cuenta de tarjeta Itaú, Banco de Chile, … o CMR Falabella».
export function pdfFormatsSummary(): string {
  return `cartola ${orList.format(issuersOf('account'))}, o estado de cuenta de tarjeta ${orList.format(issuersOf('card'))}`
}
