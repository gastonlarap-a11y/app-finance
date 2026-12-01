DROP TRIGGER IF EXISTS sync_dirty_expense_splits_del;

--bun:split
DROP TRIGGER IF EXISTS sync_dirty_expense_splits_upd;

--bun:split
DROP TRIGGER IF EXISTS sync_dirty_expense_splits_ins;

--bun:split
DROP INDEX IF EXISTS idx_expense_splits_user_category;

--bun:split
DROP TABLE IF EXISTS expense_splits;
