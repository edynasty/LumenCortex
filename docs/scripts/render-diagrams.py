#!/usr/bin/env python3
"""
Deterministic publication-grade bilingual architecture diagram renderer for LumenCortex.
Generates 8 English (*.png) and 8 Simplified Chinese (*.zh-CN.png) 2x Retina blueprints
into docs/assets/architecture/ using headless Chrome via Playwright.
"""

from __future__ import annotations

import os
import sys
from pathlib import Path
from playwright.sync_api import sync_playwright

REPO_ROOT = Path(__file__).resolve().parents[2]
OUT_DIR = REPO_ROOT / "docs" / "assets" / "architecture"
CHROME_PATH = "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"

BASE_CSS = r"""
* { box-sizing: border-box; margin: 0; padding: 0; }
body {
  background: #ffffff;
  font-family: "Inter", -apple-system, BlinkMacSystemFont, "SF Pro Display", "PingFang SC", "Hiragino Sans GB", "Microsoft YaHei", sans-serif;
  color: #0f172a;
  -webkit-font-smoothing: antialiased;
  text-rendering: optimizeLegibility;
}
.canvas {
  width: 1440px;
  background: #fafbfd;
  background-image: radial-gradient(rgba(15, 23, 42, 0.065) 1px, transparent 1px);
  background-size: 20px 20px;
  padding: 36px 40px 32px;
  position: relative;
}
.header {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 24px;
  padding-bottom: 22px;
  margin-bottom: 24px;
  border-bottom: 1.5px solid rgba(15, 23, 42, 0.09);
}
.h-left { display: flex; flex-direction: column; gap: 6px; }
.h-meta { display: flex; align-items: center; gap: 10px; }
.num-badge {
  display: inline-flex;
  align-items: center;
  padding: 3px 10px;
  border-radius: 999px;
  background: #0b1b36;
  color: #e0f2fe;
  font-family: "SF Mono", "JetBrains Mono", ui-monospace, monospace;
  font-size: 11px;
  font-weight: 700;
  letter-spacing: 0.06em;
}
.cat-tag {
  font-size: 11.5px;
  font-weight: 700;
  letter-spacing: 0.04em;
  text-transform: uppercase;
  color: #0369a1;
}
.h-title {
  font-size: 25px;
  font-weight: 800;
  letter-spacing: -0.025em;
  color: #0b1220;
  line-height: 1.2;
}
.h-sub {
  font-size: 13.5px;
  color: #475569;
  line-height: 1.45;
  max-width: 860px;
}
.h-right {
  display: flex;
  flex-direction: column;
  align-items: flex-end;
  gap: 8px;
  flex-shrink: 0;
}
.baseline-pill {
  padding: 5px 12px;
  border-radius: 8px;
  background: #ffffff;
  border: 1px solid #dbe4f0;
  font-family: "SF Mono", "JetBrains Mono", ui-monospace, monospace;
  font-size: 11px;
  font-weight: 600;
  color: #334155;
  box-shadow: 0 1px 2px rgba(15, 23, 42, 0.04);
}
.legend {
  display: flex;
  align-items: center;
  gap: 14px;
  font-size: 11.5px;
  color: #475569;
}
.leg-item { display: inline-flex; align-items: center; gap: 6px; font-weight: 600; }
.leg-solid { width: 16px; height: 10px; border-radius: 3px; border: 1.8px solid #0284c7; background: #e0f2fe; }
.leg-dashed { width: 16px; height: 10px; border-radius: 3px; border: 1.6px dashed #64748b; background: #f1f5f9; }
.leg-warn { width: 16px; height: 10px; border-radius: 3px; border: 1.8px solid #be123c; background: #ffe4e6; }

/* Reusable Structural Containers */
.zone {
  border-radius: 14px;
  padding: 16px 18px 18px;
  border: 1.5px solid #cbd5e1;
  background: rgba(255, 255, 255, 0.86);
  position: relative;
}
.zone-title {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  margin-bottom: 12px;
  padding-bottom: 8px;
  border-bottom: 1px solid rgba(15, 23, 42, 0.07);
}
.zone-label {
  font-size: 12.5px;
  font-weight: 800;
  letter-spacing: 0.03em;
  text-transform: uppercase;
}
.zone-hint {
  font-size: 11.5px;
  font-weight: 600;
  color: #64748b;
}

/* Color Themes for Zones */
.z-navy   { background: linear-gradient(180deg, #f8fafd 0%, #f1f5fb 100%); border-color: #bfcfe6; }
.z-navy   .zone-label { color: #0f294a; }
.z-indigo { background: linear-gradient(180deg, #f8f9ff 0%, #eef2ff 100%); border-color: #c7d2fe; }
.z-indigo .zone-label { color: #3730a3; }
.z-cyan   { background: linear-gradient(180deg, #f4fdfe 0%, #ecfeff 100%); border-color: #a5f3fc; }
.z-cyan   .zone-label { color: #0e7490; }
.z-emerald{ background: linear-gradient(180deg, #f3fdf8 0%, #ecfdf5 100%); border-color: #a7f3d0; }
.z-emerald .zone-label { color: #047857; }
.z-violet { background: linear-gradient(180deg, #faf7ff 0%, #f5f3ff 100%); border-color: #ddd6fe; }
.z-violet .zone-label { color: #6d28d9; }
.z-amber  { background: linear-gradient(180deg, #fffdf5 0%, #fffbeb 100%); border-color: #fde68a; }
.z-amber  .zone-label { color: #b45309; }
.z-rose   { background: linear-gradient(180deg, #fff8f9 0%, #fff1f2 100%); border-color: #fecdd3; }
.z-rose   .zone-label { color: #be123c; }
.z-slate  { background: #f8fafc; border-color: #cbd5e1; border-style: dashed; }
.z-slate  .zone-label { color: #475569; }

/* Nodes / Cards */
.card {
  background: #ffffff;
  border: 1.25px solid #dbe4f0;
  border-radius: 10px;
  padding: 11px 13px;
  box-shadow: 0 2px 6px rgba(15, 23, 42, 0.045);
  display: flex;
  flex-direction: column;
  gap: 5px;
}
.card.dark-card {
  background: linear-gradient(145deg, #0d2240 0%, #091529 100%);
  border-color: #1e3a5f;
  color: #f8fafc;
}
.card.dark-card .c-title { color: #ffffff; }
.card.dark-card .c-desc { color: #cbd5e1; }
.card.dark-card .cite { background: rgba(56, 189, 248, 0.14); border-color: rgba(56, 189, 248, 0.35); color: #7dd3fc; }

.card.dashed {
  background: #f8fafc;
  border: 1.5px dashed #94a3b8;
  box-shadow: none;
}
.card.accent-indigo  { border-left: 3.5px solid #4338ca; }
.card.accent-cyan    { border-left: 3.5px solid #0891b2; }
.card.accent-emerald { border-left: 3.5px solid #059669; }
.card.accent-violet  { border-left: 3.5px solid #7c3aed; }
.card.accent-amber   { border-left: 3.5px solid #d97706; }
.card.accent-rose    { border-left: 3.5px solid #e11d48; }
.card.accent-navy    { border-left: 3.5px solid #1e3a5f; }
.card.accent-slate   { border-left: 3.5px solid #64748b; }

.c-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 6px;
}
.c-title {
  font-size: 13.5px;
  font-weight: 750;
  color: #0f172a;
  line-height: 1.28;
}
.c-tag {
  font-family: "SF Mono", "JetBrains Mono", ui-monospace, monospace;
  font-size: 10px;
  font-weight: 700;
  padding: 2px 6px;
  border-radius: 4px;
  background: #f1f5f9;
  color: #334155;
  flex-shrink: 0;
}
.c-tag.t-indigo { background: #e0e7ff; color: #3730a3; }
.c-tag.t-cyan   { background: #cffafe; color: #155e75; }
.c-tag.t-emerald{ background: #d1fae5; color: #065f46; }
.c-tag.t-violet { background: #ede9fe; color: #5b21b6; }
.c-tag.t-rose   { background: #ffe4e6; color: #9f1239; }
.c-tag.t-amber  { background: #fef3c7; color: #92400e; }
.c-tag.t-slate  { background: #e2e8f0; color: #475569; }

.c-desc {
  font-size: 12px;
  line-height: 1.45;
  color: #475569;
}
.c-list {
  list-style: none;
  display: flex;
  flex-direction: column;
  gap: 3px;
  font-size: 11.8px;
  color: #334155;
  line-height: 1.42;
}
.c-list li::before {
  content: "•";
  color: #0284c7;
  font-weight: 700;
  margin-right: 6px;
}
.cite-row {
  display: flex;
  flex-wrap: wrap;
  gap: 5px;
  margin-top: 4px;
}
.cite {
  display: inline-flex;
  align-items: center;
  padding: 2px 6px;
  border-radius: 5px;
  background: #f1f5f9;
  border: 1px solid #dbe4f0;
  font-family: "SF Mono", "JetBrains Mono", ui-monospace, monospace;
  font-size: 9.6px;
  font-weight: 600;
  color: #0369a1;
  white-space: nowrap;
}

/* Flow Connectors (pure CSS/SVG clean structural arrows) */
.arrow-down {
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 10px;
  padding: 6px 0;
}
.arrow-pill {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  padding: 3px 11px;
  border-radius: 999px;
  background: #ffffff;
  border: 1px solid #cbd5e1;
  font-size: 11.5px;
  font-weight: 700;
  color: #1e293b;
  box-shadow: 0 1px 3px rgba(15, 23, 42, 0.05);
}
.arrow-pill.p-rose { background: #fff1f2; border-color: #fda4af; color: #9f1239; }
.arrow-pill.p-indigo { background: #eef2ff; border-color: #a5b4fc; color: #3730a3; }
.arrow-pill.p-emerald { background: #ecfdf5; border-color: #6ee7b7; color: #065f46; }
.arrow-pill.p-cyan { background: #ecfeff; border-color: #67e8f9; color: #155e75; }

.step-arrow {
  display: flex;
  align-items: center;
  justify-content: center;
  color: #64748b;
  flex-shrink: 0;
}

.footer-bar {
  margin-top: 20px;
  padding-top: 12px;
  border-top: 1px solid rgba(15, 23, 42, 0.08);
  display: flex;
  align-items: center;
  justify-content: space-between;
  font-size: 11.5px;
  color: #64748b;
}
.footer-bar strong { color: #1e293b; }

/* Grid Helpers */
.g-2 { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 12px; }
.g-3 { display: grid; grid-template-columns: repeat(3, minmax(0, 1fr)); gap: 12px; }
.g-4 { display: grid; grid-template-columns: repeat(4, minmax(0, 1fr)); gap: 12px; }
.g-5 { display: grid; grid-template-columns: repeat(5, minmax(0, 1fr)); gap: 10px; }
.g-6 { display: grid; grid-template-columns: repeat(6, minmax(0, 1fr)); gap: 10px; }
.stack { display: flex; flex-direction: column; gap: 10px; }
.row { display: flex; align-items: stretch; gap: 12px; }
.grow { flex: 1; min-width: 0; }
"""

ARROW_R_SVG = '<svg width="24" height="24" viewBox="0 0 24 24" fill="none"><path d="M4 12h14m0 0-5-5m5 5-5 5" stroke="#475569" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"/></svg>'
ARROW_D_SVG = '<svg width="20" height="20" viewBox="0 0 20 20" fill="none"><path d="M10 3v12m0 0-4.5-4.5M10 15l4.5-4.5" stroke="#0369a1" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"/></svg>'
ARROW_D_ROSE = '<svg width="20" height="20" viewBox="0 0 20 20" fill="none"><path d="M10 3v12m0 0-4.5-4.5M10 15l4.5-4.5" stroke="#be123c" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"/></svg>'


