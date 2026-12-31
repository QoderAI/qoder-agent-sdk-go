package types

import (
	"context"
	"encoding/json"
	"io"
	"os"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/QoderAI/qoder-agent-sdk-go/cn/protocol"
)

type ElicitationRequest struct {
	ServerName      string                      `json:"serverName"`
	Message         string                      `json:"message"`
	Mode            *string                     `json:"mode,omitempty"` // Mode 可为 form 或 url。
	URL             *string                     `json:"url,omitempty"`
	ElicitationID   *string                     `json:"elicitationId,omitempty"`
	RequestedSchema *map[string]json.RawMessage `json:"requestedSchema,omitempty"`
	Title           *string                     `json:"title,omitempty"`
	DisplayName     *string                     `json:"displayName,omitempty"`
	Description     *string                     `json:"description,omitempty"`
}

// -------------------------------------------------------------------------
// TS 适配层: src/types/options.ts  ElicitationResult, OnElicitation
// -------------------------------------------------------------------------
// 保留外部 MCP ElicitResult 的动作与表单字段，ctx 对应本次请求的 signal。
type ElicitationResult struct {
	Action  string                      `json:"action"` // Action 可为 accept、decline 或 cancel。
	Content *map[string]json.RawMessage `json:"content,omitempty"`
	Meta    *map[string]json.RawMessage `json:"_meta,omitempty"`
}

// -------------------------------------------------------------------------
// TS 适配层: src/types/options.ts  OnElicitation
// -------------------------------------------------------------------------
// TS 的 options 仅携带 signal，由首位 ctx 取消本次询问请求。
type OnElicitation func(ctx context.Context, request ElicitationRequest) (ElicitationResult, error)

type PromptRequestOption struct {
	Key         string  `json:"key"`
	Label       string  `json:"label"`
	Description *string `json:"description,omitempty"`
}

type PromptRequest struct {
	Prompt  string                `json:"prompt"`
	Message string                `json:"message"`
	Options []PromptRequestOption `json:"options"`
}

type PromptResponse struct {
	PromptResponse string `json:"prompt_response"`
	Selected       string `json:"selected"`
}

// -------------------------------------------------------------------------
// TS 适配层: src/types/options.ts  SettingSource
// -------------------------------------------------------------------------
// 同一 Go 包内保留 options.ts 独立的声明，用主入口的别名区分 common.ts 的同名类型。
type SettingSourceFromOptions string

const (
	SettingSourceFromOptionsUser    SettingSourceFromOptions = "user"
	SettingSourceFromOptionsProject SettingSourceFromOptions = "project"
	SettingSourceFromOptionsLocal   SettingSourceFromOptions = "local"
)

// SecurityScanOptions 控制内置代码安全能力，所有开关默认为 false。
type SecurityScanOptions struct {
	L1StaticCheck     *bool `json:"l1StaticCheck,omitempty"`     // L1StaticCheck 在受支持的文件编辑后运行静态检查。
	L2LightweightScan *bool `json:"l2LightweightScan,omitempty"` // L2LightweightScan 允许轻量仓库扫描。
	L3DeepScan        *bool `json:"l3DeepScan,omitempty"`        // L3DeepScan 允许深度仓库扫描。
}

