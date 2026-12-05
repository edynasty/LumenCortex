# Schedule occurrence admission and settlement — SOL-CR18-F01

Baseline `0f88d6a017ff468d21a4da5ec9948b5b3fb3ec2b`. No Scheduler ownership, public API shape or database-schema change. `scheduled_tasks` remains the authority; it stores the latest occurrence, not an execution ledger.

| State / proof | Durable transition | Automatic retry rule |
|---|---|---|
| Not claimed: context already cancelled, stale snapshot, or claim has no confirmed success | Do not dispatch; successful claims atomically advance the slot, increment the count and set a conservative `outcome_unknown` marker | Only what the database still presents as due |
| Claimed; known that no action entered admission | Restore the original slot when the scheduler itself observes cancellation before dispatch. An action's explicit, proven refusal records `failed`; no-runner and one-shot busy retain their existing defer policy | Only the known no-admission defer cases give a slot back, through an exact claim CAS |
| Admitted, stable Job or Run ID returned | Write `fired` plus that ID, even if the start context has since ended | Never restore this occurrence |
| Admission uncertain: missing acknowledgment, unclassified action error, process interruption, failed result write | Keep the durable `outcome_unknown` marker unless a matching settlement succeeds; do not mistake the retained prior reference for this occurrence's identity | Never restore this occurrence; a later, distinct scheduled slot remains eligible under normal policy |
| Settled: `fired`, `failed`, `skipped_overlap` or existing missed-policy result | Publish the existing event after its guarded write succeeds; a stale result must not replace newer state | Retriable defer above is the only automatic requeue of a claimed slot |

Compare-and-set includes the row's revision (`updated_at`, strictly advanced even when timestamps repeat), the slot, and for settlement the claim's `outcome_unknown` state. A concurrent edit, replacement claim, or prior settlement invalidates the old snapshot; restore cannot overwrite the replacement. An observation about a previous `last_ref` cannot clear an uncertain current occurrence. Bounded settlement uses a detached context only for storage, never for executing an action. Close still cancels the action context and joins in-flight work before closing Job/SQLite resources.

A nil action error must return the stable Job/Run ID. Unclassified errors, including cancellation and deadline errors, do not prove non-admission. Do not infer that the action was not executed from its response, or claim exactly-once execution. `outcome_unknown` remains truthful across reopen; this change does not turn the schedule row into a crash-time Run/Job reconciliation ledger.

The claim and each ordinary schedule edit advance the revision. An edit can leave an in-flight occurrence unknown: the stale action is not allowed to overwrite the newer snapshot. `outcome_unknown` is not a success claim or a reason to automatically undo a Job/Run. Existing rows written by older Core are not retroactively classified. Do not assume mixed old/new scheduler binaries enforce the same settlement guard in one state directory.
