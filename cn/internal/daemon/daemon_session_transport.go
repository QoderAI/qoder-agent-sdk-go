package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"sync"

	"github.com/QoderAI/qoder-agent-sdk-go/cn/internal/utils"
	"github.com/QoderAI/qoder-agent-sdk-go/cn/protocol"
)

type DaemonSessionTransportOptions struct {
	Business             map[string]any
	WorkerArgs           []string
	SessionOpenTimeoutMs *int
	CWD                  *string
	ConfigDir            *string
	claim                daemonSessionIDClaim
	Cleanup              func() // Cleanup 释放本次会话生成的设置文件。

	// -------------------------------------------------------------------------
	// TS 适配层: src/daemon/start-daemon.ts  DaemonSessionTransportProvider.create
	// -------------------------------------------------------------------------
	// Query 的显式会话 ID 随跨包选项传入，以便在发出打开请求前占位。
	SessionID *string
}

// -------------------------------------------------------------------------
// TS 适配层: src/daemon/daemon-session-transport.ts  DaemonSessionTransport
// -------------------------------------------------------------------------
// 每次会话有独立队列和打开任务。父连接持续接收其他会话的消息；单次 Next 的取消只结束等待。
type DaemonSessionTransport struct {
	messages                  utils.PushQueue[[]byte]
	pendingMessages           []wireObject
	initializePromise         chan struct{}
	openingAbort              context.CancelFunc
	sessionID                 string
	inputEnded                bool
	resultReceived            bool
	commandLifecycleSupported bool
	pendingCommandUUIDs       map[string]bool
	closed                    bool
	cleaned                   bool
	closePromise              chan struct{}

	connection *daemonConnection
	options    DaemonSessionTransportOptions

	// -------------------------------------------------------------------------
	// TS 适配层: src/daemon/daemon-session-transport.ts  DaemonSessionTransport
	// -------------------------------------------------------------------------
	// 锁内交付整批待发消息。完成通道配合各自的错误保存 Promise 结果；
	// 默认 daemon 尚在启动时，通过 lazyDaemon 等待连接。
	mu            sync.Mutex
	initializeErr error
	closeErr      error
	lazyDaemon    *lazyDaemon
}

// -------------------------------------------------------------------------
// TS 适配层: src/daemon/daemon-session-transport.ts  DaemonSessionTransport.initialize
// -------------------------------------------------------------------------
// 首次调用以 ctx 启动打开任务，后续调用以各自的 ctx 等待同一结果。
func (s *DaemonSessionTransport) Initialize(ctx context.Context) error {
	s.mu.Lock()
	if s.initializePromise == nil {
		if s.closed {
			s.mu.Unlock()
			return errors.New("Transport is not ready or has been closed")
		}
		s.initializePromise = make(chan struct{})
		var opening context.Context
		opening, s.openingAbort = context.WithCancel(ctx)
		go s.open(opening)
	}
	done := s.initializePromise
	s.mu.Unlock()
	select {
	case <-done:
		return s.initializeErr
	case <-ctx.Done():
		return context.Cause(ctx)
	}
}

func (s *DaemonSessionTransport) Write(data string) error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return errors.New("Transport is not ready or has been closed")
	}
	frame, err := parseInnerMessage(data)
	if err != nil {
		s.mu.Unlock()
		return err
	}
	if s.commandLifecycleSupported && frame.str("type") == "user" {
		if id := frame.str("uuid"); strings.TrimSpace(id) != "" {
			s.pendingCommandUUIDs[id] = true
		}
	}
	if s.sessionID == "" {
		if s.initializePromise == nil {
			s.mu.Unlock()
			return errors.New("Transport is not ready or has been closed")
		}
		s.pendingMessages = append(s.pendingMessages, frame)
		s.mu.Unlock()
		return nil
	}
	err = s.sendLocked(frame)
	if err != nil {
		s.record("session failed, releasing", err)
	}
	s.mu.Unlock()
	if err != nil {
		s.fail(err)
		go s.Close()
	}
	return err
}

func (s *DaemonSessionTransport) sendLocked(message wireObject) error {
	frame, err := routeSessionMessage(message, s.sessionID)
	if err != nil {
		return err
	}
	return s.connection.sendSessionMessage(frame)
}

