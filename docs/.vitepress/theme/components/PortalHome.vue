<script setup lang="ts">
import { computed, ref } from 'vue'
import { withBase } from 'vitepress'

// English 2x Retina Architecture Blueprints (8)
import en01System from '../../../assets/architecture/system-architecture.png'
import en02Exec from '../../../assets/architecture/agent-execution-flow.png'
import en03Dual from '../../../assets/architecture/workflow-cognitive-dual-plane.png'
import en04Persist from '../../../assets/architecture/persistence-data-flow.png'
import en05Context from '../../../assets/architecture/context-projection-budget.png'
import en06Deleg from '../../../assets/architecture/verifiable-delegation-flow.png'
import en07Security from '../../../assets/architecture/security-trust-isolation.png'
import en08Cognitive from '../../../assets/architecture/cognitive-experience-lifecycle.png'

// Simplified Chinese 2x Retina Architecture Blueprints (8)
import zh01System from '../../../assets/architecture/system-architecture.zh-CN.png'
import zh02Exec from '../../../assets/architecture/agent-execution-flow.zh-CN.png'
import zh03Dual from '../../../assets/architecture/workflow-cognitive-dual-plane.zh-CN.png'
import zh04Persist from '../../../assets/architecture/persistence-data-flow.zh-CN.png'
import zh05Context from '../../../assets/architecture/context-projection-budget.zh-CN.png'
import zh06Deleg from '../../../assets/architecture/verifiable-delegation-flow.zh-CN.png'
import zh07Security from '../../../assets/architecture/security-trust-isolation.zh-CN.png'
import zh08Cognitive from '../../../assets/architecture/cognitive-experience-lifecycle.zh-CN.png'

const props = defineProps<{
  locale: 'en' | 'zh'
}>()

const GITHUB_BLOB = 'https://github.com/edynasty/LumenCortex/blob/main'
const isZh = computed(() => props.locale === 'zh')
const p = (route: string) => withBase(isZh.value ? `/zh${route}` : route)
const enOnly = (route: string) => withBase(route)

interface CodeCite {
  path: string
  start: number
  end?: number
}

function citeHref(c: CodeCite): string {
  const anchor = c.end && c.end > c.start ? `#L${c.start}-L${c.end}` : `#L${c.start}`
  return `${GITHUB_BLOB}/${c.path}${anchor}`
}

function citeLines(c: CodeCite): string {
  return c.end && c.end > c.start ? `L${c.start}–${c.end}` : `L${c.start}`
}

interface BlueprintItem {
  num: string
  id: string
  category: string
  shortTitle: string
  question: string
  caption: string
  img: string
  alt: string
  docHref: string
  docLabel: string
  cites: CodeCite[]
}

const activeIdx = ref(0)
const viewMode = ref<'stage' | 'grid'>('stage')
const zoomDialog = ref<HTMLDialogElement | null>(null)
const zoomedItem = ref<{ title: string; img: string; alt: string } | null>(null)

const stackLayers = computed(() =>
  isZh.value
    ? [
        {
          idx: '01',
          tone: 'navy',
          name: '入口表面与 Desktop 宿主',
          detail: 'Wails Desktop (DT-08, 0 coreCalls) · cmd/lcx · ACP v1 · 外部引擎',
          cite: { path: 'desktop/internal/backend/daemon.go', start: 92, end: 164 },
        },
        {
          idx: '02',
          tone: 'workflow',
          name: 'Workflow 合法性与多槽委托',
          detail: 'Facts / Gates · 互斥席位 · 盲审裁决 · CAS 合流门禁',
          cite: { path: 'internal/workflow/runtime.go', start: 60, end: 175 },
        },
        {
          idx: '03',
          tone: 'cognitive',
          name: 'ContextEpoch 与 Cognitive Core',
          detail: '候选级投影 · AnchorFold · 来源围栏 · 四维认知图谱',
          cite: { path: 'internal/agent/send.go', start: 110, end: 289 },
        },
        {
          idx: '04',
          tone: 'airgap',
          name: 'SQLite WAL (0056) & 思考气闸',
          detail: 'reasoning_text 单向展示列 · 受管 Worktree · 失败关闭恢复',
          cite: { path: 'internal/session/display_thoughts.go', start: 15, end: 104 },
        },
      ]
    : [
        {
          idx: '01',
          tone: 'navy',
          name: 'Entry Surface & Desktop Host',
          detail: 'Wails Desktop (DT-08, 0 coreCalls) · cmd/lcx · ACP v1 · Harnesses',
          cite: { path: 'desktop/internal/backend/daemon.go', start: 92, end: 164 },
        },
        {
          idx: '02',
          tone: 'workflow',
          name: 'Workflow Legality & Delegation',
          detail: 'Facts & Gates · Exclusive Seats · Blind Review · CAS Merge Gates',
          cite: { path: 'internal/workflow/runtime.go', start: 60, end: 175 },
        },
        {
          idx: '03',
          tone: 'cognitive',
          name: 'ContextEpoch & Cognitive Core',
          detail: 'Candidate Projection · AnchorFold · Source Fences · 4D Graph',
          cite: { path: 'internal/agent/send.go', start: 110, end: 289 },
        },
        {
          idx: '04',
          tone: 'airgap',
          name: 'SQLite WAL (0056) & Airgap',
          detail: 'Write-once reasoning_text · Managed Worktrees · Fail-closed recovery',
          cite: { path: 'internal/session/display_thoughts.go', start: 15, end: 104 },
        },
      ]
)

