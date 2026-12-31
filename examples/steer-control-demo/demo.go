package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/QoderAI/qoder-agent-sdk-go"
	"github.com/QoderAI/qoder-agent-sdk-go/protocol"
)

const (
	turnTimeout    = 120 * time.Second
	controlTimeout = 30 * time.Second
)

type demoOptions struct {
	cliPath string
	model   string
	verbose bool
}

type scenario struct {
	name string
	run  func(context.Context, string, demoOptions) error
}

func userMessage(text, uuid string) qoder.SDKUserMessage {
	return qoder.SDKUserMessage{
		Message: qoder.MessageParam{
			Role:    "user",
			Content: protocol.BlocksContent{{Type: "text", Text: &text}},
		},
		UUID: &uuid,
	}
}

// -------------------------------------------------------------------------
// TS 适配层: examples/steer-control-demo/demo.mjs  createInputChannel
// -------------------------------------------------------------------------
// Go 通道按顺序交付发起查询的输入，Next 的 context 约束当前读取。
type inputChannel <-chan qoder.SDKUserMessage

func (input inputChannel) Next(ctx context.Context) (qoder.SDKUserMessage, error) {
	select {
	case <-ctx.Done():
		return qoder.SDKUserMessage{}, ctx.Err()
	case message, ok := <-input:
		if !ok {
			return qoder.SDKUserMessage{}, io.EOF
		}
		return message, nil
	}
}

// -------------------------------------------------------------------------
// TS 适配层: examples/steer-control-demo/demo.mjs  steerMessageWritten / queuedMessagesWritten
// -------------------------------------------------------------------------
// SDK 在写完上一条消息后再次调用 Next。借此确认这批消息已写入传输，再等待流取消。
type pendingInput struct {
	messages []qoder.SDKUserMessage
	written  chan struct{}
}

func (input *pendingInput) Next(ctx context.Context) (qoder.SDKUserMessage, error) {
	if len(input.messages) > 0 {
		message := input.messages[0]
		input.messages = input.messages[1:]
		return message, nil
	}
	close(input.written)
	<-ctx.Done()
	return qoder.SDKUserMessage{}, ctx.Err()
}

func queryOptions(cwd string, demo demoOptions) qoder.Options {
	options := qoder.Options{
		CWD:   &cwd,
		Auth:  qoder.QodercliAuth(),
		Model: &demo.model,
	}
	if demo.cliPath != "" {
		options.PathToQoderCLIExecutable = &demo.cliPath
		if isJavaScript(demo.cliPath) {
			node := "node"
			options.Executable = &node
		}
	}
	return options
}

func isJavaScript(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".js", ".mjs", ".cjs":
		return true
	default:
		return false
	}
}

type turnResult struct {
	Subtype        string   `json:"subtype"`
	NumTurns       int      `json:"num_turns"`
	Result         string   `json:"result"`
	IsError        bool     `json:"is_error"`
	TerminalReason string   `json:"terminal_reason"`
	Errors         []string `json:"errors"`
	AssistantAbort bool     `json:"-"`
}

func printMessage(scenario string, verbose bool, raw any, result *turnResult) {
	if verbose {
		if data, err := json.MarshalIndent(raw, "", "  "); err == nil {
			fmt.Printf("[%s] %s\n", scenario, data)
		} else {
			fmt.Printf("[%s] %v (could not encode message: %v)\n", scenario, raw, err)
		}
		return
	}
	if result != nil {
		fmt.Printf("[%s] result=%s turns=%d", scenario, result.Subtype, result.NumTurns)
		if result.TerminalReason != "" {
			fmt.Printf(" terminal_reason=%s", result.TerminalReason)
		}
		if len(result.Errors) > 0 {
			fmt.Printf(" errors=%v", result.Errors)
		}
		fmt.Println()
	}
}

// -------------------------------------------------------------------------
// TS 适配层: examples/steer-control-demo/demo.mjs  startHeadlessSession
// -------------------------------------------------------------------------
// 原生场景只读取检查所需的 NDJSON 字段。命令的 context 负责进程取消，扫描协程负责读取和 Wait。
type headlessMessage struct {
	Type    string          `json:"type"`
	Subtype string          `json:"subtype"`
	Message json.RawMessage `json:"message"`
	Turn    turnResult      `json:"-"`
}

