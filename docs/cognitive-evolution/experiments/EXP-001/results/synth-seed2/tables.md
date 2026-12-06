## Corpus
- world 0: 120 sessions, 2656 messages, raw 219123 B, summary fields 9257 B; notes 0, brief 0, final 120, resolution 0; units map[raw+summary-exch-code:2776 raw-exch-code:2656 raw-exch-code-k0.9b0.4:2656 raw-exch-code-sum3:2656 raw-msg-code:3864 raw-msg-lc:3864 raw-session-code:120 summary-bm25:120]; build ms map[raw+summary-exch-code:16.515 raw-exch-code:15.988 raw-exch-code-k0.9b0.4:16.361 raw-exch-code-sum3:16.412 raw-msg-code:16.387 raw-msg-lc:12.201 raw-session-code:14.765 summary-bm25:0.593]
- world 1: 120 sessions, 2594 messages, raw 213197 B, summary fields 9326 B; notes 0, brief 0, final 120, resolution 0; units map[raw+summary-exch-code:2714 raw-exch-code:2594 raw-exch-code-k0.9b0.4:2594 raw-exch-code-sum3:2594 raw-msg-code:3771 raw-msg-lc:3771 raw-session-code:120 summary-bm25:120]; build ms map[raw+summary-exch-code:15.953 raw-exch-code:15.884 raw-exch-code-k0.9b0.4:16.099 raw-exch-code-sum3:14.877 raw-msg-code:15.867 raw-msg-lc:11.688 raw-session-code:15.001 summary-bm25:0.609]
- world 2: 120 sessions, 2628 messages, raw 214079 B, summary fields 9387 B; notes 0, brief 0, final 120, resolution 0; units map[raw+summary-exch-code:2748 raw-exch-code:2628 raw-exch-code-k0.9b0.4:2628 raw-exch-code-sum3:2628 raw-msg-code:3822 raw-msg-lc:3822 raw-session-code:120 summary-bm25:120]; build ms map[raw+summary-exch-code:16.458 raw-exch-code:15.503 raw-exch-code-k0.9b0.4:15.623 raw-exch-code-sum3:16.027 raw-msg-code:16.275 raw-msg-lc:12.147 raw-session-code:15.141 summary-bm25:0.601]
- world 3: 120 sessions, 2688 messages, raw 222972 B, summary fields 9505 B; notes 0, brief 0, final 120, resolution 0; units map[raw+summary-exch-code:2808 raw-exch-code:2688 raw-exch-code-k0.9b0.4:2688 raw-exch-code-sum3:2688 raw-msg-code:3912 raw-msg-lc:3912 raw-session-code:120 summary-bm25:120]; build ms map[raw+summary-exch-code:16.334 raw-exch-code:16.757 raw-exch-code-k0.9b0.4:21.768 raw-exch-code-sum3:16.496 raw-msg-code:30.456 raw-msg-lc:12.68 raw-session-code:14.98 summary-bm25:0.604]
- world 4: 120 sessions, 2752 messages, raw 226897 B, summary fields 9444 B; notes 0, brief 0, final 120, resolution 0; units map[raw+summary-exch-code:2872 raw-exch-code:2752 raw-exch-code-k0.9b0.4:2752 raw-exch-code-sum3:2752 raw-msg-code:4008 raw-msg-lc:4008 raw-session-code:120 summary-bm25:120]; build ms map[raw+summary-exch-code:16.669 raw-exch-code:16.919 raw-exch-code-k0.9b0.4:17.133 raw-exch-code-sum3:16.271 raw-msg-code:16.737 raw-msg-lc:15.592 raw-session-code:15.539 summary-bm25:0.628]

