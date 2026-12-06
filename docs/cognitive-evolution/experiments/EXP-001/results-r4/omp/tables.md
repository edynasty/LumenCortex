## Corpus
- world 0: 285 sessions, 179105 messages, raw 400441128 B, summary fields 518143 B; notes 0, brief 0, final 280, resolution 0; units map[raw+summary-exch-code:114952 raw-exch-code:114667 raw-exch-code-k0.9b0.4:114667 raw-exch-code-sum3:114667 raw-msg-code:218238 raw-msg-lc:218238 raw-session-code:285 summary-bm25:285]; build ms map[raw+summary-exch-code:41086.138 raw-exch-code:31162.826 raw-exch-code-k0.9b0.4:37071.541 raw-exch-code-sum3:35561.095 raw-msg-code:39294.254 raw-msg-lc:26921.762 raw-session-code:28589.747 summary-bm25:46.587]

## Evidence atoms also present in their session's summary fields (H1)
- ERR: 292980 atoms; verbatim in summary 38 (0.000); ≥80% of tokens in summary 463 (0.002)
- CMD: 12779 atoms; verbatim in summary 1 (0.000); ≥80% of tokens in summary 84 (0.007)

## Retrieval by query type
| Type | Method | N | R@1 | R@3 | R@8 | MRR | Ev snippet | Ev located | Latest@1 | FalseHit | Bytes | µs mean | µs p95 |
|---|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| ABSTAIN | lc-recall | 40 | – | – | – | – | – | – | – | 1.000 | 4218 | 45693 | 64240 |
| ABSTAIN | summary-bm25 | 40 | – | – | – | – | – | – | – | 1.000 | 4556 | 287 | 493 |
| ABSTAIN | raw-msg-lc | 40 | – | – | – | – | – | – | – | 1.000 | 8096 | 95295 | 307929 |
| ABSTAIN | raw-msg-code | 40 | – | – | – | – | – | – | – | 1.000 | 8068 | 76301 | 228242 |
| ABSTAIN | raw-exch-code | 40 | – | – | – | – | – | – | – | 1.000 | 8189 | 101361 | 279630 |
| ABSTAIN | raw-exch-code-newest | 40 | – | – | – | – | – | – | – | 1.000 | 8181 | 103951 | 393087 |
| ABSTAIN | raw-session-code | 40 | – | – | – | – | – | – | – | 1.000 | 4686 | 150918 | 543748 |
| ABSTAIN | raw-exch-code-sum3 | 40 | – | – | – | – | – | – | – | 1.000 | 8162 | 59721 | 130672 |
| ABSTAIN | raw-exch-code-k0.9b0.4 | 40 | – | – | – | – | – | – | – | 1.000 | 8175 | 61213 | 131298 |
| ABSTAIN | raw+summary-exch-code | 40 | – | – | – | – | – | – | – | 1.000 | 8189 | 49164 | 115604 |
| ABSTAIN | hybrid-lc+raw | 40 | – | – | – | – | – | – | – | 1.000 | 6390 | 82032 | 157945 |
| CMD | lc-recall | 40 | 0.050 | 0.075 | 0.125 | 0.070 | 0.000 | 0.000 | – | – | 3879 | 50702 | 69183 |
| CMD | summary-bm25 | 40 | 0.050 | 0.050 | 0.125 | 0.062 | 0.000 | 0.000 | – | – | 4487 | 419 | 973 |
| CMD | raw-msg-lc | 40 | 0.925 | 0.975 | 1.000 | 0.951 | 0.875 | 0.875 | – | – | 7542 | 283798 | 626320 |
| CMD | raw-msg-code | 40 | 0.925 | 1.000 | 1.000 | 0.958 | 0.925 | 0.925 | – | – | 7441 | 263251 | 780603 |
| CMD | raw-exch-code | 40 | 0.800 | 0.900 | 0.975 | 0.866 | 0.725 | 0.725 | – | – | 8098 | 148057 | 380634 |
| CMD | raw-exch-code-newest | 40 | 0.775 | 0.850 | 0.925 | 0.826 | 0.700 | 0.700 | – | – | 8124 | 182676 | 436637 |
| CMD | raw-session-code | 40 | 0.750 | 0.825 | 0.950 | 0.813 | 0.125 | 0.950 | – | – | 4612 | 423933 | 1009883 |
| CMD | raw-exch-code-sum3 | 40 | 0.800 | 0.925 | 0.950 | 0.863 | 0.700 | 0.700 | – | – | 8093 | 114713 | 186563 |
| CMD | raw-exch-code-k0.9b0.4 | 40 | 0.775 | 0.950 | 1.000 | 0.862 | 0.800 | 0.800 | – | – | 8135 | 135238 | 262253 |
| CMD | raw+summary-exch-code | 40 | 0.800 | 0.900 | 0.975 | 0.866 | 0.725 | 0.725 | – | – | 8099 | 116001 | 187467 |
| CMD | hybrid-lc+raw | 40 | 0.550 | 0.825 | 0.950 | 0.695 | 0.700 | 0.700 | – | – | 6058 | 162778 | 234964 |
| ERR | lc-recall | 40 | 0.050 | 0.075 | 0.150 | 0.071 | 0.000 | 0.000 | – | – | 4089 | 67753 | 104214 |
| ERR | summary-bm25 | 40 | 0.075 | 0.125 | 0.150 | 0.099 | 0.000 | 0.000 | – | – | 4601 | 617 | 1531 |
| ERR | raw-msg-lc | 40 | 0.425 | 0.600 | 0.825 | 0.559 | 0.425 | 0.600 | – | – | 8125 | 87184 | 263766 |
| ERR | raw-msg-code | 40 | 0.525 | 0.600 | 0.825 | 0.613 | 0.525 | 0.625 | – | – | 8085 | 100871 | 265084 |
| ERR | raw-exch-code | 40 | 0.525 | 0.625 | 0.850 | 0.621 | 0.475 | 0.700 | – | – | 8234 | 54549 | 120400 |
| ERR | raw-exch-code-newest | 40 | 0.600 | 0.725 | 0.875 | 0.686 | 0.525 | 0.725 | – | – | 8233 | 121509 | 737073 |
| ERR | raw-session-code | 40 | 0.400 | 0.625 | 0.800 | 0.536 | 0.225 | 0.800 | – | – | 4742 | 202478 | 638866 |
| ERR | raw-exch-code-sum3 | 40 | 0.575 | 0.700 | 0.925 | 0.678 | 0.525 | 0.750 | – | – | 8197 | 49902 | 98678 |
| ERR | raw-exch-code-k0.9b0.4 | 40 | 0.525 | 0.725 | 0.875 | 0.652 | 0.475 | 0.675 | – | – | 8258 | 74105 | 341035 |
| ERR | raw+summary-exch-code | 40 | 0.525 | 0.625 | 0.850 | 0.621 | 0.475 | 0.700 | – | – | 8234 | 51413 | 101420 |
| ERR | hybrid-lc+raw | 40 | 0.225 | 0.525 | 0.725 | 0.405 | 0.425 | 0.550 | – | – | 6443 | 86721 | 142578 |
| GOAL | lc-recall | 30 | 0.967 | 1.000 | 1.000 | 0.983 | – | – | – | – | 2999 | 41984 | 51443 |
| GOAL | summary-bm25 | 30 | 0.800 | 0.900 | 1.000 | 0.860 | – | – | – | – | 4537 | 262 | 414 |
| GOAL | raw-msg-lc | 30 | 0.267 | 0.533 | 0.667 | 0.417 | – | – | – | – | 7613 | 65268 | 155285 |
| GOAL | raw-msg-code | 30 | 0.233 | 0.533 | 0.633 | 0.391 | – | – | – | – | 7633 | 71666 | 177969 |
| GOAL | raw-exch-code | 30 | 0.233 | 0.600 | 0.700 | 0.418 | – | – | – | – | 7914 | 45733 | 99141 |
| GOAL | raw-exch-code-newest | 30 | 0.133 | 0.400 | 0.567 | 0.292 | – | – | – | – | 7932 | 80007 | 231127 |
| GOAL | raw-session-code | 30 | 0.300 | 0.533 | 0.667 | 0.433 | – | – | – | – | 4602 | 181107 | 565408 |
| GOAL | raw-exch-code-sum3 | 30 | 0.367 | 0.667 | 0.767 | 0.510 | – | – | – | – | 7882 | 50039 | 127764 |
| GOAL | raw-exch-code-k0.9b0.4 | 30 | 0.233 | 0.500 | 0.700 | 0.394 | – | – | – | – | 7935 | 44821 | 104411 |
| GOAL | raw+summary-exch-code | 30 | 0.333 | 0.667 | 0.767 | 0.519 | – | – | – | – | 7882 | 46245 | 94273 |
| GOAL | hybrid-lc+raw | 30 | 0.667 | 0.967 | 1.000 | 0.801 | – | – | – | – | 5966 | 88100 | 160329 |

