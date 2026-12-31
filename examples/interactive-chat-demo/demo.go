// Run from the repository root:
//
//	go run ./examples/interactive-chat-demo
//	go run ./examples/interactive-chat-demo --auto-approve
//	go run ./examples/interactive-chat-demo --allowed Read,Glob,Grep
//	go run ./examples/interactive-chat-demo --debug
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"github.com/QoderAI/qoder-agent-sdk-go"
	"github.com/QoderAI/qoder-agent-sdk-go/protocol"
)

const (
	dim     = "\x1b[2m"
	bold    = "\x1b[1m"
	reset   = "\x1b[0m"
	cyan    = "\x1b[36m"
	green   = "\x1b[32m"
	yellow  = "\x1b[33m"
	red     = "\x1b[31m"
	magenta = "\x1b[35m"
)

// -------------------------------------------------------------------------
// TS 适配层: examples/interactive-chat-demo/demo.mjs  createMessageChannel
// -------------------------------------------------------------------------
// REPL 每次等到 result 才提交下一轮。带缓冲的通道承接异步迭代器。
type messageChannel chan qoder.SDKUserMessage

func (messages messageChannel) Next(ctx context.Context) (qoder.SDKUserMessage, error) {
	select {
	case <-ctx.Done():
		return qoder.SDKUserMessage{}, ctx.Err()
	case message, ok := <-messages:
		if !ok {
			return qoder.SDKUserMessage{}, io.EOF
		}
		return message, nil
	}
}

func makeUserMessage(text string) qoder.SDKUserMessage {
	return qoder.SDKUserMessage{Message: protocol.MessageParam{
		Role:    "user",
		Content: protocol.BlocksContent{{Type: "text", Text: &text}},
	}}
}

// -------------------------------------------------------------------------
// TS 适配层: examples/interactive-chat-demo/demo.mjs  readline
// -------------------------------------------------------------------------
// 只有一个后台读取者。终端提示按次占用输入，ctx 允许终止等待并清理会话。
type terminal struct {
	lines   chan string
	prompt  chan struct{}
	output  io.Writer
	writeMu sync.Mutex
	readErr error // 关闭 lines 后读取。
}

func newTerminal(ctx context.Context, input io.Reader, output io.Writer) *terminal {
	t := &terminal{
		lines:  make(chan string),
		prompt: make(chan struct{}, 1),
		output: output,
	}
	go func() {
		defer close(t.lines)
		scanner := bufio.NewScanner(input)
		scanner.Buffer(make([]byte, 4096), 1<<20)
		for scanner.Scan() {
			select {
			case <-ctx.Done():
				return
			case t.lines <- scanner.Text():
			}
		}
		t.readErr = scanner.Err()
	}()
	return t
}

func (t *terminal) printf(format string, args ...any) {
	t.writeMu.Lock()
	defer t.writeMu.Unlock()
	fmt.Fprintf(t.output, format, args...)
}

func (t *terminal) question(ctx context.Context, prompt string) (string, error) {
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case t.prompt <- struct{}{}:
	}
	defer func() { <-t.prompt }()
	t.printf("%s", prompt)
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case line, ok := <-t.lines:
		if ok {
			return line, nil
		}
		if t.readErr != nil {
			return "", t.readErr
		}
		return "", io.EOF
	}
}

type toolApproval struct {
	terminal    *terminal
	autoApprove bool
	allowedSet  map[string]bool
}

