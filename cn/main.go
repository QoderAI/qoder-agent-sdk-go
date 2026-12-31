// Package qoder 为 Go 应用提供 Qoder Agent SDK。
// SDK 通过双向 JSON Lines 协议与配置的 Qoder 运行时通信。
package qoder

import (
	"context"
	"encoding/json"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/QoderAI/qoder-agent-sdk-go/cn/internal/auth"
	"github.com/QoderAI/qoder-agent-sdk-go/cn/internal/core"
	"github.com/QoderAI/qoder-agent-sdk-go/cn/internal/daemon"
	"github.com/QoderAI/qoder-agent-sdk-go/cn/internal/feedback"
	"github.com/QoderAI/qoder-agent-sdk-go/cn/internal/global"
	internal_mcp "github.com/QoderAI/qoder-agent-sdk-go/cn/internal/mcp"
	"github.com/QoderAI/qoder-agent-sdk-go/cn/internal/query"
	"github.com/QoderAI/qoder-agent-sdk-go/cn/internal/session"
	"github.com/QoderAI/qoder-agent-sdk-go/cn/internal/settings"
	"github.com/QoderAI/qoder-agent-sdk-go/cn/internal/types"
	"github.com/QoderAI/qoder-agent-sdk-go/cn/protocol"
)

// Core API

// Query 创建并启动一场查询。QueryParams.Prompt 接收 TextPrompt 或 StreamPrompt。
// Options 的零值表示省略设置。ctx 控制新会话的生命周期。
func Query(ctx context.Context, params QueryParams) (QueryHandle, error) {
	return query.Query(ctx, params)
}

// -------------------------------------------------------------------------
// TS 适配层: src/query/query.ts  query.params
// -------------------------------------------------------------------------
// 调用方使用具名参数对象和提示词分支构造查询。
type QueryParams = query.QueryParams
type Prompt = query.Prompt
type TextPrompt = query.TextPrompt
type StreamPrompt = query.StreamPrompt
type UserMessages = query.UserMessages

// Startup 预热查询并等待初始化，返回可激活一次的 WarmQuery。ctx 控制会话生命周期。
func Startup(ctx context.Context, params *StartupParams) (WarmQuery, error) {
	return query.Startup(ctx, params)
}

type StartupParams = query.StartupParams

// WarmQuery 是已经完成初始化、等待一次提示词激活的会话句柄。
type WarmQuery = query.WarmQuery

// ResolveSettings 合并用户、项目和本地配置，返回有效配置及其来源。
func ResolveSettings(options *ResolveSettingsOptions) (ResolvedSettings, error) {
	return settings.ResolveSettings(options)
}

// ShutdownDaemon 停止默认 daemon，等待清理结束并清除默认实例。
func ShutdownDaemon() error {
	return daemon.ShutdownDaemon()
}

// StartDaemon 启动宿主进程并等待 daemon 握手。ctx 仅约束启动过程。
func StartDaemon(ctx context.Context, options StartDaemonOptions) (Daemon, error) {
	return core.StartDaemon(ctx, options)
}

// DEFAULT_RUNTIME_TRANSPORT 是 SDK 构建的默认传输形态。
const DEFAULT_RUNTIME_TRANSPORT = core.DEFAULT_RUNTIME_TRANSPORT

// ProcessTransport 是通过共享 daemon 执行查询的进程传输兼容入口。
type ProcessTransport = core.ProcessTransport

// NewProcessTransport 构造通过共享 daemon 执行的进程传输提供方。
func NewProcessTransport() *ProcessTransport { return core.NewProcessTransport() }

// QoderCliProcessError 保留失败进程的退出状态、stderr 和错误原因。
type QoderCliProcessError = core.QoderCliProcessError
type QoderCliProcessErrorOptions = core.QoderCliProcessErrorOptions

// NewQoderCliProcessError 构造带进程失败详情的错误。
func NewQoderCliProcessError(message string, options *QoderCliProcessErrorOptions) *QoderCliProcessError {
	return core.NewQoderCliProcessError(message, options)
}

// HasResolvableQoderWorkerRuntime 检查显式指定或自动解析的 Worker 运行时是否存在。
func HasResolvableQoderWorkerRuntime(explicitPath *string) bool {
	return core.HasResolvableQoderWorkerRuntime(explicitPath)
}

// QoderWorkerRuntimeError 保留失败 Worker 的退出码、stderr 和错误原因。
type QoderWorkerRuntimeError = core.QoderWorkerRuntimeError
type QoderWorkerRuntimeErrorOptions = core.QoderWorkerRuntimeErrorOptions

// NewQoderWorkerRuntimeError 构造带 Worker 失败详情的错误。
func NewQoderWorkerRuntimeError(message string, options *QoderWorkerRuntimeErrorOptions) *QoderWorkerRuntimeError {
	return core.NewQoderWorkerRuntimeError(message, options)
}

// WorkerTransport 是通过共享 daemon 执行查询的 Worker 传输兼容入口。
type WorkerTransport = core.WorkerTransport

// NewWorkerTransport 构造可指定运行时路径的 Worker 传输提供方。
func NewWorkerTransport(options WorkerTransportOptions) *WorkerTransport {
	return core.NewWorkerTransport(options)
}

// ResolveQoderWorkerRuntimePath 返回 Worker 运行时路径。在候选路径均不存在时返回回退路径。
func ResolveQoderWorkerRuntimePath(explicitPath *string) string {
	return core.ResolveQoderWorkerRuntimePath(explicitPath)
}

// Daemon 是常驻运行时的管理句柄，用于管理会话、账号、插件和 MCP。
type Daemon = daemon.Daemon
type DaemonState = daemon.DaemonState
type DaemonSessionInfo = daemon.DaemonSessionInfo
type SessionRuntimeState = daemon.SessionRuntimeState

// StartDaemonOptions 配置 daemon 的产品身份、启动形态、凭证、网络和诊断。
type StartDaemonOptions = daemon.StartDaemonOptions

// DaemonGetModelsParams 配置模型目录来源、账号缓存身份和外部供应商。
type DaemonGetModelsParams = daemon.DaemonGetModelsParams

// DaemonValidateByokModelParams 携带尚未持久化的模型配置。
type DaemonValidateByokModelParams = daemon.DaemonValidateByokModelParams

// DaemonValidatePluginsParams 携带要在 daemon 进程内静态校验的插件路径。
type DaemonValidatePluginsParams = daemon.DaemonValidatePluginsParams

// DaemonSetProxyParams 配置进程级代理和可选的代理绕过名单。
type DaemonSetProxyParams = daemon.DaemonSetProxyParams

const (
	DAEMON_MCP_CAPABILITY              = daemon.DAEMON_MCP_CAPABILITY
	DAEMON_ENTERPRISE_MCP_CAPABILITY   = daemon.DAEMON_ENTERPRISE_MCP_CAPABILITY
	DAEMON_MCP_EVENTS_CAPABILITY       = daemon.DAEMON_MCP_EVENTS_CAPABILITY
	DAEMON_PROXY_BYPASS_CAPABILITY     = daemon.DAEMON_PROXY_BYPASS_CAPABILITY
	DAEMON_PROXY_CAPABILITY            = daemon.DAEMON_PROXY_CAPABILITY
	DAEMON_VALIDATE_PLUGINS_CAPABILITY = daemon.DAEMON_VALIDATE_PLUGINS_CAPABILITY
)

