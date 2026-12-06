## Corpus
- world 0: 120 sessions, 2680 messages, raw 218946 B, summary fields 9354 B; notes 0, brief 0, final 120, resolution 0; units map[raw+summary-exch-code:2800 raw-exch-code:2680 raw-exch-code-k0.9b0.4:2680 raw-exch-code-sum3:2680 raw-msg-code:3900 raw-msg-lc:3900 raw-session-code:120 summary-bm25:120]; build ms map[raw+summary-exch-code:16.498 raw-exch-code:15.56 raw-exch-code-k0.9b0.4:16.792 raw-exch-code-sum3:15.387 raw-msg-code:17.358 raw-msg-lc:13.893 raw-session-code:14.968 summary-bm25:0.835]
- world 1: 120 sessions, 2620 messages, raw 210491 B, summary fields 9367 B; notes 0, brief 0, final 120, resolution 0; units map[raw+summary-exch-code:2740 raw-exch-code:2620 raw-exch-code-k0.9b0.4:2620 raw-exch-code-sum3:2620 raw-msg-code:3810 raw-msg-lc:3810 raw-session-code:120 summary-bm25:120]; build ms map[raw+summary-exch-code:15.304 raw-exch-code:15.744 raw-exch-code-k0.9b0.4:14.68 raw-exch-code-sum3:16.615 raw-msg-code:14.854 raw-msg-lc:11.672 raw-session-code:14.084 summary-bm25:0.616]
- world 2: 120 sessions, 2580 messages, raw 212960 B, summary fields 9444 B; notes 0, brief 0, final 120, resolution 0; units map[raw+summary-exch-code:2700 raw-exch-code:2580 raw-exch-code-k0.9b0.4:2580 raw-exch-code-sum3:2580 raw-msg-code:3750 raw-msg-lc:3750 raw-session-code:120 summary-bm25:120]; build ms map[raw+summary-exch-code:15.715 raw-exch-code:16.228 raw-exch-code-k0.9b0.4:16.14 raw-exch-code-sum3:15.642 raw-msg-code:15.579 raw-msg-lc:11.882 raw-session-code:14.134 summary-bm25:0.621]
- world 3: 120 sessions, 2694 messages, raw 225233 B, summary fields 9425 B; notes 0, brief 0, final 120, resolution 0; units map[raw+summary-exch-code:2814 raw-exch-code:2694 raw-exch-code-k0.9b0.4:2694 raw-exch-code-sum3:2694 raw-msg-code:3921 raw-msg-lc:3921 raw-session-code:120 summary-bm25:120]; build ms map[raw+summary-exch-code:16.518 raw-exch-code:16.067 raw-exch-code-k0.9b0.4:16.449 raw-exch-code-sum3:15.295 raw-msg-code:17.094 raw-msg-lc:12.23 raw-session-code:15.587 summary-bm25:0.625]
- world 4: 120 sessions, 2732 messages, raw 226649 B, summary fields 9425 B; notes 0, brief 0, final 120, resolution 0; units map[raw+summary-exch-code:2852 raw-exch-code:2732 raw-exch-code-k0.9b0.4:2732 raw-exch-code-sum3:2732 raw-msg-code:3978 raw-msg-lc:3978 raw-session-code:120 summary-bm25:120]; build ms map[raw+summary-exch-code:17.197 raw-exch-code:16.214 raw-exch-code-k0.9b0.4:16.377 raw-exch-code-sum3:16.16 raw-msg-code:16.786 raw-msg-lc:12.175 raw-session-code:15.872 summary-bm25:0.624]

