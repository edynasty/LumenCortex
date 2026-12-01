## Corpus
- world 0: 212 sessions, 6569 messages, raw 10863433 B, summary fields 282191 B; notes 88, brief 0, final 141, resolution 138; units map[raw+summary-exch-code:5372 raw-exch-code:5160 raw-exch-code-k0.9b0.4:5160 raw-exch-code-sum3:5160 raw-msg-code:8548 raw-msg-lc:8548 raw-session-code:212 summary-bm25:212]; build ms map[raw+summary-exch-code:821.007 raw-exch-code:840.414 raw-exch-code-k0.9b0.4:849.541 raw-exch-code-sum3:890.631 raw-msg-code:879.541 raw-msg-lc:745.625 raw-session-code:800.67 summary-bm25:29.996]

## Evidence atoms also present in their session's summary fields (H1)
- ERR: 2698 atoms; verbatim in summary 6 (0.002); ≥80% of tokens in summary 54 (0.020)
- CMD: 1767 atoms; verbatim in summary 0 (0.000); ≥80% of tokens in summary 43 (0.024)

## Retrieval by query type
| Type | Method | N | R@1 | R@3 | R@8 | MRR | Ev snippet | Ev located | Latest@1 | FalseHit | Bytes | µs mean | µs p95 |
|---|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| ABSTAIN | lc-recall | 40 | – | – | – | – | – | – | – | 1.000 | 6970 | 20231 | 38370 |
| ABSTAIN | summary-bm25 | 40 | – | – | – | – | – | – | – | 1.000 | 4644 | 150 | 311 |
| ABSTAIN | raw-msg-lc | 40 | – | – | – | – | – | – | – | 1.000 | 7364 | 1689 | 3869 |
| ABSTAIN | raw-msg-code | 40 | – | – | – | – | – | – | – | 1.000 | 7411 | 1569 | 3263 |
| ABSTAIN | raw-exch-code | 40 | – | – | – | – | – | – | – | 1.000 | 8032 | 1433 | 2564 |
| ABSTAIN | raw-exch-code-newest | 40 | – | – | – | – | – | – | – | 1.000 | 8032 | 1337 | 2296 |
| ABSTAIN | raw-session-code | 40 | – | – | – | – | – | – | – | 1.000 | 4833 | 5502 | 8728 |
| ABSTAIN | raw-exch-code-sum3 | 40 | – | – | – | – | – | – | – | 1.000 | 8008 | 1402 | 2409 |
| ABSTAIN | raw-exch-code-k0.9b0.4 | 40 | – | – | – | – | – | – | – | 1.000 | 8152 | 1616 | 2753 |
| ABSTAIN | raw+summary-exch-code | 40 | – | – | – | – | – | – | – | 1.000 | 8041 | 3188 | 7766 |
| ABSTAIN | hybrid-lc+raw | 40 | – | – | – | – | – | – | – | 1.000 | 7821 | 20594 | 26234 |
| CMD | lc-recall | 40 | 0.100 | 0.175 | 0.325 | 0.163 | 0.000 | 0.000 | – | – | 8351 | 20357 | 26110 |
| CMD | summary-bm25 | 40 | 0.050 | 0.200 | 0.400 | 0.152 | 0.000 | 0.000 | – | – | 4679 | 212 | 576 |
| CMD | raw-msg-lc | 40 | 0.525 | 0.925 | 0.950 | 0.706 | 0.900 | 0.900 | – | – | 7267 | 3265 | 8559 |
| CMD | raw-msg-code | 40 | 0.600 | 0.950 | 0.975 | 0.765 | 0.950 | 0.950 | – | – | 7235 | 3497 | 6661 |
| CMD | raw-exch-code | 40 | 0.450 | 0.825 | 0.875 | 0.633 | 0.775 | 0.775 | – | – | 8408 | 2029 | 4299 |
| CMD | raw-exch-code-newest | 40 | 0.425 | 0.725 | 0.950 | 0.601 | 0.825 | 0.825 | – | – | 8398 | 1768 | 2780 |
| CMD | raw-session-code | 40 | 0.275 | 0.575 | 0.825 | 0.447 | 0.575 | 0.825 | – | – | 4917 | 6104 | 14858 |
| CMD | raw-exch-code-sum3 | 40 | 0.375 | 0.675 | 0.875 | 0.537 | 0.775 | 0.775 | – | – | 8415 | 5569 | 34197 |
| CMD | raw-exch-code-k0.9b0.4 | 40 | 0.525 | 0.800 | 0.950 | 0.685 | 0.900 | 0.900 | – | – | 8443 | 2146 | 3996 |
| CMD | raw+summary-exch-code | 40 | 0.450 | 0.825 | 0.875 | 0.629 | 0.775 | 0.775 | – | – | 8401 | 2353 | 4263 |
| CMD | hybrid-lc+raw | 40 | 0.300 | 0.550 | 0.850 | 0.475 | 0.750 | 0.750 | – | – | 8818 | 34134 | 64983 |
| ERR | lc-recall | 40 | 0.250 | 0.350 | 0.475 | 0.319 | 0.000 | 0.000 | – | – | 7554 | 24278 | 92508 |
| ERR | summary-bm25 | 40 | 0.275 | 0.400 | 0.475 | 0.338 | 0.025 | 0.050 | – | – | 4693 | 190 | 373 |
| ERR | raw-msg-lc | 40 | 0.825 | 0.950 | 0.975 | 0.877 | 0.475 | 0.975 | – | – | 7431 | 2172 | 6515 |
| ERR | raw-msg-code | 40 | 0.850 | 0.900 | 0.975 | 0.888 | 0.475 | 0.975 | – | – | 7438 | 2153 | 4743 |
| ERR | raw-exch-code | 40 | 0.850 | 0.900 | 0.950 | 0.883 | 0.450 | 0.950 | – | – | 8028 | 1497 | 2340 |
| ERR | raw-exch-code-newest | 40 | 0.675 | 0.800 | 0.975 | 0.771 | 0.450 | 0.975 | – | – | 8015 | 1581 | 2707 |
| ERR | raw-session-code | 40 | 0.825 | 0.875 | 0.900 | 0.853 | 0.325 | 0.900 | – | – | 4741 | 5659 | 13458 |
| ERR | raw-exch-code-sum3 | 40 | 0.775 | 0.925 | 0.950 | 0.855 | 0.450 | 0.950 | – | – | 8004 | 1722 | 3455 |
| ERR | raw-exch-code-k0.9b0.4 | 40 | 0.850 | 0.950 | 0.975 | 0.895 | 0.475 | 0.975 | – | – | 8043 | 1892 | 3750 |
| ERR | raw+summary-exch-code | 40 | 0.850 | 0.900 | 0.950 | 0.883 | 0.450 | 0.950 | – | – | 8024 | 1735 | 3500 |
| ERR | hybrid-lc+raw | 40 | 0.425 | 0.750 | 0.975 | 0.607 | 0.450 | 0.950 | – | – | 8193 | 27167 | 50761 |
| GOAL | lc-recall | 16 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | – | – | 6302 | 19925 | 28314 |
| GOAL | summary-bm25 | 16 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | – | – | 4206 | 129 | 289 |
| GOAL | raw-msg-lc | 16 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | – | – | 6315 | 1021 | 2267 |
| GOAL | raw-msg-code | 16 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | – | – | 6275 | 1091 | 2321 |
| GOAL | raw-exch-code | 16 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | – | – | 6564 | 881 | 1937 |
| GOAL | raw-exch-code-newest | 16 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | – | – | 6882 | 915 | 2388 |
| GOAL | raw-session-code | 16 | 0.938 | 0.938 | 1.000 | 0.950 | – | – | – | – | 4682 | 3243 | 8687 |
| GOAL | raw-exch-code-sum3 | 16 | 0.938 | 0.938 | 1.000 | 0.948 | – | – | – | – | 7087 | 900 | 1614 |
| GOAL | raw-exch-code-k0.9b0.4 | 16 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | – | – | 6646 | 995 | 2574 |
| GOAL | raw+summary-exch-code | 16 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | – | – | 6737 | 1066 | 2241 |
| GOAL | hybrid-lc+raw | 16 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | – | – | 7104 | 20580 | 26475 |
| NOTE | lc-recall | 40 | 0.875 | 0.950 | 1.000 | 0.918 | 1.000 | 1.000 | – | – | 9054 | 18678 | 26244 |
| NOTE | summary-bm25 | 40 | 0.850 | 0.950 | 1.000 | 0.909 | 0.750 | 1.000 | – | – | 4729 | 281 | 578 |
| NOTE | raw-msg-lc | 40 | 0.900 | 0.950 | 1.000 | 0.936 | 0.925 | 0.950 | – | – | 7874 | 2104 | 5546 |
| NOTE | raw-msg-code | 40 | 0.900 | 0.925 | 1.000 | 0.929 | 0.925 | 0.950 | – | – | 7882 | 1843 | 3909 |
| NOTE | raw-exch-code | 40 | 0.900 | 0.975 | 1.000 | 0.937 | 0.975 | 1.000 | – | – | 8037 | 1346 | 2965 |
| NOTE | raw-exch-code-newest | 40 | 0.800 | 0.950 | 1.000 | 0.881 | 0.975 | 1.000 | – | – | 8036 | 1453 | 3487 |
| NOTE | raw-session-code | 40 | 0.750 | 0.900 | 0.950 | 0.819 | 0.300 | 0.950 | – | – | 4811 | 5544 | 13643 |
| NOTE | raw-exch-code-sum3 | 40 | 0.825 | 1.000 | 1.000 | 0.896 | 0.975 | 1.000 | – | – | 8018 | 2163 | 8169 |
| NOTE | raw-exch-code-k0.9b0.4 | 40 | 0.850 | 0.950 | 0.975 | 0.906 | 0.950 | 0.975 | – | – | 8083 | 1436 | 2814 |
| NOTE | raw+summary-exch-code | 40 | 0.900 | 0.975 | 1.000 | 0.936 | 0.975 | 1.000 | – | – | 8012 | 1513 | 3595 |
| NOTE | hybrid-lc+raw | 40 | 0.900 | 1.000 | 1.000 | 0.938 | 1.000 | 1.000 | – | – | 9200 | 27245 | 101396 |

