<script setup lang="ts">
import { computed, ref } from 'vue'
import { withBase } from 'vitepress'

import imgExecution from '../../../assets/architecture/agent-execution-flow.png'
import imgSystem from '../../../assets/architecture/system-architecture.png'
import imgDualPlane from '../../../assets/architecture/workflow-cognitive-dual-plane.png'
import imgPersistence from '../../../assets/architecture/persistence-data-flow.png'

const props = defineProps<{
  locale: 'en' | 'zh'
}>()

const isZh = computed(() => props.locale === 'zh')
const p = (route: string) => withBase(isZh.value ? `/zh${route}` : route)
const enOnly = (route: string) => withBase(route)

interface DiagramTab {
  id: string
  label: string
  question: string
  img: string
  alt: string
  caption: string
  docHref: string
  docLabel: string
}

const activeTab = ref(0)
const zoomDialog = ref<HTMLDialogElement | null>(null)
const zoomedDiagram = ref<{ title: string; img: string; alt: string } | null>(null)

const diagrams = computed<DiagramTab[]>(() =>
  isZh.value
    ? [
        {
          id: 'execution',
          label: '1 · 单轮执行与门禁闭环',
          question: '从用户 Goal / 委托工单到通过验证合流，一次执行到底经历了什么？',
          img: imgExecution,
          alt: 'LumenCortex Agent 执行流程与验证门禁全景图',
          caption:
            '加载 Session / ContextEpoch / 围栏 → 候选级确定性投影 (send.go) → 单事务请求信封准入 (envelope.go) → Provider 流式输出（展示思考严格落入 reasoning_text，永不回填上下文）→ 沙箱工具与 CAS 编辑 → Guard + Acceptance 检查 → 锚定答复或 CAS 交付引用。',
          docHref: p('/architecture/execution-flow'),
          docLabel: '阅读 Agent 执行流程规范 →',
        },
        {
          id: 'topology',
          label: '2 · 系统总体拓扑',
          question: 'Desktop、lcx 守护进程、Agent Harness、Cognitive Core 与外部 ACP 引擎如何分层协作？',
          img: imgSystem,
          alt: 'LumenCortex 系统总体架构图',
          caption:
            'Go 是唯一正式生产 Runtime：Wails Desktop 严格经外部托管的 lcx UDS 守护进程通信（DT-08，0 coreCalls，Host API 1.25），Core 统一执掌会话、权限、工作树、认知图谱与可验证委托。',
          docHref: p('/architecture/system-overview'),
          docLabel: '阅读系统总体介绍 →',
        },
        {
          id: 'dual-plane',
          label: '3 · Workflow × 认知双平面',
          question: '为什么 Workflow Contract 与 Context Graph 必须正交分离，而不是混成一张图？',
          img: imgDualPlane,
          alt: 'Workflow 与 Cognitive Graph 双控制平面图',
          caption:
            'Workflow 决定“当前阶段允许做什么、哪些证据满足放行”（确定性运行时约束）；Cognitive Graph 决定“过去观察并验证了什么、当前应关注什么”（有界注意力召回）。记忆不能越权覆盖工具边界。',
          docHref: p('/reference/workflow-contract'),
          docLabel: '阅读 Workflow Contract 规范 →',
        },
        {
          id: 'persistence',
          label: '4 · 持久化与崩溃恢复 (0001–0056)',
          question: '进程重启或崩溃后哪些状态持久保留？未完成运行如何保证绝不伪装成成功？',
          img: imgPersistence,
          alt: 'LumenCortex SQLite WAL 与工作树持久化数据流图',
          caption:
            'SQLite WAL（Schema 0001–0056，无 fts5 依赖）持久保存 sessions (context_base_seq)、request_envelopes、source_fences、bot_work_orders / dispatch_tickets / bot_roster_seats 与 cognition_*，配合受管 Git Worktree 与 CAS 交付引用。',
          docHref: p('/reference/data-model'),
          docLabel: '阅读数据模型与迁移契约 →',
        },
      ]
    : [
        {
          id: 'execution',
          label: '1 · End-to-End Turn & Gate Flow',
          question: 'What actually happens from a Goal or Dispatch Ticket to a verified answer or CAS delivery ref?',
          img: imgExecution,
          alt: 'LumenCortex agent execution and verification gate flow diagram',
          caption:
            'Load Session, ContextEpoch (context_base_seq) & source fences → deterministic candidate projection (send.go) → transactional envelope admission (envelope.go) → provider stream (display thoughts isolated in reasoning_text) → sandboxed tools & CAS edits → Guard + Acceptance checks → anchored commit or CAS delivery ref.',
          docHref: p('/architecture/execution-flow'),
          docLabel: 'Read Execution Flow →',
        },
        {
          id: 'topology',
          label: '2 · System Topology',
          question: 'How do Desktop, the lcx UDS daemon, Agent Harness, Cognitive Core, and ACP harnesses fit together?',
          img: imgSystem,
          alt: 'LumenCortex system architecture topology diagram',
          caption:
            'Go is the sole production runtime. Wails Desktop talks exclusively to the externally managed lcx UDS daemon (DT-08, 0 coreCalls, Host API 1.25), while Core owns execution, worktrees, cognitive graph storage, and verifiable delegation.',
          docHref: p('/architecture/system-overview'),
          docLabel: 'Read System Overview →',
        },
        {
          id: 'dual-plane',
          label: '3 · Workflow × Cognitive Dual Plane',
          question: 'Why are Workflow Contract and Context Graph kept strictly orthogonal instead of merged?',
          img: imgDualPlane,
          alt: 'Workflow and Cognitive Graph dual control plane diagram',
          caption:
            'Workflow governs deterministic task legality, allowed tools, and completion gates; Cognition governs provenance-backed recall and Experience macros. Memory informs execution but can never override a Workflow gate.',
          docHref: p('/reference/workflow-contract'),
          docLabel: 'Read Workflow Contract →',
        },
        {
          id: 'persistence',
          label: '4 · Persistence & Recovery (0001–0056)',
          question: 'What survives crashes/restarts, and how do incomplete runs fail closed?',
          img: imgPersistence,
          alt: 'LumenCortex SQLite WAL and Git worktree persistence data flow',
          caption:
            'SQLite WAL (schema 0001–0056, built without fts5) persists sessions, request_envelopes, source_fences, bot_work_orders / dispatch_tickets / bot_roster_seats, and cognition_*, paired with managed Git worktrees and local CAS delivery refs.',
          docHref: p('/reference/data-model'),
          docLabel: 'Read Data Model →',
        },
      ]
)

