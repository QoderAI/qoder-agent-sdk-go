package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf16"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	internal_mcp "github.com/QoderAI/qoder-agent-sdk-go/cn/internal/mcp"
	"github.com/QoderAI/qoder-agent-sdk-go/cn/internal/types"
	"github.com/QoderAI/qoder-agent-sdk-go/cn/internal/utils"
	"github.com/QoderAI/qoder-agent-sdk-go/cn/protocol"
)

const daemonStartupFlag = "--sdk"
const daemonCloseGrace = 2 * time.Second
const stderrTailMaxChars = 8192
const maxSessionTitleLength = 255

type DaemonState string

const (
	DaemonStateReady    DaemonState = "ready"
	DaemonStateStopping DaemonState = "stopping"
	DaemonStateStopped  DaemonState = "stopped"
	DaemonStateFailed   DaemonState = "failed"
)

type SessionRuntimeState string

const (
	SessionRuntimeStatePending  SessionRuntimeState = "pending"
	SessionRuntimeStateReady    SessionRuntimeState = "ready"
	SessionRuntimeStateInactive SessionRuntimeState = "inactive"
	SessionRuntimeStateFailed   SessionRuntimeState = "failed"
)

type DaemonSessionInfo struct {
	LocalSessionID string              `json:"localSessionId"`
	Title          string              `json:"title"`
	CWD            *string             `json:"cwd,omitempty"`
	State          SessionRuntimeState `json:"state"`
	CreatedAt      string              `json:"createdAt"`
	UpdatedAt      string              `json:"updatedAt"`
}

// StartDaemonOptions 设置 daemon 的启动、认证和诊断。
//
// Business 设置 daemon 的全局产品身份。不同产品使用不同 daemon。
//
// Auth 配置 daemon 账号面和其会话的凭证。可以留空，再通过 Daemon.Auth 提供。
// 握手仅校验凭证结构，首次需要认证的请求会按需登录。
//
// InitializeTimeoutMs 是 daemon.initialize 的握手预算，默认 120 秒。
// 基准 TS 的选项文档写作 30 秒，执行路径采用 DAEMON_INITIALIZE_TIMEOUT_MS 的 120 秒。
// 按需登录以及之后的令牌回调不受这个启动预算约束。
//
// HeartbeatTimeoutMs 是连续未收到任何入站字节的心跳超时，默认 120 秒，0 关闭。
// 仅在 CLI 协商出 daemon_keep_alive_v1 后生效。
//
// LaunchMode 默认为 process，直接启动 CLI。worker 使用 Node 运行 Worker 产物，
// 适用于不能运行 Bun 二进制的旧版 Windows。
//
// Proxy 在握手时设置进程级代理，作用于账号面和全部会话。
// 需要 daemon_proxy_v1，运行期间可以用 Daemon.SetProxy 切换。
//
// NoProxy 在握手时设置 NO_PROXY 和 no_proxy，空串清除绕过项。
// 需要 daemon_proxy_bypass_v1，运行期间可以用 Daemon.SetProxy 更改或恢复。
//
// VPCEndpoint 是 CN 私有化部署的 daemon 级地址。通过环境变量传给 CLI，
// 优先于 settings.json 的 vpcInstanceName，并由所有会话共享。
//
// Stderr 实时接收子进程完整的 stderr。回调失败不影响进程和采集。
// QoderCliProcessError.Stderr 保留的是事后可读的截断尾部。
type StartDaemonOptions struct {
	Business *struct {
		Product string
		Version *string
	}
	Auth                     types.InternalAuthOptions
	InitializeTimeoutMs      *int
	HeartbeatTimeoutMs       *int
	PathToQoderCLIExecutable *string
	LaunchMode               *string
	PathToQoderWorkerRuntime *string  // PathToQoderWorkerRuntime 覆盖 Worker 产物路径，默认使用随包或已安装的产物。
	Executable               *string  // Executable 覆盖脚本入口的解释器。直接运行原生 CLI 时此项无效。
	ExecutableArgs           []string // ExecutableArgs 在脚本路径前传给解释器。
	Proxy                    *string
	NoProxy                  *string
	VPCEndpoint              *string
	Env                      map[string]*string
	McpClientCapabilities    *types.McpClientCapabilities // McpClientCapabilities 在 MCP 预热前传入 daemon，由连接池和所有会话共享。
	Stderr                   func(string)
	Debug                    *bool   // Debug 开启 SDK 诊断日志，也可通过 QODER_AGENT_SDK_DEBUG 开启。
	DebugFile                *string // DebugFile 指定诊断日志文件，同时开启诊断并将日志从 stderr 回调转到文件。
}

// -------------------------------------------------------------------------
// TS 适配层: src/daemon/start-daemon.ts  Daemon
// -------------------------------------------------------------------------
// State 和 Mcp 用访问方法表示 TS 只读属性。RPC 的 ctx 向下传给该次请求，
// 可取消请求或约束等待时限。Stop 等待进程清理并报告停止失败。
//
// OnFailure 订阅连接或进程级失败，返回取消订阅函数。
//
// OnMcpServerUpdated 订阅 daemon_mcp_events_v1 的精简通知，返回取消订阅函数。
// 如需完整资料，可以通过 Mcp().GetServer 重新查询。
//
// ListSessions 按 cwd 列出会话。cwd 为 nil 时返回所有目录下的会话。
//
// RenameSession 重命名会话。对当前 daemon 打开的会话，省略 cwd 时沿用打开时的目录。
//
// DeleteSession 删除会话。cwd 的语义与 RenameSession 相同。
//
// SetProxy 更新所有会话共享的进程级代理。nil 或空字符串清除代理。
// 需要 daemon_proxy_v1。传入绕过名单时还需要 daemon_proxy_bypass_v1。
// 返回规范化后的代理地址，清除时返回 nil。
//
// GetProxy 返回当前代理。代理未设或 CLI 不支持该能力时返回 nil。
//
// GetNoProxy 返回 SDK 跟踪的当前绕过名单。名单未设或 CLI 不支持时返回 nil。
//
// Auth 显式触发按需登录。payload 为 nil 时使用已有凭证，否则替换凭证，
// 更新宿主令牌回调以及后续查询继承的认证。没有可用的本地登录可返回 false，
// 缺失配置或凭证被拒绝时返回 daemon RPC 错误。并发和重复登录共享同一过程。
//
// GetModels 查询 daemon 账号的模型目录。缓存路径可以在未认证时响应，
// 实时路径在需要时触发登录。账号面 RPC 的失败会传回宿主。
//
// SupportsCapability 查询初始化握手中协商的固定能力集。
//
// ValidatePlugins 在 daemon 进程内静态校验插件，无需打开会话或认证。
// 旧 CLI 缺少 daemon_validate_plugins_v1 时返回协议错误，宿主可回退到 Worker。
//
// Mcp 提供无需打开会话的管理接口。需要 daemon_mcp_v1，失败时返回带错误码的 RPC 错误。
//
// Stop 等待 daemon 停止。进程在终止宽限后仍未退出时返回错误。
type Daemon interface {
	State() DaemonState
	OnFailure(listener func(error)) func()
	OnMcpServerUpdated(listener func(types.DaemonMcpServerUpdatedEvent) error) func()
	ListSessions(ctx context.Context, cwd *string) ([]DaemonSessionInfo, error)
	RenameSession(ctx context.Context, localSessionID, title string, cwd *string) (DaemonSessionInfo, error)
	DeleteSession(ctx context.Context, localSessionID string, cwd *string) error
	SetProxy(ctx context.Context, proxy *string, options *SetProxyOptions) (*string, error)
	GetProxy() *string
	GetNoProxy() *string
	Auth(ctx context.Context, payload types.InternalAuthOptions) (bool, error)
	GetModels(ctx context.Context, options *DaemonGetModelsParams) ([]protocol.ModelInfo, error)
	GetByokConfig(ctx context.Context) ([]protocol.BYOKProviderInfo, error)
	ValidateByokModel(ctx context.Context, input DaemonValidateByokModelParams) (bool, error)
	ListByokConfigs(ctx context.Context) ([]protocol.ByokConfigInfo, error)
	CreateByokConfig(ctx context.Context, input protocol.CreateByokConfigInput) (protocol.ByokConfigReference, error)
	UpdateByokConfig(ctx context.Context, input protocol.UpdateByokConfigInput) error
	SetModelPreferences(ctx context.Context, input protocol.SetModelPreferencesInput) error
	DeleteByokConfig(ctx context.Context, target protocol.DeleteByokConfigInput) error
	CheckByokConfig(ctx context.Context, input protocol.CheckByokConfigInput) (protocol.ByokConfigCheckResult, error)
	ListPlugins(ctx context.Context) ([]types.PluginDetails, error)
	SupportsCapability(capability string) bool
	ValidatePlugins(ctx context.Context, paths []string, options *ValidatePluginsOptions) ([]types.PluginValidationReport, error)
	GetUsageInfo(ctx context.Context) (*protocol.UsageInfo, error)
	AccountInfo(ctx context.Context) (protocol.AccountInfo, error)
	Mcp() types.DaemonMcpApi
	Stop() error
}

