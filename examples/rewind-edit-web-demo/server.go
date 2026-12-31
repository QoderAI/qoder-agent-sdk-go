package main

import (
	"bytes"
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/QoderAI/qoder-agent-sdk-go"
	"github.com/QoderAI/qoder-agent-sdk-go/protocol"
	"github.com/google/uuid"
)

// -------------------------------------------------------------------------
// TS 适配层: examples/rewind-edit-web-demo/server.mjs  publicDir
// -------------------------------------------------------------------------
// 将同目录静态资源嵌入可执行文件，允许从任意工作目录启动服务。
//
//go:embed public/index.html public/app.js public/styles.css
var publicFiles embed.FS

// -------------------------------------------------------------------------
// TS 适配层: examples/rewind-edit-web-demo/server.mjs  createPushableInput
// -------------------------------------------------------------------------
// 每次仅允许一个在途操作。缓冲通道提供单条用户输入，查询上下文取消时停止读取。
type pushableInput chan qoder.SDKUserMessage

func (input pushableInput) Next(ctx context.Context) (qoder.SDKUserMessage, error) {
	select {
	case <-ctx.Done():
		return qoder.SDKUserMessage{}, ctx.Err()
	case message := <-input:
		return message, nil
	}
}

type timelineItem struct {
	Sequence   int              `json:"sequence"`
	ID         string           `json:"id"`
	Type       string           `json:"type"`
	Subtype    string           `json:"subtype,omitempty"`
	Role       string           `json:"role"`
	Blocks     []map[string]any `json:"blocks"`
	Text       string           `json:"text,omitempty"`
	Editable   bool             `json:"editable"`
	Active     bool             `json:"active"`
	Source     string           `json:"source"`
	EditedFrom string           `json:"editedFrom,omitempty"`
	Timestamp  string           `json:"timestamp"`
	Result     *timelineResult  `json:"result,omitempty"`
}

type timelineResult struct {
	IsError bool     `json:"isError"`
	Subtype string   `json:"subtype"`
	Result  *string  `json:"result,omitempty"`
	Errors  []string `json:"errors,omitempty"`
}

type demoState struct {
	Workspace  string              `json:"workspace"`
	SessionID  *string             `json:"sessionId"`
	Connected  bool                `json:"connected"`
	Busy       bool                `json:"busy"`
	Phase      string              `json:"phase"`
	Timeline   []timelineItem      `json:"timeline"`
	LastError  *string             `json:"lastError"`
	LastRewind *qoder.RewindResult `json:"lastRewind"`
}

// -------------------------------------------------------------------------
// TS 适配层: examples/rewind-edit-web-demo/server.mjs  state, input, sequence, sseClients
// -------------------------------------------------------------------------
// Go 的 HTTP 处理器与查询消费并行运行。互斥锁保护状态、序号和 SSE 订阅列表。
type webDemo struct {
	state      demoState
	input      pushableInput
	sequence   int
	sseClients map[chan []byte]struct{}

	mu          sync.Mutex
	rewindScope qoder.RewindScope
	rewind      func(context.Context, string, *qoder.RewindOptions) (qoder.RewindResult, error)
	sessionCtx  context.Context // 控制 SDK 查询及已获接纳的回退和重发操作。
}

// -------------------------------------------------------------------------
// TS 适配层: examples/rewind-edit-web-demo/server.mjs  timelineItemFromMessage
// -------------------------------------------------------------------------
// 查询和历史消息具有不同的 Go 类型。使用两者共有的 JSON 字段生成原网页的时间线。
type timelineMessage struct {
	UUID            string          `json:"uuid"`
	Type            string          `json:"type"`
	Subtype         string          `json:"subtype"`
	SessionID       string          `json:"session_id"`
	ParentToolUseID *string         `json:"parent_tool_use_id"`
	Timestamp       string          `json:"timestamp"`
	Message         json.RawMessage `json:"message"`
	IsError         bool            `json:"is_error"`
	Result          *string         `json:"result"`
	Errors          []string        `json:"errors"`
}

