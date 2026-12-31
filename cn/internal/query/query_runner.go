package query

import (
	"bytes"
	"container/list"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"net/url"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/QoderAI/qoder-agent-sdk-go/cn/internal/artifacts"
	"github.com/QoderAI/qoder-agent-sdk-go/cn/internal/core"
	"github.com/QoderAI/qoder-agent-sdk-go/cn/internal/daemon"
	internal_mcp "github.com/QoderAI/qoder-agent-sdk-go/cn/internal/mcp"
	"github.com/QoderAI/qoder-agent-sdk-go/cn/internal/session"
	"github.com/QoderAI/qoder-agent-sdk-go/cn/internal/types"
	"github.com/QoderAI/qoder-agent-sdk-go/cn/internal/utils"
	"github.com/QoderAI/qoder-agent-sdk-go/cn/protocol"
)

// -------------------------------------------------------------------------
// TS 适配层: src/query/query-runner.ts  PendingRequest
// -------------------------------------------------------------------------
// resolve、reject 共享一次完成的 Future。两者之后的字段由 Go 发送队列使用。
type pendingRequest struct {
	resolve func(map[string]json.RawMessage)
	reject  func(error)

	subtype              string
	startedAt            time.Time
	ctx                  context.Context
	deadline             time.Time
	queued               *list.Element
	started              bool
	initializationResult *types.SDKControlInitializeResponse // 保存 initialize 及其最后一项预设控制的握手结果。
}

// -------------------------------------------------------------------------
// TS 适配层: src/query/query-runner.ts  PendingInboundRequest
// -------------------------------------------------------------------------
// cancel 承接该 CLI 请求的 AbortController，指针用于区分同一 ID 的先后请求。
type pendingInboundRequest struct {
	cancel    context.CancelFunc
	queued    *list.Element // Go 的应答尚未由写协程认领时，CLI 仍可撤回。
	startedAt time.Time
	subtype   string
}

// -------------------------------------------------------------------------
// TS 适配层: src/query/query-runner.ts  InitConfig
// -------------------------------------------------------------------------
// 只保存当前已实现的初始化与输入配置。beforeInitialize 直接调用 transport.Initialize。
type initConfig struct {
	sdkStartedAtMs                  int64
	extraHeaders                    map[string]string
	systemPrompt                    *string
	appendSystemPrompt              *string
	modelRequestPatches             protocol.ModelPromptPatches
	agents                          map[string]types.AgentDefinition
	skills                          *[]string
	planMode                        *bool
	promptSuggestions               *bool
	asyncUserInteraction            *bool
	includeShellProgress            *bool
	hostActions                     *types.HostActionOptions
	goalMaxTurns                    *int
	enableFileCheckpointing         *bool
	memory                          protocol.SerializableMemoryConfig
	evolution                       *protocol.SerializableEvolutionConfig
	customContext                   map[string]string
	mcpRequestMeta                  map[string]json.RawMessage // 合并到此会话的 MCP 请求 _meta。
	independentPlanModeControls     bool
	permissionMode                  *types.PermissionMode
	resolveInitializationFromStream bool // 远端已创建的会话用入站 init 帧完成初始化。
	requireSessionStoreForkBarrier  bool // Fork transcript 持久化后才完成初始化。

	// -------------------------------------------------------------------------
	// TS 适配层: src/query/query-runner.ts  QueryRunner.constructor
	// -------------------------------------------------------------------------
	// Go 将模型策略构造参数与查询的初始化配置一并传入。
	resolveModel          types.ModelPolicyProvider
	resolveModelTimeoutMs *float64
	daemonAccountQueries  daemonAccountQueryPlane

	// -------------------------------------------------------------------------
	// TS 适配层: src/query/query-runner.ts  QueryRunner.constructor
	// -------------------------------------------------------------------------
	// Go 用配置一并传入宿主动作发送方式。备用回调的上下文约束该动作的提交。
	hostActionFallback func(context.Context, protocol.HostActionEvent) error
	hostActionDirect   bool

	// TS 构造函数的存储与产物回调参数随每次查询的配置传入。
	sessionStore            session.SessionStore
	sessionStoreFlush       session.SessionStoreFlush
	resolveSessionArtifacts types.ResolveSessionArtifacts

	// -------------------------------------------------------------------------
	// TS 适配层: src/query/query-runner.ts  QueryRunner.constructor
	// -------------------------------------------------------------------------
	// 公共查询把宿主回调和 SDK MCP 配置一同传入。
	hooks                   map[types.HookEvent][]types.HookCallbackMatcher
	memoryCallbacks         *types.MemoryRuntimeCallbacks
	skillEvolutionCallbacks *types.SkillEvolutionRuntimeCallbacks
	sdkMcpServers           map[string]*mcp.Server
	sdkMcpToolOverrides     map[string]map[string]protocol.McpToolRuntimeOverride
	sdkMcpPolicyExempts     []string
	sdkMcpDeferredServers   []string
}

const syntheticAPIErrorModel = "<synthetic>"

// -------------------------------------------------------------------------
// TS 适配层: src/query/query-runner.ts  normalizeAssistantApiErrorMessage
// -------------------------------------------------------------------------
// SDK 消息联合的路由已经区分 assistant。保留 CLI synthetic 模型携带的 API 错误标记。
func normalizeAssistantAPIErrorMessage(msg types.SDKAssistantMessage) types.SDKAssistantMessage {
	if msg.Message.Model != nil && *msg.Message.Model == syntheticAPIErrorModel {
		msg.IsAPIErrorMessage = true
	}
	return msg
}

// -------------------------------------------------------------------------
// TS 适配层: src/query/query-runner.ts  comparableProxy
// -------------------------------------------------------------------------
// 空字符串表示无代理。比较时复用 CLI 对 socks5h 拼写的归一化规则。
func comparableProxy(proxy *string) string {
	if proxy == nil {
		return ""
	}
	value := strings.Trim(*proxy, utils.ECMAScriptWhitespace)
	if rest, ok := strings.CutPrefix(value, "socks5h:"); ok {
		return "socks5:" + rest
	}
	return value
}

// -------------------------------------------------------------------------
// TS 适配层: src/query/query-runner.ts  QueryRunner
// -------------------------------------------------------------------------
// Go 把类的静态能力常量声明在包级，供同一实现使用。
const (
	customContextCapability           = "custom_context_v1"
	selectedSkillsCapability          = "selected_skills_v1"
	initializeTimeoutMs               = 120_000
	backgroundTasksCapability         = "background_tasks_v1"
	sideQuestionCapability            = "side_question_v1"
	goalCapability                    = "goal_v1"
	goalResumeCapability              = "goal_resume_v1"
	goalMaxTurnsCapability            = "goal_max_turns_v1"
	goalMaxTurnsUnlimitedCapability   = "goal_max_turns_unlimited_v1"
	planModeCapability                = "plan_mode_v1"
	sessionStoreForkBarrierCapability = "session_store_fork_barrier_v1"
	hostActionCapability              = "host_action"
	byokConfigManagementCapability    = "byok_config_management_v1"
	remoteProjectionRequestIDPrefix   = "daemon_worker_sdk_"
)

// -------------------------------------------------------------------------
// TS 适配层: src/query/query-runner.ts  QueryRunner.request
// -------------------------------------------------------------------------
// 自定义 Go 传输的 Write 可阻塞；队列项保存实际写出的帧及其关联请求。
type controlWrite struct {
	requestID string // 应答和取消通知无需登记新的请求。
	frame     any
	inboundID *string // 非 nil 表示携带待发送的入站请求应答。
}

// -------------------------------------------------------------------------
// TS 适配层: src/query/query-runner.ts  QueryRunner
// -------------------------------------------------------------------------
// 每个查询独占传输、初始化结果与入站队列。任务取消会停止输入并发起关闭；
// 读取协程继续排空传输。Next 和 InitializationResult 的上下文只取消本次等待。
type queryRunner struct {
	extraHeadersSent       bool
	transport              core.Transport
	inputStream            utils.PushQueue[types.SDKMessage]
	pendingRequests        map[string]*pendingRequest
	pendingInboundRequests map[string]*pendingInboundRequest

	hooks              map[types.HookEvent][]types.HookCallbackMatcher
	hookCallbacks      map[string]types.HookCallback
	nextHookCallbackID int

	sdkMcpServers             map[string]*mcp.Server
	sdkMcpTransports          map[string]*internal_mcp.SdkMcpTransport
	pendingMcpResponses       internal_mcp.PendingMcpResponses
	mcpServerUpdatedListeners []*func(types.McpServerUpdatedEvent) error
	mcpResourceSubscriptions  *internal_mcp.McpResourceSubscriptionRegistry[types.McpResourceUpdatedEvent]

	isSingleTurn             bool
	canUseTool               types.CanUseTool
	abortController          context.Context // 持有 TS 的 signal；对应的 Go 取消函数是 cancel。
	initConfig               initConfig
	onElicitation            types.OnElicitation
	onAuthExpired            func()
	fetchJobToken            types.FetchJobToken
	fetchServiceAccountToken types.FetchServiceAccountToken
	diagnostics              core.DiagnosticsSink
	controlRequestTimeoutMs  float64
	resolveModel             types.ModelPolicyProvider
	resolveModelTimeoutMs    float64
	transcriptMirrorBatcher  *session.TranscriptMirrorBatcher
	memoryCallbacks          *types.MemoryRuntimeCallbacks
	skillEvolutionCallbacks  *types.SkillEvolutionRuntimeCallbacks
	resolveSessionArtifacts  types.ResolveSessionArtifacts
	daemonAccountQueries     daemonAccountQueryPlane // 账号级查询走 daemon，listPlugins 和 getUsageInfo 则走会话。
	daemonProxyProvider      func() *string

	latestCommands                        []types.SlashCommand
	initializationPromise                 *utils.Future[types.SDKControlInitializeResponse] // 同时保存 initResponse 或初始化错误。
	rejectInitialization                  func(error) bool                                  // 仅首次结算返回 true。
	pendingErrorResultExit                bool
	readLoopPromise                       chan struct{} // 关闭通道表示读取循环已经结束。
	closed                                bool
	protocolHandshakeValidated            bool
	cliCapabilities                       []string
	customContextCapabilityWarningEmitted bool
	firstResultReceived                   *utils.Future[struct{}] // 完成状态同时支持后来的检查以及并发等待。
	sdkStartupTimingSent                  bool
	firstResultReceivedResolve            func()
	memoryFlushPromise                    *utils.Future[struct{}]
	endInputFlushPromise                  *utils.Future[struct{}]
	skillEvolutionFlushPromise            *utils.Future[struct{}]
	closePromise                          utils.CloseOnce // 并发关闭共用同一个结果。
	sessionStoreForkBarrierComplete       bool
	inputEnded                            bool // 由 mu 保护，阻止后续宿主动作写入已结束的输入。

	// 官方 Go MCP SDK 需要单独持有已连接的服务器会话。发送独立排队，避免阻塞读取协程。
	sdkMcpSessions         map[string]*mcp.ServerSession
	sdkMcpOutboundMessages utils.PushQueue[protocol.SDKControlMcpMessageByType]

	// Go 的读取协程在处理应答时完成初始化。成功、失败入口结算同一个 Future，
	// 保证应答与紧随其后的传输关闭仍按读取顺序生效。
	completeInitialization func(types.SDKControlInitializeResponse, error) bool
	cancel                 context.CancelCauseFunc
	readCtx                context.Context
	stopReading            context.CancelFunc
	inputCtx               context.Context
	cancelInputs           context.CancelCauseFunc
	stopAbortListener      func() bool

	// 状态锁和写入队列保护并发控制调用，传输打开后才放行请求。
	mu                           sync.Mutex
	writeMu                      sync.Mutex
	controlWrites                list.List
	controlWriterRunning         bool
	initializeQueued             chan struct{}
	streamInitializationReceived bool // 仅读取协程写入，首帧之后不重复同步 Goal。
	readError                    error

	// -------------------------------------------------------------------------
	// TS 适配层: src/query/query-runner.ts  QueryRunner.requireSdkMemoryEnabled, QueryRunner.requireSkillEvolutionEnabled
	// -------------------------------------------------------------------------
	// 公开字面量的零值无法区分省略与 sdk，在初始化完成前保存实际公告。
	sdkMemoryRequester         bool
	sdkSkillEvolutionRequester bool
	// initialize 或 plan mode 回执登记屏障。读取结束时等待已登记的写入结算。
	sessionStoreForkBarrier *utils.Future[struct{}]

	// -------------------------------------------------------------------------
	// TS 适配层: src/query/query-runner.ts  QueryRunner.dispatchMemoryCallbacks, QueryRunner.dispatchMcpCallbacks
	// -------------------------------------------------------------------------
	// Go 回调可同步等待控制应答。独立协程按入站顺序发出通知，让读循环继续读取。
	callbacksStarted sync.Once
	callbacksQueue   utils.PushQueue[func()]
}

// -------------------------------------------------------------------------
// TS 适配层: src/query/query-runner.ts  QueryRunner.constructor
// -------------------------------------------------------------------------
// ctx 承接 abortController，控制整个查询，按 Go 约定置首。其余保留的参数
// 沿用 TS 顺序；query 已将启动时间和 daemon 初始化标记归入 initConfig。
func newQueryRunner(
	ctx context.Context,
	transport core.Transport,
	isSingleTurn bool,
	canUseTool types.CanUseTool,
	initConfig initConfig,
	onElicitation types.OnElicitation,
	diagnostics *core.SdkDiagnostics,
	onAuthExpired func(),
	controlRequestTimeoutMs *float64,
	fetchJobToken types.FetchJobToken,
	fetchServiceAccountToken types.FetchServiceAccountToken,
	daemonProxyProvider func() *string,
) *queryRunner {
	r := &queryRunner{
		transport:                transport,
		pendingRequests:          make(map[string]*pendingRequest),
		pendingInboundRequests:   make(map[string]*pendingInboundRequest),
		hooks:                    initConfig.hooks,
		hookCallbacks:            make(map[string]types.HookCallback),
		sdkMcpServers:            initConfig.sdkMcpServers,
		sdkMcpTransports:         make(map[string]*internal_mcp.SdkMcpTransport, len(initConfig.sdkMcpServers)),
		sdkMcpSessions:           make(map[string]*mcp.ServerSession, len(initConfig.sdkMcpServers)),
		isSingleTurn:             isSingleTurn,
		canUseTool:               canUseTool,
		initConfig:               initConfig,
		resolveSessionArtifacts:  initConfig.resolveSessionArtifacts,
		memoryCallbacks:          initConfig.memoryCallbacks,
		skillEvolutionCallbacks:  initConfig.skillEvolutionCallbacks,
		onElicitation:            onElicitation,
		onAuthExpired:            onAuthExpired,
		controlRequestTimeoutMs:  60_000,
		resolveModel:             initConfig.resolveModel,
		resolveModelTimeoutMs:    500,
		daemonAccountQueries:     initConfig.daemonAccountQueries,
		fetchJobToken:            fetchJobToken,
		fetchServiceAccountToken: fetchServiceAccountToken,
		daemonProxyProvider:      daemonProxyProvider,
		readLoopPromise:          make(chan struct{}),
		initializeQueued:         make(chan struct{}),
	}
	if diagnostics != nil {
		r.diagnostics = diagnostics
	}
	r.mcpResourceSubscriptions = internal_mcp.NewMcpResourceSubscriptionRegistry[types.McpResourceUpdatedEvent]("[QueryRunner]", r.diagnostics)
	if controlRequestTimeoutMs != nil {
		r.controlRequestTimeoutMs = *controlRequestTimeoutMs
	}
	if initConfig.sessionStore != nil {
		r.transcriptMirrorBatcher = session.NewTranscriptMirrorBatcher(session.TranscriptMirrorBatcherOptions{
			Store:          initConfig.sessionStore,
			FlushMode:      initConfig.sessionStoreFlush,
			HoldUntilFlush: initConfig.requireSessionStoreForkBarrier,
			Diagnostics:    r.diagnostics,
			OnMirrorError:  func(message types.SDKMirrorErrorMessage) { r.inputStream.Push(message) },
		})
	}
	if initConfig.resolveModelTimeoutMs != nil {
		r.resolveModelTimeoutMs = *initConfig.resolveModelTimeoutMs
	}
	r.abortController, r.cancel = context.WithCancelCause(ctx)
	for name := range r.sdkMcpServers {
		r.sdkMcpTransports[name] = internal_mcp.NewSdkMcpTransport(func(_ context.Context, message json.RawMessage) error {
			if !internal_mcp.RouteMcpResponse(name, message, &r.pendingMcpResponses) {
				r.forwardSdkMcpOutboundMessage(name, message)
			}
			return nil
		})
	}
	// 传输关闭可能需要消费最后一批帧。单独的读取上下文在 Close 返回后才取消。
	r.readCtx, r.stopReading = context.WithCancel(context.WithoutCancel(ctx))
	r.inputCtx, r.cancelInputs = context.WithCancelCause(r.abortController)
	initializationPromise, complete := utils.NewFuture[types.SDKControlInitializeResponse]()
	r.initializationPromise = initializationPromise
	r.completeInitialization = complete
	r.rejectInitialization = func(err error) bool {
		return complete(types.SDKControlInitializeResponse{}, err)
	}
	if enabled := initConfig.asyncUserInteraction; initConfig.resolveInitializationFromStream && enabled != nil && *enabled {
		r.failInitialization(&core.UnsupportedCliCapabilityError{Capability: "async_user_interaction_v1"})
	}
	firstResultReceived, completeFirstResult := utils.NewFuture[struct{}]()
	r.firstResultReceived = firstResultReceived
	r.firstResultReceivedResolve = func() { completeFirstResult(struct{}{}, nil) }
	r.mu.Lock()
	r.stopAbortListener = context.AfterFunc(ctx, func() { _ = r.Close() })
	r.mu.Unlock()
	if len(r.sdkMcpServers) > 0 {
		go r.forwardSdkMcpOutboundMessages()
	}
	go r.start()
	return r
}

// -------------------------------------------------------------------------
// TS 适配层: src/query/query-runner.ts  QueryRunner.constructor, QueryRunner.startInitialization, QueryRunner.readMessages
// -------------------------------------------------------------------------
// Go 在独立协程等待底层打开，再启动协议初始化的超时。读循环与控制请求并行。
func (r *queryRunner) start() {
	defer close(r.readLoopPromise)
	defer r.callbacksQueue.End()
	defer r.closeSdkMcpServers()
	defer r.cancelInputs(io.EOF)
	defer r.stopReading()
	err := context.Cause(r.abortController)
	if err == nil {
		err = r.transport.Initialize(r.abortController)
	}
	if err == nil {
		if r.abortController.Err() == nil && !r.initConfig.resolveInitializationFromStream {
			go r.performInitialize()
		}
		err = r.readMessages()
	}
	r.mu.Lock()
	forkBarrier := r.sessionStoreForkBarrier
	r.mu.Unlock()
	if forkBarrier != nil {
		_, _ = forkBarrier.Await(r.abortController)
	}
	_ = r.flushTranscriptMirrorForLifecycle()
	if r.abortController.Err() != nil {
		r.failInitialization(&core.AbortError{})
		err = nil
	}
	closedErr := err
	if closedErr == nil {
		closedErr = errors.New("Transport closed")
	}
	r.mu.Lock()
	r.readError = closedErr
	r.rejectRequestsLocked(closedErr)
	r.mu.Unlock()
	r.failInitialization(closedErr)
	r.firstResultReceivedResolve()
	if err != nil {
		r.inputStream.Fail(err)
	} else {
		r.inputStream.End()
	}
}

