## Corpus
- world 0: 285 sessions, 179105 messages, raw 400812481 B, summary fields 518143 B; notes 0, brief 0, final 280, resolution 0; units map[raw+summary-exch-code:114952 raw-exch-code:114667 raw-exch-code-k0.9b0.4:114667 raw-exch-code-sum3:114667 raw-msg-code:218238 raw-msg-lc:218238 raw-session-code:285 summary-bm25:285]; build ms map[raw+summary-exch-code:40359.873 raw-exch-code:28669.581 raw-exch-code-k0.9b0.4:41266.021 raw-exch-code-sum3:88207.616 raw-msg-code:32927.627 raw-msg-lc:25263.661 raw-session-code:86497.414 summary-bm25:40.045]

## Evidence atoms also present in their session's summary fields (H1)
- ERR: 292776 atoms; verbatim in summary 38 (0.000); ≥80% of tokens in summary 463 (0.002)
- CMD: 12779 atoms; verbatim in summary 1 (0.000); ≥80% of tokens in summary 84 (0.007)

## Retrieval by query type
| Type | Method | N | R@1 | R@3 | R@8 | MRR | Ev snippet | Ev located | Latest@1 | FalseHit | Bytes | µs mean | µs p95 |
|---|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| ABSTAIN | lc-recall | 40 | – | – | – | – | – | – | – | 1.000 | 4059 | 38269 | 50684 |
| ABSTAIN | summary-bm25 | 40 | – | – | – | – | – | – | – | 1.000 | 4525 | 244 | 459 |
| ABSTAIN | raw-msg-lc | 40 | – | – | – | – | – | – | – | 1.000 | 8038 | 176955 | 522930 |
| ABSTAIN | raw-msg-code | 40 | – | – | – | – | – | – | – | 1.000 | 8024 | 70153 | 136631 |
| ABSTAIN | raw-exch-code | 40 | – | – | – | – | – | – | – | 1.000 | 8168 | 62757 | 133023 |
| ABSTAIN | raw-exch-code-newest | 40 | – | – | – | – | – | – | – | 1.000 | 8137 | 51552 | 97871 |
| ABSTAIN | raw-session-code | 40 | – | – | – | – | – | – | – | 1.000 | 4669 | 123185 | 391444 |
| ABSTAIN | raw-exch-code-sum3 | 40 | – | – | – | – | – | – | – | 1.000 | 8112 | 57458 | 128892 |
| ABSTAIN | raw-exch-code-k0.9b0.4 | 40 | – | – | – | – | – | – | – | 1.000 | 8158 | 50949 | 97746 |
| ABSTAIN | raw+summary-exch-code | 40 | – | – | – | – | – | – | – | 1.000 | 8168 | 46428 | 88963 |
| ABSTAIN | hybrid-lc+raw | 40 | – | – | – | – | – | – | – | 1.000 | 6330 | 85823 | 170103 |
| CMD | lc-recall | 40 | 0.025 | 0.025 | 0.075 | 0.032 | 0.000 | 0.000 | – | – | 3945 | 61398 | 96009 |
| CMD | summary-bm25 | 40 | 0.025 | 0.025 | 0.125 | 0.043 | 0.000 | 0.000 | – | – | 4479 | 432 | 785 |
| CMD | raw-msg-lc | 40 | 0.950 | 0.975 | 1.000 | 0.967 | 0.875 | 0.875 | – | – | 7481 | 303528 | 784735 |
| CMD | raw-msg-code | 40 | 0.975 | 0.975 | 1.000 | 0.979 | 0.925 | 0.925 | – | – | 7492 | 264449 | 598774 |
| CMD | raw-exch-code | 40 | 0.900 | 0.975 | 1.000 | 0.933 | 0.725 | 0.775 | – | – | 8167 | 135445 | 334167 |
| CMD | raw-exch-code-newest | 40 | 0.825 | 0.900 | 0.950 | 0.865 | 0.700 | 0.725 | – | – | 8187 | 116796 | 180259 |
| CMD | raw-session-code | 40 | 0.825 | 0.925 | 0.950 | 0.871 | 0.075 | 0.950 | – | – | 4634 | 397481 | 904716 |
| CMD | raw-exch-code-sum3 | 40 | 0.850 | 0.925 | 1.000 | 0.898 | 0.725 | 0.775 | – | – | 8169 | 129532 | 213001 |
| CMD | raw-exch-code-k0.9b0.4 | 40 | 0.875 | 0.950 | 1.000 | 0.919 | 0.775 | 0.825 | – | – | 8205 | 128297 | 199106 |
| CMD | raw+summary-exch-code | 40 | 0.900 | 0.975 | 1.000 | 0.933 | 0.725 | 0.775 | – | – | 8167 | 126191 | 242385 |
| CMD | hybrid-lc+raw | 40 | 0.625 | 0.800 | 0.975 | 0.747 | 0.725 | 0.750 | – | – | 6163 | 140555 | 202868 |
| ERR | lc-recall | 40 | 0.000 | 0.000 | 0.025 | 0.004 | 0.000 | 0.000 | – | – | 4158 | 56628 | 107373 |
| ERR | summary-bm25 | 40 | 0.000 | 0.025 | 0.050 | 0.017 | 0.000 | 0.000 | – | – | 4584 | 276 | 553 |
| ERR | raw-msg-lc | 40 | 0.425 | 0.650 | 0.875 | 0.560 | 0.325 | 0.600 | – | – | 8105 | 81656 | 178507 |
| ERR | raw-msg-code | 40 | 0.400 | 0.575 | 0.875 | 0.537 | 0.350 | 0.575 | – | – | 8089 | 148454 | 481263 |
| ERR | raw-exch-code | 40 | 0.475 | 0.650 | 0.900 | 0.604 | 0.350 | 0.700 | – | – | 8223 | 54457 | 107102 |
| ERR | raw-exch-code-newest | 40 | 0.450 | 0.600 | 0.700 | 0.535 | 0.300 | 0.575 | – | – | 8229 | 58662 | 107242 |
| ERR | raw-session-code | 40 | 0.275 | 0.425 | 0.725 | 0.397 | 0.075 | 0.725 | – | – | 4709 | 157165 | 606761 |
| ERR | raw-exch-code-sum3 | 40 | 0.575 | 0.725 | 0.850 | 0.667 | 0.325 | 0.625 | – | – | 8179 | 88797 | 288917 |
| ERR | raw-exch-code-k0.9b0.4 | 40 | 0.525 | 0.775 | 0.875 | 0.654 | 0.425 | 0.725 | – | – | 8208 | 78726 | 175179 |
| ERR | raw+summary-exch-code | 40 | 0.475 | 0.650 | 0.900 | 0.604 | 0.350 | 0.700 | – | – | 8222 | 55641 | 170812 |
| ERR | hybrid-lc+raw | 40 | 0.125 | 0.500 | 0.750 | 0.342 | 0.325 | 0.600 | – | – | 6304 | 89955 | 145083 |
| GOAL | lc-recall | 30 | 1.000 | 1.000 | 1.000 | 1.000 | – | – | – | – | 3151 | 63416 | 123356 |
| GOAL | summary-bm25 | 30 | 0.833 | 0.900 | 0.933 | 0.865 | – | – | – | – | 4554 | 242 | 369 |
| GOAL | raw-msg-lc | 30 | 0.367 | 0.567 | 0.800 | 0.497 | – | – | – | – | 7633 | 145620 | 536241 |
| GOAL | raw-msg-code | 30 | 0.333 | 0.533 | 0.767 | 0.468 | – | – | – | – | 7648 | 64667 | 163640 |
| GOAL | raw-exch-code | 30 | 0.333 | 0.600 | 0.767 | 0.478 | – | – | – | – | 7932 | 49561 | 141633 |
| GOAL | raw-exch-code-newest | 30 | 0.200 | 0.433 | 0.567 | 0.333 | – | – | – | – | 7976 | 42913 | 116154 |
| GOAL | raw-session-code | 30 | 0.333 | 0.533 | 0.667 | 0.436 | – | – | – | – | 4589 | 204081 | 450513 |
| GOAL | raw-exch-code-sum3 | 30 | 0.367 | 0.633 | 0.867 | 0.514 | – | – | – | – | 7902 | 45182 | 96700 |
| GOAL | raw-exch-code-k0.9b0.4 | 30 | 0.300 | 0.433 | 0.700 | 0.409 | – | – | – | – | 7940 | 42567 | 89278 |
| GOAL | raw+summary-exch-code | 30 | 0.500 | 0.733 | 0.833 | 0.636 | – | – | – | – | 7896 | 39082 | 86302 |
| GOAL | hybrid-lc+raw | 30 | 0.700 | 0.967 | 1.000 | 0.823 | – | – | – | – | 6055 | 74087 | 122903 |