// DaemonMcpApi 提供无需打开会话的 MCP 管理、授权、工具和资源操作。
type DaemonMcpApi = types.DaemonMcpApi
type DaemonMcpAuthInput = types.DaemonMcpAuthInput
type DaemonMcpAuthMethod = types.DaemonMcpAuthMethod
type DaemonMcpAuthResult = types.DaemonMcpAuthResult
type DaemonMcpEditInput = types.DaemonMcpEditInput
type DaemonMcpEditItem = types.DaemonMcpEditItem
type DaemonMcpEditItemResult = types.DaemonMcpEditItemResult
type DaemonMcpEditResult = types.DaemonMcpEditResult
type DaemonMcpInvalidEntry = types.DaemonMcpInvalidEntry
type DaemonMcpReloadResult = types.DaemonMcpReloadResult
type DaemonMcpServer = types.DaemonMcpServer
type DaemonMcpServerChange = types.DaemonMcpServerChange
type DaemonMcpServerDetail = types.DaemonMcpServerDetail
type DaemonMcpServerInfo = types.DaemonMcpServerInfo
type DaemonMcpServerList = types.DaemonMcpServerList
type DaemonMcpServerSource = types.DaemonMcpServerSource
type DaemonMcpServerStatus = types.DaemonMcpServerStatus
type DaemonMcpServerUpdatedEvent = types.DaemonMcpServerUpdatedEvent
type DaemonMcpResourceUpdatedEvent = types.DaemonMcpResourceUpdatedEvent
type DaemonMcpSessionReload = types.DaemonMcpSessionReload

// DaemonMcpSessionSync 描述写入后已打开会话的刷新进度。
type DaemonMcpSessionSync = types.DaemonMcpSessionSync
type DaemonMcpTool = types.DaemonMcpTool
type DaemonMcpTransport = types.DaemonMcpTransport
type DaemonMcpValidateResult = types.DaemonMcpValidateResult
type DaemonMcpWriteSync = types.DaemonMcpWriteSync

const DEFAULT_ACCESS_TOKEN_ENV_VAR = auth.DEFAULT_ACCESS_TOKEN_ENV_VAR
const DEFAULT_SERVICE_ACCOUNT_ENV_VAR = auth.DEFAULT_SERVICE_ACCOUNT_ENV_VAR

// AccessToken 使用调用方直接提供的个人访问令牌配置认证。
func AccessToken(token string) AuthOptions {
	return auth.AccessToken(token)
}

// AccessTokenFromEnv 配置个人访问令牌的环境变量来源。nil 表示使用默认变量名。
func AccessTokenFromEnv(envVar *string) AuthOptions {
	return auth.AccessTokenFromEnv(envVar)
}

// JobToken 为第一方宿主配置按需获取作业令牌的回调。
func JobToken(fetchJobToken FetchJobToken) JobTokenAuthOptions {
	return auth.JobToken(fetchJobToken)
}

// QodercliAuth 以只读方式复用本地 qodercli 的登录状态。
func QodercliAuth() AuthOptions {
	return auth.QodercliAuth()
}

// ServiceAccount 配置服务账号认证。调用方必须在密钥和取令牌回调中二选一。
func ServiceAccount(credentials ServiceAccountCredentials) (ServiceAccountAuthOptions, error) {
	return auth.ServiceAccount(credentials)
}

// ServiceAccountFromEnv 配置服务账号密钥的环境变量来源。nil 表示使用默认变量名。
func ServiceAccountFromEnv(envVar *string) ServiceAccountAuthOptions {
	return auth.ServiceAccountFromEnv(envVar)
}

// MCP

// CreateSdkMcpServer 创建可用于查询的同进程 MCP 服务配置。
func CreateSdkMcpServer(options CreateSdkMcpServerOptions) (McpSdkServerConfigWithInstance, error) {
	return internal_mcp.CreateSdkMcpServer(options)
}

// -------------------------------------------------------------------------
// TS 适配层: src/mcp/sdk-mcp-server.ts  tool
// -------------------------------------------------------------------------
// Tool 绑定官方 SDK 工具和 handler。工具定义包含名称、描述、输入 Schema 与注解。
// handler 的 context 约束当前 MCP 请求，extras 承载 Qoder 工具策略。
func Tool(
	tool *mcp.Tool,
	handler mcp.ToolHandler,
	extras *ToolExtras,
) (SdkMcpToolDefinition, error) {
	return internal_mcp.Tool(tool, handler, extras)
}

type SdkMcpToolDefinition = internal_mcp.SdkMcpToolDefinition
type ToolExtras = internal_mcp.ToolExtras
type CreateSdkMcpServerOptions = internal_mcp.CreateSdkMcpServerOptions

type CallToolResult = mcp.CallToolResult
type ToolAnnotations = mcp.ToolAnnotations

// Session Management

// ListSessions 按最近修改时间列出会话，支持目录筛选和分页。ctx 约束本次列表任务。
func ListSessions(ctx context.Context, options *ListSessionsOptions) ([]SDKSessionInfo, error) {
	return session.ListSessions(ctx, options)
}

// GetSessionInfo 读取单个会话的元数据。找不到会话时结果为 nil。ctx 约束本次读取。
func GetSessionInfo(ctx context.Context, sessionID string, options *GetSessionInfoOptions) (*SDKSessionInfo, error) {
	return session.GetSessionInfo(ctx, sessionID, options)
}

// GetSessionMessages 按时间顺序读取会话的可见消息，默认采用运行时视图。ctx 约束本次读取。
func GetSessionMessages(ctx context.Context, sessionID string, options *GetSessionMessagesOptions) ([]SessionMessage, error) {
	return session.GetSessionMessages(ctx, sessionID, options)
}

// GetSubagentMessages 读取指定子代理的可见消息，支持分页。ctx 约束本次读取。
func GetSubagentMessages(ctx context.Context, sessionID, agentID string, options *GetSubagentMessagesOptions) ([]SessionMessage, error) {
	return session.GetSubagentMessages(ctx, sessionID, agentID, options)
}

// ListSubagents 列出指定会话的子代理 ID。ctx 约束本次列表任务。
func ListSubagents(ctx context.Context, sessionID string, options *ListSubagentsOptions) ([]string, error) {
	return session.ListSubagents(ctx, sessionID, options)
}

// RenameSession 设置会话的自定义标题。ctx 约束本次修改。
func RenameSession(ctx context.Context, sessionID, title string, options *SessionMutationOptions) error {
	return session.RenameSession(ctx, sessionID, title, options)
}

// TagSession 设置或清除会话标签。传入 nil 清除标签。ctx 约束本次修改。
func TagSession(ctx context.Context, sessionID string, tag *string, options *SessionMutationOptions) error {
	return session.TagSession(ctx, sessionID, tag, options)
}

// DeleteSession 删除会话及其子记录。ctx 约束本次删除。
func DeleteSession(ctx context.Context, sessionID string, options *SessionMutationOptions) error {
	return session.DeleteSession(ctx, sessionID, options)
}

// ForkSession 创建使用独立消息 ID 的分支会话。ctx 约束本次分支任务。
func ForkSession(ctx context.Context, sessionID string, options *ForkSessionOptions) (ForkSessionResult, error) {
	return session.ForkSession(ctx, sessionID, options)
}

type InMemorySessionStore = session.InMemorySessionStore

// ImportSessionToStore 将本地会话和子代理记录追加到宿主存储。ctx 约束本次导入。
func ImportSessionToStore(ctx context.Context, sessionID string, store SessionStore, options *ImportSessionToStoreOptions) error {
	return session.ImportSessionToStore(ctx, sessionID, store, options)
}

type ImportSessionToStoreOptions = session.ImportSessionToStoreOptions
type SessionKey = session.SessionKey
type SessionStore = session.SessionStore
type SessionStoreEntry = session.SessionStoreEntry
type SessionStoreFlush = session.SessionStoreFlush

// Plugin Management

// ListPlugins 列出运行时的有效插件及其资源。ctx 约束本次 CLI 任务。
func ListPlugins(ctx context.Context, opts *ListPluginsOptions) ([]PluginDetails, error) {
	return global.ListPlugins(ctx, opts)
}

// EnablePlugin 启用指定插件。ctx 约束本次 CLI 任务。
func EnablePlugin(ctx context.Context, id string, opts *PluginToggleOptions) error {
	return global.EnablePlugin(ctx, id, opts)
}

// DisablePlugin 禁用指定插件。ctx 约束本次 CLI 任务。
func DisablePlugin(ctx context.Context, id string, opts *PluginToggleOptions) error {
	return global.DisablePlugin(ctx, id, opts)
}