// -------------------------------------------------------------------------
// TS 适配层: examples/interactive-chat-demo/demo.mjs  canUseTool
// -------------------------------------------------------------------------
// ctx 由 SDK 提供，控制本次授权等待。输入结束时拒绝授权。
func (a toolApproval) canUseTool(ctx context.Context, toolName string, input map[string]any, _ qoder.CanUseToolOptions) (qoder.PermissionResult, error) {
	if toolName == "AskUserQuestion" || toolName == "ask_user" {
		return a.handleAskUserQuestion(ctx, input)
	}
	allow := qoder.AllowPermissionResult{UpdatedInput: &input}
	if a.autoApprove {
		return allow, nil
	}
	if a.allowedSet != nil {
		allowed := a.allowedSet[toolName]
		printToolApproval(a.terminal, toolName, input, allowed)
		if allowed {
			return allow, nil
		}
		return qoder.DenyPermissionResult{Message: fmt.Sprintf("Tool %s is not in the allowed set.", toolName)}, nil
	}
	a.terminal.printf("\n%s%s⚡ Tool approval required%s\n%s  tool:%s  %s\n", yellow, bold, reset, yellow, reset, toolName)
	printToolInput(a.terminal, input)
	answer, err := a.terminal.question(ctx, yellow+"  allow? "+dim+"(y)es / (n)o / (e)dit input"+reset+" ")
	if errors.Is(err, io.EOF) {
		return qoder.DenyPermissionResult{Message: "Input was closed."}, nil
	}
	if err != nil {
		return nil, err
	}
	switch strings.ToLower(strings.TrimSpace(answer)) {
	case "y", "yes", "":
		return allow, nil
	case "e", "edit":
		rawInput, _ := json.Marshal(input)
		a.terminal.printf("%s  current input: %s%s\n", dim, rawInput, reset)
		raw, err := a.terminal.question(ctx, yellow+"  new input (JSON): "+reset)
		if err != nil && !errors.Is(err, io.EOF) {
			return nil, err
		}
		var updated map[string]any
		decoder := json.NewDecoder(strings.NewReader(raw))
		decoder.UseNumber()
		if !json.Valid([]byte(raw)) || decoder.Decode(&updated) != nil || updated == nil {
			a.terminal.printf("%s  invalid JSON, denying.%s\n", red, reset)
			return qoder.DenyPermissionResult{Message: "User provided invalid JSON for edited input."}, nil
		}
		return qoder.AllowPermissionResult{UpdatedInput: &updated}, nil
	default:
		reason, err := a.terminal.question(ctx, yellow+"  reason (optional): "+reset)
		if err != nil && !errors.Is(err, io.EOF) {
			return nil, err
		}
		if reason = strings.TrimSpace(reason); reason == "" {
			reason = fmt.Sprintf("User denied %s.", toolName)
		}
		return qoder.DenyPermissionResult{Message: reason}, nil
	}
}

type questionOption struct {
	Label       string `json:"label"`
	Description string `json:"description"`
}

func (a toolApproval) handleAskUserQuestion(ctx context.Context, input map[string]any) (qoder.PermissionResult, error) {
	rawQuestions, err := json.Marshal(input["questions"])
	if err != nil {
		return nil, err
	}
	var questions []struct {
		Header      string           `json:"header"`
		Question    string           `json:"question"`
		Options     []questionOption `json:"options"`
		MultiSelect bool             `json:"multiSelect"`
	}
	if err := json.Unmarshal(rawQuestions, &questions); err != nil {
		return qoder.DenyPermissionResult{Message: "Invalid question input."}, nil
	}
	answers := make(map[string]string, len(questions))
	for _, q := range questions {
		a.terminal.printf("\n%s%s❓ %s%s  %s\n", magenta, bold, q.Header, reset, q.Question)
		for i, option := range q.Options {
			description := ""
			if option.Description != "" {
				description = dim + " — " + option.Description + reset
			}
			a.terminal.printf("%s  %d.%s %s%s%s%s\n", dim, i+1, reset, bold, option.Label, reset, description)
		}
		hint := "Enter a number, or type a custom answer"
		if q.MultiSelect {
			hint = "Enter numbers separated by commas, or type a custom answer"
		}
		a.terminal.printf("%s  %s%s\n", dim, hint, reset)
		raw, err := a.terminal.question(ctx, magenta+"  ❯ "+reset)
		if errors.Is(err, io.EOF) {
			return qoder.DenyPermissionResult{Message: "Input was closed."}, nil
		}
		if err != nil {
			return nil, err
		}
		answers[q.Question] = parseUserChoice(strings.TrimSpace(raw), q.Options)
	}
	if questions == nil {
		rawQuestions = json.RawMessage(`[]`)
	}
	updated := map[string]any{"questions": json.RawMessage(rawQuestions), "answers": answers}
	return qoder.AllowPermissionResult{UpdatedInput: &updated}, nil
}

// -------------------------------------------------------------------------
// TS 适配层: examples/interactive-chat-demo/demo.mjs  startQuery, waitForTurnEnd, signalTurnEnd
// -------------------------------------------------------------------------
// 每次 /clear 创建独立查询和输出任务，result 通过缓冲通道通知 REPL。
type chatQuery interface {
	Next(context.Context) (qoder.SDKMessage, error)
	Close() error
}