const blueprints = computed<BlueprintItem[]>(() =>
  isZh.value
    ? [
        {
          num: '01',
          id: 'system-architecture',
          category: '系统拓扑',
          shortTitle: '统一单仓系统架构',
          question: 'Desktop、lcx 守护进程、Workflow/Bot 控制面、执行与认知引擎及持久化如何分层协作？',
          caption: 'Go 是唯一正式生产 Runtime：Wails Desktop 经外部受管 lcx UDS 守护进程通信（DT-08，Host API 1.25），Core 统一执掌执行、工作树、认知图谱与可验证委托。',
          img: zh01System,
          alt: 'LumenCortex 统一单仓系统总体架构图（中文）',
          docHref: p('/architecture/system-overview'),
          docLabel: '系统总体介绍',
          cites: [
            { path: 'cmd/lcx/main.go', start: 25, end: 78 },
            { path: 'hostapi/version.go', start: 1, end: 24 },
            { path: 'runtime/engine.go', start: 125, end: 234 },
            { path: 'desktop/internal/backend/daemon.go', start: 92, end: 164 },
          ],
        },
        {
          num: '02',
          id: 'agent-execution-flow',
          category: '单轮闭环',
          shortTitle: '端到端执行与门禁',
          question: '从任务准入到工具循环、沙箱验收和终态结算，单轮执行到底有哪些不可突破的不变量？',
          caption: '人工门禁在模型调用前拦截（零 Token 消耗）；每次模型请求经单事务写入 request_envelopes，展示思考单向落盘，完成必须通过 Guard + Acceptance 与盲审验证。',
          img: zh02Exec,
          alt: 'LumenCortex Agent 端到端单轮执行与验证门禁闭环图（中文）',
          docHref: p('/architecture/execution-flow'),
          docLabel: 'Agent 执行流程',
          cites: [
            { path: 'internal/agent/loop.go', start: 220, end: 355 },
            { path: 'internal/agent/envelope.go', start: 498, end: 584 },
            { path: 'internal/agent/verifygate.go', start: 51, end: 265 },
            { path: 'internal/editing/engine.go', start: 454, end: 576 },
          ],
        },
        {
          num: '03',
          id: 'workflow-cognitive-dual-plane',
          category: '双控制面',
          shortTitle: 'Workflow × 认知正交分离',
          question: '为什么必须把“合法性门禁”与“认知图谱记忆”拆成严格正交的两个平面？',
          caption: '左平面管权限、租约与交付验证（只认沙箱与审查实证）；右平面管四维图谱与有界召回。硬防火墙阻断记忆越权和展示思考回流。',
          img: zh03Dual,
          alt: 'Workflow 合法性控制面与 Cognitive 有界认知面正交分离图（中文）',
          docHref: p('/reference/workflow-contract'),
          docLabel: 'Workflow Contract',
          cites: [
            { path: 'internal/workflow/runtime.go', start: 60, end: 252 },
            { path: 'internal/evaluator/evaluator.go', start: 251, end: 322 },
            { path: 'internal/session/fences.go', start: 60, end: 136 },
            { path: 'internal/session/cognitive_graph.go', start: 72, end: 193 },
          ],
        },
        {
          num: '04',
          id: 'persistence-data-flow',
          category: '持久化存储',
          shortTitle: 'SQLite WAL (0001–0056)',
          question: '进程崩溃重启后哪些状态完整保留？未完成运行如何保证失败关闭（Fail-Closed）？',
          caption: '外置 SQLite WAL（无 fts5）划分为 6 大表族，配合受管 Git Worktree 与 CAS 交付引用；重启时滞留运行一律对账为显式非成功终态。',
          img: zh04Persist,
          alt: 'SQLite WAL 0001–0056 与工作树持久化架构图（中文）',
          docHref: p('/reference/data-model'),
          docLabel: '数据模型与迁移',
          cites: [
            { path: 'internal/migrate/sql/0056_context_base_seq.sql', start: 1, end: 8 },
            { path: 'runtime/engine.go', start: 686, end: 706 },
            { path: 'internal/session/context_epoch.go', start: 60, end: 107 },
            { path: 'internal/dispatch/delivery.go', start: 5, end: 25 },
          ],
        },
        {
          num: '05',
          id: 'context-projection-budget',
          category: '上下文空间',
          shortTitle: '候选投影与 AnchorFold',
          question: '长周期任务如何做到窗口永不溢出、Prompt Cache 稳定命中且零思考泄漏？',
          caption: '五段式预算切片按候选模型独立重算投影，结合 ContextEpoch（context_base_seq）、AnchorFold / MoveLight、单事务信封与展示思考硬排除气闸。',
          img: zh05Context,
          alt: '候选级有界上下文投影、ContextEpoch 与 AnchorFold 预算架构图（中文）',
          docHref: p('/adr/0024-candidate-context-projection-and-budget-guards'),
          docLabel: 'ADR-0024 预算守卫',
          cites: [
            { path: 'internal/agent/send.go', start: 110, end: 289 },
            { path: 'internal/agent/context_epoch.go', start: 35, end: 180 },
            { path: 'internal/agent/movelight.go', start: 116, end: 231 },
            { path: 'internal/session/display_thoughts.go', start: 15, end: 104 },
          ],
        },
        {
          num: '06',
          id: 'verifiable-delegation-flow',
          category: '多槽委托',
          shortTitle: 'Bot、互斥席位与 CAS 合流',
          question: '主干已落地的 ADR-0029 / ADR-0030 如何编排多 Worker 并行开发并防止劣质合流？',
          caption: '从 Bot Home 签发工单与预算预留，经互斥席位（bot_roster_seats）隔离工作树执行，必须通过独立上下文盲审与沙箱 Guard/Acceptance 方可原子发布 CAS 交付引用。',
          img: zh06Deleg,
          alt: '托管 Bot、互斥席位并行委托、独立盲审与 CAS 交付门禁架构图（中文）',
          docHref: p('/adr/0030-verifiable-delegation-seats-and-merge-gates'),
          docLabel: 'ADR-0030 可验证委托',
          cites: [
            { path: 'internal/session/roster.go', start: 74, end: 226 },
            { path: 'internal/session/dispatch_home_merge.go', start: 148, end: 315 },
            { path: 'internal/evaluator/candidate_sandbox.go', start: 223, end: 309 },
            { path: 'internal/migrate/sql/0054_dispatch_batches.sql', start: 1, end: 40 },
          ],
        },
        {
          num: '07',
          id: 'security-trust-isolation',
          category: '安全与信任',
          shortTitle: '沙箱、围栏与思考气闸',
          question: '未信任工作区、撤销会话、展示思考与外部 ACP 引擎的安全边界分别划在哪里？',
          caption: '逐层展示 DT-08 UDS 进程边界、工作区信任失败关闭、macOS Seatbelt / Linux bwrap 沙箱、source_fences 级联撤销，以及外部 ACP 引擎的诚实非沙箱声明。',
          img: zh07Security,
          alt: '工作区信任、沙箱隔离、来源撤销围栏与展示思考单向气闸架构图（中文）',
          docHref: p('/reference/security-and-trust'),
          docLabel: '安全、信任与隔离',
          cites: [
            { path: 'internal/evaluator/candidate_sandbox.go', start: 223, end: 339 },
            { path: 'internal/session/fences.go', start: 60, end: 227 },
            { path: 'internal/session/display_thoughts.go', start: 15, end: 131 },
            { path: 'internal/acpclient/launch.go', start: 70, end: 194 },
          ],
        },
        {
          num: '08',
          id: 'cognitive-experience-lifecycle',
          category: '认知核心',
          shortTitle: '认知图谱与 Governor',
          question: 'Cognitive Core v1.0 如何组织四维记忆、受验经验复用与 Host 独占治理？',
          caption: 'Scope/Time/Evidence/Belief 四维建模配合 Attention Light 有界召回与获批检查驱动的 Verified Experience；Model Curator 与 Autonomous Epoch 显式禁用。',
          img: zh08Cognitive,
          alt: 'Cognitive Core v1.0、受验经验闭环与 Host Lifecycle Governor 架构图（中文）',
          docHref: p('/cognitive-core/architecture'),
          docLabel: 'Cognitive Core 架构',
          cites: [
            { path: 'internal/session/cognitive_graph.go', start: 72, end: 258 },
            { path: 'internal/session/experience.go', start: 177, end: 437 },
            { path: 'internal/cognition/governor.go', start: 153, end: 289 },
            { path: 'internal/cognition/governor.go', start: 331, end: 465 },
          ],
        },
      ]
    : [
        {
          num: '01',
          id: 'system-architecture',
          category: 'Topology',
          shortTitle: 'Unified Monorepo Architecture',
          question: 'How do Desktop (DT-08), the lcx daemon, Control/Delegation, Execution, Cognition, and SQLite WAL fit together?',
          caption: 'Go is the sole production runtime: Wails Desktop communicates strictly via the managed lcx UDS daemon (DT-08, 0 coreCalls, Host API 1.25), while Core owns orchestration, worktrees, and storage.',
          img: en01System,
          alt: 'LumenCortex unified monorepo system architecture blueprint',
          docHref: p('/architecture/system-overview'),
          docLabel: 'System Overview',
          cites: [
            { path: 'cmd/lcx/main.go', start: 25, end: 78 },
            { path: 'hostapi/version.go', start: 1, end: 24 },
            { path: 'runtime/engine.go', start: 125, end: 234 },
            { path: 'desktop/internal/backend/daemon.go', start: 92, end: 164 },
          ],
        },
        {
          num: '02',
          id: 'agent-execution-flow',
          category: 'Turn Loop',
          shortTitle: 'End-to-End Turn & Gates',
          question: 'What exact invariants govern every turn from admission to tool execution, verification, and settlement?',
          caption: 'Pending human gates halt before any LLM spend; every request commits atomically to request_envelopes, visible thoughts write one-way to reasoning_text, and completion requires Guard + Acceptance proof.',
          img: en02Exec,
          alt: 'LumenCortex end-to-end agent turn loop and verification gates blueprint',
          docHref: p('/architecture/execution-flow'),
          docLabel: 'Execution Flow',
          cites: [
            { path: 'internal/agent/loop.go', start: 220, end: 355 },
            { path: 'internal/agent/envelope.go', start: 498, end: 584 },
            { path: 'internal/agent/verifygate.go', start: 51, end: 265 },
            { path: 'internal/editing/engine.go', start: 454, end: 576 },
          ],
        },
        {
          num: '03',
          id: 'workflow-cognitive-dual-plane',
          category: 'Dual Plane',
          shortTitle: 'Workflow × Cognitive Split',
          question: 'Why are Workflow legality and Cognitive memory separated behind an orthogonality firewall?',
          caption: 'Workflow governs deterministic tool allowlists, leases, and delivery gates; Cognition governs provenance-checked recall. Memory advises execution but can never override a gate or fence.',
          img: en03Dual,
          alt: 'Workflow legality plane and Cognitive bounded-attention plane blueprint',
          docHref: p('/reference/workflow-contract'),
          docLabel: 'Workflow Contract',
          cites: [
            { path: 'internal/workflow/runtime.go', start: 60, end: 252 },
            { path: 'internal/evaluator/evaluator.go', start: 251, end: 322 },
            { path: 'internal/session/fences.go', start: 60, end: 136 },
            { path: 'internal/session/cognitive_graph.go', start: 72, end: 193 },
          ],
        },
        {
          num: '04',
          id: 'persistence-data-flow',
          category: 'Storage',
          shortTitle: 'SQLite WAL (0001–0056)',
          question: 'What survives process restart, and how do crashes reconcile fail-closed?',
          caption: 'External SQLite WAL (without fts5) partitions six durable table families paired with managed Git worktrees and CAS refs; restarts reconcile stale running records to explicit non-success states.',
          img: en04Persist,
          alt: 'SQLite WAL 0001–0056 persistence and fail-closed recovery blueprint',
          docHref: p('/reference/data-model'),
          docLabel: 'Data Model',
          cites: [
            { path: 'internal/migrate/sql/0056_context_base_seq.sql', start: 1, end: 8 },
            { path: 'runtime/engine.go', start: 686, end: 706 },
            { path: 'internal/session/context_epoch.go', start: 60, end: 107 },
            { path: 'internal/dispatch/delivery.go', start: 5, end: 25 },
          ],
        },
        {
          num: '05',
          id: 'context-projection-budget',
          category: 'Context Space',
          shortTitle: 'Projection & AnchorFold',
          question: 'How does LumenCortex keep prompts finite, cache-stable, and free of leaked reasoning?',
          caption: 'A 5-segment per-candidate window partition re-projects deterministically for each model with ContextEpoch (context_base_seq), AnchorFold/MoveLight, single-tx envelopes, and a zero-leak airgap.',
          img: en05Context,
          alt: 'Candidate context projection, ContextEpoch, and AnchorFold budget blueprint',
          docHref: p('/adr/0024-candidate-context-projection-and-budget-guards'),
          docLabel: 'ADR-0024 Budget Guards',
          cites: [
            { path: 'internal/agent/send.go', start: 110, end: 289 },
            { path: 'internal/agent/context_epoch.go', start: 35, end: 180 },
            { path: 'internal/agent/movelight.go', start: 116, end: 231 },
            { path: 'internal/session/display_thoughts.go', start: 15, end: 104 },
          ],
        },
        {
          num: '06',
          id: 'verifiable-delegation-flow',
          category: 'Delegation',
          shortTitle: 'Bots, Seats & Merge Gates',
          question: 'How do ADR-0029 & ADR-0030 coordinate parallel workers without unverified merges?',
          caption: 'Bot Homes issue budgeted work orders across exclusive roster seats in isolated worktrees; every candidate commit must pass isolated blind review and sandboxed checks before CAS publication.',
          img: en06Deleg,
          alt: 'Managed Bots, exclusive roster seats, blind review, and CAS merge gates blueprint',
          docHref: p('/adr/0030-verifiable-delegation-seats-and-merge-gates'),
          docLabel: 'ADR-0030 Delegation',
          cites: [
            { path: 'internal/session/roster.go', start: 74, end: 226 },
            { path: 'internal/session/dispatch_home_merge.go', start: 148, end: 315 },
            { path: 'internal/evaluator/candidate_sandbox.go', start: 223, end: 309 },
            { path: 'internal/migrate/sql/0054_dispatch_batches.sql', start: 1, end: 40 },
          ],
        },
        {
          num: '07',
          id: 'security-trust-isolation',
          category: 'Security',
          shortTitle: 'Trust, Sandboxes & Airgap',
          question: 'Where are the concrete trust boundaries across Desktop, workspaces, sandboxes, and ACP harnesses?',
          caption: 'Maps DT-08 UDS isolation, fail-closed workspace trust, macOS Seatbelt / Linux bwrap sandboxes, cascading source_fences revocation, display-thought isolation, and honest external ACP limits.',
          img: en07Security,
          alt: 'Workspace trust, sandboxing, source fences, and display-thought airgap blueprint',
          docHref: p('/reference/security-and-trust'),
          docLabel: 'Security & Trust',
          cites: [
            { path: 'internal/evaluator/candidate_sandbox.go', start: 223, end: 339 },
            { path: 'internal/session/fences.go', start: 60, end: 227 },
            { path: 'internal/session/display_thoughts.go', start: 15, end: 131 },
            { path: 'internal/acpclient/launch.go', start: 70, end: 194 },
          ],
        },
        {
          num: '08',
          id: 'cognitive-experience-lifecycle',
          category: 'Cognitive Core',
          shortTitle: 'Context Graph & Governor',
          question: 'How does Cognitive Core v1.0 combine 4D memory, Verified Experience, and Host governance?',
          caption: 'Scope/Time/Evidence/Belief graph modeling paired with Attention Light recall and host-approved Experience reuse; Model Curator and Autonomous Epoch stay explicitly disabled.',
          img: en08Cognitive,
          alt: 'Cognitive Core v1.0, Verified Experience, and Host Lifecycle Governor blueprint',
          docHref: p('/cognitive-core/architecture'),
          docLabel: 'Cognitive Architecture',
          cites: [
            { path: 'internal/session/cognitive_graph.go', start: 72, end: 258 },
            { path: 'internal/session/experience.go', start: 177, end: 437 },
            { path: 'internal/cognition/governor.go', start: 153, end: 289 },
            { path: 'internal/cognition/governor.go', start: 331, end: 465 },
          ],
        },
      ]
)

