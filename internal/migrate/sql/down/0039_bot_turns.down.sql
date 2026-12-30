-- Even a revoked authority or a terminal operation is durable replay protection.
CREATE TEMP TABLE bot_guard (safe INTEGER CHECK(safe=1));
INSERT INTO bot_guard SELECT NOT EXISTS(SELECT 1 FROM bot_authority)
  AND NOT EXISTS(SELECT 1 FROM bot_workspace_bindings)
  AND NOT EXISTS(SELECT 1 FROM bot_turns);
DROP TABLE bot_guard;
DROP TABLE bot_turns;
DROP TABLE bot_workspace_bindings;
DROP TABLE bot_authority;