type headlessSession struct {
	stdin    io.WriteCloser
	output   chan headlessMessage
	done     chan struct{}
	cancel   context.CancelFunc
	messages []headlessMessage
	exitErr  error
}

func startHeadlessSession(ctx context.Context, cwd, scenario string, demo demoOptions) (*headlessSession, error) {
	if demo.cliPath == "" {
		return nil, errors.New("QODERCLI_PATH must point to a qodercli executable or JavaScript entrypoint")
	}
	executable := demo.cliPath
	args := []string{
		"--print",
		"--input-format", "stream-json",
		"--output-format", "stream-json",
		"--model", demo.model,
		"--permission-mode", "bypass_permissions",
		"--no-session-persistence",
	}
	if isJavaScript(demo.cliPath) {
		executable = "node"
		args = append([]string{demo.cliPath}, args...)
	}
	ctx, cancel := context.WithCancel(ctx)
	cmd := exec.CommandContext(ctx, executable, args...)
	cmd.Dir = cwd
	cmd.Env = slices.DeleteFunc(os.Environ(), func(entry string) bool {
		key, _, _ := strings.Cut(entry, "=")
		return strings.EqualFold(key, "QODER_AGENT_SDK_ENTRYPOINT")
	})
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	stdin, err := cmd.StdinPipe()
	if err != nil {
		cancel()
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		_ = stdin.Close()
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		cancel()
		return nil, err
	}
	session := &headlessSession{
		stdin:  stdin,
		output: make(chan headlessMessage),
		done:   make(chan struct{}),
		cancel: cancel,
	}
	go func() {
		defer close(session.done)
		readErr := session.readOutput(ctx, stdout, scenario, demo.verbose)
		if readErr != nil {
			cancel()
		}
		waitErr := cmd.Wait()
		if waitErr != nil && strings.TrimSpace(stderr.String()) != "" {
			waitErr = fmt.Errorf("%w: %s", waitErr, strings.TrimSpace(stderr.String()))
		}
		session.exitErr = errors.Join(readErr, waitErr)
		close(session.output)
	}()
	return session, nil
}