// InstallPlugin 从本地路径安装插件，默认作用域为 user。ctx 约束本次 CLI 任务。
func InstallPlugin(ctx context.Context, path string, opts *InstallPluginOptions) (InstallPluginResult, error) {
	return global.InstallPlugin(ctx, path, opts)
}

// UninstallPlugin 卸载指定插件，默认作用域为 user。ctx 约束本次 CLI 任务。
func UninstallPlugin(ctx context.Context, id string, opts *UninstallPluginOptions) (UninstallPluginResult, error) {
	return global.UninstallPlugin(ctx, id, opts)
}

// ValidatePlugin 返回本地插件的静态校验报告。ctx 约束本次校验及下游请求。
func ValidatePlugin(ctx context.Context, path string, opts *ValidatePluginOptions) (PluginValidationReport, error) {
	return global.ValidatePlugin(ctx, path, opts)
}

type PluginScope = types.PluginScope
type ListPluginsOptions = types.ListPluginsOptions
type PluginToggleOptions = types.PluginToggleOptions
type InstallPluginOptions = types.InstallPluginOptions
type UninstallPluginOptions = types.UninstallPluginOptions
type PluginDetails = types.PluginDetails
type PluginResources = types.PluginResources
type InstallPluginResult = types.InstallPluginResult
type UninstallPluginResult = types.UninstallPluginResult
type PluginValidationSeverity = types.PluginValidationSeverity
type PluginValidationPhase = types.PluginValidationPhase
type PluginValidationPosition = types.PluginValidationPosition
type PluginValidationLocation = types.PluginValidationLocation
type PluginValidationDiagnostic = types.PluginValidationDiagnostic
type PluginValidationReport = types.PluginValidationReport
type PluginValidationDaemon = types.PluginValidationDaemon[DaemonState, *ValidatePluginsOptions]
type ValidatePluginOptions = types.ValidatePluginOptions[DaemonState, *ValidatePluginsOptions]

// Feedback

// SubmitFeedback 通过独立的 qodercli 进程提交反馈。ctx 约束本次提交任务。
func SubmitFeedback(ctx context.Context, params SubmitFeedbackParams, options *SubmitFeedbackOptions) (FeedbackResult, error) {
	return feedback.SubmitFeedback(ctx, params, options)
}

type SubmitFeedbackParams = feedback.SubmitFeedbackParams
type SubmitFeedbackOptions = feedback.SubmitFeedbackOptions
type IntegrationMode = feedback.IntegrationMode
type HostActionOptions = types.HostActionOptions
type HostActionParams = types.HostActionParams
type HostAction = protocol.HostAction
type HostActionEvent = protocol.HostActionEvent

// Errors

type AbortError = core.AbortError

// NewAbortError 构造取消错误。message 为 nil 时使用默认提示。
func NewAbortError(message *string) *AbortError { return core.NewAbortError(message) }

type ControlRequestError = core.ControlRequestError

// NewControlRequestError 构造带请求标识和 CLI 拒绝详情的错误。
func NewControlRequestError(options ControlRequestError) *ControlRequestError {
	return core.NewControlRequestError(options)
}

const CONTROL_REQUEST_TIMEOUT_CODE = core.CONTROL_REQUEST_TIMEOUT_CODE

type FrameTooLargeError = core.FrameTooLargeError

// NewFrameTooLargeError 构造输入或输出超过帧大小限制时的错误。
func NewFrameTooLargeError(direction string, limit, actualBytes int, source string, inputMessageUUID *string) *FrameTooLargeError {
	return core.NewFrameTooLargeError(direction, limit, actualBytes, source, inputMessageUUID)
}

type QoderCliInitializationError = core.QoderCliInitializationError

// NewQoderCliInitializationError 从初始化阶段收到的 CLI 结果构造错误。
func NewQoderCliInitializationError(result protocol.SDKResultMessage) *QoderCliInitializationError {
	return core.NewQoderCliInitializationError(result)
}

type ModelPolicyTimeoutError = core.ModelPolicyTimeoutError
type ProtocolVersionMismatchError = core.ProtocolVersionMismatchError

// NewProtocolVersionMismatchError 记录握手中不兼容的 CLI 和 SDK 协议版本。
func NewProtocolVersionMismatchError(cliProtocolVersion, sdkProtocolVersion string) *ProtocolVersionMismatchError {
	return core.NewProtocolVersionMismatchError(cliProtocolVersion, sdkProtocolVersion)
}

type UnsupportedCliCapabilityError = core.UnsupportedCliCapabilityError

// NewUnsupportedCliCapabilityError 记录 CLI 握手中缺失的能力。
func NewUnsupportedCliCapabilityError(capability string) *UnsupportedCliCapabilityError {
	return core.NewUnsupportedCliCapabilityError(capability)
}

type DaemonRpcError = daemon.DaemonRpcError

// NewDaemonRpcError 构造带错误码与重试提示的 daemon RPC 错误。
func NewDaemonRpcError(code, message string, retryable bool, details map[string]json.RawMessage) *DaemonRpcError {
	return daemon.NewDaemonRpcError(code, message, retryable, details)
}

type DaemonSessionAlreadyOpenError = daemon.DaemonSessionAlreadyOpenError

// NewDaemonSessionAlreadyOpenError 记录当前已占用的会话和状态。
func NewDaemonSessionAlreadyOpenError(sessionID, state string) *DaemonSessionAlreadyOpenError {
	return daemon.NewDaemonSessionAlreadyOpenError(sessionID, state)
}

type DaemonHeartbeatTimeoutError = daemon.DaemonHeartbeatTimeoutError

// NewDaemonHeartbeatTimeoutError 构造心跳超时错误。partialFrame 缺省时表示没有未读完整的帧。
func NewDaemonHeartbeatTimeoutError(elapsedMs int, partialFrame ...bool) *DaemonHeartbeatTimeoutError {
	return daemon.NewDaemonHeartbeatTimeoutError(elapsedMs, partialFrame...)
}

const DAEMON_HEARTBEAT_TIMEOUT_MS = daemon.DAEMON_HEARTBEAT_TIMEOUT_MS

type AuthAccessTokenEnvVarError = core.AuthAccessTokenEnvVarError
type AuthServiceAccountEnvVarError = core.AuthServiceAccountEnvVarError

const WIRE_PROTOCOL_VERSION = protocol.WIRE_PROTOCOL_VERSION

type ModelPromptPatch = protocol.ModelPromptPatch
type ModelPromptPatches = protocol.ModelPromptPatches

// Constants

var HOOK_EVENTS = core.HOOK_EVENTS
var EXIT_REASONS = core.EXIT_REASONS

// CoreTypes 暴露 TS coreTypes 命名空间中的运行时函数。主入口同时直接导出的类型在 Go 根包有对应声明。
var CoreTypes = types.CoreTypes

// Types: Auth

type AccessTokenInput = types.AccessTokenInput
type AuthOptions = types.AuthOptions
type FetchServiceAccountToken = types.FetchServiceAccountToken
type ServiceAccountAuthOptions = types.ServiceAccountAuthOptions
type ServiceAccountCredentials = types.ServiceAccountCredentials
type ServiceAccountKeyInput = types.ServiceAccountKeyInput
type ServiceAccountTokenResult = types.ServiceAccountTokenResult
type FetchJobToken = types.FetchJobToken
type JobTokenAuthOptions = types.JobTokenAuthOptions
type JobTokenRequest = types.JobTokenRequest
type JobTokenResult = types.JobTokenResult

// Types: Common

