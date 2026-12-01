-- Una nota libre por gasto («regalo de cumpleaños de la Cami», «reembolsable
-- por la empresa»): se busca y se exporta. La fusión con un movimiento del banco
-- no la toca (las palabras del usuario se quedan), y los triggers de sync de
-- expenses ya cubren la columna nueva.
ALTER TABLE expenses ADD COLUMN note TEXT NOT NULL DEFAULT '';