type chatSession struct {
	input   messageChannel
	query   chatQuery
	cancel  context.CancelFunc
	turnEnd chan struct{}
	done    chan struct{}
	err     error // 关闭 done 后读取。

	sessionMu sync.Mutex
	sessionID string
}

func startQuery(ctx context.Context, cwd string, approval toolApproval, debug io.Writer,
	openQuery func(context.Context, qoder.QueryParams) (chatQuery, error),
) (*chatSession, error) {
	ctx, cancel := context.WithCancel(ctx)
	input := make(messageChannel, 1)
	partial, mode := true, qoder.PermissionMode("default")
	options := qoder.Options{
		Auth:                   qoder.QodercliAuth(),
		CWD:                    &cwd,
		PermissionMode:         &mode,
		IncludePartialMessages: &partial,
		CanUseTool:             approval.canUseTool,
	}
	if model := os.Getenv("QODER_MODEL"); model != "" {
		options.Model = &model
	}
	if path := os.Getenv("QODERCLI_PATH"); path != "" {
		options.PathToQoderCLIExecutable = &path
	}
	query, err := openQuery(ctx, qoder.QueryParams{Prompt: qoder.StreamPrompt{Messages: input}, Options: options})
	if err != nil {
		cancel()
		return nil, err
	}
	session := &chatSession{
		input:   input,
		query:   query,
		cancel:  cancel,
		turnEnd: make(chan struct{}, 1),
		done:    make(chan struct{}),
	}
	go func() {
		defer close(session.done)
		session.err = session.consumeOutput(ctx, approval.terminal, debug)
		if session.err != nil && ctx.Err() == nil {
			approval.terminal.printf("\n%serror: %s%s\n", red, session.err, reset)
		}
	}()
	return session, nil
}

func (s *chatSession) close() error {
	close(s.input)
	s.cancel()
	err := s.query.Close()
	<-s.done
	return err
}

func (s *chatSession) waitForTurnEnd(ctx context.Context) error {
	select {
	case <-s.turnEnd:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-s.done:
		select {
		case <-s.turnEnd:
			return nil
		default:
			return s.err
		}
	}
}

type subagentScope struct {
	description string
	taskID      string
}

type outputState struct {
	terminal        *terminal
	currentToolName string
	inThinking      bool
	afterToolResult bool
	subagentScopes  map[string]subagentScope
	childThinking   map[string]bool
}

// -------------------------------------------------------------------------
// TS 适配层: examples/interactive-chat-demo/demo.mjs  consumeOutput
// -------------------------------------------------------------------------
// Go 按公开 SDK 消息的具体类型分派。rate_limit_event 未由 Go SDK 交付。
func (s *chatSession) consumeOutput(ctx context.Context, t *terminal, debug io.Writer) error {
	out := outputState{
		terminal:       t,
		subagentScopes: make(map[string]subagentScope),
		childThinking:  make(map[string]bool),
	}
	for {
		msg, err := s.query.Next(ctx)
		if errors.Is(err, io.EOF) {
			return errors.New("query stream ended")
		}
		if err != nil {
			return err
		}
		if debug != nil {
			if err := json.NewEncoder(debug).Encode(msg); err != nil {
				return fmt.Errorf("write debug log: %w", err)
			}
		}
		switch msg := msg.(type) {
		case *qoder.SDKSystemInitMessage:
			s.sessionMu.Lock()
			s.sessionID = msg.SessionID
			s.sessionMu.Unlock()
			t.printf("%ssession: %s  model: %s  tools: %d%s\n", dim, msg.SessionID, msg.Model, len(msg.Tools), reset)
		case *qoder.SDKTaskStartedMessage:
			out.registerTaskScope(msg)
			t.printf("%s  ↳ task_started%s %s%s%s\n", magenta, reset, dim, out.formatTaskStarted(msg), reset)
		case *qoder.SDKTaskUpdatedMessage:
			t.printf("%s  ↳ task_updated%s %s%s%s\n", magenta, reset, dim, out.formatTaskUpdated(msg), reset)
		case *qoder.SDKTaskProgressMessage:
			t.printf("%s  ↳ task_progress%s %s%s%s\n", magenta, reset, dim, out.formatTaskProgress(msg), reset)
		case *qoder.SDKTaskNotificationMessage:
			t.printf("%s  ↳ task_notification%s %s%s%s\n", magenta, reset, dim, out.formatTaskNotification(msg), reset)
		case *qoder.SDKPartialAssistantMessage:
			if err := out.streamEvent(msg); err != nil {
				return err
			}
		case *qoder.SDKToolProgressMessage:
			if parent := optionalString(msg.ParentToolUseID); parent != "" {
				t.printf("%s  ↳ child_tool_progress%s %sscope=%s tool=%s elapsed=%.1fs%s\n", cyan, reset, dim, out.scopeDetails(parent), msg.ToolName, msg.ElapsedTimeSeconds, reset)
			} else {
				t.printf("\r%s  ⏳ %s (%.1fs)%s", dim, msg.ToolName, msg.ElapsedTimeSeconds, reset)
			}
		case *qoder.SDKAssistantMessage:
			out.assistant(msg)
		case *qoder.SDKUserMessage:
			if err := out.userMessage(*msg, false); err != nil {
				return err
			}
		case *qoder.SDKUserMessageReplay:
			if err := out.userMessage(msg.SDKUserMessage, true); err != nil {
				return err
			}
		case *qoder.SDKResultSuccess:
			t.printf("\n%s[success · turns=%d · cost=$%.4f]%s\n", dim, msg.NumTurns, msg.TotalCostUSD, reset)
			s.signalTurnEnd()
		case *qoder.SDKResultError:
			t.printf("\n%s[%s · turns=%d · cost=$%.4f]%s\n", dim, msg.Subtype, msg.NumTurns, msg.TotalCostUSD, reset)
			s.signalTurnEnd()
		}
	}
}

