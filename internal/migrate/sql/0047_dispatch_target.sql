-- The reservation precedes session and checkout creation. No FK to sessions:
-- a privacy purge may remove the transcript, never the no-replay identity.
-- A cancelled ticket with no session is a cancel-before-delivery tombstone.
CREATE TABLE dispatch_tickets (
 home TEXT NOT NULL,
 dispatch_id TEXT NOT NULL,
 order_id TEXT NOT NULL,
 digest TEXT NOT NULL,
 objective_digest TEXT NOT NULL,
 final_digest TEXT NOT NULL,
 grant_id TEXT NOT NULL,
 grant_revision INTEGER NOT NULL,
 episode_id TEXT NOT NULL,
 workspace_id TEXT NOT NULL,
 incarnation TEXT NOT NULL,
 harness TEXT NOT NULL CHECK(harness IN ('lcx','omp')),
 owner TEXT NOT NULL,
 fence INTEGER NOT NULL CHECK(fence>0),
 until_ms INTEGER NOT NULL,
 deadline_ms INTEGER NOT NULL,
 request_limit INTEGER NOT NULL CHECK(request_limit>=0),
 tool_limit INTEGER NOT NULL CHECK(tool_limit>=0),
 requests INTEGER NOT NULL DEFAULT 0 CHECK(requests BETWEEN 0 AND request_limit),
 tools INTEGER NOT NULL DEFAULT 0 CHECK(tools BETWEEN 0 AND tool_limit),
 session_id TEXT UNIQUE,
 checkout_id TEXT UNIQUE,
 run_id TEXT,
 run_epoch INTEGER,
 state TEXT NOT NULL CHECK(state IN ('preparing','running','cancelled','settled')),
 PRIMARY KEY(home,dispatch_id),
 CHECK((session_id IS NULL)=(checkout_id IS NULL)),
 CHECK(session_id IS NOT NULL OR state IN ('cancelled','settled')),
 CHECK((run_id IS NULL)=(run_epoch IS NULL)),
 CHECK(run_id IS NULL OR (run_epoch=1 AND session_id IS NOT NULL)),
 CHECK(state<>'running' OR run_id IS NOT NULL),
 CHECK(state<>'preparing' OR run_id IS NULL)
) STRICT;

CREATE TRIGGER dispatch_session_deleted AFTER DELETE ON sessions BEGIN
 UPDATE dispatch_tickets SET state='cancelled' WHERE session_id=OLD.id AND state IN ('preparing','running');
END;

-- Append only: even a write lost between issuing and issued forbids replay.
CREATE TABLE dispatch_effects (
 home TEXT NOT NULL,
 dispatch_id TEXT NOT NULL,
 effect TEXT NOT NULL,
 stage TEXT NOT NULL CHECK(stage IN ('planned','prepared','issuing','issued','observed','confirmed')),
 at_ms INTEGER NOT NULL,
 PRIMARY KEY(home,dispatch_id,effect,stage),
 FOREIGN KEY(home,dispatch_id) REFERENCES dispatch_tickets
) STRICT;

-- One immutable result per ticket doubles as the outbox. ACK only stamps a
-- receipt, it never erases the result needed for an ambiguous Home commit.
CREATE TABLE dispatch_results (
 home TEXT NOT NULL,
 dispatch_id TEXT NOT NULL,
 result_id TEXT NOT NULL,
 digest TEXT NOT NULL,
 evidence TEXT NOT NULL CHECK(json_valid(evidence) AND json_type(evidence)='object' AND length(CAST(evidence AS BLOB))<=16384),
 created_ms INTEGER NOT NULL,
 ack_ms INTEGER,
 PRIMARY KEY(home,dispatch_id),
 UNIQUE(home,result_id),
 FOREIGN KEY(home,dispatch_id) REFERENCES dispatch_tickets
) STRICT;
