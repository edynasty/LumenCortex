# Capacity: wire bytes vs live process
| Field | Frozen maximal width fixture | Hard cap |
|---|---:|---:|
| Root manifest, allocated wire length | 518,483 bytes | 524,288 |
| Root plus full reserved cursor slack | 518,490 bytes | 524,288 |
| Scope (64 current + 64 target) | 20,580 bytes | 24,576 |
| GTA (256 rows + 256 changes) | 30,487 bytes | 32,768 |
| Cursor | 121 bytes (128 reserved) | 128 |

Frozen fixture subrecords: slot 2,023; descriptor 382; claim 587; reservation 265; stale 24 bytes. No claim that the width-only fixture's numeric code 7, prepared kind 3, every artificially maximal epoch or maximum image-length hex are valid production requests. Exact separate Go fixtures exercise valid semantic all-row Scope/GTA prepares and 256 occupied Root identities; see logged `semantic_…_bytes`. Occupied identity-only Root fixture does NOT have 512 populated claims. Fixed bank 256, up to 2 claims + one stale lane per slot, scan ≤32 physical positions and ≤256 named entries/pass. Same-slot third-stage finite refusal and the 257th slot/row are checked. No claim of a measured OS-wide fd maximum, RSS limit or power-failure bound; in-flight resources and retention need separate qualification.

Projection extension (not implemented or approved): adding one 16-hex-character quoted array element, incl comma = 19 bytes per row ×128 = 2,432 B; 20,580 + 2,432 = 23,012 B; 1,564 B originally allocated capacity remains. Fixture regeneration and semantic comparison still required.

Exact semantic Go lengths, both Normal and Race: occupied identity-only Root 36,323 B; valid 64+64 Scope 20,580 B; real full 256-row GTA membership delta 30,487 B. These are actual production encode+decode measurements for those particular fixtures.