func (s *chatSession) signalTurnEnd() {
	select {
	case s.turnEnd <- struct{}{}:
	default:
	}
}

func (o *outputState) streamEvent(msg *qoder.SDKPartialAssistantMessage) error {
	event := msg.Event
	var delta struct {
		Type        string `json:"type"`
		Thinking    string `json:"thinking"`
		Text        string `json:"text"`
		PartialJSON string `json:"partial_json"`
		StopReason  string `json:"stop_reason"`
	}
	if len(event.Delta) != 0 {
		if err := json.Unmarshal(event.Delta, &delta); err != nil {
			return err
		}
	}
	blockType, toolName := "unknown", ""
	if event.ContentBlock != nil {
		blockType, toolName = event.ContentBlock.Type, optionalString(event.ContentBlock.Name)
	}
	t := o.terminal
	if parent := optionalString(msg.ParentToolUseID); parent != "" {
		scope := o.scopeDetails(parent)
		switch {
		case event.Type == "content_block_start" && blockType == "thinking", delta.Type == "thinking_delta" && !o.childThinking[parent]:
			o.childThinking[parent] = true
			t.printf("%s  ↳ child_thinking%s %sscope=%s 💭 ", cyan, reset, dim, scope)
		case event.Type == "content_block_stop" && o.childThinking[parent]:
			delete(o.childThinking, parent)
			t.printf("%s\n", reset)
		case event.Type == "content_block_start" && blockType == "tool_use":
			t.printf("%s  ↳ child_stream%s %sscope=%s block=tool_use name=%s%s\n", cyan, reset, dim, scope, toolName, reset)
		case event.Type == "content_block_start":
			t.printf("%s  ↳ child_stream%s %sscope=%s block=%s%s\n", cyan, reset, dim, scope, blockType, reset)
		case event.Type == "message_delta" && delta.StopReason == "tool_use":
			t.printf("%s  ↳ child_stream%s %sscope=%s stop_reason=tool_use%s\n", cyan, reset, dim, scope, reset)
		}
		if delta.Type == "thinking_delta" {
			t.printf("%s%s%s", dim, delta.Thinking, reset)
		}
		return nil
	}
	switch event.Type {
	case "content_block_start":
		switch blockType {
		case "thinking":
			o.inThinking = true
			t.printf("%s💭 ", dim)
		case "tool_use":
			o.currentToolName = toolName
			t.printf("\n%s%s🔧 %s%s%s(", cyan, bold, toolName, reset, dim)
		}
	case "content_block_delta":
		switch delta.Type {
		case "thinking_delta":
			t.printf("%s%s%s", dim, delta.Thinking, reset)
		case "text_delta":
			if o.afterToolResult {
				t.printf("\n")
				o.afterToolResult = false
			}
			t.printf("%s", delta.Text)
		case "input_json_delta":
			t.printf("%s%s%s", dim, delta.PartialJSON, reset)
		}
	case "content_block_stop":
		if o.inThinking {
			t.printf("%s\n", reset)
			o.inThinking = false
		} else if o.currentToolName != "" {
			t.printf("%s)%s\n", dim, reset)
			o.currentToolName = ""
		}
	case "message_delta":
		if delta.StopReason == "tool_use" {
			t.printf("%s  ⏳ executing...%s\n", dim, reset)
		}
	}
	return nil
}

