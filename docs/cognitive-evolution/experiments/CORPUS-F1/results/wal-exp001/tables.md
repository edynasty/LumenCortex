## Corpus
- world 0: 216 sessions, 6631 messages, raw 10943900 B, summary fields 285017 B; notes 88, brief 0, final 141, resolution 140; units map[raw+summary-exch-code:5428 raw-exch-code:5212 raw-exch-code-k0.9b0.4:5212 raw-exch-code-sum3:5212 raw-msg-code:8623 raw-msg-lc:8623 raw-session-code:216 summary-bm25:216]; build ms map[raw+summary-exch-code:777.468 raw-exch-code:762.557 raw-exch-code-k0.9b0.4:762.484 raw-exch-code-sum3:751.165 raw-msg-code:780.732 raw-msg-lc:560.624 raw-session-code:735.693 summary-bm25:17.652]

## Evidence atoms also present in their session's summary fields (H1)
- ERR: 2702 atoms; verbatim in summary 6 (0.002); ≥80% of tokens in summary 54 (0.020)
- CMD: 1779 atoms; verbatim in summary 0 (0.000); ≥80% of tokens in summary 43 (0.024)

## Retrieval by query type
| Type | Method | N | R@1 | R@3 | R@8 | MRR | Ev snippet | Ev located | Latest@1 | FalseHit | Bytes | µs mean | µs p95 |
|---|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| ABSTAIN | lc-recall | 40 | – | – | – | – | – | – | – | 1.000 | 7363 | 16116 | 18017 |
| ABSTAIN | summary-bm25 | 40 | – | – | – | – | – | – | – | 1.000 | 4676 | 141 | 213 |
| ABSTAIN | raw-msg-lc | 40 | – | – | – | – | – | – | – | 1.000 | 7498 | 1594 | 3045 |
| ABSTAIN | raw-msg-code | 40 | – | – | – | – | – | – | – | 1.000 | 7548 | 1736 | 3240 |
| ABSTAIN | raw-exch-code | 40 | – | – | – | – | – | – | – | 1.000 | 8131 | 1381 | 2062 |
| ABSTAIN | raw-exch-code-newest | 40 | – | – | – | – | – | – | – | 1.000 | 8106 | 1479 | 2091 |
| ABSTAIN | raw-session-code | 40 | – | – | – | – | – | – | – | 1.000 | 4813 | 4943 | 8563 |
| ABSTAIN | raw-exch-code-sum3 | 40 | – | – | – | – | – | – | – | 1.000 | 8109 | 1512 | 2850 |
| ABSTAIN | raw-exch-code-k0.9b0.4 | 40 | – | – | – | – | – | – | – | 1.000 | 8173 | 1686 | 2700 |
| ABSTAIN | raw+summary-exch-code | 40 | – | – | – | – | – | – | – | 1.000 | 8130 | 1447 | 2158 |
| ABSTAIN | hybrid-lc+raw | 40 | – | – | – | – | – | – | – | 1.000 | 8122 | 17872 | 19470 |
| CMD | lc-recall | 40 | 0.025 | 0.100 | 0.275 | 0.085 | 0.000 | 0.000 | – | – | 8081 | 16074 | 18098 |
| CMD | summary-bm25 | 40 | 0.100 | 0.200 | 0.275 | 0.159 | 0.000 | 0.000 | – | – | 4664 | 163 | 341 |
| CMD | raw-msg-lc | 40 | 0.600 | 0.800 | 0.925 | 0.709 | 0.850 | 0.850 | – | – | 7531 | 2238 | 3666 |
| CMD | raw-msg-code | 40 | 0.625 | 0.800 | 0.975 | 0.733 | 0.900 | 0.900 | – | – | 7497 | 2234 | 3674 |
| CMD | raw-exch-code | 40 | 0.550 | 0.675 | 0.900 | 0.649 | 0.775 | 0.775 | – | – | 8357 | 1530 | 2674 |
| CMD | raw-exch-code-newest | 40 | 0.575 | 0.750 | 0.925 | 0.675 | 0.775 | 0.775 | – | – | 8344 | 1587 | 2736 |
| CMD | raw-session-code | 40 | 0.525 | 0.600 | 0.800 | 0.598 | 0.550 | 0.800 | – | – | 4910 | 5049 | 11715 |
| CMD | raw-exch-code-sum3 | 40 | 0.475 | 0.675 | 0.900 | 0.587 | 0.750 | 0.750 | – | – | 8386 | 1554 | 2842 |
| CMD | raw-exch-code-k0.9b0.4 | 40 | 0.600 | 0.725 | 0.875 | 0.680 | 0.800 | 0.800 | – | – | 8396 | 1618 | 2816 |
| CMD | raw+summary-exch-code | 40 | 0.550 | 0.675 | 0.900 | 0.648 | 0.775 | 0.775 | – | – | 8361 | 1593 | 2829 |
| CMD | hybrid-lc+raw | 40 | 0.175 | 0.475 | 0.750 | 0.352 | 0.650 | 0.650 | – | – | 8507 | 17576 | 20517 |
| ERR | lc-recall | 40 | 0.150 | 0.250 | 0.325 | 0.213 | 0.000 | 0.000 | – | – | 7442 | 16359 | 18652 |
| ERR | summary-bm25 | 40 | 0.100 | 0.225 | 0.375 | 0.180 | 0.000 | 0.000 | – | – | 4615 | 151 | 283 |
| ERR | raw-msg-lc | 40 | 0.850 | 0.975 | 1.000 | 0.913 | 0.725 | 0.950 | – | – | 7213 | 1552 | 3008 |
| ERR | raw-msg-code | 40 | 0.850 | 0.925 | 1.000 | 0.904 | 0.725 | 0.950 | – | – | 7282 | 1625 | 3731 |
| ERR | raw-exch-code | 40 | 0.850 | 0.900 | 0.950 | 0.887 | 0.675 | 0.900 | – | – | 7900 | 1250 | 2158 |
| ERR | raw-exch-code-newest | 40 | 0.675 | 0.900 | 0.925 | 0.787 | 0.650 | 0.875 | – | – | 7890 | 1339 | 2413 |
| ERR | raw-session-code | 40 | 0.800 | 0.900 | 0.925 | 0.851 | 0.650 | 0.925 | – | – | 4794 | 4966 | 8909 |
| ERR | raw-exch-code-sum3 | 40 | 0.775 | 0.950 | 0.975 | 0.859 | 0.700 | 0.925 | – | – | 7912 | 1291 | 2159 |
| ERR | raw-exch-code-k0.9b0.4 | 40 | 0.925 | 0.950 | 0.950 | 0.938 | 0.700 | 0.925 | – | – | 7978 | 1455 | 3114 |
| ERR | raw+summary-exch-code | 40 | 0.850 | 0.900 | 0.950 | 0.887 | 0.675 | 0.900 | – | – | 7922 | 1384 | 2308 |
| ERR | hybrid-lc+raw | 40 | 0.325 | 0.675 | 0.950 | 0.538 | 0.675 | 0.900 | – | – | 8199 | 17577 | 19524 |
| GOAL | lc-recall | 17 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | – | – | 6227 | 15798 | 16720 |
| GOAL | summary-bm25 | 17 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | – | – | 4234 | 107 | 196 |
| GOAL | raw-msg-lc | 17 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | – | – | 6530 | 833 | 1746 |
| GOAL | raw-msg-code | 17 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | – | – | 6548 | 879 | 1936 |
| GOAL | raw-exch-code | 17 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | – | – | 6858 | 682 | 1252 |
| GOAL | raw-exch-code-newest | 17 | 0.941 | 1.000 | 1.000 | 0.961 | – | – | – | – | 7105 | 748 | 1400 |
| GOAL | raw-session-code | 17 | 0.941 | 0.941 | 1.000 | 0.953 | – | – | – | – | 4667 | 3207 | 5410 |
| GOAL | raw-exch-code-sum3 | 17 | 0.882 | 0.941 | 0.941 | 0.902 | – | – | – | – | 7279 | 791 | 1493 |
| GOAL | raw-exch-code-k0.9b0.4 | 17 | 0.941 | 1.000 | 1.000 | 0.971 | – | – | – | – | 6978 | 823 | 1526 |
| GOAL | raw+summary-exch-code | 17 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | – | – | 6878 | 748 | 1274 |
| GOAL | hybrid-lc+raw | 17 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | – | – | 7209 | 16957 | 20652 |
| NOTE | lc-recall | 40 | 0.950 | 1.000 | 1.000 | 0.975 | 1.000 | 1.000 | – | – | 8783 | 16115 | 17835 |
| NOTE | summary-bm25 | 40 | 0.900 | 0.950 | 1.000 | 0.938 | 0.825 | 1.000 | – | – | 4715 | 292 | 653 |
| NOTE | raw-msg-lc | 40 | 0.900 | 0.975 | 1.000 | 0.935 | 0.875 | 0.950 | – | – | 7969 | 1475 | 2532 |
| NOTE | raw-msg-code | 40 | 0.975 | 0.975 | 1.000 | 0.981 | 0.875 | 0.950 | – | – | 7931 | 1476 | 2440 |
| NOTE | raw-exch-code | 40 | 0.975 | 0.975 | 1.000 | 0.980 | 0.900 | 0.975 | – | – | 8073 | 1134 | 1954 |
| NOTE | raw-exch-code-newest | 40 | 0.900 | 0.975 | 1.000 | 0.937 | 0.900 | 0.975 | – | – | 8073 | 1146 | 1930 |
| NOTE | raw-session-code | 40 | 0.850 | 0.975 | 0.975 | 0.912 | 0.200 | 0.975 | – | – | 4803 | 4959 | 10253 |
| NOTE | raw-exch-code-sum3 | 40 | 0.950 | 1.000 | 1.000 | 0.975 | 0.900 | 0.975 | – | – | 8098 | 1152 | 1960 |
| NOTE | raw-exch-code-k0.9b0.4 | 40 | 0.975 | 0.975 | 1.000 | 0.980 | 0.900 | 0.975 | – | – | 8084 | 1248 | 2211 |
| NOTE | raw+summary-exch-code | 40 | 0.975 | 0.975 | 1.000 | 0.980 | 0.950 | 0.975 | – | – | 8039 | 1274 | 2139 |
| NOTE | hybrid-lc+raw | 40 | 0.950 | 1.000 | 1.000 | 0.975 | 1.000 | 1.000 | – | – | 9160 | 18387 | 28649 |

