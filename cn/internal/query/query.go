package query

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"os"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/QoderAI/qoder-agent-sdk-go/cn/internal/cloud_agent"
	"github.com/QoderAI/qoder-agent-sdk-go/cn/internal/core"
	"github.com/QoderAI/qoder-agent-sdk-go/cn/internal/daemon"
	"github.com/QoderAI/qoder-agent-sdk-go/cn/internal/feedback"
	internal_mcp "github.com/QoderAI/qoder-agent-sdk-go/cn/internal/mcp"
	"github.com/QoderAI/qoder-agent-sdk-go/cn/internal/memory"
	"github.com/QoderAI/qoder-agent-sdk-go/cn/internal/session"
	"github.com/QoderAI/qoder-agent-sdk-go/cn/internal/skill_evolution"
	"github.com/QoderAI/qoder-agent-sdk-go/cn/internal/types"
	"github.com/QoderAI/qoder-agent-sdk-go/cn/protocol"
)

// -------------------------------------------------------------------------
// TS 适配层: src/query/query.ts  query
// -------------------------------------------------------------------------
// QueryParams 承载 TS 查询入口的匿名参数对象。
type QueryParams struct {
	Prompt  Prompt  // Prompt 为单轮查询提供文本，或为多轮查询提供异步用户消息流。
	Options Options // Options 配置查询会话，零值表示省略。
}

// -------------------------------------------------------------------------
// TS 适配层: src/query/query.ts  query
// -------------------------------------------------------------------------
// 查询入口在这里绑定 src/types/options.ts 的泛型依赖，避免运行时传输、daemon、MCP 和存储包循环。
type Options = types.Options[daemon.Daemon, core.QueryTransportProviderOption, core.ToolsOption, session.SessionStore, session.SessionStoreFlush]
type QueryMcpApi = types.QueryMcpApi
type QueryHandle = types.Query[QueryMcpApi]

// -------------------------------------------------------------------------
// TS 适配层: src/query/query.ts  query.params.prompt
// -------------------------------------------------------------------------
// Prompt 用具名分支表示 string 和 AsyncIterable<SDKUserMessage>。
type Prompt interface {
	isPrompt()
}

// TextPrompt 是单轮查询的文本提示词，可以为空字符串。
type TextPrompt string

func (TextPrompt) isPrompt() {}

// StreamPrompt 为多轮查询提供用户消息流。
type StreamPrompt struct {
	Messages UserMessages
}

func (StreamPrompt) isPrompt() {}

type UserMessages = types.QueryUserMessages

// -------------------------------------------------------------------------
// TS 适配层: src/query/query.ts  AuthNotConfiguredError
// -------------------------------------------------------------------------
// Go 调用方通过 Code 获取稳定的错误码，Error 返回错误文案。
type authNotConfiguredError struct{}

func (*authNotConfiguredError) Code() string { return "auth_not_configured" }

func (*authNotConfiguredError) Error() string {
	return "The auth option is required when calling query(); configure options.auth so the SDK can create an auth payload file before spawning qodercli."
}

// -------------------------------------------------------------------------
// TS 适配层: src/query/query.ts  QueryRoute
// -------------------------------------------------------------------------
// 各路由均保存 transportProvider。Go 在 query 中按路由构造 hostActionLaunch 对应的宿主动作参数。
type queryRoute struct {
	daemon            daemon.Daemon
	legacyTransport   bool
	transportProvider core.QueryTransportProviderOption
}

func resolveQueryRoute(options Options, auth types.InternalAuthOptions) (queryRoute, error) {
	if specified := options.Daemon; specified != nil {
		return queryRoute{daemon: specified, transportProvider: core.NewDaemonQueryTransportProvider(specified)}, nil
	}
	// -------------------------------------------------------------------------
	// TS 适配层: src/query/query.ts  resolveQueryRoute
	// -------------------------------------------------------------------------
	// 接口可以持有带类型的 nil 指针，识别内置提供方前先拒绝该值。
	if options.Transport != nil && isNil(options.Transport) {
		return queryRoute{}, errors.New("options.transport must implement QueryTransportProvider")
	}
	if options.Transport == nil {
		return acquireDefaultDaemonRoute(options, auth), nil
	}
	if isLegacyTransportSelection(options.Transport) {
		route := acquireDefaultDaemonRoute(options, auth)
		route.legacyTransport = true
		return route, nil
	}
	if options.Business != nil {
		return queryRoute{}, errors.New("options.business requires a daemon transport")
	}
	return queryRoute{transportProvider: options.Transport}, nil
}