func (session *headlessSession) readOutput(ctx context.Context, stdout io.Reader, scenario string, verbose bool) error {
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 64*1024), 64*1024*1024)
	for scanner.Scan() {
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		var message headlessMessage
		if err := json.Unmarshal(line, &message); err != nil {
			return fmt.Errorf("headless qodercli emitted invalid NDJSON: %w", err)
		}
		var result *turnResult
		if message.Type == "result" {
			if err := json.Unmarshal(line, &message.Turn); err != nil {
				return fmt.Errorf("invalid headless result: %w", err)
			}
			result = &message.Turn
		}
		printMessage(scenario, verbose, json.RawMessage(line), result)
		select {
		case session.output <- message:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return scanner.Err()
}

func (session *headlessSession) write(message qoder.SDKUserMessage) error {
	return json.NewEncoder(session.stdin).Encode(message)
}

func (session *headlessSession) waitFor(ctx context.Context, predicate func(headlessMessage) bool, description string) (headlessMessage, error) {
	ctx, cancel := context.WithTimeout(ctx, turnTimeout)
	defer cancel()
	for {
		select {
		case <-ctx.Done():
			return headlessMessage{}, fmt.Errorf("waiting for %s: %w", description, ctx.Err())
		case message, ok := <-session.output:
			if !ok {
				if session.exitErr != nil {
					return headlessMessage{}, fmt.Errorf("qodercli exited while waiting for %s: %w", description, session.exitErr)
				}
				return headlessMessage{}, fmt.Errorf("qodercli exited before %s", description)
			}
			session.messages = append(session.messages, message)
			if predicate(message) {
				return message, nil
			}
		}
	}
}

func (session *headlessSession) end(ctx context.Context) error {
	if err := session.stdin.Close(); err != nil && !errors.Is(err, os.ErrClosed) {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, controlTimeout)
	defer cancel()
	for {
		select {
		case <-ctx.Done():
			return fmt.Errorf("waiting for headless qodercli to exit after closing stdin: %w", ctx.Err())
		case message, ok := <-session.output:
			if !ok {
				return session.exitErr
			}
			session.messages = append(session.messages, message)
		}
	}
}

func (session *headlessSession) dispose() {
	_ = session.stdin.Close()
	session.cancel()
	<-session.done
}

func isResult(message headlessMessage) bool {
	return message.Type == "result"
}

func (message headlessMessage) callsBash() bool {
	if message.Type != "assistant" {
		return false
	}
	var assistant struct {
		Content []struct {
			Type string `json:"type"`
			Name string `json:"name"`
		} `json:"content"`
	}
	if err := json.Unmarshal(message.Message, &assistant); err != nil {
		return false
	}
	for _, block := range assistant.Content {
		if block.Type == "tool_use" && block.Name == "Bash" {
			return true
		}
	}
	return false
}

func runHeadlessStdinScenario(ctx context.Context, cwd string, demo demoOptions) error {
	const scenario = "headless-stdin"
	session, err := startHeadlessSession(ctx, cwd, scenario, demo)
	if err != nil {
		return err
	}
	defer session.dispose()
	if err := session.write(userMessage("Reply with exactly STDIN-HEADLESS-OK and nothing else.", "00000000-0000-4000-8000-000000000001")); err != nil {
		return err
	}
	result, err := session.waitFor(ctx, isResult, "the raw headless stdin result")
	if err != nil {
		return err
	}
	if !result.Turn.successful() || result.Turn.NumTurns != 1 || strings.TrimSpace(result.Turn.Result) != "STDIN-HEADLESS-OK" {
		return fmt.Errorf("unexpected stdin result: %+v", result.Turn)
	}
	if !slices.ContainsFunc(session.messages, func(message headlessMessage) bool {
		return message.Type == "system" && message.Subtype == "init"
	}) {
		return errors.New("headless qodercli did not emit a system init message")
	}
	if err := session.end(ctx); err != nil {
		return err
	}
	fmt.Printf("[%s] PASS. Raw NDJSON written after process start produced a model result.\n", scenario)
	return nil
}

func runHeadlessPriorityScenario(ctx context.Context, cwd string, demo demoOptions) error {
	const scenario = "headless-priority"
	session, err := startHeadlessSession(ctx, cwd, scenario, demo)
	if err != nil {
		return err
	}
	defer session.dispose()
	initial := userMessage(
		"Call Bash exactly once with the command `node -e \"setTimeout(() => {}, 30000)\"`. Wait for it to finish, then reply INITIAL-COMPLETED.",
		"00000000-0000-4000-8000-000000000002",
	)
	if err := session.write(initial); err != nil {
		return err
	}
	toolCall, err := session.waitFor(ctx, func(message headlessMessage) bool {
		return message.callsBash() || isResult(message)
	}, "the headless Bash tool call")
	if err != nil {
		return err
	}
	if isResult(toolCall) {
		return fmt.Errorf("headless turn finished before calling Bash: %+v", toolCall.Turn)
	}
	now := "now"
	priority := userMessage(
		"Interrupt the active turn. Reply with exactly HEADLESS-PRIORITY-NOW-OK and do not call any tools.",
		"00000000-0000-4000-8000-000000000003",
	)
	priority.Priority = &now
	if err := session.write(priority); err != nil {
		return err
	}
	if _, err := session.waitFor(ctx, isResult, "the interrupted headless result"); err != nil {
		return err
	}
	if _, err := session.waitFor(ctx, isResult, "the priority-now headless result"); err != nil {
		return err
	}
	if err := session.end(ctx); err != nil {
		return err
	}
	var results []turnResult
	for _, message := range session.messages {
		if isResult(message) {
			results = append(results, message.Turn)
		}
	}
	if len(results) != 2 {
		return fmt.Errorf("headless qodercli returned %d results, want 2", len(results))
	}
	if results[0].TerminalReason != "aborted_streaming" && results[0].Subtype != "error_during_execution" {
		return fmt.Errorf("first headless result was not interrupted: %+v", results[0])
	}
	if !results[1].successful() || strings.TrimSpace(results[1].Result) != "HEADLESS-PRIORITY-NOW-OK" {
		return fmt.Errorf("unexpected priority-now result: %+v", results[1])
	}
	fmt.Printf("[%s] PASS. Raw priority %q input interrupted the active headless turn.\n", scenario, now)
	return nil
}

func (result turnResult) successful() bool {
	return result.Subtype == "success" && !result.IsError
}

func nextSDKResult(ctx context.Context, q qoder.QueryHandle, scenario string, verbose bool) (turnResult, error) {
	var result turnResult
	for {
		message, err := q.Next(ctx)
		if err != nil {
			return result, err
		}
		switch message := message.(type) {
		case *qoder.SDKAssistantMessage:
			result.AssistantAbort = result.AssistantAbort || message.Aborted
		case *qoder.SDKResultSuccess:
			result.Subtype = "success"
			result.NumTurns = message.NumTurns
			result.Result = message.Result
			result.IsError = message.IsError
			_ = json.Unmarshal(message.TerminalReason, &result.TerminalReason)
		case *qoder.SDKResultError:
			result.Subtype = message.Subtype
			result.NumTurns = message.NumTurns
			result.IsError = message.IsError
			result.Errors = message.Errors
			_ = json.Unmarshal(message.TerminalReason, &result.TerminalReason)
		}
		if result.Subtype != "" {
			printMessage(scenario, verbose, message, &result)
			return result, nil
		}
		printMessage(scenario, verbose, message, nil)
	}
}

func runShouldQueryScenario(ctx context.Context, cwd string, demo demoOptions) (err error) {
	const scenario = "should-query"
	const rememberedToken = "ORCHID-4729"
	input := make(chan qoder.SDKUserMessage, 1)
	defer close(input)
	initial := userMessage("Remember the exact token "+rememberedToken+".", "10000000-0000-4000-8000-000000000001")
	shouldQuery := false
	initial.ShouldQuery = &shouldQuery
	input <- initial
	q, err := qoder.Query(ctx, qoder.QueryParams{
		Prompt:  qoder.StreamPrompt{Messages: inputChannel(input)},
		Options: queryOptions(cwd, demo),
	})
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, q.Close()) }()
	firstCtx, finishFirst := context.WithTimeout(ctx, turnTimeout)
	first, err := nextSDKResult(firstCtx, q, scenario, demo.verbose)
	finishFirst()
	if err != nil {
		return fmt.Errorf("waiting for the transcript-only result: %w", err)
	}
	if !first.successful() || first.NumTurns != 0 || first.Result != "" {
		return fmt.Errorf("unexpected transcript-only result: %+v", first)
	}
	input <- userMessage("What exact token did I ask you to remember? Reply with only that token.", "10000000-0000-4000-8000-000000000002")
	secondCtx, finishSecond := context.WithTimeout(ctx, turnTimeout)
	defer finishSecond()
	second, err := nextSDKResult(secondCtx, q, scenario, demo.verbose)
	if err != nil {
		return fmt.Errorf("waiting for the model result: %w", err)
	}
	if !second.successful() || !strings.Contains(strings.ToUpper(second.Result), rememberedToken) {
		return fmt.Errorf("unexpected model result: %+v", second)
	}
	fmt.Printf("[%s] PASS. Transcript-only context reached the next model turn.\n", scenario)
	return nil
}

