-- A previous binary cannot account for transferred allowances or know which
-- orders were consumed. Never drop the replay barrier on an occupied Home.
CREATE TEMP TABLE dispatch_home_guard (safe INTEGER CHECK(safe=1));
INSERT INTO dispatch_home_guard SELECT NOT EXISTS(SELECT 1 FROM bot_work_orders)
 AND NOT EXISTS(SELECT 1 FROM bot_dispatch_commands);
DROP TABLE dispatch_home_guard;
DROP TRIGGER dispatch_private_delete;
DROP TRIGGER dispatch_binding_stop;
DROP TRIGGER dispatch_authority_stop;
DROP TRIGGER dispatch_goal_stop;
DROP TRIGGER dispatch_grant_stop;
DROP TRIGGER dispatch_transition;
DROP TRIGGER dispatch_created;
DROP VIEW routine_campaign_usage;
DROP TABLE bot_dispatch_reservations;
DROP TABLE bot_dispatch_outbox;
DROP TABLE bot_dispatch_instructions;
DROP TABLE bot_dispatch_events;
DROP TABLE bot_dispatch_commands;
DROP TABLE bot_dispatch_waits;
DROP TABLE bot_dispatches;
DROP TABLE bot_execution_grants;
DROP TABLE bot_work_orders;
