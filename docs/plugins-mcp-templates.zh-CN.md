# Plugins 和 MCP 模板

MCP 用于把外部工具或服务接入 LumenCortex。Plugin/模板提供配置样例和能力说明，不代表 Core 内置了对应的外部服务。

## MCP 配置

`mcp.json` 中的 `servers` 以服务名为键。`type` 支持 `stdio`（默认，使用 `command`、`args`、`env`）、`http`（Streamable HTTP）和 `sse`（旧式事件流）。远程服务设置 `url` 和可选 `headers`，仍兼容 `transport: "streamable-http"` 及其 Unix 套接字。HTTP 可接收 JSON 或 SSE 响应；旧式 SSE 经长连接 GET 发现同源 POST 端点，不跨域转发凭据。

全局配置中的请求头可引用 `{env:NAME}` 或 `{secret:NAME}`，例如 `"Authorization": "Bearer {secret:SEARCH_TOKEN}"`。在连接或发请求时解析，不把密钥明文写进 URL、配置或目录。

ACP 客户端可提交这三类服务，`env` 与 `headers` 是 `{name, value}` 数组，只接受字面值，不解析宿主机凭据。仅 Full 模式会询问启动权限：本轮允许、本会话绑定内允许或拒绝。授权不跨会话，关闭、重新绑定或重启后失效。未知传输类型告警后跳过，不影响其余服务。

## 工具结果

标准 `image`、内嵌图片资源和图片 Data URL 在进入文本结果前会被替换为摘要。当前模型支持视觉且本步预算足够时，工具组最多附带 4 张通过校验的 PNG、JPEG、WebP 或 GIF，每张解码后最多 10 MiB。图片按尺寸计入窗口，随 `toolCallId` 发送。像素仅用于本次运行，文本模型、超限情况与重放只看到摘要；需要再次查看时重新调用工具。

默认上限为提取图片后 1 MiB 的序列化文本。显式 `maxResultBytes` 还限制包含编码图片的完整输入结果。通过限额的文本超过 32 KiB 或当前分配的工具预算时，只显示头尾预览、`total` 总字节数和 `kept` 保留字节数。允许 `read_output` 且成功保存时，回执里有 `outputId` 和可直接使用的 `read_output` 参数，使用 `handle` 与字节偏移 `offset` 分页或检索。内容保存在会话私有的 `outputs/` 暂存区，与命令输出遵循相同的撤回、清理和会话隔离规则；句柄不是永久链接。

## 工作区配置与信任

全局配置由用户管理。项目目录中的 MCP 配置只有在该工作区被明确加入信任列表后才生效。

撤销信任后，项目 Server 的工具不再提供给新的调用。项目配置不能通过声明只读来覆盖 Server 实际没有声明的权限。

## 工具权限

每个工具都有有效权限：

- read：读取。
- write：修改数据。
- exec：执行命令或产生执行副作用。

有效权限来自 Server 声明和可信 Host 覆盖配置。Agent 的当前策略仍然可以进一步限制权限。

## 生命周期

Engine 打开时不会自动启动所有 MCP Server。需要读取工具目录或调用工具时才启动；空闲、显式停止或 Engine 关闭时按规则停止。

启动失败、崩溃或调用超时会作为工具错误返回，不应伪装成功。

## 模板管理

官方模板是配置数据，可以通过 CLI 查看和应用。应用模板不会自动授予超出当前策略的权限。

MCP 接入不等于浏览器、电脑操作或任意外部系统已经成为 Core 内置能力。