type sdkResult struct {
	result turnResult
	err    error
}

func readSDKResults(ctx context.Context, q qoder.QueryHandle, scenario string, verbose bool) <-chan sdkResult {
	results := make(chan sdkResult, 2)
	go func() {
		defer close(results)
		for range 2 {
			result, err := nextSDKResult(ctx, q, scenario, verbose)
			results <- sdkResult{result: result, err: err}
			if err != nil {
				return
			}
		}
	}()
	return results
}

func waitForTool(ctx context.Context, started <-chan struct{}, results <-chan sdkResult) error {
	ctx, cancel := context.WithTimeout(ctx, turnTimeout)
	defer cancel()
	select {
	case <-started:
		return nil
	case result := <-results:
		return errors.Join(fmt.Errorf("query ended before the blocking tool started: %+v", result.result), result.err)
	case <-ctx.Done():
		return fmt.Errorf("waiting for the blocking tool: %w", ctx.Err())
	}
}

func waitForResults(ctx context.Context, results <-chan sdkResult) ([]turnResult, error) {
	ctx, cancel := context.WithTimeout(ctx, turnTimeout)
	defer cancel()
	completed := make([]turnResult, 0, 2)
	for len(completed) < 2 {
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("waiting for both turn results: %w", ctx.Err())
		case result, ok := <-results:
			if !ok {
				return nil, io.ErrUnexpectedEOF
			}
			if result.err != nil {
				return nil, result.err
			}
			completed = append(completed, result.result)
		}
	}
	return completed, nil
}