// -------------------------------------------------------------------------
// TS 适配层: src/types/options.ts  Options
// -------------------------------------------------------------------------
// query.Options 实例化 core.QueryTransportProviderOption、core.ToolsOption、daemon.Daemon
// 和 session.SessionStore/SessionStoreFlush。若直接导入这些提供方，将分别形成
// internal/types → internal/core、internal/daemon 或 internal/session → internal/types 的循环。
// 查询入口的 context 对应 abortController，取消时结束会话及消息迭代。
type Options[Daemon, Transport, Tools, Store any, Flush ~string] struct {
	Business                        *BusinessOptions  // Business 至少包含 Type 或 ModelKey。选模仍由 Model 决定。
	ExtraHeaders                    map[string]string // ExtraHeaders 仅用于首条可查询输入的主模型请求及重试，内置同名 Header 优先。
	Daemon                          Daemon            // Daemon 可指定已启动的 daemon 实例。
	ResolveSessionArtifacts         ResolveSessionArtifacts
	Auth                            InternalAuthOptions // Auth 提供认证。使用已有且带凭据的 daemon 时可以省略。
	AdditionalDirectories           []string
	CustomContext                   map[string]string // CustomContext 由本地推理请求继承，用户消息自身的 custom_context 优先。仅支持服务账号及 VPC。
	ExperimentalCloudAgent          CloudAgentOptions // ExperimentalCloudAgent 为不稳定的云端运行时入口。
	Transport                       Transport         // Transport 选择默认 daemon 的启动形态或为每场查询提供新的自定义传输。已有默认 daemon 可复用。
	Agent                           *string
	Agents                          map[string]AgentDefinition
	AllowedTools                    []string
	CanUseTool                      CanUseTool
	Continue                        *bool
	CWD                             *string
	DisallowedTools                 []string
	Tools                           Tools
	Skills                          SkillSelection // Skills 缺省时沿用 CLI 默认值，AllSkills 启用所有已发现技能，SkillNames 按名称筛选。
	Extensions                      []string
	Proxy                           *string // Proxy 支持 http、https、socks5、socks。缺省时 CLI 直接联网，子进程环境照常继承。
	VPCEndpoint                     *string
	Env                             map[string]*string
	Executable                      *string // Executable 可为 bun、deno 或 node。
	ExecutableArgs                  []string
	ExtraArgs                       map[string]*string
	EnableFileCheckpointing         *bool
	ToolConfig                      *ToolConfig
	ForkSession                     *bool
	ResumeSessionAt                 *string // ResumeSessionAt 将恢复的会话链截到指定 UUID，保留对应的文件检查点。
	ResumeDropsTurn                 *string // ResumeDropsTurn 是拟删除轮次的提示 UUID。无关工作位于截断范围内时 CLI 拒绝该请求。
	Hooks                           map[HookEvent][]HookCallbackMatcher
	Memory                          MemoryOptions // Memory 配置 CLI 的记忆生成和加载，宿主回调通过控制协议调用。
	Evolution                       *EvolutionOptions
	OnElicitation                   OnElicitation
	OnAuthExpired                   func()   // OnAuthExpired 在助手认证失败或 CLI 认证相关退出后通知，每会话最多一次。
	ControlRequestTimeoutMs         *float64 // ControlRequestTimeoutMs 缺省为 60000。0 禁用，超时时发送取消请求。
	SessionOpenTimeoutMs            *int     // SessionOpenTimeoutMs 缺省为 120000，范围为 1 至 2147483647。打开后的协议初始化单独计时。
	IncludePartialMessages          *bool
	IncludeHookEvents               *bool
	IncludeShellProgress            *bool // IncludeShellProgress 缺省关闭。受支持的 daemon 可通过 tool_progress 交付有界 shell 预览。
	MaxTurns                        *int
	GoalMaxTurns                    *int // GoalMaxTurns 仅用于以后创建的 Goal。-1 移除 Goal 轮次上限。
	McpServers                      map[string]McpServerConfig
	McpClientCapabilities           *McpClientCapabilities     // McpClientCapabilities 合并到 MCP 初始化中，daemon 查询继承其配置。
	McpRequestMeta                  map[string]json.RawMessage // McpRequestMeta 合并到本查询 MCP 请求的 _meta。
	AllowedMcpServerNames           []string
	Model                           *string
	PathToQoderCLIExecutable        *string // PathToQoderCLIExecutable 可指定本地 CLI 二进制或脚本。
	PermissionMode                  *PermissionMode
	PlanMode                        *bool // PlanMode 是握手后首条消息前应用的初始状态，需要 plan_mode_v1。
	AllowDangerouslySkipPermissions *bool
	PermissionPromptToolName        *string // PermissionPromptToolName 用于 MCP 权限提示，与 CanUseTool 互斥。
	Plugins                         []SdkPluginConfig
	PromptSuggestions               *bool
	AsyncUserInteraction            *bool              // AsyncUserInteraction 请求异步问题和可唤醒 Sleep，实际状态由初始化结果公告。
	HostActions                     *HostActionOptions // HostActions 显式启用宿主动作。
	PersistSession                  *bool              // PersistSession 缺省为 true。false 创建不可恢复的临时会话，不能同时配置 SessionStore。
	Resume                          *string
	SessionStore                    Store    // SessionStore 接收已提交的本地 transcript。
	SessionStoreFlush               *Flush   // SessionStoreFlush 为 batched 时在结果边界写入，为 eager 时逐帧排空。
	LoadTimeoutMs                   *float64 // LoadTimeoutMs 是从外部存储加载的超时，缺省为 60000 毫秒。
	SessionID                       *string
	Settings                        QuerySettings
	SecurityScan                    *SecurityScanOptions // SecurityScan 省略的开关为关闭。显式配置时以此为准。
	SettingSources                  []SettingSourceFromOptions
	Stderr                          func(data string)
	StrictMcpConfig                 *bool
	SystemPrompt                    SystemPrompt
	ModelRequestPatches             protocol.ModelPromptPatches
	ResolveModel                    ModelPolicyProvider              // ResolveModel 启用按请求拉取模型策略。缺省由 CLI 本地选择。
	ResolveModelTimeoutMs           *float64                         // ResolveModelTimeoutMs 缺省为 500 毫秒。超时通过 ModelPolicyTimeoutError 交付。
	OnCloseDiagnostic               func(event CloseDiagnosticEvent) // OnCloseDiagnostic 异步通知脱敏关闭阶段，回调错误不影响关闭。
	Debug                           *bool                            // Debug 启用 SDK 日志并传递 --debug。无文件时写入 Stderr 或进程 stderr。
	DebugFile                       *string                          // DebugFile 指定 SDK 日志路径并隐式启用 SDK 日志。
	CloseGraceMs                    *float64                         // CloseGraceMs 仅用于原每查询传输的兼容，daemon 管理退出。
	SpawnQoderCLIProcess            func(SpawnOptions) (SpawnedProcess, error)
}