def wrap_doc(num: str, cat: str, title: str, subtitle: str, lang: str, body: str, footer_note: str) -> str:
    is_zh = lang == "zh"
    leg_solid = "已实现（主干实证）" if is_zh else "Implemented (Mainline)"
    leg_dashed = "计划中 / 显式禁用" if is_zh else "Planned / Explicitly Disabled"
    leg_warn = "隔离围栏 / 拒绝路径" if is_zh else "Isolation Airgap / Reject Path"
    baseline = "Core 0.4.1-preview · Go 1.25 · Host API 1.25 · SQLite 0001–0056"
    footer_left = (
        "<strong>LumenCortex 架构蓝图</strong> · 代码行号均核验自当前主干仓库"
        if is_zh
        else "<strong>LumenCortex Architecture Blueprint</strong> · Code line ranges verified against mainline Go &amp; SQL sources"
    )
    return f"""<!doctype html>
<html lang="{'zh-CN' if is_zh else 'en'}">
<head><meta charset="utf-8"><style>{BASE_CSS}</style></head>
<body>
  <div id="stage" class="canvas">
    <div class="header">
      <div class="h-left">
        <div class="h-meta">
          <span class="num-badge">{num}</span>
          <span class="cat-tag">{cat}</span>
        </div>
        <h1 class="h-title">{title}</h1>
        <p class="h-sub">{subtitle}</p>
      </div>
      <div class="h-right">
        <div class="baseline-pill">{baseline}</div>
        <div class="legend">
          <span class="leg-item"><span class="leg-solid"></span>{leg_solid}</span>
          <span class="leg-item"><span class="leg-warn"></span>{leg_warn}</span>
          <span class="leg-item"><span class="leg-dashed"></span>{leg_dashed}</span>
        </div>
      </div>
    </div>
    {body}
    <div class="footer-bar">
      <span>{footer_left}</span>
      <span>{footer_note}</span>
    </div>
  </div>
</body>
</html>"""


def build_01_system_architecture(lang: str) -> str:
    z = lang == "zh"
    body = f"""
    <!-- Band 1: Entry Surfaces -->
    <div class="zone z-navy">
      <div class="zone-title">
        <span class="zone-label">{'01 · 入口表面层（Entry Surfaces）' if z else '01 · Entry Surfaces'}</span>
        <span class="zone-hint">{'唯一正式生产运行时：纯 Go cmd/lcx（Desktop 严守 DT-08）' if z else 'Sole production runtime: pure Go cmd/lcx (Desktop enforces DT-08)'}</span>
      </div>
      <div class="g-4">
        <div class="card dark-card">
          <div class="c-head"><span class="c-title">{'Desktop Wails 原生工作台' if z else 'LumenCortex Desktop (Wails)'}</span><span class="c-tag t-cyan">DT-08</span></div>
          <p class="c-desc">{'macOS Wails v2 + React/TS 桌面端；全量 Wails 绑定仅通过受管 UDS 通信，Go 侧保持 0 coreCalls。' if z else 'macOS Wails v2 + React/TS workspace; all Wails bindings talk exclusively over managed UDS with 0 coreCalls.'}</p>
          <div class="cite-row"><span class="cite">desktop/internal/backend/daemon.go:92-164</span></div>
        </div>
        <div class="card dark-card">
          <div class="c-head"><span class="c-title">{'独立 CLI / 守护进程' if z else 'Standalone CLI & Daemon'}</span><span class="c-tag t-emerald">cmd/lcx</span></div>
          <p class="c-desc">{'统一二进制入口：agent / resume / sessions / bot / goal / dispatch / cognition / update / health。' if z else 'Single Go executable for agent, resume, sessions, bot, goal, dispatch, cognition, update, and health.'}</p>
          <div class="cite-row"><span class="cite">cmd/lcx/main.go:25-78</span></div>
        </div>
        <div class="card dark-card">
          <div class="c-head"><span class="c-title">{'ACP v1 协议服务端' if z else 'Stdio ACP v1 Server'}</span><span class="c-tag t-indigo">ACP v1</span></div>
          <p class="c-desc">{'面向 Paseo、Zed 与外部 IDE/桥接器的 stdio ACP v1 服务端；支持 workspace / read-only 权限模式。' if z else 'Stdio ACP v1 server for Paseo, Zed, and editor bridges with workspace / read-only permission modes.'}</p>
          <div class="cite-row"><span class="cite">cmd/lcx/main.go:46-57</span></div>
        </div>
        <div class="card dark-card">
          <div class="c-head"><span class="c-title">{'外部 ACP 执行引擎' if z else 'External ACP Harnesses'}</span><span class="c-tag t-amber">ADR-0028</span></div>
          <p class="c-desc">{'在受信任工作区调度 OMP / Antigravity / OpenCode 或自定义 ACP 引擎，保留独立进程与计费边界。' if z else 'Launches OMP, Antigravity, OpenCode, or registered ACP v1 executors under explicit trust & billing boundaries.'}</p>
          <div class="cite-row"><span class="cite">internal/acpclient/launch.go:70-194</span></div>
        </div>
      </div>
    </div>

    <div class="arrow-down">
      {ARROW_D_SVG}
      <span class="arrow-pill p-indigo">{'受管本地 UDS 协议 · Host API v1.25 / Wire 1.0 · hostapi/version.go:1-24' if z else 'Managed Local UDS IPC · Host API v1.25 / Wire 1.0 · hostapi/version.go:1-24'}</span>
      {ARROW_D_SVG}
    </div>

    <!-- Band 2: Control & Autonomy Plane -->
    <div class="zone z-indigo">
      <div class="zone-title">
        <span class="zone-label">{'02 · Go Core 控制与自治平面（Control & Autonomy Plane）' if z else '02 · Go Core Control & Autonomy Plane'}</span>
        <span class="zone-hint">{'确定性编排、权限仲裁、持久化监督与可验证多槽交付' if z else 'Deterministic orchestration, authority checks, run supervision & verifiable delegation'}</span>
      </div>
      <div class="g-4">
        <div class="card accent-indigo">
          <div class="c-head"><span class="c-title">{'Runtime Engine 与运行监督' if z else 'Runtime Engine & Supervisor'}</span><span class="c-tag t-indigo">Engine</span></div>
          <p class="c-desc">{'执掌工作区打开、运行锁、取消传播、重启对账与明确终态收敛，确保未完成运行永不伪装成功。' if z else 'Owns workspace opening, run locks, cancellation, restart reconciliation, and fail-closed terminal states.'}</p>
          <div class="cite-row"><span class="cite">runtime/engine.go:125-234</span><span class="cite">runtime/engine.go:671-706</span></div>
        </div>
        <div class="card accent-indigo">
          <div class="c-head"><span class="c-title">{'Workflow Contract 与权限策略' if z else 'Workflow Contract & Policy'}</span><span class="c-tag t-indigo">Gates</span></div>
          <p class="c-desc">{'基于 Facts / Actions / Routes / Gates 计算每步合法工具白名单与放行条件，拒绝模型越权自证。' if z else 'Enforces Facts, Actions, Routes, and Human/Condition Gates to bound per-step tool authority.'}</p>
          <div class="cite-row"><span class="cite">internal/workflow/runtime.go:60-175</span></div>
        </div>
        <div class="card accent-indigo">
          <div class="c-head"><span class="c-title">{'托管 Bot Home、Goal 与哨兵' if z else 'Managed Bots, Goals & Sentinel'}</span><span class="c-tag t-indigo">ADR-0029</span></div>
          <p class="c-desc">{'持久化 Bot 权威版本、持续目标战役（Campaign）、定时 Routine、Sentinel Card 审批与通知投递（Slice 1–4）。' if z else 'Durable Bot Homes, continuous Goals, Watch/Routines, Sentinel Cards, and notifications (Slices 1–4).'} </p>
          <div class="cite-row"><span class="cite">cmd/lcx/main.go:60-67</span></div>
        </div>
        <div class="card accent-indigo">
          <div class="c-head"><span class="c-title">{'可验证委托、席位与合流门禁' if z else 'Verifiable Delegation & Merge Gates'}</span><span class="c-tag t-indigo">ADR-0030</span></div>
          <p class="c-desc">{'多槽批派发、互斥席位（bot_roster_seats）、隔离上下文盲审裁决与 Evaluator CAS 交付门禁（Slice A–E）。' if z else 'Multi-slot batches, exclusive roster seats, blind review verdicts, and Evaluator CAS merge gates (Slices A–E).'} </p>
          <div class="cite-row"><span class="cite">internal/session/roster.go:74-226</span><span class="cite">internal/session/dispatch_home_merge.go:148-315</span></div>
        </div>
      </div>
    </div>

    <div class="arrow-down">
      {ARROW_D_SVG}
      <span class="arrow-pill p-emerald">{'执行与工具调用（沙箱 + 修订号 CAS）' if z else 'Sandboxed Tool Calls & Revision-CAS Editing'}</span>
      <span class="arrow-pill p-cyan">{'候选级确定性投影 · 预算守卫 · 溯源召回' if z else 'Deterministic Candidate Projection · Budget Guards · Scoped Recall'}</span>
      {ARROW_D_SVG}
    </div>

    <!-- Band 3: Split Execution Plane + Cognitive/Context Plane -->
    <div class="g-2" style="gap: 16px;">
      <div class="zone z-emerald">
        <div class="zone-title">
          <span class="zone-label">{'03A · 执行、编辑与运行时集成平面' if z else '03A · Execution, Editing & Tool Runtime'}</span>
          <span class="zone-hint">{'零盲写 · 有界输出 · 沙箱校验' if z else 'Revision-CAS · Bounded IO · Sandboxed Checks'}</span>
        </div>
        <div class="g-2">
          <div class="card accent-emerald">
            <div class="c-head"><span class="c-title">{'Editing Engine（CAS + Go AST）' if z else 'Editing Engine (CAS & Go AST)'}</span></div>
            <p class="c-desc">{'Hashline 锚点、陈旧修订号拒写、写租约与多文件原子提交。' if z else 'Hashline anchors, stale-revision rejection, write leases, and atomic multi-file commits.'}</p>
            <div class="cite-row"><span class="cite">internal/editing/engine.go:454-576</span></div>
          </div>
          <div class="card accent-emerald">
            <div class="c-head"><span class="c-title">{'Provider 适配器与角色链' if z else 'Provider Adapters & Role Chains'}</span></div>
            <p class="c-desc">{'原生支持 Responses / Messages / Chat、前缀缓存与预算熔断。' if z else 'Native Responses, Messages & Chat wire adapters, prompt caching, and spend caps.'}</p>
            <div class="cite-row"><span class="cite">internal/agent/budget.go:49-106</span></div>
          </div>
          <div class="card accent-emerald">
            <div class="c-head"><span class="c-title">{'沙箱验证器（Seatbelt / bwrap）' if z else 'Sandboxed Evaluator (Seatbelt / bwrap)'}</span></div>
            <p class="c-desc">{'隔离执行 Guard + Acceptance 检查命令，产出可复核指纹裁决。' if z else 'Isolated Guard & Acceptance check execution with reproducible fingerprints.'}</p>
            <div class="cite-row"><span class="cite">internal/evaluator/candidate_sandbox.go:223-309</span></div>
          </div>
          <div class="card accent-emerald">
            <div class="c-head"><span class="c-title">{'LSP · MCP · Skills · DAP · Eval' if z else 'LSP · MCP · Skills · DAP · Eval'}</span></div>
            <p class="c-desc">{'按需 select_mcp 发现、LSP 符号跳转、DAP 调试会话与持久化 Python/JS Eval 内核。' if z else 'On-demand select_mcp discovery, LSP symbols, DAP sessions, and persistent Python/JS Eval.'}</p>
            <div class="cite-row"><span class="cite">internal/agent/verifygate.go:51-265</span></div>
          </div>
        </div>
      </div>

      <div class="zone z-cyan">
        <div class="zone-title">
          <span class="zone-label">{'03B · 上下文空间与 Cognitive Core v1.0' if z else '03B · Context Space & Cognitive Core v1.0'}</span>
          <span class="zone-hint">{'有界注意力 · 可溯源记忆 · 非越权' if z else 'Bounded Attention · Provenance Graph · Advisory'}</span>
        </div>
        <div class="g-2">
          <div class="card accent-cyan">
            <div class="c-head"><span class="c-title">{'候选级投影与 ContextEpoch' if z else 'Candidate Projection & ContextEpoch'}</span></div>
            <p class="c-desc">{'按模型窗口预算确定性组装前缀、AnchorFold 折叠与锚定纪元。' if z else 'Deterministic per-candidate window projection, AnchorFold, and epoch anchors.'}</p>
            <div class="cite-row"><span class="cite">internal/agent/send.go:110-216</span><span class="cite">internal/agent/context_epoch.go:35-180</span></div>
          </div>
          <div class="card accent-cyan">
            <div class="c-head"><span class="c-title">{'请求信封与来源围栏' if z else 'Request Envelopes & Source Fences'}</span></div>
            <p class="c-desc">{'单事务核验 source_fences、写入 request_envelopes，撤销态立即隔离。' if z else 'Single-tx source_fences validation and request_envelopes lineage tracking.'}</p>
            <div class="cite-row"><span class="cite">internal/agent/envelope.go:410-584</span><span class="cite">internal/session/fences.go:60-136</span></div>
          </div>
          <div class="card accent-cyan">
            <div class="c-head"><span class="c-title">{'持久化认知图谱（cognition_*）' if z else 'Persistent Context Graph (cognition_*)'}</span></div>
            <p class="c-desc">{'显式区分 Scope / Time / Evidence / Belief，未知与冲突绝不冒充事实。' if z else 'Models Scope, Time, Evidence, and Belief—unknown or conflicting claims never pose as facts.'}</p>
            <div class="cite-row"><span class="cite">internal/session/cognitive_graph.go:72-193</span></div>
          </div>
          <div class="card accent-cyan">
            <div class="c-head"><span class="c-title">{'受验经验与 Host Governor' if z else 'Verified Experience & Host Governor'}</span></div>
            <p class="c-desc">{'经验复用须经获批检查实证；Host 独占生命周期治理（Curator/Epoch 禁用）。' if z else 'Experience reuse requires host-approved checks; Host-only Governor (Curator/Epoch off).'} </p>
            <div class="cite-row"><span class="cite">internal/session/experience.go:177-298</span><span class="cite">internal/cognition/governor.go:331-465</span></div>
          </div>
        </div>
      </div>
    </div>

    <div class="arrow-down">
      {ARROW_D_SVG}
      <span class="arrow-pill">{'WAL 原子落盘（无 fts5 依赖）' if z else 'Atomic SQLite WAL Persistence (No fts5)'}</span>
      {ARROW_D_ROSE}
      <span class="arrow-pill p-rose">{'展示思考单向隔离气闸：reasoning_text 仅作历史展示，绝不回流上下文 · internal/session/display_thoughts.go:15-104' if z else 'One-Way Display-Thought Airgap: reasoning_text is history-only, never re-fed · internal/session/display_thoughts.go:15-104'}</span>
    </div>

    <!-- Band 4: Durable Persistence & Worktrees -->
    <div class="zone z-violet">
      <div class="zone-title">
        <span class="zone-label">{'04 · 持久化存储、展示思考隔离与受管工作树' if z else '04 · Durable Storage, Isolation & Managed Worktrees'}</span>
        <span class="zone-hint">{'Schema 0001–0056 · $XDG_STATE_HOME/lumencortex/' if z else 'Schema 0001–0056 · External State under $XDG_STATE_HOME/lumencortex/'}</span>
      </div>
      <div class="g-4">
        <div class="card accent-violet">
          <div class="c-head"><span class="c-title">{'SQLite WAL（0001–0056）' if z else 'SQLite WAL (0001–0056)'}</span><span class="c-tag t-violet">0056</span></div>
          <p class="c-desc">{'sessions(context_base_seq)、request_envelopes、source_fences、bot_*、dispatch_*、cognition_*。' if z else 'sessions(context_base_seq), request_envelopes, source_fences, bot_*, dispatch_*, cognition_*.'}</p>
          <div class="cite-row"><span class="cite">internal/migrate/sql/0056_context_base_seq.sql:1-8</span></div>
        </div>
        <div class="card accent-rose">
          <div class="c-head"><span class="c-title">{'展示思考独立展示列' if z else 'Display-Thought Column'}</span><span class="c-tag t-rose">Airgap</span></div>
          <p class="c-desc">{'session_messages.reasoning_text 严格隔离；不入提示词、压缩、交接与恢复。' if z else 'session_messages.reasoning_text strictly isolated from prompts, compaction, handoffs & recovery.'}</p>
          <div class="cite-row"><span class="cite">internal/session/display_thoughts.go:15-104</span></div>
        </div>
        <div class="card accent-emerald">
          <div class="c-head"><span class="c-title">{'受管 Git Worktree 与 CAS 交付引用' if z else 'Managed Worktrees & CAS Refs'}</span><span class="c-tag t-emerald">Git CAS</span></div>
          <p class="c-desc">{'按 Session / 委托席位隔离检出，仅凭通过验证的提交对象发布本地交付引用。' if z else 'Per-session and per-seat isolated checkouts publishing local CAS delivery refs on verified commits.'}</p>
          <div class="cite-row"><span class="cite">internal/dispatch/delivery.go:5-25</span></div>
        </div>
        <div class="card dashed accent-slate">
          <div class="c-head"><span class="c-title">{'向量检索与物理冷热分层' if z else 'Vector Index & Physical Cold Tiers'}</span><span class="c-tag t-slate">{'计划中' if z else 'Planned'}</span></div>
          <p class="c-desc">{'当前明确不宣称向量 Embedding 检索或独立物理冷存储层，避免能力边界失真。' if z else 'Explicitly not claimed on mainline; logical tiers and deterministic lexical/graph recall are used today.'}</p>
        </div>
      </div>
    </div>
    """
    return wrap_doc(
        "01 / 08",
        "System Architecture" if not z else "系统总体拓扑",
        "LumenCortex 统一单仓系统总体架构" if z else "LumenCortex Unified Monorepo System Architecture",
        (
            "展示纯 Go 生产运行时、Desktop Wails（DT-08）、Workflow/Bot 控制面、执行与认知双引擎及 SQLite 0001–0056 持久化分层边界。"
            if z
            else "Layered topology spanning entry surfaces, DT-08 UDS daemon, deterministic control & delegation, execution/cognitive engines, and SQLite WAL 0001–0056."
        ),
        lang,
        body,
        "docs/architecture/system-overview.zh-CN.md" if z else "docs/architecture/system-overview.md",
    )