## Retrieval by query type
| Type | Method | N | R@1 | R@3 | R@8 | MRR | Ev snippet | Ev located | Latest@1 | FalseHit | Bytes | µs mean | µs p95 |
|---|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| ABSTAIN | lc-recall | 60 | – | – | – | – | – | – | – | 0.200 | 685 | 530 | 711 |
| ABSTAIN | summary-bm25 | 60 | – | – | – | – | – | – | – | 0.200 | 748 | 10 | 49 |
| ABSTAIN | raw-msg-lc | 60 | – | – | – | – | – | – | – | 0.650 | 1325 | 28 | 100 |
| ABSTAIN | raw-msg-code | 60 | – | – | – | – | – | – | – | 0.650 | 1312 | 27 | 96 |
| ABSTAIN | raw-exch-code | 60 | – | – | – | – | – | – | – | 0.650 | 1469 | 27 | 93 |
| ABSTAIN | raw-exch-code-newest | 60 | – | – | – | – | – | – | – | 0.650 | 1485 | 37 | 113 |
| ABSTAIN | raw-session-code | 60 | – | – | – | – | – | – | – | 0.650 | 1883 | 35 | 106 |
| ABSTAIN | raw-exch-code-sum3 | 60 | – | – | – | – | – | – | – | 0.650 | 1651 | 32 | 107 |
| ABSTAIN | raw-exch-code-k0.9b0.4 | 60 | – | – | – | – | – | – | – | 0.650 | 1497 | 28 | 95 |
| ABSTAIN | raw+summary-exch-code | 60 | – | – | – | – | – | – | – | 0.650 | 1445 | 32 | 116 |
| ABSTAIN | hybrid-lc+raw | 60 | – | – | – | – | – | – | – | 0.650 | 1441 | 547 | 656 |
| CJK | lc-recall | 30 | 0.000 | 0.000 | 0.000 | 0.000 | – | – | – | – | 393 | 528 | 721 |
| CJK | summary-bm25 | 30 | 0.000 | 0.000 | 0.000 | 0.000 | – | – | – | – | 393 | 1 | 1 |
| CJK | raw-msg-lc | 30 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | – | – | 709 | 4 | 7 |
| CJK | raw-msg-code | 30 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | – | – | 709 | 4 | 9 |
| CJK | raw-exch-code | 30 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | – | – | 709 | 4 | 8 |
| CJK | raw-exch-code-newest | 30 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | – | – | 709 | 6 | 10 |
| CJK | raw-session-code | 30 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | – | – | 1053 | 14 | 25 |
| CJK | raw-exch-code-sum3 | 30 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | – | – | 709 | 5 | 11 |
| CJK | raw-exch-code-k0.9b0.4 | 30 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | – | – | 709 | 4 | 8 |
| CJK | raw+summary-exch-code | 30 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | – | – | 709 | 4 | 7 |
| CJK | hybrid-lc+raw | 30 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | – | – | 709 | 536 | 708 |
| CODE | lc-recall | 150 | 0.000 | 0.000 | 0.000 | 0.000 | – | – | – | – | 490 | 510 | 633 |
| CODE | summary-bm25 | 150 | 0.000 | 0.000 | 0.000 | 0.000 | – | – | – | – | 513 | 2 | 9 |
| CODE | raw-msg-lc | 150 | 0.633 | 0.727 | 0.793 | 0.684 | – | – | – | – | 2630 | 137 | 361 |
| CODE | raw-msg-code | 150 | 0.820 | 0.887 | 0.947 | 0.861 | – | – | – | – | 2650 | 142 | 388 |
| CODE | raw-exch-code | 150 | 0.873 | 0.927 | 0.987 | 0.908 | – | – | – | – | 3335 | 122 | 327 |
| CODE | raw-exch-code-newest | 150 | 0.800 | 0.820 | 0.913 | 0.825 | – | – | – | – | 3389 | 129 | 321 |
| CODE | raw-session-code | 150 | 0.753 | 0.853 | 0.900 | 0.808 | – | – | – | – | 2831 | 85 | 169 |
| CODE | raw-exch-code-sum3 | 150 | 0.693 | 0.753 | 0.867 | 0.742 | – | – | – | – | 3384 | 137 | 363 |
| CODE | raw-exch-code-k0.9b0.4 | 150 | 0.887 | 0.940 | 0.987 | 0.920 | – | – | – | – | 3426 | 123 | 315 |
| CODE | raw+summary-exch-code | 150 | 0.867 | 0.927 | 0.987 | 0.905 | – | – | – | – | 3331 | 141 | 353 |
| CODE | hybrid-lc+raw | 150 | 0.813 | 0.900 | 0.973 | 0.864 | – | – | – | – | 3246 | 792 | 1166 |
| ERR | lc-recall | 60 | 0.000 | 0.017 | 0.017 | 0.008 | 0.000 | 0.000 | – | – | 658 | 526 | 726 |
| ERR | summary-bm25 | 60 | 0.000 | 0.017 | 0.050 | 0.011 | 0.000 | 0.000 | – | – | 717 | 6 | 20 |
| ERR | raw-msg-lc | 60 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | 2577 | 77 | 268 |
| ERR | raw-msg-code | 60 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | 2566 | 81 | 253 |
| ERR | raw-exch-code | 60 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | 3087 | 75 | 234 |
| ERR | raw-exch-code-newest | 60 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | 3087 | 94 | 318 |
| ERR | raw-session-code | 60 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | 3048 | 77 | 157 |
| ERR | raw-exch-code-sum3 | 60 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | 3283 | 87 | 263 |
| ERR | raw-exch-code-k0.9b0.4 | 60 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | 3149 | 72 | 232 |
| ERR | raw+summary-exch-code | 60 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | 3107 | 79 | 244 |
| ERR | hybrid-lc+raw | 60 | 0.817 | 0.833 | 1.000 | 0.855 | 1.000 | 1.000 | – | – | 3037 | 614 | 922 |
| PARA | lc-recall | 60 | 0.000 | 0.000 | 0.000 | 0.000 | – | – | – | – | 857 | 528 | 646 |
| PARA | summary-bm25 | 60 | 0.000 | 0.000 | 0.017 | 0.003 | – | – | – | – | 950 | 8 | 22 |
| PARA | raw-msg-lc | 60 | 0.150 | 0.167 | 0.167 | 0.156 | – | – | – | – | 1901 | 53 | 152 |
| PARA | raw-msg-code | 60 | 0.150 | 0.167 | 0.167 | 0.156 | – | – | – | – | 1891 | 67 | 306 |
| PARA | raw-exch-code | 60 | 0.150 | 0.167 | 0.167 | 0.156 | – | – | – | – | 2230 | 55 | 174 |
| PARA | raw-exch-code-newest | 60 | 0.083 | 0.083 | 0.150 | 0.095 | – | – | – | – | 2252 | 115 | 557 |
| PARA | raw-session-code | 60 | 0.100 | 0.133 | 0.133 | 0.111 | – | – | – | – | 2507 | 54 | 121 |
| PARA | raw-exch-code-sum3 | 60 | 0.017 | 0.017 | 0.033 | 0.020 | – | – | – | – | 2471 | 63 | 164 |
| PARA | raw-exch-code-k0.9b0.4 | 60 | 0.150 | 0.167 | 0.167 | 0.156 | – | – | – | – | 2294 | 50 | 147 |
| PARA | raw+summary-exch-code | 60 | 0.150 | 0.167 | 0.167 | 0.156 | – | – | – | – | 2256 | 57 | 151 |
| PARA | hybrid-lc+raw | 60 | 0.150 | 0.150 | 0.167 | 0.153 | – | – | – | – | 2098 | 596 | 945 |
| UPDATE | lc-recall | 50 | 0.000 | 0.000 | 0.000 | 0.000 | – | – | 0.000 | – | 664 | 524 | 660 |
| UPDATE | summary-bm25 | 50 | 0.000 | 0.000 | 0.000 | 0.000 | – | – | 0.000 | – | 729 | 5 | 16 |
| UPDATE | raw-msg-lc | 50 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | 0.480 | – | 2758 | 94 | 169 |
| UPDATE | raw-msg-code | 50 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | 0.520 | – | 2704 | 98 | 167 |
| UPDATE | raw-exch-code | 50 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | 0.480 | – | 2879 | 101 | 184 |
| UPDATE | raw-exch-code-newest | 50 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | 1.000 | – | 2879 | 116 | 197 |
| UPDATE | raw-session-code | 50 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | 0.500 | – | 3918 | 104 | 133 |
| UPDATE | raw-exch-code-sum3 | 50 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | 0.440 | – | 2822 | 135 | 333 |
| UPDATE | raw-exch-code-k0.9b0.4 | 50 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | 0.480 | – | 3123 | 103 | 176 |
| UPDATE | raw+summary-exch-code | 50 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | 0.480 | – | 2948 | 195 | 387 |
| UPDATE | hybrid-lc+raw | 50 | 0.800 | 0.800 | 1.000 | 0.843 | – | – | 0.380 | – | 2861 | 618 | 708 |
| XLING | lc-recall | 30 | 0.000 | 0.000 | 0.000 | 0.000 | – | – | – | – | 393 | 511 | 575 |
| XLING | summary-bm25 | 30 | 0.000 | 0.000 | 0.000 | 0.000 | – | – | – | – | 393 | 1 | 1 |
| XLING | raw-msg-lc | 30 | 0.167 | 0.167 | 0.167 | 0.167 | – | – | – | – | 582 | 3 | 7 |
| XLING | raw-msg-code | 30 | 0.167 | 0.167 | 0.167 | 0.167 | – | – | – | – | 582 | 5 | 6 |
| XLING | raw-exch-code | 30 | 0.167 | 0.167 | 0.167 | 0.167 | – | – | – | – | 591 | 2 | 6 |
| XLING | raw-exch-code-newest | 30 | 0.167 | 0.167 | 0.167 | 0.167 | – | – | – | – | 591 | 4 | 8 |
| XLING | raw-session-code | 30 | 0.167 | 0.167 | 0.167 | 0.167 | – | – | – | – | 758 | 6 | 22 |
| XLING | raw-exch-code-sum3 | 30 | 0.167 | 0.167 | 0.167 | 0.167 | – | – | – | – | 591 | 2 | 5 |
| XLING | raw-exch-code-k0.9b0.4 | 30 | 0.167 | 0.167 | 0.167 | 0.167 | – | – | – | – | 591 | 2 | 5 |
| XLING | raw+summary-exch-code | 30 | 0.167 | 0.167 | 0.167 | 0.167 | – | – | – | – | 591 | 2 | 7 |
| XLING | hybrid-lc+raw | 30 | 0.167 | 0.167 | 0.167 | 0.167 | – | – | – | – | 591 | 528 | 696 |

