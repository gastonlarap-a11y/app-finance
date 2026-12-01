-- Un gasto dividido entre categorías (el súper con farmacia): cada parte es el
-- peso de una categoría en el total del gasto. Las sumas por categoría reparten
-- cada cuota y cada reembolso en esas proporciones; el gasto sigue siendo un
-- solo cargo para la cartola, la fusión con el banco y sus cuotas. Sin filas,
-- el gasto no está dividido.
CREATE TABLE IF NOT EXISTS expense_splits (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id INTEGER NOT NULL,
    expense_id INTEGER NOT NULL REFERENCES expenses(id) ON DELETE CASCADE,
    position INTEGER NOT NULL,
    category TEXT NOT NULL,
    amount TEXT NOT NULL,
    UNIQUE (expense_id, position)
);

--bun:split
CREATE INDEX IF NOT EXISTS idx_expense_splits_user_category ON expense_splits(user_id, category);

--bun:split
CREATE TRIGGER IF NOT EXISTS sync_dirty_expense_splits_ins AFTER INSERT ON expense_splits BEGIN UPDATE sync_state SET dirty = 1 WHERE id = 1 AND dirty = 0; END;

--bun:split
CREATE TRIGGER IF NOT EXISTS sync_dirty_expense_splits_upd AFTER UPDATE ON expense_splits BEGIN UPDATE sync_state SET dirty = 1 WHERE id = 1 AND dirty = 0; END;

--bun:split
CREATE TRIGGER IF NOT EXISTS sync_dirty_expense_splits_del AFTER DELETE ON expense_splits BEGIN UPDATE sync_state SET dirty = 1 WHERE id = 1 AND dirty = 0; END;
