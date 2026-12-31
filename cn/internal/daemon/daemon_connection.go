package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/QoderAI/qoder-agent-sdk-go/cn/internal/types"
	"github.com/QoderAI/qoder-agent-sdk-go/cn/internal/utils"
)

const (
	sessionTitleSyncCapability = "session_title_sync_v1"
	sessionDeleteCapability    = "session_delete_v1"
)

// DAEMON_HEARTBEAT_TIMEOUT_MS 是没有收到任何入站字节时判定连接失效的等待毫秒数。
const DAEMON_HEARTBEAT_TIMEOUT_MS = 120_000

const (
	daemonRequestTimeoutMs      = 30_000
	daemonListSessionsTimeoutMs = 125_000
)

const daemonQueryTimeoutMs = 60_000
const daemonValidatePluginsTimeoutMs = 150_000

// 显式登录可能等待 CLI 网络请求及一次宿主令牌回调。
const daemonAuthTimeoutMs = 120_000

// -------------------------------------------------------------------------
// TS 适配层: src/daemon/daemon-connection.ts  PendingRequest
// -------------------------------------------------------------------------
// resolve 和 reject 共用结果通道。等待方通过 requestID 撤销登记，并管理超时与取消。
type pendingRequest struct {
	method           string
	reply            chan requestResult
	sessionTransport *DaemonSessionTransport
	sessionID        string

	requestID string
}

type requestResult struct {
	result daemonCommandResult
	err    error
}

// -------------------------------------------------------------------------
// TS 适配层: src/daemon/daemon-connection.ts  DaemonRequestHandler
// -------------------------------------------------------------------------
// ctx 取消连接关闭后仍在等待的反向请求。
type daemonRequestHandler func(context.Context, daemonControlRequestFrame) (wireObject, error)

// DaemonRpcError 保留 daemon RPC 的错误码、重试标记及可选诊断信息。
type DaemonRpcError struct {
	Code      string
	Message   string
	Retryable bool
	Details   map[string]json.RawMessage
}

func (e *DaemonRpcError) Error() string { return e.Message }

// -------------------------------------------------------------------------
// TS 适配层: src/daemon/daemon-connection.ts  DaemonRpcError.constructor
// -------------------------------------------------------------------------
// 冻结的 Go 构造入口按 TS options 对象的字段声明顺序接收参数；可选 details 传 nil。
func NewDaemonRpcError(code, message string, retryable bool, details map[string]json.RawMessage) *DaemonRpcError {
	return &DaemonRpcError{
		Code:      code,
		Message:   message,
		Retryable: retryable,
		Details:   details,
	}
}

type daemonRequestError struct {
	code, message string
	retryable     bool
}

func (e *daemonRequestError) Error() string { return e.message }

// DaemonSessionAlreadyOpenError 表示同一连接上已有打开中或已打开的同名会话。
// Query 在发送帧之前同步报告冲突。
type DaemonSessionAlreadyOpenError struct {
	SessionID string
	State     string // opening 或 open
}

func (e *DaemonSessionAlreadyOpenError) Code() string { return "SESSION_ALREADY_OPEN" }
func (e *DaemonSessionAlreadyOpenError) Error() string {
	return fmt.Sprintf("session %s is already open (state=%s)", e.SessionID, e.State)
}

func NewDaemonSessionAlreadyOpenError(sessionID, state string) *DaemonSessionAlreadyOpenError {
	return &DaemonSessionAlreadyOpenError{SessionID: sessionID, State: state}
}

// daemonSessionIDClaim 的 ready 为空表示已立即取得占位。
type daemonSessionIDClaim struct {
	sessionID string
	ready     <-chan error
}

type sessionSlot struct {
	state   string
	waiters []chan error
}

// DaemonHeartbeatTimeoutError 表示连接在指定时长内未收到入站数据。
type DaemonHeartbeatTimeoutError struct {
	ElapsedMs    int  // 距上次收到字节的毫秒数。
	PartialFrame bool // true 表示正在接收的帧尚未完整到达。
}

func (e *DaemonHeartbeatTimeoutError) Code() string { return "DAEMON_HEARTBEAT_TIMEOUT" }
func (e *DaemonHeartbeatTimeoutError) Error() string {
	suffix := ""
	if e.PartialFrame {
		suffix = "; partial frame in progress"
	}
	return fmt.Sprintf("DAEMON_HEARTBEAT_TIMEOUT Qoder CLI daemon stopped responding (no inbound data for %dms%s)", e.ElapsedMs, suffix)
}

func NewDaemonHeartbeatTimeoutError(elapsedMs int, partialFrame ...bool) *DaemonHeartbeatTimeoutError {
	return &DaemonHeartbeatTimeoutError{ElapsedMs: elapsedMs, PartialFrame: len(partialFrame) > 0 && partialFrame[0]}
}

// -------------------------------------------------------------------------
// TS 适配层: src/daemon/daemon-connection.ts  DaemonConnection
// -------------------------------------------------------------------------
// 原依赖链 core.ProcessTransport → daemon → core.errors。连接仅记录错误事实，
// core 在公开边界还原具体错误类型，无需 daemon 反向导入 core。
type ProcessFailure struct {
	Message        string
	ExitCode       *int
	Signal, Stderr *string
	Cause          error
}

func (e *ProcessFailure) Error() string { return e.Message }
func (e *ProcessFailure) Unwrap() error { return e.Cause }

type VersionMismatch struct{ CLIProtocolVersion string }

func (e *VersionMismatch) Error() string {
	return fmt.Sprintf("daemon protocol version mismatch: CLI %s, SDK 2", e.CLIProtocolVersion)
}

type FrameLimit struct {
	Direction        string
	Limit            int
	ActualBytes      int
	Source           string
	InputMessageUUID *string
}

func (e *FrameLimit) Error() string {
	return fmt.Sprintf("%s exceeded the %d-byte frame limit", e.Source, e.Limit)
}

const maxFrameBytes = 64 * 1024 * 1024

// bufferedMessage 保存路由字段和原始帧，供会话读取方按需解码。
type bufferedMessage struct {
	frame daemonWireSessionMessage
	line  []byte
}

type daemonWrite struct {
	line      []byte
	method    string
	requestID string
}

type daemonDiagnostic struct {
	message string
	cause   error
}

type daemonConnection struct {
	input                   io.WriteCloser
	requestHandler          daemonRequestHandler
	pendingRequests         map[string]*pendingRequest
	timedOutRequestIDs      map[string]string
	pendingSessionReclaims  []string
	activeInboundRequestIDs map[string]struct{}
	sessions                map[string]*DaemonSessionTransport
	sessionSlots            map[string]*sessionSlot
	closedSessionIDs        map[string]bool
	sessionCwds             map[string]string // 以 open_session 回执的会话 ID 记录磁盘目录。
	pendingSessionMessages  map[string][]bufferedMessage

	writeChain                  utils.PushQueue[daemonWrite] // 单个写协程按 Promise 链的提交顺序发送。
	nextRequestID               int
	capabilities                []string
	stopping                    bool
	failure                     error
	failureListeners            map[int]func(error)
	mcpServerUpdatedListeners   mcpEventListeners[types.DaemonMcpServerUpdatedEvent]
	mcpResourceUpdatedListeners mcpEventListeners[types.DaemonMcpResourceUpdatedEvent]
	diagnostics                 interface{ Record(string, error) }

	lastInboundAt          time.Time
	inboundFrameInProgress bool

	// -------------------------------------------------------------------------
	// TS 适配层: src/daemon/daemon-connection.ts  DaemonConnection
	// -------------------------------------------------------------------------
	// mu 保护并发读写，done 通知连接结束。Go map 不保序，另存过期请求及监听器的登记次序。
	// 通过进程所有者读取退出原因并回收失活子进程。包内启动路径只握手一次；
	// 帧长度上限使用包常量，待路由的帧数和字节数由 pendingSessionMessages 计算。
	mu                    sync.Mutex
	done                  chan struct{}
	timedOutRequestOrder  []string
	lastFailureListenerID int
	processController     *daemonProcessController
	requestContext        context.Context
	cancelRequests        context.CancelFunc
	mcpNotifications      utils.PushQueue[func()]
	diagnosticsMu         sync.Mutex
	pendingDiagnostics    []daemonDiagnostic
}

