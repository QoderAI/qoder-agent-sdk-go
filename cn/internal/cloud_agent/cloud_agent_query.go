package cloud_agent

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/QoderAI/qoder-agent-sdk-go/cn/internal/types"
	"github.com/QoderAI/qoder-agent-sdk-go/cn/internal/utils"
	"github.com/QoderAI/qoder-agent-sdk-go/cn/protocol"
)

const (
	cloudAgentAPIBaseEnv     = "QODER_CLOUD_AGENT_API_BASE"
	defaultCloudAgentAPIBase = "https://api.qoder.com/api/v1/cloud"
)

const (
	cloudEventAgentMessage    = "agent.message"
	cloudEventModelRequestEnd = "span.model_request_end"
	cloudEventUsage           = "session.usage"
	cloudEventIdle            = "session.status_idle"
	cloudEventError           = "session.error"
	cloudEventTerminated      = "terminated"
	cloudEventUserMessage     = "user.message"
	cloudEventUserInterrupt   = "user.interrupt"
)

const (
	maxPendingTurnEvents    = 1024
	maxSeenSSEEvents        = 8192
	maxSSEReconnectAttempts = 3
	maxSSEBufferBytes       = 1024 * 1024
	maxSSEEventBytes        = 4 * 1024 * 1024
	maxErrorBodyBytes       = 8 * 1024
)

// -------------------------------------------------------------------------
// TS 适配层: src/cloud-agent/cloud-agent-query.ts  CreateCloudAgentQueryParams
// -------------------------------------------------------------------------
// 入口将文本包装成单条用户消息流，避免 cloud_agent → query → cloud_agent。
// 诊断接口为使用方的最小契约，由 *core.SdkDiagnostics 的 Record 隐式实现。
type CreateCloudAgentQueryParams struct {
	Prompt                 types.QueryUserMessages
	Auth                   types.InternalAuthOptions
	ExperimentalCloudAgent types.CloudAgentOptions
	Env                    map[string]*string
	OnAuthExpired          func()
	Diagnostics            interface {
		Record(message string, cause error)
	}
}

type cloudSessionReady struct {
	sessionID string
	init      types.SDKControlInitializeResponse
}

type sseEvent struct {
	id    *string
	event string
	data  json.RawMessage
}

type pendingTurnEvent struct {
	event  sseEvent
	kind   string
	turnID *string
}

type cloudTurn struct {
	posting       bool
	started       bool
	settled       bool
	userEventID   *string
	turnID        *string
	pendingEvents []pendingTurnEvent
	receiptReady  chan struct{}
	completion    chan struct{}
}

type postedCloudEvent struct {
	ID     *string `json:"id"`
	TurnID *string `json:"turn_id"`
	Type   *string `json:"type"`
}

// -------------------------------------------------------------------------
// TS 适配层: src/cloud-agent/cloud-agent-query.ts  CloudAuthAccessTokenEnvVarError, CloudAgentUnsupportedAuthError, CloudAgentApiError
// -------------------------------------------------------------------------
// Go 以 Code 方法公开 TS 的只读 code。错误文本由 Error 方法生成，API 状态保留在 status。
type cloudAuthAccessTokenEnvVarError struct{ envVar string }

func (*cloudAuthAccessTokenEnvVarError) Code() string {
	return "auth_access_token_env_var_not_configured"
}
func (e *cloudAuthAccessTokenEnvVarError) Error() string {
	return fmt.Sprintf("The auth access token environment variable %q is not set; set it or pass auth.accessToken directly.", e.envVar)
}

type cloudAgentUnsupportedAuthError struct{}

func (*cloudAgentUnsupportedAuthError) Code() string { return "cloud_agent_auth_requires_access_token" }
func (*cloudAgentUnsupportedAuthError) Error() string {
	return "options.experimentalCloudAgent requires PAT authentication via accessToken() or accessTokenFromEnv()."
}

type cloudAgentAPIError struct {
	status  int
	message string
}

func (*cloudAgentAPIError) Code() string { return "cloud_agent_api_error" }
func (e *cloudAgentAPIError) Error() string {
	return fmt.Sprintf("Cloud Agent API request failed with status %d: %s", e.status, e.message)
}

var allowedTopLevelOptions = map[string]struct{}{
	"Auth":                   {},
	"ExperimentalCloudAgent": {},
	"Debug":                  {},
	"DebugFile":              {},
	"Stderr":                 {},
	"Env":                    {},
	"IncludePartialMessages": {},
	"OnAuthExpired":          {},
}

// -------------------------------------------------------------------------
// TS 适配层: src/cloud-agent/cloud-agent-query.ts  validateCloudAgentQueryOptions
// -------------------------------------------------------------------------
// Go 按 Options 声明顺序检查已设置的字段。abortController 独立映射为查询 context；
// 会话与 Agent 的具名联合在构造时即排除了同时传入 id 和 create 的情况。
func ValidateCloudAgentQueryOptions[D, T, U, S any, F ~string](options types.Options[D, T, U, S, F]) error {
	if options.ExperimentalCloudAgent == nil {
		return nil
	}
	value := reflect.ValueOf(options)
	var conflicts []string
	for i := range value.NumField() {
		name := value.Type().Field(i).Name
		if _, allowed := allowedTopLevelOptions[name]; allowed || value.Field(i).IsZero() {
			continue
		}
		switch name {
		case "CWD":
			name = "cwd"
		case "VPCEndpoint":
			name = "vpcEndpoint"
		case "SessionID":
			name = "sessionId"
		default:
			name = strings.ToLower(name[:1]) + name[1:]
		}
		conflicts = append(conflicts, name)
	}
	if len(conflicts) > 0 {
		return fmt.Errorf("options.experimentalCloudAgent cannot be combined with CLI runtime options: %s", strings.Join(conflicts, ", "))
	}
	if _, ok := accessTokenAuth(options.Auth); !ok {
		return &cloudAgentUnsupportedAuthError{}
	}

	var stream *types.CloudAgentStreamOptions
	var session *types.CloudAgentNewSessionOptions
	switch config := options.ExperimentalCloudAgent.(type) {
	case types.CloudAgentExistingSessionOptions:
		stream = config.Stream
	case *types.CloudAgentExistingSessionOptions:
		if config == nil {
			return errors.New("options.experimentalCloudAgent is required for CloudAgentQuery.")
		}
		stream = config.Stream
	case types.CloudAgentNewSessionOptions:
		stream, session = config.Stream, &config
	case *types.CloudAgentNewSessionOptions:
		if config == nil {
			return errors.New("options.experimentalCloudAgent is required for CloudAgentQuery.")
		}
		stream, session = config.Stream, config
	}
	if stream != nil && stream.DeltaFlushIntervalMs != nil {
		return errors.New("experimentalCloudAgent.stream.deltaFlushIntervalMs is not supported by the Cloud Agent API.")
	}
	if session != nil {
		if session.Agent == nil || reflect.ValueOf(session.Agent).Kind() == reflect.Pointer && reflect.ValueOf(session.Agent).IsNil() {
			return errors.New("options.experimentalCloudAgent.agent is required when experimentalCloudAgent.session.id is not provided.")
		}
		if session.Session.Create.EnvironmentID == "" {
			return errors.New("options.experimentalCloudAgent.session.create.environment_id is required when creating a Cloud Agent session.")
		}
	}
	return nil
}

// -------------------------------------------------------------------------
// TS 适配层: src/cloud-agent/cloud-agent-query.ts  createCloudAgentQuery
// -------------------------------------------------------------------------
// ctx 控制整个查询的生命周期，对应 TS 的外部 AbortSignal。
func CreateCloudAgentQuery(ctx context.Context, params CreateCloudAgentQueryParams) (types.Query[types.QueryMcpApi], error) {
	query, err := newCloudAgentQuery(ctx, params)
	if err != nil {
		return nil, err
	}
	return query, nil
}