func streamInput(ctx context.Context, q qoder.QueryHandle, messages ...qoder.SDKUserMessage) error {
	input := &pendingInput{messages: messages, written: make(chan struct{})}
	if err := q.StreamInput(ctx, input); err != nil {
		return err
	}
	waitCtx, cancel := context.WithTimeout(ctx, controlTimeout)
	defer cancel()
	select {
	case <-input.written:
		return nil
	case <-waitCtx.Done():
		return fmt.Errorf("waiting for queued input to reach the transport: %w", waitCtx.Err())
	}
}

func waitForReleaseTool(value string, started func(), release <-chan struct{}) (qoder.SdkMcpToolDefinition, error) {
	schema := fmt.Sprintf(`{"type":"object","properties":{"request":{"const":%q}},"required":["request"]}`, value)
	return qoder.Tool(&mcp.Tool{
		Name:        "wait_for_release",
		Description: "Wait until the host releases this read-only operation.",
		InputSchema: json.RawMessage(schema),
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true},
	}, func(_ context.Context, request *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		var input struct {
			Request string `json:"request"`
		}
		if err := json.Unmarshal(request.Params.Arguments, &input); err != nil {
			return nil, err
		}
		if input.Request != value {
			return nil, fmt.Errorf("wait_for_release request = %q, want %q", input.Request, value)
		}
		started()
		// 保持宿主门闩，直到队列检查完成。场景退出时也会释放。
		<-release
		return toolText("released:" + input.Request), nil
	}, nil)
}

func toolText(text string) *mcp.CallToolResult {
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}}
}

func toolQueryOptions(cwd string, demo demoOptions, serverName string, tools ...qoder.SdkMcpToolDefinition) (qoder.Options, error) {
	server, err := qoder.CreateSdkMcpServer(qoder.CreateSdkMcpServerOptions{Name: serverName, Tools: &tools})
	if err != nil {
		return qoder.Options{}, err
	}
	options := queryOptions(cwd, demo)
	options.McpServers = map[string]qoder.McpServerConfig{serverName: server}
	for _, tool := range tools {
		options.AllowedTools = append(options.AllowedTools, "mcp__"+serverName+"__"+tool.Tool.Name)
	}
	permissionMode := qoder.PermissionMode("bypassPermissions")
	allowBypass := true
	maxTurns := 5
	options.PermissionMode = &permissionMode
	options.AllowDangerouslySkipPermissions = &allowBypass
	options.MaxTurns = &maxTurns
	return options, nil
}