const activeBlueprint = computed(() => blueprints.value[activeIdx.value])

function onTabKeydown(event: KeyboardEvent) {
  const count = blueprints.value.length
  let next = activeIdx.value
  if (event.key === 'ArrowRight' || event.key === 'ArrowDown') next = (activeIdx.value + 1) % count
  else if (event.key === 'ArrowLeft' || event.key === 'ArrowUp') next = (activeIdx.value - 1 + count) % count
  else if (event.key === 'Home') next = 0
  else if (event.key === 'End') next = count - 1
  else return
  event.preventDefault()
  activeIdx.value = next
  document.getElementById(`lc-bp-tab-${blueprints.value[next].id}`)?.focus()
}

function openZoom(item: BlueprintItem) {
  zoomedItem.value = { title: `${item.num} · ${item.shortTitle}`, img: item.img, alt: item.alt }
  zoomDialog.value?.showModal()
}

function closeZoom() {
  zoomDialog.value?.close()
}

function onDialogClick(event: MouseEvent) {
  if (event.target === zoomDialog.value) closeZoom()
}

const pipelineSteps = computed(() =>
  isZh.value
    ? [
        { num: '01', name: '目标 / 工单准入', detail: '绑定工作区信任、Worktree 租约与预算上限', href: p('/adr/0030-verifiable-delegation-seats-and-merge-gates'), cite: { path: 'internal/agent/loop.go', start: 220, end: 355 } },
        { num: '02', name: 'ContextEpoch 投影', detail: '按候选模型窗口重算稳定前缀与折叠区间', href: p('/adr/0024-candidate-context-projection-and-budget-guards'), cite: { path: 'internal/agent/send.go', start: 110, end: 289 } },
        { num: '03', name: '信封单事务准入', detail: '核验 source_fences 并原子落盘 request_envelopes', href: p('/reference/data-model'), cite: { path: 'internal/agent/envelope.go', start: 498, end: 584 } },
        { num: '04', name: '流式推理与思考隔离', detail: '展示思考单向落盘 reasoning_text，绝不回填', href: p('/reference/go-provider'), cite: { path: 'internal/session/display_thoughts.go', start: 15, end: 104 } },
        { num: '05', name: '受控工具与 CAS 编辑', detail: '修订号拒写、Go AST、LSP、MCP、DAP 与 Eval', href: p('/reference/agent-runtime'), cite: { path: 'internal/editing/engine.go', start: 454, end: 576 } },
        { num: '06', name: '门禁实证与 CAS 合流', detail: '沙箱 Guard+Acceptance 与盲审通过后发布引用', href: p('/operations/validation'), cite: { path: 'internal/agent/verifygate.go', start: 51, end: 265 } },
      ]
    : [
        { num: '01', name: 'Goal / Ticket Admission', detail: 'Bind workspace trust, worktree lease & spend caps', href: p('/adr/0030-verifiable-delegation-seats-and-merge-gates'), cite: { path: 'internal/agent/loop.go', start: 220, end: 355 } },
        { num: '02', name: 'ContextEpoch Projection', detail: 'Re-project cache-stable prefix & AnchorFold window', href: p('/adr/0024-candidate-context-projection-and-budget-guards'), cite: { path: 'internal/agent/send.go', start: 110, end: 289 } },
        { num: '03', name: 'Transactional Envelope', detail: 'Verify source_fences & commit request_envelopes', href: p('/reference/data-model'), cite: { path: 'internal/agent/envelope.go', start: 498, end: 584 } },
        { num: '04', name: 'Stream & Airgap', detail: 'Write visible thoughts one-way to reasoning_text', href: p('/reference/go-provider'), cite: { path: 'internal/session/display_thoughts.go', start: 15, end: 104 } },
        { num: '05', name: 'Guarded Tools & CAS', detail: 'Revision-CAS edits, Go AST, LSP, MCP, DAP & Eval', href: p('/reference/agent-runtime'), cite: { path: 'internal/editing/engine.go', start: 454, end: 576 } },
        { num: '06', name: 'Gate Proof & Delivery', detail: 'Pass sandboxed checks & blind review before CAS ref', href: p('/operations/validation'), cite: { path: 'internal/agent/verifygate.go', start: 51, end: 265 } },
      ]
)

