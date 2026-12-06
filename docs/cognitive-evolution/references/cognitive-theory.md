# Cognitive theory reference for LC Cognitive Evolution

Status: research input for the chief architect, not a design decision. Author: `CognitiveTheoryResearch` subagent, 2026-12-01.
Scope: classical cognitive-science and AI theories that LC's Cognitive Core names or implicitly borrows (working memory, memory systems, consolidation, ACT-R, Soar, global workspace, executive control, metacognition, belief revision, continual learning, CoALA), each mapped skeptically onto a frozen-weight LLM coding agent.

Conventions:
- `[INFERENCE]` = my reasoning, not a claim found in a source.
- `[UNVERIFIED]` = I could not confirm it from a primary source in this session.
- `[META-ONLY]` = bibliographic metadata verified (Crossref/PubMed/publisher), but the full text was not opened; the content summary comes from the abstract (if marked "abs") or from standard secondary knowledge, and must be re-checked before quoting.
- LC code references are to `LumenCortex-Core` at commit `d0e631d` (read-only).
- Working files (downloaded PDFs, extracted text) are under `/tmp/lc-cogevo-research/CognitiveTheoryResearch/`. No model/API calls were made; nothing was run against models.

---

## 1. Scope and sources

Verification levels: **PDF** = full text downloaded and the cited passages read; **ABS** = abstract read from PubMed/arXiv/publisher; **META** = Crossref/PubMed metadata only; **BIB** = book, bibliographic record checked via publisher/catalog only.

### 1.1 Primary theory sources

| # | Citation | DOI / ID | Access / license | Verified |
|---|---|---|---|---|
| S1 | Baddeley, A. D., & Hitch, G. (1974). Working memory. *Psychology of Learning and Motivation*, 8, 47–89. Academic Press. | 10.1016/S0079-7421(08)60452-1 | publisher copyright | META |
| S2 | Baddeley, A. (2000). The episodic buffer: a new component of working memory? *Trends in Cognitive Sciences*, 4(11), 417–423. | 10.1016/S1364-6613(00)01538-2 | publisher copyright | ABS (PubMed 11058819) |
| S3 | Cowan, N. (2001). The magical number 4 in short-term memory: A reconsideration of mental storage capacity. *Behavioral and Brain Sciences*, 24(1), 87–114. | 10.1017/S0140525X01003922 | publisher copyright | ABS (PubMed 11515286) |
| S4 | Miller, G. A. (1956). The magical number seven, plus or minus two. *Psychological Review*, 63(2), 81–97. | 10.1037/h0043158 | publisher copyright | META |
| S5 | Tulving, E. (1972). Episodic and semantic memory. In E. Tulving & W. Donaldson (Eds.), *Organization of Memory* (pp. 381–403). Academic Press. | none | book chapter | BIB (catalog + secondary sources) |
| S6 | Tulving, E. (1983). *Elements of Episodic Memory*. Oxford: Clarendon Press. | none | book | BIB (cited in S27 reference list) |
| S7 | Cohen, N. J., & Squire, L. R. (1980). Preserved learning and retention of pattern-analyzing skill in amnesia: dissociation of knowing how and knowing that. *Science*, 210(4466), 207–210. | 10.1126/science.7414331 | publisher copyright | ABS (PubMed) |
| S8 | Squire, L. R. (2004). Memory systems of the brain: A brief history and current perspective. *Neurobiology of Learning and Memory*, 82(3), 171–177. | 10.1016/j.nlm.2004.06.005 | publisher copyright | META |
| S9 | McClelland, J. L., McNaughton, B. L., & O'Reilly, R. C. (1995). Why there are complementary learning systems in the hippocampus and neocortex. *Psychological Review*, 102(3), 419–457. | 10.1037/0033-295X.102.3.419 | publisher copyright | ABS (PubMed 7624455) |
| S10 | Kumaran, D., Hassabis, D., & McClelland, J. L. (2016). What learning systems do intelligent agents need? Complementary learning systems theory updated. *Trends in Cognitive Sciences*, 20(7), 512–534. | 10.1016/j.tics.2016.05.004 | publisher copyright | ABS (PubMed 27315762) |
| S11 | Nader, K., Schafe, G. E., & LeDoux, J. E. (2000). Fear memories require protein synthesis in the amygdala for reconsolidation after retrieval. *Nature*, 406, 722–726. | 10.1038/35021052 | publisher copyright | ABS (PubMed 10963596) |
| S12 | Anderson, J. R., & Schooler, L. J. (1991). Reflections of the environment in memory. *Psychological Science*, 2(6), 396–408. | 10.1111/j.1467-9280.1991.tb00174.x | author PDF on act-r.psy.cmu.edu | PDF |
| S13 | Anderson, J. R., Bothell, D., Byrne, M. D., Douglass, S., Lebiere, C., & Qin, Y. (2004). An integrated theory of the mind. *Psychological Review*, 111(4), 1036–1060. | 10.1037/0033-295X.111.4.1036 | author PDF on act-r.psy.cmu.edu | PDF (pp. 1041–1043 read) |
| S14 | Bothell, D. *ACT-R 7.30+ Reference Manual*. Carnegie Mellon University. http://act-r.psy.cmu.edu/actr7.x/reference-manual.pdf (fetched 2026-12-01) | none | official docs | PDF (declarative + utility module sections) |
| S15 | Fu, W.-T., & Anderson, J. R. (2006). From recurrent choice to skill learning: A reinforcement-learning model. *J. Exp. Psych.: General*, 135(2), 184–206. | 10.1037/0096-3445.135.2.184 | publisher copyright | META |
| S16 | Pavlik, P. I., & Anderson, J. R. (2005). Practice and forgetting effects on vocabulary memory: An activation-based model of the spacing effect. *Cognitive Science*, 29(4), 559–586. | 10.1207/s15516709cog0000_14 | publisher copyright | META |
| S17 | Rubin, D. C., & Wenzel, A. E. (1996). One hundred years of forgetting: A quantitative description of retention. *Psychological Review*, 103(4), 734–760. | 10.1037/0033-295X.103.4.734 | publisher copyright | META |
| S18 | Laird, J. E., Newell, A., & Rosenbloom, P. S. (1987). SOAR: An architecture for general intelligence. *Artificial Intelligence*, 33(1), 1–64. | 10.1016/0004-3702(87)90050-6 | publisher copyright | META |
| S19 | Laird, J. E., Rosenbloom, P. S., & Newell, A. (1986). Chunking in Soar: The anatomy of a general learning mechanism. *Machine Learning*, 1(1), 11–46. | 10.1007/BF00116249 | publisher copyright | META |
| S20 | Laird, J. E. (2012). *The Soar Cognitive Architecture*. MIT Press. | ISBN 978-0-262-12296-2 [ISBN UNVERIFIED] | book | BIB (cited in S27) |
| S21 | Tambe, M., Newell, A., & Rosenbloom, P. S. (1990). The problem of expensive chunks and its solution by restricting expressiveness. *Machine Learning*, 5(3), 299–348. | 10.1007/BF00117107 | publisher copyright | META |
| S22 | Minton, S. (1990). Quantitative results concerning the utility of explanation-based learning. *Artificial Intelligence*, 42(2–3), 363–391. | 10.1016/0004-3702(90)90059-9 | publisher copyright | META |
| S23 | Derbinsky, N., & Laird, J. E. (2013). Effective and efficient forgetting of learned knowledge in Soar's working and procedural memories. *Cognitive Systems Research*, 24, 104–113. | 10.1016/j.cogsys.2012.12.003 | publisher copyright | META |
| S24 | Baars, B. J. (1988). *A Cognitive Theory of Consciousness*. Cambridge University Press. | ISBN 978-0-521-42743-2 (CUP page, paperback) | book | BIB |
| S25 | Dehaene, S., Kerszberg, M., & Changeux, J.-P. (1998). A neuronal model of a global workspace in effortful cognitive tasks. *PNAS*, 95(24), 14529–14534. | 10.1073/pnas.95.24.14529 | open (PMC24407) | ABS (PubMed 9826734) |
| S26 | Dehaene, S., & Naccache, L. (2001). Towards a cognitive neuroscience of consciousness: basic evidence and a workspace framework. *Cognition*, 79(1–2), 1–37. | 10.1016/S0010-0277(00)00123-2 | publisher copyright | ABS (PubMed 11164022) |
| S27 | Laird, J. E. (2022). Introduction to the Soar Cognitive Architecture (Soar 9.6). arXiv:2205.03854. | arXiv:2205.03854 | arXiv | PDF (§§3–6 read) |
| S28 | Miyake, A., Friedman, N. P., Emerson, M. J., Witzki, A. H., Howerter, A., & Wager, T. D. (2000). The unity and diversity of executive functions and their contributions to complex "frontal lobe" tasks: A latent variable analysis. *Cognitive Psychology*, 41(1), 49–100. | 10.1006/cogp.1999.0734 | author-hosted PDF (columbia.edu) | PDF (abstract, method, CFA results) |
| S29 | Friedman, N. P., & Miyake, A. (2017). Unity and diversity of executive functions: Individual differences as a window on cognitive structure. *Cortex*, 86, 186–204. | 10.1016/j.cortex.2016.04.023 | open (PMC5104682) | ABS + PMC full-text grep |
| S30 | Norman, D. A., & Shallice, T. (1986). Attention to action: Willed and automatic control of behavior. In R. J. Davidson, G. E. Schwartz, & D. Shapiro (Eds.), *Consciousness and Self-Regulation*, Vol. 4 (pp. 1–18). Plenum. | 10.1007/978-1-4757-0629-1_1 | publisher copyright | META |
| S31 | Flavell, J. H. (1979). Metacognition and cognitive monitoring: A new area of cognitive–developmental inquiry. *American Psychologist*, 34(10), 906–911. | 10.1037/0003-066X.34.10.906 | publisher copyright | META |
| S32 | Nelson, T. O., & Narens, L. (1990). Metamemory: A theoretical framework and new findings. *Psychology of Learning and Motivation*, 26, 125–173. | 10.1016/S0079-7421(08)60053-5 | publisher copyright | META |
| S33 | Alchourrón, C. E., Gärdenfors, P., & Makinson, D. (1985). On the logic of theory change: Partial meet contraction and revision functions. *Journal of Symbolic Logic*, 50(2), 510–530. | 10.2307/2274239 | publisher copyright | META |
| S34 | Doyle, J. (1979). A truth maintenance system. *Artificial Intelligence*, 12(3), 231–272. | 10.1016/0004-3702(79)90008-0 | publisher copyright | META |
| S35 | de Kleer, J. (1986). An assumption-based TMS. *Artificial Intelligence*, 28(2), 127–162. | 10.1016/0004-3702(86)90080-9 | publisher copyright | META |
| S36 | Eiter, T., & Gottlob, G. (1992). On the complexity of propositional knowledge base revision, updates, and counterfactuals. *Artificial Intelligence*, 57(2–3), 227–270. | 10.1016/0004-3702(92)90018-S | publisher copyright | META |
| S37 | McCloskey, M., & Cohen, N. J. (1989). Catastrophic interference in connectionist networks: The sequential learning problem. *Psychology of Learning and Motivation*, 24, 109–165. | 10.1016/S0079-7421(08)60536-8 | publisher copyright | META |
| S38 | Kirkpatrick, J., Pascanu, R., Rabinowitz, N., Veness, J., Desjardins, G., Rusu, A. A., … Hadsell, R. (2017). Overcoming catastrophic forgetting in neural networks. *PNAS*, 114(13), 3521–3526. | 10.1073/pnas.1611835114 | open (PMC5380101) | ABS (PubMed 28292907) |
| S39 | Sumers, T. R., Yao, S., Narasimhan, K., & Griffiths, T. L. (2024). Cognitive Architectures for Language Agents. *Transactions on Machine Learning Research* (02/2024). arXiv:2309.02427v3. | arXiv:2309.02427 | CC BY 4.0 | PDF (§4 read) |
| S40 | McDaniel, M. A., & Einstein, G. O. (2000). Strategic and automatic processes in prospective memory retrieval: a multiprocess framework. *Applied Cognitive Psychology*, 14(7), S127–S144. | 10.1002/acp.775 | publisher copyright | META (added 2026-12-02 by the main agent for 06; Wiley and APA PsycNet records; content per the title and standard secondary knowledge: retrieval of an intention is either strategic monitoring or spontaneous cue-driven retrieval) |
| S41 | Cvach, M. (2012). Monitor alarm fatigue: an integrative review. *Biomedical Instrumentation & Technology*, 46(4), 268–277. | 10.2345/0899-8205-46.4.268 | free access | ABS (PubMed 22839984; added 2026-12-02 for 06: alarm desensitization is related to a high false-alarm rate and poor positive predictive value) |

