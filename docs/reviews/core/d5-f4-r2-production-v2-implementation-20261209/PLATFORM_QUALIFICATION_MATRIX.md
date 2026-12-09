# Platform qualification
| Platform & operation | Result | Limit |
|---|---|---|
| Native Darwin/arm64 process tests | See exact logs 018/019: separate processes, stable-lock and temp leases, FD_CLOEXEC check, standard pipes child, descriptor-scoped writes, conditional rename/unlink and checked file/parent sync | Tested on this Mac. A real permission-restoration test is a process/disk observation, not a power-loss qualification. |
| Actual Darwin volume type | local Data volume inventory only; see platform log | Inventory does not establish the F_FULLFSYNC/device/power-loss contract. No forced power cut; no qualified managed deployment. |
| Linux/amd64 | Cross-build only if 024 exit=0 | No qualified native Linux ext4/XFS/underlay or crash suite. A cached container image/Docker overlay is not evidence of a qualified physical medium. |
| Windows/amd64 | Cross-build only if 023 exit=0 | Native **NOT_RUN**. Unsupported managed authority/inspection paths use `R_UNSUPPORTED_FS`; no verified Windows durability or generic-user repair grant. |
| Other FS/network/FUSE | No v2 production admission | Native qualification **NOT_RUN**. Suppression is not certification of every path/OS. |
| Actual power loss/F_FULLFSYNC qualification | NOT_RUN | File fsync, checked parent-directory fsync, and OS-process death are separately reported. Neither an API return nor successful compilation simulates hardware power loss. |

Log 027 independently reports APFS, local journaled Data volume, Apple Fabric; qualification remains unchanged.