def build_02_execution_flow(lang: str) -> str:
    z = lang == "zh"
    body = f"""
    <!-- Row 1: Stages 1 -> 2 -> 3 -> 4 -->
    <div class="zone z-indigo">
      <div class="zone-title">
        <span class="zone-label">{'主干回合管线 · 前半程：准入、确定性投影与流式推理' if z else 'Turn Loop Pipeline · Phase A: Admission, Deterministic Projection & Streaming'}</span>
        <span class="zone-hint">{'无模型调用即可提前拦截待审批门禁 · 所有请求均具原子溯源信封' if z else 'Pending approvals halt before any LLM call · Every model turn has an atomic provenance envelope'}</span>
      </div>
      <div class="row" style="align-items: center;">
        <div class="card dark-card grow">
          <div class="c-head"><span class="c-title">{'01 · 目标 / 恢复 / 委托工单' if z else '01 · Goal / Resume / Ticket'}</span><span class="c-tag t-cyan">Entry</span></div>
          <p class="c-desc">{'加载 Session、ContextEpoch（context_base_seq）、source_fences 与 Workflow Contract。' if z else 'Load Session, ContextEpoch (context_base_seq), source_fences, and active Workflow Contract.'}</p>
          <div class="cite-row"><span class="cite">internal/agent/loop.go:220-355</span><span class="cite">internal/agent/context_epoch.go:62-143</span></div>
        </div>
        <div class="step-arrow">{ARROW_R_SVG}</div>
        <div class="card accent-amber grow">
          <div class="c-head"><span class="c-title">{'02 · 审批 / 人工门禁预检' if z else '02 · Approval / Human Gate'}</span><span class="c-tag t-amber">Pre-LLM</span></div>
          <p class="c-desc">{'若存在待人工确认的 Sentinel Card 或 Workflow Gate，直接落盘 paused/awaiting_card 并返回，零模型消耗。' if z else 'If a human gate or Sentinel Card is pending, persist paused/awaiting_card immediately with zero LLM spend.'}</p>
          <div class="cite-row"><span class="cite">internal/workflow/runtime.go:389-416</span></div>
        </div>
        <div class="step-arrow">{ARROW_R_SVG}</div>
        <div class="card accent-cyan grow">
          <div class="c-head"><span class="c-title">{'03 · 候选级上下文投影' if z else '03 · Candidate Projection'}</span><span class="c-tag t-cyan">ADR-0024</span></div>
          <p class="c-desc">{'按候选模型窗口预算拼装稳定 System 前缀、TaskState、AnchorFold / MoveLight 与有界近期历史。' if z else 'Build deterministic prefix, TaskState, AnchorFold / MoveLight cues, and budgeted transcript window.'}</p>
          <div class="cite-row"><span class="cite">internal/agent/send.go:110-289</span></div>
        </div>
        <div class="step-arrow">{ARROW_R_SVG}</div>
        <div class="card accent-indigo grow">
          <div class="c-head"><span class="c-title">{'04 · 单事务信封准入' if z else '04 · Envelope Admission'}</span><span class="c-tag t-indigo">writeTx</span></div>
          <p class="c-desc">{'核验 source_fences、记录引用摘要与模型路由指纹，在单个 SQLite 事务内原子写入 request_envelopes。' if z else 'Verify source_fences, record ref & route digests, and atomically commit request_envelopes in one tx.'}</p>
          <div class="cite-row"><span class="cite">internal/agent/envelope.go:498-584</span></div>
        </div>
      </div>
    </div>

    <div class="arrow-down">
      {ARROW_D_SVG}
      <span class="arrow-pill p-emerald">{'Provider 流式推理 & 角色回退链 · 分离展示思考与正文 · internal/agent/budget.go:72-156' if z else 'Provider Stream & Role Failover · Split Visible Thoughts vs Answer · internal/agent/budget.go:72-156'}</span>
      {ARROW_D_ROSE}
      <span class="arrow-pill p-rose">{'展示思考仅写 session_messages.reasoning_text（单向隔离）' if z else 'Visible thoughts write only to session_messages.reasoning_text'}</span>
    </div>

    <!-- Row 2: Dual Branches (Tool Call Loop vs Completion & Verification Gate) -->
    <div class="g-2" style="gap: 16px;">
      <div class="zone z-emerald">
        <div class="zone-title">
          <span class="zone-label">{'分支 A · 模型请求工具调用（Tool Execution Loop）' if z else 'Branch A · Model Emits Tool Calls (Tool Loop)'}</span>
          <span class="zone-hint">{'观察结果落盘后回流阶段 03' if z else 'Persists observation & loops back to Stage 03'}</span>
        </div>
        <div class="stack">
          <div class="card accent-indigo">
            <div class="c-head"><span class="c-title">{'05A · 权限、写租约与 Action 白名单核验' if z else '05A · Permission, Lease & Action Allowlist'}</span><span class="c-tag t-indigo">Guard</span></div>
            <p class="c-desc">{'校验工作区信任、超上限单次审批（ADR-0014）、工具预算额度与 Workflow 当前 Action 允许列表。' if z else 'Enforces workspace trust, per-call ceiling approval (ADR-0014), spend room, and Workflow Action allowlist.'}</p>
            <div class="cite-row"><span class="cite">internal/workflow/runtime.go:60-92</span><span class="cite">internal/agent/budget.go:49-66</span></div>
          </div>
          <div class="card accent-emerald">
            <div class="c-head"><span class="c-title">{'06A · 受控执行工具并持久化观察与 Fact' if z else '06A · Execute Tool & Persist Observation / Facts'}</span><span class="c-tag t-emerald">Tools</span></div>
            <p class="c-desc">{'执行 read / CAS edit / Go AST / bounded shell / LSP / MCP / DAP / Eval；写入来源溯源并推进 Workflow Route。' if z else 'Runs read, CAS edit, Go AST, bounded shell, LSP, MCP, DAP, or Eval; persists provenance & advances Workflow.'}</p>
            <div class="cite-row"><span class="cite">internal/agent/loop.go:185-218</span><span class="cite">internal/editing/engine.go:454-576</span></div>
          </div>
        </div>
      </div>

      <div class="zone z-rose">
        <div class="zone-title">
          <span class="zone-label">{'分支 B · 模型提交终稿（Completion & Verification Gate）' if z else 'Branch B · Model Proposes Final Answer (Verification Gate)'}</span>
          <span class="zone-hint">{'通过才允许合流 · 失败则钉住纠偏反馈回到阶段 03' if z else 'Pass settles run · Fail pins corrective feedback & loops to Stage 03'}</span>
        </div>
        <div class="stack">
          <div class="card accent-rose">
            <div class="c-head"><span class="c-title">{'05B · Workflow + Evaluator（Guard & Acceptance + 盲审）' if z else '05B · Workflow + Evaluator (Guard, Acceptance & Blind Review)'}</span><span class="c-tag t-rose">Verify</span></div>
            <p class="c-desc">{'在隔离沙箱执行必选验收检查并校验独立盲审裁决；若未满足，拒绝结束并将有界修复指令钉入 TaskState / ContextEpoch。' if z else 'Runs sandboxed required checks and validates blind review verdicts; on failure, rejects exit and pins bounded repair notice.'}</p>
            <div class="cite-row"><span class="cite">internal/agent/verifygate.go:51-265</span><span class="cite">internal/evaluator/evaluator.go:251-322</span></div>
          </div>
          <div class="card dark-card">
            <div class="c-head"><span class="c-title">{'06B · 锚定终稿 / 发布 CAS 交付引用并结算运行' if z else '06B · Commit Anchored Answer / CAS Delivery Ref & Settle'}</span><span class="c-tag t-emerald">Terminal</span></div>
            <p class="c-desc">{'推进 context_base_seq、关闭 request_envelopes 终态、结算受验经验提案，并按需发布本地 CAS 交付引用。' if z else 'Advances context_base_seq, settles request_envelopes, commits verified Experience proposals, and publishes CAS delivery ref.'}</p>
            <div class="cite-row"><span class="cite">internal/session/context_epoch.go:60-107</span><span class="cite">internal/agent/loop.go:1617-1703</span></div>
          </div>
        </div>
      </div>
    </div>
    """
    return wrap_doc(
        "02 / 08",
        "Execution Loop" if not z else "单轮执行与验证闭环",
        "Agent 端到端单轮执行与确定性验证门禁闭环" if z else "End-to-End Agent Turn Loop & Deterministic Verification Gates",
        (
            "完整刻画从任务准入、候选级上下文投影、原子信封落盘、流式思考隔离、工具执行循环到 Guard/Acceptance 门禁结算的每一道不变量。"
            if z
            else "Traces every runtime invariant from admission and candidate projection through transactional envelopes, display-thought isolation, tools, and completion gates."
        ),
        lang,
        body,
        "docs/architecture/execution-flow.zh-CN.md" if z else "docs/architecture/execution-flow.md",
    )


