package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/QoderAI/qoder-agent-sdk-go"
	"github.com/QoderAI/qoder-agent-sdk-go/protocol"
)

const historicalToken = "violet archive 7319"
const currentToolPhrase = "amber current operation"

func userMessage(text string) qoder.SDKUserMessage {
	return qoder.SDKUserMessage{Message: qoder.MessageParam{
		Role:    "user",
		Content: protocol.BlocksContent{{Type: "text", Text: &text}},
	}}
}

// -------------------------------------------------------------------------
// TS 适配层: examples/ask-side-question-demo/demo.mjs  createInputChannel
// -------------------------------------------------------------------------
// Go 通道保留输入顺序。Next 的 context 仅约束当前读取。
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

func localCliOptions() (qoder.Options, error) {
	options := qoder.Options{Auth: qoder.QodercliAuth()}
	cliPath := strings.TrimSpace(os.Getenv("QODERCLI_PATH"))
	if cliPath == "" {
		return options, nil
	}
	cliPath, err := filepath.Abs(cliPath)
	if err != nil {
		return options, err
	}
	options.PathToQoderCLIExecutable = &cliPath
	switch strings.ToLower(filepath.Ext(cliPath)) {
	case ".js", ".mjs", ".cjs":
		node := "node"
		options.Executable = &node
	}
	return options, nil
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := run(ctx); err != nil {
		log.Fatal(err)
	}
}