function onTabKeydown(event: KeyboardEvent) {
  const count = diagrams.value.length
  let next = activeTab.value
  if (event.key === 'ArrowRight') next = (activeTab.value + 1) % count
  else if (event.key === 'ArrowLeft') next = (activeTab.value - 1 + count) % count
  else if (event.key === 'Home') next = 0
  else if (event.key === 'End') next = count - 1
  else return
  event.preventDefault()
  activeTab.value = next
  const btn = document.getElementById(`lc-tab-${diagrams.value[next].id}`)
  btn?.focus()
}

function openZoom(tab: DiagramTab) {
  zoomedDiagram.value = { title: tab.label, img: tab.img, alt: tab.alt }
  zoomDialog.value?.showModal()
}

function closeZoom() {
  zoomDialog.value?.close()
}

function onDialogClick(event: MouseEvent) {
  if (event.target === zoomDialog.value) {
    closeZoom()
  }
}

const planes = computed(() =>
  isZh.value
    ? [
        {
          badge: 'Workflow 控制平面 · 靛蓝',
          tone: 'workflow',
          title: '什么操作合法、什么证据算数？',
          body: '确定性状态机（Facts、Actions、Routes、Gates）约束每一步可用工具与放行判据。模型只能提议行动，Guard 与 Acceptance 沙箱检查（Seatbelt / bwrap）和 CAS 交付门禁（ADR-0030）掌握最终裁决权。',
          href: p('/reference/workflow-contract'),
          cta: 'Workflow 与交付契约',
        },
        {
          badge: 'Cognitive 认知平面 · 青色',
          tone: 'cognitive',
          title: '记住了什么证据、本轮该投射多少上下文？',
          body: '持久化认知图谱记录来源、适用范围、时间态与受验经验（Verified Experience）；候选级上下文投影（ADR-0024）、ContextEpoch（context_base_seq）与 AnchorFold（ADR-0027）让长任务模型输入始终有界且缓存友好。',
          href: p('/cognitive-core/'),
          cta: 'Cognitive Core 与上下文投影',
        },
        {
          badge: 'Execution & Host 执行平面 · 翠绿/橙',
          tone: 'execution',
          title: '谁真正读写代码、隔离进程与守护边界？',
          body: '纯 Go runtime.Engine 由 lcx 守护进程托管（Host API 1.25）；集成带修订号 CAS 的编辑引擎、受管 Shell、LSP、MCP、DAP 调试、持久化 Python/JS Eval、展示思考严格隔离及外部 ACP 引擎（OMP / Antigravity / OpenCode）。',
          href: p('/harness/'),
          cta: 'Agent Harness 与 Host 边界',
        },
      ]
    : [
        {
          badge: 'Workflow Plane · Indigo',
          tone: 'workflow',
          title: 'What is legal next, and what proves completion?',
          body: 'Deterministic runtime state (Facts, Actions, Routes, Human/Condition Gates) restricts per-step tool authority. Sandboxed Guard & Acceptance checks (Seatbelt / bwrap) and CAS delivery gates (ADR-0030) decide progress—never model self-assertion.',
          href: p('/reference/workflow-contract'),
          cta: 'Workflow & Delivery Gates',
        },
        {
          badge: 'Cognitive Plane · Cyan',
          tone: 'cognitive',
          title: 'What grounded evidence fits this turn’s budget?',
          body: 'Durable cognition_nodes track Scope, Time, Evidence provenance, and Verified Experience macros, while candidate-specific projection (ADR-0024), ContextEpoch (context_base_seq), and AnchorFold (ADR-0027) keep every LLM window finite.',
          href: p('/cognitive-core/'),
          cta: 'Cognitive Core & Context Space',
        },
        {
          badge: 'Execution & Host Plane · Emerald / Amber',
          tone: 'execution',
          title: 'Where do tools, edits, and process isolation run?',
          body: 'Pure Go runtime.Engine served by the lcx UDS daemon (Host API 1.25, DT-08 0 coreCalls from Wails Desktop): revision-CAS editing, Go AST, LSP, MCP, DAP debugging, Python/JS Eval kernels, display-thought isolation, and external ACP executors.',
          href: p('/harness/'),
          cta: 'Agent Harness & Host Boundary',
        },
      ]
)