func isLegacyTransportSelection(transport core.QueryTransportProviderOption) bool {
	switch transport.(type) {
	case *core.ProcessTransport, *core.WorkerTransport:
		return true
	default:
		return false
	}
}

func acquireDefaultDaemonRoute(options Options, auth types.InternalAuthOptions) queryRoute {
	d := core.AcquireDefaultDaemon(buildDefaultDaemonOptions(options, auth))
	return queryRoute{daemon: d, transportProvider: core.NewDaemonQueryTransportProvider(d)}
}

// -------------------------------------------------------------------------
// TS 适配层: src/query/query.ts  resolveImplicitLaunchMode, readWorkerRuntimePath
// -------------------------------------------------------------------------
// 使用 Go 提供方的类型和访问方法识别启动方式及 Worker 路径。
func resolveImplicitLaunchMode(options Options) (string, *string) {
	switch transport := options.Transport.(type) {
	case *core.WorkerTransport:
		return string(core.RuntimeTransportWorker), transport.GetPathToQoderWorkerRuntime()
	case *core.ProcessTransport:
		return string(core.RuntimeTransportProcess), nil
	default:
		return string(core.DEFAULT_RUNTIME_TRANSPORT), nil
	}
}

func buildDefaultDaemonOptions(options Options, auth types.InternalAuthOptions) daemon.StartDaemonOptions {
	mode, workerPath := resolveImplicitLaunchMode(options)
	return daemon.StartDaemonOptions{
		Auth:                     auth,
		PathToQoderCLIExecutable: options.PathToQoderCLIExecutable,
		LaunchMode:               &mode,
		PathToQoderWorkerRuntime: workerPath,
		Executable:               options.Executable,
		ExecutableArgs:           options.ExecutableArgs,
		Proxy:                    options.Proxy,
		VPCEndpoint:              options.VPCEndpoint,
		Env:                      options.Env,
		Stderr:                   options.Stderr,
		Debug:                    options.Debug,
		DebugFile:                options.DebugFile,
		McpClientCapabilities:    options.McpClientCapabilities,
	}
}

