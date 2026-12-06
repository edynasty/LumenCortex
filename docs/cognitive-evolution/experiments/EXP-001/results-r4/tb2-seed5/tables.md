## Corpus
- world 0: 212 sessions, 6569 messages, raw 10863433 B, summary fields 282191 B; notes 88, brief 0, final 141, resolution 138; units map[raw+summary-exch-code:5372 raw-exch-code:5160 raw-exch-code-k0.9b0.4:5160 raw-exch-code-sum3:5160 raw-msg-code:8548 raw-msg-lc:8548 raw-session-code:212 summary-bm25:212]; build ms map[raw+summary-exch-code:1048.271 raw-exch-code:1121.269 raw-exch-code-k0.9b0.4:963.233 raw-exch-code-sum3:835.476 raw-msg-code:1518.598 raw-msg-lc:906.931 raw-session-code:873.505 summary-bm25:21.168]

## Evidence atoms also present in their session's summary fields (H1)
- ERR: 2698 atoms; verbatim in summary 6 (0.002); ≥80% of tokens in summary 54 (0.020)
- CMD: 1767 atoms; verbatim in summary 0 (0.000); ≥80% of tokens in summary 43 (0.024)

## Retrieval by query type
| Type | Method | N | R@1 | R@3 | R@8 | MRR | Ev snippet | Ev located | Latest@1 | FalseHit | Bytes | µs mean | µs p95 |
|---|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| ABSTAIN | lc-recall | 40 | – | – | – | – | – | – | – | 1.000 | 7515 | 18538 | 25780 |
| ABSTAIN | summary-bm25 | 40 | – | – | – | – | – | – | – | 1.000 | 4655 | 176 | 350 |
| ABSTAIN | raw-msg-lc | 40 | – | – | – | – | – | – | – | 1.000 | 7642 | 2088 | 4037 |
| ABSTAIN | raw-msg-code | 40 | – | – | – | – | – | – | – | 1.000 | 7622 | 2056 | 4574 |
| ABSTAIN | raw-exch-code | 40 | – | – | – | – | – | – | – | 1.000 | 8030 | 1659 | 2614 |
| ABSTAIN | raw-exch-code-newest | 40 | – | – | – | – | – | – | – | 1.000 | 8081 | 1625 | 2592 |
| ABSTAIN | raw-session-code | 40 | – | – | – | – | – | – | – | 1.000 | 4798 | 7608 | 16613 |
| ABSTAIN | raw-exch-code-sum3 | 40 | – | – | – | – | – | – | – | 1.000 | 8074 | 2024 | 3805 |
| ABSTAIN | raw-exch-code-k0.9b0.4 | 40 | – | – | – | – | – | – | – | 1.000 | 8095 | 1877 | 2610 |
| ABSTAIN | raw+summary-exch-code | 40 | – | – | – | – | – | – | – | 1.000 | 8020 | 1590 | 2880 |
| ABSTAIN | hybrid-lc+raw | 40 | – | – | – | – | – | – | – | 1.000 | 8137 | 25377 | 36348 |
| CMD | lc-recall | 40 | 0.100 | 0.200 | 0.500 | 0.201 | 0.000 | 0.000 | – | – | 8408 | 21276 | 30695 |
| CMD | summary-bm25 | 40 | 0.150 | 0.325 | 0.525 | 0.249 | 0.000 | 0.000 | – | – | 4711 | 227 | 495 |
| CMD | raw-msg-lc | 40 | 0.700 | 0.875 | 0.950 | 0.786 | 0.900 | 0.900 | – | – | 7497 | 2706 | 5100 |
| CMD | raw-msg-code | 40 | 0.700 | 0.850 | 0.950 | 0.788 | 0.925 | 0.925 | – | – | 7425 | 2642 | 4754 |
| CMD | raw-exch-code | 40 | 0.650 | 0.800 | 0.925 | 0.743 | 0.875 | 0.875 | – | – | 8336 | 1840 | 3373 |
| CMD | raw-exch-code-newest | 40 | 0.475 | 0.650 | 0.875 | 0.605 | 0.850 | 0.850 | – | – | 8311 | 1899 | 2951 |
| CMD | raw-session-code | 40 | 0.400 | 0.650 | 0.900 | 0.565 | 0.600 | 0.900 | – | – | 4937 | 5082 | 12827 |
| CMD | raw-exch-code-sum3 | 40 | 0.475 | 0.800 | 0.875 | 0.623 | 0.825 | 0.825 | – | – | 8374 | 1921 | 3622 |
| CMD | raw-exch-code-k0.9b0.4 | 40 | 0.525 | 0.800 | 0.925 | 0.668 | 0.900 | 0.900 | – | – | 8401 | 1945 | 3090 |
| CMD | raw+summary-exch-code | 40 | 0.675 | 0.800 | 0.900 | 0.752 | 0.850 | 0.850 | – | – | 8372 | 2498 | 5502 |
| CMD | hybrid-lc+raw | 40 | 0.275 | 0.675 | 0.875 | 0.483 | 0.850 | 0.850 | – | – | 8794 | 21898 | 30486 |
| ERR | lc-recall | 40 | 0.275 | 0.325 | 0.375 | 0.303 | 0.000 | 0.000 | – | – | 7368 | 37735 | 90522 |
| ERR | summary-bm25 | 40 | 0.275 | 0.350 | 0.400 | 0.318 | 0.000 | 0.000 | – | – | 4701 | 175 | 278 |
| ERR | raw-msg-lc | 40 | 0.825 | 0.950 | 0.975 | 0.890 | 0.525 | 0.975 | – | – | 7390 | 2098 | 3986 |
| ERR | raw-msg-code | 40 | 0.850 | 0.950 | 0.975 | 0.902 | 0.550 | 0.975 | – | – | 7403 | 2012 | 3946 |
| ERR | raw-exch-code | 40 | 0.850 | 0.975 | 0.975 | 0.908 | 0.550 | 0.975 | – | – | 8016 | 1709 | 2848 |
| ERR | raw-exch-code-newest | 40 | 0.700 | 0.800 | 0.975 | 0.787 | 0.550 | 0.975 | – | – | 8019 | 2196 | 4738 |
| ERR | raw-session-code | 40 | 0.800 | 0.925 | 0.950 | 0.858 | 0.475 | 0.950 | – | – | 4769 | 5868 | 9654 |
| ERR | raw-exch-code-sum3 | 40 | 0.750 | 0.900 | 0.950 | 0.829 | 0.500 | 0.925 | – | – | 8022 | 1825 | 3186 |
| ERR | raw-exch-code-k0.9b0.4 | 40 | 0.900 | 0.975 | 0.975 | 0.933 | 0.550 | 0.975 | – | – | 8072 | 2107 | 3683 |
| ERR | raw+summary-exch-code | 40 | 0.850 | 0.975 | 0.975 | 0.908 | 0.550 | 0.975 | – | – | 8016 | 1979 | 4098 |
| ERR | hybrid-lc+raw | 40 | 0.400 | 0.800 | 0.975 | 0.619 | 0.550 | 0.975 | – | – | 7970 | 21241 | 28408 |
| GOAL | lc-recall | 16 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | – | – | 6364 | 16730 | 17312 |
| GOAL | summary-bm25 | 16 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | – | – | 4199 | 140 | 328 |
| GOAL | raw-msg-lc | 16 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | – | – | 6581 | 1116 | 2980 |
| GOAL | raw-msg-code | 16 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | – | – | 6577 | 1232 | 3721 |
| GOAL | raw-exch-code | 16 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | – | – | 6820 | 928 | 2592 |
| GOAL | raw-exch-code-newest | 16 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | – | – | 7081 | 1115 | 2349 |
| GOAL | raw-session-code | 16 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | – | – | 4691 | 3099 | 6589 |
| GOAL | raw-exch-code-sum3 | 16 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | – | – | 7168 | 972 | 2144 |
| GOAL | raw-exch-code-k0.9b0.4 | 16 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | – | – | 6901 | 969 | 2107 |
| GOAL | raw+summary-exch-code | 16 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | – | – | 6733 | 907 | 2662 |
| GOAL | hybrid-lc+raw | 16 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | – | – | 7180 | 24083 | 34640 |
| NOTE | lc-recall | 40 | 0.825 | 0.925 | 1.000 | 0.888 | 1.000 | 1.000 | – | – | 8558 | 18178 | 22340 |
| NOTE | summary-bm25 | 40 | 0.900 | 0.975 | 1.000 | 0.940 | 0.725 | 1.000 | – | – | 4726 | 319 | 781 |
| NOTE | raw-msg-lc | 40 | 0.800 | 0.975 | 1.000 | 0.888 | 0.900 | 0.975 | – | – | 7916 | 1583 | 3540 |
| NOTE | raw-msg-code | 40 | 0.875 | 1.000 | 1.000 | 0.933 | 0.875 | 0.950 | – | – | 7910 | 1586 | 3979 |
| NOTE | raw-exch-code | 40 | 0.925 | 1.000 | 1.000 | 0.963 | 0.925 | 1.000 | – | – | 8020 | 1302 | 2969 |
| NOTE | raw-exch-code-newest | 40 | 0.875 | 0.900 | 1.000 | 0.909 | 0.925 | 1.000 | – | – | 8018 | 1560 | 4044 |
| NOTE | raw-session-code | 40 | 0.800 | 0.925 | 1.000 | 0.866 | 0.200 | 1.000 | – | – | 4811 | 5364 | 13922 |
| NOTE | raw-exch-code-sum3 | 40 | 0.850 | 0.950 | 1.000 | 0.907 | 0.925 | 1.000 | – | – | 8058 | 1348 | 3463 |
| NOTE | raw-exch-code-k0.9b0.4 | 40 | 0.875 | 1.000 | 1.000 | 0.938 | 0.925 | 1.000 | – | – | 8059 | 1411 | 3201 |
| NOTE | raw+summary-exch-code | 40 | 0.925 | 1.000 | 1.000 | 0.963 | 0.900 | 1.000 | – | – | 7992 | 1350 | 3076 |
| NOTE | hybrid-lc+raw | 40 | 0.850 | 1.000 | 1.000 | 0.917 | 1.000 | 1.000 | – | – | 8980 | 23190 | 37849 |