## Raw-evidence queries split by summary coverage
| Type | Method | N | R@1 | R@3 | R@8 | MRR | Ev snippet | Ev located | Latest@1 | FalseHit | Bytes | µs mean | µs p95 |
|---|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| ERR/covered=false | lc-recall | 60 | 0.000 | 0.017 | 0.017 | 0.008 | 0.000 | 0.000 | – | – | 658 | 526 | 726 |
| ERR/covered=false | summary-bm25 | 60 | 0.000 | 0.017 | 0.050 | 0.011 | 0.000 | 0.000 | – | – | 717 | 6 | 20 |
| ERR/covered=false | raw-msg-lc | 60 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | 2577 | 77 | 268 |
| ERR/covered=false | raw-msg-code | 60 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | 2566 | 81 | 253 |
| ERR/covered=false | raw-exch-code | 60 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | 3087 | 75 | 234 |
| ERR/covered=false | raw-exch-code-newest | 60 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | 3087 | 94 | 318 |
| ERR/covered=false | raw-session-code | 60 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | 3048 | 77 | 157 |
| ERR/covered=false | raw-exch-code-sum3 | 60 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | 3283 | 87 | 263 |
| ERR/covered=false | raw-exch-code-k0.9b0.4 | 60 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | 3149 | 72 | 232 |
| ERR/covered=false | raw+summary-exch-code | 60 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | 3107 | 79 | 244 |
| ERR/covered=false | hybrid-lc+raw | 60 | 0.817 | 0.833 | 1.000 | 0.855 | 1.000 | 1.000 | – | – | 3037 | 614 | 922 |