## Raw-evidence queries split by summary coverage
| Type | Method | N | R@1 | R@3 | R@8 | MRR | Ev snippet | Ev located | Latest@1 | FalseHit | Bytes | µs mean | µs p95 |
|---|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| CMD/covered=false | lc-recall | 40 | 0.025 | 0.025 | 0.075 | 0.032 | 0.000 | 0.000 | – | – | 3945 | 61398 | 96009 |
| CMD/covered=false | summary-bm25 | 40 | 0.025 | 0.025 | 0.125 | 0.043 | 0.000 | 0.000 | – | – | 4479 | 432 | 785 |
| CMD/covered=false | raw-msg-lc | 40 | 0.950 | 0.975 | 1.000 | 0.967 | 0.875 | 0.875 | – | – | 7481 | 303528 | 784735 |
| CMD/covered=false | raw-msg-code | 40 | 0.975 | 0.975 | 1.000 | 0.979 | 0.925 | 0.925 | – | – | 7492 | 264449 | 598774 |
| CMD/covered=false | raw-exch-code | 40 | 0.900 | 0.975 | 1.000 | 0.933 | 0.725 | 0.775 | – | – | 8167 | 135445 | 334167 |
| CMD/covered=false | raw-exch-code-newest | 40 | 0.825 | 0.900 | 0.950 | 0.865 | 0.700 | 0.725 | – | – | 8187 | 116796 | 180259 |
| CMD/covered=false | raw-session-code | 40 | 0.825 | 0.925 | 0.950 | 0.871 | 0.075 | 0.950 | – | – | 4634 | 397481 | 904716 |
| CMD/covered=false | raw-exch-code-sum3 | 40 | 0.850 | 0.925 | 1.000 | 0.898 | 0.725 | 0.775 | – | – | 8169 | 129532 | 213001 |
| CMD/covered=false | raw-exch-code-k0.9b0.4 | 40 | 0.875 | 0.950 | 1.000 | 0.919 | 0.775 | 0.825 | – | – | 8205 | 128297 | 199106 |
| CMD/covered=false | raw+summary-exch-code | 40 | 0.900 | 0.975 | 1.000 | 0.933 | 0.725 | 0.775 | – | – | 8167 | 126191 | 242385 |
| CMD/covered=false | hybrid-lc+raw | 40 | 0.625 | 0.800 | 0.975 | 0.747 | 0.725 | 0.750 | – | – | 6163 | 140555 | 202868 |
| ERR/covered=false | lc-recall | 40 | 0.000 | 0.000 | 0.025 | 0.004 | 0.000 | 0.000 | – | – | 4158 | 56628 | 107373 |
| ERR/covered=false | summary-bm25 | 40 | 0.000 | 0.025 | 0.050 | 0.017 | 0.000 | 0.000 | – | – | 4584 | 276 | 553 |
| ERR/covered=false | raw-msg-lc | 40 | 0.425 | 0.650 | 0.875 | 0.560 | 0.325 | 0.600 | – | – | 8105 | 81656 | 178507 |
| ERR/covered=false | raw-msg-code | 40 | 0.400 | 0.575 | 0.875 | 0.537 | 0.350 | 0.575 | – | – | 8089 | 148454 | 481263 |
| ERR/covered=false | raw-exch-code | 40 | 0.475 | 0.650 | 0.900 | 0.604 | 0.350 | 0.700 | – | – | 8223 | 54457 | 107102 |
| ERR/covered=false | raw-exch-code-newest | 40 | 0.450 | 0.600 | 0.700 | 0.535 | 0.300 | 0.575 | – | – | 8229 | 58662 | 107242 |
| ERR/covered=false | raw-session-code | 40 | 0.275 | 0.425 | 0.725 | 0.397 | 0.075 | 0.725 | – | – | 4709 | 157165 | 606761 |
| ERR/covered=false | raw-exch-code-sum3 | 40 | 0.575 | 0.725 | 0.850 | 0.667 | 0.325 | 0.625 | – | – | 8179 | 88797 | 288917 |
| ERR/covered=false | raw-exch-code-k0.9b0.4 | 40 | 0.525 | 0.775 | 0.875 | 0.654 | 0.425 | 0.725 | – | – | 8208 | 78726 | 175179 |
| ERR/covered=false | raw+summary-exch-code | 40 | 0.475 | 0.650 | 0.900 | 0.604 | 0.350 | 0.700 | – | – | 8222 | 55641 | 170812 |
| ERR/covered=false | hybrid-lc+raw | 40 | 0.125 | 0.500 | 0.750 | 0.342 | 0.325 | 0.600 | – | – | 6304 | 89955 | 145083 |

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
| CMD | hit@8 | summary-bm25 | 40 | +0.050 | [-0.050, +0.150] |
| CMD | hit@8 | raw-msg-lc | 40 | +0.925 | [+0.825, +1.000] |
| CMD | hit@8 | raw-msg-code | 40 | +0.925 | [+0.825, +1.000] |
| CMD | hit@8 | raw-exch-code | 40 | +0.925 | [+0.825, +1.000] |
| CMD | hit@8 | raw-exch-code-newest | 40 | +0.875 | [+0.775, +0.975] |
| CMD | hit@8 | raw-session-code | 40 | +0.875 | [+0.775, +0.975] |
| CMD | hit@8 | raw-exch-code-sum3 | 40 | +0.925 | [+0.825, +1.000] |
| CMD | hit@8 | raw-exch-code-k0.9b0.4 | 40 | +0.925 | [+0.825, +1.000] |
| CMD | hit@8 | raw+summary-exch-code | 40 | +0.925 | [+0.825, +1.000] |
| CMD | hit@8 | hybrid-lc+raw | 40 | +0.900 | [+0.800, +0.975] |
| CMD | mrr | summary-bm25 | 40 | +0.012 | [-0.004, +0.029] |
| CMD | mrr | raw-msg-lc | 40 | +0.935 | [+0.861, +0.993] |
| CMD | mrr | raw-msg-code | 40 | +0.947 | [+0.877, +0.997] |
| CMD | mrr | raw-exch-code | 40 | +0.902 | [+0.817, +0.976] |
| CMD | mrr | raw-exch-code-newest | 40 | +0.833 | [+0.721, +0.924] |
| CMD | mrr | raw-session-code | 40 | +0.839 | [+0.734, +0.934] |
| CMD | mrr | raw-exch-code-sum3 | 40 | +0.866 | [+0.769, +0.946] |
| CMD | mrr | raw-exch-code-k0.9b0.4 | 40 | +0.887 | [+0.802, +0.963] |
| CMD | mrr | raw+summary-exch-code | 40 | +0.902 | [+0.817, +0.976] |
| CMD | mrr | hybrid-lc+raw | 40 | +0.716 | [+0.603, +0.826] |
| ERR | hit@8 | summary-bm25 | 40 | +0.025 | [+0.000, +0.075] |
| ERR | hit@8 | raw-msg-lc | 40 | +0.850 | [+0.725, +0.950] |
| ERR | hit@8 | raw-msg-code | 40 | +0.850 | [+0.725, +0.950] |
| ERR | hit@8 | raw-exch-code | 40 | +0.875 | [+0.775, +0.975] |
| ERR | hit@8 | raw-exch-code-newest | 40 | +0.675 | [+0.525, +0.800] |
| ERR | hit@8 | raw-session-code | 40 | +0.700 | [+0.550, +0.850] |
| ERR | hit@8 | raw-exch-code-sum3 | 40 | +0.825 | [+0.700, +0.925] |
| ERR | hit@8 | raw-exch-code-k0.9b0.4 | 40 | +0.850 | [+0.725, +0.950] |
| ERR | hit@8 | raw+summary-exch-code | 40 | +0.875 | [+0.775, +0.975] |
| ERR | hit@8 | hybrid-lc+raw | 40 | +0.725 | [+0.575, +0.850] |
| ERR | mrr | summary-bm25 | 40 | +0.013 | [+0.000, +0.035] |
| ERR | mrr | raw-msg-lc | 40 | +0.557 | [+0.427, +0.680] |
| ERR | mrr | raw-msg-code | 40 | +0.534 | [+0.407, +0.667] |
| ERR | mrr | raw-exch-code | 40 | +0.600 | [+0.476, +0.729] |
| ERR | mrr | raw-exch-code-newest | 40 | +0.532 | [+0.397, +0.670] |
| ERR | mrr | raw-session-code | 40 | +0.393 | [+0.271, +0.521] |
| ERR | mrr | raw-exch-code-sum3 | 40 | +0.663 | [+0.533, +0.786] |
| ERR | mrr | raw-exch-code-k0.9b0.4 | 40 | +0.650 | [+0.525, +0.769] |
| ERR | mrr | raw+summary-exch-code | 40 | +0.600 | [+0.476, +0.729] |
| ERR | mrr | hybrid-lc+raw | 40 | +0.339 | [+0.245, +0.439] |
| GOAL | hit@8 | summary-bm25 | 30 | -0.067 | [-0.167, +0.000] |
| GOAL | hit@8 | raw-msg-lc | 30 | -0.200 | [-0.333, -0.067] |
| GOAL | hit@8 | raw-msg-code | 30 | -0.233 | [-0.400, -0.100] |
| GOAL | hit@8 | raw-exch-code | 30 | -0.233 | [-0.400, -0.100] |
| GOAL | hit@8 | raw-exch-code-newest | 30 | -0.433 | [-0.600, -0.267] |
| GOAL | hit@8 | raw-session-code | 30 | -0.333 | [-0.500, -0.167] |
| GOAL | hit@8 | raw-exch-code-sum3 | 30 | -0.133 | [-0.267, -0.033] |
| GOAL | hit@8 | raw-exch-code-k0.9b0.4 | 30 | -0.300 | [-0.467, -0.133] |
| GOAL | hit@8 | raw+summary-exch-code | 30 | -0.167 | [-0.300, -0.033] |
| GOAL | hit@8 | hybrid-lc+raw | 30 | +0.000 | [+0.000, +0.000] |
| GOAL | mrr | summary-bm25 | 30 | -0.135 | [-0.253, -0.033] |
| GOAL | mrr | raw-msg-lc | 30 | -0.503 | [-0.652, -0.354] |
| GOAL | mrr | raw-msg-code | 30 | -0.532 | [-0.680, -0.384] |
| GOAL | mrr | raw-exch-code | 30 | -0.522 | [-0.671, -0.379] |
| GOAL | mrr | raw-exch-code-newest | 30 | -0.667 | [-0.801, -0.523] |
| GOAL | mrr | raw-session-code | 30 | -0.564 | [-0.710, -0.418] |
| GOAL | mrr | raw-exch-code-sum3 | 30 | -0.486 | [-0.629, -0.347] |
| GOAL | mrr | raw-exch-code-k0.9b0.4 | 30 | -0.591 | [-0.739, -0.440] |
| GOAL | mrr | raw+summary-exch-code | 30 | -0.364 | [-0.508, -0.222] |
| GOAL | mrr | hybrid-lc+raw | 30 | -0.177 | [-0.281, -0.083] |