// -------------------------------------------------------------------------
// TS 适配层: src/daemon/start-daemon.ts  Daemon.setProxy, Daemon.validatePlugins
// -------------------------------------------------------------------------
// 具名选项承载 TS 方法的匿名参数对象。
type SetProxyOptions struct {
	NoProxy json.RawMessage `json:"noProxy,omitempty"` // NoProxy 缺省时保留现有名单，JSON null 恢复 CLI 启动时继承的值，空字符串清除名单。
}

type ValidatePluginsOptions struct {
	ConfigDir *string // ConfigDir 是解析相对插件路径的基准目录。
}

// -------------------------------------------------------------------------
// TS 适配层: src/daemon/start-daemon.ts  prepareDaemonRuntimeLaunch, startDaemon
// -------------------------------------------------------------------------
// core.ProcessTransport → daemon.startDaemon → core.RuntimeLaunchOptionsBuilder 形成环。
// core 先解析 CLI 路径、工作线程产物和环境；daemon 负责子进程与握手。
// Diagnostics 只依赖 *core.SdkDiagnostics 所实现的 Record。
type PreparedDaemonLaunch struct {
	Command string
	Args    []string
	Env     []string

	// -------------------------------------------------------------------------
	// TS 适配层: src/daemon/start-daemon.ts  prepareDaemonRuntimeLaunch
	// -------------------------------------------------------------------------
	// Go 将进程工作目录、Worker 回退的准备接口和诊断接收方传给进程所有者。
	CWD          string
	Fallback     fallbackLaunchPreparation
	Diagnostics  interface{ Record(string, error) }
	AuthPayload  types.SDKAuthPayload
	AuthPayloads authPayloadBuilder
	Usage        usageNormalizer
	mode         string
	cliPath      string // 备用宿主动作复用已解析的运行时入口。
}

// -------------------------------------------------------------------------
// TS 适配层: src/daemon/start-daemon.ts  startDaemon
// -------------------------------------------------------------------------
// core.Worker 产物准备依赖 core，daemon 在 Process 启动失败后才调用该接口，
// 避免 daemon → core。core.workerDaemonLaunchPreparation 隐式实现这两个方法。
type fallbackLaunchPreparation interface {
	launchPreparation
	Available() bool
}

// -------------------------------------------------------------------------
// TS 适配层: src/daemon/start-daemon.ts  DaemonImpl.getUsageInfo
// -------------------------------------------------------------------------
// core.prepareDaemonLaunch → daemon.StartPreparedDaemon → core.usage-normalize 构成循环。
// core.UsageNormalizer 通过 Normalize 隐式实现此接口；准备描述把同一归一化交给 daemon。
type usageNormalizer interface {
	Normalize(json.RawMessage, json.RawMessage) *protocol.UsageInfo
}

// -------------------------------------------------------------------------
// TS 适配层: src/daemon/start-daemon.ts  startDaemon, DaemonImpl.auth
// -------------------------------------------------------------------------
// core → daemon → core.RuntimeLaunchOptionsBuilder 原有环由使用方接口解除。
// *core.runtimeLaunchOptionsBuilder 通过两个方法隐式实现。daemon 只需清理启动凭证，
// 或为重新认证生成新载荷，凭证解析和临时文件仍由 core 所有。
type authPayloadBuilder interface {
	BuildSDKAuthPayload(types.InternalAuthOptions) (types.SDKAuthPayload, error)
	CleanupAuthPayload()
}