## Raw-evidence queries split by summary coverage
| Type | Method | N | R@1 | R@3 | R@8 | MRR | Ev snippet | Ev located | Latest@1 | FalseHit | Bytes | µs mean | µs p95 |
|---|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| CMD/covered=false | lc-recall | 40 | 0.050 | 0.075 | 0.125 | 0.070 | 0.000 | 0.000 | – | – | 3879 | 50702 | 69183 |
| CMD/covered=false | summary-bm25 | 40 | 0.050 | 0.050 | 0.125 | 0.062 | 0.000 | 0.000 | – | – | 4487 | 419 | 973 |
| CMD/covered=false | raw-msg-lc | 40 | 0.925 | 0.975 | 1.000 | 0.951 | 0.875 | 0.875 | – | – | 7542 | 283798 | 626320 |
| CMD/covered=false | raw-msg-code | 40 | 0.925 | 1.000 | 1.000 | 0.958 | 0.925 | 0.925 | – | – | 7441 | 263251 | 780603 |
| CMD/covered=false | raw-exch-code | 40 | 0.800 | 0.900 | 0.975 | 0.866 | 0.725 | 0.725 | – | – | 8098 | 148057 | 380634 |
| CMD/covered=false | raw-exch-code-newest | 40 | 0.775 | 0.850 | 0.925 | 0.826 | 0.700 | 0.700 | – | – | 8124 | 182676 | 436637 |
| CMD/covered=false | raw-session-code | 40 | 0.750 | 0.825 | 0.950 | 0.813 | 0.125 | 0.950 | – | – | 4612 | 423933 | 1009883 |
| CMD/covered=false | raw-exch-code-sum3 | 40 | 0.800 | 0.925 | 0.950 | 0.863 | 0.700 | 0.700 | – | – | 8093 | 114713 | 186563 |
| CMD/covered=false | raw-exch-code-k0.9b0.4 | 40 | 0.775 | 0.950 | 1.000 | 0.862 | 0.800 | 0.800 | – | – | 8135 | 135238 | 262253 |
| CMD/covered=false | raw+summary-exch-code | 40 | 0.800 | 0.900 | 0.975 | 0.866 | 0.725 | 0.725 | – | – | 8099 | 116001 | 187467 |
| CMD/covered=false | hybrid-lc+raw | 40 | 0.550 | 0.825 | 0.950 | 0.695 | 0.700 | 0.700 | – | – | 6058 | 162778 | 234964 |
| ERR/covered=false | lc-recall | 40 | 0.050 | 0.075 | 0.150 | 0.071 | 0.000 | 0.000 | – | – | 4089 | 67753 | 104214 |
| ERR/covered=false | summary-bm25 | 40 | 0.075 | 0.125 | 0.150 | 0.099 | 0.000 | 0.000 | – | – | 4601 | 617 | 1531 |
| ERR/covered=false | raw-msg-lc | 40 | 0.425 | 0.600 | 0.825 | 0.559 | 0.425 | 0.600 | – | – | 8125 | 87184 | 263766 |
| ERR/covered=false | raw-msg-code | 40 | 0.525 | 0.600 | 0.825 | 0.613 | 0.525 | 0.625 | – | – | 8085 | 100871 | 265084 |
| ERR/covered=false | raw-exch-code | 40 | 0.525 | 0.625 | 0.850 | 0.621 | 0.475 | 0.700 | – | – | 8234 | 54549 | 120400 |
| ERR/covered=false | raw-exch-code-newest | 40 | 0.600 | 0.725 | 0.875 | 0.686 | 0.525 | 0.725 | – | – | 8233 | 121509 | 737073 |
| ERR/covered=false | raw-session-code | 40 | 0.400 | 0.625 | 0.800 | 0.536 | 0.225 | 0.800 | – | – | 4742 | 202478 | 638866 |
| ERR/covered=false | raw-exch-code-sum3 | 40 | 0.575 | 0.700 | 0.925 | 0.678 | 0.525 | 0.750 | – | – | 8197 | 49902 | 98678 |
| ERR/covered=false | raw-exch-code-k0.9b0.4 | 40 | 0.525 | 0.725 | 0.875 | 0.652 | 0.475 | 0.675 | – | – | 8258 | 74105 | 341035 |
| ERR/covered=false | raw+summary-exch-code | 40 | 0.525 | 0.625 | 0.850 | 0.621 | 0.475 | 0.700 | – | – | 8234 | 51413 | 101420 |
| ERR/covered=false | hybrid-lc+raw | 40 | 0.225 | 0.525 | 0.725 | 0.405 | 0.425 | 0.550 | – | – | 6443 | 86721 | 142578 |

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
| CMD | hit@8 | summary-bm25 | 40 | +0.000 | [-0.125, +0.125] |
| CMD | hit@8 | raw-msg-lc | 40 | +0.875 | [+0.750, +0.975] |
| CMD | hit@8 | raw-msg-code | 40 | +0.875 | [+0.750, +0.975] |
| CMD | hit@8 | raw-exch-code | 40 | +0.850 | [+0.725, +0.950] |
| CMD | hit@8 | raw-exch-code-newest | 40 | +0.800 | [+0.675, +0.925] |
| CMD | hit@8 | raw-session-code | 40 | +0.825 | [+0.700, +0.925] |
| CMD | hit@8 | raw-exch-code-sum3 | 40 | +0.825 | [+0.700, +0.925] |
| CMD | hit@8 | raw-exch-code-k0.9b0.4 | 40 | +0.875 | [+0.750, +0.975] |
| CMD | hit@8 | raw+summary-exch-code | 40 | +0.850 | [+0.725, +0.950] |
| CMD | hit@8 | hybrid-lc+raw | 40 | +0.825 | [+0.700, +0.925] |
| CMD | mrr | summary-bm25 | 40 | -0.008 | [-0.073, +0.044] |
| CMD | mrr | raw-msg-lc | 40 | +0.881 | [+0.783, +0.955] |
| CMD | mrr | raw-msg-code | 40 | +0.888 | [+0.796, +0.959] |
| CMD | mrr | raw-exch-code | 40 | +0.796 | [+0.687, +0.894] |
| CMD | mrr | raw-exch-code-newest | 40 | +0.756 | [+0.630, +0.870] |
| CMD | mrr | raw-session-code | 40 | +0.743 | [+0.622, +0.856] |
| CMD | mrr | raw-exch-code-sum3 | 40 | +0.793 | [+0.684, +0.896] |
| CMD | mrr | raw-exch-code-k0.9b0.4 | 40 | +0.792 | [+0.668, +0.896] |
| CMD | mrr | raw+summary-exch-code | 40 | +0.796 | [+0.687, +0.894] |
| CMD | mrr | hybrid-lc+raw | 40 | +0.625 | [+0.511, +0.741] |
| ERR | hit@8 | summary-bm25 | 40 | +0.000 | [-0.075, +0.075] |
| ERR | hit@8 | raw-msg-lc | 40 | +0.675 | [+0.525, +0.825] |
| ERR | hit@8 | raw-msg-code | 40 | +0.675 | [+0.525, +0.825] |
| ERR | hit@8 | raw-exch-code | 40 | +0.700 | [+0.550, +0.825] |
| ERR | hit@8 | raw-exch-code-newest | 40 | +0.725 | [+0.600, +0.850] |
| ERR | hit@8 | raw-session-code | 40 | +0.650 | [+0.500, +0.800] |
| ERR | hit@8 | raw-exch-code-sum3 | 40 | +0.775 | [+0.650, +0.900] |
| ERR | hit@8 | raw-exch-code-k0.9b0.4 | 40 | +0.725 | [+0.600, +0.850] |
| ERR | hit@8 | raw+summary-exch-code | 40 | +0.700 | [+0.550, +0.825] |
| ERR | hit@8 | hybrid-lc+raw | 40 | +0.575 | [+0.425, +0.725] |
| ERR | mrr | summary-bm25 | 40 | +0.028 | [-0.050, +0.113] |
| ERR | mrr | raw-msg-lc | 40 | +0.488 | [+0.361, +0.625] |
| ERR | mrr | raw-msg-code | 40 | +0.542 | [+0.404, +0.678] |
| ERR | mrr | raw-exch-code | 40 | +0.549 | [+0.416, +0.687] |
| ERR | mrr | raw-exch-code-newest | 40 | +0.614 | [+0.465, +0.761] |
| ERR | mrr | raw-session-code | 40 | +0.465 | [+0.345, +0.586] |
| ERR | mrr | raw-exch-code-sum3 | 40 | +0.607 | [+0.485, +0.736] |
| ERR | mrr | raw-exch-code-k0.9b0.4 | 40 | +0.581 | [+0.456, +0.709] |
| ERR | mrr | raw+summary-exch-code | 40 | +0.549 | [+0.416, +0.687] |
| ERR | mrr | hybrid-lc+raw | 40 | +0.334 | [+0.237, +0.439] |
| GOAL | hit@8 | summary-bm25 | 30 | +0.000 | [+0.000, +0.000] |
| GOAL | hit@8 | raw-msg-lc | 30 | -0.333 | [-0.500, -0.167] |
| GOAL | hit@8 | raw-msg-code | 30 | -0.367 | [-0.533, -0.200] |
| GOAL | hit@8 | raw-exch-code | 30 | -0.300 | [-0.467, -0.133] |
| GOAL | hit@8 | raw-exch-code-newest | 30 | -0.433 | [-0.600, -0.267] |
| GOAL | hit@8 | raw-session-code | 30 | -0.333 | [-0.500, -0.167] |
| GOAL | hit@8 | raw-exch-code-sum3 | 30 | -0.233 | [-0.400, -0.100] |
| GOAL | hit@8 | raw-exch-code-k0.9b0.4 | 30 | -0.300 | [-0.467, -0.167] |
| GOAL | hit@8 | raw+summary-exch-code | 30 | -0.233 | [-0.400, -0.100] |
| GOAL | hit@8 | hybrid-lc+raw | 30 | +0.000 | [+0.000, +0.000] |
| GOAL | mrr | summary-bm25 | 30 | -0.123 | [-0.234, -0.017] |
| GOAL | mrr | raw-msg-lc | 30 | -0.566 | [-0.713, -0.418] |
| GOAL | mrr | raw-msg-code | 30 | -0.592 | [-0.737, -0.444] |
| GOAL | mrr | raw-exch-code | 30 | -0.566 | [-0.702, -0.425] |
| GOAL | mrr | raw-exch-code-newest | 30 | -0.691 | [-0.814, -0.555] |
| GOAL | mrr | raw-session-code | 30 | -0.550 | [-0.706, -0.396] |
| GOAL | mrr | raw-exch-code-sum3 | 30 | -0.473 | [-0.630, -0.317] |
| GOAL | mrr | raw-exch-code-k0.9b0.4 | 30 | -0.589 | [-0.731, -0.445] |
| GOAL | mrr | raw+summary-exch-code | 30 | -0.464 | [-0.606, -0.317] |
| GOAL | mrr | hybrid-lc+raw | 30 | -0.182 | [-0.288, -0.089] |

