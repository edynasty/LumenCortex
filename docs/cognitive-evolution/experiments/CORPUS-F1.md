# CORPUS-F1 — Frozen real corpora, and the incidents that required them

- **Status:** F1 is the input of every real-corpus run from 2026-12-02 12:27 (local) on. Earlier committed results are kept as recorded; §5 measures how far they move on F1.
- **Location:** `LumenCortex/archives/cogevo-corpus-f1-20261202/` (workspace root, outside every Git repository, not committed). Raw transcripts and databases are never copied into the repository ([13](../13-experiment-methodology.md) §3).
- **Manifest:** `MANIFEST.sha256`, SHA-256 `1344889d7d4f88304e6aad7144d0ae3d2ceeaddacb27ce24d2ddd3ee6eb5729c`, 14,470 files, written 2026-12-02T04:27:18Z. Superseded first manifest kept as `MANIFEST-v0-incomplete.sha256` (`32ddf27d…`, §3).

## 1. Why a freeze

Until 2026-12-02 every real-corpus run read `bench/evidence` and `~/.omp/agent/sessions` in place, and `meta.json` recorded arguments and timestamps but no input hash ([13](../13-experiment-methodology.md) §5 asked for one). Three things changed the input between runs of one frozen commit without any record:

1. The agent's own `sqlite3` call rewrote 7 evidence databases (§2).
2. `corpus.LoadDB` opened databases with `immutable=1`, which ignores a write-ahead log, so the transactions in those 7 databases' WAL files were not read before the rewrite and were read after it (§2.3).
3. The OMP cut-off (sessions last written before 2026-12-01) does not fix a set: a session created before the cut-off and resumed later leaves the corpus at the moment it is written (§4).

## 2. Incident: 7 evidence databases rewritten (2026-12-02 10:55 local)

### 2.1 What happened

At 2026-12-02T02:55:07Z this research session (OMP session `2026-12-01T08-19-39-274Z_01a230b0…`, entry 5267) ran, to count tool-call ids shared across TB2 trials:

```sh
cd bench/evidence && while read -r line; do p=…; sqlite3 "$p" "select json_extract(json,'$.tool_call_id') from session_messages where role='tool'" …; done < /tmp/lc-dbs-real.txt
```

The `sqlite3` shell opens a file read-write unless given `-readonly`. Seven of the 260 listed databases still had an un-checkpointed WAL (the exporter recorded 4.1 MB WAL files for them in November). When the shell's connection closed, SQLite checkpointed each WAL into the main file and deleted `-wal` and `-shm`. Their modification times are 10:55:12–10:55:13 local:

| Benchmark | Trial | Messages now |
|---|---|---|
| bench003 `remaining202` | `stalled-state` (`session-window-debug__7kxnxo7`) | 10 |
| bench005 `combo-20261103-remaining` | `multi-source-data-merger__TtimCto` | 71 |
| bench005 `combo-20261103-remaining` | `raman-fitting__UzpEYQS` | 2 |
| bench005 `combo-20261103-remaining` | `sanitize-git-repo__JfxmBfi` | 2 |
| bench005 `combo-20261103-remaining` | `pytorch-model-cli__55mwpyg` | 2 |
| bench008 `tb2-w13-newcore-20261104-formal` | `tune-mjcf__YeBuMse` | 48 |
| bench008 `tb2-w13-newcore-20261104-formal` | `multi-source-data-merger__EHdGMGz` | 163 |

`find bench/evidence -newermt '2026-12-02 00:00' -type f` lists these 7 database files and, apart from them, only reports written on 2026-12-02 by other work lines (`host-contract-*`, `core-host-*`); no other database, WAL or manifest was modified. For the other 253 databases the shell created and removed an empty WAL without touching the main file.

### 2.2 What was preserved and what was lost

