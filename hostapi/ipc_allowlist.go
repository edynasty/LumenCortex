package hostapi

// ExposureTier classifies whether a catalog method may be exposed on the local daemon IPC transport
// (Amendment A3). No IPC router may expose methods by iterating Catalog() without checking this map.
type ExposureTier string

const (
	ExposureIPC          ExposureTier = "ipc"
	ExposureEmbeddedOnly ExposureTier = "embedded_only"
)

// MutationClass classifies how an IPC method handles side-effect durability and idempotency (P2-ENG-02).
type MutationClass string

const (
	// MutationNone is a read-only query or event stream.
	MutationNone MutationClass = "none"
	// MutationDurableReceipt is a workspace-scoped non-idempotent or stateful mutation backed by
	// durable SQLite host_command_receipts in the workspace store.
	MutationDurableReceipt MutationClass = "durable_receipt"
	// MutationIdempotentPresent is an intrinsically idempotent workspace mutation whose atomic write
	// still binds principal, scope, and durable receipt tracking when command identity is supplied.
	MutationIdempotentPresent MutationClass = "idempotent_presentation"
	// MutationGlobalControl is a daemon-global mutation backed by the daemon's global control
	// receipt domain (never borrowing an arbitrary workspace database).
	MutationGlobalControl MutationClass = "global_control"
	// MutationLifecycle is a daemon/workspace lifecycle or attachment command.
	MutationLifecycle MutationClass = "lifecycle"
	// MutationReceiptAcknowledge records the owner's acknowledgement of an outcome-unknown durable
	// receipt. Its command identity is the target receipt identity, so it is idempotent by that
	// identity and writes no receipt of its own (P2INC-OPUS-F03).
	MutationReceiptAcknowledge MutationClass = "receipt_acknowledge"
	// MutationLivePermission consumes a callback ID once. Neither a decision nor
	// its live reply may be persisted or replayed from a command receipt.
	MutationLivePermission MutationClass = "live_permission"
)

// IPCMethodSpec is the explicit A3 classification for one catalog method.
type IPCMethodSpec struct {
	Method            string
	Exposure          ExposureTier
	Mutation          MutationClass
	RequiresCommandID bool
	Notes             string
}