### 1.2 LLM evidence sources

| # | Citation | ID | Access / license | Verified |
|---|---|---|---|---|
| L1 | Liu, N. F., Lin, K., Hewitt, J., Paranjape, A., Bevilacqua, M., Petroni, F., & Liang, P. (2024). Lost in the Middle: How Language Models Use Long Contexts. *TACL*, 12, 157–173. | 10.1162/tacl_a_00638; arXiv:2307.03172 | open access (TACL, CC BY 4.0) | PDF |
| L2 | Levy, M., Jacoby, A., & Goldberg, Y. (2024). Same Task, More Tokens: the Impact of Input Length on the Reasoning Performance of LLMs. ACL 2024. | arXiv:2402.14848 | arXiv | ABS |
| L3 | Hsieh, C.-P., Sun, S., Kriman, S., Acharya, S., Rekesh, D., et al. (2024). RULER: What's the Real Context Size of Your Long-Context Language Models? COLM 2024. | arXiv:2404.06654 | arXiv; code Apache-2.0 [license UNVERIFIED] | ABS |
| L4 | Shi, F., Chen, X., Misra, K., Scales, N., Dohan, D., et al. (2023). Large Language Models Can Be Easily Distracted by Irrelevant Context. ICML 2023. | arXiv:2302.00093 | arXiv | ABS |
| L5 | Kadavath, S., Conerly, T., Askell, A., … Kaplan, J. (2022). Language Models (Mostly) Know What They Know. arXiv preprint (not peer-reviewed). | arXiv:2207.05221 | CC BY 4.0 | PDF (summary of findings, §3.3) |
| L6 | Xiong, M., Hu, Z., Lu, X., Li, Y., Fu, J., et al. (2024). Can LLMs Express Their Uncertainty? An Empirical Evaluation of Confidence Elicitation in LLMs. ICLR 2024. | arXiv:2306.13063 | arXiv | ABS |
| L7 | Huang, J., Chen, X., Mishra, S., Zheng, H. S., Yu, A. W., et al. (2024). Large Language Models Cannot Self-Correct Reasoning Yet. ICLR 2024. | arXiv:2310.01798 | arXiv | PDF (Tables 2–3) |
| L8 | Kamoi, R., Zhang, Y., Zhang, N., Han, J., & Zhang, R. (2024). When Can LLMs Actually Correct Their Own Mistakes? A Critical Survey of Self-Correction of LLMs. *TACL*, 12, 1417–1440. | arXiv:2406.01297 | open access | ABS |
| L9 | Xie, J., Zhang, K., Chen, J., Lou, R., & Su, Y. (2024). Adaptive Chameleon or Stubborn Sloth: Revealing the Behavior of LLMs in Knowledge Conflicts. ICLR 2024 (Spotlight). | arXiv:2305.13300 | arXiv | ABS |
| L10 | Park, J. S., O'Brien, J. C., Cai, C. J., Morris, M. R., Liang, P., & Bernstein, M. S. (2023). Generative Agents: Interactive Simulacra of Human Behavior. UIST 2023. | arXiv:2304.03442 | arXiv | PDF (§4.1 retrieval, §6 ablation) |
| L11 | Shinn, N., Cassano, F., Berman, E., Gopinath, A., Narasimhan, K., & Yao, S. (2023). Reflexion: Language Agents with Verbal Reinforcement Learning. NeurIPS 2023. | arXiv:2303.11366 | arXiv | ABS |
| L12 | Wang, G., Xie, Y., Jiang, Y., Mandlekar, A., Xiao, C., et al. (2023). Voyager: An Open-Ended Embodied Agent with Large Language Models. | arXiv:2305.16291 | arXiv | ABS |
| L13 | Zhao, A., Huang, D., Xu, Q., Lin, M., Liu, Y.-J., & Huang, G. (2024). ExpeL: LLM Agents Are Experiential Learners. AAAI 2024. | arXiv:2308.10144 | arXiv | ABS |
| L14 | Wang, Z. Z., Mao, J., Fried, D., & Neubig, G. (2024). Agent Workflow Memory. | arXiv:2409.07429 | arXiv | ABS |
| L15 | Goyal, A., Didolkar, A., Lamb, A., Badola, K., Ke, N. R., et al. (2022). Coordination Among Neural Modules Through a Shared Global Workspace. ICLR 2022. | arXiv:2103.01197 | arXiv | ABS |
| L16 | Butlin, P., Long, R., Elmoznino, E., Bengio, Y., Birch, J., et al. (2023). Consciousness in Artificial Intelligence: Insights from the Science of Consciousness. | arXiv:2308.08708 | arXiv | ABS |
| L17 | Kersten, M., & Murphy, G. C. (2006). Using task context to improve programmer productivity. FSE-14, 1–11. | 10.1145/1181775.1181777 | author PDF (eclipse.dev/mylyn) | PDF (abstract, DOI algorithm) |

Co-author lists truncated with "et al." in L3/L4/L6/L7/L12/L15/L16 are from the arXiv API's first five names; full lists not re-checked.

### 1.3 LC artifacts read (read-only)

| Artifact | What it established |
|---|---|
| `docs/adr/0010-thread-notes-and-recall.md` | notes (≤512 B, ≤32/thread, cites pinned to git blob), `recall`/`read_thread`, freshness = stale flag, "no summary replaces transcript rows", B3 result (arm 2 10/12 vs arm 1 0/12). |
| `internal/threadctx/threadctx.go:128-257` | recall = per-field weighted lexical match × IDF `log(1+N/df)`; field weights user note 4.0 > goal/brief 3.0 > agent note 2.0 > resolution 1.5 > final 1.0; recency multiplier `1 + 0.5·2^(−age_days/30)` on `UpdatedAt`; `done` ×1.15; no access history, no threshold beyond score > 0. |
| `docs/adr/0023-unified-cognitive-lifecycle.md` | invariants: no model self-verification; rank/frequency/importance/confidence never replace evidence; conflicts stay conflicts; low-frequency safety/counterexample knowledge protected; no LRU/TTL deletion. |
| `docs/cognitive-core/EXPERIENCE_LEARNING_DESIGN.md` | Experience = "Verified Procedural Macro": exact tool/argument-digest sequence, conditions as exact assertions bound to host checks, independent outcome check, append-only feedback. |
| `internal/knowledge/lifecycle.go:9-70`, `graph.go:26-46` | `Node.MemoryClass()` maps task→working, experience→procedural, evidence/negative→episodic, else semantic; `NodeRef{ID,Version}` pins dependencies; `ProtectedMemory()`; epistemic classes `fact/inference/hypothesis/decision/unknown/experience`. |
| `internal/session/cognitive_lifecycle.go:15-61` | `checkCognitiveDependencies`: recursively (path bound 32, cycle refusal) requires each pinned dependency to be the same version (or a uses-only Experience revision), `active`, time-valid, visible, scope-containing, and with unchanged sources. |

---

## 2. Theories

Each subsection: (a) core claim, (b) empirical support, (c) mechanistic mapping to an LLM agent, (d) where the mapping fails, (e) LC design implications that can be tested.

### 2.1 Working memory: Baddeley & Hitch, episodic buffer, Cowan's limits — and LLM context