// -------------------------------------------------------------------------
// TS 适配层: src/daemon/start-daemon.ts  startDaemon
// -------------------------------------------------------------------------
// ctx 约束启动和握手，options 为 TS 启动选项；末尾的 launch 由 core 解析，
// 使 daemon 能启动进程而无需反向导入 core。成功后进程由 Stop 回收。
func StartPreparedDaemon(ctx context.Context, options StartDaemonOptions, launch PreparedDaemonLaunch) (Daemon, error) {
	if launch.AuthPayloads != nil {
		defer launch.AuthPayloads.CleanupAuthPayload()
	}
	if err := ValidateStartDaemonTimeouts(options); err != nil {
		return nil, err
	}
	if err := context.Cause(ctx); err != nil {
		return nil, err
	}
	diagnostics := launch.Diagnostics
	if options.NoProxy != nil {
		trimmed := strings.Trim(*options.NoProxy, utils.ECMAScriptWhitespace)
		options.NoProxy = &trimmed
	}
	launchEnvironment := func(env []string) []string {
		if options.NoProxy != nil {
			// Go 的进程环境以末次出现的同名值为准；Windows 环境变量名不区分大小写。
			if env == nil {
				env = os.Environ()
			}
			return append(slices.Clone(env), "NO_PROXY="+*options.NoProxy, "no_proxy="+*options.NoProxy)
		}
		return env
	}
	spawn := func(invocation PreparedDaemonLaunch) (*daemonProcessController, error) {
		if diagnostics != nil {
			mode := invocation.mode
			if mode == "" {
				mode = "process"
			}
			// 解释器参数由宿主提供，诊断只记录参数数目。
			diagnostics.Record(fmt.Sprintf("[DaemonLaunch] mode=%s command=%q argCount=%d", mode, invocation.Command, len(invocation.Args)), nil)
		}
		return spawnDaemon(invocation, options.Stderr)
	}
	launch.Env = launchEnvironment(launch.Env)
	controller, err := spawn(launch)
	if err != nil && isBinaryLaunchError(err) && launch.Fallback != nil && launch.Fallback.Available() {
		if diagnostics != nil {
			diagnostics.Record("[DaemonLaunch] process spawn failed; falling back to worker runtime", err)
		}
		worker, prepareErr := launch.Fallback.Prepare()
		if prepareErr != nil {
			return nil, prepareErr
		}
		worker.Env = launchEnvironment(worker.Env)
		controller, err = spawn(worker)
		launch.Env = worker.Env
		launch.cliPath = worker.cliPath
	}
	if err != nil {
		return nil, err
	}
	if diagnostics != nil {
		diagnostics.Record(fmt.Sprintf("[Daemon] spawned pid=%d", controller.process.Process.Pid), nil)
	}
	connection := newDaemonConnection(controller.stdin, controller)
	connection.diagnostics = diagnostics
	if options.Auth != nil {
		connection.setRequestHandler(createDaemonAuthRequestHandler(options.Auth))
	}
	go func() {
		defer controller.stdout.Close()
		connection.readOutput(controller.stdout)
	}()
	go controller.observeExit(connection)
	started := time.Now()
	version := "0.0.0-development"
	for _, entry := range launch.Env {
		if value, ok := strings.CutPrefix(entry, "QODER_AGENT_SDK_VERSION="); ok {
			version = value
		}
	}
	if err := connection.initialize(ctx, version, options, launch.AuthPayload); err != nil {
		connection.fail(err)
		_ = controller.stdin.Close()
		_ = controller.stop()
		return nil, err
	}
	if diagnostics != nil {
		diagnostics.Record(fmt.Sprintf("[Daemon] initialized in %dms", time.Since(started).Milliseconds()), nil)
	}
	var proxy, noProxy *string
	if options.Proxy != nil {
		if connection.supportsCapability(DAEMON_PROXY_CAPABILITY) {
			proxy = trimDaemonProxy(options.Proxy)
		} else if diagnostics != nil {
			diagnostics.Record("[Daemon] proxy requested but "+DAEMON_PROXY_CAPABILITY+" is not supported by this CLI; the proxy was not applied to the daemon", nil)
		}
	}
	if options.NoProxy != nil {
		if !connection.supportsCapability(DAEMON_PROXY_BYPASS_CAPABILITY) {
			err := daemonProtocolError("daemon is missing required capability: " + DAEMON_PROXY_BYPASS_CAPABILITY)
			connection.fail(err)
			_ = controller.stdin.Close()
			_ = controller.stop()
			return nil, err
		}
		noProxy = trimDaemonProxy(options.NoProxy)
	}
	cliPath := options.PathToQoderCLIExecutable
	if launch.cliPath != "" {
		cliPath = &launch.cliPath
	}
	d := &daemonImpl{
		connection:        connection,
		processController: controller,
		env:               slices.Clone(launch.Env),
		hostActionLaunch: hostActionLaunch{
			proxy:   cloneString(options.Proxy),
			noProxy: cloneString(options.NoProxy),
			cliPath: cloneString(cliPath),
			env:     cloneEnvOverrides(options.Env),
		},
		auth:         options.Auth,
		proxy:        proxy,
		noProxy:      noProxy,
		authPayloads: launch.AuthPayloads,
		usage:        launch.Usage,
		proxyChanges: make(chan struct{}, 1),
		authChanges:  make(chan struct{}, 1),
	}
	d.resourceSubscriptions()
	registerDefaultDaemon(d)
	return d, nil
}

// -------------------------------------------------------------------------
// TS 适配层: src/daemon/start-daemon.ts  validateInitializeTimeout, validateHeartbeatTimeout
// -------------------------------------------------------------------------
// Go 的启动准备方在创建认证文件前运行同一组校验，保持 TS 的失败顺序。
func ValidateStartDaemonTimeouts(options StartDaemonOptions) error {
	if options.InitializeTimeoutMs != nil && *options.InitializeTimeoutMs <= 0 {
		return errors.New("initializeTimeoutMs must be a positive integer")
	}
	if options.HeartbeatTimeoutMs != nil && *options.HeartbeatTimeoutMs < 0 {
		return errors.New("heartbeatTimeoutMs must be a non-negative integer")
	}
	return nil
}

func requireServerID(serverID string) error {
	if serverID == "" {
		return errors.New("serverId must be a non-empty string")
	}
	return nil
}

type daemonImpl struct {
	currentState             DaemonState
	stopPromise              sync.Once // 与 stopErr 共同保存一次 Stop 的完成状态及结果。
	mcpResourceSubscriptions *internal_mcp.McpResourceSubscriptionRegistry[types.DaemonMcpResourceUpdatedEvent]
	connection               *daemonConnection
	processController        *daemonProcessController
	env                      []string

	// -------------------------------------------------------------------------
	// TS 适配层: src/daemon/start-daemon.ts  DaemonImpl, daemonRuntimes
	// -------------------------------------------------------------------------
	// Go 互斥保护状态，实例直接持有 TS WeakMap 中的会话启动配置、认证和代理。
	hostActionLaunch hostActionLaunch
	auth             types.InternalAuthOptions
	proxy            *string
	noProxy          *string

	// Go 专有的实现依赖与同步字段。
	initMcpResourceSubscriptions sync.Once
	authPayloads                 authPayloadBuilder
	usage                        usageNormalizer
	proxyChanges                 chan struct{}
	authChanges                  chan struct{}
	mu                           sync.Mutex
	stopErr                      error
}

type hostActionLaunch struct {
	proxy   *string
	noProxy *string
	cliPath *string
	env     map[string]*string
}

func (d *daemonImpl) State() DaemonState {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.currentState != "" {
		return d.currentState
	}
	d.connection.mu.Lock()
	defer d.connection.mu.Unlock()
	if d.connection.failure != nil {
		return DaemonStateFailed
	}
	return DaemonStateReady
}
func (d *daemonImpl) OnFailure(listener func(error)) func() { return d.connection.onFailure(listener) }

func (d *daemonImpl) OnMcpServerUpdated(listener func(types.DaemonMcpServerUpdatedEvent) error) func() {
	return d.connection.onMcpServerUpdated(listener)
}

func (d *daemonImpl) ListSessions(ctx context.Context, cwd *string) ([]DaemonSessionInfo, error) {
	if err := d.requireReady(); err != nil {
		return nil, err
	}
	sessions, err := d.connection.listSessions(ctx, cwd)
	if err != nil {
		return nil, err
	}
	result := make([]DaemonSessionInfo, len(sessions))
	for i, session := range sessions {
		result[i] = mapDaemonSessionInfo(session)
	}
	return result, nil
}

func (d *daemonImpl) RenameSession(ctx context.Context, localSessionID, title string, cwd *string) (DaemonSessionInfo, error) {
	if err := d.requireReady(); err != nil {
		return DaemonSessionInfo{}, err
	}
	if strings.Trim(localSessionID, utils.ECMAScriptWhitespace) == "" {
		return DaemonSessionInfo{}, errors.New("localSessionId must be a non-empty string")
	}
	normalizedTitle, err := normalizeSessionTitle(title)
	if err != nil {
		return DaemonSessionInfo{}, err
	}
	result, err := d.connection.renameSession(ctx, localSessionID, normalizedTitle, cwd)
	if err != nil {
		return DaemonSessionInfo{}, err
	}
	return mapDaemonSessionInfo(result.Session), nil
}

func (d *daemonImpl) DeleteSession(ctx context.Context, localSessionID string, cwd *string) error {
	if err := d.requireReady(); err != nil {
		return err
	}
	if strings.Trim(localSessionID, utils.ECMAScriptWhitespace) == "" {
		return errors.New("localSessionId must be a non-empty string")
	}
	return d.connection.deleteSession(ctx, localSessionID, cwd)
}

