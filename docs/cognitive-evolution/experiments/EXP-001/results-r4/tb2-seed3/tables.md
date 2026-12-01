## Corpus
- world 0: 212 sessions, 6569 messages, raw 10863433 B, summary fields 282191 B; notes 88, brief 0, final 141, resolution 138; units map[raw+summary-exch-code:5372 raw-exch-code:5160 raw-exch-code-k0.9b0.4:5160 raw-exch-code-sum3:5160 raw-msg-code:8548 raw-msg-lc:8548 raw-session-code:212 summary-bm25:212]; build ms map[raw+summary-exch-code:936.729 raw-exch-code:879.206 raw-exch-code-k0.9b0.4:1030.683 raw-exch-code-sum3:1229.457 raw-msg-code:1134.207 raw-msg-lc:774.619 raw-session-code:816.209 summary-bm25:19.088]

## Evidence atoms also present in their session's summary fields (H1)
- ERR: 2698 atoms; verbatim in summary 6 (0.002); ≥80% of tokens in summary 54 (0.020)
- CMD: 1767 atoms; verbatim in summary 0 (0.000); ≥80% of tokens in summary 43 (0.024)

## Retrieval by query type
| Type | Method | N | R@1 | R@3 | R@8 | MRR | Ev snippet | Ev located | Latest@1 | FalseHit | Bytes | µs mean | µs p95 |
|---|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| ABSTAIN | lc-recall | 40 | – | – | – | – | – | – | – | 1.000 | 7237 | 18032 | 24614 |
| ABSTAIN | summary-bm25 | 40 | – | – | – | – | – | – | – | 1.000 | 4634 | 177 | 561 |
| ABSTAIN | raw-msg-lc | 40 | – | – | – | – | – | – | – | 1.000 | 7792 | 1658 | 3260 |
| ABSTAIN | raw-msg-code | 40 | – | – | – | – | – | – | – | 1.000 | 7795 | 1755 | 3315 |
| ABSTAIN | raw-exch-code | 40 | – | – | – | – | – | – | – | 1.000 | 7966 | 1561 | 3606 |
| ABSTAIN | raw-exch-code-newest | 40 | – | – | – | – | – | – | – | 1.000 | 7959 | 1330 | 2551 |
| ABSTAIN | raw-session-code | 40 | – | – | – | – | – | – | – | 1.000 | 4812 | 4614 | 7735 |
| ABSTAIN | raw-exch-code-sum3 | 40 | – | – | – | – | – | – | – | 1.000 | 8086 | 5272 | 31649 |
| ABSTAIN | raw-exch-code-k0.9b0.4 | 40 | – | – | – | – | – | – | – | 1.000 | 8080 | 3789 | 7564 |
| ABSTAIN | raw+summary-exch-code | 40 | – | – | – | – | – | – | – | 1.000 | 7978 | 2125 | 4996 |
| ABSTAIN | hybrid-lc+raw | 40 | – | – | – | – | – | – | – | 1.000 | 7905 | 18697 | 24019 |
| CMD | lc-recall | 40 | 0.150 | 0.325 | 0.500 | 0.256 | 0.000 | 0.000 | – | – | 8221 | 16415 | 20089 |
| CMD | summary-bm25 | 40 | 0.175 | 0.275 | 0.475 | 0.259 | 0.000 | 0.000 | – | – | 4674 | 186 | 312 |
| CMD | raw-msg-lc | 40 | 0.475 | 0.725 | 0.900 | 0.613 | 0.825 | 0.825 | – | – | 7457 | 2253 | 3232 |
| CMD | raw-msg-code | 40 | 0.550 | 0.725 | 0.900 | 0.653 | 0.850 | 0.850 | – | – | 7420 | 2217 | 3225 |
| CMD | raw-exch-code | 40 | 0.525 | 0.800 | 0.925 | 0.659 | 0.800 | 0.800 | – | – | 8291 | 1561 | 2190 |
| CMD | raw-exch-code-newest | 40 | 0.400 | 0.700 | 0.900 | 0.571 | 0.775 | 0.775 | – | – | 8291 | 1661 | 3130 |
| CMD | raw-session-code | 40 | 0.375 | 0.525 | 0.800 | 0.493 | 0.525 | 0.800 | – | – | 4852 | 4421 | 10849 |
| CMD | raw-exch-code-sum3 | 40 | 0.400 | 0.675 | 0.875 | 0.551 | 0.750 | 0.750 | – | – | 8311 | 1490 | 2012 |
| CMD | raw-exch-code-k0.9b0.4 | 40 | 0.425 | 0.800 | 0.900 | 0.608 | 0.800 | 0.800 | – | – | 8315 | 3086 | 6419 |
| CMD | raw+summary-exch-code | 40 | 0.525 | 0.800 | 0.925 | 0.659 | 0.800 | 0.800 | – | – | 8311 | 6311 | 47452 |
| CMD | hybrid-lc+raw | 40 | 0.375 | 0.600 | 0.875 | 0.528 | 0.725 | 0.725 | – | – | 8814 | 20744 | 30486 |
| ERR | lc-recall | 40 | 0.250 | 0.300 | 0.375 | 0.291 | 0.000 | 0.000 | – | – | 7204 | 17194 | 19488 |
| ERR | summary-bm25 | 40 | 0.250 | 0.325 | 0.425 | 0.304 | 0.025 | 0.025 | – | – | 4577 | 163 | 262 |
| ERR | raw-msg-lc | 40 | 0.800 | 0.925 | 0.975 | 0.863 | 0.700 | 0.975 | – | – | 7402 | 1931 | 4198 |
| ERR | raw-msg-code | 40 | 0.850 | 0.925 | 0.950 | 0.883 | 0.675 | 0.950 | – | – | 7439 | 2047 | 3981 |
| ERR | raw-exch-code | 40 | 0.875 | 0.925 | 0.975 | 0.900 | 0.700 | 0.975 | – | – | 8000 | 1666 | 3792 |
| ERR | raw-exch-code-newest | 40 | 0.750 | 0.825 | 0.950 | 0.813 | 0.675 | 0.950 | – | – | 7998 | 1531 | 3450 |
| ERR | raw-session-code | 40 | 0.800 | 0.900 | 0.925 | 0.845 | 0.575 | 0.925 | – | – | 4777 | 5427 | 12840 |
| ERR | raw-exch-code-sum3 | 40 | 0.725 | 0.925 | 0.950 | 0.816 | 0.675 | 0.950 | – | – | 7982 | 1496 | 3503 |
| ERR | raw-exch-code-k0.9b0.4 | 40 | 0.775 | 0.950 | 0.975 | 0.854 | 0.700 | 0.975 | – | – | 8060 | 3401 | 8917 |
| ERR | raw+summary-exch-code | 40 | 0.850 | 0.925 | 0.975 | 0.888 | 0.700 | 0.975 | – | – | 7978 | 12412 | 85950 |
| ERR | hybrid-lc+raw | 40 | 0.475 | 0.775 | 0.925 | 0.631 | 0.675 | 0.925 | – | – | 8136 | 23453 | 34421 |
| GOAL | lc-recall | 16 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | – | – | 5982 | 16461 | 19985 |
| GOAL | summary-bm25 | 16 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | – | – | 4185 | 201 | 556 |
| GOAL | raw-msg-lc | 16 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | – | – | 6502 | 1054 | 2489 |
| GOAL | raw-msg-code | 16 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | – | – | 6514 | 1035 | 2306 |
| GOAL | raw-exch-code | 16 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | – | – | 6767 | 911 | 1676 |
| GOAL | raw-exch-code-newest | 16 | 0.938 | 1.000 | 1.000 | 0.969 | – | – | – | – | 7027 | 846 | 1750 |
| GOAL | raw-session-code | 16 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | – | – | 4670 | 3287 | 8893 |
| GOAL | raw-exch-code-sum3 | 16 | 0.938 | 0.938 | 0.938 | 0.938 | – | – | – | – | 7311 | 1836 | 6445 |
| GOAL | raw-exch-code-k0.9b0.4 | 16 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | – | – | 6896 | 1680 | 4802 |
| GOAL | raw+summary-exch-code | 16 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | – | – | 6708 | 13727 | 66571 |
| GOAL | hybrid-lc+raw | 16 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | – | – | 7116 | 18086 | 23183 |
| NOTE | lc-recall | 40 | 0.850 | 0.975 | 1.000 | 0.908 | 1.000 | 1.000 | – | – | 8837 | 16318 | 18209 |
| NOTE | summary-bm25 | 40 | 0.850 | 0.950 | 1.000 | 0.904 | 0.775 | 1.000 | – | – | 4708 | 301 | 784 |
| NOTE | raw-msg-lc | 40 | 0.900 | 0.950 | 0.975 | 0.927 | 0.850 | 0.950 | – | – | 7819 | 1497 | 3121 |
| NOTE | raw-msg-code | 40 | 0.900 | 0.975 | 1.000 | 0.933 | 0.875 | 0.975 | – | – | 7821 | 1504 | 3018 |
| NOTE | raw-exch-code | 40 | 0.925 | 0.975 | 0.975 | 0.946 | 0.875 | 0.975 | – | – | 7962 | 1307 | 2456 |
| NOTE | raw-exch-code-newest | 40 | 0.900 | 0.950 | 1.000 | 0.935 | 0.900 | 1.000 | – | – | 7960 | 1161 | 2405 |
| NOTE | raw-session-code | 40 | 0.800 | 0.900 | 1.000 | 0.857 | 0.250 | 1.000 | – | – | 4805 | 5107 | 10746 |
| NOTE | raw-exch-code-sum3 | 40 | 0.950 | 0.975 | 1.000 | 0.966 | 0.900 | 1.000 | – | – | 7981 | 1441 | 2896 |
| NOTE | raw-exch-code-k0.9b0.4 | 40 | 0.900 | 0.975 | 0.975 | 0.933 | 0.875 | 0.975 | – | – | 8011 | 1904 | 4906 |
| NOTE | raw+summary-exch-code | 40 | 0.925 | 0.975 | 1.000 | 0.949 | 0.900 | 1.000 | – | – | 7966 | 4662 | 18919 |
| NOTE | hybrid-lc+raw | 40 | 0.900 | 0.950 | 1.000 | 0.934 | 1.000 | 1.000 | – | – | 9054 | 19625 | 29367 |

