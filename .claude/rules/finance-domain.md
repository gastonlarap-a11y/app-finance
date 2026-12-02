---
paths:
  - "backend/finance/**"
  - "backend/users/**"
  - "frontend/src/engine/**"
---

# Finance domain invariants

Each rule holds in Go and in the web engine alike (Go⇄TS parity: `AGENTS.md`).

- **`finance`** (`backend/finance/`) is the core domain — one file per entity plus `period.go`
  (YYYY-MM math), `result.go` (view models) and `service.go` (bound methods + summaries).
  Per-month values resolve by lexical `period` string comparison; fixed expenses use
  effective-dated overrides + sparse payments (`backend/finance/fixedexpense.go`).
- **`users`** (`backend/users/`) = multi-user profiles, no login: one shared SQLite DB, every
  finance row carries `user_id`, active id in the in-memory `users.Session`.
- **Savings contributions are a monthly outflow**: they lower `Disponible`/`Balance` and the carried
  balance (`cumulativeBalanceBefore`) but are reported as `Ahorro`, apart from `Gastos`, and never
  count against category budgets. Contributions of a trashed goal are excluded everywhere
  (`liveGoalContributions`), like installments of a deleted expense. A withdrawal is a negative
  contribution (`WithdrawSavings`); a goal's balance never goes below zero at any month
  (`goalHeadroom`). A goal that follows a
  savings account holds its balance, and the net transfers into it are the month's Ahorro
  (`goalTransfers`, summed by every savings helper — never read contributions alone).
- **Salary**: read it only through `salaryByMonth` (Go `salary.go`, TS mirror) — the month's
  confirmed `period_salaries` row, else the base salary in effect (`salary_plans`) as expected.
- **Carried balance restarts at a reconciliation**: `cumulativeBalanceBefore` = latest
  `reconciliations` row before the month (real closing balance; the opening balance is one on the
  month before the first) + `flowsBetween` it and the month. Any new monthly flow must be added to
  `flowsBetween` (Go and TS) and to the year/forecast loops, which reset at a reconciled close.
- **Net worth** (`networth.go`, TS mirror) = Σ account balances at the close (`accountsSummary`,
  the real one where reconciled; goal-backed accounts included, shown as `enMetas`) − card
  charges billed and unpaid (`CardOwed`) − cuotas of purchases made by then billed later +
  unsettled receivables. A goal without an account is never added: its money is already in the
  accounts. It reuses `accountsSummary` per month on purpose, so it always agrees with Conciliar.
- **Fixed-expense charges go through `fixedCharge`** (Go `uf.go`, TS `engine/finance/fixedexpense.ts`):
  a fixed expense bills only where `billsIn` (its `interval_months` schedule) and converts UF amounts
  with that month's `uf_values` row. Never read `resolveAsOf` of a fixed expense as a peso charge.
  UF values are downloaded by the frontend (`lib/uf.ts`, mindicador.cl), never by the backend.
- **Effective-dated values** (fixed-expense amounts, category budgets): rows apply from
  `effective_from` onward; resolve with `latestAsOf`/`resolveAsOf`, sum ranges with `sumAsOf`
  (`backend/finance/fixedexpense.go`, mirrored in `frontend/src/engine/finance/fixedexpense.ts`).
- **Soft delete** (bun `soft_delete`) on cards/categories/incomes/expenses/fixed_expenses/users;
  deleted rows surface in the frontend "Papelera" (`TrashView.tsx`) with restore. Children of a
  trashed parent are frozen (no paying its cuotas, no deleting its contributions); an edit may keep
  a trashed card a row already has (`billingDayFor(…, allowTrashed)`), nothing new may use it.
  A rename cascade (category, merchant) reaches trashed rows too (`WhereAllWithDeleted`; no
  `deleted_at IS NULL` in TS), or a restore brings back a name that no longer exists.
  Deleting for good happens only from the trash (`PurgeTrashItem`/`EmptyTrash`, `users.PurgeUser`,
  which finds every `user_id` table at run time); children go by `ON DELETE CASCADE`.
- **Views over the ledger, never a second ledger**: accounts (`account.go`) and due dates
  (`dues.go`) only attribute or read existing flows; transfers between own accounts
  (`transfer.go`, fixed or `salary_rest`) only move account balances, and an account
  reconciliation (`accountreconciliation.go`) only restarts one account's balance. A receivable
  settles as a refund (`insertRefund`), a foreign-currency purchase keeps its pesos in
  `installment_amount`. None of them adds a monthly flow to `flowsBetween`. In the accounts view
  only, what goes on a card leaves its account when it was paid (`cardpayment.go` `paymentPeriod`):
  a cuota or fixed charge marked paid in the month of its `paid_at` (local time), clamped between
  its billing month and its statement's due month; an unpaid one in its own month when the card
  has no payment day and the user marked its latest statements (3, at least 2) all paid within
  their own month (`learnSameMonthPayers`), else in the due month (imported «pagar hasta», else
  the card's payment day, else the month after the cutoff). `AccountView.startBalance` is the
  month's start: the previous close, the real one where reconciled.
- **An expense's note is the user's words** (`expenses.note`, ≤ 500 characters): only
  `SetExpenseNote` writes it — `UpdateExpense` and the bank merge (`mergeIntoExpense`) list their
  columns and never touch it; search matches it like the description (`fold`).
- **A split expense is still ONE charge** (`split.go`, TS `engine/finance/splits.ts`):
  `expense_splits` rows are per-category weights that add up to the expense's total when set
  (`SetExpenseSplits`, 2–10 parts, distinct categories); `expenses.category` holds the largest
  part's. Cuotas, the bank merge, statements, prepay/defer and refunds see one expense; only
  per-category sums share each cuota/refund out (`splitter.each` → `shareOut`: proportional,
  whole pesos, the last part takes the remainder). Any new per-category aggregation must go
  through `loadSplitter` (Go and TS), and a category rename reaches `expense_splits`.
- **Paid cuotas are immutable (invariant)**: `UpdateExpense` never regenerates installments —
  `replanInstallments` adapts them by number (stable ids: statement lines link to them). A pending
  cuota takes a new amount only when the edit changes it (a bank-rounded or hand-set cuota stays) and
  keeps its month while the date/card lead to the same billing month (a statement's months, a
  prepayment, a postponed first cuota: `DeferExpense`); paid cuotas are never dropped or moved.
  Input ranges: years 2000–2099 (`minYear`/`maxYear`), up to 120 cuotas (`maxInstallments`).