func (d *daemonImpl) SetProxy(ctx context.Context, proxy *string, options *SetProxyOptions) (*string, error) {
	// -------------------------------------------------------------------------
	// TS 适配层: src/daemon/start-daemon.ts  DaemonImpl.setProxy
	// -------------------------------------------------------------------------
	// 同一 daemon 的 Go 调用按一次 RPC 加缓存提交来串行化，等待发送时可以取消。
	select {
	case d.proxyChanges <- struct{}{}:
		defer func() { <-d.proxyChanges }()
	case <-ctx.Done():
		return nil, context.Cause(ctx)
	}
	if err := d.requireReady(); err != nil {
		return nil, err
	}
	var noProxy json.RawMessage
	if options != nil {
		noProxy = options.NoProxy
	}
	value, bypass, err := d.connection.setProxySettings(ctx, proxy, noProxy)
	if err != nil {
		return nil, err
	}
	d.mu.Lock()
	d.proxy = value
	d.hostActionLaunch.proxy = value
	if len(noProxy) > 0 {
		d.noProxy = bypass
		d.hostActionLaunch.noProxy = bypass
	}
	d.mu.Unlock()
	return cloneString(value), nil
}

func (d *daemonImpl) GetProxy() *string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return cloneString(d.proxy)
}

func (d *daemonImpl) GetNoProxy() *string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return cloneString(d.noProxy)
}

func (d *daemonImpl) Auth(ctx context.Context, payload types.InternalAuthOptions) (bool, error) {
	// -------------------------------------------------------------------------
	// TS 适配层: src/daemon/start-daemon.ts  DaemonImpl.auth
	// -------------------------------------------------------------------------
	// 多个 Go 调用共用 daemon 的令牌桥。一次认证 RPC 完成前保留其回调绑定，
	// 防止下一次认证替换前一个请求仍需使用的提供者。
	select {
	case d.authChanges <- struct{}{}:
		defer func() { <-d.authChanges }()
	case <-ctx.Done():
		return false, context.Cause(ctx)
	}
	if err := d.requireReady(); err != nil {
		return false, err
	}
	if err := context.Cause(ctx); err != nil {
		return false, err
	}
	var wirePayload types.SDKAuthPayload
	if payload != nil {
		var err error
		wirePayload, err = d.authPayloads.BuildSDKAuthPayload(payload)
		if err != nil {
			return false, err
		}
		// CLI 可在认证回复前请求令牌，必须先替换回调和后续查询使用的认证配置。
		d.mu.Lock()
		d.connection.setRequestHandler(createDaemonAuthRequestHandler(payload))
		d.auth = payload
		d.mu.Unlock()
	}
	return d.connection.authenticate(ctx, wirePayload)
}

func (d *daemonImpl) GetModels(ctx context.Context, options *DaemonGetModelsParams) ([]protocol.ModelInfo, error) {
	if err := d.requireReady(); err != nil {
		return nil, err
	}
	params := make(map[string]any)
	if options != nil {
		if options.FetchStrategy != nil && *options.FetchStrategy != "" {
			params["fetchStrategy"] = *options.FetchStrategy
		}
		if options.UID != nil && *options.UID != "" {
			params["uid"] = *options.UID
		}
		if options.OuterProviders != nil {
			providers := *options.OuterProviders
			if providers == nil {
				providers = []string{}
			}
			params["outerProviders"] = providers
		}
	}
	result, err := d.connection.query(ctx, "get_models", params)
	if err != nil {
		return nil, err
	}
	return result.(daemonGetModelsResult).Models, nil
}

func (d *daemonImpl) GetByokConfig(ctx context.Context) ([]protocol.BYOKProviderInfo, error) {
	if err := d.requireReady(); err != nil {
		return nil, err
	}
	result, err := d.connection.query(ctx, "get_byok_config", nil)
	if err != nil {
		return nil, err
	}
	return result.(daemonGetByokConfigResult).Providers, nil
}

func (d *daemonImpl) ValidateByokModel(ctx context.Context, input DaemonValidateByokModelParams) (bool, error) {
	if err := d.requireReady(); err != nil {
		return false, err
	}
	params := map[string]any{
		"provider": input.Provider,
		"model":    input.Model,
		"api_key":  input.APIKey,
	}
	if input.URL != nil {
		params["url"] = *input.URL
	}
	if input.Style != nil {
		params["style"] = *input.Style
	}
	if input.ModelType != nil {
		params["model_type"] = *input.ModelType
	}
	if input.ProviderType != nil {
		params["provider_type"] = *input.ProviderType
	}
	result, err := d.connection.query(ctx, "validate_byok_model", params)
	if err != nil {
		return false, err
	}
	return result.(daemonValidateByokModelResult).Success, nil
}

func (d *daemonImpl) ListByokConfigs(ctx context.Context) ([]protocol.ByokConfigInfo, error) {
	if err := d.requireReady(); err != nil {
		return nil, err
	}
	result, err := d.connection.query(ctx, "list_byok_configs", nil)
	if err != nil {
		return nil, err
	}
	return result.(daemonListByokConfigsResult).Configs, nil
}

func (d *daemonImpl) CreateByokConfig(ctx context.Context, input protocol.CreateByokConfigInput) (protocol.ByokConfigReference, error) {
	if err := d.requireReady(); err != nil {
		return nil, err
	}
	params, err := daemonByokPayload("config", input)
	if err != nil {
		return nil, err
	}
	result, err := d.connection.query(ctx, "create_byok_config", params)
	if err != nil {
		return nil, err
	}
	return result.(daemonCreateByokConfigResult).Config, nil
}

func (d *daemonImpl) UpdateByokConfig(ctx context.Context, input protocol.UpdateByokConfigInput) error {
	if err := d.requireReady(); err != nil {
		return err
	}
	params, err := daemonByokPayload("config", input)
	if err != nil {
		return err
	}
	_, err = d.connection.query(ctx, "update_byok_config", params)
	return err
}

func (d *daemonImpl) SetModelPreferences(ctx context.Context, input protocol.SetModelPreferencesInput) error {
	if err := d.requireReady(); err != nil {
		return err
	}
	params, err := daemonByokPayload("config", input)
	if err != nil {
		return err
	}
	// -------------------------------------------------------------------------
	// TS 适配层: src/daemon/start-daemon.ts  DaemonImpl.setModelPreferences
	// -------------------------------------------------------------------------
	// 公开 maxTokens 以 RawMessage 保留缺省、null 与数值；float64 拒绝非有限数。
	var config struct {
		Preferences struct {
			MaxTokens *float64 `json:"maxTokens"`
		} `json:"preferences"`
	}
	if err := json.Unmarshal(params["config"].(json.RawMessage), &config); err != nil {
		return errors.New("preferences.maxTokens must be a finite number or null")
	}
	_, err = d.connection.query(ctx, "set_model_preferences", params)
	return err
}

func (d *daemonImpl) DeleteByokConfig(ctx context.Context, target protocol.DeleteByokConfigInput) error {
	if err := d.requireReady(); err != nil {
		return err
	}
	params, err := daemonByokPayload("target", target)
	if err != nil {
		return err
	}
	_, err = d.connection.query(ctx, "delete_byok_config", params)
	return err
}

func (d *daemonImpl) CheckByokConfig(ctx context.Context, input protocol.CheckByokConfigInput) (protocol.ByokConfigCheckResult, error) {
	if err := d.requireReady(); err != nil {
		return protocol.ByokConfigCheckResult{}, err
	}
	params, err := daemonByokPayload("config", input)
	if err != nil {
		return protocol.ByokConfigCheckResult{}, err
	}
	result, err := d.connection.query(ctx, "check_byok_config", params)
	if err != nil {
		return protocol.ByokConfigCheckResult{}, err
	}
	return result.(daemonCheckByokConfigResult).ByokConfigCheckResult, nil
}