- **Logical content: preserved, verified.** For the 6 bench005/bench008 trials, each trial's `derived/chat.json` holds the exporter's snapshot taken in November by copying the database with its WAL and replaying it (`snapshot_method: temp_copy_wal_replay`), with a SHA-256 per message and per agent step. On the rewritten files (read through their F1 clones with `immutable=1`), every message (seq, role, SHA-256, bytes) and every step SHA-256 matches, as do the checkpoint and task-state counts and the session's status and `updated_at`. For `stalled-state`, `STALLED_TOOL.json` records the latest persisted assistant message as seq 9 and its shell command; the file's latest message is assistant seq 9 and carries that command. `PRAGMA integrity_check` is `ok` on all 7.
- **Byte-level files: lost.** The original main files, WAL and shared-memory files cannot be restored: the Time Machine destination fails to mount (`backupd` error 17), there is no APFS local snapshot, and no blob store under `bench/evidence` holds a file with any of the recorded hashes. The `sha256_before` values in each `derived/summary.json` (`db`, `wal`, `shm`) no longer match the files.
- **Not affected:** trial rewards and verifier results (`result.json`, not read from these databases), every derived export already written, every other evidence file.
- **Owner check:** whether to append an incident note to the three evidence directories is recorded in the workspace `TODO.md` (`EVIDENCE-WAL-CHECKPOINT-20261202`); nothing was written into `bench/evidence`.

### 2.3 Bearing on the experiments

Every real-corpus run before 10:55 read these 7 databases' main files only: the WAL transactions were invisible to `immutable=1`. tb2 runs before 10:55 counted 251 trials, 254 sessions, 10,950 history units and 9 "duplicate databases left out"; runs after it count 255, 258, 11,025 and 5. The harness's duplicate count covers every database that adds no new session, so 4 of the 7 had no session row in their main file (the whole session was in the WAL), and messages that were in the WAL account for the other history units; which databases lacked what cannot be shown now that the old bytes are gone. §5 Part 2 runs each experiment's frozen binary on F1 and diffs its committed tb2 tables.

### 2.4 Prevention

- `corpus.LoadDB` refuses a database whose `-wal` is non-empty (commit `31e47a0`; `TestLoadDBRefusesAPendingWAL` returned 1 of 2 committed sessions with no error on the old loader, and refuses on the new one).
- Rule in [13](../13-experiment-methodology.md) §3: real corpora are read only from a freeze; an evidence database is never opened with a tool that can write; a WAL is checkpointed in a clone, never in place.

## 3. The freeze

Made 2026-12-02T04:07:18Z (`FROZEN_AT`), completed 04:27:18Z (`MANIFEST_AT`):

- `tb2/`: APFS clones (`cp -c -p`, modification times kept) of the 260 databases of `lists/lc-dbs-real.txt` at their relative paths, with no `-wal`/`-shm` (none existed after §2), and of the 630 `result.json` files found in the directories between those databases and `bench/evidence` (the files `corpus.trialResult` reads). `lists/result-json.txt` names them.
- `omp/`: a clone of `~/.omp/agent/sessions/-IdeaProjects-me-LumenCortex` (109 top-level transcripts, their subagent directories), modification times kept, so the loader's cut-off selects the same files as it did at 04:07Z: 97 top-level transcripts last written before 2026-12-01T00:00Z.
- `lists/`: the database lists.
- Everything read-only (`chmod a-w`); `MANIFEST.sha256` covers every file under `tb2/`, `omp/` and `lists/`, and the F1 run script runs `shasum -a 256 -c` before anything else.

**The first manifest was incomplete.** It covered the databases and transcripts but not the `result.json` files. The first F1 run's tb2 dev table showed 138 trials in the split where the source gave 108: without `result.json` every trial was keyed by its database hash (EXP-003 R1's failure, reproduced). The run was stopped before any other output was read, the 630 files were cloned in and the manifest rewritten. A manifest cannot show a missing file, so completeness is checked by running one harness on the source and on the freeze: `attention-exp -corpora tb2 -split dev -labels 0` at `800a0ec` gave identical tables on `bench/evidence` and on `tb2/`, except for the trigger latency line (timing).

## 4. OMP drift under a last-written cut-off

Nine top-level transcripts created before 2026-12-01 were written again after it and left the corpus at their first such write. Their last writes before the freeze (F1 modification times, UTC) are 3 at 12-01 01:42, 1 at 12-01 12:09, 2 at 12-02 00:20, 1 at 01:30, 1 at 03:25 and 1 at 03:50; a file can have been written earlier too, so these times bound its exit from above, not exactly. Four of them are still being written (live times up to 04:50Z). Each earlier run read the set that was current at its `meta.json` time: for example, EXP-008's superseded omp test (02:45Z) read 97 trials and 554 sessions, its T1 re-runs (03:40Z onwards) 96 and 553. F1 fixes the set: 97 top-level transcripts last written before the cut-off, of which one (`2026-11-03T05-55-22…_01a19ff9…`) holds no user or assistant message and yields no session, so every F1 omp run reads 96 trials and 553 sessions.

## 5. Re-runs on F1