// -------------------------------------------------------------------------
// TS 适配层: src/query/query-runner.ts  QueryRunner.recordInboundSessionMessage, QueryRunner.recordOutboundSessionMessage
// -------------------------------------------------------------------------
// 调试日志只记录路由元数据。消息正文、预览和控制帧载荷留在会话内。
func (r *queryRunner) recordInboundSessionMessage(message types.SDKMessage) {
	if r.diagnostics == nil {
		return
	}
	subtype := "none"
	if system, ok := message.(types.SDKSystemMessage); ok {
		subtype = system.SystemSubtype()
	}
	messageID := "none"
	value := reflect.Indirect(reflect.ValueOf(message))
	if value.Kind() == reflect.Struct {
		id := reflect.Indirect(value.FieldByName("UUID"))
		if id.Kind() == reflect.String && id.String() != "" {
			messageID = id.String()
		}
	}
	r.record(fmt.Sprintf("[QueryRunner] inbound session_message received type=%s subtype=%s uuid=%s", message.MessageType(), subtype, messageID), nil)
}

func (r *queryRunner) recordOutboundSessionMessage(message types.SDKUserMessage) {
	if r.diagnostics == nil {
		return
	}
	count := 0
	switch content := message.Message.Content.(type) {
	case protocol.BlocksContent:
		count = len(content)
	case *protocol.BlocksContent:
		if content != nil {
			count = len(*content)
		}
	}
	r.record(fmt.Sprintf("[QueryRunner] outbound session_message sent type=user uuid=%s content_blocks=%d", *message.UUID, count), nil)
}

// -------------------------------------------------------------------------
// TS 适配层: src/query/query-runner.ts  QueryRunner[Symbol.asyncIterator], QueryRunner.next, QueryRunner.return
// -------------------------------------------------------------------------
// Next 的 ctx 只约束本次读取。调用方退出迭代时通过 Close 清理查询。
func (r *queryRunner) Next(ctx context.Context) (types.SDKMessage, error) {
	return r.inputStream.Next(ctx)
}

// -------------------------------------------------------------------------
// TS 适配层: src/query/query-runner.ts  QueryRunner.throw
// -------------------------------------------------------------------------
// 对应 inputStream.throw，通过队列的 Fail 将非 nil error 交给 Next。
func (r *queryRunner) Throw(err error) {
	if err != nil {
		r.inputStream.Fail(err)
	}
}

func (r *queryRunner) readMessages() error {
	reader := r.transport.ReadMessages()
	for {
		frame, err := reader.Next(r.readCtx)
		if errors.Is(err, io.EOF) || r.readCtx.Err() != nil {
			return nil
		}
		if err != nil {
			if r.isStructuredResultExit(err) {
				return nil
			}
			return err
		}
		r.mu.Lock()
		closed := r.closed
		r.mu.Unlock()
		if closed {
			continue
		}
		switch msg := frame.(type) {
		case *protocol.SDKControlResponse:
			r.handleControlResponse(msg.Response)
		case protocol.SDKControlResponse:
			r.handleControlResponse(msg.Response)
		case *protocol.SDKControlRequest:
			r.handleControlRequest(*msg)
		case protocol.SDKControlRequest:
			r.handleControlRequest(msg)
		case *protocol.SDKControlCancelRequest:
			r.handleControlCancelRequest(msg.RequestID)
		case protocol.SDKControlCancelRequest:
			r.handleControlCancelRequest(msg.RequestID)
		case *protocol.SDKKeepAliveMessage, protocol.SDKKeepAliveMessage:
		case *protocol.TranscriptMirrorMessage:
			r.enqueueTranscriptMirror(*msg)
		case protocol.TranscriptMirrorMessage:
			r.enqueueTranscriptMirror(msg)
		default:
			if err := r.routeMessage(frame); err != nil {
				return err
			}
		}
	}
}

func (r *queryRunner) enqueueTranscriptMirror(message protocol.TranscriptMirrorMessage) {
	if r.transcriptMirrorBatcher != nil {
		if err := r.transcriptMirrorBatcher.Enqueue(message); err != nil && r.diagnostics != nil {
			r.diagnostics.Record("[QueryRunner] invalid transcript_mirror frame ignored:", err)
		}
	}
}

// -------------------------------------------------------------------------
// TS 适配层: src/query/query-runner.ts  QueryRunner.readMessages
// -------------------------------------------------------------------------
// 两个入口的用户消息、init、status 和 permission_denied 属于不同联合。
// 共享分支直接传递，其余分支通过 JSON 判别值恢复为 SDK 入口的类型。
func (r *queryRunner) routeMessage(frame protocol.StdoutMessage) error {
	var wire []byte
	msg, ok := frame.(types.SDKMessage)
	if !ok {
		var err error
		wire, err = json.Marshal(frame)
		if err != nil {
			return err
		}
		msg, err = types.DecodeSDKMessage(wire)
		if err != nil {
			if isInformationalMessage(wire) {
				return nil
			}
			return err
		}
	}
	r.recordInboundSessionMessage(msg)
	switch v := msg.(type) {
	case *types.SDKSystemInitMessage:
		if err := r.validateProtocolHandshake(v.ProtocolVersion); err != nil {
			return err
		}
		r.mu.Lock()
		r.cliCapabilities = nil
		if v.Capabilities != nil {
			r.cliCapabilities = slices.Clone(*v.Capabilities)
		}
		r.mu.Unlock()
		// -------------------------------------------------------------------------
		// TS 适配层: src/query/query-runner.ts  QueryRunner.readMessages
		// -------------------------------------------------------------------------
		// 系统 init 公开类型没有 commands 字段。使用传输保留的帧或自定义传输的
		// JSON 读取快照，按收帧顺序替换命令列表。
		if streamed, ok := frame.(interface{ StreamInitializationWire() []byte }); ok {
			wire = streamed.StreamInitializationWire()
		}
		if wire != nil {
			var snapshot struct {
				Commands []types.SlashCommand `json:"commands"`
			}
			if err := json.Unmarshal(wire, &snapshot); err == nil && snapshot.Commands != nil {
				r.replaceLatestCommands(snapshot.Commands)
			}
		}
		if err := r.waitForStreamInitialization(wire, v); err != nil {
			return err
		}
	case types.SDKAssistantMessage:
		msg = normalizeAssistantAPIErrorMessage(v)
	case *types.SDKAssistantMessage:
		normalized := normalizeAssistantAPIErrorMessage(*v)
		msg = &normalized
	}
	if result, ok := msg.(protocol.SDKResultMessage); ok {
		if r.transcriptMirrorBatcher != nil {
			if err := r.transcriptMirrorBatcher.Flush(r.abortController, session.TranscriptMirrorFlushOptions{}); err != nil {
				return err
			}
		}
		isError, reason := resultState(result)
		r.mu.Lock()
		r.pendingErrorResultExit = isError
		r.mu.Unlock()
		r.inputStream.Push(msg)
		if isError {
			var err error = &core.QoderCliInitializationError{Result: result}
			if r.abortController.Err() != nil || reason == `"abort"` || reason == `"aborted_streaming"` || reason == `"aborted_tools"` {
				err = &core.AbortError{}
			}
			r.failInitialization(err)
		}
		r.firstResultReceivedResolve()
		if r.isSingleTurn {
			r.flushBeforeEndInput()
		}
		return nil
	}
	if msg.MessageType() == "user" || msg.MessageType() == "assistant" {
		r.mu.Lock()
		r.pendingErrorResultExit = false
		r.mu.Unlock()
	}
	switch changed := msg.(type) {
	case protocol.SDKCommandsChangedMessage:
		r.replaceLatestCommands(changed.Commands)
	case *protocol.SDKCommandsChangedMessage:
		r.replaceLatestCommands(changed.Commands)
	}
	r.dispatchMemoryCallbacks(msg)
	r.dispatchSkillEvolutionCallbacks(msg)
	r.dispatchMcpCallbacks(msg)
	r.notifyAuthExpiredIfNeeded(msg)
	r.inputStream.Push(msg)
	return nil
}

func resultState(result protocol.SDKResultMessage) (bool, string) {
	switch v := result.(type) {
	case protocol.SDKResultSuccess:
		return v.IsError, string(v.TerminalReason)
	case *protocol.SDKResultSuccess:
		return v.IsError, string(v.TerminalReason)
	case protocol.SDKResultError:
		return v.IsError, string(v.TerminalReason)
	case *protocol.SDKResultError:
		return v.IsError, string(v.TerminalReason)
	}
	return false, ""
}

func (r *queryRunner) isStructuredResultExit(err error) bool {
	r.mu.Lock()
	pending := r.pendingErrorResultExit
	r.mu.Unlock()
	if !pending {
		return false
	}
	var process *core.QoderCliProcessError
	if errors.As(err, &process) {
		return process.ExitCode != nil && *process.ExitCode == 1 && process.Signal == nil
	}
	var worker *core.QoderWorkerRuntimeError
	return errors.As(err, &worker) && worker.ExitCode != nil && *worker.ExitCode == 1
}

func (r *queryRunner) notifyAuthExpiredIfNeeded(message types.SDKMessage) {
	if r.onAuthExpired == nil {
		return
	}
	switch msg := message.(type) {
	case types.SDKAssistantMessage:
		r.notifyAuthExpiredIfNeeded(&msg)
	case *types.SDKAssistantMessage:
		if msg.Error != nil && *msg.Error == protocol.SDKAssistantMessageErrorAuthenticationFailed {
			r.onAuthExpired()
		}
	default:
		if message.MessageType() != "auth_status" {
			return
		}
		data, err := json.Marshal(message)
		if err != nil {
			return
		}
		var status struct {
			Error any `json:"error"`
		}
		if json.Unmarshal(data, &status) != nil {
			return
		}
		// TS Boolean(error) 将对象和数组视为真，包括空对象和空数组。
		switch status.Error {
		case nil, false, "", float64(0):
		default:
			r.onAuthExpired()
		}
	}
}

func (r *queryRunner) dispatchMemoryCallbacks(message types.SDKMessage) {
	callbacks := r.memoryCallbacks
	if callbacks == nil {
		return
	}
	switch event := message.(type) {
	case protocol.SDKMemoryGenerationMessage:
		if callbacks.OnGenerationResult != nil {
			result := snapshotMemoryGenerationResult(event.Result)
			r.notifyCallback("[QueryRunner] memory callback threw:", func() error { return callbacks.OnGenerationResult(result) })
		}
	case *protocol.SDKMemoryGenerationMessage:
		r.dispatchMemoryCallbacks(*event)
	case protocol.SDKMemoryConsumptionMessage:
		if callbacks.OnConsumptionResult != nil {
			result := event.Result
			result.Files = slices.Clone(result.Files)
			for i := range result.Files {
				result.Files[i].Error = utils.ClonePointer(result.Files[i].Error)
			}
			r.notifyCallback("[QueryRunner] memory callback threw:", func() error { return callbacks.OnConsumptionResult(result) })
		}
	case *protocol.SDKMemoryConsumptionMessage:
		r.dispatchMemoryCallbacks(*event)
	}
}

func (r *queryRunner) dispatchSkillEvolutionCallbacks(message types.SDKMessage) {
	if event, ok := message.(*protocol.SDKSkillEvolutionMessage); ok {
		message = *event
	}
	event, ok := message.(protocol.SDKSkillEvolutionMessage)
	if ok && r.skillEvolutionCallbacks != nil && r.skillEvolutionCallbacks.OnResult != nil {
		result := event.Result
		result.Reason = utils.ClonePointer(result.Reason)
		result.ReviewScore = utils.ClonePointer(result.ReviewScore)
		result.SourceRequestIDs = snapshotRequestIDs(result.SourceRequestIDs)
		result.ModelRequestIDs = snapshotRequestIDs(result.ModelRequestIDs)
		result.Suggestions = slices.Clone(result.Suggestions)
		for i := range result.Suggestions {
			result.Suggestions[i].Rationale = utils.ClonePointer(result.Suggestions[i].Rationale)
		}
		result.Usage = snapshotCallbackUsage(result.Usage)
		r.notifyCallback("[QueryRunner] skill evolution callback threw:", func() error {
			return r.skillEvolutionCallbacks.OnResult(result)
		})
	}
}

// -------------------------------------------------------------------------
// TS 适配层: src/query/query-runner.ts  QueryRunner.dispatchMemoryCallbacks, QueryRunner.dispatchSkillEvolutionCallbacks
// -------------------------------------------------------------------------
// 通知协程与 Next 调用方并发消费，以独立快照隔离双方可变字段。
func snapshotMemoryGenerationResult(result protocol.MemoryGenerationResult) protocol.MemoryGenerationResult {
	result.Reason = utils.ClonePointer(result.Reason)
	result.SourceRequestIDs = snapshotRequestIDs(result.SourceRequestIDs)
	result.ModelRequestIDs = snapshotRequestIDs(result.ModelRequestIDs)
	result.WrittenFiles = slices.Clone(result.WrittenFiles)
	result.FailedFiles = slices.Clone(result.FailedFiles)
	for i := range result.FailedFiles {
		result.FailedFiles[i].Error = utils.ClonePointer(result.FailedFiles[i].Error)
	}
	result.IndexUpdated = utils.ClonePointer(result.IndexUpdated)
	result.ContentUpdated = utils.ClonePointer(result.ContentUpdated)
	result.Usage = snapshotCallbackUsage(result.Usage)
	result.Credits = utils.ClonePointer(result.Credits)
	return result
}

func snapshotRequestIDs(ids *[]string) *[]string {
	if ids == nil {
		return nil
	}
	snapshot := slices.Clone(*ids)
	return &snapshot
}

func snapshotCallbackUsage(usage *protocol.NonNullableUsage) *protocol.NonNullableUsage {
	if usage == nil {
		return nil
	}
	snapshot := *usage
	snapshot.Iterations = slices.Clone(usage.Iterations)
	for i, iteration := range snapshot.Iterations {
		snapshot.Iterations[i] = slices.Clone(iteration)
	}
	snapshot.RequestID = utils.ClonePointer(usage.RequestID)
	snapshot.ContextUsageRatio = utils.ClonePointer(usage.ContextUsageRatio)
	snapshot.Credits = utils.ClonePointer(usage.Credits)
	snapshot.OriginalCredits = utils.ClonePointer(usage.OriginalCredits)
	snapshot.Billable = utils.ClonePointer(usage.Billable)
	return &snapshot
}

func (r *queryRunner) enqueueCallback(run func()) {
	r.callbacksStarted.Do(func() {
		go func() {
			for {
				run, err := r.callbacksQueue.Next(context.Background())
				if err != nil {
					return
				}
				run()
			}
		}()
	})
	r.callbacksQueue.Push(run)
}

func (r *queryRunner) notifyCallback(label string, callback func() error) {
	r.enqueueCallback(func() {
		defer func() {
			if recovered := recover(); recovered != nil {
				r.record(label, fmt.Errorf("%v", recovered))
			}
		}()
		if err := callback(); err != nil {
			r.record(label, err)
		}
	})
}

func (r *queryRunner) dispatchMcpCallbacks(message types.SDKMessage) {
	switch event := message.(type) {
	case protocol.SDKQueryMcpServerUpdatedMessage:
		change := protocol.McpServerChange(event.Change)
		if change == "" {
			change = protocol.McpServerChangeTools
		}
		r.mu.Lock()
		listeners := slices.Clone(r.mcpServerUpdatedListeners)
		r.mu.Unlock()
		if len(listeners) == 0 {
			return
		}
		update := types.McpServerUpdatedEvent{
			ServerID:   event.ServerID,
			Change:     change,
			ToolsCount: utils.ClonePointer(event.ToolsCount),
		}
		if event.Error != nil {
			details := snapshotMcpEventValue(*event.Error).(map[string]any)
			update.Error = &details
		}
		if event.ServerName != "" {
			update.ServerName = &event.ServerName
		}
		for _, listener := range listeners {
			r.notifyCallback("[QueryRunner] mcp.onServerUpdated callback threw:", func() error { return (*listener)(update) })
		}
	case *protocol.SDKQueryMcpServerUpdatedMessage:
		r.dispatchMcpCallbacks(*event)
	case protocol.SDKQueryMcpResourceUpdatedMessage:
		if event.ServerID == "" || event.URI == "" {
			return
		}
		update := types.McpResourceUpdatedEvent{ServerID: event.ServerID, URI: event.URI}
		if event.ServerName != "" {
			update.ServerName = &event.ServerName
		}
		if notify := r.mcpResourceSubscriptions.SnapshotDispatch(event.ServerID, event.URI, update); notify != nil {
			r.notifyCallback("[QueryRunner] mcp resource update callback threw:", func() error {
				notify()
				return nil
			})
		}
	case *protocol.SDKQueryMcpResourceUpdatedMessage:
		r.dispatchMcpCallbacks(*event)
	}
}

// -------------------------------------------------------------------------
// TS 适配层: src/query/query-runner.ts  QueryRunner.dispatchMcpCallbacks
// -------------------------------------------------------------------------
// MCP 错误对象来自 JSON，复制其可变容器以隔离查询流与监听器。
func snapshotMcpEventValue(value any) any {
	switch value := value.(type) {
	case map[string]any:
		snapshot := maps.Clone(value)
		for key, value := range snapshot {
			snapshot[key] = snapshotMcpEventValue(value)
		}
		return snapshot
	case []any:
		snapshot := slices.Clone(value)
		for i, value := range snapshot {
			snapshot[i] = snapshotMcpEventValue(value)
		}
		return snapshot
	default:
		return value
	}
}

func (r *queryRunner) forwardSdkMcpOutboundMessage(serverName string, message json.RawMessage) {
	if r.abortController.Err() != nil || !internal_mcp.IsJSONRPCNotification(message) {
		return
	}
	r.sdkMcpOutboundMessages.Push(protocol.SDKControlMcpMessageByType{ServerName: serverName, Message: message})
}

// -------------------------------------------------------------------------
// TS 适配层: src/query/query-runner.ts  QueryRunner.forwardSdkMcpOutboundMessage
// -------------------------------------------------------------------------
// 按通知到达顺序提交控制帧，回包与超时独立等待。
func (r *queryRunner) forwardSdkMcpOutboundMessages() {
	for {
		notification, err := r.sdkMcpOutboundMessages.Next(r.abortController)
		if err != nil {
			return
		}
		_, err = r.InitializationResult(r.abortController)
		var await func() (map[string]json.RawMessage, error)
		if err == nil {
			await, err = r.beginControlRequest(r.abortController, notification, controlRequestOptions{timeoutMs: r.controlRequestTimeoutMs})
		}
		go func() {
			if err == nil {
				_, err = await()
			}
			if err != nil {
				r.record(fmt.Sprintf("[QueryRunner] failed to forward SDK MCP notification for %q:", notification.ServerName), err)
			}
		}()
	}
}

// -------------------------------------------------------------------------
// TS 适配层: src/query/query.ts  query
// -------------------------------------------------------------------------
// 在传输打开后连接。查询保存官方 ServerSession，同一个 Server 可以由多个查询使用。
func (r *queryRunner) connectSdkMcpServer(name string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed || r.abortController.Err() != nil || r.sdkMcpSessions == nil {
		return &core.AbortError{}
	}
	server := r.sdkMcpServers[name]
	session, err := server.Connect(r.abortController, r.sdkMcpTransports[name], nil)
	if err != nil {
		return fmt.Errorf("connect in-process MCP server %q: %w", name, err)
	}
	r.sdkMcpSessions[name] = session
	return nil
}

func (r *queryRunner) closeSdkMcpServers() {
	r.sdkMcpOutboundMessages.End()
	r.mu.Lock()
	sessions := r.sdkMcpSessions
	r.sdkMcpSessions = nil
	r.mu.Unlock()
	for _, name := range slices.Sorted(maps.Keys(sessions)) {
		// -------------------------------------------------------------------------
		// TS 适配层: src/query/query-runner.ts  QueryRunner.performClose
		// -------------------------------------------------------------------------
		// 关闭当前查询的传输并取消在途调用。官方 SDK 在读取结束、回调返回后
		// 注销对应会话。查询关闭可以从工具回调内调用，因此不能等待回调结束。
		err := core.ObserveCloseStage(r.diagnostics, "query", "mcp_close", r.sdkMcpTransports[name].Close)
		if err != nil {
			r.record(fmt.Sprintf("[QueryRunner] error closing SDK MCP transport %q:", name), err)
		}
		internal_mcp.RejectAllPending(name, errors.New("SDK closing"), &r.pendingMcpResponses)
		// 结束官方会话的 keepalive。Close 在后台等待仍在执行的宿主回调。
		go func(session *mcp.ServerSession) {
			if err := session.Close(); err != nil {
				r.record(fmt.Sprintf("[QueryRunner] error closing SDK MCP session %q:", name), err)
			}
		}(sessions[name])
	}
}