// -------------------------------------------------------------------------
// TS 适配层: src/daemon/daemon-connection.ts  DaemonConnection.constructor
// -------------------------------------------------------------------------
// 从 TS options 取出写管道 input；controller 提供进程退出诊断。启动方接好诊断后才开始读取 output。
func newDaemonConnection(input io.WriteCloser, controller *daemonProcessController) *daemonConnection {
	ctx, cancel := context.WithCancel(context.Background())
	c := &daemonConnection{
		input:                   input,
		pendingRequests:         make(map[string]*pendingRequest),
		timedOutRequestIDs:      make(map[string]string),
		sessions:                make(map[string]*DaemonSessionTransport),
		sessionSlots:            make(map[string]*sessionSlot),
		closedSessionIDs:        make(map[string]bool),
		sessionCwds:             make(map[string]string),
		pendingSessionMessages:  make(map[string][]bufferedMessage),
		activeInboundRequestIDs: make(map[string]struct{}),
		failureListeners:        make(map[int]func(error)),
		done:                    make(chan struct{}),
		processController:       controller,
		requestContext:          ctx,
		cancelRequests:          cancel,
	}
	go c.writeOutput()
	go c.dispatchMcpNotifications()
	return c
}

// -------------------------------------------------------------------------
// TS 适配层: src/daemon/daemon-connection.ts  DaemonConnection.initialize
// -------------------------------------------------------------------------
// ctx 取消本次握手；options 对应 TS 握手选项，末尾 auth 为 core 已构造的线载荷。
func (c *daemonConnection) initialize(ctx context.Context, sdkVersion string, options StartDaemonOptions, auth types.SDKAuthPayload) error {
	params := map[string]any{
		"daemon_protocol_version": DAEMON_PROTOCOL_VERSION,
		"sdk_version":             sdkVersion,
		"capabilities": []string{
			"multi_session_v2", sessionDeleteCapability, "daemon_keep_alive_v1", DAEMON_MCP_CAPABILITY, DAEMON_ENTERPRISE_MCP_CAPABILITY, DAEMON_MCP_EVENTS_CAPABILITY},
	}
	if b := options.Business; b != nil {
		business := map[string]any{"product": b.Product}
		if b.Version != nil {
			business["version"] = *b.Version
		}
		params["business"] = business
	}
	if auth != nil {
		params["auth"] = auth
	}
	if options.Proxy != nil {
		params["proxy"] = *options.Proxy
	}
	if options.NoProxy != nil {
		params["no_proxy"] = *options.NoProxy
	}
	timeout := 120000
	if options.InitializeTimeoutMs != nil {
		timeout = *options.InitializeTimeoutMs
	}
	result, err := c.request(ctx, "initialize", params, nil, "", timeout)
	if err != nil {
		return err
	}
	capabilities := result.(initializeDaemonResult).Capabilities
	required := []string{"multi_session_v2"}
	if options.Business != nil {
		required = append(required, "business_product_v1")
		if options.Business.Version != nil {
			required = append(required, "business_version_v1")
		}
	}
	for _, capability := range required {
		if !slices.Contains(capabilities, capability) {
			return fmt.Errorf("daemon is missing required capability: %s", capability)
		}
	}
	c.mu.Lock()
	c.capabilities = capabilities
	c.lastInboundAt = time.Now()
	c.mu.Unlock()
	heartbeat := DAEMON_HEARTBEAT_TIMEOUT_MS
	if options.HeartbeatTimeoutMs != nil {
		heartbeat = *options.HeartbeatTimeoutMs
	}
	if heartbeat > 0 && slices.Contains(capabilities, "daemon_keep_alive_v1") {
		go c.watchHeartbeat(heartbeat)
	} else if !slices.Contains(capabilities, "daemon_keep_alive_v1") {
		c.record("[DaemonConnection] heartbeat not negotiated; watchdog disarmed", nil)
	}
	return nil
}

func (c *daemonConnection) supportsCapability(capability string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Contains(c.capabilities, capability)
}

// -------------------------------------------------------------------------
// TS 适配层: src/daemon/daemon-connection.ts  DaemonConnection.setProxySettings
// -------------------------------------------------------------------------
// ctx 控制本次 RPC。RawMessage 承载 noProxy 的缺省、null 和字符串三态。
func (c *daemonConnection) setProxySettings(ctx context.Context, proxy *string, noProxy json.RawMessage) (*string, *string, error) {
	if !c.supportsCapability(DAEMON_PROXY_CAPABILITY) {
		return nil, nil, daemonProtocolError("daemon is missing required capability: " + DAEMON_PROXY_CAPABILITY)
	}
	if len(noProxy) > 0 && !c.supportsCapability(DAEMON_PROXY_BYPASS_CAPABILITY) {
		return nil, nil, daemonProtocolError("daemon is missing required capability: " + DAEMON_PROXY_BYPASS_CAPABILITY)
	}
	if proxy != nil && *proxy == "" {
		proxy = nil
	}
	params := map[string]any{"proxy": proxy}
	if len(noProxy) > 0 {
		var bypass *string
		if err := json.Unmarshal(noProxy, &bypass); err != nil {
			return nil, nil, daemonProtocolError("setproxy no_proxy must be a string or null")
		}
		params["no_proxy"] = bypass
	}
	response, err := c.request(ctx, "setproxy", params, nil, "", daemonRequestTimeoutMs)
	if err != nil {
		return nil, nil, err
	}
	result := response.(daemonSetProxyResult)
	if result.NoProxy != nil {
		noProxy = result.NoProxy
	}
	var bypass *string
	if len(noProxy) > 0 {
		// 请求和响应的 no_proxy 均已校验。
		_ = json.Unmarshal(noProxy, &bypass)
	}
	return result.Proxy, bypass, nil
}

func (c *daemonConnection) claimSessionID(id string) (<-chan error, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.failure != nil {
		return nil, c.failure
	}
	if c.stopping {
		return nil, errors.New("Daemon connection is not ready")
	}
	if id == "" {
		return nil, nil
	}
	slot := c.sessionSlots[id]
	if slot == nil {
		c.sessionSlots[id] = &sessionSlot{state: "opening"}
		return nil, nil
	}
	if slot.state != "closing" {
		return nil, NewDaemonSessionAlreadyOpenError(id, slot.state)
	}
	ready := make(chan error, 1)
	slot.waiters = append(slot.waiters, ready)
	return ready, nil
}