// -------------------------------------------------------------------------
// TS 适配层: src/daemon/start-daemon.ts  DaemonImpl.createByokConfig, DaemonImpl.setModelPreferences
// -------------------------------------------------------------------------
// Go 联合可持有 nil 指针。构造请求前验证对象并编码一次，避免调用方数据错误关闭连接。
func daemonByokPayload(field string, input any) (map[string]any, error) {
	data, err := json.Marshal(input)
	if err != nil {
		return nil, err
	}
	if _, err := requireObject(data, field); err != nil {
		return nil, err
	}
	return map[string]any{field: json.RawMessage(data)}, nil
}

func (d *daemonImpl) ListPlugins(ctx context.Context) ([]types.PluginDetails, error) {
	if err := d.requireReady(); err != nil {
		return nil, err
	}
	result, err := d.connection.query(ctx, "list_plugins", nil)
	if err != nil {
		return nil, err
	}
	return result.(daemonListPluginsResult).Plugins, nil
}

func (d *daemonImpl) SupportsCapability(capability string) bool {
	return d.connection.supportsCapability(capability)
}

func (d *daemonImpl) ValidatePlugins(ctx context.Context, paths []string, options *ValidatePluginsOptions) ([]types.PluginValidationReport, error) {
	if err := d.requireReady(); err != nil {
		return nil, err
	}
	if len(paths) == 0 || slices.Contains(paths, "") {
		return nil, errors.New("paths must be a non-empty array of non-empty strings")
	}
	var configDir *string
	if options != nil {
		configDir = options.ConfigDir
	}
	return d.connection.validatePlugins(ctx, paths, configDir)
}

func (d *daemonImpl) GetUsageInfo(ctx context.Context) (*protocol.UsageInfo, error) {
	if err := d.requireReady(); err != nil {
		return nil, err
	}
	result, err := d.connection.query(ctx, "get_usage_info", nil)
	if err != nil {
		return nil, err
	}
	if d.usage == nil {
		return nil, errors.New("daemon usage normalizer is unavailable")
	}
	usage := result.(daemonGetUsageInfoResult)
	return d.usage.Normalize(usage.Usage, usage.Session), nil
}

func (d *daemonImpl) AccountInfo(ctx context.Context) (protocol.AccountInfo, error) {
	if err := d.requireReady(); err != nil {
		return protocol.AccountInfo{}, err
	}
	result, err := d.connection.query(ctx, "account_info", nil)
	if err != nil {
		return protocol.AccountInfo{}, err
	}
	return result.(daemonAccountInfoResult).Account, nil
}

// -------------------------------------------------------------------------
// TS 适配层: src/daemon/start-daemon.ts  DaemonImpl.mcp
// -------------------------------------------------------------------------
// Go 用具名接收者实现相同的方法集合。普通和延迟句柄共用实现，
// ctx 既取消该次请求，也取消在延迟句柄上的 daemon 初始化等待。
type daemonMcpAccess interface {
	await(context.Context) (*daemonImpl, error)
	OnMcpServerUpdated(func(types.DaemonMcpServerUpdatedEvent) error) func()
}

type daemonMcpApi struct{ daemon daemonMcpAccess }

func (d *daemonImpl) Mcp() types.DaemonMcpApi { return daemonMcpApi{daemon: d} }

func (d *daemonImpl) await(context.Context) (*daemonImpl, error) { return d, nil }

func (api daemonMcpApi) ready(ctx context.Context) (*daemonImpl, error) {
	d, err := api.daemon.await(ctx)
	if err != nil {
		return nil, err
	}
	return d, d.requireReady()
}

func (api daemonMcpApi) ListServers(ctx context.Context) (types.DaemonMcpServerList, error) {
	d, err := api.ready(ctx)
	if err != nil {
		return types.DaemonMcpServerList{}, err
	}
	result, err := d.connection.mcp(ctx, "mcp.list_servers", nil)
	if err != nil {
		return types.DaemonMcpServerList{}, err
	}
	return fromMcpServerListWire(result)
}

func (api daemonMcpApi) GetServer(ctx context.Context, serverID string) (types.DaemonMcpServerDetail, error) {
	d, err := api.ready(ctx)
	if err != nil {
		return types.DaemonMcpServerDetail{}, err
	}
	if err := requireServerID(serverID); err != nil {
		return types.DaemonMcpServerDetail{}, err
	}
	result, err := d.connection.mcp(ctx, "mcp.get_server", map[string]any{"server_id": serverID})
	if err != nil {
		return types.DaemonMcpServerDetail{}, err
	}
	return fromGetServerWire(result)
}

func (api daemonMcpApi) EditServers(ctx context.Context, input types.DaemonMcpEditInput) (types.DaemonMcpEditResult, error) {
	d, err := api.ready(ctx)
	if err != nil {
		return nil, err
	}
	params, err := toEditMcpParams(input)
	if err != nil {
		return nil, err
	}
	result, err := d.connection.mcp(ctx, "mcp.edit_servers", params)
	if err != nil {
		return nil, err
	}
	return fromEditResultWire(result)
}

func (api daemonMcpApi) ReconnectServer(ctx context.Context, serverID string) (types.DaemonMcpServer, error) {
	d, err := api.ready(ctx)
	if err != nil {
		return types.DaemonMcpServer{}, err
	}
	if err := requireServerID(serverID); err != nil {
		return types.DaemonMcpServer{}, err
	}
	result, err := d.connection.mcp(ctx, "mcp.reconnect_server", map[string]any{"server_id": serverID})
	if err != nil {
		return types.DaemonMcpServer{}, err
	}
	var server daemonMcpServerWire
	if err := decodeMcpWire(result["server"], &server); err != nil {
		return types.DaemonMcpServer{}, err
	}
	return fromMcpServerWire(server), nil
}

func (api daemonMcpApi) ReloadServers(ctx context.Context, options *types.DaemonMcpReloadOptions) (types.DaemonMcpReloadResult, error) {
	d, err := api.ready(ctx)
	if err != nil {
		return types.DaemonMcpReloadResult{}, err
	}
	var params map[string]any
	if options != nil && len(options.ServerIDs) != 0 {
		params = map[string]any{"server_ids": options.ServerIDs}
	}
	result, err := d.connection.mcp(ctx, "mcp.reload_servers", params)
	if err != nil {
		return types.DaemonMcpReloadResult{}, err
	}
	return fromReloadMcpServersWire(result)
}

// -------------------------------------------------------------------------
// TS 适配层: src/daemon/start-daemon.ts  DaemonImpl.mcp.callTool
// -------------------------------------------------------------------------
// ctx 对应请求的 options.signal。CallToolParams 承接 toolName、args 和 options._meta。
// SDK 允许 Arguments 使用任意 JSON 值，daemon 请求只接受对象。省略参数时发送空对象。
func (api daemonMcpApi) CallTool(ctx context.Context, serverID string, params *mcp.CallToolParams) (*mcp.CallToolResult, error) {
	d, err := api.ready(ctx)
	if err != nil {
		return nil, err
	}
	if params == nil {
		return nil, errors.New("call tool params are required")
	}
	if err := requireServerID(serverID); err != nil {
		return nil, err
	}
	args := params.Arguments
	if oldArgs, ok := args.(map[string]any); ok && oldArgs == nil {
		args = nil // 迁移前作为 args 传入的 nil map 也表示省略。
	}
	if args == nil {
		args = map[string]any{}
	}
	arguments, err := encodeDaemonJSON(args)
	if err != nil {
		return nil, err
	}
	if _, err := requireObject(arguments, "mcp.call_tool arguments"); err != nil {
		return nil, err
	}
	request := map[string]any{
		"server_id": serverID,
		"tool_name": params.Name,
		"arguments": json.RawMessage(arguments),
	}
	if params.Meta != nil {
		meta, err := encodeDaemonJSON(params.Meta)
		if err != nil {
			return nil, err
		}
		request["_meta"] = json.RawMessage(meta)
	}
	result, err := d.connection.mcp(ctx, "mcp.call_tool", request)
	if err != nil {
		return nil, err
	}
	return decodeMcpResult[mcp.CallToolResult](result["result"], "mcp.call_tool")
}