const tracks = computed(() =>
  isZh.value
    ? [
        {
          code: 'TRACK A',
          title: '5 分钟上手、Provider 角色链与 ACP',
          desc: '从独立安装 lcx 或构建 macOS Wails Desktop，到配置 lumencortex.yaml、提示词缓存与外部 ACP 引擎。',
          links: [
            { text: '5 分钟快速开始（CLI / ACP / Desktop）', href: p('/getting-started') },
            { text: 'Go Provider、角色回退链与缓存', href: p('/reference/go-provider') },
            { text: 'Plugin 与远程 MCP 模板', href: p('/reference/plugins-mcp-templates') },
            { text: '受测完整 YAML 配置示例', href: enOnly('/configuration-example') },
          ],
        },
        {
          code: 'TRACK B',
          title: '运行时契约、Host 边界与安全模型',
          desc: '深入单轮执行循环、Host API 1.25 UDS 协议、工作区信任、Seatbelt/bwrap 沙箱、DAP 与持久化 Eval。',
          links: [
            { text: 'Agent Runtime 核心规范', href: p('/reference/agent-runtime') },
            { text: 'Host 边界与 UDS 守护进程 (v1.25)', href: p('/reference/host-boundary') },
            { text: '安全、信任与工作区隔离', href: p('/reference/security-and-trust') },
            { text: 'Agent Hub、DAP 调试器与 Eval', href: p('/reference/agent-hub') },
          ],
        },
        {
          code: 'TRACK C',
          title: '上下文数学模型、认知核心与 ADR',
          desc: '查阅闭式预算守卫公式、四维上下文图谱、受验经验闭环，以及包含反例证伪轨迹的设计推演语料。',
          links: [
            { text: 'Cognitive Core v1.0 架构与 API', href: p('/cognitive-core/') },
            { text: 'ADR-0024 候选级上下文投影', href: p('/adr/0024-candidate-context-projection-and-budget-guards') },
            { text: 'ADR-0030 可验证委托与合流门禁', href: p('/adr/0030-verifiable-delegation-seats-and-merge-gates') },
            { text: '设计推理语料 DR-0001（含二次证伪）', href: p('/design-reasoning/0001-bot-harness-swarm-continuum') },
          ],
        },
        {
          code: 'TRACK D',
          title: '源码行号实证、验证状态与工程边界',
          desc: '拒绝把设计图当发布证明：逐项核对架构宣称对应的源码锚点、分层验证记录与未宣称平台门禁。',
          links: [
            { text: 'Go 运行时源码与测试证据索引 (EN)', href: enOnly('/operations/go-runtime-evidence') },
            { text: '8 张双语全景架构蓝图与代码锚点', href: p('/architecture/architecture-diagrams') },
            { text: '独立运行就绪度与明确限制', href: p('/operations/standalone-readiness') },
            { text: '6 层文档完整目录', href: p('/catalog') },
          ],
        },
      ]
    : [
        {
          code: 'TRACK A',
          title: '5-Minute Setup, Providers & ACP',
          desc: 'Install standalone lcx or build macOS Desktop, configure lumencortex.yaml role chains, and attach external ACP harnesses.',
          links: [
            { text: '5-Minute Quickstart (CLI, ACP & Desktop)', href: p('/getting-started') },
            { text: 'Go Provider, Role Chains & Caching', href: p('/reference/go-provider') },
            { text: 'Plugins & MCP Server Templates', href: p('/reference/plugins-mcp-templates') },
            { text: 'Validated YAML Configuration Example', href: enOnly('/configuration-example') },
          ],
        },
        {
          code: 'TRACK B',
          title: 'Runtime Contracts, Host API & Security',
          desc: 'Trace run supervision, Host API 1.25 UDS IPC, workspace trust, Seatbelt/bwrap sandboxes, DAP, and persistent Eval.',
          links: [
            { text: 'Agent Runtime Specification', href: p('/reference/agent-runtime') },
            { text: 'Host Boundary & UDS Daemon (v1.25)', href: p('/reference/host-boundary') },
            { text: 'Security, Trust & Linux Broker', href: p('/reference/security-and-trust') },
            { text: 'Agent Hub, DAP Debugger & Eval', href: p('/reference/agent-hub') },
          ],
        },
        {
          code: 'TRACK C',
          title: 'Bounded Context, Cognition & ADRs',
          desc: 'Inspect closed-form budget guards, 4D context graph semantics, Verified Experience, and falsification-driven design traces.',
          links: [
            { text: 'Cognitive Core v1.0 Architecture & API', href: p('/cognitive-core/') },
            { text: 'ADR-0024 Candidate Context Projection', href: p('/adr/0024-candidate-context-projection-and-budget-guards') },
            { text: 'ADR-0030 Verifiable Delegation & Merge Gates', href: p('/adr/0030-verifiable-delegation-seats-and-merge-gates') },
            { text: 'Design Reasoning DR-0001 (Falsification Trace)', href: p('/design-reasoning/0001-bot-harness-swarm-continuum') },
          ],
        },
        {
          code: 'TRACK D',
          title: 'Code Citations, Verification & Limits',
          desc: 'Keep verified Go behavior distinct from planned gates with direct source-line citations and explicit scope limits.',
          links: [
            { text: 'Go Runtime Source & Test Evidence Map', href: enOnly('/operations/go-runtime-evidence') },
            { text: '8 Bilingual Architecture Blueprints', href: p('/architecture/architecture-diagrams') },
            { text: 'Standalone Readiness & Explicit Limits', href: p('/operations/standalone-readiness') },
            { text: 'Full 6-Layer Documentation Catalog', href: p('/catalog') },
          ],
        },
      ]
)
</script>

