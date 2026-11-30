-- The Host's exact confirmation is part of a Resume command's idempotency key material.
ALTER TABLE child_recovery_commands ADD COLUMN confirm_worktree_digest TEXT
 CHECK(confirm_worktree_digest IS NULL OR (action='resume' AND length(confirm_worktree_digest)=71
 AND substr(confirm_worktree_digest,1,7)='sha256:' AND substr(confirm_worktree_digest,8) NOT GLOB '*[^0-9a-f]*'));