func extractContentBlocks(message json.RawMessage) []map[string]any {
	blocks := []map[string]any{}
	var envelope struct {
		Content json.RawMessage `json:"content"`
	}
	if len(message) == 0 || json.Unmarshal(message, &envelope) != nil || len(envelope.Content) == 0 {
		return blocks
	}
	if envelope.Content[0] == '"' {
		var text string
		if json.Unmarshal(envelope.Content, &text) == nil {
			blocks = append(blocks, map[string]any{"type": "text", "text": text})
		}
		return blocks
	}
	var rawBlocks []any
	decoder := json.NewDecoder(bytes.NewReader(envelope.Content))
	decoder.UseNumber()
	if decoder.Decode(&rawBlocks) != nil {
		return blocks
	}
	for _, raw := range rawBlocks {
		block, ok := raw.(map[string]any)
		if !ok {
			blocks = append(blocks, map[string]any{"type": "unknown", "value": raw})
			continue
		}
		switch block["type"] {
		case "text", "thinking":
			text, _ := block["text"].(string)
			if text == "" && block["type"] == "thinking" {
				text, _ = block["thinking"].(string)
			}
			block = map[string]any{"type": block["type"], "text": text}
		case "tool_use":
			block = map[string]any{
				"type":  "tool_use",
				"id":    block["id"],
				"name":  block["name"],
				"input": block["input"],
			}
		case "tool_result":
			block = map[string]any{
				"type":      "tool_result",
				"toolUseId": block["tool_use_id"],
				"isError":   block["is_error"] == true,
				"content":   block["content"],
			}
		case nil:
			block["type"] = "unknown"
		}
		blocks = append(blocks, block)
	}
	return blocks
}

func editableTextFromBlocks(blocks []map[string]any) string {
	var texts []string
	for _, block := range blocks {
		switch block["type"] {
		case "tool_result", "tool_use":
			return ""
		case "text":
			if text, ok := block["text"].(string); ok {
				texts = append(texts, text)
			}
		}
	}
	return strings.TrimSpace(strings.Join(texts, "\n"))
}

func (d *webDemo) timelineItemFromMessage(message timelineMessage, source string) timelineItem {
	blocks := extractContentBlocks(message.Message)
	text := editableTextFromBlocks(blocks)
	role := "system"
	if message.Type == "assistant" || message.Type == "user" {
		role = message.Type
	}
	if message.UUID == "" {
		message.UUID = uuid.NewString()
	}
	if message.Timestamp == "" {
		message.Timestamp = time.Now().UTC().Format(time.RFC3339Nano)
	}
	d.sequence++
	item := timelineItem{
		Sequence:  d.sequence,
		ID:        message.UUID,
		Type:      message.Type,
		Subtype:   message.Subtype,
		Role:      role,
		Blocks:    blocks,
		Text:      text,
		Editable:  message.Type == "user" && text != "" && message.ParentToolUseID == nil,
		Active:    true,
		Source:    source,
		Timestamp: message.Timestamp,
	}
	if message.Type == "result" {
		item.Result = &timelineResult{
			IsError: message.IsError,
			Subtype: message.Subtype,
			Result:  message.Result,
			Errors:  message.Errors,
		}
	}
	return item
}

func (d *webDemo) hostUserItem(text, id, editedFrom string) timelineItem {
	d.sequence++
	return timelineItem{
		Sequence:   d.sequence,
		ID:         id,
		Type:       "user",
		Role:       "user",
		Blocks:     []map[string]any{{"type": "text", "text": text}},
		Text:       text,
		Editable:   true,
		Active:     true,
		Source:     "host",
		EditedFrom: editedFrom,
		Timestamp:  time.Now().UTC().Format(time.RFC3339Nano),
	}
}

// -------------------------------------------------------------------------
// TS 适配层: examples/rewind-edit-web-demo/server.mjs  stateSnapshot, broadcastState
// -------------------------------------------------------------------------
// 持锁序列化快照。每个订阅使用有界缓冲，慢客户端收到最近的完整状态。
func (d *webDemo) stateSnapshot() []byte {
	payload, err := json.Marshal(d.state)
	if err != nil {
		log.Printf("encode state: %v", err)
		return []byte(`{"error":"Unable to encode state"}`)
	}
	return payload
}