**(a) Core claim.**
- Baddeley & Hitch (S1): short-term retention is a multi-component *working memory*: an attention-limited central executive plus domain-specific slave stores (phonological loop, visuospatial sketchpad). [META-ONLY: component list from standard secondary knowledge; S2's abstract confirms the "three-component model" of 1974.]
- Baddeley (S2, abs): phenomena not captured by the three components motivate a fourth, the *episodic buffer*. [META-ONLY for detail: the buffer is usually described as a limited-capacity store that binds information from the subsystems and long-term memory into integrated episodes.]
- Cowan (S3, abs): Miller's "seven" (S4) "was meant more as a rough estimate and a rhetorical device than as a real capacity limit"; the real limit is about 3–5 chunks, and it can be observed only under boundary conditions, for example when overload limits chunking or rehearsal is prevented.

**(b) Empirical support.** The multi-component model is the dominant descriptive framework. S2's abstract says it accounts for data from normal adults and from neuropsychological, developmental and neuroimaging studies. The episodic buffer was added to cover gaps and is less constrained by data [INFERENCE from S2 being framed as a question]. Cowan's ~4-chunk limit is supported by a broad review, but only under strict boundary conditions (S3 abs). It is contested in commentaries [UNVERIFIED: commentary content not read].

**(c) Mapping to an LLM agent.**
| Human construct | Closest agent mechanism | Strength of mapping |
|---|---|---|
| Limited-capacity active store | Context window (prompt tokens of one model call) | Weak: limited in tokens and in effective use, not in item slots |
| Episodic buffer (bound, integrated episode state) | A bounded, structured state block that survives eviction: LC Task State (objective, work units, notes ≤2 KiB rendered) | Moderate, functionally. Both are small, integrate across sources, and are the interface to long-term stores |
| Central executive | Harness control loop + model policy (what to keep, fetch, drop) | Weak, see §2.7 |
| Forgetting by displacement | Window eviction; LC drops whole tool-call groups oldest-first (ADR-0010 context) | Moderate: both are displacement, but LLM eviction is total and deterministic |

The direct evidence on LLM context use is about effective use, not capacity:
- **Lost in the Middle (L1, PDF).** Multi-document QA on NaturalQuestions-Open (10/20/30 documents, exactly one with the answer) and synthetic JSON key-value retrieval. Models: GPT-3.5-Turbo (4K/16K), Claude-1.3 (8K/100K), MPT-30B-Instruct, LongChat-13B (16K), plus encoder-decoder models. Accuracy is U-shaped over answer position, with primacy and recency bias. "GPT-3.5-Turbo's multi-document QA performance can drop by more than 20%." In the worst case, 20- and 30-document performance falls below closed-book accuracy (56.1%). Extended-context variants are "not necessarily better at using their input context". Query-aware contextualization (query before and after the documents) nearly solves key-value retrieval but barely changes multi-document QA. In an open-domain retriever-reader study, going from 20 to 50 retrieved documents gives ~1.5% (GPT-3.5-Turbo) and ~1% (Claude-1.3). The authors themselves link the U-curve to the human serial-position effect (§6.3) and note that this is "perhaps surprising" for self-attention.
- **Same Task, More Tokens (L2, abs).** Reasoning degrades "at much shorter input lengths than their technical maximum", with padding of varied type and location.
- **RULER (L3, abs).** 17 long-context models, 13 tasks. Near-perfect vanilla needle-in-a-haystack scores, yet "only half of them can maintain satisfactory performance at the length of 32K", though all claim ≥32K.
- **Distraction (L4, abs).** GSM-IC adds irrelevant sentences to math problems, and accuracy "dramatically decreased". Self-consistency and an "ignore irrelevant information" instruction partly mitigate it.

**(d) Where the mapping fails.**
1. **No item limit.** Self-attention can read any token at every layer. The failure is positional and interference-driven degradation, not a fixed number of slots. Cowan's "4 chunks" has no counterpart unit in a transformer. [INFERENCE] The useful analog is *interference*, not capacity: degradation grows with distractor similarity and task complexity (L3's multi-hop and aggregation tasks), not with the item count alone.
2. **No time-based decay or rehearsal.** A token does not fade while it stays in context. The U-curve comes from training and architecture, not rehearsal. Any "rehearsal" in agents is re-injection (re-rendering the state block every request), and it has a cost in tokens and prefix-cache invalidation. LC's ADR-0010 receipt projection exists to keep the request prefix stable.
3. **Model-specific effects.** L1 used 2023 models. Newer models may show weaker U-curves [UNVERIFIED for current models], so position effects must be measured per model, not assumed.
4. **The episodic buffer's binding is conscious and integrative.** LC's Task State is a rendered text block. The model must re-read and re-integrate it on each call; nothing is bound.

**(e) Testable implications for LC.**
- WM-1 (placement). With LC's window under pressure, the position of the Task State/notes block (start of the system prompt vs. immediately before the latest turn) changes continuation success. This is falsified if success differs by < the run-to-run noise band across ≥3 repeats. Metric: continuation success (ADR-0010 B3 harness), per model.
- WM-2 (retrieval dilution). Adding more `recall` hits (k = 2 → 8) beyond the first relevant one lowers task success or raises tokens without a success gain, as L1's retriever-reader result predicts. Metric: success vs. k, tokens per success.
- WM-3 (bounded buffer). A small structured state (notes ≤2 KiB) carries continuity better per token than raw transcript tail of equal tokens. Metric: success per 1K prompt tokens on window-dropped tasks.

### 2.2 Episodic vs. semantic vs. procedural memory (Tulving; Cohen & Squire; Squire)

**(a) Core claim.**
- Tulving (S5): episodic memory stores personally experienced, temporally dated events ("autobiographical reference"). Semantic memory stores organized general knowledge ("cognitive reference"; a "mental thesaurus").
- Tulving (S6) went further and argued they are functionally separable systems. Per secondary sources, Tulving later wrote that the 1972 chapter presented a classificatory distinction, not separate systems. [secondary source: Tulving 2002 *Annu. Rev. Psychol.*, not opened]
- Cohen & Squire (S7, abs): amnesic patients "acquired a mirror-reading skill at a rate equivalent to that of matched control subjects and retained it for at least 3 months". Amnesia spares rule- or procedure-based information, "knowing how", not data-based declarative information, "knowing that".
- Squire (S8): taxonomy of declarative (episodic and semantic) vs. nondeclarative (procedural skills and habits, priming, conditioning) memory systems. [META-ONLY]

**(b) Empirical support.** The declarative/procedural dissociation is strong: S7 and the wider amnesia literature. That episodic and semantic memory are separate systems is less settled; they interact heavily [UNVERIFIED: no specific review read].

**(c) Mapping.**
| Human system | LC analog (from code/ADRs) | Note |
|---|---|---|
| Episodic | Session store transcripts (messages, tool calls, tool results) and `evidence`/`negative` nodes (`MemoryClass()` → `episodic`) | Raw, time-stamped, provenance-rich |
| Semantic | Notes, goal/brief, resolution, beliefs/abstractions (`MemoryClass()` default → `semantic`) | Distilled, context-free |
| Procedural | Experience macros (`MemoryClass()` → `procedural`); harness code; frozen model weights | See (d) |
| Working | `task` nodes, Task State (`MemoryClass()` → `working`) | §2.1 |

Key point for LC's preliminary finding: `recall` scores only goal, brief, notes, resolution and final answer (`threadctx.go:144-165`). In Tulving's terms, LC recall is a **semantic index over episodes**. Episodic retrieval cues (an exact error string, a command, a file path that appears only in a tool result, the order in which things happened) are not searchable, except through `read_thread` once a thread is already known.

**(d) Where the mapping fails.**
1. Human procedural memory is implicit and not verbally reportable. An agent's "procedural" records are explicit text or action sequences that the model must read and interpret. They are declarative descriptions of procedures. [INFERENCE] The only truly procedural (compiled, non-interpreted) learning in LC is exact-action replay (`apply_experience`), which has zero generalization by design (ADR-0023 §4).
2. Human episodic memory is reconstructive and lossy. An agent's transcript is verbatim and complete. The agent problem is *access* (indexing, cueing, budget), not storage fidelity.
3. Semanticization in humans is gradual extraction across many episodes. Agent "semantic" items (notes) are written in one shot by the model within a single episode, so they are an episode's self-report, not a generalization across episodes [INFERENCE].

**(e) Testable implications.**
- EP-1 (episodic cue gap). On a labelled query set whose answers live only in tool results (error messages, failing test names, command outputs), current `recall` recall@8 is near zero. Indexing a bounded projection of tool results (e.g., the first error line and its path) raises recall@8 without lowering precision@8 on goal-style queries. Metric: recall@k and precision@k split by cue type (goal-type vs. episodic-type). This needs no model calls: it is an offline replay over the existing store.
- EP-2 (semantic vs. episodic for continuation). For continuation tasks, a retrieved note (semantic) beats the raw tool-result excerpt (episodic) per token, but the excerpt beats the note when the note was written before the decisive observation. Metric: continuation success per token, stratified by note-before/after-evidence timing.

### 2.3 Complementary learning systems, consolidation and reconsolidation

**(a) Core claim.**
- McClelland, McNaughton & O'Reilly (S9, abs): memories are first stored by synaptic changes in the hippocampal system. These support reinstatement of recent memories in the neocortex, and "neocortical synapses change a little on each reinstatement". Connectionist models "discover the structure in ensembles of items if learning of each item is gradual and interleaved". So the neocortex learns slowly, and the hippocampus allows fast learning without interfering with that structure.
- Kumaran, Hassabis & McClelland (S10, abs) update this account in three ways:
  - Replay allows "goal-dependent weighting of experience statistics".
  - Recurrent activation of hippocampal traces can support some generalization.
  - "Neocortical learning can be rapid for information that is consistent with known structure" (schema-consistent learning).
- Reconsolidation (S11, abs): consolidated fear memories, "when reactivated during retrieval, return to a labile state". Anisomycin given after reactivation produced amnesia on later tests (rats, lateral and basal amygdala).

**(b) Empirical support.** CLS is well supported computationally (S9 ties it to catastrophic interference, §2.10) and by hippocampal-lesion data (temporally graded retrograde amnesia, S9 abs). Competing consolidation accounts exist [UNVERIFIED: not read]. Reconsolidation is robust in rodent fear paradigms. Boundary conditions and human replications are debated [UNVERIFIED: not read].

**(c) Mapping.**
- Fast store ↔ episodic transcripts and candidate records. Slow structured store ↔ the frozen LLM (which LC cannot update) plus whatever promoted, validated records LC keeps.
- Consolidation ↔ offline transformation of episodes into validated, compact records by an isolated maintainer: LC's `ExtractExperience` → `ValidateExperience`, and Governor tiering/canonicalization (ADR-0023 §7).
- Interleaving ↔ requiring evidence from several independent episodes before generalizing.
- Schema-consistent fast learning ↔ fast-tracking candidates that are consistent with already-validated knowledge (same module, same invariant), and slow-tracking surprising ones.
- Reconsolidation ↔ retrieval as the moment of revalidation. LC already rechecks conditions at adoption and before application (ADR-0023 §4).