type Base64ImageSource = types.Base64ImageSource
type UrlImageSource = types.UrlImageSource
type URLImageSource = types.URLImageSource
type ImageSource = types.ImageSource
type ImageContentBlock = types.ImageContentBlock
type ImageBlockParam = types.ImageBlockParam
type ContentBlock = types.ContentBlock
type MessageParam = types.MessageParam
type AccountInfo = types.AccountInfo
type UsageAddOnQuotaBucket = types.UsageAddOnQuotaBucket
type UsageInfo = types.UsageInfo
type UsageOrgResourcePackage = types.UsageOrgResourcePackage
type UsageQuotaBucket = types.UsageQuotaBucket
type SessionCreditsUsage = types.SessionCreditsUsage
type ApiKeySource = types.APIKeySource
type ExitReason = types.ExitReason
type FastModeState = types.FastModeState
type ConfigScope = types.ConfigScope
type SettingSource = types.SettingSource
type SDKAssistantMessageError = types.SDKAssistantMessageError
type SDKStatus = types.SDKStatus
type EffortLevel = types.EffortLevel
type ThinkingAdaptive = types.ThinkingAdaptive
type ThinkingEnabled = types.ThinkingEnabled
type ThinkingDisabled = types.ThinkingDisabled
type ThinkingConfig = types.ThinkingConfig
type ModelInfo = types.ModelInfo
type ModelSource = types.ModelSource
type ServerModelJson = types.ServerModelJson
type ServerModelJsonValue = types.ServerModelJsonValue
type ModelStrategy = types.ModelStrategy
type ModelPromotion = types.ModelPromotion
type LocalizedModelText = types.LocalizedModelText
type ModelContextConfig = types.ModelContextConfig
type ModelContextWindowEntry = types.ModelContextWindowEntry
type ModelEffortEntry = types.ModelEffortEntry
type ModelThinkingConfig = types.ModelThinkingConfig
type ModelThinkingDisabled = types.ModelThinkingDisabled
type ModelThinkingEnabled = types.ModelThinkingEnabled
type ModelUsage = types.ModelUsage
type NonNullableUsage = types.NonNullableUsage
type SlashCommand = types.SlashCommand
type ToolConfig = types.ToolConfig
type SdkPluginConfig = types.SdkPluginConfig

// Types: Messages

type SDKMessage = types.SDKMessage
type SDKAssistantMessage = types.SDKAssistantMessage
type SDKHostToolUseMessage = types.SDKHostToolUseMessage
type SDKHostToolResultMessage = types.SDKHostToolResultMessage
type SDKCodeModeHostResult = types.SDKCodeModeHostResult
type SDKToolNonExecutionKind = types.SDKToolNonExecutionKind
type SDKToolResultMeta = types.SDKToolResultMeta
type SDKMessageOrigin = types.SDKMessageOrigin
type SDKSelectedSkill = types.SDKSelectedSkill
type SDKArtifactInfo = types.SDKArtifactInfo
type SDKArtifactUpdateMessage = types.SDKArtifactUpdateMessage
type SDKPermissionPolicy = types.SDKPermissionPolicy
type SDKPermissionPolicyMessage = types.SDKPermissionPolicyMessage
type SDKAvailableModelsUpdateMessage = types.SDKAvailableModelsUpdateMessage
type SDKCommandsChangedMessage = types.SDKCommandsChangedMessage
type SDKUserMessage = types.SDKUserMessage
type SDKUserMessageReplay = types.SDKUserMessageReplay
type SDKResultMessage = types.SDKResultMessage
type SDKResultSuccess = types.SDKResultSuccess
type SDKResultError = types.SDKResultError
type SDKSystemMessage = types.SDKSystemMessage
type SDKSystemInitMessage = types.SDKSystemInitMessage
type SDKUnknownSystemMessage = types.SDKUnknownSystemMessage
type SDKSystemMessageSubtype = types.SDKSystemMessageSubtype
type SDKSystemMessageBySubtype = types.SDKSystemMessageBySubtype
type SDKPartialAssistantMessage = types.SDKPartialAssistantMessage
type SDKCompactBoundaryMessage = types.SDKCompactBoundaryMessage
type SDKStatusMessage = types.SDKStatusMessage
type SDKAPIRetryMessage = types.SDKAPIRetryMessage
type SDKModelQueueStatusMessage = types.SDKModelQueueStatusMessage
type SDKControlRequestProgressMessage = types.SDKControlRequestProgressMessage
type SDKCommandLifecycleMessage = types.SDKCommandLifecycleMessage
type SDKToolProgressMessage = types.SDKToolProgressMessage
type SDKHookDiagnosticsMessage = types.SDKHookDiagnosticsMessage
type SDKHookStartedMessage = types.SDKHookStartedMessage
type SDKHookProgressMessage = types.SDKHookProgressMessage
type SDKHookResponseMessage = types.SDKHookResponseMessage
type SDKPermissionDeniedMessage = types.SDKPermissionDeniedMessage
type SDKMirrorErrorMessage = types.SDKMirrorErrorMessage
type SDKTaskNotificationMessage = types.SDKTaskNotificationMessage
type SDKTaskStartedMessage = types.SDKTaskStartedMessage
type SDKTaskProgressMessage = types.SDKTaskProgressMessage
type SDKTaskUpdatedMessage = types.SDKTaskUpdatedMessage
type SDKBackgroundTasksChangedMessage = types.SDKBackgroundTasksChangedMessage
type SDKSessionStateChangedMessage = types.SDKSessionStateChangedMessage
type SDKPlanModeChangedMessage = types.SDKPlanModeChangedMessage
type SDKSessionTitleChangedMessage = types.SDKSessionTitleChangedMessage
type SDKFilesPersistedEvent = types.SDKFilesPersistedEvent
type SDKElicitationCompleteMessage = types.SDKElicitationCompleteMessage
type SDKPromptSuggestionMessage = types.SDKPromptSuggestionMessage
type SDKCloudAgentEventMessage = types.SDKCloudAgentEventMessage
type SDKMemoryGenerationMessage = types.SDKMemoryGenerationMessage
type SDKMemoryConsumptionMessage = types.SDKMemoryConsumptionMessage
type SDKSkillEvolutionMessage = types.SDKSkillEvolutionMessage
type SDKAgentsMdSizeWarningMessage = types.SDKAgentsMdSizeWarningMessage
type SDKPermissionDenial = types.SDKPermissionDenial

// Types: Options & Query

type DefaultRuntimeTransport = core.DefaultRuntimeTransport
type ProcessTransportOptions = core.ProcessTransportOptions
type WorkerRuntimeTransportOptions = core.WorkerRuntimeTransportOptions
type WorkerTransportOptions = core.WorkerTransportOptions
type QueryTransportCreateOptions = core.QueryTransportCreateOptions
type QueryTransportProviderOption = core.QueryTransportProviderOption

// -------------------------------------------------------------------------
// TS 适配层: src/core/transport.ts  QueryTransportProvider
// -------------------------------------------------------------------------
// Go 1.23 用嵌入转发泛型接口的 Create 方法。
type QueryTransportProvider[TOptions any] interface {
	core.QueryTransportProvider[TOptions]
}

type Transport = core.Transport
type Options = query.Options

// -------------------------------------------------------------------------
// TS 适配层: src/types/options.ts  QueryTransportOptions
// -------------------------------------------------------------------------
// 根包把传输选项别名绑定到 core 的具体类型。internal/types 中的 Options 通过类型参数持有该选项，解除对 core 的依赖。
type QueryTransportOptions = QueryTransportProviderOption

// -------------------------------------------------------------------------
// TS 适配层: src/types/options.ts  Query
// -------------------------------------------------------------------------
// Go 包内的函数与类型共用命名空间，查询返回接口在根包名为 QueryHandle。
type QueryHandle = query.QueryHandle

type RemoteProjectionEnableOptions = types.RemoteProjectionEnableOptions
type RemoteProjectionCheckpoint = types.RemoteProjectionCheckpoint
type SpawnOptions = types.SpawnOptions
type SpawnedProcess = types.SpawnedProcess
type ElicitationRequest = types.ElicitationRequest
type ElicitationResult = types.ElicitationResult
type OnElicitation = types.OnElicitation
type PromptRequest = types.PromptRequest
type PromptRequestOption = types.PromptRequestOption
type PromptResponse = types.PromptResponse
type CanUseTool = types.CanUseTool
type SecurityScanOptions = types.SecurityScanOptions

type ArtifactGroup = types.ArtifactGroup
type SessionArtifactBase = types.SessionArtifactBase
type SessionArtifact = types.SessionArtifact
type ResolveSessionArtifactsResult = types.ResolveSessionArtifactsResult
type ResolveSessionArtifacts = types.ResolveSessionArtifacts

