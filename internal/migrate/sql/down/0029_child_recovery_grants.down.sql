-- Both an unused authorization and the audit trail of a spent one are durable.
CREATE TEMP TABLE recovery_grant_guard (safe INTEGER CHECK(safe=1));
INSERT INTO recovery_grant_guard SELECT NOT EXISTS(SELECT 1 FROM child_recovery_grants);
DROP TABLE recovery_grant_guard;
DROP TRIGGER bind_child_recovery_grant;
DROP TABLE child_recovery_grants;