<template>
  <div class="lc-home">
    <!-- Asymmetric Split Engineering Hero -->
    <section class="lc-hero-wrap" aria-labelledby="lc-hero-title">
      <div class="lc-container lc-hero-grid">
        <div class="lc-hero-copy">
          <div class="lc-eyebrow-row">
            <img :src="withBase('/logo.svg')" alt="" width="34" height="34" class="lc-mark" />
            <span class="lc-pill-mono">Core 0.4.1-preview · Go 1.25 · Host API 1.25 · SQLite 0056</span>
          </div>

          <h1 id="lc-hero-title" class="lc-h1">
            <template v-if="isZh">
              有界上下文与确定性门禁驱动的<br /><span>认知型编程 Agent 运行时</span>
            </template>
            <template v-else>
              Bounded-Context Runtime for<br /><span>Verifiable Coding Agents</span>
            </template>
          </h1>

          <p class="lc-lead">
            <template v-if="isZh">
              大模型不直接持有持久真相。LumenCortex 将 <strong>Workflow 合法性门禁</strong>、<strong>可溯源认知图谱</strong> 与 <strong>纯 Go 隔离执行</strong> 正交解耦，全站文档与 8 张中英双语蓝图均直接锚定主干代码行号。
            </template>
            <template v-else>
              The LLM never owns durable truth. LumenCortex separates <strong>deterministic Workflow gates</strong>, <strong>provenance-checked memory</strong>, and <strong>isolated Go execution</strong>—backed by 8 bilingual blueprints and verified source-line citations.
            </template>
          </p>

          <div class="lc-cta-row">
            <a class="lc-btn lc-btn-primary" :href="p('/getting-started')">
              {{ isZh ? '5 分钟快速开始' : 'Get Started in 5 Minutes' }}
            </a>
            <a class="lc-btn lc-btn-secondary" href="#blueprints">
              {{ isZh ? '浏览 8 张架构蓝图' : 'Explore 8 Blueprints' }}
            </a>
            <a class="lc-btn lc-btn-link" :href="enOnly('/operations/go-runtime-evidence')">
              {{ isZh ? '源码证据索引 →' : 'Runtime Evidence →' }}
            </a>
          </div>
        </div>

        <!-- Right Hero Panel: Live Verifiable Stack Card -->
        <aside class="lc-stack-panel" :aria-label="isZh ? '核心架构层次与源码锚点' : 'Core architecture stack and source anchors'">
          <div class="lc-stack-head">
            <span class="lc-stack-title">{{ isZh ? '主干架构四层拓扑 · 点击行号直达源码' : 'Mainline 4-Layer Stack · Click any line range' }}</span>
            <span class="lc-stack-dot" aria-hidden="true"></span>
          </div>
          <ol class="lc-stack-list" role="list">
            <li v-for="layer in stackLayers" :key="layer.idx" class="lc-stack-row" :data-tone="layer.tone">
              <span class="lc-stack-num">{{ layer.idx }}</span>
              <div class="lc-stack-body">
                <div class="lc-stack-name">{{ layer.name }}</div>
                <div class="lc-stack-detail">{{ layer.detail }}</div>
                <a
                  class="lc-code-cite lc-stack-cite"
                  :href="citeHref(layer.cite)"
                  target="_blank"
                  rel="noopener noreferrer"
                >
                  <span class="lc-cite-path">{{ layer.cite.path }}</span>
                  <span class="lc-cite-lines">{{ citeLines(layer.cite) }}</span>
                </a>
              </div>
            </li>
          </ol>
        </aside>
      </div>
    </section>

    <!-- Section 1: 8-Blueprint Bilingual Architecture Studio -->
    <section id="blueprints" class="lc-section" aria-labelledby="lc-studio-heading">
      <div class="lc-container">
        <div class="lc-section-top">
          <div>
            <span class="lc-kicker-label">{{ isZh ? '双语架构蓝图工作室 · 8 张 2× Retina 原图' : 'BILINGUAL ARCHITECTURE STUDIO · 8 RETINA BLUEPRINTS' }}</span>
            <h2 id="lc-studio-heading" class="lc-h2">
              {{ isZh ? '全景理解 LumenCortex：从总体拓扑到认知与安全边界' : 'Understand LumenCortex Visually—From Topology to Security Airgaps' }}
            </h2>
          </div>

          <div class="lc-mode-switch" role="group" :aria-label="isZh ? '蓝图浏览模式' : 'Blueprint view mode'">
            <button
              type="button"
              class="lc-mode-btn"
              :aria-pressed="viewMode === 'stage'"
              @click="viewMode = 'stage'"
            >
              {{ isZh ? '精读舞台' : 'Focused Stage' }}
            </button>
            <button
              type="button"
              class="lc-mode-btn"
              :aria-pressed="viewMode === 'grid'"
              @click="viewMode = 'grid'"
            >
              {{ isZh ? '8 图全景网格' : 'All 8 Grid' }}
            </button>
          </div>
        </div>

        <!-- Focused Stage Mode -->
        <div v-if="viewMode === 'stage'" class="lc-studio">
          <div
            class="lc-bp-rail"
            role="tablist"
            :aria-label="isZh ? '选择 8 张架构蓝图' : 'Select among 8 architecture blueprints'"
            @keydown="onTabKeydown"
          >
            <button
              v-for="(bp, idx) in blueprints"
              :id="`lc-bp-tab-${bp.id}`"
              :key="bp.id"
              type="button"
              role="tab"
              class="lc-bp-tab"
              :aria-selected="activeIdx === idx"
              :aria-controls="`lc-bp-panel-${bp.id}`"
              :tabindex="activeIdx === idx ? 0 : -1"
              @click="activeIdx = idx"
            >
              <span class="lc-bp-tab-top">
                <span class="lc-bp-num">{{ bp.num }}</span>
                <span class="lc-bp-cat">{{ bp.category }}</span>
              </span>
              <span class="lc-bp-name">{{ bp.shortTitle }}</span>
            </button>
          </div>

          <div
            :id="`lc-bp-panel-${activeBlueprint.id}`"
            role="tabpanel"
            :aria-labelledby="`lc-bp-tab-${activeBlueprint.id}`"
            class="lc-stage-frame"
          >
            <div class="lc-stage-bar">
              <p class="lc-stage-q">{{ activeBlueprint.question }}</p>
              <div class="lc-stage-actions">
                <button type="button" class="lc-action-chip" @click="openZoom(activeBlueprint)">
                  {{ isZh ? '全屏放大原图' : 'Full-Res Lightbox' }}
                </button>
                <a class="lc-action-link" :href="activeBlueprint.docHref">
                  {{ activeBlueprint.docLabel }} →
                </a>
              </div>
            </div>

            <button
              type="button"
              class="lc-stage-canvas"
              :aria-label="isZh ? `全屏放大查看：${activeBlueprint.alt}` : `Inspect full resolution: ${activeBlueprint.alt}`"
              @click="openZoom(activeBlueprint)"
            >
              <img :src="activeBlueprint.img" :alt="activeBlueprint.alt" loading="eager" decoding="async" />
            </button>

            <div class="lc-stage-footer">
              <p class="lc-stage-caption">{{ activeBlueprint.caption }}</p>
              <div class="lc-cite-bar">
                <span class="lc-cite-label">{{ isZh ? '源码行号依据' : 'Source Citations' }}</span>
                <a
                  v-for="c in activeBlueprint.cites"
                  :key="c.path + c.start"
                  class="lc-code-cite"
                  :href="citeHref(c)"
                  target="_blank"
                  rel="noopener noreferrer"
                >
                  <span class="lc-cite-path">{{ c.path }}</span>
                  <span class="lc-cite-lines">{{ citeLines(c) }}</span>
                </a>
              </div>
            </div>
          </div>
        </div>

        <!-- All 8 Grid Mode -->
        <div v-else class="lc-bp-grid">
          <article v-for="bp in blueprints" :key="bp.id" class="lc-bp-grid-card">
            <div class="lc-bp-grid-head">
              <span class="lc-bp-num">{{ bp.num }}</span>
              <span class="lc-bp-grid-title">{{ bp.shortTitle }}</span>
              <a class="lc-bp-grid-doc" :href="bp.docHref">{{ bp.docLabel }} →</a>
            </div>
            <button
              type="button"
              class="lc-bp-grid-thumb"
              :aria-label="isZh ? `放大查看：${bp.alt}` : `Zoom: ${bp.alt}`"
              @click="openZoom(bp)"
            >
              <img :src="bp.img" :alt="bp.alt" loading="lazy" decoding="async" />
            </button>
            <div class="lc-bp-grid-cites">
              <a
                v-for="c in bp.cites.slice(0, 2)"
                :key="c.path + c.start"
                class="lc-code-cite"
                :href="citeHref(c)"
                target="_blank"
                rel="noopener noreferrer"
              >
                <span class="lc-cite-path">{{ c.path }}</span>
                <span class="lc-cite-lines">{{ citeLines(c) }}</span>
              </a>
            </div>
          </article>
        </div>
      </div>
    </section>

    <!-- Section 2: 6-Stage End-to-End Turn Pipeline with Code Anchors -->
    <section class="lc-section lc-section-alt" aria-labelledby="lc-loop-heading">
      <div class="lc-container">
        <div class="lc-section-top">
          <div>
            <span class="lc-kicker-label">{{ isZh ? '核心执行不变量 · REPOWIKI 行号溯源' : 'TURN INVARIANTS · REPOWIKI LINE CITATIONS' }}</span>
            <h2 id="lc-loop-heading" class="lc-h2">
              {{ isZh ? '单轮闭环的 6 道硬门禁（规范与代码双向直达）' : 'Six Non-Negotiable Turn Gates—Linked Directly to Go Code' }}
            </h2>
          </div>
          <a class="lc-action-link" :href="p('/architecture/architecture-diagrams')">
            {{ isZh ? '查看 8 张图与全部代码证据表 →' : 'View All 8 Blueprints & Citation Tables →' }}
          </a>
        </div>

        <ol class="lc-pipeline" role="list">
          <li v-for="step in pipelineSteps" :key="step.num" class="lc-pipe-card">
            <div class="lc-pipe-top">
              <span class="lc-pipe-num">{{ step.num }}</span>
              <a class="lc-pipe-title" :href="step.href">{{ step.name }}</a>
            </div>
            <p class="lc-pipe-desc">{{ step.detail }}</p>
            <a
              class="lc-code-cite lc-pipe-cite"
              :href="citeHref(step.cite)"
              target="_blank"
              rel="noopener noreferrer"
            >
              <span class="lc-cite-path">{{ step.cite.path }}</span>
              <span class="lc-cite-lines">{{ citeLines(step.cite) }}</span>
            </a>
          </li>
        </ol>
      </div>
    </section>

    <!-- Section 3: Guided Reading Tracks -->
    <section class="lc-section" aria-labelledby="lc-tracks-heading">
      <div class="lc-container">
        <div class="lc-section-top">
          <div>
            <span class="lc-kicker-label">{{ isZh ? '按角色演进阅读 · 单一事实源 DOCS/' : 'PROGRESSIVE READING TRACKS · SINGLE SOURCE OF TRUTH' }}</span>
            <h2 id="lc-tracks-heading" class="lc-h2">
              {{ isZh ? '选择最适合你的切入路径' : 'Choose Your Path Into the System' }}
            </h2>
          </div>
        </div>

        <div class="lc-tracks-grid">
          <article v-for="tr in tracks" :key="tr.code" class="lc-track-card">
            <div class="lc-track-code">{{ tr.code }}</div>
            <h3 class="lc-track-title">{{ tr.title }}</h3>
            <p class="lc-track-desc">{{ tr.desc }}</p>
            <ul class="lc-track-links" role="list">
              <li v-for="lk in tr.links" :key="lk.href + lk.text">
                <a :href="lk.href">
                  <span>{{ lk.text }}</span>
                  <span aria-hidden="true">→</span>
                </a>
              </li>
            </ul>
          </article>
        </div>
      </div>
    </section>

    <!-- Native <dialog> Full-Res Lightbox -->
    <dialog ref="zoomDialog" class="lc-lightbox" aria-labelledby="lc-zoom-title" @click="onDialogClick">
      <div class="lc-lightbox-bar">
        <p id="lc-zoom-title" class="lc-lightbox-title">{{ zoomedItem?.title }}</p>
        <button type="button" class="lc-lightbox-close" @click="closeZoom">
          {{ isZh ? '关闭 (Esc)' : 'Close (Esc)' }}
        </button>
      </div>
      <div v-if="zoomedItem" class="lc-lightbox-body">
        <img :src="zoomedItem.img" :alt="zoomedItem.alt" />
      </div>
    </dialog>
  </div>
