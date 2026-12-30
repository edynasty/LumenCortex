-- A consumed ticket, including a cancelled one, is the no-replay barrier.
CREATE TEMP TABLE dispatch_target_guard (safe INTEGER CHECK(safe=1));
INSERT INTO dispatch_target_guard SELECT NOT EXISTS(SELECT 1 FROM dispatch_tickets);
DROP TABLE dispatch_target_guard;
DROP TRIGGER dispatch_session_deleted;
DROP TABLE dispatch_results;
DROP TABLE dispatch_effects;
DROP TABLE dispatch_tickets;
