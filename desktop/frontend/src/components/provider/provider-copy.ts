export type ProviderLocale = "zh-CN" | "en";

export const providerCopy = {
  "zh-CN": {
    title: "模型与提供商",
    global: "全局",
    project: "当前项目",
    globalHint: "适用于所有项目",
    projectHint: "只覆盖当前项目",
    addProvider: "添加提供商",
    providers: "提供商",
    modelsTitle: "模型",
    modelCount: "{count} 个模型",
    modelCountOne: "1 个模型",
    actionsOf: "{name}的操作",
    stateNoKey: "缺少密钥",
    stateConnected: "连接正常",
    stateFailed: "连接失败",
    testing: "正在测试",
    discovering: "正在读取模型",
    images: "图像",
    noTools: "不支持工具调用",
    outputShort: "输出",
    moreOptions: "更多选项",
    aboutKey: "关于 API Key 的保存",
    presets: "快速添加",
    custom: "自定义",
    testConnection: "测试连接",
    discoverModels: "发现模型",
    discoveredModels: "发现并同步了 {count} 个模型",
    discoveredTruncated: "已同步前 {count} 个模型，其余请手动添加",
    discoveredNone: "连接正常，但提供商没有返回模型",
    connectionOk: "连接正常，可用模型 {count} 个",
    probeCredentialMissing: "没有找到已保存的 API Key，请先设置",
    probeUnauthorized: "API Key 无效或没有权限（HTTP {status}）",
    probeUpstreamStatus: "提供商返回错误（HTTP {status}）",
    probeTimeout: "连接超时，请检查网络和 Base URL",
    probeUnreachable: "无法连接，请检查网络和 Base URL",
    probeInvalidResponse: "返回内容不是模型列表，请检查 Base URL",
    probeUntrusted: "项目未受信任，请先信任再测试",
    testAfterSave: "请先保存，再测试环境变量",
    noProviders: "还没有提供商",
    noProvidersBody: "添加一个提供商，然后为它配置模型。",
    providerId: "Provider ID",
    providerName: "显示名称",
    baseUrl: "Base URL",
    endpoint: "完整 Endpoint（可选）",
    apiKey: "API Key 环境变量",
    apiKeyPlaceholder: "DEEPSEEK_API_KEY",
    package: "协议",
    promptCache: "提示词缓存",
    cacheOff: "关闭（off）",
    cacheUnsupported: "当前协议不支持这个缓存时长，请重新选择。",
    fast: "Fast",
    fastLabel: "优先响应",
    fastHint: "仅作用于此模型，下次运行生效。可能产生额外费用。",
    fastStandard: "标准",
    fastUnsupported: "此协议不支持 Fast。",
    fastProjectOverride: "当前项目已覆盖此模型的档位，请在项目中修改。",
    fastDraft: "切换 Fast 前，请先保存或放弃模型与提供商中的草稿。",
    fastTrust: "信任项目后才能启用项目档位。",
    save: "保存",
    cancel: "取消",
    close: "关闭",
    edit: "编辑",
    remove: "删除",
    addModel: "添加模型",
    modelId: "模型 ID",
    modelName: "显示名称",
    upstreamModelId: "上游 modelID",
    context: "上下文",
    output: "最大输出",
    default: "默认",
    setDefault: "设为默认",
    noModels: "还没有模型",
    advanced: "角色路由与高级配置",
    newRole: "新建角色",
    roleExists: "角色已存在，请切换到对应标签。",
    roleCreateHint: "添加第一个模型后，新角色会出现在上方。",
    advancedHint: "仅编辑以下提供商与角色。保存时保留文件中的其他配置和已有注释。API Key 只填引用。",
    invalidDraft: "请检查配置语法、字段名、角色候选和密钥引用。必须保留 providers 对象。",
    advancedStale: "开始编辑后文件已变化，保存会覆盖那次修改。放弃后可看到最新内容。",
    inherited: "当前运行时会合并全局配置和项目覆盖。",
    deleteProviderConfirm: "删除这个提供商及其模型？",
    deleteModelConfirm: "删除这个模型？",
    invalidProviderId: "Provider ID 不能为空，也不能包含 /。",
    providerIdConflict: "这个 Provider ID 已存在。",
    modelIdConflict: "这个模型 ID 已存在。",
    invalidModelId: "模型 ID 不能为空，也不能包含 /。",
    loading: "正在读取配置…",
    loadFailed: "无法读取模型配置。",
    protocols: {
      "openai-compatible": "OpenAI Compatible",
      "openai-responses": "OpenAI Responses",
      "anthropic-messages": "Anthropic Messages",
    },
    envHint: "这里只填写环境变量名。LumenCortex 会保存 {env:VAR_NAME} 引用，不会把真实密钥写入配置文件。",
    emptyProjectScope: "当前项目没有单独配置，使用全局的提供商。",
    effectiveDefault: "当前默认"
    ,protocolHintOpenai: "OpenAI Compatible：发送 /chat/completions 请求，密钥放在 Authorization: Bearer 请求头。"
    ,protocolHintResponses: "OpenAI Responses：发送 /v1/responses 请求，密钥放在 Authorization: Bearer 请求头。"
    ,endpointDefaultResponses: "留空时自动补全 /v1/responses。如果 Base URL 末尾已有 /v1，只追加 /responses。"
    ,statusLoadFailed: "无法读取密钥状态。"
    ,protocolHintAnthropic: "Anthropic Messages：发送 /v1/messages 请求，密钥放在 x-api-key 请求头，并附带 anthropic-version。"
    ,anthropicBasePlaceholder: "https://api.anthropic.com"
    ,anthropicEndpointPlaceholder: "https://api.anthropic.com/v1/messages"
    ,endpointDefaultAnthropic: "留空时使用 baseURL + /v1/messages。"
    ,invalidEnvName: "API Key 环境变量名只能包含字母、数字和下划线，且以字母或下划线开头；不能直接粘贴密钥。"
    ,invalidEnvNameFix: "修正 API Key 环境变量名后才能保存。"
    ,apiKeySection: "API Key"
    ,keySaved: "已保存在本机"
    ,keyEnvSet: "读取环境变量 {name}（已设置）"
    ,keyEnvUnset: "读取环境变量 {name}（未设置）"
    ,keyNone: "未配置 API Key"
    ,keyInputPlaceholder: "sk-… 或 ${ENV_NAME}"
    ,keyMasked: "••••••••"
    ,replaceKey: "替换"
    ,keyActions: "API Key 操作"
    ,removeKey: "清除已保存的 API Key"
    ,confirmRemoveKey: "仅清除本机保存的 API Key，保留提供商和模型？"
    ,confirmRemoveKeyAction: "确认清除"
    ,storedHint: "直接输入密钥，或输入 ${ENV_NAME} 从环境变量读取。密钥保存在 LumenCortex 配置目录的本地文件中（仅当前用户可读，未加密）；配置文件只保留一个引用。"
    ,keySaveFailed: "保存 API Key 失败。"
    ,keyRemoveFailed: "移除 API Key 失败。"
    ,reasoningFormat: "推理格式"
    ,reasoningFormatDefault: "包默认"
    ,reasoningFormatHint: "由协议决定可选值：Anthropic Messages 可选 adaptive（模型自行决定思考量），其他协议按各自的方式传递档位。"
    ,reasoningEfforts: "支持的档位"
    ,reasoningEffortsHint: "留空时使用模型家族的默认档位（如有）。"
    ,reasoningAdaptiveNoNone: "adaptive 思考无法关闭，也没有「极低」档，因此不能包含「无」和「极低」。"
    ,reasoningNoOptions: "这个协议没有可选的推理格式。"
  },
  en: {
    title: "Models & Providers",
    global: "Global",
    project: "Project",
    globalHint: "Used by every project",
    projectHint: "Overrides this project only",
    addProvider: "Add provider",
    providers: "Providers",
    modelsTitle: "Models",
    modelCount: "{count} models",
    modelCountOne: "1 model",
    actionsOf: "Actions for {name}",
    stateNoKey: "Key missing",
    stateConnected: "Connected",
    stateFailed: "Connection failed",
    testing: "Testing",
    discovering: "Reading models",
    images: "Images",
    noTools: "No tool calling",
    outputShort: "Output",
    moreOptions: "More options",
    aboutKey: "How API keys are kept",
    presets: "Quick add",
    custom: "Custom",
    testConnection: "Test connection",
    discoverModels: "Discover models",
    discoveredModels: "Discovered and synced {count} models",
    discoveredTruncated: "Synced the first {count} models; add the others by hand",
    discoveredNone: "Connected, but the provider listed no models",
    connectionOk: "Connected, {count} models available",
    probeCredentialMissing: "No saved API key was found; set one first",
    probeUnauthorized: "The API key is invalid or not permitted (HTTP {status})",
    probeUpstreamStatus: "The provider returned an error (HTTP {status})",
    probeTimeout: "The connection timed out; check the network and the base URL",
    probeUnreachable: "Could not connect; check the network and the base URL",
    probeInvalidResponse: "The answer is not a model list; check the base URL",
    probeUntrusted: "The project is not trusted; trust it before testing",
    testAfterSave: "Save the variable before testing it",
    noProviders: "No providers yet",
    noProvidersBody: "Add a provider, then define one or more models.",
    providerId: "Provider ID",
    providerName: "Display name",
    baseUrl: "Base URL",
    endpoint: "Exact endpoint (optional)",
    apiKey: "API key environment variable",
    apiKeyPlaceholder: "DEEPSEEK_API_KEY",
    package: "Protocol",
    promptCache: "Prompt cache",
    cacheOff: "Off",
    cacheUnsupported: "Choose a cache duration supported by this protocol.",
    fast: "Fast",
    fastLabel: "Priority processing",
    fastHint: "Applies to this model from the next run. May cost more.",
    fastStandard: "Standard",
    fastUnsupported: "This protocol does not support Fast.",
    fastProjectOverride: "This project overrides the model tier. Edit it in Project.",
    fastDraft: "Save or discard your Models & Providers draft before switching Fast.",
    fastTrust: "Trust this project to enable its model tiers.",
    save: "Save",
    cancel: "Cancel",
    close: "Close",
    edit: "Edit",
    remove: "Delete",
    addModel: "Add model",
    modelId: "Model ID",
    modelName: "Display name",
    upstreamModelId: "Upstream modelID",
    context: "Context",
    output: "Max output",
    default: "Default",
    setDefault: "Set default",
    noModels: "No models yet",
    advanced: "Role routing and advanced settings",
    newRole: "New role",
    roleExists: "This role already exists. Select its tab instead.",
    roleCreateHint: "Add the first model to create a tab for this role.",
    advancedHint: "Edit only the providers and roles shown here. Saving keeps other settings and existing file comments. Use references for API keys.",
    invalidDraft: "Check the syntax, field names, role candidates and key references. Keep the providers object.",
    advancedStale: "The file changed after you began editing; saving would overwrite that change. Discard to see the current file.",
    inherited: "Runtime uses the merged result of global settings and project overrides.",
    deleteProviderConfirm: "Delete this provider and all of its models?",
    deleteModelConfirm: "Delete this model?",
    invalidProviderId: "Provider ID is required and cannot contain /.",
    providerIdConflict: "This Provider ID already exists.",
    modelIdConflict: "This model ID already exists.",
    invalidModelId: "Model ID is required and cannot contain /.",
    loading: "Loading provider settings…",
    loadFailed: "Could not read the model catalog.",
    protocols: {
      "openai-compatible": "OpenAI Compatible",
      "openai-responses": "OpenAI Responses",
      "anthropic-messages": "Anthropic Messages",
    },
    envHint: "Enter only the environment variable name. LumenCortex stores a {env:VAR_NAME} reference and never persists the resolved secret.",
    emptyProjectScope: "No overrides here. This project uses the global providers.",
    effectiveDefault: "Effective default"
    ,protocolHintOpenai: "OpenAI Compatible: sends /chat/completions requests with the key in an Authorization: Bearer header."
    ,protocolHintResponses: "OpenAI Responses: sends /v1/responses requests with the key in an Authorization: Bearer header."
    ,endpointDefaultResponses: "When empty, appends /v1/responses to the base URL, or just /responses if it ends in /v1."
    ,statusLoadFailed: "Could not read the key status."
    ,protocolHintAnthropic: "Anthropic Messages: sends /v1/messages requests with the key in an x-api-key header, plus anthropic-version."
    ,anthropicBasePlaceholder: "https://api.anthropic.com"
    ,anthropicEndpointPlaceholder: "https://api.anthropic.com/v1/messages"
    ,endpointDefaultAnthropic: "Defaults to baseURL + /v1/messages when empty."
    ,invalidEnvName: "The API key environment variable name may only contain letters, digits and underscores and must start with a letter or underscore; pasting a literal key is not supported."
    ,invalidEnvNameFix: "Fix the API key variable name to save."
    ,apiKeySection: "API key"
    ,keySaved: "Saved locally"
    ,keyEnvSet: "Reads environment variable {name} (set)"
    ,keyEnvUnset: "Reads environment variable {name} (not set)"
    ,keyNone: "No API key configured"
    ,keyInputPlaceholder: "sk-… or ${ENV_NAME}"
    ,keyMasked: "••••••••"
    ,replaceKey: "Replace"
    ,keyActions: "API key actions"
    ,removeKey: "Clear saved API key"
    ,confirmRemoveKey: "Clear the locally saved API key and keep the provider and its models?"
    ,confirmRemoveKeyAction: "Confirm removal"
    ,storedHint: "Enter the key itself, or ${ENV_NAME} to read it from an environment variable. A key is stored in a local file in the LumenCortex config folder (readable only by your user, not encrypted); the config file keeps only a reference."
    ,keySaveFailed: "Saving the API key failed."
    ,keyRemoveFailed: "Removing the API key failed."
    ,reasoningFormat: "Reasoning format"
    ,reasoningFormatDefault: "Package default"
    ,reasoningFormatHint: "The protocol decides the choices: Anthropic Messages offers adaptive (the model decides how much to think); other protocols send the level their own way."
    ,reasoningEfforts: "Accepted levels"
    ,reasoningEffortsHint: "Leave empty to use the model family's default levels where available."
    ,reasoningAdaptiveNoNone: "Adaptive thinking cannot be turned off and has no Minimal level, so None and Minimal are not available."
    ,reasoningNoOptions: "This protocol has no reasoning format to choose."
  }
} as const;