</template>

<style scoped>
.lc-home {
  color: var(--lc-ink);
}

.lc-container {
  max-width: 1280px;
  margin: 0 auto;
  padding: 0 1.5rem;
}

/* Split Engineering Hero with subtle blueprint dot backdrop */
.lc-hero-wrap {
  position: relative;
  padding: 3.4rem 0 3.2rem;
  border-bottom: 1px solid var(--lc-border);
  background:
    radial-gradient(60% 80% at 82% 18%, color-mix(in srgb, var(--vp-c-brand-1) 10%, transparent), transparent 72%),
    radial-gradient(rgba(15, 23, 42, 0.055) 1px, transparent 1px);
  background-size: 100% 100%, 22px 22px;
}

html.dark .lc-hero-wrap {
  background:
    radial-gradient(58% 76% at 82% 18%, rgba(56, 189, 248, 0.12), transparent 72%),
    radial-gradient(rgba(148, 163, 184, 0.11) 1px, transparent 1px);
  background-size: 100% 100%, 22px 22px;
}

.lc-hero-grid {
  display: grid;
  grid-template-columns: minmax(0, 1.15fr) minmax(0, 0.95fr);
  gap: 2.5rem;
  align-items: center;
}

@media (max-width: 960px) {
  .lc-hero-grid {
    grid-template-columns: 1fr;
    gap: 2rem;
  }
}

.lc-eyebrow-row {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 0.7rem;
  margin-bottom: 1.25rem;
}

.lc-mark {
  display: block;
  width: 34px;
  height: 34px;
  border-radius: 8px;
  box-shadow: 0 3px 10px rgba(10, 23, 50, 0.2);
}