// -------------------------------------------------------------------------
// TS 适配层: src/daemon/daemon-session-transport.ts  DaemonSessionTransport.readMessages
// -------------------------------------------------------------------------
// Next 每次读取一条消息，ctx 只约束这次读取的等待。
func (s *DaemonSessionTransport) Next(ctx context.Context) (protocol.StdoutMessage, error) {
	// 单次读取可取消；如果首个读者隐式发起初始化，打开任务仍归 transport 所有。
	s.mu.Lock()
	done := s.initializePromise
	if done == nil && !s.closed {
		s.initializePromise = make(chan struct{})
		done = s.initializePromise
		var opening context.Context
		opening, s.openingAbort = context.WithCancel(context.Background())
		go s.open(opening)
	}
	s.mu.Unlock()
	if done != nil {
		select {
		case <-done:
			if s.initializeErr != nil {
				return nil, s.initializeErr
			}
		case <-ctx.Done():
			return nil, context.Cause(ctx)
		}
	}
	line, err := s.messages.Next(ctx)
	if err != nil {
		return nil, err
	}
	return decodeSessionOutput(line)
}

// -------------------------------------------------------------------------
// TS 适配层: src/daemon/daemon-session-transport.ts  DaemonSessionTransport.readMessages
// -------------------------------------------------------------------------
// TS 逐帧交付 JSON，由 QueryRunner 校验镜像和反向产物请求。冻结的协议解码器
// 仍保持字段类型校验。无效的镜像和产物字段经具名消息交给查询层的错误路径，
// 只带 subtype 的模型策略请求按对应分支交付。
func decodeSessionOutput(line []byte) (protocol.StdoutMessage, error) {
	message, err := protocol.DecodeStdoutMessage(line)
	if err == nil {
		if init, ok := message.(*protocol.SDKSystemMessage); ok {
			return streamInitializationFrame{SDKSystemMessage: init, wire: line}, nil
		}
		return message, nil
	}
	var fields wireObject
	if json.Unmarshal(line, &fields) != nil {
		return nil, err
	}
	var sessionID *string
	if id := fields.str("session_id"); id != "" {
		sessionID = &id
	}
	switch fields.str("type") {
	case "system":
		if fields.str("subtype") == "init" {
			return decodeStreamInitializationFrame(line, fields, err)
		}
	case "control_request":
		request := fields.object("request")
		subtype := request.str("subtype")
		if subtype == "" {
			subtype = request.str("type")
		}
		var inner protocol.SDKControlRequestInner
		switch subtype {
		case "resolve_session_artifacts":
			inner = protocol.SDKControlResolveSessionArtifactsRequest{
				LocalSessionID: request.str("local_session_id"), CWD: request.str("cwd"),
			}
		case "get_model_policy":
			var policy protocol.SDKControlGetModelPolicyRequest
			if request["type"] != nil || json.Unmarshal(fields["request"], &policy) != nil {
				return nil, err
			}
			inner = policy
		default:
			return nil, err
		}
		return &protocol.SDKControlRequest{
			RequestID: fields.str("request_id"),
			SessionID: sessionID,
			Request:   inner,
		}, nil
	case "transcript_mirror":
		return &protocol.TranscriptMirrorMessage{
			SessionID: sessionID, FilePath: fields.str("filePath"),
		}, nil
	}
	return nil, err
}

// -------------------------------------------------------------------------
// TS 适配层: src/daemon/daemon-session-transport.ts  DaemonSessionTransport.readMessages
// -------------------------------------------------------------------------
// 远端会话的 init 帧兼具控制回执和普通系统事件。保留原始快照供 QueryRunner
// 读取，同时通过嵌入协议消息提供冻结的 StdoutMessage 方法。
type streamInitializationFrame struct {
	*protocol.SDKSystemMessage
	wire []byte
}

func (f streamInitializationFrame) StreamInitializationWire() []byte { return f.wire }

func decodeStreamInitializationFrame(line []byte, fields wireObject, decodeErr error) (protocol.StdoutMessage, error) {
	// 两种 init 形状共用 agents、skills 键。SDK 事件显示名称，回执保留对象详情。
	for _, key := range []string{"agents", "skills"} {
		var details []struct {
			Name *string `json:"name"`
		}
		if err := json.Unmarshal(fields[key], &details); err != nil || len(details) == 0 {
			continue
		}
		names := make([]string, 0, len(details))
		for _, detail := range details {
			if detail.Name == nil {
				return nil, decodeErr
			}
			names = append(names, *detail.Name)
		}
		fields[key], _ = json.Marshal(names)
	}
	projected, err := json.Marshal(fields)
	if err != nil {
		return nil, decodeErr
	}
	var message protocol.SDKSystemMessage
	if err := json.Unmarshal(projected, &message); err != nil {
		return nil, decodeErr
	}
	return streamInitializationFrame{SDKSystemMessage: &message, wire: line}, nil
}

func (s *DaemonSessionTransport) EndInput() {
	s.mu.Lock()
	s.inputEnded = true
	shouldClose := s.maybeCloseAfterResult()
	s.mu.Unlock()
	if shouldClose {
		go s.Close()
	}
}

