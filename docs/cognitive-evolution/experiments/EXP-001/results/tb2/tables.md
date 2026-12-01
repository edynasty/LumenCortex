## Corpus
- world 0: 212 sessions, 6569 messages, raw 11902592 B, summary fields 282191 B; notes 88, brief 0, final 141, resolution 138; units map[raw+summary-exch-code:5372 raw-exch-code:5160 raw-exch-code-k0.9b0.4:5160 raw-exch-code-sum3:5160 raw-msg-code:8548 raw-msg-lc:8548 raw-session-code:212 summary-bm25:212]; build ms map[raw+summary-exch-code:832.613 raw-exch-code:922.751 raw-exch-code-k0.9b0.4:943.489 raw-exch-code-sum3:832.705 raw-msg-code:784.204 raw-msg-lc:534.107 raw-session-code:745.967 summary-bm25:17.32]

## Evidence atoms also present in their session's summary fields (H1)
- ERR: 125 atoms; verbatim in summary 0 (0.000); ≥80% of tokens in summary 0 (0.000)
- CMD: 1767 atoms; verbatim in summary 0 (0.000); ≥80% of tokens in summary 43 (0.024)

## Retrieval by query type
| Type | Method | N | R@1 | R@3 | R@8 | MRR | Ev snippet | Ev located | Latest@1 | FalseHit | Bytes | µs mean | µs p95 |
|---|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| ABSTAIN | lc-recall | 40 | – | – | – | – | – | – | – | 1.000 | 8324 | 15904 | 17637 |
| ABSTAIN | summary-bm25 | 40 | – | – | – | – | – | – | – | 1.000 | 4684 | 147 | 222 |
| ABSTAIN | raw-msg-lc | 40 | – | – | – | – | – | – | – | 1.000 | 7562 | 2527 | 4950 |
| ABSTAIN | raw-msg-code | 40 | – | – | – | – | – | – | – | 1.000 | 7509 | 2407 | 4388 |
| ABSTAIN | raw-exch-code | 40 | – | – | – | – | – | – | – | 1.000 | 8280 | 1827 | 4232 |
| ABSTAIN | raw-exch-code-newest | 40 | – | – | – | – | – | – | – | 1.000 | 8274 | 1780 | 4279 |
| ABSTAIN | raw-session-code | 40 | – | – | – | – | – | – | – | 1.000 | 4870 | 6073 | 10838 |
| ABSTAIN | raw-exch-code-sum3 | 40 | – | – | – | – | – | – | – | 1.000 | 8291 | 1749 | 4007 |
| ABSTAIN | raw-exch-code-k0.9b0.4 | 40 | – | – | – | – | – | – | – | 1.000 | 8271 | 2027 | 4228 |
| ABSTAIN | raw+summary-exch-code | 40 | – | – | – | – | – | – | – | 1.000 | 8277 | 1768 | 4152 |
| ABSTAIN | hybrid-lc+raw | 40 | – | – | – | – | – | – | – | 1.000 | 8562 | 17402 | 20562 |
| ABSTAIN | embed-exch | 40 | – | – | – | – | – | – | – | 1.000 | 8200 | 15285 | 30162 |
| ABSTAIN | hybrid-raw+embed | 40 | – | – | – | – | – | – | – | 1.000 | 8278 | 14210 | 16588 |
| ABSTAIN | hybrid-lc+raw+embed | 40 | – | – | – | – | – | – | – | 1.000 | 8604 | 29696 | 33045 |
| CMD | lc-recall | 40 | 0.075 | 0.200 | 0.325 | 0.147 | 0.000 | 0.000 | – | – | 7884 | 15695 | 18005 |
| CMD | summary-bm25 | 40 | 0.150 | 0.250 | 0.400 | 0.220 | 0.000 | 0.000 | – | – | 4622 | 166 | 324 |
| CMD | raw-msg-lc | 40 | 0.525 | 0.850 | 0.950 | 0.689 | 0.925 | 0.925 | – | – | 7259 | 2205 | 3179 |
| CMD | raw-msg-code | 40 | 0.650 | 0.875 | 0.950 | 0.767 | 0.925 | 0.925 | – | – | 7267 | 2348 | 3612 |
| CMD | raw-exch-code | 40 | 0.650 | 0.875 | 0.975 | 0.778 | 0.900 | 0.900 | – | – | 8366 | 1731 | 3449 |
| CMD | raw-exch-code-newest | 40 | 0.450 | 0.800 | 0.975 | 0.647 | 0.900 | 0.900 | – | – | 8364 | 1603 | 2293 |
| CMD | raw-session-code | 40 | 0.425 | 0.600 | 0.850 | 0.551 | 0.675 | 0.850 | – | – | 4957 | 4815 | 10098 |
| CMD | raw-exch-code-sum3 | 40 | 0.575 | 0.825 | 0.925 | 0.700 | 0.850 | 0.850 | – | – | 8378 | 1581 | 2247 |
| CMD | raw-exch-code-k0.9b0.4 | 40 | 0.575 | 0.900 | 0.950 | 0.735 | 0.900 | 0.900 | – | – | 8406 | 1637 | 2313 |
| CMD | raw+summary-exch-code | 40 | 0.650 | 0.875 | 0.975 | 0.774 | 0.900 | 0.900 | – | – | 8365 | 1652 | 2420 |
| CMD | hybrid-lc+raw | 40 | 0.250 | 0.650 | 0.950 | 0.486 | 0.875 | 0.875 | – | – | 8698 | 17551 | 18983 |
| CMD | embed-exch | 40 | 0.475 | 0.650 | 0.800 | 0.574 | 0.750 | 0.750 | – | – | 8373 | 11805 | 12388 |
| CMD | hybrid-raw+embed | 40 | 0.600 | 0.800 | 1.000 | 0.734 | 1.000 | 1.000 | – | – | 8428 | 14484 | 21808 |
| CMD | hybrid-lc+raw+embed | 40 | 0.350 | 0.675 | 0.950 | 0.554 | 0.925 | 0.925 | – | – | 8745 | 29599 | 31940 |
| ERR | lc-recall | 40 | 0.000 | 0.075 | 0.200 | 0.056 | 0.000 | 0.000 | – | – | 7629 | 17407 | 20739 |
| ERR | summary-bm25 | 40 | 0.000 | 0.075 | 0.225 | 0.054 | 0.000 | 0.000 | – | – | 4749 | 222 | 312 |
| ERR | raw-msg-lc | 40 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | 5943 | 4554 | 5202 |
| ERR | raw-msg-code | 40 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | 5970 | 5173 | 8963 |
| ERR | raw-exch-code | 40 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | 7041 | 6005 | 12910 |
| ERR | raw-exch-code-newest | 40 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | 7041 | 4162 | 4500 |
| ERR | raw-session-code | 40 | 0.475 | 0.600 | 0.700 | 0.557 | 0.500 | 0.700 | – | – | 4931 | 10334 | 13120 |
| ERR | raw-exch-code-sum3 | 40 | 0.825 | 0.875 | 0.950 | 0.864 | 0.950 | 0.950 | – | – | 7007 | 4268 | 5770 |
| ERR | raw-exch-code-k0.9b0.4 | 40 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | 7084 | 4350 | 5686 |
| ERR | raw+summary-exch-code | 40 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | 7071 | 4218 | 4573 |
| ERR | hybrid-lc+raw | 40 | 0.200 | 0.675 | 1.000 | 0.452 | 1.000 | 1.000 | – | – | 7184 | 22729 | 26143 |
| ERR | embed-exch | 40 | 0.175 | 0.225 | 0.375 | 0.222 | 0.200 | 0.200 | – | – | 6708 | 11868 | 12154 |
| ERR | hybrid-raw+embed | 40 | 0.275 | 0.950 | 1.000 | 0.585 | 1.000 | 1.000 | – | – | 6877 | 17176 | 22683 |
| ERR | hybrid-lc+raw+embed | 40 | 0.275 | 0.550 | 0.975 | 0.488 | 0.975 | 0.975 | – | – | 7160 | 34186 | 39508 |
| GOAL | lc-recall | 16 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | – | – | 6255 | 15946 | 19445 |
| GOAL | summary-bm25 | 16 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | – | – | 4192 | 115 | 281 |
| GOAL | raw-msg-lc | 16 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | – | – | 6570 | 962 | 1959 |
| GOAL | raw-msg-code | 16 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | – | – | 6572 | 963 | 2114 |
| GOAL | raw-exch-code | 16 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | – | – | 6886 | 808 | 1883 |
| GOAL | raw-exch-code-newest | 16 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | – | – | 7085 | 882 | 1889 |
| GOAL | raw-session-code | 16 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | – | – | 4673 | 3055 | 7678 |
| GOAL | raw-exch-code-sum3 | 16 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | – | – | 7193 | 805 | 1879 |
| GOAL | raw-exch-code-k0.9b0.4 | 16 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | – | – | 6970 | 857 | 1918 |
| GOAL | raw+summary-exch-code | 16 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | – | – | 6710 | 785 | 1793 |
| GOAL | hybrid-lc+raw | 16 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | – | – | 7225 | 16338 | 17840 |
| GOAL | embed-exch | 16 | 0.938 | 0.938 | 1.000 | 0.953 | – | – | – | – | 6669 | 12232 | 13054 |
| GOAL | hybrid-raw+embed | 16 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | – | – | 7064 | 13437 | 14820 |
| GOAL | hybrid-lc+raw+embed | 16 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | – | – | 7537 | 30179 | 53953 |
| NOTE | lc-recall | 40 | 0.850 | 0.975 | 1.000 | 0.911 | 1.000 | 1.000 | – | – | 8500 | 15925 | 17583 |
| NOTE | summary-bm25 | 40 | 0.875 | 0.950 | 1.000 | 0.920 | 0.750 | 1.000 | – | – | 4722 | 263 | 707 |
| NOTE | raw-msg-lc | 40 | 0.950 | 0.975 | 1.000 | 0.966 | 0.975 | 0.975 | – | – | 7767 | 1524 | 3399 |
| NOTE | raw-msg-code | 40 | 0.975 | 0.975 | 1.000 | 0.979 | 0.950 | 0.950 | – | – | 7754 | 1466 | 3146 |
| NOTE | raw-exch-code | 40 | 0.975 | 0.975 | 1.000 | 0.979 | 1.000 | 1.000 | – | – | 7945 | 1256 | 2501 |
| NOTE | raw-exch-code-newest | 40 | 0.875 | 0.950 | 1.000 | 0.915 | 1.000 | 1.000 | – | – | 7944 | 1266 | 2782 |
| NOTE | raw-session-code | 40 | 0.850 | 0.950 | 1.000 | 0.893 | 0.250 | 1.000 | – | – | 4802 | 5165 | 9594 |
| NOTE | raw-exch-code-sum3 | 40 | 0.950 | 0.975 | 1.000 | 0.966 | 1.000 | 1.000 | – | – | 7986 | 1220 | 2444 |
| NOTE | raw-exch-code-k0.9b0.4 | 40 | 0.975 | 0.975 | 1.000 | 0.979 | 0.975 | 0.975 | – | – | 8011 | 1348 | 2977 |
| NOTE | raw+summary-exch-code | 40 | 0.950 | 0.975 | 1.000 | 0.966 | 0.975 | 1.000 | – | – | 7950 | 1396 | 2829 |
| NOTE | hybrid-lc+raw | 40 | 0.925 | 0.975 | 1.000 | 0.954 | 1.000 | 1.000 | – | – | 8874 | 16965 | 19399 |
| NOTE | embed-exch | 40 | 0.475 | 0.700 | 0.900 | 0.614 | 0.675 | 0.675 | – | – | 7887 | 12173 | 12961 |
| NOTE | hybrid-raw+embed | 40 | 0.675 | 0.900 | 1.000 | 0.788 | 1.000 | 1.000 | – | – | 8002 | 13902 | 16952 |
| NOTE | hybrid-lc+raw+embed | 40 | 0.750 | 0.950 | 1.000 | 0.849 | 1.000 | 1.000 | – | – | 8929 | 32043 | 46856 |

