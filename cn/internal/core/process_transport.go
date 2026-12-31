package core

import (
	"context"

	"github.com/QoderAI/qoder-agent-sdk-go/cn/internal/types"
	"github.com/QoderAI/qoder-agent-sdk-go/cn/protocol"
)

// -------------------------------------------------------------------------
// TS 适配层: src/core/process-transport.ts  ToolsOption
// -------------------------------------------------------------------------
// ToolsOption 在工具名列表和内置 qodercli 预设中二选一。
type ToolsOption interface {
	isToolsOption()
}

type ToolNames []string
type PresetTools struct{}

func (ToolNames) isToolsOption()   {}
func (PresetTools) isToolsOption() {}

func (PresetTools) MarshalJSON() ([]byte, error) {
	return []byte(`{"type":"preset","preset":"qodercli"}`), nil
}

// -------------------------------------------------------------------------
// TS 适配层: src/core/process-transport.ts  ProcessTransportOptions.settings
// -------------------------------------------------------------------------
// ProcessTransportSettings 可接收字符串或配置对象。
type ProcessTransportSettings interface {
	isProcessTransportSettings()
}

type SettingsString string
type SettingsObject map[string]any

func (SettingsString) isProcessTransportSettings() {}
func (SettingsObject) isProcessTransportSettings() {}

// ProcessTransportOptions 配置进程传输与它创建的会话。
//
// VPCEndpoint 用于 CN 私有化部署，由 CLI 优先从 QODERCN_VPC_ENDPOINT 或 QODER_VPC_ENDPOINT 读取。
//
// ExtraArgs 原样传递 Options 中的 CLI 参数。nil 值生成 --name，
// 有值时生成 --name value。
//
// OnAuthExpired 在传输检测到认证失效时调用，每个会话最多调用一次。
// 例如 CLI 非零退出且 stderr 包含认证错误。
type ProcessTransportOptions struct {
	Business                     map[string]any
	PathToQoderCLIExecutable     *string            // PathToQoderCLIExecutable 可指向 CLI 原生二进制或脚本入口。
	Executable                   *string            // Executable 覆盖脚本入口的解释器，例如 node、bun 或 deno。
	ExecutableArgs               []string           // ExecutableArgs 放在脚本路径之前。
	CWD                          *string            // CWD 是子进程的工作目录。
	Env                          map[string]*string // Env 是子进程的自定义环境。省略时继承宿主进程。
	MaterializedSessionConfigDir *string            // MaterializedSessionConfigDir 是 SessionStore 具现化的 SDK 内部配置根目录。
	Proxy                        *string
	VPCEndpoint                  *string
	Stderr                       *string                   // Stderr 选择 stderr 的处理方式，可用值为 inherit、pipe 或 ignore。
	StderrHandler                func(string)              // StderrHandler 接收子进程的 stderr 数据。
	AbortController              context.Context           // AbortController 控制传输任务的取消。
	CloseGraceMs                 *float64                  // CloseGraceMs 是关闭 stdin 后等待子进程自行退出的宽限期，单位毫秒，默认 2000。
	Auth                         types.InternalAuthOptions // Auth 是 SDK 内部认证配置，用于为 CLI 准备一次性认证载荷。

	// 模型和诊断
	Model       *string
	Debug       *bool           // Debug 将 --debug 转发给 CLI。
	Diagnostics DiagnosticsSink // Diagnostics 接收 SDK 内部诊断，留在宿主侧。

	// 代理和会话
	Agent                *string
	SessionID            *string
	SessionOpenTimeoutMs *int
	Continue             *bool
	Resume               *string
	ResumeSessionAt      *string
	ResumeDropsTurn      *string
	ForkSession          *bool
	PersistSession       *bool

	// 限制和权限
	MaxTurns                        *int
	PermissionMode                  *types.PermissionMode
	AllowDangerouslySkipPermissions *bool
	PermissionPromptToolName        *string
	CanUseTool                      *bool // CanUseTool 记录调用方是否配置了 CanUseTool 回调。

	// 输出
	IncludePartialMessages *bool
	IncludeHookEvents      *bool
	SessionMirror          *bool // SessionMirror 请求 CLI 在提交转录后发送 SDK 内部镜像帧。

	// 工具
	AllowedTools    []string
	DisallowedTools []string
	Tools           ToolsOption
	ToolConfig      *protocol.ToolConfig
	Extensions      []string

	// MCP
	McpServers            map[string]types.McpServerConfigForProcessTransport
	McpClientCapabilities *types.McpClientCapabilities
	McpToolPolicies       map[string][]types.McpServerToolPolicy
	AllowedMcpServerNames []string
	StrictMcpConfig       *bool

	// 设置
	Settings                ProcessTransportSettings
	SecurityScan            *types.SecurityScanOptions
	SettingSources          []types.SettingSourceFromOptions
	AdditionalDirectories   []string
	Plugins                 []protocol.SdkPluginConfig
	EnableFileCheckpointing *bool
	ExtraArgs               map[string]*string
	SpawnQoderCLIProcess    func(types.SpawnOptions) (types.SpawnedProcess, error) // SpawnQoderCLIProcess 覆盖 CLI 进程的启动方式，并报告启动失败。
	OnAuthExpired           func()
}

// ProcessTransport 保留进程传输的公共形态。查询会通过进程级共享 daemon 执行。
type ProcessTransport struct{}

// -------------------------------------------------------------------------
// TS 适配层: src/core/process-transport.ts  ProcessTransport.default
// -------------------------------------------------------------------------
// 把 TS 类的默认静态实例映射为包级变量。
var DefaultProcessTransport = &ProcessTransport{}

// -------------------------------------------------------------------------
// TS 适配层: src/core/process-transport.ts  ProcessTransport
// -------------------------------------------------------------------------
// NewProcessTransport 对应没有参数的默认构造函数。
func NewProcessTransport() *ProcessTransport { return &ProcessTransport{} }

// Create 创建通过默认 daemon 执行的传输。认证配置缺失时返回错误。
func (p *ProcessTransport) Create(options ProcessTransportOptions) (Transport, error) {
	return createLegacyProviderTransport(options, "process", nil)
}