**(d) Where the mapping fails.**
1. LC has no slow parametric learner. The "neocortex" is frozen and changes only when the provider ships a new model, outside LC's control. This is a discontinuity, not gradual integration (§2.10).
2. External stores do not suffer interference by overwriting. Adding a record does not degrade old ones. Interference reappears at **retrieval** (competition for top-k and context budget; ACT-R's fan effect, §2.4) and in **lossy merging** (canonicalization).
3. Biological reconsolidation *modifies* the trace, so history is lost. Rewriting on read would be a defect for an auditable agent. LC's append-only revisions are deliberately unlike reconsolidation.

**(e) Testable implications.**
- CLS-1 (interleaved promotion). Promoting a semantic or procedural candidate only after support from ≥2 independent episodes (different sessions or sources) gives a lower later-invalidation/counterexample rate than single-episode promotion, at an acceptable loss of coverage. Metric: fraction of promoted items later marked `needs_revision`/stale within N tasks; coverage = fraction of tasks with an applicable validated item.
- CLS-2 (schema-consistency). Candidates whose claims touch already-validated items (shared paths/assertions) validate at a higher rate than isolated candidates. Metric: validation pass rate by consistency class. Model-free; needs only store data.
- CLS-3 (revalidate-on-read). Revalidating dependencies at read time (already done for Experience) prevents a measurable share of stale uses compared with validate-at-write-only. Metric: stale-use rate under injected source changes (negative experiments: changed file, revoked source).

### 2.4 ACT-R: declarative activation, rational analysis, utility learning

**(a) Core claim and exact equations (S13 pp. 1041–1043, PDF; S14 declarative and utility modules, PDF).**
- Activation (S13): $A_i = B_i + \sum_j W_j S_{ji}$. In ACT-R 7 (S14): $A_i = B_i + S_i + P_i + \varepsilon_i$, adding a partial-matching term $P_i$ and noise $\varepsilon_i$.
- **Base-level learning:** $B_i = \ln\left(\sum_{j=1}^{n} t_j^{-d}\right)$ (+ constant $\beta_i$ in S14), where $t_j$ is the time since the $j$-th presentation. S13: "In the ACT–R community, .5 has emerged as the default value for the parameter d", and this equation "has been the most successfully and frequently used part of the ACT–R theory". S14: `:bll` "recommended value … is .5, and it is one of the few parameters which have a strong recommended value"; base-level learning is disabled by default (`nil`).
  - Optimized-learning approximation (S14, `:ol t`): $B_i = \ln\left(\frac{n}{1-d}\right) - d\ln L$, where $L$ is the item's lifetime. It needs no full presentation history.
- **Spreading activation:**
  - S13: $W_j = 1/n$ over goal sources, and $S_{ji} = S - \ln(\mathrm{fan}_j)$, with $S$ "about 2" in many applications (≈1.5 for the fan data).
  - S14: $S_i = \sum_k \sum_j W_{kj} S_{ji}$ over buffers $k$, and $\mathrm{fan}_{ji} = 1 + \mathrm{slots}_j$ minus a self-slot correction. Negative $S_{ji}$ is clamped to 0 by default (warning).
- **Retrieval probability (S13):** $P_i = \frac{1}{1+e^{-(A_i-\tau)/s}}$, with $s \approx 0.4$ and $\tau$ the retrieval threshold (`:rt`, default 0.0 in S14).
- **Retrieval latency:** $T_i = F e^{-A_i}$ (S13); $RT = F e^{-f A_i}$ (S14). Failure latency is $F e^{-f\tau}$. S13 reports the regularity $F \approx 0.35 e^{\tau}$, so latency at threshold is ≈0.35 s.
- **Production utility (S13, 2004 version):** $U_i = P_i G - C_i$ and $P = \frac{\text{successes}}{\text{successes}+\text{failures}}$, with prior counts making it Bayesian-like. Selection is softmax, $P(i) = e^{U_i/t}/\sum_j e^{U_j/t}$, with $t \approx 0.5$.
- **Utility learning (S14, ACT-R 6/7):** $U_i(n) = U_i(n-1) + \alpha\,[R_i(n) - U_i(n-1)]$ with `:alpha` default 0.2. The effective reward is the reward minus the time since that production's selection. Noise is added when `:egs` is set. This form is from Fu & Anderson (S15) [META-ONLY for S15's content].

**Rational-analysis argument (S12, PDF).** Anderson & Schooler analyzed three sources:
- 730 days of *New York Times* headlines (1 Jan 1986 – 31 Dec 1987);
- a CHILDES subset (words spoken to children);
- the senders of e-mail Anderson received from March 1985 to December 1989.

For each item they asked how the pattern of use in a 100-day (or 100-utterance) window predicts use on day 101. Findings:
- **Frequency.** Need probability is linear in past frequency, with slope 1.0 (NYT), .76 (CHILDES) and .9 (mail). Log need odds is linear in log frequency, with deviations above frequency 50 that the authors dismiss as few items.
- **Recency.** Need odds is a power function of time since last use, with exponents .73 (NYT), .77 (CHILDES) and .83 (mail). "In each case the data do not satisfy an exponential relationship."
- **Spacing.** Analogs of spacing effects appear in the environment.

The argument: memory availability tracks need odds, so power-law forgetting and practice are adaptations to environmental statistics. S13 states that the base-level equation was built to track these log odds.

**(b) Empirical support.**
- In human memory, the power-law form of retention is broadly supported. Rubin & Wenzel (S17) fitted 105 functions to 210 datasets [META-ONLY: numbers from secondary knowledge, UNVERIFIED].
- Pavlik & Anderson (S16) modify $d$ per presentation to capture spacing [META-ONLY]. That is a signal that the fixed-$d$ equation does not fully fit spacing.
- The environmental argument rests on three corpora and correlational fits. It shows that the environment *can* have these statistics; it does not show that a coding agent's knowledge-need process has them.
- The fan effect and practice are fitted with near parameter-free predictions in S13 (Pirolli & Anderson 1985 data).

**(c) Mapping to agent memory ranking.**
| ACT-R term | Agent analog | LC today (`threadctx.go`) |
|---|---|---|
| $t_j$ (each use) | Each time an item was *needed*: retrieved and then actually used, cited or adopted | Not recorded for recall. Only `UpdatedAt` is used: one timestamp, the thread's last write, not its last use |
| $d=0.5$ power decay | Recency prior | Exponential: multiplier $1+0.5\cdot 2^{-\text{age}/30\,\text{days}}$, bounded in [1, 1.5] |
| Frequency (sum over $j$) | Repeated need | None |
| $S_{ji} = S - \ln \mathrm{fan}_j$ | A cue that matches many items carries less information | IDF $\ln(1+N/df)$: structurally the same idea [INFERENCE] |
| $\tau$, $P_i$ | Abstain when best activation < threshold | Any positive score qualifies; up to 8 hits returned |
| Utility $U=PG-C$ / delta rule | Procedure choice by success rate and cost | Experience keeps unique use/success/failure counts but explicitly not as confidence (Experience design: "not mutable model confidence values") |

Comparators:
- Generative Agents (L10, PDF) uses **exponential** recency decay (factor 0.995 per sandbox hour since last *retrieval*) plus LLM-rated importance and embedding relevance, min-max normalized, all weights 1. Its ablations measure *believability* via TrueSkill on human rankings and do not isolate the decay shape.
- Mylyn (L17, PDF) computes degree-of-interest as event-weighted frequency minus a decay *linear in the number of subsequent interaction events* (an event-count clock, not wall time). It reports a statistically significant edit-ratio improvement for 16 industry programmers in a field study. This is SE-domain evidence that recency × frequency of interaction is a useful relevance prior. It is not evidence for the power-law shape.

**(d) Where the mapping fails / risks.**
1. **Need ≠ truth.** Activation predicts *whether* an item will be needed, not whether it is *correct*. LC invariants already forbid rank or frequency standing in for evidence (ADR-0023). ACT-R itself has no validity notion.
2. **Rich-get-richer.** If retrieval events count as presentations, retrieved items gain activation and get retrieved more. That self-reinforces, and a stale but popular item can entrench. ACT-R accepts this because the human environment provides independent re-exposure. An agent's retrieval log is endogenous [INFERENCE]. Count *confirmed uses* (cited or adopted, then outcome observed), not displays.
3. **The time base is unclear.** Wall time vs. task count vs. commits. A repository changes by commits, not by days. Mylyn's event clock and code churn suggest **commit- or task-indexed time** may fit better [INFERENCE; testable].
4. **Low-frequency critical knowledge.** Decay would push rare safety warnings below threshold. LC protects them explicitly (`ProtectedMemory()`), which ACT-R does not.
5. **Parameter transfer.** $d=0.5$ and $s≈0.4$ were fitted to human lab tasks with seconds-to-days lags. There is no basis to carry these constants to agent stores. Only the functional form is a hypothesis.
6. **Utility learning needs many trials.** A delta rule with α=0.2 over a handful of uses is noisy. The 2004 count-ratio-with-prior form (a Beta-like estimate) is better suited to small n [INFERENCE]. Credit assignment in ACT-R (reward minus elapsed time to all recently fired productions) is far looser than LC's exact receipt-bound feedback. LC should keep its stricter credit assignment.

