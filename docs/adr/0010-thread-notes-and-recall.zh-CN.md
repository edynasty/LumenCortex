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
- 回执投影（2026-11-24，`f5f2443`）：请求可以在 Task State 块末尾、原 Notes 列表的位置只放一行固定说明，使 Note 写入不再改变请求前缀。该说明写明：对话记录中每个 ID 最新一次成功的 `note_write` 结果就是当前的 Agent Note。必须同时满足以下全部条件（`internal/agent/receipt_notes.go`），其余请求仍在块内列出 Notes：
  - 运行非交互、非恢复，没有 Workflow、没有进行中的修复，也没有显式 Token 或费用预算。
  - Full 窗口自 seq 0 起包含全部历史，且本步提供 `note_write`。
  - 块内没有执行任务，没有被截断，并且列出了每一条 Note（没有只计数、不列出的 Note）。
  - 每条 Note 都是未经用户改写的 Agent Note，并与其 ID 在该历史中最新一次成功且配对的 `note_write` 结果逐字段一致；每个这样的结果所指的 Note 仍在线程中。没有 Note 的线程，在历史中没有成功的 `note_write` 结果时同样适用：此时块以该说明行结尾，没有列表。
  - 线程计数器分配过的每个 ID 都仍有对应的 Note（`NoteSeq` 等于 Note 数量）。这类 Note 一旦被删除或被挤出，该线程此后不再使用回执投影；宿主指定 ID（`u…`）的用户 Note 只在它存在期间使回执投影停用。
  - 历史中没有 `note_remove` 调用，没有导入行、恢复行或轮次行，也没有运行时无法按自身回执或拒绝格式读取的 `note_write` 结果（例如带有 Hook 反馈的结果）。
  - 加上说明行之后，块不超过 `MaxBlockBytes`，也不超过候选模型的可用输入。

  此时 Notes 以工具输出的形式到达模型（英文版不变量 C5）；Request Envelope 保留 `ts:note:*` 引用并记 `projectionVersion = 3`（ADR-0024 §10）。

## 实现原理
Session Store 本身就是索引，避免重复存储。Recall 在读取时计算分数，不保存临时排名。删除 Session 后，它自然不再出现在 Recall 结果中。
