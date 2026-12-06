## Corpus
- world 0: 212 sessions, 6569 messages, raw 10863433 B, summary fields 282191 B; notes 88, brief 0, final 141, resolution 138; units map[raw+summary-exch-code:5372 raw-exch-code:5160 raw-exch-code-k0.9b0.4:5160 raw-exch-code-sum3:5160 raw-msg-code:8548 raw-msg-lc:8548 raw-session-code:212 summary-bm25:212]; build ms map[raw+summary-exch-code:950.247 raw-exch-code:919.956 raw-exch-code-k0.9b0.4:1168.846 raw-exch-code-sum3:1052.975 raw-msg-code:881.101 raw-msg-lc:954.24 raw-session-code:951.133 summary-bm25:18.529]

## Evidence atoms also present in their session's summary fields (H1)
- ERR: 2698 atoms; verbatim in summary 6 (0.002); ≥80% of tokens in summary 54 (0.020)
- CMD: 1767 atoms; verbatim in summary 0 (0.000); ≥80% of tokens in summary 43 (0.024)

## Retrieval by query type
| Type | Method | N | R@1 | R@3 | R@8 | MRR | Ev snippet | Ev located | Latest@1 | FalseHit | Bytes | µs mean | µs p95 |
|---|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| ABSTAIN | lc-recall | 40 | – | – | – | – | – | – | – | 1.000 | 7486 | 23028 | 36431 |
| ABSTAIN | summary-bm25 | 40 | – | – | – | – | – | – | – | 1.000 | 4643 | 173 | 306 |
| ABSTAIN | raw-msg-lc | 40 | – | – | – | – | – | – | – | 1.000 | 7606 | 2207 | 5341 |
| ABSTAIN | raw-msg-code | 40 | – | – | – | – | – | – | – | 1.000 | 7594 | 2884 | 8859 |
| ABSTAIN | raw-exch-code | 40 | – | – | – | – | – | – | – | 1.000 | 7993 | 1629 | 2799 |
| ABSTAIN | raw-exch-code-newest | 40 | – | – | – | – | – | – | – | 1.000 | 8010 | 2399 | 6106 |
| ABSTAIN | raw-session-code | 40 | – | – | – | – | – | – | – | 1.000 | 4805 | 9512 | 38837 |
| ABSTAIN | raw-exch-code-sum3 | 40 | – | – | – | – | – | – | – | 1.000 | 8017 | 2025 | 4275 |
| ABSTAIN | raw-exch-code-k0.9b0.4 | 40 | – | – | – | – | – | – | – | 1.000 | 8014 | 2209 | 4782 |
| ABSTAIN | raw+summary-exch-code | 40 | – | – | – | – | – | – | – | 1.000 | 7999 | 1654 | 3018 |
| ABSTAIN | hybrid-lc+raw | 40 | – | – | – | – | – | – | – | 1.000 | 8230 | 23623 | 46650 |
| ABSTAIN | embed-exch | 40 | – | – | – | – | – | – | – | 1.000 | 7899 | 12582 | 15952 |
| ABSTAIN | hybrid-raw+embed | 40 | – | – | – | – | – | – | – | 1.000 | 8033 | 13555 | 15345 |
| ABSTAIN | hybrid-lc+raw+embed | 40 | – | – | – | – | – | – | – | 1.000 | 8348 | 33920 | 58326 |
| CMD | lc-recall | 40 | 0.075 | 0.125 | 0.250 | 0.115 | 0.000 | 0.000 | – | – | 8230 | 18038 | 23017 |
| CMD | summary-bm25 | 40 | 0.075 | 0.125 | 0.250 | 0.116 | 0.000 | 0.000 | – | – | 4658 | 199 | 357 |
| CMD | raw-msg-lc | 40 | 0.625 | 0.800 | 0.875 | 0.702 | 0.850 | 0.850 | – | – | 7449 | 2815 | 4231 |
| CMD | raw-msg-code | 40 | 0.550 | 0.725 | 0.875 | 0.658 | 0.850 | 0.850 | – | – | 7465 | 2712 | 3730 |
| CMD | raw-exch-code | 40 | 0.475 | 0.625 | 0.825 | 0.564 | 0.725 | 0.725 | – | – | 8368 | 1662 | 2462 |
| CMD | raw-exch-code-newest | 40 | 0.425 | 0.700 | 0.800 | 0.557 | 0.700 | 0.700 | – | – | 8353 | 2093 | 6710 |
| CMD | raw-session-code | 40 | 0.425 | 0.600 | 0.725 | 0.525 | 0.475 | 0.725 | – | – | 4882 | 8320 | 19128 |
| CMD | raw-exch-code-sum3 | 40 | 0.375 | 0.600 | 0.775 | 0.513 | 0.650 | 0.650 | – | – | 8399 | 2820 | 9675 |
| CMD | raw-exch-code-k0.9b0.4 | 40 | 0.575 | 0.625 | 0.800 | 0.622 | 0.775 | 0.775 | – | – | 8414 | 4094 | 17360 |
| CMD | raw+summary-exch-code | 40 | 0.475 | 0.625 | 0.825 | 0.560 | 0.725 | 0.725 | – | – | 8392 | 2089 | 4259 |
| CMD | hybrid-lc+raw | 40 | 0.075 | 0.375 | 0.700 | 0.279 | 0.600 | 0.600 | – | – | 8616 | 22780 | 44202 |
| CMD | embed-exch | 40 | 0.225 | 0.350 | 0.600 | 0.339 | 0.550 | 0.550 | – | – | 8267 | 11870 | 13469 |
| CMD | hybrid-raw+embed | 40 | 0.425 | 0.575 | 0.825 | 0.533 | 0.775 | 0.775 | – | – | 8379 | 13413 | 14662 |
| CMD | hybrid-lc+raw+embed | 40 | 0.200 | 0.500 | 0.800 | 0.389 | 0.700 | 0.700 | – | – | 8713 | 30479 | 34162 |
| ERR | lc-recall | 40 | 0.125 | 0.250 | 0.325 | 0.194 | 0.000 | 0.000 | – | – | 7278 | 17571 | 22048 |
| ERR | summary-bm25 | 40 | 0.125 | 0.225 | 0.275 | 0.180 | 0.000 | 0.000 | – | – | 4675 | 191 | 573 |
| ERR | raw-msg-lc | 40 | 0.900 | 0.975 | 0.975 | 0.933 | 0.625 | 0.950 | – | – | 7197 | 1639 | 3314 |
| ERR | raw-msg-code | 40 | 0.925 | 0.975 | 0.975 | 0.946 | 0.650 | 0.975 | – | – | 7235 | 1693 | 3301 |
| ERR | raw-exch-code | 40 | 0.900 | 0.950 | 0.975 | 0.931 | 0.625 | 0.950 | – | – | 8032 | 1819 | 3788 |
| ERR | raw-exch-code-newest | 40 | 0.825 | 0.950 | 1.000 | 0.898 | 0.650 | 0.975 | – | – | 8031 | 1621 | 2864 |
| ERR | raw-session-code | 40 | 0.850 | 0.900 | 0.975 | 0.888 | 0.600 | 0.975 | – | – | 4775 | 6954 | 16246 |
| ERR | raw-exch-code-sum3 | 40 | 0.825 | 0.900 | 0.950 | 0.875 | 0.600 | 0.925 | – | – | 7945 | 2060 | 4035 |
| ERR | raw-exch-code-k0.9b0.4 | 40 | 0.850 | 0.975 | 0.975 | 0.912 | 0.625 | 0.950 | – | – | 8053 | 3830 | 9355 |
| ERR | raw+summary-exch-code | 40 | 0.900 | 0.950 | 0.975 | 0.931 | 0.625 | 0.950 | – | – | 8031 | 1734 | 3077 |
| ERR | hybrid-lc+raw | 40 | 0.325 | 0.725 | 1.000 | 0.582 | 0.625 | 0.950 | – | – | 8071 | 22172 | 29538 |
| ERR | embed-exch | 40 | 0.550 | 0.700 | 0.900 | 0.657 | 0.425 | 0.750 | – | – | 7939 | 14952 | 28340 |
| ERR | hybrid-raw+embed | 40 | 0.800 | 0.925 | 0.975 | 0.865 | 0.600 | 0.950 | – | – | 8014 | 14244 | 17167 |
| ERR | hybrid-lc+raw+embed | 40 | 0.675 | 0.850 | 0.975 | 0.789 | 0.600 | 0.950 | – | – | 8409 | 30966 | 37012 |
| GOAL | lc-recall | 16 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | – | – | 6271 | 23691 | 28956 |
| GOAL | summary-bm25 | 16 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | – | – | 4187 | 117 | 250 |
| GOAL | raw-msg-lc | 16 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | – | – | 6450 | 1147 | 1930 |
| GOAL | raw-msg-code | 16 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | – | – | 6416 | 907 | 2476 |
| GOAL | raw-exch-code | 16 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | – | – | 6698 | 759 | 1503 |
| GOAL | raw-exch-code-newest | 16 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | – | – | 6926 | 989 | 2333 |
| GOAL | raw-session-code | 16 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | – | – | 4664 | 5499 | 15589 |
| GOAL | raw-exch-code-sum3 | 16 | 0.938 | 0.938 | 1.000 | 0.948 | – | – | – | – | 7064 | 900 | 2162 |
| GOAL | raw-exch-code-k0.9b0.4 | 16 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | – | – | 6791 | 843 | 1766 |
| GOAL | raw+summary-exch-code | 16 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | – | – | 6837 | 1023 | 2023 |
| GOAL | hybrid-lc+raw | 16 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | – | – | 7129 | 18896 | 23216 |
| GOAL | embed-exch | 16 | 0.812 | 0.875 | 0.875 | 0.844 | – | – | – | – | 6831 | 13387 | 22498 |
| GOAL | hybrid-raw+embed | 16 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | – | – | 6963 | 13016 | 18592 |
| GOAL | hybrid-lc+raw+embed | 16 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | – | – | 7153 | 29258 | 31360 |
| NOTE | lc-recall | 40 | 0.850 | 0.925 | 1.000 | 0.904 | 1.000 | 1.000 | – | – | 9149 | 26575 | 86679 |
| NOTE | summary-bm25 | 40 | 0.825 | 0.925 | 1.000 | 0.890 | 0.650 | 1.000 | – | – | 4674 | 297 | 701 |
| NOTE | raw-msg-lc | 40 | 0.850 | 0.950 | 1.000 | 0.910 | 0.850 | 0.950 | – | – | 7866 | 1549 | 2878 |
| NOTE | raw-msg-code | 40 | 0.900 | 0.950 | 1.000 | 0.935 | 0.875 | 0.975 | – | – | 7856 | 1612 | 3351 |
| NOTE | raw-exch-code | 40 | 0.900 | 0.975 | 1.000 | 0.937 | 0.900 | 1.000 | – | – | 8014 | 1217 | 2057 |
| NOTE | raw-exch-code-newest | 40 | 0.725 | 0.950 | 1.000 | 0.837 | 0.900 | 1.000 | – | – | 8015 | 2382 | 9460 |
| NOTE | raw-session-code | 40 | 0.725 | 0.925 | 1.000 | 0.824 | 0.300 | 1.000 | – | – | 4758 | 9738 | 33483 |
| NOTE | raw-exch-code-sum3 | 40 | 0.900 | 0.950 | 1.000 | 0.932 | 0.900 | 1.000 | – | – | 8025 | 1501 | 3471 |
| NOTE | raw-exch-code-k0.9b0.4 | 40 | 0.925 | 0.950 | 1.000 | 0.947 | 0.900 | 1.000 | – | – | 8043 | 3288 | 13107 |
| NOTE | raw+summary-exch-code | 40 | 0.925 | 0.975 | 1.000 | 0.950 | 0.925 | 1.000 | – | – | 8012 | 1353 | 2516 |
| NOTE | hybrid-lc+raw | 40 | 0.925 | 0.975 | 1.000 | 0.945 | 1.000 | 1.000 | – | – | 9240 | 18202 | 22781 |
| NOTE | embed-exch | 40 | 0.350 | 0.650 | 0.950 | 0.549 | 0.675 | 0.725 | – | – | 7982 | 12141 | 13874 |
| NOTE | hybrid-raw+embed | 40 | 0.725 | 0.900 | 1.000 | 0.830 | 0.900 | 1.000 | – | – | 8060 | 14101 | 21579 |
| NOTE | hybrid-lc+raw+embed | 40 | 0.900 | 0.950 | 1.000 | 0.931 | 1.000 | 1.000 | – | – | 9328 | 31280 | 38918 |