def build_03_dual_plane(lang: str) -> str:
    z = lang == "zh"
    body = f"""
    <div class="row" style="gap: 16px;">
      <!-- Left Plane: Workflow & Verifiable Merge Gates -->
      <div class="zone z-indigo grow">
        <div class="zone-title">
          <span class="zone-label">{'左平面 · Workflow 与可验证交付控制面' if z else 'Left Plane · Workflow & Verifiable Merge Gates'}</span>
          <span class="zone-hint">{'回答：此刻什么合法、什么证据算数？' if z else 'Answers: What is legal & proven?'}</span>
        </div>
        <div class="stack">
          <div class="card accent-indigo">
            <div class="c-head"><span class="c-title">{'权威边界、写租约与预算预留' if z else 'Authority, Leases & Budget Reservations'}</span><span class="c-tag t-indigo">Rule 1</span></div>
            <p class="c-desc">{'由 Host/Runtime 持有权威版本号、文件写租约与 Token/费用上限；工具超出上限必须触发单次审批或拒绝执行。' if z else 'Host/Runtime owns authority revisions, write leases, and token/spend caps; exceeding limits requires explicit approval.'}</p>
            <div class="cite-row"><span class="cite">internal/agent/budget.go:49-106</span></div>
          </div>
          <div class="card accent-indigo">
            <div class="c-head"><span class="c-title">{'确定性 Facts、Routes 与工具白名单' if z else 'Deterministic Facts, Routes & Tool Allowlists'}</span><span class="c-tag t-indigo">Rule 2</span></div>
            <p class="c-desc">{'每个 Workflow 阶段严格限定可用工具集合与写路径；路由推进只认真实工具观察与审批记录。' if z else 'Each Workflow stage constrains allowed tools and write paths; routes advance only on verified tool observations.'}</p>
            <div class="cite-row"><span class="cite">internal/workflow/runtime.go:60-252</span></div>
          </div>
          <div class="card accent-indigo">
            <div class="c-head"><span class="c-title">{'Evaluator 沙箱检查 + 独立盲审 + CAS 合流' if z else 'Evaluator Checks + Blind Review + CAS Merge'}</span><span class="c-tag t-indigo">Rule 3</span></div>
            <p class="c-desc">{'Guard + Acceptance 检查在独立沙箱运行，盲审在隔离上下文裁决；全部通过后才允许更新 CAS 交付引用。' if z else 'Sandboxed Guard + Acceptance checks plus isolated blind review govern every CAS delivery ref publication.'}</p>
            <div class="cite-row"><span class="cite">internal/evaluator/evaluator.go:251-322</span><span class="cite">internal/session/dispatch_home_merge.go:196-315</span></div>
          </div>
        </div>
      </div>

      <!-- Center Firewall: Strict Orthogonality Barrier -->
      <div class="zone z-rose" style="width: 310px; flex-shrink: 0; display: flex; flex-direction: column; justify-content: space-between;">
        <div class="zone-title">
          <span class="zone-label">{'硬正交隔离防火墙' if z else 'Orthogonality Firewall'}</span>
          <span class="zone-hint">{'严禁越权' if z else 'Non-Negotiable'}</span>
        </div>
        <div class="stack">
          <div class="card dark-card">
            <div class="c-head"><span class="c-title">{'执行枢纽：隔离 Worktree 与工具' if z else 'Execution Hub: Isolated Worktree'}</span></div>
            <p class="c-desc">{'左平面授予执行许可，执行产生经核验的真实代码变更与观察证据，再向两侧分别提交状态。' if z else 'Left plane authorizes execution; real tool observations feed deterministic Workflow facts and provenance-checked Cognition.'}</p>
            <div class="cite-row"><span class="cite">internal/agent/loop.go:55-218</span></div>
          </div>
          <div class="card accent-rose">
            <div class="c-head"><span class="c-title">{'四条不可突破铁律' if z else 'Four Hard Invariants'}</span><span class="c-tag t-rose">MUST</span></div>
            <ul class="c-list">
              <li>{'记忆/经验可提供建议，绝不可覆盖 Workflow 门禁或工具权限。' if z else 'Memory informs decisions; it never overrides Workflow gates or tool allowlists.'}</li>
              <li>{'Workflow 放行绝不采信模型口头宣称，只认沙箱与审查实证。' if z else 'Workflow never trusts model self-claims—only sandbox checks & blind reviews.'}</li>
              <li>{'展示思考 reasoning_text 永不进入任一平面的模型输入。' if z else 'Display thoughts (reasoning_text) never enter either plane’s model input.'}</li>
              <li>{'被撤销来源经 source_fences 立即阻断所有下游消费。' if z else 'Revoked sources are immediately blocked downstream via source_fences.'}</li>
            </ul>
            <div class="cite-row"><span class="cite">internal/session/fences.go:60-136</span></div>
          </div>
        </div>
      </div>

      <!-- Right Plane: Cognitive & Context Space -->
      <div class="zone z-cyan grow">
        <div class="zone-title">
          <span class="zone-label">{'右平面 · 认知图谱与有界上下文平面' if z else 'Right Plane · Cognitive & Context Plane'}</span>
          <span class="zone-hint">{'回答：记住什么证据、本轮关注什么？' if z else 'Answers: What is remembered & attended?'}</span>
        </div>
        <div class="stack">
          <div class="card accent-cyan">
            <div class="c-head"><span class="c-title">{'持久化 Context Graph 与来源溯源' if z else 'Persistent Context Graph & Provenance'}</span><span class="c-tag t-cyan">Memory</span></div>
            <p class="c-desc">{'节点严格标注 Scope / Time / Evidence / Belief 版本；冲突、过期与未知状态显式建模，拒绝幻觉式共识。' if z else 'Nodes carry Scope, Time, Evidence, and Belief revisions; stale, conflicting, and unknown claims stay explicit.'}</p>
            <div class="cite-row"><span class="cite">internal/session/cognitive_graph.go:72-193</span></div>
          </div>
          <div class="card accent-cyan">
            <div class="c-head"><span class="c-title">{'Scoped Recall · MoveLight · 受验经验' if z else 'Scoped Recall, MoveLight & Experience'}</span><span class="c-tag t-cyan">Light</span></div>
            <p class="c-desc">{'按任务焦点执行有界词法/图谱/LSP 召回；受验经验复用必须关联获批检查实证，重启后安全结算不重放工具。' if z else 'Task-focused bounded recall across graph, workspace, and LSP; Experience reuse requires approved check proof.'}</p>
            <div class="cite-row"><span class="cite">internal/agent/movelight.go:116-231</span><span class="cite">internal/session/experience.go:177-298</span></div>
          </div>
          <div class="card accent-cyan">
            <div class="c-head"><span class="c-title">{'Host 独占 Governor + AnchorFold 投影' if z else 'Host-Only Governor & AnchorFold Budget'}</span><span class="c-tag t-cyan">Bounded</span></div>
            <p class="c-desc">{'生命周期分层、归档与撤销仅由 Host 在修订号检查下执行；每轮输入受候选窗口硬预算约束。' if z else 'Tiering, archival, and revocation run strictly in Host transactions; every LLM input stays strictly budgeted.'}</p>
            <div class="cite-row"><span class="cite">internal/cognition/governor.go:331-465</span><span class="cite">internal/agent/send.go:110-216</span></div>
          </div>
        </div>
      </div>
    </div>
    """
    return wrap_doc(
        "03 / 08",
        "Dual Control Plane" if not z else "双控制平面正交架构",
        "Workflow 合法性控制面 × Cognitive 有界认知面正交分离" if z else "Workflow Legality Plane × Cognitive Bounded-Attention Plane",
        (
            "阐明 LumenCortex 为什么把“确定性权限与验证门禁”与“可溯源认知记忆”拆成两个严格正交的平面，并以隔离防火墙阻断记忆越权。"
            if z
            else "Shows why deterministic task legality and provenance-backed memory stay strictly orthogonal behind a verification and source-fence firewall."
        ),
        lang,
        body,
        "docs/reference/workflow-contract.zh-CN.md" if z else "docs/reference/workflow-contract.md",
    )