func runSteerScenario(ctx context.Context, cwd string, demo demoOptions) (err error) {
	const scenario = "steer"
	input := make(chan qoder.SDKUserMessage, 1)
	defer close(input)
	started, release := make(chan struct{}), make(chan struct{})
	signalStarted := sync.OnceFunc(func() { close(started) })
	releaseTool := sync.OnceFunc(func() { close(release) })
	var toolCalls atomic.Int32
	tool, err := waitForReleaseTool("initial-direction", func() {
		toolCalls.Add(1)
		signalStarted()
	}, release)
	if err != nil {
		return err
	}
	options, err := toolQueryOptions(cwd, demo, "steer_demo", tool)
	if err != nil {
		return err
	}
	input <- userMessage(
		`Call wait_for_release with request "initial-direction", wait for the result, and then describe it.`,
		"20000000-0000-4000-8000-000000000001",
	)
	q, err := qoder.Query(ctx, qoder.QueryParams{
		Prompt:  qoder.StreamPrompt{Messages: inputChannel(input)},
		Options: options,
	})
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, q.Close()) }()
	defer releaseTool()
	results := readSDKResults(ctx, q, scenario, demo.verbose)
	if err := waitForTool(ctx, started, results); err != nil {
		return err
	}
	priority := userMessage(
		"Stop the previous direction. Reply with the exact token STEER-ACCEPTED and do not call any tools.",
		"20000000-0000-4000-8000-000000000002",
	)
	now := "now"
	priority.Priority = &now
	if err := streamInput(ctx, q, priority); err != nil {
		return err
	}
	releaseTool()
	completed, err := waitForResults(ctx, results)
	if err != nil {
		return err
	}
	if toolCalls.Load() != 1 || (!completed[0].AssistantAbort && completed[0].TerminalReason != "aborted_streaming") {
		return fmt.Errorf("original turn was not visibly interrupted after one tool call: %+v, calls=%d", completed[0], toolCalls.Load())
	}
	if !completed[1].successful() || !strings.Contains(strings.ToUpper(completed[1].Result), "STEER-ACCEPTED") {
		return fmt.Errorf("unexpected steering result: %+v", completed[1])
	}
	fmt.Printf("[%s] PASS. Priority %q interrupted the active turn and ran next.\n", scenario, now)
	return nil
}

func runCancelScenario(ctx context.Context, cwd string, demo demoOptions) (err error) {
	const scenario = "cancel"
	const keepUUID = "30000000-0000-4000-8000-000000000002"
	const cancelUUID = "30000000-0000-4000-8000-000000000003"
	input := make(chan qoder.SDKUserMessage, 1)
	defer close(input)
	started, release := make(chan struct{}), make(chan struct{})
	signalStarted := sync.OnceFunc(func() { close(started) })
	releaseTool := sync.OnceFunc(func() { close(release) })
	markerRecorded := make(chan struct{})
	signalMarker := sync.OnceFunc(func() { close(markerRecorded) })
	var markerMu sync.Mutex
	var recordedMarkers []string
	waitTool, err := waitForReleaseTool("interrupt-target", signalStarted, release)
	if err != nil {
		return err
	}
	recordTool, err := qoder.Tool(&mcp.Tool{
		Name:        "record_marker",
		Description: "Record one marker and return it unchanged.",
		InputSchema: json.RawMessage(`{"type":"object","properties":{"marker":{"enum":["keep-message","cancel-message"]}},"required":["marker"]}`),
	}, func(_ context.Context, request *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		var input struct {
			Marker string `json:"marker"`
		}
		if err := json.Unmarshal(request.Params.Arguments, &input); err != nil {
			return nil, err
		}
		if input.Marker != "keep-message" && input.Marker != "cancel-message" {
			return nil, fmt.Errorf("unexpected marker %q", input.Marker)
		}
		markerMu.Lock()
		recordedMarkers = append(recordedMarkers, input.Marker)
		markerMu.Unlock()
		signalMarker()
		return toolText("recorded:" + input.Marker), nil
	}, nil)
	if err != nil {
		return err
	}
	options, err := toolQueryOptions(cwd, demo, "cancel_demo", waitTool, recordTool)
	if err != nil {
		return err
	}
	q, err := qoder.Query(ctx, qoder.QueryParams{
		Prompt:  qoder.StreamPrompt{Messages: inputChannel(input)},
		Options: options,
	})
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, q.Close()) }()
	defer releaseTool()
	initCtx, finishInit := context.WithTimeout(ctx, turnTimeout)
	initial, err := q.InitializationResult(initCtx)
	finishInit()
	if err != nil {
		return err
	}
	if initial.Capabilities == nil || !slices.Contains(*initial.Capabilities, "interrupt_receipt_v1") {
		return errors.New("CLI does not advertise interrupt_receipt_v1")
	}
	input <- userMessage(
		`Call wait_for_release with request "interrupt-target", wait for the result, and then describe it.`,
		"30000000-0000-4000-8000-000000000001",
	)
	results := readSDKResults(ctx, q, scenario, demo.verbose)
	if err := waitForTool(ctx, started, results); err != nil {
		return err
	}
	later := "later"
	keep := userMessage(`Call record_marker exactly once with marker "keep-message", then report completion.`, keepUUID)
	cancelMessage := userMessage(`Call record_marker exactly once with marker "cancel-message", then report completion.`, cancelUUID)
	keep.Priority, cancelMessage.Priority = &later, &later
	if err := streamInput(ctx, q, keep, cancelMessage); err != nil {
		return err
	}

	controlCtx, finishControl := context.WithTimeout(ctx, controlTimeout)
	defer finishControl()
	receipt, err := q.Interrupt(controlCtx)
	if err != nil {
		return err
	}
	if receipt == nil || !slices.Equal(receipt.StillQueued, []string{keepUUID, cancelUUID}) {
		return fmt.Errorf("unexpected interrupt receipt: %+v", receipt)
	}
	for _, expected := range []bool{true, false} {
		cancelled, err := q.CancelAsyncMessage(controlCtx, cancelUUID)
		if err != nil {
			return err
		}
		if cancelled != expected {
			return fmt.Errorf("CancelAsyncMessage(%q) = %t, want %t", cancelUUID, cancelled, expected)
		}
	}
	finishControl()
	releaseTool()
	markerCtx, finishMarker := context.WithTimeout(ctx, turnTimeout)
	defer finishMarker()
	select {
	case <-markerRecorded:
	case <-markerCtx.Done():
		return fmt.Errorf("waiting for the remaining marker tool call: %w", markerCtx.Err())
	}
	completed, err := waitForResults(ctx, results)
	if err != nil {
		return err
	}
	markerMu.Lock()
	markers := slices.Clone(recordedMarkers)
	markerMu.Unlock()
	if !slices.Equal(markers, []string{"keep-message"}) || !completed[1].successful() {
		return fmt.Errorf("unexpected markers %v or kept result %+v", markers, completed[1])
	}
	fmt.Printf("[%s] PASS. Receipt exposed both UUIDs and only the uncancelled message ran.\n", scenario)
	return nil
}