## Raw-evidence queries split by summary coverage
| Type | Method | N | R@1 | R@3 | R@8 | MRR | Ev snippet | Ev located | Latest@1 | FalseHit | Bytes | µs mean | µs p95 |
|---|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| CMD/covered=false | lc-recall | 40 | 0.150 | 0.325 | 0.500 | 0.256 | 0.000 | 0.000 | – | – | 8221 | 16415 | 20089 |
| CMD/covered=false | summary-bm25 | 40 | 0.175 | 0.275 | 0.475 | 0.259 | 0.000 | 0.000 | – | – | 4674 | 186 | 312 |
| CMD/covered=false | raw-msg-lc | 40 | 0.475 | 0.725 | 0.900 | 0.613 | 0.825 | 0.825 | – | – | 7457 | 2253 | 3232 |
| CMD/covered=false | raw-msg-code | 40 | 0.550 | 0.725 | 0.900 | 0.653 | 0.850 | 0.850 | – | – | 7420 | 2217 | 3225 |
| CMD/covered=false | raw-exch-code | 40 | 0.525 | 0.800 | 0.925 | 0.659 | 0.800 | 0.800 | – | – | 8291 | 1561 | 2190 |
| CMD/covered=false | raw-exch-code-newest | 40 | 0.400 | 0.700 | 0.900 | 0.571 | 0.775 | 0.775 | – | – | 8291 | 1661 | 3130 |
| CMD/covered=false | raw-session-code | 40 | 0.375 | 0.525 | 0.800 | 0.493 | 0.525 | 0.800 | – | – | 4852 | 4421 | 10849 |
| CMD/covered=false | raw-exch-code-sum3 | 40 | 0.400 | 0.675 | 0.875 | 0.551 | 0.750 | 0.750 | – | – | 8311 | 1490 | 2012 |
| CMD/covered=false | raw-exch-code-k0.9b0.4 | 40 | 0.425 | 0.800 | 0.900 | 0.608 | 0.800 | 0.800 | – | – | 8315 | 3086 | 6419 |
| CMD/covered=false | raw+summary-exch-code | 40 | 0.525 | 0.800 | 0.925 | 0.659 | 0.800 | 0.800 | – | – | 8311 | 6311 | 47452 |
| CMD/covered=false | hybrid-lc+raw | 40 | 0.375 | 0.600 | 0.875 | 0.528 | 0.725 | 0.725 | – | – | 8814 | 20744 | 30486 |
| ERR/covered=false | lc-recall | 35 | 0.171 | 0.229 | 0.286 | 0.211 | 0.000 | 0.000 | – | – | 7033 | 17188 | 19488 |
| ERR/covered=false | summary-bm25 | 35 | 0.143 | 0.229 | 0.343 | 0.205 | 0.000 | 0.000 | – | – | 4568 | 158 | 257 |
| ERR/covered=false | raw-msg-lc | 35 | 0.771 | 0.914 | 0.971 | 0.844 | 0.657 | 0.971 | – | – | 7425 | 1961 | 4198 |
| ERR/covered=false | raw-msg-code | 35 | 0.829 | 0.914 | 0.943 | 0.867 | 0.629 | 0.943 | – | – | 7462 | 2108 | 3981 |
| ERR/covered=false | raw-exch-code | 35 | 0.857 | 0.914 | 0.971 | 0.886 | 0.657 | 0.971 | – | – | 8014 | 1721 | 3792 |
| ERR/covered=false | raw-exch-code-newest | 35 | 0.743 | 0.800 | 0.943 | 0.801 | 0.629 | 0.943 | – | – | 8012 | 1559 | 3450 |
| ERR/covered=false | raw-session-code | 35 | 0.800 | 0.886 | 0.914 | 0.842 | 0.543 | 0.914 | – | – | 4779 | 5528 | 12840 |
| ERR/covered=false | raw-exch-code-sum3 | 35 | 0.714 | 0.914 | 0.943 | 0.809 | 0.629 | 0.943 | – | – | 7996 | 1532 | 3503 |
| ERR/covered=false | raw-exch-code-k0.9b0.4 | 35 | 0.771 | 0.943 | 0.971 | 0.848 | 0.657 | 0.971 | – | – | 8076 | 3646 | 8917 |
| ERR/covered=false | raw+summary-exch-code | 35 | 0.829 | 0.914 | 0.971 | 0.872 | 0.657 | 0.971 | – | – | 7991 | 12992 | 85950 |
| ERR/covered=false | hybrid-lc+raw | 35 | 0.400 | 0.743 | 0.914 | 0.578 | 0.629 | 0.914 | – | – | 8005 | 23761 | 34421 |
| ERR/covered=true | lc-recall | 5 | 0.800 | 0.800 | 1.000 | 0.850 | 0.000 | 0.000 | – | – | 8402 | 17232 | 18141 |
| ERR/covered=true | summary-bm25 | 5 | 1.000 | 1.000 | 1.000 | 1.000 | 0.200 | 0.200 | – | – | 4646 | 196 | 304 |
| ERR/covered=true | raw-msg-lc | 5 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | 7242 | 1717 | 2636 |
| ERR/covered=true | raw-msg-code | 5 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | 7283 | 1619 | 2533 |
| ERR/covered=true | raw-exch-code | 5 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | 7900 | 1283 | 2222 |
| ERR/covered=true | raw-exch-code-newest | 5 | 0.800 | 1.000 | 1.000 | 0.900 | 1.000 | 1.000 | – | – | 7900 | 1336 | 2357 |
| ERR/covered=true | raw-session-code | 5 | 0.800 | 1.000 | 1.000 | 0.867 | 0.800 | 1.000 | – | – | 4763 | 4720 | 6471 |
| ERR/covered=true | raw-exch-code-sum3 | 5 | 0.800 | 1.000 | 1.000 | 0.867 | 1.000 | 1.000 | – | – | 7884 | 1243 | 2025 |
| ERR/covered=true | raw-exch-code-k0.9b0.4 | 5 | 0.800 | 1.000 | 1.000 | 0.900 | 1.000 | 1.000 | – | – | 7946 | 1689 | 2543 |
| ERR/covered=true | raw+summary-exch-code | 5 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | 7892 | 8355 | 18423 |
| ERR/covered=true | hybrid-lc+raw | 5 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | 9051 | 21298 | 23084 |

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
| CMD | hit@8 | summary-bm25 | 40 | -0.025 | [-0.125, +0.075] |
| CMD | hit@8 | raw-msg-lc | 40 | +0.400 | [+0.225, +0.575] |
| CMD | hit@8 | raw-msg-code | 40 | +0.400 | [+0.225, +0.575] |
| CMD | hit@8 | raw-exch-code | 40 | +0.425 | [+0.250, +0.600] |
| CMD | hit@8 | raw-exch-code-newest | 40 | +0.400 | [+0.225, +0.575] |
| CMD | hit@8 | raw-session-code | 40 | +0.300 | [+0.125, +0.475] |
| CMD | hit@8 | raw-exch-code-sum3 | 40 | +0.375 | [+0.200, +0.550] |
| CMD | hit@8 | raw-exch-code-k0.9b0.4 | 40 | +0.400 | [+0.225, +0.575] |
| CMD | hit@8 | raw+summary-exch-code | 40 | +0.425 | [+0.250, +0.600] |
| CMD | hit@8 | hybrid-lc+raw | 40 | +0.375 | [+0.225, +0.525] |
| CMD | mrr | summary-bm25 | 40 | +0.004 | [-0.099, +0.109] |
| CMD | mrr | raw-msg-lc | 40 | +0.357 | [+0.210, +0.505] |
| CMD | mrr | raw-msg-code | 40 | +0.397 | [+0.250, +0.553] |
| CMD | mrr | raw-exch-code | 40 | +0.403 | [+0.242, +0.558] |
| CMD | mrr | raw-exch-code-newest | 40 | +0.316 | [+0.165, +0.473] |
| CMD | mrr | raw-session-code | 40 | +0.238 | [+0.073, +0.397] |
| CMD | mrr | raw-exch-code-sum3 | 40 | +0.295 | [+0.135, +0.455] |
| CMD | mrr | raw-exch-code-k0.9b0.4 | 40 | +0.352 | [+0.214, +0.494] |
| CMD | mrr | raw+summary-exch-code | 40 | +0.403 | [+0.242, +0.558] |
| CMD | mrr | hybrid-lc+raw | 40 | +0.273 | [+0.172, +0.372] |
| ERR | hit@8 | summary-bm25 | 40 | +0.050 | [+0.000, +0.125] |
| ERR | hit@8 | raw-msg-lc | 40 | +0.600 | [+0.450, +0.750] |
| ERR | hit@8 | raw-msg-code | 40 | +0.575 | [+0.425, +0.725] |
| ERR | hit@8 | raw-exch-code | 40 | +0.600 | [+0.450, +0.750] |
| ERR | hit@8 | raw-exch-code-newest | 40 | +0.575 | [+0.425, +0.725] |
| ERR | hit@8 | raw-session-code | 40 | +0.550 | [+0.400, +0.700] |
| ERR | hit@8 | raw-exch-code-sum3 | 40 | +0.575 | [+0.425, +0.725] |
| ERR | hit@8 | raw-exch-code-k0.9b0.4 | 40 | +0.600 | [+0.450, +0.750] |
| ERR | hit@8 | raw+summary-exch-code | 40 | +0.600 | [+0.450, +0.750] |
| ERR | hit@8 | hybrid-lc+raw | 40 | +0.550 | [+0.400, +0.700] |
| ERR | mrr | summary-bm25 | 40 | +0.013 | [-0.059, +0.094] |
| ERR | mrr | raw-msg-lc | 40 | +0.572 | [+0.420, +0.720] |
| ERR | mrr | raw-msg-code | 40 | +0.592 | [+0.438, +0.746] |
| ERR | mrr | raw-exch-code | 40 | +0.609 | [+0.449, +0.762] |
| ERR | mrr | raw-exch-code-newest | 40 | +0.522 | [+0.351, +0.693] |
| ERR | mrr | raw-session-code | 40 | +0.554 | [+0.406, +0.699] |
| ERR | mrr | raw-exch-code-sum3 | 40 | +0.525 | [+0.390, +0.667] |
| ERR | mrr | raw-exch-code-k0.9b0.4 | 40 | +0.563 | [+0.405, +0.718] |
| ERR | mrr | raw+summary-exch-code | 40 | +0.597 | [+0.439, +0.748] |
| ERR | mrr | hybrid-lc+raw | 40 | +0.340 | [+0.239, +0.455] |
| GOAL | hit@8 | summary-bm25 | 16 | +0.000 | [+0.000, +0.000] |
| GOAL | hit@8 | raw-msg-lc | 16 | +0.000 | [+0.000, +0.000] |
| GOAL | hit@8 | raw-msg-code | 16 | +0.000 | [+0.000, +0.000] |
| GOAL | hit@8 | raw-exch-code | 16 | +0.000 | [+0.000, +0.000] |
| GOAL | hit@8 | raw-exch-code-newest | 16 | +0.000 | [+0.000, +0.000] |
| GOAL | hit@8 | raw-session-code | 16 | +0.000 | [+0.000, +0.000] |
| GOAL | hit@8 | raw-exch-code-sum3 | 16 | -0.062 | [-0.188, +0.000] |
| GOAL | hit@8 | raw-exch-code-k0.9b0.4 | 16 | +0.000 | [+0.000, +0.000] |
| GOAL | hit@8 | raw+summary-exch-code | 16 | +0.000 | [+0.000, +0.000] |
| GOAL | hit@8 | hybrid-lc+raw | 16 | +0.000 | [+0.000, +0.000] |
| GOAL | mrr | summary-bm25 | 16 | +0.000 | [+0.000, +0.000] |
| GOAL | mrr | raw-msg-lc | 16 | +0.000 | [+0.000, +0.000] |
| GOAL | mrr | raw-msg-code | 16 | +0.000 | [+0.000, +0.000] |
| GOAL | mrr | raw-exch-code | 16 | +0.000 | [+0.000, +0.000] |
| GOAL | mrr | raw-exch-code-newest | 16 | -0.031 | [-0.094, +0.000] |
| GOAL | mrr | raw-session-code | 16 | +0.000 | [+0.000, +0.000] |
| GOAL | mrr | raw-exch-code-sum3 | 16 | -0.062 | [-0.188, +0.000] |
| GOAL | mrr | raw-exch-code-k0.9b0.4 | 16 | +0.000 | [+0.000, +0.000] |
| GOAL | mrr | raw+summary-exch-code | 16 | +0.000 | [+0.000, +0.000] |
| GOAL | mrr | hybrid-lc+raw | 16 | +0.000 | [+0.000, +0.000] |
| NOTE | hit@8 | summary-bm25 | 40 | +0.000 | [+0.000, +0.000] |
| NOTE | hit@8 | raw-msg-lc | 40 | -0.025 | [-0.075, +0.000] |
| NOTE | hit@8 | raw-msg-code | 40 | +0.000 | [+0.000, +0.000] |
| NOTE | hit@8 | raw-exch-code | 40 | -0.025 | [-0.075, +0.000] |
| NOTE | hit@8 | raw-exch-code-newest | 40 | +0.000 | [+0.000, +0.000] |
| NOTE | hit@8 | raw-session-code | 40 | +0.000 | [+0.000, +0.000] |
| NOTE | hit@8 | raw-exch-code-sum3 | 40 | +0.000 | [+0.000, +0.000] |
| NOTE | hit@8 | raw-exch-code-k0.9b0.4 | 40 | -0.025 | [-0.075, +0.000] |
| NOTE | hit@8 | raw+summary-exch-code | 40 | +0.000 | [+0.000, +0.000] |
| NOTE | hit@8 | hybrid-lc+raw | 40 | +0.000 | [+0.000, +0.000] |
| NOTE | mrr | summary-bm25 | 40 | -0.004 | [-0.102, +0.084] |
| NOTE | mrr | raw-msg-lc | 40 | +0.019 | [-0.056, +0.096] |
| NOTE | mrr | raw-msg-code | 40 | +0.024 | [-0.050, +0.100] |
| NOTE | mrr | raw-exch-code | 40 | +0.037 | [-0.033, +0.108] |
| NOTE | mrr | raw-exch-code-newest | 40 | +0.027 | [-0.006, +0.074] |
| NOTE | mrr | raw-session-code | 40 | -0.051 | [-0.132, +0.020] |
| NOTE | mrr | raw-exch-code-sum3 | 40 | +0.057 | [+0.000, +0.123] |
| NOTE | mrr | raw-exch-code-k0.9b0.4 | 40 | +0.025 | [-0.050, +0.100] |
| NOTE | mrr | raw+summary-exch-code | 40 | +0.041 | [-0.024, +0.111] |
| NOTE | mrr | hybrid-lc+raw | 40 | +0.026 | [-0.015, +0.075] |