func (d *webDemo) broadcastState() {
	if len(d.sseClients) == 0 {
		return
	}
	payload := d.stateSnapshot()
	for client := range d.sseClients {
		select {
		case client <- payload:
		default:
			select {
			case <-client:
			default:
			}
			client <- payload
		}
	}
}

func (d *webDemo) addTimelineItem(item timelineItem) {
	d.state.Timeline = append(d.state.Timeline, item)
	d.broadcastState()
}

func (d *webDemo) addHostMessage(text, id, editedFrom string) error {
	message := qoder.SDKUserMessage{
		UUID: &id,
		Message: protocol.MessageParam{
			Role:    "user",
			Content: protocol.BlocksContent{{Type: "text", Text: &text}},
		},
	}
	select {
	case <-d.sessionCtx.Done():
		return d.sessionCtx.Err()
	case d.input <- message:
		d.addTimelineItem(d.hostUserItem(text, id, editedFrom))
		return nil
	default:
		return errors.New("The input stream already has a pending message.")
	}
}

func (d *webDemo) markRewoundBranch(targetID string, result qoder.RewindResult) {
	targetIndex := slices.IndexFunc(d.state.Timeline, func(item timelineItem) bool { return item.ID == targetID && item.Active })
	removedIDs := []string{}
	if result.RemovedMessageIDs != nil {
		removedIDs = *result.RemovedMessageIDs
	}
	removed := make(map[string]bool, len(removedIDs))
	for _, id := range removedIDs {
		removed[id] = true
	}
	for index := range d.state.Timeline {
		item := &d.state.Timeline[index]
		item.Active = item.Active && !removed[item.ID] && (targetIndex < 0 || index < targetIndex)
	}
	d.state.LastRewind = &result
	filesChanged := []string{}
	if result.FilesChanged != nil {
		filesChanged = *result.FilesChanged
	}
	failedFiles := []qoder.RewindFileFailure{}
	if result.FailedFiles != nil {
		failedFiles = *result.FailedFiles
	}
	d.sequence++
	d.addTimelineItem(timelineItem{
		Sequence: d.sequence,
		ID:       uuid.NewString(),
		Type:     "rewind",
		Role:     "system",
		Blocks: []map[string]any{{
			"type":           "rewind",
			"status":         result.Status,
			"targetId":       targetID,
			"retainedLeafId": result.RetainedLeafID,
			"removedCount":   len(removedIDs),
			"filesChanged":   filesChanged,
			"failedFiles":    failedFiles,
		}},
		Active:    true,
		Source:    "host",
		Timestamp: time.Now().UTC().Format(time.RFC3339Nano),
	})
}

func (d *webDemo) assertEditableTarget(targetID string) error {
	for _, item := range d.state.Timeline {
		if item.ID == targetID && item.Active && item.Editable {
			return nil
		}
	}
	return &apiError{http.StatusNotFound, "The selected message is not an active user input."}
}

func (d *webDemo) consumeOutput(ctx context.Context, q qoder.QueryHandle) {
	for {
		message, err := q.Next(ctx)
		if err == nil {
			var wire []byte
			wire, err = json.Marshal(message)
			if err == nil {
				var event timelineMessage
				if err = json.Unmarshal(wire, &event); err == nil {
					d.consumeMessage(event)
					continue
				}
			}
		}
		if ctx.Err() != nil {
			return
		}
		if errors.Is(err, io.EOF) {
			err = errors.New("The query has ended.")
		}
		d.mu.Lock()
		d.state.Connected = false
		d.failOperation(err)
		d.mu.Unlock()
		return
	}
}

func (d *webDemo) consumeMessage(message timelineMessage) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if message.Type == "system" && message.Subtype == "init" && message.SessionID != "" {
		d.state.SessionID = &message.SessionID
	}
	if message.Type == "result" && d.state.Phase == "responding" {
		d.state.Busy = false
		d.state.Phase = "idle"
		if message.IsError {
			d.state.Phase = "error"
			detail := strings.Join(message.Errors, "; ")
			if detail == "" {
				detail = "Turn failed"
			}
			d.state.LastError = &detail
		}
	}
	d.addTimelineItem(d.timelineItemFromMessage(message, "cli"))
}