.lc-pill-mono {
  display: inline-flex;
  align-items: center;
  padding: 0.28rem 0.72rem;
  border-radius: 999px;
  border: 1px solid var(--lc-border-strong);
  background: var(--lc-surface);
  font-family: var(--vp-font-family-mono);
  font-size: 0.74rem;
  font-weight: 600;
  color: var(--lc-ink-secondary);
}

.lc-h1 {
  margin: 0 0 1.1rem;
  padding: 0;
  border: 0;
  font-size: clamp(2rem, 3.6vw, 2.95rem);
  font-weight: 800;
  line-height: 1.14;
  letter-spacing: -0.03em;
  color: var(--lc-ink);
}

.lc-h1 span {
  color: var(--vp-c-brand-1);
}

.lc-lead {
  margin: 0 0 1.75rem;
  max-width: 600px;
  font-size: 1.02rem;
  line-height: 1.68;
  color: var(--lc-ink-secondary);
}

.lc-lead strong {
  color: var(--lc-ink);
  font-weight: 650;
}

.lc-cta-row {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 0.75rem;
}

.lc-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-block-size: 42px;
  padding: 0.55rem 1.2rem;
  border-radius: 9px;
  font-size: 0.9rem;
  font-weight: 650;
  text-decoration: none !important;
  transition: background-color 140ms ease, border-color 140ms ease, color 140ms ease, transform 140ms ease;
}

.lc-btn-primary {
  background: var(--lc-ink);
  color: var(--lc-canvas) !important;
  border: 1px solid transparent;
}

.lc-btn-primary:hover {
  background: var(--vp-c-brand-1);
  color: #ffffff !important;
}

html.dark .lc-btn-primary:hover {
  color: #06101f !important;
}

.lc-btn-secondary {
  background: var(--lc-surface);
  color: var(--lc-ink) !important;
  border: 1px solid var(--lc-border-strong);
}

.lc-btn-secondary:hover {
  border-color: var(--vp-c-brand-1);
  color: var(--vp-c-brand-1) !important;
}

.lc-btn-link {
  padding: 0.55rem 0.5rem;
  color: var(--vp-c-brand-1) !important;
}

.lc-btn-link:hover {
  text-decoration: underline !important;
}

/* Hero Right Panel: Live Verifiable Stack Card */
.lc-stack-panel {
  border-radius: 14px;
  border: 1px solid var(--lc-border-strong);
  background: var(--lc-surface);
  box-shadow: 0 18px 48px rgba(15, 23, 42, 0.08);
  overflow: hidden;
}

html.dark .lc-stack-panel {
  box-shadow: 0 22px 54px rgba(0, 0, 0, 0.42);
}

.lc-stack-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 0.72rem 1rem;
  background: var(--lc-surface-subtle);
  border-bottom: 1px solid var(--lc-border);
}

.lc-stack-title {
  font-family: var(--vp-font-family-mono);
  font-size: 0.74rem;
  font-weight: 700;
  color: var(--lc-ink-muted);
}

.lc-stack-dot {
  width: 8px;
  height: 8px;
  border-radius: 999px;
  background: var(--lc-plane-execution);
  box-shadow: 0 0 0 3px color-mix(in srgb, var(--lc-plane-execution) 22%, transparent);
}

.lc-stack-list {
  list-style: none;
  margin: 0;
  padding: 0.5rem;
  display: flex;
  flex-direction: column;
  gap: 0.38rem;
}

.lc-stack-row {
  display: grid;
  grid-template-columns: 30px minmax(0, 1fr);
  gap: 0.65rem;
  padding: 0.7rem 0.78rem;
  border-radius: 9px;
  border: 1px solid transparent;
  background: var(--lc-surface-subtle);
  transition: border-color 140ms ease, background-color 140ms ease;
}

.lc-stack-row:hover {
  border-color: var(--lc-border-strong);
  background: var(--lc-surface-hover);
}

.lc-stack-num {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 28px;
  height: 28px;
  border-radius: 7px;
  font-family: var(--vp-font-family-mono);
  font-size: 0.72rem;
  font-weight: 800;
  background: var(--lc-surface);
  border: 1px solid var(--lc-border-strong);
  color: var(--lc-ink-secondary);
}

.lc-stack-row[data-tone="workflow"] .lc-stack-num { color: var(--lc-plane-workflow); }
.lc-stack-row[data-tone="cognitive"] .lc-stack-num { color: var(--lc-plane-cognitive); }
.lc-stack-row[data-tone="airgap"] .lc-stack-num { color: var(--lc-plane-airgap); }

.lc-stack-name {
  font-size: 0.87rem;
  font-weight: 700;
  color: var(--lc-ink);
  line-height: 1.3;
}

.lc-stack-detail {
  font-size: 0.78rem;
  color: var(--lc-ink-muted);
  margin: 0.14rem 0 0.38rem;
  line-height: 1.4;
}

.lc-stack-cite {
  font-size: 0.71rem !important;
}

/* Sections */
.lc-section {
  padding: 3.4rem 0;
  scroll-margin-top: 76px;
}

.lc-section-alt {
  background: var(--lc-surface-subtle);
  border-top: 1px solid var(--lc-border);
  border-bottom: 1px solid var(--lc-border);
}

.lc-section-top {
  display: flex;
  align-items: flex-end;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 1rem;
  margin-bottom: 1.5rem;
}

.lc-kicker-label {
  display: block;
  margin-bottom: 0.4rem;
  font-family: var(--vp-font-family-mono);
  font-size: 0.72rem;
  font-weight: 750;
  letter-spacing: 0.06em;
  color: var(--vp-c-brand-1);
}

.lc-h2 {
  margin: 0;
  padding: 0;
  border: 0;
  font-size: clamp(1.38rem, 2.2vw, 1.82rem);
  font-weight: 800;
  letter-spacing: -0.022em;
  color: var(--lc-ink);
}

/* View Mode Segmented Switch */
.lc-mode-switch {
  display: inline-flex;
  padding: 3px;
  border-radius: 9px;
  border: 1px solid var(--lc-border-strong);
  background: var(--lc-surface-subtle);
}

.lc-mode-btn {
  min-block-size: 32px;
  padding: 0.28rem 0.82rem;
  border-radius: 6px;
  border: 0;
  background: transparent;
  color: var(--lc-ink-muted);
  font-size: 0.8rem;
  font-weight: 650;
  cursor: pointer;
}

.lc-mode-btn[aria-pressed="true"] {
  background: var(--lc-surface);
  color: var(--lc-ink);
  box-shadow: 0 1px 4px rgba(15, 23, 42, 0.1);
}

/* 8-Blueprint Studio */
.lc-studio {
  display: flex;
  flex-direction: column;
  gap: 1rem;
}

.lc-bp-rail {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  gap: 0.55rem;
}

@media (max-width: 960px) {
  .lc-bp-rail {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
}

@media (max-width: 520px) {
  .lc-bp-rail {
    grid-template-columns: 1fr;
  }
}

.lc-bp-tab {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 0.24rem;
  padding: 0.72rem 0.85rem;
  border-radius: 10px;
  border: 1px solid var(--lc-border);
  background: var(--lc-surface);
  text-align: left;
  cursor: pointer;
  transition: border-color 140ms ease, background-color 140ms ease, box-shadow 140ms ease;
}

.lc-bp-tab:hover {
  border-color: var(--lc-border-strong);
  background: var(--lc-surface-subtle);
}

.lc-bp-tab[aria-selected="true"] {
  border-color: var(--vp-c-brand-1);
  background: var(--vp-c-brand-soft);
  box-shadow: 0 0 0 1px var(--vp-c-brand-1);
}

.lc-bp-tab-top {
  display: flex;
  align-items: center;
  gap: 0.45rem;
  width: 100%;
}

.lc-bp-num {
  font-family: var(--vp-font-family-mono);
  font-size: 0.7rem;
  font-weight: 800;
  padding: 1px 6px;
  border-radius: 4px;
  background: var(--lc-surface-subtle);
  border: 1px solid var(--lc-border-strong);
  color: var(--vp-c-brand-1);
}

.lc-bp-cat {
  font-size: 0.72rem;
  font-weight: 650;
  color: var(--lc-ink-muted);
}

.lc-bp-name {
  font-size: 0.86rem;
  font-weight: 700;
  color: var(--lc-ink);
  line-height: 1.3;
}

/* Stage Frame */
.lc-stage-frame {
  border-radius: 14px;
  border: 1px solid var(--lc-border-strong);
  background: var(--lc-surface);
  overflow: hidden;
  box-shadow: 0 16px 44px rgba(15, 23, 42, 0.07);
}

.lc-stage-bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 0.75rem;
  padding: 0.9rem 1.2rem;
  background: var(--lc-surface-subtle);
  border-bottom: 1px solid var(--lc-border);
}

