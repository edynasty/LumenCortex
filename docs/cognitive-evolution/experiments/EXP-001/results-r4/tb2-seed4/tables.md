## Corpus
- world 0: 212 sessions, 6569 messages, raw 10863433 B, summary fields 282191 B; notes 88, brief 0, final 141, resolution 138; units map[raw+summary-exch-code:5372 raw-exch-code:5160 raw-exch-code-k0.9b0.4:5160 raw-exch-code-sum3:5160 raw-msg-code:8548 raw-msg-lc:8548 raw-session-code:212 summary-bm25:212]; build ms map[raw+summary-exch-code:838.782 raw-exch-code:1146.399 raw-exch-code-k0.9b0.4:801.071 raw-exch-code-sum3:807.372 raw-msg-code:917.039 raw-msg-lc:608.049 raw-session-code:797.91 summary-bm25:19.34]

## Evidence atoms also present in their session's summary fields (H1)
- ERR: 2698 atoms; verbatim in summary 6 (0.002); ≥80% of tokens in summary 54 (0.020)
- CMD: 1767 atoms; verbatim in summary 0 (0.000); ≥80% of tokens in summary 43 (0.024)

## Retrieval by query type
| Type | Method | N | R@1 | R@3 | R@8 | MRR | Ev snippet | Ev located | Latest@1 | FalseHit | Bytes | µs mean | µs p95 |
|---|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| ABSTAIN | lc-recall | 40 | – | – | – | – | – | – | – | 1.000 | 6969 | 32622 | 106435 |
| ABSTAIN | summary-bm25 | 40 | – | – | – | – | – | – | – | 1.000 | 4693 | 417 | 1407 |
| ABSTAIN | raw-msg-lc | 40 | – | – | – | – | – | – | – | 1.000 | 7580 | 2432 | 5948 |
| ABSTAIN | raw-msg-code | 40 | – | – | – | – | – | – | – | 1.000 | 7632 | 1790 | 3957 |
| ABSTAIN | raw-exch-code | 40 | – | – | – | – | – | – | – | 1.000 | 8092 | 1406 | 2284 |
| ABSTAIN | raw-exch-code-newest | 40 | – | – | – | – | – | – | – | 1.000 | 8061 | 2095 | 5580 |
| ABSTAIN | raw-session-code | 40 | – | – | – | – | – | – | – | 1.000 | 4809 | 5702 | 7852 |
| ABSTAIN | raw-exch-code-sum3 | 40 | – | – | – | – | – | – | – | 1.000 | 8118 | 1481 | 3276 |
| ABSTAIN | raw-exch-code-k0.9b0.4 | 40 | – | – | – | – | – | – | – | 1.000 | 8132 | 2014 | 3851 |
| ABSTAIN | raw+summary-exch-code | 40 | – | – | – | – | – | – | – | 1.000 | 8110 | 3603 | 12755 |
| ABSTAIN | hybrid-lc+raw | 40 | – | – | – | – | – | – | – | 1.000 | 7855 | 20802 | 36411 |
| CMD | lc-recall | 40 | 0.075 | 0.200 | 0.350 | 0.166 | 0.000 | 0.000 | – | – | 7795 | 16803 | 19622 |
| CMD | summary-bm25 | 40 | 0.025 | 0.175 | 0.300 | 0.117 | 0.000 | 0.000 | – | – | 4690 | 631 | 2272 |
| CMD | raw-msg-lc | 40 | 0.475 | 0.850 | 0.925 | 0.638 | 0.775 | 0.775 | – | – | 7357 | 3099 | 6988 |
| CMD | raw-msg-code | 40 | 0.575 | 0.800 | 0.925 | 0.698 | 0.800 | 0.800 | – | – | 7327 | 3159 | 5317 |
| CMD | raw-exch-code | 40 | 0.500 | 0.650 | 0.850 | 0.611 | 0.700 | 0.700 | – | – | 8360 | 1806 | 2676 |
| CMD | raw-exch-code-newest | 40 | 0.425 | 0.600 | 0.825 | 0.546 | 0.675 | 0.675 | – | – | 8352 | 1880 | 3055 |
| CMD | raw-session-code | 40 | 0.400 | 0.675 | 0.900 | 0.560 | 0.575 | 0.900 | – | – | 4910 | 6495 | 16068 |
| CMD | raw-exch-code-sum3 | 40 | 0.425 | 0.650 | 0.875 | 0.555 | 0.700 | 0.700 | – | – | 8395 | 2000 | 3266 |
| CMD | raw-exch-code-k0.9b0.4 | 40 | 0.450 | 0.700 | 0.925 | 0.607 | 0.825 | 0.825 | – | – | 8370 | 1949 | 2975 |
| CMD | raw+summary-exch-code | 40 | 0.500 | 0.650 | 0.850 | 0.612 | 0.700 | 0.700 | – | – | 8380 | 2199 | 4038 |
| CMD | hybrid-lc+raw | 40 | 0.225 | 0.500 | 0.800 | 0.404 | 0.675 | 0.675 | – | – | 8572 | 24156 | 42325 |
| ERR | lc-recall | 40 | 0.275 | 0.325 | 0.500 | 0.336 | 0.000 | 0.000 | – | – | 8040 | 22365 | 49347 |
| ERR | summary-bm25 | 40 | 0.225 | 0.400 | 0.525 | 0.326 | 0.025 | 0.025 | – | – | 4622 | 296 | 769 |
| ERR | raw-msg-lc | 40 | 0.875 | 0.975 | 1.000 | 0.925 | 0.600 | 0.950 | – | – | 7559 | 5470 | 16455 |
| ERR | raw-msg-code | 40 | 0.900 | 0.975 | 0.975 | 0.933 | 0.600 | 0.950 | – | – | 7547 | 1989 | 3759 |
| ERR | raw-exch-code | 40 | 0.900 | 0.975 | 0.975 | 0.933 | 0.575 | 0.925 | – | – | 7966 | 1976 | 4202 |
| ERR | raw-exch-code-newest | 40 | 0.825 | 0.900 | 1.000 | 0.880 | 0.600 | 0.950 | – | – | 7970 | 1835 | 3658 |
| ERR | raw-session-code | 40 | 0.825 | 0.900 | 0.925 | 0.865 | 0.525 | 0.925 | – | – | 4691 | 5639 | 13335 |
| ERR | raw-exch-code-sum3 | 40 | 0.775 | 0.975 | 0.975 | 0.863 | 0.575 | 0.925 | – | – | 7964 | 1879 | 3710 |
| ERR | raw-exch-code-k0.9b0.4 | 40 | 0.850 | 0.975 | 0.975 | 0.904 | 0.575 | 0.925 | – | – | 8012 | 1795 | 3942 |
| ERR | raw+summary-exch-code | 40 | 0.900 | 0.975 | 0.975 | 0.933 | 0.575 | 0.925 | – | – | 7961 | 2124 | 4646 |
| ERR | hybrid-lc+raw | 40 | 0.450 | 0.800 | 0.975 | 0.643 | 0.575 | 0.925 | – | – | 8562 | 54113 | 237354 |
| GOAL | lc-recall | 16 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | – | – | 6325 | 16443 | 18424 |
| GOAL | summary-bm25 | 16 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | – | – | 4178 | 376 | 2110 |
| GOAL | raw-msg-lc | 16 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | – | – | 6366 | 1829 | 4954 |
| GOAL | raw-msg-code | 16 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | – | – | 6338 | 1316 | 3595 |
| GOAL | raw-exch-code | 16 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | – | – | 6516 | 1102 | 3148 |
| GOAL | raw-exch-code-newest | 16 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | – | – | 6746 | 918 | 1846 |
| GOAL | raw-session-code | 16 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | – | – | 4673 | 3181 | 9237 |
| GOAL | raw-exch-code-sum3 | 16 | 0.938 | 1.000 | 1.000 | 0.969 | – | – | – | – | 6987 | 1065 | 1974 |
| GOAL | raw-exch-code-k0.9b0.4 | 16 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | – | – | 6771 | 1187 | 3018 |
| GOAL | raw+summary-exch-code | 16 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | – | – | 6662 | 1310 | 4143 |
| GOAL | hybrid-lc+raw | 16 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | – | – | 6945 | 19393 | 33477 |
| NOTE | lc-recall | 40 | 0.875 | 0.975 | 1.000 | 0.923 | 1.000 | 1.000 | – | – | 9236 | 16796 | 19570 |
| NOTE | summary-bm25 | 40 | 0.850 | 0.925 | 0.975 | 0.892 | 0.750 | 0.975 | – | – | 4707 | 739 | 2274 |
| NOTE | raw-msg-lc | 40 | 0.925 | 0.950 | 1.000 | 0.948 | 0.950 | 1.000 | – | – | 7881 | 1960 | 5713 |
| NOTE | raw-msg-code | 40 | 0.925 | 0.925 | 1.000 | 0.941 | 0.925 | 0.975 | – | – | 7896 | 2152 | 4950 |
| NOTE | raw-exch-code | 40 | 0.925 | 0.975 | 1.000 | 0.952 | 0.950 | 1.000 | – | – | 8027 | 1377 | 2419 |
| NOTE | raw-exch-code-newest | 40 | 0.900 | 0.975 | 1.000 | 0.944 | 0.950 | 1.000 | – | – | 8029 | 1386 | 2716 |
| NOTE | raw-session-code | 40 | 0.775 | 0.950 | 1.000 | 0.865 | 0.200 | 1.000 | – | – | 4774 | 6327 | 12294 |
| NOTE | raw-exch-code-sum3 | 40 | 0.875 | 1.000 | 1.000 | 0.933 | 0.950 | 1.000 | – | – | 8059 | 1382 | 2637 |
| NOTE | raw-exch-code-k0.9b0.4 | 40 | 0.900 | 0.950 | 1.000 | 0.930 | 0.950 | 1.000 | – | – | 8052 | 1547 | 2638 |
| NOTE | raw+summary-exch-code | 40 | 0.925 | 0.975 | 1.000 | 0.951 | 0.950 | 1.000 | – | – | 7976 | 2634 | 7941 |
| NOTE | hybrid-lc+raw | 40 | 0.900 | 1.000 | 1.000 | 0.946 | 1.000 | 1.000 | – | – | 9384 | 19368 | 27606 |