## Raw-evidence queries split by summary coverage
| Type | Method | N | R@1 | R@3 | R@8 | MRR | Ev snippet | Ev located | Latest@1 | FalseHit | Bytes | µs mean | µs p95 |
|---|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| CMD/covered=false | lc-recall | 39 | 0.026 | 0.103 | 0.256 | 0.084 | 0.000 | 0.000 | – | – | 8042 | 16061 | 18098 |
| CMD/covered=false | summary-bm25 | 39 | 0.103 | 0.205 | 0.256 | 0.158 | 0.000 | 0.000 | – | – | 4657 | 159 | 341 |
| CMD/covered=false | raw-msg-lc | 39 | 0.590 | 0.795 | 0.923 | 0.701 | 0.846 | 0.846 | – | – | 7512 | 2217 | 3666 |
| CMD/covered=false | raw-msg-code | 39 | 0.615 | 0.795 | 0.974 | 0.726 | 0.897 | 0.897 | – | – | 7478 | 2208 | 3674 |
| CMD/covered=false | raw-exch-code | 39 | 0.538 | 0.667 | 0.897 | 0.640 | 0.769 | 0.769 | – | – | 8350 | 1510 | 2674 |
| CMD/covered=false | raw-exch-code-newest | 39 | 0.564 | 0.744 | 0.923 | 0.667 | 0.769 | 0.769 | – | – | 8337 | 1566 | 2736 |
| CMD/covered=false | raw-session-code | 39 | 0.513 | 0.590 | 0.795 | 0.588 | 0.564 | 0.795 | – | – | 4902 | 5013 | 11715 |
| CMD/covered=false | raw-exch-code-sum3 | 39 | 0.462 | 0.667 | 0.897 | 0.577 | 0.744 | 0.744 | – | – | 8380 | 1534 | 2842 |
| CMD/covered=false | raw-exch-code-k0.9b0.4 | 39 | 0.590 | 0.718 | 0.872 | 0.672 | 0.795 | 0.795 | – | – | 8391 | 1597 | 2816 |
| CMD/covered=false | raw+summary-exch-code | 39 | 0.538 | 0.667 | 0.897 | 0.639 | 0.769 | 0.769 | – | – | 8355 | 1572 | 2829 |
| CMD/covered=false | hybrid-lc+raw | 39 | 0.179 | 0.487 | 0.744 | 0.356 | 0.641 | 0.641 | – | – | 8477 | 17537 | 20517 |
| CMD/covered=true | lc-recall | 1 | 0.000 | 0.000 | 1.000 | 0.125 | 0.000 | 0.000 | – | – | 9582 | 16591 | 16591 |
| CMD/covered=true | summary-bm25 | 1 | 0.000 | 0.000 | 1.000 | 0.200 | 0.000 | 0.000 | – | – | 4929 | 321 | 321 |
| CMD/covered=true | raw-msg-lc | 1 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | 8276 | 3072 | 3072 |
| CMD/covered=true | raw-msg-code | 1 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | 8235 | 3235 | 3235 |
| CMD/covered=true | raw-exch-code | 1 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | 8637 | 2297 | 2297 |
| CMD/covered=true | raw-exch-code-newest | 1 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | 8637 | 2423 | 2423 |
| CMD/covered=true | raw-session-code | 1 | 1.000 | 1.000 | 1.000 | 1.000 | 0.000 | 1.000 | – | – | 5230 | 6457 | 6457 |
| CMD/covered=true | raw-exch-code-sum3 | 1 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | 8615 | 2318 | 2318 |
| CMD/covered=true | raw-exch-code-k0.9b0.4 | 1 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | 8614 | 2409 | 2409 |
| CMD/covered=true | raw+summary-exch-code | 1 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | 8577 | 2423 | 2423 |
| CMD/covered=true | hybrid-lc+raw | 1 | 0.000 | 0.000 | 1.000 | 0.200 | 1.000 | 1.000 | – | – | 9678 | 19091 | 19091 |
| ERR/covered=false | lc-recall | 37 | 0.081 | 0.189 | 0.270 | 0.150 | 0.000 | 0.000 | – | – | 7355 | 16362 | 18652 |
| ERR/covered=false | summary-bm25 | 37 | 0.027 | 0.162 | 0.324 | 0.113 | 0.000 | 0.000 | – | – | 4609 | 147 | 230 |
| ERR/covered=false | raw-msg-lc | 37 | 0.838 | 0.973 | 1.000 | 0.906 | 0.703 | 0.946 | – | – | 7235 | 1556 | 3008 |
| ERR/covered=false | raw-msg-code | 37 | 0.838 | 0.919 | 1.000 | 0.896 | 0.703 | 0.946 | – | – | 7300 | 1625 | 3731 |
| ERR/covered=false | raw-exch-code | 37 | 0.838 | 0.892 | 0.946 | 0.878 | 0.649 | 0.892 | – | – | 7902 | 1245 | 2036 |
| ERR/covered=false | raw-exch-code-newest | 37 | 0.676 | 0.892 | 0.919 | 0.784 | 0.622 | 0.865 | – | – | 7892 | 1306 | 2264 |
| ERR/covered=false | raw-session-code | 37 | 0.784 | 0.892 | 0.919 | 0.839 | 0.622 | 0.919 | – | – | 4789 | 5051 | 8909 |
| ERR/covered=false | raw-exch-code-sum3 | 37 | 0.757 | 0.946 | 0.973 | 0.848 | 0.676 | 0.919 | – | – | 7915 | 1291 | 2159 |
| ERR/covered=false | raw-exch-code-k0.9b0.4 | 37 | 0.946 | 0.946 | 0.946 | 0.946 | 0.676 | 0.919 | – | – | 7990 | 1460 | 3114 |
| ERR/covered=false | raw+summary-exch-code | 37 | 0.838 | 0.892 | 0.946 | 0.878 | 0.649 | 0.892 | – | – | 7927 | 1382 | 2308 |
| ERR/covered=false | hybrid-lc+raw | 37 | 0.270 | 0.649 | 0.946 | 0.500 | 0.649 | 0.892 | – | – | 8176 | 17518 | 19524 |
| ERR/covered=true | lc-recall | 3 | 1.000 | 1.000 | 1.000 | 1.000 | 0.000 | 0.000 | – | – | 8508 | 16320 | 17148 |
| ERR/covered=true | summary-bm25 | 3 | 1.000 | 1.000 | 1.000 | 1.000 | 0.000 | 0.000 | – | – | 4692 | 201 | 283 |
| ERR/covered=true | raw-msg-lc | 3 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | 6940 | 1504 | 2305 |
| ERR/covered=true | raw-msg-code | 3 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | 7053 | 1621 | 2505 |
| ERR/covered=true | raw-exch-code | 3 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | 7870 | 1310 | 2187 |
| ERR/covered=true | raw-exch-code-newest | 3 | 0.667 | 1.000 | 1.000 | 0.833 | 1.000 | 1.000 | – | – | 7870 | 1754 | 2685 |
| ERR/covered=true | raw-session-code | 3 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | 4846 | 3911 | 5185 |
| ERR/covered=true | raw-exch-code-sum3 | 3 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | 7875 | 1288 | 2102 |
| ERR/covered=true | raw-exch-code-k0.9b0.4 | 3 | 0.667 | 1.000 | 1.000 | 0.833 | 1.000 | 1.000 | – | – | 7821 | 1389 | 2256 |
| ERR/covered=true | raw+summary-exch-code | 3 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | 7862 | 1403 | 2156 |
| ERR/covered=true | hybrid-lc+raw | 3 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | 8480 | 18304 | 19169 |