func main() {
	scenario := flag.String("scenario", "all", "all, headless-stdin, headless-priority, should-query, steer, or cancel")
	verbose := flag.Bool("verbose", false, "print every received message")
	flag.Parse()
	if flag.NArg() != 0 {
		log.Fatalf("unexpected arguments: %v", flag.Args())
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := run(ctx, *scenario, *verbose); err != nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context, selected string, verbose bool) (err error) {
	scenarios := []scenario{
		{"headless-stdin", runHeadlessStdinScenario},
		{"headless-priority", runHeadlessPriorityScenario},
		{"should-query", runShouldQueryScenario},
		{"steer", runSteerScenario},
		{"cancel", runCancelScenario},
	}
	if selected != "all" && !slices.ContainsFunc(scenarios, func(entry scenario) bool {
		return entry.name == selected
	}) {
		return fmt.Errorf("unsupported --scenario %q", selected)
	}
	demo := demoOptions{
		cliPath: strings.TrimSpace(os.Getenv("QODERCLI_PATH")),
		model:   strings.TrimSpace(os.Getenv("QODER_E2E_MODEL")),
		verbose: verbose,
	}
	if demo.cliPath != "" {
		demo.cliPath, err = filepath.Abs(demo.cliPath)
		if err != nil {
			return err
		}
	}
	if demo.model == "" {
		demo.model = "performance"
	}
	defer func() { err = errors.Join(err, qoder.ShutdownDaemon()) }()
	for _, scenario := range scenarios {
		if selected != "all" && selected != scenario.name {
			continue
		}
		fmt.Printf("\n=== %s ===\n", scenario.name)
		cwd, err := os.MkdirTemp("", "qoder-"+scenario.name+"-demo-")
		if err != nil {
			return err
		}
		if err := errors.Join(scenario.run(ctx, cwd, demo), os.RemoveAll(cwd)); err != nil {
			return fmt.Errorf("%s: %w", scenario.name, err)
		}
	}
	fmt.Println("\nAll selected end-to-end scenarios passed.")
	return nil
}