// ipcAllowlist explicitly classifies EVERY method in Catalog(). TestIPCAllowlistCoversEntireCatalog
// fails if any catalog method is missing an IPC classification.
var ipcAllowlist = map[string]IPCMethodSpec{
	MethodGoalBudgetUpdateV2:           {MethodGoalBudgetUpdateV2, ExposureIPC, MutationGlobalControl, true, "increase signed budget"},
	MethodDelegationPrepare:            {MethodDelegationPrepare, ExposureIPC, MutationGlobalControl, true, "prepare delegation"},
	MethodDelegationAuthorize:          {MethodDelegationAuthorize, ExposureIPC, MutationGlobalControl, true, "authorize delegation"},
	MethodDelegationRevoke:             {MethodDelegationRevoke, ExposureIPC, MutationGlobalControl, true, "withdraw delegation"},
	MethodDelegationList:               {MethodDelegationList, ExposureIPC, MutationNone, false, "read sealed delegations"},
	MethodWorktreesDispatchHolds:       {MethodWorktreesDispatchHolds, ExposureIPC, MutationNone, false, "inspect Target holds"},
	MethodWorktreesResolveDispatchHold: {MethodWorktreesResolveDispatchHold, ExposureIPC, MutationDurableReceipt, true, "resolve Target hold"},
	MethodHubRespawnDriftedTask:        {MethodHubRespawnDriftedTask, ExposureIPC, MutationDurableReceipt, true, "reassign drifted unit"},

	MethodGoalCreateDelivery:      {MethodGoalCreateDelivery, ExposureIPC, MutationGlobalControl, true, "create a delivery goal"},
	MethodDispatchMerge:           {MethodDispatchMerge, ExposureIPC, MutationGlobalControl, true, "approve publication"},
	MethodDispatchMerges:          {MethodDispatchMerges, ExposureIPC, MutationNone, false, "review pending and published candidates"},
	MethodDispatchCancelMerge:     {MethodDispatchCancelMerge, ExposureIPC, MutationGlobalControl, true, "decline or cancel publication"},
	MethodDispatchResolveMerge:    {MethodDispatchResolveMerge, ExposureIPC, MutationGlobalControl, true, "reconcile publication"},
	MethodWorktreesPendingApply:   {MethodWorktreesPendingApply, ExposureIPC, MutationNone, false, "inspect outstanding checkout duty"},
	MethodWorktreesVerifyAndApply: {MethodWorktreesVerifyAndApply, ExposureIPC, MutationDurableReceipt, true, "apply verified delivery to checkout"},
	MethodWorktreesResolveApply:   {MethodWorktreesResolveApply, ExposureIPC, MutationDurableReceipt, true, "resolve an existing checkout duty"},

	MethodGoalCreateV2:           {MethodGoalCreateV2, ExposureIPC, MutationGlobalControl, true, "goal.createV2"},
	MethodGoalGetV2:              {MethodGoalGetV2, ExposureIPC, MutationNone, false, "goal.getV2"},
	MethodGoalBudgetGetV2:        {MethodGoalBudgetGetV2, ExposureIPC, MutationNone, false, "goal.budget.getV2"},
	MethodDispatchPrepareOrderV2: {MethodDispatchPrepareOrderV2, ExposureIPC, MutationGlobalControl, true, "bot.dispatch.prepareOrderV2"},
	MethodDispatchWorkOrderV2:    {MethodDispatchWorkOrderV2, ExposureIPC, MutationNone, false, "bot.dispatch.workOrderV2"},
	MethodDispatchAuthorizeV2:    {MethodDispatchAuthorizeV2, ExposureIPC, MutationGlobalControl, true, "bot.dispatch.authorizeV2"},
	MethodRosterAppoint:          {MethodRosterAppoint, ExposureIPC, MutationGlobalControl, true, "bot.roster.appoint"},
	MethodRosterClone:            {MethodRosterClone, ExposureIPC, MutationGlobalControl, true, "bot.roster.clone"},
	MethodRosterUpdate:           {MethodRosterUpdate, ExposureIPC, MutationGlobalControl, true, "bot.roster.update"},
	MethodRosterArchive:          {MethodRosterArchive, ExposureIPC, MutationGlobalControl, true, "bot.roster.archive"},
	MethodRosterList:             {MethodRosterList, ExposureIPC, MutationNone, false, "read roster seats"},
	MethodDispatchStartBatch:     {MethodDispatchStartBatch, ExposureIPC, MutationGlobalControl, true, "bot.dispatch.startBatch"},
	MethodDispatchStartV2:        {MethodDispatchStartV2, ExposureIPC, MutationGlobalControl, true, "bot.dispatch.startV2"},
	MethodDispatchRevokeV2:       {MethodDispatchRevokeV2, ExposureIPC, MutationGlobalControl, true, "bot.dispatch.revokeV2"},
	MethodDispatchEvidenceV2:     {MethodDispatchEvidenceV2, ExposureIPC, MutationNone, false, "bot.dispatch.evidenceV2"},

	MethodBotWorkspaceList:         {MethodBotWorkspaceList, ExposureIPC, MutationNone, false, "bot.workspace.list"},
	MethodDispatchHarnesses:        {MethodDispatchHarnesses, ExposureIPC, MutationNone, false, "bot.dispatch.harnesses"},
	MethodDispatchGet:              {MethodDispatchGet, ExposureIPC, MutationNone, false, "bot.dispatch.get"},
	MethodDispatchList:             {MethodDispatchList, ExposureIPC, MutationNone, false, "bot.dispatch.list"},
	MethodDispatchWorkOrder:        {MethodDispatchWorkOrder, ExposureIPC, MutationNone, false, "bot.dispatch.workOrder"},
	MethodDispatchEvidence:         {MethodDispatchEvidence, ExposureIPC, MutationNone, false, "bot.dispatch.evidence"},
	MethodDispatchEffects:          {MethodDispatchEffects, ExposureIPC, MutationNone, false, "bot.dispatch.effects"},
	MethodDispatchHistory:          {MethodDispatchHistory, ExposureIPC, MutationNone, false, "bot.dispatch.history"},
	MethodDispatchPrepareOrder:     {MethodDispatchPrepareOrder, ExposureIPC, MutationGlobalControl, true, "bot.dispatch.prepareOrder"},
	MethodDispatchAuthorize:        {MethodDispatchAuthorize, ExposureIPC, MutationGlobalControl, true, "bot.dispatch.authorize"},
	MethodDispatchRevoke:           {MethodDispatchRevoke, ExposureIPC, MutationGlobalControl, true, "bot.dispatch.revoke"},
	MethodDispatchInstruction:      {MethodDispatchInstruction, ExposureIPC, MutationGlobalControl, true, "bot.dispatch.instruction"},
	MethodDispatchProbe:            {MethodDispatchProbe, ExposureIPC, MutationGlobalControl, true, "bot.dispatch.probe"},
	MethodDispatchStart:            {MethodDispatchStart, ExposureIPC, MutationGlobalControl, true, "bot.dispatch.start"},
	MethodDispatchSteer:            {MethodDispatchSteer, ExposureIPC, MutationGlobalControl, true, "bot.dispatch.steer"},
	MethodDispatchCancel:           {MethodDispatchCancel, ExposureIPC, MutationGlobalControl, true, "bot.dispatch.cancel"},
	MethodDispatchEffectResolve:    {MethodDispatchEffectResolve, ExposureIPC, MutationGlobalControl, true, "bot.dispatch.effect.resolve"},
	MethodDispatchAnswerPermission: {MethodDispatchAnswerPermission, ExposureIPC, MutationLivePermission, true, "bot.dispatch.answerPermission"},
	MethodBotList:                  {MethodBotList, ExposureIPC, MutationNone, false, "daemon bot inventory"},
	MethodBotGet:                   {MethodBotGet, ExposureIPC, MutationNone, false, "bot status"},
	MethodBotCreate:                {MethodBotCreate, ExposureIPC, MutationGlobalControl, true, "create a disabled bot home"},
	MethodBotSetEnabled:            {MethodBotSetEnabled, ExposureIPC, MutationGlobalControl, true, "enable or disable a bot"},
	MethodBotTurnStart:             {MethodBotTurnStart, ExposureIPC, MutationGlobalControl, true, "admit one private turn"},
	MethodBotTurnGet:               {MethodBotTurnGet, ExposureIPC, MutationNone, false, "turn status and user-visible answer"},
	MethodBotTurnCancel:            {MethodBotTurnCancel, ExposureIPC, MutationGlobalControl, true, "cancel one turn"},
	MethodBotMemoryGet:             {MethodBotMemoryGet, ExposureIPC, MutationNone, false, "read controlled memory"},
	MethodBotMemoryUpdate:          {MethodBotMemoryUpdate, ExposureIPC, MutationGlobalControl, true, "replace memory by digest"},
	MethodBotSoulGet:               {MethodBotSoulGet, ExposureIPC, MutationNone, false, "read private identity"},
	MethodBotSoulUpdate:            {MethodBotSoulUpdate, ExposureIPC, MutationGlobalControl, true, "replace identity by digest"},
	MethodBotSkillList:             {MethodBotSkillList, ExposureIPC, MutationNone, false, "private skill inventory"},
	MethodBotSkillGet:              {MethodBotSkillGet, ExposureIPC, MutationNone, false, "read private skill"},
	MethodBotSkillPut:              {MethodBotSkillPut, ExposureIPC, MutationGlobalControl, true, "create or replace a private skill by digest"},
	MethodBotSkillDelete:           {MethodBotSkillDelete, ExposureIPC, MutationGlobalControl, true, "delete a private skill by digest"},
	MethodBotChatList:              {MethodBotChatList, ExposureIPC, MutationNone, false, "private chat inventory"},
	MethodBotChatCreate:            {MethodBotChatCreate, ExposureIPC, MutationGlobalControl, true, "create a private side chat"},
	MethodBotChatArchive:           {MethodBotChatArchive, ExposureIPC, MutationGlobalControl, true, "archive or restore a side chat by revision"},
	MethodBotChatDelete:            {MethodBotChatDelete, ExposureIPC, MutationGlobalControl, true, "delete a side chat by revision"},
	MethodBotChatSend:              {MethodBotChatSend, ExposureIPC, MutationGlobalControl, true, "admit a private chat turn"},
	MethodBotChatHistory:           {MethodBotChatHistory, ExposureIPC, MutationNone, false, "read visible chat history and current activity"},
	MethodBotBindingList:           {MethodBotBindingList, ExposureIPC, MutationNone, false, "binding inventory"},
	MethodBotBindingPut:            {MethodBotBindingPut, ExposureIPC, MutationGlobalControl, true, "bind a managed workspace"},
	MethodBotBindingRevoke:         {MethodBotBindingRevoke, ExposureIPC, MutationGlobalControl, true, "revoke a binding"},

	MethodCardList:                   {MethodCardList, ExposureIPC, MutationNone, false, "private card inbox"},
	MethodCardGet:                    {MethodCardGet, ExposureIPC, MutationNone, false, "review a card and its actions"},
	MethodCardAnswer:                 {MethodCardAnswer, ExposureIPC, MutationGlobalControl, true, "record a specific decision"},
	MethodCardCancel:                 {MethodCardCancel, ExposureIPC, MutationGlobalControl, true, "cancel a pending decision"},
	MethodCardDecision:               {MethodCardDecision, ExposureIPC, MutationNone, false, "decision and continuation state"},
	MethodRoutineProposals:           {MethodRoutineProposals, ExposureIPC, MutationNone, false, "pending routine proposals"},
	MethodRoutineProposal:            {MethodRoutineProposal, ExposureIPC, MutationNone, false, "review a routine proposal"},
	MethodRoutineApprove:             {MethodRoutineApprove, ExposureIPC, MutationGlobalControl, true, "approve without enabling"},
	MethodRoutineReject:              {MethodRoutineReject, ExposureIPC, MutationGlobalControl, true, "reject a proposal"},
	MethodRoutineList:                {MethodRoutineList, ExposureIPC, MutationNone, false, "approved routine inventory"},
	MethodRoutineGet:                 {MethodRoutineGet, ExposureIPC, MutationNone, false, "review routine scope and grant"},
	MethodRoutineEnable:              {MethodRoutineEnable, ExposureIPC, MutationGlobalControl, true, "enable an approved routine"},
	MethodRoutinePause:               {MethodRoutinePause, ExposureIPC, MutationGlobalControl, true, "pause a routine"},
	MethodRoutineDisable:             {MethodRoutineDisable, ExposureIPC, MutationGlobalControl, true, "disable a routine"},
	MethodRoutineRevoke:              {MethodRoutineRevoke, ExposureIPC, MutationGlobalControl, true, "revoke routine authorization"},
	MethodRoutineHistory:             {MethodRoutineHistory, ExposureIPC, MutationNone, false, "routine execution history"},
	MethodNotificationList:           {MethodNotificationList, ExposureIPC, MutationNone, false, "delivery inventory"},
	MethodNotificationGet:            {MethodNotificationGet, ExposureIPC, MutationNone, false, "safe delivery status"},
	MethodNotificationRetry:          {MethodNotificationRetry, ExposureIPC, MutationGlobalControl, true, "retry an eligible delivery"},
	MethodNotificationChannels:       {MethodNotificationChannels, ExposureIPC, MutationNone, false, "redacted channel inventory"},
	MethodNotificationChannelPut:     {MethodNotificationChannelPut, ExposureIPC, MutationGlobalControl, true, "configure a notification channel"},
	MethodNotificationChannelDisable: {MethodNotificationChannelDisable, ExposureIPC, MutationGlobalControl, true, "disable a notification channel"},
	MethodNotificationChannelTest:    {MethodNotificationChannelTest, ExposureIPC, MutationGlobalControl, true, "enqueue a real test delivery"},

	MethodGoalCreate:           {MethodGoalCreate, ExposureIPC, MutationGlobalControl, true, "create a draft goal"},
	MethodGoalAuthorize:        {MethodGoalAuthorize, ExposureIPC, MutationGlobalControl, true, "authorize a draft goal"},
	MethodGoalPause:            {MethodGoalPause, ExposureIPC, MutationGlobalControl, true, "pause a goal"},
	MethodGoalResume:           {MethodGoalResume, ExposureIPC, MutationGlobalControl, true, "resume a paused goal"},
	MethodGoalCancel:           {MethodGoalCancel, ExposureIPC, MutationGlobalControl, true, "cancel a goal"},
	MethodGoalGet:              {MethodGoalGet, ExposureIPC, MutationNone, false, "private goal and accepted answer"},
	MethodGoalList:             {MethodGoalList, ExposureIPC, MutationNone, false, "goal inventory"},
	MethodGoalAttempts:         {MethodGoalAttempts, ExposureIPC, MutationNone, false, "attempt history"},
	MethodGoalEvidence:         {MethodGoalEvidence, ExposureIPC, MutationNone, false, "acceptance evidence"},
	MethodGoalDecisions:        {MethodGoalDecisions, ExposureIPC, MutationNone, false, "controller decisions"},
	MethodGoalBudgetGet:        {MethodGoalBudgetGet, ExposureIPC, MutationNone, false, "campaign limits and charges"},
	MethodGoalBudgetUpdate:     {MethodGoalBudgetUpdate, ExposureIPC, MutationGlobalControl, true, "increase campaign limits without resuming"},
	MethodGoalEffects:          {MethodGoalEffects, ExposureIPC, MutationNone, false, "effect inspection records"},
	MethodGoalEffectInspect:    {MethodGoalEffectInspect, ExposureIPC, MutationGlobalControl, true, "inspect unresolved effects"},
	MethodGoalEffectResolve:    {MethodGoalEffectResolve, ExposureIPC, MutationGlobalControl, true, "acknowledge an effect without replay"},
	MethodSessionContinuousGet: {MethodSessionContinuousGet, ExposureIPC, MutationNone, false, "private goal session policy"},
	MethodSessionContinuousSet: {MethodSessionContinuousSet, ExposureIPC, MutationGlobalControl, true, "set session policy without authorizing work"},

	MethodGitStage:                 {MethodGitStage, ExposureIPC, MutationDurableReceipt, true, "1.7 workspace command"},
	MethodGitUnstage:               {MethodGitUnstage, ExposureIPC, MutationDurableReceipt, true, "1.7 workspace command"},
	MethodGitRevert:                {MethodGitRevert, ExposureIPC, MutationDurableReceipt, true, "1.7 workspace command"},
	MethodGitCommit:                {MethodGitCommit, ExposureIPC, MutationDurableReceipt, true, "1.7 workspace command"},
	MethodGitPush:                  {MethodGitPush, ExposureIPC, MutationDurableReceipt, true, "1.7 workspace command"},
	MethodWorktreesPreflight:       {MethodWorktreesPreflight, ExposureIPC, MutationNone, false, "1.7 bounded read"},
	MethodSessionCreateWithContext: {MethodSessionCreateWithContext, ExposureIPC, MutationDurableReceipt, true, "1.7 workspace command"},
	MethodWorktreesAttach:          {MethodWorktreesAttach, ExposureIPC, MutationDurableReceipt, true, "1.7 workspace command"},
	MethodWorktreesApply:           {MethodWorktreesApply, ExposureIPC, MutationDurableReceipt, true, "1.7 workspace command"},
	MethodWorktreesRemove:          {MethodWorktreesRemove, ExposureIPC, MutationDurableReceipt, true, "1.7 workspace command"},
	MethodFilesLocalTarget:         {MethodFilesLocalTarget, ExposureIPC, MutationNone, false, "1.7 bounded read"},
	MethodTaskStateEdit:            {MethodTaskStateEdit, ExposureIPC, MutationDurableReceipt, true, "1.7 workspace command"},
	MethodTaskThreadNotes:          {MethodTaskThreadNotes, ExposureIPC, MutationNone, false, "1.7 bounded read"},
	MethodTaskThreadResolve:        {MethodTaskThreadResolve, ExposureIPC, MutationDurableReceipt, true, "1.7 workspace command"},
	MethodTaskContextReset:         {MethodTaskContextReset, ExposureIPC, MutationDurableReceipt, true, "1.7 workspace command"},
	MethodChecksResultsList:        {MethodChecksResultsList, ExposureIPC, MutationNone, false, "1.7 bounded read"},
	MethodChecksArtifactGet:        {MethodChecksArtifactGet, ExposureIPC, MutationNone, false, "1.7 bounded read"},
	MethodSessionCheckpointsList:   {MethodSessionCheckpointsList, ExposureIPC, MutationNone, false, "1.7 bounded read"},
	MethodAgentEffectivePrompt:     {MethodAgentEffectivePrompt, ExposureIPC, MutationNone, false, "1.7 bounded read"},
	MethodHubConfigure:             {MethodHubConfigure, ExposureIPC, MutationDurableReceipt, true, "1.7 workspace command"},
	MethodHubControl:               {MethodHubControl, ExposureIPC, MutationDurableReceipt, true, "1.7 workspace command"},
	MethodHubMessagesSend:          {MethodHubMessagesSend, ExposureIPC, MutationDurableReceipt, true, "1.7 workspace command"},
	MethodTaskProposedStart:        {MethodTaskProposedStart, ExposureIPC, MutationDurableReceipt, true, "1.7 workspace command"},
	MethodExecutionRunShell:        {MethodExecutionRunShell, ExposureIPC, MutationDurableReceipt, true, "1.7 workspace command"},
	MethodFilesWriteLeasesList:     {MethodFilesWriteLeasesList, ExposureIPC, MutationNone, false, "1.7 bounded read"},
	MethodSessionToolOutputs:       {MethodSessionToolOutputs, ExposureIPC, MutationNone, false, "1.7 bounded read"},
	MethodSkillsSave:               {MethodSkillsSave, ExposureIPC, MutationDurableReceipt, true, "1.7 workspace or global skill receipt"},
	MethodSkillsDelete:             {MethodSkillsDelete, ExposureIPC, MutationDurableReceipt, true, "1.7 workspace or global skill receipt"},
	MethodSkillsSetEnabled:         {MethodSkillsSetEnabled, ExposureIPC, MutationDurableReceipt, true, "1.7 workspace or global skill receipt"},

	MethodDebugDAPHost:                    {MethodDebugDAPHost, ExposureIPC, MutationNone, false, "Host API 1.6 dap query"},
	MethodDebugDAPDiscoverySet:            {MethodDebugDAPDiscoverySet, ExposureIPC, MutationGlobalControl, true, "Host API 1.6 dap command"},
	MethodDebugDAPGrantSet:                {MethodDebugDAPGrantSet, ExposureIPC, MutationDurableReceipt, true, "Host API 1.6 dap command"},
	MethodDebugDAPState:                   {MethodDebugDAPState, ExposureIPC, MutationNone, false, "Host API 1.6 dap query"},
	MethodDebugDAPStart:                   {MethodDebugDAPStart, ExposureIPC, MutationDurableReceipt, true, "Host API 1.6 dap command"},
	MethodDebugDAPControlAndWait:          {MethodDebugDAPControlAndWait, ExposureIPC, MutationDurableReceipt, true, "Host API 1.6 dap command"},
	MethodDebugDAPStop:                    {MethodDebugDAPStop, ExposureIPC, MutationDurableReceipt, true, "Host API 1.6 dap command"},
	MethodDebugDAPTakeover:                {MethodDebugDAPTakeover, ExposureIPC, MutationDurableReceipt, true, "Host API 1.6 dap command"},
	MethodDebugDAPSetBreakpoints:          {MethodDebugDAPSetBreakpoints, ExposureIPC, MutationDurableReceipt, true, "Host API 1.6 dap command"},
	MethodDebugDAPSetExceptionBreakpoints: {MethodDebugDAPSetExceptionBreakpoints, ExposureIPC, MutationDurableReceipt, true, "Host API 1.6 dap command"},
	MethodDebugDAPInspect:                 {MethodDebugDAPInspect, ExposureIPC, MutationNone, false, "Host API 1.6 dap query"},
	MethodDebugDAPEvaluate:                {MethodDebugDAPEvaluate, ExposureIPC, MutationDurableReceipt, true, "Host API 1.6 dap command"},
	MethodDebugDAPOutput:                  {MethodDebugDAPOutput, ExposureIPC, MutationNone, false, "Host API 1.6 dap stream"},
	MethodDebugAgentStart:                 {MethodDebugAgentStart, ExposureIPC, MutationDurableReceipt, true, "Host API 1.6 agent command"},
	MethodDebugAgentSnapshot:              {MethodDebugAgentSnapshot, ExposureIPC, MutationNone, false, "Host API 1.6 agent query"},
	MethodDebugAgentControl:               {MethodDebugAgentControl, ExposureIPC, MutationDurableReceipt, true, "Host API 1.6 agent command"},
	MethodDebugAgentWatch:                 {MethodDebugAgentWatch, ExposureIPC, MutationNone, false, "Host API 1.6 agent stream"},
	MethodPluginsRuntimeStatus:            {MethodPluginsRuntimeStatus, ExposureIPC, MutationNone, false, "Host API 1.6 plugins query"},
	MethodPluginsDeclarativeCatalog:       {MethodPluginsDeclarativeCatalog, ExposureIPC, MutationNone, false, "Host API 1.6 plugins query"},
	MethodPluginsDeclarativeData:          {MethodPluginsDeclarativeData, ExposureIPC, MutationNone, false, "Host API 1.6 plugins query"},
	MethodPluginsDeclarativeAction:        {MethodPluginsDeclarativeAction, ExposureIPC, MutationDurableReceipt, true, "Host API 1.6 plugins command"},
	MethodMCPConfigScopeGet:               {MethodMCPConfigScopeGet, ExposureIPC, MutationNone, false, "Host API 1.6 mcp query"},
	MethodMCPConfigRecordUpsert:           {MethodMCPConfigRecordUpsert, ExposureIPC, MutationGlobalControl, true, "Host API 1.6 mcp command"},
	MethodMCPConfigRecordDelete:           {MethodMCPConfigRecordDelete, ExposureIPC, MutationGlobalControl, true, "Host API 1.6 mcp command"},
	MethodMCPLiveStatuses:                 {MethodMCPLiveStatuses, ExposureIPC, MutationNone, false, "Host API 1.6 mcp query"},
	MethodMCPLiveTools:                    {MethodMCPLiveTools, ExposureIPC, MutationNone, false, "Host API 1.6 mcp query"},
	MethodMCPLiveRefreshTools:             {MethodMCPLiveRefreshTools, ExposureIPC, MutationDurableReceipt, true, "Host API 1.6 mcp command"},
	MethodMCPLiveStart:                    {MethodMCPLiveStart, ExposureIPC, MutationDurableReceipt, true, "Host API 1.6 mcp command"},
	MethodMCPLiveStop:                     {MethodMCPLiveStop, ExposureIPC, MutationDurableReceipt, true, "Host API 1.6 mcp command"},
	MethodSessionImportSources:            {MethodSessionImportSources, ExposureIPC, MutationNone, false, "Host API 1.6 import query"},
	MethodSessionImportList:               {MethodSessionImportList, ExposureIPC, MutationNone, false, "Host API 1.6 import query"},
	MethodSessionImportPreview:            {MethodSessionImportPreview, ExposureIPC, MutationNone, false, "Host API 1.6 import query"},
	MethodSessionImportCommit:             {MethodSessionImportCommit, ExposureIPC, MutationDurableReceipt, true, "Host API 1.6 import command"},
	// ---- v1.6 WP3: notebooks, eval kernels, process census ----
	MethodNotebooksRuntimes:       {MethodNotebooksRuntimes, ExposureIPC, MutationNone, false, "Host API 1.6 notebooks query"},
	MethodNotebooksList:           {MethodNotebooksList, ExposureIPC, MutationNone, false, "Host API 1.6 notebooks query"},
	MethodNotebooksGet:            {MethodNotebooksGet, ExposureIPC, MutationNone, false, "Host API 1.6 notebooks query"},
	MethodNotebooksCreate:         {MethodNotebooksCreate, ExposureIPC, MutationDurableReceipt, true, "Host API 1.6 notebooks command"},
	MethodNotebooksDelete:         {MethodNotebooksDelete, ExposureIPC, MutationDurableReceipt, true, "Host API 1.6 notebooks command"},
	MethodNotebooksImport:         {MethodNotebooksImport, ExposureIPC, MutationDurableReceipt, true, "Host API 1.6 notebooks command"},
	MethodNotebooksExport:         {MethodNotebooksExport, ExposureIPC, MutationNone, false, "Host API 1.6 notebooks query"},
	MethodNotebooksCellAdd:        {MethodNotebooksCellAdd, ExposureIPC, MutationDurableReceipt, true, "Host API 1.6 notebooks command"},
	MethodNotebooksCellUpdate:     {MethodNotebooksCellUpdate, ExposureIPC, MutationDurableReceipt, true, "Host API 1.6 notebooks command"},
	MethodNotebooksCellDelete:     {MethodNotebooksCellDelete, ExposureIPC, MutationDurableReceipt, true, "Host API 1.6 notebooks command"},
	MethodNotebooksCellMove:       {MethodNotebooksCellMove, ExposureIPC, MutationDurableReceipt, true, "Host API 1.6 notebooks command"},
	MethodNotebooksCellRun:        {MethodNotebooksCellRun, ExposureIPC, MutationDurableReceipt, true, "Host API 1.6 notebooks command"},
	MethodNotebooksRun:            {MethodNotebooksRun, ExposureIPC, MutationDurableReceipt, true, "Host API 1.6 notebooks command"},
	MethodNotebooksInterrupt:      {MethodNotebooksInterrupt, ExposureIPC, MutationDurableReceipt, true, "Host API 1.6 notebooks command"},
	MethodNotebooksKernels:        {MethodNotebooksKernels, ExposureIPC, MutationNone, false, "Host API 1.6 notebooks query"},
	MethodNotebooksRuns:           {MethodNotebooksRuns, ExposureIPC, MutationNone, false, "Host API 1.6 notebooks query"},
	MethodNotebooksResources:      {MethodNotebooksResources, ExposureIPC, MutationNone, false, "Host API 1.6 notebooks query"},
	MethodNotebooksKernelControl:  {MethodNotebooksKernelControl, ExposureIPC, MutationDurableReceipt, true, "Host API 1.6 notebooks command"},
	MethodNotebooksArtifactLive:   {MethodNotebooksArtifactLive, ExposureIPC, MutationNone, false, "Host API 1.6 notebooks query"},
	MethodNotebooksArtifactStored: {MethodNotebooksArtifactStored, ExposureIPC, MutationNone, false, "Host API 1.6 notebooks query"},
	MethodEvalConfig:              {MethodEvalConfig, ExposureIPC, MutationNone, false, "Host API 1.6 eval query"},
	MethodEvalKernelsList:         {MethodEvalKernelsList, ExposureIPC, MutationNone, false, "Host API 1.6 eval query"},
	MethodEvalKernelCreate:        {MethodEvalKernelCreate, ExposureIPC, MutationDurableReceipt, true, "Host API 1.6 eval command"},
	MethodEvalKernelExecute:       {MethodEvalKernelExecute, ExposureIPC, MutationDurableReceipt, true, "Host API 1.6 eval command"},
	MethodEvalKernelInspect:       {MethodEvalKernelInspect, ExposureIPC, MutationNone, false, "Host API 1.6 eval query"},
	MethodEvalKernelInterrupt:     {MethodEvalKernelInterrupt, ExposureIPC, MutationDurableReceipt, true, "Host API 1.6 eval command"},
	MethodEvalKernelRestart:       {MethodEvalKernelRestart, ExposureIPC, MutationDurableReceipt, true, "Host API 1.6 eval command"},
	MethodEvalKernelLifecycle:     {MethodEvalKernelLifecycle, ExposureIPC, MutationDurableReceipt, true, "Host API 1.6 eval command"},
	MethodProcessesCensus:         {MethodProcessesCensus, ExposureIPC, MutationNone, false, "Host API 1.6 processes query"},
	// ---- v1.5 WP6 and PD03 ----
	MethodSessionContextWindow:         {MethodSessionContextWindow, ExposureIPC, MutationNone, false, "bounded authorized projection"},
	MethodSessionContextGraph:          {MethodSessionContextGraph, ExposureIPC, MutationNone, false, "bounded authorized projection"},
	MethodVerificationGet:              {MethodVerificationGet, ExposureIPC, MutationNone, false, "bounded authorized projection"},
	MethodRecoveryChildPlan:            {MethodRecoveryChildPlan, ExposureIPC, MutationNone, false, "bounded authorized projection"},
	MethodRecoveryChildEffects:         {MethodRecoveryChildEffects, ExposureIPC, MutationNone, false, "bounded authorized projection"},
	MethodRecoveryChildInspections:     {MethodRecoveryChildInspections, ExposureIPC, MutationNone, false, "bounded authorized projection"},
	MethodRecoveryChildInspection:      {MethodRecoveryChildInspection, ExposureIPC, MutationNone, false, "bounded authorized projection"},
	MethodRecoveryChildReadObservation: {MethodRecoveryChildReadObservation, ExposureIPC, MutationNone, false, "bounded authorized projection"},
	MethodRecoveryChildDecision:        {MethodRecoveryChildDecision, ExposureIPC, MutationNone, false, "bounded authorized projection"},
	MethodRecoveryChildInspect:         {MethodRecoveryChildInspect, ExposureIPC, MutationDurableReceipt, true, "explicit daemon decision, durable native authority"},
	MethodRecoveryChildReview:          {MethodRecoveryChildReview, ExposureIPC, MutationDurableReceipt, true, "explicit daemon decision, durable native authority"},
	MethodRecoveryChildReconcile:       {MethodRecoveryChildReconcile, ExposureIPC, MutationDurableReceipt, true, "explicit daemon decision, durable native authority"},
	MethodRecoveryChildAuthorize:       {MethodRecoveryChildAuthorize, ExposureIPC, MutationDurableReceipt, true, "explicit daemon decision, durable native authority"},
	MethodRecoveryChildRecover:         {MethodRecoveryChildRecover, ExposureIPC, MutationDurableReceipt, true, "explicit daemon decision, durable native authority"},
	MethodSessionConfirmMembership:     {MethodSessionConfirmMembership, ExposureIPC, MutationNone, false, "bounded authorized projection"},

	// ---- v1.0 handshake (1) ----
	MethodHandshake: {MethodHandshake, ExposureIPC, MutationNone, false, "authenticated peer+token handshake"},

	// ---- v1.0 audited non-raw queries (13) ----
	MethodDescribeWorkspace: {MethodDescribeWorkspace, ExposureIPC, MutationNone, false, "bounded workspace view"},
	MethodListSessions:      {MethodListSessions, ExposureIPC, MutationNone, false, "bounded session list"},
	MethodGetSession:        {MethodGetSession, ExposureIPC, MutationNone, false, "bounded session view"},
	MethodGetExecution:      {MethodGetExecution, ExposureIPC, MutationNone, false, "run identity view"},
	MethodCommandReceipt:    {MethodCommandReceipt, ExposureIPC, MutationNone, false, "receipt lookup"},
	MethodListJobs:          {MethodListJobs, ExposureIPC, MutationNone, false, "bounded jobs list"},
	MethodGetJob:            {MethodGetJob, ExposureIPC, MutationNone, false, "single job view"},
	MethodJobOutput:         {MethodJobOutput, ExposureIPC, MutationNone, false, "bounded job output"},
	MethodToolCapabilities:  {MethodToolCapabilities, ExposureIPC, MutationNone, false, "tool capability list"},
	MethodReadFile:          {MethodReadFile, ExposureIPC, MutationNone, false, "guarded workspace file read"},
	MethodCheckApproval:     {MethodCheckApproval, ExposureIPC, MutationNone, false, "check approval state"},
	MethodPlugins:           {MethodPlugins, ExposureIPC, MutationNone, false, "plugin catalog view"},
	MethodSubagentTree:      {MethodSubagentTree, ExposureIPC, MutationNone, false, "subagent tree view"},

	// ---- v1.0 audited non-raw commands (4) ----
	MethodCreateSession:   {MethodCreateSession, ExposureIPC, MutationDurableReceipt, true, "atomic session create + durable receipt"},
	MethodUpdateSessionUI: {MethodUpdateSessionUI, ExposureIPC, MutationIdempotentPresent, true, "atomic field-patched UI update + durable receipt"},
	MethodDeleteSession:   {MethodDeleteSession, ExposureIPC, MutationDurableReceipt, true, "pre-effect reserved receipt + privacy fence linkage"},
	MethodCancelJob:       {MethodCancelJob, ExposureIPC, MutationDurableReceipt, true, "job cancel + durable receipt"},

	// ---- v1.0 explicitly excluded embedded-only legacy methods (7) ----
	MethodSessionMessages: {MethodSessionMessages, ExposureEmbeddedOnly, MutationNone, false, "raw transcript rows; IPC uses session.messageViews"},
	MethodTaskState:       {MethodTaskState, ExposureEmbeddedOnly, MutationNone, false, "raw TaskState JSON; IPC uses task.view/task.result.get"},
	MethodQueryEvents:     {MethodQueryEvents, ExposureEmbeddedOnly, MutationNone, false, "unscoped legacy events query; IPC uses events.history"},
	MethodSubscribeEvents: {MethodSubscribeEvents, ExposureEmbeddedOnly, MutationNone, false, "unscoped legacy stream; IPC uses events.subscribeScoped"},
	MethodStartExecution:  {MethodStartExecution, ExposureEmbeddedOnly, MutationNone, false, "unconstrained legacy start; IPC uses execution.startIntent"},
	MethodCancelExecution: {MethodCancelExecution, ExposureEmbeddedOnly, MutationNone, false, "legacy cancel without epoch CAS; IPC uses execution.stopRun/stopSubtree"},
	MethodApproveChecks:   {MethodApproveChecks, ExposureEmbeddedOnly, MutationNone, false, "legacy approval without current revision; IPC uses checks.approveCurrent"},

	// ---- v1.1 typed methods (18, all IPC allowed) ----
	MethodStopRun:               {MethodStopRun, ExposureIPC, MutationDurableReceipt, true, "exact run/epoch stop + durable receipt"},
	MethodPreviewStopSubtree:    {MethodPreviewStopSubtree, ExposureIPC, MutationNone, false, "read-only subtree stop preview"},
	MethodStopSubtree:           {MethodStopSubtree, ExposureIPC, MutationDurableReceipt, true, "exact subtree stop + durable receipt"},
	MethodStartIntent:           {MethodStartIntent, ExposureIPC, MutationDurableReceipt, true, "constrained start intent + BeginRun atomic receipt"},
	MethodActiveRuns:            {MethodActiveRuns, ExposureIPC, MutationNone, false, "bounded active runs view"},
	MethodEventsHistory:         {MethodEventsHistory, ExposureIPC, MutationNone, false, "scoped cursor-bound history"},
	MethodSubscribeEventsScoped: {MethodSubscribeEventsScoped, ExposureIPC, MutationNone, false, "scoped NDJSON live stream"},
	MethodEventsDetail:          {MethodEventsDetail, ExposureIPC, MutationNone, false, "bounded sanitized event detail"},
	MethodWatchReply:            {MethodWatchReply, ExposureIPC, MutationNone, false, "live reply stream; display only, never stored"},
	MethodApproveCurrentChecks:  {MethodApproveCurrentChecks, ExposureIPC, MutationDurableReceipt, true, "CAS check approval + atomic receipt"},
	MethodSessionChecks:         {MethodSessionChecks, ExposureIPC, MutationNone, false, "bounded session checks view"},
	MethodAcceptCheckResult:     {MethodAcceptCheckResult, ExposureIPC, MutationDurableReceipt, true, "CAS check acceptance + atomic receipt"},
	MethodWorkflowSummary:       {MethodWorkflowSummary, ExposureIPC, MutationNone, false, "typed workflow summary"},
	MethodApproveWorkflowGate:   {MethodApproveWorkflowGate, ExposureIPC, MutationDurableReceipt, true, "CAS workflow gate approval + atomic receipt"},
	MethodMessageViews:          {MethodMessageViews, ExposureIPC, MutationNone, false, "bounded sanitized message views"},
	MethodTaskView:              {MethodTaskView, ExposureIPC, MutationNone, false, "bounded task view"},
	MethodTaskResult:            {MethodTaskResult, ExposureIPC, MutationNone, false, "bounded task result view"},
	MethodToolPolicyGet:         {MethodToolPolicyGet, ExposureIPC, MutationNone, false, "effective workspace tool policy"},
	MethodToolPolicyUpdate:      {MethodToolPolicyUpdate, ExposureIPC, MutationDurableReceipt, true, "CAS tool policy write + durable receipt"},

	// ---- v1.2 consumer contract methods (3, all IPC allowed) ----
	MethodListSessionRows:   {MethodListSessionRows, ExposureIPC, MutationNone, false, "bounded sanitized session rows list"},
	MethodGetSessionRow:     {MethodGetSessionRow, ExposureIPC, MutationNone, false, "bounded sanitized session row"},
	MethodPatchPresentation: {MethodPatchPresentation, ExposureIPC, MutationIdempotentPresent, true, "atomic presentation patch + durable receipt"},

	// ---- v1.3 HP-P2 daemon lifecycle & workspace methods (6, all IPC allowed) ----
	MethodWorkspaceOpen:    {MethodWorkspaceOpen, ExposureIPC, MutationLifecycle, true, "open/attach canonical workspace"},
	MethodWorkspaceRelease: {MethodWorkspaceRelease, ExposureIPC, MutationLifecycle, true, "release client workspace attachment"},
	MethodWorkspaceClose:   {MethodWorkspaceClose, ExposureIPC, MutationLifecycle, true, "quiesce/close managed workspace"},
	MethodWorkspaceList:    {MethodWorkspaceList, ExposureIPC, MutationNone, false, "list daemon-managed workspaces"},
	MethodDaemonHealth:     {MethodDaemonHealth, ExposureIPC, MutationNone, false, "daemon health & resource counters"},
	MethodDaemonDrain:      {MethodDaemonDrain, ExposureIPC, MutationGlobalControl, true, "quiesce/cancel_quiesce/stop daemon"},

	// ---- v1.3 HP-P2 configuration, credentials, MCP & plugin single-writer methods (10, all IPC allowed) ----
	MethodConfigSchema:         {MethodConfigSchema, ExposureIPC, MutationNone, false, "canonical Core config JSON schema + digest"},
	MethodConfigGet:            {MethodConfigGet, ExposureIPC, MutationNone, false, "redacted config view + CAS digests"},
	MethodConfigPatch:          {MethodConfigPatch, ExposureIPC, MutationGlobalControl, true, "single-writer CAS config write + global receipt"},
	MethodConfigTrustSet:       {MethodConfigTrustSet, ExposureIPC, MutationGlobalControl, true, "canonical workspace trust write + global receipt"},
	MethodCredentialsStatus:    {MethodCredentialsStatus, ExposureIPC, MutationNone, false, "stored secret names only (never values)"},
	MethodCredentialsSet:       {MethodCredentialsSet, ExposureIPC, MutationGlobalControl, true, "write-only secret store update + HMAC-protected receipt"},
	MethodCredentialsDelete:    {MethodCredentialsDelete, ExposureIPC, MutationGlobalControl, true, "secret deletion + global receipt"},
	MethodMCPConfigGet:         {MethodMCPConfigGet, ExposureIPC, MutationNone, false, "MCP server config + CAS digest"},
	MethodMCPConfigUpdate:      {MethodMCPConfigUpdate, ExposureIPC, MutationGlobalControl, true, "single-writer CAS MCP config write + global receipt"},
	MethodPluginsDesiredUpdate: {MethodPluginsDesiredUpdate, ExposureIPC, MutationGlobalControl, true, "single-writer plugins.json CAS + multi-Engine reconcile"},

	// ---- v1.3 HP-P2 durable receipt acknowledgement (1, IPC allowed; P2INC-OPUS-F03) ----
	MethodAcknowledgeReceipt: {MethodAcknowledgeReceipt, ExposureIPC, MutationReceiptAcknowledge, true, "owner acknowledgement of a settled outcome-unknown receipt; command identity = target receipt"},

	// ---- v1.3 CR-19 read-only vault visibility (2, IPC allowed) ----
	MethodQuarantineList:    {MethodQuarantineList, ExposureIPC, MutationNone, false, "workspace-filtered vault list and bounded usage summary"},
	MethodQuarantineInspect: {MethodQuarantineInspect, ExposureIPC, MutationNone, false, "workspace-filtered sanitized vault item view"},

	// ---- v1.4 HP-P3-B safe file write/lease (CORE-REQ-02) & read-only Git diff pair (CORE-REQ-18) (5, all IPC allowed) ----
	MethodWriteFileLeaseAcquire: {MethodWriteFileLeaseAcquire, ExposureIPC, MutationDurableReceipt, true, "guarded host write lease acquire + durable receipt"},
	MethodWriteFileLeaseRenew:   {MethodWriteFileLeaseRenew, ExposureIPC, MutationDurableReceipt, true, "guarded host write lease renew + durable receipt"},
	MethodWriteFileLeaseRelease: {MethodWriteFileLeaseRelease, ExposureIPC, MutationDurableReceipt, true, "guarded host write lease release + durable receipt"},
	MethodWriteFileCAS:          {MethodWriteFileCAS, ExposureIPC, MutationDurableReceipt, true, "single-file UTF-8 CAS write through editing.Engine + durable receipt"},
	MethodGitDiffPair:           {MethodGitDiffPair, ExposureIPC, MutationNone, false, "bounded read-only two-sided Git diff pair"},

	MethodWP8SubagentsTreeDetail:    {MethodWP8SubagentsTreeDetail, ExposureIPC, MutationNone, false, "bounded read-only WP8 projection"},
	MethodWP8PluginsCatalogInspect:  {MethodWP8PluginsCatalogInspect, ExposureIPC, MutationNone, false, "bounded read-only WP8 projection"},
	MethodWP8ReadScoped:             {MethodWP8ReadScoped, ExposureIPC, MutationNone, false, "bounded read-only WP8 projection"},
	MethodWP8ChecksSessionDetail:    {MethodWP8ChecksSessionDetail, ExposureIPC, MutationNone, false, "bounded read-only WP8 projection"},
	MethodWP8TaskContextView:        {MethodWP8TaskContextView, ExposureIPC, MutationNone, false, "bounded read-only WP8 projection"},
	MethodWP8EventsHistorySearch:    {MethodWP8EventsHistorySearch, ExposureIPC, MutationNone, false, "bounded read-only WP8 projection"},
	MethodWP8WorkspaceStorageHealth: {MethodWP8WorkspaceStorageHealth, ExposureIPC, MutationNone, false, "bounded read-only WP8 projection"},
	MethodWP8HubView:                {MethodWP8HubView, ExposureIPC, MutationNone, false, "bounded read-only WP8 projection"},
	MethodWP8HubMessages:            {MethodWP8HubMessages, ExposureIPC, MutationNone, false, "bounded read-only WP8 projection"},
	MethodWP8FilesInventory:         {MethodWP8FilesInventory, ExposureIPC, MutationNone, false, "bounded read-only WP8 projection"},
	MethodWP8FilesRevision:          {MethodWP8FilesRevision, ExposureIPC, MutationNone, false, "bounded read-only WP8 projection"},
	MethodWP8FilesEditDiff:          {MethodWP8FilesEditDiff, ExposureIPC, MutationNone, false, "bounded read-only WP8 projection"},
	MethodWP8GitStatus:              {MethodWP8GitStatus, ExposureIPC, MutationNone, false, "bounded read-only WP8 projection"},
	MethodGitHistory:                {MethodGitHistory, ExposureIPC, MutationNone, false, "bounded trusted checkout history"},
	MethodGitCommitDetail:           {MethodGitCommitDetail, ExposureIPC, MutationNone, false, "bounded reachable commit projection"},
	MethodWP8GitPatch:               {MethodWP8GitPatch, ExposureIPC, MutationNone, false, "bounded read-only WP8 projection"},
	MethodWP8WorktreesInspect:       {MethodWP8WorktreesInspect, ExposureIPC, MutationNone, false, "bounded read-only WP8 projection"},
	MethodWP8SkillsList:             {MethodWP8SkillsList, ExposureIPC, MutationNone, false, "bounded read-only WP8 projection"},
	MethodWP8SkillsContent:          {MethodWP8SkillsContent, ExposureIPC, MutationNone, false, "bounded read-only WP8 projection"},

	// ---- v1.6 CORE-P4-SubWP1 daemon-hosted terminal & disk LSP (13, all IPC allowed, daemon-only) ----
	MethodTerminalList:    {MethodTerminalList, ExposureIPC, MutationNone, false, "bounded terminal inventory of the authorized scope"},
	MethodTerminalStart:   {MethodTerminalStart, ExposureIPC, MutationDurableReceipt, true, "guarded PTY start + durable receipt"},
	MethodTerminalControl: {MethodTerminalControl, ExposureIPC, MutationDurableReceipt, true, "controller CAS acquire/release + durable receipt"},
	MethodTerminalWrite:   {MethodTerminalWrite, ExposureIPC, MutationDurableReceipt, true, "sequenced PTY input write + durable receipt"},
	MethodTerminalResize:  {MethodTerminalResize, ExposureIPC, MutationDurableReceipt, true, "guarded PTY resize + durable receipt"},
	MethodTerminalClose:   {MethodTerminalClose, ExposureIPC, MutationDurableReceipt, true, "guarded PTY close/reap + durable receipt"},
	MethodTerminalOutput:  {MethodTerminalOutput, ExposureIPC, MutationNone, false, "offset-bound PTY byte stream"},
	MethodLSPStatus:       {MethodLSPStatus, ExposureIPC, MutationNone, false, "attach-only language server inventory"},
	MethodLSPStart:        {MethodLSPStart, ExposureIPC, MutationDurableReceipt, true, "guarded language server start + durable receipt"},
	MethodLSPStop:         {MethodLSPStop, ExposureIPC, MutationDurableReceipt, true, "exact-generation language server stop + durable receipt"},
	MethodLSPSyncDisk:     {MethodLSPSyncDisk, ExposureIPC, MutationDurableReceipt, true, "guarded disk-byte document sync + durable receipt"},
	MethodLSPDiagnostics:  {MethodLSPDiagnostics, ExposureIPC, MutationNone, false, "published-only sanitized diagnostics page"},
	MethodLSPWatch:        {MethodLSPWatch, ExposureIPC, MutationNone, false, "reference-counted language server status stream"},

	MethodProvidersTestConnection: {MethodProvidersTestConnection, ExposureIPC, MutationNone, false, "bounded provider reachability probe; the request is never persisted"},
	MethodProvidersDiscoverModels: {MethodProvidersDiscoverModels, ExposureIPC, MutationNone, false, "bounded provider model list; the request is never persisted"},

	MethodListHarnesses:           {MethodListHarnesses, ExposureIPC, MutationNone, false, "workspace registry metadata without starting an agent"},
	MethodHarnessCatalog:          {MethodHarnessCatalog, ExposureIPC, MutationNone, false, "workspace discovery cache; refresh additionally requires execution intent"},
	MethodProbeHarness:            {MethodProbeHarness, ExposureIPC, MutationNone, false, "agent discovery without a model turn"},
	MethodHarnessState:            {MethodHarnessState, ExposureIPC, MutationNone, false, "bounded live agent view"},
	MethodAnswerHarnessPermission: {MethodAnswerHarnessPermission, ExposureIPC, MutationLivePermission, true, "command ID is the live callback ID; never replay"},
}

