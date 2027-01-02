import fs from 'node:fs'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
import MiniSearch from 'minisearch'
import { defineConfig, type DefaultTheme } from 'vitepress'

const THIS_DIR = path.dirname(fileURLToPath(import.meta.url))
const DOCS_ROOT = path.resolve(THIS_DIR, '..')
const REPO_ROOT = path.resolve(DOCS_ROOT, '..')
const GITHUB_REPO = 'https://github.com/edynasty/LumenCortex'

const EXCLUDED_DOC_PREFIXES = [
  'reports/',
  'reviews/',
  'chat-archives/',
  '.vitepress/',
  'node_modules/',
]

function toPosix(p: string): string {
  return p.replace(/\\/g, '/')
}

function isExcludedDocsRel(relPosix: string): boolean {
  const normalized = relPosix.replace(/^\/+/, '')
  return EXCLUDED_DOC_PREFIXES.some(
    (prefix) => normalized === prefix.slice(0, -1) || normalized.startsWith(prefix)
  )
}

/**
 * Deterministic mapping from a physical docs-relative Markdown path
 * (e.g. "architecture/system-overview.zh-CN.md", "adr/README.zh-CN.md", "README.md")
 * to its virtual rewritten VitePress path.
 */
function rewriteDocPath(relPosix: string): string {
  const clean = toPosix(relPosix).replace(/^\/+/, '')
  if (clean === 'README.md') return 'catalog.md'
  if (clean === 'README.zh-CN.md') return 'zh/catalog.md'
  if (clean === 'index.zh-CN.md') return 'zh/index.md'
  if (clean.endsWith('/README.md')) {
    return clean.slice(0, -'README.md'.length) + 'index.md'
  }
  if (clean.endsWith('/README.zh-CN.md')) {
    return 'zh/' + clean.slice(0, -'README.zh-CN.md'.length) + 'index.md'
  }
  if (clean.endsWith('.zh-CN.md')) {
    return 'zh/' + clean.slice(0, -'.zh-CN.md'.length) + '.md'
  }
  return clean
}

function rewrittenPathToRoute(rewrittenMd: string): string {
  const clean = toPosix(rewrittenMd).replace(/^\/+/, '')
  if (clean === 'index.md') return '/'
  if (clean.endsWith('/index.md')) {
    return '/' + clean.slice(0, -'index.md'.length)
  }
  if (clean.endsWith('.md')) {
    return '/' + clean.slice(0, -'.md'.length)
  }
  return '/' + clean
}

function collectActiveRewrittenSet(dir: string): Set<string> {
  const found = new Set<string>()
  function walk(current: string) {
    for (const entry of fs.readdirSync(current, { withFileTypes: true })) {
      const abs = path.join(current, entry.name)
      const rel = toPosix(path.relative(DOCS_ROOT, abs))
      if (isExcludedDocsRel(rel)) continue
      if (entry.isDirectory()) {
        walk(abs)
      } else if (entry.isFile() && entry.name.endsWith('.md')) {
        found.add(rewriteDocPath(rel))
      }
    }
  }
  walk(dir)
  return found
}

const ACTIVE_REWRITTEN_ROUTES = collectActiveRewrittenSet(DOCS_ROOT)
const SOURCE_LINE_COUNT_CACHE = new Map<string, number>()

const CODE_CITE_RE =
  /^([A-Za-z0-9_.\-/]+\.(?:go|sql|ts|tsx|js|mjs|cjs|py|sh|yml|yaml|json|md)):(\d+)(?:[-–](\d+))?$/

function getRepoFileLineCount(repoRel: string): number {
  const cached = SOURCE_LINE_COUNT_CACHE.get(repoRel)
  if (cached !== undefined) return cached
  const abs = path.resolve(REPO_ROOT, repoRel)
  const rel = toPosix(path.relative(REPO_ROOT, abs))
  if (rel.startsWith('..') || path.isAbsolute(rel) || !fs.existsSync(abs)) {
    SOURCE_LINE_COUNT_CACHE.set(repoRel, -1)
    return -1
  }
  const stat = fs.statSync(abs)
  if (!stat.isFile()) {
    SOURCE_LINE_COUNT_CACHE.set(repoRel, -1)
    return -1
  }
  const count = fs.readFileSync(abs, 'utf8').split('\n').length
  SOURCE_LINE_COUNT_CACHE.set(repoRel, count)
  return count
}