const pipelineSteps = computed(() =>
  isZh.value
    ? [
        { num: '01', name: 'Goal / 工单准入', detail: '绑定工作区信任、Session Worktree 租约与委托预算额度', href: p('/adr/0030-verifiable-delegation-seats-and-merge-gates') },
        { num: '02', name: 'ContextEpoch 投影', detail: '按候选模型窗口预算计算确定性前缀、状态锚点与折叠区间', href: p('/adr/0024-candidate-context-projection-and-budget-guards') },
        { num: '03', name: '信封单事务准入', detail: '原子核验 source_fences、写入 request_envelopes 与暂存尾行', href: p('/reference/data-model') },
        { num: '04', name: '流式推理与思考隔离', detail: '可见思考仅存 reasoning_text 供历史审阅，绝不回流模型上下文', href: p('/reference/go-provider') },
        { num: '05', name: '受控工具与 CAS 编辑', detail: '执行 Hashline/AST 编辑、受管 Shell、LSP、MCP、DAP 或 Eval', href: p('/reference/agent-runtime') },
        { num: '06', name: '门禁验证与 CAS 合流', detail: '隔离索引执行 Guard + Acceptance 检查，产出本地交付引用并结算经验', href: p('/operations/validation') },
      ]
    : [
        { num: '01', name: 'Goal / Ticket Admission', detail: 'Bind workspace trust, session worktree lease, and delegated quota ceilings', href: p('/adr/0030-verifiable-delegation-seats-and-merge-gates') },
        { num: '02', name: 'ContextEpoch Projection', detail: 'Compute candidate-specific prefix, state anchor, and AnchorFold window', href: p('/adr/0024-candidate-context-projection-and-budget-guards') },
        { num: '03', name: 'Transactional Envelope', detail: 'Atomically check source_fences and commit request_envelopes + staged tail', href: p('/reference/data-model') },
        { num: '04', name: 'Stream & Thought Isolation', detail: 'Visible thoughts write only to reasoning_text—never re-fed into prompts', href: p('/reference/go-provider') },
        { num: '05', name: 'Guarded Tools & CAS Edits', detail: 'Run revision-CAS / Go AST edits, managed shell, LSP, MCP, DAP, or Eval', href: p('/reference/agent-runtime') },
        { num: '06', name: 'Gate Proof & CAS Delivery', detail: 'Verify isolated commit with Guard + Acceptance checks before ref publication', href: p('/operations/validation') },
      ]
)