def build_04_persistence(lang: str) -> str:
    z = lang == "zh"
    body = f"""
    <!-- Top Row: 3 Logical State Writers + Restart/Reconcile Gate -->
    <div class="g-4">
      <div class="card accent-cyan">
        <div class="c-head"><span class="c-title">{'认知状态写入域' if z else 'Cognitive State Writers'}</span><span class="c-tag t-cyan">0014–0032</span></div>
        <p class="c-desc">{'图谱节点/边修订、观察记录、受验经验提案、应用与决策审计，全部受修订号与围栏保护。' if z else 'Graph revisions, observations, Experience proposals, applications, and decisions under revision & fence guards.'}</p>
        <div class="cite-row"><span class="cite">internal/session/cognitive_graph.go:72-193</span></div>
      </div>
      <div class="card accent-emerald">
        <div class="c-head"><span class="c-title">{'会话、信封与展示思考写入域' if z else 'Session, Envelope & Thought Writers'}</span><span class="c-tag t-emerald">0001–0056</span></div>
        <p class="c-desc">{'对话历史、ContextEpoch（context_base_seq）、来源围栏、请求信封与独立隔离的 reasoning_text。' if z else 'Transcripts, ContextEpoch (context_base_seq), source fences, request envelopes, and isolated reasoning_text.'}</p>
        <div class="cite-row"><span class="cite">internal/session/context_epoch.go:60-107</span></div>
      </div>
      <div class="card accent-indigo">
        <div class="c-head"><span class="c-title">{'自治 Bot 与可验证委托写入域' if z else 'Autonomy & Delegation Writers'}</span><span class="c-tag t-indigo">0039–0055</span></div>
        <p class="c-desc">{'Bot 权威、Goal/Routine/Card、工单、派发批次、互斥席位、盲审结果与合流命令日志。' if z else 'Bot authority, Goals/Routines/Cards, work orders, dispatch batches, seats, blind reviews & merge commands.'}</p>
        <div class="cite-row"><span class="cite">internal/session/roster.go:74-175</span></div>
      </div>
      <div class="card accent-rose">
        <div class="c-head"><span class="c-title">{'崩溃重启与失败关闭对账' if z else 'Crash Restart & Fail-Closed Reconcile'}</span><span class="c-tag t-rose">Recovery</span></div>
        <p class="c-desc">{'进程重连或重启时对所有滞留 running/in-flight 状态强制对账为显式失败/中断终态，绝不恢复为成功。' if z else 'On process restart, stale running/in-flight records reconcile to explicit non-success terminal states.'}</p>
        <div class="cite-row"><span class="cite">runtime/engine.go:686-706</span></div>
      </div>
    </div>

    <div class="arrow-down">
      {ARROW_D_SVG}
      <span class="arrow-pill p-indigo">{'单一外置 SQLite WAL 数据库（$XDG_STATE_HOME/lumencortex/，Schema 0001–0056，无 fts5 依赖）' if z else 'External SQLite WAL Database ($XDG_STATE_HOME/lumencortex/, Schema 0001–0056, built without fts5)'}</span>
      {ARROW_D_SVG}
    </div>

    <!-- Middle Zone: 6 SQLite WAL Table Families -->
    <div class="zone z-violet">
      <div class="zone-title">
        <span class="zone-label">{'SQLite WAL 核心表族全景（Schema 0001–0056 · lumencortex.db）' if z else 'SQLite WAL Table Families (Schema 0001–0056 · lumencortex.db)'}</span>
        <span class="zone-hint">{'会话大小 ≠ 内存占用 · 图谱规模 ≠ 内存占用' if z else 'Session size ≠ RAM · Graph size ≠ RAM'}</span>
      </div>
      <div class="g-3">
        <div class="card accent-cyan">
          <div class="c-head"><span class="c-title">{'1 · 认知图谱与经验表族' if z else '1 · Cognitive Graph & Experience'}</span><span class="c-tag t-cyan">cognition_*</span></div>
          <ul class="c-list">
            <li><code>cognition_nodes</code> / <code>cognition_edges</code></li>
            <li><code>cognition_observations</code> / <code>cognition_candidates</code></li>
            <li><code>cognition_proposals</code> / <code>cognition_applications</code></li>
            <li><code>cognition_decisions</code> / <code>maintenance_sources</code></li>
          </ul>
        </div>
        <div class="card accent-rose">
          <div class="c-head"><span class="c-title">{'2 · 对话与思考隔离表族' if z else '2 · Transcript & Thought Isolation'}</span><span class="c-tag t-rose">Airgap</span></div>
          <ul class="c-list">
            <li><code>session_messages</code> (json + <code>tool_image_digests</code>)</li>
            <li><code>session_messages.reasoning_text</code>（{'仅历史展示，绝不回填' if z else 'display-only, never re-fed'}）</li>
            <li><code>sessions</code> (<code>context_base_seq</code> · <code>0056</code>)</li>
            <li><code>agent_steps</code> / <code>first_review_verdict_seq</code></li>
          </ul>
        </div>
        <div class="card accent-indigo">
          <div class="c-head"><span class="c-title">{'3 · 信封、围栏与检查审批表族' if z else '3 · Envelopes, Fences & Approvals'}</span><span class="c-tag t-indigo">ADR-0018/24</span></div>
          <ul class="c-list">
            <li><code>request_envelopes</code> (model ref · prefix digest)</li>
            <li><code>source_fences</code> / <code>derived_origins</code></li>
            <li><code>session_context_marks</code> / <code>task_states</code></li>
            <li><code>artifacts</code> / <code>check_approvals</code></li>
          </ul>
        </div>
        <div class="card accent-violet">
          <div class="c-head"><span class="c-title">{'4 · 托管 Bot、Goal 与哨兵表族' if z else '4 · Managed Bots, Goals & Sentinel'}</span><span class="c-tag t-violet">ADR-0029</span></div>
          <ul class="c-list">
            <li><code>bot_authority</code> / <code>bot_workspace_bindings</code></li>
            <li><code>bot_turns</code> / <code>bot_chats</code> / <code>goals</code> / <code>goal_episodes</code></li>
            <li><code>routines</code> / <code>routine_usage</code> / <code>sentinel_cards</code></li>
            <li><code>notification_events</code> / <code>notification_deliveries</code></li>
          </ul>
        </div>
        <div class="card accent-emerald">
          <div class="c-head"><span class="c-title">{'5 · 可验证委托、席位与合流表族' if z else '5 · Delegation, Seats & Merge Gates'}</span><span class="c-tag t-emerald">ADR-0030</span></div>
          <ul class="c-list">
            <li><code>bot_work_orders</code> / <code>bot_delegation_envelopes</code></li>
            <li><code>bot_dispatches</code> / <code>dispatch_tickets</code> (<code>0054</code>)</li>
            <li><code>bot_roster_seats</code> / <code>bot_dispatch_merges</code> (<code>0055</code>)</li>
            <li><code>worker_messages</code> / <code>bot_dispatch_reservations</code></li>
          </ul>
        </div>
        <div class="card accent-navy">
          <div class="c-head"><span class="c-title">{'6 · 受管 Git Worktree 与 CAS 交付' if z else '6 · Git Worktrees & CAS Delivery Refs'}</span><span class="c-tag t-emerald">Git</span></div>
          <ul class="c-list">
            <li>{'独立 Session / 席位工作树检出，避免跨任务污染' if z else 'Isolated per-session / per-seat worktree checkouts'}</li>
            <li>{'仅对通过 Guard+Acceptance 的提交发布本地 CAS 引用' if z else 'Local CAS delivery refs published only for verified commits'}</li>
            <li><code>internal/migrate/sql/0051–0056_*.sql</code></li>
          </ul>
        </div>
      </div>
    </div>

    <!-- Bottom Strip: Planned Extensions explicitly separated -->
    <div class="g-2" style="margin-top: 14px;">
      <div class="card dashed accent-slate">
        <div class="c-head"><span class="c-title">{'向量 / Embedding 检索索引（计划项，当前未宣称）' if z else 'Vector / Embedding Index (Planned, Not Claimed)'}</span><span class="c-tag t-slate">{'计划中' if z else 'Planned'}</span></div>
        <p class="c-desc">{'当前生产检索依赖确定性结构化图谱遍历、LSP 符号索引与工作区搜索，零外部向量数据库依赖。' if z else 'Production recall uses deterministic graph traversal, LSP symbols, and workspace search—zero vector DB dependency.'}</p>
      </div>
      <div class="card dashed accent-slate">
        <div class="c-head"><span class="c-title">{'独立物理冷热存储层（计划项，当前未宣称）' if z else 'Separate Physical Cold Storage Tiers (Planned, Not Claimed)'}</span><span class="c-tag t-slate">{'计划中' if z else 'Planned'}</span></div>
        <p class="c-desc">{'Governor 当前通过逻辑分层与归档标记在单一 WAL 库内完成修订号校验治理。' if z else 'Host Governor currently manages logical tiers and archive status inside the single WAL database.'}</p>
      </div>
    </div>
    """
    return wrap_doc(
        "04 / 08",
        "Persistence & Recovery" if not z else "持久化、迁移与崩溃恢复",
        "SQLite WAL（Schema 0001–0056）、隔离列与工作树持久化架构" if z else "SQLite WAL (0001–0056), Display-Thought Isolation & Recovery Topology",
        (
            "清晰划分 6 大持久化表族、崩溃重连失败关闭（Fail-Closed）对账路径、Git Worktree CAS 交付引用，以及明确未宣称的扩展边界。"
            if z
            else "Maps all six SQLite WAL table families, fail-closed restart reconciliation, Git worktree CAS refs, and explicitly unbuilt storage extensions."
        ),
        lang,
        body,
        "docs/reference/data-model.zh-CN.md" if z else "docs/reference/data-model.md",
    )