.lc-stage-q {
  margin: 0;
  font-size: 0.94rem;
  font-weight: 700;
  color: var(--lc-ink);
}

.lc-stage-actions {
  display: flex;
  align-items: center;
  gap: 0.75rem;
}

.lc-action-chip {
  min-block-size: 30px;
  padding: 0.25rem 0.75rem;
  border-radius: 7px;
  border: 1px solid var(--lc-border-strong);
  background: var(--lc-surface);
  color: var(--lc-ink);
  font-size: 0.78rem;
  font-weight: 650;
  cursor: pointer;
}

.lc-action-chip:hover {
  border-color: var(--vp-c-brand-1);
  color: var(--vp-c-brand-1);
}

.lc-action-link {
  font-size: 0.84rem;
  font-weight: 650;
  color: var(--vp-c-brand-1);
  text-decoration: none;
}

.lc-action-link:hover {
  text-decoration: underline;
}

.lc-stage-canvas {
  display: block;
  width: 100%;
  padding: 0.85rem;
  border: 0;
  background: #ffffff;
  cursor: zoom-in;
}

.lc-stage-canvas img {
  display: block;
  width: 100%;
  height: auto;
  border-radius: 8px;
}

.lc-stage-footer {
  padding: 1rem 1.2rem 1.15rem;
  border-top: 1px solid var(--lc-border);
  display: flex;
  flex-direction: column;
  gap: 0.75rem;
}

.lc-stage-caption {
  margin: 0;
  font-size: 0.88rem;
  line-height: 1.62;
  color: var(--lc-ink-secondary);
}

.lc-cite-bar {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 0.42rem;
}

.lc-cite-label {
  font-family: var(--vp-font-family-mono);
  font-size: 0.71rem;
  font-weight: 700;
  text-transform: uppercase;
  letter-spacing: 0.04em;
  color: var(--lc-ink-muted);
  margin-right: 0.2rem;
}

/* All 8 Blueprints Grid Mode */
.lc-bp-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 1.15rem;
}

@media (max-width: 820px) {
  .lc-bp-grid {
    grid-template-columns: 1fr;
  }
}

.lc-bp-grid-card {
  display: flex;
  flex-direction: column;
  border-radius: 12px;
  border: 1px solid var(--lc-border-strong);
  background: var(--lc-surface);
  overflow: hidden;
}

.lc-bp-grid-head {
  display: flex;
  align-items: center;
  gap: 0.55rem;
  padding: 0.7rem 0.9rem;
  background: var(--lc-surface-subtle);
  border-bottom: 1px solid var(--lc-border);
}

.lc-bp-grid-title {
  font-size: 0.86rem;
  font-weight: 700;
  color: var(--lc-ink);
  flex: 1;
}

.lc-bp-grid-doc {
  font-size: 0.78rem;
  font-weight: 650;
  color: var(--vp-c-brand-1);
  text-decoration: none;
}

.lc-bp-grid-thumb {
  display: flex;
  align-items: center;
  justify-content: center;
  width: 100%;
  aspect-ratio: 16 / 10;
  padding: 0.55rem;
  border: 0;
  background: #fafbfd;
  cursor: zoom-in;
}

.lc-bp-grid-thumb img {
  display: block;
  max-width: 100%;
  max-height: 100%;
  width: auto;
  height: auto;
  object-fit: contain;
  border-radius: 6px;
}

.lc-bp-grid-cites {
  display: flex;
  flex-wrap: wrap;
  gap: 0.38rem;
  margin-top: auto;
  padding: 0.65rem 0.85rem;
  border-top: 1px solid var(--lc-border);
  background: var(--lc-surface-subtle);
}

.lc-bp-grid-cites .lc-code-cite {
  font-size: 0.72rem;
}

/* 6-Stage Turn Pipeline */
.lc-pipeline {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 0.9rem;
  list-style: none;
  margin: 0;
  padding: 0;
}

@media (max-width: 960px) {
  .lc-pipeline {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
}

@media (max-width: 600px) {
  .lc-pipeline {
    grid-template-columns: 1fr;
  }
}

.lc-pipe-card {
  display: flex;
  flex-direction: column;
  gap: 0.45rem;
  padding: 1rem 1.05rem;
  border-radius: 12px;
  border: 1px solid var(--lc-border-strong);
  background: var(--lc-surface);
}

.lc-pipe-top {
  display: flex;
  align-items: center;
  gap: 0.55rem;
}

.lc-pipe-num {
  font-family: var(--vp-font-family-mono);
  font-size: 0.72rem;
  font-weight: 800;
  color: var(--vp-c-brand-1);
}

.lc-pipe-title {
  font-size: 0.92rem;
  font-weight: 750;
  color: var(--lc-ink);
  text-decoration: none;
}

.lc-pipe-title:hover {
  color: var(--vp-c-brand-1);
  text-decoration: underline;
}

.lc-pipe-desc {
  margin: 0;
  font-size: 0.83rem;
  line-height: 1.5;
  color: var(--lc-ink-muted);
  flex: 1;
}

.lc-pipe-cite {
  align-self: flex-start;
  font-size: 0.72rem !important;
}

/* 2x2 Editorial Reading Tracks */
.lc-tracks-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 1.1rem;
}

@media (max-width: 780px) {
  .lc-tracks-grid {
    grid-template-columns: 1fr;
  }
}

.lc-track-card {
  display: flex;
  flex-direction: column;
  padding: 1.35rem 1.4rem;
  border-radius: 13px;
  border: 1px solid var(--lc-border-strong);
  background: var(--lc-surface);
}

.lc-track-code {
  font-family: var(--vp-font-family-mono);
  font-size: 0.7rem;
  font-weight: 800;
  letter-spacing: 0.06em;
  color: var(--vp-c-brand-1);
  margin-bottom: 0.4rem;
}

.lc-track-title {
  margin: 0 0 0.45rem;
  font-size: 1.06rem;
  font-weight: 750;
  color: var(--lc-ink);
}

.lc-track-desc {
  margin: 0 0 1rem;
  font-size: 0.88rem;
  line-height: 1.6;
  color: var(--lc-ink-muted);
}

.lc-track-links {
  list-style: none;
  margin: auto 0 0;
  padding: 0.7rem 0 0;
  border-top: 1px solid var(--lc-border);
  display: flex;
  flex-direction: column;
  gap: 0.3rem;
}

.lc-track-links a {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 0.35rem 0.5rem;
  margin: 0 -0.5rem;
  border-radius: 7px;
  font-size: 0.86rem;
  font-weight: 600;
  color: var(--lc-ink-secondary);
  text-decoration: none;
  transition: background-color 130ms ease, color 130ms ease;
}

.lc-track-links a:hover {
  background: var(--lc-surface-subtle);
  color: var(--vp-c-brand-1);
}
</style>
