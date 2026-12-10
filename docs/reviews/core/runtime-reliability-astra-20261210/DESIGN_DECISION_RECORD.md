# Decision: complete the stop checkpoint under the original run's ownership

| Alternative | Decision |
|---|---|
| Move the map deletion without preserving the file-lock release edge | Rejected: exposes spurious RUN_HELD or makes an old run remove a replacement. |
| Make callers wait on run.done, or change only the retention test | Insufficient: normal inactive/peer operations would still race the old generation's database write and row read. |
| Expand the checkpoint window, add per-reason budgets, or exempt stop records | Rejected: changes established retention semantics and does not prevent successor misattribution. |
| Add durable intents/retry workers or terminal schema changes | Out of scope; unnecessary for this live concurrency defect. |
| Perform the existing write (including its failure) while owned; then publish its captured payload after existing release/notification edges | Selected. One existing store write changes order, with no new IO loop, admission API or queue. |

Tradeoff: a slow SQLite append may delay release of the *child's* run lock for the existing store busy timeout. Stale post-release writes and ambiguous attribution were worse. No supervisor mutex is held during the I/O. O07 promises an available old lock once inactive is visible, not premature inactivity during unfinished owned storage work. The historical O07 code change is 2937ab03d983f97af08c05796f7c220b5cf5b4a2. The prior independent closure records no added lock cycle; current original Host workflow-gate test and real successor test passed in both modes. Disk failure still releases ownership; no durability when disk writes cannot succeed.