// -------------------------------------------------------------------------
// TS 适配层: src/daemon/daemon-session-transport.ts  DaemonSessionTransport.close, DaemonSessionTransport.performClose, DaemonSessionTransport.releaseSessionOnce, DaemonSessionTransport.markClosed
// -------------------------------------------------------------------------
// Go 将取消打开、释放会话及标记关闭放入首个 Close 调用。并发调用等待同一关闭通知并读取其结果。
func (s *DaemonSessionTransport) Close() error {
	s.mu.Lock()
	if done := s.closePromise; done != nil {
		s.mu.Unlock()
		<-done
		return s.closeErr
	}
	s.closePromise = make(chan struct{})
	initialized := s.initializePromise
	if s.sessionID == "" {
		s.closed = true
		if s.openingAbort != nil {
			s.openingAbort()
		}
	}
	s.mu.Unlock()
	if initialized != nil {
		<-initialized
	} else if claim := s.options.claim; s.connection != nil && claim.sessionID != "" {
		// 已声明但未开始读取的占位也随 Close 释放；等待前任期间不能撤销前任。
		if claim.ready == nil {
			s.connection.releaseClaim(claim.sessionID)
		} else {
			go func() {
				if <-claim.ready == nil {
					s.connection.releaseClaim(claim.sessionID)
				}
			}()
		}
	}
	s.mu.Lock()
	id := s.sessionID
	s.mu.Unlock()
	var err error
	if id != "" {
		err = s.connection.closeSession(id)
	}
	s.mu.Lock()
	if err != nil {
		s.record("close handshake failed", err)
	} else {
		s.record("closed", nil)
	}
	s.closed = true
	s.cleanup()
	s.closeErr = err
	if err != nil {
		s.messages.Fail(err)
	} else {
		s.messages.End()
	}
	close(s.closePromise)
	s.mu.Unlock()
	return err
}

func (s *DaemonSessionTransport) IsReady() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sessionID != "" && !s.closed
}

// -------------------------------------------------------------------------
// TS 适配层: src/daemon/daemon-session-transport.ts  DaemonSessionTransport.acceptOutput
// -------------------------------------------------------------------------
// 第一个参数是 TS 的消息；line 保存同一帧的原始字节，供 Next 解码。
func (s *DaemonSessionTransport) acceptOutput(frame daemonWireSessionMessage, line []byte) {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	switch frame.Type {
	case "system":
		if frame.Fields.str("subtype") == "init" {
			var caps []string
			_ = json.Unmarshal(frame.Fields["capabilities"], &caps)
			s.commandLifecycleSupported = slices.Contains(caps, "msg_lifecycle_v1")
		}
	case "result":
		s.resultReceived = true
	case "command_lifecycle":
		switch frame.Fields.str("state") {
		case "completed", "cancelled", "discarded":
			delete(s.pendingCommandUUIDs, frame.Fields.str("command_uuid"))
		}
	}
	// 解码只影响读取此帧的会话，宿主消费失败不会终止另一条会话的读循环。
	s.messages.Push(bytes.Clone(line))
	shouldClose := s.maybeCloseAfterResult()
	s.mu.Unlock()
	if shouldClose {
		go s.Close()
	}
}

func (s *DaemonSessionTransport) fail(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	s.closed = true
	s.cleanup()
	s.messages.Fail(err)
}

func (s *DaemonSessionTransport) open(ctx context.Context) {
	err := s.openSession(ctx)
	s.mu.Lock()
	s.initializeErr = err
	if err != nil && !s.closed {
		s.closed = true
		s.cleanup()
		s.messages.Fail(err)
	}
	s.openingAbort()
	close(s.initializePromise)
	s.mu.Unlock()
}

