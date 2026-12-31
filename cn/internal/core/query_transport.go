package core

import (
	"context"
	"errors"
	"strings"

	"github.com/QoderAI/qoder-agent-sdk-go/cn/internal/daemon"
	"github.com/QoderAI/qoder-agent-sdk-go/cn/protocol"
)

// DaemonQueryTransportOptions 配置 SDK 内部 daemon 会话传输。
type DaemonQueryTransportOptions struct {
	RuntimeLaunchOptions
	MaterializedSessionConfigDir *string // MaterializedSessionConfigDir 是外部 SessionStore 具现化时创建的配置根。
}

// QueryTransportCreateOptions 是自定义传输创建时接受的进程配置。
type QueryTransportCreateOptions = ProcessTransportOptions

type QueryTransportProviderOption = QueryTransportProvider[QueryTransportCreateOptions]

// -------------------------------------------------------------------------
// TS 适配层: src/core/query-transport.ts  createQueryTransport
// -------------------------------------------------------------------------
// error 承接 provider.create 的异常。
func CreateQueryTransport[T any](provider QueryTransportProvider[T], options T) (Transport, error) {
	return provider.Create(options)
}

// -------------------------------------------------------------------------
// TS 适配层: src/daemon/legacy-transport-compat.ts  createLegacyDaemonTransport
// -------------------------------------------------------------------------
// Go 将第二个 launch 参数依次展开为 mode、workerPath。daemon 负责派生启动配置，
// core 调用默认 daemon 启动入口，避免 daemon 反向导入 core。
// 回调 spawnQoderCLIProcess 随自定义提供方的创建选项传递。
func createLegacyProviderTransport(options ProcessTransportOptions, mode string, workerPath *string) (Transport, error) {
	launch, err := daemon.LegacyDaemonOptions(daemon.StartDaemonOptions{
		Auth:                     options.Auth,
		PathToQoderCLIExecutable: options.PathToQoderCLIExecutable,
		Executable:               options.Executable,
		ExecutableArgs:           options.ExecutableArgs,
		Proxy:                    options.Proxy,
		VPCEndpoint:              options.VPCEndpoint,
		Env:                      options.Env,
		McpClientCapabilities:    options.McpClientCapabilities,
		Stderr:                   options.StderrHandler,
		Debug:                    options.Debug,
	}, mode, workerPath)
	if err != nil {
		return nil, err
	}
	return CreateQueryTransport(NewDaemonQueryTransportProvider(AcquireDefaultDaemon(launch)), options)
}

// -------------------------------------------------------------------------
// TS 适配层: src/daemon/start-daemon.ts  DaemonSessionTransportProvider.create
// -------------------------------------------------------------------------
// *daemon.DaemonSessionTransportProvider 的 Create 返回 daemon 自有的会话类型。
// core 在此适配启动配置和冻结的 Transport 返回值。
type daemonQueryTransportProvider struct {
	provider *daemon.DaemonSessionTransportProvider
}

func NewDaemonQueryTransportProvider(d daemon.Daemon) QueryTransportProviderOption {
	return &daemonQueryTransportProvider{provider: daemon.NewDaemonSessionTransportProvider(d)}
}

func (p *daemonQueryTransportProvider) Create(options ProcessTransportOptions) (Transport, error) {
	launchOptions := &daemonSessionLaunchOptions{}
	launchOptions.options = RuntimeLaunchOptions{
		Model:                           options.Model,
		Agent:                           options.Agent,
		Debug:                           options.Debug,
		SessionID:                       options.SessionID,
		Continue:                        options.Continue,
		Resume:                          options.Resume,
		ResumeSessionAt:                 options.ResumeSessionAt,
		ResumeDropsTurn:                 options.ResumeDropsTurn,
		ForkSession:                     options.ForkSession,
		PersistSession:                  options.PersistSession,
		MaxTurns:                        options.MaxTurns,
		PermissionMode:                  options.PermissionMode,
		AllowDangerouslySkipPermissions: options.AllowDangerouslySkipPermissions,
		PermissionPromptToolName:        options.PermissionPromptToolName,
		CanUseTool:                      options.CanUseTool,
		IncludePartialMessages:          options.IncludePartialMessages,
		IncludeHookEvents:               options.IncludeHookEvents,
		SessionMirror:                   options.SessionMirror,
		AllowedTools:                    options.AllowedTools,
		DisallowedTools:                 options.DisallowedTools,
		Tools:                           options.Tools,
		ToolConfig:                      options.ToolConfig,
		Extensions:                      options.Extensions,
		McpServers:                      options.McpServers,
		McpToolPolicies:                 options.McpToolPolicies,
		AllowedMcpServerNames:           options.AllowedMcpServerNames,
		StrictMcpConfig:                 options.StrictMcpConfig,
		Settings:                        options.Settings,
		SecurityScan:                    options.SecurityScan,
		SettingSources:                  options.SettingSources,
		AdditionalDirectories:           options.AdditionalDirectories,
		Plugins:                         options.Plugins,
		EnableFileCheckpointing:         options.EnableFileCheckpointing,
		ExtraArgs:                       options.ExtraArgs,
	}
	t, err := p.provider.Create(daemon.DaemonSessionTransportOptions{
		SessionID:            options.SessionID,
		SessionOpenTimeoutMs: options.SessionOpenTimeoutMs,
		CWD:                  options.CWD,
		ConfigDir:            options.MaterializedSessionConfigDir,
		Business:             options.Business,
	}, launchOptions)
	if err != nil {
		return nil, publicDaemonError(err)
	}
	return &daemonQueryTransport{t}, nil
}