function escapeHtmlAttr(str: string): string {
  return str
    .replace(/&/g, '&amp;')
    .replace(/"/g, '&quot;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
}

function resolveSingleLangFallback(rewrittenRel: string): {
  fallback: string
  note: string
} | null {
  const clean = toPosix(rewrittenRel)
  if (clean.startsWith('zh/')) {
    const enCounterpart = clean.slice(3)
    if (ACTIVE_REWRITTEN_ROUTES.has(enCounterpart)) return null
    let fallback = '/catalog'
    if (enCounterpart.startsWith('adr/')) fallback = '/adr/'
    else if (enCounterpart.startsWith('cognitive-core/')) fallback = '/cognitive-core/'
    else if (enCounterpart.startsWith('operations/')) fallback = '/operations/validation'
    return {
      fallback,
      note: '该历史治理/草案记录仅保留中文原始归档版本；可点击右侧返回英文规范目录。',
    }
  }

  const zhCounterpart = `zh/${clean}`
  if (ACTIVE_REWRITTEN_ROUTES.has(zhCounterpart)) return null

  if (clean === 'configuration-example.md') {
    return {
      fallback: '/zh/reference/go-provider',
      note: 'Shared bilingual YAML configuration reference (English & 简体中文 inline / 中英双语对照单页规范).',
    }
  }

  let fallback = '/zh/catalog'
  if (clean.startsWith('operations/')) fallback = '/zh/operations/validation'
  else if (clean.startsWith('cognitive-core/')) fallback = '/zh/cognitive-core/'
  else if (clean.startsWith('reference/')) fallback = '/zh/reference/security-and-trust'
  else if (clean.startsWith('adr/')) fallback = '/zh/adr/'

  return {
    fallback,
    note: 'Canonical single-language engineering record (published in English; use the link on the right to return to the 简体中文 section).',
  }
}

function isExternalOrAnchorHref(href: string): boolean {
  return (
    !href ||
    href.startsWith('#') ||
    href.startsWith('/') ||
    /^[a-zA-Z][a-zA-Z\d+\-.]*:/.test(href)
  )
}

function docIdToRewrittenMd(docId: string): string {
  const withoutHash = docId.split('#')[0]
  const rel = withoutHash.replace(/^\/LumenCortex\//, '')
  if (rel === '') return 'index.md'
  if (rel.endsWith('/')) return `${rel}index.md`
  return `${rel}.md`
}

function cjkAwareTokenize(text: string): string[] {
  if (typeof Intl !== 'undefined' && typeof Intl.Segmenter === 'function') {
    const seg = new Intl.Segmenter('zh-CN', { granularity: 'word' })
    const tokens: string[] = []
    for (const part of seg.segment(text)) {
      if (part.isWordLike) tokens.push(part.segment)
    }
    return tokens
  }
  return text.split(/[\s\-_/.,:;!?()[\]{}"'`<>]+/).filter(Boolean)
}

/**
 * VitePress's built-in localSearchPlugin resolves locale against the un-rewritten
 * physical path (`page`), placing `*.zh-CN.md` pages (rewritten to `zh/...`) under `root`.
 * This Vite plugin partitions the compiled MiniSearch index cleanly into `root` (English)
 * and `zh` (Simplified Chinese + shared single-language normative specs) for both dev and build.
 */
function bilingualLocalSearchSplitPlugin() {
  let cachedCombinedRaw = ''
  let cachedSplit: Promise<{ rootModule: string; zhModule: string }> | null = null

  async function partitionCombinedModule(rawExportCode: string) {
    if (rawExportCode === cachedCombinedRaw && cachedSplit) {
      return cachedSplit
    }
    cachedCombinedRaw = rawExportCode
    cachedSplit = (async () => {
      const jsonLiteral = rawExportCode
        .replace(/^\s*export\s+default\s+/, '')
        .replace(/;\s*$/, '')
      const fullIndexJson: string = JSON.parse(jsonLiteral)
      const parsed = JSON.parse(fullIndexJson) as {
        documentIds?: Record<string, string>
      }
      const allIds = Object.values(parsed.documentIds ?? {})
      const msOpts = {
        fields: ['title', 'titles', 'text'],
        storeFields: ['title', 'titles'],
        tokenize: cjkAwareTokenize,
      }

      const rootMs = MiniSearch.loadJSON(fullIndexJson, msOpts)
      const zhMs = MiniSearch.loadJSON(fullIndexJson, msOpts)

      for (const id of allIds) {
        const isZhDoc =
          id === '/LumenCortex/zh' || id.startsWith('/LumenCortex/zh/')
        if (isZhDoc) {
          rootMs.discard(id)
        } else {
          const rewrittenMd = docIdToRewrittenMd(id)
          if (ACTIVE_REWRITTEN_ROUTES.has(`zh/${rewrittenMd}`)) {
            zhMs.discard(id)
          }
        }
      }

      await Promise.all([rootMs.vacuum(), zhMs.vacuum()])
      return {
        rootModule: `export default ${JSON.stringify(JSON.stringify(rootMs))}`,
        zhModule: `export default ${JSON.stringify(JSON.stringify(zhMs))}`,
      }
    })()
    return cachedSplit
  }

  return {
    name: 'lc-bilingual-local-search-split',
    configResolved(resolvedConfig: { plugins: Array<{ name: string; load?: any }> }) {
      const lsPlugin = resolvedConfig.plugins.find(
        (p) => p.name === 'vitepress:local-search'
      )
      if (!lsPlugin || typeof lsPlugin.load !== 'function') return
      const origLoad = lsPlugin.load

      lsPlugin.load = async function (this: unknown, id: string, ...rest: unknown[]) {
        if (id === '/@localSearchIndex') {
          await origLoad.call(this, id, ...rest)
          return `export default {"root": () => import('@localSearchIndexroot'), "zh": () => import('@localSearchIndexzh')}`
        }
        if (id === '/@localSearchIndexroot') {
          const rawCode = (await origLoad.call(this, id, ...rest)) as string
          const { rootModule } = await partitionCombinedModule(rawCode)
          return rootModule
        }
        if (id === '/@localSearchIndexzh') {
          const rawCode = (await origLoad.call(
            this,
            '/@localSearchIndexroot',
            ...rest
          )) as string
          const { zhModule } = await partitionCombinedModule(rawCode)
          return zhModule
        }
        return origLoad.call(this, id, ...rest)
      }
    },
  }
}

function englishNav(): DefaultTheme.NavItem[] {
  return [
    { text: 'Overview', link: '/' },
    { text: 'Quickstart', link: '/getting-started' },
    {
      text: 'Architecture',
      items: [
        { text: 'Architecture Visuals', link: '/architecture/architecture-diagrams' },
        { text: 'System Overview', link: '/architecture/system-overview' },
        { text: 'Execution Flow', link: '/architecture/execution-flow' },
        { text: 'Implementation Principles', link: '/architecture/implementation-principles' },
        { text: 'Architecture Baseline', link: '/architecture/architecture' },
      ],
    },
    {
      text: 'Reference',
      items: [
        { text: 'Agent Harness', link: '/harness/' },
        { text: 'Agent Runtime', link: '/reference/agent-runtime' },
        { text: 'Workflow Contract', link: '/reference/workflow-contract' },
        { text: 'Data Model (0001–0056)', link: '/reference/data-model' },
        { text: 'Host Boundary (v1.25)', link: '/reference/host-boundary' },
        { text: 'Go Provider & Role Chains', link: '/reference/go-provider' },
        { text: 'Security & Trust', link: '/reference/security-and-trust' },
        { text: 'Cognitive Core v1.0', link: '/cognitive-core/' },
      ],
    },
    {
      text: 'Decisions',
      items: [
        { text: 'ADR Index (0001–0030)', link: '/adr/' },
        { text: 'ADR-0024 Context Projection', link: '/adr/0024-candidate-context-projection-and-budget-guards' },
        { text: 'ADR-0029 Managed Bots & Goals', link: '/adr/0029-managed-bots-and-continuous-goals' },
        { text: 'ADR-0030 Verifiable Delegation', link: '/adr/0030-verifiable-delegation-seats-and-merge-gates' },
        { text: 'Design Reasoning (DR-0001)', link: '/design-reasoning/' },
      ],
    },
    {
      text: 'Operations',
      items: [
        { text: 'Go Runtime Evidence Map', link: '/operations/go-runtime-evidence' },
        { text: 'Validation Status', link: '/operations/validation' },
        { text: 'Standalone Readiness', link: '/operations/standalone-readiness' },
        { text: 'Documentation Governance', link: '/operations/documentation-guide' },
        { text: '6-Layer Full Catalog', link: '/catalog' },
      ],
    },
  ]
}

function chineseNav(): DefaultTheme.NavItem[] {
  return [
    { text: '架构导览', link: '/zh/' },
    { text: '快速开始', link: '/zh/getting-started' },
    {
      text: '系统架构',
      items: [
        { text: '全景架构图集', link: '/zh/architecture/architecture-diagrams' },
        { text: '系统总体介绍', link: '/zh/architecture/system-overview' },
        { text: 'Agent 执行流程', link: '/zh/architecture/execution-flow' },
        { text: '核心实现原则', link: '/zh/architecture/implementation-principles' },
        { text: '架构演进基线', link: '/zh/architecture/architecture' },
      ],
    },
    {
      text: '技术参考',
      items: [
        { text: 'Agent Harness 执行框架', link: '/zh/harness/' },
        { text: 'Agent Runtime 规范', link: '/zh/reference/agent-runtime' },
        { text: 'Workflow Contract', link: '/zh/reference/workflow-contract' },
        { text: '数据模型 (0001–0056)', link: '/zh/reference/data-model' },
        { text: 'Host 边界契约 (v1.25)', link: '/zh/reference/host-boundary' },
        { text: 'Go Provider 与角色链', link: '/zh/reference/go-provider' },
        { text: '安全、信任与隔离', link: '/zh/reference/security-and-trust' },
        { text: 'Cognitive Core v1.0', link: '/zh/cognitive-core/' },
      ],
    },
    {
      text: '架构决策',
      items: [
        { text: 'ADR 索引 (0001–0030)', link: '/zh/adr/' },
        { text: 'ADR-0024 候选级上下文投影', link: '/zh/adr/0024-candidate-context-projection-and-budget-guards' },
        { text: 'ADR-0029 托管 Bot 与持续目标', link: '/zh/adr/0029-managed-bots-and-continuous-goals' },
        { text: 'ADR-0030 可验证工程交付', link: '/zh/adr/0030-verifiable-delegation-seats-and-merge-gates' },
        { text: '开放设计推理语料 (DR-0001)', link: '/zh/design-reasoning/' },
      ],
    },
    {
      text: '验证与目录',
      items: [
        { text: 'Go 源码与测试证据索引 (EN)', link: '/operations/go-runtime-evidence' },
        { text: '分层验证状态', link: '/zh/operations/validation' },
        { text: '独立运行就绪度与边界', link: '/zh/operations/standalone-readiness' },
        { text: '文档工程治理规范', link: '/zh/operations/documentation-guide' },
        { text: '6 层文档完整目录', link: '/zh/catalog' },
      ],
    },
  ]
}

function englishSidebar(): DefaultTheme.SidebarItem[] {
  return [
    {
      text: '1 · Mental Model & Start',
      collapsed: false,
      items: [
        { text: 'Portal Overview', link: '/' },
        { text: '5-Minute Quickstart', link: '/getting-started' },
        { text: 'Architecture Visuals', link: '/architecture/architecture-diagrams' },
        { text: 'System Overview', link: '/architecture/system-overview' },
        { text: 'End-to-End Execution Flow', link: '/architecture/execution-flow' },
        { text: 'Implementation Principles', link: '/architecture/implementation-principles' },
        { text: 'Architecture Baseline', link: '/architecture/architecture' },
      ],
    },
    {
      text: '2 · Runtime & Harness Contracts',
      collapsed: false,
      items: [
        { text: 'Agent Harness Overview', link: '/harness/' },
        { text: 'Harness Capabilities Matrix', link: '/harness/capabilities' },
        { text: 'Harness Roadmap', link: '/harness/roadmap' },
        { text: 'Agent Runtime', link: '/reference/agent-runtime' },
        { text: 'Workflow Contract', link: '/reference/workflow-contract' },
        { text: 'Data Model (0001–0056)', link: '/reference/data-model' },
        { text: 'Host Boundary & UDS (v1.25)', link: '/reference/host-boundary' },
        { text: 'Runtime Event Contract', link: '/reference/runtime-event-contract' },
        { text: 'Lifecycle Hooks', link: '/reference/runtime-hooks' },
        { text: 'Agent Hub & Coordination', link: '/reference/agent-hub' },
        { text: 'Agent Debugger & Replay', link: '/reference/agent-debugger' },
        { text: 'DAP Program Debugger', link: '/reference/dap-debugger' },
        { text: 'Persistent Python/JS Eval', link: '/reference/persistent-eval' },
      ],
    },
    {
      text: '3 · Providers, Config & Security',
      collapsed: false,
      items: [
        { text: 'Go Provider & Role Chains', link: '/reference/go-provider' },
        { text: 'Validated YAML Config Example', link: '/configuration-example' },
        { text: 'Plugins & MCP Templates', link: '/reference/plugins-mcp-templates' },
        { text: 'Security, Trust & Isolation', link: '/reference/security-and-trust' },
        { text: 'Linux Execution Broker', link: '/reference/execution-platform-security' },
      ],
    },
    {
      text: '4 · Cognitive Core & Context Space',
      collapsed: true,
      items: [
        { text: 'Cognitive Core v1.0 Overview', link: '/cognitive-core/' },
        { text: 'Unified Cognitive Architecture', link: '/cognitive-core/architecture' },
        { text: 'Capability & Entrypoint Matrix', link: '/cognitive-core/capabilities' },
        { text: 'Governor & Memory Lifecycle', link: '/cognitive-core/memory-lifecycle' },
        { text: 'Context & Evidence Semantics', link: '/reference/context-evidence' },
        { text: 'Attention Light Algorithm', link: '/reference/attention-light-algorithm' },
        { text: 'Public Go API', link: '/cognitive-core/COGNITIVE_CORE_API' },
        { text: 'Cognitive Data Model', link: '/cognitive-core/COGNITIVE_CORE_DATA_MODEL' },
        { text: 'Implementation Blueprint', link: '/cognitive-core/COGNITIVE_CORE_IMPLEMENTATION' },
        { text: 'Scope, Time & Evidence Contract', link: '/cognitive-core/SCOPE_TIME_EVIDENCE_CONTRACT' },
        { text: 'Experience Learning Design', link: '/cognitive-core/EXPERIENCE_LEARNING_DESIGN' },
        { text: 'Experience Validation Gate', link: '/cognitive-core/EXPERIENCE_LEARNING_VALIDATION' },
        { text: 'Cognitive Security Model', link: '/cognitive-core/COGNITIVE_CORE_SECURITY' },
        { text: 'Cognitive Test Plan & Storage', link: '/cognitive-core/COGNITIVE_CORE_TEST_PLAN' },
        { text: 'Finding Ledger', link: '/cognitive-core/finding-ledger' },
        { text: 'Cognitive Roadmap', link: '/cognitive-core/roadmap' },
      ],
    },
    {
      text: '5 · ADRs & Design Reasoning',
      collapsed: true,
      items: [
        { text: 'ADR Index (0001–0030)', link: '/adr/' },
        { text: 'Design Reasoning Corpus', link: '/design-reasoning/' },
        { text: 'DR-0001 Bot–Harness–Swarm Continuum', link: '/design-reasoning/0001-bot-harness-swarm-continuum' },
        {
          text: 'Active Platform ADRs (0023–0030)',
          collapsed: false,
          items: [
            { text: '0030 · Verifiable Delegation & Gates', link: '/adr/0030-verifiable-delegation-seats-and-merge-gates' },
            { text: '0029 · Managed Bots & Continuous Goals', link: '/adr/0029-managed-bots-and-continuous-goals' },
            { text: '0028 · External ACP Harnesses', link: '/adr/0028-external-acp-harnesses' },
            { text: '0027 · AnchorFold Light Context', link: '/adr/0027-anchorfold-light-context-architecture' },
            { text: '0026 · Host Platform & Stable Contract', link: '/adr/0026-host-platform-and-stable-host-contract' },
            { text: '0025 · Subagent Recovery Contract', link: '/adr/0025-subagent-recovery-contract' },
            { text: '0024 · Candidate Context Projection', link: '/adr/0024-candidate-context-projection-and-budget-guards' },
            { text: '0023 · Unified Cognitive Lifecycle', link: '/adr/0023-unified-cognitive-lifecycle' },
          ],
        },
        {
          text: 'Foundation ADRs (0001–0022)',
          collapsed: true,
          items: [
            { text: '0022 · Cognitive Execution Platform', link: '/adr/0022-cognitive-execution-platform' },
            { text: '0021 · Capability Registry & MCP', link: '/adr/0021-capability-registry-and-mcp-lifecycle' },
            { text: '0020 · Agent Notebook', link: '/adr/0020-agent-notebook' },
            { text: '0019 · Execution Runtime', link: '/adr/0019-execution-runtime' },
            { text: '0018 · Request Provenance & Fences', link: '/adr/0018-request-provenance-and-fences' },
            { text: '0017 · Approved Checks & Episodes', link: '/adr/0017-approved-checks-and-closed-episodes' },
            { text: '0016 · External State & Binding', link: '/adr/0016-external-state-and-workspace-binding' },
            { text: '0015 · Skill Discovery & Catalog', link: '/adr/0015-skill-discovery-and-catalog-loading' },
            { text: '0014 · Per-Call Ceiling Approval', link: '/adr/0014-per-call-approval-above-the-ceiling' },
            { text: '0013 · Project Inputs & Trust', link: '/adr/0013-project-inputs-and-workspace-trust' },
            { text: '0012 · Core Plugin Platform', link: '/adr/0012-core-plugin-platform' },
            { text: '0011 · OMP Session Import', link: '/adr/0011-omp-session-import' },
            { text: '0010 · Thread Notes & Recall', link: '/adr/0010-thread-notes-and-recall' },
            { text: '0009 · Agent Catalog & Model Lists', link: '/adr/0009-agent-catalog-and-model-lists' },
            { text: '0008 · Configurable Concurrency', link: '/adr/0008-configurable-agent-concurrency' },
            { text: '0007 · Cognitive Layer Status', link: '/adr/0007-cognitive-layer-status' },
            { text: '0006 · Task Context Resolution', link: '/adr/0006-task-context-resolution-and-conversational-execution' },
            { text: '0005 · Worktree Ownership', link: '/adr/0005-session-worktree-ownership-and-deletion' },
            { text: '0004 · M23 Model Runtime Decisions', link: '/adr/0004-m23-model-runtime-decisions' },
            { text: '0003 · Adaptive Control Plane', link: '/adr/0003-adaptive-cognitive-control-plane' },
            { text: '0002 · Bounded Memory Runtime', link: '/adr/0002-bounded-memory-runtime' },
            { text: '0001 · Go Runtime Migration', link: '/adr/0001-go-runtime-migration' },
            { text: '0000 · ADR Template', link: '/adr/0000-template' },
          ],
        },
      ],
    },
    {
      text: '6 · Verification, Limits & Catalog',
      collapsed: false,
      items: [
        { text: 'Go Runtime Evidence Map', link: '/operations/go-runtime-evidence' },
        { text: 'Validation Status (Slices A–E)', link: '/operations/validation' },
        { text: 'Standalone Readiness & Limits', link: '/operations/standalone-readiness' },
        { text: 'Documentation Governance', link: '/operations/documentation-guide' },
        { text: 'Retired Design Archive Hub', link: '/archive/' },
        { text: 'Full 6-Layer Catalog', link: '/catalog' },
      ],
    },
  ]
}

function chineseSidebar(): DefaultTheme.SidebarItem[] {
  return [
    {
      text: '1 · 核心心智模型与上手',
      collapsed: false,
      items: [
        { text: '架构导览首页', link: '/zh/' },
        { text: '5 分钟快速开始', link: '/zh/getting-started' },
        { text: '全景架构图集', link: '/zh/architecture/architecture-diagrams' },
        { text: '系统总体介绍', link: '/zh/architecture/system-overview' },
        { text: 'Agent 端到端执行流', link: '/zh/architecture/execution-flow' },
        { text: '核心实现原则', link: '/zh/architecture/implementation-principles' },
        { text: '架构演进基线', link: '/zh/architecture/architecture' },
      ],
    },
    {
      text: '2 · 运行时与执行框架契约',
      collapsed: false,
      items: [
        { text: 'Agent Harness 总览', link: '/zh/harness/' },
        { text: 'Harness 能力矩阵', link: '/zh/harness/capabilities' },
        { text: 'Harness 演进路线图', link: '/zh/harness/roadmap' },
        { text: 'Agent Runtime 核心规范', link: '/zh/reference/agent-runtime' },
        { text: 'Workflow Contract', link: '/zh/reference/workflow-contract' },
        { text: '数据模型与迁移 (0001–0056)', link: '/zh/reference/data-model' },
        { text: 'Host 边界与 UDS 守护进程 (1.25)', link: '/zh/reference/host-boundary' },
        { text: '运行时事件流契约', link: '/zh/reference/runtime-event-contract' },
        { text: '生命周期 Hooks', link: '/zh/reference/runtime-hooks' },
        { text: 'Agent Hub 协作中心', link: '/zh/reference/agent-hub' },
        { text: 'Agent Debugger 轨迹调试', link: '/zh/reference/agent-debugger' },
        { text: 'DAP 程序调试器', link: '/zh/reference/dap-debugger' },
        { text: '持久化 Python/JS Eval', link: '/zh/reference/persistent-eval' },
      ],
    },
    {
      text: '3 · 模型配置、扩展与安全边界',
      collapsed: false,
      items: [
        { text: 'Go Provider、角色链与缓存', link: '/zh/reference/go-provider' },
        { text: '受测完整 YAML 配置示例 (双语)', link: '/configuration-example' },
        { text: 'Plugin 与远程 MCP 配置模板', link: '/zh/reference/plugins-mcp-templates' },
        { text: '安全、信任与工作区隔离', link: '/zh/reference/security-and-trust' },
        { text: 'Linux 执行平台隔离 Broker (EN)', link: '/reference/execution-platform-security' },
      ],
    },
    {
      text: '4 · Cognitive Core 与上下文空间',
      collapsed: true,
      items: [
        { text: 'Cognitive Core v1.0 总览', link: '/zh/cognitive-core/' },
        { text: '统一认知架构说明', link: '/zh/cognitive-core/architecture' },
        { text: '能力与入口矩阵', link: '/zh/cognitive-core/capabilities' },
        { text: 'Governor 与记忆生命周期', link: '/zh/cognitive-core/memory-lifecycle' },
        { text: '上下文与证据语义契约', link: '/zh/reference/context-evidence' },
        { text: 'Attention Light 检索算法', link: '/zh/reference/attention-light-algorithm' },
        { text: '公开 Go API 规范', link: '/zh/cognitive-core/COGNITIVE_CORE_API' },
        { text: '认知图谱数据模型', link: '/zh/cognitive-core/COGNITIVE_CORE_DATA_MODEL' },
        { text: '工程实现蓝图', link: '/zh/cognitive-core/COGNITIVE_CORE_IMPLEMENTATION' },
        { text: '问题与结论台账 Finding Ledger (EN)', link: '/cognitive-core/finding-ledger' },
        { text: '认知核心路线图', link: '/zh/cognitive-core/roadmap' },
      ],
    },
    {
      text: '5 · 架构决策 (ADR) 与设计推演',
      collapsed: true,
      items: [
        { text: 'ADR 索引 (0001–0030)', link: '/zh/adr/' },
        { text: '开放设计推理语料库', link: '/zh/design-reasoning/' },
        { text: 'DR-0001 Bot–Harness–Swarm 连续谱', link: '/zh/design-reasoning/0001-bot-harness-swarm-continuum' },
        {
          text: '现行核心平台决策 (0023–0030)',
          collapsed: false,
          items: [
            { text: '0030 · 可验证工程交付与门禁', link: '/zh/adr/0030-verifiable-delegation-seats-and-merge-gates' },
            { text: '0029 · 托管 Bot 与持续目标', link: '/zh/adr/0029-managed-bots-and-continuous-goals' },
            { text: '0028 · 外部 ACP 引擎集成', link: '/zh/adr/0028-external-acp-harnesses' },
            { text: '0027 · AnchorFold 轻量上下文', link: '/zh/adr/0027-anchorfold-light-context-architecture' },
            { text: '0026 · Host 平台与稳定契约', link: '/zh/adr/0026-host-platform-and-stable-host-contract' },
            { text: '0025 · Subagent 恢复契约', link: '/zh/adr/0025-subagent-recovery-contract' },
            { text: '0024 · 候选级上下文投影与预算守卫', link: '/zh/adr/0024-candidate-context-projection-and-budget-guards' },
            { text: '0023 · 统一认知生命周期', link: '/zh/adr/0023-unified-cognitive-lifecycle' },
          ],
        },
        {
          text: '基础架构决策 (0001–0022)',
          collapsed: true,
          items: [
            { text: '0022 · 认知执行平台', link: '/zh/adr/0022-cognitive-execution-platform' },
            { text: '0021 · 能力注册表与 MCP 生命周期', link: '/zh/adr/0021-capability-registry-and-mcp-lifecycle' },
            { text: '0020 · Agent Notebook', link: '/zh/adr/0020-agent-notebook' },
            { text: '0019 · 执行运行时', link: '/zh/adr/0019-execution-runtime' },
            { text: '0018 · 请求溯源与来源围栏', link: '/zh/adr/0018-request-provenance-and-fences' },
            { text: '0017 · 获批检查与闭合回合', link: '/zh/adr/0017-approved-checks-and-closed-episodes' },
            { text: '0016 · 外部状态存储与工作区绑定', link: '/zh/adr/0016-external-state-and-workspace-binding' },
            { text: '0015 · 技能发现与目录加载', link: '/zh/adr/0015-skill-discovery-and-catalog-loading' },
            { text: '0014 · 超上限单次调用审批', link: '/zh/adr/0014-per-call-approval-above-the-ceiling' },
            { text: '0013 · 项目输入与工作区信任', link: '/zh/adr/0013-project-inputs-and-workspace-trust' },
            { text: '0012 · Core 插件平台', link: '/zh/adr/0012-core-plugin-platform' },
            { text: '0011 · OMP 会话导入', link: '/zh/adr/0011-omp-session-import' },
            { text: '0010 · 线程笔记与召回', link: '/zh/adr/0010-thread-notes-and-recall' },
            { text: '0009 · Agent 目录与模型列表', link: '/zh/adr/0009-agent-catalog-and-model-lists' },
            { text: '0008 · 可配置并发控制', link: '/zh/adr/0008-configurable-agent-concurrency' },
            { text: '0007 · 认知层演进状态', link: '/zh/adr/0007-cognitive-layer-status' },
            { text: '0006 · 任务上下文解析与会话执行', link: '/zh/adr/0006-task-context-resolution-and-conversational-execution' },
            { text: '0005 · 会话工作树归属与清理', link: '/zh/adr/0005-session-worktree-ownership-and-deletion' },
            { text: '0004 · M23 模型运行时决策', link: '/zh/adr/0004-m23-model-runtime-decisions' },
            { text: '0003 · 自适应认知控制平面', link: '/zh/adr/0003-adaptive-cognitive-control-plane' },
            { text: '0002 · 有界内存运行时', link: '/zh/adr/0002-bounded-memory-runtime' },
            { text: '0001 · Go 运行时迁移', link: '/zh/adr/0001-go-runtime-migration' },
            { text: '0000 · ADR 模板', link: '/zh/adr/0000-template' },
          ],
        },
      ],
    },
    {
      text: '6 · 实证核验、限制与全量索引',
      collapsed: false,
      items: [
        { text: 'Go 运行时源码与测试证据 (EN)', link: '/operations/go-runtime-evidence' },
        { text: '分层验证状态 (Slices A–E)', link: '/zh/operations/validation' },
        { text: '独立运行就绪度与明确限制', link: '/zh/operations/standalone-readiness' },
        { text: '文档工程治理规范', link: '/zh/operations/documentation-guide' },
        { text: '退役设计历史归档入口', link: '/zh/archive/' },
        { text: '6 层文档完整目录', link: '/zh/catalog' },
      ],
    },
  ]
}

export default defineConfig({
  title: 'LumenCortex',
  description:
    'Cognitive Coding-Agent Runtime & Wails Workspace — Bounded Context, Provenance Memory, Verifiable Execution.',
  base: '/LumenCortex/',
  cleanUrls: true,
  lastUpdated: true,
  ignoreDeadLinks: false,

  srcExclude: [
    'reports/**',
    'reviews/**',
    'chat-archives/**',
    '**/node_modules/**',
  ],

  sitemap: {
    hostname: 'https://edynasty.github.io/LumenCortex/',
  },

  vite: {
    plugins: [bilingualLocalSearchSplitPlugin()],
  },

  head: [
    ['link', { rel: 'icon', type: 'image/svg+xml', href: '/LumenCortex/logo.svg' }],
    ['meta', { name: 'theme-color', content: '#0a1732' }],
  ],

  rewrites(id) {
    return rewriteDocPath(id)
  },

  transformPageData(pageData) {
    const info = resolveSingleLangFallback(pageData.relativePath)
    if (info) {
      pageData.frontmatter.localeFallback = info.fallback
      pageData.frontmatter.sharedLangNote = info.note
    }
  },

  markdown: {
    math: true,

    preConfig(md) {
      // 1. Resolve physical relative links in canonical docs/ before VitePress's virtual-path linkPlugin:
      //    - Active docs/*.md targets -> canonical root-relative portal route (preserving cross-locale & shared-EN links)
      //    - Go/SQL/Desktop source files, .mmd/.json/.png downloads & excluded archives -> verified GitHub blob/tree URLs
      md.core.ruler.after('inline', 'lc_physical_repo_links', (state) => {
        const realPath: string | undefined =
          state.env?.realPath ||
          (state.env?.relativePath ? path.join(DOCS_ROOT, state.env.relativePath) : undefined)
        if (!realPath) return

        const callerDir = path.dirname(realPath)
        const callerIsZh = realPath.endsWith('.zh-CN.md')

        for (const blockToken of state.tokens) {
          if (blockToken.type !== 'inline' || !blockToken.children) continue

          for (const token of blockToken.children) {
            if (token.type !== 'link_open') continue
            const hrefIdx = token.attrIndex('href')
            if (hrefIdx < 0 || !token.attrs) continue
            const rawHref = token.attrs[hrefIdx][1]?.trim() ?? ''
            if (isExternalOrAnchorHref(rawHref)) continue

            const hashIdx = rawHref.indexOf('#')
            const anchor = hashIdx >= 0 ? rawHref.slice(hashIdx) : ''
            const withoutHash = hashIdx >= 0 ? rawHref.slice(0, hashIdx) : rawHref
            const queryIdx = withoutHash.indexOf('?')
            const rawRelPath = queryIdx >= 0 ? withoutHash.slice(0, queryIdx) : withoutHash
            if (!rawRelPath) continue

            let decodedRel = rawRelPath
            try {
              decodedRel = decodeURIComponent(rawRelPath)
            } catch {
              // Keep raw string if malformed percent sequence
            }

            const absTarget = path.resolve(callerDir, decodedRel)

            // Tag .mmd diagram links on the enclosing inline token so lc_diagram_auto_embed can render them live
            if (
              absTarget.endsWith('.mmd') &&
              toPosix(path.relative(DOCS_ROOT, absTarget)).startsWith('diagrams/') &&
              fs.existsSync(absTarget)
            ) {
              blockToken.meta = blockToken.meta || {}
              const list: string[] = blockToken.meta.mmdTargets || []
              if (!list.includes(absTarget)) list.push(absTarget)
              blockToken.meta.mmdTargets = list
            }

            if (!fs.existsSync(absTarget)) {
              throw new Error(
                `[LumenCortex Docs] Broken relative link "${rawHref}" in ${toPosix(
                  path.relative(REPO_ROOT, realPath)
                )} (resolved to missing path ${toPosix(path.relative(REPO_ROOT, absTarget))})`
              )
            }

            const stat = fs.statSync(absTarget)
            const relToDocs = toPosix(path.relative(DOCS_ROOT, absTarget))
            const insideDocs =
              relToDocs !== '' && !relToDocs.startsWith('..') && !path.isAbsolute(relToDocs)
            const isDocsRoot = absTarget === DOCS_ROOT

            // Case A: Active Markdown page (or directory with README) inside published docs/
            if ((insideDocs && !isExcludedDocsRel(relToDocs)) || isDocsRoot) {
              if (stat.isFile() && relToDocs.endsWith('.md')) {
                const rewritten = rewriteDocPath(relToDocs)
                token.attrs[hrefIdx][1] = rewrittenPathToRoute(rewritten) + anchor
                continue
              }
              if (stat.isDirectory()) {
                const zhReadme = path.join(absTarget, 'README.zh-CN.md')
                const enReadme = path.join(absTarget, 'README.md')
                let chosenAbs = ''
                if (callerIsZh && fs.existsSync(zhReadme)) chosenAbs = zhReadme
                else if (fs.existsSync(enReadme)) chosenAbs = enReadme
                else if (fs.existsSync(zhReadme)) chosenAbs = zhReadme

                if (chosenAbs) {
                  const chosenRel = toPosix(path.relative(DOCS_ROOT, chosenAbs))
                  const rewritten = rewriteDocPath(chosenRel)
                  token.attrs[hrefIdx][1] = rewrittenPathToRoute(rewritten) + anchor
                  continue
                }
              }
            }

            // Case B: Repository source code, SQL migrations, Desktop docs, .mmd/.json/.png assets, or excluded engineering archives
            const relToRepo = toPosix(path.relative(REPO_ROOT, absTarget))
            if (!relToRepo.startsWith('..') && !path.isAbsolute(relToRepo)) {
              const kind = stat.isDirectory() ? 'tree' : 'blob'
              const suffix = relToRepo ? `/${relToRepo}` : ''
              token.attrs[hrefIdx][1] = `${GITHUB_REPO}/${kind}/main${suffix}${anchor}`
              if (kind === 'blob' && /^#L\d+(-L\d+)?$/.test(anchor)) {
                token.attrJoin('class', 'lc-code-cite')
              }
            }
          }
        }
      })

      // 1b. RepoWiki-style verified inline code citations (`path/to/file.go:10-40`)
      //     Verifies file existence and exact line bounds on disk at build time and
      //     renders a clickable GitHub line-anchored pill without touching unverified prose.
      md.core.ruler.after('lc_physical_repo_links', 'lc_repowiki_code_citations', (state) => {
        for (const blockToken of state.tokens) {
          if (blockToken.type !== 'inline' || !blockToken.children) continue

          let linkDepth = 0
          const updated: typeof blockToken.children = []

          for (const child of blockToken.children) {
            if (child.type === 'link_open') {
              linkDepth += 1
              updated.push(child)
              continue
            }
            if (child.type === 'link_close') {
              linkDepth = Math.max(0, linkDepth - 1)
              updated.push(child)
              continue
            }

            if (child.type === 'code_inline' && linkDepth === 0) {
              const match = CODE_CITE_RE.exec(child.content.trim())
              if (match) {
                const repoRel = match[1]
                const startLine = Number(match[2])
                const endLine = match[3] ? Number(match[3]) : startLine
                const totalLines = getRepoFileLineCount(repoRel)
                if (totalLines > 0 && startLine >= 1 && endLine >= startLine && endLine <= totalLines) {
                  const anchor =
                    endLine > startLine ? `#L${startLine}-L${endLine}` : `#L${startLine}`
                  const lineBadge =
                    endLine > startLine ? `L${startLine}–${endLine}` : `L${startLine}`
                  const url = `${GITHUB_REPO}/blob/main/${repoRel}${anchor}`
                  const tooltip = `Verified source: ${repoRel} (${lineBadge} / ${totalLines} lines)`

                  const htmlTok = new state.Token('html_inline', '', 0)
                  htmlTok.content =
                    `<a class="lc-code-cite" href="${escapeHtmlAttr(url)}" target="_blank" rel="noopener noreferrer" title="${escapeHtmlAttr(tooltip)}">` +
                    `<span class="lc-cite-path">${escapeHtmlAttr(repoRel)}</span>` +
                    `<span class="lc-cite-lines">${lineBadge}</span></a>`
                  updated.push(htmlTok)
                  continue
                }
              }
            }

            updated.push(child)
          }

          blockToken.children = updated
        }
      })

      // 2. Auto-append collapsible interactive MermaidDiagram right below paragraphs referencing docs/diagrams/*.mmd
      md.core.ruler.after('lc_repowiki_code_citations', 'lc_diagram_auto_embed', (state) => {
        const nextTokens: typeof state.tokens = []
        const seenMmdInFile = new Set<string>()

        for (let i = 0; i < state.tokens.length; i++) {
          const tok = state.tokens[i]
          nextTokens.push(tok)

          if (
            tok.type === 'inline' &&
            tok.meta?.mmdTargets?.length &&
            i + 1 < state.tokens.length &&
            state.tokens[i + 1].type === 'paragraph_close'
          ) {
            // Push paragraph_close first, then inject collapsible <MermaidDiagram> blocks
            i += 1
            nextTokens.push(state.tokens[i])

            for (const absMmd of tok.meta.mmdTargets as string[]) {
              if (seenMmdInFile.has(absMmd)) continue
              seenMmdInFile.add(absMmd)
              const mmdSource = fs.readFileSync(absMmd, 'utf8')
              const relTitle = toPosix(path.relative(DOCS_ROOT, absMmd))
              const htmlTok = new state.Token('html_block', '', 0)
              htmlTok.content = `<MermaidDiagram :collapsible="true" title="${relTitle}" encoded="${encodeURIComponent(
                mmdSource
              )}" />\n`
              nextTokens.push(htmlTok)
            }
          }
        }

        state.tokens = nextTokens
      })
    },

    config(md) {
      const defaultFence =
        md.renderer.rules.fence ||
        ((tokens, idx, options, _env, self) => self.renderToken(tokens, idx, options))

      md.renderer.rules.fence = (tokens, idx, options, env, self) => {
        const token = tokens[idx]
        const lang = token.info.trim().split(/\s+/)[0]
        if (lang === 'mermaid') {
          return `<MermaidDiagram :collapsible="false" encoded="${encodeURIComponent(
            token.content
          )}" />\n`
        }
        return defaultFence(tokens, idx, options, env, self)
      }
    },
  },

  themeConfig: {
    logo: '/logo.svg',
    siteTitle: 'LumenCortex',

    socialLinks: [{ icon: 'github', link: GITHUB_REPO }],

    search: {
      provider: 'local',
      options: {
        detailedView: true,
        miniSearch: {
          options: {
            tokenize: (text: string) => {
              if (typeof Intl !== 'undefined' && typeof Intl.Segmenter === 'function') {
                const seg = new Intl.Segmenter('zh-CN', { granularity: 'word' })
                const out: string[] = []
                for (const part of seg.segment(text)) {
                  if (part.isWordLike) out.push(part.segment)
                }
                return out
              }
              return text.split(/[\s\-_/.,:;!?()[\]{}"'`<>]+/).filter(Boolean)
            },
          },
          searchOptions: {
            fuzzy: 0.2,
            prefix: true,
            tokenize: (text: string) => {
              if (typeof Intl !== 'undefined' && typeof Intl.Segmenter === 'function') {
                const seg = new Intl.Segmenter('zh-CN', { granularity: 'word' })
                const out: string[] = []
                for (const part of seg.segment(text)) {
                  if (part.isWordLike) out.push(part.segment)
                }
                return out
              }
              return text.split(/[\s\-_/.,:;!?()[\]{}"'`<>]+/).filter(Boolean)
            },
          },
        },
        locales: {
          zh: {
            translations: {
              button: {
                buttonText: '搜索文档与契约',
                buttonAriaLabel: '搜索文档与契约',
              },
              modal: {
                displayDetails: '显示详细摘要',
                resetButtonTitle: '清空查询',
                backButtonTitle: '关闭搜索',
                noResultsText: '未找到匹配的架构或参考条目',
                footer: {
                  selectText: '跳转',
                  selectKeyAriaLabel: '回车跳转',
                  navigateText: '上下选择',
                  navigateUpKeyAriaLabel: '上移',
                  navigateDownKeyAriaLabel: '下移',
                  closeText: '关闭',
                  closeKeyAriaLabel: 'Esc 关闭',
                },
              },
            },
          },
        },
      },
    },

    outline: {
      level: [2, 3],
    },
  },

  locales: {
    root: {
      label: 'English',
      lang: 'en-US',
      themeConfig: {
        nav: englishNav(),
        sidebar: englishSidebar(),
        outline: {
          level: [2, 3],
          label: 'On this page',
        },
        editLink: {
          pattern: ({ filePath }) => `https://github.com/edynasty/LumenCortex/blob/main/docs/${filePath}`,
          text: 'View canonical Markdown source on GitHub',
        },
        lastUpdated: {
          text: 'Last updated',
        },
        docFooter: {
          prev: 'Previous',
          next: 'Next',
        },
        footer: {
          message: 'Rendered directly from canonical docs/ Markdown · MIT Licensed',
          copyright: 'Copyright © LumenCortex Contributors',
        },
      },
    },
    zh: {
      label: '简体中文',
      lang: 'zh-CN',
      link: '/zh/',
      title: 'LumenCortex',
      description: '认知型编程 Agent 运行时与 Wails 原生工作台 — 有界上下文、可溯源记忆与确定性验证门禁。',
      themeConfig: {
        nav: chineseNav(),
        sidebar: chineseSidebar(),
        outline: {
          level: [2, 3],
          label: '本页目录',
        },
        editLink: {
          pattern: ({ filePath }) => `https://github.com/edynasty/LumenCortex/blob/main/docs/${filePath}`,
          text: '在 GitHub 查看权威 Markdown 源文件',
        },
        lastUpdated: {
          text: '最后更新于',
        },
        docFooter: {
          prev: '上一篇',
          next: '下一篇',
        },
        returnToTopLabel: '回到顶部',
        sidebarMenuLabel: '文档导航',
        darkModeSwitchLabel: '外观主题',
        lightModeSwitchTitle: '切换至浅色模式',
        darkModeSwitchTitle: '切换至深色模式',
        footer: {
          message: '直接构建自 docs/ 权威双语 Markdown 源文件 · MIT 开源许可',
          copyright: 'Copyright © LumenCortex Contributors',
        },
      },
    },
  },
})