## Raw-evidence queries split by summary coverage
| Type | Method | N | R@1 | R@3 | R@8 | MRR | Ev snippet | Ev located | Latest@1 | FalseHit | Bytes | µs mean | µs p95 |
|---|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| CMD/covered=false | lc-recall | 39 | 0.051 | 0.179 | 0.308 | 0.125 | 0.000 | 0.000 | – | – | 7971 | 15722 | 18005 |
| CMD/covered=false | summary-bm25 | 39 | 0.128 | 0.231 | 0.385 | 0.200 | 0.000 | 0.000 | – | – | 4649 | 168 | 324 |
| CMD/covered=false | raw-msg-lc | 39 | 0.538 | 0.846 | 0.949 | 0.698 | 0.923 | 0.923 | – | – | 7266 | 2259 | 3179 |
| CMD/covered=false | raw-msg-code | 39 | 0.667 | 0.872 | 0.949 | 0.779 | 0.923 | 0.923 | – | – | 7275 | 2405 | 3612 |
| CMD/covered=false | raw-exch-code | 39 | 0.667 | 0.897 | 0.974 | 0.791 | 0.897 | 0.897 | – | – | 8387 | 1772 | 3449 |
| CMD/covered=false | raw-exch-code-newest | 39 | 0.462 | 0.821 | 0.974 | 0.660 | 0.897 | 0.897 | – | – | 8381 | 1640 | 2293 |
| CMD/covered=false | raw-session-code | 39 | 0.436 | 0.615 | 0.846 | 0.561 | 0.667 | 0.846 | – | – | 4952 | 4896 | 10098 |
| CMD/covered=false | raw-exch-code-sum3 | 39 | 0.564 | 0.821 | 0.923 | 0.693 | 0.846 | 0.846 | – | – | 8389 | 1616 | 2247 |
| CMD/covered=false | raw-exch-code-k0.9b0.4 | 39 | 0.590 | 0.923 | 0.974 | 0.754 | 0.923 | 0.923 | – | – | 8424 | 1676 | 2313 |
| CMD/covered=false | raw+summary-exch-code | 39 | 0.667 | 0.897 | 0.974 | 0.787 | 0.897 | 0.897 | – | – | 8386 | 1691 | 2420 |
| CMD/covered=false | hybrid-lc+raw | 39 | 0.256 | 0.641 | 0.949 | 0.486 | 0.872 | 0.872 | – | – | 8724 | 17616 | 18983 |
| CMD/covered=false | embed-exch | 39 | 0.462 | 0.641 | 0.795 | 0.563 | 0.744 | 0.744 | – | – | 8371 | 11814 | 12388 |
| CMD/covered=false | hybrid-raw+embed | 39 | 0.590 | 0.795 | 1.000 | 0.727 | 1.000 | 1.000 | – | – | 8433 | 14549 | 21808 |
| CMD/covered=false | hybrid-lc+raw+embed | 39 | 0.333 | 0.667 | 0.949 | 0.543 | 0.923 | 0.923 | – | – | 8754 | 29558 | 31940 |
| CMD/covered=true | lc-recall | 1 | 1.000 | 1.000 | 1.000 | 1.000 | 0.000 | 0.000 | – | – | 4511 | 14651 | 14651 |
| CMD/covered=true | summary-bm25 | 1 | 1.000 | 1.000 | 1.000 | 1.000 | 0.000 | 0.000 | – | – | 3576 | 66 | 66 |
| CMD/covered=true | raw-msg-lc | 1 | 0.000 | 1.000 | 1.000 | 0.333 | 1.000 | 1.000 | – | – | 6989 | 104 | 104 |
| CMD/covered=true | raw-msg-code | 1 | 0.000 | 1.000 | 1.000 | 0.333 | 1.000 | 1.000 | – | – | 6989 | 97 | 97 |
| CMD/covered=true | raw-exch-code | 1 | 0.000 | 0.000 | 1.000 | 0.250 | 1.000 | 1.000 | – | – | 7544 | 125 | 125 |
| CMD/covered=true | raw-exch-code-newest | 1 | 0.000 | 0.000 | 1.000 | 0.143 | 1.000 | 1.000 | – | – | 7698 | 130 | 130 |
| CMD/covered=true | raw-session-code | 1 | 0.000 | 0.000 | 1.000 | 0.143 | 1.000 | 1.000 | – | – | 5165 | 1672 | 1672 |
| CMD/covered=true | raw-exch-code-sum3 | 1 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | 7958 | 230 | 230 |
| CMD/covered=true | raw-exch-code-k0.9b0.4 | 1 | 0.000 | 0.000 | 0.000 | 0.000 | 0.000 | 0.000 | – | – | 7723 | 119 | 119 |
| CMD/covered=true | raw+summary-exch-code | 1 | 0.000 | 0.000 | 1.000 | 0.250 | 1.000 | 1.000 | – | – | 7540 | 128 | 128 |
| CMD/covered=true | hybrid-lc+raw | 1 | 0.000 | 1.000 | 1.000 | 0.500 | 1.000 | 1.000 | – | – | 7710 | 15016 | 15016 |
| CMD/covered=true | embed-exch | 1 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | 8467 | 11459 | 11459 |
| CMD/covered=true | hybrid-raw+embed | 1 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | 8229 | 11929 | 11929 |
| CMD/covered=true | hybrid-lc+raw+embed | 1 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | 8412 | 31165 | 31165 |
| ERR/covered=false | lc-recall | 40 | 0.000 | 0.075 | 0.200 | 0.056 | 0.000 | 0.000 | – | – | 7629 | 17407 | 20739 |
| ERR/covered=false | summary-bm25 | 40 | 0.000 | 0.075 | 0.225 | 0.054 | 0.000 | 0.000 | – | – | 4749 | 222 | 312 |
| ERR/covered=false | raw-msg-lc | 40 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | 5943 | 4554 | 5202 |
| ERR/covered=false | raw-msg-code | 40 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | 5970 | 5173 | 8963 |
| ERR/covered=false | raw-exch-code | 40 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | 7041 | 6005 | 12910 |
| ERR/covered=false | raw-exch-code-newest | 40 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | 7041 | 4162 | 4500 |
| ERR/covered=false | raw-session-code | 40 | 0.475 | 0.600 | 0.700 | 0.557 | 0.500 | 0.700 | – | – | 4931 | 10334 | 13120 |
| ERR/covered=false | raw-exch-code-sum3 | 40 | 0.825 | 0.875 | 0.950 | 0.864 | 0.950 | 0.950 | – | – | 7007 | 4268 | 5770 |
| ERR/covered=false | raw-exch-code-k0.9b0.4 | 40 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | 7084 | 4350 | 5686 |
| ERR/covered=false | raw+summary-exch-code | 40 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | 7071 | 4218 | 4573 |
| ERR/covered=false | hybrid-lc+raw | 40 | 0.200 | 0.675 | 1.000 | 0.452 | 1.000 | 1.000 | – | – | 7184 | 22729 | 26143 |
| ERR/covered=false | embed-exch | 40 | 0.175 | 0.225 | 0.375 | 0.222 | 0.200 | 0.200 | – | – | 6708 | 11868 | 12154 |
| ERR/covered=false | hybrid-raw+embed | 40 | 0.275 | 0.950 | 1.000 | 0.585 | 1.000 | 1.000 | – | – | 6877 | 17176 | 22683 |
| ERR/covered=false | hybrid-lc+raw+embed | 40 | 0.275 | 0.550 | 0.975 | 0.488 | 0.975 | 0.975 | – | – | 7160 | 34186 | 39508 |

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
| CMD | hit@8 | summary-bm25 | 40 | +0.075 | [-0.050, +0.200] |
| CMD | hit@8 | raw-msg-lc | 40 | +0.625 | [+0.475, +0.775] |
| CMD | hit@8 | raw-msg-code | 40 | +0.625 | [+0.475, +0.775] |
| CMD | hit@8 | raw-exch-code | 40 | +0.650 | [+0.500, +0.800] |
| CMD | hit@8 | raw-exch-code-newest | 40 | +0.650 | [+0.500, +0.800] |
| CMD | hit@8 | raw-session-code | 40 | +0.525 | [+0.375, +0.675] |
| CMD | hit@8 | raw-exch-code-sum3 | 40 | +0.600 | [+0.450, +0.750] |
| CMD | hit@8 | raw-exch-code-k0.9b0.4 | 40 | +0.625 | [+0.450, +0.800] |
| CMD | hit@8 | raw+summary-exch-code | 40 | +0.650 | [+0.500, +0.800] |
| CMD | hit@8 | hybrid-lc+raw | 40 | +0.625 | [+0.475, +0.775] |
| CMD | hit@8 | embed-exch | 40 | +0.475 | [+0.300, +0.650] |
| CMD | hit@8 | hybrid-raw+embed | 40 | +0.675 | [+0.525, +0.825] |
| CMD | hit@8 | hybrid-lc+raw+embed | 40 | +0.625 | [+0.475, +0.775] |
| CMD | mrr | summary-bm25 | 40 | +0.073 | [+0.015, +0.151] |
| CMD | mrr | raw-msg-lc | 40 | +0.542 | [+0.415, +0.665] |
| CMD | mrr | raw-msg-code | 40 | +0.621 | [+0.483, +0.752] |
| CMD | mrr | raw-exch-code | 40 | +0.631 | [+0.501, +0.754] |
| CMD | mrr | raw-exch-code-newest | 40 | +0.501 | [+0.371, +0.636] |
| CMD | mrr | raw-session-code | 40 | +0.404 | [+0.268, +0.542] |
| CMD | mrr | raw-exch-code-sum3 | 40 | +0.554 | [+0.435, +0.670] |
| CMD | mrr | raw-exch-code-k0.9b0.4 | 40 | +0.589 | [+0.458, +0.712] |
| CMD | mrr | raw+summary-exch-code | 40 | +0.627 | [+0.498, +0.751] |
| CMD | mrr | hybrid-lc+raw | 40 | +0.340 | [+0.248, +0.430] |
| CMD | mrr | embed-exch | 40 | +0.428 | [+0.276, +0.580] |
| CMD | mrr | hybrid-raw+embed | 40 | +0.587 | [+0.463, +0.715] |
| CMD | mrr | hybrid-lc+raw+embed | 40 | +0.408 | [+0.315, +0.506] |
| ERR | hit@8 | summary-bm25 | 40 | +0.025 | [+0.000, +0.075] |
| ERR | hit@8 | raw-msg-lc | 40 | +0.800 | [+0.675, +0.925] |
| ERR | hit@8 | raw-msg-code | 40 | +0.800 | [+0.675, +0.925] |
| ERR | hit@8 | raw-exch-code | 40 | +0.800 | [+0.675, +0.925] |
| ERR | hit@8 | raw-exch-code-newest | 40 | +0.800 | [+0.675, +0.925] |
| ERR | hit@8 | raw-session-code | 40 | +0.500 | [+0.325, +0.650] |
| ERR | hit@8 | raw-exch-code-sum3 | 40 | +0.750 | [+0.625, +0.875] |
| ERR | hit@8 | raw-exch-code-k0.9b0.4 | 40 | +0.800 | [+0.675, +0.925] |
| ERR | hit@8 | raw+summary-exch-code | 40 | +0.800 | [+0.675, +0.925] |
| ERR | hit@8 | hybrid-lc+raw | 40 | +0.800 | [+0.675, +0.925] |
| ERR | hit@8 | embed-exch | 40 | +0.175 | [-0.025, +0.400] |
| ERR | hit@8 | hybrid-raw+embed | 40 | +0.800 | [+0.675, +0.925] |
| ERR | hit@8 | hybrid-lc+raw+embed | 40 | +0.775 | [+0.650, +0.900] |
| ERR | mrr | summary-bm25 | 40 | -0.002 | [-0.023, +0.022] |
| ERR | mrr | raw-msg-lc | 40 | +0.944 | [+0.900, +0.981] |
| ERR | mrr | raw-msg-code | 40 | +0.944 | [+0.900, +0.981] |
| ERR | mrr | raw-exch-code | 40 | +0.944 | [+0.900, +0.981] |
| ERR | mrr | raw-exch-code-newest | 40 | +0.944 | [+0.900, +0.981] |
| ERR | mrr | raw-session-code | 40 | +0.501 | [+0.367, +0.639] |
| ERR | mrr | raw-exch-code-sum3 | 40 | +0.808 | [+0.701, +0.903] |
| ERR | mrr | raw-exch-code-k0.9b0.4 | 40 | +0.944 | [+0.900, +0.981] |
| ERR | mrr | raw+summary-exch-code | 40 | +0.944 | [+0.900, +0.981] |
| ERR | mrr | hybrid-lc+raw | 40 | +0.396 | [+0.331, +0.465] |
| ERR | mrr | embed-exch | 40 | +0.165 | [+0.042, +0.290] |
| ERR | mrr | hybrid-raw+embed | 40 | +0.529 | [+0.428, +0.628] |
| ERR | mrr | hybrid-lc+raw+embed | 40 | +0.431 | [+0.328, +0.539] |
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
| GOAL | hit@8 | embed-exch | 16 | +0.000 | [+0.000, +0.000] |
| GOAL | hit@8 | hybrid-raw+embed | 16 | +0.000 | [+0.000, +0.000] |
| GOAL | hit@8 | hybrid-lc+raw+embed | 16 | +0.000 | [+0.000, +0.000] |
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
| GOAL | mrr | embed-exch | 16 | -0.047 | [-0.141, +0.000] |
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
| NOTE | hit@8 | embed-exch | 40 | -0.100 | [-0.200, -0.025] |
| NOTE | hit@8 | hybrid-raw+embed | 40 | +0.000 | [+0.000, +0.000] |
| NOTE | hit@8 | hybrid-lc+raw+embed | 40 | +0.000 | [+0.000, +0.000] |
| NOTE | mrr | summary-bm25 | 40 | +0.008 | [-0.054, +0.071] |
| NOTE | mrr | raw-msg-lc | 40 | +0.055 | [-0.008, +0.117] |
| NOTE | mrr | raw-msg-code | 40 | +0.067 | [+0.013, +0.125] |
| NOTE | mrr | raw-exch-code | 40 | +0.067 | [+0.013, +0.125] |
| NOTE | mrr | raw-exch-code-newest | 40 | +0.004 | [-0.055, +0.062] |
| NOTE | mrr | raw-session-code | 40 | -0.019 | [-0.106, +0.062] |
| NOTE | mrr | raw-exch-code-sum3 | 40 | +0.055 | [-0.007, +0.117] |
| NOTE | mrr | raw-exch-code-k0.9b0.4 | 40 | +0.067 | [+0.013, +0.125] |
| NOTE | mrr | raw+summary-exch-code | 40 | +0.055 | [-0.003, +0.118] |
| NOTE | mrr | hybrid-lc+raw | 40 | +0.042 | [+0.004, +0.087] |
| NOTE | mrr | embed-exch | 40 | -0.297 | [-0.430, -0.168] |
| NOTE | mrr | hybrid-raw+embed | 40 | -0.124 | [-0.234, -0.010] |
| NOTE | mrr | hybrid-lc+raw+embed | 40 | -0.063 | [-0.148, +0.020] |