func (r *queryRunner) flushBeforeEndInput() *utils.Future[struct{}] {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.endInputFlushPromise == nil {
		r.endInputFlushPromise = utils.StartFuture(r.abortController, func(ctx context.Context) (struct{}, error) {
			r.performFlushBeforeEndInput(ctx)
			return struct{}{}, nil
		})
	}
	return r.endInputFlushPromise
}

// -------------------------------------------------------------------------
// TS 适配层: src/query/query-runner.ts  QueryRunner.performFlushBeforeEndInput
// -------------------------------------------------------------------------
// ctx 属于查询生命周期。两个可选刷新同时运行，全部结算后按配置顺序报告首个错误。
func (r *queryRunner) performFlushBeforeEndInput(ctx context.Context) {
	defer r.endTransportInput()
	var drains []*utils.Future[struct{}]
	if r.initConfig.memory != nil {
		drains = append(drains, utils.StartFuture(ctx, func(ctx context.Context) (struct{}, error) {
			return struct{}{}, core.ObserveCloseStage(r.diagnostics, "query", "memory_flush", func() error { return r.FlushMemory(ctx) })
		}))
	}
	if r.initConfig.evolution != nil && r.initConfig.evolution.Skill != nil {
		drains = append(drains, utils.StartFuture(ctx, func(ctx context.Context) (struct{}, error) {
			return struct{}{}, core.ObserveCloseStage(r.diagnostics, "query", "skill_flush", func() error { return r.FlushSkillEvolution(ctx) })
		}))
	}
	var firstErr error
	for _, drain := range drains {
		if _, err := drain.Await(ctx); firstErr == nil {
			firstErr = err
		}
	}
	if firstErr != nil {
		r.record("[QueryRunner] post-turn flush before end input failed:", firstErr)
	}
}

func (r *queryRunner) endTransportInput() {
	r.mu.Lock()
	if r.inputEnded {
		r.mu.Unlock()
		return
	}
	r.inputEnded = true
	r.mu.Unlock()
	// 单轮结果可以在控制请求写入期间到达，结束 stdin 不阻挡 stdout 的排空。
	go func() {
		r.writeMu.Lock()
		defer r.writeMu.Unlock()
		r.mu.Lock()
		closed := r.closed
		r.mu.Unlock()
		if !closed {
			r.transport.EndInput()
		}
	}()
}

// Go 的控制请求、入站应答和用户输入可来自不同 goroutine。以同一把锁
// 串行调用自定义传输，与 TS 事件循环上逐次调用 write 的行为一致。
func (r *queryRunner) writeLocked(frame any) error {
	wire, err := json.Marshal(frame)
	if err != nil {
		return err
	}
	return r.transport.Write(string(wire))
}

// -------------------------------------------------------------------------
// TS 适配层: src/query/query-runner.ts  QueryRunner.request
// -------------------------------------------------------------------------
// opts.signal 由首参 ctx 表示，仅取消本次请求。已使用的 opts.timeoutMs 位于 payload 之后。
func (r *queryRunner) request(ctx context.Context, payload protocol.SDKControlRequestInner, timeoutMs float64) (map[string]json.RawMessage, error) {
	return r.requestWithOptions(ctx, payload, controlRequestOptions{timeoutMs: timeoutMs})
}

// -------------------------------------------------------------------------
// TS 适配层: src/query/query-runner.ts  QueryRunner.request
// -------------------------------------------------------------------------
// 共享握手结果由读取协程在必需的最后一个控制回执到达时公布。
type controlRequestOptions struct {
	timeoutMs            float64
	requestIDPrefix      string
	initializationResult *types.SDKControlInitializeResponse
}

func (r *queryRunner) requestWithOptions(ctx context.Context, payload protocol.SDKControlRequestInner, opts controlRequestOptions) (map[string]json.RawMessage, error) {
	await, err := r.beginControlRequest(ctx, payload, opts)
	if err != nil {
		return nil, err
	}
	return await()
}

// -------------------------------------------------------------------------
// TS 适配层: src/query/query-runner.ts  QueryRunner.request
// -------------------------------------------------------------------------
// 在调用方线程登记请求，允许调用方按顺序提交并独立等待回应。
func (r *queryRunner) beginControlRequest(ctx context.Context, payload protocol.SDKControlRequestInner, opts controlRequestOptions) (func() (map[string]json.RawMessage, error), error) {
	if ctx.Err() != nil {
		return nil, &core.AbortError{}
	}
	id := opts.requestIDPrefix + generateRequestID()
	envelope, subtype, err := createControlRequest(id, payload)
	if err != nil {
		return nil, err
	}
	future, complete := utils.NewFuture[map[string]json.RawMessage]()
	start := time.Now()
	pending := &pendingRequest{
		resolve:              func(value map[string]json.RawMessage) { complete(value, nil) },
		reject:               func(err error) { complete(nil, err) },
		subtype:              subtype,
		startedAt:            start,
		ctx:                  ctx,
		initializationResult: opts.initializationResult,
	}
	timeoutMs := opts.timeoutMs
	if timeoutMs > 0 && !math.IsInf(timeoutMs, 0) {
		pending.deadline = start.Add(utils.TimerDelayMillis(timeoutMs))
	}
	r.mu.Lock()
	if subtype == "initialize" {
		select {
		case <-r.initializationPromise.Done():
			r.mu.Unlock()
			return func() (map[string]json.RawMessage, error) {
				_, err := r.initializationPromise.Await(context.Background())
				return nil, err
			}, nil
		default:
		}
	}
	if r.readError != nil || r.closed {
		err := r.readError
		r.mu.Unlock()
		if err == nil {
			err = errors.New("Transport closed")
		}
		return nil, err
	}
	r.pendingRequests[id] = pending
	pending.queued = r.enqueueControlWriteLocked(controlWrite{requestID: id, frame: envelope})
	r.mu.Unlock()
	return func() (map[string]json.RawMessage, error) {
		var timeout <-chan time.Time
		if !pending.deadline.IsZero() {
			timer := time.NewTimer(time.Until(pending.deadline))
			defer timer.Stop()
			timeout = timer.C
		}
		var failure error
		timedOut := false
		select {
		case <-future.Done():
			return future.Await(context.Background())
		case <-ctx.Done():
			failure = &core.AbortError{}
		case <-timeout:
			timedOut = true
			code := core.CONTROL_REQUEST_TIMEOUT_CODE
			details := map[string]json.RawMessage{}
			for key, v := range map[string]any{
				"requestType": subtype,
				"timeoutMs":   timeoutMs,
				"elapsedMs":   time.Since(start).Milliseconds(),
			} {
				details[key], _ = json.Marshal(v)
			}
			failure = &core.ControlRequestError{
				RequestID: id,
				Message:   fmt.Sprintf("Control request %q timed out after %gms", subtype, timeoutMs),
				Code:      &code,
				Details:   details,
			}
		}
		r.mu.Lock()
		p := r.pendingRequests[id]
		if p != nil {
			if p.started {
				r.enqueueControlWriteLocked(controlWrite{frame: protocol.SDKControlCancelRequest{Type: "control_cancel_request", RequestID: id}})
			}
			r.settleRequestLocked(id, nil, failure)
		}
		r.mu.Unlock()
		if p != nil {
			if timedOut {
				r.record(fmt.Sprintf("[QueryRunner] control_request timed out request_id=%s subtype=%s timeout_ms=%g elapsed_ms=%d", id, subtype, timeoutMs, time.Since(start).Milliseconds()), nil)
			} else {
				r.record(fmt.Sprintf("[QueryRunner] control_request cancelled request_id=%s subtype=%s", id, subtype), nil)
			}
		}
		return future.Await(context.Background())
	}, nil
}

// -------------------------------------------------------------------------
// TS 适配层: src/query/query-runner.ts  QueryRunner.request
// -------------------------------------------------------------------------
// 自定义 Go 传输的 Write 可以阻塞。单个发送协程按 FIFO 排空请求和取消帧，
// 等待方独立计时。尚未交给传输的请求可以从链表直接撤回。
func (r *queryRunner) enqueueControlWriteLocked(write controlWrite) *list.Element {
	var element *list.Element
	if pending := r.pendingRequests[write.requestID]; pending != nil && pending.subtype == "initialize" {
		element = r.controlWrites.PushFront(write)
		close(r.initializeQueued)
	} else {
		element = r.controlWrites.PushBack(write)
	}
	if !r.controlWriterRunning {
		r.controlWriterRunning = true
		go r.drainControlWrites()
	}
	return element
}

func (r *queryRunner) drainControlWrites() {
	// Query 已交付句柄时，Initialize 仍可能正在打开传输。提前提交的控制
	// 请求可独立超时或撤回；只有打开成功并排好 initialize 帧后才实际写入。
	select {
	case <-r.initializeQueued:
	case <-r.readLoopPromise:
		return
	case <-r.abortController.Done():
		return
	}
	for {
		// 获得传输写锁后再认领队首，此前等待方仍可撤回整帧。
		r.writeMu.Lock()
		r.mu.Lock()
		head := r.controlWrites.Front()
		if head == nil {
			r.controlWriterRunning = false
			r.mu.Unlock()
			r.writeMu.Unlock()
			return
		}
		write := r.controlWrites.Remove(head).(controlWrite)
		p := r.pendingRequests[write.requestID]
		var inbound *pendingInboundRequest
		if p != nil {
			p.queued = nil
			p.started = p.ctx.Err() == nil && (p.deadline.IsZero() || time.Now().Before(p.deadline))
		}
		send := write.requestID == "" || p != nil && p.started
		if write.inboundID != nil {
			pending := r.pendingInboundRequests[*write.inboundID]
			ownsResponse := pending != nil && pending.queued == head
			send = ownsResponse && !r.closed && r.abortController.Err() == nil
			if ownsResponse {
				inbound = pending
				delete(r.pendingInboundRequests, *write.inboundID)
			}
		}
		r.mu.Unlock()
		var err error
		if send {
			err = r.writeLocked(write.frame)
		}
		r.writeMu.Unlock()
		if send && p != nil {
			status := "sent"
			if err != nil {
				status = "send failed"
			}
			r.record(fmt.Sprintf("[QueryRunner] control_request %s request_id=%s subtype=%s", status, write.requestID, p.subtype), nil)
		}
		if send && inbound != nil && err == nil {
			status := "success"
			if response, ok := write.frame.(protocol.SDKControlResponse); ok {
				if _, failed := response.Response.(protocol.ControlErrorResponse); failed {
					status = "error"
				}
			}
			r.record(fmt.Sprintf("[QueryRunner] inbound control_response sent request_id=%s subtype=%s status=%s duration_ms=%d", *write.inboundID, inbound.subtype, status, time.Since(inbound.startedAt).Milliseconds()), nil)
		}
		if send && err != nil && write.requestID == "" && write.inboundID == nil {
			r.record("[QueryRunner] Failed to send control_cancel_request", nil)
		}
		if err != nil && write.requestID != "" {
			r.settleRequest(write.requestID, nil, err)
		}
	}
}

func (r *queryRunner) settleRequest(id string, data map[string]json.RawMessage, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.settleRequestLocked(id, data, err)
}

func (r *queryRunner) settleRequestLocked(id string, data map[string]json.RawMessage, err error) {
	p, ok := r.pendingRequests[id]
	if !ok {
		return
	}
	if p.queued != nil {
		r.controlWrites.Remove(p.queued)
	}
	delete(r.pendingRequests, id)
	// 依入站顺序公布最终握手结果，使紧随应答到达的 EOF 不会抢先完成握手。
	if p.initializationResult != nil && err == nil {
		err = r.finishInitializationLocked(p, data)
	}
	if p.subtype == "reload_plugins" && err == nil {
		var result types.SDKControlReloadPluginsResponse
		err = decodeControlResponse(data, &result)
		if err == nil {
			// -------------------------------------------------------------------------
			// TS 适配层: src/query/query-runner.ts  QueryRunner.reloadPlugins
			// -------------------------------------------------------------------------
			// 在读循环内更新快照，保留此回执与 commands_changed 帧的顺序。
			r.latestCommands = slices.Clone(result.Commands)
		}
	}
	if err != nil {
		p.reject(err)
	} else {
		p.resolve(data)
	}
}

// -------------------------------------------------------------------------
// TS 适配层: src/query/query-runner.ts  QueryRunner.performInitialize, QueryRunner.startInitialization
// -------------------------------------------------------------------------
// 读取协程解析初始回执并按顺序校验能力。启用启动控制时，等待最后一个回执才放行输入。
func (r *queryRunner) finishInitializationLocked(p *pendingRequest, data map[string]json.RawMessage) error {
	result := p.initializationResult
	switch p.subtype {
	case "initialize":
		if data == nil {
			return errors.New("Failed to receive initialization response")
		}
		if err := decodeControlResponse(data, result); err != nil {
			return err
		}
		r.readSDKRuntimeRequesters(data)
		r.latestCommands = slices.Clone(result.Commands)
		r.cliCapabilities = nil
		if result.Capabilities != nil {
			r.cliCapabilities = slices.Clone(*result.Capabilities)
		}
		if v := r.initConfig.asyncUserInteraction; v != nil && *v && (!slices.Contains(r.cliCapabilities, "async_user_interaction_v1") || result.AsyncUserInteraction == nil) {
			return &core.UnsupportedCliCapabilityError{Capability: "async_user_interaction_v1"}
		}
		if r.initConfig.goalMaxTurns != nil {
			if err := r.assertGoalMaxTurnsCapabilities(r.initConfig.goalMaxTurns); err != nil {
				return err
			}
		}
		if r.initConfig.hostActions != nil && !slices.Contains(r.cliCapabilities, hostActionCapability) {
			return &core.UnsupportedCliCapabilityError{Capability: hostActionCapability}
		}
		if r.initConfig.planMode != nil {
			if !slices.Contains(r.cliCapabilities, planModeCapability) {
				return &core.UnsupportedCliCapabilityError{Capability: planModeCapability}
			}
			return nil
		}
	case "set_goal_max_turns":
		if _, err := decodeGoalMaxTurns(data); err != nil {
			return err
		}
	}
	unlimitedGoal := r.initConfig.goalMaxTurns != nil && *r.initConfig.goalMaxTurns == -1
	if p.subtype != "set_goal_max_turns" && r.initConfig.requireSessionStoreForkBarrier {
		if result.Capabilities == nil || !slices.Contains(*result.Capabilities, sessionStoreForkBarrierCapability) {
			return &core.UnsupportedCliCapabilityError{Capability: sessionStoreForkBarrierCapability}
		}
		// -------------------------------------------------------------------------
		// TS 适配层: src/query/query-runner.ts  QueryRunner.performInitialize, QueryRunner.startInitialization
		// -------------------------------------------------------------------------
		// 在对应回执中登记屏障并保留能力快照。等待写入期间读取协程继续收帧。
		// 屏障位于 Plan Mode 与无限 Goal 的初始化控制之间。
		r.sessionStoreForkBarrier = utils.StartFuture(r.abortController, func(ctx context.Context) (struct{}, error) {
			err := r.completeSessionStoreForkBarrier(ctx)
			if err != nil {
				r.failInitialization(err)
			} else if !unlimitedGoal {
				r.completeInitialization(*result, nil)
			}
			return struct{}{}, err
		})
		return nil
	}
	if p.subtype != "set_goal_max_turns" && unlimitedGoal {
		return nil
	}
	r.completeInitialization(*result, nil)
	return nil
}

// -------------------------------------------------------------------------
// TS 适配层: src/query/query-runner.ts  QueryRunner.handleControlResponse
// -------------------------------------------------------------------------
// 调用方已识别控制帧，直接传入其中的 response 联合。
func (r *queryRunner) handleControlResponse(body protocol.ControlResponseBody) {
	switch v := body.(type) {
	case protocol.ControlSuccessResponse:
		r.handleControlResponse(&v)
	case protocol.ControlErrorResponse:
		r.handleControlResponse(&v)
	case *protocol.ControlSuccessResponse:
		var data map[string]json.RawMessage
		if v.Response != nil {
			data = *v.Response
		}
		r.mu.Lock()
		pending := r.pendingRequests[v.RequestID]
		r.settleRequestLocked(v.RequestID, data, nil)
		r.mu.Unlock()
		r.recordControlResponse(v.RequestID, "success", pending)
	case *protocol.ControlErrorResponse:
		err := &core.ControlRequestError{
			RequestID: v.RequestID,
			Message:   v.Error,
			Code:      v.Code,
			Retryable: v.Retryable != nil && *v.Retryable,
		}
		if v.Details != nil {
			err.Details = *v.Details
		}
		r.mu.Lock()
		pending := r.pendingRequests[v.RequestID]
		r.settleRequestLocked(v.RequestID, nil, err)
		r.mu.Unlock()
		r.recordControlResponse(v.RequestID, "error", pending)
		if pending != nil && v.PendingPermissionRequests != nil {
			r.processPendingPermissionRequests(*v.PendingPermissionRequests)
		}
	}
}

func (r *queryRunner) recordControlResponse(requestID, status string, pending *pendingRequest) {
	if pending == nil {
		r.record(fmt.Sprintf("[QueryRunner] unmatched control_response received request_id=%s status=%s", requestID, status), nil)
		return
	}
	r.record(fmt.Sprintf("[QueryRunner] control_response received request_id=%s subtype=%s status=%s duration_ms=%d", requestID, pending.subtype, status, time.Since(pending.startedAt).Milliseconds()), nil)
}

func (r *queryRunner) processPendingPermissionRequests(requests []protocol.SDKControlRequest) {
	for _, request := range requests {
		switch request.Request.(type) {
		case protocol.SDKControlPermissionRequest, *protocol.SDKControlPermissionRequest:
			r.handleControlRequest(request)
		}
	}
}

// -------------------------------------------------------------------------
// TS 适配层: src/query/query-runner.ts  QueryRunner.handleControlRequest
// -------------------------------------------------------------------------
// 在读取下一帧前登记取消入口，随后在独立协程中调用宿主。
func (r *queryRunner) handleControlRequest(req protocol.SDKControlRequest) {
	startedAt := time.Now()
	subtype := "unknown"
	if literal, ok := req.Request.(interface{ JSONLiteral() string }); ok {
		subtype = strings.Trim(literal.JSONLiteral(), `"`)
	}
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return
	}
	r.cancelInboundRequestLocked(req.RequestID)
	ctx, cancel := context.WithCancel(r.abortController)
	pending := &pendingInboundRequest{
		cancel:    cancel,
		startedAt: startedAt,
		subtype:   subtype,
	}
	r.pendingInboundRequests[req.RequestID] = pending
	r.mu.Unlock()
	r.record(fmt.Sprintf("[QueryRunner] inbound control_request received request_id=%s subtype=%s", req.RequestID, subtype), nil)

	process := r.prepareMcpControlRequest(ctx, req.Request)
	if process == nil {
		process = func() (any, error) { return r.processControlRequest(ctx, req) }
	}
	go func() {
		defer cancel()
		result, err := process()
		var response protocol.SDKControlResponse
		if err == nil {
			response, err = createControlResponse(req.RequestID, result)
		}
		if err != nil {
			message, code := normalizeControlError(err)
			response = createControlErrorResponse(req.RequestID, message, code)
		}
		r.mu.Lock()
		defer r.mu.Unlock()
		if r.pendingInboundRequests[req.RequestID] != pending {
			return
		}
		if !r.closed && ctx.Err() == nil {
			pending.queued = r.enqueueControlWriteLocked(controlWrite{frame: response, inboundID: &req.RequestID})
		} else {
			delete(r.pendingInboundRequests, req.RequestID)
		}
	}()
}