## Abstention threshold sweep
| Method | τ | FalseHit | R@1 answered | Answered |
|---|---:|---:|---:|---:|
| lc-recall | 0.0 | 1.000 | 0.485 | 0.993 |
| lc-recall | 0.2 | 1.000 | 0.485 | 0.993 |
| lc-recall | 0.4 | 1.000 | 0.485 | 0.993 |
| lc-recall | 0.5 | 1.000 | 0.485 | 0.993 |
| lc-recall | 0.6 | 1.000 | 0.485 | 0.993 |
| lc-recall | 0.7 | 1.000 | 0.485 | 0.993 |
| lc-recall | 0.8 | 1.000 | 0.485 | 0.993 |
| lc-recall | 0.9 | 1.000 | 0.485 | 0.993 |
| lc-recall | 1.0 | 1.000 | 0.485 | 0.993 |
| summary-bm25 | 0.0 | 1.000 | 0.493 | 0.993 |
| summary-bm25 | 0.2 | 0.975 | 0.493 | 0.985 |
| summary-bm25 | 0.4 | 0.800 | 0.493 | 0.875 |
| summary-bm25 | 0.5 | 0.575 | 0.471 | 0.757 |
| summary-bm25 | 0.6 | 0.400 | 0.471 | 0.706 |
| summary-bm25 | 0.7 | 0.250 | 0.449 | 0.610 |
| summary-bm25 | 0.8 | 0.100 | 0.426 | 0.537 |
| summary-bm25 | 0.9 | 0.075 | 0.390 | 0.456 |
| summary-bm25 | 1.0 | 0.075 | 0.390 | 0.434 |
| raw-msg-lc | 0.0 | 1.000 | 0.757 | 1.000 |
| raw-msg-lc | 0.2 | 1.000 | 0.757 | 1.000 |
| raw-msg-lc | 0.4 | 0.950 | 0.757 | 1.000 |
| raw-msg-lc | 0.5 | 0.825 | 0.757 | 1.000 |
| raw-msg-lc | 0.6 | 0.675 | 0.757 | 0.993 |
| raw-msg-lc | 0.7 | 0.475 | 0.757 | 0.993 |
| raw-msg-lc | 0.8 | 0.325 | 0.757 | 0.993 |
| raw-msg-lc | 0.9 | 0.225 | 0.750 | 0.963 |
| raw-msg-lc | 1.0 | 0.200 | 0.728 | 0.941 |
| raw-msg-code | 0.0 | 1.000 | 0.794 | 1.000 |
| raw-msg-code | 0.2 | 1.000 | 0.794 | 1.000 |
| raw-msg-code | 0.4 | 0.950 | 0.794 | 0.993 |
| raw-msg-code | 0.5 | 0.800 | 0.794 | 0.993 |
| raw-msg-code | 0.6 | 0.675 | 0.794 | 0.993 |
| raw-msg-code | 0.7 | 0.425 | 0.794 | 0.993 |
| raw-msg-code | 0.8 | 0.275 | 0.794 | 0.985 |
| raw-msg-code | 0.9 | 0.225 | 0.787 | 0.963 |
| raw-msg-code | 1.0 | 0.200 | 0.765 | 0.941 |
| raw-exch-code | 0.0 | 1.000 | 0.801 | 1.000 |
| raw-exch-code | 0.2 | 1.000 | 0.801 | 1.000 |
| raw-exch-code | 0.4 | 0.875 | 0.801 | 1.000 |
| raw-exch-code | 0.5 | 0.825 | 0.801 | 1.000 |
| raw-exch-code | 0.6 | 0.750 | 0.801 | 1.000 |
| raw-exch-code | 0.7 | 0.450 | 0.801 | 0.985 |
| raw-exch-code | 0.8 | 0.375 | 0.801 | 0.971 |
| raw-exch-code | 0.9 | 0.300 | 0.794 | 0.963 |
| raw-exch-code | 1.0 | 0.250 | 0.787 | 0.956 |
| raw-exch-code-newest | 0.0 | 1.000 | 0.713 | 1.000 |
| raw-exch-code-newest | 0.2 | 1.000 | 0.713 | 1.000 |
| raw-exch-code-newest | 0.4 | 0.875 | 0.713 | 1.000 |
| raw-exch-code-newest | 0.5 | 0.825 | 0.713 | 1.000 |
| raw-exch-code-newest | 0.6 | 0.750 | 0.713 | 1.000 |
| raw-exch-code-newest | 0.7 | 0.450 | 0.713 | 0.985 |
| raw-exch-code-newest | 0.8 | 0.375 | 0.713 | 0.971 |
| raw-exch-code-newest | 0.9 | 0.300 | 0.706 | 0.963 |
| raw-exch-code-newest | 1.0 | 0.250 | 0.699 | 0.956 |
| raw-session-code | 0.0 | 1.000 | 0.699 | 1.000 |
| raw-session-code | 0.2 | 1.000 | 0.699 | 1.000 |
| raw-session-code | 0.4 | 1.000 | 0.699 | 1.000 |
| raw-session-code | 0.5 | 0.975 | 0.699 | 1.000 |
| raw-session-code | 0.6 | 0.975 | 0.699 | 1.000 |
| raw-session-code | 0.7 | 0.850 | 0.699 | 1.000 |
| raw-session-code | 0.8 | 0.725 | 0.699 | 0.993 |
| raw-session-code | 0.9 | 0.575 | 0.691 | 0.985 |
| raw-session-code | 1.0 | 0.575 | 0.691 | 0.971 |
| raw-exch-code-sum3 | 0.0 | 1.000 | 0.721 | 1.000 |
| raw-exch-code-sum3 | 0.2 | 0.975 | 0.721 | 1.000 |
| raw-exch-code-sum3 | 0.4 | 0.875 | 0.721 | 1.000 |
| raw-exch-code-sum3 | 0.5 | 0.825 | 0.721 | 1.000 |
| raw-exch-code-sum3 | 0.6 | 0.675 | 0.721 | 0.993 |
| raw-exch-code-sum3 | 0.7 | 0.475 | 0.721 | 0.956 |
| raw-exch-code-sum3 | 0.8 | 0.375 | 0.721 | 0.926 |
| raw-exch-code-sum3 | 0.9 | 0.300 | 0.713 | 0.875 |
| raw-exch-code-sum3 | 1.0 | 0.275 | 0.706 | 0.860 |
| raw-exch-code-k0.9b0.4 | 0.0 | 1.000 | 0.735 | 1.000 |
| raw-exch-code-k0.9b0.4 | 0.2 | 1.000 | 0.735 | 1.000 |
| raw-exch-code-k0.9b0.4 | 0.4 | 0.950 | 0.735 | 1.000 |
| raw-exch-code-k0.9b0.4 | 0.5 | 0.875 | 0.735 | 1.000 |
| raw-exch-code-k0.9b0.4 | 0.6 | 0.825 | 0.735 | 1.000 |
| raw-exch-code-k0.9b0.4 | 0.7 | 0.600 | 0.735 | 0.985 |
| raw-exch-code-k0.9b0.4 | 0.8 | 0.450 | 0.735 | 0.978 |
| raw-exch-code-k0.9b0.4 | 0.9 | 0.375 | 0.728 | 0.963 |
| raw-exch-code-k0.9b0.4 | 1.0 | 0.325 | 0.706 | 0.941 |
| raw+summary-exch-code | 0.0 | 1.000 | 0.794 | 1.000 |
| raw+summary-exch-code | 0.2 | 1.000 | 0.794 | 1.000 |
| raw+summary-exch-code | 0.4 | 0.875 | 0.794 | 1.000 |
| raw+summary-exch-code | 0.5 | 0.825 | 0.794 | 1.000 |
| raw+summary-exch-code | 0.6 | 0.750 | 0.794 | 1.000 |
| raw+summary-exch-code | 0.7 | 0.450 | 0.794 | 0.985 |
| raw+summary-exch-code | 0.8 | 0.375 | 0.794 | 0.971 |
| raw+summary-exch-code | 0.9 | 0.300 | 0.787 | 0.963 |
| raw+summary-exch-code | 1.0 | 0.250 | 0.779 | 0.956 |
| hybrid-lc+raw | 0.0 | 1.000 | 0.632 | 1.000 |
| hybrid-lc+raw | 0.2 | 1.000 | 0.632 | 1.000 |
| hybrid-lc+raw | 0.4 | 0.875 | 0.632 | 1.000 |
| hybrid-lc+raw | 0.5 | 0.825 | 0.632 | 1.000 |
| hybrid-lc+raw | 0.6 | 0.750 | 0.632 | 1.000 |
| hybrid-lc+raw | 0.7 | 0.450 | 0.632 | 0.985 |
| hybrid-lc+raw | 0.8 | 0.375 | 0.618 | 0.971 |
| hybrid-lc+raw | 0.9 | 0.300 | 0.610 | 0.963 |
| hybrid-lc+raw | 1.0 | 0.250 | 0.603 | 0.956 |

## Agent-driven exploration (recall then read_thread pages) vs one raw-log call
| Type | N | Found via recall+pages | Oracle calls | Oracle bytes | Exhaustive calls | Exhaustive bytes | Raw call located | Raw call bytes |
|---|---:|---:|---:|---:|---:|---:|---:|---:|
| ERR | 40 | 0.250 | 3.10 | 71203 | 6.70 | 163499 | 0.975 | 8000 |
| CMD | 40 | 0.475 | 3.00 | 66663 | 8.58 | 210603 | 0.800 | 8291 |
| NOTE | 40 | 1.000 | 2.27 | 47795 | 3.05 | 67487 | 0.975 | 7962 |