// -------------------------------------------------------------------------
// TS 适配层: examples/ask-side-question-demo/demo.mjs  holdTool / consumeMainTurn
// -------------------------------------------------------------------------
// ctx 管理整场查询。各阶段使用子 context 约束等待，旁路请求自己的 context 只取消该请求。
func run(ctx context.Context) (err error) {
	options, err := localCliOptions()
	if err != nil {
		return err
	}
	cwd, err := os.MkdirTemp("", "qoder-side-question-demo-")
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, os.RemoveAll(cwd)) }()
	defer func() { err = errors.Join(err, qoder.ShutdownDaemon()) }()
	input := make(chan qoder.SDKUserMessage, 1)
	defer close(input)
	started := make(chan struct{})
	released := make(chan struct{})
	signalStarted := sync.OnceFunc(func() { close(started) })
	releaseTool := sync.OnceFunc(func() { close(released) })

	holdTool, err := qoder.Tool(&mcp.Tool{
		Name:        "hold_then_echo",
		Description: "Wait until the demonstration releases the tool, then echo the phrase.",
		InputSchema: json.RawMessage(`{"type":"object","properties":{"phrase":{"type":"string"}},"required":["phrase"]}`),
	}, func(ctx context.Context, request *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		var input struct {
			Phrase string `json:"phrase"`
		}
		if err := json.Unmarshal(request.Params.Arguments, &input); err != nil {
			return nil, err
		}
		if input.Phrase != currentToolPhrase {
			return nil, fmt.Errorf("hold_then_echo phrase = %q, want %q", input.Phrase, currentToolPhrase)
		}
		signalStarted()
		select {
		case <-released:
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "echo: " + input.Phrase}}}, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}, nil)
	if err != nil {
		return err
	}
	const serverName = "side_question_demo"
	tools := []qoder.SdkMcpToolDefinition{holdTool}
	server, err := qoder.CreateSdkMcpServer(qoder.CreateSdkMcpServerOptions{
		Name:  serverName,
		Tools: &tools,
	})
	if err != nil {
		return err
	}

	model := strings.TrimSpace(os.Getenv("QODER_E2E_MODEL"))
	if model == "" {
		model = "performance"
	}
	permissionMode := qoder.PermissionMode("bypassPermissions")
	allowBypass := true
	options.CWD = &cwd
	options.Model = &model
	options.PermissionMode = &permissionMode
	options.AllowDangerouslySkipPermissions = &allowBypass
	options.McpServers = map[string]qoder.McpServerConfig{serverName: server}
	options.AllowedTools = []string{"mcp__" + serverName + "__hold_then_echo"}
	q, err := qoder.Query(ctx, qoder.QueryParams{
		Prompt:  qoder.StreamPrompt{Messages: inputChannel(input)},
		Options: options,
	})
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, q.Close()) }()
	defer releaseTool()

	firstCtx, finishFirst := context.WithTimeout(ctx, 120*time.Second)
	defer finishFirst()
	initial, err := q.InitializationResult(firstCtx)
	if err != nil {
		return fmt.Errorf("query initialization: %w", err)
	}
	if initial.Capabilities == nil || !slices.Contains(*initial.Capabilities, "side_question_v1") {
		return errors.New("CLI does not advertise side_question_v1")
	}
	side, ok := q.(qoder.QuerySideQuestion)
	if !ok {
		return errors.New("local query does not implement QuerySideQuestion")
	}
	input <- userMessage(fmt.Sprintf("Remember the historical token %q for this session. Reply with acknowledged and do not call any tools.", historicalToken))
	if err := consumeMainTurn(firstCtx, q, nil); err != nil {
		return fmt.Errorf("first main-session turn: %w", err)
	}
	finishFirst()

	input <- userMessage(fmt.Sprintf("Use the hold_then_echo tool with phrase exactly %q, then say done.", currentToolPhrase))
	progress := make(chan struct{}, 1)
	mainTurnDone := make(chan error, 1)
	go func() { mainTurnDone <- consumeMainTurn(ctx, q, progress) }()
	startCtx, finishStart := context.WithTimeout(ctx, 120*time.Second)
	defer finishStart()
	select {
	case <-started:
	case err := <-mainTurnDone:
		return errors.Join(errors.New("second main-session turn finished before the tool started"), err)
	case <-startCtx.Done():
		return fmt.Errorf("waiting for the second main-session tool: %w", startCtx.Err())
	}
	finishStart()
	fmt.Println("First main-session turn completed. Second-turn tool is waiting.")

	requestCtx, finishRequest := context.WithTimeout(ctx, 45*time.Second)
	defer finishRequest()
	history := []qoder.SideQuestionHistoryEntry{{
		Question: "What should a side question do?",
		Response: "Answer without interrupting the main agent turn.",
	}}
	answer, err := side.AskSideQuestion(requestCtx,
		"What exact historical token did I tell you in the first main-session turn?",
		&qoder.AskSideQuestionOptions{History: &history})
	if err != nil {
		return err
	}
	if err := checkAnswer(answer); err != nil {
		return err
	}
	select {
	case <-progress:
	case err := <-mainTurnDone:
		return errors.Join(errors.New("second main-session turn finished before side-question progress"), err)
	case <-requestCtx.Done():
		return fmt.Errorf("waiting for the side-question started event: %w", requestCtx.Err())
	}
	finishRequest()
	select {
	case err := <-mainTurnDone:
		return errors.Join(errors.New("second main-session turn finished before the tool was released"), err)
	default:
	}
	fmt.Printf("Side-question recalled: %s\n", answer.Response)
	fmt.Println("Second main-session turn remained active while the answer returned.")

	releaseTool()
	finishCtx, finishTurn := context.WithTimeout(ctx, 90*time.Second)
	defer finishTurn()
	select {
	case err := <-mainTurnDone:
		if err != nil {
			return fmt.Errorf("second main-session turn: %w", err)
		}
	case <-finishCtx.Done():
		return fmt.Errorf("waiting for the second main-session result: %w", finishCtx.Err())
	}
	fmt.Println("Demo passed. Side question remembered prior main-session context.")
	return nil
}

func consumeMainTurn(ctx context.Context, q qoder.QueryHandle, progress chan<- struct{}) error {
	for {
		message, err := q.Next(ctx)
		if err != nil {
			return err
		}
		switch message := message.(type) {
		case *qoder.SDKControlRequestProgressMessage:
			if message.Status == "started" && progress != nil {
				progress <- struct{}{}
				progress = nil
			}
		case *qoder.SDKResultError:
			return fmt.Errorf("%s: %v", message.Subtype, message.Errors)
		case *qoder.SDKResultSuccess:
			if message.IsError {
				return fmt.Errorf("query failed: %s", message.Result)
			}
			return nil
		}
	}
}

func checkAnswer(answer *qoder.SideQuestionResult) error {
	if answer == nil {
		return errors.New("expected a side-question answer")
	}
	if answer.Synthetic || !strings.Contains(strings.ToLower(answer.Response), historicalToken) {
		return fmt.Errorf("unexpected side-question answer (synthetic=%t): %q", answer.Synthetic, answer.Response)
	}
	return nil
}