// -------------------------------------------------------------------------
// TS 适配层: src/cloud-agent/cloud-agent-query.ts  CloudAgentQuery
// -------------------------------------------------------------------------
// Future 保存 Promise 的一次结算，通道表示不会失败的轮次屏障。查询的取消信号
// 同时唤醒输入与请求，替代 closedSignal。authExpiredFired 以 sync.Once 跨协程去重，mu 串行化 TS 事件循环中的状态转换。
type cloudAgentQuery struct {
	experimentalCloudAgent types.CloudAgentOptions
	inputStream            utils.PushQueue[types.SDKMessage]
	abortController        context.Context
	accessToken            string
	apiBase                string
	diagnostics            interface {
		Record(message string, cause error)
	}
	onAuthExpired         func()
	sessionReadyPromise   *utils.Future[cloudSessionReady]
	readLoopPromise       chan struct{}
	sseConnected          *utils.Future[struct{}]
	startedAt             time.Time
	closed                bool
	authExpiredFired      sync.Once
	sessionID             string
	assistantTextParts    []string
	currentTurn           *cloudTurn
	lastSSEEventID        *string
	seenSSEEventIDs       map[string]struct{}
	inputQueue            *utils.Future[struct{}]
	pendingInputs         int
	completedTurns        int
	detachExternalAbort   func() bool
	latestUsage           types.NonNullableUsage
	latestModelUsage      map[string]types.ModelUsage
	latestModelTokenUsage map[string]types.NonNullableUsage
	totalCostUSD          float64
	totalCredits          *float64
	terminalReason        *string
	postedMessages        int
	activeInputStreams    int
	resultEmitted         bool

	mu                   sync.Mutex
	cancel               context.CancelFunc
	completeSSEConnected func(struct{}, error) bool
	seenSSEEventOrder    []string // 保留 TS Set 的插入顺序，用于逐出最旧的 ID。
	pendingInterrupts    int      // 等待已提交的中断请求读取回执，避免 idle 提前取消该请求。
	diagnosticsStarted   sync.Once
	diagnosticsQueue     utils.PushQueue[func()]
}

// -------------------------------------------------------------------------
// TS 适配层: src/cloud-agent/cloud-agent-query.ts  CloudAgentQuery.constructor
// -------------------------------------------------------------------------
// ctx 承接外部 AbortSignal，控制查询、读取循环及初始输入的生命周期。
// 查询入口把文本转换为用户消息流，对应 TS 的 toUserMessageStream。
func newCloudAgentQuery(ctx context.Context, params CreateCloudAgentQueryParams) (*cloudAgentQuery, error) {
	if params.ExperimentalCloudAgent == nil {
		return nil, errors.New("options.experimentalCloudAgent is required for CloudAgentQuery.")
	}
	accessToken, err := resolveAccessToken(params.Auth, params.Env)
	if err != nil {
		return nil, err
	}
	q := &cloudAgentQuery{
		experimentalCloudAgent: params.ExperimentalCloudAgent,
		accessToken:            accessToken,
		apiBase:                resolveCloudAgentAPIBase(),
		diagnostics:            params.Diagnostics,
		onAuthExpired:          params.OnAuthExpired,
		readLoopPromise:        make(chan struct{}),
		startedAt:              time.Now(),
		seenSSEEventIDs:        make(map[string]struct{}),
	}
	q.abortController, q.cancel = context.WithCancel(ctx)
	q.sseConnected, q.completeSSEConnected = utils.NewFuture[struct{}]()
	q.inputQueue = utils.CompletedFuture(struct{}{}, nil)
	q.sessionReadyPromise = utils.StartFuture(q.abortController, q.initializeCloudSession)
	q.mu.Lock()
	q.detachExternalAbort = context.AfterFunc(ctx, q.finish)
	q.activeInputStreams = 1 // 先登记初始输入，再允许 SSE 读取和结束查询。
	q.mu.Unlock()
	go func() {
		defer close(q.readLoopPromise)
		defer q.diagnosticsQueue.End()
		if err := q.readCloudEvents(); err != nil {
			q.mu.Lock()
			defer q.mu.Unlock()
			q.completeSSEConnected(struct{}{}, err)
			if q.closed {
				return
			}
			if q.abortController.Err() != nil {
				q.finishLocked()
				return
			}
			if q.currentTurn != nil && !q.currentTurn.settled {
				q.emitErrorResultMessage(err.Error())
				q.finishLocked()
			} else {
				q.fail(err)
			}
		}
	}()
	go q.streamInput(ctx, params.Prompt)
	return q, nil
}

// -------------------------------------------------------------------------
// TS 适配层: src/cloud-agent/cloud-agent-query.ts  CloudAgentQuery[Symbol.asyncIterator], CloudAgentQuery.next, CloudAgentQuery.return
// -------------------------------------------------------------------------
// Go 迭代器通过 Next 读取，ctx 只约束本次读取。调用方退出迭代后通过 Close 清理查询。
func (q *cloudAgentQuery) Next(ctx context.Context) (types.SDKMessage, error) {
	return q.inputStream.Next(ctx)
}

// -------------------------------------------------------------------------
// TS 适配层: src/cloud-agent/cloud-agent-query.ts  CloudAgentQuery.throw
// -------------------------------------------------------------------------
// 对应 inputStream.throw，通过队列的 Fail 将非 nil error 交给 Next。
func (q *cloudAgentQuery) Throw(err error) {
	if err != nil {
		q.inputStream.Fail(err)
	}
}

// InitializationResult 的 ctx 约束本次等待。会话初始化使用查询自己的 context。
func (q *cloudAgentQuery) InitializationResult(ctx context.Context) (types.SDKControlInitializeResponse, error) {
	ready, err := q.sessionReadyPromise.Await(ctx)
	if err != nil {
		return types.SDKControlInitializeResponse{}, err
	}
	init := ready.init
	init.AvailableOutputStyles = slices.Clone(init.AvailableOutputStyles)
	return init, nil
}

// StreamInput 的 ctx 控制此输入流的读取。后台失败通过 Next 交付。
func (q *cloudAgentQuery) StreamInput(ctx context.Context, stream types.QueryUserMessages) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed {
		return errors.New("Cloud Agent query is closed.")
	}
	if stream == nil || reflect.ValueOf(stream).Kind() == reflect.Pointer && reflect.ValueOf(stream).IsNil() {
		return errors.New("stream prompt requires a user message iterator")
	}
	q.activeInputStreams++
	go q.streamInput(ctx, stream)
	return nil
}

func (q *cloudAgentQuery) streamInput(ctx context.Context, stream types.QueryUserMessages) {
	inputCtx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(q.abortController, cancel)
	defer stop()
	defer cancel()
	finishWhenDone := true
	defer func() {
		q.mu.Lock()
		defer q.mu.Unlock()
		q.activeInputStreams--
		if finishWhenDone {
			q.finishIfInputsComplete()
		}
	}()
	// 会话和 SSE 的失败由读循环统一交付，避免输入等待抢先关闭查询。
	if _, err := q.sessionReadyPromise.Await(inputCtx); err != nil {
		finishWhenDone = inputCtx.Err() != nil
		return
	}
	if _, err := q.sseConnected.Await(inputCtx); err != nil {
		finishWhenDone = inputCtx.Err() != nil
		return
	}
	if inputCtx.Err() != nil {
		return
	}
	// -------------------------------------------------------------------------
	// TS 适配层: src/cloud-agent/cloud-agent-query.ts  CloudAgentQuery.streamInput
	// -------------------------------------------------------------------------
	// 可选 io.Closer 承接 iterator.return()。提前退出时异步清理，取消时也能
	// 通知仍阻塞在 Next 的迭代器；自然读到 EOF 时由迭代器自行结算。
	inputDone := false
	if closer, ok := stream.(io.Closer); ok {
		closeInput := sync.OnceFunc(func() {
			defer func() { _ = recover() }()
			_ = closer.Close()
		})
		stopClose := context.AfterFunc(inputCtx, closeInput)
		defer func() {
			stopClose()
			if !inputDone {
				go closeInput()
			}
		}()
	}
	for inputCtx.Err() == nil {
		msg, err := stream.Next(inputCtx)
		if errors.Is(err, io.EOF) {
			inputDone = true
			return
		}
		if inputCtx.Err() != nil {
			return
		}
		if err == nil {
			var content protocol.BlocksContent
			content, err = toCloudUserContent(msg)
			if err == nil {
				err = q.enqueueInput(content)
			}
		}
		if err != nil {
			q.mu.Lock()
			q.fail(err)
			q.mu.Unlock()
			return
		}
	}
}