## Paired bootstrap against lc-recall (2000 resamples)
| Type | Metric | Method | N | Δ vs baseline | 95% CI |
|---|---|---|---:|---:|---|
| ABSTAIN | falseHit | summary-bm25 | 40 | +0.000 | [+0.000, +0.000] |
| ABSTAIN | falseHit | raw-msg-lc | 40 | +0.000 | [+0.000, +0.000] |
| ABSTAIN | falseHit | raw-msg-code | 40 | +0.000 | [+0.000, +0.000] |
| ABSTAIN | falseHit | raw-exch-code | 40 | +0.000 | [+0.000, +0.000] |
| ABSTAIN | falseHit | raw-exch-code-newest | 40 | +0.000 | [+0.000, +0.000] |
| ABSTAIN | falseHit | raw-session-code | 40 | +0.000 | [+0.000, +0.000] |
| ABSTAIN | falseHit | raw-exch-code-sum3 | 40 | +0.000 | [+0.000, +0.000] |
| ABSTAIN | falseHit | raw-exch-code-k0.9b0.4 | 40 | +0.000 | [+0.000, +0.000] |
| ABSTAIN | falseHit | raw+summary-exch-code | 40 | +0.000 | [+0.000, +0.000] |
| ABSTAIN | falseHit | hybrid-lc+raw | 40 | +0.000 | [+0.000, +0.000] |
| CMD | hit@8 | summary-bm25 | 40 | +0.000 | [-0.075, +0.075] |
| CMD | hit@8 | raw-msg-lc | 40 | +0.650 | [+0.500, +0.800] |
| CMD | hit@8 | raw-msg-code | 40 | +0.700 | [+0.550, +0.825] |
| CMD | hit@8 | raw-exch-code | 40 | +0.625 | [+0.475, +0.775] |
| CMD | hit@8 | raw-exch-code-newest | 40 | +0.650 | [+0.500, +0.800] |
| CMD | hit@8 | raw-session-code | 40 | +0.525 | [+0.375, +0.675] |
| CMD | hit@8 | raw-exch-code-sum3 | 40 | +0.625 | [+0.475, +0.775] |
| CMD | hit@8 | raw-exch-code-k0.9b0.4 | 40 | +0.600 | [+0.450, +0.750] |
| CMD | hit@8 | raw+summary-exch-code | 40 | +0.625 | [+0.475, +0.775] |
| CMD | hit@8 | hybrid-lc+raw | 40 | +0.475 | [+0.300, +0.650] |
| CMD | mrr | summary-bm25 | 40 | +0.074 | [+0.011, +0.151] |
| CMD | mrr | raw-msg-lc | 40 | +0.624 | [+0.514, +0.739] |
| CMD | mrr | raw-msg-code | 40 | +0.648 | [+0.528, +0.768] |
| CMD | mrr | raw-exch-code | 40 | +0.565 | [+0.438, +0.692] |
| CMD | mrr | raw-exch-code-newest | 40 | +0.591 | [+0.464, +0.721] |
| CMD | mrr | raw-session-code | 40 | +0.513 | [+0.391, +0.646] |
| CMD | mrr | raw-exch-code-sum3 | 40 | +0.503 | [+0.381, +0.632] |
| CMD | mrr | raw-exch-code-k0.9b0.4 | 40 | +0.595 | [+0.466, +0.720] |
| CMD | mrr | raw+summary-exch-code | 40 | +0.564 | [+0.438, +0.692] |
| CMD | mrr | hybrid-lc+raw | 40 | +0.268 | [+0.181, +0.357] |
| ERR | hit@8 | summary-bm25 | 40 | +0.050 | [-0.050, +0.150] |
| ERR | hit@8 | raw-msg-lc | 40 | +0.675 | [+0.525, +0.800] |
| ERR | hit@8 | raw-msg-code | 40 | +0.675 | [+0.525, +0.800] |
| ERR | hit@8 | raw-exch-code | 40 | +0.625 | [+0.475, +0.775] |
| ERR | hit@8 | raw-exch-code-newest | 40 | +0.600 | [+0.450, +0.750] |
| ERR | hit@8 | raw-session-code | 40 | +0.600 | [+0.450, +0.750] |
| ERR | hit@8 | raw-exch-code-sum3 | 40 | +0.650 | [+0.500, +0.800] |
| ERR | hit@8 | raw-exch-code-k0.9b0.4 | 40 | +0.625 | [+0.475, +0.775] |
| ERR | hit@8 | raw+summary-exch-code | 40 | +0.625 | [+0.475, +0.775] |
| ERR | hit@8 | hybrid-lc+raw | 40 | +0.625 | [+0.475, +0.775] |
| ERR | mrr | summary-bm25 | 40 | -0.034 | [-0.085, +0.013] |
| ERR | mrr | raw-msg-lc | 40 | +0.700 | [+0.583, +0.817] |
| ERR | mrr | raw-msg-code | 40 | +0.690 | [+0.570, +0.810] |
| ERR | mrr | raw-exch-code | 40 | +0.674 | [+0.544, +0.801] |
| ERR | mrr | raw-exch-code-newest | 40 | +0.574 | [+0.433, +0.715] |
| ERR | mrr | raw-session-code | 40 | +0.637 | [+0.495, +0.780] |
| ERR | mrr | raw-exch-code-sum3 | 40 | +0.646 | [+0.510, +0.778] |
| ERR | mrr | raw-exch-code-k0.9b0.4 | 40 | +0.724 | [+0.581, +0.853] |
| ERR | mrr | raw+summary-exch-code | 40 | +0.674 | [+0.544, +0.801] |
| ERR | mrr | hybrid-lc+raw | 40 | +0.324 | [+0.244, +0.411] |
| GOAL | hit@8 | summary-bm25 | 17 | +0.000 | [+0.000, +0.000] |
| GOAL | hit@8 | raw-msg-lc | 17 | +0.000 | [+0.000, +0.000] |
| GOAL | hit@8 | raw-msg-code | 17 | +0.000 | [+0.000, +0.000] |
| GOAL | hit@8 | raw-exch-code | 17 | +0.000 | [+0.000, +0.000] |
| GOAL | hit@8 | raw-exch-code-newest | 17 | +0.000 | [+0.000, +0.000] |
| GOAL | hit@8 | raw-session-code | 17 | +0.000 | [+0.000, +0.000] |
| GOAL | hit@8 | raw-exch-code-sum3 | 17 | -0.059 | [-0.176, +0.000] |
| GOAL | hit@8 | raw-exch-code-k0.9b0.4 | 17 | +0.000 | [+0.000, +0.000] |
| GOAL | hit@8 | raw+summary-exch-code | 17 | +0.000 | [+0.000, +0.000] |
| GOAL | hit@8 | hybrid-lc+raw | 17 | +0.000 | [+0.000, +0.000] |
| GOAL | mrr | summary-bm25 | 17 | +0.000 | [+0.000, +0.000] |
| GOAL | mrr | raw-msg-lc | 17 | +0.000 | [+0.000, +0.000] |
| GOAL | mrr | raw-msg-code | 17 | +0.000 | [+0.000, +0.000] |
| GOAL | mrr | raw-exch-code | 17 | +0.000 | [+0.000, +0.000] |
| GOAL | mrr | raw-exch-code-newest | 17 | -0.039 | [-0.118, +0.000] |
| GOAL | mrr | raw-session-code | 17 | -0.047 | [-0.141, +0.000] |
| GOAL | mrr | raw-exch-code-sum3 | 17 | -0.098 | [-0.255, +0.000] |
| GOAL | mrr | raw-exch-code-k0.9b0.4 | 17 | -0.029 | [-0.088, +0.000] |
| GOAL | mrr | raw+summary-exch-code | 17 | +0.000 | [+0.000, +0.000] |
| GOAL | mrr | hybrid-lc+raw | 17 | +0.000 | [+0.000, +0.000] |
| NOTE | hit@8 | summary-bm25 | 40 | +0.000 | [+0.000, +0.000] |
| NOTE | hit@8 | raw-msg-lc | 40 | +0.000 | [+0.000, +0.000] |
| NOTE | hit@8 | raw-msg-code | 40 | +0.000 | [+0.000, +0.000] |
| NOTE | hit@8 | raw-exch-code | 40 | +0.000 | [+0.000, +0.000] |
| NOTE | hit@8 | raw-exch-code-newest | 40 | +0.000 | [+0.000, +0.000] |
| NOTE | hit@8 | raw-session-code | 40 | -0.025 | [-0.075, +0.000] |
| NOTE | hit@8 | raw-exch-code-sum3 | 40 | +0.000 | [+0.000, +0.000] |
| NOTE | hit@8 | raw-exch-code-k0.9b0.4 | 40 | +0.000 | [+0.000, +0.000] |
| NOTE | hit@8 | raw+summary-exch-code | 40 | +0.000 | [+0.000, +0.000] |
| NOTE | hit@8 | hybrid-lc+raw | 40 | +0.000 | [+0.000, +0.000] |
| NOTE | mrr | summary-bm25 | 40 | -0.037 | [-0.113, +0.031] |
| NOTE | mrr | raw-msg-lc | 40 | -0.040 | [-0.096, +0.000] |
| NOTE | mrr | raw-msg-code | 40 | +0.006 | [-0.050, +0.050] |
| NOTE | mrr | raw-exch-code | 40 | +0.005 | [-0.055, +0.050] |
| NOTE | mrr | raw-exch-code-newest | 40 | -0.038 | [-0.106, +0.016] |
| NOTE | mrr | raw-session-code | 40 | -0.062 | [-0.150, +0.013] |
| NOTE | mrr | raw-exch-code-sum3 | 40 | +0.000 | [-0.050, +0.050] |
| NOTE | mrr | raw-exch-code-k0.9b0.4 | 40 | +0.005 | [-0.055, +0.050] |
| NOTE | mrr | raw+summary-exch-code | 40 | +0.005 | [-0.055, +0.050] |
| NOTE | mrr | hybrid-lc+raw | 40 | +0.000 | [-0.037, +0.037] |