## Raw-evidence queries split by summary coverage
| Type | Method | N | R@1 | R@3 | R@8 | MRR | Ev snippet | Ev located | Latest@1 | FalseHit | Bytes | µs mean | µs p95 |
|---|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| CMD/covered=false | lc-recall | 39 | 0.103 | 0.154 | 0.308 | 0.155 | 0.000 | 0.000 | – | – | 8348 | 20210 | 25753 |
| CMD/covered=false | summary-bm25 | 39 | 0.051 | 0.179 | 0.385 | 0.147 | 0.000 | 0.000 | – | – | 4673 | 211 | 576 |
| CMD/covered=false | raw-msg-lc | 39 | 0.513 | 0.923 | 0.949 | 0.699 | 0.897 | 0.897 | – | – | 7251 | 3296 | 8559 |
| CMD/covered=false | raw-msg-code | 39 | 0.590 | 0.949 | 0.974 | 0.759 | 0.949 | 0.949 | – | – | 7218 | 3526 | 6661 |
| CMD/covered=false | raw-exch-code | 39 | 0.462 | 0.846 | 0.872 | 0.645 | 0.795 | 0.795 | – | – | 8408 | 2034 | 4299 |
| CMD/covered=false | raw-exch-code-newest | 39 | 0.436 | 0.744 | 0.949 | 0.610 | 0.846 | 0.846 | – | – | 8399 | 1773 | 2780 |
| CMD/covered=false | raw-session-code | 39 | 0.282 | 0.564 | 0.821 | 0.450 | 0.564 | 0.821 | – | – | 4912 | 6184 | 14858 |
| CMD/covered=false | raw-exch-code-sum3 | 39 | 0.385 | 0.667 | 0.872 | 0.542 | 0.795 | 0.795 | – | – | 8413 | 5669 | 34197 |
| CMD/covered=false | raw-exch-code-k0.9b0.4 | 39 | 0.538 | 0.821 | 0.949 | 0.696 | 0.897 | 0.897 | – | – | 8442 | 2127 | 3996 |
| CMD/covered=false | raw+summary-exch-code | 39 | 0.462 | 0.846 | 0.872 | 0.641 | 0.795 | 0.795 | – | – | 8404 | 2349 | 4263 |
| CMD/covered=false | hybrid-lc+raw | 39 | 0.308 | 0.564 | 0.846 | 0.481 | 0.769 | 0.769 | – | – | 8811 | 33518 | 64983 |
| CMD/covered=true | lc-recall | 1 | 0.000 | 1.000 | 1.000 | 0.500 | 0.000 | 0.000 | – | – | 8460 | 26110 | 26110 |
| CMD/covered=true | summary-bm25 | 1 | 0.000 | 1.000 | 1.000 | 0.333 | 0.000 | 0.000 | – | – | 4917 | 255 | 255 |
| CMD/covered=true | raw-msg-lc | 1 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | 7889 | 2055 | 2055 |
| CMD/covered=true | raw-msg-code | 1 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | 7875 | 2381 | 2381 |
| CMD/covered=true | raw-exch-code | 1 | 0.000 | 0.000 | 1.000 | 0.143 | 0.000 | 0.000 | – | – | 8418 | 1825 | 1825 |
| CMD/covered=true | raw-exch-code-newest | 1 | 0.000 | 0.000 | 1.000 | 0.250 | 0.000 | 0.000 | – | – | 8381 | 1585 | 1585 |
| CMD/covered=true | raw-session-code | 1 | 0.000 | 1.000 | 1.000 | 0.333 | 1.000 | 1.000 | – | – | 5133 | 2967 | 2967 |
| CMD/covered=true | raw-exch-code-sum3 | 1 | 0.000 | 1.000 | 1.000 | 0.333 | 0.000 | 0.000 | – | – | 8505 | 1640 | 1640 |
| CMD/covered=true | raw-exch-code-k0.9b0.4 | 1 | 0.000 | 0.000 | 1.000 | 0.250 | 1.000 | 1.000 | – | – | 8492 | 2926 | 2926 |
| CMD/covered=true | raw+summary-exch-code | 1 | 0.000 | 0.000 | 1.000 | 0.143 | 0.000 | 0.000 | – | – | 8282 | 2512 | 2512 |
| CMD/covered=true | hybrid-lc+raw | 1 | 0.000 | 0.000 | 1.000 | 0.250 | 0.000 | 0.000 | – | – | 9077 | 58157 | 58157 |
| ERR/covered=false | lc-recall | 34 | 0.118 | 0.235 | 0.382 | 0.198 | 0.000 | 0.000 | – | – | 7677 | 25354 | 92508 |
| ERR/covered=false | summary-bm25 | 34 | 0.176 | 0.294 | 0.382 | 0.240 | 0.000 | 0.000 | – | – | 4694 | 188 | 243 |
| ERR/covered=false | raw-msg-lc | 34 | 0.824 | 0.941 | 0.971 | 0.875 | 0.441 | 0.971 | – | – | 7359 | 2188 | 4911 |
| ERR/covered=false | raw-msg-code | 34 | 0.824 | 0.882 | 0.971 | 0.869 | 0.441 | 0.971 | – | – | 7376 | 2280 | 4743 |
| ERR/covered=false | raw-exch-code | 34 | 0.824 | 0.882 | 0.941 | 0.863 | 0.412 | 0.941 | – | – | 8026 | 1558 | 2340 |
| ERR/covered=false | raw-exch-code-newest | 34 | 0.706 | 0.794 | 0.971 | 0.784 | 0.412 | 0.971 | – | – | 8010 | 1661 | 2707 |
| ERR/covered=false | raw-session-code | 34 | 0.853 | 0.853 | 0.882 | 0.857 | 0.265 | 0.882 | – | – | 4740 | 5984 | 13458 |
| ERR/covered=false | raw-exch-code-sum3 | 34 | 0.735 | 0.912 | 0.941 | 0.829 | 0.412 | 0.941 | – | – | 7994 | 1817 | 3455 |
| ERR/covered=false | raw-exch-code-k0.9b0.4 | 34 | 0.853 | 0.941 | 0.971 | 0.891 | 0.441 | 0.971 | – | – | 8049 | 2010 | 3750 |
| ERR/covered=false | raw+summary-exch-code | 34 | 0.824 | 0.882 | 0.941 | 0.863 | 0.412 | 0.941 | – | – | 8021 | 1816 | 3500 |
| ERR/covered=false | hybrid-lc+raw | 34 | 0.324 | 0.706 | 0.971 | 0.538 | 0.412 | 0.941 | – | – | 8225 | 27313 | 50761 |
| ERR/covered=true | lc-recall | 6 | 1.000 | 1.000 | 1.000 | 1.000 | 0.000 | 0.000 | – | – | 6856 | 18183 | 23498 |
| ERR/covered=true | summary-bm25 | 6 | 0.833 | 1.000 | 1.000 | 0.889 | 0.167 | 0.333 | – | – | 4686 | 202 | 373 |
| ERR/covered=true | raw-msg-lc | 6 | 0.833 | 1.000 | 1.000 | 0.889 | 0.667 | 1.000 | – | – | 7838 | 2079 | 6584 |
| ERR/covered=true | raw-msg-code | 6 | 1.000 | 1.000 | 1.000 | 1.000 | 0.667 | 1.000 | – | – | 7792 | 1438 | 3675 |
| ERR/covered=true | raw-exch-code | 6 | 1.000 | 1.000 | 1.000 | 1.000 | 0.667 | 1.000 | – | – | 8044 | 1151 | 2257 |
| ERR/covered=true | raw-exch-code-newest | 6 | 0.500 | 0.833 | 1.000 | 0.700 | 0.667 | 1.000 | – | – | 8044 | 1132 | 2460 |
| ERR/covered=true | raw-session-code | 6 | 0.667 | 1.000 | 1.000 | 0.833 | 0.667 | 1.000 | – | – | 4749 | 3816 | 5193 |
| ERR/covered=true | raw-exch-code-sum3 | 6 | 1.000 | 1.000 | 1.000 | 1.000 | 0.667 | 1.000 | – | – | 8056 | 1185 | 2309 |
| ERR/covered=true | raw-exch-code-k0.9b0.4 | 6 | 0.833 | 1.000 | 1.000 | 0.917 | 0.667 | 1.000 | – | – | 8013 | 1223 | 2846 |
| ERR/covered=true | raw+summary-exch-code | 6 | 1.000 | 1.000 | 1.000 | 1.000 | 0.667 | 1.000 | – | – | 8043 | 1276 | 2519 |
| ERR/covered=true | hybrid-lc+raw | 6 | 1.000 | 1.000 | 1.000 | 1.000 | 0.667 | 1.000 | – | – | 8012 | 26338 | 36764 |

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
| CMD | hit@8 | summary-bm25 | 40 | +0.075 | [-0.050, +0.200] |
| CMD | hit@8 | raw-msg-lc | 40 | +0.625 | [+0.475, +0.775] |
| CMD | hit@8 | raw-msg-code | 40 | +0.650 | [+0.500, +0.800] |
| CMD | hit@8 | raw-exch-code | 40 | +0.550 | [+0.400, +0.700] |
| CMD | hit@8 | raw-exch-code-newest | 40 | +0.625 | [+0.475, +0.775] |
| CMD | hit@8 | raw-session-code | 40 | +0.500 | [+0.350, +0.650] |
| CMD | hit@8 | raw-exch-code-sum3 | 40 | +0.550 | [+0.400, +0.700] |
| CMD | hit@8 | raw-exch-code-k0.9b0.4 | 40 | +0.625 | [+0.475, +0.775] |
| CMD | hit@8 | raw+summary-exch-code | 40 | +0.550 | [+0.400, +0.700] |
| CMD | hit@8 | hybrid-lc+raw | 40 | +0.525 | [+0.375, +0.675] |
| CMD | mrr | summary-bm25 | 40 | -0.012 | [-0.070, +0.042] |
| CMD | mrr | raw-msg-lc | 40 | +0.543 | [+0.407, +0.670] |
| CMD | mrr | raw-msg-code | 40 | +0.601 | [+0.465, +0.723] |
| CMD | mrr | raw-exch-code | 40 | +0.469 | [+0.340, +0.603] |
| CMD | mrr | raw-exch-code-newest | 40 | +0.438 | [+0.295, +0.579] |
| CMD | mrr | raw-session-code | 40 | +0.284 | [+0.158, +0.411] |
| CMD | mrr | raw-exch-code-sum3 | 40 | +0.374 | [+0.231, +0.512] |
| CMD | mrr | raw-exch-code-k0.9b0.4 | 40 | +0.522 | [+0.393, +0.649] |
| CMD | mrr | raw+summary-exch-code | 40 | +0.465 | [+0.335, +0.599] |
| CMD | mrr | hybrid-lc+raw | 40 | +0.312 | [+0.216, +0.411] |
| ERR | hit@8 | summary-bm25 | 40 | +0.000 | [-0.100, +0.100] |
| ERR | hit@8 | raw-msg-lc | 40 | +0.500 | [+0.325, +0.650] |
| ERR | hit@8 | raw-msg-code | 40 | +0.500 | [+0.325, +0.650] |
| ERR | hit@8 | raw-exch-code | 40 | +0.475 | [+0.300, +0.650] |
| ERR | hit@8 | raw-exch-code-newest | 40 | +0.500 | [+0.350, +0.650] |
| ERR | hit@8 | raw-session-code | 40 | +0.425 | [+0.250, +0.600] |
| ERR | hit@8 | raw-exch-code-sum3 | 40 | +0.475 | [+0.300, +0.650] |
| ERR | hit@8 | raw-exch-code-k0.9b0.4 | 40 | +0.500 | [+0.325, +0.650] |
| ERR | hit@8 | raw+summary-exch-code | 40 | +0.475 | [+0.300, +0.650] |
| ERR | hit@8 | hybrid-lc+raw | 40 | +0.500 | [+0.325, +0.650] |
| ERR | mrr | summary-bm25 | 40 | +0.019 | [-0.040, +0.085] |
| ERR | mrr | raw-msg-lc | 40 | +0.558 | [+0.417, +0.696] |
| ERR | mrr | raw-msg-code | 40 | +0.570 | [+0.438, +0.703] |
| ERR | mrr | raw-exch-code | 40 | +0.565 | [+0.428, +0.702] |
| ERR | mrr | raw-exch-code-newest | 40 | +0.453 | [+0.288, +0.614] |
| ERR | mrr | raw-session-code | 40 | +0.535 | [+0.380, +0.690] |
| ERR | mrr | raw-exch-code-sum3 | 40 | +0.536 | [+0.410, +0.669] |
| ERR | mrr | raw-exch-code-k0.9b0.4 | 40 | +0.576 | [+0.434, +0.710] |
| ERR | mrr | raw+summary-exch-code | 40 | +0.565 | [+0.428, +0.702] |
| ERR | mrr | hybrid-lc+raw | 40 | +0.289 | [+0.207, +0.378] |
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
| GOAL | mrr | raw-session-code | 16 | -0.050 | [-0.150, +0.000] |
| GOAL | mrr | raw-exch-code-sum3 | 16 | -0.052 | [-0.156, +0.000] |
| GOAL | mrr | raw-exch-code-k0.9b0.4 | 16 | +0.000 | [+0.000, +0.000] |
| GOAL | mrr | raw+summary-exch-code | 16 | +0.000 | [+0.000, +0.000] |
| GOAL | mrr | hybrid-lc+raw | 16 | +0.000 | [+0.000, +0.000] |
| NOTE | hit@8 | summary-bm25 | 40 | +0.000 | [+0.000, +0.000] |
| NOTE | hit@8 | raw-msg-lc | 40 | +0.000 | [+0.000, +0.000] |
| NOTE | hit@8 | raw-msg-code | 40 | +0.000 | [+0.000, +0.000] |
| NOTE | hit@8 | raw-exch-code | 40 | +0.000 | [+0.000, +0.000] |
| NOTE | hit@8 | raw-exch-code-newest | 40 | +0.000 | [+0.000, +0.000] |
| NOTE | hit@8 | raw-session-code | 40 | -0.050 | [-0.125, +0.000] |
| NOTE | hit@8 | raw-exch-code-sum3 | 40 | +0.000 | [+0.000, +0.000] |
| NOTE | hit@8 | raw-exch-code-k0.9b0.4 | 40 | -0.025 | [-0.075, +0.000] |
| NOTE | hit@8 | raw+summary-exch-code | 40 | +0.000 | [+0.000, +0.000] |
| NOTE | hit@8 | hybrid-lc+raw | 40 | +0.000 | [+0.000, +0.000] |
| NOTE | mrr | summary-bm25 | 40 | -0.008 | [-0.084, +0.062] |
| NOTE | mrr | raw-msg-lc | 40 | +0.019 | [-0.029, +0.077] |
| NOTE | mrr | raw-msg-code | 40 | +0.011 | [-0.069, +0.087] |
| NOTE | mrr | raw-exch-code | 40 | +0.019 | [-0.055, +0.091] |
| NOTE | mrr | raw-exch-code-newest | 40 | -0.037 | [-0.108, +0.026] |
| NOTE | mrr | raw-session-code | 40 | -0.099 | [-0.196, -0.007] |
| NOTE | mrr | raw-exch-code-sum3 | 40 | -0.022 | [-0.108, +0.067] |
| NOTE | mrr | raw-exch-code-k0.9b0.4 | 40 | -0.011 | [-0.096, +0.068] |
| NOTE | mrr | raw+summary-exch-code | 40 | +0.019 | [-0.056, +0.091] |
| NOTE | mrr | hybrid-lc+raw | 40 | +0.020 | [+0.000, +0.050] |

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
| summary-bm25 | 0.0 | 1.000 | 0.463 | 1.000 |
| summary-bm25 | 0.2 | 0.975 | 0.463 | 1.000 |
| summary-bm25 | 0.4 | 0.675 | 0.463 | 0.882 |
| summary-bm25 | 0.5 | 0.525 | 0.456 | 0.765 |
| summary-bm25 | 0.6 | 0.375 | 0.441 | 0.713 |
| summary-bm25 | 0.7 | 0.250 | 0.412 | 0.581 |
| summary-bm25 | 0.8 | 0.150 | 0.412 | 0.544 |
| summary-bm25 | 0.9 | 0.150 | 0.397 | 0.478 |
| summary-bm25 | 1.0 | 0.150 | 0.390 | 0.463 |
| raw-msg-lc | 0.0 | 1.000 | 0.779 | 1.000 |
| raw-msg-lc | 0.2 | 1.000 | 0.779 | 1.000 |
| raw-msg-lc | 0.4 | 0.850 | 0.779 | 1.000 |
| raw-msg-lc | 0.5 | 0.750 | 0.779 | 1.000 |
| raw-msg-lc | 0.6 | 0.675 | 0.779 | 1.000 |
| raw-msg-lc | 0.7 | 0.500 | 0.779 | 1.000 |
| raw-msg-lc | 0.8 | 0.275 | 0.779 | 0.993 |
| raw-msg-lc | 0.9 | 0.175 | 0.772 | 0.978 |
| raw-msg-lc | 1.0 | 0.150 | 0.765 | 0.963 |
| raw-msg-code | 0.0 | 1.000 | 0.809 | 1.000 |
| raw-msg-code | 0.2 | 1.000 | 0.809 | 1.000 |
| raw-msg-code | 0.4 | 0.825 | 0.809 | 1.000 |
| raw-msg-code | 0.5 | 0.725 | 0.809 | 1.000 |
| raw-msg-code | 0.6 | 0.625 | 0.809 | 1.000 |
| raw-msg-code | 0.7 | 0.475 | 0.809 | 1.000 |
| raw-msg-code | 0.8 | 0.275 | 0.809 | 0.993 |
| raw-msg-code | 0.9 | 0.200 | 0.809 | 0.985 |
| raw-msg-code | 1.0 | 0.150 | 0.801 | 0.963 |
| raw-exch-code | 0.0 | 1.000 | 0.765 | 1.000 |
| raw-exch-code | 0.2 | 1.000 | 0.765 | 1.000 |
| raw-exch-code | 0.4 | 0.825 | 0.765 | 1.000 |
| raw-exch-code | 0.5 | 0.725 | 0.765 | 1.000 |
| raw-exch-code | 0.6 | 0.625 | 0.765 | 0.993 |
| raw-exch-code | 0.7 | 0.525 | 0.765 | 0.985 |
| raw-exch-code | 0.8 | 0.400 | 0.765 | 0.985 |
| raw-exch-code | 0.9 | 0.225 | 0.757 | 0.956 |
| raw-exch-code | 1.0 | 0.175 | 0.750 | 0.919 |
| raw-exch-code-newest | 0.0 | 1.000 | 0.676 | 1.000 |
| raw-exch-code-newest | 0.2 | 1.000 | 0.676 | 1.000 |
| raw-exch-code-newest | 0.4 | 0.825 | 0.676 | 1.000 |
| raw-exch-code-newest | 0.5 | 0.725 | 0.676 | 1.000 |
| raw-exch-code-newest | 0.6 | 0.625 | 0.669 | 0.993 |
| raw-exch-code-newest | 0.7 | 0.525 | 0.669 | 0.985 |
| raw-exch-code-newest | 0.8 | 0.400 | 0.669 | 0.985 |
| raw-exch-code-newest | 0.9 | 0.225 | 0.669 | 0.956 |
| raw-exch-code-newest | 1.0 | 0.175 | 0.669 | 0.919 |
| raw-session-code | 0.0 | 1.000 | 0.654 | 1.000 |
| raw-session-code | 0.2 | 1.000 | 0.654 | 1.000 |
| raw-session-code | 0.4 | 1.000 | 0.654 | 1.000 |
| raw-session-code | 0.5 | 0.900 | 0.654 | 1.000 |
| raw-session-code | 0.6 | 0.875 | 0.654 | 1.000 |
| raw-session-code | 0.7 | 0.725 | 0.654 | 1.000 |
| raw-session-code | 0.8 | 0.675 | 0.654 | 1.000 |
| raw-session-code | 0.9 | 0.600 | 0.654 | 0.993 |
| raw-session-code | 1.0 | 0.575 | 0.654 | 0.985 |
| raw-exch-code-sum3 | 0.0 | 1.000 | 0.691 | 1.000 |
| raw-exch-code-sum3 | 0.2 | 1.000 | 0.691 | 1.000 |
| raw-exch-code-sum3 | 0.4 | 0.725 | 0.691 | 1.000 |
| raw-exch-code-sum3 | 0.5 | 0.700 | 0.691 | 1.000 |
| raw-exch-code-sum3 | 0.6 | 0.600 | 0.684 | 0.985 |
| raw-exch-code-sum3 | 0.7 | 0.575 | 0.684 | 0.941 |
| raw-exch-code-sum3 | 0.8 | 0.400 | 0.684 | 0.912 |
| raw-exch-code-sum3 | 0.9 | 0.225 | 0.669 | 0.860 |
| raw-exch-code-sum3 | 1.0 | 0.175 | 0.662 | 0.846 |
| raw-exch-code-k0.9b0.4 | 0.0 | 1.000 | 0.772 | 1.000 |
| raw-exch-code-k0.9b0.4 | 0.2 | 1.000 | 0.772 | 1.000 |
| raw-exch-code-k0.9b0.4 | 0.4 | 1.000 | 0.772 | 1.000 |
| raw-exch-code-k0.9b0.4 | 0.5 | 0.875 | 0.772 | 1.000 |
| raw-exch-code-k0.9b0.4 | 0.6 | 0.700 | 0.772 | 1.000 |
| raw-exch-code-k0.9b0.4 | 0.7 | 0.675 | 0.772 | 0.993 |
| raw-exch-code-k0.9b0.4 | 0.8 | 0.550 | 0.772 | 0.993 |
| raw-exch-code-k0.9b0.4 | 0.9 | 0.375 | 0.765 | 0.978 |
| raw-exch-code-k0.9b0.4 | 1.0 | 0.325 | 0.765 | 0.971 |
| raw+summary-exch-code | 0.0 | 1.000 | 0.765 | 1.000 |
| raw+summary-exch-code | 0.2 | 1.000 | 0.765 | 1.000 |
| raw+summary-exch-code | 0.4 | 0.825 | 0.765 | 1.000 |
| raw+summary-exch-code | 0.5 | 0.725 | 0.765 | 1.000 |
| raw+summary-exch-code | 0.6 | 0.650 | 0.765 | 0.993 |
| raw+summary-exch-code | 0.7 | 0.525 | 0.765 | 0.985 |
| raw+summary-exch-code | 0.8 | 0.400 | 0.765 | 0.985 |
| raw+summary-exch-code | 0.9 | 0.225 | 0.757 | 0.956 |
| raw+summary-exch-code | 1.0 | 0.175 | 0.750 | 0.919 |
| hybrid-lc+raw | 0.0 | 1.000 | 0.596 | 1.000 |
| hybrid-lc+raw | 0.2 | 1.000 | 0.596 | 1.000 |
| hybrid-lc+raw | 0.4 | 0.825 | 0.596 | 1.000 |
| hybrid-lc+raw | 0.5 | 0.725 | 0.596 | 1.000 |
| hybrid-lc+raw | 0.6 | 0.625 | 0.596 | 0.993 |
| hybrid-lc+raw | 0.7 | 0.525 | 0.596 | 0.985 |
| hybrid-lc+raw | 0.8 | 0.400 | 0.596 | 0.985 |
| hybrid-lc+raw | 0.9 | 0.225 | 0.581 | 0.956 |
| hybrid-lc+raw | 1.0 | 0.175 | 0.574 | 0.919 |

## Agent-driven exploration (recall then read_thread pages) vs one raw-log call
| Type | N | Found via recall+pages | Oracle calls | Oracle bytes | Exhaustive calls | Exhaustive bytes | Raw call located | Raw call bytes |
|---|---:|---:|---:|---:|---:|---:|---:|---:|
| ERR | 40 | 0.300 | 2.75 | 61127 | 7.67 | 190256 | 0.950 | 8028 |
| CMD | 40 | 0.325 | 3.15 | 70415 | 9.77 | 240284 | 0.775 | 8408 |
| NOTE | 40 | 1.000 | 2.27 | 48107 | 3.02 | 68466 | 1.000 | 8037 |
