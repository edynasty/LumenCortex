# ADR-0010：基于 Session Store 的 Notes 和历史检索

## 背景
对话窗口会裁掉较早消息；新 Session 也需要找到以前的决定、尝试和结果。

## 决策
- Notes 保存在 Task State，不另建重复的 Context 数据库。
- Notes 可由 Agent 或用户明确写入，并限制长度、数量和引用路径。
- `read_thread` 读取指定 Session 的目标、状态、Notes、未完成任务和结果。
- `recall` 在有限 Session 候选中按目标、Brief、Notes、Resolution 和最终回答检索。
- 引用文件变化或删除时将 Note 标为 stale，不静默隐藏或删除。
- Note 文本不能满足检查、Work Unit 证据或完成条件。
- 窗口内固定的块（取代 2026-11-24 的回执投影 `f5f2443`）：从运行启动时渲染的 Task State 块开始，只要必要的更新仍在窗口内，就逐字节复用该块（`internal/agent/context_epoch.go`）。此后的变化通过两种途径到达模型：
  - 本次运行自己写入、且 ID 不在该块中的 Note，由它自己的 `note_write` 结果呈现（英文版不变量 C5）。Request Envelope 保留该 Note 的 `ts:note:*` 引用，记 `projectionVersion = 3`；若回执补充了渲染范围之外的引用，则记为 `4`（ADR-0024 §10）。
  - 其他任何变化都追加一行 `runtime_notice`，即相对于固定块的 Task State 更新。它涵盖 Work Unit、用户编辑，被删除、挤出或改写的 Note，以及本次运行此前写入的 Note。每次更新取代之前的更新，同时注明删除和插入的行数：插入零行表示删除，插入一行空文本表示保留一个空行。

  缓存仍可能有效时，追问可跨运行复用同一个块（ADR-0024）。窗口必须保留最新更新及其后表达有效笔记的全部回执。回执不可见时从受治理的状态补发更新。装不下必要行时改为使用当前块；答复成功入库后即以该块为新基线，不包含仅用于本次请求的补充信息，即使重新计算后的窗口扩大也一样。预览和失败请求不能推动基线变化。

  基线之前的更新行仍留在对话记录中，但模型在原位置只读到一行固定说明。更新行会复述 Notes，因此 `read_thread`、原文 Recall 与维护投影从不返回其内容；其他线程只能从该线程的 Task State 读取 Notes。维护投影还会扣留 `note_write`、`recall` 与 `read_thread` 的参数和结果，只有写出投影当前所示 Note 的那次 `note_write` 例外，且其内容由该 Note 重新生成，不取自存储行；`read_knowledge` 历史照常保留。

## 实现原理
Session Store 本身就是索引，避免重复存储。Recall 在读取时计算分数，不保存临时排名。删除 Session 后，它自然不再出现在 Recall 结果中。