## Abstention threshold sweep
| Method | τ | FalseHit | R@1 answered | Answered |
|---|---:|---:|---:|---:|
| lc-recall | 0.0 | 1.000 | 0.453 | 1.000 |
| lc-recall | 0.2 | 1.000 | 0.453 | 1.000 |
| lc-recall | 0.4 | 1.000 | 0.453 | 1.000 |
| lc-recall | 0.5 | 1.000 | 0.453 | 1.000 |
| lc-recall | 0.6 | 1.000 | 0.453 | 1.000 |
| lc-recall | 0.7 | 1.000 | 0.453 | 1.000 |
| lc-recall | 0.8 | 1.000 | 0.453 | 1.000 |
| lc-recall | 0.9 | 1.000 | 0.453 | 1.000 |
| lc-recall | 1.0 | 1.000 | 0.453 | 1.000 |
| summary-bm25 | 0.0 | 1.000 | 0.445 | 1.000 |
| summary-bm25 | 0.2 | 1.000 | 0.445 | 1.000 |
| summary-bm25 | 0.4 | 0.775 | 0.445 | 0.912 |
| summary-bm25 | 0.5 | 0.625 | 0.438 | 0.774 |
| summary-bm25 | 0.6 | 0.350 | 0.431 | 0.664 |
| summary-bm25 | 0.7 | 0.250 | 0.423 | 0.569 |
| summary-bm25 | 0.8 | 0.150 | 0.416 | 0.504 |
| summary-bm25 | 0.9 | 0.100 | 0.387 | 0.445 |
| summary-bm25 | 1.0 | 0.100 | 0.380 | 0.423 |
| raw-msg-lc | 0.0 | 1.000 | 0.810 | 1.000 |
| raw-msg-lc | 0.2 | 1.000 | 0.810 | 1.000 |
| raw-msg-lc | 0.4 | 0.900 | 0.810 | 1.000 |
| raw-msg-lc | 0.5 | 0.750 | 0.810 | 1.000 |
| raw-msg-lc | 0.6 | 0.625 | 0.810 | 1.000 |
| raw-msg-lc | 0.7 | 0.525 | 0.810 | 1.000 |
| raw-msg-lc | 0.8 | 0.350 | 0.810 | 0.993 |
| raw-msg-lc | 0.9 | 0.225 | 0.774 | 0.942 |
| raw-msg-lc | 1.0 | 0.225 | 0.759 | 0.898 |
| raw-msg-code | 0.0 | 1.000 | 0.839 | 1.000 |
| raw-msg-code | 0.2 | 1.000 | 0.839 | 1.000 |
| raw-msg-code | 0.4 | 0.900 | 0.839 | 1.000 |
| raw-msg-code | 0.5 | 0.750 | 0.839 | 1.000 |
| raw-msg-code | 0.6 | 0.575 | 0.839 | 1.000 |
| raw-msg-code | 0.7 | 0.375 | 0.839 | 1.000 |
| raw-msg-code | 0.8 | 0.250 | 0.839 | 1.000 |
| raw-msg-code | 0.9 | 0.175 | 0.810 | 0.949 |
| raw-msg-code | 1.0 | 0.175 | 0.788 | 0.898 |
| raw-exch-code | 0.0 | 1.000 | 0.818 | 1.000 |
| raw-exch-code | 0.2 | 1.000 | 0.818 | 1.000 |
| raw-exch-code | 0.4 | 0.900 | 0.818 | 1.000 |
| raw-exch-code | 0.5 | 0.825 | 0.818 | 1.000 |
| raw-exch-code | 0.6 | 0.650 | 0.818 | 1.000 |
| raw-exch-code | 0.7 | 0.425 | 0.818 | 1.000 |
| raw-exch-code | 0.8 | 0.350 | 0.818 | 0.978 |
| raw-exch-code | 0.9 | 0.275 | 0.796 | 0.942 |
| raw-exch-code | 1.0 | 0.250 | 0.774 | 0.891 |
| raw-exch-code-newest | 0.0 | 1.000 | 0.745 | 1.000 |
| raw-exch-code-newest | 0.2 | 1.000 | 0.745 | 1.000 |
| raw-exch-code-newest | 0.4 | 0.900 | 0.745 | 1.000 |
| raw-exch-code-newest | 0.5 | 0.825 | 0.745 | 1.000 |
| raw-exch-code-newest | 0.6 | 0.650 | 0.745 | 1.000 |
| raw-exch-code-newest | 0.7 | 0.425 | 0.745 | 1.000 |
| raw-exch-code-newest | 0.8 | 0.350 | 0.745 | 0.978 |
| raw-exch-code-newest | 0.9 | 0.275 | 0.723 | 0.942 |
| raw-exch-code-newest | 1.0 | 0.250 | 0.701 | 0.891 |
| raw-session-code | 0.0 | 1.000 | 0.752 | 1.000 |
| raw-session-code | 0.2 | 1.000 | 0.752 | 1.000 |
| raw-session-code | 0.4 | 1.000 | 0.752 | 1.000 |
| raw-session-code | 0.5 | 0.950 | 0.752 | 1.000 |
| raw-session-code | 0.6 | 0.875 | 0.752 | 1.000 |
| raw-session-code | 0.7 | 0.800 | 0.752 | 0.993 |
| raw-session-code | 0.8 | 0.725 | 0.752 | 0.993 |
| raw-session-code | 0.9 | 0.650 | 0.737 | 0.978 |
| raw-session-code | 1.0 | 0.625 | 0.730 | 0.971 |
| raw-exch-code-sum3 | 0.0 | 1.000 | 0.752 | 1.000 |
| raw-exch-code-sum3 | 0.2 | 1.000 | 0.752 | 1.000 |
| raw-exch-code-sum3 | 0.4 | 0.800 | 0.752 | 1.000 |
| raw-exch-code-sum3 | 0.5 | 0.775 | 0.752 | 1.000 |
| raw-exch-code-sum3 | 0.6 | 0.650 | 0.752 | 1.000 |
| raw-exch-code-sum3 | 0.7 | 0.450 | 0.752 | 0.993 |
| raw-exch-code-sum3 | 0.8 | 0.375 | 0.752 | 0.934 |
| raw-exch-code-sum3 | 0.9 | 0.300 | 0.730 | 0.876 |
| raw-exch-code-sum3 | 1.0 | 0.300 | 0.693 | 0.796 |
| raw-exch-code-k0.9b0.4 | 0.0 | 1.000 | 0.847 | 1.000 |
| raw-exch-code-k0.9b0.4 | 0.2 | 1.000 | 0.847 | 1.000 |
| raw-exch-code-k0.9b0.4 | 0.4 | 0.975 | 0.847 | 1.000 |
| raw-exch-code-k0.9b0.4 | 0.5 | 0.875 | 0.847 | 1.000 |
| raw-exch-code-k0.9b0.4 | 0.6 | 0.750 | 0.847 | 1.000 |
| raw-exch-code-k0.9b0.4 | 0.7 | 0.675 | 0.847 | 1.000 |
| raw-exch-code-k0.9b0.4 | 0.8 | 0.550 | 0.847 | 1.000 |
| raw-exch-code-k0.9b0.4 | 0.9 | 0.450 | 0.825 | 0.978 |
| raw-exch-code-k0.9b0.4 | 1.0 | 0.425 | 0.803 | 0.934 |
| raw+summary-exch-code | 0.0 | 1.000 | 0.818 | 1.000 |
| raw+summary-exch-code | 0.2 | 1.000 | 0.818 | 1.000 |
| raw+summary-exch-code | 0.4 | 0.900 | 0.818 | 1.000 |
| raw+summary-exch-code | 0.5 | 0.825 | 0.818 | 1.000 |
| raw+summary-exch-code | 0.6 | 0.650 | 0.818 | 1.000 |
| raw+summary-exch-code | 0.7 | 0.425 | 0.818 | 1.000 |
| raw+summary-exch-code | 0.8 | 0.375 | 0.818 | 0.978 |
| raw+summary-exch-code | 0.9 | 0.275 | 0.796 | 0.942 |
| raw+summary-exch-code | 1.0 | 0.250 | 0.774 | 0.891 |
| hybrid-lc+raw | 0.0 | 1.000 | 0.547 | 1.000 |
| hybrid-lc+raw | 0.2 | 1.000 | 0.547 | 1.000 |
| hybrid-lc+raw | 0.4 | 0.900 | 0.547 | 1.000 |
| hybrid-lc+raw | 0.5 | 0.825 | 0.547 | 1.000 |
| hybrid-lc+raw | 0.6 | 0.650 | 0.547 | 1.000 |
| hybrid-lc+raw | 0.7 | 0.425 | 0.547 | 1.000 |
| hybrid-lc+raw | 0.8 | 0.350 | 0.547 | 0.978 |
| hybrid-lc+raw | 0.9 | 0.275 | 0.526 | 0.942 |
| hybrid-lc+raw | 1.0 | 0.250 | 0.504 | 0.891 |

## Agent-driven exploration (recall then read_thread pages) vs one raw-log call
| Type | N | Found via recall+pages | Oracle calls | Oracle bytes | Exhaustive calls | Exhaustive bytes | Raw call located | Raw call bytes |
|---|---:|---:|---:|---:|---:|---:|---:|---:|
| ERR | 40 | 0.175 | 3.14 | 72592 | 9.71 | 252314 | 0.900 | 7900 |
| CMD | 40 | 0.275 | 3.00 | 64794 | 14.09 | 365948 | 0.775 | 8357 |
| NOTE | 40 | 1.000 | 2.12 | 43398 | 2.23 | 46221 | 0.975 | 8073 |
