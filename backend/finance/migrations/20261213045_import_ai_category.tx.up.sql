-- The category the AI chose for a purchase email (one of the profile's, as
-- named when it was read). A movement left in the inbox keeps it, so Importar
-- offers it when the person confirms by hand; a learned merchant rule still
-- wins. The sync triggers of import_items already cover the new column.
ALTER TABLE import_items ADD COLUMN ai_category TEXT NOT NULL DEFAULT '';