// -------------------------------------------------------------------------
// TS 适配层: src/query/query-runner.ts  QueryRunner.processControlRequest.mcp_message
// -------------------------------------------------------------------------
// 在控制帧读取协程按到达顺序投递，独立协程等待每条请求的回包。
func (r *queryRunner) prepareMcpControlRequest(ctx context.Context, inner protocol.SDKControlRequestInner) func() (any, error) {
	var serverName string
	var message json.RawMessage
	switch req := inner.(type) {
	case protocol.SDKControlMcpMessageByType:
		serverName, message = req.ServerName, req.Message
	case *protocol.SDKControlMcpMessageByType:
		serverName, message = req.ServerName, req.Message
	case protocol.SDKControlMcpMessageBySubtype:
		serverName, message = req.ServerName, req.Message
	case *protocol.SDKControlMcpMessageBySubtype:
		serverName, message = req.ServerName, req.Message
	default:
		return nil
	}
	transport := r.sdkMcpTransports[serverName]
	if transport == nil {
		return func() (any, error) { return nil, fmt.Errorf("Unknown in-process MCP server: %s", serverName) }
	}
	await, err := internal_mcp.BeginMcpRequest(ctx, serverName, message, transport, &r.pendingMcpResponses)
	return func() (any, error) {
		if err != nil {
			return nil, err
		}
		response, err := await()
		if err != nil {
			return nil, err
		}
		return struct {
			McpResponse json.RawMessage `json:"mcp_response"`
		}{McpResponse: response}, nil
	}
}

func (r *queryRunner) handleControlCancelRequest(id string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.cancelInboundRequestLocked(id)
}

func (r *queryRunner) cancelInboundRequestLocked(id string) {
	if pending := r.pendingInboundRequests[id]; pending != nil {
		pending.cancel()
		if pending.queued != nil {
			r.controlWrites.Remove(pending.queued)
		}
		delete(r.pendingInboundRequests, id)
	}
}

// -------------------------------------------------------------------------
// TS 适配层: src/query/query-runner.ts  QueryRunner.performClose
// -------------------------------------------------------------------------
// EOF 和 Close 都回收入站请求，回调使用同一个请求级 context。
func (r *queryRunner) cancelInboundRequestsLocked() {
	for id, pending := range r.pendingInboundRequests {
		pending.cancel()
		delete(r.pendingInboundRequests, id)
	}
}

// -------------------------------------------------------------------------
// TS 适配层: src/query/query-runner.ts  QueryRunner.validateProtocolHandshake
// -------------------------------------------------------------------------
// 握手校验只读 initMsg.protocol_version，nil 表示旧 CLI 未公告版本。
func (r *queryRunner) validateProtocolHandshake(version *string) error {
	if r.protocolHandshakeValidated {
		return nil
	}
	r.protocolHandshakeValidated = true
	if version == nil || *version == "" {
		r.record("CLI did not announce protocol_version", nil)
		return nil
	}
	cliMajor, cliMinor, cliOK := parseSemverMajorMinor(*version)
	sdkMajor, sdkMinor, sdkOK := parseSemverMajorMinor(protocol.WIRE_PROTOCOL_VERSION)
	if !cliOK || !sdkOK {
		r.record("Could not parse protocol_version "+*version, nil)
		return nil
	}
	if cliMajor != sdkMajor {
		return &core.ProtocolVersionMismatchError{CLIProtocolVersion: *version, SDKProtocolVersion: protocol.WIRE_PROTOCOL_VERSION}
	}
	if len(cliMinor) < len(sdkMinor) || len(cliMinor) == len(sdkMinor) && cliMinor < sdkMinor {
		r.record("CLI protocol_version "+*version+" is older than "+protocol.WIRE_PROTOCOL_VERSION, nil)
	}
	return nil
}

// -------------------------------------------------------------------------
// TS 适配层: src/query/query-runner.ts  QueryRunner.processControlRequest
// -------------------------------------------------------------------------
// 协议联合已解码的权限及询问分支直接分派。SDK 专有的取凭据消息延迟解码。
func (r *queryRunner) processControlRequest(ctx context.Context, req protocol.SDKControlRequest) (result any, err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			result, err = nil, fmt.Errorf("%v", recovered)
		}
	}()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	switch inner := req.Request.(type) {
	case protocol.SDKControlPermissionRequest:
		return r.processPermissionRequest(ctx, &inner)
	case *protocol.SDKControlPermissionRequest:
		return r.processPermissionRequest(ctx, inner)
	case protocol.SDKControlElicitationPrompt:
		return r.processElicitationRequest(ctx, &inner)
	case *protocol.SDKControlElicitationPrompt:
		return r.processElicitationRequest(ctx, inner)
	case protocol.SDKControlElicitationResponse:
		return r.processElicitationRequest(ctx, &inner)
	case *protocol.SDKControlElicitationResponse:
		return r.processElicitationRequest(ctx, inner)
	}
	data, err := json.Marshal(req.Request)
	if err != nil {
		return nil, err
	}
	var fields map[string]json.RawMessage
	if err = json.Unmarshal(data, &fields); err != nil {
		return nil, err
	}
	subtype := getControlRequestSubtype(fields)
	switch subtype {
	case "resolve_session_artifacts":
		if r.resolveSessionArtifacts == nil {
			return nil, errors.New("resolve_session_artifacts_unavailable: No resolveSessionArtifacts callback configured")
		}
		var request protocol.SDKControlResolveSessionArtifactsRequest
		if err := json.Unmarshal(data, &request); err != nil {
			return nil, err
		}
		if request.LocalSessionID == "" || request.CWD == "" {
			return nil, errors.New("resolve_session_artifacts requires local_session_id and cwd")
		}
		// -------------------------------------------------------------------------
		// TS 适配层: src/query/query-runner.ts  QueryRunner.processControlRequest
		// -------------------------------------------------------------------------
		// awaitAbortable 由 Future 承接。ctx 约束本次应答等待，冻结的回调签名无取消参数。
		future := utils.StartFuture(ctx, func(context.Context) (result types.ResolveSessionArtifactsResult, err error) {
			defer func() {
				if recovered := recover(); recovered != nil {
					err = fmt.Errorf("%v", recovered)
				}
			}()
			return r.resolveSessionArtifacts(request.LocalSessionID, request.CWD)
		})
		result, err := future.Await(ctx)
		if err != nil {
			return nil, err
		}
		return artifacts.NormalizeResolveSessionArtifactsResult(result)
	case "fetch_job_token":
		if r.fetchJobToken == nil {
			return nil, errors.New("job_token_unavailable: No fetchJobToken callback configured")
		}
		request := types.FetchJobTokenWireRequest{Reason: types.JobTokenReasonInitial}
		if err := json.Unmarshal(data, &request); err != nil {
			return nil, err
		}
		token, err := r.fetchJobToken(ctx, types.JobTokenRequest{
			RequestID: req.RequestID,
			Reason:    request.Reason,
			SessionID: request.SessionID,
		})
		if err != nil {
			return nil, err
		}
		if token == nil || token.Token == "" {
			return nil, errors.New("job_token_unavailable: Host did not provide a Job Token")
		}
		if token.ExpiresAt != nil && (math.IsNaN(*token.ExpiresAt) || math.IsInf(*token.ExpiresAt, 0) || *token.ExpiresAt < 1_000_000_000_000) {
			return nil, errors.New("job_token_unavailable: expiresAt must be a Unix timestamp in milliseconds")
		}
		reason := "unknown"
		switch request.Reason {
		case types.JobTokenReasonInitial, types.JobTokenReasonExpiring, types.JobTokenReasonUnauthorized:
			reason = string(request.Reason)
		}
		r.record("[QueryRunner] fetch_job_token fulfilled: reason="+reason, nil)
		return types.FetchJobTokenWireResponse{Token: token.Token, ExpiresAt: token.ExpiresAt}, nil
	case "fetch_service_account_token":
		if r.fetchServiceAccountToken == nil {
			return nil, errors.New("service_account_token_unavailable: No fetchServiceAccountToken callback configured")
		}
		token, err := r.fetchServiceAccountToken()
		if err != nil {
			return nil, err
		}
		if token == nil || token.Token == "" {
			return nil, errors.New("service_account_token_unavailable: Host did not provide a Service Account token")
		}
		if token.ExpiresAt != nil && (math.IsNaN(*token.ExpiresAt) || math.IsInf(*token.ExpiresAt, 0) || *token.ExpiresAt < 1_000_000_000_000) {
			return nil, errors.New("service_account_token_unavailable: expiresAt must be a Unix timestamp in milliseconds")
		}
		r.record("[QueryRunner] fetch_service_account_token fulfilled", nil)
		return types.FetchServiceAccountTokenWireResponse{Token: token.Token, ExpiresAt: token.ExpiresAt}, nil
	case "hook_callback":
		var wire struct {
			CallbackID string          `json:"callback_id"`
			Input      json.RawMessage `json:"input"`
			ToolUseID  *string         `json:"tool_use_id"`
		}
		if err := json.Unmarshal(data, &wire); err != nil {
			return nil, err
		}
		if wire.CallbackID == "" {
			return nil, errors.New("Hook callback missing callback_id")
		}
		input, err := types.DecodeHookInput(wire.Input)
		if err != nil {
			return nil, err
		}
		return r.invokeRegisteredHookCallback(ctx, wire.CallbackID, input, wire.ToolUseID)
	case "memory_should_generate":
		var wire protocol.SDKControlMemoryShouldGenerateRequest
		if err := json.Unmarshal(data, &wire); err != nil {
			return nil, err
		}
		if wire.CallbackID == "" {
			return nil, errors.New("Memory shouldGenerate request missing callbackId")
		}
		if r.memoryCallbacks != nil {
			if callback := r.memoryCallbacks.ShouldGenerateCallbacks[wire.CallbackID]; callback != nil {
				return callback(ctx, wire.Input)
			}
		}
		return nil, fmt.Errorf("Unknown memory shouldGenerate callback: %s", wire.CallbackID)
	case "skill_evolution_should_review":
		var wire protocol.SDKControlSkillEvolutionShouldReviewRequest
		if err := json.Unmarshal(data, &wire); err != nil {
			return nil, err
		}
		if wire.CallbackID == "" {
			return nil, errors.New("Skill evolution shouldReview request missing callbackId")
		}
		if r.skillEvolutionCallbacks != nil {
			if callback := r.skillEvolutionCallbacks.ShouldReviewCallbacks[wire.CallbackID]; callback != nil {
				return callback(ctx, wire.Input)
			}
		}
		return nil, fmt.Errorf("Unknown skill evolution shouldReview callback: %s", wire.CallbackID)
	case "elicitation_response":
		var wire struct {
			protocol.SDKControlElicitationPrompt
			Message *string `json:"message"`
			Prompt  *string `json:"prompt"`
		}
		if err := json.Unmarshal(data, &wire); err != nil {
			return nil, err
		}
		if wire.Message != nil {
			wire.SDKControlElicitationPrompt.Message = *wire.Message
		} else if wire.Prompt != nil {
			wire.SDKControlElicitationPrompt.Message = *wire.Prompt
		}
		return r.processElicitationRequest(ctx, &wire.SDKControlElicitationPrompt)
	case "get_model_policy":
		response := protocol.SDKControlGetModelPolicyResponse{}
		if r.resolveModel == nil {
			return response, nil
		}
		var wire protocol.SDKControlGetModelPolicyRequest
		if err := json.Unmarshal(data, &wire); err != nil {
			return nil, err
		}
		models := []types.ModelInfo{}
		if wire.Models != nil {
			models = *wire.Models
		}
		request := types.ModelPolicyContext{
			Purpose:         wire.Purpose,
			SessionID:       wire.SessionID,
			TurnIndex:       wire.TurnIndex,
			AgentID:         wire.AgentID,
			AgentType:       wire.AgentType,
			ResolvedModel:   wire.ResolvedModel,
			AvailableModels: models,
		}
		// -------------------------------------------------------------------------
		// TS 适配层: src/query/query-runner.ts  QueryRunner.processControlRequest
		// -------------------------------------------------------------------------
		// Future 承接宿主回调，ctx 只取消本次应答的等待。公开回调无取消参数。
		future := utils.StartFuture(ctx, func(context.Context) (result *types.ModelPolicyResult, err error) {
			defer func() {
				if recovered := recover(); recovered != nil {
					result, err = nil, fmt.Errorf("%v", recovered)
				}
			}()
			return r.resolveModel(request)
		})
		timeoutMs := r.resolveModelTimeoutMs
		result, err := utils.AwaitWithTimeout(ctx, future, utils.TimerDelayMillis(timeoutMs), &core.ModelPolicyTimeoutError{TimeoutMs: timeoutMs})
		if err != nil {
			return nil, err
		}
		if result == nil {
			return response, nil
		}
		if result.Parameters != nil {
			data, err := json.Marshal(result.Parameters)
			if err != nil {
				return nil, err
			}
			if err := json.Unmarshal(data, &response.Parameters); err != nil {
				return nil, err
			}
		}
		switch selectedModel := result.Model.(type) {
		case types.ModelPolicyModelID:
			model := string(selectedModel)
			response.Model = &model
		case *types.ModelPolicyModelID:
			if selectedModel != nil {
				model := string(*selectedModel)
				response.Model = &model
			}
		case types.ModelPolicyCustomModel:
			response.Model, response.CustomModel = modelPolicyCustomCredentials(selectedModel)
		case *types.ModelPolicyCustomModel:
			if selectedModel != nil {
				response.Model, response.CustomModel = modelPolicyCustomCredentials(*selectedModel)
			}
		}
		if result.TaskID != nil {
			if taskID := strings.Trim(*result.TaskID, utils.ECMAScriptWhitespace); taskID != "" {
				response.TaskID = &taskID
			}
		}
		if result.SubTask != nil {
			if subTask := strings.Trim(*result.SubTask, utils.ECMAScriptWhitespace); subTask != "" {
				response.SubTask = &subTask
			}
		}
		return response, nil
	default:
		return nil, fmt.Errorf("Unhandled control request subtype: %s", subtype)
	}
}

// -------------------------------------------------------------------------
// TS 适配层: src/query/query-runner.ts  QueryRunner.processControlRequest
// -------------------------------------------------------------------------
// Go 的联合分支可用值或指针表示，共享一次凭证拆分。
func modelPolicyCustomCredentials(selected types.ModelPolicyCustomModel) (*string, *protocol.CustomModel) {
	credentials := selected.CustomModel
	credentials.Model = nil
	if credentials.Style == nil {
		style := "openai"
		credentials.Style = &style
	}
	return &selected.Model, &credentials
}

// -------------------------------------------------------------------------
// TS 适配层: src/query/query-runner.ts  QueryRunner.processControlRequest
// -------------------------------------------------------------------------
// can_use_tool 分支将协议建议转换为 SDK 专有联合，并用本请求的 ctx 承接 signal。
func (r *queryRunner) processPermissionRequest(ctx context.Context, req *protocol.SDKControlPermissionRequest) (types.PermissionResult, error) {
	if r.canUseTool == nil {
		return nil, errors.New("canUseTool callback is not provided.")
	}
	input := make(map[string]any, len(req.Input))
	for name, raw := range req.Input {
		var value any
		decoder := json.NewDecoder(bytes.NewReader(raw))
		decoder.UseNumber()
		if err := decoder.Decode(&value); err != nil {
			return nil, err
		}
		input[name] = value
	}
	options := types.CanUseToolOptions{
		BlockedPath:    req.BlockedPath,
		DecisionReason: req.DecisionReason,
		Title:          req.Title,
		DisplayName:    req.DisplayName,
		Description:    req.Description,
		ToolUseID:      req.ToolUseID,
		AgentID:        req.AgentID,
		PermissionKind: req.PermissionKind,
		Details:        req.Details,
	}
	if req.Options != nil {
		options.PermissionOptions = *req.Options
	}
	if req.PermissionSuggestions != nil {
		options.Suggestions = make([]types.PermissionUpdate, 0, len(*req.PermissionSuggestions))
		for _, suggestion := range *req.PermissionSuggestions {
			update, err := types.SDKPermissionUpdate(suggestion)
			if err != nil {
				return nil, err
			}
			options.Suggestions = append(options.Suggestions, update)
		}
	}
	result, err := r.canUseTool(ctx, req.ToolName, input, options)
	if err != nil {
		return nil, err
	}
	switch permission := result.(type) {
	case types.AllowPermissionResult:
		result = &permission
	case types.DenyPermissionResult:
		result = &permission
	}
	switch permission := result.(type) {
	case *types.AllowPermissionResult:
		if permission != nil {
			allow := *permission
			if allow.UpdatedInput == nil || *allow.UpdatedInput == nil {
				allow.UpdatedInput = &input
			}
			allow.ToolUseID = &req.ToolUseID
			return allow, nil
		}
	case *types.DenyPermissionResult:
		if permission != nil {
			if permission.Message == "" {
				return nil, errors.New("Permission deny result must include a message.")
			}
			deny := *permission
			deny.ToolUseID = &req.ToolUseID
			return deny, nil
		}
	}
	return nil, errors.New("Permission callback must return an allow or deny result.")
}

// -------------------------------------------------------------------------
// TS 适配层: src/query/query-runner.ts  QueryRunner.processControlRequest
// -------------------------------------------------------------------------
// elicitation 和 elicitation_response 两种请求共用同一个宿主回调。
func (r *queryRunner) processElicitationRequest(ctx context.Context, req protocol.SDKControlElicitationRequest) (types.ElicitationResult, error) {
	if r.onElicitation == nil {
		return types.ElicitationResult{Action: "cancel"}, nil
	}
	var request types.ElicitationRequest
	switch inner := req.(type) {
	case *protocol.SDKControlElicitationPrompt:
		request = types.ElicitationRequest{
			ServerName:      inner.McpServerName,
			Message:         inner.Message,
			URL:             inner.URL,
			ElicitationID:   inner.ElicitationID,
			RequestedSchema: inner.RequestedSchema,
			Title:           inner.Title,
			DisplayName:     inner.DisplayName,
			Description:     inner.Description,
		}
		if inner.Mode != nil {
			mode := string(*inner.Mode)
			request.Mode = &mode
		}
	case *protocol.SDKControlElicitationResponse:
		request = types.ElicitationRequest{Message: inner.Prompt, ElicitationID: &inner.ElicitationID}
	}
	return r.onElicitation(ctx, request)
}

func (r *queryRunner) record(msg string, cause error) {
	if r.diagnostics != nil {
		// -------------------------------------------------------------------------
		// TS 适配层: src/query/query-runner.ts  QueryRunner.readMessages, QueryRunner.request
		// -------------------------------------------------------------------------
		// 宿主 stderr 回调可以等待 Close。通知协程与传输解耦，按登记顺序投递日志。
		r.enqueueCallback(func() { r.diagnostics.Record(msg, cause) })
	}
}

func (r *queryRunner) failInitialization(err error) {
	if r.rejectInitialization(err) {
		r.mu.Lock()
		r.rejectRequestsLocked(err)
		r.mu.Unlock()
	}
}

func (r *queryRunner) rejectRequestsLocked(err error) {
	r.cancelInboundRequestsLocked()
	r.controlWrites.Init()
	for id, p := range r.pendingRequests {
		p.reject(err)
		delete(r.pendingRequests, id)
	}
}

// -------------------------------------------------------------------------
// TS 适配层: src/query/query-runner.ts  QueryRunner.performInitialize
// -------------------------------------------------------------------------
// TS 在握手时扩展请求正文，modelPolicyProvider 使用独立字段显式公告启用状态。
type initializeControlRequest struct {
	protocol.SDKControlInitializeRequest
	ModelPolicyProvider bool `json:"modelPolicyProvider"`
}