## Raw-evidence queries split by summary coverage
| Type | Method | N | R@1 | R@3 | R@8 | MRR | Ev snippet | Ev located | Latest@1 | FalseHit | Bytes | µs mean | µs p95 |
|---|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| CMD/covered=false | lc-recall | 38 | 0.079 | 0.158 | 0.474 | 0.176 | 0.000 | 0.000 | – | – | 8348 | 21319 | 30695 |
| CMD/covered=false | summary-bm25 | 38 | 0.105 | 0.289 | 0.500 | 0.210 | 0.000 | 0.000 | – | – | 4699 | 213 | 495 |
| CMD/covered=false | raw-msg-lc | 38 | 0.711 | 0.868 | 0.947 | 0.788 | 0.895 | 0.895 | – | – | 7469 | 2684 | 5100 |
| CMD/covered=false | raw-msg-code | 38 | 0.711 | 0.842 | 0.947 | 0.790 | 0.921 | 0.921 | – | – | 7396 | 2622 | 4754 |
| CMD/covered=false | raw-exch-code | 38 | 0.684 | 0.816 | 0.921 | 0.762 | 0.868 | 0.868 | – | – | 8320 | 1829 | 3373 |
| CMD/covered=false | raw-exch-code-newest | 38 | 0.500 | 0.658 | 0.868 | 0.619 | 0.842 | 0.842 | – | – | 8294 | 1893 | 2951 |
| CMD/covered=false | raw-session-code | 38 | 0.395 | 0.632 | 0.895 | 0.556 | 0.632 | 0.895 | – | – | 4928 | 5072 | 12827 |
| CMD/covered=false | raw-exch-code-sum3 | 38 | 0.500 | 0.789 | 0.868 | 0.634 | 0.816 | 0.816 | – | – | 8359 | 1917 | 3622 |
| CMD/covered=false | raw-exch-code-k0.9b0.4 | 38 | 0.553 | 0.789 | 0.921 | 0.681 | 0.895 | 0.895 | – | – | 8390 | 1908 | 3090 |
| CMD/covered=false | raw+summary-exch-code | 38 | 0.684 | 0.816 | 0.895 | 0.759 | 0.842 | 0.842 | – | – | 8358 | 2464 | 5502 |
| CMD/covered=false | hybrid-lc+raw | 38 | 0.263 | 0.658 | 0.868 | 0.474 | 0.842 | 0.842 | – | – | 8748 | 21927 | 30486 |
| CMD/covered=true | lc-recall | 2 | 0.500 | 1.000 | 1.000 | 0.667 | 0.000 | 0.000 | – | – | 9551 | 20458 | 21541 |
| CMD/covered=true | summary-bm25 | 2 | 1.000 | 1.000 | 1.000 | 1.000 | 0.000 | 0.000 | – | – | 4938 | 488 | 493 |
| CMD/covered=true | raw-msg-lc | 2 | 0.500 | 1.000 | 1.000 | 0.750 | 1.000 | 1.000 | – | – | 8024 | 3112 | 3399 |
| CMD/covered=true | raw-msg-code | 2 | 0.500 | 1.000 | 1.000 | 0.750 | 1.000 | 1.000 | – | – | 7976 | 3019 | 3455 |
| CMD/covered=true | raw-exch-code | 2 | 0.000 | 0.500 | 1.000 | 0.375 | 1.000 | 1.000 | – | – | 8630 | 2052 | 2191 |
| CMD/covered=true | raw-exch-code-newest | 2 | 0.000 | 0.500 | 1.000 | 0.350 | 1.000 | 1.000 | – | – | 8638 | 2025 | 2147 |
| CMD/covered=true | raw-session-code | 2 | 0.500 | 1.000 | 1.000 | 0.750 | 0.000 | 1.000 | – | – | 5098 | 5282 | 5287 |
| CMD/covered=true | raw-exch-code-sum3 | 2 | 0.000 | 1.000 | 1.000 | 0.417 | 1.000 | 1.000 | – | – | 8654 | 2010 | 2309 |
| CMD/covered=true | raw-exch-code-k0.9b0.4 | 2 | 0.000 | 1.000 | 1.000 | 0.417 | 1.000 | 1.000 | – | – | 8596 | 2646 | 2811 |
| CMD/covered=true | raw+summary-exch-code | 2 | 0.500 | 0.500 | 1.000 | 0.625 | 1.000 | 1.000 | – | – | 8630 | 3133 | 3342 |
| CMD/covered=true | hybrid-lc+raw | 2 | 0.500 | 1.000 | 1.000 | 0.667 | 1.000 | 1.000 | – | – | 9659 | 21348 | 23365 |
| ERR/covered=false | lc-recall | 39 | 0.256 | 0.308 | 0.359 | 0.285 | 0.000 | 0.000 | – | – | 7401 | 36715 | 90522 |
| ERR/covered=false | summary-bm25 | 39 | 0.256 | 0.333 | 0.385 | 0.301 | 0.000 | 0.000 | – | – | 4699 | 175 | 278 |
| ERR/covered=false | raw-msg-lc | 39 | 0.821 | 0.949 | 0.974 | 0.887 | 0.513 | 0.974 | – | – | 7385 | 2070 | 3986 |
| ERR/covered=false | raw-msg-code | 39 | 0.846 | 0.949 | 0.974 | 0.900 | 0.538 | 0.974 | – | – | 7399 | 2042 | 3946 |
| ERR/covered=false | raw-exch-code | 39 | 0.846 | 0.974 | 0.974 | 0.906 | 0.538 | 0.974 | – | – | 8020 | 1731 | 2848 |
| ERR/covered=false | raw-exch-code-newest | 39 | 0.718 | 0.795 | 0.974 | 0.795 | 0.538 | 0.974 | – | – | 8023 | 2215 | 4738 |
| ERR/covered=false | raw-session-code | 39 | 0.821 | 0.923 | 0.949 | 0.868 | 0.462 | 0.949 | – | – | 4775 | 5922 | 9654 |
| ERR/covered=false | raw-exch-code-sum3 | 39 | 0.744 | 0.897 | 0.949 | 0.824 | 0.487 | 0.923 | – | – | 8027 | 1849 | 3186 |
| ERR/covered=false | raw-exch-code-k0.9b0.4 | 39 | 0.897 | 0.974 | 0.974 | 0.932 | 0.538 | 0.974 | – | – | 8080 | 2137 | 3683 |
| ERR/covered=false | raw+summary-exch-code | 39 | 0.846 | 0.974 | 0.974 | 0.906 | 0.538 | 0.974 | – | – | 8020 | 2008 | 4098 |
| ERR/covered=false | hybrid-lc+raw | 39 | 0.385 | 0.795 | 0.974 | 0.609 | 0.538 | 0.974 | – | – | 7991 | 20202 | 26116 |
| ERR/covered=true | lc-recall | 1 | 1.000 | 1.000 | 1.000 | 1.000 | 0.000 | 0.000 | – | – | 6086 | 77488 | 77488 |
| ERR/covered=true | summary-bm25 | 1 | 1.000 | 1.000 | 1.000 | 1.000 | 0.000 | 0.000 | – | – | 4748 | 162 | 162 |
| ERR/covered=true | raw-msg-lc | 1 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | 7560 | 3184 | 3184 |
| ERR/covered=true | raw-msg-code | 1 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | 7560 | 818 | 818 |
| ERR/covered=true | raw-exch-code | 1 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | 7847 | 840 | 840 |
| ERR/covered=true | raw-exch-code-newest | 1 | 0.000 | 1.000 | 1.000 | 0.500 | 1.000 | 1.000 | – | – | 7847 | 1468 | 1468 |
| ERR/covered=true | raw-session-code | 1 | 0.000 | 1.000 | 1.000 | 0.500 | 1.000 | 1.000 | – | – | 4522 | 3778 | 3778 |
| ERR/covered=true | raw-exch-code-sum3 | 1 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | 7847 | 888 | 888 |
| ERR/covered=true | raw-exch-code-k0.9b0.4 | 1 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | 7766 | 946 | 946 |
| ERR/covered=true | raw+summary-exch-code | 1 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | 7847 | 852 | 852 |
| ERR/covered=true | hybrid-lc+raw | 1 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | 7145 | 61769 | 61769 |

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
| CMD | hit@8 | summary-bm25 | 40 | +0.025 | [+0.000, +0.075] |
| CMD | hit@8 | raw-msg-lc | 40 | +0.450 | [+0.300, +0.600] |
| CMD | hit@8 | raw-msg-code | 40 | +0.450 | [+0.300, +0.600] |
| CMD | hit@8 | raw-exch-code | 40 | +0.425 | [+0.275, +0.575] |
| CMD | hit@8 | raw-exch-code-newest | 40 | +0.375 | [+0.225, +0.525] |
| CMD | hit@8 | raw-session-code | 40 | +0.400 | [+0.250, +0.550] |
| CMD | hit@8 | raw-exch-code-sum3 | 40 | +0.375 | [+0.225, +0.525] |
| CMD | hit@8 | raw-exch-code-k0.9b0.4 | 40 | +0.425 | [+0.275, +0.575] |
| CMD | hit@8 | raw+summary-exch-code | 40 | +0.400 | [+0.250, +0.550] |
| CMD | hit@8 | hybrid-lc+raw | 40 | +0.375 | [+0.225, +0.525] |
| CMD | mrr | summary-bm25 | 40 | +0.048 | [-0.026, +0.122] |
| CMD | mrr | raw-msg-lc | 40 | +0.585 | [+0.465, +0.709] |
| CMD | mrr | raw-msg-code | 40 | +0.587 | [+0.467, +0.711] |
| CMD | mrr | raw-exch-code | 40 | +0.542 | [+0.411, +0.672] |
| CMD | mrr | raw-exch-code-newest | 40 | +0.405 | [+0.263, +0.551] |
| CMD | mrr | raw-session-code | 40 | +0.365 | [+0.246, +0.481] |
| CMD | mrr | raw-exch-code-sum3 | 40 | +0.422 | [+0.306, +0.543] |
| CMD | mrr | raw-exch-code-k0.9b0.4 | 40 | +0.467 | [+0.342, +0.594] |
| CMD | mrr | raw+summary-exch-code | 40 | +0.551 | [+0.425, +0.678] |
| CMD | mrr | hybrid-lc+raw | 40 | +0.283 | [+0.196, +0.370] |
| ERR | hit@8 | summary-bm25 | 40 | +0.025 | [-0.050, +0.100] |
| ERR | hit@8 | raw-msg-lc | 40 | +0.600 | [+0.450, +0.750] |
| ERR | hit@8 | raw-msg-code | 40 | +0.600 | [+0.450, +0.750] |
| ERR | hit@8 | raw-exch-code | 40 | +0.600 | [+0.450, +0.750] |
| ERR | hit@8 | raw-exch-code-newest | 40 | +0.600 | [+0.450, +0.750] |
| ERR | hit@8 | raw-session-code | 40 | +0.575 | [+0.425, +0.725] |
| ERR | hit@8 | raw-exch-code-sum3 | 40 | +0.575 | [+0.425, +0.725] |
| ERR | hit@8 | raw-exch-code-k0.9b0.4 | 40 | +0.600 | [+0.450, +0.750] |
| ERR | hit@8 | raw+summary-exch-code | 40 | +0.600 | [+0.450, +0.750] |
| ERR | hit@8 | hybrid-lc+raw | 40 | +0.600 | [+0.450, +0.750] |
| ERR | mrr | summary-bm25 | 40 | +0.015 | [-0.023, +0.053] |
| ERR | mrr | raw-msg-lc | 40 | +0.586 | [+0.438, +0.734] |
| ERR | mrr | raw-msg-code | 40 | +0.599 | [+0.450, +0.749] |
| ERR | mrr | raw-exch-code | 40 | +0.605 | [+0.451, +0.756] |
| ERR | mrr | raw-exch-code-newest | 40 | +0.484 | [+0.321, +0.662] |
| ERR | mrr | raw-session-code | 40 | +0.555 | [+0.414, +0.704] |
| ERR | mrr | raw-exch-code-sum3 | 40 | +0.525 | [+0.385, +0.671] |
| ERR | mrr | raw-exch-code-k0.9b0.4 | 40 | +0.630 | [+0.487, +0.772] |
| ERR | mrr | raw+summary-exch-code | 40 | +0.605 | [+0.451, +0.756] |
| ERR | mrr | hybrid-lc+raw | 40 | +0.316 | [+0.230, +0.403] |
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
| GOAL | mrr | raw-exch-code-sum3 | 16 | +0.000 | [+0.000, +0.000] |
| GOAL | mrr | raw-exch-code-k0.9b0.4 | 16 | +0.000 | [+0.000, +0.000] |
| GOAL | mrr | raw+summary-exch-code | 16 | +0.000 | [+0.000, +0.000] |
| GOAL | mrr | hybrid-lc+raw | 16 | +0.000 | [+0.000, +0.000] |
| NOTE | hit@8 | summary-bm25 | 40 | +0.000 | [+0.000, +0.000] |
| NOTE | hit@8 | raw-msg-lc | 40 | +0.000 | [+0.000, +0.000] |
| NOTE | hit@8 | raw-msg-code | 40 | +0.000 | [+0.000, +0.000] |
| NOTE | hit@8 | raw-exch-code | 40 | +0.000 | [+0.000, +0.000] |
| NOTE | hit@8 | raw-exch-code-newest | 40 | +0.000 | [+0.000, +0.000] |
| NOTE | hit@8 | raw-session-code | 40 | +0.000 | [+0.000, +0.000] |
| NOTE | hit@8 | raw-exch-code-sum3 | 40 | +0.000 | [+0.000, +0.000] |
| NOTE | hit@8 | raw-exch-code-k0.9b0.4 | 40 | +0.000 | [+0.000, +0.000] |
| NOTE | hit@8 | raw+summary-exch-code | 40 | +0.000 | [+0.000, +0.000] |
| NOTE | hit@8 | hybrid-lc+raw | 40 | +0.000 | [+0.000, +0.000] |
| NOTE | mrr | summary-bm25 | 40 | +0.051 | [-0.027, +0.133] |
| NOTE | mrr | raw-msg-lc | 40 | +0.000 | [-0.074, +0.077] |
| NOTE | mrr | raw-msg-code | 40 | +0.045 | [-0.033, +0.132] |
| NOTE | mrr | raw-exch-code | 40 | +0.074 | [-0.004, +0.161] |
| NOTE | mrr | raw-exch-code-newest | 40 | +0.021 | [-0.044, +0.086] |
| NOTE | mrr | raw-session-code | 40 | -0.022 | [-0.141, +0.088] |
| NOTE | mrr | raw-exch-code-sum3 | 40 | +0.019 | [-0.062, +0.105] |
| NOTE | mrr | raw-exch-code-k0.9b0.4 | 40 | +0.049 | [-0.037, +0.141] |
| NOTE | mrr | raw+summary-exch-code | 40 | +0.074 | [-0.004, +0.161] |
| NOTE | mrr | hybrid-lc+raw | 40 | +0.028 | [-0.018, +0.079] |

