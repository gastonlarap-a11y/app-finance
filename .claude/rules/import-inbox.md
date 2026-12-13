---
paths:
  - "backend/finance/{import,cardstatement,statement,cutoff,descriptor,fixedmatch,merge,reference,refund}*.go"
  - "frontend/src/engine/finance/{service,cutoff,descriptor,fixedmatch}.ts"
  - "frontend/src/engine/finance/{imports,importrules,cardstatements,merge}*.test.ts"
  - "frontend/src/lib/statements/**"
  - "frontend/src/components/{ImportInboxView,StatementImport,CardStatements,CsvImport}.tsx"
  - "frontend/scripts/**"
  - "backend/mailsync/**"
---

# Import inbox (invariant)

Detail: `ARCHITECTURE.md` §18.

- Bank movements (card statements, cartolas: PDF or CSV) only enter through
  `finance.StageCandidates`/`stageItems` into `import_items` and become expenses (or, for bank
  credits, extra incomes) only when the user confirms them (`ConfirmImportItem`/`LinkImportItem`/
  `ConfirmImportItemAsIncome`), or mark a fixed expense's month paid (`LinkImportItemToFixed`).
  Never create expenses straight from a parser. The one exception, asked for by the user: purchase
  emails go through `finance.StageEmail`, which confirms a plain CLP one-payment purchase with a
  known category (merchant rule first, else the AI's pick among the profile's categories) or merges
  it into the single expense typed by hand that matches; abonos, other currencies, cuotas, a twin
  email from another sender (same amount or ≤ 0.5 % apart: `nearAmount`, Go and TS), several
  look-alike expenses, no category or «revisar todo» stay pending (`Hold*`), keeping the AI's
  category (`ai_category`, offered as the item's suggestion after a rule, Go and TS). Undo = trash
  the expense (its item reopens).
- A statement or cartola line that reconciles with an email already confirmed completes that
  expense (`completeWithStatement` → `applyBankFacts`, TS mirror): bank date, amount, cuotas,
  month, descriptor, and the card when the email had none; a line linked to the email expense's
  cuota only adds the descriptor. An email item's reference is its Message-ID: never listed as a
  bank code (`expenseReferencesSQL`), which instead lists the reconciled statement item's code.
- An item's `kind` (gasto | abono) is fixed when staged — `lineCandidate` turns negative charge
  lines into abono — and every confirm path checks it (`requireKind`; an abono may also become the
  refund of an expense: `ConfirmImportItemAsRefund`); items in another currency need a whole-peso
  amount (`requirePesos`).
- Credit-card statements are stored whole (`ImportCardStatement` → `card_statements` + lines +
  schedule) and feed the inbox from the same path. A purchase seen again in a later statement is
  matched by its stable operation number (`operationNumber`, last 8 digits), never by its key or
  wording. The bank's reference code is kept on the item and on the lines, and never discarded: it
  is the user's proof in a dispute.
- Card expenses are placed by the statements' real cutoff windows (`cardCutoff`); the card's
  billing day is only the fallback.
- A bank movement that matches an expense entered by hand merges into it (`mergeIntoExpense`): the
  bank wins on date, amount and month, the user's words stay, the bank's descriptor goes to
  `bank_description`, and paid cuotas never move.
- A movement that is a leg of a transfer between own accounts is confirmed with
  `LinkImportItemToTransfer` (no expense, no income); a repeat from another format is only
  flagged (`DuplicateItem*`, `inboxmatch.go`) — never delete or merge inbox items automatically.
- Statement parsers live in the frontend (`frontend/src/lib/statements/`, shared by desktop and
  web); the user uploads every statement by hand. Parser fixtures must be anonymized
  (public repo) — `frontend/scripts/pdf-runs.mjs` dumps a PDF's positioned text runs.
- Purchase emails (desktop only, `backend/mailsync`, ARCHITECTURE §24): the AI's answer is a claim
  — every field is validated in Go and an email that does not hold up is unreadable, never
  repaired; one email = one batch through `StageCandidates`; an email whose reference is already
  staged for the profile is never sent to the AI again (`StagedEmailRefs`); the watermark moves
  only past staged chunks, so an AI that cannot run (limit, sign-in, timeout) retries next time.
  Its settings screen links only official pages and installers (`lib/mailsetup.ts`).