func (q *cloudAgentQuery) enqueueInput(content protocol.BlocksContent) (err error) {
	q.mu.Lock()
	q.pendingInputs++
	previous := q.inputQueue
	pending, complete := utils.NewFuture[struct{}]()
	q.inputQueue = pending
	q.mu.Unlock()
	defer func() {
		q.mu.Lock()
		defer q.mu.Unlock()
		if err != nil && q.abortController.Err() == nil {
			q.fail(err)
		}
		complete(struct{}{}, nil)
		q.pendingInputs--
		q.finishIfInputsComplete()
	}()
	if _, err := previous.Await(q.abortController); err != nil {
		return err
	}
	q.mu.Lock()
	if q.closed {
		q.mu.Unlock()
		return nil
	}
	turn := q.beginPendingTurn()
	q.mu.Unlock()
	postedEvents, err := q.postSessionEvents(q.abortController, []cloudInputEvent{{Type: cloudEventUserMessage, Content: &content}})
	if err != nil {
		return err
	}
	q.mu.Lock()
	if q.closed {
		q.mu.Unlock()
		return nil
	}
	index := slices.IndexFunc(postedEvents, func(event postedCloudEvent) bool {
		return event.Type != nil && *event.Type == cloudEventUserMessage
	})
	if index < 0 || !nonempty(postedEvents[index].ID) && !nonempty(postedEvents[index].TurnID) {
		q.mu.Unlock()
		return errors.New("Cloud user.message response did not include an event id or turn_id.")
	}
	q.postedMessages++
	q.activateTurn(turn, postedEvents[index])
	q.mu.Unlock()
	select {
	case <-turn.completion:
	case <-q.abortController.Done():
	}
	return nil
}

// -------------------------------------------------------------------------
// TS 适配层: src/cloud-agent/cloud-agent-query.ts  CloudAgentQuery.interrupt
// -------------------------------------------------------------------------
// ctx 控制本次请求。最后一轮自然结束时等待已开始的中断回执；显式关闭及查询取消仍中断请求。
func (q *cloudAgentQuery) Interrupt(ctx context.Context) (*types.SDKControlInterruptResponse, error) {
	q.mu.Lock()
	if q.closed {
		q.mu.Unlock()
		return nil, errors.New("Cloud Agent query is closed.")
	}
	q.pendingInterrupts++
	q.mu.Unlock()
	defer func() {
		q.mu.Lock()
		defer q.mu.Unlock()
		q.pendingInterrupts--
		q.finishIfInputsComplete()
	}()
	requestCtx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(q.abortController, cancel)
	defer stop()
	defer cancel()
	if _, err := q.sessionReadyPromise.Await(requestCtx); err != nil {
		return nil, err
	}
	_, err := q.postSessionEvents(requestCtx, []cloudInputEvent{{Type: cloudEventUserInterrupt}})
	return nil, err
}

func (q *cloudAgentQuery) CancelAsyncMessage(context.Context, string) (bool, error) {
	return false, q.unsupported("cancelAsyncMessage")
}

func (q *cloudAgentQuery) SendHostAction(context.Context, types.HostActionParams) error {
	return errors.New("Host actions are not supported by Cloud Agent queries.")
}

func (q *cloudAgentQuery) StopTask(context.Context, string) error {
	return q.unsupported("stopTask")
}

func (q *cloudAgentQuery) BackgroundTasks(context.Context, *string) (bool, error) {
	return false, q.unsupported("backgroundTasks")
}

func (q *cloudAgentQuery) SetPermissionMode(context.Context, types.PermissionMode) error {
	return q.unsupported("setPermissionMode")
}

func (q *cloudAgentQuery) SetModel(context.Context, *string) error {
	return q.unsupported("setModel")
}

func (q *cloudAgentQuery) SetProxy(context.Context, *string) error {
	return q.unsupported("setProxy")
}

func (q *cloudAgentQuery) GenerateSessionTitle(context.Context, string, *types.GenerateSessionTitleOptions) (*string, error) {
	return nil, q.unsupported("generateSessionTitle")
}

func (q *cloudAgentQuery) AddDirectories(context.Context, []string) (types.SDKControlAddDirectoriesResponse, error) {
	return types.SDKControlAddDirectoriesResponse{}, q.unsupported("addDirectories")
}

func (q *cloudAgentQuery) ApplyFlagSettings(context.Context, types.Settings) error {
	return q.unsupported("applyFlagSettings")
}

func (q *cloudAgentQuery) SupportedCommands(context.Context) ([]types.SlashCommand, error) {
	return nil, q.unsupported("supportedCommands")
}

func (q *cloudAgentQuery) GetAvailableModels(context.Context, *types.GetAvailableModelsOptions) ([]types.ModelInfo, error) {
	return nil, q.unsupported("getAvailableModels")
}

func (q *cloudAgentQuery) ListByokProviders(context.Context) ([]types.BYOKProviderInfo, error) {
	return nil, q.unsupported("listByokProviders")
}

func (q *cloudAgentQuery) ValidateByokModel(context.Context, types.BYOKModelValidationInput) (*bool, error) {
	return nil, q.unsupported("validateByokModel")
}

func (q *cloudAgentQuery) ListByokConfigs(context.Context, *types.ListByokConfigsOptions) ([]types.ByokConfigInfo, error) {
	return nil, q.unsupported("listByokConfigs")
}

func (q *cloudAgentQuery) CreateByokConfig(context.Context, types.CreateByokConfigInput) (types.ByokConfigReference, error) {
	return nil, q.unsupported("createByokConfig")
}

func (q *cloudAgentQuery) UpdateByokConfig(context.Context, types.UpdateByokConfigInput) error {
	return q.unsupported("updateByokConfig")
}

func (q *cloudAgentQuery) DeleteByokConfig(context.Context, types.DeleteByokConfigInput) error {
	return q.unsupported("deleteByokConfig")
}

func (q *cloudAgentQuery) CheckByokConfig(context.Context, types.CheckByokConfigInput) (types.ByokConfigCheckResult, error) {
	return types.ByokConfigCheckResult{}, q.unsupported("checkByokConfig")
}

func (q *cloudAgentQuery) SupportedAgents(context.Context) ([]types.AgentInfo, error) {
	return nil, q.unsupported("supportedAgents")
}

func (q *cloudAgentQuery) McpServerStatus(context.Context) ([]types.McpServerStatus, error) {
	return nil, q.unsupported("mcpServerStatus")
}

func (q *cloudAgentQuery) GetContextUsage(context.Context) (types.SDKControlGetContextUsageResponse, error) {
	return types.SDKControlGetContextUsageResponse{}, q.unsupported("getContextUsage")
}

func (q *cloudAgentQuery) GetUsageInfo(context.Context) (*types.UsageInfo, error) {
	return nil, q.unsupported("getUsageInfo")
}

func (q *cloudAgentQuery) ReloadPlugins(context.Context, *types.ReloadPluginsOptions) (types.SDKControlReloadPluginsResponse, error) {
	return types.SDKControlReloadPluginsResponse{}, q.unsupported("reloadPlugins")
}

func (q *cloudAgentQuery) ReloadSkills(context.Context) (types.SDKControlReloadSkillsResponse, error) {
	return types.SDKControlReloadSkillsResponse{}, q.unsupported("reloadSkills")
}

func (q *cloudAgentQuery) GetSkillsDialog(context.Context) (types.SDKControlGetSkillsDialogResponse, error) {
	return types.SDKControlGetSkillsDialogResponse{}, q.unsupported("getSkillsDialog")
}

func (q *cloudAgentQuery) ListPlugins(context.Context) ([]types.PluginDetails, error) {
	return nil, q.unsupported("listPlugins")
}

func (q *cloudAgentQuery) AccountInfo(context.Context) (types.AccountInfo, error) {
	return types.AccountInfo{}, q.unsupported("accountInfo")
}

func (q *cloudAgentQuery) RewindFiles(context.Context, string, *types.RewindFilesOptions) (types.RewindFilesResult, error) {
	return types.RewindFilesResult{}, q.unsupported("rewindFiles")
}

func (q *cloudAgentQuery) Rewind(context.Context, string, *types.RewindOptions) (types.RewindResult, error) {
	return types.RewindResult{}, q.unsupported("rewind")
}

func (q *cloudAgentQuery) SeedReadState(context.Context, string, float64) error {
	return q.unsupported("seedReadState")
}

func (q *cloudAgentQuery) FlushMemory(context.Context) error {
	return q.unsupported("flushMemory")
}