## Abstention threshold sweep
| Method | τ | FalseHit | R@1 answered | Answered |
|---|---:|---:|---:|---:|
| lc-recall | 0.0 | 1.000 | 0.471 | 1.000 |
| lc-recall | 0.2 | 1.000 | 0.471 | 1.000 |
| lc-recall | 0.4 | 1.000 | 0.471 | 1.000 |
| lc-recall | 0.5 | 1.000 | 0.471 | 1.000 |
| lc-recall | 0.6 | 1.000 | 0.471 | 1.000 |
| lc-recall | 0.7 | 1.000 | 0.471 | 1.000 |
| lc-recall | 0.8 | 1.000 | 0.471 | 1.000 |
| lc-recall | 0.9 | 1.000 | 0.471 | 1.000 |
| lc-recall | 1.0 | 1.000 | 0.471 | 1.000 |
| summary-bm25 | 0.0 | 1.000 | 0.507 | 1.000 |
| summary-bm25 | 0.2 | 1.000 | 0.507 | 0.993 |
| summary-bm25 | 0.4 | 0.675 | 0.507 | 0.853 |
| summary-bm25 | 0.5 | 0.500 | 0.471 | 0.721 |
| summary-bm25 | 0.6 | 0.350 | 0.449 | 0.647 |
| summary-bm25 | 0.7 | 0.275 | 0.426 | 0.566 |
| summary-bm25 | 0.8 | 0.075 | 0.412 | 0.485 |
| summary-bm25 | 0.9 | 0.025 | 0.390 | 0.441 |
| summary-bm25 | 1.0 | 0.025 | 0.368 | 0.412 |
| raw-msg-lc | 0.0 | 1.000 | 0.801 | 1.000 |
| raw-msg-lc | 0.2 | 1.000 | 0.801 | 1.000 |
| raw-msg-lc | 0.4 | 0.875 | 0.801 | 1.000 |
| raw-msg-lc | 0.5 | 0.750 | 0.801 | 1.000 |
| raw-msg-lc | 0.6 | 0.650 | 0.801 | 1.000 |
| raw-msg-lc | 0.7 | 0.500 | 0.801 | 1.000 |
| raw-msg-lc | 0.8 | 0.375 | 0.787 | 0.985 |
| raw-msg-lc | 0.9 | 0.225 | 0.757 | 0.919 |
| raw-msg-lc | 1.0 | 0.225 | 0.743 | 0.904 |
| raw-msg-code | 0.0 | 1.000 | 0.831 | 1.000 |
| raw-msg-code | 0.2 | 1.000 | 0.831 | 1.000 |
| raw-msg-code | 0.4 | 0.875 | 0.831 | 1.000 |
| raw-msg-code | 0.5 | 0.725 | 0.831 | 1.000 |
| raw-msg-code | 0.6 | 0.625 | 0.831 | 1.000 |
| raw-msg-code | 0.7 | 0.425 | 0.831 | 1.000 |
| raw-msg-code | 0.8 | 0.350 | 0.824 | 0.985 |
| raw-msg-code | 0.9 | 0.250 | 0.809 | 0.963 |
| raw-msg-code | 1.0 | 0.250 | 0.779 | 0.912 |
| raw-exch-code | 0.0 | 1.000 | 0.831 | 1.000 |
| raw-exch-code | 0.2 | 1.000 | 0.831 | 1.000 |
| raw-exch-code | 0.4 | 0.900 | 0.831 | 1.000 |
| raw-exch-code | 0.5 | 0.750 | 0.831 | 1.000 |
| raw-exch-code | 0.6 | 0.650 | 0.831 | 1.000 |
| raw-exch-code | 0.7 | 0.550 | 0.831 | 1.000 |
| raw-exch-code | 0.8 | 0.450 | 0.824 | 0.985 |
| raw-exch-code | 0.9 | 0.375 | 0.809 | 0.963 |
| raw-exch-code | 1.0 | 0.350 | 0.779 | 0.919 |
| raw-exch-code-newest | 0.0 | 1.000 | 0.721 | 1.000 |
| raw-exch-code-newest | 0.2 | 1.000 | 0.721 | 1.000 |
| raw-exch-code-newest | 0.4 | 0.900 | 0.721 | 1.000 |
| raw-exch-code-newest | 0.5 | 0.750 | 0.721 | 1.000 |
| raw-exch-code-newest | 0.6 | 0.650 | 0.721 | 1.000 |
| raw-exch-code-newest | 0.7 | 0.550 | 0.721 | 1.000 |
| raw-exch-code-newest | 0.8 | 0.450 | 0.721 | 0.985 |
| raw-exch-code-newest | 0.9 | 0.375 | 0.706 | 0.963 |
| raw-exch-code-newest | 1.0 | 0.350 | 0.684 | 0.919 |
| raw-session-code | 0.0 | 1.000 | 0.706 | 1.000 |
| raw-session-code | 0.2 | 1.000 | 0.706 | 1.000 |
| raw-session-code | 0.4 | 1.000 | 0.706 | 1.000 |
| raw-session-code | 0.5 | 0.975 | 0.706 | 1.000 |
| raw-session-code | 0.6 | 0.925 | 0.706 | 1.000 |
| raw-session-code | 0.7 | 0.750 | 0.706 | 1.000 |
| raw-session-code | 0.8 | 0.700 | 0.706 | 0.985 |
| raw-session-code | 0.9 | 0.700 | 0.699 | 0.978 |
| raw-session-code | 1.0 | 0.700 | 0.691 | 0.963 |
| raw-exch-code-sum3 | 0.0 | 1.000 | 0.728 | 1.000 |
| raw-exch-code-sum3 | 0.2 | 1.000 | 0.728 | 1.000 |
| raw-exch-code-sum3 | 0.4 | 0.875 | 0.728 | 1.000 |
| raw-exch-code-sum3 | 0.5 | 0.775 | 0.728 | 1.000 |
| raw-exch-code-sum3 | 0.6 | 0.575 | 0.728 | 0.985 |
| raw-exch-code-sum3 | 0.7 | 0.500 | 0.728 | 0.971 |
| raw-exch-code-sum3 | 0.8 | 0.450 | 0.721 | 0.904 |
| raw-exch-code-sum3 | 0.9 | 0.375 | 0.706 | 0.868 |
| raw-exch-code-sum3 | 1.0 | 0.325 | 0.676 | 0.816 |
| raw-exch-code-k0.9b0.4 | 0.0 | 1.000 | 0.794 | 1.000 |
| raw-exch-code-k0.9b0.4 | 0.2 | 1.000 | 0.794 | 1.000 |
| raw-exch-code-k0.9b0.4 | 0.4 | 0.975 | 0.794 | 1.000 |
| raw-exch-code-k0.9b0.4 | 0.5 | 0.800 | 0.794 | 1.000 |
| raw-exch-code-k0.9b0.4 | 0.6 | 0.700 | 0.794 | 1.000 |
| raw-exch-code-k0.9b0.4 | 0.7 | 0.675 | 0.794 | 1.000 |
| raw-exch-code-k0.9b0.4 | 0.8 | 0.600 | 0.794 | 0.985 |
| raw-exch-code-k0.9b0.4 | 0.9 | 0.450 | 0.787 | 0.978 |
| raw-exch-code-k0.9b0.4 | 1.0 | 0.400 | 0.765 | 0.941 |
| raw+summary-exch-code | 0.0 | 1.000 | 0.838 | 1.000 |
| raw+summary-exch-code | 0.2 | 1.000 | 0.838 | 1.000 |
| raw+summary-exch-code | 0.4 | 0.900 | 0.838 | 1.000 |
| raw+summary-exch-code | 0.5 | 0.750 | 0.838 | 1.000 |
| raw+summary-exch-code | 0.6 | 0.650 | 0.838 | 1.000 |
| raw+summary-exch-code | 0.7 | 0.550 | 0.838 | 1.000 |
| raw+summary-exch-code | 0.8 | 0.450 | 0.831 | 0.985 |
| raw+summary-exch-code | 0.9 | 0.375 | 0.809 | 0.956 |
| raw+summary-exch-code | 1.0 | 0.350 | 0.779 | 0.912 |
| hybrid-lc+raw | 0.0 | 1.000 | 0.566 | 1.000 |
| hybrid-lc+raw | 0.2 | 1.000 | 0.566 | 1.000 |
| hybrid-lc+raw | 0.4 | 0.900 | 0.566 | 1.000 |
| hybrid-lc+raw | 0.5 | 0.750 | 0.566 | 1.000 |
| hybrid-lc+raw | 0.6 | 0.650 | 0.566 | 1.000 |
| hybrid-lc+raw | 0.7 | 0.550 | 0.566 | 1.000 |
| hybrid-lc+raw | 0.8 | 0.450 | 0.551 | 0.985 |
| hybrid-lc+raw | 0.9 | 0.375 | 0.529 | 0.963 |
| hybrid-lc+raw | 1.0 | 0.350 | 0.507 | 0.919 |

## Agent-driven exploration (recall then read_thread pages) vs one raw-log call
| Type | N | Found via recall+pages | Oracle calls | Oracle bytes | Exhaustive calls | Exhaustive bytes | Raw call located | Raw call bytes |
|---|---:|---:|---:|---:|---:|---:|---:|---:|
| ERR | 40 | 0.300 | 3.58 | 86347 | 6.67 | 163050 | 0.975 | 8016 |
| CMD | 40 | 0.500 | 2.90 | 65109 | 11.80 | 300506 | 0.875 | 8336 |
| NOTE | 40 | 1.000 | 2.30 | 48271 | 2.90 | 63087 | 1.000 | 8020 |