type EffectiveMemoryConfig = types.EffectiveMemoryConfig
type MemoryConsumptionFile = types.MemoryConsumptionFile
type MemoryConsumptionOptions = types.MemoryConsumptionOptions
type MemoryConsumptionResult = types.MemoryConsumptionResult
type MemoryGenerationGateInput = types.MemoryGenerationGateInput
type MemoryGenerationGateResult = types.MemoryGenerationGateResult
type MemoryGenerationOptions = types.MemoryGenerationOptions
type MemoryGenerationFailedFile = types.MemoryGenerationFailedFile
type MemoryGenerationResult = types.MemoryGenerationResult
type MemoryMode = types.MemoryMode
type MemoryOptions = types.MemoryOptions
type MemoryRoot = types.MemoryRoot
type MemoryRootAccess = types.MemoryRootAccess
type MemoryShouldGenerate = types.MemoryShouldGenerate

type EffectiveEvolutionConfig = types.EffectiveEvolutionConfig
type EffectiveSkillEvolutionConfig = types.EffectiveSkillEvolutionConfig
type EvolutionOptions = types.EvolutionOptions
type SkillEvolutionGateInput = types.SkillEvolutionGateInput
type SkillEvolutionGateResult = types.SkillEvolutionGateResult
type SkillEvolutionGenerationOptions = types.SkillEvolutionGenerationOptions
type SkillEvolutionMode = types.SkillEvolutionMode
type SkillEvolutionOptions = types.SkillEvolutionOptions
type SkillEvolutionResult = types.SkillEvolutionResult
type SkillEvolutionShouldReview = types.SkillEvolutionShouldReview
type SkillEvolutionSuggestion = types.SkillEvolutionSuggestion

const MAX_SKILL_EVOLUTION_REVIEW_THRESHOLD = types.MAX_SKILL_EVOLUTION_REVIEW_THRESHOLD

type AgentCreateParams = types.AgentCreateParams
type BetaManagedAgentsAgentToolName = types.BetaManagedAgentsAgentToolName
type BetaManagedAgentsAgentToolset20260401Params = types.BetaManagedAgentsAgentToolset20260401Params
type BetaManagedAgentsCustomSkillParams = types.BetaManagedAgentsCustomSkillParams
type BetaManagedAgentsFileResourceParams = types.BetaManagedAgentsFileResourceParams
type BetaManagedAgentsModel = types.BetaManagedAgentsModel
type BetaManagedAgentsSkillParams = types.BetaManagedAgentsSkillParams
type BetaManagedAgentsURLMCPServerParams = types.BetaManagedAgentsURLMCPServerParams
type CloudAgentOptions = types.CloudAgentOptions
type CloudAgentReference = types.CloudAgentReference
type CloudAgentStreamOptions = types.CloudAgentStreamOptions
type CloudSessionResource = types.CloudSessionResource
type CloudSessionCreateParams = types.CloudSessionCreateParams
type CloudSessionCreateReference = types.CloudSessionCreateReference
type CloudSessionExistingReference = types.CloudSessionExistingReference
type CloudSessionReference = types.CloudSessionReference
type SessionCreateParams = types.SessionCreateParams

type SettingSourceFromOptions = types.SettingSourceFromOptions

// Types: Permissions

type PermissionMode = types.PermissionMode
type PermissionBehavior = types.PermissionBehavior
type PermissionScope = types.PermissionScope
type CanUseToolPermissionKind = types.CanUseToolPermissionKind
type CanUseToolPermissionOption = types.CanUseToolPermissionOption
type CanUseToolPermissionDetails = types.CanUseToolPermissionDetails
type PermissionDecisionClassification = types.PermissionDecisionClassification
type PermissionUpdateDestination = types.PermissionUpdateDestination
type PermissionRuleValue = types.PermissionRuleValue
type PermissionUpdate = types.PermissionUpdate
type PermissionResult = types.PermissionResult
type CanUseToolOptions = types.CanUseToolOptions

// Types: Hooks

type HookEvent = types.HookEvent
type HookPermissionDecision = types.HookPermissionDecision
type HookCallback = types.HookCallback
type HookCallbackMatcher = types.HookCallbackMatcher
type HookInput = types.HookInput
type HookSpecificOutput = types.HookSpecificOutput
type HookJSONOutput = types.HookJSONOutput
type AsyncHookJSONOutput = types.AsyncHookJSONOutput
type SyncHookJSONOutput = types.SyncHookJSONOutput
type BaseHookInput = types.BaseHookInput
type PreToolUseHookInput = types.PreToolUseHookInput
type PostToolUseHookInput = types.PostToolUseHookInput
type PostToolUseFailureHookInput = types.PostToolUseFailureHookInput
type UserPromptSubmitHookInput = types.UserPromptSubmitHookInput
type SessionStartHookInput = types.SessionStartHookInput
type SessionEndHookInput = types.SessionEndHookInput
type StopHookInput = types.StopHookInput
type SubagentStartHookInput = types.SubagentStartHookInput
type SubagentStopHookInput = types.SubagentStopHookInput
type PreCompactHookInput = types.PreCompactHookInput
type PostCompactHookInput = types.PostCompactHookInput
type PermissionRequestHookInput = types.PermissionRequestHookInput
type PermissionDeniedHookInput = types.PermissionDeniedHookInput
type InstructionsLoadedHookInput = types.InstructionsLoadedHookInput
type WorktreeCreateHookInput = types.WorktreeCreateHookInput
type WorktreeRemoveHookInput = types.WorktreeRemoveHookInput
type CwdChangedHookInput = types.CwdChangedHookInput
type FileChangedHookInput = types.FileChangedHookInput
type PreToolUseHookSpecificOutput = types.PreToolUseHookSpecificOutput
type PostToolUseHookSpecificOutput = types.PostToolUseHookSpecificOutput
type PostToolUseFailureHookSpecificOutput = types.PostToolUseFailureHookSpecificOutput
type UserPromptSubmitHookSpecificOutput = types.UserPromptSubmitHookSpecificOutput
type SessionStartHookSpecificOutput = types.SessionStartHookSpecificOutput
type SubagentStartHookSpecificOutput = types.SubagentStartHookSpecificOutput
type PermissionRequestHookSpecificOutput = types.PermissionRequestHookSpecificOutput
type WorktreeCreateHookSpecificOutput = types.WorktreeCreateHookSpecificOutput
type CwdChangedHookSpecificOutput = types.CwdChangedHookSpecificOutput
type FileChangedHookSpecificOutput = types.FileChangedHookSpecificOutput

// Types: MCP

type McpStdioServerConfig = types.McpStdioServerConfig
type McpSSEServerConfig = types.McpSSEServerConfig
type McpHttpServerConfig = types.McpHttpServerConfig
type McpSdkServerConfig = types.McpSdkServerConfig
type McpSdkServerConfigWithInstance = types.McpSdkServerConfigWithInstance[*mcp.Server]
type McpServerConfig = types.McpServerConfig
type McpServerToolPolicy = types.McpServerToolPolicy
type McpServerConfigForProcessTransport = types.McpServerConfigForProcessTransport
type McpClientCapabilities = types.McpClientCapabilities
type McpServerInfo = types.McpServerInfo
type McpServerStatus = types.McpServerStatus
type McpServerStatusConfig = types.McpServerStatusConfig
type McpServerToolDefinition = types.McpServerToolDefinition
type McpServerListing = types.McpServerListing
type McpServerDetail = types.McpServerDetail
type McpConfigureServersInput = types.McpConfigureServersInput
type McpConfigureServersResult = types.McpConfigureServersResult
type McpAuthRequest = types.McpAuthRequest
type McpAuthResult = types.McpAuthResult
type McpRequestOptions = types.McpRequestOptions
type McpResourceUpdatedEvent = types.McpResourceUpdatedEvent
type McpServerUpdatedEvent = types.McpServerUpdatedEvent
type QueryMcpApi = query.QueryMcpApi

// Types: Agents

