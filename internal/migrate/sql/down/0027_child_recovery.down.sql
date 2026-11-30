CREATE TEMP TABLE child_recovery_guard (safe INTEGER CHECK(safe=1));
INSERT INTO child_recovery_guard SELECT NOT EXISTS(SELECT 1 FROM child_recovery_commands)
 AND NOT EXISTS(SELECT 1 FROM child_run_spend) AND NOT EXISTS(SELECT 1 FROM retry_members WHERE session_id<>root_id)
 AND NOT EXISTS(SELECT 1 FROM retry_allowances a JOIN sessions s ON s.id=a.root_id WHERE a.ceiling<>json_extract(s.retry_contract_json,'$.limit') OR a.used<>json_extract(s.retry_contract_json,'$.used'));
DROP TABLE child_recovery_guard;
DROP TABLE child_run_spend;
DROP TABLE child_recovery_commands;
DROP TRIGGER child_retry_member;
DROP TABLE retry_members;
DROP TABLE retry_allowances;
