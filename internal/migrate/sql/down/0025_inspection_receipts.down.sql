-- An older binary cannot honour an inspection receipt. Refuse rather than drop it.
CREATE TEMP TABLE inspection_receipt_guard (safe INTEGER CHECK (safe = 1));
INSERT INTO inspection_receipt_guard SELECT NOT EXISTS (SELECT 1 FROM hub_commands WHERE verb IN ('effect.inspect', 'effect.review'));
DROP TABLE inspection_receipt_guard;
DROP TRIGGER hub_commands_receipt_immutable;