def build_05_context_projection(lang: str) -> str:
    z = lang == "zh"
    body = f"""
    <!-- Top Visual: Prompt Window Budget Bar (The Killer Visual) -->
    <div class="zone z-cyan">
      <div class="zone-title">
        <span class="zone-label">{'候选模型确定性上下文窗口切片（Budgeted Window Partition · send.go）' if z else 'Deterministic Per-Candidate Context Window Partition (send.go)'}</span>
        <span class="zone-hint">{'同一对话切换不同候选模型时，按目标窗口独立重算投影 · 稳定前缀最大化 Prompt Cache 命中' if z else 'Re-projected deterministically per candidate model window · Frozen prefix maximizes Prompt Cache hit rate'}</span>
      </div>
      <div style="display:flex; gap:4px; height:58px; margin-bottom:14px; border-radius:10px; overflow:hidden; border:1.5px solid #cbd5e1; background:#ffffff; padding:4px;">
        <div style="flex:1.6; background:linear-gradient(135deg,#0f294a,#1e3a5f); color:#ffffff; border-radius:6px; padding:6px 10px; display:flex; flex-direction:column; justify-content:center;">
          <strong style="font-size:12px;">{'1 · 稳定系统前缀' if z else '1 · Frozen Prefix'}</strong>
          <span style="font-size:10.5px; color:#bae6fd;">{'Prompt / Tools / Workflow（缓存稳定）' if z else 'System + Tools + Workflow (cache-stable)'}</span>
        </div>
        <div style="flex:1.1; background:linear-gradient(135deg,#4338ca,#4f46e5); color:#ffffff; border-radius:6px; padding:6px 10px; display:flex; flex-direction:column; justify-content:center;">
          <strong style="font-size:12px;">{'2 · 锚定状态与门禁反馈' if z else '2 · Pinned State & Gates'}</strong>
          <span style="font-size:10.5px; color:#e0e7ff;">{'TaskState + 失败检查纠偏' if z else 'TaskState + Pinned Check Repair'}</span>
        </div>
        <div style="flex:1.15; background:linear-gradient(135deg,#0e7490,#0891b2); color:#ffffff; border-radius:6px; padding:6px 10px; display:flex; flex-direction:column; justify-content:center;">
          <strong style="font-size:12px;">{'3 · AnchorFold / Light' if z else '3 · AnchorFold & Light'}</strong>
          <span style="font-size:10.5px; color:#cffafe;">{'结合律增量折叠 + 焦点召回' if z else 'Associative fold + MoveLight cues'}</span>
        </div>
        <div style="flex:1.65; background:linear-gradient(135deg,#047857,#059669); color:#ffffff; border-radius:6px; padding:6px 10px; display:flex; flex-direction:column; justify-content:center;">
          <strong style="font-size:12px;">{'4 · 近期活跃窗口（≥ context_base_seq）' if z else '4 · Active Window (≥ context_base_seq)'}</strong>
          <span style="font-size:10.5px; color:#d1fae5;">{'原子步完整保留 · 有界输出截断' if z else 'Atomic step preservation · Bounded tool output'}</span>
        </div>
        <div style="flex:0.95; background:#f1f5f9; border:1.5px dashed #94a3b8; color:#334155; border-radius:6px; padding:6px 10px; display:flex; flex-direction:column; justify-content:center;">
          <strong style="font-size:12px;">{'5 · 输出预留' if z else '5 · Output Reserve'}</strong>
          <span style="font-size:10.5px; color:#64748b;">{'max_output + 安全余量' if z else 'max_output + safety margin'}</span>
        </div>
      </div>

      <div class="g-3">
        <div class="card accent-cyan">
          <div class="c-head"><span class="c-title">{'ContextEpoch 纪元锚定（0056）' if z else 'ContextEpoch Anchoring (0056)'}</span><span class="c-tag t-cyan">context_base_seq</span></div>
          <p class="c-desc">{'通过 sessions.context_base_seq（含 0 与 NULL 区分）锁定最新有效基线，重启/回退后仅重放必须的增量回执。' if z else 'sessions.context_base_seq pins the active baseline (distinguishing seq 0 vs NULL) so restarts replay only required receipts.'}</p>
          <div class="cite-row"><span class="cite">internal/agent/context_epoch.go:35-180</span><span class="cite">internal/session/context_epoch.go:60-107</span></div>
        </div>
        <div class="card accent-indigo">
          <div class="c-head"><span class="c-title">{'Prompt Cache 亲和与回退链' if z else 'Prompt Cache Affinity & Failover'}</span><span class="c-tag t-indigo">ADR-0024</span></div>
          <p class="c-desc">{'OpenAI Responses 发送确定性 cache key，Anthropic Messages 自动标注 5 分钟前缀；候选失败时按角色链平滑重投影。' if z else 'OpenAI Responses sends deterministic cache keys; Anthropic marks 5-min prefixes; failover cleanly re-projects for fallback models.'}</p>
          <div class="cite-row"><span class="cite">internal/agent/send.go:136-289</span></div>
        </div>
        <div class="card accent-emerald">
          <div class="c-head"><span class="c-title">{'AnchorFold + MoveLight 轻量上下文' if z else 'AnchorFold + MoveLight Context'}</span><span class="c-tag t-emerald">ADR-0027</span></div>
          <p class="c-desc">{'按需以结合律折叠旧历史；启用 MoveLight 时可从已移出窗口的历史中召回简短线索，并将已改动文件标为 stale。' if z else 'Associatively folds evicted spans; opt-in MoveLight recalls concise cues from evicted history while flagging modified files stale.'}</p>
          <div class="cite-row"><span class="cite">internal/agent/movelight.go:116-231</span></div>
        </div>
      </div>
    </div>

    <div class="arrow-down">
      {ARROW_D_SVG}
      <span class="arrow-pill p-indigo">{'投影完成后进入单事务准入校验 · 拒绝任何越界、过期或隔离数据进入请求负载' if z else 'Projected payload enters single-tx admission · Rejects overflow, fenced sources, or display-only thoughts'}</span>
      {ARROW_D_SVG}
    </div>

    <!-- Bottom Row: Admission + Hard Exclusion Firewall -->
    <div class="g-2" style="gap: 16px;">
      <div class="zone z-indigo">
        <div class="zone-title">
          <span class="zone-label">{'原子信封与溯源血缘（Envelope & Provenance）' if z else 'Atomic Request Envelope & Provenance Lineage'}</span>
          <span class="zone-hint">{'ADR-0018 · ADR-0024' if z else 'ADR-0018 · ADR-0024'}</span>
        </div>
        <div class="card accent-indigo">
          <div class="c-head"><span class="c-title">{'Loop.admit 单事务核验与血缘冻结' if z else 'Loop.admit Single-Tx Check & Lineage Freeze'}</span></div>
          <ul class="c-list">
            <li>{'计算工具集摘要 toolSpecsDigest、折叠摘要 foldDigest 与模型路由指纹 WireRouteDigest。' if z else 'Computes toolSpecsDigest, foldDigest, and WireRouteDigest for auditable model identity.'}</li>
            <li>{'检查全部引用来源是否命中 source_fences（已撤销会话/图像/文档立即拒发）。' if z else 'Checks every referenced artifact/session against source_fences before emitting a single token.'}</li>
            <li>{'原子落盘 request_envelopes，确保崩溃恢复与审计重放可精确还原每一次模型输入。' if z else 'Commits request_envelopes atomically so crash recovery & audit replay reconstruct exact inputs.'}</li>
          </ul>
          <div class="cite-row"><span class="cite">internal/agent/envelope.go:348-584</span><span class="cite">internal/session/fences.go:173-227</span></div>
        </div>
      </div>

      <div class="zone z-rose">
        <div class="zone-title">
          <span class="zone-label">{'硬禁止入模清单（Hard Exclusion Airgap）' if z else 'Hard Exclusion Airgap (Never Admitted to LLM)'}</span>
          <span class="zone-hint">{'任何投影、压缩、子代理交接与恢复均严格执行' if z else 'Enforced across projection, compaction, handoffs & recovery'}</span>
        </div>
        <div class="card accent-rose">
          <div class="c-head"><span class="c-title">{'以下内容永久禁止进入下游模型请求' if z else 'Strictly Blocked from Subsequent Model Requests'}</span><span class="c-tag t-rose">0% Leak</span></div>
          <ul class="c-list">
            <li>{'session_messages.reasoning_text（已采纳答复的展示思考仅用于 UI / ACP session/load 历史回看）。' if z else 'session_messages.reasoning_text (accepted visible thought summaries are display-only).'}</li>
            <li>{'隐藏思维链、草稿便签、Provider Echo 负载、签名、加密推理项及失败/废弃尝试。' if z else 'Hidden reasoning, scratchpads, Echo payloads, signatures, encrypted items, and discarded attempts.'}</li>
            <li>{'已被撤销的会话或来源（source_fences）与未经校验的超预算裸日志。' if z else 'Revoked sessions/artifacts under source_fences and unbounded raw tool logs.'}</li>
          </ul>
          <div class="cite-row"><span class="cite">internal/session/display_thoughts.go:15-104</span></div>
        </div>
      </div>
    </div>
    """
    return wrap_doc(
        "05 / 08",
        "Context Space · ADR-0024 / 0027" if not z else "上下文空间 · ADR-0024 / 0027",
        "候选级有界上下文投影、ContextEpoch 与 AnchorFold 预算架构" if z else "Candidate Context Projection, ContextEpoch & AnchorFold Budget Architecture",
        (
            "直观呈现单次模型请求的五段式窗口预算分配、Prompt Cache 稳定前缀、单事务信封与 source_fences 溯源，以及展示思考 0 泄漏气闸。"
            if z
            else "Visualizes the 5-segment budgeted prompt window, cache-stable prefixes, single-tx envelope provenance, and the zero-leak display-thought exclusion airgap."
        ),
        lang,
        body,
        "docs/adr/0024-candidate-context-projection-and-budget-guards.zh-CN.md" if z else "docs/adr/0024-candidate-context-projection-and-budget-guards.md",
    )