func (api daemonMcpApi) ListResources(ctx context.Context, serverID string, cursor *string) (*mcp.ListResourcesResult, error) {
	d, err := api.ready(ctx)
	if err != nil {
		return nil, err
	}
	if err := requireServerID(serverID); err != nil {
		return nil, err
	}
	params := map[string]any{"server_id": serverID}
	if cursor != nil {
		params["cursor"] = *cursor
	}
	result, err := d.connection.mcp(ctx, "mcp.list_resources", params)
	if err != nil {
		return nil, err
	}
	return decodeMcpResult[mcp.ListResourcesResult](result["result"], "mcp.list_resources")
}

func (api daemonMcpApi) ReadResource(ctx context.Context, serverID, uri string) (*mcp.ReadResourceResult, error) {
	d, err := api.ready(ctx)
	if err != nil {
		return nil, err
	}
	if err := requireServerID(serverID); err != nil {
		return nil, err
	}
	result, err := d.connection.mcp(ctx, "mcp.read_resource", map[string]any{"server_id": serverID, "uri": uri})
	if err != nil {
		return nil, err
	}
	return decodeMcpResult[mcp.ReadResourceResult](result["result"], "mcp.read_resource")
}

func (api daemonMcpApi) SubscribeResource(ctx context.Context, serverID, uri string, listener func(types.DaemonMcpResourceUpdatedEvent) error) (func() error, error) {
	d, err := api.ready(ctx)
	if err != nil {
		return nil, err
	}
	if err := requireServerID(serverID); err != nil {
		return nil, err
	}
	return d.resourceSubscriptions().Subscribe(ctx, serverID, uri, listener,
		func(requestCtx context.Context) (func() error, error) {
			return d.connection.beginMcpResourceRequest(requestCtx, "mcp.subscribe_resource", serverID, uri)
		},
		func() (func() error, error) {
			return d.connection.beginMcpResourceRequest(context.Background(), "mcp.unsubscribe_resource", serverID, uri)
		},
		func() bool { return d.State() == DaemonStateReady },
	)
}

func (api daemonMcpApi) UnsubscribeResource(ctx context.Context, serverID, uri string) error {
	d, err := api.ready(ctx)
	if err != nil {
		return err
	}
	if err := requireServerID(serverID); err != nil {
		return err
	}
	return d.resourceSubscriptions().UnsubscribeAll(ctx, serverID, uri, func(requestCtx context.Context) (func() error, error) {
		return d.connection.beginMcpResourceRequest(requestCtx, "mcp.unsubscribe_resource", serverID, uri)
	})
}

func (api daemonMcpApi) OnServerUpdated(listener func(types.DaemonMcpServerUpdatedEvent) error) func() {
	return api.daemon.OnMcpServerUpdated(listener)
}

func (api daemonMcpApi) Auth(ctx context.Context, input types.DaemonMcpAuthInput) (types.DaemonMcpAuthResult, error) {
	d, err := api.ready(ctx)
	if err != nil {
		return types.DaemonMcpAuthResult{}, err
	}
	params, err := toMcpAuthParams(input)
	if err != nil {
		return types.DaemonMcpAuthResult{}, err
	}
	result, err := d.connection.mcp(ctx, "mcp.auth", params)
	if err != nil {
		return types.DaemonMcpAuthResult{}, err
	}
	return fromMcpAuthResultWire(result)
}

// -------------------------------------------------------------------------
// TS 适配层: src/daemon/start-daemon.ts  DaemonImpl.constructor
// -------------------------------------------------------------------------
// Go 的注册表按实例初始化一次。连接失败、显式停止都释放本地资源订阅。
func (d *daemonImpl) resourceSubscriptions() *internal_mcp.McpResourceSubscriptionRegistry[types.DaemonMcpResourceUpdatedEvent] {
	d.initMcpResourceSubscriptions.Do(func() {
		registry := internal_mcp.NewMcpResourceSubscriptionRegistry[types.DaemonMcpResourceUpdatedEvent]("[Daemon]", d.connection.diagnostics)
		d.mcpResourceSubscriptions = registry
		d.connection.onMcpResourceUpdated(func(event types.DaemonMcpResourceUpdatedEvent) func() {
			return registry.SnapshotDispatch(event.ServerID, event.URI, event)
		})
		d.connection.onFailure(func(error) { registry.Clear() })
	})
	return d.mcpResourceSubscriptions
}

func (d *daemonImpl) Stop() error {
	d.stopPromise.Do(func() {
		failed := d.State() == DaemonStateFailed
		d.mu.Lock()
		if failed {
			d.currentState = DaemonStateFailed
		} else {
			d.currentState = DaemonStateStopping
		}
		d.mu.Unlock()
		d.resourceSubscriptions().Clear()
		d.connection.shutdown()
		d.stopErr = d.processController.stop()
		d.mu.Lock()
		if d.stopErr != nil {
			d.currentState = DaemonStateFailed
		} else if !failed {
			d.currentState = DaemonStateStopped
		}
		d.mu.Unlock()
	})
	return d.stopErr
}

func (d *daemonImpl) requireReady() error {
	if d.State() != DaemonStateReady {
		return errors.New("Daemon is not ready")
	}
	return nil
}

// -------------------------------------------------------------------------
// TS 适配层: src/daemon/start-daemon.ts  normalizeSessionTitle
// -------------------------------------------------------------------------
// 按 UTF-16 单元计量标题，连续 CR/LF 折叠为同一个空格。
func normalizeSessionTitle(title string) (string, error) {
	var normalized strings.Builder
	lineBreak := false
	for _, ch := range title {
		if ch == '\r' || ch == '\n' {
			if !lineBreak {
				normalized.WriteByte(' ')
			}
			lineBreak = true
			continue
		}
		lineBreak = false
		normalized.WriteRune(ch)
	}
	value := strings.Trim(normalized.String(), utils.ECMAScriptWhitespace)
	if value == "" {
		return "", errors.New("title must be a non-empty string")
	}
	if len(utf16.Encode([]rune(value))) > maxSessionTitleLength {
		return "", fmt.Errorf("title must be at most %d characters", maxSessionTitleLength)
	}
	return value, nil
}

func mapDaemonSessionInfo(session daemonSessionInfo) DaemonSessionInfo {
	return DaemonSessionInfo{
		LocalSessionID: session.LocalSessionID,
		Title:          session.Title,
		CWD:            session.CWD,
		State:          session.State,
		CreatedAt:      session.CreatedAt,
		UpdatedAt:      session.UpdatedAt,
	}
}

// 公开入口的外层适配仅将传输错误还原为 core 类型。
func unwrapDaemon(d Daemon) Daemon {
	if wrapper, ok := d.(interface{ UnderlyingDaemon() Daemon }); ok {
		return wrapper.UnderlyingDaemon()
	}
	return d
}