func (q *cloudAgentQuery) FlushSkillEvolution(context.Context) error {
	return q.unsupported("flushSkillEvolution")
}

func (q *cloudAgentQuery) RefreshMemory(context.Context) error {
	return q.unsupported("refreshMemory")
}

func (q *cloudAgentQuery) McpAuthenticate(context.Context, string, *string) (types.McpAuthenticateResult, error) {
	return types.McpAuthenticateResult{}, q.unsupported("mcpAuthenticate")
}

func (q *cloudAgentQuery) McpSubmitOAuthCallbackURL(context.Context, string, string) error {
	return q.unsupported("mcpSubmitOAuthCallbackUrl")
}

func (q *cloudAgentQuery) Close() error {
	q.finish()
	<-q.readLoopPromise
	return nil
}

// -------------------------------------------------------------------------
// TS 适配层: src/cloud-agent/cloud-agent-query.ts  CloudAgentQuery.initializeCloudSession
// -------------------------------------------------------------------------
// ctx 来自查询初始化任务，传入创建 Agent 与会话的 HTTP 请求。
func (q *cloudAgentQuery) initializeCloudSession(ctx context.Context) (cloudSessionReady, error) {
	if err := ctx.Err(); err != nil {
		return cloudSessionReady{}, err
	}
	var sessionID string
	var newSession *types.CloudAgentNewSessionOptions
	switch config := q.experimentalCloudAgent.(type) {
	case types.CloudAgentExistingSessionOptions:
		sessionID = config.Session.ID
	case *types.CloudAgentExistingSessionOptions:
		sessionID = config.Session.ID
	case types.CloudAgentNewSessionOptions:
		newSession = &config
	case *types.CloudAgentNewSessionOptions:
		newSession = config
	}
	if newSession != nil {
		agentID, err := q.resolveAgentID(ctx, newSession.Agent)
		if err != nil {
			return cloudSessionReady{}, err
		}
		created, err := q.requestJSON(ctx, "/sessions", http.MethodPost, toCloudSessionCreateWire(agentID, newSession.Session.Create))
		if err != nil {
			return cloudSessionReady{}, err
		}
		sessionID, err = requireStringID(created, "Cloud session")
		if err != nil {
			return cloudSessionReady{}, err
		}
	}
	q.mu.Lock()
	q.sessionID = sessionID
	q.mu.Unlock()
	q.record("[cloud-agent] session ready: "+sessionID, nil)
	return cloudSessionReady{
		sessionID: sessionID,
		init: types.SDKControlInitializeResponse{
			Commands:              []types.SlashCommand{},
			Agents:                []types.AgentInfo{},
			OutputStyle:           "cloud-agent",
			AvailableOutputStyles: []string{"cloud-agent"},
			Models:                []types.ModelInfo{},
		},
	}, nil
}

// -------------------------------------------------------------------------
// TS 适配层: src/cloud-agent/cloud-agent-query.ts  CloudAgentQuery.resolveAgentId
// -------------------------------------------------------------------------
// 接收已判别的 Agent 分支，ctx 传递初始化任务的取消信号。
func (q *cloudAgentQuery) resolveAgentID(ctx context.Context, agent types.CloudAgentReference) (string, error) {
	var create types.AgentCreateParams
	switch ref := agent.(type) {
	case types.CloudAgentExistingReference:
		return ref.ID, nil
	case *types.CloudAgentExistingReference:
		return ref.ID, nil
	case types.CloudAgentCreateReference:
		create = ref.Create
	case *types.CloudAgentCreateReference:
		create = ref.Create
	default:
		return "", errors.New("options.experimentalCloudAgent.agent is required when experimentalCloudAgent.session.id is not provided.")
	}
	created, err := q.requestJSON(ctx, "/agents", http.MethodPost, toCloudAgentCreateWire(create))
	if err != nil {
		return "", err
	}
	return requireStringID(created, "Cloud agent")
}

func (q *cloudAgentQuery) readCloudEvents() error {
	// HTTP 初始化由查询 context 取消，读取循环等待初始化任务实际退出后再交还 Close。
	ready, err := q.sessionReadyPromise.Await(context.WithoutCancel(q.abortController))
	if err != nil {
		return err
	}
	reconnectAttempts, completedTurnsAtConnect := 0, 0
	connectionAttempted := false
	for q.abortController.Err() == nil {
		streamErr := q.readCloudEventStream(ready.sessionID, connectionAttempted)
		connectionAttempted = true
		if q.abortController.Err() != nil {
			return nil
		}
		if streamErr != nil && !isRetryableSSEError(streamErr) {
			return streamErr
		}
		q.mu.Lock()
		completedTurns := q.completedTurns
		q.mu.Unlock()
		if completedTurns != completedTurnsAtConnect {
			reconnectAttempts = 0
			completedTurnsAtConnect = completedTurns
		}
		if reconnectAttempts >= maxSSEReconnectAttempts {
			const message = "Cloud Agent SSE stream closed before the current turn reached a terminal state; reconnect attempts exhausted."
			if streamErr == nil {
				return errors.New(message)
			}
			return &sseReconnectError{cause: streamErr, message: message}
		}
		reconnectAttempts++
		delay(q.abortController, time.Duration(250*reconnectAttempts)*time.Millisecond)
	}
	return nil
}