func (r *queryRunner) performInitialize() {
	enabled, timeoutMs := true, float64(initializeTimeoutMs)
	payload := initializeControlRequest{
		SDKControlInitializeRequest: protocol.SDKControlInitializeRequest{
			SupportsCatalogReadyInitialize: &enabled,
			SupportsAvailableModelsUpdate:  &enabled,
			SupportsCommandsChanged:        &enabled,
			InitializeTimeoutMs:            &timeoutMs,
		},
		ModelPolicyProvider: r.resolveModel != nil,
	}
	// -------------------------------------------------------------------------
	// TS 适配层: src/query/query-runner.ts  QueryRunner.performInitialize
	// -------------------------------------------------------------------------
	// Go map 无插入顺序，按事件名稳定分配 ID，每个事件的匹配器和回调仍按注册顺序。
	type hookRegistration = struct {
		HookCallbackIDs []string `json:"hookCallbackIds"`
		Timeout         *float64 `json:"timeout,omitempty"`
		Matcher         *string  `json:"matcher,omitempty"`
	}
	hookRegistrations := make(map[protocol.HookEvent][]hookRegistration)
	r.mu.Lock()
	if !r.closed {
		for _, event := range slices.Sorted(maps.Keys(r.hooks)) {
			for _, matcher := range r.hooks[event] {
				ids := make([]string, 0, len(matcher.Hooks))
				for _, hook := range matcher.Hooks {
					id := fmt.Sprintf("hook_%d", r.nextHookCallbackID)
					r.nextHookCallbackID++
					r.hookCallbacks[id] = hook
					ids = append(ids, id)
				}
				if len(ids) > 0 {
					name := protocol.HookEvent(event)
					hookRegistrations[name] = append(hookRegistrations[name], hookRegistration{
						HookCallbackIDs: ids,
						Timeout:         matcher.Timeout,
						Matcher:         matcher.Matcher,
					})
				}
			}
		}
	}
	r.mu.Unlock()
	if len(hookRegistrations) > 0 {
		payload.Hooks = &hookRegistrations
	}
	if r.initConfig.independentPlanModeControls {
		payload.IndependentPlanModeControls = &enabled
	}
	if v := r.initConfig.includeShellProgress; v != nil && *v {
		payload.IncludeShellProgress = &enabled
	}
	payload.SystemPrompt = r.initConfig.systemPrompt
	payload.AppendSystemPrompt = r.initConfig.appendSystemPrompt
	payload.PromptSuggestions = r.initConfig.promptSuggestions
	payload.AsyncUserInteraction = r.initConfig.asyncUserInteraction
	payload.EnableFileCheckpointing = r.initConfig.enableFileCheckpointing
	if r.initConfig.hostActions != nil {
		payload.HostActions = &struct{}{}
	}
	if r.initConfig.goalMaxTurns != nil && *r.initConfig.goalMaxTurns != -1 {
		payload.GoalMaxTurns = r.initConfig.goalMaxTurns
	}
	if r.initConfig.independentPlanModeControls && r.initConfig.permissionMode != nil {
		mode := protocol.PermissionMode(*r.initConfig.permissionMode)
		payload.PermissionMode = &mode
	}
	if r.initConfig.modelRequestPatches != nil {
		payload.ModelRequestPatches = &r.initConfig.modelRequestPatches
	}
	if r.resolveSessionArtifacts != nil {
		payload.ResolveSessionArtifacts = &enabled
	}
	if r.initConfig.agents != nil {
		payload.Agents = &r.initConfig.agents
	}
	payload.Skills = r.initConfig.skills
	payload.Memory = r.initConfig.memory
	payload.Evolution = r.initConfig.evolution
	if r.initConfig.mcpRequestMeta != nil {
		payload.McpRequestMeta = &r.initConfig.mcpRequestMeta
	}
	if len(r.sdkMcpServers) > 0 {
		names := slices.Sorted(maps.Keys(r.sdkMcpServers))
		payload.SDKMcpServers = &names
		if len(r.initConfig.sdkMcpToolOverrides) > 0 {
			payload.SDKMcpToolOverrides = &r.initConfig.sdkMcpToolOverrides
		}
		if len(r.initConfig.sdkMcpPolicyExempts) > 0 {
			payload.SDKMcpPolicyExempts = &r.initConfig.sdkMcpPolicyExempts
		}
		if len(r.initConfig.sdkMcpDeferredServers) > 0 {
			payload.SDKMcpDeferredServers = &r.initConfig.sdkMcpDeferredServers
		}
		for _, name := range names {
			if err := r.connectSdkMcpServer(name); err != nil {
				r.failInitialization(err)
				return
			}
		}
	}
	var result types.SDKControlInitializeResponse
	_, err := r.requestWithOptions(r.abortController, payload, controlRequestOptions{
		timeoutMs: initializeTimeoutMs, initializationResult: &result,
	})
	if err == nil {
		err = r.applyInitialSessionControls(&result)
	}
	if err != nil {
		r.failInitialization(err)
	}
}

// -------------------------------------------------------------------------
// TS 适配层: src/query/query-runner.ts  QueryRunner.performInitialize, QueryRunner.startInitialization
// -------------------------------------------------------------------------
// 控制请求使用握手公告验证后的会话上下文，最后一条回执完成对宿主公开的初始化。
func (r *queryRunner) applyInitialSessionControls(result *types.SDKControlInitializeResponse) error {
	maxTurns := r.initConfig.goalMaxTurns
	unlimited := maxTurns != nil && *maxTurns == -1
	if mode := r.initConfig.planMode; mode != nil {
		opts := controlRequestOptions{timeoutMs: r.controlRequestTimeoutMs}
		if !unlimited || r.initConfig.requireSessionStoreForkBarrier {
			opts.initializationResult = result
		}
		if _, err := r.requestWithOptions(r.abortController, protocol.SDKControlSetPlanModeRequest{Active: *mode}, opts); err != nil {
			return err
		}
	}
	if unlimited {
		if r.initConfig.requireSessionStoreForkBarrier {
			r.mu.Lock()
			barrier := r.sessionStoreForkBarrier
			r.mu.Unlock()
			if _, err := barrier.Await(r.abortController); err != nil {
				return err
			}
		}
		_, err := r.requestGoalMaxTurnsUpdate(r.abortController, maxTurns, result)
		return err
	}
	return nil
}

// completeSessionStoreForkBarrier 的 ctx 约束本次启动对存储提交的等待。
func (r *queryRunner) completeSessionStoreForkBarrier(ctx context.Context) error {
	if r.transcriptMirrorBatcher == nil {
		return errors.New("SessionStore Fork persistence barrier requires a transcript mirror.")
	}
	if err := r.transcriptMirrorBatcher.CompleteBarrier(ctx); err != nil {
		return err
	}
	r.mu.Lock()
	r.sessionStoreForkBarrierComplete = true
	r.mu.Unlock()
	return nil
}

func (r *queryRunner) flushTranscriptMirrorForLifecycle() error {
	if r.transcriptMirrorBatcher == nil {
		return nil
	}
	r.mu.Lock()
	discard := r.initConfig.requireSessionStoreForkBarrier && !r.sessionStoreForkBarrierComplete
	r.mu.Unlock()
	if discard {
		r.transcriptMirrorBatcher.DiscardPending()
		return nil
	}
	// 关闭后仍写入已接收的帧，外部存储的每批操作有自己的超时。
	return r.transcriptMirrorBatcher.Flush(context.WithoutCancel(r.abortController), session.TranscriptMirrorFlushOptions{})
}

// -------------------------------------------------------------------------
// TS 适配层: src/query/query-runner.ts  QueryRunner.invokeRegisteredHookCallback
// -------------------------------------------------------------------------
// ctx 取消本次宿主调用，保留回调 ID、输入和工具调用 ID 的相对顺序。
func (r *queryRunner) invokeRegisteredHookCallback(ctx context.Context, callbackID string, input types.HookInput, toolUseID *string) (types.HookJSONOutput, error) {
	r.mu.Lock()
	hook := r.hookCallbacks[callbackID]
	r.mu.Unlock()
	if hook == nil {
		return nil, fmt.Errorf("Unknown hook callback: %s", callbackID)
	}
	result, err := hook(ctx, input, toolUseID)
	if err == nil && isNil(result) {
		resume := true
		result = types.SyncHookJSONOutput{Continue: &resume}
	}
	return result, err
}

// InitializationResult 的 ctx 约束本次等待，初始化任务沿用整个查询的 context。
func (r *queryRunner) InitializationResult(ctx context.Context) (types.SDKControlInitializeResponse, error) {
	return r.initializationPromise.Await(ctx)
}

func (r *queryRunner) replaceLatestCommands(commands []types.SlashCommand) {
	r.mu.Lock()
	r.latestCommands = slices.Clone(commands)
	r.mu.Unlock()
}

func (r *queryRunner) getLatestCommands() []types.SlashCommand {
	r.mu.Lock()
	defer r.mu.Unlock()
	commands := make([]types.SlashCommand, len(r.latestCommands))
	copy(commands, r.latestCommands)
	return commands
}

// -------------------------------------------------------------------------
// TS 适配层: src/query/query-runner.ts  QueryRunner.waitForStreamInitialization
// -------------------------------------------------------------------------
// TS 保留完整 init 对象。Go 在读取协程接收第一个快照并结算共享 Future；
// 有 Goal 更新时由控制回执结算，同一协程继续读取回包和终止帧。
func (r *queryRunner) waitForStreamInitialization(wire []byte, init *types.SDKSystemInitMessage) error {
	if !r.initConfig.resolveInitializationFromStream || r.streamInitializationReceived {
		return nil
	}
	r.streamInitializationReceived = true
	select {
	case <-r.initializationPromise.Done():
		return nil // 已收到的错误结果继续作为初始化失败交付。
	default:
	}
	result, err := decodeStreamInitialization(wire, init)
	if err != nil {
		return err
	}
	r.mu.Lock()
	if wire != nil {
		var fields map[string]json.RawMessage
		if json.Unmarshal(wire, &fields) == nil {
			r.readSDKRuntimeRequesters(fields)
		}
	}
	maxTurns := r.initConfig.goalMaxTurns
	if maxTurns != nil {
		err = r.assertGoalMaxTurnsCapabilities(maxTurns)
	}
	if err == nil {
		close(r.initializeQueued)
		if maxTurns == nil {
			r.completeInitialization(result, nil)
		}
	}
	r.mu.Unlock()
	if err != nil {
		r.failInitialization(err)
	} else if maxTurns != nil {
		go func() {
			if _, err := r.requestGoalMaxTurnsUpdate(r.abortController, maxTurns, &result); err != nil {
				r.failInitialization(err)
			}
		}()
	}
	return nil
}

// -------------------------------------------------------------------------
// TS 适配层: src/query/query-runner.ts  QueryRunner.waitForStreamInitialization
// -------------------------------------------------------------------------
// 使用方以最小接口读取原始快照，daemon.streamInitializationFrame
// 实现 StreamInitializationWire。只有系统事件形状的传输仍可提供基本快照。
func decodeStreamInitialization(wire []byte, init *types.SDKSystemInitMessage) (types.SDKControlInitializeResponse, error) {
	result := types.SDKControlInitializeResponse{
		OutputStyle:   init.OutputStyle,
		FastModeState: init.FastModeState,
		Capabilities:  init.Capabilities,
	}
	if init.PermissionMode != "" {
		mode := protocol.PermissionMode(init.PermissionMode)
		result.PermissionMode = &mode
	}
	if wire != nil {
		var fields struct {
			*types.SDKControlInitializeResponse
			Agents json.RawMessage `json:"agents"`
			Skills json.RawMessage `json:"skills"`
		}
		fields.SDKControlInitializeResponse = &result
		if err := json.Unmarshal(wire, &fields); err != nil {
			return types.SDKControlInitializeResponse{}, err
		}
		if len(fields.Agents) != 0 {
			if err := json.Unmarshal(fields.Agents, &result.Agents); err != nil {
				var names []string
				if json.Unmarshal(fields.Agents, &names) != nil {
					return types.SDKControlInitializeResponse{}, err
				}
				result.Agents = make([]types.AgentInfo, len(names))
				for i, name := range names {
					result.Agents[i].Name = name
				}
			}
		}
		if len(fields.Skills) != 0 {
			if err := json.Unmarshal(fields.Skills, &result.Skills); err != nil {
				var names []string
				if json.Unmarshal(fields.Skills, &names) != nil {
					return types.SDKControlInitializeResponse{}, err
				}
				result.Skills = nil // 普通系统事件只交付技能名称。
			}
		}
	}
	if init.Agents != nil && result.Agents == nil {
		result.Agents = make([]types.AgentInfo, len(*init.Agents))
		for i, name := range *init.Agents {
			result.Agents[i].Name = name
		}
	}
	return result, nil
}

// -------------------------------------------------------------------------
// TS 适配层: src/query/query-runner.ts  QueryRunner.streamInput
// -------------------------------------------------------------------------
// StreamInput 启动后台读取。ctx 控制此输入流的读取，传输与输入错误经 Next 交付。
func (r *queryRunner) StreamInput(ctx context.Context, stream types.QueryUserMessages) error {
	if isNil(stream) {
		return errors.New("stream prompt requires a user message iterator")
	}
	go func() {
		inputCtx, cancel := context.WithCancelCause(ctx)
		stop := context.AfterFunc(r.inputCtx, func() { cancel(context.Cause(r.inputCtx)) })
		defer stop()
		defer cancel(nil)
		err := r.streamInput(inputCtx, stream)
		if err != nil {
			var initErr *core.QoderCliInitializationError
			if !errors.As(err, &initErr) && r.inputCtx.Err() == nil {
				r.inputStream.Fail(err)
			}
			r.endTransportInput()
		}
	}()
	return nil
}

func (r *queryRunner) streamInput(ctx context.Context, stream types.QueryUserMessages) error {
	if _, err := r.InitializationResult(ctx); err != nil {
		return err
	}
	// -------------------------------------------------------------------------
	// TS 适配层: src/query/query-runner.ts  QueryRunner.streamInput
	// -------------------------------------------------------------------------
	// Go 迭代器可选实现 io.Closer。提前退出后的清理与 iterator.return() 一样，
	// 不阻塞、覆盖输入流原本的错误。初始化失败时仍不触碰旧迭代器。
	inputDone := false
	if closer, ok := stream.(io.Closer); ok {
		defer func() {
			if !inputDone {
				go func() {
					if err := closer.Close(); err != nil {
						r.record("input cleanup error", err)
					}
				}()
			}
		}()
	}
	count := 0
	for {
		if err := context.Cause(ctx); err != nil {
			return err
		}
		msg, err := stream.Next(ctx)
		if errors.Is(err, io.EOF) {
			inputDone = true
			break
		}
		if err != nil {
			return err
		}
		if err = context.Cause(ctx); err != nil {
			return err
		}
		if err = r.writeUserMessage(ctx, msg, time.Now().UnixMilli()); err != nil {
			return err
		}
		count++
	}
	if count > 0 {
		if _, err := r.firstResultReceived.Await(ctx); err != nil {
			return err
		}
	}
	_, err := r.flushBeforeEndInput().Await(ctx)
	return err
}

func (r *queryRunner) writeUserMessage(ctx context.Context, msg types.SDKUserMessage, submittedAtMs int64) error {
	r.writeMu.Lock()
	sent := false
	defer func() {
		r.writeMu.Unlock()
		if sent {
			r.recordOutboundSessionMessage(msg)
		}
	}()
	if err := context.Cause(ctx); err != nil {
		return err
	}
	if err := context.Cause(r.inputCtx); err != nil {
		return err
	}
	if msg.UUID == nil || strings.TrimSpace(*msg.UUID) == "" {
		id := uuid.NewString()
		msg.UUID = &id
	}
	extra := map[string]any{"submitted_at_ms": submittedAtMs}
	if !r.sdkStartupTimingSent {
		extra["started_at_ms"] = r.initConfig.sdkStartedAtMs
	}
	if msg.Extra != nil {
		maps.Copy(extra, *msg.Extra)
	}
	msg.Extra = &extra
	if msg.CustomContext == nil && r.initConfig.customContext != nil {
		msg.CustomContext = &r.initConfig.customContext
	}
	r.mu.Lock()
	r.pendingErrorResultExit = false
	caps := r.cliCapabilities
	r.mu.Unlock()
	if msg.SelectedSkills != nil && len(*msg.SelectedSkills) > 0 && !slices.Contains(caps, selectedSkillsCapability) {
		return &core.UnsupportedCliCapabilityError{Capability: selectedSkillsCapability}
	}
	if msg.CustomContext != nil && !slices.Contains(caps, customContextCapability) && !r.customContextCapabilityWarningEmitted {
		r.customContextCapabilityWarningEmitted = true
		r.record("custom_context requested but paired CLI does not advertise custom_context_v1; the field may be ignored", nil)
	}
	if !r.extraHeadersSent && r.initConfig.extraHeaders != nil && (msg.IsSynthetic == nil || !*msg.IsSynthetic) && (msg.ShouldQuery == nil || *msg.ShouldQuery) {
		msg.ExtraHeaders = &r.initConfig.extraHeaders
		r.extraHeadersSent = true
	}
	err := r.writeLocked(msg)
	var frameErr *core.FrameTooLargeError
	if errors.As(err, &frameErr) && frameErr.Direction == "input" {
		clone := *frameErr
		clone.InputMessageUUID = msg.UUID
		return &clone
	}
	if err == nil {
		r.sdkStartupTimingSent = true
		sent = true
	}
	return err
}

func (r *queryRunner) Interrupt(ctx context.Context) (*types.SDKControlInterruptResponse, error) {
	response, err := r.request(ctx, protocol.SDKControlInterruptRequest{}, r.controlRequestTimeoutMs)
	if err != nil {
		return nil, err
	}
	var items []any
	if json.Unmarshal(response["still_queued"], &items) != nil || items == nil {
		return nil, nil
	}
	queued := make([]string, 0, len(items))
	for _, item := range items {
		if id, ok := item.(string); ok {
			queued = append(queued, id)
		}
	}
	return &types.SDKControlInterruptResponse{StillQueued: queued}, nil
}

// SendHostAction 通过仍可写的查询发送宿主动作。daemon 查询和已结束的输入使用一次性 CLI 提交。
func (r *queryRunner) SendHostAction(ctx context.Context, params types.HostActionParams) error {
	if r.initConfig.hostActions == nil {
		return errors.New("Host actions are disabled; configure options.hostActions first")
	}
	if ctx.Err() != nil {
		return &core.AbortError{}
	}
	if err := r.requireCliCapability(ctx, hostActionCapability); err != nil {
		return err
	}
	event, err := types.CreateHostActionEvent(params)
	if err != nil {
		return err
	}

	// -------------------------------------------------------------------------
	// TS 适配层: src/query/query-runner.ts  QueryRunner.sendHostAction
	// -------------------------------------------------------------------------
	// 同一写锁约束 Go 自定义传输的并发写入，状态锁只用来判断会话和输入是否可写。
	if !r.initConfig.hostActionDirect {
		r.writeMu.Lock()
		r.mu.Lock()
		writable := !r.closed && !r.inputEnded && r.readError == nil
		r.mu.Unlock()
		if writable && r.transport.IsReady() {
			err := r.writeLocked(event)
			r.writeMu.Unlock()
			if err == nil {
				return nil
			}
			r.record("[QueryRunner] active Host action transport failed; using fallback:", err)
		} else {
			r.writeMu.Unlock()
		}
	}
	if r.initConfig.hostActionFallback == nil {
		return errors.New("Host action transport is no longer writable")
	}
	return r.initConfig.hostActionFallback(ctx, event)
}