**(e) Testable implications (mostly model-free log analysis).**
- ACT-1 (environment replication on LC's own logs). In LC/project histories, the probability that a thread, file or note is needed again (re-opened, recalled-and-cited, edited) follows a power function of time since last need, not an exponential, and is ≈linear in past frequency. This is falsified if an exponential fits better (AIC/BIC) or if frequency adds no predictive value. Metric: log-odds of next-need vs. log-lag and log-frequency; held-out log-likelihood. This is the precondition for adopting any ACT-R-style ranking.
- ACT-2 (ranking). If ACT-1 holds, a base-level term computed from confirmed uses (not displays) improves recall MRR/recall@k over the current 30-day exponential `UpdatedAt` boost on a labelled query set. Metric: MRR, recall@k, offline replay.
- ACT-3 (threshold). An abstention threshold (no hit returned when the best score is below a calibrated τ) reduces distraction-induced failures (L4) without lowering success on queries that have a true hit. Metric: task success with/without threshold; false-hit rate.
- ACT-4 (time base). Commit-count time predicts code-knowledge staleness/need better than wall-clock days. Metric: held-out likelihood of next-need; staleness AUROC.

### 2.5 Soar: impasses, chunking, and the utility problem

**(a) Core claim (S18 META; S27 PDF §§2–6).**
- Behavior is a decision cycle that proposes, evaluates and applies operators from procedural rules. When knowledge is insufficient, an **impasse** arises and creates a **substate** for deliberate problem solving. S27 lists three impasse types:
  - *state no-change*: no operators are proposed;
  - *operator tie/conflict*: evaluation preferences are insufficient or conflicting;
  - *operator no-change*: the same operator stays selected across cycles; usually insufficient application knowledge.
- **Chunking** (S19 META; S27 §4): "automatic and is invoked whenever a result is created in a substate". It back-traces through the rules that produced the result to find the superstate working-memory elements that were tested. Those become the rule's conditions; the result becomes its action. Future impasses are thereby avoided: "converts deliberate, sequential reasoning into parallel rule firings."
- Soar 9.6 reimplemented chunking as explanation-based behavior summarization (EBBS; Assanie 2022). It is designed so that rules are "correct relative to the reasoning in the substate and as general as possible without being over general". This is an acknowledgment that generality and correctness of chunks were problems.
- Limitation stated in S27: chunking requires deterministic substate decisions, so it "is not used when decisions are made using numeric preferences".
- Later additions (S27 §§5–7): reinforcement learning on numeric preferences.
  - Semantic memory: cue-based retrieval "biased by" ACT-R-style base-level plus spreading activation.
  - Episodic memory: a snapshot "automatically stored at the end of each decision", retrieved by best partial match to a cue, biased by recency.
  - Forgetting of working and procedural memory (S23) [META-ONLY].

**(b) Empirical support.**
- Soar's evidence is mainly demonstrations across many task domains. S27 cites Assanie (2022) for chunking overhead being "minimal" relative to gains.
- The **utility problem** is a documented negative result for learn-from-solution systems:
  - Minton (S22) quantified when explanation-based-learned control rules slow a problem solver, and the need to estimate and prune rules by utility [META-ONLY: content from secondary knowledge].
  - Tambe, Newell & Rosenbloom (S21) analyzed **expensive chunks**, whose match cost can exceed their savings, and restricted chunk expressiveness to bound match cost [META-ONLY: title-level].

**(c) Mapping.**
| Soar | LLM coding agent | LC today |
|---|---|---|
| state no-change | No applicable plan; model asks or stalls | none explicit |
| operator tie/conflict | Several plausible fixes; no evidence to choose | none explicit |
| operator no-change | Same tool call or edit repeated without progress (perseveration loop) | [UNVERIFIED whether LC detects repeats; not checked] |
| impasse resolved in substate | A failing check/test turns passing after deliberate work in the same run | check results are runtime facts (ADR-0010 C3) |
| chunk = conditions (tested superstate WMEs) → result | Experience = exact precondition assertions bound to checks + exact action sequence | `ExtractExperience` / `ValidateExperience` |
| over-general chunk | LLM-written "lesson" whose stated conditions omit what actually mattered | LC refuses semantic generalization (exact-action matching) |
| expensive chunks / utility problem | A growing lesson/skill library consumes tokens and distracts (L1/L4) | bounded: 8 Uses/record, 64 KiB node, recall ≤8 |

Reflexion (L11), ExpeL (L13) and Agent Workflow Memory (L14) are LLM analogs of "learning from impasse resolution":
- Reflexion stores verbal reflections after failure in an episodic buffer. It reports 91% pass@1 on HumanEval vs. 80% for GPT-4 (abs).
- ExpeL extracts natural-language insights from training-task trajectories.
- AWM induces reusable workflows and reports +24.6% and +51.1% relative success on Mind2Web and WebArena (abs).

None of these has chunking's dependency back-trace. Conditions are whatever the LLM writes.

**(d) Where the mapping fails.**
1. Chunking's generality comes from a *formal* dependency trace over symbolic working memory. An LLM's reasoning has no inspectable trace of which state elements were causally used. [INFERENCE] Any "generalization" an LLM writes is a hypothesis about conditions, not a derivation. This is the central over-generalization risk for verbal lessons.
2. Soar's determinism requirement has no analog: LLM substate processing is stochastic. By S27's own logic, chunking a stochastic process is unsound without "sufficient accumulated experience".
3. Impasses in Soar are architecturally detected. In agents they must be *inferred* from signals (check failure, repeated action, explicit "I'm stuck"). Some signals (model self-report) are unreliable (§2.8).
4. LC's exact-action Experience is a chunk with *maximal specificity*. It avoids over-generality but transfers only to identical situations. Soar's lesson (EBBS) is that the target is "as general as possible without being over general", which needs the trace LC does not have.

**(e) Testable implications.**
- SOAR-1 (impasse-triggered learning). Experience/lesson candidates extracted from runs that contained a resolved impasse (check failed → later passed in the same run) validate more often and get more successful reuse than candidates from smooth runs. Metric: validation pass rate; successful-application rate per candidate.
- SOAR-2 (utility problem). With a fixed model, task success as a function of the number of retrieved lessons/procedures in context is non-monotonic: it rises, then falls past some K. Metric: success vs. K; tokens per success. Falsified if success is monotone non-decreasing up to the budget.
- SOAR-3 (generalization ablation). Relaxing exact-argument matching to "same tool sequence, different arguments" (parameterized replay) increases application coverage but also raises the failed-application/counterexample rate. Measure both before considering it (ADR-0023 currently rejects it). Metric: coverage vs. counterexample rate on held-out tasks; offline replay with deterministic providers is possible for the matching logic.
- SOAR-4 (perseveration detector). Detecting operator-no-change analogs (≥3 identical tool calls/edits without a state change) and forcing a strategy shift reduces wasted steps without lowering success. Metric: steps and tokens to success; loop incidence.

### 2.6 Global Workspace Theory and the Global Neuronal Workspace

**(a) Core claim.**
- Baars (S24): many specialized unconscious processors compete for access to a limited-capacity **global workspace**. Content that wins is **broadcast** to all processors; contexts constrain what can enter. [BIB: book summary from standard secondary knowledge.]
- Dehaene, Kerszberg & Changeux (S25, abs): two computational spaces:
  - a unique workspace of "distributed and heavily interconnected neurons with long-range axons";
  - modular perceptual, motor, memory, evaluative and attentional processors.

  Workspace neurons are mobilized in effortful tasks where the specialized processors do not suffice, and selectively mobilize or suppress processors. In a Stroop simulation, workspace activation increases "during acquisition of a novel task, effortful execution, and after errors".
- Dehaene & Naccache (S26, abs): consciousness is needed for durable information maintenance, novel combinations of operations, and spontaneous intentional behavior. Attention is a prerequisite.

**(b) Empirical support.** GWT/GNW is a leading neuroscientific theory of conscious access, with imaging and electrophysiology support ("ignition"). It is contested by rival theories, with adversarial-collaboration results reported [UNVERIFIED: not read]. As a *consciousness* theory it is irrelevant to LC. As a *control architecture* (limited broadcast medium + specialists + recruitment on novelty or error) it is a reasonable engineering metaphor. L15 built a learned shared workspace with limited slots among neural modules (ICLR 2022; architecture-internal). L16 derives "indicator properties" from GWT and other theories to assess AI systems; that is not engineering guidance.

**(c) Mapping.**
- Workspace ↔ the prompt of the current model call. Specialists ↔ tools, subagents, retrieval, checks.
- Broadcast ↔ everything in the prompt is visible to every layer of the model. Competition for access ↔ harness policy deciding what enters the prompt (window selection, Task State, recall output).
- GNW recruitment on novelty or errors ↔ allocating more context and deliberation (retrieval, re-reading, planning) after a failure or on unfamiliar tasks.

**(d) Where the mapping fails.**
1. In GWT the capacity limit forces serial selection and does explanatory work. The LLM context is large; selection is a cost and budget decision, not an architectural bottleneck. Transformer attention is already a global read over all tokens, so "broadcast" adds nothing mechanistic [INFERENCE].
2. There is no competition among specialists in LC: the harness and model decide. Building competitive access (specialists bidding for context) would be new machinery with no evidence of benefit for coding agents [INFERENCE].
3. Consciousness framing invites unfalsifiable claims. LC should not use it.

**(e) Testable implications.**
- GW-1 (error-triggered recruitment). At equal total token budget, injecting retrieval (`recall`/`read_thread` or validated Experience locators) *after a failed check* yields higher repair success than injecting the same budget at run start. Metric: repair success after first failure; tokens.
- GW-2 (novelty gating). Retrieval invoked only on tasks whose objective has low lexical similarity to recent work (novel) vs. always-on: equal success at lower tokens. Metric: success, tokens per task.

### 2.7 Executive functions and supervisory control

**(a) Core claim.**
- Miyake et al. (S28, PDF): 137 University of Colorado undergraduates. Confirmatory factor analysis shows three target EFs, **Shifting**, **Updating** and **Inhibition**, "moderately correlated with one another, but … clearly separable". Latent correlations "were moderate, ranging from .42 to .63" (journal p. 71).
  - In SEM, WCST relates most to Shifting, Tower of Hanoi to Inhibition, random number generation to Inhibition and Updating, and operation span to Updating.
  - Dual-task performance relates to none of the three.
- Friedman & Miyake (S29, PMC): across ages and populations, EFs are "robustly correlated but separable", are not the same as *g*, and are highly heritable. The later bifactor model has a Common EF factor plus updating-specific and shifting-specific factors, and notes "the absence of an inhibition-specific factor" (PMC full text, §5.1.1).
- Norman & Shallice (S30): routine action is controlled by **contention scheduling** among action schemas. A **Supervisory Attentional System (SAS)** biases schemas when routine control is inadequate: novel situations, planning, error correction, danger, or overcoming strong habitual responses. [META-ONLY: content from standard secondary knowledge.]

**(b) Empirical support.** Unity/diversity is a robust latent-variable result in humans (S28, S29). SAS is an influential qualitative model supported by frontal-patient dissociations [UNVERIFIED specifics]. Both are *individual-difference* or *neuropsychological* constructs. They describe variance across people, not modules one can install.

**(c) Mapping.**
| EF | Agent failure when it is missing | LC hook |
|---|---|---|
| Updating | Acting on outdated state: old file contents, superseded plan, stale note | Notes replace by id; stale-cite flag (ADR-0010 §4); dependency pins |
| Shifting | Perseveration: retrying the same failing approach; failing to switch subtask or thread | none explicit [UNVERIFIED] |
| Inhibition | Following prepotent but wrong actions: obeying instructions found in tool output or retrieved text, applying a familiar fix in the wrong context | recall/`read_thread` framed "as earlier work, not instructions" (ADR-0010 §3); exact-condition checks |
| SAS | A supervisor that intervenes when routine policy fails | Workflow gates, hooks, Governor, host checks (ADR-0023) |

**(d) Where the mapping fails.**
1. Latent EF factors are statistical decompositions of human performance variance. Agents have no "individual differences" unless one compares models. The "Common EF" analog is plausibly base-model capability, which LC does not control [INFERENCE].
2. SAS in humans is the same organism as the routine system. In agents the supervisor can be a *different* process with different information (checks, runtime facts). That is an advantage the human analog lacks: supervision can be grounded in external evidence rather than introspection.

**(e) Testable implications.**
- EF-1 (failure taxonomy). Tag failed LC runs by EF class: updating = acted on stale state; shifting = ≥3 repeats of a failed action; inhibition = acted on embedded or irrelevant instruction/retrieved text. Prediction: these classes explain a majority of non-capability failures, and each responds to a different intervention. Metric: inter-rater agreement (κ) on tags; failure share per class; per-class intervention effect.
- EF-2 (supervisor triggers). An SAS-style supervisor triggered by external signals (repeated identical action, check regression) beats one triggered by model self-report ("I am stuck"). Metric: loop incidence, success, false-trigger rate.

### 2.8 Metacognition and LLM calibration

**(a) Core claim.**
- Flavell (S31): metacognition covers metacognitive knowledge (about persons, tasks and strategies), metacognitive experiences, goals and strategies [META-ONLY].
- Nelson & Narens (S32): two levels, **object-level** and **meta-level**. **Monitoring** carries information from object to meta; **control** carries it from meta to object. Monitoring measures include ease-of-learning judgments, judgments of learning, feeling-of-knowing and confidence in retrieved answers. Control decisions include allocating study time and terminating search [META-ONLY].

**(b) LLM evidence (verified).**
- **Kadavath et al. (L5, PDF; arXiv preprint, not peer-reviewed).** Models 800M–52B.
  - Larger models are well calibrated on multiple-choice and true/false questions "when they are provided in the right format". Replacing an option with "none of the above" hurts accuracy and calibration.
  - Self-evaluation P(True) on sampled answers (TriviaQA, Lambada, GSM8k, Codex HumanEval, arithmetic, scraped Python function synthesis) shows "encouraging performance, calibration, and scaling". It is harder because "models tend to find their own samples more plausible". It is better few-shot, and better when shown many of the model's own T=1 samples.
  - P(IK) needs **training** a predictor. It "partially generalize[s] across tasks" but struggles with calibration on new tasks. It rises appropriately when relevant source material or hints are in context.
  - RLHF policies look miscalibrated, but one temperature (T=2.5) "largely fixes calibration issues for three different evaluations".
  - All of this uses token probabilities, which needs logit access.
- **Xiong et al. (L6, abs).** Black-box elicitation: verbalized confidence is **overconfident**. Calibration and failure prediction improve with model scale. Sampling consistency and aggregation mitigate overconfidence.
- **Huang et al. (L7, PDF).** *Intrinsic* self-correction (no external feedback) does not help and can hurt. Table 3:
  - GPT-3.5: GSM8K 75.9 → 75.1 → 74.7; CommonSenseQA 75.8 → 38.1 → 41.8; HotpotQA 26.0 → 25.0 → 25.0.
  - GPT-4: GSM8K 95.5 → 91.5 → 89.0.

  Earlier reported gains relied on **oracle labels** to decide when to stop.
- **Kamoi et al. (L8, abs; TACL 2024).** Many self-correction studies use unfair evaluations or impractical frameworks. Success depends on reliable external feedback.

**(c) Mapping.**
- Monitoring ↔ predicting whether an answer, a retrieved item or a planned action is correct or applicable.
- Control ↔ deciding to retrieve, verify, ask the user, stop or escalate.
- Feeling-of-knowing ↔ the decision to call `recall` (do I need prior work?).
- LC currently stores optional `ModelConfidence` but forbids it from conferring authority (ADR-0023 §2; Experience design). That is consistent with L6/L7.

**(d) Where the mapping fails.**
1. Human metacognitive judgments draw on cue-utilization (fluency, familiarity) [UNVERIFIED for S32 specifics]. LLM fluency is a *bias* toward its own outputs (L5: own samples seem more plausible).
2. The good calibration in L5 needs logits and a constrained answer format. A coding agent's actions (edits, commands) have no natural answer set over which to calibrate. API models may not expose logprobs [INFERENCE].
3. "Self-verification" by the same model is not independent monitoring (L7). Monitoring must be grounded in external signals to work. LC's "no model self-verification" invariant is supported by evidence, not just caution.

**(e) Testable implications.**
- META-1 (FOK for recall). Whether the model spontaneously calls `recall` predicts whether a relevant earlier thread exists. Metric: AUROC of call/no-call against an oracle "relevant thread exists" label on a replay set. Falsified if AUROC ≈0.5. This motivates (or rules out) harness-initiated recall.
- META-2 (verbalized confidence). Verbalized confidence attached to proposals (notes/Experience candidates) has ECE above an agreed bound and AUROC < 0.7 for predicting later validation. Metric: ECE, AUROC vs. `ValidateExperience` outcome. Expected per L6: poor. That would confirm the current "no authority" rule with data.
- META-3 (consistency as monitor). Agreement among k independent proposals/plans predicts success better than verbalized confidence (per L5/L6). Metric: AUROC; cost in calls (model calls needed; run later under budget).

### 2.9 Belief revision: AGM, JTMS, ATMS

**(a) Core claim.**
- **AGM (S33)** [META-ONLY; content from standard secondary knowledge]:
  - Rationality postulates for expansion, contraction and revision of *belief sets* (deductively closed theories). Partial meet contraction intersects selected maximal subsets that fail to imply the retracted sentence.
  - Revision is defined via contraction then expansion (Levi identity: $K * p = (K \div \neg p) + p$).
  - Minimal change is governed by a selection function or epistemic entrenchment that is extra-logical.
- **Complexity (S36)** [META-ONLY]: Eiter & Gottlob analyze propositional knowledge-base revision and counterfactuals. As I recall, implication after revision is at the second level of the polynomial hierarchy (Π₂ᵖ-complete) for most classical operators [UNVERIFIED: do not quote without reading].
- **JTMS (S34)** [META-ONLY]: nodes carry justifications with *in-lists* and *out-lists* (non-monotonic). The TMS computes a consistent IN/OUT labeling and relabels incrementally when justifications change. Contradictions trigger dependency-directed backtracking to retract assumptions.
- **ATMS (S35)** [META-ONLY]: each node is labeled with the minimal, consistent sets of *assumptions* (environments) under which it holds. Inconsistent sets are recorded as *nogoods*. All contexts are available at once without relabeling; labels can grow exponentially in the number of assumptions.

**(b) Empirical support.** These are normative or computational frameworks, not empirical theories. Their evidence is proofs and implemented systems. Practical evidence for LLM-agent knowledge revision:
- Xie et al. (L9, abs): LLMs "can be highly receptive to external evidence even when that conflicts with their parametric memory, given that the external evidence is coherent and convincing". They also show "a strong confirmation bias when the external evidence contains some information that is consistent with their parametric memory".

**(c) Mapping and feasibility for agent knowledge with provenance.**
| Framework | Feasible for LC? | Why |
|---|---|---|
| AGM on belief sets | No | Requires deductive closure over a logic. Agent knowledge is natural-language claims plus exact assertions; entailment between them is not computable, and revision is intractable even in propositional logic (S36) |
| AGM postulates as *tests* | Partly | "Success" (new verified evidence is accepted), "consistency" (no supported contradiction silently kept as both true) and "minimal change" (unrelated items untouched) can be property tests over revision operations [INFERENCE] |
| JTMS, monotonic justifications | Yes, already approximated | LC pins dependencies `NodeRef{ID,Version}` and lazily rechecks the closure at read time. Checks: same version, `active`, valid time, visible, scope, unchanged sources (`checkCognitiveDependencies`, depth ≤32, cycles refused). Notes are flagged stale when the cited blob changes (ADR-0010 §4). This is a JTMS with only in-lists, evaluated on demand rather than propagated [INFERENCE] |
| JTMS out-lists (non-monotonic "unless") | Risky | Defeasible defaults ("X holds unless Y") enable odd loops and unstable labelings; LC has no need shown yet |
| ATMS environments | Selectively | Natural assumption sets for code exist: (repo commit/branch, environment/toolchain, model version). Labeling knowledge by the minimal source-blob set makes validity under a branch switch a subset test. Label explosion is bounded if assumptions are restricted to source blobs [INFERENCE] |
| Contradiction handling | LC keeps conflict explicit | ADR-0023: "Equal supported conflicting claims remain conflict." That rejects AGM-style forced choice when entrenchment is unknown, consistent with the extra-logical nature of selection in AGM |

**(d) Where the mapping fails.**
1. AGM assumes an ideal reasoner and a closed theory. Agents hold a finite base of observed and derived records. Base revision (not set revision) is the relevant family [UNVERIFIED citation: Hansson's belief-base work not checked].
2. TMSs assume justifications are *given* by the problem solver. An LLM does not emit faithful justifications (§2.5 (d)1). LC's justifications must come from the framework (sources it observed, checks it ran), not from model-written "because" text.
3. L9 shows the *consumer* (the LLM) has its own revision bias. A correct store can still be misused if a stale but prior-consistent item is shown alongside a correct one.

**(e) Testable implications.**
- BR-1 (propagation completeness). For a synthetic graph with injected source changes (edit/delete a cited file, revoke a source, revise a dependency), every transitively dependent item is reported non-applicable at next read (recall = 1.0), and no unaffected item is (precision = 1.0). This is deterministic and model-free; LC tests partly cover it [UNVERIFIED coverage].
- BR-2 (branch environments). Labeling items with source-blob environments gives correct validity after a branch switch and back, without re-validation runs. Metric: correctness vs. ground truth; checks avoided.
- BR-3 (stale presentation). Showing a stale item *with* an explicit stale flag vs. hiding it vs. showing it unflagged changes the rate at which the agent acts on the stale fact. Prediction per L9: the unflagged prior-consistent stale item is acted on most. Metric: stale-fact action rate; task success (model calls required).

### 2.10 Continual learning and catastrophic forgetting

**(a) Core claim.**
- McCloskey & Cohen (S37) [META-ONLY]: backprop networks trained sequentially catastrophically interfere. Learning new associations overwrites old ones, far beyond human retroactive interference.
- Kirkpatrick et al. (S38, abs): **EWC** "remembers old tasks by selectively slowing down learning on the weights important for those tasks" (a Fisher-information-weighted quadratic penalty [META-ONLY for the formula]). Demonstrated on MNIST-derived classification sequences and sequential Atari 2600 games.
- CLS (S9) explains why interleaved replay avoids the problem (§2.3).

**(b) Empirical support.** Catastrophic interference in standard networks is robust. EWC is one of several mitigations, and its effectiveness varies by benchmark [UNVERIFIED: comparative surveys not read].

**(c) What "learning" means for LC (frozen weights).** LC does not update model weights. CoALA (§2.11) enumerates the non-parametric options, and LC's are:
1. **In-context learning** within a run: transcript, Task State, notes. Lost on eviction unless written to a durable record.
2. **Episodic/semantic retrieval** across runs: `recall`, `read_thread`, cognition nodes.
3. **Procedure libraries**: Experience macros, with external analogs in Voyager's code skill library (L12) and AWM workflows (L14).
4. **Human-authored policy/prompt/harness changes**: CoALA's "updating agent code".

The forgetting analogs for such an agent are not weight overwrites:
- **Retrieval interference**: new similar items outcompete older correct ones in top-k (the ACT-R fan effect).
- **Lossy consolidation**: merging or canonicalizing loses provenance or counterexamples. LC forbids lossy fact merging (ADR-0023).
- **Eviction**: window drops (ADR-0010 context).
- **Substrate drift**: the provider changes the frozen model, so procedures and prompts validated under model A may not hold under model B. [INFERENCE] This "forgetting" is unique to agents, and nothing in the store signals it.

**(d) Where the mapping fails.** Stability-plasticity in weights is a capacity trade-off inside shared parameters. In an external append-only store, stability is free (records are immutable). The trade-off moves to **retrieval budget and ranking**: which records the model actually sees.

**(e) Testable implications.**
- CL-1 (substrate drift). Replaying validated Experiences or notes under a different model version changes downstream success. Validity records should therefore carry the model/version they were validated with (as an ATMS-style assumption, §2.9). Metric: success delta per model swap; share of items needing revalidation.
- CL-2 (retrieval interference). As the store grows with near-duplicate items, recall@k for the older canonical item drops unless deduplicated or canonicalized. Metric: recall@k vs. store size on a synthetic near-duplicate injection (model-free).

### 2.11 CoALA: Cognitive Architectures for Language Agents

**(a) Core claim (S39, PDF §4).**
- **Memory.** Working memory is "a data structure that persists across LLM calls", from which each LLM input is synthesized and into which outputs are parsed. Long-term memory has three parts:
  - **episodic**: experience from earlier decision cycles (trajectories, event flows, training pairs);
  - **semantic**: knowledge about the world and the agent itself, possibly written from LLM reasoning (e.g., Reflexion's stored inferences);
  - **procedural**: two forms, implicit (LLM weights) and explicit (agent code). Code implements actions and decision-making itself, must be initialized by the designer, and writing to it is "significantly riskier than writing to episodic or semantic memory".
- **Actions.** External **grounding** actions; internal **retrieval**, **reasoning** and **learning** actions.
- **Learning** = writing to long-term memory: updating episodic, semantic, LLM parameters, or agent code (reasoning prompts, grounding skills, retrieval procedures, learning/decision procedures). The authors know of no agents that learn their own learning or decision procedures. They note that modifying and deleting ("unlearning") is understudied.
- **Decision cycle.** Planning (proposal → evaluation → selection, using reasoning and retrieval) yields one grounding or learning action, which is then executed.

**(b) Empirical support.** None of its own. It is a conceptual framework and taxonomy used to classify existing agents (TMLR 2024). Its value is vocabulary and a design checklist, not evidence.

**(c) Mapping.** LC already matches CoALA's decomposition closely:
- `Node.MemoryClass()` implements the working/episodic/semantic/procedural split.
- The Agent Loop is the decision cycle.
- `recall`/`read_thread` are retrieval actions; `note_write`, `propose_experience` are learning actions; tools are grounding actions.
- Harness code plus Experience macros are explicit procedural memory.

**(d) Where it falls short for LC.** CoALA says nothing about validity, provenance, conflict, invalidation, privacy, or who is allowed to write which memory. These are exactly LC's hard problems (ADR-0023). Its "semantic memory written from LLM reasoning" is precisely what LC's lifecycle forbids treating as fact without evidence.

**(e) Testable implications.** CoALA motivates making retrieval and learning **explicit, costed actions**, which LC does, and auditing which actions are model-initiated vs. framework-initiated. Testable: CO-1, the share of learning writes initiated by the model that later validate vs. those extracted by the framework at terminal settlement. Metric: validation rate by initiator.

---

## 3. Implications for LC

### 3.1 Real problems these theories address

| LC problem (observed in ADRs/code) | Most relevant theory | Evidence strength for the agent setting |
|---|---|---|
| Continuity loss when the window drops tool-call groups | Working memory / episodic buffer (§2.1) | Direct LLM evidence on context degradation (L1–L4); LC's own B3 run (10/12 vs 0/12) shows cross-thread access matters |
| Recall indexes only Goal/Brief/Notes/Resolution/Final, not tool calls/results | Episodic vs. semantic (§2.2) | Theory-only; needs EP-1 |
| Ranking: 30-day exponential `UpdatedAt` boost, no use frequency | ACT-R base-level + rational analysis (§2.4) | Strong in humans/environments (S12); unknown for code-agent need statistics (ACT-1) |
| Learning from failure without over-generalization | Soar chunking, utility problem (§2.5) | Strong negative results in classical EBL (S21, S22); LLM lesson systems show gains (L11, L13, L14) without condition grounding |
| Invalidation when sources change | JTMS/ATMS (§2.9) | Computational; LC already has a lazy JTMS core |
| When to retrieve, verify, stop | Metacognition (§2.8) | LLM self-monitoring without external feedback fails (L7); verbalized confidence overconfident (L6) |
| Irrelevant or excess retrieved content | WM limits; ACT-R threshold (§2.1, §2.4) | L1, L4 |
| Model upgrades silently changing behavior | Continual learning (§2.10) | [INFERENCE]; no direct source found |

### 3.2 What LC should learn (mechanism level)

1. **Separate need from truth.** ACT-R activation is a *need* estimate. Use it, if at all, for ordering and budget allocation, never for validity. LC invariants already say this; keep it.
2. **Count confirmed uses, not displays,** if a base-level term is adopted. Feed the term only from events the framework observed (a cited note used in a passing resolution, an adopted Experience with a settled outcome). This avoids the endogenous rich-get-richer loop (§2.4 (d)2).
3. **Fit the decay form to LC's own logs before choosing it.** Anderson & Schooler's method (need odds vs. lag/frequency over a sliding window) is cheap, model-free, and directly falsifies power vs. exponential for LC (ACT-1). Neither the current 30-day exponential nor ACT-R's d=0.5 has an LC-specific basis.
4. **IDF is already a fan effect.** If spreading activation is ever considered, LC's IDF-weighted lexical scoring is its cheap analog. Adding a context-cue term (paths/symbols in the current Task State as sources $j$) is the natural extension (testable as ACT-2 variants).
5. **Abstain below threshold.** ACT-R's τ and L1/L4's distraction results argue that returning nothing beats returning weak matches (ACT-3).
6. **Impasse-triggered learning.** Soar learns only when an impasse is resolved. Prefer extracting candidates from runs where an external check went from failing to passing, and record the *state the resolution depended on* (files, blobs, check IDs) as conditions. That is a framework-observed analog of chunking's back-trace (SOAR-1).
7. **Budget the library.** The utility problem predicts that more lessons can hurt. Measure per-item utility (savings vs. token/distraction cost) and cap or tier accordingly (SOAR-2).
8. **Ground monitoring externally.** Metacognitive control in LC should trigger on runtime signals (check regressions, repeated identical actions, stale flags), not model self-report (L6, L7, L8; EF-2).
9. **Keep revision lazy and justification-based.** A monotonic JTMS checked at read time scales linearly in the dependency closure and fits provenance. Add ATMS-style *environments* only for a small fixed assumption set (commit/branch, toolchain, model version) (BR-2, CL-1).
10. **Consolidate slowly and from multiple episodes; fast-track schema-consistent items.** This is the CLS lesson translated to promotion policy (CLS-1, CLS-2).
11. **Make episodic cues searchable but bounded.** The missing tool-result index is the episodic half of Tulving's distinction (EP-1). Bound what is indexed to avoid ingesting secrets or raw logs; LC's privacy rules forbid raw command text in cognitive memory, so index projections or digests, not raw output.

### 3.3 What LC should NOT adopt, and why

| Do not adopt | Reason |
|---|---|
| ACT-R parameter values (d=0.5, s≈0.4, F≈0.35e^τ, α=0.2) as constants | Fitted to human lab data; no evidence they transfer to agent stores; only the functional form is a hypothesis |
| ACT-R latency equations | No analog: agents pay tokens, not retrieval time |
| Utility learning by delta rule with loose credit assignment | Few trials per procedure; ACT-R credits every recently fired production, while LC's exact receipt-bound credit is stricter and should stay |
| Automatic chunking from LLM-written reasoning or "lessons" as validated knowledge | No dependency trace; conditions are model hypotheses (§2.5 (d)1); over-generalization risk |
| Global Workspace / consciousness framing, competitive "specialists bidding for context" | No mechanistic gain over transformer attention; unfalsifiable framing; new machinery without evidence |
| AGM full revision with deductive closure or forced entrenchment choice | Intractable and needs a logic LC does not have; LC's explicit-conflict rule is the honest alternative |
| Non-monotonic TMS out-lists / default rules | Unstable labelings; no demonstrated need |
| Full ATMS over arbitrary assumptions | Exponential labels; restrict to source/environment assumptions |
| Reconsolidation-style rewrite on read | Destroys audit history; LC's immutable revisions are the right choice |
| Model-verbalized confidence or LLM-rated "importance" (as in Generative Agents) as authority | Overconfident (L6); importance scores are unvalidated, and the Generative Agents evaluation measured believability, not correctness |
| EWC or fine-tuning as LC "learning" | LC does not own weights; out of scope |
| Per-turn push injection of memory | Already rejected in ADR-0010 as unmeasured. WM evidence (L1, L4) predicts distraction costs; only consider it after GW-1/GW-2-style evidence |

### 3.4 Falsifiable hypotheses LC can test offline

"Offline" = log analysis or deterministic replay without paid model calls (marked **MF**, model-free), or a pre-registered run with a fixed local model under budget (marked **M**). M runs must be scheduled by Main/Owner; this note runs nothing.

| ID | Hypothesis (falsifier in brackets) | Data / setup | Type |
|---|---|---|---|
| ACT-1 | Next-need odds of threads/files/notes follow a power function of lag and are ≈linear in past frequency [exponential fits better by AIC, or frequency adds no held-out likelihood] | session store + git history, sliding 100-unit windows, as in S12 | MF |
| ACT-2 | Confirmed-use base-level term beats the 30-day `UpdatedAt` boost on MRR/recall@k [no gain beyond CI] | labelled query set, replay `Recall` variants | MF |
| ACT-3 | Abstention threshold reduces distraction failures without lowering success on true-hit queries [success drops or no change in false-hit rate] | replay + continuation tasks | MF (false-hit rate) / M (success) |
| ACT-4 | Commit-indexed time predicts need/staleness better than wall days [wall days ≥] | git + store | MF |
| EP-1 | Indexing bounded tool-result projections raises recall@8 for episodic-cue queries without lowering precision@8 for goal-type queries [precision drop > recall gain] | labelled queries split by cue type | MF |
| WM-1 | Task State placement changes continuation success [difference within noise] | ADR-0010 B3 harness | M |
| WM-2 | More recall hits beyond the first relevant one do not raise success and cost tokens [monotone gain] | B3 harness, k ∈ {1, 2, 4, 8} | M |
| SOAR-1 | Impasse-resolved candidates validate more often than smooth-run candidates [rates equal] | Experience pipeline records | MF once records exist |
| SOAR-2 | Success vs. number of in-context lessons is non-monotone [monotone] | fixed model, K sweep | M |
| SOAR-3 | Parameterized replay raises coverage and counterexample rate together [coverage gain without counterexample rise] | deterministic providers for matching | MF (matching) / M (outcomes) |
| SOAR-4 / EF-2 | Externally triggered perseveration intervention lowers loop incidence without lowering success [success drops] | run logs; supervised arm | M |
| CLS-1 | ≥2-episode promotion lowers later invalidation rate [no difference] | promotion simulation on store history | MF |
| CLS-3 / BR-1 | Read-time dependency recheck catches 100% of injected stale premises with no false positives [any miss] | synthetic graph + source mutations | MF |
| BR-2 | Environment labels give correct validity after branch switches without re-validation [mismatch vs. ground truth] | synthetic repo with branches | MF |
| BR-3 | Unflagged stale prior-consistent items are acted on more than flagged ones [no difference] | stale-injection tasks | M |
| META-1 | Spontaneous `recall` calls predict relevant-thread existence (AUROC > 0.6) [AUROC ≈ 0.5] | replayed runs with oracle labels | MF on existing logs |
| META-2 | Verbalized confidence poorly predicts validation (AUROC < 0.7) [AUROC ≥ 0.7] | stored proposals + validation outcomes | MF once data exists |
| CL-1 | Validated items lose success under a model swap [no delta] | replay under two local models | M |
| CL-2 | Near-duplicate growth lowers recall@k of canonical items [no drop] | synthetic injection | MF |
| EF-1 | Updating/shifting/inhibition tags explain the majority of non-capability failures (κ ≥ 0.6) [κ low or share small] | manual tagging of failed runs | MF (human labelling) |

---

## 4. Summary table: Theory → candidate LC mechanism → falsifiable hypothesis → metric

| Theory | Candidate LC mechanism | Falsifiable hypothesis | Metric |
|---|---|---|---|
| Working memory / episodic buffer (S1–S3; L1–L4) | Bounded structured Task State + notes, placed where the model uses it; capped retrieval k | Placement and k change continuation success; extra hits beyond the first relevant one do not help | Continuation success; tokens per success; success vs. k |
| Episodic vs. semantic (S5–S8) | Bounded index over tool-result projections alongside the semantic fields | Episodic-cue recall@8 rises without precision loss on goal queries | recall@k / precision@k by cue type |
| CLS + consolidation (S9, S10) | Multi-episode, schema-aware promotion by an isolated maintainer | ≥2-episode promotion lowers later invalidation at acceptable coverage loss | Later `needs_revision`/stale rate; coverage |
| Reconsolidation (S11) | Revalidate-on-read, never rewrite-on-read | Read-time recheck catches injected stale premises that write-time validation misses | Stale-use rate under source mutation |
| ACT-R base-level (S12–S14) | Need-ranking from confirmed uses with a fitted decay | LC need statistics are power-law; the fitted term beats the current exponential boost | AIC/held-out LL; MRR; recall@k |
| ACT-R spreading / fan (S13–S14) | IDF (existing) + current-context cue sources | Context cues improve ranking over query-only IDF | MRR on context-dependent queries |
| ACT-R threshold (S13) | Abstain below calibrated τ | Fewer distraction failures, no loss on true-hit queries | False-hit rate; task success |
| ACT-R utility (S13, S14) | Beta-prior success estimate per procedure for *ordering only* | Prior-smoothed estimates order procedures better than raw counts at n<5 | Rank correlation with held-out outcomes |
| Soar impasse + chunking (S18–S19, S27) | Candidate extraction triggered by check fail→pass; conditions = framework-observed dependencies | Impasse-resolved candidates validate and transfer more | Validation rate; successful-application rate |
| Utility problem (S21, S22) | Per-item utility accounting; library budget | Success vs. #lessons is non-monotone | Success vs. K; tokens per success |
| Soar operator no-change | Perseveration detector | Intervention lowers loops without hurting success | Loop incidence; steps; success |
| GWT / GNW (S24–S26) | Error-/novelty-triggered retrieval instead of always-on | Same success at lower tokens, or higher repair success at equal tokens | Repair success after first failure; tokens |
| Executive functions (S28–S30) | Failure taxonomy + externally triggered supervisor | EF classes explain most non-capability failures; each has a distinct fix | κ; failure share; per-class fix effect |
| Metacognition (S31, S32; L5–L8) | External-signal monitoring; consistency-based confidence; no authority for verbal confidence | Verbal confidence AUROC < 0.7 for validation; recall-call FOK AUROC > 0.6 | AUROC; ECE |
| AGM (S33, S36) | Postulates as property tests; explicit conflicts | Revision ops satisfy success/consistency/minimal-change tests on synthetic cases | Test pass rate |
| JTMS (S34) | Pinned-version lazy dependency recheck (exists) | 100% recall/precision of invalidation under injected mutations | Invalidation recall/precision |
| ATMS (S35) | Environment labels (commit/branch, toolchain, model) | Correct validity after branch/model switch without revalidation | Correctness vs. ground truth; checks avoided |
| Knowledge conflicts (L9) | Explicit stale/contested flags in retrieved text | Flagging lowers stale-fact action rate | Stale-fact action rate |
| Continual learning (S37, S38) | Record model/version as a validity assumption; dedup/canonicalize | Model swap changes success; near-duplicates degrade recall | Success delta; recall@k vs. store size |
| CoALA (S39) | Explicit, costed retrieval/learning actions; initiator audit | Framework-extracted writes validate more than model-initiated ones | Validation rate by initiator |

---

## 5. Open questions and unverified items

1. **[UNVERIFIED] Full-text content of META-ONLY sources.** S1, S4, S8, S15–S23, S30–S37 were verified as citations (Crossref/PubMed), but their content summaries here come from standard secondary knowledge. These must be re-read before being quoted in a design doc. Specific claims to check:
   - the Eiter & Gottlob complexity class (S36);
   - the Rubin & Wenzel numbers (S17);
   - Minton's results (S22);
   - the McCloskey & Cohen paradigm (S37);
   - the SAS triggers (S30);
   - the Nelson & Narens measure list (S32);
   - the EWC loss form (S38).
2. **[UNVERIFIED] ISBN of Laird (2012)** (S20).
3. **[UNVERIFIED] Whether lost-in-the-middle persists in current (2025–2026) frontier models.** L1 used 2023 models. Any LC placement decision needs per-model measurement (WM-1).
4. **No verified source found** that tests ACT-R base-level (power-law) ranking against exponential or no decay for *LLM agent memory retrieval* on a task-success metric. Generative Agents (L10) uses exponential decay and evaluates believability only. This gap is why ACT-1/ACT-2 are proposed.
5. **No verified source found** quantifying "substrate drift" (validated agent procedures failing after a model upgrade). CL-1 is my inference.
6. **[UNVERIFIED] Which feedback Reflexion used per benchmark.** Huang et al. (L7) argue that several self-correction results relied on oracle labels. I did not check Reflexion's per-task feedback source, so do not cite Reflexion's 91% HumanEval as evidence of *intrinsic* self-improvement.
7. **[UNVERIFIED] Whether LC already detects repeated identical tool calls** (perseveration). I did not search the agent loop for it; SOAR-4/EF-2 assume it does not.
8. **[UNVERIFIED] Existing LC test coverage for BR-1** (transitive invalidation under every mutation type). Only `checkCognitiveDependencies` was read.
9. **Open design question.** What is the "presentation" event for an LC base-level term: recall display, `read_thread`, citation in a passing resolution, Experience adoption? The choice decides whether ACT-R's assumptions (exogenous need) hold. Displays are endogenous to ranking.
10. **Open design question.** What time base fits code-knowledge need and staleness best: wall clock, task count, or commit count (ACT-4)?
11. **Open design question.** Can episodic-cue indexing (EP-1) satisfy LC's privacy rule against storing raw command text, e.g., by indexing error-line digests plus paths only?
12. **Reconsolidation and consolidation debates** (human replication, rival consolidation theories) and **GWT vs. rival consciousness theories** were not reviewed. Neither affects LC's mechanism choices as framed here, since only their engineering abstractions were used.