type AgentDefinition = types.AgentDefinition
type AgentInfo = types.AgentInfo
type AgentMemoryScope = types.AgentMemoryScope
type AgentMcpServerSpec = types.AgentMcpServerSpec
type AgentRegistrationFailure = types.AgentRegistrationFailure

// Types: Session

type SDKSessionInfo = types.SDKSessionInfo
type SessionMessage = types.SessionMessage
type SessionMessageView = types.SessionMessageView
type ListSessionsOptions = types.ListSessionsOptions[SessionStore]
type GetSessionInfoOptions = types.GetSessionInfoOptions[SessionStore]
type GetSessionMessagesOptions = types.GetSessionMessagesOptions[SessionStore]
type GetSubagentMessagesOptions = types.GetSubagentMessagesOptions[SessionStore]
type ListSubagentsOptions = types.ListSubagentsOptions[SessionStore]
type SessionMutationOptions = types.SessionMutationOptions[SessionStore]
type ForkSessionOptions = types.ForkSessionOptions[SessionStore]
type ForkSessionResult = types.ForkSessionResult
type RewindFilesResult = types.RewindFilesResult
type RewindScope = types.RewindScope
type RewindStatus = types.RewindStatus
type RewindFileFailure = types.RewindFileFailure
type RewindResult = types.RewindResult

// Types: Settings

type Settings = types.Settings
type ResolveSettingsOptions = types.ResolveSettingsOptions
type ResolvedSettingSource = types.ResolvedSettingSource
type ResolvedSettings = types.ResolvedSettings
type ResolvedSettingsSource = types.ResolvedSettingsSource
type SettingsProvenanceEntry = types.SettingsProvenanceEntry

// FilterEscalatingDefaultMode 筛除来自项目设置的提权默认模式。
func FilterEscalatingDefaultMode(resolved ResolvedSettings) (Settings, error) {
	return types.FilterEscalatingDefaultMode(resolved)
}

// Types: Control

type QoderModelPurpose = types.QoderModelPurpose
type SDKControlRequest = types.SDKControlRequest
type SDKControlResponse = types.SDKControlResponse
type SDKControlInterruptResponse = types.SDKControlInterruptResponse
type SDKControlInitializeResponse = types.SDKControlInitializeResponse
type SDKControlGetContextUsageResponse = types.SDKControlGetContextUsageResponse
type SDKControlGetUsageInfoRequest = types.SDKControlGetUsageInfoRequest
type SDKControlGetUsageInfoResponse = types.SDKControlGetUsageInfoResponse
type SideQuestionHistoryEntry = types.SideQuestionHistoryEntry
type AskSideQuestionOptions = types.AskSideQuestionOptions
type SideQuestionRefusalFallback = types.SideQuestionRefusalFallback
type SideQuestionResult = types.SideQuestionResult
type SDKControlAddDirectoriesResponse = types.SDKControlAddDirectoriesResponse
type SDKControlReloadPluginsResponse = types.SDKControlReloadPluginsResponse
type SDKControlReloadSkillsRequest = types.SDKControlReloadSkillsRequest
type SDKControlReloadSkillsResponse = types.SDKControlReloadSkillsResponse
type SDKControlGetSkillsDialogRequest = types.SDKControlGetSkillsDialogRequest
type SDKControlGetSkillsDialogResponse = types.SDKControlGetSkillsDialogResponse
type SDKSkillManagementRow = types.SDKSkillManagementRow
type SkillOverrideState = types.SkillOverrideState
type SDKControlStopTaskRequest = types.SDKControlStopTaskRequest
type SDKControlBackgroundTasksRequest = types.SDKControlBackgroundTasksRequest
type SDKControlBackgroundTasksResponse = types.SDKControlBackgroundTasksResponse
type SDKPlanModeSnapshot = types.SDKPlanModeSnapshot

// Types: Model Policy Provider

type SDKControlGetModelPolicyRequest = types.SDKControlGetModelPolicyRequest
type SDKControlGetModelPolicyResponse = types.SDKControlGetModelPolicyResponse
type SDKCapabilities = types.SDKCapabilities
type ModelPolicyContext = types.ModelPolicyContext
type ModelPolicyParameters = types.ModelPolicyParameters
type ModelPolicyResult = types.ModelPolicyResult
type ModelPolicyProvider = types.ModelPolicyProvider

// Types: BYOK

type SDKControlGetByokConfigRequest = types.SDKControlGetByokConfigRequest
type SDKControlGetByokConfigResponse = types.SDKControlGetByokConfigResponse
type SDKControlValidateByokModelRequest = types.SDKControlValidateByokModelRequest
type SDKControlValidateByokModelResponse = types.SDKControlValidateByokModelResponse
type SDKControlListByokConfigsRequest = types.SDKControlListByokConfigsRequest
type SDKControlListByokConfigsResponse = types.SDKControlListByokConfigsResponse
type SDKControlCreateByokConfigRequest = types.SDKControlCreateByokConfigRequest
type SDKControlCreateByokConfigResponse = types.SDKControlCreateByokConfigResponse
type SDKControlUpdateByokConfigRequest = types.SDKControlUpdateByokConfigRequest
type SDKControlDeleteByokConfigRequest = types.SDKControlDeleteByokConfigRequest
type SDKControlCheckByokConfigRequest = types.SDKControlCheckByokConfigRequest
type SDKControlCheckByokConfigResponse = types.SDKControlCheckByokConfigResponse
type BYOKModelValidationInput = types.BYOKModelValidationInput
type BYOKLocalizedName = types.BYOKLocalizedName
type BYOKProviderInfo = types.BYOKProviderInfo
type BYOKModelTypeInfo = types.BYOKModelTypeInfo
type BYOKModelInfo = types.BYOKModelInfo
type ByokProtocol = types.ByokProtocol
type ByokModelConfigInfo = types.ByokModelConfigInfo
type CustomByokProviderConfigInfo = types.CustomByokProviderConfigInfo
type ByokConfigInfo = types.ByokConfigInfo
type ByokModelConfigInput = types.ByokModelConfigInput
type CustomByokProviderThinkingMode = types.CustomByokProviderThinkingMode
type CustomByokProviderReasoningEffortLevel = types.CustomByokProviderReasoningEffortLevel
type CustomByokProviderThinkingCapabilitiesInput = types.CustomByokProviderThinkingCapabilitiesInput
type CustomByokProviderModelCapabilitiesInput = types.CustomByokProviderModelCapabilitiesInput
type CustomByokProviderModelInput = types.CustomByokProviderModelInput
type CustomByokProviderConfigInput = types.CustomByokProviderConfigInput
type CreateByokConfigInput = types.CreateByokConfigInput
type UpdateByokModelConfigInput = types.UpdateByokModelConfigInput
type UpdateCustomByokProviderConfigInput = types.UpdateCustomByokProviderConfigInput
type UpdateByokConfigInput = types.UpdateByokConfigInput
type DeleteByokConfigInput = types.DeleteByokConfigInput
type SetModelPreferencesInput = types.SetModelPreferencesInput
type CheckByokConfigInput = types.CheckByokConfigInput
type ByokConfigReference = types.ByokConfigReference
type ByokConfigCheckResult = types.ByokConfigCheckResult
type CustomModel = types.CustomModel

// Types: Tools

func IsBashToolBackgroundLaunchResult(value any) (bool, error) {
	return types.IsBashToolBackgroundLaunchResult(value)
}