const tracks = computed(() =>
  isZh.value
    ? [
        {
          step: '路径 A · 5 分钟上手与日常配置',
          title: '安装、Provider 角色链与外部 ACP',
          desc: '从安装独立 lcx CLI 或启动 Desktop，到配置 lumencortex.yaml、提示词缓存、远程 MCP 与 OMP/Antigravity/OpenCode 协作。',
          links: [
            { text: '快速开始（CLI / ACP / Desktop）', href: p('/getting-started') },
            { text: 'Go Provider、角色链与推理强度', href: p('/reference/go-provider') },
            { text: 'Plugin 与远程 MCP 配置模板', href: p('/reference/plugins-mcp-templates') },
            { text: '受测完整 YAML 配置示例', href: enOnly('/configuration-example') },
          ],
        },
        {
          step: '路径 B · 运行时与执行框架契约',
          title: '深入 Harness、Host 边界与安全模型',
          desc: '掌握单次 Run 生命周期、事件流契约、生命周期 Hook、工作区信任边界、Linux UID Broker 以及 DAP/Eval 子系统。',
          links: [
            { text: 'Agent Runtime 核心规范', href: p('/reference/agent-runtime') },
            { text: 'Host 边界与 UDS 守护进程 (1.25)', href: p('/reference/host-boundary') },
            { text: '安全、信任与工作区隔离', href: p('/reference/security-and-trust') },
            { text: 'Agent Hub、DAP 调试器与持久化 Eval', href: p('/reference/agent-hub') },
          ],
        },
        {
          step: '路径 C · 上下文空间与认知核心',
          title: '有界上下文数学模型与设计推演',
          desc: '查阅闭式预算守卫公式、Attention Light 检索排序、受验经验闭环，以及包含反例证伪轨迹的开放设计推理语料。',
          links: [
            { text: 'Cognitive Core v1.0 架构与 API', href: p('/cognitive-core/') },
            { text: 'ADR-0024 候选级上下文投影与预算守卫', href: p('/adr/0024-candidate-context-projection-and-budget-guards') },
            { text: 'ADR-0030 可验证工程交付与多槽协作', href: p('/adr/0030-verifiable-delegation-seats-and-merge-gates') },
            { text: '设计推理语料 DR-0001（含二次证伪）', href: p('/design-reasoning/0001-bot-harness-swarm-continuum') },
          ],
        },
        {
          step: '路径 D · 实证核验与诚实工程边界',
          title: '源码证据映射、验证矩阵与已知限制',
          desc: '不把设计图当作发布证明：逐项核对每条架构宣称对应的 Go 源码包、测试回执与尚未宣称的平台门禁。',
          links: [
            { text: 'Go 运行时源码与测试证据索引 (EN)', href: enOnly('/operations/go-runtime-evidence') },
            { text: 'Slice A–E 与分层验证记录', href: p('/operations/validation') },
            { text: '独立运行就绪度与明确限制', href: p('/operations/standalone-readiness') },
            { text: '6 层文档完整总目录', href: p('/catalog') },
          ],
        },
      ]
    : [
        {
          step: 'Track A · 5-Minute Setup & Operations',
          title: 'Install lcx, Configure Providers & ACP',
          desc: 'Install the standalone CLI or run Desktop, wire lumencortex.yaml role chains and prompt caching, and attach MCP or external ACP harnesses.',
          links: [
            { text: 'Quickstart (CLI, ACP & Desktop)', href: p('/getting-started') },
            { text: 'Go Provider, Role Chains & Effort', href: p('/reference/go-provider') },
            { text: 'Plugins & MCP Server Templates', href: p('/reference/plugins-mcp-templates') },
            { text: 'Validated YAML Configuration Example', href: enOnly('/configuration-example') },
          ],
        },
        {
          step: 'Track B · Runtime & Harness Contracts',
          title: 'Master the Loop, Host API & Sandboxes',
          desc: 'Trace run supervision, event streams, lifecycle hooks, workspace trust rules, Linux Bubblewrap/UID Broker isolation, DAP, and Eval.',
          links: [
            { text: 'Agent Runtime Specification', href: p('/reference/agent-runtime') },
            { text: 'Host Boundary & UDS Daemon (v1.25)', href: p('/reference/host-boundary') },
            { text: 'Security, Trust & Linux Broker', href: p('/reference/security-and-trust') },
            { text: 'Agent Hub, DAP Debugger & Persistent Eval', href: p('/reference/agent-hub') },
          ],
        },
        {
          step: 'Track C · Context Space & Cognitive Core',
          title: 'Bounded-Context Equations & Causal ADRs',
          desc: 'Inspect closed-form budget equations, Attention Light ranking, Verified Experience lifecycle, and falsification-driven design reasoning.',
          links: [
            { text: 'Cognitive Core v1.0 Architecture & API', href: p('/cognitive-core/') },
            { text: 'ADR-0024 Candidate Context Projection', href: p('/adr/0024-candidate-context-projection-and-budget-guards') },
            { text: 'ADR-0030 Verifiable Delegation & Merge Gates', href: p('/adr/0030-verifiable-delegation-seats-and-merge-gates') },
            { text: 'Design Reasoning DR-0001 (Falsification Trace)', href: p('/design-reasoning/0001-bot-harness-swarm-continuum') },
          ],
        },
        {
          step: 'Track D · Verification & Honest Limits',
          title: 'Code Anchors, Test Receipts & Scope Boundaries',
          desc: 'Separate verified Go behavior from unmerged/platform gates with direct source-to-test mappings and explicit non-claims.',
          links: [
            { text: 'Go Runtime Source & Test Evidence Map', href: enOnly('/operations/go-runtime-evidence') },
            { text: 'Validation Status (Slices A–E)', href: p('/operations/validation') },
            { text: 'Standalone Readiness & Explicit Limits', href: p('/operations/standalone-readiness') },
            { text: 'Full 6-Layer Documentation Catalog', href: p('/catalog') },
          ],
        },
      ]
)
</script>

