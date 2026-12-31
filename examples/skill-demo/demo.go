package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/QoderAI/qoder-agent-sdk-go"
	"github.com/QoderAI/qoder-agent-sdk-go/protocol"
)

func demoSingleTurn(ctx context.Context, options qoder.Options) error {
	fmt.Println("单轮查询")
	_, err := runPrompt(ctx, qoder.TextPrompt("用一句话介绍自己。"), options)
	return err
}

// -------------------------------------------------------------------------
// TS 适配层: examples/skill-demo/demo.mjs  createChannel
// -------------------------------------------------------------------------
// 沿用根 README 的 chatInput，从通道读取每一轮提示词。
type chatInput <-chan string

func (input chatInput) Next(ctx context.Context) (qoder.SDKUserMessage, error) {
	select {
	case <-ctx.Done():
		return qoder.SDKUserMessage{}, ctx.Err()
	case text, ok := <-input:
		if !ok {
			return qoder.SDKUserMessage{}, io.EOF
		}
		return qoder.SDKUserMessage{Message: qoder.MessageParam{
			Role:    "user",
			Content: protocol.TextContent(text),
		}}, nil
	}
}

func demoMultiTurn(ctx context.Context, options qoder.Options) (err error) {
	fmt.Println("多轮会话")
	input := make(chan string, 1)
	defer close(input)
	q, err := qoder.Query(ctx, qoder.QueryParams{
		Prompt:  qoder.StreamPrompt{Messages: chatInput(input)},
		Options: options,
	})
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, q.Close()) }()
	for _, prompt := range []string{"用一句话说明斐波那契数列。", "列出这个数列的前十项。"} {
		fmt.Println("[user]", prompt)
		input <- prompt
		if _, err := readResult(ctx, q); err != nil {
			return err
		}
	}
	return nil
}

func demoMcp(ctx context.Context, options qoder.Options) error {
	fmt.Println("同进程 MCP 工具")
	tool, err := qoder.Tool(&mcp.Tool{
		Name:        "get_weather",
		Description: "为指定城市返回一条模拟天气。",
		InputSchema: map[string]any{
			"type":       "object",
			"properties": map[string]any{"city": map[string]any{"type": "string"}},
			"required":   []string{"city"},
		},
	}, func(_ context.Context, request *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		var args struct {
			City string `json:"city"`
		}
		if err := json.Unmarshal(request.Params.Arguments, &args); err != nil {
			return nil, err
		}
		return &mcp.CallToolResult{
			Content: []mcp.Content{&mcp.TextContent{Text: args.City + ": 25°C, sunny"}},
		}, nil
	}, nil)
	if err != nil {
		return err
	}
	tools := []qoder.SdkMcpToolDefinition{tool}
	server, err := qoder.CreateSdkMcpServer(qoder.CreateSdkMcpServerOptions{Name: "demo-tools", Tools: &tools})
	if err != nil {
		return err
	}
	options.McpServers = map[string]qoder.McpServerConfig{"demo-tools": server}
	options.AllowedTools = []string{"mcp__demo-tools__get_weather"}
	_, err = runPrompt(ctx, qoder.TextPrompt("使用 get_weather 工具查询北京的模拟天气。"), options)
	return err
}

func demoPermissions(ctx context.Context, options qoder.Options) error {
	fmt.Println("工具权限回调")
	options.Tools = qoder.ToolNames{"Read", "Glob", "Grep", "Bash"}
	options.CanUseTool = func(ctx context.Context, name string, _ map[string]any, opts qoder.CanUseToolOptions) (qoder.PermissionResult, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		switch name {
		case "Read", "Glob", "Grep":
			fmt.Println("允许", name)
			return qoder.AllowPermissionResult{ToolUseID: &opts.ToolUseID}, nil
		default:
			fmt.Println("拒绝", name)
			return qoder.DenyPermissionResult{Message: "该案例只授权读取和搜索。", ToolUseID: &opts.ToolUseID}, nil
		}
	}
	_, err := runPrompt(ctx, qoder.TextPrompt("用文件搜索工具列出当前目录中的 Go 文件。"), options)
	return err
}

func demoResume(ctx context.Context, options qoder.Options) error {
	fmt.Println("恢复会话")
	sessionID, err := runPrompt(ctx, qoder.TextPrompt("请记住本次会话的示例项目名是萤火虫。"), options)
	if err != nil {
		return err
	}
	if sessionID == "" {
		return errors.New("查询结果缺少会话 ID")
	}
	options.Resume = &sessionID
	_, err = runPrompt(ctx, qoder.TextPrompt("刚才的项目名是什么？"), options)
	return err
}

func runPrompt(ctx context.Context, prompt qoder.Prompt, options qoder.Options) (sessionID string, err error) {
	q, err := qoder.Query(ctx, qoder.QueryParams{Prompt: prompt, Options: options})
	if err != nil {
		return "", err
	}
	defer func() { err = errors.Join(err, q.Close()) }()
	return readResult(ctx, q)
}

func readResult(ctx context.Context, q qoder.QueryHandle) (string, error) {
	for {
		msg, err := q.Next(ctx)
		if errors.Is(err, io.EOF) {
			return "", errors.New("查询流未返回轮次结果")
		}
		if err != nil {
			return "", err
		}
		switch msg := msg.(type) {
		case *qoder.SDKAssistantMessage:
			for _, block := range msg.Message.Content {
				if block.Type == "text" && block.Text != nil {
					fmt.Println(*block.Text)
				}
				if block.Type == "tool_use" && block.Name != nil {
					fmt.Println("[tool]", *block.Name)
				}
			}
		case *qoder.SDKResultSuccess:
			if msg.IsError {
				return "", fmt.Errorf("查询失败: %s", msg.Result)
			}
			fmt.Printf("[result] success, turns=%d, cost=%.4f\n", msg.NumTurns, msg.TotalCostUSD)
			return msg.SessionID, nil
		case *qoder.SDKResultError:
			return "", fmt.Errorf("查询失败 (%s): %v", msg.Subtype, msg.Errors)
		}
	}
}

func main() {
	pattern := "all"
	if len(os.Args) > 1 {
		pattern = os.Args[1]
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	if err := run(ctx, pattern); err != nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context, pattern string) (err error) {
	defer func() { err = errors.Join(err, qoder.ShutdownDaemon()) }()
	var auth qoder.AuthOptions = qoder.QodercliAuth()
	if os.Getenv(qoder.DEFAULT_ACCESS_TOKEN_ENV_VAR) != "" {
		auth = qoder.AccessTokenFromEnv(nil)
	}
	maxTurns := 5
	options := qoder.Options{Auth: auth, MaxTurns: &maxTurns}
	demos := []struct {
		name string
		run  func(context.Context, qoder.Options) error
	}{
		{"single", demoSingleTurn},
		{"multi", demoMultiTurn},
		{"mcp", demoMcp},
		{"permissions", demoPermissions},
		{"resume", demoResume},
	}
	for _, demo := range demos {
		if pattern == demo.name {
			return demo.run(ctx, options)
		}
		if pattern == "all" {
			if err := demo.run(ctx, options); err != nil {
				return fmt.Errorf("%s: %w", demo.name, err)
			}
		}
	}
	if pattern != "all" {
		return fmt.Errorf("未知模式 %q，可选 single、multi、mcp、permissions、resume、all", pattern)
	}
	return nil
}