type BusinessOptions struct {
	Type     *string `json:"type,omitempty"`
	ModelKey *string `json:"model_key,omitempty"`
}

// -------------------------------------------------------------------------
// TS 适配层: src/types/options.ts  Options.skills, Options.settings, Options.systemPrompt
// -------------------------------------------------------------------------
// 输入联合的每种配置通过明确的具名分支交给查询。
type SkillSelection interface{ isSkillSelection() }
type AllSkills struct{}
type SkillNames []string

func (AllSkills) isSkillSelection()  {}
func (SkillNames) isSkillSelection() {}

type QuerySettings interface{ isQuerySettings() }
type QuerySettingsString string
type QuerySettingsObject struct{ Settings }

func (QuerySettingsString) isQuerySettings() {}
func (QuerySettingsObject) isQuerySettings() {}

type SystemPrompt interface{ isSystemPrompt() }
type TextSystemPrompt string
type PresetSystemPrompt struct {
	Append *string // Append 追加到 qodercli 预设系统提示。
}

func (TextSystemPrompt) isSystemPrompt()   {}
func (PresetSystemPrompt) isSystemPrompt() {}

type SpawnOptions struct {
	Command string
	Args    []string
	CWD     *string
	Env     map[string]*string
	Signal  context.Context
}

// -------------------------------------------------------------------------
// TS 适配层: src/types/options.ts  SpawnedProcess
// -------------------------------------------------------------------------
// Go 进程通过管道和 Wait 表达 Node 的退出、错误事件。
type SpawnedProcess interface {
	Stdin() io.WriteCloser
	Stdout() io.ReadCloser
	Killed() bool
	ExitCode() *int // ExitCode 在进程运行期间为 nil。启动失败时先设置失败码，进程退出后提供实际退出码。
	Kill(os.Signal) bool
	Wait() (*os.ProcessState, error)
}

// RemoteProjectionEnableOptions 控制 Worker 级远程事件投影。
type RemoteProjectionEnableOptions struct {
	SuppressInitialIdleStateEvents *bool
	SkipInitialFlush               *bool
	FromSequenceNum                *int64
	TimeoutMs                      *float64 // TimeoutMs 是启用时等待控制响应的毫秒上限。
}

// RemoteProjectionCheckpoint 是关闭远程投影时返回的可恢复游标。
type RemoteProjectionCheckpoint struct {
	RemoteSessionID string `json:"remoteSessionId"`
	LastSequenceNum int64  `json:"lastSequenceNum"`
}