## Retrieval by query type
| Type | Method | N | R@1 | R@3 | R@8 | MRR | Ev snippet | Ev located | Latest@1 | FalseHit | Bytes | µs mean | µs p95 |
|---|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| ABSTAIN | lc-recall | 60 | – | – | – | – | – | – | – | 0.183 | 661 | 669 | 1554 |
| ABSTAIN | summary-bm25 | 60 | – | – | – | – | – | – | – | 0.183 | 720 | 8 | 47 |
| ABSTAIN | raw-msg-lc | 60 | – | – | – | – | – | – | – | 0.667 | 1349 | 29 | 106 |
| ABSTAIN | raw-msg-code | 60 | – | – | – | – | – | – | – | 0.667 | 1347 | 31 | 104 |
| ABSTAIN | raw-exch-code | 60 | – | – | – | – | – | – | – | 0.667 | 1503 | 50 | 158 |
| ABSTAIN | raw-exch-code-newest | 60 | – | – | – | – | – | – | – | 0.667 | 1501 | 42 | 144 |
| ABSTAIN | raw-session-code | 60 | – | – | – | – | – | – | – | 0.667 | 1873 | 41 | 124 |
| ABSTAIN | raw-exch-code-sum3 | 60 | – | – | – | – | – | – | – | 0.667 | 1614 | 34 | 118 |
| ABSTAIN | raw-exch-code-k0.9b0.4 | 60 | – | – | – | – | – | – | – | 0.667 | 1511 | 36 | 147 |
| ABSTAIN | raw+summary-exch-code | 60 | – | – | – | – | – | – | – | 0.667 | 1442 | 34 | 127 |
| ABSTAIN | hybrid-lc+raw | 60 | – | – | – | – | – | – | – | 0.667 | 1460 | 561 | 675 |
| ABSTAIN | embed-exch | 60 | – | – | – | – | – | – | – | 1.000 | 3998 | 1696 | 1856 |
| ABSTAIN | hybrid-raw+embed | 60 | – | – | – | – | – | – | – | 1.000 | 3650 | 1980 | 3319 |
| ABSTAIN | hybrid-lc+raw+embed | 60 | – | – | – | – | – | – | – | 1.000 | 3589 | 2265 | 2474 |
| CJK | lc-recall | 30 | 0.000 | 0.000 | 0.000 | 0.000 | – | – | – | – | 393 | 532 | 658 |
| CJK | summary-bm25 | 30 | 0.000 | 0.000 | 0.000 | 0.000 | – | – | – | – | 393 | 1 | 1 |
| CJK | raw-msg-lc | 30 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | – | – | 711 | 3 | 5 |
| CJK | raw-msg-code | 30 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | – | – | 711 | 4 | 5 |
| CJK | raw-exch-code | 30 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | – | – | 711 | 5 | 9 |
| CJK | raw-exch-code-newest | 30 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | – | – | 711 | 5 | 8 |
| CJK | raw-session-code | 30 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | – | – | 1039 | 19 | 27 |
| CJK | raw-exch-code-sum3 | 30 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | – | – | 711 | 4 | 8 |
| CJK | raw-exch-code-k0.9b0.4 | 30 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | – | – | 711 | 4 | 6 |
| CJK | raw+summary-exch-code | 30 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | – | – | 711 | 4 | 7 |
| CJK | hybrid-lc+raw | 30 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | – | – | 711 | 655 | 694 |
| CJK | embed-exch | 30 | 0.500 | 0.567 | 0.700 | 0.550 | – | – | – | – | 3278 | 1669 | 1778 |
| CJK | hybrid-raw+embed | 30 | 0.767 | 1.000 | 1.000 | 0.878 | – | – | – | – | 3182 | 1711 | 1839 |
| CJK | hybrid-lc+raw+embed | 30 | 0.767 | 1.000 | 1.000 | 0.878 | – | – | – | – | 3182 | 2203 | 2577 |
| CODE | lc-recall | 150 | 0.000 | 0.000 | 0.007 | 0.001 | – | – | – | – | 502 | 524 | 639 |
| CODE | summary-bm25 | 150 | 0.000 | 0.007 | 0.007 | 0.003 | – | – | – | – | 524 | 2 | 9 |
| CODE | raw-msg-lc | 150 | 0.527 | 0.620 | 0.707 | 0.585 | – | – | – | – | 2808 | 154 | 393 |
| CODE | raw-msg-code | 150 | 0.813 | 0.840 | 0.920 | 0.841 | – | – | – | – | 2830 | 163 | 374 |
| CODE | raw-exch-code | 150 | 0.847 | 0.900 | 0.920 | 0.874 | – | – | – | – | 3611 | 216 | 513 |
| CODE | raw-exch-code-newest | 150 | 0.787 | 0.840 | 0.893 | 0.817 | – | – | – | – | 3672 | 151 | 325 |
| CODE | raw-session-code | 150 | 0.727 | 0.833 | 0.873 | 0.783 | – | – | – | – | 3024 | 124 | 231 |
| CODE | raw-exch-code-sum3 | 150 | 0.567 | 0.693 | 0.780 | 0.636 | – | – | – | – | 3675 | 179 | 417 |
| CODE | raw-exch-code-k0.9b0.4 | 150 | 0.847 | 0.913 | 0.960 | 0.883 | – | – | – | – | 3721 | 142 | 342 |
| CODE | raw+summary-exch-code | 150 | 0.847 | 0.900 | 0.920 | 0.874 | – | – | – | – | 3617 | 138 | 316 |
| CODE | hybrid-lc+raw | 150 | 0.773 | 0.847 | 0.920 | 0.820 | – | – | – | – | 3539 | 653 | 875 |
| CODE | embed-exch | 150 | 0.080 | 0.140 | 0.220 | 0.120 | – | – | – | – | 3769 | 1991 | 3050 |
| CODE | hybrid-raw+embed | 150 | 0.313 | 0.720 | 0.913 | 0.539 | – | – | – | – | 4144 | 1820 | 2050 |
| CODE | hybrid-lc+raw+embed | 150 | 0.307 | 0.700 | 0.913 | 0.529 | – | – | – | – | 4114 | 2341 | 2648 |
| ERR | lc-recall | 60 | 0.000 | 0.000 | 0.000 | 0.000 | 0.000 | 0.000 | – | – | 565 | 584 | 937 |
| ERR | summary-bm25 | 60 | 0.000 | 0.000 | 0.000 | 0.000 | 0.000 | 0.000 | – | – | 597 | 6 | 23 |
| ERR | raw-msg-lc | 60 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | 2498 | 73 | 252 |
| ERR | raw-msg-code | 60 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | 2486 | 70 | 249 |
| ERR | raw-exch-code | 60 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | 2993 | 87 | 364 |
| ERR | raw-exch-code-newest | 60 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | 2993 | 71 | 240 |
| ERR | raw-session-code | 60 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | 3005 | 88 | 232 |
| ERR | raw-exch-code-sum3 | 60 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | 3257 | 95 | 270 |
| ERR | raw-exch-code-k0.9b0.4 | 60 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | 3066 | 68 | 234 |
| ERR | raw+summary-exch-code | 60 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | 3007 | 67 | 230 |
| ERR | hybrid-lc+raw | 60 | 0.867 | 0.933 | 1.000 | 0.904 | 1.000 | 1.000 | – | – | 2972 | 664 | 983 |
| ERR | embed-exch | 60 | 0.883 | 0.933 | 0.967 | 0.916 | 0.967 | 0.967 | – | – | 4296 | 1704 | 1938 |
| ERR | hybrid-raw+embed | 60 | 0.983 | 0.983 | 1.000 | 0.988 | 1.000 | 1.000 | – | – | 4163 | 1926 | 2120 |
| ERR | hybrid-lc+raw+embed | 60 | 0.917 | 0.950 | 1.000 | 0.940 | 1.000 | 1.000 | – | – | 4140 | 2319 | 2620 |
| PARA | lc-recall | 60 | 0.000 | 0.000 | 0.000 | 0.000 | – | – | – | – | 828 | 616 | 891 |
| PARA | summary-bm25 | 60 | 0.000 | 0.000 | 0.000 | 0.000 | – | – | – | – | 914 | 10 | 35 |
| PARA | raw-msg-lc | 60 | 0.133 | 0.133 | 0.133 | 0.133 | – | – | – | – | 1870 | 53 | 149 |
| PARA | raw-msg-code | 60 | 0.133 | 0.133 | 0.133 | 0.133 | – | – | – | – | 1860 | 52 | 152 |
| PARA | raw-exch-code | 60 | 0.133 | 0.133 | 0.133 | 0.133 | – | – | – | – | 2194 | 93 | 536 |
| PARA | raw-exch-code-newest | 60 | 0.100 | 0.100 | 0.100 | 0.100 | – | – | – | – | 2289 | 64 | 179 |
| PARA | raw-session-code | 60 | 0.100 | 0.117 | 0.133 | 0.108 | – | – | – | – | 2509 | 61 | 147 |
| PARA | raw-exch-code-sum3 | 60 | 0.067 | 0.100 | 0.100 | 0.081 | – | – | – | – | 2483 | 92 | 262 |
| PARA | raw-exch-code-k0.9b0.4 | 60 | 0.133 | 0.133 | 0.133 | 0.133 | – | – | – | – | 2258 | 53 | 137 |
| PARA | raw+summary-exch-code | 60 | 0.133 | 0.133 | 0.133 | 0.133 | – | – | – | – | 2228 | 54 | 158 |
| PARA | hybrid-lc+raw | 60 | 0.133 | 0.133 | 0.133 | 0.133 | – | – | – | – | 2079 | 631 | 1174 |
| PARA | embed-exch | 60 | 0.067 | 0.150 | 0.250 | 0.121 | – | – | – | – | 4351 | 1692 | 1827 |
| PARA | hybrid-raw+embed | 60 | 0.017 | 0.267 | 0.317 | 0.141 | – | – | – | – | 4179 | 1832 | 2137 |
| PARA | hybrid-lc+raw+embed | 60 | 0.017 | 0.233 | 0.283 | 0.127 | – | – | – | – | 4057 | 2312 | 2614 |
| UPDATE | lc-recall | 50 | 0.000 | 0.020 | 0.060 | 0.017 | – | – | 0.000 | – | 664 | 509 | 555 |
| UPDATE | summary-bm25 | 50 | 0.000 | 0.020 | 0.040 | 0.013 | – | – | 0.000 | – | 728 | 5 | 18 |
| UPDATE | raw-msg-lc | 50 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | 0.420 | – | 2734 | 103 | 186 |
| UPDATE | raw-msg-code | 50 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | 0.420 | – | 2716 | 105 | 187 |
| UPDATE | raw-exch-code | 50 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | 0.440 | – | 2878 | 107 | 189 |
| UPDATE | raw-exch-code-newest | 50 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | 1.000 | – | 2878 | 106 | 187 |
| UPDATE | raw-session-code | 50 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | 0.420 | – | 3940 | 107 | 132 |
| UPDATE | raw-exch-code-sum3 | 50 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | 0.520 | – | 2815 | 269 | 1517 |
| UPDATE | raw-exch-code-k0.9b0.4 | 50 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | 0.440 | – | 3078 | 122 | 255 |
| UPDATE | raw+summary-exch-code | 50 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | 0.440 | – | 2942 | 120 | 277 |
| UPDATE | hybrid-lc+raw | 50 | 0.860 | 0.860 | 1.000 | 0.888 | – | – | 0.460 | – | 2861 | 634 | 726 |
| UPDATE | embed-exch | 50 | 0.860 | 0.920 | 0.940 | 0.895 | – | – | 0.480 | – | 3802 | 1688 | 1781 |
| UPDATE | hybrid-raw+embed | 50 | 0.920 | 1.000 | 1.000 | 0.960 | – | – | 0.460 | – | 3482 | 1833 | 2037 |
| UPDATE | hybrid-lc+raw+embed | 50 | 0.900 | 0.960 | 1.000 | 0.928 | – | – | 0.480 | – | 3447 | 2358 | 2558 |
| XLING | lc-recall | 30 | 0.000 | 0.000 | 0.000 | 0.000 | – | – | – | – | 393 | 527 | 716 |
| XLING | summary-bm25 | 30 | 0.000 | 0.000 | 0.000 | 0.000 | – | – | – | – | 393 | 1 | 2 |
| XLING | raw-msg-lc | 30 | 0.167 | 0.167 | 0.167 | 0.167 | – | – | – | – | 586 | 2 | 5 |
| XLING | raw-msg-code | 30 | 0.167 | 0.167 | 0.167 | 0.167 | – | – | – | – | 586 | 2 | 5 |
| XLING | raw-exch-code | 30 | 0.167 | 0.167 | 0.167 | 0.167 | – | – | – | – | 589 | 2 | 5 |
| XLING | raw-exch-code-newest | 30 | 0.167 | 0.167 | 0.167 | 0.167 | – | – | – | – | 589 | 3 | 6 |
| XLING | raw-session-code | 30 | 0.167 | 0.167 | 0.167 | 0.167 | – | – | – | – | 741 | 9 | 25 |
| XLING | raw-exch-code-sum3 | 30 | 0.167 | 0.167 | 0.167 | 0.167 | – | – | – | – | 589 | 7 | 7 |
| XLING | raw-exch-code-k0.9b0.4 | 30 | 0.167 | 0.167 | 0.167 | 0.167 | – | – | – | – | 589 | 2 | 5 |
| XLING | raw+summary-exch-code | 30 | 0.167 | 0.167 | 0.167 | 0.167 | – | – | – | – | 589 | 2 | 5 |
| XLING | hybrid-lc+raw | 30 | 0.167 | 0.167 | 0.167 | 0.167 | – | – | – | – | 589 | 590 | 1482 |
| XLING | embed-exch | 30 | 0.100 | 0.100 | 0.200 | 0.120 | – | – | – | – | 3564 | 1683 | 1831 |
| XLING | hybrid-raw+embed | 30 | 0.233 | 0.267 | 0.333 | 0.265 | – | – | – | – | 3436 | 1691 | 1838 |
| XLING | hybrid-lc+raw+embed | 30 | 0.233 | 0.267 | 0.333 | 0.265 | – | – | – | – | 3436 | 2197 | 2382 |