func (c *daemonConnection) releaseSlotLocked(id, state string) {
	slot := c.sessionSlots[id]
	if slot == nil || slot.state != state {
		return
	}
	if len(slot.waiters) == 0 {
		delete(c.sessionSlots, id)
		return
	}
	slot.state = "opening"
	slot.waiters[0] <- nil
	for _, waiter := range slot.waiters[1:] {
		waiter <- NewDaemonSessionAlreadyOpenError(id, "opening")
	}
	slot.waiters = nil
}

func (c *daemonConnection) releaseClaim(id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.releaseSlotLocked(id, "opening")
}

// -------------------------------------------------------------------------
// TS 适配层: src/daemon/daemon-connection.ts  DaemonConnection.validatePlugins
// -------------------------------------------------------------------------
// ctx 控制本次插件校验请求，协议超时仍由连接单独设置。
func (c *daemonConnection) validatePlugins(ctx context.Context, paths []string, configDir *string) ([]types.PluginValidationReport, error) {
	if !c.supportsCapability(DAEMON_VALIDATE_PLUGINS_CAPABILITY) {
		return nil, daemonProtocolError("daemon is missing required capability: " + DAEMON_VALIDATE_PLUGINS_CAPABILITY)
	}
	params := map[string]any{"paths": slices.Clone(paths)}
	if configDir != nil {
		params["config_dir"] = *configDir
	}
	result, err := c.request(ctx, "validate_plugins", params, nil, "", daemonValidatePluginsTimeoutMs)
	if err != nil {
		return nil, err
	}
	return result.(daemonValidatePluginsResult).Reports, nil
}

func (c *daemonConnection) setRequestHandler(handler daemonRequestHandler) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.requestHandler = handler
}

func (c *daemonConnection) onFailure(listener func(error)) func() {
	c.mu.Lock()
	c.lastFailureListenerID++
	id := c.lastFailureListenerID
	c.failureListeners[id] = listener
	err := c.failure
	if c.stopping && errors.Is(err, errDaemonStopping) {
		err = nil
	}
	c.mu.Unlock()
	if err != nil {
		notifyFailure(listener, err)
	}
	return func() { c.mu.Lock(); delete(c.failureListeners, id); c.mu.Unlock() }
}

func notifyFailure(listener func(error), err error) {
	defer func() { _ = recover() }()
	listener(err)
}

func (c *daemonConnection) onMcpServerUpdated(listener func(types.DaemonMcpServerUpdatedEvent) error) func() {
	return c.mcpServerUpdatedListeners.subscribe(listener)
}

// -------------------------------------------------------------------------
// TS 适配层: src/daemon/daemon-connection.ts  DaemonConnection.onMcpResourceUpdated
// -------------------------------------------------------------------------
// 注册表在读帧时取得订阅快照，将实际的宿主回调留给通知协程。
func (c *daemonConnection) onMcpResourceUpdated(snapshot func(types.DaemonMcpResourceUpdatedEvent) func()) func() {
	return c.mcpResourceUpdatedListeners.subscribeDispatch(snapshot)
}

// -------------------------------------------------------------------------
// TS 适配层: src/daemon/daemon-connection.ts  DaemonConnection.mcpServerUpdatedListeners, DaemonConnection.mcpResourceUpdatedListeners
// -------------------------------------------------------------------------
// Go 函数值不能比较，每次注册以稳定的条目指针作为身份。切片保留登记顺序。
type mcpEventListeners[T any] struct {
	mu    sync.Mutex
	order []*mcpEventListener[T]
}

type mcpEventListener[T any] struct{ prepare func(T) func() }

func (s *mcpEventListeners[T]) subscribe(listener func(T) error) func() {
	if listener == nil {
		return func() {}
	}
	return s.subscribeDispatch(func(event T) func() {
		return func() {
			defer func() { _ = recover() }()
			_ = listener(event)
		}
	})
}

func (s *mcpEventListeners[T]) subscribeDispatch(prepare func(T) func()) func() {
	entry := &mcpEventListener[T]{prepare: prepare}
	s.mu.Lock()
	s.order = append(s.order, entry)
	s.mu.Unlock()
	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if i := slices.Index(s.order, entry); i >= 0 {
			s.order = slices.Delete(s.order, i, i+1)
		}
	}
}

func (s *mcpEventListeners[T]) snapshot() []*mcpEventListener[T] {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.order)
}

func (s *mcpEventListener[T]) notify(event T) {
	if notify := s.prepare(event); notify != nil {
		notify()
	}
}

// listSessions 的 ctx 约束本次 daemon 列表请求的等待。
func (c *daemonConnection) listSessions(ctx context.Context, cwd *string) ([]daemonSessionInfo, error) {
	params := make(map[string]any)
	if cwd != nil {
		params["cwd"] = *cwd
	}
	result, err := c.request(ctx, "list_sessions", params, nil, "", daemonListSessionsTimeoutMs)
	if err != nil {
		return nil, err
	}
	return result.(listSessionsResult).Sessions, nil
}

// renameSession 的 ctx 约束本次 daemon 重命名请求的等待。
func (c *daemonConnection) renameSession(ctx context.Context, sessionID, title string, cwd *string) (renameSessionResult, error) {
	if !c.supportsCapability(sessionTitleSyncCapability) {
		return renameSessionResult{}, daemonProtocolError("daemon is missing required capability: " + sessionTitleSyncCapability)
	}
	params := map[string]any{"title": title}
	if cwd := c.sessionCwd(sessionID, cwd); cwd != nil {
		params["cwd"] = *cwd
	}
	result, err := c.request(ctx, "rename_session", params, nil, sessionID, daemonRequestTimeoutMs)
	if err != nil {
		return renameSessionResult{}, err
	}
	return result.(renameSessionResult), nil
}

// -------------------------------------------------------------------------
// TS 适配层: src/daemon/daemon-connection.ts  DaemonConnection.sendSessionMessage
// -------------------------------------------------------------------------
// 传输可能持有会话锁。发帧失败时在独立协程中通知连接和会话。
func (c *daemonConnection) sendSessionMessage(message daemonWireSessionMessage) error {
	err := c.queueFrame(message)
	if err != nil {
		go c.fail(err)
	}
	return err
}

func (c *daemonConnection) closeSession(id string) error {
	c.mu.Lock()
	if slot := c.sessionSlots[id]; slot != nil {
		slot.state = "closing"
	}
	c.mu.Unlock()
	_, err := c.request(context.Background(), "close_session", nil, nil, id, 120000)
	c.mu.Lock()
	delete(c.sessions, id)
	c.closedSessionIDs[id] = true
	c.releaseSlotLocked(id, "closing")
	c.mu.Unlock()
	return err
}

// deleteSession 的 ctx 约束本次 daemon 删除请求的等待。
func (c *daemonConnection) deleteSession(ctx context.Context, localSessionID string, cwd *string) error {
	if !c.supportsCapability(sessionDeleteCapability) {
		return daemonProtocolError("daemon is missing required capability: " + sessionDeleteCapability)
	}
	params := map[string]any{"local_session_id": localSessionID}
	if cwd := c.sessionCwd(localSessionID, cwd); cwd != nil {
		params["cwd"] = *cwd
	}
	_, err := c.request(ctx, "delete_session", params, nil, "", daemonRequestTimeoutMs)
	return err
}

