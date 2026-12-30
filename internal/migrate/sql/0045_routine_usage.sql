-- A reservation belongs to its claim window even across UTC rollover, pause,
-- revocation and recovery. Only BeginRun followed by settlement charges it.
-- A NULL window means episode-only; ordinary and lifetime-only Goals have no row.
CREATE TABLE routine_usage (
 attempt_id TEXT PRIMARY KEY REFERENCES goal_attempts,
 grant_id TEXT NOT NULL REFERENCES routine_grants,
 episode_id TEXT NOT NULL REFERENCES goal_episodes,
 window_ms INTEGER,
 attempts INTEGER NOT NULL DEFAULT 0 CHECK(attempts IN (0,1)),
 requests INTEGER NOT NULL DEFAULT 0 CHECK(requests>=0),
 tools INTEGER NOT NULL DEFAULT 0 CHECK(tools>=0),
 active_ms INTEGER NOT NULL DEFAULT 0 CHECK(active_ms>=0),
 unknown_requests INTEGER NOT NULL DEFAULT 0 CHECK(unknown_requests>=0),
 unknown_ms INTEGER NOT NULL DEFAULT 0 CHECK(unknown_ms>=0)
) STRICT;
CREATE INDEX idx_routine_usage_window ON routine_usage(grant_id,window_ms,episode_id) WHERE attempts=1;
CREATE INDEX idx_routine_usage_episode ON routine_usage(grant_id,episode_id) WHERE attempts=1;