func (o *outputState) assistant(msg *qoder.SDKAssistantMessage) {
	var tools, texts []string
	for _, block := range msg.Message.Content {
		switch block.Type {
		case "tool_use":
			name := optionalString(block.Name)
			tools = append(tools, name)
			if name == "Agent" || name == "Task" {
				id := optionalString(block.ID)
				scope := o.subagentScopes[id]
				var input struct {
					Description *string `json:"description"`
				}
				if json.Unmarshal(block.Input, &input) == nil && input.Description != nil {
					scope.description = *input.Description
				}
				o.subagentScopes[id] = scope
			}
		case "text":
			texts = append(texts, optionalString(block.Text))
		}
	}
	if parent := optionalString(msg.ParentToolUseID); parent != "" {
		summary := "scope=" + o.scopeDetails(parent)
		if len(tools) != 0 {
			summary += " tools=" + strings.Join(tools, ", ")
		}
		if text := strings.Join(texts, " "); text != "" {
			summary += " text=" + truncate(text, 140)
		}
		o.terminal.printf("%s  ↳ child_assistant%s %s%s%s\n", cyan, reset, dim, summary, reset)
	} else if len(tools) != 0 {
		o.terminal.printf("%s  → %s%s\n", dim, strings.Join(tools, ", "), reset)
	}
}

func (o *outputState) userMessage(msg qoder.SDKUserMessage, replay bool) error {
	var results []protocol.ContentBlock
	if blocks, ok := msg.Message.Content.(protocol.BlocksContent); ok {
		for _, block := range blocks {
			if block.Type == "tool_result" {
				results = append(results, block)
			}
		}
	}
	parent := optionalString(msg.ParentToolUseID)
	if len(results) == 0 {
		if replay {
			return nil
		}
		content, _ := json.Marshal(msg.Message.Content)
		if parent != "" {
			o.terminal.printf("%s  ↳ child_user%s %sscope=%s text=%s%s\n", cyan, reset, dim, o.scopeDetails(parent), truncate(flattenContent(content), 140), reset)
			return nil
		}
		return fmt.Errorf("unexpected top-level live user message in SDK stream: %s", truncate(string(content), 120))
	}
	for _, result := range results {
		text := flattenContent(result.Content)
		if parent != "" {
			o.terminal.printf("%s  ↳ child_tool_result%s %sscope=%s text=%s%s\n", green, reset, dim, o.scopeDetails(parent), truncate(text, 140), reset)
		} else {
			o.terminal.printf("%s  ✅ result%s %s%s%s\n", green, reset, dim, truncate(text, 150), reset)
		}
	}
	o.afterToolResult = true
	return nil
}