<template>
  <div class="lc-portal">
    <!-- Hero -->
    <section class="lc-hero" aria-labelledby="lc-hero-title">
      <div class="lc-hero-top">
        <img :src="withBase('/logo.svg')" alt="" width="54" height="54" class="lc-hero-logo" />
        <span class="lc-kicker">
          {{ isZh ? '纯 Go 生产运行时 · Wails 原生工作台 · 有界上下文认知架构' : 'Pure Go Runtime · Wails Desktop Host · Bounded-Context Cognitive Harness' }}
        </span>
      </div>

      <h1 id="lc-hero-title" class="lc-hero-title">
        LumenCortex
      </h1>

      <p class="lc-hero-lead">
        <template v-if="isZh">
          面向长周期软件工程的认知型编程 Agent 系统。<strong>大模型不直接拥有持久真相</strong>——它在确定性 Workflow 门禁与来源围栏约束下，对经过预算核准的有限证据子集执行临时计算。
        </template>
        <template v-else>
          A cognitive coding-agent system built for long-horizon software engineering. <strong>The LLM never owns durable truth</strong>—it performs bounded computation over provenance-checked evidence under deterministic Workflow and delivery gates.
        </template>
      </p>

      <ul class="lc-baseline-strip" role="list" :aria-label="isZh ? '当前主干工程基线' : 'Current mainline engineering baseline'">
        <li><strong>Core</strong> <code>0.4.1-preview</code> (Go 1.25)</li>
        <li><strong>Host API</strong> <code>1.25</code> / Wire <code>1.0</code></li>
        <li><strong>Desktop</strong> <code>DT-08</code> (<code>0 coreCalls</code> via UDS)</li>
        <li><strong>SQLite WAL</strong> <code>0001–0056</code></li>
      </ul>

      <div class="lc-hero-actions">
        <a class="lc-btn lc-btn-primary" :href="p('/getting-started')">
          {{ isZh ? '5 分钟快速开始' : 'Get Started in 5 Minutes' }}
        </a>
        <a class="lc-btn lc-btn-secondary" :href="p('/architecture/architecture-diagrams')">
          {{ isZh ? '全景架构图解' : 'Architecture Visuals' }}
        </a>
        <a class="lc-btn lc-btn-ghost" :href="enOnly('/operations/go-runtime-evidence')">
          {{ isZh ? 'Go 源码与测试证据映射' : 'Go Runtime Evidence Map' }}
        </a>
      </div>
    </section>

    <!-- Section 1: 60-Second Mental Model (Three Orthogonal State Planes) -->
    <section class="lc-section" aria-labelledby="lc-planes-heading">
      <header class="lc-section-header">
        <h2 id="lc-planes-heading">
          {{ isZh ? '一分钟核心心智模型：三个正交状态平面' : '60-Second Mental Model: Three Orthogonal State Planes' }}
        </h2>
        <p>
          {{
            isZh
              ? 'LumenCortex 拒绝把“工作流合法性”“持久化记忆”与“工具进程执行”揉成不透明的提示词循环，而是拆分为职责严格正交的三个平面：'
              : 'Instead of collapsing task legality, long-term memory, and tool execution into an opaque prompt loop, LumenCortex separates three strictly orthogonal planes:'
          }}
        </p>
      </header>

      <div class="lc-planes-grid">
        <article v-for="plane in planes" :key="plane.badge" class="lc-card lc-plane-card" :data-tone="plane.tone">
          <header>
            <span class="lc-plane-tag">{{ plane.badge }}</span>
            <h3>
              <a class="lc-card-link" :href="plane.href">{{ plane.title }}</a>
            </h3>
          </header>
          <p>{{ plane.body }}</p>
          <footer>
            <span class="lc-card-cta" aria-hidden="true">{{ plane.cta }} →</span>
          </footer>
        </article>
      </div>

      <!-- 6-Stage End-to-End Turn Pipeline -->
      <div class="lc-pipeline-box">
        <h3 class="lc-pipeline-title">
          {{ isZh ? '单轮闭环不变量（点击任一阶段直达规范）' : 'End-to-End Turn Invariant (Click any stage for its contract)' }}
        </h3>
        <ol class="lc-pipeline-grid" role="list">
          <li v-for="st in pipelineSteps" :key="st.num" class="lc-pipeline-step">
            <a :href="st.href" class="lc-pipeline-link">
              <span class="lc-step-num">{{ st.num }}</span>
              <strong>{{ st.name }}</strong>
              <span>{{ st.detail }}</span>
            </a>
          </li>
        </ol>
      </div>
    </section>

    <!-- Section 2: Interactive 4-Diagram Architecture Explorer -->
    <section class="lc-section" aria-labelledby="lc-diagrams-heading">
      <header class="lc-section-header">
        <h2 id="lc-diagrams-heading">
          {{ isZh ? '交互式架构与执行流全景（2027-01-02 基线）' : 'Interactive Architecture & Execution Explorer (2027-01-02 Baseline)' }}
        </h2>
        <p>
          {{
            isZh
              ? '切换下方四张核心视图理解端到端数据流；点击图片可打开 3136px 高清全屏视图，灰色虚线明确标注尚未宣称的计划项。'
              : 'Switch across the four canonical architecture views below. Click any diagram to inspect the full 3136px asset; dashed gray nodes explicitly mark planned capabilities.'
          }}
        </p>
      </header>

      <div class="lc-explorer">
        <div
          class="lc-tablist"
          role="tablist"
          :aria-label="isZh ? '核心架构视图切换' : 'Core architecture views'"
          @keydown="onTabKeydown"
        >
          <button
            v-for="(tab, idx) in diagrams"
            :id="`lc-tab-${tab.id}`"
            :key="tab.id"
            type="button"
            role="tab"
            class="lc-tab"
            :aria-selected="activeTab === idx"
            :aria-controls="`lc-panel-${tab.id}`"
            :tabindex="activeTab === idx ? 0 : -1"
            @click="activeTab = idx"
          >
            {{ tab.label }}
          </button>
        </div>

        <div
          v-for="(tab, idx) in diagrams"
          :id="`lc-panel-${tab.id}`"
          :key="tab.id"
          role="tabpanel"
          :aria-labelledby="`lc-tab-${tab.id}`"
          :hidden="activeTab !== idx"
          class="lc-tabpanel"
        >
          <div class="lc-tabpanel-head">
            <p class="lc-tabpanel-question">{{ tab.question }}</p>
            <div class="lc-tabpanel-actions">
              <button type="button" class="lc-zoom-btn" @click="openZoom(tab)">
                {{ isZh ? '放大查看高清原图' : 'Zoom Full-Res Diagram' }}
              </button>
              <a :href="tab.docHref" class="lc-panel-doclink">{{ tab.docLabel }}</a>
            </div>
          </div>

          <figure class="lc-diagram-figure">
            <button
              type="button"
              class="lc-diagram-imgbtn"
              :aria-label="isZh ? `放大查看：${tab.alt}` : `Zoom diagram: ${tab.alt}`"
              @click="openZoom(tab)"
            >
              <img :src="tab.img" :alt="tab.alt" loading="lazy" decoding="async" />
            </button>
            <figcaption>{{ tab.caption }}</figcaption>
          </figure>
        </div>
      </div>
    </section>

    <!-- Section 3: Guided Reading Tracks -->
    <section class="lc-section" aria-labelledby="lc-tracks-heading">
      <header class="lc-section-header">
        <h2 id="lc-tracks-heading">
          {{ isZh ? '按角色演进的阅读路径' : 'Guided Reading Tracks by Role' }}
        </h2>
        <p>
          {{
            isZh
              ? '所有页面均直接编译自 docs/ 权威双语 Markdown 源文件（排除历史阶段报告与对话归档噪音）。'
              : 'Every page compiles directly from canonical bilingual Markdown in docs/, keeping historical audit and chat archives out of your way.'
          }}
        </p>
      </header>

      <div class="lc-tracks-grid">
        <article v-for="tr in tracks" :key="tr.step" class="lc-card lc-track-card">
          <header>
            <span class="lc-track-step">{{ tr.step }}</span>
            <h3>{{ tr.title }}</h3>
          </header>
          <p>{{ tr.desc }}</p>
          <ul class="lc-track-links" role="list">
            <li v-for="lk in tr.links" :key="lk.href + lk.text">
              <a :href="lk.href">{{ lk.text }}</a>
            </li>
          </ul>
        </article>
      </div>
    </section>

    <!-- Native <dialog> Lightbox -->
    <dialog ref="zoomDialog" class="lc-lightbox" aria-labelledby="lc-zoom-title" @click="onDialogClick">
      <div class="lc-lightbox-bar">
        <p id="lc-zoom-title" class="lc-lightbox-title">{{ zoomedDiagram?.title }}</p>
        <button type="button" class="lc-lightbox-close" @click="closeZoom">
          {{ isZh ? '关闭 (Esc)' : 'Close (Esc)' }}
        </button>
      </div>
      <div v-if="zoomedDiagram" class="lc-lightbox-body">
        <img :src="zoomedDiagram.img" :alt="zoomedDiagram.alt" />
      </div>
    </dialog>
  </div>