func (q *cloudAgentQuery) readCloudEventStream(sessionID string, reconnecting bool) error {
	q.mu.Lock()
	// 如果服务端已收输入而首个 SSE 连接还未收到任何事件，等待 POST 回执建立恢复边界。
	for reconnecting && q.currentTurn != nil && q.currentTurn.posting && !q.closed {
		receiptReady := q.currentTurn.receiptReady
		q.mu.Unlock()
		select {
		case <-receiptReady:
		case <-q.abortController.Done():
			return nil
		}
		q.mu.Lock()
	}
	if q.closed {
		q.mu.Unlock()
		return nil
	}
	afterID := q.lastSSEEventID
	if afterID == nil && reconnecting && q.currentTurn != nil && q.currentTurn.userEventID != nil {
		afterID = q.currentTurn.userEventID
		if nonempty(afterID) {
			q.currentTurn.started = true // Last-Event-ID 不会重放该 ID 本身。
		}
	}
	if afterID == nil {
		switch config := q.experimentalCloudAgent.(type) {
		case types.CloudAgentExistingSessionOptions:
			if config.Stream != nil {
				afterID = config.Stream.AfterID
			}
		case *types.CloudAgentExistingSessionOptions:
			if config.Stream != nil {
				afterID = config.Stream.AfterID
			}
		case types.CloudAgentNewSessionOptions:
			if config.Stream != nil {
				afterID = config.Stream.AfterID
			}
		case *types.CloudAgentNewSessionOptions:
			if config.Stream != nil {
				afterID = config.Stream.AfterID
			}
		}
	}
	q.mu.Unlock()
	endpoint := q.apiBase + "/sessions/" + url.PathEscape(sessionID) + "/events/stream"
	request, err := http.NewRequestWithContext(q.abortController, http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	request.Header = q.authHeaders("text/event-stream", "")
	if nonempty(afterID) {
		request.Header.Set("Last-Event-ID", *afterID)
	}
	response, err := cloudAgentHTTPClient.Do(request)
	if err != nil {
		return &sseTransportError{err}
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		q.handleAuthFailure(response.StatusCode)
		return toCloudAPIError(response)
	}
	if response.StatusCode == http.StatusNoContent || response.StatusCode == http.StatusResetContent {
		return errors.New("Cloud Agent SSE response did not include a body.")
	}
	q.completeSSEConnected(struct{}{}, nil)
	return q.readSSEBody(response.Body)
}

// -------------------------------------------------------------------------
// TS 适配层: src/cloud-agent/cloud-agent-query.ts  CloudAgentQuery.readSseBody, CloudAgentQuery.consumeSseLine
// -------------------------------------------------------------------------
// bufio 逐段读到 LF，按字节限制行缓冲与事件数据。超长行丢弃到下一个 LF，再恢复解析。
type sseFrame struct {
	id      *string
	event   *string
	data    strings.Builder
	hasData bool
}

func (q *cloudAgentQuery) readSSEBody(body io.Reader) error {
	reader := bufio.NewReader(body)
	var current sseFrame
	var line []byte
	var droppingLine bool
	firstLine := true
	for q.abortController.Err() == nil {
		chunk, err := reader.ReadSlice('\n')
		if !droppingLine {
			if len(line)+len(chunk) > maxSSEBufferBytes+1 {
				q.record(fmt.Sprintf("[cloud-agent] SSE line exceeded %d bytes; resetting buffer.", maxSSEBufferBytes), nil)
				current, line, droppingLine = sseFrame{}, nil, true
			} else {
				line = append(line, chunk...)
			}
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if !droppingLine && len(line) != 0 && (err == nil || errors.Is(err, io.EOF)) {
			text := strings.TrimSuffix(strings.TrimSuffix(string(line), "\n"), "\r")
			if firstLine {
				text = strings.TrimPrefix(text, "\ufeff")
			}
			if err := q.consumeSSELine(strings.ToValidUTF8(text, "\ufffd"), &current); err != nil {
				return err
			}
		}
		firstLine = false
		line, droppingLine = line[:0], false
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return &sseTransportError{err}
		}
	}
	return nil
}

func (q *cloudAgentQuery) consumeSSELine(line string, current *sseFrame) error {
	if line == "" {
		id, event, data, hasData := current.id, current.event, current.data.String(), current.hasData
		*current = sseFrame{}
		if nonempty(event) || hasData {
			eventType := "message"
			if event != nil {
				eventType = *event
			}
			return q.handleSSEEvent(sseEvent{
				id:    id,
				event: eventType,
				data:  parseSSEData(data),
			})
		}
		return nil
	}
	if strings.HasPrefix(line, ":") {
		return nil
	}
	field, value, _ := strings.Cut(line, ":")
	value = strings.TrimPrefix(value, " ")
	switch field {
	case "id":
		current.id = &value
	case "event":
		current.event = &value
	case "data":
		if current.hasData {
			current.data.WriteByte('\n')
		}
		if current.data.Len()+len(value) > maxSSEEventBytes {
			q.record(fmt.Sprintf("[cloud-agent] SSE event data exceeded %d bytes; dropping event.", maxSSEEventBytes), nil)
			*current = sseFrame{}
			return nil
		}
		current.data.WriteString(value)
		current.hasData = true
	}
	return nil
}

func (q *cloudAgentQuery) handleSSEEvent(event sseEvent) error {
	var data map[string]json.RawMessage
	_ = json.Unmarshal(event.data, &data)
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed {
		return nil
	}
	eventID := event.id
	if eventID == nil {
		eventID = getStringProperty(data, "id")
	}
	if nonempty(eventID) {
		if _, seen := q.seenSSEEventIDs[*eventID]; seen {
			return nil
		}
		q.seenSSEEventIDs[*eventID] = struct{}{}
		q.seenSSEEventOrder = append(q.seenSSEEventOrder, *eventID)
		if len(q.seenSSEEventOrder) > maxSeenSSEEvents {
			delete(q.seenSSEEventIDs, q.seenSSEEventOrder[0])
			q.seenSSEEventOrder = q.seenSSEEventOrder[1:]
		}
		q.lastSSEEventID, event.id = eventID, eventID
	}
	eventType := event.event
	if kind := getStringProperty(data, "type"); kind != nil {
		eventType = *kind
	}
	eventTurnID := getStringProperty(data, "turn_id")
	message := &types.SDKCloudAgentEventMessage{
		Event:     eventType,
		Data:      slices.Clone(event.data),
		SessionID: q.sessionID,
	}
	if event.id != nil {
		id := *event.id
		message.ID, message.UUID = &id, id
	} else {
		message.UUID = uuid.NewString()
	}
	q.inputStream.Push(message)
	turn := q.currentTurn
	if turn == nil || turn.settled {
		return nil
	}
	if turn.posting {
		if len(turn.pendingEvents) >= maxPendingTurnEvents {
			return errors.New("Cloud Agent pending event buffer exceeded its limit before the user message was acknowledged.")
		}
		turn.pendingEvents = append(turn.pendingEvents, pendingTurnEvent{
			event:  event,
			kind:   eventType,
			turnID: eventTurnID,
		})
		return nil
	}
	q.applyTurnEvent(turn, event, eventType, eventTurnID)
	return nil
}

func (q *cloudAgentQuery) applyTurnEvent(turn *cloudTurn, event sseEvent, eventType string, eventTurnID *string) {
	if turn.settled || turn != q.currentTurn {
		return
	}
	isUserBoundary := eventType == cloudEventUserMessage && equalString(event.id, turn.userEventID)
	if nonempty(turn.turnID) {
		if eventTurnID != nil && !equalString(eventTurnID, turn.turnID) {
			return
		}
		if !turn.started && !equalString(eventTurnID, turn.turnID) && !isUserBoundary {
			return
		}
	} else if !turn.started && !isUserBoundary {
		// 没有 turn_id 时，旧轮次的文本、用量和终止事件只走原始事件流。
		return
	}
	turn.started = true
	q.handleCurrentTurnEvent(event, eventType)
}

func (q *cloudAgentQuery) handleCurrentTurnEvent(event sseEvent, eventType string) {
	var data map[string]json.RawMessage
	_ = json.Unmarshal(event.data, &data)
	switch eventType {
	case cloudEventAgentMessage:
		if content := getCloudContentText(data["content"]); content != "" {
			q.assistantTextParts = append(q.assistantTextParts, content)
		}
	case cloudEventModelRequestEnd:
		q.captureUsage(data)
	case cloudEventUsage:
		if totalCredits := getNumberProperty(data, "total_credits"); totalCredits != nil {
			q.totalCredits = totalCredits
		}
	case cloudEventIdle:
		q.terminalReason = getStringProperty(getObjectProperty(data, "stop_reason"), "type")
		q.emitSuccessResult()
	case cloudEventError:
		q.emitErrorResult(event)
		q.finishLocked()
	case cloudEventTerminated:
		q.terminalReason = getStringProperty(getObjectProperty(data, "stop_reason"), "type")
		q.emitSuccessResult()
		q.finishLocked()
	}
}

func (q *cloudAgentQuery) beginPendingTurn() *cloudTurn {
	turn := &cloudTurn{
		posting:      true,
		receiptReady: make(chan struct{}),
		completion:   make(chan struct{}),
	}
	q.currentTurn = turn
	q.assistantTextParts = nil
	q.latestUsage = zeroUsage()
	q.latestModelUsage = make(map[string]types.ModelUsage)
	q.latestModelTokenUsage = make(map[string]types.NonNullableUsage)
	q.totalCostUSD = 0
	q.terminalReason = nil
	q.resultEmitted = false
	return turn
}

func (q *cloudAgentQuery) activateTurn(turn *cloudTurn, posted postedCloudEvent) {
	turn.posting = false
	turn.userEventID = posted.ID
	turn.turnID = posted.TurnID
	close(turn.receiptReady)
	pendingEvents := turn.pendingEvents
	turn.pendingEvents = nil
	for _, pending := range pendingEvents {
		q.applyTurnEvent(turn, pending.event, pending.kind, pending.turnID)
		if q.closed || turn.settled {
			break
		}
	}
}

func (q *cloudAgentQuery) finishIfInputsComplete() {
	if !q.closed && q.activeInputStreams == 0 && q.pendingInputs == 0 && q.pendingInterrupts == 0 && (q.currentTurn == nil || q.currentTurn.settled) {
		q.finishLocked()
	}
}

func (q *cloudAgentQuery) settleCurrentTurn() {
	if q.currentTurn == nil || q.currentTurn.settled {
		return
	}
	q.currentTurn.settled = true
	close(q.currentTurn.completion)
	q.completedTurns++
}

func (q *cloudAgentQuery) emitSuccessResult() {
	if q.resultEmitted || q.closed {
		return
	}
	q.resultEmitted = true
	result := q.buildResultBase()
	result.Result = strings.Join(q.assistantTextParts, "")
	q.inputStream.Push(&result)
	q.settleCurrentTurn()
}

func (q *cloudAgentQuery) emitErrorResult(event sseEvent) {
	var data map[string]json.RawMessage
	_ = json.Unmarshal(event.data, &data)
	message := getStringProperty(data, "error")
	if message == nil {
		message = getStringProperty(getObjectProperty(data, "error"), "message")
	}
	if message == nil {
		fallback := "Cloud Agent session failed."
		message = &fallback
	}
	q.emitErrorResultMessage(*message)
}

func (q *cloudAgentQuery) emitErrorResultMessage(message string) {
	if q.resultEmitted || q.closed {
		return
	}
	q.resultEmitted = true
	base := q.buildResultBase()
	q.inputStream.Push(&protocol.SDKResultError{
		Subtype:           "error_during_execution",
		DurationMS:        base.DurationMS,
		DurationAPIMS:     base.DurationAPIMS,
		IsError:           true,
		NumTurns:          base.NumTurns,
		TotalCostUSD:      base.TotalCostUSD,
		TotalCredits:      base.TotalCredits,
		Usage:             base.Usage,
		ModelUsage:        base.ModelUsage,
		PermissionDenials: base.PermissionDenials,
		Errors:            []string{message},
		TerminalReason:    base.TerminalReason,
		UUID:              base.UUID,
		SessionID:         base.SessionID,
	})
	q.settleCurrentTurn()
}

// -------------------------------------------------------------------------
// TS 适配层: src/cloud-agent/cloud-agent-query.ts  CloudAgentQuery.buildResultBase
// -------------------------------------------------------------------------
// 成功与失败为冻结的具名消息，两者共用成功结构中相同的基础值。
func (q *cloudAgentQuery) buildResultBase() protocol.SDKResultSuccess {
	elapsed := time.Since(q.startedAt).Milliseconds()
	var terminalReason json.RawMessage
	if q.terminalReason != nil {
		terminalReason, _ = json.Marshal(*q.terminalReason)
	}
	var totalCredits *float64
	if q.totalCredits != nil {
		value := *q.totalCredits
		totalCredits = &value
	}
	return protocol.SDKResultSuccess{
		DurationMS:        elapsed,
		DurationAPIMS:     elapsed,
		NumTurns:          max(1, q.postedMessages),
		TotalCostUSD:      q.totalCostUSD,
		TotalCredits:      totalCredits,
		Usage:             q.latestUsage,
		ModelUsage:        q.latestModelUsage,
		PermissionDenials: []protocol.SDKPermissionDenial{},
		UUID:              uuid.NewString(),
		SessionID:         q.sessionID,
		TerminalReason:    terminalReason,
	}
}

type cloudInputEvent struct {
	Type    string                  `json:"type"`
	Content *protocol.BlocksContent `json:"content,omitempty"`
}

// -------------------------------------------------------------------------
// TS 适配层: src/cloud-agent/cloud-agent-query.ts  CloudAgentQuery.postSessionEvents
// -------------------------------------------------------------------------
// ctx 一并约束会话 ID 等待和提交请求，中断请求沿用调用方的取消期限。
func (q *cloudAgentQuery) postSessionEvents(ctx context.Context, events []cloudInputEvent) ([]postedCloudEvent, error) {
	ready, err := q.sessionReadyPromise.Await(ctx)
	if err != nil {
		return nil, err
	}
	response, err := q.requestJSON(ctx, "/sessions/"+url.PathEscape(ready.sessionID)+"/events", http.MethodPost, struct {
		Events []cloudInputEvent `json:"events"`
	}{Events: events})
	if err != nil {
		return nil, err
	}
	return toPostedCloudEvents(response), nil
}

func (q *cloudAgentQuery) captureUsage(data map[string]json.RawMessage) {
	usage := getObjectProperty(data, "usage")
	credits := getNumberProperty(getObjectProperty(data, "model_usage"), "credits")
	if credits == nil {
		credits = getNumberProperty(usage, "credits")
	}
	if usage == nil && credits == nil {
		return
	}
	q.latestUsage = mergeUsage(q.latestUsage, usage, credits)
	cost := getNumberProperty(data, "total_cost_usd")
	if cost == nil {
		cost = getNumberProperty(data, "cost_usd")
	}
	if cost == nil {
		cost = getNumberProperty(usage, "total_cost_usd")
	}
	if cost == nil {
		cost = getNumberProperty(usage, "cost_usd")
	}
	var costUSD float64
	if cost != nil {
		costUSD = *cost
		q.totalCostUSD += costUSD
	}
	model := getStringProperty(data, "model")
	if model == nil {
		model = getStringProperty(usage, "model")
	}
	if nonempty(model) {
		modelUsage, exists := q.latestModelTokenUsage[*model]
		if !exists {
			modelUsage = zeroUsage()
		}
		modelUsage = mergeUsage(modelUsage, usage, credits)
		q.latestModelTokenUsage[*model] = modelUsage
		q.latestModelUsage[*model] = toModelUsage(modelUsage, q.latestModelUsage[*model].CostUSD+costUSD)
	}
}

// -------------------------------------------------------------------------
// TS 适配层: src/cloud-agent/cloud-agent-query.ts  CloudAgentQuery.requestJson
// -------------------------------------------------------------------------
// ctx 控制本次 HTTP 请求，调用方传查询生命周期或已关联查询的中断请求上下文。
func (q *cloudAgentQuery) requestJSON(ctx context.Context, path, method string, body any) (map[string]json.RawMessage, error) {
	var reader io.Reader
	var contentType string
	if body != nil {
		var buffer bytes.Buffer
		encoder := json.NewEncoder(&buffer)
		encoder.SetEscapeHTML(false)
		if err := encoder.Encode(body); err != nil {
			return nil, err
		}
		reader = bytes.NewReader(bytes.TrimSuffix(buffer.Bytes(), []byte{'\n'}))
		contentType = "application/json"
	}
	request, err := http.NewRequestWithContext(ctx, method, q.apiBase+path, reader)
	if err != nil {
		return nil, err
	}
	request.Header = q.authHeaders("application/json", contentType)
	response, err := cloudAgentHTTPClient.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		q.handleAuthFailure(response.StatusCode)
		return nil, toCloudAPIError(response)
	}
	if response.StatusCode == http.StatusNoContent {
		return nil, nil
	}
	raw, err := io.ReadAll(response.Body)
	if err != nil {
		if cause := context.Cause(ctx); cause != nil {
			return nil, cause
		}
		return nil, nil
	}
	var value map[string]json.RawMessage
	if err := json.Unmarshal(raw, &value); err != nil {
		return nil, nil
	}
	return value, nil
}