// -------------------------------------------------------------------------
// TS 适配层: src/daemon/start-daemon.ts  DaemonSessionTransportProvider.create
// -------------------------------------------------------------------------
// 此类型通过 BuildArgs 和 CleanupGeneratedSettings 隐式满足 daemon 的
// sessionLaunchOptionsBuilder，RuntimeLaunchOptionsBuilder 保留在 core。
type daemonSessionLaunchOptions struct{ runtimeLaunchOptionsBuilder }

func (b *daemonSessionLaunchOptions) BuildArgs(daemonEnv []string) ([]string, error) {
	// buildArgs 只读取 QODER_FEATURE_TASKS，保留首次命中的环境值。
	env := make(map[string]*string)
	for _, pair := range daemonEnv {
		if value, ok := strings.CutPrefix(pair, "QODER_FEATURE_TASKS="); ok {
			env["QODER_FEATURE_TASKS"] = &value
			break
		}
	}
	b.options.Env = env
	return b.buildArgs()
}

func (b *daemonSessionLaunchOptions) CleanupGeneratedSettings() {
	b.cleanupGeneratedSettings()
}

// -------------------------------------------------------------------------
// TS 适配层: src/core/transport.ts  Transport.readMessages
// -------------------------------------------------------------------------
// *daemon.DaemonSessionTransport 通过下列方法隐式满足使用方接口。ReadMessages
// 必须返回根包已公开的具名 StdoutMessages，由 core 包装 Next，避免 daemon → core。
type daemonTransport interface {
	Initialize(context.Context) error
	Write(string) error
	Close() error
	IsReady() bool
	Next(context.Context) (protocol.StdoutMessage, error)
	EndInput()
}

// daemonQueryTransport 内嵌底层传输，向 Go 调用方返回具名 StdoutMessages 和公开错误类型。
type daemonQueryTransport struct{ daemonTransport }

func (t *daemonQueryTransport) Initialize(ctx context.Context) error {
	return publicDaemonError(t.daemonTransport.Initialize(ctx))
}
func (t *daemonQueryTransport) Write(message string) error {
	return publicDaemonError(t.daemonTransport.Write(message))
}
func (t *daemonQueryTransport) Close() error {
	return publicDaemonError(t.daemonTransport.Close())
}
func (t *daemonQueryTransport) ReadMessages() StdoutMessages { return t }
func (t *daemonQueryTransport) Next(ctx context.Context) (protocol.StdoutMessage, error) {
	message, err := t.daemonTransport.Next(ctx)
	return message, publicDaemonError(err)
}

// -------------------------------------------------------------------------
// TS 适配层: src/core/errors.ts  QoderCliProcessError, FrameTooLargeError, ProtocolVersionMismatchError
// -------------------------------------------------------------------------
// 将 daemon 内部携带的退出、版本和帧限额信息恢复为根包公开的错误类型，
// 保留公开回调、同步等待、会话读写共同的 errors.As 语义。
func publicDaemonError(err error) error {
	if err == nil {
		return nil
	}
	var process *daemon.ProcessFailure
	if errors.As(err, &process) {
		return NewQoderCliProcessError(process.Message, &QoderCliProcessErrorOptions{
			ExitCode: process.ExitCode,
			Signal:   process.Signal,
			Stderr:   process.Stderr,
			Cause:    process.Cause,
		})
	}
	var version *daemon.VersionMismatch
	if errors.As(err, &version) {
		// daemon.initialize 协商 daemon 协议版本，区别于 system/init 的会话 wire 版本。
		return NewProtocolVersionMismatchError(version.CLIProtocolVersion, "2")
	}
	var frame *daemon.FrameLimit
	if errors.As(err, &frame) {
		return NewFrameTooLargeError(frame.Direction, frame.Limit, frame.ActualBytes, frame.Source, frame.InputMessageUUID)
	}
	return err
}

// managedDaemon 是 Go 的错误类型适配。内嵌的 Daemon 转发原接口方法，
// OnFailure 和 Stop 在对外返回时把底层失败转换为公开错误类型。
type managedDaemon struct{ daemon.Daemon }

func (d *managedDaemon) UnderlyingDaemon() daemon.Daemon { return d.Daemon }
func (d *managedDaemon) OnFailure(listener func(error)) func() {
	return d.Daemon.OnFailure(func(err error) { listener(publicDaemonError(err)) })
}
func (d *managedDaemon) Stop() error { return publicDaemonError(d.Daemon.Stop()) }