</template>

<style scoped>
.lc-portal {
  max-width: 1240px;
  margin: 0 auto;
  padding: 2rem 1.5rem 4.5rem;
}

.lc-hero {
  padding: 2.25rem 0 2.5rem;
  border-bottom: 1px solid var(--lc-border-subtle);
}

.lc-hero-top {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 0.85rem;
  margin-bottom: 1rem;
}

.lc-hero-logo {
  display: block;
  width: 52px;
  height: auto;
}

.lc-kicker {
  display: inline-flex;
  align-items: center;
  padding: 0.28rem 0.75rem;
  border-radius: 999px;
  font-size: 0.78rem;
  font-weight: 600;
  letter-spacing: 0.01em;
  background: var(--vp-c-brand-soft);
  color: var(--vp-c-brand-1);
  border: 1px solid rgba(2, 132, 199, 0.24);
}

.lc-hero-title {
  margin: 0 0 0.85rem;
  font-size: clamp(2.25rem, 4.4vw, 3.35rem);
  font-weight: 800;
  line-height: 1.1;
  letter-spacing: -0.025em;
  color: var(--lc-text-primary);
  border: 0;
  padding: 0;
}

.lc-hero-lead {
  margin: 0 0 1.4rem;
  max-width: 820px;
  font-size: clamp(1.02rem, 1.4vw, 1.16rem);
  line-height: 1.68;
  color: var(--lc-text-secondary);
}

.lc-hero-lead strong {
  color: var(--lc-text-primary);
}

.lc-baseline-strip {
  display: flex;
  flex-wrap: wrap;
  gap: 0.55rem 0.75rem;
  list-style: none;
  padding: 0;
  margin: 0 0 1.65rem;
}

