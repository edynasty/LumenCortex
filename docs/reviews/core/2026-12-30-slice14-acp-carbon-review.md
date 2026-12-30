# Slice 1–4 与外部 ACP 模型目录：Carbon 终审闭环（2026-12-30）

**状态：离线门禁全绿，待原生 Wails 打包实机冒烟。** Carbon 对 `b656470bdc` 的终审结论为 0 P0、0 P1，Slice 1–4 底座与沙盒边界通过。下列补项依据审计反馈和本地离线回归归档，不代表 Carbon 对后续合流提交重新签署。

## 范围与可复核对象

|对象|Git 标识与边界|
|---|---|
|主工作区基线|`7cbe3d5d7057468136a3cc34a27862adfb4a569e`|
|分支 A|`73e6cdd55fc31e4162086b344b90ba72d69dd722`：测试分波、驻留进程回收与 UTF-8 截断|
|分支 B|`7bda7b00de06377001626557f594cde165ff79fa`：`model_config`、模型档位元数据及 `fast` 兼容别名|
|合流底座|`713e148c71417ddf2b86fedd04f7041eda96c378`，先 A 后 B|
|初审闭环快照|`b656470bdc67059fbe4904149db048d0acc36c93`|
|终审闭环树|`05e93387e152dadcf1b009fc62746a77fe4c5807`，相对初审快照仅 9 个文件，+205 / −23|
|合流前原始快照|`refs/snapshots/final-slice14-acp-20261230T064123Z` → `317e44e966272d845170f32e6866b4dda3798d82`，树与终审闭环树一致|

## 初审与终审修复证据

|编号|修复位置与约束|离线证据|
|---|---|---|
|P2-01|`internal/acpclient/catalog.go`：模型变更时不重放已存的 `thought_level`、`model_config` 或 `service_tier`，保留显式选择。|`TestModelSwitchRestoresOnlyApplicableSettings` 覆盖跨协议、不同默认值、显式合法与非法档位和同模型恢复。|
|P3-01|`runtime/harness_live.go`：尾部切片跨过 UTF-8 续字节时不读越界。|`TestHarnessTailShortUTF8Limits` 覆盖 0–5 字节限长。|
|P3-02|`internal/acp/options.go`：无档位时不发布空选择器。|`TestSelectionOmitsUnavailableServiceTier` 覆盖切出和切回；`TestSelectionTierMetadataNormalizesUnsupportedProtocol` 约束 `grpc` 的空数组、默认 `none`、不支持 Fast 且拒绝 `fast`。|
|P2-NEW-01|`desktop/frontend/src/app/hooks/useHarness.ts`：热目录选执行器及草稿回切时显式传递所示模型，不继承授权。|`HarnessControls.test.tsx` 检查直接 Start 携带 `deployment=demo/other`、回切保留 `demo/fast`；冷探测语义不变。|
|P2-NEW-02|`runtime/harness.go`：内部探针到期以 `protocol_error` 覆盖旧快照并退避一分钟，父请求取消不覆盖。|`TestExternalHarnessProbeTimeoutReplacesStaleCatalog` 运行挂起的子进程，检查批量、冷读、单点和取消；撤权用例通过 race。|
|P3-NEW-01|`internal/acpclient/selectors.go`：过滤拼接回显的解析路径和配置路径。|`TestHarnessSelectorsRejectEmbeddedExecutablePaths` 验证版本、标签和选项值。|
|P3-NEW-02|`runtime/harness_catalog.go`：工作区规范路径参与快照键。|`TestExternalHarnessTurnUpdatesCatalogWithoutProbe` 验证真实轮次写入后通过路径别名冷读。|
|P3-NEW-03|`internal/migrate/sql/down/0046_dispatch_home.down.sql`：订单或命令记录存在均禁止有损降级。|`TestDispatchHomeDowngradePreservesCommandWithoutOrder` 检查拒绝降级、重开保留回执和清空后可降级。|

## 合流语义与验证边界

- 三方合流保留 A 的进程关闭、租约释放与完成通知顺序，目录路径仍绑定实际启动的可执行文件。原生模型保留 B 的 `serviceTiers`（无档位为 `[]`）、`defaultServiceTier`、`supportsFastMode`；仅有档位时发布 `model_config`。外部模型仍受信任、会话执行器锁域与图片输入限制。
- 初审闭环后 Core 指定六组包 1,765 通过、29 跳过、0 失败；Desktop Go、TypeScript 通过，Vitest 1,941 通过，Playwright 专项 9 通过。安装版 OMP 在隔离 HOME、仅本地回环服务的 Darwin 沙盒下完成探测与提示。SQLite 0039–0047、撤权擦除与 WAL 重开、双账取消与崩溃恢复、Host 权限协商及零直连基线均有离线验证。
- 终审补项后 `go test ./internal/acpclient/... ./internal/migrate/...`、`go test ./runtime -run 'Test(ExternalHarness|Harness)'`、`tsc --noEmit` 和两份选择器单测均通过（61 个前端用例）。另有 5 个定向 race 用例、3 个 OMP Dispatch 用例及相关包 vet 通过。上述计数对应各次验证快照，不混同于合流后的新一轮门禁。
- 分支 A 的截断回归实际名称为 `TestReviewSegmentRoundsUTF8Inward` 与 `TestProviderReviewerPartialScopeCannotPass`，两者在合流底座通过。`TestTruncateReviewPayload` 无匹配，不作为通过证据。
- 不包含真实付费模型、生产 Webhook、发布签名或原生 Wails 打包实机验收。浏览器验证不替代原生窗口测试。
