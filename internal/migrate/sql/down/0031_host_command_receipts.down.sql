-- Refuse dropping durable host command receipts while any reserved, admitted, or outcome_unknown receipt exists.
CREATE TEMP TABLE host_receipts_downgrade_guard (safe INTEGER CHECK(safe=1));
INSERT INTO host_receipts_downgrade_guard SELECT NOT EXISTS(
  SELECT 1 FROM host_command_receipts
  WHERE phase IN ('reserved', 'admitted') OR disposition = 'outcome_unknown'
);
DROP TABLE host_receipts_downgrade_guard;
DROP TABLE host_command_receipts;
DROP TABLE host_command_namespaces;