## Raw-evidence queries split by summary coverage
| Type | Method | N | R@1 | R@3 | R@8 | MRR | Ev snippet | Ev located | Latest@1 | FalseHit | Bytes | µs mean | µs p95 |
|---|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| ERR/covered=false | lc-recall | 60 | 0.000 | 0.000 | 0.000 | 0.000 | 0.000 | 0.000 | – | – | 565 | 584 | 937 |
| ERR/covered=false | summary-bm25 | 60 | 0.000 | 0.000 | 0.000 | 0.000 | 0.000 | 0.000 | – | – | 597 | 6 | 23 |
| ERR/covered=false | raw-msg-lc | 60 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | 2498 | 73 | 252 |
| ERR/covered=false | raw-msg-code | 60 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | 2486 | 70 | 249 |
| ERR/covered=false | raw-exch-code | 60 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | 2993 | 87 | 364 |
| ERR/covered=false | raw-exch-code-newest | 60 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | 2993 | 71 | 240 |
| ERR/covered=false | raw-session-code | 60 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | 3005 | 88 | 232 |
| ERR/covered=false | raw-exch-code-sum3 | 60 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | 3257 | 95 | 270 |
| ERR/covered=false | raw-exch-code-k0.9b0.4 | 60 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | 3066 | 68 | 234 |
| ERR/covered=false | raw+summary-exch-code | 60 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | 3007 | 67 | 230 |
| ERR/covered=false | hybrid-lc+raw | 60 | 0.867 | 0.933 | 1.000 | 0.904 | 1.000 | 1.000 | – | – | 2972 | 664 | 983 |
| ERR/covered=false | embed-exch | 60 | 0.883 | 0.933 | 0.967 | 0.916 | 0.967 | 0.967 | – | – | 4296 | 1704 | 1938 |
| ERR/covered=false | hybrid-raw+embed | 60 | 0.983 | 0.983 | 1.000 | 0.988 | 1.000 | 1.000 | – | – | 4163 | 1926 | 2120 |
| ERR/covered=false | hybrid-lc+raw+embed | 60 | 0.917 | 0.950 | 1.000 | 0.940 | 1.000 | 1.000 | – | – | 4140 | 2319 | 2620 |