type AgentInput = types.AgentInput
type AgentOutput = types.AgentOutput
type AgentToolCompletionResult = types.AgentToolCompletionResult
type AgentToolBackgroundLaunchResult = types.AgentToolBackgroundLaunchResult
type AgentToolTeammateSpawnedResult = types.AgentToolTeammateSpawnedResult
type BashInput = types.BashInput
type BashToolBackgroundLaunchResult = types.BashToolBackgroundLaunchResult
type FileReadInput = types.FileReadInput
type FileReadOutput = types.FileReadOutput
type FileEditInput = types.FileEditInput
type FileWriteInput = types.FileWriteInput
type GlobInput = types.GlobInput
type GrepInput = types.GrepInput
type WebFetchInput = types.WebFetchInput
type WebSearchInput = types.WebSearchInput
type AskUserQuestionInput = types.AskUserQuestionInput
type AskUserQuestionAsyncInput = types.AskUserQuestionAsyncInput
type AskUserQuestionAsyncOutput = types.AskUserQuestionAsyncOutput
type SleepInput = types.SleepInput
type SleepOutput = types.SleepOutput
type NotebookEditInput = types.NotebookEditInput
type TaskCreateInput = types.TaskCreateInput
type TaskCreateOutput = types.TaskCreateOutput
type TaskGetInput = types.TaskGetInput
type TaskGetOutput = types.TaskGetOutput
type TaskUpdateInput = types.TaskUpdateInput
type TaskUpdateOutput = types.TaskUpdateOutput
type TaskListInput = types.TaskListInput
type TaskListOutput = types.TaskListOutput
type ExitPlanModeInput = types.ExitPlanModeInput
type TodoWriteInput = types.TodoWriteInput
type ToolInputSchemas = types.ToolInputSchemas
type ToolOutputSchemas = types.ToolOutputSchemas

// Types: Account

type FeedbackResult = types.FeedbackResult
type CloseDiagnosticEvent = types.CloseDiagnosticEvent

// Go 参数、回调与接口适配类型

// -------------------------------------------------------------------------
// TS 适配层: src/core/transport.ts  Transport.readMessages
// -------------------------------------------------------------------------
// 自定义传输的实现使用具名迭代器作为 ReadMessages 的返回类型。
type StdoutMessages = core.StdoutMessages

// -------------------------------------------------------------------------
// TS 适配层: src/core/process-transport.ts  ProcessTransportOptions.tools, ProcessTransportOptions.settings
// -------------------------------------------------------------------------
// 传输选项的工具和设置联合。
type ToolsOption = core.ToolsOption
type ToolNames = core.ToolNames
type PresetTools = core.PresetTools
type ProcessTransportSettings = core.ProcessTransportSettings
type SettingsString = core.SettingsString
type SettingsObject = core.SettingsObject

// -------------------------------------------------------------------------
// TS 适配层: src/core/sdk-diagnostics.ts  DiagnosticsSink
// -------------------------------------------------------------------------
// 宿主实现诊断接收器并传给传输选项。
type DiagnosticsSink = core.DiagnosticsSink
type CloseDiagnosticsSink = core.CloseDiagnosticsSink

// -------------------------------------------------------------------------
// TS 适配层: src/core/runtime-launch-options.ts  RuntimeLaunchOptions
// -------------------------------------------------------------------------
// 用于构造 WorkerRuntimeTransportOptions 的嵌入字段。
type RuntimeLaunchOptions = core.RuntimeLaunchOptions

// -------------------------------------------------------------------------
// TS 适配层: src/daemon/start-daemon.ts  Daemon.setProxy, Daemon.validatePlugins
// -------------------------------------------------------------------------
// 保留 SDK 方法的选项类型。DaemonSetProxyParams 和 DaemonValidatePluginsParams
// 分别描述发送到 daemon 的参数。
type SetProxyOptions = daemon.SetProxyOptions
type ValidatePluginsOptions = daemon.ValidatePluginsOptions

// -------------------------------------------------------------------------
// TS 适配层: src/types/daemon-mcp.ts  DaemonMcpApi
// -------------------------------------------------------------------------
// daemon MCP 操作的选项和联合分支。
type DaemonMcpReloadOptions = types.DaemonMcpReloadOptions
type DaemonMcpEditCreateItem = types.DaemonMcpEditCreateItem
type DaemonMcpEditUpdateItem = types.DaemonMcpEditUpdateItem
type DaemonMcpEditDeleteItem = types.DaemonMcpEditDeleteItem
type DaemonMcpEditSetEnabledItem = types.DaemonMcpEditSetEnabledItem
type DaemonMcpEditCreateItemResult = types.DaemonMcpEditCreateItemResult
type DaemonMcpEditUpdateItemResult = types.DaemonMcpEditUpdateItemResult
type DaemonMcpEditDeleteItemResult = types.DaemonMcpEditDeleteItemResult
type DaemonMcpEditSetEnabledItemResult = types.DaemonMcpEditSetEnabledItemResult
type DaemonMcpEditValidateResult = types.DaemonMcpEditValidateResult
type DaemonMcpEditApplyResult = types.DaemonMcpEditApplyResult
type DaemonMcpAuthStartInput = types.DaemonMcpAuthStartInput
type DaemonMcpAuthCompleteInput = types.DaemonMcpAuthCompleteInput
type DaemonMcpAuthCancelInput = types.DaemonMcpAuthCancelInput
type DaemonMcpAuthClearInput = types.DaemonMcpAuthClearInput
type DaemonMcpSessionReloadSuccess = types.DaemonMcpSessionReloadSuccess
type DaemonMcpSessionReloadFailure = types.DaemonMcpSessionReloadFailure

// -------------------------------------------------------------------------
// TS 适配层: src/types/auth.ts  AuthOptions, InternalAuthOptions, ServiceAccountCredentials
// -------------------------------------------------------------------------
// 用户使用具名凭证分支构造认证选项。
type LiteralCredential = types.LiteralCredential
type EnvVarCredential = types.EnvVarCredential
type ServiceAccountKeyCredentials = types.ServiceAccountKeyCredentials
type ServiceAccountTokenCredentials = types.ServiceAccountTokenCredentials
type AccessTokenAuthOptions = types.AccessTokenAuthOptions
type QodercliAuthOptions = types.QodercliAuthOptions
type JobTokenReason = types.JobTokenReason
type InternalAuthOptions = types.InternalAuthOptions

// -------------------------------------------------------------------------
// TS 适配层: src/mcp/sdk-mcp-server.ts  tool, createSdkMcpServer
// -------------------------------------------------------------------------
// 宿主侧直接使用官方 Go MCP SDK 的服务、内容与结果类型。
type McpServer = mcp.Server
type McpContentBlock = mcp.Content
type McpContentAnnotations = mcp.Annotations
type McpTextContent = mcp.TextContent
type McpImageContent = mcp.ImageContent
type McpAudioContent = mcp.AudioContent
type McpEmbeddedResource = mcp.EmbeddedResource
type McpResourceLink = mcp.ResourceLink
type McpResource = mcp.Resource
type ListResourcesResult = mcp.ListResourcesResult
type ReadResourceResult = mcp.ReadResourceResult
type McpIcon = mcp.Icon
type McpResourceContents = mcp.ResourceContents

// -------------------------------------------------------------------------
// TS 适配层: src/session/session-store.ts  SessionStore
// -------------------------------------------------------------------------
// 自定义会话存储可按需实现这些可选能力。
type SessionStoreLister = session.SessionStoreLister
type SessionStoreSession = session.SessionStoreSession
type SessionStoreDeleter = session.SessionStoreDeleter
type SessionStoreSubkeyLister = session.SessionStoreSubkeyLister
type SessionMainKey = session.SessionMainKey

// -------------------------------------------------------------------------
// TS 适配层: src/types/options.ts  Options, Query, QueryMcpApi
// -------------------------------------------------------------------------
// 查询配置和方法参数保留具名类型，可选方法作为独立 Go 接口公开。
type BusinessOptions = types.BusinessOptions
type SkillSelection = types.SkillSelection
type AllSkills = types.AllSkills
type SkillNames = types.SkillNames
type QuerySettings = types.QuerySettings
type QuerySettingsString = types.QuerySettingsString
type QuerySettingsObject = types.QuerySettingsObject
type SystemPrompt = types.SystemPrompt
type TextSystemPrompt = types.TextSystemPrompt
type PresetSystemPrompt = types.PresetSystemPrompt
type QueryMcpServerList = types.QueryMcpServerList
type QueryMcpReloadOptions = types.QueryMcpReloadOptions
type QueryUserMessages = types.QueryUserMessages
type SetGoalOptions = types.SetGoalOptions
type QueryGoal = types.QueryGoal
type QueryPlanMode = types.QueryPlanMode
type RemoteProjectionDisableOptions = types.RemoteProjectionDisableOptions
type QueryRemoteProjection = types.QueryRemoteProjection
type QuerySideQuestion = types.QuerySideQuestion
type GenerateSessionTitleOptions = types.GenerateSessionTitleOptions
type GetAvailableModelsOptions = types.GetAvailableModelsOptions
type ListByokConfigsOptions = types.ListByokConfigsOptions
type ReloadPluginsOptions = types.ReloadPluginsOptions
type RewindFilesOptions = types.RewindFilesOptions
type RewindOptions = types.RewindOptions
type McpAuthenticateResult = types.McpAuthenticateResult