## Raw-evidence queries split by summary coverage
| Type | Method | N | R@1 | R@3 | R@8 | MRR | Ev snippet | Ev located | Latest@1 | FalseHit | Bytes | µs mean | µs p95 |
|---|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| CMD/covered=false | lc-recall | 38 | 0.079 | 0.184 | 0.316 | 0.157 | 0.000 | 0.000 | – | – | 7742 | 16839 | 19622 |
| CMD/covered=false | summary-bm25 | 38 | 0.026 | 0.158 | 0.263 | 0.105 | 0.000 | 0.000 | – | – | 4686 | 649 | 2272 |
| CMD/covered=false | raw-msg-lc | 38 | 0.474 | 0.842 | 0.921 | 0.637 | 0.763 | 0.763 | – | – | 7337 | 3120 | 6988 |
| CMD/covered=false | raw-msg-code | 38 | 0.579 | 0.816 | 0.921 | 0.701 | 0.789 | 0.789 | – | – | 7300 | 3000 | 4071 |
| CMD/covered=false | raw-exch-code | 38 | 0.500 | 0.658 | 0.842 | 0.610 | 0.711 | 0.711 | – | – | 8353 | 1779 | 2611 |
| CMD/covered=false | raw-exch-code-newest | 38 | 0.421 | 0.605 | 0.816 | 0.542 | 0.684 | 0.684 | – | – | 8344 | 1853 | 3055 |
| CMD/covered=false | raw-session-code | 38 | 0.368 | 0.658 | 0.895 | 0.537 | 0.579 | 0.895 | – | – | 4907 | 6578 | 16068 |
| CMD/covered=false | raw-exch-code-sum3 | 38 | 0.421 | 0.632 | 0.868 | 0.549 | 0.711 | 0.711 | – | – | 8393 | 1998 | 3266 |
| CMD/covered=false | raw-exch-code-k0.9b0.4 | 38 | 0.447 | 0.711 | 0.921 | 0.606 | 0.842 | 0.842 | – | – | 8363 | 1942 | 2975 |
| CMD/covered=false | raw+summary-exch-code | 38 | 0.500 | 0.658 | 0.842 | 0.612 | 0.711 | 0.711 | – | – | 8376 | 2198 | 4038 |
| CMD/covered=false | hybrid-lc+raw | 38 | 0.211 | 0.500 | 0.789 | 0.393 | 0.684 | 0.684 | – | – | 8542 | 24208 | 42325 |
| CMD/covered=true | lc-recall | 2 | 0.000 | 0.500 | 1.000 | 0.333 | 0.000 | 0.000 | – | – | 8807 | 16116 | 16233 |
| CMD/covered=true | summary-bm25 | 2 | 0.000 | 0.500 | 1.000 | 0.350 | 0.000 | 0.000 | – | – | 4771 | 286 | 302 |
| CMD/covered=true | raw-msg-lc | 2 | 0.500 | 1.000 | 1.000 | 0.667 | 1.000 | 1.000 | – | – | 7737 | 2696 | 3092 |
| CMD/covered=true | raw-msg-code | 2 | 0.500 | 0.500 | 1.000 | 0.625 | 1.000 | 1.000 | – | – | 7852 | 6184 | 7051 |
| CMD/covered=true | raw-exch-code | 2 | 0.500 | 0.500 | 1.000 | 0.625 | 0.500 | 0.500 | – | – | 8502 | 2319 | 2887 |
| CMD/covered=true | raw-exch-code-newest | 2 | 0.500 | 0.500 | 1.000 | 0.625 | 0.500 | 0.500 | – | – | 8502 | 2390 | 3028 |
| CMD/covered=true | raw-session-code | 2 | 1.000 | 1.000 | 1.000 | 1.000 | 0.500 | 1.000 | – | – | 4966 | 4912 | 6351 |
| CMD/covered=true | raw-exch-code-sum3 | 2 | 0.500 | 1.000 | 1.000 | 0.667 | 0.500 | 0.500 | – | – | 8432 | 2040 | 2121 |
| CMD/covered=true | raw-exch-code-k0.9b0.4 | 2 | 0.500 | 0.500 | 1.000 | 0.625 | 0.500 | 0.500 | – | – | 8500 | 2076 | 2121 |
| CMD/covered=true | raw+summary-exch-code | 2 | 0.500 | 0.500 | 1.000 | 0.625 | 0.500 | 0.500 | – | – | 8458 | 2214 | 2269 |
| CMD/covered=true | hybrid-lc+raw | 2 | 0.500 | 0.500 | 1.000 | 0.625 | 0.500 | 0.500 | – | – | 9144 | 23171 | 24125 |
| ERR/covered=false | lc-recall | 37 | 0.243 | 0.297 | 0.486 | 0.309 | 0.000 | 0.000 | – | – | 8044 | 22792 | 49347 |
| ERR/covered=false | summary-bm25 | 37 | 0.189 | 0.378 | 0.486 | 0.295 | 0.000 | 0.000 | – | – | 4621 | 301 | 769 |
| ERR/covered=false | raw-msg-lc | 37 | 0.865 | 0.973 | 1.000 | 0.919 | 0.568 | 0.946 | – | – | 7521 | 5717 | 16455 |
| ERR/covered=false | raw-msg-code | 37 | 0.892 | 0.973 | 0.973 | 0.928 | 0.568 | 0.946 | – | – | 7533 | 2062 | 3759 |
| ERR/covered=false | raw-exch-code | 37 | 0.892 | 0.973 | 0.973 | 0.928 | 0.541 | 0.919 | – | – | 7960 | 2002 | 4202 |
| ERR/covered=false | raw-exch-code-newest | 37 | 0.838 | 0.919 | 1.000 | 0.893 | 0.568 | 0.946 | – | – | 7966 | 1839 | 3658 |
| ERR/covered=false | raw-session-code | 37 | 0.838 | 0.919 | 0.946 | 0.881 | 0.514 | 0.946 | – | – | 4693 | 5754 | 13335 |
| ERR/covered=false | raw-exch-code-sum3 | 37 | 0.784 | 0.973 | 0.973 | 0.865 | 0.541 | 0.919 | – | – | 7958 | 1959 | 3710 |
| ERR/covered=false | raw-exch-code-k0.9b0.4 | 37 | 0.838 | 0.973 | 0.973 | 0.896 | 0.541 | 0.919 | – | – | 8008 | 1855 | 3942 |
| ERR/covered=false | raw+summary-exch-code | 37 | 0.892 | 0.973 | 0.973 | 0.928 | 0.541 | 0.919 | – | – | 7956 | 2151 | 4646 |
| ERR/covered=false | hybrid-lc+raw | 37 | 0.432 | 0.811 | 0.973 | 0.636 | 0.541 | 0.919 | – | – | 8555 | 56301 | 237354 |
| ERR/covered=true | lc-recall | 3 | 0.667 | 0.667 | 0.667 | 0.667 | 0.000 | 0.000 | – | – | 7988 | 17100 | 18281 |
| ERR/covered=true | summary-bm25 | 3 | 0.667 | 0.667 | 1.000 | 0.708 | 0.333 | 0.333 | – | – | 4637 | 233 | 313 |
| ERR/covered=true | raw-msg-lc | 3 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | 8030 | 2421 | 4054 |
| ERR/covered=true | raw-msg-code | 3 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | 7717 | 1085 | 1388 |
| ERR/covered=true | raw-exch-code | 3 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | 8034 | 1649 | 2065 |
| ERR/covered=true | raw-exch-code-newest | 3 | 0.667 | 0.667 | 1.000 | 0.722 | 1.000 | 1.000 | – | – | 8026 | 1788 | 2126 |
| ERR/covered=true | raw-session-code | 3 | 0.667 | 0.667 | 0.667 | 0.667 | 0.667 | 0.667 | – | – | 4661 | 4223 | 4839 |
| ERR/covered=true | raw-exch-code-sum3 | 3 | 0.667 | 1.000 | 1.000 | 0.833 | 1.000 | 1.000 | – | – | 8034 | 885 | 1022 |
| ERR/covered=true | raw-exch-code-k0.9b0.4 | 3 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | 8059 | 1064 | 1253 |
| ERR/covered=true | raw+summary-exch-code | 3 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | 8021 | 1782 | 2473 |
| ERR/covered=true | hybrid-lc+raw | 3 | 0.667 | 0.667 | 1.000 | 0.722 | 1.000 | 1.000 | – | – | 8649 | 27135 | 38543 |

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
| CMD | hit@8 | summary-bm25 | 40 | -0.050 | [-0.175, +0.075] |
| CMD | hit@8 | raw-msg-lc | 40 | +0.575 | [+0.425, +0.725] |
| CMD | hit@8 | raw-msg-code | 40 | +0.575 | [+0.425, +0.725] |
| CMD | hit@8 | raw-exch-code | 40 | +0.500 | [+0.350, +0.675] |
| CMD | hit@8 | raw-exch-code-newest | 40 | +0.475 | [+0.325, +0.625] |
| CMD | hit@8 | raw-session-code | 40 | +0.550 | [+0.400, +0.700] |
| CMD | hit@8 | raw-exch-code-sum3 | 40 | +0.525 | [+0.375, +0.675] |
| CMD | hit@8 | raw-exch-code-k0.9b0.4 | 40 | +0.575 | [+0.400, +0.725] |
| CMD | hit@8 | raw+summary-exch-code | 40 | +0.500 | [+0.350, +0.675] |
| CMD | hit@8 | hybrid-lc+raw | 40 | +0.450 | [+0.300, +0.600] |
| CMD | mrr | summary-bm25 | 40 | -0.049 | [-0.108, +0.002] |
| CMD | mrr | raw-msg-lc | 40 | +0.472 | [+0.343, +0.605] |
| CMD | mrr | raw-msg-code | 40 | +0.531 | [+0.392, +0.665] |
| CMD | mrr | raw-exch-code | 40 | +0.445 | [+0.304, +0.589] |
| CMD | mrr | raw-exch-code-newest | 40 | +0.380 | [+0.252, +0.513] |
| CMD | mrr | raw-session-code | 40 | +0.394 | [+0.254, +0.530] |
| CMD | mrr | raw-exch-code-sum3 | 40 | +0.389 | [+0.258, +0.517] |
| CMD | mrr | raw-exch-code-k0.9b0.4 | 40 | +0.441 | [+0.309, +0.572] |
| CMD | mrr | raw+summary-exch-code | 40 | +0.446 | [+0.305, +0.590] |
| CMD | mrr | hybrid-lc+raw | 40 | +0.238 | [+0.162, +0.320] |
| ERR | hit@8 | summary-bm25 | 40 | +0.025 | [-0.075, +0.150] |
| ERR | hit@8 | raw-msg-lc | 40 | +0.500 | [+0.350, +0.650] |
| ERR | hit@8 | raw-msg-code | 40 | +0.475 | [+0.325, +0.625] |
| ERR | hit@8 | raw-exch-code | 40 | +0.475 | [+0.325, +0.625] |
| ERR | hit@8 | raw-exch-code-newest | 40 | +0.500 | [+0.350, +0.650] |
| ERR | hit@8 | raw-session-code | 40 | +0.425 | [+0.250, +0.600] |
| ERR | hit@8 | raw-exch-code-sum3 | 40 | +0.475 | [+0.325, +0.625] |
| ERR | hit@8 | raw-exch-code-k0.9b0.4 | 40 | +0.475 | [+0.325, +0.625] |
| ERR | hit@8 | raw+summary-exch-code | 40 | +0.475 | [+0.325, +0.625] |
| ERR | hit@8 | hybrid-lc+raw | 40 | +0.475 | [+0.325, +0.625] |
| ERR | mrr | summary-bm25 | 40 | -0.010 | [-0.093, +0.065] |
| ERR | mrr | raw-msg-lc | 40 | +0.589 | [+0.450, +0.720] |
| ERR | mrr | raw-msg-code | 40 | +0.598 | [+0.459, +0.730] |
| ERR | mrr | raw-exch-code | 40 | +0.598 | [+0.457, +0.727] |
| ERR | mrr | raw-exch-code-newest | 40 | +0.544 | [+0.391, +0.690] |
| ERR | mrr | raw-session-code | 40 | +0.529 | [+0.388, +0.668] |
| ERR | mrr | raw-exch-code-sum3 | 40 | +0.527 | [+0.389, +0.659] |
| ERR | mrr | raw-exch-code-k0.9b0.4 | 40 | +0.569 | [+0.426, +0.703] |
| ERR | mrr | raw+summary-exch-code | 40 | +0.598 | [+0.457, +0.727] |
| ERR | mrr | hybrid-lc+raw | 40 | +0.307 | [+0.210, +0.403] |
| GOAL | hit@8 | summary-bm25 | 16 | +0.000 | [+0.000, +0.000] |
| GOAL | hit@8 | raw-msg-lc | 16 | +0.000 | [+0.000, +0.000] |
| GOAL | hit@8 | raw-msg-code | 16 | +0.000 | [+0.000, +0.000] |
| GOAL | hit@8 | raw-exch-code | 16 | +0.000 | [+0.000, +0.000] |
| GOAL | hit@8 | raw-exch-code-newest | 16 | +0.000 | [+0.000, +0.000] |
| GOAL | hit@8 | raw-session-code | 16 | +0.000 | [+0.000, +0.000] |
| GOAL | hit@8 | raw-exch-code-sum3 | 16 | +0.000 | [+0.000, +0.000] |
| GOAL | hit@8 | raw-exch-code-k0.9b0.4 | 16 | +0.000 | [+0.000, +0.000] |
| GOAL | hit@8 | raw+summary-exch-code | 16 | +0.000 | [+0.000, +0.000] |
| GOAL | hit@8 | hybrid-lc+raw | 16 | +0.000 | [+0.000, +0.000] |
| GOAL | mrr | summary-bm25 | 16 | +0.000 | [+0.000, +0.000] |
| GOAL | mrr | raw-msg-lc | 16 | +0.000 | [+0.000, +0.000] |
| GOAL | mrr | raw-msg-code | 16 | +0.000 | [+0.000, +0.000] |
| GOAL | mrr | raw-exch-code | 16 | +0.000 | [+0.000, +0.000] |
| GOAL | mrr | raw-exch-code-newest | 16 | +0.000 | [+0.000, +0.000] |
| GOAL | mrr | raw-session-code | 16 | +0.000 | [+0.000, +0.000] |
| GOAL | mrr | raw-exch-code-sum3 | 16 | -0.031 | [-0.094, +0.000] |
| GOAL | mrr | raw-exch-code-k0.9b0.4 | 16 | +0.000 | [+0.000, +0.000] |
| GOAL | mrr | raw+summary-exch-code | 16 | +0.000 | [+0.000, +0.000] |
| GOAL | mrr | hybrid-lc+raw | 16 | +0.000 | [+0.000, +0.000] |
| NOTE | hit@8 | summary-bm25 | 40 | -0.025 | [-0.075, +0.000] |
| NOTE | hit@8 | raw-msg-lc | 40 | +0.000 | [+0.000, +0.000] |
| NOTE | hit@8 | raw-msg-code | 40 | +0.000 | [+0.000, +0.000] |
| NOTE | hit@8 | raw-exch-code | 40 | +0.000 | [+0.000, +0.000] |
| NOTE | hit@8 | raw-exch-code-newest | 40 | +0.000 | [+0.000, +0.000] |
| NOTE | hit@8 | raw-session-code | 40 | +0.000 | [+0.000, +0.000] |
| NOTE | hit@8 | raw-exch-code-sum3 | 40 | +0.000 | [+0.000, +0.000] |
| NOTE | hit@8 | raw-exch-code-k0.9b0.4 | 40 | +0.000 | [+0.000, +0.000] |
| NOTE | hit@8 | raw+summary-exch-code | 40 | +0.000 | [+0.000, +0.000] |
| NOTE | hit@8 | hybrid-lc+raw | 40 | +0.000 | [+0.000, +0.000] |
| NOTE | mrr | summary-bm25 | 40 | -0.031 | [-0.119, +0.050] |
| NOTE | mrr | raw-msg-lc | 40 | +0.025 | [-0.051, +0.100] |
| NOTE | mrr | raw-msg-code | 40 | +0.018 | [-0.065, +0.099] |
| NOTE | mrr | raw-exch-code | 40 | +0.029 | [-0.052, +0.106] |
| NOTE | mrr | raw-exch-code-newest | 40 | +0.021 | [-0.023, +0.069] |
| NOTE | mrr | raw-session-code | 40 | -0.057 | [-0.136, +0.017] |
| NOTE | mrr | raw-exch-code-sum3 | 40 | +0.010 | [-0.052, +0.077] |
| NOTE | mrr | raw-exch-code-k0.9b0.4 | 40 | +0.007 | [-0.075, +0.086] |
| NOTE | mrr | raw+summary-exch-code | 40 | +0.028 | [-0.053, +0.106] |
| NOTE | mrr | hybrid-lc+raw | 40 | +0.023 | [-0.029, +0.079] |