## Abstention threshold sweep
| Method | τ | FalseHit | R@1 answered | Answered |
|---|---:|---:|---:|---:|
| lc-recall | 0.0 | 1.000 | 0.282 | 1.000 |
| lc-recall | 0.2 | 1.000 | 0.282 | 1.000 |
| lc-recall | 0.4 | 1.000 | 0.282 | 1.000 |
| lc-recall | 0.5 | 1.000 | 0.282 | 1.000 |
| lc-recall | 0.6 | 1.000 | 0.282 | 1.000 |
| lc-recall | 0.7 | 1.000 | 0.282 | 1.000 |
| lc-recall | 0.8 | 1.000 | 0.282 | 1.000 |
| lc-recall | 0.9 | 1.000 | 0.282 | 1.000 |
| lc-recall | 1.0 | 1.000 | 0.282 | 1.000 |
| summary-bm25 | 0.0 | 1.000 | 0.236 | 1.000 |
| summary-bm25 | 0.2 | 1.000 | 0.236 | 1.000 |
| summary-bm25 | 0.4 | 0.800 | 0.236 | 0.936 |
| summary-bm25 | 0.5 | 0.550 | 0.236 | 0.800 |
| summary-bm25 | 0.6 | 0.350 | 0.227 | 0.636 |
| summary-bm25 | 0.7 | 0.175 | 0.227 | 0.464 |
| summary-bm25 | 0.8 | 0.075 | 0.227 | 0.373 |
| summary-bm25 | 0.9 | 0.025 | 0.227 | 0.327 |
| summary-bm25 | 1.0 | 0.025 | 0.227 | 0.282 |
| raw-msg-lc | 0.0 | 1.000 | 0.600 | 1.000 |
| raw-msg-lc | 0.2 | 1.000 | 0.600 | 1.000 |
| raw-msg-lc | 0.4 | 1.000 | 0.600 | 1.000 |
| raw-msg-lc | 0.5 | 0.975 | 0.600 | 0.982 |
| raw-msg-lc | 0.6 | 0.950 | 0.591 | 0.973 |
| raw-msg-lc | 0.7 | 0.825 | 0.582 | 0.945 |
| raw-msg-lc | 0.8 | 0.625 | 0.582 | 0.873 |
| raw-msg-lc | 0.9 | 0.475 | 0.545 | 0.800 |
| raw-msg-lc | 1.0 | 0.400 | 0.518 | 0.773 |
| raw-msg-code | 0.0 | 1.000 | 0.591 | 1.000 |
| raw-msg-code | 0.2 | 1.000 | 0.591 | 1.000 |
| raw-msg-code | 0.4 | 0.975 | 0.591 | 1.000 |
| raw-msg-code | 0.5 | 0.950 | 0.591 | 0.982 |
| raw-msg-code | 0.6 | 0.950 | 0.582 | 0.955 |
| raw-msg-code | 0.7 | 0.800 | 0.573 | 0.918 |
| raw-msg-code | 0.8 | 0.650 | 0.573 | 0.864 |
| raw-msg-code | 0.9 | 0.425 | 0.555 | 0.800 |
| raw-msg-code | 1.0 | 0.350 | 0.518 | 0.764 |
| raw-exch-code | 0.0 | 1.000 | 0.591 | 1.000 |
| raw-exch-code | 0.2 | 1.000 | 0.591 | 1.000 |
| raw-exch-code | 0.4 | 0.975 | 0.591 | 1.000 |
| raw-exch-code | 0.5 | 0.950 | 0.591 | 0.991 |
| raw-exch-code | 0.6 | 0.950 | 0.582 | 0.964 |
| raw-exch-code | 0.7 | 0.800 | 0.564 | 0.945 |
| raw-exch-code | 0.8 | 0.650 | 0.545 | 0.873 |
| raw-exch-code | 0.9 | 0.425 | 0.536 | 0.809 |
| raw-exch-code | 1.0 | 0.350 | 0.473 | 0.736 |
| raw-exch-code-newest | 0.0 | 1.000 | 0.518 | 1.000 |
| raw-exch-code-newest | 0.2 | 1.000 | 0.518 | 1.000 |
| raw-exch-code-newest | 0.4 | 0.975 | 0.518 | 1.000 |
| raw-exch-code-newest | 0.5 | 0.950 | 0.518 | 0.991 |
| raw-exch-code-newest | 0.6 | 0.950 | 0.509 | 0.964 |
| raw-exch-code-newest | 0.7 | 0.800 | 0.500 | 0.945 |
| raw-exch-code-newest | 0.8 | 0.650 | 0.482 | 0.873 |
| raw-exch-code-newest | 0.9 | 0.425 | 0.473 | 0.809 |
| raw-exch-code-newest | 1.0 | 0.350 | 0.418 | 0.736 |
| raw-session-code | 0.0 | 1.000 | 0.491 | 1.000 |
| raw-session-code | 0.2 | 1.000 | 0.491 | 1.000 |
| raw-session-code | 0.4 | 1.000 | 0.491 | 0.991 |
| raw-session-code | 0.5 | 1.000 | 0.491 | 0.991 |
| raw-session-code | 0.6 | 0.950 | 0.491 | 0.991 |
| raw-session-code | 0.7 | 0.950 | 0.491 | 0.973 |
| raw-session-code | 0.8 | 0.925 | 0.491 | 0.973 |
| raw-session-code | 0.9 | 0.900 | 0.491 | 0.955 |
| raw-session-code | 1.0 | 0.825 | 0.491 | 0.945 |
| raw-exch-code-sum3 | 0.0 | 1.000 | 0.618 | 1.000 |
| raw-exch-code-sum3 | 0.2 | 1.000 | 0.618 | 1.000 |
| raw-exch-code-sum3 | 0.4 | 0.975 | 0.618 | 1.000 |
| raw-exch-code-sum3 | 0.5 | 0.950 | 0.618 | 0.982 |
| raw-exch-code-sum3 | 0.6 | 0.925 | 0.618 | 0.955 |
| raw-exch-code-sum3 | 0.7 | 0.750 | 0.600 | 0.936 |
| raw-exch-code-sum3 | 0.8 | 0.600 | 0.573 | 0.855 |
| raw-exch-code-sum3 | 0.9 | 0.450 | 0.564 | 0.782 |
| raw-exch-code-sum3 | 1.0 | 0.400 | 0.500 | 0.718 |
| raw-exch-code-k0.9b0.4 | 0.0 | 1.000 | 0.591 | 1.000 |
| raw-exch-code-k0.9b0.4 | 0.2 | 1.000 | 0.591 | 1.000 |
| raw-exch-code-k0.9b0.4 | 0.4 | 1.000 | 0.591 | 1.000 |
| raw-exch-code-k0.9b0.4 | 0.5 | 1.000 | 0.591 | 0.991 |
| raw-exch-code-k0.9b0.4 | 0.6 | 1.000 | 0.582 | 0.973 |
| raw-exch-code-k0.9b0.4 | 0.7 | 0.875 | 0.573 | 0.964 |
| raw-exch-code-k0.9b0.4 | 0.8 | 0.775 | 0.564 | 0.945 |
| raw-exch-code-k0.9b0.4 | 0.9 | 0.600 | 0.564 | 0.900 |
| raw-exch-code-k0.9b0.4 | 1.0 | 0.525 | 0.491 | 0.809 |
| raw+summary-exch-code | 0.0 | 1.000 | 0.636 | 1.000 |
| raw+summary-exch-code | 0.2 | 1.000 | 0.636 | 1.000 |
| raw+summary-exch-code | 0.4 | 0.975 | 0.636 | 1.000 |
| raw+summary-exch-code | 0.5 | 0.950 | 0.636 | 1.000 |
| raw+summary-exch-code | 0.6 | 0.950 | 0.636 | 0.991 |
| raw+summary-exch-code | 0.7 | 0.800 | 0.627 | 0.982 |
| raw+summary-exch-code | 0.8 | 0.650 | 0.609 | 0.909 |
| raw+summary-exch-code | 0.9 | 0.425 | 0.600 | 0.864 |
| raw+summary-exch-code | 1.0 | 0.350 | 0.545 | 0.800 |
| hybrid-lc+raw | 0.0 | 1.000 | 0.464 | 1.000 |
| hybrid-lc+raw | 0.2 | 1.000 | 0.464 | 1.000 |
| hybrid-lc+raw | 0.4 | 0.975 | 0.464 | 1.000 |
| hybrid-lc+raw | 0.5 | 0.950 | 0.455 | 0.991 |
| hybrid-lc+raw | 0.6 | 0.950 | 0.436 | 0.964 |
| hybrid-lc+raw | 0.7 | 0.800 | 0.418 | 0.945 |
| hybrid-lc+raw | 0.8 | 0.650 | 0.400 | 0.873 |
| hybrid-lc+raw | 0.9 | 0.425 | 0.382 | 0.809 |
| hybrid-lc+raw | 1.0 | 0.350 | 0.327 | 0.736 |

## Agent-driven exploration (recall then read_thread pages) vs one raw-log call
| Type | N | Found via recall+pages | Oracle calls | Oracle bytes | Exhaustive calls | Exhaustive bytes | Raw call located | Raw call bytes |
|---|---:|---:|---:|---:|---:|---:|---:|---:|
| ERR | 40 | 0.025 | 5.00 | 129684 | 64.00 | 1890546 | 0.700 | 8223 |
| CMD | 40 | 0.075 | 41.00 | 1253928 | 199.67 | 6134044 | 0.775 | 8167 |