// -------------------------------------------------------------------------
// TS 适配层: src/types/artifacts.ts  ResolveSessionArtifacts
// -------------------------------------------------------------------------
// 宿主的制品解析回调使用具体分支构造返回值。
type PresentedSessionArtifact = types.PresentedSessionArtifact
type ChangedSessionArtifact = types.ChangedSessionArtifact

// -------------------------------------------------------------------------
// TS 适配层: src/types/memory.ts  MemoryOptions
// -------------------------------------------------------------------------
// 查询的记忆选项由禁用、原生和宿主自定义分支构成。
type DisabledMemoryOptions = types.DisabledMemoryOptions
type NativeMemoryOptions = types.NativeMemoryOptions
type NativeMemoryGenerationOptions = types.NativeMemoryGenerationOptions
type NativeMemoryConsumptionOptions = types.NativeMemoryConsumptionOptions
type CustomMemoryOptions = types.CustomMemoryOptions
type MemoryGenerationTurnComplete = types.MemoryGenerationTurnComplete

// -------------------------------------------------------------------------
// TS 适配层: src/types/skill-evolution.ts  SkillEvolutionOptions
// -------------------------------------------------------------------------
// 查询的技能演进选项可使用原生分支或宿主提供的回调。
type NativeSkillEvolutionOptions = types.NativeSkillEvolutionOptions
type NativeSkillEvolutionGenerationOptions = types.NativeSkillEvolutionGenerationOptions
type NativeSkillEvolutionTurnComplete = types.NativeSkillEvolutionTurnComplete
type CustomSkillEvolutionOptions = types.CustomSkillEvolutionOptions
type SkillEvolutionTurnComplete = types.SkillEvolutionTurnComplete

// -------------------------------------------------------------------------
// TS 适配层: src/types/cloud-agent.ts  CloudAgentOptions, CloudAgentReference
// -------------------------------------------------------------------------
// 具名分支供调用者选择已有会话、创建会话及指定代理来源。
type CloudAgentExistingSessionOptions = types.CloudAgentExistingSessionOptions
type CloudAgentNewSessionOptions = types.CloudAgentNewSessionOptions
type CloudAgentExistingReference = types.CloudAgentExistingReference
type CloudAgentCreateReference = types.CloudAgentCreateReference
type CloudNullableString = types.CloudNullableString

// -------------------------------------------------------------------------
// TS 适配层: src/types/permissions.ts  PermissionUpdate, PermissionResult
// -------------------------------------------------------------------------
// 权限回调使用 SDK 联合的具名分支构造结果。
type AddRulesPermissionUpdate = types.AddRulesPermissionUpdate
type ReplaceRulesPermissionUpdate = types.ReplaceRulesPermissionUpdate
type RemoveRulesPermissionUpdate = types.RemoveRulesPermissionUpdate
type SetModePermissionUpdate = types.SetModePermissionUpdate
type AddDirectoriesPermissionUpdate = types.AddDirectoriesPermissionUpdate
type RemoveDirectoriesPermissionUpdate = types.RemoveDirectoriesPermissionUpdate
type AllowPermissionResult = types.AllowPermissionResult
type DenyPermissionResult = types.DenyPermissionResult

// -------------------------------------------------------------------------
// TS 适配层: src/types/mcp.ts  McpServerConfig, McpConfigureServersInput, McpAuthRequest
// -------------------------------------------------------------------------
// 会话 MCP 的宿主策略、配置分支和 OAuth 操作分支。
type McpHostPolicyHint = types.McpHostPolicyHint
type McpToolPermissionPolicy = types.McpToolPermissionPolicy
type McpServerInfoSource = types.McpServerInfoSource
type McpReplaceServersInput = types.McpReplaceServersInput
type McpSetEnabledInput = types.McpSetEnabledInput
type McpReplaceServersResult = types.McpReplaceServersResult
type McpSetEnabledResult = types.McpSetEnabledResult
type McpStartAuthRequest = types.McpStartAuthRequest
type McpCompleteAuthRequest = types.McpCompleteAuthRequest
type McpCancelAuthRequest = types.McpCancelAuthRequest
type McpClearAuthRequest = types.McpClearAuthRequest
type McpInjectAuthRequest = types.McpInjectAuthRequest

// -------------------------------------------------------------------------
// TS 适配层: src/types/settings.ts  Settings
// -------------------------------------------------------------------------
// 具名结构和联合分支用于构造 SDK 设置及插件配置。
type GeneralSettings = types.GeneralSettings
type FileCheckpointingSettings = types.FileCheckpointingSettings
type SecuritySettings = types.SecuritySettings
type DisableBypassPermissionsMode = types.DisableBypassPermissionsMode
type PermissionSettings = types.PermissionSettings
type McpSettings = types.McpSettings
type EnabledPluginSetting = types.EnabledPluginSetting
type EnabledPluginList = types.EnabledPluginList
type EnabledPluginBool = types.EnabledPluginBool
type EnabledPluginObject = types.EnabledPluginObject
type PluginConfigSettings = types.PluginConfigSettings
type PluginConfigValue = types.PluginConfigValue
type PluginConfigString = types.PluginConfigString
type PluginConfigNumber = types.PluginConfigNumber
type PluginConfigBool = types.PluginConfigBool
type PluginConfigStrings = types.PluginConfigStrings

// -------------------------------------------------------------------------
// TS 适配层: src/types/model-policy-provider.ts  ModelPolicyResult
// -------------------------------------------------------------------------
// 模型策略回调可返回模型 ID 或宿主的自定义模型。
type ModelPolicyModel = types.ModelPolicyModel
type ModelPolicyModelID = types.ModelPolicyModelID
type ModelPolicyCustomModel = types.ModelPolicyCustomModel

// -------------------------------------------------------------------------
// TS 适配层: src/types/close-diagnostics.ts  CloseDiagnosticEvent
// -------------------------------------------------------------------------
// 供宿主在诊断回调中引用各个分类字段的类型。
type CloseDiagnosticComponent = types.CloseDiagnosticComponent
type CloseDiagnosticStage = types.CloseDiagnosticStage
type CloseDiagnosticOutcome = types.CloseDiagnosticOutcome
type CloseDiagnosticErrorCode = types.CloseDiagnosticErrorCode

// -------------------------------------------------------------------------
// TS 适配层: src/types/tools.ts  ToolInputSchemas
// -------------------------------------------------------------------------
// 工具输入联合的分支和调用方构造工具输入所需的字段类型。
type AgentInvocationIsolation = types.AgentInvocationIsolation
type AskUserQuestionOption = types.AskUserQuestionOption
type AskUserQuestion = types.AskUserQuestion
type NotebookEditCellType = types.NotebookEditCellType
type NotebookEditMode = types.NotebookEditMode
type TaskStopInput = types.TaskStopInput
type TaskStatus = types.TaskStatus
type TaskUpdateStatus = types.TaskUpdateStatus
type ConfigAction = types.ConfigAction
type ConfigInput = types.ConfigInput
type EnterWorktreeInput = types.EnterWorktreeInput
type ExitWorktreeAction = types.ExitWorktreeAction
type ExitWorktreeInput = types.ExitWorktreeInput
type TodoPriority = types.TodoPriority
type TodoWriteItem = types.TodoWriteItem
type ListMcpResourcesInput = types.ListMcpResourcesInput
type ReadMcpResourceInput = types.ReadMcpResourceInput
type McpInput = types.McpInput