// -------------------------------------------------------------------------
// TS 适配层: src/cloud-agent/cloud-agent-query.ts  CloudAgentQuery.readCloudEventStream, CloudAgentQuery.requestJson
// -------------------------------------------------------------------------
// fetch 跟随至多 20 次重定向，跨源后移除认证头。Go 默认按主机名而非源判断。
var cloudAgentHTTPClient = &http.Client{CheckRedirect: func(request *http.Request, via []*http.Request) error {
	if len(via) > 20 {
		return errors.New("Cloud Agent HTTP request exceeded 20 redirects")
	}
	previous := via[len(via)-1]
	if previous.Header.Get("Authorization") == "" || !sameHTTPOrigin(previous.URL, request.URL) {
		request.Header.Del("Authorization")
	}
	return nil
}}

func sameHTTPOrigin(a, b *url.URL) bool {
	if !strings.EqualFold(a.Hostname(), b.Hostname()) || a.Scheme != b.Scheme {
		return false
	}
	defaultPort := "80"
	if a.Scheme == "https" {
		defaultPort = "443"
	}
	aPort, bPort := a.Port(), b.Port()
	if aPort == "" {
		aPort = defaultPort
	}
	if bPort == "" {
		bPort = defaultPort
	}
	return aPort == bPort
}

// -------------------------------------------------------------------------
// TS 适配层: src/cloud-agent/cloud-agent-query.ts  CloudAgentQuery.authHeaders
// -------------------------------------------------------------------------
// Go 按原对象成员的顺序传入 Accept 和 Content-Type，空 Content-Type 表示缺省。
func (q *cloudAgentQuery) authHeaders(accept, contentType string) http.Header {
	headers := make(http.Header)
	headers.Set("Authorization", "Bearer "+q.accessToken)
	headers.Set("Accept", accept)
	if contentType != "" {
		headers.Set("Content-Type", contentType)
	}
	return headers
}

func (q *cloudAgentQuery) handleAuthFailure(status int) {
	if status != http.StatusUnauthorized && status != http.StatusForbidden {
		return
	}
	q.authExpiredFired.Do(func() {
		if q.onAuthExpired == nil {
			return
		}
		go func() {
			defer func() {
				if failure := recover(); failure != nil {
					q.record("[cloud-agent] onAuthExpired callback threw:", fmt.Errorf("%v", failure))
				}
			}()
			q.onAuthExpired()
		}()
	})
}