## Paired bootstrap against lc-recall (2000 resamples)
| Type | Metric | Method | N | Δ vs baseline | 95% CI |
|---|---|---|---:|---:|---|
| ABSTAIN | falseHit | summary-bm25 | 60 | +0.000 | [+0.000, +0.000] |
| ABSTAIN | falseHit | raw-msg-lc | 60 | +0.483 | [+0.350, +0.600] |
| ABSTAIN | falseHit | raw-msg-code | 60 | +0.483 | [+0.350, +0.600] |
| ABSTAIN | falseHit | raw-exch-code | 60 | +0.483 | [+0.350, +0.600] |
| ABSTAIN | falseHit | raw-exch-code-newest | 60 | +0.483 | [+0.350, +0.600] |
| ABSTAIN | falseHit | raw-session-code | 60 | +0.483 | [+0.350, +0.600] |
| ABSTAIN | falseHit | raw-exch-code-sum3 | 60 | +0.483 | [+0.350, +0.600] |
| ABSTAIN | falseHit | raw-exch-code-k0.9b0.4 | 60 | +0.483 | [+0.350, +0.600] |
| ABSTAIN | falseHit | raw+summary-exch-code | 60 | +0.483 | [+0.350, +0.600] |
| ABSTAIN | falseHit | hybrid-lc+raw | 60 | +0.483 | [+0.350, +0.600] |
| ABSTAIN | falseHit | embed-exch | 60 | +0.817 | [+0.717, +0.900] |
| ABSTAIN | falseHit | hybrid-raw+embed | 60 | +0.817 | [+0.717, +0.900] |
| ABSTAIN | falseHit | hybrid-lc+raw+embed | 60 | +0.817 | [+0.717, +0.900] |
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
| CJK | hit@8 | embed-exch | 30 | +0.700 | [+0.533, +0.867] |
| CJK | hit@8 | hybrid-raw+embed | 30 | +1.000 | [+1.000, +1.000] |
| CJK | hit@8 | hybrid-lc+raw+embed | 30 | +1.000 | [+1.000, +1.000] |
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
| CJK | mrr | embed-exch | 30 | +0.550 | [+0.383, +0.706] |
| CJK | mrr | hybrid-raw+embed | 30 | +0.878 | [+0.794, +0.950] |
| CJK | mrr | hybrid-lc+raw+embed | 30 | +0.878 | [+0.794, +0.950] |
| CODE | hit@8 | summary-bm25 | 150 | +0.000 | [+0.000, +0.000] |
| CODE | hit@8 | raw-msg-lc | 150 | +0.700 | [+0.627, +0.773] |
| CODE | hit@8 | raw-msg-code | 150 | +0.913 | [+0.867, +0.953] |
| CODE | hit@8 | raw-exch-code | 150 | +0.913 | [+0.860, +0.953] |
| CODE | hit@8 | raw-exch-code-newest | 150 | +0.887 | [+0.833, +0.933] |
| CODE | hit@8 | raw-session-code | 150 | +0.867 | [+0.813, +0.920] |
| CODE | hit@8 | raw-exch-code-sum3 | 150 | +0.773 | [+0.707, +0.833] |
| CODE | hit@8 | raw-exch-code-k0.9b0.4 | 150 | +0.953 | [+0.913, +0.980] |
| CODE | hit@8 | raw+summary-exch-code | 150 | +0.913 | [+0.860, +0.953] |
| CODE | hit@8 | hybrid-lc+raw | 150 | +0.913 | [+0.860, +0.953] |
| CODE | hit@8 | embed-exch | 150 | +0.213 | [+0.147, +0.280] |
| CODE | hit@8 | hybrid-raw+embed | 150 | +0.907 | [+0.853, +0.947] |
| CODE | hit@8 | hybrid-lc+raw+embed | 150 | +0.907 | [+0.853, +0.947] |
| CODE | mrr | summary-bm25 | 150 | +0.003 | [+0.000, +0.007] |
| CODE | mrr | raw-msg-lc | 150 | +0.584 | [+0.510, +0.657] |
| CODE | mrr | raw-msg-code | 150 | +0.840 | [+0.786, +0.894] |
| CODE | mrr | raw-exch-code | 150 | +0.874 | [+0.824, +0.921] |
| CODE | mrr | raw-exch-code-newest | 150 | +0.816 | [+0.757, +0.874] |
| CODE | mrr | raw-session-code | 150 | +0.782 | [+0.721, +0.840] |
| CODE | mrr | raw-exch-code-sum3 | 150 | +0.635 | [+0.566, +0.704] |
| CODE | mrr | raw-exch-code-k0.9b0.4 | 150 | +0.882 | [+0.835, +0.927] |
| CODE | mrr | raw+summary-exch-code | 150 | +0.874 | [+0.824, +0.921] |
| CODE | mrr | hybrid-lc+raw | 150 | +0.819 | [+0.763, +0.873] |
| CODE | mrr | embed-exch | 150 | +0.119 | [+0.076, +0.165] |
| CODE | mrr | hybrid-raw+embed | 150 | +0.538 | [+0.482, +0.593] |
| CODE | mrr | hybrid-lc+raw+embed | 150 | +0.528 | [+0.473, +0.584] |
| ERR | hit@8 | summary-bm25 | 60 | +0.000 | [+0.000, +0.000] |
| ERR | hit@8 | raw-msg-lc | 60 | +1.000 | [+1.000, +1.000] |
| ERR | hit@8 | raw-msg-code | 60 | +1.000 | [+1.000, +1.000] |
| ERR | hit@8 | raw-exch-code | 60 | +1.000 | [+1.000, +1.000] |
| ERR | hit@8 | raw-exch-code-newest | 60 | +1.000 | [+1.000, +1.000] |
| ERR | hit@8 | raw-session-code | 60 | +1.000 | [+1.000, +1.000] |
| ERR | hit@8 | raw-exch-code-sum3 | 60 | +1.000 | [+1.000, +1.000] |
| ERR | hit@8 | raw-exch-code-k0.9b0.4 | 60 | +1.000 | [+1.000, +1.000] |
| ERR | hit@8 | raw+summary-exch-code | 60 | +1.000 | [+1.000, +1.000] |
| ERR | hit@8 | hybrid-lc+raw | 60 | +1.000 | [+1.000, +1.000] |
| ERR | hit@8 | embed-exch | 60 | +0.967 | [+0.917, +1.000] |
| ERR | hit@8 | hybrid-raw+embed | 60 | +1.000 | [+1.000, +1.000] |
| ERR | hit@8 | hybrid-lc+raw+embed | 60 | +1.000 | [+1.000, +1.000] |
| ERR | mrr | summary-bm25 | 60 | +0.000 | [+0.000, +0.000] |
| ERR | mrr | raw-msg-lc | 60 | +1.000 | [+1.000, +1.000] |
| ERR | mrr | raw-msg-code | 60 | +1.000 | [+1.000, +1.000] |
| ERR | mrr | raw-exch-code | 60 | +1.000 | [+1.000, +1.000] |
| ERR | mrr | raw-exch-code-newest | 60 | +1.000 | [+1.000, +1.000] |
| ERR | mrr | raw-session-code | 60 | +1.000 | [+1.000, +1.000] |
| ERR | mrr | raw-exch-code-sum3 | 60 | +1.000 | [+1.000, +1.000] |
| ERR | mrr | raw-exch-code-k0.9b0.4 | 60 | +1.000 | [+1.000, +1.000] |
| ERR | mrr | raw+summary-exch-code | 60 | +1.000 | [+1.000, +1.000] |
| ERR | mrr | hybrid-lc+raw | 60 | +0.904 | [+0.838, +0.963] |
| ERR | mrr | embed-exch | 60 | +0.916 | [+0.854, +0.975] |
| ERR | mrr | hybrid-raw+embed | 60 | +0.988 | [+0.963, +1.000] |
| ERR | mrr | hybrid-lc+raw+embed | 60 | +0.940 | [+0.885, +0.986] |
| PARA | hit@8 | summary-bm25 | 60 | +0.000 | [+0.000, +0.000] |
| PARA | hit@8 | raw-msg-lc | 60 | +0.133 | [+0.050, +0.233] |
| PARA | hit@8 | raw-msg-code | 60 | +0.133 | [+0.050, +0.233] |
| PARA | hit@8 | raw-exch-code | 60 | +0.133 | [+0.050, +0.233] |
| PARA | hit@8 | raw-exch-code-newest | 60 | +0.100 | [+0.033, +0.183] |
| PARA | hit@8 | raw-session-code | 60 | +0.133 | [+0.050, +0.217] |
| PARA | hit@8 | raw-exch-code-sum3 | 60 | +0.100 | [+0.033, +0.183] |
| PARA | hit@8 | raw-exch-code-k0.9b0.4 | 60 | +0.133 | [+0.050, +0.233] |
| PARA | hit@8 | raw+summary-exch-code | 60 | +0.133 | [+0.050, +0.233] |
| PARA | hit@8 | hybrid-lc+raw | 60 | +0.133 | [+0.050, +0.233] |
| PARA | hit@8 | embed-exch | 60 | +0.250 | [+0.150, +0.367] |
| PARA | hit@8 | hybrid-raw+embed | 60 | +0.317 | [+0.200, +0.433] |
| PARA | hit@8 | hybrid-lc+raw+embed | 60 | +0.283 | [+0.167, +0.400] |
| PARA | mrr | summary-bm25 | 60 | +0.000 | [+0.000, +0.000] |
| PARA | mrr | raw-msg-lc | 60 | +0.133 | [+0.067, +0.233] |
| PARA | mrr | raw-msg-code | 60 | +0.133 | [+0.067, +0.233] |
| PARA | mrr | raw-exch-code | 60 | +0.133 | [+0.067, +0.233] |
| PARA | mrr | raw-exch-code-newest | 60 | +0.100 | [+0.033, +0.183] |
| PARA | mrr | raw-session-code | 60 | +0.108 | [+0.040, +0.188] |
| PARA | mrr | raw-exch-code-sum3 | 60 | +0.081 | [+0.022, +0.150] |
| PARA | mrr | raw-exch-code-k0.9b0.4 | 60 | +0.133 | [+0.067, +0.233] |
| PARA | mrr | raw+summary-exch-code | 60 | +0.133 | [+0.067, +0.233] |
| PARA | mrr | hybrid-lc+raw | 60 | +0.133 | [+0.067, +0.233] |
| PARA | mrr | embed-exch | 60 | +0.121 | [+0.059, +0.198] |
| PARA | mrr | hybrid-raw+embed | 60 | +0.141 | [+0.087, +0.205] |
| PARA | mrr | hybrid-lc+raw+embed | 60 | +0.127 | [+0.075, +0.189] |
| UPDATE | hit@8 | summary-bm25 | 50 | -0.020 | [-0.100, +0.040] |
| UPDATE | hit@8 | raw-msg-lc | 50 | +0.940 | [+0.860, +1.000] |
| UPDATE | hit@8 | raw-msg-code | 50 | +0.940 | [+0.860, +1.000] |
| UPDATE | hit@8 | raw-exch-code | 50 | +0.940 | [+0.860, +1.000] |
| UPDATE | hit@8 | raw-exch-code-newest | 50 | +0.940 | [+0.860, +1.000] |
| UPDATE | hit@8 | raw-session-code | 50 | +0.940 | [+0.860, +1.000] |
| UPDATE | hit@8 | raw-exch-code-sum3 | 50 | +0.940 | [+0.860, +1.000] |
| UPDATE | hit@8 | raw-exch-code-k0.9b0.4 | 50 | +0.940 | [+0.860, +1.000] |
| UPDATE | hit@8 | raw+summary-exch-code | 50 | +0.940 | [+0.860, +1.000] |
| UPDATE | hit@8 | hybrid-lc+raw | 50 | +0.940 | [+0.860, +1.000] |
| UPDATE | hit@8 | embed-exch | 50 | +0.880 | [+0.760, +0.980] |
| UPDATE | hit@8 | hybrid-raw+embed | 50 | +0.940 | [+0.860, +1.000] |
| UPDATE | hit@8 | hybrid-lc+raw+embed | 50 | +0.940 | [+0.860, +1.000] |
| UPDATE | mrr | summary-bm25 | 50 | -0.004 | [-0.028, +0.022] |
| UPDATE | mrr | raw-msg-lc | 50 | +0.983 | [+0.963, +1.000] |
| UPDATE | mrr | raw-msg-code | 50 | +0.983 | [+0.963, +1.000] |
| UPDATE | mrr | raw-exch-code | 50 | +0.983 | [+0.963, +1.000] |
| UPDATE | mrr | raw-exch-code-newest | 50 | +0.983 | [+0.963, +1.000] |
| UPDATE | mrr | raw-session-code | 50 | +0.983 | [+0.963, +1.000] |
| UPDATE | mrr | raw-exch-code-sum3 | 50 | +0.983 | [+0.963, +1.000] |
| UPDATE | mrr | raw-exch-code-k0.9b0.4 | 50 | +0.983 | [+0.963, +1.000] |
| UPDATE | mrr | raw+summary-exch-code | 50 | +0.983 | [+0.963, +1.000] |
| UPDATE | mrr | hybrid-lc+raw | 50 | +0.871 | [+0.784, +0.941] |
| UPDATE | mrr | embed-exch | 50 | +0.878 | [+0.792, +0.950] |
| UPDATE | mrr | hybrid-raw+embed | 50 | +0.943 | [+0.893, +0.983] |
| UPDATE | mrr | hybrid-lc+raw+embed | 50 | +0.912 | [+0.847, +0.966] |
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
| XLING | hit@8 | embed-exch | 30 | +0.200 | [+0.067, +0.333] |
| XLING | hit@8 | hybrid-raw+embed | 30 | +0.333 | [+0.167, +0.500] |
| XLING | hit@8 | hybrid-lc+raw+embed | 30 | +0.333 | [+0.167, +0.500] |
| XLING | mrr | summary-bm25 | 30 | +0.000 | [+0.000, +0.000] |
| XLING | mrr | raw-msg-lc | 30 | +0.167 | [+0.067, +0.300] |
| XLING | mrr | raw-msg-code | 30 | +0.167 | [+0.067, +0.300] |
| XLING | mrr | raw-exch-code | 30 | +0.167 | [+0.067, +0.300] |
| XLING | mrr | raw-exch-code-newest | 30 | +0.167 | [+0.067, +0.300] |
| XLING | mrr | raw-session-code | 30 | +0.167 | [+0.067, +0.300] |
| XLING | mrr | raw-exch-code-sum3 | 30 | +0.167 | [+0.067, +0.300] |
| XLING | mrr | raw-exch-code-k0.9b0.4 | 30 | +0.167 | [+0.067, +0.300] |
| XLING | mrr | raw+summary-exch-code | 30 | +0.167 | [+0.067, +0.300] |
| XLING | mrr | hybrid-lc+raw | 30 | +0.167 | [+0.067, +0.300] |
| XLING | mrr | embed-exch | 30 | +0.120 | [+0.021, +0.240] |
| XLING | mrr | hybrid-raw+embed | 30 | +0.265 | [+0.130, +0.417] |
| XLING | mrr | hybrid-lc+raw+embed | 30 | +0.265 | [+0.130, +0.417] |

