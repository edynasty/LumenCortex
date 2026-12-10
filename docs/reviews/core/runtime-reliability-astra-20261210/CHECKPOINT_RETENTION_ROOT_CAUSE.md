# WP-R1: the post-release write

The frozen cleanup removed the child's supervisor entry, after releasing its engine token and file lock, then read the child row and appended subagent.stopped to its parent's shared checkpoint window. A peer observing inactive could already have finished 202 ordinary appends. The late stop then pruned one of their 200 survivors. Alternatively, a legitimate successor could already be running and the old stop event acquired the **successor's** status.

The prior independent observational witness was run read-only via a Go overlay on d7711826: it passed because it **expects 199**. This is supporting evidence of the old defect, not evidence of a correct baseline. No other review probes were used. The new permanent test source, overlaid unchanged on d7711826, gave four behavioral RED outcomes:
- ownership was released before the parent checkpoint attempt;
- after releasing the delayed notification and joining, only 199 ordinary rows remained;
- the old interrupted child's event reported status running from its successor;
- an injected and rolled-back SQLite terminal checkpoint append failure had no diagnostic.

On 058e1e2b the same tests passed in Normal and Race: the two barriers bound the actual lock release/write, 200 rows remain and only newest ordinary rows survive; the peer cannot delete the child while stopping, and can acquire the lock at release. A real native child resume is admitted while the old notification is delayed; it retains its own ownership. The old stop retains its interrupted state. A REAL SQLite trigger-rejected INSERT leaves zero false rows, preserves event ordering, and emits a warning.

Engine-close joins, run-lock exit paths, workflow-gate approval and the original private-lifecycle/retention test were also executed. The original retention test was not edited and passed ten consecutive Race invocations using one -count=10 run, not retries. See raw/r1_final_baseline_red.jsonl, raw/immutable_lifecycle_{normal,race}.jsonl and raw/unmodified_retention_race_ten.jsonl.