// -------------------------------------------------------------------------
// TS 适配层: src/types/options.ts  QueryMcpApi
// -------------------------------------------------------------------------
// MCP 外部结果类型由查询入口绑定，解除 internal/types → internal/mcp → internal/types。
// 每个带 ctx 的方法均以它作为本次请求的取消入口。
// TS 的 McpRequestOptions 仅携带 signal，由首位 ctx 传入。
// CallTool 的 toolName、args 与 options._meta 合并到官方 MCP 参数。
// 同一资源的订阅请求可重叠等待回执，资源更新监听器可并发执行。
type QueryMcpApi interface {
	ListServers(ctx context.Context) (QueryMcpServerList, error)
	GetServer(ctx context.Context, serverID string) (McpServerDetail, error)
	CallTool(ctx context.Context, serverID string, params *mcp.CallToolParams) (*mcp.CallToolResult, error)
	ListResources(ctx context.Context, serverID string, cursor *string) (*mcp.ListResourcesResult, error)
	ReadResource(ctx context.Context, serverID, uri string) (*mcp.ReadResourceResult, error)
	SubscribeResource(ctx context.Context, serverID, uri string, listener func(McpResourceUpdatedEvent) error) (func() error, error)
	UnsubscribeResource(ctx context.Context, serverID, uri string) error
	OnServerUpdated(listener func(McpServerUpdatedEvent) error) func()
	ReconnectServer(ctx context.Context, serverID string) (*McpServerListing, error)
	ReloadServers(ctx context.Context, options *QueryMcpReloadOptions) (McpReloadResult, error)
	ConfigureServers(ctx context.Context, input McpConfigureServersInput) (McpConfigureServersResult, error)
	Auth(ctx context.Context, input McpAuthRequest) (McpAuthResult, error)
}

// -------------------------------------------------------------------------
// TS 适配层: src/types/options.ts  QueryMcpApi.listServers, QueryMcpApi.reloadServers
// -------------------------------------------------------------------------
// 具名结构承载 TS 的匿名参数和返回对象。
type QueryMcpServerList struct {
	Servers []McpServerListing `json:"servers"`
}

type QueryMcpReloadOptions struct {
	Plugins   *bool
	ServerIDs []string // ServerIDs 省略时全量刷新，指定时采用服务器返回的不透明 ID。
}