## Abstention threshold sweep
| Method | τ | FalseHit | R@1 answered | Answered |
|---|---:|---:|---:|---:|
| lc-recall | 0.0 | 0.183 | 0.000 | 0.145 |
| lc-recall | 0.2 | 0.183 | 0.000 | 0.145 |
| lc-recall | 0.4 | 0.183 | 0.000 | 0.145 |
| lc-recall | 0.5 | 0.183 | 0.000 | 0.145 |
| lc-recall | 0.6 | 0.183 | 0.000 | 0.145 |
| lc-recall | 0.7 | 0.183 | 0.000 | 0.145 |
| lc-recall | 0.8 | 0.183 | 0.000 | 0.145 |
| lc-recall | 0.9 | 0.183 | 0.000 | 0.145 |
| lc-recall | 1.0 | 0.183 | 0.000 | 0.145 |
| summary-bm25 | 0.0 | 0.183 | 0.000 | 0.145 |
| summary-bm25 | 0.2 | 0.183 | 0.000 | 0.145 |
| summary-bm25 | 0.4 | 0.183 | 0.000 | 0.145 |
| summary-bm25 | 0.5 | 0.183 | 0.000 | 0.145 |
| summary-bm25 | 0.6 | 0.183 | 0.000 | 0.145 |
| summary-bm25 | 0.7 | 0.183 | 0.000 | 0.145 |
| summary-bm25 | 0.8 | 0.183 | 0.000 | 0.145 |
| summary-bm25 | 0.9 | 0.183 | 0.000 | 0.145 |
| summary-bm25 | 1.0 | 0.183 | 0.000 | 0.145 |
| raw-msg-lc | 0.0 | 0.667 | 0.611 | 0.903 |
| raw-msg-lc | 0.2 | 0.667 | 0.611 | 0.903 |
| raw-msg-lc | 0.4 | 0.650 | 0.608 | 0.900 |
| raw-msg-lc | 0.5 | 0.550 | 0.608 | 0.866 |
| raw-msg-lc | 0.6 | 0.550 | 0.608 | 0.858 |
| raw-msg-lc | 0.7 | 0.550 | 0.608 | 0.847 |
| raw-msg-lc | 0.8 | 0.450 | 0.595 | 0.826 |
| raw-msg-lc | 0.9 | 0.450 | 0.532 | 0.763 |
| raw-msg-lc | 1.0 | 0.450 | 0.463 | 0.695 |
| raw-msg-code | 0.0 | 0.667 | 0.724 | 0.908 |
| raw-msg-code | 0.2 | 0.667 | 0.724 | 0.908 |
| raw-msg-code | 0.4 | 0.633 | 0.724 | 0.905 |
| raw-msg-code | 0.5 | 0.533 | 0.724 | 0.871 |
| raw-msg-code | 0.6 | 0.533 | 0.724 | 0.868 |
| raw-msg-code | 0.7 | 0.533 | 0.721 | 0.853 |
| raw-msg-code | 0.8 | 0.450 | 0.705 | 0.829 |
| raw-msg-code | 0.9 | 0.450 | 0.705 | 0.829 |
| raw-msg-code | 1.0 | 0.450 | 0.574 | 0.697 |
| raw-exch-code | 0.0 | 0.667 | 0.737 | 0.908 |
| raw-exch-code | 0.2 | 0.667 | 0.737 | 0.908 |
| raw-exch-code | 0.4 | 0.667 | 0.737 | 0.908 |
| raw-exch-code | 0.5 | 0.567 | 0.737 | 0.889 |
| raw-exch-code | 0.6 | 0.567 | 0.737 | 0.889 |
| raw-exch-code | 0.7 | 0.567 | 0.734 | 0.882 |
| raw-exch-code | 0.8 | 0.450 | 0.718 | 0.855 |
| raw-exch-code | 0.9 | 0.450 | 0.718 | 0.853 |
| raw-exch-code | 1.0 | 0.450 | 0.587 | 0.721 |
| raw-exch-code-newest | 0.0 | 0.667 | 0.708 | 0.908 |
| raw-exch-code-newest | 0.2 | 0.667 | 0.708 | 0.908 |
| raw-exch-code-newest | 0.4 | 0.667 | 0.708 | 0.908 |
| raw-exch-code-newest | 0.5 | 0.567 | 0.708 | 0.889 |
| raw-exch-code-newest | 0.6 | 0.567 | 0.708 | 0.889 |
| raw-exch-code-newest | 0.7 | 0.567 | 0.705 | 0.882 |
| raw-exch-code-newest | 0.8 | 0.450 | 0.689 | 0.855 |
| raw-exch-code-newest | 0.9 | 0.450 | 0.689 | 0.853 |
| raw-exch-code-newest | 1.0 | 0.450 | 0.558 | 0.721 |
| raw-session-code | 0.0 | 0.667 | 0.684 | 0.908 |
| raw-session-code | 0.2 | 0.667 | 0.684 | 0.908 |
| raw-session-code | 0.4 | 0.667 | 0.684 | 0.908 |
| raw-session-code | 0.5 | 0.667 | 0.684 | 0.908 |
| raw-session-code | 0.6 | 0.667 | 0.684 | 0.908 |
| raw-session-code | 0.7 | 0.667 | 0.682 | 0.905 |
| raw-session-code | 0.8 | 0.667 | 0.679 | 0.903 |
| raw-session-code | 0.9 | 0.667 | 0.679 | 0.903 |
| raw-session-code | 1.0 | 0.633 | 0.639 | 0.861 |
| raw-exch-code-sum3 | 0.0 | 0.667 | 0.616 | 0.908 |
| raw-exch-code-sum3 | 0.2 | 0.667 | 0.616 | 0.908 |
| raw-exch-code-sum3 | 0.4 | 0.617 | 0.616 | 0.892 |
| raw-exch-code-sum3 | 0.5 | 0.517 | 0.616 | 0.805 |
| raw-exch-code-sum3 | 0.6 | 0.517 | 0.616 | 0.795 |
| raw-exch-code-sum3 | 0.7 | 0.517 | 0.613 | 0.776 |
| raw-exch-code-sum3 | 0.8 | 0.450 | 0.603 | 0.755 |
| raw-exch-code-sum3 | 0.9 | 0.450 | 0.603 | 0.755 |
| raw-exch-code-sum3 | 1.0 | 0.450 | 0.471 | 0.624 |
| raw-exch-code-k0.9b0.4 | 0.0 | 0.667 | 0.737 | 0.908 |
| raw-exch-code-k0.9b0.4 | 0.2 | 0.667 | 0.737 | 0.908 |
| raw-exch-code-k0.9b0.4 | 0.4 | 0.667 | 0.737 | 0.908 |
| raw-exch-code-k0.9b0.4 | 0.5 | 0.567 | 0.737 | 0.895 |
| raw-exch-code-k0.9b0.4 | 0.6 | 0.567 | 0.737 | 0.895 |
| raw-exch-code-k0.9b0.4 | 0.7 | 0.567 | 0.734 | 0.887 |
| raw-exch-code-k0.9b0.4 | 0.8 | 0.450 | 0.718 | 0.863 |
| raw-exch-code-k0.9b0.4 | 0.9 | 0.450 | 0.718 | 0.861 |
| raw-exch-code-k0.9b0.4 | 1.0 | 0.450 | 0.587 | 0.729 |
| raw+summary-exch-code | 0.0 | 0.667 | 0.737 | 0.908 |
| raw+summary-exch-code | 0.2 | 0.667 | 0.737 | 0.908 |
| raw+summary-exch-code | 0.4 | 0.667 | 0.737 | 0.908 |
| raw+summary-exch-code | 0.5 | 0.567 | 0.737 | 0.889 |
| raw+summary-exch-code | 0.6 | 0.567 | 0.737 | 0.889 |
| raw+summary-exch-code | 0.7 | 0.567 | 0.734 | 0.882 |
| raw+summary-exch-code | 0.8 | 0.450 | 0.718 | 0.855 |
| raw+summary-exch-code | 0.9 | 0.450 | 0.718 | 0.853 |
| raw+summary-exch-code | 1.0 | 0.450 | 0.587 | 0.721 |
| hybrid-lc+raw | 0.0 | 0.667 | 0.668 | 0.908 |
| hybrid-lc+raw | 0.2 | 0.667 | 0.668 | 0.908 |
| hybrid-lc+raw | 0.4 | 0.667 | 0.668 | 0.908 |
| hybrid-lc+raw | 0.5 | 0.567 | 0.668 | 0.889 |
| hybrid-lc+raw | 0.6 | 0.567 | 0.668 | 0.889 |
| hybrid-lc+raw | 0.7 | 0.567 | 0.666 | 0.882 |
| hybrid-lc+raw | 0.8 | 0.450 | 0.650 | 0.855 |
| hybrid-lc+raw | 0.9 | 0.450 | 0.650 | 0.853 |
| hybrid-lc+raw | 1.0 | 0.450 | 0.537 | 0.721 |
| embed-exch | 0.0 | 1.000 | 0.342 | 1.000 |
| embed-exch | 0.2 | 1.000 | 0.342 | 1.000 |
| embed-exch | 0.4 | 0.700 | 0.318 | 0.789 |
| embed-exch | 0.5 | 0.267 | 0.245 | 0.471 |
| embed-exch | 0.6 | 0.017 | 0.132 | 0.176 |
| embed-exch | 0.7 | 0.000 | 0.045 | 0.047 |
| embed-exch | 0.8 | 0.000 | 0.005 | 0.005 |
| embed-exch | 0.9 | 0.000 | 0.000 | 0.000 |
| embed-exch | 1.0 | 0.000 | 0.000 | 0.000 |
| hybrid-raw+embed | 0.0 | 1.000 | 0.482 | 1.000 |
| hybrid-raw+embed | 0.2 | 1.000 | 0.482 | 1.000 |
| hybrid-raw+embed | 0.4 | 0.833 | 0.479 | 0.974 |
| hybrid-raw+embed | 0.5 | 0.650 | 0.474 | 0.924 |
| hybrid-raw+embed | 0.6 | 0.567 | 0.474 | 0.897 |
| hybrid-raw+embed | 0.7 | 0.567 | 0.474 | 0.882 |
| hybrid-raw+embed | 0.8 | 0.450 | 0.468 | 0.855 |
| hybrid-raw+embed | 0.9 | 0.450 | 0.468 | 0.853 |
| hybrid-raw+embed | 1.0 | 0.450 | 0.347 | 0.721 |
| hybrid-lc+raw+embed | 0.0 | 1.000 | 0.466 | 1.000 |
| hybrid-lc+raw+embed | 0.2 | 1.000 | 0.466 | 1.000 |
| hybrid-lc+raw+embed | 0.4 | 0.833 | 0.463 | 0.974 |
| hybrid-lc+raw+embed | 0.5 | 0.650 | 0.458 | 0.924 |
| hybrid-lc+raw+embed | 0.6 | 0.567 | 0.458 | 0.897 |
| hybrid-lc+raw+embed | 0.7 | 0.567 | 0.458 | 0.882 |
| hybrid-lc+raw+embed | 0.8 | 0.450 | 0.453 | 0.855 |
| hybrid-lc+raw+embed | 0.9 | 0.450 | 0.453 | 0.853 |
| hybrid-lc+raw+embed | 1.0 | 0.450 | 0.334 | 0.721 |

## Agent-driven exploration (recall then read_thread pages) vs one raw-log call
| Type | N | Found via recall+pages | Oracle calls | Oracle bytes | Exhaustive calls | Exhaustive bytes | Raw call located | Raw call bytes |
|---|---:|---:|---:|---:|---:|---:|---:|---:|
| ERR | 60 | 0.000 | 0.00 | 0 | 0.00 | 0 | 1.000 | 2993 |