## Abstention threshold sweep
| Method | τ | FalseHit | R@1 answered | Answered |
|---|---:|---:|---:|---:|
| lc-recall | 0.0 | 1.000 | 0.478 | 1.000 |
| lc-recall | 0.2 | 1.000 | 0.478 | 1.000 |
| lc-recall | 0.4 | 1.000 | 0.478 | 1.000 |
| lc-recall | 0.5 | 1.000 | 0.478 | 1.000 |
| lc-recall | 0.6 | 1.000 | 0.478 | 1.000 |
| lc-recall | 0.7 | 1.000 | 0.478 | 1.000 |
| lc-recall | 0.8 | 1.000 | 0.478 | 1.000 |
| lc-recall | 0.9 | 1.000 | 0.478 | 1.000 |
| lc-recall | 1.0 | 1.000 | 0.478 | 1.000 |
| summary-bm25 | 0.0 | 1.000 | 0.441 | 1.000 |
| summary-bm25 | 0.2 | 1.000 | 0.441 | 1.000 |
| summary-bm25 | 0.4 | 0.875 | 0.441 | 0.912 |
| summary-bm25 | 0.5 | 0.725 | 0.419 | 0.794 |
| summary-bm25 | 0.6 | 0.450 | 0.404 | 0.684 |
| summary-bm25 | 0.7 | 0.300 | 0.390 | 0.588 |
| summary-bm25 | 0.8 | 0.150 | 0.382 | 0.522 |
| summary-bm25 | 0.9 | 0.150 | 0.382 | 0.478 |
| summary-bm25 | 1.0 | 0.150 | 0.382 | 0.456 |
| raw-msg-lc | 0.0 | 1.000 | 0.787 | 1.000 |
| raw-msg-lc | 0.2 | 1.000 | 0.787 | 1.000 |
| raw-msg-lc | 0.4 | 0.825 | 0.787 | 1.000 |
| raw-msg-lc | 0.5 | 0.675 | 0.787 | 1.000 |
| raw-msg-lc | 0.6 | 0.600 | 0.787 | 1.000 |
| raw-msg-lc | 0.7 | 0.450 | 0.787 | 1.000 |
| raw-msg-lc | 0.8 | 0.325 | 0.779 | 0.971 |
| raw-msg-lc | 0.9 | 0.300 | 0.765 | 0.949 |
| raw-msg-lc | 1.0 | 0.300 | 0.765 | 0.949 |
| raw-msg-code | 0.0 | 1.000 | 0.824 | 1.000 |
| raw-msg-code | 0.2 | 1.000 | 0.824 | 1.000 |
| raw-msg-code | 0.4 | 0.825 | 0.824 | 1.000 |
| raw-msg-code | 0.5 | 0.625 | 0.824 | 1.000 |
| raw-msg-code | 0.6 | 0.525 | 0.824 | 1.000 |
| raw-msg-code | 0.7 | 0.400 | 0.824 | 1.000 |
| raw-msg-code | 0.8 | 0.250 | 0.824 | 0.985 |
| raw-msg-code | 0.9 | 0.225 | 0.787 | 0.949 |
| raw-msg-code | 1.0 | 0.225 | 0.787 | 0.934 |
| raw-exch-code | 0.0 | 1.000 | 0.801 | 1.000 |
| raw-exch-code | 0.2 | 1.000 | 0.801 | 1.000 |
| raw-exch-code | 0.4 | 0.850 | 0.801 | 1.000 |
| raw-exch-code | 0.5 | 0.650 | 0.801 | 1.000 |
| raw-exch-code | 0.6 | 0.600 | 0.801 | 1.000 |
| raw-exch-code | 0.7 | 0.425 | 0.801 | 1.000 |
| raw-exch-code | 0.8 | 0.225 | 0.801 | 1.000 |
| raw-exch-code | 0.9 | 0.225 | 0.779 | 0.971 |
| raw-exch-code | 1.0 | 0.225 | 0.779 | 0.963 |
| raw-exch-code-newest | 0.0 | 1.000 | 0.750 | 1.000 |
| raw-exch-code-newest | 0.2 | 1.000 | 0.750 | 1.000 |
| raw-exch-code-newest | 0.4 | 0.850 | 0.750 | 1.000 |
| raw-exch-code-newest | 0.5 | 0.650 | 0.750 | 1.000 |
| raw-exch-code-newest | 0.6 | 0.600 | 0.750 | 1.000 |
| raw-exch-code-newest | 0.7 | 0.425 | 0.750 | 1.000 |
| raw-exch-code-newest | 0.8 | 0.225 | 0.750 | 1.000 |
| raw-exch-code-newest | 0.9 | 0.225 | 0.728 | 0.971 |
| raw-exch-code-newest | 1.0 | 0.225 | 0.728 | 0.963 |
| raw-session-code | 0.0 | 1.000 | 0.706 | 1.000 |
| raw-session-code | 0.2 | 1.000 | 0.706 | 1.000 |
| raw-session-code | 0.4 | 1.000 | 0.706 | 1.000 |
| raw-session-code | 0.5 | 0.925 | 0.706 | 1.000 |
| raw-session-code | 0.6 | 0.850 | 0.706 | 1.000 |
| raw-session-code | 0.7 | 0.725 | 0.706 | 1.000 |
| raw-session-code | 0.8 | 0.600 | 0.706 | 1.000 |
| raw-session-code | 0.9 | 0.500 | 0.691 | 0.985 |
| raw-session-code | 1.0 | 0.500 | 0.691 | 0.978 |
| raw-exch-code-sum3 | 0.0 | 1.000 | 0.721 | 1.000 |
| raw-exch-code-sum3 | 0.2 | 1.000 | 0.721 | 1.000 |
| raw-exch-code-sum3 | 0.4 | 0.775 | 0.721 | 1.000 |
| raw-exch-code-sum3 | 0.5 | 0.625 | 0.721 | 1.000 |
| raw-exch-code-sum3 | 0.6 | 0.575 | 0.721 | 0.985 |
| raw-exch-code-sum3 | 0.7 | 0.400 | 0.721 | 0.978 |
| raw-exch-code-sum3 | 0.8 | 0.225 | 0.721 | 0.971 |
| raw-exch-code-sum3 | 0.9 | 0.200 | 0.699 | 0.926 |
| raw-exch-code-sum3 | 1.0 | 0.200 | 0.699 | 0.904 |
| raw-exch-code-k0.9b0.4 | 0.0 | 1.000 | 0.765 | 1.000 |
| raw-exch-code-k0.9b0.4 | 0.2 | 1.000 | 0.765 | 1.000 |
| raw-exch-code-k0.9b0.4 | 0.4 | 0.925 | 0.765 | 1.000 |
| raw-exch-code-k0.9b0.4 | 0.5 | 0.750 | 0.765 | 1.000 |
| raw-exch-code-k0.9b0.4 | 0.6 | 0.650 | 0.765 | 1.000 |
| raw-exch-code-k0.9b0.4 | 0.7 | 0.450 | 0.765 | 1.000 |
| raw-exch-code-k0.9b0.4 | 0.8 | 0.275 | 0.765 | 1.000 |
| raw-exch-code-k0.9b0.4 | 0.9 | 0.275 | 0.750 | 0.971 |
| raw-exch-code-k0.9b0.4 | 1.0 | 0.275 | 0.750 | 0.963 |
| raw+summary-exch-code | 0.0 | 1.000 | 0.801 | 1.000 |
| raw+summary-exch-code | 0.2 | 1.000 | 0.801 | 1.000 |
| raw+summary-exch-code | 0.4 | 0.850 | 0.801 | 1.000 |
| raw+summary-exch-code | 0.5 | 0.650 | 0.801 | 1.000 |
| raw+summary-exch-code | 0.6 | 0.600 | 0.801 | 1.000 |
| raw+summary-exch-code | 0.7 | 0.425 | 0.801 | 1.000 |
| raw+summary-exch-code | 0.8 | 0.225 | 0.801 | 1.000 |
| raw+summary-exch-code | 0.9 | 0.225 | 0.779 | 0.971 |
| raw+summary-exch-code | 1.0 | 0.225 | 0.779 | 0.963 |
| hybrid-lc+raw | 0.0 | 1.000 | 0.581 | 1.000 |
| hybrid-lc+raw | 0.2 | 1.000 | 0.581 | 1.000 |
| hybrid-lc+raw | 0.4 | 0.850 | 0.581 | 1.000 |
| hybrid-lc+raw | 0.5 | 0.650 | 0.581 | 1.000 |
| hybrid-lc+raw | 0.6 | 0.600 | 0.581 | 1.000 |
| hybrid-lc+raw | 0.7 | 0.425 | 0.581 | 1.000 |
| hybrid-lc+raw | 0.8 | 0.225 | 0.581 | 1.000 |
| hybrid-lc+raw | 0.9 | 0.225 | 0.566 | 0.971 |
| hybrid-lc+raw | 1.0 | 0.225 | 0.566 | 0.963 |

## Agent-driven exploration (recall then read_thread pages) vs one raw-log call
| Type | N | Found via recall+pages | Oracle calls | Oracle bytes | Exhaustive calls | Exhaustive bytes | Raw call located | Raw call bytes |
|---|---:|---:|---:|---:|---:|---:|---:|---:|
| ERR | 40 | 0.325 | 3.08 | 73410 | 7.15 | 180151 | 0.925 | 7966 |
| CMD | 40 | 0.350 | 3.00 | 67450 | 8.71 | 221790 | 0.700 | 8360 |
| NOTE | 40 | 1.000 | 2.05 | 41556 | 2.52 | 53189 | 1.000 | 8027 |