// -------------------------------------------------------------------------
// TS 适配层: src/cloud-agent/cloud-agent-query.ts  CloudAgentQuery.mcp
// -------------------------------------------------------------------------
// Go 使用具名接收者实现接口，保留 TS 对象中各方法独立的错误。
type cloudAgentMcpAPI struct{ query *cloudAgentQuery }

func (q *cloudAgentQuery) Mcp() types.QueryMcpApi { return cloudAgentMcpAPI{query: q} }

func (m cloudAgentMcpAPI) ListServers(context.Context) (types.QueryMcpServerList, error) {
	return types.QueryMcpServerList{}, m.query.unsupported("mcp.listServers")
}

func (m cloudAgentMcpAPI) GetServer(context.Context, string) (types.McpServerDetail, error) {
	return types.McpServerDetail{}, m.query.unsupported("mcp.getServer")
}

func (m cloudAgentMcpAPI) CallTool(context.Context, string, *mcp.CallToolParams) (*mcp.CallToolResult, error) {
	return nil, m.query.unsupported("mcp.callTool")
}

func (m cloudAgentMcpAPI) ListResources(context.Context, string, *string) (*mcp.ListResourcesResult, error) {
	return nil, m.query.unsupported("mcp.listResources")
}

func (m cloudAgentMcpAPI) ReadResource(context.Context, string, string) (*mcp.ReadResourceResult, error) {
	return nil, m.query.unsupported("mcp.readResource")
}

func (m cloudAgentMcpAPI) SubscribeResource(context.Context, string, string, func(types.McpResourceUpdatedEvent) error) (func() error, error) {
	return nil, m.query.unsupported("mcp.subscribeResource")
}

func (m cloudAgentMcpAPI) UnsubscribeResource(context.Context, string, string) error {
	return m.query.unsupported("mcp.unsubscribeResource")
}

// -------------------------------------------------------------------------
// TS 适配层: src/cloud-agent/cloud-agent-query.ts  CloudAgentQuery.mcp.onServerUpdated
// -------------------------------------------------------------------------
// 冻结的 Go 签名没有 error 返回值，用同步 panic 保留 TS 调用时即抛错的行为。
func (m cloudAgentMcpAPI) OnServerUpdated(func(types.McpServerUpdatedEvent) error) func() {
	panic(m.query.unsupported("mcp.onServerUpdated"))
}

func (m cloudAgentMcpAPI) ReconnectServer(context.Context, string) (*types.McpServerListing, error) {
	return nil, m.query.unsupported("mcp.reconnectServer")
}

func (m cloudAgentMcpAPI) ReloadServers(context.Context, *types.QueryMcpReloadOptions) (types.McpReloadResult, error) {
	return types.McpReloadResult{}, m.query.unsupported("mcp.reloadServers")
}

func (m cloudAgentMcpAPI) ConfigureServers(context.Context, types.McpConfigureServersInput) (types.McpConfigureServersResult, error) {
	return nil, m.query.unsupported("mcp.configureServers")
}

func (m cloudAgentMcpAPI) Auth(context.Context, types.McpAuthRequest) (types.McpAuthResult, error) {
	return types.McpAuthResult{}, m.query.unsupported("mcp.auth")
}

func (q *cloudAgentQuery) finish() {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.finishLocked()
}

func (q *cloudAgentQuery) finishLocked() {
	if q.closed {
		return
	}
	q.stop()
	q.inputStream.End()
}

func (q *cloudAgentQuery) fail(err error) {
	if q.closed {
		return
	}
	if q.abortController.Err() != nil {
		q.finishLocked()
		return
	}
	q.stop()
	q.inputStream.Fail(err)
}

func (q *cloudAgentQuery) stop() {
	q.closed = true
	q.cancel()
	q.detachExternalAbort()
	q.completeSSEConnected(struct{}{}, nil)
	if turn := q.currentTurn; turn != nil {
		if turn.posting {
			turn.posting = false
			close(turn.receiptReady)
		}
		if !turn.settled {
			turn.settled = true
			close(turn.completion)
		}
		turn.pendingEvents = nil
	}
}

func (q *cloudAgentQuery) unsupported(method string) error {
	return fmt.Errorf("Query.%s() is not supported when options.experimentalCloudAgent is enabled.", method)
}

// -------------------------------------------------------------------------
// TS 适配层: src/cloud-agent/cloud-agent-query.ts  CloudAgentQuery.diagnostics
// -------------------------------------------------------------------------
// 依序异步调用诊断接收方。宿主回调可等待 Close，初始化与 SSE 读取协程不等待宿主回调。
func (q *cloudAgentQuery) record(message string, cause error) {
	if q.diagnostics == nil {
		return
	}
	q.diagnosticsStarted.Do(func() {
		go func() {
			for {
				record, err := q.diagnosticsQueue.Next(context.Background())
				if err != nil {
					return
				}
				record()
			}
		}()
	})
	q.diagnosticsQueue.Push(func() { q.diagnostics.Record(message, cause) })
}

func resolveAccessToken(auth types.InternalAuthOptions, env map[string]*string) (string, error) {
	accessToken, ok := accessTokenAuth(auth)
	if !ok {
		return "", &cloudAgentUnsupportedAuthError{}
	}
	var envVar string
	switch credential := accessToken.AccessToken.(type) {
	case types.LiteralCredential:
		return string(credential), nil
	case *types.LiteralCredential:
		if credential != nil {
			return string(*credential), nil
		}
		return "", errors.New("Cloud Agent access token is required.")
	case types.EnvVarCredential:
		envVar = credential.EnvVar
	case *types.EnvVarCredential:
		if credential == nil {
			return "", errors.New("Cloud Agent access token is required.")
		}
		envVar = credential.EnvVar
	default:
		return "", errors.New("Cloud Agent access token is required.")
	}
	var token string
	if value, found := env[envVar]; found {
		if value != nil {
			token = *value
		}
	} else {
		token = os.Getenv(envVar)
	}
	if token == "" {
		return "", &cloudAuthAccessTokenEnvVarError{envVar: envVar}
	}
	return token, nil
}

// -------------------------------------------------------------------------
// TS 适配层: src/cloud-agent/cloud-agent-query.ts  resolveAccessToken, validateCloudAgentQueryOptions
// -------------------------------------------------------------------------
// Go 同时接受具名认证分支的值与非空指针。
func accessTokenAuth(auth types.InternalAuthOptions) (types.AccessTokenAuthOptions, bool) {
	switch value := auth.(type) {
	case types.AccessTokenAuthOptions:
		return value, true
	case *types.AccessTokenAuthOptions:
		if value != nil {
			return *value, true
		}
	}
	return types.AccessTokenAuthOptions{}, false
}

func resolveCloudAgentAPIBase() string {
	if base, exists := os.LookupEnv(cloudAgentAPIBaseEnv); exists {
		return strings.TrimRight(base, "/")
	}
	return defaultCloudAgentAPIBase
}

// -------------------------------------------------------------------------
// TS 适配层: src/cloud-agent/cloud-agent-query.ts  toCloudAgentCreateWire, toCloudSessionCreateWire, omitUndefined
// -------------------------------------------------------------------------
// 具名参数携带 JSON 名和 omitempty，保留显式 null、空集合及空字符串。
func toCloudAgentCreateWire(params types.AgentCreateParams) types.AgentCreateParams {
	return params
}

func toCloudSessionCreateWire(agentID string, params types.CloudSessionCreateParams) types.SessionCreateParams {
	return types.SessionCreateParams{
		Agent:          agentID,
		EnvironmentID:  params.EnvironmentID,
		Resources:      params.Resources,
		Title:          params.Title,
		VaultIDs:       params.VaultIDs,
		MemoryStoreIDs: params.MemoryStoreIDs,
	}
}

func requireStringID(value map[string]json.RawMessage, label string) (string, error) {
	id := getStringProperty(value, "id")
	if !nonempty(id) {
		return "", fmt.Errorf("%s response did not include an id.", label)
	}
	return *id, nil
}