func GetDaemonAuth(d Daemon) (types.InternalAuthOptions, bool) {
	switch managed := unwrapDaemon(d).(type) {
	case *daemonImpl:
		managed.mu.Lock()
		defer managed.mu.Unlock()
		return managed.auth, true
	case *lazyDaemon:
		select {
		case <-managed.initialization.Done():
			if real, err := managed.await(context.Background()); err == nil {
				return GetDaemonAuth(real)
			}
		default:
		}
		return managed.auth, true
	default:
		return nil, false
	}
}

// -------------------------------------------------------------------------
// TS 适配层: src/daemon/start-daemon.ts  getDaemonRuntime
// -------------------------------------------------------------------------
// 查询读取宿主动作的一次性启动配置，复制引用数据以隔离 Go 调用方的修改。
func DaemonHostActionLaunch(d Daemon) (proxy, noProxy, cliPath *string, env map[string]*string) {
	switch managed := unwrapDaemon(d).(type) {
	case *daemonImpl:
		managed.mu.Lock()
		defer managed.mu.Unlock()
		launch := managed.hostActionLaunch
		return cloneString(launch.proxy), cloneString(launch.noProxy), cloneString(launch.cliPath), cloneEnvOverrides(launch.env)
	case *lazyDaemon:
		select {
		case <-managed.initialization.Done():
			if real, err := managed.await(context.Background()); err == nil {
				_, _, cliPath, env = DaemonHostActionLaunch(real)
				return real.GetProxy(), real.GetNoProxy(), cliPath, env
			}
		default:
		}
		return managed.GetProxy(), nil, cloneString(managed.hostActionLaunch.cliPath), cloneEnvOverrides(managed.hostActionLaunch.env)
	default:
		return nil, nil, nil, nil
	}
}

func trimDaemonProxy(value *string) *string {
	if value == nil {
		return nil
	}
	trimmed := strings.Trim(*value, utils.ECMAScriptWhitespace)
	if trimmed == "" {
		return nil
	}
	return &trimmed
}

func cloneString(value *string) *string {
	if value == nil {
		return nil
	}
	copy := *value
	return &copy
}

func cloneEnvOverrides(env map[string]*string) map[string]*string {
	if env == nil {
		return nil
	}
	values := make(map[string]*string, len(env))
	for name, value := range env {
		values[name] = cloneString(value)
	}
	return values
}

func daemonEnvironment(d Daemon) []string {
	switch managed := unwrapDaemon(d).(type) {
	case *daemonImpl:
		return slices.Clone(managed.env)
	case *lazyDaemon:
		return slices.Clone(managed.env)
	}
	return nil
}

// -------------------------------------------------------------------------
// TS 适配层: src/daemon/start-daemon.ts  DaemonSessionTransportProvider.create
// -------------------------------------------------------------------------
// 解除 daemon → core.RuntimeLaunchOptionsBuilder → daemon 的依赖环。
// *core.daemonSessionLaunchOptions 隐式实现 BuildArgs 和 CleanupGeneratedSettings，
// 两个方法的签名均不依赖 core 的类型。BuildArgs 的 daemonEnv 对应 TS
// 构造 RuntimeLaunchOptionsBuilder 时覆盖的 env。
type sessionLaunchOptionsBuilder interface {
	BuildArgs(daemonEnv []string) ([]string, error)
	CleanupGeneratedSettings()
}

// -------------------------------------------------------------------------
// TS 适配层: src/daemon/start-daemon.ts  DaemonSessionTransportProvider
// -------------------------------------------------------------------------
// daemon 承接 TS 的 connection，以兼容尚在启动的默认 daemon。daemonEnv
// 在构造时从同一 daemon 取得，构造函数由一个参数接收两者。
type DaemonSessionTransportProvider struct {
	daemon    Daemon
	daemonEnv []string
}

func NewDaemonSessionTransportProvider(d Daemon) *DaemonSessionTransportProvider {
	return &DaemonSessionTransportProvider{daemon: d, daemonEnv: daemonEnvironment(d)}
}

// -------------------------------------------------------------------------
// TS 适配层: src/daemon/start-daemon.ts  DaemonSessionTransportProvider.create
// -------------------------------------------------------------------------
// options 保持在首位。launchOptions 承接 TS 在方法内构造的启动配置对象；
// 具体返回类型由 core 适配成冻结的 Transport 接口。
func (p *DaemonSessionTransportProvider) Create(options DaemonSessionTransportOptions, launchOptions sessionLaunchOptionsBuilder) (*DaemonSessionTransport, error) {
	workerArgs, err := launchOptions.BuildArgs(p.daemonEnv)
	if err != nil {
		launchOptions.CleanupGeneratedSettings()
		return nil, err
	}
	options.WorkerArgs = workerArgs
	options.Cleanup = launchOptions.CleanupGeneratedSettings
	transport, err := CreateSessionTransport(p.daemon, options)
	if err != nil {
		launchOptions.CleanupGeneratedSettings()
	}
	return transport, err
}

// -------------------------------------------------------------------------
// TS 适配层: src/daemon/start-daemon.ts  DaemonSessionTransportProvider.create
// -------------------------------------------------------------------------
// TS 适配层: src/daemon/daemon-session-transport.ts  DaemonSessionTransport.constructor
// -------------------------------------------------------------------------
// d 提供构造函数的 connection 或等待中的默认连接，options 紧随其后。
func CreateSessionTransport(d Daemon, options DaemonSessionTransportOptions) (*DaemonSessionTransport, error) {
	options.claim.sessionID = findDeclaredSessionID(options.WorkerArgs)
	if options.claim.sessionID == "" && options.SessionID != nil {
		options.claim.sessionID = *options.SessionID
	}
	s := &DaemonSessionTransport{pendingCommandUUIDs: make(map[string]bool), options: options}
	switch managed := unwrapDaemon(d).(type) {
	case *daemonImpl:
		s.connection = managed.connection
		ready, err := s.connection.claimSessionID(s.options.claim.sessionID)
		if err != nil {
			return nil, err
		}
		s.options.claim.ready = ready
	case *lazyDaemon:
		s.lazyDaemon = managed
	default:
		return nil, errors.New("The daemon is not managed by this SDK instance.")
	}
	return s, nil
}

func findDeclaredSessionID(args []string) string {
	fork := slices.Contains(args, "--fork-session")
	for i, arg := range args {
		if arg == "--session-id" || !fork && arg == "--resume" {
			if i+1 < len(args) {
				return args[i+1]
			}
			break
		}
	}
	for _, arg := range args {
		if id, ok := strings.CutPrefix(arg, "--session-id="); ok {
			return id
		}
	}
	return ""
}

// -------------------------------------------------------------------------
// TS 适配层: src/daemon/start-daemon.ts  isBinaryLaunchError
// -------------------------------------------------------------------------
// Windows 的 CreateProcess 使用 193（无效的可执行格式）或 216（不兼容的可执行文件）。
func isBinaryLaunchError(err error) bool {
	return errors.Is(err, syscall.ENOEXEC) || errors.Is(err, syscall.EACCES) ||
		(runtime.GOOS == "windows" && (errors.Is(err, syscall.Errno(193)) || errors.Is(err, syscall.Errno(216))))
}