// -------------------------------------------------------------------------
// TS 适配层: src/daemon/daemon-connection.ts  DaemonConnection.renameSession, DaemonConnection.deleteSession
// -------------------------------------------------------------------------
// 显式目录优先。与并发打开会话共用锁读取记忆的目录，没有记录时省略 cwd。
func (c *daemonConnection) sessionCwd(sessionID string, cwd *string) *string {
	if cwd != nil {
		return cwd
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if stored, ok := c.sessionCwds[sessionID]; ok {
		return &stored
	}
	return nil
}

// -------------------------------------------------------------------------
// TS 适配层: src/daemon/daemon-connection.ts  DaemonConnection.query
// -------------------------------------------------------------------------
// ctx 控制本次请求。BYOK 检查由 CLI 管理推理与重试超时，其他查询使用独立时限。
func (c *daemonConnection) query(ctx context.Context, method string, params map[string]any) (daemonCommandResult, error) {
	if !c.supportsCapability(DAEMON_QUERIES_CAPABILITY) {
		return nil, daemonProtocolError("daemon is missing required capability: " + DAEMON_QUERIES_CAPABILITY)
	}
	timeoutMs := daemonQueryTimeoutMs
	if method == "check_byok_config" {
		timeoutMs = 0
	}
	return c.request(ctx, method, params, nil, "", timeoutMs)
}

// -------------------------------------------------------------------------
// TS 适配层: src/daemon/daemon-connection.ts  DaemonConnection.mcp
// -------------------------------------------------------------------------
// ctx 对应该命令的 options.signal，取消在途请求时沿用连接控制帧。
func (c *daemonConnection) mcp(ctx context.Context, method string, params map[string]any) (wireObject, error) {
	if !c.supportsCapability(DAEMON_MCP_CAPABILITY) {
		return nil, daemonProtocolError("daemon is missing required capability: " + DAEMON_MCP_CAPABILITY)
	}
	result, err := c.request(ctx, method, params, nil, "", daemonQueryTimeoutMs)
	if err != nil {
		return nil, err
	}
	return wireObject(result.(daemonMcpResult)), nil
}

// -------------------------------------------------------------------------
// TS 适配层: src/daemon/daemon-connection.ts  DaemonConnection.mcp
// -------------------------------------------------------------------------
// 资源订阅在登记本地监听器后有序提交，ctx 继续控制该请求的取消与回执等待。
func (c *daemonConnection) beginMcpResourceRequest(ctx context.Context, method, serverID, uri string) (func() error, error) {
	if !c.supportsCapability(DAEMON_MCP_CAPABILITY) {
		return nil, daemonProtocolError("daemon is missing required capability: " + DAEMON_MCP_CAPABILITY)
	}
	params := map[string]any{"server_id": serverID, "uri": uri}
	await, err := c.beginRequest(ctx, method, params, nil, "", daemonQueryTimeoutMs)
	if err != nil {
		return nil, err
	}
	return func() error {
		_, err := await()
		return err
	}, nil
}

// -------------------------------------------------------------------------
// TS 适配层: src/daemon/daemon-connection.ts  DaemonConnection.authenticate
// -------------------------------------------------------------------------
// ctx 控制本次登录请求。payload 为 nil 时由 CLI 复用已持有的凭据。
func (c *daemonConnection) authenticate(ctx context.Context, payload types.SDKAuthPayload) (bool, error) {
	if !c.supportsCapability(DAEMON_QUERIES_CAPABILITY) {
		return false, daemonProtocolError("daemon is missing required capability: " + DAEMON_QUERIES_CAPABILITY)
	}
	params := make(map[string]any)
	if payload != nil {
		params["auth"] = payload
	}
	response, err := c.request(ctx, "authenticate", params, nil, "", daemonAuthTimeoutMs)
	if err != nil {
		return false, err
	}
	return response.(daemonAuthenticateResult).Authenticated, nil
}

var errDaemonStopping = errors.New("Daemon is stopping")

func (c *daemonConnection) shutdown() {
	_, _ = c.request(context.Background(), "shutdown", nil, nil, "", 5000)
	c.fail(errDaemonStopping)
	_ = c.input.Close()
}

func (c *daemonConnection) fail(err error) {
	c.mu.Lock()
	if c.failure != nil {
		c.mu.Unlock()
		return
	}
	c.failure = err
	if !errors.Is(err, errDaemonStopping) {
		c.record(fmt.Sprintf("[DaemonConnection] connection failed pendingRequests=%d sessions=%d", len(c.pendingRequests), len(c.sessions)), err)
	}
	close(c.done)
	c.cancelRequests()
	c.writeChain.End()
	c.mcpNotifications.End()
	for _, p := range c.pendingRequests {
		p.reply <- requestResult{err: err}
	}
	clear(c.pendingRequests)
	for _, s := range c.sessionSlots {
		for _, w := range s.waiters {
			w <- err
		}
	}
	clear(c.sessionSlots)
	sessions := c.sessions
	c.sessions = make(map[string]*DaemonSessionTransport)
	clear(c.pendingSessionMessages)
	listeners := make([]int, 0, len(c.failureListeners))
	if !c.stopping {
		for id := range c.failureListeners {
			listeners = append(listeners, id)
		}
	}
	c.mu.Unlock()
	for _, s := range sessions {
		s.fail(err)
	}
	if _, heartbeat := err.(*DaemonHeartbeatTimeoutError); heartbeat && c.processController != nil {
		go func() {
			if stopErr := c.processController.stop(); stopErr != nil {
				c.record("[Daemon] heartbeat reclaim: forced stop failed", stopErr)
			}
		}()
	}
	slices.Sort(listeners)
	for _, id := range listeners {
		c.mu.Lock()
		listener := c.failureListeners[id]
		c.mu.Unlock()
		if listener != nil {
			notifyFailure(listener, err)
		}
	}
}

func (c *daemonConnection) watchHeartbeat(heartbeatTimeoutMs int) {
	// 看门狗独占其计时状态；只需与读循环共享上一次入站时间、半帧状态及停止信号。
	interval := time.Duration(min(5000, max(25, heartbeatTimeoutMs/2))) * time.Millisecond
	heartbeatWatchdog := time.NewTicker(interval)
	defer heartbeatWatchdog.Stop()
	lastHeartbeatCheckAt := time.Now()
	var heartbeatSuspectSince time.Time
	for {
		select {
		case <-c.done:
			return
		case <-heartbeatWatchdog.C:
			now := time.Now()
			c.mu.Lock()
			last, partial, stopping := c.lastInboundAt, c.inboundFrameInProgress, c.stopping
			pending, sessions := len(c.pendingRequests), len(c.sessions)
			gap := now.Sub(lastHeartbeatCheckAt)
			stalled := !stopping && gap > max(interval*3, 500*time.Millisecond)
			if stalled {
				last = now
				c.lastInboundAt = now
				heartbeatSuspectSince = now
			}
			c.mu.Unlock()
			lastHeartbeatCheckAt = now
			if stopping {
				return
			}
			if stalled {
				c.record(fmt.Sprintf("[DaemonConnection] heartbeat stalled gap=%dms; awaiting proof of life", gap.Round(time.Millisecond).Milliseconds()), nil)
				continue
			}
			elapsed := now.Sub(last)
			elapsedMs := elapsed.Round(time.Millisecond).Milliseconds()
			switch {
			case !heartbeatSuspectSince.IsZero() && last.After(heartbeatSuspectSince):
				c.record(fmt.Sprintf("[DaemonConnection] heartbeat recovered elapsed=%dms", elapsedMs), nil)
				heartbeatSuspectSince = time.Time{}
			case !heartbeatSuspectSince.IsZero() && now.Sub(heartbeatSuspectSince) >= 2*interval:
				c.record(fmt.Sprintf("[DaemonConnection] heartbeat timeout elapsed=%dms pendingRequests=%d sessions=%d partialFrame=%t", elapsedMs, pending, sessions, partial), nil)
				c.fail(NewDaemonHeartbeatTimeoutError(int(elapsedMs), partial))
				return
			case heartbeatSuspectSince.IsZero() && elapsed > time.Duration(heartbeatTimeoutMs)*time.Millisecond:
				heartbeatSuspectSince = now
				c.record(fmt.Sprintf("[DaemonConnection] heartbeat suspect elapsed=%dms pendingRequests=%d sessions=%d", elapsedMs, pending, sessions), nil)
			}
		}
	}
}

// -------------------------------------------------------------------------
// TS 适配层: src/daemon/daemon-connection.ts  DaemonConnection.request
// -------------------------------------------------------------------------
// ctx 替代 TS 最后的 signal，控制本次请求的取消。现有命令的 timeoutScope 由 method 决定。
// startRequestLocked 锁内登记并发送，awaitRequest 在锁外等待同一请求的结果或超时。
func (c *daemonConnection) request(ctx context.Context, method string, params map[string]any, sessionTransport *DaemonSessionTransport, sessionID string, timeoutMs int) (daemonCommandResult, error) {
	await, err := c.beginRequest(ctx, method, params, sessionTransport, sessionID, timeoutMs)
	if err != nil {
		return nil, err
	}
	return await()
}

// beginRequest 登记并提交请求，调用方随后在收回执的阶段等待。
func (c *daemonConnection) beginRequest(ctx context.Context, method string, params map[string]any, sessionTransport *DaemonSessionTransport, sessionID string, timeoutMs int) (func() (daemonCommandResult, error), error) {
	c.mu.Lock()
	if err := context.Cause(ctx); err != nil {
		c.mu.Unlock()
		return nil, err
	}
	if err := c.failure; err != nil {
		c.mu.Unlock()
		return nil, err
	}
	if c.stopping && method != "shutdown" {
		c.mu.Unlock()
		return nil, errors.New("Daemon is stopping")
	}
	switch method {
	case "open_session", "close_session", "shutdown":
		// 同一临界区登记并顺序入队，保证旧会话的回收帧在下一个会话操作前发出。
		if err := c.retryReclaimsLocked(); err != nil {
			c.mu.Unlock()
			c.fail(err)
			return nil, err
		}
	}
	if method == "shutdown" {
		c.stopping = true
	}
	p, err := c.startRequestLocked(method, params, sessionTransport, sessionID, timeoutMs)
	c.mu.Unlock()
	return func() (daemonCommandResult, error) {
		if err != nil {
			// 故障回调可能清理资源注册表，安排在调用方释放提交锁之后。
			c.fail(err)
			return nil, err
		}
		return c.awaitRequest(ctx, p, timeoutMs)
	}, nil
}

func (c *daemonConnection) startRequestLocked(method string, params map[string]any, sessionTransport *DaemonSessionTransport, sessionID string, timeoutMs int) (*pendingRequest, error) {
	c.nextRequestID++
	id := "sdk_daemon_" + strconv.Itoa(c.nextRequestID)
	p := &pendingRequest{
		method:           method,
		reply:            make(chan requestResult, 1),
		sessionTransport: sessionTransport,
		sessionID:        sessionID,
		requestID:        id,
	}
	if params == nil {
		params = make(map[string]any)
	}
	params["type"] = "daemon." + method
	data, err := encodeDaemonJSON(params)
	if err != nil {
		return nil, err
	}
	var request wireObject
	if err := json.Unmarshal(data, &request); err != nil {
		return nil, err
	}
	frame := daemonControlRequestFrame{
		Type:      "control_request",
		RequestID: id,
		SessionID: sessionID,
		Request:   request,
	}
	message := "[DaemonConnection] request sent " + p.diagnosticFields()
	if timeoutMs > 0 {
		message += fmt.Sprintf(" timeoutMs=%d", timeoutMs)
	}
	c.record(message, nil)
	if err := c.queueFrame(frame); err != nil {
		c.record(fmt.Sprintf("[DaemonConnection] request write failed method=%s requestId=%s", method, id), err)
		return nil, err
	}
	c.pendingRequests[id] = p
	return p, nil
}

func (c *daemonConnection) awaitRequest(ctx context.Context, p *pendingRequest, timeoutMs int) (daemonCommandResult, error) {
	id, method, sessionID := p.requestID, p.method, p.sessionID
	var timeout <-chan time.Time
	if timeoutMs > 0 {
		timer := time.NewTimer(time.Duration(timeoutMs) * time.Millisecond)
		defer timer.Stop()
		timeout = timer.C
	}
	var err error
	var cancelled bool
	select {
	case result := <-p.reply:
		return result.result, result.err
	case <-ctx.Done():
		err = context.Cause(ctx)
		cancelled = true
	case <-timeout:
		err = fmt.Errorf("daemon %s request timed out after %dms", method, timeoutMs)
		if method == "initialize" {
			err = fmt.Errorf("Qoder CLI daemon did not initialize within %dms", timeoutMs)
		}
	}
	c.mu.Lock()
	if c.pendingRequests[id] != p {
		c.mu.Unlock()
		result := <-p.reply
		return result.result, result.err
	}
	delete(c.pendingRequests, id)
	if len(c.timedOutRequestOrder) >= 1024 {
		delete(c.timedOutRequestIDs, c.timedOutRequestOrder[0])
		c.timedOutRequestOrder = c.timedOutRequestOrder[1:]
	}
	c.timedOutRequestIDs[id] = method
	c.timedOutRequestOrder = append(c.timedOutRequestOrder, id)
	connectionTimeout := method == "initialize" || method == "shutdown"
	if cancelled {
		c.record("[DaemonConnection] request cancelled "+p.diagnosticFields(), nil)
		cancel := daemonControlCancelRequestFrame{
			Type:      "control_cancel_request",
			RequestID: id,
			SessionID: sessionID,
		}
		_ = c.queueFrame(cancel)
	} else {
		scope := "request"
		if connectionTimeout {
			scope = "connection"
		}
		c.record(fmt.Sprintf("[DaemonConnection] request timeout %s timeoutMs=%d scope=%s", p.diagnosticFields(), timeoutMs, scope), nil)
	}
	c.mu.Unlock()
	if connectionTimeout {
		c.fail(err)
	}
	return nil, err
}

func (p *pendingRequest) diagnosticFields() string {
	fields := fmt.Sprintf("method=%s requestId=%s", p.method, p.requestID)
	if p.sessionID != "" {
		fields += " sessionId=" + p.sessionID
	}
	return fields
}

func (c *daemonConnection) readOutput(output io.Reader) {
	var lines ndjsonLines
	chunk := make([]byte, 32*1024)
	for {
		n, err := output.Read(chunk)
		if n > 0 {
			c.mu.Lock()
			c.lastInboundAt = time.Now()
			c.inboundFrameInProgress = chunk[n-1] != '\n'
			c.mu.Unlock()
			if e := lines.accept(chunk[:n], c.acceptLine); e != nil {
				c.fail(e)
				return
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				if e := c.acceptLine(lines.buffered); e != nil {
					c.fail(e)
					return
				}
				c.mu.Lock()
				clean := c.stopping && len(c.pendingRequests) == 0
				c.mu.Unlock()
				if clean {
					return
				}
				err = errors.New("Daemon connection closed")
				if c.processController != nil {
					if e := c.processController.describeUnexpectedClose(); e != nil {
						err = e
					}
				}
			}
			c.fail(err)
			return
		}
	}
}

func (c *daemonConnection) acceptLine(line []byte) error {
	if len(bytes.Trim(line, utils.ECMAScriptWhitespace)) == 0 {
		return nil
	}
	if id := recognizeLegacyInitializeVersionError(line); id != "" && c.rejectLegacyInitialize(id) {
		return nil
	}
	frame, err := parseDaemonProtocolLine(line)
	if err != nil {
		return err
	}
	return c.acceptFrame(frame, line)
}

// -------------------------------------------------------------------------
// TS 适配层: src/daemon/daemon-connection.ts  DaemonConnection.acceptFrame
// -------------------------------------------------------------------------
// line 随会话帧保留到消费者解码，连接级帧直接使用已校验的字段。
func (c *daemonConnection) acceptFrame(frame daemonProtocolFrame, line []byte) error {
	switch frame := frame.(type) {
	case keepAliveFrame:
		return nil
	case daemonProtocolErrorFrame:
		facts := []string{"code=" + frame.Code}
		if frame.MalformedLines != nil {
			facts = append(facts, "malformed_lines="+strconv.FormatInt(*frame.MalformedLines, 10))
		}
		if frame.MalformedBytes != nil {
			facts = append(facts, "malformed_bytes="+strconv.FormatInt(*frame.MalformedBytes, 10))
		}
		if frame.LastFrameType != nil {
			facts = append(facts, "last_frame_type="+*frame.LastFrameType)
		}
		if frame.LastFrameSessionID != nil {
			facts = append(facts, "last_frame_session_id="+*frame.LastFrameSessionID)
		}
		msg := "daemon reported a fatal protocol error: " + strings.Join(facts, " ")
		if frame.Message != nil {
			msg += ": " + *frame.Message
		}
		return daemonProtocolError(msg)
	case daemonControlResponseFrame:
		if handled, err := c.acceptControlResponse(frame); handled {
			return err
		}
		return c.routeSessionMessage(daemonWireSessionMessage{Type: frame.Type, SessionID: frame.SessionID}, line)
	case daemonControlRequestFrame:
		switch classifyDaemonReverseRequest(frame) {
		case "contradictory":
			return fmt.Errorf("contradictory daemon reverse RPC routing markers: %s", frame.RequestID)
		case "valid":
			return c.acceptRequest(frame)
		}
		return c.routeSessionMessage(daemonWireSessionMessage{Type: frame.Type, SessionID: frame.SessionID}, line)
	case daemonSessionUpdatedStatusEventFrame:
		c.acceptSessionUpdatedStatusEvent(frame)
		return nil
	case daemonMcpServerUpdatedStatusEventFrame:
		c.acceptMcpServerUpdatedStatusEvent(frame)
		return nil
	case daemonMcpResourceUpdatedStatusEventFrame:
		c.acceptMcpResourceUpdatedStatusEvent(frame)
		return nil
	case daemonWireSessionMessage:
		return c.routeSessionMessage(frame, line)
	default:
		return fmt.Errorf("unknown daemon frame %T", frame)
	}
}

func (c *daemonConnection) queueReclaimLocked(id string) {
	if len(c.pendingSessionReclaims) < 256 && !slices.Contains(c.pendingSessionReclaims, id) {
		c.pendingSessionReclaims = append(c.pendingSessionReclaims, id)
	}
}

func (c *daemonConnection) reclaimSessionLocked(id string) error {
	if c.stopping || c.failure != nil {
		c.queueReclaimLocked(id)
		return nil
	}
	p, err := c.startRequestLocked("close_session", nil, nil, id, 120000)
	if err != nil {
		return err
	}
	go func() {
		if _, err := c.awaitRequest(context.Background(), p, 120000); err != nil {
			c.mu.Lock()
			if c.sessions[id] == nil {
				c.queueReclaimLocked(id)
			}
			c.mu.Unlock()
			c.record("[DaemonConnection] late session reclaim failed sessionId="+id, err)
		}
	}()
	return nil
}

func (c *daemonConnection) retryReclaimsLocked() error {
	pending := c.pendingSessionReclaims
	c.pendingSessionReclaims = nil
	for _, id := range pending {
		if c.sessions[id] != nil {
			continue
		}
		if err := c.reclaimSessionLocked(id); err != nil {
			return err
		}
	}
	return nil
}

func (c *daemonConnection) hasPendingOpenLocked() bool {
	for _, p := range c.pendingRequests {
		if p.sessionTransport != nil {
			return true
		}
	}
	return false
}

// -------------------------------------------------------------------------
// TS 适配层: src/daemon/daemon-connection.ts  DaemonConnection.routeSessionMessage
// -------------------------------------------------------------------------
// frame 提供 session_id；末尾的原始 JSON 行随消息交给会话，在 Next 时解码。
func (c *daemonConnection) routeSessionMessage(frame daemonWireSessionMessage, line []byte) error {
	id := frame.SessionID
	if id == "" {
		return errors.New("daemon Session message requires a valid session_id")
	}
	c.mu.Lock()
	s := c.sessions[id]
	if s != nil {
		c.mu.Unlock()
		s.acceptOutput(frame, line)
		return nil
	}
	defer c.mu.Unlock()
	if c.hasPendingOpenLocked() {
		sessionBytes, totalBytes, totalFrames := len(line), len(line), 1
		for sessionID, frames := range c.pendingSessionMessages {
			totalFrames += len(frames)
			for _, m := range frames {
				totalBytes += len(m.line)
				if sessionID == id {
					sessionBytes += len(m.line)
				}
			}
		}
		if len(c.pendingSessionMessages[id]) >= 64 || sessionBytes > 8<<20 || totalFrames > 256 || totalBytes > 32<<20 {
			return errors.New("daemon pre-response Session output exceeded its bounded buffer")
		}
		c.pendingSessionMessages[id] = append(c.pendingSessionMessages[id], bufferedMessage{frame, bytes.Clone(line)})
		return nil
	}
	if c.closedSessionIDs[id] {
		return nil
	}
	return fmt.Errorf("daemon output has unknown session_id: %s", id)
}

func (c *daemonConnection) acceptControlResponse(frame daemonControlResponseFrame) (bool, error) {
	id, sessionID := frame.Response.requestID(), frame.SessionID
	successResponse, success := frame.Response.(daemonControlSuccessResponse)
	c.mu.Lock()
	p := c.pendingRequests[id]
	if p == nil {
		method, late := c.timedOutRequestIDs[id]
		var err error
		if late {
			delete(c.timedOutRequestIDs, id)
			if i := slices.Index(c.timedOutRequestOrder, id); i >= 0 {
				c.timedOutRequestOrder = slices.Delete(c.timedOutRequestOrder, i, i+1)
			}
			// -------------------------------------------------------------------------
			// TS 适配层: src/daemon/daemon-connection.ts  DaemonConnection.acceptControlResponse
			// -------------------------------------------------------------------------
			// Go 的历史重命名等待可以取消。迟到回执不改变会话生命周期，
			// 同 ID 的并发打开仍需要已经缓存的初始化帧。
			if method != "rename_session" && sessionID != "" && c.sessions[sessionID] == nil {
				c.closedSessionIDs[sessionID] = true
				delete(c.pendingSessionMessages, sessionID)
				if method == "open_session" && success {
					err = c.reclaimSessionLocked(sessionID)
				}
			}
		}
		c.mu.Unlock()
		return late, err
	}
	delete(c.pendingRequests, id)
	var err error
	var result daemonCommandResult
	var buffered []bufferedMessage
	switch {
	case p.sessionID != "" && p.sessionID != sessionID:
		err = daemonProtocolError(fmt.Sprintf("%s response session_id does not match request: expected %s, received %s", p.method, p.sessionID, sessionID))
	case !success:
		rejection := frame.Response.(daemonControlErrorResponse)
		code := "DAEMON_REQUEST_FAILED"
		if rejection.Code != nil {
			code = *rejection.Code
		}
		if p.method == "initialize" && code == "PROTOCOL_VERSION_UNSUPPORTED" {
			err = &VersionMismatch{"1"}
		} else {
			err = NewDaemonRpcError(code, rejection.Error, rejection.Retryable != nil && *rejection.Retryable, rejection.Details)
		}
	default:
		if p.method == "initialize" {
			announcedVersion := successResponse.Response["daemon_protocol_version"]
			if len(announcedVersion) != 0 && (announcedVersion[0] == '-' || announcedVersion[0] >= '0' && announcedVersion[0] <= '9') {
				version, _ := strconv.ParseFloat(string(announcedVersion), 64)
				if version != DAEMON_PROTOCOL_VERSION {
					err = &VersionMismatch{CLIProtocolVersion: daemonProtocolValueString(announcedVersion)}
					break
				}
			}
		}
		result, err = parseDaemonCommandResult(p.method, frame)
	}
	if opened, ok := result.(openSessionResult); err == nil && ok && p.sessionTransport != nil {
		id := opened.SessionID
		if c.sessions[id] != nil {
			err = daemonProtocolError(fmt.Sprintf("daemon returned duplicate session_id: %s", id))
			c.record("[DaemonConnection] rejecting duplicate open session_id="+id, nil)
		} else {
			c.sessions[id] = p.sessionTransport
			if c.sessionSlots[id] == nil {
				c.sessionSlots[id] = &sessionSlot{}
			}
			c.sessionSlots[id].state = "open"
			delete(c.closedSessionIDs, id)
			buffered = c.pendingSessionMessages[id]
			delete(c.pendingSessionMessages, id)
		}
	}
	var orphan error
	if p.sessionTransport != nil && !c.hasPendingOpenLocked() {
		for key := range c.pendingSessionMessages {
			if c.closedSessionIDs[key] {
				delete(c.pendingSessionMessages, key)
			} else {
				orphan = fmt.Errorf("daemon left orphaned pre-response Session output: %s", key)
				break
			}
		}
	}
	c.mu.Unlock()
	for _, m := range buffered {
		p.sessionTransport.acceptOutput(m.frame, m.line)
	}
	if orphan != nil {
		err = orphan
	}
	p.reply <- requestResult{result: result, err: err}
	return true, orphan
}

func (c *daemonConnection) rejectLegacyInitialize(requestID string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	pending := c.pendingRequests[requestID]
	if pending == nil || pending.method != "initialize" {
		return false
	}
	delete(c.pendingRequests, requestID)
	pending.reply <- requestResult{err: &VersionMismatch{CLIProtocolVersion: "1"}}
	return true
}

func (c *daemonConnection) acceptRequest(frame daemonControlRequestFrame) error {
	c.mu.Lock()
	if _, active := c.activeInboundRequestIDs[frame.RequestID]; active {
		c.mu.Unlock()
		return c.writeInboundError(frame.RequestID, "DUPLICATE_REQUEST_ID", "daemon request_id is already active: "+frame.RequestID)
	}
	handler := c.requestHandler
	if handler == nil {
		c.mu.Unlock()
		return c.writeInboundError(frame.RequestID, "METHOD_NOT_FOUND", "SDK has no handler for daemon method: "+frame.Request.str("type"))
	}
	c.activeInboundRequestIDs[frame.RequestID] = struct{}{}
	c.mu.Unlock()
	// -------------------------------------------------------------------------
	// TS 适配层: src/daemon/daemon-connection.ts  DaemonConnection.acceptRequest
	// -------------------------------------------------------------------------
	// 反向请求可能在 initialize 握手期间到达。独立协程执行宿主回调，保持读循环可继续分派。
	go func() {
		defer func() {
			c.mu.Lock()
			delete(c.activeInboundRequestIDs, frame.RequestID)
			c.mu.Unlock()
		}()
		result, err := handler(c.requestContext, frame)
		if c.requestContext.Err() != nil {
			return
		}
		response := daemonControlResponseFrame{Type: "control_response"}
		if err == nil {
			response.Response = daemonControlSuccessResponse{
				Subtype:   "success",
				RequestID: frame.RequestID,
				Response:  result,
			}
		} else {
			code, retryable := "SDK_REQUEST_FAILED", false
			var requestErr *daemonRequestError
			if errors.As(err, &requestErr) {
				code, retryable = requestErr.code, requestErr.retryable
			}
			response.Response = daemonControlErrorResponse{
				Subtype:   "error",
				RequestID: frame.RequestID,
				Error:     err.Error(),
				Code:      &code,
				Retryable: &retryable,
			}
		}
		if err := c.queueFrame(response); err != nil {
			c.fail(err)
		}
	}()
	return nil
}

func (c *daemonConnection) writeInboundError(requestID, code, message string) error {
	retryable := false
	return c.queueFrame(daemonControlResponseFrame{
		Type: "control_response",
		Response: daemonControlErrorResponse{
			Subtype:   "error",
			RequestID: requestID,
			Error:     message,
			Code:      &code,
			Retryable: &retryable,
		},
	})
}

func (c *daemonConnection) acceptSessionUpdatedStatusEvent(frame daemonSessionUpdatedStatusEventFrame) {
	id := frame.Data.LocalSessionID
	c.mu.Lock()
	session := c.sessions[id]
	if session != nil {
		delete(c.sessions, id)
		c.closedSessionIDs[id] = true
	}
	c.mu.Unlock()
	if session != nil {
		session.fail(createWorkerProcessError(frame.Data.Error))
	}
}

func (c *daemonConnection) acceptMcpServerUpdatedStatusEvent(frame daemonMcpServerUpdatedStatusEventFrame) {
	event := types.DaemonMcpServerUpdatedEvent{
		ServerID: frame.Data.ServerID,
		Change:   types.DaemonMcpServerChange(frame.Data.Change),
	}
	// -------------------------------------------------------------------------
	// TS 适配层: src/daemon/daemon-connection.ts  DaemonConnection.acceptMcpServerUpdatedStatusEvent
	// -------------------------------------------------------------------------
	// 公开字段为 *int。仅当协议数值可无损表示时才报告工具数量。
	if count := frame.Data.ToolsCount; count != nil && math.Trunc(*count) == *count &&
		*count >= -math.Ldexp(1, strconv.IntSize-1) && *count < math.Ldexp(1, strconv.IntSize-1) {
		value := int(*count)
		event.ToolsCount = &value
	}
	if frame.Data.Error != nil {
		raw, _ := json.Marshal(frame.Data.Error)
		var details map[string]any
		if decodeMcpWire(raw, &details) == nil {
			event.Error = &details
		}
	}
	publishMcpEvent(&c.mcpNotifications, &c.mcpServerUpdatedListeners, event)
}

func (c *daemonConnection) acceptMcpResourceUpdatedStatusEvent(frame daemonMcpResourceUpdatedStatusEventFrame) {
	event := types.DaemonMcpResourceUpdatedEvent{ServerID: frame.Data.ServerID, URI: frame.Data.URI}
	publishMcpEvent(&c.mcpNotifications, &c.mcpResourceUpdatedListeners, event)
}

// -------------------------------------------------------------------------
// TS 适配层: src/daemon/daemon-connection.ts  DaemonConnection.acceptMcpServerUpdatedStatusEvent, DaemonConnection.acceptMcpResourceUpdatedStatusEvent
// -------------------------------------------------------------------------
// 在接收帧时创建快照，在独立的通知顺序中执行，避免随后收到的回执变更订阅对象。
func publishMcpEvent[T any](queue *utils.PushQueue[func()], listeners *mcpEventListeners[T], event T) {
	for _, listener := range listeners.snapshot() {
		if notify := listener.prepare(event); notify != nil {
			queue.Push(notify)
		}
	}
}

// -------------------------------------------------------------------------
// TS 适配层: src/daemon/daemon-connection.ts  DaemonConnection.acceptMcpServerUpdatedStatusEvent, DaemonConnection.acceptMcpResourceUpdatedStatusEvent
// -------------------------------------------------------------------------
// Go 回调可阻塞或重入发送 RPC。独立队列保留帧和注册顺序，同时让管道继续读回执。
func (c *daemonConnection) dispatchMcpNotifications() {
	for {
		notify, err := c.mcpNotifications.Next(c.requestContext)
		if err != nil {
			return
		}
		notify()
	}
}

// -------------------------------------------------------------------------
// TS 适配层: src/daemon/daemon-connection.ts  DaemonConnection.writeFrame
// -------------------------------------------------------------------------
// Go 在校验和编码后把帧交给写协程，以同一队列维持 TS 写入链的顺序。
func (c *daemonConnection) queueFrame(frame daemonProtocolFrame) error {
	line, err := serializeDaemonProtocolFrame(frame)
	if err != nil {
		return err
	}
	// -------------------------------------------------------------------------
	// TS 适配层: src/core/bounded-line-transform.ts  assertBoundedSerializedFrame
	// -------------------------------------------------------------------------
	// Go 在追加 LF 前对已序列化的字节计长，保留用户输入的消息 UUID。
	// 该校验目前随连接写入实现，daemon 对 core 的导入会形成循环。
	if len(line) > maxFrameBytes {
		e := &FrameLimit{
			Direction:   "input",
			Limit:       maxFrameBytes,
			ActualBytes: len(line),
			Source:      "SDK daemon input",
		}
		if message, ok := frame.(daemonWireSessionMessage); ok && message.Type == "user" {
			if id := message.Fields.str("uuid"); id != "" {
				e.InputMessageUUID = &id
			}
		}
		return e
	}
	write := daemonWrite{line: append(line, '\n')}
	if request, ok := frame.(daemonControlRequestFrame); ok {
		if method, ok := strings.CutPrefix(request.Request.str("type"), "daemon."); ok {
			write.method, write.requestID = method, request.RequestID
		}
	}
	c.writeChain.Push(write)
	return nil
}

func (c *daemonConnection) writeOutput() {
	for {
		write, err := c.writeChain.Next(context.Background())
		if err != nil {
			return
		}
		if _, err = c.input.Write(write.line); err != nil {
			if write.requestID != "" {
				c.record(fmt.Sprintf("[DaemonConnection] request write failed method=%s requestId=%s", write.method, write.requestID), err)
			}
			if c.processController != nil {
				if exit := c.processController.describeUnexpectedClose(); exit != nil {
					err = exit
				}
			}
			c.fail(err)
			return
		}
	}
}

// -------------------------------------------------------------------------
// TS 适配层: src/daemon/daemon-connection.ts  DaemonConnection.diagnostics
// -------------------------------------------------------------------------
// 按记录顺序调用宿主日志接收方。接收方可以调用 SDK，因此与收发协程及状态锁隔离。
func (c *daemonConnection) record(message string, cause error) {
	if c.diagnostics == nil {
		return
	}
	c.diagnosticsMu.Lock()
	defer c.diagnosticsMu.Unlock()
	start := c.pendingDiagnostics == nil
	c.pendingDiagnostics = append(c.pendingDiagnostics, daemonDiagnostic{message: message, cause: cause})
	if start {
		go c.deliverDiagnostics()
	}
}

func (c *daemonConnection) deliverDiagnostics() {
	for {
		c.diagnosticsMu.Lock()
		if len(c.pendingDiagnostics) == 0 {
			c.pendingDiagnostics = nil
			c.diagnosticsMu.Unlock()
			return
		}
		event := c.pendingDiagnostics[0]
		c.pendingDiagnostics[0] = daemonDiagnostic{}
		c.pendingDiagnostics = c.pendingDiagnostics[1:]
		c.diagnosticsMu.Unlock()
		func() {
			defer func() { _ = recover() }()
			c.diagnostics.Record(event.message, event.cause)
		}()
	}
}

func recognizeLegacyInitializeVersionError(line []byte) string {
	var frame wireObject
	if json.Unmarshal(line, &frame) != nil || len(frame) != 5 ||
		!frame.only("protocol_version", "frame_type", "request_id", "ok", "error") {
		return ""
	}
	var version float64
	if json.Unmarshal(frame["protocol_version"], &version) != nil || version != 1 ||
		frame.str("frame_type") != "response" || string(frame["ok"]) != "false" {
		return ""
	}
	requestID := frame.str("request_id")
	if requestID == "" {
		return ""
	}
	detail := frame.object("error")
	if len(detail) != 3 || !detail.only("code", "message", "retryable") ||
		detail.str("code") != "PROTOCOL_VERSION_UNSUPPORTED" || detail.str("message") == "" ||
		string(detail["retryable"]) != "false" {
		return ""
	}
	return requestID
}

func classifyDaemonReverseRequest(frame daemonControlRequestFrame) string {
	method := frame.Request.str("type")
	hasReservedType := method == "daemon.auth.fetch_job_token" || method == "daemon.auth.fetch_service_account_token"
	hasReservedID := strings.HasPrefix(frame.RequestID, "daemon_sdk_")
	if hasReservedType && hasReservedID && frame.SessionID == "" {
		return "valid"
	}
	if hasReservedType || hasReservedID {
		return "contradictory"
	}
	return "none"
}

// -------------------------------------------------------------------------
// TS 适配层: src/daemon/daemon-connection.ts  createWorkerProcessError
// -------------------------------------------------------------------------
// 状态帧的 data.error 已由协议层校验为对象，这里读取进程错误需要的成员。
func createWorkerProcessError(rawError wireObject) *ProcessFailure {
	message := rawError.str("message")
	if message == "" {
		message = "Qoder CLI Worker exited before Session completed"
	}
	failure := &ProcessFailure{Message: message}
	var exitCode *float64
	if err := json.Unmarshal(rawError["exit_code"], &exitCode); err == nil && exitCode != nil {
		limit := math.Ldexp(1, strconv.IntSize-1)
		if *exitCode >= -limit && *exitCode < limit && math.Trunc(*exitCode) == *exitCode {
			code := int(*exitCode)
			failure.ExitCode = &code
		}
	}
	var signal *string
	if err := json.Unmarshal(rawError["signal"], &signal); err == nil {
		failure.Signal = signal
	}
	if stderr := rawError.str("stderr"); stderr != "" {
		failure.Stderr = &stderr
	}
	return failure
}