func runChat(ctx context.Context, cwd string, approval toolApproval, allowed, debugPath string, debug io.Writer,
	openQuery func(context.Context, qoder.QueryParams) (chatQuery, error),
) error {
	t := approval.terminal
	t.printf("%sQoder Interactive Chat%s  %s(qoder-agent-sdk)%s\n", bold, reset, dim, reset)
	t.printf("%sFeatures: multi-turn · streaming · thinking · tool calls · authorization%s\n", dim, reset)
	t.printf("%sCommands: /exit  /session  /clear%s\n", dim, reset)
	if approval.autoApprove {
		t.printf("%sMode: auto-approve all tools%s\n", dim, reset)
	}
	if allowed != "" {
		t.printf("%sMode: auto-approve %s%s\n", dim, allowed, reset)
	}
	if debugPath != "" {
		t.printf("%sDebug log: %s%s\n", dim, debugPath, reset)
	}
	t.printf("\n")
	session, err := startQuery(ctx, cwd, approval, debug, openQuery)
	if err != nil {
		return err
	}
	defer func() {
		if session != nil {
			_ = session.close()
		}
		t.printf("%sbye%s\n", dim, reset)
	}()
	for {
		line, err := t.question(ctx, green+bold+"you ❯"+reset+" ")
		if errors.Is(err, io.EOF) || errors.Is(err, context.Canceled) {
			return nil
		}
		if err != nil {
			return err
		}
		line = strings.TrimSpace(line)
		switch line {
		case "":
			continue
		case "/exit", "/quit":
			return nil
		case "/session":
			session.sessionMu.Lock()
			id := session.sessionID
			session.sessionMu.Unlock()
			if id == "" {
				t.printf("no session yet\n")
			} else {
				t.printf("session: %s\n", id)
			}
		case "/clear":
			_ = session.close()
			session, err = startQuery(ctx, cwd, approval, debug, openQuery)
			if err != nil {
				return err
			}
			t.printf("%ssession cleared — next message starts fresh%s\n", dim, reset)
		default:
			t.printf("\n")
			select {
			case <-ctx.Done():
				return nil
			case <-session.done:
				t.printf("%squery closed — use /clear to start over%s\n", dim, reset)
				continue
			case session.input <- makeUserMessage(line):
			}
			if err := session.waitForTurnEnd(ctx); errors.Is(err, context.Canceled) {
				return nil
			}
		}
	}
}

func printToolApproval(t *terminal, name string, input map[string]any, allowed bool) {
	icon := red + "✗" + reset
	if allowed {
		icon = green + "✓" + reset
	}
	data, _ := json.Marshal(input)
	t.printf("  %s %s %s%s%s\n", icon, name, dim, truncate(string(data), 80), reset)
}

func printToolInput(t *terminal, input map[string]any) {
	for key, value := range input {
		if text, ok := value.(string); ok {
			t.printf("%s  %s: %s%s\n", dim, key, truncate(text, 100), reset)
		} else {
			data, _ := json.Marshal(value)
			t.printf("%s  %s: %s%s\n", dim, key, data, reset)
		}
	}
}

func shortID(id string) string {
	if id == "" {
		return "?"
	}
	return id[:min(8, len(id))]
}

func (o *outputState) scopeDetails(id string) string {
	if id == "" {
		return ""
	}
	scope := o.subagentScopes[id]
	text := shortID(id)
	if scope.taskID != "" {
		text += " task=" + shortID(scope.taskID)
	}
	if scope.description != "" {
		text += " " + truncate(scope.description, 60)
	}
	return text
}

func (o *outputState) registerTaskScope(msg *qoder.SDKTaskStartedMessage) {
	if id := optionalString(msg.ToolUseID); id != "" {
		o.subagentScopes[id] = subagentScope{description: msg.Description, taskID: msg.TaskID}
	}
}

func (o *outputState) formatTaskStarted(msg *qoder.SDKTaskStartedMessage) string {
	text := truncate(msg.Description, 100)
	if taskType := optionalString(msg.TaskType); taskType != "" {
		text += " type=" + taskType
	}
	if msg.TaskID != "" {
		text += " task=" + shortID(msg.TaskID)
	}
	return text + o.scopeSuffix(optionalString(msg.ToolUseID))
}

func (o *outputState) formatTaskUpdated(msg *qoder.SDKTaskUpdatedMessage) string {
	status := optionalString(msg.Patch.Status)
	if status == "" {
		status = "?"
	}
	text := "task=" + shortID(msg.TaskID) + " status=" + status
	if description := optionalString(msg.Patch.Description); description != "" {
		text += " desc=" + truncate(description, 80)
	}
	for id, scope := range o.subagentScopes {
		if scope.taskID == msg.TaskID {
			return text + o.scopeSuffix(id)
		}
	}
	return text
}

func (o *outputState) formatTaskProgress(msg *qoder.SDKTaskProgressMessage) string {
	tokens, toolUses, duration := "?", "?", "?"
	if msg.Usage != nil {
		if msg.Usage.TotalTokens != nil {
			tokens = strconv.Itoa(*msg.Usage.TotalTokens)
		}
		toolUses, duration = strconv.Itoa(msg.Usage.ToolUses), strconv.FormatInt(msg.Usage.DurationMS, 10)
	}
	text := fmt.Sprintf("task=%s tokens=%s tool_uses=%s duration_ms=%s", shortID(msg.TaskID), tokens, toolUses, duration)
	if lastTool := optionalString(msg.LastToolName); lastTool != "" {
		text += " last_tool=" + lastTool
	}
	if summary := optionalString(msg.Summary); summary != "" {
		text += " summary=" + truncate(summary, 80)
	}
	return text + o.scopeSuffix(optionalString(msg.ToolUseID))
}