// LookupIPCMethod returns the explicit A3 classification for method.
func LookupIPCMethod(method string) (IPCMethodSpec, bool) {
	spec, ok := ipcAllowlist[method]
	return spec, ok
}

// IPCMethodAllowed reports whether method is explicitly allowed on the daemon IPC transport.
func IPCMethodAllowed(method string) bool {
	spec, ok := ipcAllowlist[method]
	return ok && spec.Exposure == ExposureIPC
}

// IPCAllowlist returns all catalog methods explicitly allowed on the daemon IPC transport, in catalog order.
func IPCAllowlist() []Method {
	out := make([]Method, 0, len(catalog))
	for _, m := range catalog {
		if IPCMethodAllowed(m.Name) {
			out = append(out, m)
		}
	}
	return out
}

// EmbeddedOnlyMethods returns all catalog methods explicitly excluded from daemon IPC, in catalog order.
func EmbeddedOnlyMethods() []Method {
	out := make([]Method, 0, 7)
	for _, m := range catalog {
		if spec, ok := ipcAllowlist[m.Name]; ok && spec.Exposure == ExposureEmbeddedOnly {
			out = append(out, m)
		}
	}
	return out
}

// IsDaemonOnlyCapability reports whether name is served only by the local daemon transport
// and must be reported as Supported=false on Embedded handshakes.
func IsDaemonOnlyCapability(name string) bool {
	if IsBotCapability(name) || IsV16ExplicitCapability(name) || IsV17ExplicitCapability(name) {
		return true
	}
	switch name {
	case CapDaemonDetach, CapReceiptsDurable, CapDaemonAdmin,
		CapConfiguration, CapCredentialsRead, CapCredentialsWrite,
		CapConfigTrustWrite, CapConfigMCPWrite, CapConfigPluginsWrite,
		CapReceiptsAcknowledge, CapRecoveryChild, CapRecoveryChildInspect, CapRecoveryChildReview, CapRecoveryChildReconcile, CapRecoveryChildAuthorize, CapRecoveryChildRecover,
		CapProvidersProbe, CapExternalHarness:
		return true
	default:
		return false
	}
}