.lc-baseline-strip li {
  display: inline-flex;
  align-items: center;
  gap: 0.38rem;
  padding: 0.3rem 0.68rem;
  border-radius: 6px;
  background: var(--lc-surface-elevated);
  border: 1px solid var(--lc-border-subtle);
  font-size: 0.8rem;
  color: var(--lc-text-secondary);
}

.lc-baseline-strip code {
  font-size: 0.78rem;
  font-weight: 600;
  color: var(--vp-c-brand-1);
  background: transparent;
  padding: 0;
}

.lc-hero-actions {
  display: flex;
  flex-wrap: wrap;
  gap: 0.75rem;
}

.lc-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-block-size: 42px;
  padding: 0.55rem 1.15rem;
  border-radius: 8px;
  font-size: 0.92rem;
  font-weight: 600;
  text-decoration: none !important;
  transition: border-color 140ms ease, background-color 140ms ease, color 140ms ease;
}

.lc-btn-primary {
  background: var(--vp-c-brand-1);
  color: #ffffff !important;
  border: 1px solid transparent;
}

html.dark .lc-btn-primary {
  color: #081120 !important;
}

.lc-btn-primary:hover {
  background: var(--vp-c-brand-2);
}

.lc-btn-secondary {
  background: var(--lc-surface-card);
  color: var(--lc-text-primary) !important;
  border: 1px solid var(--lc-border-strong);
}

.lc-btn-secondary:hover {
  border-color: var(--vp-c-brand-1);
  color: var(--vp-c-brand-1) !important;
}

.lc-btn-ghost {
  background: transparent;
  color: var(--vp-c-brand-1) !important;
  border: 1px solid var(--lc-border-subtle);
}

.lc-btn-ghost:hover {
  background: var(--vp-c-brand-soft);
  border-color: var(--vp-c-brand-1);
}

/* Sections */
.lc-section {
  padding-top: 2.75rem;
}

.lc-section-header {
  margin-bottom: 1.4rem;
}

.lc-section-header h2 {
  margin: 0 0 0.45rem;
  padding: 0;
  border: 0;
  font-size: clamp(1.35rem, 2.2vw, 1.72rem);
  font-weight: 750;
  letter-spacing: -0.015em;
  color: var(--lc-text-primary);
}

.lc-section-header p {
  margin: 0;
  max-width: 820px;
  font-size: 0.96rem;
  line-height: 1.62;
  color: var(--lc-text-muted);
}

/* Cards (Modern Web Guidance <article> + stretched .lc-card-link) */
.lc-planes-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(290px, 1fr));
  gap: 1rem;
}

.lc-card {
  position: relative;
  display: flex;
  flex-direction: column;
  justify-content: space-between;
  padding: 1.25rem 1.3rem;
  border-radius: 12px;
  border: 1px solid var(--lc-border-subtle);
  background: var(--lc-surface-card);
  container-type: inline-size;
  transition: border-color 150ms ease, box-shadow 150ms ease;
}

.lc-plane-card[data-tone="workflow"] {
  border-top: 3px solid var(--lc-plane-workflow);
}
.lc-plane-card[data-tone="cognitive"] {
  border-top: 3px solid var(--lc-plane-cognitive);
}
.lc-plane-card[data-tone="execution"] {
  border-top: 3px solid var(--lc-plane-execution);
}

.lc-card header h3 {
  margin: 0.45rem 0 0.55rem;
  font-size: 1.08rem;
  font-weight: 700;
  line-height: 1.35;
  color: var(--lc-text-primary);
}

.lc-card > p {
  margin: 0 0 1rem;
  font-size: 0.9rem;
  line-height: 1.62;
  color: var(--lc-text-secondary);
  flex-grow: 1;
}

.lc-plane-tag,
.lc-track-step {
  display: inline-block;
  font-size: 0.74rem;
  font-weight: 700;
  letter-spacing: 0.03em;
  text-transform: uppercase;
  color: var(--lc-text-muted);
}

.lc-plane-card[data-tone="workflow"] .lc-plane-tag { color: var(--lc-plane-workflow); }
.lc-plane-card[data-tone="cognitive"] .lc-plane-tag { color: var(--lc-plane-cognitive); }
.lc-plane-card[data-tone="execution"] .lc-plane-tag { color: var(--lc-plane-execution); }

.lc-card-link {
  color: inherit !important;
  text-decoration: none !important;
}

.lc-card-link::after {
  content: "";
  position: absolute;
  inset: 0;
  border-radius: 12px;
}

.lc-card-link:focus-visible {
  outline: none;
}

.lc-card:has(.lc-card-link:focus-visible) {
  outline: 2px solid var(--vp-c-brand-1);
  outline-offset: 2px;
}

.lc-card:has(.lc-card-link:hover) {
  border-color: var(--vp-c-brand-1);
  box-shadow: 0 8px 24px rgba(2, 132, 199, 0.1);
}

.lc-card-cta {
  font-size: 0.84rem;
  font-weight: 600;
  color: var(--vp-c-brand-1);
}

/* 6-Stage Turn Pipeline */
.lc-pipeline-box {
  margin-top: 1.25rem;
  padding: 1.15rem 1.25rem;
  border-radius: 12px;
  border: 1px solid var(--lc-border-subtle);
  background: var(--lc-surface-elevated);
}