def build_06_delegation(lang: str) -> str:
    z = lang == "zh"
    body = f"""
    <!-- Stage 1: PM / Bot Home Autonomy -->
    <div class="zone z-indigo">
      <div class="zone-title">
        <span class="zone-label">{'阶段 1 · 托管 Bot Home 与持续目标编排（ADR-0029 · Slices 1–4）' if z else 'Stage 1 · Managed Bot Home & Continuous Goal Orchestration (ADR-0029)'}</span>
        <span class="zone-hint">{'权威版本化 · 预算天花板 · 永不私建子 Home' if z else 'Versioned Authority · Budget Ceilings · Single PM Home'}</span>
      </div>
      <div class="g-3">
        <div class="card accent-indigo">
          <div class="c-head"><span class="c-title">{'Bot Home 与工作区绑定' if z else 'Bot Home & Workspace Bindings'}</span><span class="c-tag t-indigo">Authority</span></div>
          <p class="c-desc">{'维护 bot_authority 权威修订号、受信任工作区绑定与统一配置摘要，防止陈旧指令漂移。' if z else 'Maintains bot_authority revisions, trusted workspace bindings, and config digests against drift.'}</p>
          <div class="cite-row"><span class="cite">cmd/lcx/main.go:60-67</span></div>
        </div>
        <div class="card accent-indigo">
          <div class="c-head"><span class="c-title">{'Goal 战役 · Routine · Sentinel 卡片' if z else 'Goals, Routines & Sentinel Cards'}</span><span class="c-tag t-indigo">Watch</span></div>
          <p class="c-desc">{'持续追踪目标回合（goal_episodes）、定时巡检配额，并在高风险节点挂起等待人工卡片决策。' if z else 'Tracks goal_episodes and routine quotas, pausing on high-risk actions via Sentinel Cards.'}</p>
        </div>
        <div class="card accent-indigo">
          <div class="c-head"><span class="c-title">{'工单签发与委托信封' if z else 'Work Orders & Delegation Envelopes'}</span><span class="c-tag t-indigo">0053</span></div>
          <p class="c-desc">{'签发带契约版本、Token/费用预留与工作单元边界的 bot_work_orders 与 bot_delegation_envelopes。' if z else 'Issues versioned bot_work_orders and bot_delegation_envelopes with strict spend reservations.'}</p>
          <div class="cite-row"><span class="cite">internal/migrate/sql/0053_delegation_accounting.sql:1-40</span></div>
        </div>
      </div>
    </div>

    <div class="arrow-down">
      {ARROW_D_SVG}
      <span class="arrow-pill p-cyan">{'多槽批派发（bot_dispatches / dispatch_tickets）→ 跨 Goal 互斥席位锁定（bot_roster_seats）' if z else 'Multi-Slot Batch Dispatch (dispatch_tickets) → Cross-Goal Exclusive Roster Seats (bot_roster_seats)'}</span>
      {ARROW_D_SVG}
    </div>

    <!-- Stage 2: Parallel Roster Seats & Isolated Worktrees -->
    <div class="zone z-emerald">
      <div class="zone-title">
        <span class="zone-label">{'阶段 2 · 互斥席位调度与隔离 Git Worktree 并行执行（ADR-0030 · Slices A–E）' if z else 'Stage 2 · Exclusive Roster Seats & Isolated Git Worktree Execution (ADR-0030)'}</span>
        <span class="zone-hint">{'严禁双写同一工作树 · 席位容量与排他性由 SQLite 强校验' if z else 'Zero concurrent writers on shared checkouts · SQLite-enforced seat exclusivity'}</span>
      </div>
      <div class="g-3">
        <div class="card accent-emerald">
          <div class="c-head"><span class="c-title">{'Seat 1 · Worker A（独立 Worktree）' if z else 'Seat 1 · Worker A (Isolated Worktree)'}</span><span class="c-tag t-emerald">Slot #1</span></div>
          <p class="c-desc">{'在专属隔离工作树内执行编码、测试与提交；产出候选 Commit SHA 与结构化 worker_facts。' if z else 'Executes code edits & checks inside its own worktree; emits candidate commit SHA & worker_facts.'}</p>
          <div class="cite-row"><span class="cite">internal/session/roster.go:74-226</span></div>
        </div>
        <div class="card accent-emerald">
          <div class="c-head"><span class="c-title">{'Seat 2 · Worker B（独立 Worktree）' if z else 'Seat 2 · Worker B (Isolated Worktree)'}</span><span class="c-tag t-emerald">Slot #2</span></div>
          <p class="c-desc">{'并行承担无冲突子切片，经受控 worker_messages 与租约心跳回报进度，崩溃自动回收席位。' if z else 'Runs disjoint task slices concurrently with lease heartbeats and crash-safe seat reclamation.'}</p>
          <div class="cite-row"><span class="cite">internal/migrate/sql/0054_dispatch_batches.sql:1-40</span></div>
        </div>
        <div class="card accent-amber">
          <div class="c-head"><span class="c-title">{'Seat N · 外部 ACP 执行槽（可选）' if z else 'Seat N · External ACP Executor (Optional)'}</span><span class="c-tag t-amber">OMP / AGY</span></div>
          <p class="c-desc">{'支持将子工单委派给 OMP / Antigravity / OpenCode，仍由 Core 统一校验其最终提交产物。' if z else 'Delegates eligible tickets to OMP, Antigravity, or OpenCode while Core independently verifies output commits.'}</p>
          <div class="cite-row"><span class="cite">internal/acpclient/launch.go:70-125</span></div>
        </div>
      </div>
    </div>

    <div class="arrow-down">
      {ARROW_D_SVG}
      <span class="arrow-pill p-rose">{'Worker 宣称“已完成”绝不等于可合流 → 进入双重合规验证门禁' if z else 'Worker “done” claim is never sufficient → Enters Dual Verification Gate'}</span>
      {ARROW_D_SVG}
    </div>

    <!-- Stage 3: Blind Review + Sandboxed Evaluator + Atomic CAS Delivery -->
    <div class="zone z-violet">
      <div class="zone-title">
        <span class="zone-label">{'阶段 3 · 独立盲审、沙箱验收与原子 CAS 交付门禁' if z else 'Stage 3 · Independent Blind Review, Sandboxed Acceptance & Atomic CAS Delivery'}</span>
        <span class="zone-hint">{'Desktop Muse / Agents 界面完整接管审核与交付发布' if z else 'Surfaced natively in Desktop Muse / Agents delivery UI'}</span>
      </div>
      <div class="row" style="align-items: center;">
        <div class="card accent-rose grow">
          <div class="c-head"><span class="c-title">{'1 · 独立上下文盲审' if z else '1 · Isolated Blind Review'}</span><span class="c-tag t-rose">0055</span></div>
          <p class="c-desc">{'审查员不共享 Worker 私有对话与思考，仅审阅真实 diff 与检查证据并签发结构化 verdict。' if z else 'Reviewer inspects real diff & evidence in an isolated context (no worker chat/thoughts) and issues a verdict.'}</p>
          <div class="cite-row"><span class="cite">internal/agent/verifygate.go:455-493</span></div>
        </div>
        <div class="step-arrow">{ARROW_R_SVG}</div>
        <div class="card accent-indigo grow">
          <div class="c-head"><span class="c-title">{'2 · 沙箱 Guard + Acceptance' if z else '2 · Sandboxed Guard + Acceptance'}</span><span class="c-tag t-indigo">0051</span></div>
          <p class="c-desc">{'针对候选提交的隔离树执行获批校验命令，记录确定性环境与工具链指纹。' if z else 'Runs host-approved check commands against the candidate commit tree with deterministic toolchain fingerprints.'}</p>
          <div class="cite-row"><span class="cite">internal/evaluator/candidate_sandbox.go:223-309</span></div>
        </div>
        <div class="step-arrow">{ARROW_R_SVG}</div>
        <div class="card dark-card grow">
          <div class="c-head"><span class="c-title">{'3 · 原子 CAS 本地交付发布' if z else '3 · Atomic CAS Delivery Publication'}</span><span class="c-tag t-emerald">0052</span></div>
          <p class="c-desc">{'通过双门禁后经 MergeCommand 原子发布本地 CAS 交付引用；失败或撤回源时阻断合流。' if z else 'Publishes local CAS delivery ref via MergeCommand only after both gates pass; withdraws cleanly on revocation.'}</p>
          <div class="cite-row"><span class="cite">internal/session/dispatch_home_merge.go:148-315</span></div>
        </div>
      </div>
    </div>
    """
    return wrap_doc(
        "06 / 08",
        "Delegation · ADR-0029 / 0030" if not z else "多槽委托与合流门禁 · ADR-0029 / 0030",
        "托管 Bot、互斥席位并行委托、独立盲审与 CAS 交付门禁" if z else "Managed Bots, Exclusive Roster Seats, Blind Review & CAS Merge Gates",
        (
            "展示主干已落地的 ADR-0029（Slices 1–4）与 ADR-0030（Slices A–E）端到端工程协作闭环：从工单派发、多席位隔离执行到盲审与 CAS 合流。"
            if z
            else "End-to-end engineering delegation pipeline implemented on mainline (ADR-0029 Slices 1–4 & ADR-0030 Slices A–E) from work orders to CAS delivery."
        ),
        lang,
        body,
        "docs/adr/0030-verifiable-delegation-seats-and-merge-gates.zh-CN.md" if z else "docs/adr/0030-verifiable-delegation-seats-and-merge-gates.md",
    )


def build_07_security_trust(lang: str) -> str:
    z = lang == "zh"
    body = f"""
    <div class="g-2" style="gap: 16px;">
      <!-- Left Column: Trust Zones 1 -> 2 -> 3 -->
      <div class="stack" style="gap: 12px;">
        <div class="zone z-navy">
          <div class="zone-title">
            <span class="zone-label">{'信任边界 1 · 客户端与 Host 进程边界（DT-08）' if z else 'Trust Zone 1 · Client & Host Process Boundary (DT-08)'}</span>
            <span class="zone-hint">{'0 coreCalls · 凭据不落盘明文' if z else '0 coreCalls · No Plaintext Secrets'}</span>
          </div>
          <div class="card dark-card">
            <div class="c-head"><span class="c-title">{'Desktop Wails ⇄ 受管 lcx UDS 守护进程' if z else 'Desktop Wails ⇄ Managed lcx UDS Daemon'}</span><span class="c-tag t-cyan">Host API 1.25</span></div>
            <p class="c-desc">{'桌面端绝不直接嵌入 runtime.Engine 或打开 SQLite；所有读写与执行均经本机 UDS 协议协商版本与能力授权。' if z else 'Desktop never embeds runtime.Engine or opens SQLite directly; all operations negotiate capabilities over local UDS.'}</p>
            <div class="cite-row"><span class="cite">desktop/internal/backend/daemon.go:44-164</span><span class="cite">hostapi/version.go:1-24</span></div>
          </div>
        </div>

        <div class="zone z-indigo">
          <div class="zone-title">
            <span class="zone-label">{'信任边界 2 · 工作区信任与超上限审批（ADR-0013 / 0014）' if z else 'Trust Zone 2 · Workspace Trust & Ceiling Approval (ADR-0013 / 0014)'}</span>
            <span class="zone-hint">{'未信任工作区自动降权' if z else 'Untrusted workspaces fail closed'}</span>
          </div>
          <div class="card accent-indigo">
            <div class="c-head"><span class="c-title">{'项目输入过滤 + 单次调用审批门禁' if z else 'Project Input Gating + Per-Call Approval'}</span><span class="c-tag t-indigo">Fail-Closed</span></div>
            <ul class="c-list">
              <li>{'未在全局配置声明信任的工作区，禁止自动加载项目级 MCP、Hooks、Skills 或写操作。' if z else 'Untrusted workspaces block project-local MCP servers, hooks, skills, and privileged writes.'}</li>
              <li>{'单次命令或工具超出权限上限时强制请求人工单次授权，绝不静默提权。' if z else 'Calls above the session ceiling trigger explicit per-call approval—never silent escalation.'}</li>
              <li>{'密钥仅经环境变量 {env:...} 或加密凭据库注入，禁止写入 YAML 或日志。' if z else 'Secrets resolve via {env:...} or secret store—never persisted as plaintext in YAML or logs.'}</li>
            </ul>
            <div class="cite-row"><span class="cite">internal/workflow/runtime.go:60-171</span></div>
          </div>
        </div>

        <div class="zone z-emerald">
          <div class="zone-title">
            <span class="zone-label">{'信任边界 3 · 沙箱校验执行层' if z else 'Trust Zone 3 · Sandboxed Verification Execution'}</span>
            <span class="zone-hint">{'macOS Seatbelt · Linux bwrap / UID Broker' if z else 'macOS Seatbelt · Linux bwrap / UID Broker'}</span>
          </div>
          <div class="card accent-emerald">
            <div class="c-head"><span class="c-title">{'候选检查沙箱隔离与有界资源监督' if z else 'Candidate Sandbox & Bounded Resource Supervision'}</span><span class="c-tag t-emerald">Sandbox</span></div>
            <p class="c-desc">{'macOS 使用 Seatbelt Profile 约束文件系统与网络；Linux 支持 Bubblewrap（bwrap）及独立 lcx-broker（cgroup/UID 验收为 Linux 平台独立门禁）。' if z else 'macOS applies Seatbelt profiles; Linux supports Bubblewrap (bwrap) and lcx-broker (host/VM cgroup/UID acceptance remains a Linux platform gate).'} </p>
            <div class="cite-row"><span class="cite">internal/evaluator/candidate_sandbox.go:223-339</span></div>
          </div>
        </div>
      </div>

      <!-- Right Column: Airgaps & Explicit Non-Sandboxed Boundaries -->
      <div class="stack" style="gap: 12px;">
        <div class="zone z-rose">
          <div class="zone-title">
            <span class="zone-label">{'硬安全气闸 A · 展示思考单向隔离' if z else 'Hard Airgap A · One-Way Display-Thought Isolation'}</span>
            <span class="zone-hint">{'防思考注入与跨回合污染' if z else 'Prevents thought injection & replay bleed'}</span>
          </div>
          <div class="card accent-rose">
            <div class="c-head"><span class="c-title">{'reasoning_text 只出不进（Write-Once Display）' if z else 'reasoning_text Write-Once Display Sink'}</span><span class="c-tag t-rose">Invariant</span></div>
            <ul class="c-list">
              <li>{'仅允许已采纳回答的可见思考摘要写入 session_messages.reasoning_text。' if z else 'Only user-visible reasoning summaries from accepted answers may write to reasoning_text.'}</li>
              <li>{'严格供用户历史审阅与 ACP session/load 展示（受 source_fences 撤回保护）。' if z else 'Read exclusively for user history inspection and ACP session/load under source retraction fences.'}</li>
              <li>{'绝不进入模型请求、任务状态、压缩、子代理交接、重放或恢复输入。' if z else 'Never re-enters prompts, TaskState, compaction, subagent handoffs, replay, or recovery.'}</li>
            </ul>
            <div class="cite-row"><span class="cite">internal/session/display_thoughts.go:15-131</span></div>
          </div>
        </div>

        <div class="zone z-violet">
          <div class="zone-title">
            <span class="zone-label">{'硬安全气闸 B · 来源撤销围栏（ADR-0018）' if z else 'Hard Airgap B · Source Retraction Fences (ADR-0018)'}</span>
            <span class="zone-hint">{'撤销即失效 · 级联阻断' if z else 'Immediate Cascade Blocking'}</span>
          </div>
          <div class="card accent-violet">
            <div class="c-head"><span class="c-title">{'source_fences & derived_origins 级联撤销' if z else 'source_fences & derived_origins Cascade'}</span><span class="c-tag t-violet">Revoke</span></div>
            <p class="c-desc">{'当某会话、图像或外部输入被撤销时，RevokeSessionAndStopJobs 立刻停止在途作业并沿派生血缘封锁全部下游引用与记忆读取。' if z else 'RevokeSessionAndStopJobs halts active jobs and fences all derived lineage, blocking downstream requests & recall.'}</p>
            <div class="cite-row"><span class="cite">internal/session/fences.go:60-227</span></div>
          </div>
        </div>

        <div class="zone z-amber">
          <div class="zone-title">
            <span class="zone-label">{'显式非沙箱边界 · 外部 ACP 引擎（ADR-0028）' if z else 'Explicit Non-Sandboxed Boundary · External ACP (ADR-0028)'}</span>
            <span class="zone-hint">{'诚实声明边界，绝不伪装沙箱' if z else 'Honest boundary—never pretends to sandbox'}</span>
          </div>
          <div class="card accent-amber">
            <div class="c-head"><span class="c-title">{'OMP / Antigravity / OpenCode 独立信任域' if z else 'OMP / Antigravity / OpenCode Separate Trust Zone'}</span><span class="c-tag t-amber">User-Space</span></div>
            <p class="c-desc">{'外部 ACP 引擎以当前系统用户身份运行，使用自身工具、权限与计费；LCX 不对其做沙箱隔离或伪造内部预算拦截（若配置非零 execution.budget 则直接拒绝启动）。' if z else 'External ACP executors run as your OS user with their own tools, permissions, and billing. LCX does not sandbox them and blocks launch if nonzero execution.budget is set.'}</p>
            <div class="cite-row"><span class="cite">internal/acpclient/launch.go:70-194</span></div>
          </div>
        </div>
      </div>
    </div>
    """
    return wrap_doc(
        "07 / 08",
        "Security & Trust" if not z else "安全、信任与隔离边界",
        "工作区信任、沙箱隔离、来源撤销围栏与展示思考单向气闸" if z else "Workspace Trust, Sandboxing, Retraction Fences & Display-Thought Airgap",
        (
            "按物理与逻辑信任边界拆解 DT-08 守护进程隔离、工作区信任降权、Seatbelt/bwrap 沙箱、source_fences 级联撤销以及外部 ACP 的诚实边界。"
            if z
            else "Maps every concrete trust zone: DT-08 UDS daemon, workspace trust fail-closed gating, Seatbelt/bwrap sandboxes, source_fences, and external ACP limits."
        ),
        lang,
        body,
        "docs/reference/security-and-trust.zh-CN.md" if z else "docs/reference/security-and-trust.md",
    )