// IsV13AddedCapability reports whether Host API 1.3 introduced name. Handshakes that negotiate a
// frozen 1.0, 1.1 or 1.2 contract never list such a capability and refuse it as a required
// capability with NOT_SUPPORTED (SOL-P2-CONS-02 / NEON-P2-CONSOL-01). CapDaemonDetach,
// CapReceiptsDurable and CapConfiguration are not 1.3 additions: the frozen schemas already listed
// them as unsupported, so those handshakes keep listing them that way. This is the one list every
// transport filters with; TestV13AddedCapabilitiesMatchFrozenSchemas derives it from the frozen
// schema files.
func IsV13AddedCapability(name string) bool {
	switch name {
	case CapDaemonAdmin, CapCredentialsRead, CapCredentialsWrite,
		CapConfigTrustWrite, CapConfigMCPWrite, CapConfigPluginsWrite,
		CapReceiptsAcknowledge, CapSessionDeleteConfirm, CapQuarantineRead, CapQuarantineRestore:
		return true
	default:
		return false
	}
}

// IsV15AddedCapability omits the legacy recovery placeholder intentionally.
func IsV15AddedCapability(name string) bool {
	switch name {
	case CapSessionContextWindow, CapSessionContextGraph, CapVerificationRead, CapRecoveryChildRead, CapRecoveryChildInspect, CapRecoveryChildReview, CapRecoveryChildReconcile, CapRecoveryChildAuthorize, CapRecoveryChildRecover, CapSessionsConfirmMembership, CapSessionContextExperience,
		CapWP8SubagentsTreeDetail, CapWP8PluginsCatalogInspect, CapWP8ReadScoped, CapWP8ChecksSessionDetail, CapWP8TaskContextView, CapWP8EventsHistorySearch, CapWP8WorkspaceStorageHealth, CapWP8HubView, CapWP8HubMessages, CapWP8FilesInventory, CapWP8FilesRevision, CapWP8FilesEditDiff, CapWP8GitStatus, CapWP8GitPatch, CapWP8WorktreesInspect, CapWP8SkillsList, CapWP8SkillsContent:
		return true
	}
	return false
}

// IsV14AddedCapability reports whether Host API 1.4 introduced name. Handshakes that negotiate
// 1.0, 1.1, 1.2 or 1.3 never list such a capability and refuse it as a required capability with
// NOT_SUPPORTED. CapFilesWriteCAS is not a 1.4 addition: frozen schemas already listed it as
// unsupported, so those handshakes keep listing it as unsupported.
func IsV14AddedCapability(name string) bool {
	switch name {
	case CapFilesWriteLease, CapGitDiffPair:
		return true
	default:
		return false
	}
}

// IsEmbeddedOnlyCapability reports whether name belongs exclusively to Embedded-only legacy methods
// and must be reported as Supported=false on daemon IPC handshakes.
func IsEmbeddedOnlyCapability(name string) bool {
	switch name {
	case CapExecutionCancel,
		CapEventsQuery, CapEventsSubscribe, CapChecksApprove:
		return true
	default:
		return false
	}
}