type apiError struct {
	status  int
	message string
}

func (e *apiError) Error() string { return e.message }

func sendJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func readJSON(w http.ResponseWriter, r *http.Request) (json.RawMessage, error) {
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1_000_000))
	if err != nil {
		var limit *http.MaxBytesError
		if errors.As(err, &limit) {
			return nil, &apiError{http.StatusRequestEntityTooLarge, "Request body is too large."}
		}
		return nil, err
	}
	if len(data) == 0 {
		return nil, nil
	}
	var body struct {
		Text json.RawMessage `json:"text"`
	}
	if err := json.Unmarshal(data, &body); err != nil {
		return nil, &apiError{http.StatusBadRequest, "Request body must be a JSON object."}
	}
	return body.Text, nil
}

func (d *webDemo) requireIdle() error {
	if !d.state.Connected {
		return &apiError{http.StatusServiceUnavailable, "The query is disconnected."}
	}
	if d.state.Busy {
		return &apiError{http.StatusConflict, "Wait for the current operation to finish."}
	}
	return nil
}

func validateText(value json.RawMessage) (string, error) {
	var text string
	if len(value) != 0 && json.Unmarshal(value, &text) == nil {
		if text = strings.TrimSpace(text); text != "" {
			return text, nil
		}
	}
	return "", &apiError{http.StatusBadRequest, "Message text is required."}
}

func (d *webDemo) failOperation(err error) {
	d.state.Busy = false
	d.state.Phase = "error"
	message := err.Error()
	d.state.LastError = &message
	d.broadcastState()
}

// -------------------------------------------------------------------------
// TS 适配层: examples/rewind-edit-web-demo/server.mjs  handleApi
// -------------------------------------------------------------------------
// Go 的 ServeMux 按方法和路由分派。写入状态前同时检查空闲和目标，避免并发提交。
func (d *webDemo) stateHandler(w http.ResponseWriter, _ *http.Request) {
	d.mu.Lock()
	payload := d.stateSnapshot()
	d.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(payload)
}

func (d *webDemo) eventsHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	reply := http.NewResponseController(w)
	client := make(chan []byte, 16)
	d.mu.Lock()
	client <- d.stateSnapshot()
	d.sseClients[client] = struct{}{}
	d.mu.Unlock()
	defer func() {
		d.mu.Lock()
		delete(d.sseClients, client)
		d.mu.Unlock()
	}()
	for {
		select {
		case <-r.Context().Done():
			return
		case payload := <-client:
			_ = reply.SetWriteDeadline(time.Now().Add(10 * time.Second))
			if _, err := fmt.Fprintf(w, "event: state\ndata: %s\n\n", payload); err != nil {
				return
			}
			if err := reply.Flush(); err != nil {
				return
			}
			_ = reply.SetWriteDeadline(time.Time{})
		}
	}
}