// -------------------------------------------------------------------------
// TS 适配层: src/query/query.ts  query
// -------------------------------------------------------------------------
// Query 创建并启动新会话，返回可迭代的 SDK 消息和会话控制句柄。
// 配置校验在返回前完成。ctx 对应 TS 查询的 abortController，控制会话生命周期。
func Query(ctx context.Context, params QueryParams) (QueryHandle, error) {
	sdkStartedAtMs := time.Now().UnixMilli()
	if err := validatePrompt(params.Prompt); err != nil {
		return nil, err
	}
	options := params.Options
	if err := validateSessionOpenTimeout(options.SessionOpenTimeoutMs); err != nil {
		return nil, err
	}
	business, err := daemon.SnapshotQueryBusiness(options.Business)
	if err != nil {
		return nil, err
	}
	canUseTool := options.CanUseTool != nil
	sessionTools, err := core.ResolveRuntimeTools(core.RuntimeLaunchOptions{
		Tools:                    options.Tools,
		Env:                      options.Env,
		AsyncUserInteraction:     options.AsyncUserInteraction,
		CanUseTool:               &canUseTool,
		PermissionPromptToolName: options.PermissionPromptToolName,
		DisallowedTools:          options.DisallowedTools,
	})
	if err != nil {
		return nil, err
	}
	daemonPermissionMode, err := normalizeDaemonPermissionMode(options.PermissionMode)
	if err != nil {
		return nil, err
	}
	auth := options.Auth
	if options.Daemon != nil {
		if err := validateDaemonQueryOptions(options); err != nil {
			return nil, err
		}
		var managed bool
		auth, managed = daemon.GetDaemonAuth(options.Daemon)
		if !managed {
			return nil, errors.New("options.daemon must be returned by startDaemon()")
		}
	}
	if canUseTool && options.PermissionPromptToolName != nil && *options.PermissionPromptToolName != "" {
		return nil, errors.New("canUseTool callback cannot be used with permissionPromptToolName. Please use one or the other.")
	}
	if options.GoalMaxTurns != nil {
		if err := assertValidGoalMaxTurns(*options.GoalMaxTurns); err != nil {
			return nil, err
		}
	}
	if isNil(auth) {
		return nil, &authNotConfiguredError{}
	}
	if options.HostActions != nil && auth.Type() == "serviceAccount" {
		return nil, errors.New("Host actions are not supported for Service Account authentication: Tracking requires a user signing context")
	}
	sessionStore := options.SessionStore
	if isNil(sessionStore) {
		sessionStore = nil
	}
	sessionMirror := sessionStore != nil
	sessionStoreFlush := session.SessionStoreFlushBatched
	requiresSessionStoreForkBarrier := sessionMirror && options.ForkSession != nil && *options.ForkSession
	if sessionMirror {
		if options.PersistSession != nil && !*options.PersistSession {
			return nil, fmt.Errorf("sessionStore cannot be used with persistSession: false -- the storage adapter requires local writes to mirror from. Use %s=/tmp for ephemeral local writes with external mirroring.", core.SDK_CONFIG_DIR_ENV)
		}
		if options.SessionStoreFlush != nil {
			sessionStoreFlush = *options.SessionStoreFlush
			if sessionStoreFlush != session.SessionStoreFlushBatched && sessionStoreFlush != session.SessionStoreFlushEager {
				return nil, errors.New("sessionStoreFlush must be \"batched\" or \"eager\".")
			}
		}
		if v := options.LoadTimeoutMs; v != nil && (math.IsNaN(*v) || math.IsInf(*v, 0) || *v <= 0) {
			return nil, errors.New("loadTimeoutMs must be a positive finite number.")
		}
		if options.ExperimentalCloudAgent != nil {
			return nil, errors.New("sessionStore is not supported by the experimental Cloud Agent runtime.")
		}
	}
	diagnostics := core.NewSdkDiagnostics(core.SdkDiagnosticsOptions{
		OnCloseDiagnostic: options.OnCloseDiagnostic,
		Debug:             options.Debug,
		DebugFile:         options.DebugFile,
		Stderr:            options.Stderr,
	})
	if options.Daemon != nil {
		diagnostics.Record("[DaemonRoute] explicit_daemon transport_overridden", nil)
	}
	if options.ExperimentalCloudAgent != nil {
		if err := cloud_agent.ValidateCloudAgentQueryOptions(options); err != nil {
			return nil, err
		}
		// -------------------------------------------------------------------------
		// TS 适配层: src/query/query.ts  query
		// -------------------------------------------------------------------------
		// 在入口复用文本提示词的单条消息流；Cloud Agent 只取用户内容。
		prompt, _ := promptInput(params.Prompt, sdkStartedAtMs)
		return cloud_agent.CreateCloudAgentQuery(ctx, cloud_agent.CreateCloudAgentQueryParams{
			Prompt:                 prompt,
			Auth:                   options.Auth,
			ExperimentalCloudAgent: options.ExperimentalCloudAgent,
			Env:                    options.Env,
			OnAuthExpired:          options.OnAuthExpired,
			Diagnostics:            diagnostics,
		})
	}
	route, err := resolveQueryRoute(options, auth)
	if err != nil {
		return nil, err
	}
	if route.legacyTransport {
		diagnostics.Record("[Transport] Process/Worker selection executes through the shared daemon", nil)
	}
	if route.daemon != nil && (options.SpawnQoderCLIProcess != nil || options.CloseGraceMs != nil) {
		diagnostics.Record("[Transport] spawnQoderCLIProcess/closeGraceMs are handled by the daemon and ignored", nil)
	}
	preparedMemory, err := memory.PrepareMemoryOptions(options.Memory)
	if err != nil {
		return nil, err
	}
	var preparedSkillEvolution types.PreparedSkillEvolutionOptions
	if options.Evolution != nil {
		preparedSkillEvolution, err = skill_evolution.PrepareSkillEvolutionOptions(options.Evolution.Skill)
		if err != nil {
			return nil, err
		}
	}
	var evolution *protocol.SerializableEvolutionConfig
	if preparedSkillEvolution.Config != nil {
		evolution = &protocol.SerializableEvolutionConfig{Skill: preparedSkillEvolution.Config}
	}
	var onAuthExpired func()
	if userCallback := options.OnAuthExpired; userCallback != nil {
		var once sync.Once
		onAuthExpired = func() {
			once.Do(func() {
				go func() {
					defer func() {
						if recovered := recover(); recovered != nil {
							diagnostics.Record("[query] onAuthExpired callback threw:", fmt.Errorf("%v", recovered))
						}
					}()
					userCallback()
				}()
			})
		}
	}
	sdkMcpServers := make(map[string]*mcp.Server)
	processMcpServers := make(map[string]types.McpServerConfigForProcessTransport)
	mcpToolPolicies := make(map[string][]types.McpServerToolPolicy)
	sdkMcpToolOverrides := make(map[string]map[string]protocol.McpToolRuntimeOverride)
	var sdkMcpPolicyExempts, sdkMcpDeferredServers []string
	// -------------------------------------------------------------------------
	// TS 适配层: src/query/query.ts  query
	// -------------------------------------------------------------------------
	// Go 的封闭配置联合区分进程和宿主实例，按名称排序以稳定公告顺序。
	for _, name := range slices.Sorted(maps.Keys(options.McpServers)) {
		config := options.McpServers[name]
		if isNil(config) {
			return nil, fmt.Errorf("MCP server %q requires a configuration", name)
		}
		var sdk types.McpSdkServerConfigWithInstance[*mcp.Server]
		switch config := config.(type) {
		case types.McpSdkServerConfigWithInstance[*mcp.Server]:
			sdk = config
		case *types.McpSdkServerConfigWithInstance[*mcp.Server]:
			sdk = *config
		case types.McpServerConfigForProcessTransport:
			processMcpServers[name] = config
			if policies := internal_mcp.McpProcessToolPolicies(config); policies != nil {
				mcpToolPolicies[name] = *policies
			}
			continue
		default:
			return nil, fmt.Errorf("MCP server %q requires an SDK MCP server instance", name)
		}
		if sdk.Instance == nil {
			return nil, fmt.Errorf("MCP server %q requires an SDK MCP server instance", name)
		}
		sdkMcpServers[name] = sdk.Instance
		if sdk.PolicyExempt != nil && *sdk.PolicyExempt {
			sdkMcpPolicyExempts = append(sdkMcpPolicyExempts, name)
		}
		if sdk.Deferred != nil && *sdk.Deferred {
			sdkMcpDeferredServers = append(sdkMcpDeferredServers, name)
		}
		if sdk.Tools != nil {
			mcpToolPolicies[name] = *sdk.Tools
			overrides, err := internal_mcp.CollectMcpToolOverrides(name, *sdk.Tools)
			if err != nil {
				return nil, err
			}
			if len(overrides) > 0 {
				sdkMcpToolOverrides[name] = overrides
			}
		}
	}
	fetchJobToken, fetchServiceAccountToken := queryAuthCallbacks(auth)

	settings, err := processTransportSettings(options.Settings, options.SecurityScan)
	if err != nil {
		return nil, err
	}
	stderrMode := "pipe"
	transportOptions := core.ProcessTransportOptions{
		Business:                        business,
		PathToQoderCLIExecutable:        options.PathToQoderCLIExecutable,
		Executable:                      options.Executable,
		ExecutableArgs:                  options.ExecutableArgs,
		CWD:                             options.CWD,
		Env:                             options.Env,
		Proxy:                           options.Proxy,
		VPCEndpoint:                     options.VPCEndpoint,
		Stderr:                          &stderrMode,
		StderrHandler:                   options.Stderr,
		AbortController:                 ctx,
		CloseGraceMs:                    options.CloseGraceMs,
		Auth:                            auth,
		Agent:                           options.Agent,
		Model:                           options.Model,
		Debug:                           options.Debug,
		Diagnostics:                     diagnostics,
		SessionID:                       options.SessionID,
		SessionOpenTimeoutMs:            options.SessionOpenTimeoutMs,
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
		CanUseTool:                      &canUseTool,
		IncludePartialMessages:          options.IncludePartialMessages,
		IncludeHookEvents:               options.IncludeHookEvents,
		SessionMirror:                   &sessionMirror,
		DisallowedTools:                 options.DisallowedTools,
		Tools:                           sessionTools,
		ToolConfig:                      options.ToolConfig,
		Extensions:                      options.Extensions,
		McpClientCapabilities:           options.McpClientCapabilities,
		AllowedMcpServerNames:           options.AllowedMcpServerNames,
		StrictMcpConfig:                 options.StrictMcpConfig,
		Settings:                        settings,
		SecurityScan:                    options.SecurityScan,
		SettingSources:                  options.SettingSources,
		AdditionalDirectories:           options.AdditionalDirectories,
		Plugins:                         options.Plugins,
		EnableFileCheckpointing:         options.EnableFileCheckpointing,
		ExtraArgs:                       options.ExtraArgs,
		SpawnQoderCLIProcess:            options.SpawnQoderCLIProcess,
		OnAuthExpired:                   onAuthExpired,
	}
	if len(processMcpServers) > 0 {
		transportOptions.McpServers = processMcpServers
	}
	if len(mcpToolPolicies) > 0 {
		transportOptions.McpToolPolicies = mcpToolPolicies
	}
	if len(options.AllowedTools) > 0 {
		transportOptions.AllowedTools = options.AllowedTools
	}
	// -------------------------------------------------------------------------
	// TS 适配层: src/query/query.ts  query
	// -------------------------------------------------------------------------
	// Go 的技能选择为封闭联合，显式空名单序列化为 []。
	var skills *[]string
	var skillTools []string
	switch choice := options.Skills.(type) {
	case types.SkillNames:
		names := append([]string{}, choice...)
		skills = &names
	case *types.SkillNames:
		if choice != nil {
			names := append([]string{}, (*choice)...)
			skills = &names
		}
	case types.AllSkills:
		skillTools = []string{"Skill"}
	case *types.AllSkills:
		if choice != nil {
			skillTools = []string{"Skill"}
		}
	}
	if skills != nil {
		for _, name := range *skills {
			skillTools = append(skillTools, "Skill("+name+")")
		}
	}
	if len(skillTools) > 0 {
		transportOptions.AllowedTools = slices.Clone(transportOptions.AllowedTools)
		existing := make(map[string]struct{}, len(transportOptions.AllowedTools))
		for _, tool := range transportOptions.AllowedTools {
			existing[tool] = struct{}{}
		}
		for _, tool := range skillTools {
			if _, ok := existing[tool]; !ok {
				transportOptions.AllowedTools = append(transportOptions.AllowedTools, tool)
			}
		}
	}
	// -------------------------------------------------------------------------
	// TS 适配层: src/query/query.ts  query
	// -------------------------------------------------------------------------
	// 恢复任务和宿主动作可并发执行，用原子指针公布物化前的宿主动作目录。
	var hostActionStorageDir atomic.Pointer[string]
	createTransport := func(opts core.ProcessTransportOptions) (core.Transport, error) {
		transport, err := core.CreateQueryTransport(route.transportProvider, opts)
		if err == nil && isNil(transport) {
			err = errors.New("query transport provider returned no transport")
		}
		return transport, err
	}
	var transport core.Transport
	requiresStoreResume := sessionMirror && (options.Resume != nil || options.Continue != nil && *options.Continue)
	if requiresStoreResume {
		transport = core.NewDeferredTransport(func(ctx context.Context) (core.Transport, func() error, error) {
			materialized, err := session.MaterializeSessionFromStore(ctx, session.MaterializeSessionOptions{
				Store:         sessionStore,
				CWD:           options.CWD,
				Resume:        options.Resume,
				Continue:      options.Continue,
				LoadTimeoutMs: options.LoadTimeoutMs,
				Env:           options.Env,
			})
			if err != nil {
				return nil, nil, err
			}
			opts := transportOptions
			no := false
			opts.Continue = &no
			if materialized == nil {
				// 外部存储未找到历史时禁止从本地选取最近会话，保留显式 resume。
				transport, err := createTransport(opts)
				return transport, nil, err
			}
			storageDir, err := feedback.ResolveHostActionStorageDir(options.Env)
			if err != nil {
				_ = materialized.Cleanup()
				return nil, nil, err
			}
			hostActionStorageDir.Store(&storageDir)
			opts.Env = queryEnvironment(transportOptions.Env)
			opts.Env[core.SDK_CONFIG_DIR_ENV] = &materialized.ConfigDir
			if options.HostActions != nil {
				opts.Env["QODERCLI_HOST_ACTION_STORAGE_DIR"] = &storageDir
			}
			opts.MaterializedSessionConfigDir = &materialized.ConfigDir
			opts.Resume = &materialized.SessionID
			if err := context.Cause(ctx); err != nil {
				_ = materialized.Cleanup()
				return nil, nil, err
			}
			transport, err := createTransport(opts)
			if err != nil {
				_ = materialized.Cleanup()
				return nil, nil, err
			}
			return transport, materialized.Cleanup, nil
		})
	} else {
		transport, err = createTransport(transportOptions)
		if err != nil {
			return nil, err
		}
	}
	messages, isSingleTurn := promptInput(params.Prompt, sdkStartedAtMs)
	systemPrompt, appendSystemPrompt := querySystemPrompt(options.SystemPrompt)
	planMode := options.PlanMode
	var daemonProxyProvider func() *string
	if route.daemon != nil {
		if planMode == nil {
			disabled := false
			planMode = &disabled
		}
		daemonProxyProvider = route.daemon.GetProxy
	}
	config := initConfig{
		sdkStartedAtMs:                 sdkStartedAtMs,
		extraHeaders:                   maps.Clone(options.ExtraHeaders),
		systemPrompt:                   systemPrompt,
		appendSystemPrompt:             appendSystemPrompt,
		modelRequestPatches:            options.ModelRequestPatches,
		agents:                         options.Agents,
		skills:                         skills,
		hooks:                          options.Hooks,
		memory:                         preparedMemory.Config,
		memoryCallbacks:                preparedMemory.Callbacks,
		evolution:                      evolution,
		skillEvolutionCallbacks:        preparedSkillEvolution.Callbacks,
		sdkMcpServers:                  sdkMcpServers,
		sdkMcpToolOverrides:            sdkMcpToolOverrides,
		sdkMcpPolicyExempts:            sdkMcpPolicyExempts,
		sdkMcpDeferredServers:          sdkMcpDeferredServers,
		mcpRequestMeta:                 options.McpRequestMeta,
		resolveModel:                   options.ResolveModel,
		resolveModelTimeoutMs:          options.ResolveModelTimeoutMs,
		daemonAccountQueries:           route.daemon,
		planMode:                       planMode,
		promptSuggestions:              options.PromptSuggestions,
		asyncUserInteraction:           options.AsyncUserInteraction,
		includeShellProgress:           options.IncludeShellProgress,
		hostActions:                    options.HostActions,
		goalMaxTurns:                   options.GoalMaxTurns,
		enableFileCheckpointing:        options.EnableFileCheckpointing,
		requireSessionStoreForkBarrier: requiresSessionStoreForkBarrier,
		sessionStore:                   sessionStore,
		sessionStoreFlush:              sessionStoreFlush,
		resolveSessionArtifacts:        options.ResolveSessionArtifacts,
		customContext:                  options.CustomContext,
		independentPlanModeControls:    route.daemon != nil,
		permissionMode:                 daemonPermissionMode,
		hostActionDirect:               route.daemon != nil,
		hostActionFallback: func(ctx context.Context, event protocol.HostActionEvent) error {
			proxy, cliPath, env := options.Proxy, options.PathToQoderCLIExecutable, options.Env
			if route.daemon != nil {
				daemonProxy, noProxy, daemonCLIPath, daemonEnv := daemon.DaemonHostActionLaunch(route.daemon)
				if daemonProxy != nil {
					proxy = daemonProxy
				}
				if daemonCLIPath != nil {
					cliPath = daemonCLIPath
				}
				if daemonEnv != nil {
					env = daemonEnv
				}
				if noProxy != nil {
					env = hostActionEnvironment(env, noProxy)
				}
			}
			if dir := hostActionStorageDir.Load(); dir != nil {
				env = queryEnvironment(env)
				env["QODERCLI_HOST_ACTION_STORAGE_DIR"] = dir
			}
			path, launchEnv, cleanup, err := core.PrepareHostActionLaunch(ctx, cliPath, core.RuntimeLaunchOptions{
				Auth:        auth,
				VPCEndpoint: options.VPCEndpoint,
				Env:         env,
			})
			if err != nil {
				return err
			}
			defer cleanup()
			return feedback.SendHostActionEvent(ctx, event, feedback.SendHostActionEventOptions{
				Auth:    auth,
				Proxy:   proxy,
				CLIPath: path,
				Env:     launchEnv,
				CWD:     options.CWD,
			})
		},
	}
	runner := newQueryRunner(ctx, transport, isSingleTurn, options.CanUseTool, config, options.OnElicitation,
		diagnostics, onAuthExpired, options.ControlRequestTimeoutMs, fetchJobToken, fetchServiceAccountToken, daemonProxyProvider)
	_ = runner.StreamInput(runner.abortController, messages)
	return runner, nil
}