// -------------------------------------------------------------------------
// TS 适配层: src/types/options.ts  Query
// -------------------------------------------------------------------------
// Next 逐条交付 SDK 消息，流自然结束时返回 io.EOF。ctx 对各控制方法约束本次请求，
// 对 Next 约束本次读取，对 InitializationResult 约束等待。Close 等待查询资源释放。
// TS 的可选控制能力由独立接口表示，调用方可通过断言检查当前查询支持的能力。
type Query[McpAPI any] interface {
	Next(ctx context.Context) (SDKMessage, error)
	Throw(err error)
	SendHostAction(ctx context.Context, params HostActionParams) error
	Interrupt(ctx context.Context) (*SDKControlInterruptResponse, error)      // Interrupt 在 CLI 公告 interrupt_receipt_v1 时返回保留在队列的消息 UUID。
	CancelAsyncMessage(ctx context.Context, messageUUID string) (bool, error) // CancelAsyncMessage 只在 CLI 从队列移除消息时返回 true。
	StopTask(ctx context.Context, taskID string) error                        // StopTask 结束单个任务，主会话轮次继续。
	BackgroundTasks(ctx context.Context, toolUseID *string) (bool, error)     // BackgroundTasks 将指定执行或所有符合条件的前台执行移到后台。
	SetPermissionMode(ctx context.Context, mode PermissionMode) error
	SetModel(ctx context.Context, model *string) error
	SetProxy(ctx context.Context, proxy *string) error // SetProxy 可接收 http、https、socks5 或 socks 代理。nil 或空字符串清除代理。
	GenerateSessionTitle(ctx context.Context, description string, options *GenerateSessionTitleOptions) (*string, error)
	AddDirectories(ctx context.Context, directories []string) (SDKControlAddDirectoriesResponse, error) // AddDirectories 仅修改当前会话的工作区上下文。
	ApplyFlagSettings(ctx context.Context, settings Settings) error
	InitializationResult(ctx context.Context) (SDKControlInitializeResponse, error)
	SupportedCommands(ctx context.Context) ([]SlashCommand, error) // SupportedCommands 返回查询已知的最近完整命令快照。
	GetAvailableModels(ctx context.Context, options *GetAvailableModelsOptions) ([]ModelInfo, error)
	ListByokProviders(ctx context.Context) ([]BYOKProviderInfo, error)                    // ListByokProviders 在 CLI 禁用或不支持 BYOK 时返回 nil。
	ValidateByokModel(ctx context.Context, input BYOKModelValidationInput) (*bool, error) // ValidateByokModel 在 CLI 不支持时返回 nil。
	ListByokConfigs(ctx context.Context, options *ListByokConfigsOptions) ([]ByokConfigInfo, error)
	CreateByokConfig(ctx context.Context, input CreateByokConfigInput) (ByokConfigReference, error)
	UpdateByokConfig(ctx context.Context, input UpdateByokConfigInput) error
	DeleteByokConfig(ctx context.Context, target DeleteByokConfigInput) error
	CheckByokConfig(ctx context.Context, input CheckByokConfigInput) (ByokConfigCheckResult, error)
	SupportedAgents(ctx context.Context) ([]AgentInfo, error)
	Mcp() McpAPI                                                    // Mcp 返回会话 MCP 入口。serverID 采用 session:<URL 编码的服务器名>。
	McpServerStatus(ctx context.Context) ([]McpServerStatus, error) // Deprecated: 使用 Mcp().ListServers。
	GetContextUsage(ctx context.Context) (SDKControlGetContextUsageResponse, error)
	GetUsageInfo(ctx context.Context) (*UsageInfo, error) // GetUsageInfo 在 CLI 未认证或不支持时返回 nil。
	ReloadSkills(ctx context.Context) (SDKControlReloadSkillsResponse, error)
	GetSkillsDialog(ctx context.Context) (SDKControlGetSkillsDialogResponse, error) // ctx 承接 TS 的 options.signal。
	ReloadPlugins(ctx context.Context, options *ReloadPluginsOptions) (SDKControlReloadPluginsResponse, error)
	ListPlugins(ctx context.Context) ([]PluginDetails, error)
	AccountInfo(ctx context.Context) (AccountInfo, error)
	RewindFiles(ctx context.Context, userMessageID string, options *RewindFilesOptions) (RewindFilesResult, error)
	Rewind(ctx context.Context, userMessageID string, options *RewindOptions) (RewindResult, error) // Rewind 成功后，替换输入应使用新 UUID 重新提交。
	SeedReadState(ctx context.Context, path string, mtime float64) error
	FlushMemory(ctx context.Context) error                                                                      // FlushMemory 等待待处理的 TurnComplete 记忆生成。
	FlushSkillEvolution(ctx context.Context) error                                                              // FlushSkillEvolution 等待待处理的技能审查。
	RefreshMemory(ctx context.Context) error                                                                    // RefreshMemory 重新读取已配置的记忆文件。
	McpAuthenticate(ctx context.Context, serverName string, redirectURI *string) (McpAuthenticateResult, error) // Deprecated: 使用 Mcp().Auth，首次 StreamInput 前完成。
	McpSubmitOAuthCallbackURL(ctx context.Context, serverName, callbackURL string) error                        // Deprecated: 使用 Mcp().Auth，首次 StreamInput 前完成。
	StreamInput(ctx context.Context, stream QueryUserMessages) error
	Close() error
}

// -------------------------------------------------------------------------
// TS 适配层: src/types/options.ts  Query.streamInput
// -------------------------------------------------------------------------
// QueryUserMessages 逐条提供 SDK 用户消息。ctx 约束本次读取，io.EOF 表示流已结束。
type QueryUserMessages interface {
	Next(ctx context.Context) (SDKUserMessage, error)
}

// -------------------------------------------------------------------------
// TS 适配层: src/types/options.ts  Query.setGoal
// -------------------------------------------------------------------------
// 具名结构承载 TS 的匿名 Goal 选项。
type SetGoalOptions struct {
	Objective     *string
	Status        *protocol.SDKGoalStatus
	CreditsBudget json.RawMessage // CreditsBudget 可缺省、为 null 或为数字。null 清除预算。
}