## Abstention threshold sweep
| Method | τ | FalseHit | R@1 answered | Answered |
|---|---:|---:|---:|---:|
| lc-recall | 0.0 | 1.000 | 0.390 | 1.000 |
| lc-recall | 0.2 | 1.000 | 0.390 | 1.000 |
| lc-recall | 0.4 | 1.000 | 0.390 | 1.000 |
| lc-recall | 0.5 | 1.000 | 0.390 | 1.000 |
| lc-recall | 0.6 | 1.000 | 0.390 | 1.000 |
| lc-recall | 0.7 | 1.000 | 0.390 | 1.000 |
| lc-recall | 0.8 | 1.000 | 0.390 | 1.000 |
| lc-recall | 0.9 | 1.000 | 0.390 | 1.000 |
| lc-recall | 1.0 | 1.000 | 0.390 | 1.000 |
| summary-bm25 | 0.0 | 1.000 | 0.419 | 1.000 |
| summary-bm25 | 0.2 | 1.000 | 0.419 | 1.000 |
| summary-bm25 | 0.4 | 0.675 | 0.419 | 0.934 |
| summary-bm25 | 0.5 | 0.500 | 0.412 | 0.838 |
| summary-bm25 | 0.6 | 0.325 | 0.412 | 0.684 |
| summary-bm25 | 0.7 | 0.150 | 0.390 | 0.522 |
| summary-bm25 | 0.8 | 0.125 | 0.382 | 0.471 |
| summary-bm25 | 0.9 | 0.075 | 0.382 | 0.441 |
| summary-bm25 | 1.0 | 0.075 | 0.382 | 0.434 |
| raw-msg-lc | 0.0 | 1.000 | 0.846 | 1.000 |
| raw-msg-lc | 0.2 | 1.000 | 0.846 | 1.000 |
| raw-msg-lc | 0.4 | 1.000 | 0.846 | 1.000 |
| raw-msg-lc | 0.5 | 0.925 | 0.846 | 1.000 |
| raw-msg-lc | 0.6 | 0.800 | 0.846 | 1.000 |
| raw-msg-lc | 0.7 | 0.525 | 0.846 | 1.000 |
| raw-msg-lc | 0.8 | 0.250 | 0.846 | 1.000 |
| raw-msg-lc | 0.9 | 0.175 | 0.831 | 0.985 |
| raw-msg-lc | 1.0 | 0.175 | 0.831 | 0.978 |
| raw-msg-code | 0.0 | 1.000 | 0.890 | 1.000 |
| raw-msg-code | 0.2 | 1.000 | 0.890 | 1.000 |
| raw-msg-code | 0.4 | 0.900 | 0.890 | 1.000 |
| raw-msg-code | 0.5 | 0.800 | 0.890 | 1.000 |
| raw-msg-code | 0.6 | 0.625 | 0.890 | 1.000 |
| raw-msg-code | 0.7 | 0.450 | 0.890 | 1.000 |
| raw-msg-code | 0.8 | 0.225 | 0.890 | 1.000 |
| raw-msg-code | 0.9 | 0.200 | 0.875 | 0.985 |
| raw-msg-code | 1.0 | 0.200 | 0.875 | 0.985 |
| raw-exch-code | 0.0 | 1.000 | 0.890 | 1.000 |
| raw-exch-code | 0.2 | 1.000 | 0.890 | 1.000 |
| raw-exch-code | 0.4 | 0.900 | 0.890 | 1.000 |
| raw-exch-code | 0.5 | 0.850 | 0.890 | 1.000 |
| raw-exch-code | 0.6 | 0.650 | 0.890 | 0.993 |
| raw-exch-code | 0.7 | 0.450 | 0.890 | 0.993 |
| raw-exch-code | 0.8 | 0.275 | 0.890 | 0.993 |
| raw-exch-code | 0.9 | 0.200 | 0.875 | 0.971 |
| raw-exch-code | 1.0 | 0.200 | 0.875 | 0.971 |
| raw-exch-code-newest | 0.0 | 1.000 | 0.801 | 1.000 |
| raw-exch-code-newest | 0.2 | 1.000 | 0.801 | 1.000 |
| raw-exch-code-newest | 0.4 | 0.900 | 0.801 | 1.000 |
| raw-exch-code-newest | 0.5 | 0.850 | 0.801 | 1.000 |
| raw-exch-code-newest | 0.6 | 0.650 | 0.801 | 0.993 |
| raw-exch-code-newest | 0.7 | 0.450 | 0.801 | 0.993 |
| raw-exch-code-newest | 0.8 | 0.275 | 0.801 | 0.993 |
| raw-exch-code-newest | 0.9 | 0.200 | 0.794 | 0.971 |
| raw-exch-code-newest | 1.0 | 0.200 | 0.794 | 0.971 |
| raw-session-code | 0.0 | 1.000 | 0.632 | 1.000 |
| raw-session-code | 0.2 | 1.000 | 0.632 | 1.000 |
| raw-session-code | 0.4 | 1.000 | 0.632 | 1.000 |
| raw-session-code | 0.5 | 1.000 | 0.632 | 1.000 |
| raw-session-code | 0.6 | 0.950 | 0.632 | 1.000 |
| raw-session-code | 0.7 | 0.850 | 0.632 | 1.000 |
| raw-session-code | 0.8 | 0.800 | 0.632 | 0.993 |
| raw-session-code | 0.9 | 0.750 | 0.618 | 0.963 |
| raw-session-code | 1.0 | 0.700 | 0.618 | 0.956 |
| raw-exch-code-sum3 | 0.0 | 1.000 | 0.809 | 1.000 |
| raw-exch-code-sum3 | 0.2 | 1.000 | 0.809 | 1.000 |
| raw-exch-code-sum3 | 0.4 | 0.800 | 0.809 | 1.000 |
| raw-exch-code-sum3 | 0.5 | 0.750 | 0.809 | 1.000 |
| raw-exch-code-sum3 | 0.6 | 0.550 | 0.809 | 0.985 |
| raw-exch-code-sum3 | 0.7 | 0.350 | 0.809 | 0.949 |
| raw-exch-code-sum3 | 0.8 | 0.200 | 0.809 | 0.912 |
| raw-exch-code-sum3 | 0.9 | 0.150 | 0.787 | 0.875 |
| raw-exch-code-sum3 | 1.0 | 0.125 | 0.787 | 0.868 |
| raw-exch-code-k0.9b0.4 | 0.0 | 1.000 | 0.868 | 1.000 |
| raw-exch-code-k0.9b0.4 | 0.2 | 1.000 | 0.868 | 1.000 |
| raw-exch-code-k0.9b0.4 | 0.4 | 0.925 | 0.868 | 1.000 |
| raw-exch-code-k0.9b0.4 | 0.5 | 0.875 | 0.868 | 1.000 |
| raw-exch-code-k0.9b0.4 | 0.6 | 0.675 | 0.868 | 1.000 |
| raw-exch-code-k0.9b0.4 | 0.7 | 0.550 | 0.868 | 1.000 |
| raw-exch-code-k0.9b0.4 | 0.8 | 0.325 | 0.868 | 1.000 |
| raw-exch-code-k0.9b0.4 | 0.9 | 0.275 | 0.846 | 0.978 |
| raw-exch-code-k0.9b0.4 | 1.0 | 0.250 | 0.846 | 0.978 |
| raw+summary-exch-code | 0.0 | 1.000 | 0.882 | 1.000 |
| raw+summary-exch-code | 0.2 | 1.000 | 0.882 | 1.000 |
| raw+summary-exch-code | 0.4 | 0.900 | 0.882 | 1.000 |
| raw+summary-exch-code | 0.5 | 0.850 | 0.882 | 1.000 |
| raw+summary-exch-code | 0.6 | 0.625 | 0.882 | 0.993 |
| raw+summary-exch-code | 0.7 | 0.450 | 0.882 | 0.993 |
| raw+summary-exch-code | 0.8 | 0.275 | 0.882 | 0.993 |
| raw+summary-exch-code | 0.9 | 0.200 | 0.868 | 0.971 |
| raw+summary-exch-code | 1.0 | 0.200 | 0.868 | 0.971 |
| hybrid-lc+raw | 0.0 | 1.000 | 0.522 | 1.000 |
| hybrid-lc+raw | 0.2 | 1.000 | 0.522 | 1.000 |
| hybrid-lc+raw | 0.4 | 0.900 | 0.522 | 1.000 |
| hybrid-lc+raw | 0.5 | 0.850 | 0.522 | 1.000 |
| hybrid-lc+raw | 0.6 | 0.650 | 0.522 | 0.993 |
| hybrid-lc+raw | 0.7 | 0.450 | 0.522 | 0.993 |
| hybrid-lc+raw | 0.8 | 0.275 | 0.522 | 0.993 |
| hybrid-lc+raw | 0.9 | 0.200 | 0.515 | 0.971 |
| hybrid-lc+raw | 1.0 | 0.200 | 0.515 | 0.971 |
| embed-exch | 0.0 | 1.000 | 0.441 | 1.000 |
| embed-exch | 0.2 | 1.000 | 0.441 | 1.000 |
| embed-exch | 0.4 | 1.000 | 0.441 | 1.000 |
| embed-exch | 0.5 | 0.975 | 0.434 | 0.993 |
| embed-exch | 0.6 | 0.850 | 0.397 | 0.904 |
| embed-exch | 0.7 | 0.450 | 0.287 | 0.654 |
| embed-exch | 0.8 | 0.075 | 0.147 | 0.412 |
| embed-exch | 0.9 | 0.075 | 0.044 | 0.265 |
| embed-exch | 1.0 | 0.000 | 0.000 | 0.000 |
| hybrid-raw+embed | 0.0 | 1.000 | 0.574 | 1.000 |
| hybrid-raw+embed | 0.2 | 1.000 | 0.574 | 1.000 |
| hybrid-raw+embed | 0.4 | 1.000 | 0.574 | 1.000 |
| hybrid-raw+embed | 0.5 | 0.975 | 0.574 | 1.000 |
| hybrid-raw+embed | 0.6 | 0.900 | 0.574 | 1.000 |
| hybrid-raw+embed | 0.7 | 0.650 | 0.574 | 1.000 |
| hybrid-raw+embed | 0.8 | 0.350 | 0.574 | 0.993 |
| hybrid-raw+embed | 0.9 | 0.275 | 0.566 | 0.971 |
| hybrid-raw+embed | 1.0 | 0.200 | 0.566 | 0.971 |
| hybrid-lc+raw+embed | 0.0 | 1.000 | 0.522 | 1.000 |
| hybrid-lc+raw+embed | 0.2 | 1.000 | 0.522 | 1.000 |
| hybrid-lc+raw+embed | 0.4 | 1.000 | 0.522 | 1.000 |
| hybrid-lc+raw+embed | 0.5 | 0.975 | 0.522 | 1.000 |
| hybrid-lc+raw+embed | 0.6 | 0.900 | 0.522 | 1.000 |
| hybrid-lc+raw+embed | 0.7 | 0.650 | 0.522 | 1.000 |
| hybrid-lc+raw+embed | 0.8 | 0.350 | 0.522 | 0.993 |
| hybrid-lc+raw+embed | 0.9 | 0.275 | 0.515 | 0.971 |
| hybrid-lc+raw+embed | 1.0 | 0.200 | 0.515 | 0.971 |

## Agent-driven exploration (recall then read_thread pages) vs one raw-log call
| Type | N | Found via recall+pages | Oracle calls | Oracle bytes | Exhaustive calls | Exhaustive bytes | Raw call located | Raw call bytes |
|---|---:|---:|---:|---:|---:|---:|---:|---:|
| ERR | 40 | 0.200 | 2.38 | 48244 | 14.38 | 367314 | 1.000 | 7041 |
| CMD | 40 | 0.325 | 2.85 | 59164 | 8.54 | 199963 | 0.900 | 8366 |
| NOTE | 40 | 1.000 | 2.25 | 46938 | 2.98 | 63855 | 1.000 | 7945 |