func (d *webDemo) messagesHandler(w http.ResponseWriter, r *http.Request) error {
	bodyText, err := readJSON(w, r)
	if err != nil {
		return err
	}
	text, err := validateText(bodyText)
	if err != nil {
		return err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := d.requireIdle(); err != nil {
		return err
	}
	id := uuid.NewString()
	d.state.Busy, d.state.Phase, d.state.LastError = true, "responding", nil
	if err := d.addHostMessage(text, id, ""); err != nil {
		d.failOperation(err)
		return err
	}
	sendJSON(w, http.StatusAccepted, map[string]string{"messageId": id})
	return nil
}

func (d *webDemo) beginRewind(targetID, phase string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := d.requireIdle(); err != nil {
		return err
	}
	if err := d.assertEditableTarget(targetID); err != nil {
		return err
	}
	d.state.Busy, d.state.Phase = true, phase
	if phase == "rewinding" {
		d.state.LastError = nil
	}
	d.broadcastState()
	return nil
}

func (d *webDemo) previewHandler(w http.ResponseWriter, r *http.Request) error {
	targetID := r.PathValue("id")
	if err := d.beginRewind(targetID, "previewing"); err != nil {
		return err
	}
	defer func() {
		d.mu.Lock()
		if d.state.Connected {
			d.state.Busy, d.state.Phase = false, "idle"
			d.broadcastState()
		}
		d.mu.Unlock()
	}()
	dryRun := true
	preview, err := d.rewind(r.Context(), targetID, &qoder.RewindOptions{Scope: &d.rewindScope, DryRun: &dryRun})
	if err != nil {
		return err
	}
	sendJSON(w, http.StatusOK, preview)
	return nil
}

func (d *webDemo) editHandler(w http.ResponseWriter, r *http.Request) error {
	targetID := r.PathValue("id")
	bodyText, err := readJSON(w, r)
	if err != nil {
		return err
	}
	editedText, err := validateText(bodyText)
	if err != nil {
		return err
	}
	if err := d.beginRewind(targetID, "rewinding"); err != nil {
		return err
	}
	// 客户端断开后仍完成已开始的回退及重发，以免让会话停在半途。
	result, err := d.rewind(d.sessionCtx, targetID, &qoder.RewindOptions{Scope: &d.rewindScope})
	d.mu.Lock()
	defer d.mu.Unlock()
	if err != nil {
		d.failOperation(err)
		return err
	}
	if result.Status == "success" || result.Status == "partial" {
		d.markRewoundBranch(targetID, result)
	}
	if result.Status != "success" {
		d.state.Busy, d.state.Phase, d.state.LastError = false, "idle", result.Error
		if result.Status == "partial" || !d.state.Connected {
			d.state.Phase = "error"
		}
		d.broadcastState()
		sendJSON(w, http.StatusConflict, map[string]any{"result": result, "submitted": false})
		return nil
	}
	if !d.state.Connected {
		return d.requireIdle()
	}
	newID := uuid.NewString()
	d.state.Phase = "responding"
	if err := d.addHostMessage(editedText, newID, targetID); err != nil {
		d.failOperation(err)
		return err
	}
	sendJSON(w, http.StatusAccepted, map[string]any{
		"result":       result,
		"submitted":    true,
		"newMessageId": newID,
	})
	return nil
}

func (d *webDemo) routes() http.Handler {
	mux := http.NewServeMux()
	api := func(handler func(http.ResponseWriter, *http.Request) error) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if err := handler(w, r); err != nil {
				status := http.StatusInternalServerError
				var failure *apiError
				if errors.As(err, &failure) {
					status = failure.status
				}
				sendJSON(w, status, map[string]string{"error": err.Error()})
			}
		}
	}
	mux.HandleFunc("GET /api/state", d.stateHandler)
	mux.HandleFunc("GET /api/events", d.eventsHandler)
	mux.HandleFunc("POST /api/messages", api(d.messagesHandler))
	mux.HandleFunc("POST /api/messages/{id}/rewind-preview", api(d.previewHandler))
	mux.HandleFunc("POST /api/messages/{id}/edit", api(d.editHandler))
	for _, route := range []string{"/{$}", "/app.js", "/styles.css"} {
		mux.HandleFunc("GET "+route, func(w http.ResponseWriter, r *http.Request) {
			name := r.URL.Path
			if name == "/" {
				name = "/index.html"
			}
			file, err := publicFiles.ReadFile("public" + name)
			if err != nil {
				sendJSON(w, http.StatusNotFound, map[string]string{"error": "Not found"})
				return
			}
			http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(file))
		})
	}
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		sendJSON(w, http.StatusNotFound, map[string]string{"error": "Not found"})
	})
	return mux
}