// QueryGoal 是本地 CLI 查询的 Goal 能力。设为 active 时，空闲会话启动 Goal 循环。
// SetGoalMaxTurns 修改后续 Goal 的上限，nil 恢复 CLI 默认值，-1 需要 unlimited 能力。
// ResumeGoal 恢复暂停或阻塞的 Goal，保留累计用量。读取不到 Goal 时返回 nil。
type QueryGoal interface {
	SetGoal(ctx context.Context, params SetGoalOptions) (*protocol.SDKGoalSnapshot, error)
	SetGoalMaxTurns(ctx context.Context, maxTurns *int) (int, error)
	ResumeGoal(ctx context.Context) (*protocol.SDKGoalSnapshot, error)
	GetGoal(ctx context.Context) (*protocol.SDKGoalSnapshot, error)
	ClearGoal(ctx context.Context) (bool, error)
}

// QueryPlanMode 是公告 plan_mode_v1 的本地查询能力，工具权限模式独立保留。
type QueryPlanMode interface {
	SetPlanMode(ctx context.Context, active bool) (protocol.SDKPlanModeSnapshot, error)
	GetPlanMode(ctx context.Context) (protocol.SDKPlanModeSnapshot, error)
}

// -------------------------------------------------------------------------
// TS 适配层: src/types/options.ts  Query.disableRemoteProjection
// -------------------------------------------------------------------------
// 具名结构承载可省略的超时选项。
type RemoteProjectionDisableOptions struct {
	TimeoutMs *float64 // TimeoutMs 是关闭时等待控制响应的毫秒上限。
}

// QueryRemoteProjection 由公告相应能力的本地 CLI 查询实现。
type QueryRemoteProjection interface {
	EnableRemoteProjection(ctx context.Context, remoteSessionID string, options *RemoteProjectionEnableOptions) error
	DisableRemoteProjection(ctx context.Context, options *RemoteProjectionDisableOptions) (*RemoteProjectionCheckpoint, error)
}

// QuerySideQuestion 在主会话上下文上询问一次性问题，主轮次继续运行。
type QuerySideQuestion interface {
	AskSideQuestion(ctx context.Context, question string, options *AskSideQuestionOptions) (*SideQuestionResult, error)
}

// -------------------------------------------------------------------------
// TS 适配层: src/types/options.ts  Query
// -------------------------------------------------------------------------
// 具名结构承载 TS 的匿名选项和结果，根包公开相应别名。
type GenerateSessionTitleOptions struct {
	Persist             *bool   // Persist 由 CLI 解释。当前 headless 路径仅生成并返回标题。
	SourceUserMessageID *string // SourceUserMessageID 是用于匹配业务归属的用户消息 UUID。
	CustomContext       map[string]string
}

type GetAvailableModelsOptions struct {
	FetchStrategy  *string // FetchStrategy 可为 live 或 cache。
	UID            *string
	OuterProviders []string // OuterProviders 指定附加到常规模型列表的外部提供方。
}

type ListByokConfigsOptions struct {
	UID string // UID 指定只读查询身份。整个选项缺省时沿用原管理通道。
}

type ReloadPluginsOptions struct {
	PluginIDs []string // PluginIDs 省略时全量刷新。
}

type RewindFilesOptions struct {
	DryRun *bool
}

type RewindOptions struct {
	Scope  *RewindScope
	DryRun *bool
}

type McpAuthenticateResult struct {
	AuthURL            *string `json:"authUrl,omitempty"`
	RequiresUserAction bool    `json:"requiresUserAction"` // RequiresUserAction 为 false 时通过缓存凭证静默续期。
}

// InternalQuery 包含仅供 SDK 及测试调用的旧 MCP 控制接口。
type InternalQuery[McpAPI any] interface {
	Query[McpAPI]
	SetMcpServers(ctx context.Context, servers map[string]McpServerConfig) (McpSetServersResult, error)
	ToggleMcpServer(ctx context.Context, serverName string, enabled bool) error
	ReconnectMcpServer(ctx context.Context, serverName string) error
	McpClearAuth(ctx context.Context, serverName string) error
	InjectMcpToken(ctx context.Context, serverName string, token OAuthToken) error
}
