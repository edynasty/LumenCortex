-- Older binaries cannot honor a worktree witness or compare a replayed confirmation.
CREATE TEMP TABLE worktree_confirmation_guard (safe INTEGER CHECK(safe=1));
INSERT INTO worktree_confirmation_guard SELECT NOT EXISTS(SELECT 1 FROM child_recovery_commands WHERE confirm_worktree_digest IS NOT NULL)
 AND NOT EXISTS(SELECT 1 FROM sessions WHERE json_type(metadata_json,'$.subagent.worktreeWitness') IS NOT NULL);
DROP TABLE worktree_confirmation_guard;
ALTER TABLE child_recovery_commands DROP COLUMN confirm_worktree_digest;