// -------------------------------------------------------------------------
// TS 适配层: examples/rewind-edit-web-demo/server.mjs  顶层启动与 shutdown
// -------------------------------------------------------------------------
// 进程信号取消 HTTP 连接和 SDK 查询，临时目录在关闭后由创建者清理。
func run(ctx context.Context) error {
	port := 4173
	if value := os.Getenv("QODER_REWIND_WEB_PORT"); value != "" {
		parsed, err := strconv.Atoi(value)
		if err != nil || parsed < 0 || parsed > 65535 {
			return fmt.Errorf("invalid QODER_REWIND_WEB_PORT %q", value)
		}
		port = parsed
	}
	workspace := os.Getenv("QODER_REWIND_WEB_CWD")
	var err error
	if workspace == "" {
		workspace, err = os.MkdirTemp("", "qoder-rewind-web-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(workspace)
		if err := os.WriteFile(filepath.Join(workspace, "demo.txt"), []byte("This file belongs to the rewind web demo.\n"), 0600); err != nil {
			return err
		}
	} else if workspace, err = filepath.Abs(workspace); err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	d := &webDemo{
		state: demoState{
			Workspace: workspace,
			Phase:     "starting",
			Timeline:  []timelineItem{},
		},
		input:       make(pushableInput, 1),
		sseClients:  make(map[chan []byte]struct{}),
		rewindScope: "both",
		sessionCtx:  ctx,
	}
	if os.Getenv("QODER_REWIND_WEB_SCOPE") == "conversation" {
		d.rewindScope = "conversation"
	}
	if sessionID := os.Getenv("QODER_REWIND_WEB_SESSION_ID"); sessionID != "" {
		d.state.SessionID = &sessionID
		view := qoder.SessionMessageView("historical")
		history, err := qoder.GetSessionMessages(ctx, sessionID, &qoder.GetSessionMessagesOptions{Dir: &workspace, View: &view})
		if err != nil {
			return err
		}
		for _, message := range history {
			wire, err := json.Marshal(message)
			if err != nil {
				return err
			}
			var event timelineMessage
			if err := json.Unmarshal(wire, &event); err != nil {
				return err
			}
			d.state.Timeline = append(d.state.Timeline, d.timelineItemFromMessage(event, "history"))
		}
	}
	model := os.Getenv("QODER_REWIND_WEB_MODEL")
	if model == "" {
		model = "lite"
	}
	permissionMode, enableCheckpointing := qoder.PermissionMode("yolo"), true
	maxTurns, controlTimeout := 8, 30_000.0
	options := qoder.Options{
		Auth:                    qoder.QodercliAuth(),
		CWD:                     &workspace,
		Resume:                  d.state.SessionID,
		SettingSources:          []qoder.SettingSourceFromOptions{},
		PermissionMode:          &permissionMode,
		AllowedTools:            []string{"Read", "Write", "Edit", "NotebookEdit"},
		EnableFileCheckpointing: &enableCheckpointing,
		Model:                   &model,
		MaxTurns:                &maxTurns,
		ControlRequestTimeoutMs: &controlTimeout,
	}
	if path := os.Getenv("QODERCLI_PATH"); path != "" {
		options.PathToQoderCLIExecutable = &path
	}
	defer qoder.ShutdownDaemon()
	q, err := qoder.Query(ctx, qoder.QueryParams{Prompt: qoder.StreamPrompt{Messages: d.input}, Options: options})
	if err != nil {
		return err
	}
	defer q.Close()
	if _, err := q.InitializationResult(ctx); err != nil {
		return err
	}
	d.rewind = q.Rewind
	d.state.Connected, d.state.Phase = true, "idle"
	listener, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		return err
	}
	fmt.Printf("Rewind web demo: http://%s\nWorkspace: %s\n", listener.Addr(), workspace)
	if d.state.SessionID != nil {
		fmt.Printf("Session: %s\n", *d.state.SessionID)
	}
	outputDone := make(chan struct{})
	go func() {
		defer close(outputDone)
		d.consumeOutput(ctx, q)
	}()
	defer func() {
		cancel()
		<-outputDone
	}()
	server := &http.Server{
		Handler:           d.routes(),
		ReadHeaderTimeout: 5 * time.Second,
		BaseContext:       func(net.Listener) context.Context { return ctx },
	}
	served := make(chan error, 1)
	go func() { served <- server.Serve(listener) }()
	select {
	case <-ctx.Done():
		shutdown, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		if err := server.Shutdown(shutdown); err != nil {
			_ = server.Close()
			return err
		}
		return nil
	case err := <-served:
		return err
	}
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx); err != nil && !errors.Is(err, context.Canceled) {
		log.Fatal(err)
	}
}