func toPostedCloudEvents(value map[string]json.RawMessage) []postedCloudEvent {
	var events []json.RawMessage
	if err := json.Unmarshal(value["data"], &events); err != nil {
		return nil
	}
	posted := make([]postedCloudEvent, 0, len(events))
	for _, event := range events {
		var item map[string]json.RawMessage
		if err := json.Unmarshal(event, &item); err == nil && item != nil {
			posted = append(posted, postedCloudEvent{
				ID:     getStringProperty(item, "id"),
				TurnID: getStringProperty(item, "turn_id"),
				Type:   getStringProperty(item, "type"),
			})
		}
	}
	return posted
}

func toCloudAPIError(response *http.Response) *cloudAgentAPIError {
	message := readResponseBodyCapped(response, maxErrorBodyBytes)
	if message == "" {
		_, message, _ = strings.Cut(response.Status, " ")
	}
	if message == "" {
		message = "unknown error"
	}
	return &cloudAgentAPIError{status: response.StatusCode, message: message}
}

func readResponseBodyCapped(response *http.Response, maxBytes int64) string {
	data, _ := io.ReadAll(io.LimitReader(response.Body, maxBytes))
	return strings.ToValidUTF8(string(data), "\ufffd")
}

func parseSSEData(data string) json.RawMessage {
	if data == "" {
		return json.RawMessage("{}")
	}
	raw := json.RawMessage(data)
	if json.Valid(raw) {
		return raw
	}
	encoded, _ := json.Marshal(data)
	return encoded
}

// -------------------------------------------------------------------------
// TS 适配层: src/cloud-agent/cloud-agent-query.ts  getObjectProperty, getStringProperty, getNumberProperty, getProperty
// -------------------------------------------------------------------------
// 原始 JSON 保留开放事件的值及数字精度，按各调用点需要的形状读取字段。
func getObjectProperty(value map[string]json.RawMessage, key string) map[string]json.RawMessage {
	var property map[string]json.RawMessage
	if err := json.Unmarshal(value[key], &property); err != nil {
		return nil
	}
	return property
}

func getStringProperty(value map[string]json.RawMessage, key string) *string {
	var property *string
	if err := json.Unmarshal(value[key], &property); err != nil {
		return nil
	}
	return property
}

func getNumberProperty(value map[string]json.RawMessage, key string) *float64 {
	var property *float64
	if err := json.Unmarshal(value[key], &property); err != nil || property == nil || math.IsInf(*property, 0) {
		return nil
	}
	return property
}

func getCloudContentText(content json.RawMessage) string {
	var text string
	if err := json.Unmarshal(content, &text); err == nil {
		return text
	}
	var blocks []json.RawMessage
	if err := json.Unmarshal(content, &blocks); err != nil {
		return ""
	}
	var builder strings.Builder
	for _, raw := range blocks {
		var block map[string]json.RawMessage
		if err := json.Unmarshal(raw, &block); err == nil {
			if text := isTextBlock(block); text != nil {
				builder.WriteString(*text)
			}
		}
	}
	return builder.String()
}

func mergeUsage(base types.NonNullableUsage, usage map[string]json.RawMessage, credits *float64) types.NonNullableUsage {
	cacheCreation := getObjectProperty(usage, "cache_creation")
	serverToolUse := getObjectProperty(usage, "server_tool_use")
	if credits != nil {
		total := *credits
		if base.Credits != nil {
			total += *base.Credits
		}
		base.Credits = &total
	}
	base.CacheCreation.Ephemeral1hInputTokens += cloudTokenCount(cacheCreation, "ephemeral_1h_input_tokens")
	base.CacheCreation.Ephemeral5mInputTokens += cloudTokenCount(cacheCreation, "ephemeral_5m_input_tokens")
	base.CacheCreationInputTokens += cloudTokenCount(usage, "cache_creation_input_tokens")
	base.CacheReadInputTokens += cloudTokenCount(usage, "cache_read_input_tokens")
	base.InputTokens += cloudTokenCount(usage, "input_tokens")
	base.OutputTokens += cloudTokenCount(usage, "output_tokens")
	base.ServerToolUse.WebFetchRequests += cloudTokenCount(serverToolUse, "web_fetch_requests")
	base.ServerToolUse.WebSearchRequests += cloudTokenCount(serverToolUse, "web_search_requests")
	return base
}

// -------------------------------------------------------------------------
// TS 适配层: src/cloud-agent/cloud-agent-query.ts  mergeUsage
// -------------------------------------------------------------------------
// 冻结的 Go 用量字段只承载整数，忽略非整数及超出 int 表示范围的计数。
func cloudTokenCount(data map[string]json.RawMessage, key string) int {
	value := getNumberProperty(data, key)
	if value == nil || math.Trunc(*value) != *value || *value < float64(math.MinInt) || *value >= -float64(math.MinInt) {
		return 0
	}
	return int(*value)
}

func toModelUsage(usage types.NonNullableUsage, costUSD float64) types.ModelUsage {
	return types.ModelUsage{
		InputTokens:              usage.InputTokens,
		OutputTokens:             usage.OutputTokens,
		CacheReadInputTokens:     usage.CacheReadInputTokens,
		CacheCreationInputTokens: usage.CacheCreationInputTokens,
		WebSearchRequests:        usage.ServerToolUse.WebSearchRequests,
		CostUSD:                  costUSD,
		Credits:                  usage.Credits,
	}
}

func toCloudUserContent(msg types.SDKUserMessage) (protocol.BlocksContent, error) {
	var blocks protocol.BlocksContent
	switch content := msg.Message.Content.(type) {
	case protocol.TextContent:
		text := string(content)
		return protocol.BlocksContent{{Type: "text", Text: &text}}, nil
	case *protocol.TextContent:
		if content == nil {
			return nil, errors.New("Cloud Agent user content must be a string or an array of content blocks.")
		}
		text := string(*content)
		return protocol.BlocksContent{{Type: "text", Text: &text}}, nil
	case protocol.BlocksContent:
		blocks = content
	case *protocol.BlocksContent:
		if content == nil {
			return nil, errors.New("Cloud Agent user content must be a string or an array of content blocks.")
		}
		blocks = *content
	default:
		return nil, errors.New("Cloud Agent user content must be a string or an array of content blocks.")
	}
	for _, block := range blocks {
		if block.Type == "tool_result" {
			return nil, errors.New("Host tool results are not supported by Cloud Agent queries.")
		}
	}
	return blocks, nil
}

func isTextBlock(block map[string]json.RawMessage) *string {
	if kind := getStringProperty(block, "type"); kind != nil && *kind == "text" {
		return getStringProperty(block, "text")
	}
	return nil
}

func zeroUsage() types.NonNullableUsage {
	return types.NonNullableUsage{
		Iterations:  []json.RawMessage{},
		ServiceTier: "standard",
		Speed:       "standard",
	}
}

// -------------------------------------------------------------------------
// TS 适配层: src/cloud-agent/cloud-agent-query.ts  delay
// -------------------------------------------------------------------------
// ctx 对应 AbortSignal，取消本次重连等待。duration 携带 TS 延迟的毫秒值。
func delay(ctx context.Context, duration time.Duration) {
	timer := time.NewTimer(duration)
	defer timer.Stop()
	select {
	case <-timer.C:
	case <-ctx.Done():
	}
}

// -------------------------------------------------------------------------
// TS 适配层: src/cloud-agent/cloud-agent-query.ts  isRetryableSseError
// -------------------------------------------------------------------------
// Go 区分 HTTP 状态、请求及读取故障和解析错误，等价于 TS 中 fetch 抛出的 TypeError。
type sseTransportError struct{ cause error }

func (e *sseTransportError) Error() string { return e.cause.Error() }
func (e *sseTransportError) Unwrap() error { return e.cause }

type sseReconnectError struct {
	cause   error
	message string
}

func (e *sseReconnectError) Error() string { return e.message }
func (e *sseReconnectError) Unwrap() error { return e.cause }

func isRetryableSSEError(err error) bool {
	var apiErr *cloudAgentAPIError
	if errors.As(err, &apiErr) {
		return apiErr.status >= 500 && apiErr.status <= 599
	}
	var transportErr *sseTransportError
	return errors.As(err, &transportErr)
}

func nonempty(value *string) bool { return value != nil && *value != "" }

func equalString(a, b *string) bool {
	return a == b || a != nil && b != nil && *a == *b
}