## Raw-evidence queries split by summary coverage
| Type | Method | N | R@1 | R@3 | R@8 | MRR | Ev snippet | Ev located | Latest@1 | FalseHit | Bytes | µs mean | µs p95 |
|---|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| CMD/covered=false | lc-recall | 39 | 0.077 | 0.128 | 0.231 | 0.115 | 0.000 | 0.000 | – | – | 8235 | 17985 | 23017 |
| CMD/covered=false | summary-bm25 | 39 | 0.077 | 0.128 | 0.231 | 0.115 | 0.000 | 0.000 | – | – | 4655 | 199 | 357 |
| CMD/covered=false | raw-msg-lc | 39 | 0.641 | 0.795 | 0.872 | 0.711 | 0.846 | 0.846 | – | – | 7437 | 2808 | 4231 |
| CMD/covered=false | raw-msg-code | 39 | 0.564 | 0.744 | 0.872 | 0.668 | 0.846 | 0.846 | – | – | 7449 | 2694 | 3730 |
| CMD/covered=false | raw-exch-code | 39 | 0.487 | 0.641 | 0.821 | 0.574 | 0.718 | 0.718 | – | – | 8359 | 1647 | 2462 |
| CMD/covered=false | raw-exch-code-newest | 39 | 0.436 | 0.718 | 0.795 | 0.565 | 0.692 | 0.692 | – | – | 8343 | 2077 | 6710 |
| CMD/covered=false | raw-session-code | 39 | 0.410 | 0.590 | 0.718 | 0.512 | 0.462 | 0.718 | – | – | 4881 | 8053 | 19128 |
| CMD/covered=false | raw-exch-code-sum3 | 39 | 0.385 | 0.590 | 0.769 | 0.513 | 0.641 | 0.641 | – | – | 8391 | 2824 | 9675 |
| CMD/covered=false | raw-exch-code-k0.9b0.4 | 39 | 0.590 | 0.641 | 0.795 | 0.632 | 0.769 | 0.769 | – | – | 8407 | 4096 | 17360 |
| CMD/covered=false | raw+summary-exch-code | 39 | 0.487 | 0.641 | 0.821 | 0.569 | 0.718 | 0.718 | – | – | 8384 | 2076 | 4259 |
| CMD/covered=false | hybrid-lc+raw | 39 | 0.077 | 0.385 | 0.692 | 0.281 | 0.590 | 0.590 | – | – | 8612 | 22872 | 44202 |
| CMD/covered=false | embed-exch | 39 | 0.231 | 0.359 | 0.590 | 0.344 | 0.564 | 0.564 | – | – | 8258 | 11872 | 13469 |
| CMD/covered=false | hybrid-raw+embed | 39 | 0.436 | 0.590 | 0.821 | 0.543 | 0.769 | 0.769 | – | – | 8367 | 13397 | 14662 |
| CMD/covered=false | hybrid-lc+raw+embed | 39 | 0.205 | 0.513 | 0.795 | 0.394 | 0.692 | 0.692 | – | – | 8710 | 30385 | 33012 |
| CMD/covered=true | lc-recall | 1 | 0.000 | 0.000 | 1.000 | 0.125 | 0.000 | 0.000 | – | – | 8007 | 20141 | 20141 |
| CMD/covered=true | summary-bm25 | 1 | 0.000 | 0.000 | 1.000 | 0.143 | 0.000 | 0.000 | – | – | 4770 | 233 | 233 |
| CMD/covered=true | raw-msg-lc | 1 | 0.000 | 1.000 | 1.000 | 0.333 | 1.000 | 1.000 | – | – | 7925 | 3090 | 3090 |
| CMD/covered=true | raw-msg-code | 1 | 0.000 | 0.000 | 1.000 | 0.250 | 1.000 | 1.000 | – | – | 8083 | 3440 | 3440 |
| CMD/covered=true | raw-exch-code | 1 | 0.000 | 0.000 | 1.000 | 0.200 | 1.000 | 1.000 | – | – | 8708 | 2257 | 2257 |
| CMD/covered=true | raw-exch-code-newest | 1 | 0.000 | 0.000 | 1.000 | 0.250 | 1.000 | 1.000 | – | – | 8752 | 2682 | 2682 |
| CMD/covered=true | raw-session-code | 1 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | 4943 | 18767 | 18767 |
| CMD/covered=true | raw-exch-code-sum3 | 1 | 0.000 | 1.000 | 1.000 | 0.500 | 1.000 | 1.000 | – | – | 8729 | 2657 | 2657 |
| CMD/covered=true | raw-exch-code-k0.9b0.4 | 1 | 0.000 | 0.000 | 1.000 | 0.250 | 1.000 | 1.000 | – | – | 8690 | 4012 | 4012 |
| CMD/covered=true | raw+summary-exch-code | 1 | 0.000 | 0.000 | 1.000 | 0.200 | 1.000 | 1.000 | – | – | 8708 | 2576 | 2576 |
| CMD/covered=true | hybrid-lc+raw | 1 | 0.000 | 0.000 | 1.000 | 0.167 | 1.000 | 1.000 | – | – | 8761 | 19201 | 19201 |
| CMD/covered=true | embed-exch | 1 | 0.000 | 0.000 | 1.000 | 0.167 | 0.000 | 0.000 | – | – | 8631 | 11801 | 11801 |
| CMD/covered=true | hybrid-raw+embed | 1 | 0.000 | 0.000 | 1.000 | 0.167 | 1.000 | 1.000 | – | – | 8825 | 14061 | 14061 |
| CMD/covered=true | hybrid-lc+raw+embed | 1 | 0.000 | 0.000 | 1.000 | 0.167 | 1.000 | 1.000 | – | – | 8814 | 34162 | 34162 |
| ERR/covered=false | lc-recall | 38 | 0.079 | 0.211 | 0.289 | 0.151 | 0.000 | 0.000 | – | – | 7239 | 17616 | 22048 |
| ERR/covered=false | summary-bm25 | 38 | 0.079 | 0.184 | 0.237 | 0.137 | 0.000 | 0.000 | – | – | 4677 | 189 | 573 |
| ERR/covered=false | raw-msg-lc | 38 | 0.895 | 0.974 | 0.974 | 0.930 | 0.605 | 0.947 | – | – | 7165 | 1630 | 3314 |
| ERR/covered=false | raw-msg-code | 38 | 0.921 | 0.974 | 0.974 | 0.943 | 0.632 | 0.974 | – | – | 7195 | 1700 | 3301 |
| ERR/covered=false | raw-exch-code | 38 | 0.895 | 0.947 | 0.974 | 0.928 | 0.605 | 0.947 | – | – | 8023 | 1838 | 3788 |
| ERR/covered=false | raw-exch-code-newest | 38 | 0.842 | 0.947 | 1.000 | 0.906 | 0.632 | 0.974 | – | – | 8022 | 1630 | 2864 |
| ERR/covered=false | raw-session-code | 38 | 0.842 | 0.895 | 0.974 | 0.882 | 0.579 | 0.974 | – | – | 4774 | 7119 | 16246 |
| ERR/covered=false | raw-exch-code-sum3 | 38 | 0.816 | 0.895 | 0.947 | 0.868 | 0.579 | 0.921 | – | – | 7930 | 2091 | 4035 |
| ERR/covered=false | raw-exch-code-k0.9b0.4 | 38 | 0.868 | 0.974 | 0.974 | 0.921 | 0.605 | 0.947 | – | – | 8046 | 3965 | 9355 |
| ERR/covered=false | raw+summary-exch-code | 38 | 0.895 | 0.947 | 0.974 | 0.928 | 0.605 | 0.947 | – | – | 8022 | 1748 | 3077 |
| ERR/covered=false | hybrid-lc+raw | 38 | 0.289 | 0.711 | 1.000 | 0.560 | 0.605 | 0.947 | – | – | 8058 | 22189 | 29538 |
| ERR/covered=false | embed-exch | 38 | 0.553 | 0.684 | 0.895 | 0.652 | 0.395 | 0.737 | – | – | 7950 | 15084 | 28340 |
| ERR/covered=false | hybrid-raw+embed | 38 | 0.789 | 0.921 | 0.974 | 0.857 | 0.579 | 0.947 | – | – | 8017 | 14300 | 17167 |
| ERR/covered=false | hybrid-lc+raw+embed | 38 | 0.658 | 0.842 | 0.974 | 0.778 | 0.579 | 0.947 | – | – | 8418 | 30992 | 37012 |
| ERR/covered=true | lc-recall | 2 | 1.000 | 1.000 | 1.000 | 1.000 | 0.000 | 0.000 | – | – | 8012 | 16732 | 17282 |
| ERR/covered=true | summary-bm25 | 2 | 1.000 | 1.000 | 1.000 | 1.000 | 0.000 | 0.000 | – | – | 4639 | 238 | 308 |
| ERR/covered=true | raw-msg-lc | 2 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | 7812 | 1812 | 2739 |
| ERR/covered=true | raw-msg-code | 2 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | 7982 | 1568 | 2741 |
| ERR/covered=true | raw-exch-code | 2 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | 8208 | 1472 | 2240 |
| ERR/covered=true | raw-exch-code-newest | 2 | 0.500 | 1.000 | 1.000 | 0.750 | 1.000 | 1.000 | – | – | 8208 | 1460 | 2572 |
| ERR/covered=true | raw-session-code | 2 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | 4786 | 3816 | 5304 |
| ERR/covered=true | raw-exch-code-sum3 | 2 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | 8221 | 1469 | 2555 |
| ERR/covered=true | raw-exch-code-k0.9b0.4 | 2 | 0.500 | 1.000 | 1.000 | 0.750 | 1.000 | 1.000 | – | – | 8192 | 1254 | 2137 |
| ERR/covered=true | raw+summary-exch-code | 2 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | 8208 | 1466 | 2558 |
| ERR/covered=true | hybrid-lc+raw | 2 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | 8321 | 21852 | 23898 |
| ERR/covered=true | embed-exch | 2 | 0.500 | 1.000 | 1.000 | 0.750 | 1.000 | 1.000 | – | – | 7725 | 12436 | 12955 |
| ERR/covered=true | hybrid-raw+embed | 2 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | 7960 | 13184 | 14188 |
| ERR/covered=true | hybrid-lc+raw+embed | 2 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | 8232 | 30478 | 31613 |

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
| ABSTAIN | falseHit | embed-exch | 40 | +0.000 | [+0.000, +0.000] |
| ABSTAIN | falseHit | hybrid-raw+embed | 40 | +0.000 | [+0.000, +0.000] |
| ABSTAIN | falseHit | hybrid-lc+raw+embed | 40 | +0.000 | [+0.000, +0.000] |
| CMD | hit@8 | summary-bm25 | 40 | +0.000 | [-0.075, +0.075] |
| CMD | hit@8 | raw-msg-lc | 40 | +0.625 | [+0.450, +0.775] |
| CMD | hit@8 | raw-msg-code | 40 | +0.625 | [+0.450, +0.775] |
| CMD | hit@8 | raw-exch-code | 40 | +0.575 | [+0.400, +0.750] |
| CMD | hit@8 | raw-exch-code-newest | 40 | +0.550 | [+0.375, +0.700] |
| CMD | hit@8 | raw-session-code | 40 | +0.475 | [+0.325, +0.650] |
| CMD | hit@8 | raw-exch-code-sum3 | 40 | +0.525 | [+0.350, +0.675] |
| CMD | hit@8 | raw-exch-code-k0.9b0.4 | 40 | +0.550 | [+0.375, +0.700] |
| CMD | hit@8 | raw+summary-exch-code | 40 | +0.575 | [+0.400, +0.750] |
| CMD | hit@8 | hybrid-lc+raw | 40 | +0.450 | [+0.275, +0.625] |
| CMD | hit@8 | embed-exch | 40 | +0.350 | [+0.150, +0.550] |
| CMD | hit@8 | hybrid-raw+embed | 40 | +0.575 | [+0.400, +0.750] |
| CMD | hit@8 | hybrid-lc+raw+embed | 40 | +0.550 | [+0.400, +0.700] |
| CMD | mrr | summary-bm25 | 40 | +0.001 | [-0.062, +0.061] |
| CMD | mrr | raw-msg-lc | 40 | +0.587 | [+0.439, +0.720] |
| CMD | mrr | raw-msg-code | 40 | +0.542 | [+0.396, +0.675] |
| CMD | mrr | raw-exch-code | 40 | +0.449 | [+0.286, +0.597] |
| CMD | mrr | raw-exch-code-newest | 40 | +0.442 | [+0.296, +0.575] |
| CMD | mrr | raw-session-code | 40 | +0.409 | [+0.266, +0.545] |
| CMD | mrr | raw-exch-code-sum3 | 40 | +0.397 | [+0.247, +0.535] |
| CMD | mrr | raw-exch-code-k0.9b0.4 | 40 | +0.507 | [+0.347, +0.657] |
| CMD | mrr | raw+summary-exch-code | 40 | +0.445 | [+0.280, +0.594] |
| CMD | mrr | hybrid-lc+raw | 40 | +0.163 | [+0.062, +0.264] |
| CMD | mrr | embed-exch | 40 | +0.224 | [+0.066, +0.373] |
| CMD | mrr | hybrid-raw+embed | 40 | +0.418 | [+0.242, +0.576] |
| CMD | mrr | hybrid-lc+raw+embed | 40 | +0.273 | [+0.135, +0.400] |
| ERR | hit@8 | summary-bm25 | 40 | -0.050 | [-0.125, +0.000] |
| ERR | hit@8 | raw-msg-lc | 40 | +0.650 | [+0.475, +0.800] |
| ERR | hit@8 | raw-msg-code | 40 | +0.650 | [+0.475, +0.800] |
| ERR | hit@8 | raw-exch-code | 40 | +0.650 | [+0.475, +0.800] |
| ERR | hit@8 | raw-exch-code-newest | 40 | +0.675 | [+0.525, +0.825] |
| ERR | hit@8 | raw-session-code | 40 | +0.650 | [+0.475, +0.800] |
| ERR | hit@8 | raw-exch-code-sum3 | 40 | +0.625 | [+0.450, +0.775] |
| ERR | hit@8 | raw-exch-code-k0.9b0.4 | 40 | +0.650 | [+0.475, +0.800] |
| ERR | hit@8 | raw+summary-exch-code | 40 | +0.650 | [+0.475, +0.800] |
| ERR | hit@8 | hybrid-lc+raw | 40 | +0.675 | [+0.525, +0.825] |
| ERR | hit@8 | embed-exch | 40 | +0.575 | [+0.425, +0.750] |
| ERR | hit@8 | hybrid-raw+embed | 40 | +0.650 | [+0.475, +0.800] |
| ERR | hit@8 | hybrid-lc+raw+embed | 40 | +0.650 | [+0.475, +0.800] |
| ERR | mrr | summary-bm25 | 40 | -0.013 | [-0.054, +0.035] |
| ERR | mrr | raw-msg-lc | 40 | +0.740 | [+0.616, +0.858] |
| ERR | mrr | raw-msg-code | 40 | +0.752 | [+0.628, +0.871] |
| ERR | mrr | raw-exch-code | 40 | +0.738 | [+0.608, +0.850] |
| ERR | mrr | raw-exch-code-newest | 40 | +0.704 | [+0.572, +0.843] |
| ERR | mrr | raw-session-code | 40 | +0.695 | [+0.558, +0.824] |
| ERR | mrr | raw-exch-code-sum3 | 40 | +0.681 | [+0.541, +0.814] |
| ERR | mrr | raw-exch-code-k0.9b0.4 | 40 | +0.719 | [+0.584, +0.842] |
| ERR | mrr | raw+summary-exch-code | 40 | +0.738 | [+0.608, +0.850] |
| ERR | mrr | hybrid-lc+raw | 40 | +0.388 | [+0.300, +0.474] |
| ERR | mrr | embed-exch | 40 | +0.463 | [+0.308, +0.615] |
| ERR | mrr | hybrid-raw+embed | 40 | +0.671 | [+0.539, +0.799] |
| ERR | mrr | hybrid-lc+raw+embed | 40 | +0.596 | [+0.465, +0.720] |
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
| GOAL | hit@8 | embed-exch | 16 | -0.125 | [-0.312, +0.000] |
| GOAL | hit@8 | hybrid-raw+embed | 16 | +0.000 | [+0.000, +0.000] |
| GOAL | hit@8 | hybrid-lc+raw+embed | 16 | +0.000 | [+0.000, +0.000] |
| GOAL | mrr | summary-bm25 | 16 | +0.000 | [+0.000, +0.000] |
| GOAL | mrr | raw-msg-lc | 16 | +0.000 | [+0.000, +0.000] |
| GOAL | mrr | raw-msg-code | 16 | +0.000 | [+0.000, +0.000] |
| GOAL | mrr | raw-exch-code | 16 | +0.000 | [+0.000, +0.000] |
| GOAL | mrr | raw-exch-code-newest | 16 | +0.000 | [+0.000, +0.000] |
| GOAL | mrr | raw-session-code | 16 | +0.000 | [+0.000, +0.000] |
| GOAL | mrr | raw-exch-code-sum3 | 16 | -0.052 | [-0.156, +0.000] |
| GOAL | mrr | raw-exch-code-k0.9b0.4 | 16 | +0.000 | [+0.000, +0.000] |
| GOAL | mrr | raw+summary-exch-code | 16 | +0.000 | [+0.000, +0.000] |
| GOAL | mrr | hybrid-lc+raw | 16 | +0.000 | [+0.000, +0.000] |
| GOAL | mrr | embed-exch | 16 | -0.156 | [-0.344, +0.000] |
| GOAL | mrr | hybrid-raw+embed | 16 | +0.000 | [+0.000, +0.000] |
| GOAL | mrr | hybrid-lc+raw+embed | 16 | +0.000 | [+0.000, +0.000] |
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
| NOTE | hit@8 | embed-exch | 40 | -0.050 | [-0.125, +0.000] |
| NOTE | hit@8 | hybrid-raw+embed | 40 | +0.000 | [+0.000, +0.000] |
| NOTE | hit@8 | hybrid-lc+raw+embed | 40 | +0.000 | [+0.000, +0.000] |
| NOTE | mrr | summary-bm25 | 40 | -0.014 | [-0.092, +0.065] |
| NOTE | mrr | raw-msg-lc | 40 | +0.006 | [-0.082, +0.099] |
| NOTE | mrr | raw-msg-code | 40 | +0.031 | [-0.051, +0.113] |
| NOTE | mrr | raw-exch-code | 40 | +0.033 | [-0.033, +0.106] |
| NOTE | mrr | raw-exch-code-newest | 40 | -0.067 | [-0.134, -0.004] |
| NOTE | mrr | raw-session-code | 40 | -0.080 | [-0.165, +0.004] |
| NOTE | mrr | raw-exch-code-sum3 | 40 | +0.028 | [-0.041, +0.104] |
| NOTE | mrr | raw-exch-code-k0.9b0.4 | 40 | +0.043 | [-0.031, +0.124] |
| NOTE | mrr | raw+summary-exch-code | 40 | +0.046 | [-0.025, +0.125] |
| NOTE | mrr | hybrid-lc+raw | 40 | +0.041 | [+0.004, +0.089] |
| NOTE | mrr | embed-exch | 40 | -0.355 | [-0.494, -0.219] |
| NOTE | mrr | hybrid-raw+embed | 40 | -0.075 | [-0.182, +0.032] |
| NOTE | mrr | hybrid-lc+raw+embed | 40 | +0.027 | [-0.050, +0.106] |