## Paired bootstrap against lc-recall (2000 resamples)
| Type | Metric | Method | N | Δ vs baseline | 95% CI |
|---|---|---|---:|---:|---|
| ABSTAIN | falseHit | summary-bm25 | 60 | +0.000 | [+0.000, +0.000] |
| ABSTAIN | falseHit | raw-msg-lc | 60 | +0.450 | [+0.333, +0.567] |
| ABSTAIN | falseHit | raw-msg-code | 60 | +0.450 | [+0.333, +0.567] |
| ABSTAIN | falseHit | raw-exch-code | 60 | +0.450 | [+0.333, +0.567] |
| ABSTAIN | falseHit | raw-exch-code-newest | 60 | +0.450 | [+0.333, +0.567] |
| ABSTAIN | falseHit | raw-session-code | 60 | +0.450 | [+0.333, +0.567] |
| ABSTAIN | falseHit | raw-exch-code-sum3 | 60 | +0.450 | [+0.333, +0.567] |
| ABSTAIN | falseHit | raw-exch-code-k0.9b0.4 | 60 | +0.450 | [+0.333, +0.567] |
| ABSTAIN | falseHit | raw+summary-exch-code | 60 | +0.450 | [+0.333, +0.567] |
| ABSTAIN | falseHit | hybrid-lc+raw | 60 | +0.450 | [+0.333, +0.567] |
| CJK | hit@8 | summary-bm25 | 30 | +0.000 | [+0.000, +0.000] |
| CJK | hit@8 | raw-msg-lc | 30 | +1.000 | [+1.000, +1.000] |
| CJK | hit@8 | raw-msg-code | 30 | +1.000 | [+1.000, +1.000] |
| CJK | hit@8 | raw-exch-code | 30 | +1.000 | [+1.000, +1.000] |
| CJK | hit@8 | raw-exch-code-newest | 30 | +1.000 | [+1.000, +1.000] |
| CJK | hit@8 | raw-session-code | 30 | +1.000 | [+1.000, +1.000] |
| CJK | hit@8 | raw-exch-code-sum3 | 30 | +1.000 | [+1.000, +1.000] |
| CJK | hit@8 | raw-exch-code-k0.9b0.4 | 30 | +1.000 | [+1.000, +1.000] |
| CJK | hit@8 | raw+summary-exch-code | 30 | +1.000 | [+1.000, +1.000] |
| CJK | hit@8 | hybrid-lc+raw | 30 | +1.000 | [+1.000, +1.000] |
| CJK | mrr | summary-bm25 | 30 | +0.000 | [+0.000, +0.000] |
| CJK | mrr | raw-msg-lc | 30 | +1.000 | [+1.000, +1.000] |
| CJK | mrr | raw-msg-code | 30 | +1.000 | [+1.000, +1.000] |
| CJK | mrr | raw-exch-code | 30 | +1.000 | [+1.000, +1.000] |
| CJK | mrr | raw-exch-code-newest | 30 | +1.000 | [+1.000, +1.000] |
| CJK | mrr | raw-session-code | 30 | +1.000 | [+1.000, +1.000] |
| CJK | mrr | raw-exch-code-sum3 | 30 | +1.000 | [+1.000, +1.000] |
| CJK | mrr | raw-exch-code-k0.9b0.4 | 30 | +1.000 | [+1.000, +1.000] |
| CJK | mrr | raw+summary-exch-code | 30 | +1.000 | [+1.000, +1.000] |
| CJK | mrr | hybrid-lc+raw | 30 | +1.000 | [+1.000, +1.000] |
| CODE | hit@8 | summary-bm25 | 150 | +0.000 | [+0.000, +0.000] |
| CODE | hit@8 | raw-msg-lc | 150 | +0.793 | [+0.727, +0.853] |
| CODE | hit@8 | raw-msg-code | 150 | +0.947 | [+0.907, +0.980] |
| CODE | hit@8 | raw-exch-code | 150 | +0.987 | [+0.967, +1.000] |
| CODE | hit@8 | raw-exch-code-newest | 150 | +0.913 | [+0.867, +0.953] |
| CODE | hit@8 | raw-session-code | 150 | +0.900 | [+0.853, +0.947] |
| CODE | hit@8 | raw-exch-code-sum3 | 150 | +0.867 | [+0.807, +0.920] |
| CODE | hit@8 | raw-exch-code-k0.9b0.4 | 150 | +0.987 | [+0.967, +1.000] |
| CODE | hit@8 | raw+summary-exch-code | 150 | +0.987 | [+0.967, +1.000] |
| CODE | hit@8 | hybrid-lc+raw | 150 | +0.973 | [+0.947, +0.993] |
| CODE | mrr | summary-bm25 | 150 | +0.000 | [+0.000, +0.000] |
| CODE | mrr | raw-msg-lc | 150 | +0.684 | [+0.615, +0.750] |
| CODE | mrr | raw-msg-code | 150 | +0.861 | [+0.811, +0.911] |
| CODE | mrr | raw-exch-code | 150 | +0.908 | [+0.867, +0.946] |
| CODE | mrr | raw-exch-code-newest | 150 | +0.825 | [+0.768, +0.881] |
| CODE | mrr | raw-session-code | 150 | +0.808 | [+0.750, +0.861] |
| CODE | mrr | raw-exch-code-sum3 | 150 | +0.742 | [+0.677, +0.805] |
| CODE | mrr | raw-exch-code-k0.9b0.4 | 150 | +0.920 | [+0.883, +0.956] |
| CODE | mrr | raw+summary-exch-code | 150 | +0.905 | [+0.863, +0.943] |
| CODE | mrr | hybrid-lc+raw | 150 | +0.864 | [+0.818, +0.911] |
| ERR | hit@8 | summary-bm25 | 60 | +0.033 | [+0.000, +0.083] |
| ERR | hit@8 | raw-msg-lc | 60 | +0.983 | [+0.950, +1.000] |
| ERR | hit@8 | raw-msg-code | 60 | +0.983 | [+0.950, +1.000] |
| ERR | hit@8 | raw-exch-code | 60 | +0.983 | [+0.950, +1.000] |
| ERR | hit@8 | raw-exch-code-newest | 60 | +0.983 | [+0.950, +1.000] |
| ERR | hit@8 | raw-session-code | 60 | +0.983 | [+0.950, +1.000] |
| ERR | hit@8 | raw-exch-code-sum3 | 60 | +0.983 | [+0.950, +1.000] |
| ERR | hit@8 | raw-exch-code-k0.9b0.4 | 60 | +0.983 | [+0.950, +1.000] |
| ERR | hit@8 | raw+summary-exch-code | 60 | +0.983 | [+0.950, +1.000] |
| ERR | hit@8 | hybrid-lc+raw | 60 | +0.983 | [+0.950, +1.000] |
| ERR | mrr | summary-bm25 | 60 | +0.003 | [-0.013, +0.019] |
| ERR | mrr | raw-msg-lc | 60 | +0.992 | [+0.975, +1.000] |
| ERR | mrr | raw-msg-code | 60 | +0.992 | [+0.975, +1.000] |
| ERR | mrr | raw-exch-code | 60 | +0.992 | [+0.975, +1.000] |
| ERR | mrr | raw-exch-code-newest | 60 | +0.992 | [+0.975, +1.000] |
| ERR | mrr | raw-session-code | 60 | +0.992 | [+0.975, +1.000] |
| ERR | mrr | raw-exch-code-sum3 | 60 | +0.992 | [+0.975, +1.000] |
| ERR | mrr | raw-exch-code-k0.9b0.4 | 60 | +0.992 | [+0.975, +1.000] |
| ERR | mrr | raw+summary-exch-code | 60 | +0.992 | [+0.975, +1.000] |
| ERR | mrr | hybrid-lc+raw | 60 | +0.847 | [+0.762, +0.920] |
| PARA | hit@8 | summary-bm25 | 60 | +0.017 | [+0.000, +0.050] |
| PARA | hit@8 | raw-msg-lc | 60 | +0.167 | [+0.083, +0.267] |
| PARA | hit@8 | raw-msg-code | 60 | +0.167 | [+0.083, +0.267] |
| PARA | hit@8 | raw-exch-code | 60 | +0.167 | [+0.083, +0.267] |
| PARA | hit@8 | raw-exch-code-newest | 60 | +0.150 | [+0.067, +0.250] |
| PARA | hit@8 | raw-session-code | 60 | +0.133 | [+0.050, +0.217] |
| PARA | hit@8 | raw-exch-code-sum3 | 60 | +0.033 | [+0.000, +0.083] |
| PARA | hit@8 | raw-exch-code-k0.9b0.4 | 60 | +0.167 | [+0.083, +0.267] |
| PARA | hit@8 | raw+summary-exch-code | 60 | +0.167 | [+0.083, +0.267] |
| PARA | hit@8 | hybrid-lc+raw | 60 | +0.167 | [+0.083, +0.267] |
| PARA | mrr | summary-bm25 | 60 | +0.003 | [+0.000, +0.013] |
| PARA | mrr | raw-msg-lc | 60 | +0.156 | [+0.072, +0.256] |
| PARA | mrr | raw-msg-code | 60 | +0.156 | [+0.072, +0.256] |
| PARA | mrr | raw-exch-code | 60 | +0.156 | [+0.072, +0.256] |
| PARA | mrr | raw-exch-code-newest | 60 | +0.095 | [+0.031, +0.174] |
| PARA | mrr | raw-session-code | 60 | +0.111 | [+0.044, +0.194] |
| PARA | mrr | raw-exch-code-sum3 | 60 | +0.020 | [+0.000, +0.057] |
| PARA | mrr | raw-exch-code-k0.9b0.4 | 60 | +0.156 | [+0.072, +0.256] |
| PARA | mrr | raw+summary-exch-code | 60 | +0.156 | [+0.072, +0.256] |
| PARA | mrr | hybrid-lc+raw | 60 | +0.153 | [+0.070, +0.253] |
| UPDATE | hit@8 | summary-bm25 | 50 | +0.000 | [+0.000, +0.000] |
| UPDATE | hit@8 | raw-msg-lc | 50 | +1.000 | [+1.000, +1.000] |
| UPDATE | hit@8 | raw-msg-code | 50 | +1.000 | [+1.000, +1.000] |
| UPDATE | hit@8 | raw-exch-code | 50 | +1.000 | [+1.000, +1.000] |
| UPDATE | hit@8 | raw-exch-code-newest | 50 | +1.000 | [+1.000, +1.000] |
| UPDATE | hit@8 | raw-session-code | 50 | +1.000 | [+1.000, +1.000] |
| UPDATE | hit@8 | raw-exch-code-sum3 | 50 | +1.000 | [+1.000, +1.000] |
| UPDATE | hit@8 | raw-exch-code-k0.9b0.4 | 50 | +1.000 | [+1.000, +1.000] |
| UPDATE | hit@8 | raw+summary-exch-code | 50 | +1.000 | [+1.000, +1.000] |
| UPDATE | hit@8 | hybrid-lc+raw | 50 | +1.000 | [+1.000, +1.000] |
| UPDATE | mrr | summary-bm25 | 50 | +0.000 | [+0.000, +0.000] |
| UPDATE | mrr | raw-msg-lc | 50 | +1.000 | [+1.000, +1.000] |
| UPDATE | mrr | raw-msg-code | 50 | +1.000 | [+1.000, +1.000] |
| UPDATE | mrr | raw-exch-code | 50 | +1.000 | [+1.000, +1.000] |
| UPDATE | mrr | raw-exch-code-newest | 50 | +1.000 | [+1.000, +1.000] |
| UPDATE | mrr | raw-session-code | 50 | +1.000 | [+1.000, +1.000] |
| UPDATE | mrr | raw-exch-code-sum3 | 50 | +1.000 | [+1.000, +1.000] |
| UPDATE | mrr | raw-exch-code-k0.9b0.4 | 50 | +1.000 | [+1.000, +1.000] |
| UPDATE | mrr | raw+summary-exch-code | 50 | +1.000 | [+1.000, +1.000] |
| UPDATE | mrr | hybrid-lc+raw | 50 | +0.843 | [+0.750, +0.923] |
| XLING | hit@8 | summary-bm25 | 30 | +0.000 | [+0.000, +0.000] |
| XLING | hit@8 | raw-msg-lc | 30 | +0.167 | [+0.033, +0.300] |
| XLING | hit@8 | raw-msg-code | 30 | +0.167 | [+0.033, +0.300] |
| XLING | hit@8 | raw-exch-code | 30 | +0.167 | [+0.033, +0.300] |
| XLING | hit@8 | raw-exch-code-newest | 30 | +0.167 | [+0.033, +0.300] |
| XLING | hit@8 | raw-session-code | 30 | +0.167 | [+0.033, +0.300] |
| XLING | hit@8 | raw-exch-code-sum3 | 30 | +0.167 | [+0.033, +0.300] |
| XLING | hit@8 | raw-exch-code-k0.9b0.4 | 30 | +0.167 | [+0.033, +0.300] |
| XLING | hit@8 | raw+summary-exch-code | 30 | +0.167 | [+0.033, +0.300] |
| XLING | hit@8 | hybrid-lc+raw | 30 | +0.167 | [+0.033, +0.300] |
| XLING | mrr | summary-bm25 | 30 | +0.000 | [+0.000, +0.000] |
| XLING | mrr | raw-msg-lc | 30 | +0.167 | [+0.033, +0.300] |
| XLING | mrr | raw-msg-code | 30 | +0.167 | [+0.033, +0.300] |
| XLING | mrr | raw-exch-code | 30 | +0.167 | [+0.033, +0.300] |
| XLING | mrr | raw-exch-code-newest | 30 | +0.167 | [+0.033, +0.300] |
| XLING | mrr | raw-session-code | 30 | +0.167 | [+0.033, +0.300] |
| XLING | mrr | raw-exch-code-sum3 | 30 | +0.167 | [+0.033, +0.300] |
| XLING | mrr | raw-exch-code-k0.9b0.4 | 30 | +0.167 | [+0.033, +0.300] |
| XLING | mrr | raw+summary-exch-code | 30 | +0.167 | [+0.033, +0.300] |
| XLING | mrr | hybrid-lc+raw | 30 | +0.167 | [+0.033, +0.300] |