// -------------------------------------------------------------------------
// TS 适配层: src/query/query.ts  query
// -------------------------------------------------------------------------
// 缺省 env 继承进程环境。存在 daemon 绕过名单时先复制这份环境，再覆盖两个拼写。
func hostActionEnvironment(env map[string]*string, noProxy *string) map[string]*string {
	result := queryEnvironment(env)
	result["NO_PROXY"], result["no_proxy"] = noProxy, noProxy
	return result
}

// queryEnvironment 为恢复查询和宿主动作构造独立的环境覆盖。
func queryEnvironment(env map[string]*string) map[string]*string {
	result := maps.Clone(env)
	if result == nil {
		current := os.Environ()
		result = make(map[string]*string, len(current)+2)
		for _, pair := range current {
			if key, value, ok := strings.Cut(pair, "="); ok && key != "" {
				result[key] = &value
			}
		}
	}
	return result
}

// -------------------------------------------------------------------------
// TS 适配层: src/query/query.ts  query
// -------------------------------------------------------------------------
// Go 的内部认证联合可以持有值或指针；只为相应分支启用取令牌回调。
func queryAuthCallbacks(auth types.InternalAuthOptions) (types.FetchJobToken, types.FetchServiceAccountToken) {
	switch value := auth.(type) {
	case types.JobTokenAuthOptions:
		return value.FetchJobToken, nil
	case *types.JobTokenAuthOptions:
		return value.FetchJobToken, nil
	case types.ServiceAccountAuthOptions:
		return nil, queryServiceAccountToken(value.ServiceAccountCredentials)
	case *types.ServiceAccountAuthOptions:
		return nil, queryServiceAccountToken(value.ServiceAccountCredentials)
	default:
		return nil, nil
	}
}