def build_08_cognitive_core(lang: str) -> str:
    z = lang == "zh"
    body = f"""
    <!-- Top Row: Context Graph -> Attention Light -> Verified Experience -->
    <div class="zone z-cyan">
      <div class="zone-title">
        <span class="zone-label">{'Cognitive Core v1.0 闭环：证据建模 → 有界注意力召回 → 受验经验结算' if z else 'Cognitive Core v1.0 Loop: Evidence Modeling → Bounded Recall → Verified Experience'}</span>
        <span class="zone-hint">{'注：工程验证已通过，但长期自主学习增益尚未完成受控因果评测（causal_benefit_unmeasured）' if z else 'Note: Engineering verified; long-term autonomous learning gain remains causal_benefit_unmeasured'}</span>
      </div>
      <div class="row" style="align-items: center;">
        <div class="card accent-cyan grow">
          <div class="c-head"><span class="c-title">{'1 · 四维上下文图谱' if z else '1 · 4D Context Graph'}</span><span class="c-tag t-cyan">cognition_*</span></div>
          <ul class="c-list">
            <li><strong>Scope</strong>：{'全局 / 项目 / 会话可见域隔离' if z else 'Global / project / session scope isolation'}</li>
            <li><strong>Time</strong>：{'版本演进与过期失效窗口' if z else 'Revision timeline & staleness tracking'}</li>
            <li><strong>Evidence</strong>：{'指向真实工具观察与文件锚点' if z else 'Grounded links to tool observations'}</li>
            <li><strong>Belief</strong>：{'显式区分事实、未知、冲突与撤销' if z else 'Separates fact, unknown, conflict & revoked'}</li>
          </ul>
          <div class="cite-row"><span class="cite">internal/session/cognitive_graph.go:72-258</span></div>
        </div>
        <div class="step-arrow">{ARROW_R_SVG}</div>
        <div class="card accent-indigo grow">
          <div class="c-head"><span class="c-title">{'2 · Attention Light 有界召回' if z else '2 · Attention Light Bounded Recall'}</span><span class="c-tag t-indigo">Light</span></div>
          <p class="c-desc">{'按当前任务焦点、图谱依赖拓扑与来源围栏过滤，在严格 Token 预算内挑选高相关性证据节点，避免把整张图灌进上下文。' if z else 'Ranks task-relevant graph nodes under source_fences and strict token budgets—never dumping the full graph.'}</p>
          <div class="cite-row"><span class="cite">internal/session/cognitive_graph.go:312-410</span></div>
        </div>
        <div class="step-arrow">{ARROW_R_SVG}</div>
        <div class="card accent-emerald grow">
          <div class="c-head"><span class="c-title">{'3 · 受验经验闭环（Verified Experience）' if z else '3 · Verified Experience Closed Loop'}</span><span class="c-tag t-emerald">ADR-0017</span></div>
          <ul class="c-list">
            <li>{'Agent 在真实工具执行后显式提出经验提案（cognition_proposals）。' if z else 'Agent proposes Experience backed by real tool executions.'}</li>
            <li>{'必须通过 Host 获批检查实证后，方可进入 CommitExperience 采纳与复用。' if z else 'Host-approved check evidence is mandatory before CommitExperience adoption.'}</li>
            <li>{'进程重启安全结算，绝不重放外部副作用工具。' if z else 'Restart settles memory deterministically without replaying tools.'}</li>
          </ul>
          <div class="cite-row"><span class="cite">internal/session/experience.go:177-437</span></div>
        </div>
      </div>
    </div>

    <div class="arrow-down">
      {ARROW_D_SVG}
      <span class="arrow-pill p-indigo">{'Host 独占治理事务 · 修订号并发校验 · 确定性计划校验' if z else 'Host-Only Governance Transactions · Revision Concurrency Checks · Deterministic Plan Validation'}</span>
      {ARROW_D_SVG}
    </div>

    <!-- Bottom Row: Host Governor (Implemented) vs Disabled Autonomous Components -->
    <div class="g-2" style="gap: 16px;">
      <div class="zone z-violet">
        <div class="zone-title">
          <span class="zone-label">{'Host-Only Lifecycle Governor（已实现并受测）' if z else 'Host-Only Lifecycle Governor (Implemented & Tested)'}</span>
          <span class="zone-hint">{'ADR-0023 · 确定性本地事务' if z else 'ADR-0023 · Deterministic Local Tx'}</span>
        </div>
        <div class="card accent-violet">
          <div class="c-head"><span class="c-title">{'分析 → 确定性计划 → 校验 → 修订号提交' if z else 'Analyze → Deterministic Plan → Validate → Revision Commit'}</span><span class="c-tag t-violet">Host Only</span></div>
          <ul class="c-list">
            <li>{'逻辑分层管理（Active / Warm / Archived）、等价证据合并（Canonicalize）与受保护节点保留。' if z else 'Manages logical tiers, equivalent-evidence consolidation (Canonicalize), and protected retention.'}</li>
            <li>{'所有归档、恢复、分支与撤销均执行 ValidateGovernorPlan 与并发修订号校验。' if z else 'Archive, restore, branch, and revoke paths enforce ValidateGovernorPlan and revision CAS.'}</li>
            <li>{'语义候选维护保持显式触发（lcx cognition maintain 或 LCX_COGNITION_AUTO=1），失败不影响主 Agent 结果。' if z else 'Semantic maintenance is explicit opt-in (cognition maintain / LCX_COGNITION_AUTO=1) and never fails the main Agent run.'}</li>
          </ul>
          <div class="cite-row"><span class="cite">internal/cognition/governor.go:153-289</span><span class="cite">internal/cognition/governor.go:331-465</span></div>
        </div>
      </div>

      <div class="zone z-slate">
        <div class="zone-title">
          <span class="zone-label">{'显式保持禁用项（Guardrail · 未通过因果门槛前不启用）' if z else 'Explicitly Disabled Capabilities (Pending Causal Proof)'}</span>
          <span class="zone-hint">{'详见 docs/cognitive-core/finding-ledger.md' if z else 'See docs/cognitive-core/finding-ledger.md'}</span>
        </div>
        <div class="stack">
          <div class="card dashed accent-slate">
            <div class="c-head"><span class="c-title">{'Model Curator（模型自主策展写入）' if z else 'Model Curator (Autonomous Model Curation)'}</span><span class="c-tag t-slate">{'显式禁用' if z else 'Disabled'}</span></div>
            <p class="c-desc">{'禁止大模型绕过 Host 事务直接改写长期记忆图谱层级或撤销受保护证据节点。' if z else 'Models cannot bypass Host transactions to mutate long-term memory tiers or revoke protected nodes.'}</p>
          </div>
          <div class="card dashed accent-slate">
            <div class="c-head"><span class="c-title">{'Autonomous Epoch（无监督跨轮自主纪元切换）' if z else 'Autonomous Epoch (Unsupervised Epoch Rotation)'}</span><span class="c-tag t-slate">{'显式禁用' if z else 'Disabled'}</span></div>
            <p class="c-desc">{'待受控基准证明净正向收益前保持关闭；诚实区分工程可达性与学习增益。' if z else 'Kept off pending controlled causal benchmarks proving net positive learning benefit.'}</p>
          </div>
        </div>
      </div>
    </div>
    """
    return wrap_doc(
        "08 / 08",
        "Cognitive Core · ADR-0023" if not z else "认知核心 · ADR-0023",
        "Cognitive Core v1.0、受验经验闭环与 Host Lifecycle Governor" if z else "Cognitive Core v1.0, Verified Experience & Host Lifecycle Governor",
        (
            "展示四维上下文图谱、Attention Light 有界召回、受验经验检查实证、Host 独占 Governor 事务，以及显式禁用的自主策展边界。"
            if z
            else "Visualizes the 4D Context Graph, Attention Light recall, host-approved Experience reuse, Host-only Governor, and explicitly disabled autonomous components."
        ),
        lang,
        body,
        "docs/cognitive-core/architecture.zh-CN.md" if z else "docs/cognitive-core/architecture.md",
    )


DIAGRAMS = [
    ("system-architecture", build_01_system_architecture),
    ("agent-execution-flow", build_02_execution_flow),
    ("workflow-cognitive-dual-plane", build_03_dual_plane),
    ("persistence-data-flow", build_04_persistence),
    ("context-projection-budget", build_05_context_projection),
    ("verifiable-delegation-flow", build_06_delegation),
    ("security-trust-isolation", build_07_security_trust),
    ("cognitive-experience-lifecycle", build_08_cognitive_core),
]


def main() -> None:
    OUT_DIR.mkdir(parents=True, exist_ok=True)
    with sync_playwright() as p:
        browser = p.chromium.launch(
            executable_path=CHROME_PATH if os.path.exists(CHROME_PATH) else None,
            headless=True,
        )
        context = browser.new_context(
            viewport={"width": 1520, "height": 1400},
            device_scale_factor=2,
        )
        page = context.new_page()

        for slug, builder in DIAGRAMS:
            for lang, suffix in (("en", ".png"), ("zh", ".zh-CN.png")):
                html = builder(lang)
                page.set_content(html, wait_until="load")
                stage = page.locator("#stage")
                out_path = OUT_DIR / f"{slug}{suffix}"
                stage.screenshot(path=str(out_path), type="png")
                size_kb = out_path.stat().st_size / 1024
                print(f"Rendered {out_path.relative_to(REPO_ROOT)} ({size_kb:.1f} KB)")

        browser.close()


if __name__ == "__main__":
    main()