func (r *queryRunner) CancelAsyncMessage(ctx context.Context, uuid string) (bool, error) {
	response, err := r.request(ctx, protocol.SDKControlCancelAsyncMessageRequest{MessageUUID: uuid}, r.controlRequestTimeoutMs)
	if err != nil {
		return false, err
	}
	var cancelled bool
	err = json.Unmarshal(response["cancelled"], &cancelled)
	return cancelled, err
}

// StopTask 停止指定任务，保留主会话中正在执行的轮次。
func (r *queryRunner) StopTask(ctx context.Context, taskID string) error {
	if err := r.requireCliCapability(ctx, backgroundTasksCapability); err != nil {
		return err
	}
	_, err := r.request(ctx, protocol.SDKControlStopTaskRequest{TaskID: taskID}, r.controlRequestTimeoutMs)
	return err
}

// BackgroundTasks 将指定任务或全部符合条件的任务转入后台。CLI 可省略批量操作的结果。
func (r *queryRunner) BackgroundTasks(ctx context.Context, toolUseID *string) (bool, error) {
	if err := r.requireCliCapability(ctx, backgroundTasksCapability); err != nil {
		return false, err
	}
	response, err := r.request(ctx, protocol.SDKControlBackgroundTasksRequest{ToolUseID: toolUseID}, r.controlRequestTimeoutMs)
	if err != nil {
		return false, err
	}
	var backgrounded *bool
	if json.Unmarshal(response["backgrounded"], &backgrounded) != nil || backgrounded == nil {
		return true, nil
	}
	return *backgrounded, nil
}

// SetGoal 创建、重定向或更新目标。在空闲时切换至 active 将启动目标循环。
func (r *queryRunner) SetGoal(ctx context.Context, params types.SetGoalOptions) (*protocol.SDKGoalSnapshot, error) {
	if err := r.requireCliCapability(ctx, goalCapability); err != nil {
		return nil, err
	}
	request := protocol.SDKControlSetGoalRequest{
		Objective:     params.Objective,
		Status:        params.Status,
		CreditsBudget: params.CreditsBudget,
	}
	if r.initConfig.customContext != nil {
		request.CustomContext = &r.initConfig.customContext
	}
	response, err := r.request(ctx, request, r.controlRequestTimeoutMs)
	if err != nil {
		return nil, err
	}
	return decodeGoalSnapshot(response)
}

// assertGoalMaxTurnsCapabilities 由持有 mu 的调用方检查普通和无限轮次能力。
func (r *queryRunner) assertGoalMaxTurnsCapabilities(maxTurns *int) error {
	if !slices.Contains(r.cliCapabilities, goalMaxTurnsCapability) {
		return &core.UnsupportedCliCapabilityError{Capability: goalMaxTurnsCapability}
	}
	if maxTurns != nil && *maxTurns == -1 && !slices.Contains(r.cliCapabilities, goalMaxTurnsUnlimitedCapability) {
		return &core.UnsupportedCliCapabilityError{Capability: goalMaxTurnsUnlimitedCapability}
	}
	return nil
}

// -------------------------------------------------------------------------
// TS 适配层: src/query/query-runner.ts  QueryRunner.requestGoalMaxTurnsUpdate
// -------------------------------------------------------------------------
// ctx 控制本次请求。初始化使用同一更新入口，由最后一项控制的回执公布握手。
func (r *queryRunner) requestGoalMaxTurnsUpdate(ctx context.Context, maxTurns *int, initializationResult *types.SDKControlInitializeResponse) (int, error) {
	request := protocol.SDKControlSetGoalMaxTurnsRequest{MaxTurns: maxTurns}
	response, err := r.requestWithOptions(ctx, request, controlRequestOptions{
		timeoutMs: r.controlRequestTimeoutMs, initializationResult: initializationResult,
	})
	if err != nil {
		return 0, err
	}
	return decodeGoalMaxTurns(response)
}

// SetGoalMaxTurns 设置之后创建的目标轮次上限。nil 恢复 CLI 默认值；-1 移除上限。
func (r *queryRunner) SetGoalMaxTurns(ctx context.Context, maxTurns *int) (int, error) {
	if maxTurns != nil {
		if err := assertValidGoalMaxTurns(*maxTurns); err != nil {
			return 0, err
		}
	}
	if _, err := r.InitializationResult(ctx); err != nil {
		return 0, err
	}
	r.mu.Lock()
	err := r.assertGoalMaxTurnsCapabilities(maxTurns)
	r.mu.Unlock()
	if err != nil {
		return 0, err
	}
	return r.requestGoalMaxTurnsUpdate(ctx, maxTurns, nil)
}

// ResumeGoal 恢复现有目标并保留累计用量。没有目标时返回 nil。
func (r *queryRunner) ResumeGoal(ctx context.Context) (*protocol.SDKGoalSnapshot, error) {
	if err := r.requireCliCapability(ctx, goalResumeCapability); err != nil {
		return nil, err
	}
	response, err := r.request(ctx, protocol.SDKControlResumeGoalRequest{}, r.controlRequestTimeoutMs)
	if err != nil {
		return nil, err
	}
	return decodeGoalSnapshot(response)
}

// GetGoal 读取当前目标。没有目标时返回 nil。
func (r *queryRunner) GetGoal(ctx context.Context) (*protocol.SDKGoalSnapshot, error) {
	if err := r.requireCliCapability(ctx, goalCapability); err != nil {
		return nil, err
	}
	response, err := r.request(ctx, protocol.SDKControlGetGoalRequest{}, r.controlRequestTimeoutMs)
	if err != nil {
		return nil, err
	}
	return decodeGoalSnapshot(response)
}

// ClearGoal 清除当前目标，返回 CLI 是否清除了目标。
func (r *queryRunner) ClearGoal(ctx context.Context) (bool, error) {
	if err := r.requireCliCapability(ctx, goalCapability); err != nil {
		return false, err
	}
	response, err := r.request(ctx, protocol.SDKControlClearGoalRequest{}, r.controlRequestTimeoutMs)
	return err == nil && string(response["cleared"]) == "true", err
}

// SetPlanMode 单独设置计划状态，保留当前权限模式。
func (r *queryRunner) SetPlanMode(ctx context.Context, active bool) (protocol.SDKPlanModeSnapshot, error) {
	if err := r.requireCliCapability(ctx, planModeCapability); err != nil {
		return protocol.SDKPlanModeSnapshot{}, err
	}
	response, err := r.request(ctx, protocol.SDKControlSetPlanModeRequest{Active: active}, r.controlRequestTimeoutMs)
	if err != nil {
		return protocol.SDKPlanModeSnapshot{}, err
	}
	var mode protocol.SDKPlanModeSnapshot
	err = json.Unmarshal(response["plan_mode"], &mode)
	return mode, err
}

// GetPlanMode 读取运行中 CLI 会话的计划状态。
func (r *queryRunner) GetPlanMode(ctx context.Context) (protocol.SDKPlanModeSnapshot, error) {
	if err := r.requireCliCapability(ctx, planModeCapability); err != nil {
		return protocol.SDKPlanModeSnapshot{}, err
	}
	response, err := r.request(ctx, protocol.SDKControlGetPlanModeRequest{}, r.controlRequestTimeoutMs)
	if err != nil {
		return protocol.SDKPlanModeSnapshot{}, err
	}
	var mode protocol.SDKPlanModeSnapshot
	err = json.Unmarshal(response["plan_mode"], &mode)
	return mode, err
}

func (r *queryRunner) requireCliCapability(ctx context.Context, capability string) error {
	if _, err := r.InitializationResult(ctx); err != nil {
		return err
	}
	r.mu.Lock()
	supported := slices.Contains(r.cliCapabilities, capability)
	r.mu.Unlock()
	if !supported {
		return &core.UnsupportedCliCapabilityError{Capability: capability}
	}
	return nil
}

// SetPermissionMode 切换查询的权限模式。daemon 查询保留独立的计划状态。
func (r *queryRunner) SetPermissionMode(ctx context.Context, mode types.PermissionMode) error {
	var preservePlanMode *bool
	if r.initConfig.independentPlanModeControls {
		normalized, err := normalizeDaemonPermissionMode(&mode)
		if err != nil {
			return err
		}
		mode = *normalized
		enabled := true
		preservePlanMode = &enabled
	} else if mode == types.PermissionModeYolo {
		mode = types.PermissionModeBypassPermissions
	}
	if mode == "" {
		return errors.New("permissionMode is required.")
	}
	_, err := r.request(ctx, protocol.SDKControlSetPermissionModeRequest{
		Mode: protocol.PermissionMode(mode), PreservePlanMode: preservePlanMode,
	}, r.controlRequestTimeoutMs)
	return err
}

// SetModel 切换查询的模型。nil 将选择恢复为 CLI 默认值。
func (r *queryRunner) SetModel(ctx context.Context, model *string) error {
	request := protocol.SDKControlSetModelRequest{}
	if model != nil {
		request.Model = *model
	}
	_, err := r.request(ctx, request, r.controlRequestTimeoutMs)
	return err
}

// EnableRemoteProjection 启用当前会话的远程控制事件投影。
func (r *queryRunner) EnableRemoteProjection(ctx context.Context, remoteSessionID string, options *types.RemoteProjectionEnableOptions) error {
	if strings.Trim(remoteSessionID, utils.ECMAScriptWhitespace) == "" {
		return errors.New("remoteSessionId must be a non-empty string")
	}
	// -------------------------------------------------------------------------
	// TS 适配层: src/query/query-runner.ts  QueryRunner.enableRemoteProjection
	// -------------------------------------------------------------------------
	// 查询选项的 int64 保留 JS 安全整数范围；覆盖协议分支中平台相关的 int 线字段。
	request := struct {
		protocol.SDKControlEnableRemoteProjectionRequest
		FromSequenceNum *int64 `json:"from_sequence_num,omitempty"`
	}{SDKControlEnableRemoteProjectionRequest: protocol.SDKControlEnableRemoteProjectionRequest{RemoteSessionID: remoteSessionID}}
	opts := controlRequestOptions{timeoutMs: r.controlRequestTimeoutMs, requestIDPrefix: remoteProjectionRequestIDPrefix}
	if options != nil {
		if value := options.FromSequenceNum; value != nil {
			if *value <= 0 || *value > maxSafeInteger {
				return errors.New("fromSequenceNum must be a positive safe integer")
			}
			request.FromSequenceNum = value
		}
		if value := options.SuppressInitialIdleStateEvents; value != nil && *value {
			request.SuppressInitialIdleStateEvents = value
		}
		if value := options.SkipInitialFlush; value != nil && *value {
			request.SkipInitialFlush = value
		}
		if options.TimeoutMs != nil {
			opts.timeoutMs = *options.TimeoutMs
		}
	}
	_, err := r.requestWithOptions(ctx, request, opts)
	return err
}

// DisableRemoteProjection 停止当前会话的远程事件投影。CLI 可以省略恢复游标。
func (r *queryRunner) DisableRemoteProjection(ctx context.Context, options *types.RemoteProjectionDisableOptions) (*types.RemoteProjectionCheckpoint, error) {
	opts := controlRequestOptions{timeoutMs: r.controlRequestTimeoutMs, requestIDPrefix: remoteProjectionRequestIDPrefix}
	if options != nil && options.TimeoutMs != nil {
		opts.timeoutMs = *options.TimeoutMs
	}
	response, err := r.requestWithOptions(ctx, protocol.SDKControlDisableRemoteProjectionRequest{}, opts)
	if err != nil {
		return nil, err
	}
	var result types.RemoteProjectionCheckpoint
	var sequence float64
	if json.Unmarshal(response["remote_session_id"], &result.RemoteSessionID) != nil || result.RemoteSessionID == "" ||
		json.Unmarshal(response["last_sequence_num"], &sequence) != nil || sequence <= 0 || sequence > maxSafeInteger || sequence != math.Trunc(sequence) {
		return nil, nil
	}
	result.LastSequenceNum = int64(sequence)
	return &result, nil
}

func (r *queryRunner) SetProxy(ctx context.Context, proxy *string) error {
	if r.daemonProxyProvider != nil {
		if comparableProxy(proxy) != comparableProxy(r.daemonProxyProvider()) {
			return errors.New("proxy must be set via daemon.setProxy(); a daemon-bound Query cannot change it per session")
		}
		return nil
	}
	if proxy != nil && *proxy == "" {
		proxy = nil
	}
	_, err := r.request(ctx, protocol.SDKControlSetProxyRequest{Proxy: proxy}, r.controlRequestTimeoutMs)
	return err
}

// GenerateSessionTitle 生成会话标题。ctx 取消本次 CLI 控制请求。
func (r *queryRunner) GenerateSessionTitle(ctx context.Context, description string, options *types.GenerateSessionTitleOptions) (*string, error) {
	payload := protocol.SDKControlGenerateSessionTitleRequest{Description: description}
	customContext := r.initConfig.customContext
	if options != nil {
		if options.SourceUserMessageID != nil {
			if err := r.requireCliCapability(ctx, "title_source_message_v1"); err != nil {
				return nil, err
			}
		}
		payload.SourceUserMessageID = options.SourceUserMessageID
		payload.Persist = options.Persist
		if options.CustomContext != nil {
			customContext = options.CustomContext
		}
	}
	if customContext != nil {
		payload.CustomContext = &customContext
	}
	response, err := r.request(ctx, payload, r.controlRequestTimeoutMs)
	if err != nil {
		return nil, err
	}
	// -------------------------------------------------------------------------
	// TS 适配层: src/query/query-runner.ts  QueryRunner.generateSessionTitle
	// -------------------------------------------------------------------------
	// 运行时允许候选标题缺席或为 null，协议结构的必填约束仍适用于独立解码。
	var title *string
	if raw := response["title"]; raw != nil {
		err = json.Unmarshal(raw, &title)
	}
	return title, err
}

// -------------------------------------------------------------------------
// TS 适配层: src/query/query-runner.ts  QueryRunner.askSideQuestion
// -------------------------------------------------------------------------
// ctx 对应 options.signal，仅取消此次旁路提问。旁路提问不使用默认控制请求超时。
func (r *queryRunner) AskSideQuestion(ctx context.Context, question string, options *types.AskSideQuestionOptions) (*types.SideQuestionResult, error) {
	if err := r.requireCliCapability(ctx, sideQuestionCapability); err != nil {
		return nil, err
	}
	request := protocol.SDKControlSideQuestionRequest{Question: question}
	if r.initConfig.customContext != nil {
		request.CustomContext = &r.initConfig.customContext
	}
	if options != nil {
		if options.History != nil && len(*options.History) > 0 {
			history := slices.Clone(*options.History)
			request.History = &history
		}
		if options.CustomContext != nil && *options.CustomContext != nil {
			request.CustomContext = options.CustomContext
		}
	}
	response, err := r.request(ctx, request, 0)
	if err != nil || len(response["response"]) == 0 {
		return nil, err
	}
	var reply protocol.SDKControlSideQuestionResponse
	if err := decodeControlResponse(response, &reply); err != nil || reply.Response == nil {
		return nil, err
	}
	result := types.SideQuestionResult{Response: *reply.Response, Synthetic: reply.Synthetic != nil && *reply.Synthetic}
	if fallback := reply.RefusalFallback; fallback != nil {
		result.RefusalFallback = &protocol.SideQuestionRefusalFallback{
			OriginalModel: fallback.OriginalModel,
			FallbackModel: fallback.FallbackModel,
			Content:       fallback.Content,
		}
	}
	return &result, nil
}

// AddDirectories 添加查询可访问的目录并返回 CLI 实际添加的路径和失败项。
func (r *queryRunner) AddDirectories(ctx context.Context, directories []string) (types.SDKControlAddDirectoriesResponse, error) {
	var result types.SDKControlAddDirectoriesResponse
	if directories == nil {
		return result, errors.New("directories must be an array")
	}
	response, err := r.request(ctx, protocol.SDKControlAddDirectoriesRequest{Directories: directories}, r.controlRequestTimeoutMs)
	if err != nil {
		return result, err
	}
	err = decodeControlResponse(response, &result)
	return result, err
}

// ApplyFlagSettings 将标志设置应用到当前会话。
func (r *queryRunner) ApplyFlagSettings(ctx context.Context, settings types.Settings) error {
	// -------------------------------------------------------------------------
	// TS 适配层: src/query/query-runner.ts  QueryRunner.applyFlagSettings
	// -------------------------------------------------------------------------
	// 公开 SDK 使用具名 Settings，直接让它编码已知设置和透传字段。
	request := struct {
		protocol.SDKControlApplyFlagSettingsRequest
		Settings types.Settings `json:"settings"`
	}{Settings: settings}
	_, err := r.request(ctx, request, r.controlRequestTimeoutMs)
	return err
}

// -------------------------------------------------------------------------
// TS 适配层: src/query/query-runner.ts  QueryRunner.request
// -------------------------------------------------------------------------
// 现有应答信封只解码到 RawMessage 字段表；会话操作再用具名响应结构读取业务字段。
func decodeControlResponse(fields map[string]json.RawMessage, result any) error {
	wire, err := json.Marshal(fields)
	if err != nil {
		return err
	}
	return json.Unmarshal(wire, result)
}

// -------------------------------------------------------------------------
// TS 适配层: src/query/query-runner.ts  QueryRunner.setGoal, QueryRunner.resumeGoal, QueryRunner.getGoal
// -------------------------------------------------------------------------
// 查询层按 TS 把省略的 goal 与显式 null 都交付为 nil。
func decodeGoalSnapshot(response map[string]json.RawMessage) (*protocol.SDKGoalSnapshot, error) {
	var goal *protocol.SDKGoalSnapshot
	if raw := response["goal"]; len(raw) > 0 {
		if err := json.Unmarshal(raw, &goal); err != nil {
			return nil, err
		}
	}
	return goal, nil
}

// -------------------------------------------------------------------------
// TS 适配层: src/query/query-runner.ts  QueryRunner.requestGoalMaxTurnsUpdate
// -------------------------------------------------------------------------
// 先按 JS number 验证轮次，支持数值等价的 JSON 指数和小数写法。
func decodeGoalMaxTurns(response map[string]json.RawMessage) (int, error) {
	var value float64
	if err := json.Unmarshal(response["goal_max_turns"], &value); err != nil {
		return 0, err
	}
	if value != math.Trunc(value) || value > maxSafeInteger || value < -1 || int64(int(value)) != int64(value) {
		return 0, fmt.Errorf("goalMaxTurns must be a positive safe integer or -1, received %v.", value)
	}
	turns := int(value)
	return turns, assertValidGoalMaxTurns(turns)
}

func (r *queryRunner) SupportedCommands(ctx context.Context) ([]types.SlashCommand, error) {
	if _, err := r.InitializationResult(ctx); err != nil {
		return nil, err
	}
	return r.getLatestCommands(), nil
}

// -------------------------------------------------------------------------
// TS 适配层: src/query/query-runner.ts  QueryRunner.getAvailableModels
// -------------------------------------------------------------------------
// get_models 的会话请求只在 QueryRunner 声明，嵌入标记接口以复用控制信封。
type getModelsControlRequest struct {
	protocol.SDKControlRequestInner `json:"-"`
	daemon.DaemonGetModelsParams
	Subtype string `json:"subtype"`
}

func (r *queryRunner) GetAvailableModels(ctx context.Context, options *types.GetAvailableModelsOptions) ([]types.ModelInfo, error) {
	request := getModelsControlRequest{Subtype: "get_models"}
	if options != nil {
		if options.FetchStrategy != nil && *options.FetchStrategy != "" {
			request.FetchStrategy = options.FetchStrategy
		}
		if options.UID != nil && *options.UID != "" {
			request.UID = options.UID
		}
		if options.OuterProviders != nil {
			request.OuterProviders = &options.OuterProviders
		}
	}
	if r.daemonAccountQueries != nil {
		var daemonOptions *daemon.DaemonGetModelsParams
		if options != nil {
			daemonOptions = &request.DaemonGetModelsParams
		}
		models, err := r.daemonAccountQueries.GetModels(ctx, daemonOptions)
		if err == nil && models == nil {
			models = []types.ModelInfo{}
		}
		return models, err
	}
	fields, err := r.request(ctx, request, r.controlRequestTimeoutMs)
	if err != nil {
		return nil, err
	}
	models := []types.ModelInfo{}
	if raw := fields["models"]; raw != nil {
		if err := json.Unmarshal(raw, &models); err != nil {
			return nil, err
		}
	}
	if models == nil {
		models = []types.ModelInfo{}
	}
	return models, nil
}

