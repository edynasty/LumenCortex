-- Inspection receipts are immutable host-command records: a receipt, once written, is never updated.
CREATE TRIGGER hub_commands_receipt_immutable BEFORE UPDATE ON hub_commands
WHEN OLD.verb IN ('effect.inspect', 'effect.review')
BEGIN SELECT RAISE(ABORT, 'immutable inspection receipt'); END;