func (s *DaemonSessionTransport) openSession(ctx context.Context) error {
	claim := &s.options.claim
	if s.lazyDaemon != nil {
		d, err := s.lazyDaemon.await(ctx)
		if err != nil {
			return err
		}
		s.connection = d.connection
		claim.ready, err = s.connection.claimSessionID(claim.sessionID)
		if err != nil {
			return err
		}
	}
	c := s.connection
	if claim.ready != nil {
		select {
		case err := <-claim.ready:
			if err != nil {
				return err
			}
		case <-ctx.Done():
			go func() {
				if <-claim.ready == nil {
					c.releaseClaim(claim.sessionID)
				}
			}()
			return context.Cause(ctx)
		}
	}
	opts := s.options
	params := map[string]any{"worker_args": opts.WorkerArgs}
	if opts.Business != nil {
		for _, pair := range [][2]string{{"type", "query_business_type_v1"}, {"model_key", "query_business_model_key_v1"}} {
			if _, ok := opts.Business[pair[0]]; ok && !c.supportsCapability(pair[1]) {
				c.releaseClaim(claim.sessionID)
				return fmt.Errorf("daemon is missing required capability: %s", pair[1])
			}
		}
		params["business"] = opts.Business
	}
	cwd := opts.CWD
	if cwd == nil {
		current, err := os.Getwd()
		if err != nil {
			c.releaseClaim(claim.sessionID)
			return err
		}
		cwd = &current
	}
	params["cwd"] = *cwd
	if opts.ConfigDir != nil {
		params["config_dir"] = *opts.ConfigDir
	}
	timeout := 120000
	if opts.SessionOpenTimeoutMs != nil {
		timeout = *opts.SessionOpenTimeoutMs
	}
	result, err := c.request(ctx, "open_session", params, s, "", timeout)
	if err != nil {
		c.releaseClaim(claim.sessionID)
		return err
	}
	id := result.(openSessionResult).SessionID
	// -------------------------------------------------------------------------
	// TS 适配层: src/daemon/daemon-connection.ts  DaemonConnection.openSession
	// -------------------------------------------------------------------------
	// Go 的传输负责发起 open_session，回包成功后以 CLI 确认的 ID 记住 cwd。
	c.mu.Lock()
	c.sessionCwds[id] = *cwd
	c.mu.Unlock()
	if claim.sessionID != id {
		c.releaseClaim(claim.sessionID)
	}
	s.mu.Lock()
	s.sessionID = id
	displayCWD := "(inherit)"
	if opts.CWD != nil {
		displayCWD = *opts.CWD
	}
	s.record(fmt.Sprintf("session opened cwd=%s workerArgs=%d", displayCWD, len(opts.WorkerArgs)), nil)
	if s.closed {
		// Close 可能先于打开回执取得锁。保留回包 ID 以便关闭握手回收，丢弃已取消的输入。
		s.pendingMessages = nil
		closing := s.closePromise != nil
		s.mu.Unlock()
		if !closing {
			go s.Close()
		}
		return nil
	}
	// 与 TS 先 map 再发送一致，整批路由成功后才把第一帧交给连接。
	routedMessages := make([]daemonWireSessionMessage, 0, len(s.pendingMessages))
	for _, message := range s.pendingMessages {
		var frame daemonWireSessionMessage
		frame, err = routeSessionMessage(message, id)
		if err != nil {
			break
		}
		routedMessages = append(routedMessages, frame)
	}
	s.pendingMessages = nil
	if err == nil {
		for _, frame := range routedMessages {
			if err = c.sendSessionMessage(frame); err != nil {
				break
			}
		}
	}
	s.mu.Unlock()
	if err != nil {
		go s.Close()
	}
	return err
}

// -------------------------------------------------------------------------
// TS 适配层: src/daemon/daemon-session-transport.ts  DaemonSessionTransport.record
// -------------------------------------------------------------------------
// 调用者持有 mu。诊断接收方通过已取得的连接交付，以便延迟启动和共享 daemon 使用同一接收方。
func (s *DaemonSessionTransport) record(message string, cause error) {
	if s.connection == nil {
		return
	}
	prefix := "[DaemonSession]"
	if s.sessionID != "" {
		prefix += " sessionId=" + s.sessionID
	}
	s.connection.record(prefix+" "+message, cause)
}

func (s *DaemonSessionTransport) maybeCloseAfterResult() bool {
	return !s.closed && s.inputEnded && s.resultReceived && (!s.commandLifecycleSupported || len(s.pendingCommandUUIDs) == 0)
}

// -------------------------------------------------------------------------
// TS 适配层: src/daemon/daemon-session-transport.ts  DaemonSessionTransport.cleanup
// -------------------------------------------------------------------------
// 调用者持有 mu，避免连接失败与会话关闭重复清理。
func (s *DaemonSessionTransport) cleanup() {
	if s.cleaned {
		return
	}
	s.cleaned = true
	if cleanup := s.options.Cleanup; cleanup != nil {
		cleanup()
	}
}

func parseInnerMessage(data string) (wireObject, error) {
	line := bytes.Trim([]byte(data), utils.ECMAScriptWhitespace)
	if !json.Valid(line) {
		return nil, errors.New("Query transport input must contain valid JSON")
	}
	var message wireObject
	if err := json.Unmarshal(line, &message); err != nil || message == nil {
		return nil, errors.New("Query transport input must be a JSON object")
	}
	return message, nil
}

func routeSessionMessage(message wireObject, sessionID string) (daemonWireSessionMessage, error) {
	if message["session_id"] != nil && message.str("session_id") != sessionID {
		return daemonWireSessionMessage{}, fmt.Errorf("Query message session_id must match daemon Session: expected %s, received %s", sessionID, string(message["session_id"]))
	}
	fields := maps.Clone(message)
	fields["session_id"], _ = json.Marshal(sessionID)
	return daemonWireSessionMessage{
		Type:      fields.str("type"),
		SessionID: sessionID,
		Fields:    fields,
	}, nil
}