// -------------------------------------------------------------------------
// TS 适配层: src/query/query-runner.ts  QueryRunner.listByokProviders, QueryRunner.validateByokModel, QueryRunner.getUsageInfo
// -------------------------------------------------------------------------
// Go 的 ctx 取消本次请求。旧 CLI 和服务不可用仍按 TS 交付 nil，调用方取消返回原取消原因。
// ListByokProviders 列出服务端目录。旧 CLI 或不可用目录返回 nil。
func (r *queryRunner) ListByokProviders(ctx context.Context) ([]types.BYOKProviderInfo, error) {
	if r.daemonAccountQueries != nil {
		providers, err := r.daemonAccountQueries.GetByokConfig(ctx)
		if err != nil {
			return nil, context.Cause(ctx)
		}
		return providers, nil
	}
	fields, err := r.request(ctx, protocol.SDKControlGetByokConfigRequest{}, r.controlRequestTimeoutMs)
	if err != nil {
		return nil, context.Cause(ctx)
	}
	var result protocol.SDKControlGetByokConfigResponse
	if err := decodeControlResponse(fields, &result); err != nil {
		return nil, nil
	}
	return result.Providers, nil
}

// ValidateByokModel 由 CLI 校验尚未保存的模型。旧 CLI 或非布尔结果返回 nil。
func (r *queryRunner) ValidateByokModel(ctx context.Context, input types.BYOKModelValidationInput) (*bool, error) {
	if r.daemonAccountQueries != nil {
		success, err := r.daemonAccountQueries.ValidateByokModel(ctx, daemon.DaemonValidateByokModelParams{BYOKModelValidationInput: input})
		if err != nil {
			return nil, context.Cause(ctx)
		}
		return &success, nil
	}
	fields, err := r.request(ctx, protocol.SDKControlValidateByokModelRequest{BYOKModelValidationInput: input}, r.controlRequestTimeoutMs)
	if err != nil {
		return nil, context.Cause(ctx)
	}
	var success *bool
	if raw := fields["success"]; raw != nil {
		if err := json.Unmarshal(raw, &success); err != nil {
			return nil, nil
		}
	}
	return success, nil
}

// ListByokConfigs 显式 UID 走会话侧只读能力，当前账号走 daemon 账号查询。
func (r *queryRunner) ListByokConfigs(ctx context.Context, options *types.ListByokConfigsOptions) ([]types.ByokConfigInfo, error) {
	if options != nil && strings.Trim(options.UID, utils.ECMAScriptWhitespace) == "" {
		return nil, errors.New("BYOK_UID_REQUIRED")
	}
	if r.daemonAccountQueries != nil && options == nil {
		return r.daemonAccountQueries.ListByokConfigs(ctx)
	}
	capability := byokConfigManagementCapability
	var request protocol.SDKControlListByokConfigsRequest
	if options != nil {
		capability = "byok_config_read_v1"
		request.UID = &options.UID
	}
	if err := r.requireCliCapability(ctx, capability); err != nil {
		return nil, err
	}
	fields, err := r.request(ctx, request, r.controlRequestTimeoutMs)
	if err != nil {
		return nil, err
	}
	var result protocol.SDKControlListByokConfigsResponse
	err = decodeControlResponse(fields, &result)
	return result.Configs, err
}

func (r *queryRunner) CreateByokConfig(ctx context.Context, input types.CreateByokConfigInput) (types.ByokConfigReference, error) {
	if r.daemonAccountQueries != nil {
		return r.daemonAccountQueries.CreateByokConfig(ctx, input)
	}
	if err := r.requireCliCapability(ctx, byokConfigManagementCapability); err != nil {
		return nil, err
	}
	if isNil(input) {
		return nil, errors.New("BYOK config is required")
	}
	fields, err := r.request(ctx, protocol.SDKControlCreateByokConfigRequest{Config: input}, r.controlRequestTimeoutMs)
	if err != nil {
		return nil, err
	}
	var result protocol.SDKControlCreateByokConfigResponse
	err = decodeControlResponse(fields, &result)
	return result.Config, err
}

func (r *queryRunner) UpdateByokConfig(ctx context.Context, input types.UpdateByokConfigInput) error {
	if r.daemonAccountQueries != nil {
		return r.daemonAccountQueries.UpdateByokConfig(ctx, input)
	}
	if err := r.requireCliCapability(ctx, byokConfigManagementCapability); err != nil {
		return err
	}
	if isNil(input) {
		return errors.New("BYOK config is required")
	}
	_, err := r.request(ctx, protocol.SDKControlUpdateByokConfigRequest{Config: input}, r.controlRequestTimeoutMs)
	return err
}

func (r *queryRunner) DeleteByokConfig(ctx context.Context, target types.DeleteByokConfigInput) error {
	if r.daemonAccountQueries != nil {
		return r.daemonAccountQueries.DeleteByokConfig(ctx, target)
	}
	if err := r.requireCliCapability(ctx, byokConfigManagementCapability); err != nil {
		return err
	}
	if isNil(target) {
		return errors.New("BYOK target is required")
	}
	_, err := r.request(ctx, protocol.SDKControlDeleteByokConfigRequest{Target: target}, r.controlRequestTimeoutMs)
	return err
}

func (r *queryRunner) CheckByokConfig(ctx context.Context, input types.CheckByokConfigInput) (types.ByokConfigCheckResult, error) {
	if r.daemonAccountQueries != nil {
		return r.daemonAccountQueries.CheckByokConfig(ctx, input)
	}
	if err := r.requireCliCapability(ctx, byokConfigManagementCapability); err != nil {
		return types.ByokConfigCheckResult{}, err
	}
	if isNil(input) {
		return types.ByokConfigCheckResult{}, errors.New("BYOK config is required")
	}
	// CLI 掌管推理与重试超时，SDK 仅响应调用方取消。
	fields, err := r.request(ctx, protocol.SDKControlCheckByokConfigRequest{Config: input}, 0)
	if err != nil {
		return types.ByokConfigCheckResult{}, err
	}
	var result protocol.SDKControlCheckByokConfigResponse
	err = decodeControlResponse(fields, &result)
	return result, err
}

func (r *queryRunner) SupportedAgents(ctx context.Context) ([]types.AgentInfo, error) {
	result, err := r.InitializationResult(ctx)
	if err != nil {
		return nil, err
	}
	agents := make([]types.AgentInfo, len(result.Agents))
	copy(agents, result.Agents)
	for i := range agents {
		agents[i].Model = utils.ClonePointer(agents[i].Model)
	}
	return agents, nil
}

// AccountInfo 优先读取当前账号，CLI 不支持或返回空账号时使用初始化快照。
func (r *queryRunner) AccountInfo(ctx context.Context) (types.AccountInfo, error) {
	if r.daemonAccountQueries != nil {
		if account, err := r.daemonAccountQueries.AccountInfo(ctx); err == nil && account != (types.AccountInfo{}) {
			return account, nil
		}
	} else if fields, err := r.request(ctx, protocol.SDKControlAccountInfoRequest{}, r.controlRequestTimeoutMs); err == nil {
		if raw := fields["account"]; raw != nil {
			var account types.AccountInfo
			if err := json.Unmarshal(raw, &account); err == nil && account != (types.AccountInfo{}) {
				return account, nil
			}
		}
	}
	init, err := r.InitializationResult(ctx)
	return init.Account, err
}

func (r *queryRunner) McpServerStatus(ctx context.Context) ([]types.McpServerStatus, error) {
	var result protocol.SDKControlMcpStatusResponse
	err := requestQueryMcp(ctx, r, protocol.SDKControlMcpStatusRequest{}, &result)
	if err == nil && result.Servers == nil {
		result.Servers = []types.McpServerStatus{}
	}
	return result.Servers, err
}

// -------------------------------------------------------------------------
// TS 适配层: src/query/query-runner.ts  QueryRunner.mcp
// -------------------------------------------------------------------------
// Go 用 Mcp 方法实现只读对象属性，由具名接收者实现各 queryMcp 方法。
func (r *queryRunner) Mcp() QueryMcpApi { return queryMcpApi{runner: r} }

// GetContextUsage 读取当前会话的上下文用量。
func (r *queryRunner) GetContextUsage(ctx context.Context) (types.SDKControlGetContextUsageResponse, error) {
	fields, err := r.request(ctx, protocol.SDKControlGetContextUsageRequest{}, r.controlRequestTimeoutMs)
	var result types.SDKControlGetContextUsageResponse
	if err == nil {
		err = decodeControlResponse(fields, &result)
	}
	return result, err
}

// GetUsageInfo 获取账号配额及会话用量。即使账号配额暂时不可用，仍返回本地会话积分。
func (r *queryRunner) GetUsageInfo(ctx context.Context) (*types.UsageInfo, error) {
	fields, err := r.request(ctx, protocol.SDKControlGetUsageInfoRequest{}, r.controlRequestTimeoutMs)
	if err != nil {
		return nil, context.Cause(ctx)
	}
	return (core.UsageNormalizer{}).Normalize(fields["usage"], fields["session"]), nil
}

func (r *queryRunner) ReloadPlugins(ctx context.Context, options *types.ReloadPluginsOptions) (types.SDKControlReloadPluginsResponse, error) {
	var payload protocol.SDKControlReloadPluginsRequest
	if options != nil && len(options.PluginIDs) > 0 {
		payload.PluginIDs = &options.PluginIDs
	}
	var result types.SDKControlReloadPluginsResponse
	fields, err := r.request(ctx, payload, r.controlRequestTimeoutMs)
	if err == nil {
		err = decodeControlResponse(fields, &result)
	}
	return result, err
}

func (r *queryRunner) ReloadSkills(ctx context.Context) (types.SDKControlReloadSkillsResponse, error) {
	var result types.SDKControlReloadSkillsResponse
	if err := r.requireCliCapability(ctx, "reload_skills_v1"); err != nil {
		return result, err
	}
	fields, err := r.request(ctx, protocol.SDKControlReloadSkillsRequest{}, r.controlRequestTimeoutMs)
	if err == nil {
		err = decodeControlResponse(fields, &result)
	}
	return result, err
}

// -------------------------------------------------------------------------
// TS 适配层: src/query/query-runner.ts  QueryRunner.getSkillsDialog
// -------------------------------------------------------------------------
// ctx 承接 options.signal，同时约束初始化等待与本次控制请求。
func (r *queryRunner) GetSkillsDialog(ctx context.Context) (types.SDKControlGetSkillsDialogResponse, error) {
	var result types.SDKControlGetSkillsDialogResponse
	if _, err := r.InitializationResult(ctx); err != nil {
		return result, err
	}
	fields, err := r.request(ctx, protocol.SDKControlGetSkillsDialogRequest{}, r.controlRequestTimeoutMs)
	var requestErr *core.ControlRequestError
	if errors.As(err, &requestErr) && requestErr.Code == nil && requestErr.Message == `Unsupported control request type: "get_skills_dialog"` {
		code := "UNSUPPORTED_CLI_OPERATION"
		return result, &core.ControlRequestError{
			RequestID: requestErr.RequestID,
			Code:      &code,
			Message:   "The running qodercli does not support get_skills_dialog. Upgrade qodercli or use a matching bundled SDK runtime.",
		}
	}
	if err == nil {
		err = decodeControlResponse(fields, &result)
	}
	return result, err
}

// ListPlugins 读取当前会话的插件目录，包括启动时经 --plugin-dir 装入的本地插件。
func (r *queryRunner) ListPlugins(ctx context.Context) ([]types.PluginDetails, error) {
	fields, err := r.request(ctx, protocol.SDKControlListPluginsRequest{}, r.controlRequestTimeoutMs)
	if err != nil {
		return nil, err
	}
	var result struct {
		Plugins []types.PluginDetails `json:"plugins"`
	}
	err = decodeControlResponse(fields, &result)
	return result.Plugins, err
}

// RewindFiles 将文件还原至指定用户消息的检查点。ctx 取消本次控制请求。
func (r *queryRunner) RewindFiles(ctx context.Context, userMessageID string, options *types.RewindFilesOptions) (types.RewindFilesResult, error) {
	payload := protocol.SDKControlRewindFilesRequest{UserMessageID: userMessageID}
	if options != nil && options.DryRun != nil && *options.DryRun {
		payload.DryRun = options.DryRun
	}
	response, err := r.request(ctx, payload, r.controlRequestTimeoutMs)
	var result types.RewindFilesResult
	if err != nil {
		return result, err
	}
	if payload.DryRun == nil && string(response["canRewind"]) == "false" {
		var message string
		if json.Unmarshal(response["error"], &message) == nil && message != "" {
			return result, errors.New(message)
		}
		return result, errors.New("Unable to rewind files.")
	}
	err = decodeControlResponse(response, &result)
	return result, err
}

// Rewind 按指定范围回退文件或会话历史。ctx 取消能力等待与本次控制请求。
func (r *queryRunner) Rewind(ctx context.Context, userMessageID string, options *types.RewindOptions) (types.RewindResult, error) {
	var result types.RewindResult
	init, err := r.InitializationResult(ctx)
	if err != nil {
		return result, err
	}
	if init.Capabilities == nil || !slices.Contains(*init.Capabilities, "session_rewind_v1") {
		return result, errors.New("The connected qodercli does not support full session rewind (session_rewind_v1).")
	}
	scope := protocol.SDKControlRewindScope(types.RewindScopeBoth)
	payload := protocol.SDKControlRewindRequest{UserMessageID: userMessageID, Scope: &scope}
	if options != nil {
		if options.Scope != nil {
			scope = protocol.SDKControlRewindScope(*options.Scope)
		}
		if options.DryRun != nil && *options.DryRun {
			payload.DryRun = options.DryRun
		}
	}
	response, err := r.request(ctx, payload, r.controlRequestTimeoutMs)
	if err != nil {
		return result, err
	}
	err = decodeControlResponse(response, &result)
	return result, err
}

// SeedReadState 预置指定文件的读取状态。ctx 取消本次 CLI 控制请求。
func (r *queryRunner) SeedReadState(ctx context.Context, path string, mtime float64) error {
	_, err := r.request(ctx, protocol.SDKControlSeedReadStateRequest{Path: path, Mtime: mtime}, r.controlRequestTimeoutMs)
	return err
}

// FlushMemory 等待待处理的记忆生成，ctx 取消本次等待。
func (r *queryRunner) FlushMemory(ctx context.Context) error {
	return r.awaitFlush(ctx, &r.memoryFlushPromise, r.performMemoryFlush)
}

// FlushSkillEvolution 等待待处理的技能审查，ctx 取消本次等待。
func (r *queryRunner) FlushSkillEvolution(ctx context.Context) error {
	return r.awaitFlush(ctx, &r.skillEvolutionFlushPromise, r.performSkillEvolutionFlush)
}

// -------------------------------------------------------------------------
// TS 适配层: src/query/query-runner.ts  QueryRunner.flushMemory, QueryRunner.flushSkillEvolution
// -------------------------------------------------------------------------
// 将共用 Promise 去重和 finally 清理集中实现，工作随查询关闭，ctx 只约束调用方等待。
func (r *queryRunner) awaitFlush(ctx context.Context, pending **utils.Future[struct{}], perform func(context.Context) error) error {
	if err := context.Cause(ctx); err != nil {
		return err
	}
	r.mu.Lock()
	future := *pending
	if future == nil {
		var complete func(struct{}, error) bool
		future, complete = utils.NewFuture[struct{}]()
		*pending = future
		go func() {
			err := perform(r.abortController)
			r.mu.Lock()
			*pending = nil
			complete(struct{}{}, err)
			r.mu.Unlock()
		}()
	}
	r.mu.Unlock()
	_, err := future.Await(ctx)
	return err
}

func (r *queryRunner) performSkillEvolutionFlush(ctx context.Context) error {
	if err := r.requireSkillEvolutionEnabled(ctx); err != nil {
		return err
	}
	_, err := r.request(ctx, protocol.SDKControlFlushSkillEvolutionRequest{}, r.controlRequestTimeoutMs)
	return err
}

func (r *queryRunner) requireSkillEvolutionEnabled(ctx context.Context) error {
	init, err := r.InitializationResult(ctx)
	if err != nil {
		return err
	}
	if err := r.requireCliCapability(ctx, "skill_evolution_v1"); err != nil {
		return err
	}
	if init.Evolution == nil || init.Evolution.Skill == nil || !init.Evolution.Skill.Enabled || !r.sdkSkillEvolutionRequester {
		return errors.New("The connected CLI did not enable SDK skill evolution for this query")
	}
	return nil
}

func (r *queryRunner) performMemoryFlush(ctx context.Context) error {
	if err := r.requireSdkMemoryEnabled(ctx); err != nil {
		return err
	}
	_, err := r.request(ctx, protocol.SDKControlFlushMemoryRequest{}, r.controlRequestTimeoutMs)
	return err
}

// RefreshMemory 重新读取配置的记忆文件，ctx 取消本次请求。
func (r *queryRunner) RefreshMemory(ctx context.Context) error {
	if err := r.requireSdkMemoryEnabled(ctx); err != nil {
		return err
	}
	_, err := r.request(ctx, protocol.SDKControlRefreshMemoryRequest{}, r.controlRequestTimeoutMs)
	return err
}

func (r *queryRunner) requireSdkMemoryEnabled(ctx context.Context) error {
	init, err := r.InitializationResult(ctx)
	if err != nil {
		return err
	}
	if init.Memory == nil || !init.Memory.Enabled || !r.sdkMemoryRequester {
		return errors.New("The connected CLI did not enable SDK memory for this query")
	}
	return nil
}

// -------------------------------------------------------------------------
// TS 适配层: src/query/query-runner.ts  QueryRunner.requireSdkMemoryEnabled, QueryRunner.requireSkillEvolutionEnabled
// -------------------------------------------------------------------------
// 读取协程从初始化原始回执保存 requester，调用方等待初始化成功后才读取此值。
func (r *queryRunner) readSDKRuntimeRequesters(fields map[string]json.RawMessage) {
	var memory struct {
		Requester string `json:"requester"`
	}
	var evolution struct {
		Skill struct {
			Requester string `json:"requester"`
		} `json:"skill"`
	}
	r.sdkMemoryRequester = json.Unmarshal(fields["memory"], &memory) == nil && memory.Requester == "sdk"
	r.sdkSkillEvolutionRequester = json.Unmarshal(fields["evolution"], &evolution) == nil && evolution.Skill.Requester == "sdk"
}

// -------------------------------------------------------------------------
// TS 适配层: src/query/query-runner.ts  QueryRunner.mcp, QueryRunner.queryMcpListServers
// -------------------------------------------------------------------------
// Go 将 TS 私有 queryMcp 方法落实为具名接收者的接口方法，使用接口所需的可见性。
type queryMcpApi struct{ runner *queryRunner }

func (m queryMcpApi) ListServers(ctx context.Context) (types.QueryMcpServerList, error) {
	var wire struct {
		Servers []json.RawMessage `json:"servers"`
	}
	if err := requestQueryMcp(ctx, m.runner, protocol.SDKControlQueryMcpListServersRequest{}, &wire); err != nil {
		return types.QueryMcpServerList{}, err
	}
	result := types.QueryMcpServerList{Servers: make([]types.McpServerListing, 0, len(wire.Servers))}
	for _, raw := range wire.Servers {
		var listing types.McpServerListing
		if err := json.Unmarshal(raw, &listing); err != nil {
			return types.QueryMcpServerList{}, err
		}
		var ids struct {
			ServerID   string `json:"server_id"`
			ServerName string `json:"server_name"`
		}
		if err := json.Unmarshal(raw, &ids); err != nil {
			return types.QueryMcpServerList{}, err
		}
		listing.ServerID, listing.ServerName = ids.ServerID, ids.ServerName
		result.Servers = append(result.Servers, listing)
	}
	return result, nil
}