## Abstention threshold sweep
| Method | τ | FalseHit | R@1 answered | Answered |
|---|---:|---:|---:|---:|
| lc-recall | 0.0 | 1.000 | 0.426 | 1.000 |
| lc-recall | 0.2 | 1.000 | 0.426 | 1.000 |
| lc-recall | 0.4 | 1.000 | 0.426 | 1.000 |
| lc-recall | 0.5 | 1.000 | 0.426 | 1.000 |
| lc-recall | 0.6 | 1.000 | 0.426 | 1.000 |
| lc-recall | 0.7 | 1.000 | 0.426 | 1.000 |
| lc-recall | 0.8 | 1.000 | 0.426 | 1.000 |
| lc-recall | 0.9 | 1.000 | 0.426 | 1.000 |
| lc-recall | 1.0 | 1.000 | 0.426 | 1.000 |
| summary-bm25 | 0.0 | 1.000 | 0.419 | 1.000 |
| summary-bm25 | 0.2 | 0.975 | 0.419 | 1.000 |
| summary-bm25 | 0.4 | 0.500 | 0.419 | 0.838 |
| summary-bm25 | 0.5 | 0.375 | 0.404 | 0.691 |
| summary-bm25 | 0.6 | 0.200 | 0.390 | 0.610 |
| summary-bm25 | 0.7 | 0.150 | 0.390 | 0.537 |
| summary-bm25 | 0.8 | 0.050 | 0.390 | 0.500 |
| summary-bm25 | 0.9 | 0.050 | 0.375 | 0.426 |
| summary-bm25 | 1.0 | 0.050 | 0.375 | 0.412 |
| raw-msg-lc | 0.0 | 1.000 | 0.816 | 1.000 |
| raw-msg-lc | 0.2 | 1.000 | 0.816 | 1.000 |
| raw-msg-lc | 0.4 | 0.900 | 0.816 | 1.000 |
| raw-msg-lc | 0.5 | 0.800 | 0.816 | 1.000 |
| raw-msg-lc | 0.6 | 0.650 | 0.816 | 1.000 |
| raw-msg-lc | 0.7 | 0.475 | 0.809 | 0.993 |
| raw-msg-lc | 0.8 | 0.325 | 0.794 | 0.971 |
| raw-msg-lc | 0.9 | 0.225 | 0.794 | 0.963 |
| raw-msg-lc | 1.0 | 0.225 | 0.794 | 0.963 |
| raw-msg-code | 0.0 | 1.000 | 0.816 | 1.000 |
| raw-msg-code | 0.2 | 1.000 | 0.816 | 1.000 |
| raw-msg-code | 0.4 | 0.850 | 0.816 | 1.000 |
| raw-msg-code | 0.5 | 0.775 | 0.816 | 1.000 |
| raw-msg-code | 0.6 | 0.575 | 0.816 | 0.993 |
| raw-msg-code | 0.7 | 0.400 | 0.809 | 0.985 |
| raw-msg-code | 0.8 | 0.325 | 0.801 | 0.971 |
| raw-msg-code | 0.9 | 0.225 | 0.801 | 0.971 |
| raw-msg-code | 1.0 | 0.225 | 0.801 | 0.971 |
| raw-exch-code | 0.0 | 1.000 | 0.787 | 1.000 |
| raw-exch-code | 0.2 | 1.000 | 0.787 | 1.000 |
| raw-exch-code | 0.4 | 0.875 | 0.787 | 0.993 |
| raw-exch-code | 0.5 | 0.850 | 0.787 | 0.993 |
| raw-exch-code | 0.6 | 0.725 | 0.787 | 0.993 |
| raw-exch-code | 0.7 | 0.550 | 0.779 | 0.985 |
| raw-exch-code | 0.8 | 0.450 | 0.772 | 0.978 |
| raw-exch-code | 0.9 | 0.325 | 0.772 | 0.963 |
| raw-exch-code | 1.0 | 0.325 | 0.772 | 0.963 |
| raw-exch-code-newest | 0.0 | 1.000 | 0.699 | 1.000 |
| raw-exch-code-newest | 0.2 | 1.000 | 0.699 | 1.000 |
| raw-exch-code-newest | 0.4 | 0.875 | 0.699 | 0.993 |
| raw-exch-code-newest | 0.5 | 0.850 | 0.699 | 0.993 |
| raw-exch-code-newest | 0.6 | 0.725 | 0.699 | 0.993 |
| raw-exch-code-newest | 0.7 | 0.550 | 0.691 | 0.985 |
| raw-exch-code-newest | 0.8 | 0.450 | 0.684 | 0.978 |
| raw-exch-code-newest | 0.9 | 0.325 | 0.684 | 0.963 |
| raw-exch-code-newest | 1.0 | 0.325 | 0.684 | 0.963 |
| raw-session-code | 0.0 | 1.000 | 0.706 | 1.000 |
| raw-session-code | 0.2 | 1.000 | 0.706 | 1.000 |
| raw-session-code | 0.4 | 1.000 | 0.706 | 1.000 |
| raw-session-code | 0.5 | 0.975 | 0.706 | 1.000 |
| raw-session-code | 0.6 | 0.925 | 0.706 | 1.000 |
| raw-session-code | 0.7 | 0.850 | 0.706 | 1.000 |
| raw-session-code | 0.8 | 0.750 | 0.706 | 1.000 |
| raw-session-code | 0.9 | 0.700 | 0.706 | 1.000 |
| raw-session-code | 1.0 | 0.675 | 0.706 | 1.000 |
| raw-exch-code-sum3 | 0.0 | 1.000 | 0.728 | 1.000 |
| raw-exch-code-sum3 | 0.2 | 1.000 | 0.728 | 1.000 |
| raw-exch-code-sum3 | 0.4 | 0.775 | 0.728 | 0.993 |
| raw-exch-code-sum3 | 0.5 | 0.775 | 0.728 | 0.985 |
| raw-exch-code-sum3 | 0.6 | 0.675 | 0.728 | 0.963 |
| raw-exch-code-sum3 | 0.7 | 0.575 | 0.721 | 0.956 |
| raw-exch-code-sum3 | 0.8 | 0.475 | 0.713 | 0.919 |
| raw-exch-code-sum3 | 0.9 | 0.400 | 0.713 | 0.890 |
| raw-exch-code-sum3 | 1.0 | 0.375 | 0.713 | 0.868 |
| raw-exch-code-k0.9b0.4 | 0.0 | 1.000 | 0.809 | 1.000 |
| raw-exch-code-k0.9b0.4 | 0.2 | 1.000 | 0.809 | 1.000 |
| raw-exch-code-k0.9b0.4 | 0.4 | 0.925 | 0.809 | 1.000 |
| raw-exch-code-k0.9b0.4 | 0.5 | 0.900 | 0.809 | 1.000 |
| raw-exch-code-k0.9b0.4 | 0.6 | 0.825 | 0.809 | 1.000 |
| raw-exch-code-k0.9b0.4 | 0.7 | 0.625 | 0.809 | 1.000 |
| raw-exch-code-k0.9b0.4 | 0.8 | 0.550 | 0.801 | 0.993 |
| raw-exch-code-k0.9b0.4 | 0.9 | 0.425 | 0.779 | 0.956 |
| raw-exch-code-k0.9b0.4 | 1.0 | 0.425 | 0.779 | 0.956 |
| raw+summary-exch-code | 0.0 | 1.000 | 0.794 | 1.000 |
| raw+summary-exch-code | 0.2 | 1.000 | 0.794 | 1.000 |
| raw+summary-exch-code | 0.4 | 0.875 | 0.794 | 0.993 |
| raw+summary-exch-code | 0.5 | 0.850 | 0.794 | 0.993 |
| raw+summary-exch-code | 0.6 | 0.725 | 0.794 | 0.993 |
| raw+summary-exch-code | 0.7 | 0.550 | 0.787 | 0.985 |
| raw+summary-exch-code | 0.8 | 0.450 | 0.779 | 0.978 |
| raw+summary-exch-code | 0.9 | 0.325 | 0.779 | 0.963 |
| raw+summary-exch-code | 1.0 | 0.325 | 0.779 | 0.963 |
| hybrid-lc+raw | 0.0 | 1.000 | 0.507 | 1.000 |
| hybrid-lc+raw | 0.2 | 1.000 | 0.507 | 1.000 |
| hybrid-lc+raw | 0.4 | 0.875 | 0.507 | 0.993 |
| hybrid-lc+raw | 0.5 | 0.850 | 0.507 | 0.993 |
| hybrid-lc+raw | 0.6 | 0.725 | 0.507 | 0.993 |
| hybrid-lc+raw | 0.7 | 0.550 | 0.500 | 0.985 |
| hybrid-lc+raw | 0.8 | 0.450 | 0.493 | 0.978 |
| hybrid-lc+raw | 0.9 | 0.325 | 0.493 | 0.963 |
| hybrid-lc+raw | 1.0 | 0.325 | 0.493 | 0.963 |
| embed-exch | 0.0 | 1.000 | 0.426 | 1.000 |
| embed-exch | 0.2 | 1.000 | 0.426 | 1.000 |
| embed-exch | 0.4 | 1.000 | 0.426 | 1.000 |
| embed-exch | 0.5 | 1.000 | 0.426 | 0.993 |
| embed-exch | 0.6 | 0.800 | 0.404 | 0.912 |
| embed-exch | 0.7 | 0.275 | 0.301 | 0.537 |
| embed-exch | 0.8 | 0.025 | 0.191 | 0.235 |
| embed-exch | 0.9 | 0.000 | 0.029 | 0.029 |
| embed-exch | 1.0 | 0.000 | 0.000 | 0.000 |
| hybrid-raw+embed | 0.0 | 1.000 | 0.691 | 1.000 |
| hybrid-raw+embed | 0.2 | 1.000 | 0.691 | 1.000 |
| hybrid-raw+embed | 0.4 | 1.000 | 0.691 | 1.000 |
| hybrid-raw+embed | 0.5 | 1.000 | 0.691 | 1.000 |
| hybrid-raw+embed | 0.6 | 0.900 | 0.691 | 1.000 |
| hybrid-raw+embed | 0.7 | 0.625 | 0.676 | 0.985 |
| hybrid-raw+embed | 0.8 | 0.450 | 0.669 | 0.978 |
| hybrid-raw+embed | 0.9 | 0.325 | 0.669 | 0.963 |
| hybrid-raw+embed | 1.0 | 0.325 | 0.669 | 0.963 |
| hybrid-lc+raw+embed | 0.0 | 1.000 | 0.640 | 1.000 |
| hybrid-lc+raw+embed | 0.2 | 1.000 | 0.640 | 1.000 |
| hybrid-lc+raw+embed | 0.4 | 1.000 | 0.640 | 1.000 |
| hybrid-lc+raw+embed | 0.5 | 1.000 | 0.640 | 1.000 |
| hybrid-lc+raw+embed | 0.6 | 0.900 | 0.640 | 1.000 |
| hybrid-lc+raw+embed | 0.7 | 0.625 | 0.625 | 0.985 |
| hybrid-lc+raw+embed | 0.8 | 0.450 | 0.618 | 0.978 |
| hybrid-lc+raw+embed | 0.9 | 0.325 | 0.618 | 0.963 |
| hybrid-lc+raw+embed | 1.0 | 0.325 | 0.618 | 0.963 |

## Agent-driven exploration (recall then read_thread pages) vs one raw-log call
| Type | N | Found via recall+pages | Oracle calls | Oracle bytes | Exhaustive calls | Exhaustive bytes | Raw call located | Raw call bytes |
|---|---:|---:|---:|---:|---:|---:|---:|---:|
| ERR | 40 | 0.200 | 3.12 | 72398 | 6.88 | 167654 | 0.950 | 8032 |
| CMD | 40 | 0.250 | 2.70 | 52798 | 12.10 | 310025 | 0.725 | 8368 |
| NOTE | 40 | 1.000 | 2.17 | 44791 | 3.02 | 65601 | 1.000 | 8014 |