.lc-pipeline-title {
  margin: 0 0 0.85rem;
  font-size: 0.86rem;
  font-weight: 700;
  letter-spacing: 0.02em;
  text-transform: uppercase;
  color: var(--lc-text-muted);
}

.lc-pipeline-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(180px, 1fr));
  gap: 0.65rem;
  list-style: none;
  margin: 0;
  padding: 0;
}

.lc-pipeline-link {
  display: flex;
  flex-direction: column;
  gap: 0.22rem;
  height: 100%;
  padding: 0.7rem 0.8rem;
  border-radius: 8px;
  border: 1px solid var(--lc-border-subtle);
  background: var(--lc-surface-card);
  text-decoration: none !important;
  transition: border-color 140ms ease;
}

.lc-pipeline-link:hover {
  border-color: var(--vp-c-brand-1);
}

.lc-step-num {
  font-family: var(--vp-font-family-mono);
  font-size: 0.72rem;
  font-weight: 700;
  color: var(--vp-c-brand-1);
}

.lc-pipeline-link strong {
  font-size: 0.86rem;
  color: var(--lc-text-primary);
}

.lc-pipeline-link span:last-child {
  font-size: 0.77rem;
  line-height: 1.45;
  color: var(--lc-text-muted);
}

/* Interactive Diagram Explorer */
.lc-explorer {
  border: 1px solid var(--lc-border-subtle);
  border-radius: 12px;
  background: var(--lc-surface-card);
  overflow: hidden;
}

.lc-tablist {
  display: flex;
  flex-wrap: wrap;
  gap: 0.35rem;
  padding: 0.55rem 0.65rem;
  background: var(--lc-surface-elevated);
  border-bottom: 1px solid var(--lc-border-subtle);
}

.lc-tab {
  min-block-size: 36px;
  padding: 0.42rem 0.85rem;
  border-radius: 7px;
  border: 1px solid transparent;
  background: transparent;
  color: var(--lc-text-secondary);
  font-size: 0.84rem;
  font-weight: 600;
  cursor: pointer;
}

.lc-tab:hover {
  color: var(--lc-text-primary);
  background: var(--lc-surface-card);
}

.lc-tab[aria-selected="true"] {
  background: var(--lc-surface-card);
  color: var(--vp-c-brand-1);
  border-color: var(--lc-border-strong);
  box-shadow: 0 1px 3px rgba(0, 0, 0, 0.06);
}

.lc-tabpanel {
  padding: 1.15rem 1.25rem 1.35rem;
}

.lc-tabpanel-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 0.75rem;
  margin-bottom: 0.95rem;
}

.lc-tabpanel-question {
  margin: 0;
  font-size: 0.96rem;
  font-weight: 650;
  color: var(--lc-text-primary);
}

.lc-tabpanel-actions {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 0.75rem;
}

.lc-zoom-btn {
  min-block-size: 32px;
  padding: 0.3rem 0.75rem;
  border-radius: 6px;
  border: 1px solid var(--lc-border-strong);
  background: var(--lc-surface-elevated);
  color: var(--lc-text-primary);
  font-size: 0.8rem;
  font-weight: 600;
  cursor: pointer;
}

.lc-zoom-btn:hover {
  border-color: var(--vp-c-brand-1);
  color: var(--vp-c-brand-1);
}

.lc-panel-doclink {
  font-size: 0.85rem;
  font-weight: 600;
  color: var(--vp-c-brand-1);
  text-decoration: none;
  min-block-size: 28px;
  display: inline-flex;
  align-items: center;
}

.lc-panel-doclink:hover {
  text-decoration: underline;
}

.lc-diagram-figure {
  margin: 0;
}

.lc-diagram-imgbtn {
  display: block;
  width: 100%;
  padding: 0.5rem;
  border-radius: 10px;
  border: 1px solid var(--lc-border-subtle);
  background: #ffffff;
  cursor: zoom-in;
}

.lc-diagram-imgbtn:hover {
  border-color: var(--vp-c-brand-1);
}

.lc-diagram-imgbtn img {
  display: block;
  width: 100%;
  height: auto;
  border-radius: 6px;
}

.lc-diagram-figure figcaption {
  margin-top: 0.75rem;
  font-size: 0.86rem;
  line-height: 1.6;
  color: var(--lc-text-muted);
}

/* Reading Tracks */
.lc-tracks-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(270px, 1fr));
  gap: 1rem;
}

.lc-track-links {
  list-style: none;
  margin: 0;
  padding: 0.75rem 0 0;
  border-top: 1px solid var(--lc-border-subtle);
  display: flex;
  flex-direction: column;
  gap: 0.42rem;
}

.lc-track-links a {
  display: inline-flex;
  align-items: center;
  min-block-size: 26px;
  font-size: 0.86rem;
  font-weight: 600;
  color: var(--vp-c-brand-1);
  text-decoration: none;
}

.lc-track-links a:hover {
  text-decoration: underline;
}
</style>