func (m queryMcpApi) GetServer(ctx context.Context, serverID string) (types.McpServerDetail, error) {
	var wire struct {
		ServerName *string                         `json:"server_name"`
		Server     *types.McpServerListing         `json:"server"`
		Info       *types.McpServerInfo            `json:"info"`
		Tools      []types.McpServerToolDefinition `json:"tools"`
	}
	err := requestQueryMcp(ctx, m.runner, protocol.SDKControlQueryMcpGetServerRequest{ServerID: serverID}, &wire)
	if err != nil {
		return types.McpServerDetail{}, err
	}
	var serverName string
	if wire.ServerName != nil {
		serverName = *wire.ServerName
	} else if serverName, err = queryMcpServerName(serverID); err != nil {
		return types.McpServerDetail{}, err
	}
	if wire.Tools == nil {
		wire.Tools = []types.McpServerToolDefinition{}
	}
	if wire.Server != nil {
		completeQueryMcpServerListing(wire.Server, serverID, serverName)
	}
	return types.McpServerDetail{
		ServerID:   serverID,
		ServerName: serverName,
		Server:     wire.Server,
		Info:       wire.Info,
		Tools:      wire.Tools,
	}, nil
}

// -------------------------------------------------------------------------
// TS 适配层: src/query/query-runner.ts  QueryRunner.queryMcpCallTool
// -------------------------------------------------------------------------
// ctx 承接 options.signal，官方 params 合并 toolName、args 和 options._meta。
// CLI 控制帧继续用 RawMessage 保存参数 JSON。
func (m queryMcpApi) CallTool(ctx context.Context, serverID string, params *mcp.CallToolParams) (*mcp.CallToolResult, error) {
	if params == nil {
		return nil, errors.New("call tool params are required")
	}
	arguments, err := queryMcpObject(params.Arguments)
	if err != nil {
		return nil, fmt.Errorf("arguments must be a JSON object: %w", err)
	}
	payload := protocol.SDKControlQueryMcpCallToolRequest{
		ServerID:  serverID,
		ToolName:  params.Name,
		Arguments: &arguments,
	}
	if params.Meta != nil {
		meta, err := queryMcpObject(params.Meta)
		if err != nil {
			return nil, err
		}
		payload.Meta = &meta
	}
	var reply struct {
		Result mcp.CallToolResult `json:"result"`
	}
	if err := requestQueryMcp(ctx, m.runner, payload, &reply); err != nil {
		return nil, err
	}
	return &reply.Result, nil
}

func (m queryMcpApi) ListResources(ctx context.Context, serverID string, cursor *string) (*mcp.ListResourcesResult, error) {
	var reply struct {
		Result mcp.ListResourcesResult `json:"result"`
	}
	if err := requestQueryMcp(ctx, m.runner, protocol.SDKControlQueryMcpListResourcesRequest{ServerID: serverID, Cursor: cursor}, &reply); err != nil {
		return nil, err
	}
	return &reply.Result, nil
}

func (m queryMcpApi) ReadResource(ctx context.Context, serverID, uri string) (*mcp.ReadResourceResult, error) {
	var reply struct {
		Result mcp.ReadResourceResult `json:"result"`
	}
	if err := requestQueryMcp(ctx, m.runner, protocol.SDKControlQueryMcpReadResourceRequest{ServerID: serverID, URI: uri}, &reply); err != nil {
		return nil, err
	}
	return &reply.Result, nil
}

func (m queryMcpApi) SubscribeResource(ctx context.Context, serverID, uri string, listener func(types.McpResourceUpdatedEvent) error) (func() error, error) {
	r := m.runner
	if listener != nil {
		handle := listener
		listener = func(event types.McpResourceUpdatedEvent) error {
			// 每次调用独占可变字段，便于多个 Go 监听器并发处理同一事件。
			event.ServerName = utils.ClonePointer(event.ServerName)
			return handle(event)
		}
	}
	return r.mcpResourceSubscriptions.Subscribe(ctx, serverID, uri, listener, func(ctx context.Context) (func() error, error) {
		return r.beginMcpResourceRequest(ctx, protocol.SDKControlQueryMcpSubscribeResourceRequest{ServerID: serverID, URI: uri})
	}, func() (func() error, error) {
		return r.beginMcpResourceRequest(r.abortController, protocol.SDKControlQueryMcpUnsubscribeResourceRequest{ServerID: serverID, URI: uri})
	}, func() bool { return r.abortController.Err() == nil })
}

func (m queryMcpApi) UnsubscribeResource(ctx context.Context, serverID, uri string) error {
	r := m.runner
	return r.mcpResourceSubscriptions.UnsubscribeAll(ctx, serverID, uri, func(ctx context.Context) (func() error, error) {
		return r.beginMcpResourceRequest(ctx, protocol.SDKControlQueryMcpUnsubscribeResourceRequest{ServerID: serverID, URI: uri})
	})
}

// -------------------------------------------------------------------------
// TS 适配层: src/query/query-runner.ts  QueryRunner.queryMcpSubscribeResource, QueryRunner.queryMcpUnsubscribeResource
// -------------------------------------------------------------------------
// 提交控制请求和等待回执分开，以保留本地订阅状态与发帧顺序。
func (r *queryRunner) beginMcpResourceRequest(ctx context.Context, request protocol.SDKControlRequestInner) (func() error, error) {
	await, err := r.beginControlRequest(ctx, request, controlRequestOptions{timeoutMs: r.controlRequestTimeoutMs})
	if err != nil {
		return nil, err
	}
	return func() error {
		_, err := await()
		return err
	}, nil
}

// -------------------------------------------------------------------------
// TS 适配层: src/query/query-runner.ts  QueryRunner.mcp.onServerUpdated
// -------------------------------------------------------------------------
// Go 函数值不可比较。每次注册使用独立标识，返回的函数只移除该次注册。
func (m queryMcpApi) OnServerUpdated(listener func(types.McpServerUpdatedEvent) error) func() {
	r := m.runner
	r.mu.Lock()
	if !r.closed && listener != nil {
		r.mcpServerUpdatedListeners = append(r.mcpServerUpdatedListeners, &listener)
	}
	r.mu.Unlock()
	return func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		if i := slices.Index(r.mcpServerUpdatedListeners, &listener); i >= 0 {
			r.mcpServerUpdatedListeners = slices.Delete(r.mcpServerUpdatedListeners, i, i+1)
		}
	}
}

func (m queryMcpApi) ReconnectServer(ctx context.Context, serverID string) (*types.McpServerListing, error) {
	var result struct {
		Server *types.McpServerListing `json:"server"`
	}
	err := requestQueryMcp(ctx, m.runner, protocol.SDKControlQueryMcpReconnectServerRequest{ServerID: serverID}, &result)
	if result.Server != nil {
		completeQueryMcpServerListing(result.Server, serverID, result.Server.Name)
	}
	return result.Server, err
}

func (m queryMcpApi) ReloadServers(ctx context.Context, options *types.QueryMcpReloadOptions) (types.McpReloadResult, error) {
	var payload protocol.SDKControlQueryMcpReloadServersRequest
	if options != nil {
		if options.Plugins != nil && *options.Plugins {
			payload.Plugins = options.Plugins
		}
		if len(options.ServerIDs) > 0 {
			payload.ServerIDs = &options.ServerIDs
		}
	}
	var result types.McpReloadResult
	err := requestQueryMcp(ctx, m.runner, payload, &result)
	return result, err
}

func (m queryMcpApi) ConfigureServers(ctx context.Context, input types.McpConfigureServersInput) (types.McpConfigureServersResult, error) {
	switch input := input.(type) {
	case *types.McpReplaceServersInput:
		if input != nil {
			return m.ConfigureServers(ctx, *input)
		}
	case *types.McpSetEnabledInput:
		if input != nil {
			return m.ConfigureServers(ctx, *input)
		}
	case types.McpReplaceServersInput:
		normalized, err := internal_mcp.NormalizeRuntimeMcpServersForCLI(input.Servers)
		if err != nil {
			return nil, err
		}
		var result types.McpReplaceServersResult
		err = requestQueryMcp(ctx, m.runner, protocol.SDKControlQueryMcpReplaceServers{Servers: normalized}, &result)
		return result, err
	case types.McpSetEnabledInput:
		var wire struct {
			ServerID   string `json:"server_id"`
			ServerName string `json:"server_name"`
			Enabled    bool   `json:"enabled"`
		}
		err := requestQueryMcp(ctx, m.runner, protocol.SDKControlQueryMcpSetServerEnabled{ServerID: input.ServerID, Enabled: input.Enabled}, &wire)
		return types.McpSetEnabledResult{
			ServerID:   wire.ServerID,
			ServerName: wire.ServerName,
			Enabled:    wire.Enabled,
		}, err
	}
	return nil, errors.New("MCP configure input is required")
}

func (m queryMcpApi) Auth(ctx context.Context, input types.McpAuthRequest) (types.McpAuthResult, error) {
	var result types.McpAuthResult
	if isNil(input) {
		return result, errors.New("MCP auth input is required")
	}
	// -------------------------------------------------------------------------
	// TS 适配层: src/query/query-runner.ts  QueryRunner.queryMcpAuth
	// -------------------------------------------------------------------------
	// 封闭联合共用请求属性，用 JSON 标签区分各分支，随后转为控制帧拼写。
	data, err := json.Marshal(input)
	if err != nil {
		return result, err
	}
	var request struct {
		Action      protocol.SDKControlMcpAuthAction `json:"action"`
		ServerID    string                           `json:"serverId"`
		RedirectURI *string                          `json:"redirectUri"`
		CallbackURL *string                          `json:"callbackUrl"`
		Token       *types.OAuthToken                `json:"token"`
	}
	if err := json.Unmarshal(data, &request); err != nil {
		return result, err
	}
	fields, err := m.runner.request(ctx, protocol.SDKControlQueryMcpAuthRequest{
		Action:      request.Action,
		ServerID:    request.ServerID,
		RedirectURI: request.RedirectURI,
		CallbackURL: request.CallbackURL,
		Token:       request.Token,
	}, m.runner.controlRequestTimeoutMs)
	if err != nil {
		return result, err
	}
	result = types.McpAuthResult{
		RequiresUserAction: queryMcpAuthBool(fields["requires_user_action"]),
		AuthURL:            queryMcpAuthString(fields["auth_url"]),
		Cancelled:          queryMcpAuthBool(fields["cancelled"]),
		Reason:             queryMcpAuthString(fields["reason"]),
		CredentialsDeleted: queryMcpAuthBool(fields["credentials_deleted"]),
	}
	err = decodeQueryMcpAuthServer(fields["server"], &result)
	if result.Server != nil && *result.Server != nil {
		completeQueryMcpServerListing(*result.Server, request.ServerID, (*result.Server).Name)
	}
	return result, err
}

// -------------------------------------------------------------------------
// TS 适配层: src/query/query-runner.ts  QueryRunner.queryMcpGetServer, QueryRunner.queryMcpReconnectServer, QueryRunner.queryMcpAuth
// -------------------------------------------------------------------------
// 固定 CLI 在嵌套 server 中返回状态，在外层或请求中提供标识。为 Go 的具名列表项补齐标识。
func completeQueryMcpServerListing(listing *types.McpServerListing, serverID, name string) {
	if listing.ServerID == "" {
		listing.ServerID = serverID
	}
	if listing.ServerName == "" {
		listing.ServerName = name
	}
}

func requestQueryMcp(ctx context.Context, r *queryRunner, payload protocol.SDKControlRequestInner, result any) error {
	fields, err := r.request(ctx, payload, r.controlRequestTimeoutMs)
	if err != nil || fields == nil {
		return err
	}
	return decodeControlResponse(fields, result)
}

func queryMcpObject(object any) (map[string]json.RawMessage, error) {
	raw, err := json.Marshal(object)
	if err != nil {
		return nil, err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return nil, err
	}
	if fields == nil {
		fields = make(map[string]json.RawMessage)
	}
	return fields, nil
}

func queryMcpAuthBool(raw json.RawMessage) *bool {
	if raw == nil {
		return nil
	}
	flag := string(raw) == "true"
	return &flag
}

func queryMcpAuthString(raw json.RawMessage) *string {
	var value *string
	if json.Unmarshal(raw, &value) != nil {
		return nil
	}
	return value
}

func decodeQueryMcpAuthServer(raw json.RawMessage, result *types.McpAuthResult) error {
	if raw == nil {
		return nil
	}
	var server *types.McpServerListing
	if err := json.Unmarshal(raw, &server); err != nil {
		return err
	}
	result.Server = &server
	return nil
}

// ReconnectMcpServer 使用内部 MCP 控制帧重新连接指定服务器。
func (r *queryRunner) ReconnectMcpServer(ctx context.Context, serverName string) error {
	_, err := r.request(ctx, protocol.SDKControlMcpReconnectRequest{ServerName: serverName}, r.controlRequestTimeoutMs)
	return err
}

// ToggleMcpServer 使用内部 MCP 控制帧启用或禁用指定服务器。
func (r *queryRunner) ToggleMcpServer(ctx context.Context, serverName string, enabled bool) error {
	_, err := r.request(ctx, protocol.SDKControlMcpToggleRequest{ServerName: serverName, Enabled: enabled}, r.controlRequestTimeoutMs)
	return err
}

// -------------------------------------------------------------------------
// TS 适配层: src/query/query-runner.ts  QueryRunner.setMcpServers
// -------------------------------------------------------------------------
// 使用原始规范化配置覆盖协议请求的 servers 字段，保留 TS 展开对象中的宿主豁免提示。
type mcpSetServersControlRequest struct {
	protocol.SDKControlMcpSetServersRequest
	Servers map[string]json.RawMessage `json:"servers"`
}

// SetMcpServers 替换运行中的 MCP 服务器配置并返回差异。
func (r *queryRunner) SetMcpServers(ctx context.Context, servers map[string]types.McpServerConfig) (types.McpSetServersResult, error) {
	var result types.McpSetServersResult
	normalizedServers, err := internal_mcp.NormalizeRuntimeMcpServersForCLI(servers)
	if err != nil {
		return result, err
	}
	fields, err := r.request(ctx, mcpSetServersControlRequest{Servers: normalizedServers}, r.controlRequestTimeoutMs)
	if err != nil {
		return result, err
	}
	if fields == nil {
		return types.McpSetServersResult{
			Added:   []string{},
			Removed: []string{},
			Errors:  map[string]string{},
		}, nil
	}
	err = decodeControlResponse(fields, &result)
	return result, err
}

// InjectMcpToken 为指定服务器设置宿主提供的 OAuth 令牌并重连。
// 仅内部接口可用。宿主负责令牌的有效性、作用域和刷新。
func (r *queryRunner) InjectMcpToken(ctx context.Context, serverName string, token types.OAuthToken) error {
	_, err := r.request(ctx, protocol.SDKControlMcpInjectTokenRequest{ServerName: serverName, Token: token}, r.controlRequestTimeoutMs)
	return err
}

func (r *queryRunner) McpAuthenticate(ctx context.Context, serverName string, redirectURI *string) (types.McpAuthenticateResult, error) {
	fields, err := r.request(ctx, protocol.SDKControlMcpAuthenticateRequest{ServerName: serverName, RedirectURI: redirectURI}, r.controlRequestTimeoutMs)
	if err != nil {
		return types.McpAuthenticateResult{}, err
	}
	if action := queryMcpAuthBool(fields["requiresUserAction"]); action != nil && *action {
		authURL := queryMcpAuthString(fields["authUrl"])
		if authURL == nil {
			return types.McpAuthenticateResult{}, errors.New("mcp_authenticate response set requiresUserAction=true but did not include an authUrl")
		}
		return types.McpAuthenticateResult{RequiresUserAction: true, AuthURL: authURL}, nil
	}
	return types.McpAuthenticateResult{}, nil
}

func (r *queryRunner) McpSubmitOAuthCallbackURL(ctx context.Context, serverName, callbackURL string) error {
	_, err := r.request(ctx, protocol.SDKControlMcpOAuthCallbackUrlRequest{ServerName: serverName, CallbackURL: callbackURL}, r.controlRequestTimeoutMs)
	return err
}

// McpClearAuth 移除已保存的 OAuth 凭据并重连，使后续工具调用重新认证。
func (r *queryRunner) McpClearAuth(ctx context.Context, serverName string) error {
	_, err := r.request(ctx, protocol.SDKControlMcpClearAuthRequest{ServerName: serverName}, r.controlRequestTimeoutMs)
	return err
}

func (r *queryRunner) Close() error {
	return r.closePromise.Do(func() error {
		return core.ObserveCloseStage(r.diagnostics, types.CloseDiagnosticComponentQuery, types.CloseDiagnosticStageClose, r.performClose)
	})
}

func (r *queryRunner) performClose() error {
	r.mu.Lock()
	r.closed = true
	r.stopAbortListener()
	clear(r.hookCallbacks)
	r.mcpServerUpdatedListeners = nil
	aborted := &core.AbortError{}
	r.rejectRequestsLocked(aborted)
	r.mu.Unlock()
	r.failInitialization(aborted)
	r.cancel(aborted)
	r.mcpResourceSubscriptions.Clear()
	r.closeSdkMcpServers()
	err := core.ObserveCloseStage(r.diagnostics, types.CloseDiagnosticComponentQuery, types.CloseDiagnosticStageTransportClose, r.transport.Close)
	r.stopReading()
	_ = core.ObserveCloseStage(r.diagnostics, types.CloseDiagnosticComponentQuery, types.CloseDiagnosticStageReadLoop, func() error {
		<-r.readLoopPromise
		return nil
	})
	_ = core.ObserveCloseStage(r.diagnostics, types.CloseDiagnosticComponentQuery, types.CloseDiagnosticStageTranscriptFlush, r.flushTranscriptMirrorForLifecycle)
	return err
}

var controlErrorCode = regexp.MustCompile(`^([a-z][a-z0-9_]*):\s*(.*)$`)

// -------------------------------------------------------------------------
// TS 适配层: src/query/query-runner.ts  normalizeControlError
// -------------------------------------------------------------------------
// 保留 Go 错误值或其原因公开的错误码，并兼容消息中的 code: 前缀。
func normalizeControlError(err error) (string, *string) {
	message := err.Error()
	var code string
	var coded interface{ Code() string }
	if errors.As(err, &coded) {
		code = coded.Code()
	}
	if match := controlErrorCode.FindStringSubmatch(message); match != nil {
		if code == "" {
			code = match[1]
		}
		if code == match[1] && match[2] != "" {
			message = match[2]
		}
	}
	if code == "" {
		return message, nil
	}
	return message, &code
}

var semverMajorMinor = regexp.MustCompile(`^([0-9]+)\.([0-9]+)(?:\.[0-9]+)?(?:[-+].*)?$`)

// -------------------------------------------------------------------------
// TS 适配层: src/query/query-runner.ts  parseSemverMajorMinor
// -------------------------------------------------------------------------
// 去除前缀零后按十进制位数与字典序比较，以免过长版本分量发生整数溢出。
func parseSemverMajorMinor(version string) (major, minor string, ok bool) {
	match := semverMajorMinor.FindStringSubmatch(version)
	if match == nil {
		return "", "", false
	}
	return strings.TrimLeft(match[1], "0"), strings.TrimLeft(match[2], "0"), true
}

const queryMcpServerIDPrefix = "session:"

func queryMcpServerName(serverID string) (string, error) {
	encoded, ok := strings.CutPrefix(serverID, queryMcpServerIDPrefix)
	if ok && encoded != "" {
		return url.PathUnescape(encoded)
	}
	return "", fmt.Errorf("unknown MCP server id: %s", serverID)
}