## Abstention threshold sweep
| Method | τ | FalseHit | R@1 answered | Answered |
|---|---:|---:|---:|---:|
| lc-recall | 0.0 | 0.200 | 0.000 | 0.142 |
| lc-recall | 0.2 | 0.200 | 0.000 | 0.142 |
| lc-recall | 0.4 | 0.200 | 0.000 | 0.142 |
| lc-recall | 0.5 | 0.200 | 0.000 | 0.142 |
| lc-recall | 0.6 | 0.200 | 0.000 | 0.142 |
| lc-recall | 0.7 | 0.200 | 0.000 | 0.142 |
| lc-recall | 0.8 | 0.200 | 0.000 | 0.142 |
| lc-recall | 0.9 | 0.200 | 0.000 | 0.142 |
| lc-recall | 1.0 | 0.200 | 0.000 | 0.142 |
| summary-bm25 | 0.0 | 0.200 | 0.000 | 0.142 |
| summary-bm25 | 0.2 | 0.200 | 0.000 | 0.142 |
| summary-bm25 | 0.4 | 0.200 | 0.000 | 0.142 |
| summary-bm25 | 0.5 | 0.200 | 0.000 | 0.142 |
| summary-bm25 | 0.6 | 0.200 | 0.000 | 0.142 |
| summary-bm25 | 0.7 | 0.200 | 0.000 | 0.142 |
| summary-bm25 | 0.8 | 0.200 | 0.000 | 0.142 |
| summary-bm25 | 0.9 | 0.200 | 0.000 | 0.142 |
| summary-bm25 | 1.0 | 0.200 | 0.000 | 0.142 |
| raw-msg-lc | 0.0 | 0.650 | 0.655 | 0.905 |
| raw-msg-lc | 0.2 | 0.650 | 0.655 | 0.905 |
| raw-msg-lc | 0.4 | 0.650 | 0.655 | 0.905 |
| raw-msg-lc | 0.5 | 0.550 | 0.655 | 0.884 |
| raw-msg-lc | 0.6 | 0.550 | 0.650 | 0.871 |
| raw-msg-lc | 0.7 | 0.550 | 0.650 | 0.858 |
| raw-msg-lc | 0.8 | 0.433 | 0.637 | 0.842 |
| raw-msg-lc | 0.9 | 0.433 | 0.568 | 0.774 |
| raw-msg-lc | 1.0 | 0.433 | 0.505 | 0.711 |
| raw-msg-code | 0.0 | 0.650 | 0.729 | 0.908 |
| raw-msg-code | 0.2 | 0.650 | 0.729 | 0.908 |
| raw-msg-code | 0.4 | 0.617 | 0.729 | 0.908 |
| raw-msg-code | 0.5 | 0.517 | 0.729 | 0.876 |
| raw-msg-code | 0.6 | 0.517 | 0.729 | 0.868 |
| raw-msg-code | 0.7 | 0.517 | 0.718 | 0.845 |
| raw-msg-code | 0.8 | 0.433 | 0.705 | 0.829 |
| raw-msg-code | 0.9 | 0.433 | 0.705 | 0.829 |
| raw-msg-code | 1.0 | 0.433 | 0.574 | 0.697 |
| raw-exch-code | 0.0 | 0.650 | 0.750 | 0.908 |
| raw-exch-code | 0.2 | 0.650 | 0.750 | 0.908 |
| raw-exch-code | 0.4 | 0.650 | 0.750 | 0.905 |
| raw-exch-code | 0.5 | 0.550 | 0.750 | 0.889 |
| raw-exch-code | 0.6 | 0.550 | 0.747 | 0.887 |
| raw-exch-code | 0.7 | 0.533 | 0.742 | 0.874 |
| raw-exch-code | 0.8 | 0.433 | 0.724 | 0.847 |
| raw-exch-code | 0.9 | 0.433 | 0.724 | 0.847 |
| raw-exch-code | 1.0 | 0.433 | 0.592 | 0.716 |
| raw-exch-code-newest | 0.0 | 0.650 | 0.711 | 0.908 |
| raw-exch-code-newest | 0.2 | 0.650 | 0.711 | 0.908 |
| raw-exch-code-newest | 0.4 | 0.650 | 0.711 | 0.905 |
| raw-exch-code-newest | 0.5 | 0.550 | 0.711 | 0.889 |
| raw-exch-code-newest | 0.6 | 0.550 | 0.708 | 0.887 |
| raw-exch-code-newest | 0.7 | 0.533 | 0.703 | 0.874 |
| raw-exch-code-newest | 0.8 | 0.433 | 0.684 | 0.847 |
| raw-exch-code-newest | 0.9 | 0.433 | 0.684 | 0.847 |
| raw-exch-code-newest | 1.0 | 0.433 | 0.553 | 0.716 |
| raw-session-code | 0.0 | 0.650 | 0.695 | 0.908 |
| raw-session-code | 0.2 | 0.650 | 0.695 | 0.908 |
| raw-session-code | 0.4 | 0.633 | 0.695 | 0.908 |
| raw-session-code | 0.5 | 0.633 | 0.695 | 0.908 |
| raw-session-code | 0.6 | 0.633 | 0.695 | 0.905 |
| raw-session-code | 0.7 | 0.633 | 0.689 | 0.900 |
| raw-session-code | 0.8 | 0.633 | 0.684 | 0.895 |
| raw-session-code | 0.9 | 0.633 | 0.684 | 0.895 |
| raw-session-code | 1.0 | 0.583 | 0.642 | 0.845 |
| raw-exch-code-sum3 | 0.0 | 0.650 | 0.658 | 0.908 |
| raw-exch-code-sum3 | 0.2 | 0.650 | 0.658 | 0.908 |
| raw-exch-code-sum3 | 0.4 | 0.567 | 0.658 | 0.887 |
| raw-exch-code-sum3 | 0.5 | 0.467 | 0.658 | 0.832 |
| raw-exch-code-sum3 | 0.6 | 0.467 | 0.655 | 0.826 |
| raw-exch-code-sum3 | 0.7 | 0.467 | 0.650 | 0.805 |
| raw-exch-code-sum3 | 0.8 | 0.433 | 0.645 | 0.795 |
| raw-exch-code-sum3 | 0.9 | 0.433 | 0.645 | 0.795 |
| raw-exch-code-sum3 | 1.0 | 0.433 | 0.513 | 0.663 |
| raw-exch-code-k0.9b0.4 | 0.0 | 0.650 | 0.755 | 0.908 |
| raw-exch-code-k0.9b0.4 | 0.2 | 0.650 | 0.755 | 0.908 |
| raw-exch-code-k0.9b0.4 | 0.4 | 0.650 | 0.755 | 0.908 |
| raw-exch-code-k0.9b0.4 | 0.5 | 0.567 | 0.755 | 0.895 |
| raw-exch-code-k0.9b0.4 | 0.6 | 0.567 | 0.753 | 0.892 |
| raw-exch-code-k0.9b0.4 | 0.7 | 0.550 | 0.747 | 0.879 |
| raw-exch-code-k0.9b0.4 | 0.8 | 0.433 | 0.729 | 0.855 |
| raw-exch-code-k0.9b0.4 | 0.9 | 0.433 | 0.729 | 0.855 |
| raw-exch-code-k0.9b0.4 | 1.0 | 0.433 | 0.597 | 0.724 |
| raw+summary-exch-code | 0.0 | 0.650 | 0.747 | 0.908 |
| raw+summary-exch-code | 0.2 | 0.650 | 0.747 | 0.908 |
| raw+summary-exch-code | 0.4 | 0.650 | 0.747 | 0.905 |
| raw+summary-exch-code | 0.5 | 0.550 | 0.747 | 0.887 |
| raw+summary-exch-code | 0.6 | 0.550 | 0.745 | 0.884 |
| raw+summary-exch-code | 0.7 | 0.533 | 0.739 | 0.868 |
| raw+summary-exch-code | 0.8 | 0.433 | 0.721 | 0.845 |
| raw+summary-exch-code | 0.9 | 0.433 | 0.721 | 0.845 |
| raw+summary-exch-code | 1.0 | 0.433 | 0.589 | 0.713 |
| hybrid-lc+raw | 0.0 | 0.650 | 0.671 | 0.908 |
| hybrid-lc+raw | 0.2 | 0.650 | 0.671 | 0.908 |
| hybrid-lc+raw | 0.4 | 0.650 | 0.671 | 0.905 |
| hybrid-lc+raw | 0.5 | 0.550 | 0.671 | 0.889 |
| hybrid-lc+raw | 0.6 | 0.550 | 0.668 | 0.887 |
| hybrid-lc+raw | 0.7 | 0.533 | 0.663 | 0.874 |
| hybrid-lc+raw | 0.8 | 0.433 | 0.645 | 0.847 |
| hybrid-lc+raw | 0.9 | 0.433 | 0.645 | 0.847 |
| hybrid-lc+raw | 1.0 | 0.433 | 0.539 | 0.716 |

## Agent-driven exploration (recall then read_thread pages) vs one raw-log call
| Type | N | Found via recall+pages | Oracle calls | Oracle bytes | Exhaustive calls | Exhaustive bytes | Raw call located | Raw call bytes |
|---|---:|---:|---:|---:|---:|---:|---:|---:|
| ERR | 60 | 0.017 | 2.00 | 4323 | 3.00 | 6776 | 1.000 | 3087 |