func (o *outputState) formatTaskNotification(msg *qoder.SDKTaskNotificationMessage) string {
	return fmt.Sprintf("task=%s status=%s summary=%s%s", shortID(msg.TaskID), msg.Status, truncate(msg.Summary, 80), o.scopeSuffix(optionalString(msg.ToolUseID)))
}

func (o *outputState) scopeSuffix(id string) string {
	if id == "" {
		return ""
	}
	return " scope=" + o.scopeDetails(id)
}

func flattenContent(content json.RawMessage) string {
	var text string
	if json.Unmarshal(content, &text) == nil && len(content) != 0 && content[0] == '"' {
		return text
	}
	var blocks []protocol.ContentBlock
	if json.Unmarshal(content, &blocks) != nil || blocks == nil {
		return string(content)
	}
	var texts []string
	for _, block := range blocks {
		if block.Type == "text" && block.Text != nil {
			texts = append(texts, *block.Text)
		}
	}
	return strings.Join(texts, " ")
}

func truncate(text string, max int) string {
	line := strings.TrimSpace(strings.ReplaceAll(text, "\n", "↵ "))
	characters := []rune(line)
	if len(characters) > max {
		return string(characters[:max]) + "…"
	}
	return line
}

func optionalString(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

// parseUserChoice accepts a number, comma-separated numbers, label prefixes, and free text.
func parseUserChoice(raw string, options []questionOption) string {
	if raw == "" && len(options) > 0 {
		return options[0].Label
	}
	var labels []string
	for _, part := range strings.Split(raw, ",") {
		number, err := strconv.Atoi(strings.TrimSpace(part))
		if err != nil || number < 1 || number > len(options) {
			labels = nil
			break
		}
		labels = append(labels, options[number-1].Label)
	}
	if len(labels) != 0 {
		return strings.Join(labels, ", ")
	}
	for _, option := range options {
		if strings.HasPrefix(strings.ToLower(option.Label), strings.ToLower(raw)) {
			labels = append(labels, option.Label)
		}
	}
	if len(labels) == 1 {
		return labels[0]
	}
	return raw
}

func run(ctx context.Context, args []string, input io.Reader, output io.Writer) error {
	flags := flag.NewFlagSet("interactive-chat-demo", flag.ContinueOnError)
	flags.SetOutput(output)
	autoApprove := flags.Bool("auto-approve", false, "approve tool requests automatically")
	allowed := flags.String("allowed", "", "comma-separated list of approved tools")
	debug := flags.Bool("debug", false, "write SDK messages to a temporary NDJSON file")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return fmt.Errorf("unexpected arguments: %s", strings.Join(flags.Args(), " "))
	}
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}
	var debugWriter io.Writer
	var debugPath string
	if *debug {
		debugDir := filepath.Join(os.TempDir(), "qoder-agent-sdk-debug")
		if err := os.MkdirAll(debugDir, 0700); err != nil {
			return err
		}
		file, err := os.CreateTemp(debugDir, "chat-*.ndjson")
		if err != nil {
			return err
		}
		defer file.Close()
		debugWriter, debugPath = file, file.Name()
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	approval := toolApproval{terminal: newTerminal(ctx, input, output), autoApprove: *autoApprove}
	if *allowed != "" {
		approval.allowedSet = make(map[string]bool)
		for _, name := range strings.Split(*allowed, ",") {
			approval.allowedSet[strings.TrimSpace(name)] = true
		}
	}
	defer qoder.ShutdownDaemon()
	return runChat(ctx, cwd, approval, *allowed, debugPath, debugWriter, func(ctx context.Context, params qoder.QueryParams) (chatQuery, error) {
		return qoder.Query(ctx, params)
	})
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := run(ctx, os.Args[1:], os.Stdin, os.Stdout); err != nil && !errors.Is(err, flag.ErrHelp) && !errors.Is(err, context.Canceled) {
		fmt.Fprintf(os.Stderr, "%serror: %s%s\n", red, err, reset)
		os.Exit(1)
	}
}