// -------------------------------------------------------------------------
// TS 适配层: src/daemon/start-daemon.ts  prepareDaemonRuntimeLaunch
// -------------------------------------------------------------------------
// TS 选项在前；后续三个参数是 core 已解析的 CLI 路径、Worker 路径和子进程环境。
func PrepareDaemonRuntimeLaunch(options StartDaemonOptions, cliPath string, workerPath *string, runtimeEnv []string) PreparedDaemonLaunch {
	launch := PreparedDaemonLaunch{
		Command: cliPath,
		Args:    []string{daemonStartupFlag},
		Env:     slices.Clone(runtimeEnv),
		mode:    "process",
		cliPath: cliPath,
	}
	if workerPath != nil {
		launch.mode = "worker"
		cliPath = *workerPath
		launch.cliPath = cliPath
	} else {
		switch filepath.Ext(cliPath) {
		case ".js", ".mjs", ".tsx", ".ts", ".jsx":
		default:
			return launch
		}
	}
	launch.Command = "node"
	if options.Executable != nil {
		launch.Command = *options.Executable
	}
	launch.Args = append(slices.Clone(options.ExecutableArgs), cliPath, daemonStartupFlag)
	return launch
}

type daemonProcessController struct {
	stderrTail string
	exited     chan struct{}
	closed     chan struct{} // stderr 排空后关闭，和 exited 一起提供进程退出诊断。
	process    *exec.Cmd

	// -------------------------------------------------------------------------
	// TS 适配层: src/daemon/start-daemon.ts  DaemonProcessController
	// -------------------------------------------------------------------------
	// Go 单独持有已接好的三条管道；stderrMu 保护诊断尾部，stopOnce 串行回收进程。
	stdin          io.WriteCloser
	stdout, stderr *os.File
	stderrMu       sync.Mutex
	stopOnce       sync.Once
	stopErr        error
}

// -------------------------------------------------------------------------
// TS 适配层: src/daemon/start-daemon.ts  DaemonProcessController.spawn
// -------------------------------------------------------------------------
// launch 合并 TS options 的 command、args 和 env；最后的 stderrHandler 接收 stderr 文本。
func spawnDaemon(launch PreparedDaemonLaunch, stderrHandler func(string)) (*daemonProcessController, error) {
	executable, err := launchExecutable(launch)
	if err != nil {
		return nil, &ProcessFailure{Message: "Failed to spawn Qoder CLI daemon: " + err.Error(), Cause: err}
	}
	cmd := exec.Command(executable, launch.Args...)
	cmd.Dir, cmd.Env = launch.CWD, launch.Env
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, outWriter, err := os.Pipe()
	if err != nil {
		stdin.Close()
		return nil, err
	}
	stderr, errWriter, err := os.Pipe()
	if err != nil {
		stdin.Close()
		stdout.Close()
		outWriter.Close()
		return nil, err
	}
	cmd.Stdout, cmd.Stderr = outWriter, errWriter
	err = cmd.Start()
	outWriter.Close()
	errWriter.Close()
	if err != nil {
		stdin.Close()
		stdout.Close()
		stderr.Close()
		return nil, &ProcessFailure{Message: "Failed to spawn Qoder CLI daemon: " + err.Error(), Cause: err}
	}
	p := &daemonProcessController{
		exited:  make(chan struct{}),
		closed:  make(chan struct{}),
		process: cmd,
		stdin:   stdin,
		stdout:  stdout,
		stderr:  stderr,
	}
	go func() {
		defer close(p.closed)
		defer stderr.Close()
		buffer := make([]byte, 8192)
		for {
			n, err := stderr.Read(buffer)
			if n > 0 {
				chunk := string(buffer[:n])
				p.stderrMu.Lock()
				tail := []rune(p.stderrTail + chunk)
				p.stderrTail = string(tail[max(0, len(tail)-stderrTailMaxChars):])
				p.stderrMu.Unlock()
				if stderrHandler != nil {
					func() { defer func() { _ = recover() }(); stderrHandler(chunk) }()
				}
			}
			if err != nil {
				return
			}
		}
	}()
	go func() { _ = cmd.Wait(); close(p.exited) }()
	return p, nil
}

// -------------------------------------------------------------------------
// TS 适配层: src/daemon/start-daemon.ts  DaemonProcessController.spawn
// -------------------------------------------------------------------------
// 与独立 CLI 命令共用 Node 的子进程 PATH 解析。
func launchExecutable(launch PreparedDaemonLaunch) (string, error) {
	return utils.ChildProcessExecutable(launch.Command, launch.CWD, launch.Env)
}

func (p *daemonProcessController) describeUnexpectedClose() error {
	const grace = 2 * time.Second
	expire := time.NewTimer(grace)
	defer expire.Stop()
	select {
	case <-p.exited:
	case <-expire.C:
		return nil
	}
	select {
	case <-p.closed:
	case <-expire.C:
	}
	state := p.process.ProcessState
	if state == nil {
		return nil
	}
	code := state.ExitCode()
	e := &ProcessFailure{Message: fmt.Sprintf("Qoder CLI daemon exited with code %d", code), ExitCode: &code}
	if status, ok := state.Sys().(syscall.WaitStatus); ok && status.Signaled() {
		signal := status.Signal()
		name := signal.String()
		switch signal {
		case syscall.SIGTERM:
			name = "SIGTERM"
		case syscall.SIGKILL:
			name = "SIGKILL"
		case syscall.SIGINT:
			name = "SIGINT"
		}
		e.ExitCode = nil
		e.Signal = &name
		e.Message = "Qoder CLI daemon terminated by signal " + name
	}
	p.stderrMu.Lock()
	tail := strings.TrimSpace(p.stderrTail)
	p.stderrMu.Unlock()
	if tail != "" {
		e.Stderr = &tail
		e.Message += "\ndaemon stderr:\n" + tail
	}
	return e
}

func (p *daemonProcessController) observeExit(c *daemonConnection) {
	<-p.exited
	// stdout 中可能仍有已写完的回复。先让唯一读循环处理到 EOF；继承管道的后代也不能无限延期。
	select {
	case <-c.done:
		return
	case <-time.After(2 * time.Second):
	}
	c.mu.Lock()
	stopping := c.stopping
	c.mu.Unlock()
	if !stopping {
		if err := p.describeUnexpectedClose(); err != nil {
			c.fail(err)
		}
	}
	_ = p.stdout.Close()
}

func (p *daemonProcessController) stop() error {
	p.stopOnce.Do(func() {
		defer p.stdin.Close()
		defer p.stdout.Close()
		defer p.stderr.Close()
		select {
		case <-p.exited:
			return
		case <-time.After(daemonCloseGrace):
		}
		if runtime.GOOS == "windows" {
			_ = p.process.Process.Kill()
		} else {
			_ = p.process.Process.Signal(syscall.SIGTERM)
		}
		select {
		case <-p.exited:
			return
		case <-time.After(daemonCloseGrace):
		}
		_ = p.process.Process.Kill()
		select {
		case <-p.exited:
		case <-time.After(daemonCloseGrace):
			p.stopErr = errors.New("Qoder CLI daemon process did not exit after SIGKILL grace")
		}
	})
	return p.stopErr
}

// -------------------------------------------------------------------------
// TS 适配层: src/daemon/start-daemon.ts  defaultDaemonDiagnosticsFile
// -------------------------------------------------------------------------
// debug 对应 TS 选项对象的唯一字段 options.debug。
// core 传入 TS getConfigDir() 所用的品牌目录配置，避免 core → daemon → core 的循环依赖。
func DefaultDaemonDiagnosticsFile(debug *bool, configDir, cliHome, configDirName string) string {
	if debug != nil && *debug {
		return ""
	}
	if configDir == "" {
		if cliHome == "" {
			var err error
			cliHome, err = os.UserHomeDir()
			if err != nil {
				return ""
			}
		}
		configDir = filepath.Join(cliHome, configDirName)
	}
	return filepath.Join(configDir, "logs", fmt.Sprintf("sdk-daemon-%d-%d.log", os.Getpid(), time.Now().UnixMilli()))
}
