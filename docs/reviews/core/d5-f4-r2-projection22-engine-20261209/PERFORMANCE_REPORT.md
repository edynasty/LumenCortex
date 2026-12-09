# Performance and resource observations

Exact code 3ff6cc881249d32097a5b91af4a3216881539df5; tree 281975a82689d56e4f30358c18847358b51bb946. These are single-run measurements from local controlled owned fixtures, shared host load and test instrumentation, not population percentiles or production SLOs. Busy-try percentiles are over this single collection of 64 attempts. Peak RSS is the package test process lifetime high-water mark, not an estimate of retained size per catalog.

## Native Darwin Normal

- semantic_gta256_full_delta_bytes=30487
- semantic_root256_identity_slots_bytes=36323
- process peak RSS bytes=23363584; 100 root decode+encode+strict semantic rereads after settlement (root 1617 bytes): 4.3245ms
- native=darwin/arm64 controlled 1 root,64 separate concurrently held stages,small owned payload; fd baseline=7 held=263 after=7; GC heapAlloc baseline=1008088 held=1172328; cumulative allocated delta=47988000; root bytes with 64 reservations=27084; setup=1.8190845s; 64 simultaneous busy try-lock p50=162.833µs p95=1.879166ms max=2.506333ms; 8 bounded recovery passes wall=569.270666ms max=267.766ms, slots=256 entries=128 reclaimed=64
- actual_semantic_tag22_max=23012 headroom=1564 prior_width=20580
- owned admitted Engine open=79.348333ms; verified single cold lookup=2.309625ms (no network)
- new OS process recovery observed after 1 bounded startup/close pairs; no discovery
- Derived setup rate for 64 owned reservations plus staging: 35.18 per second (64 / 1.819084s). Not independent disk throughput.

## Native Darwin Race

- semantic_gta256_full_delta_bytes=30487
- semantic_root256_identity_slots_bytes=36323
- process peak RSS bytes=53821440; 100 root decode+encode+strict semantic rereads after settlement (root 1617 bytes): 60.385625ms
- native=darwin/arm64 controlled 1 root,64 separate concurrently held stages,small owned payload; fd baseline=7 held=263 after=7; GC heapAlloc baseline=993896 held=1160736; cumulative allocated delta=55694088; root bytes with 64 reservations=27084; setup=2.978376125s; 64 simultaneous busy try-lock p50=203.083µs p95=1.992125ms max=2.423959ms; 8 bounded recovery passes wall=567.614668ms max=240.0525ms, slots=256 entries=128 reclaimed=64
- actual_semantic_tag22_max=23012 headroom=1564 prior_width=20580
- owned admitted Engine open=171.861333ms; verified single cold lookup=5.03475ms (no network)
- new OS process recovery observed after 1 bounded startup/close pairs; no discovery
- Derived setup rate for 64 owned reservations plus staging: 21.49 per second (64 / 2.978376s). Not independent disk throughput.

## Linux Docker guest CGO

- owned admitted Engine open=31.399166ms; verified single cold lookup=698.833µs (no network)
- new OS process recovery observed after 1 bounded startup/close pairs; no discovery

Separate CS4 physically held 256 leases and checked 1 prior claim plus all 256 reclaimable stages. Do not extrapolate the 64-stage descriptor measurement linearly to a proven OS-wide FD bound. The single startup/cold lookup is not a platform performance comparison; no paid endpoint was contacted. No power-cut or hardware deployment qualification follows.
