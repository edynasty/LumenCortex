# Exact scope capacity and bounded live resources

Candidate `3ff6cc881249d32097a5b91af4a3216881539df5`; tree `281975a82689d56e4f30358c18847358b51bb946`; parent `f1650ad7b8b4f39c421d7a01144d41c615fb4894`.

A maximal semantically valid tag22 document with all 64 active and all 64 target rows is serialized and strictly decoded with its checksum. Size: **23,012 B**, not the arithmetic estimate alone; cap 24,576 B, remaining 1,564 B. Each row has its own lifetime and projection sequence. Overflow is refused. The previous v21 width remains 20,580 B and cannot confer v22 continuity.

GTA tag2 stays bounded at 256 tracked workspaces (32,768 B cap). Root21 fixed bank: 256 records, up to two claim lanes, 256 nonblocking lease indices. See `semantic_*_bytes` in the raw selected logs for the actual fixture; identity-only occupied Root is not all possible full claim images. The CS4 fixture covers an actual full lease bank plus an existing claim, and the 64-stage fixture reports concrete FD/RSS measurements. This does not certify OS-wide maxima or power-loss behavior. Historical shape-only worst cases remain in the sealed predecessor, never promoted to accepted production requests.