## Abstention threshold sweep
| Method | τ | FalseHit | R@1 answered | Answered |
|---|---:|---:|---:|---:|
| lc-recall | 0.0 | 1.000 | 0.300 | 1.000 |
| lc-recall | 0.2 | 1.000 | 0.300 | 1.000 |
| lc-recall | 0.4 | 1.000 | 0.300 | 1.000 |
| lc-recall | 0.5 | 1.000 | 0.300 | 1.000 |
| lc-recall | 0.6 | 1.000 | 0.300 | 1.000 |
| lc-recall | 0.7 | 1.000 | 0.300 | 1.000 |
| lc-recall | 0.8 | 1.000 | 0.300 | 1.000 |
| lc-recall | 0.9 | 1.000 | 0.300 | 1.000 |
| lc-recall | 1.0 | 1.000 | 0.300 | 1.000 |
| summary-bm25 | 0.0 | 1.000 | 0.264 | 1.000 |
| summary-bm25 | 0.2 | 1.000 | 0.264 | 1.000 |
| summary-bm25 | 0.4 | 0.725 | 0.255 | 0.927 |
| summary-bm25 | 0.5 | 0.425 | 0.245 | 0.764 |
| summary-bm25 | 0.6 | 0.275 | 0.218 | 0.509 |
| summary-bm25 | 0.7 | 0.050 | 0.218 | 0.382 |
| summary-bm25 | 0.8 | 0.025 | 0.218 | 0.282 |
| summary-bm25 | 0.9 | 0.000 | 0.218 | 0.264 |
| summary-bm25 | 1.0 | 0.000 | 0.218 | 0.255 |
| raw-msg-lc | 0.0 | 1.000 | 0.564 | 1.000 |
| raw-msg-lc | 0.2 | 1.000 | 0.564 | 1.000 |
| raw-msg-lc | 0.4 | 0.950 | 0.564 | 1.000 |
| raw-msg-lc | 0.5 | 0.900 | 0.564 | 0.991 |
| raw-msg-lc | 0.6 | 0.825 | 0.564 | 0.991 |
| raw-msg-lc | 0.7 | 0.800 | 0.555 | 0.973 |
| raw-msg-lc | 0.8 | 0.750 | 0.545 | 0.909 |
| raw-msg-lc | 0.9 | 0.650 | 0.527 | 0.855 |
| raw-msg-lc | 1.0 | 0.550 | 0.509 | 0.827 |
| raw-msg-code | 0.0 | 1.000 | 0.591 | 1.000 |
| raw-msg-code | 0.2 | 1.000 | 0.591 | 1.000 |
| raw-msg-code | 0.4 | 0.975 | 0.591 | 1.000 |
| raw-msg-code | 0.5 | 0.950 | 0.591 | 0.991 |
| raw-msg-code | 0.6 | 0.800 | 0.591 | 0.991 |
| raw-msg-code | 0.7 | 0.725 | 0.582 | 0.964 |
| raw-msg-code | 0.8 | 0.725 | 0.573 | 0.909 |
| raw-msg-code | 0.9 | 0.600 | 0.564 | 0.864 |
| raw-msg-code | 1.0 | 0.525 | 0.555 | 0.845 |
| raw-exch-code | 0.0 | 1.000 | 0.545 | 1.000 |
| raw-exch-code | 0.2 | 1.000 | 0.545 | 1.000 |
| raw-exch-code | 0.4 | 0.975 | 0.545 | 1.000 |
| raw-exch-code | 0.5 | 0.950 | 0.545 | 0.991 |
| raw-exch-code | 0.6 | 0.875 | 0.545 | 0.991 |
| raw-exch-code | 0.7 | 0.825 | 0.536 | 0.964 |
| raw-exch-code | 0.8 | 0.775 | 0.518 | 0.918 |
| raw-exch-code | 0.9 | 0.700 | 0.500 | 0.855 |
| raw-exch-code | 1.0 | 0.600 | 0.464 | 0.800 |
| raw-exch-code-newest | 0.0 | 1.000 | 0.536 | 1.000 |
| raw-exch-code-newest | 0.2 | 1.000 | 0.536 | 1.000 |
| raw-exch-code-newest | 0.4 | 0.975 | 0.536 | 1.000 |
| raw-exch-code-newest | 0.5 | 0.950 | 0.536 | 0.991 |
| raw-exch-code-newest | 0.6 | 0.875 | 0.536 | 0.991 |
| raw-exch-code-newest | 0.7 | 0.825 | 0.536 | 0.964 |
| raw-exch-code-newest | 0.8 | 0.775 | 0.518 | 0.918 |
| raw-exch-code-newest | 0.9 | 0.700 | 0.500 | 0.855 |
| raw-exch-code-newest | 1.0 | 0.600 | 0.464 | 0.800 |
| raw-session-code | 0.0 | 1.000 | 0.500 | 1.000 |
| raw-session-code | 0.2 | 1.000 | 0.500 | 1.000 |
| raw-session-code | 0.4 | 1.000 | 0.500 | 1.000 |
| raw-session-code | 0.5 | 1.000 | 0.500 | 1.000 |
| raw-session-code | 0.6 | 1.000 | 0.500 | 1.000 |
| raw-session-code | 0.7 | 1.000 | 0.500 | 0.991 |
| raw-session-code | 0.8 | 1.000 | 0.500 | 0.991 |
| raw-session-code | 0.9 | 0.975 | 0.500 | 0.973 |
| raw-session-code | 1.0 | 0.950 | 0.500 | 0.964 |
| raw-exch-code-sum3 | 0.0 | 1.000 | 0.600 | 1.000 |
| raw-exch-code-sum3 | 0.2 | 1.000 | 0.600 | 1.000 |
| raw-exch-code-sum3 | 0.4 | 0.975 | 0.600 | 1.000 |
| raw-exch-code-sum3 | 0.5 | 0.875 | 0.600 | 0.991 |
| raw-exch-code-sum3 | 0.6 | 0.850 | 0.591 | 0.964 |
| raw-exch-code-sum3 | 0.7 | 0.725 | 0.582 | 0.936 |
| raw-exch-code-sum3 | 0.8 | 0.700 | 0.564 | 0.855 |
| raw-exch-code-sum3 | 0.9 | 0.625 | 0.536 | 0.791 |
| raw-exch-code-sum3 | 1.0 | 0.550 | 0.491 | 0.727 |
| raw-exch-code-k0.9b0.4 | 0.0 | 1.000 | 0.536 | 1.000 |
| raw-exch-code-k0.9b0.4 | 0.2 | 1.000 | 0.536 | 1.000 |
| raw-exch-code-k0.9b0.4 | 0.4 | 1.000 | 0.536 | 1.000 |
| raw-exch-code-k0.9b0.4 | 0.5 | 1.000 | 0.536 | 0.991 |
| raw-exch-code-k0.9b0.4 | 0.6 | 0.950 | 0.536 | 0.991 |
| raw-exch-code-k0.9b0.4 | 0.7 | 0.925 | 0.536 | 0.982 |
| raw-exch-code-k0.9b0.4 | 0.8 | 0.825 | 0.518 | 0.945 |
| raw-exch-code-k0.9b0.4 | 0.9 | 0.700 | 0.500 | 0.900 |
| raw-exch-code-k0.9b0.4 | 1.0 | 0.650 | 0.473 | 0.855 |
| raw+summary-exch-code | 0.0 | 1.000 | 0.573 | 1.000 |
| raw+summary-exch-code | 0.2 | 1.000 | 0.573 | 1.000 |
| raw+summary-exch-code | 0.4 | 0.975 | 0.573 | 1.000 |
| raw+summary-exch-code | 0.5 | 0.950 | 0.573 | 1.000 |
| raw+summary-exch-code | 0.6 | 0.875 | 0.573 | 1.000 |
| raw+summary-exch-code | 0.7 | 0.825 | 0.573 | 0.991 |
| raw+summary-exch-code | 0.8 | 0.775 | 0.555 | 0.945 |
| raw+summary-exch-code | 0.9 | 0.700 | 0.536 | 0.882 |
| raw+summary-exch-code | 1.0 | 0.600 | 0.509 | 0.836 |
| hybrid-lc+raw | 0.0 | 1.000 | 0.464 | 1.000 |
| hybrid-lc+raw | 0.2 | 1.000 | 0.464 | 1.000 |
| hybrid-lc+raw | 0.4 | 0.975 | 0.464 | 1.000 |
| hybrid-lc+raw | 0.5 | 0.950 | 0.455 | 0.991 |
| hybrid-lc+raw | 0.6 | 0.875 | 0.455 | 0.991 |
| hybrid-lc+raw | 0.7 | 0.825 | 0.445 | 0.964 |
| hybrid-lc+raw | 0.8 | 0.775 | 0.418 | 0.918 |
| hybrid-lc+raw | 0.9 | 0.700 | 0.382 | 0.855 |
| hybrid-lc+raw | 1.0 | 0.600 | 0.345 | 0.800 |

## Agent-driven exploration (recall then read_thread pages) vs one raw-log call
| Type | N | Found via recall+pages | Oracle calls | Oracle bytes | Exhaustive calls | Exhaustive bytes | Raw call located | Raw call bytes |
|---|---:|---:|---:|---:|---:|---:|---:|---:|
| ERR | 40 | 0.150 | 39.50 | 1204646 | 68.67 | 2068177 | 0.700 | 8234 |
| CMD | 40 | 0.125 | 53.40 | 1644674 | 89.40 | 2732927 | 0.725 | 8098 |