func queryServiceAccountToken(credentials types.ServiceAccountCredentials) types.FetchServiceAccountToken {
	switch value := credentials.(type) {
	case types.ServiceAccountTokenCredentials:
		return value.FetchServiceAccountToken
	case *types.ServiceAccountTokenCredentials:
		if value != nil {
			return value.FetchServiceAccountToken
		}
	}
	return nil
}

// -------------------------------------------------------------------------
// TS 适配层: src/query/query.ts  query
// -------------------------------------------------------------------------
// 跨两个 Go 入口的设置联合时保留原 JSON 对象，包括调用方提供的扩展字段。
// 显式 securityScan 在启动配置中整组覆盖旧值。转换设置前先从副本移除被覆盖的原始 JSON。
func processTransportSettings(settings types.QuerySettings, securityScan *types.SecurityScanOptions) (core.ProcessTransportSettings, error) {
	if isNil(settings) {
		return nil, nil
	}
	var objectSettings types.QuerySettingsObject
	switch value := settings.(type) {
	case types.QuerySettingsString:
		return core.SettingsString(value), nil
	case *types.QuerySettingsString:
		return core.SettingsString(*value), nil
	case types.QuerySettingsObject:
		objectSettings = value
	case *types.QuerySettingsObject:
		objectSettings = *value
	}
	if _, exists := objectSettings.Extra["securityScan"]; securityScan != nil && exists {
		objectSettings.Extra = maps.Clone(objectSettings.Extra)
		delete(objectSettings.Extra, "securityScan")
		settings = objectSettings
	}
	raw, err := json.Marshal(settings)
	if err != nil {
		return nil, err
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var object core.SettingsObject
	if err := decoder.Decode(&object); err != nil {
		return nil, err
	}
	return object, nil
}

// -------------------------------------------------------------------------
// TS 适配层: src/query/query.ts  query
// -------------------------------------------------------------------------
// 具名 PresetSystemPrompt 只表示 qodercli 预设，附加提示保持缺省和空字符串之分。
func querySystemPrompt(prompt types.SystemPrompt) (text, appendToPreset *string) {
	if isNil(prompt) {
		return nil, nil
	}
	switch value := prompt.(type) {
	case types.TextSystemPrompt:
		text := string(value)
		return &text, nil
	case *types.TextSystemPrompt:
		text := string(*value)
		return &text, nil
	case types.PresetSystemPrompt:
		return nil, value.Append
	case *types.PresetSystemPrompt:
		return nil, value.Append
	default:
		return nil, nil
	}
}

// -------------------------------------------------------------------------
// TS 适配层: src/query/query.ts  query
// -------------------------------------------------------------------------
// 对已校验的 Prompt 分支，准备首个输入流并判断是否为单轮文本查询。
func promptInput(prompt Prompt, sdkStartedAtMs int64) (UserMessages, bool) {
	switch p := prompt.(type) {
	case TextPrompt:
		return textInput(string(p), &sdkStartedAtMs), true
	case *TextPrompt:
		return textInput(string(*p), &sdkStartedAtMs), true
	case StreamPrompt:
		return p.Messages, false
	case *StreamPrompt:
		return p.Messages, false
	default:
		return nil, false
	}
}

// -------------------------------------------------------------------------
// TS 适配层: src/query/query.ts  query
// -------------------------------------------------------------------------
// Go 的单条消息迭代器保存待交付的用户消息。startup 复用它，普通文本查询携带提交时刻。
type singleMessage struct{ userMessage *types.SDKUserMessage }

func textInput(text string, submittedAtMs *int64) *singleMessage {
	msg := &types.SDKUserMessage{Message: protocol.MessageParam{Role: "user", Content: protocol.BlocksContent{{Type: "text", Text: &text}}}}
	if submittedAtMs != nil {
		extra := map[string]any{"submitted_at_ms": *submittedAtMs}
		msg.Extra = &extra
	}
	return &singleMessage{userMessage: msg}
}

func (s *singleMessage) Next(ctx context.Context) (types.SDKUserMessage, error) {
	if err := context.Cause(ctx); err != nil {
		return types.SDKUserMessage{}, err
	}
	if s.userMessage == nil {
		return types.SDKUserMessage{}, io.EOF
	}
	msg := *s.userMessage
	s.userMessage = nil
	return msg, nil
}

func validatePrompt(prompt Prompt) error {
	var messages UserMessages
	switch value := prompt.(type) {
	case TextPrompt:
		return nil
	case *TextPrompt:
		if value != nil {
			return nil
		}
		return errors.New("query requires a prompt")
	case StreamPrompt:
		messages = value.Messages
	case *StreamPrompt:
		if value != nil {
			messages = value.Messages
		}
	default:
		return errors.New("query requires a text or stream prompt")
	}
	if !isNil(messages) {
		return nil
	}
	return errors.New("stream prompt requires a user message iterator")
}

func isNil(value any) bool {
	if value == nil {
		return true
	}
	reflected := reflect.ValueOf(value)
	switch reflected.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
		return reflected.IsNil()
	default:
		return false
	}
}

func validateSessionOpenTimeout(timeoutMs *int) error {
	if timeoutMs != nil && (*timeoutMs <= 0 || *timeoutMs > math.MaxInt32) {
		return errors.New("sessionOpenTimeoutMs must be a positive safe integer no greater than 2147483647")
	}
	return nil
}

func validateDaemonQueryOptions(options Options) error {
	for _, option := range []struct {
		name string
		set  bool
	}{
		{"auth", options.Auth != nil},
		{"transport", options.Transport != nil},
		{"env", options.Env != nil},
		{"pathToQoderCLIExecutable", options.PathToQoderCLIExecutable != nil},
		{"executable", options.Executable != nil},
		{"executableArgs", options.ExecutableArgs != nil},
		{"proxy", options.Proxy != nil},
		{"vpcEndpoint", options.VPCEndpoint != nil},
		{"spawnQoderCLIProcess", options.SpawnQoderCLIProcess != nil},
		{"closeGraceMs", options.CloseGraceMs != nil},
	} {
		if option.set {
			return fmt.Errorf("options.%s is part of startDaemon() configuration and cannot be overridden by a daemon-bound Query", option.name)
		}
	}
	return nil
}
