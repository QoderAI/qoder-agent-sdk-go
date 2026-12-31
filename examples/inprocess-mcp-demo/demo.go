package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"os"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/QoderAI/qoder-agent-sdk-go"
	"github.com/QoderAI/qoder-agent-sdk-go/protocol"
)

type weatherReport struct {
	TemperatureC int    `json:"temperatureC"`
	Condition    string `json:"condition"`
}

var weather = map[string]weatherReport{
	"beijing":       {TemperatureC: 18, Condition: "clear"},
	"london":        {TemperatureC: 11, Condition: "light rain"},
	"shanghai":      {TemperatureC: 24, Condition: "humid"},
	"san-francisco": {TemperatureC: 15, Condition: "foggy"},
}

func getWeather(_ context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	var args struct {
		City string `json:"city"`
	}
	if err := json.Unmarshal(req.Params.Arguments, &args); err != nil {
		return nil, err
	}
	key := strings.Join(strings.Fields(strings.ToLower(args.City)), "-")
	data, ok := weather[key]
	if !ok {
		return &mcp.CallToolResult{
			IsError: true,
			Content: []mcp.Content{&mcp.TextContent{Text: "未知城市。可选 Beijing、London、Shanghai、San Francisco。"}},
		}, nil
	}
	return jsonResult(struct {
		City string `json:"city"`
		weatherReport
	}{City: key, weatherReport: data})
}

func convertTemperature(_ context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	var args struct {
		Value     *float64 `json:"value"`
		From      string   `json:"from"`
		To        string   `json:"to"`
		Converted float64  `json:"converted"`
	}
	if err := json.Unmarshal(req.Params.Arguments, &args); err != nil {
		return nil, err
	}
	if args.Value == nil || (args.From != "C" && args.From != "F") || (args.To != "C" && args.To != "F") {
		return &mcp.CallToolResult{
			IsError: true,
			Content: []mcp.Content{&mcp.TextContent{Text: "请输入数值温度，单位应为 C 或 F。"}},
		}, nil
	}
	value := *args.Value
	converted := value
	switch {
	case args.From == "C" && args.To == "F":
		converted = value*9/5 + 32
	case args.From == "F" && args.To == "C":
		converted = (value - 32) * 5 / 9
	}
	args.Converted = math.Round(converted*10) / 10
	return jsonResult(args)
}

func jsonResult(value any) (*mcp.CallToolResult, error) {
	encoded, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(encoded)}}}, nil
}

const serverName = "demo_tools"

// -------------------------------------------------------------------------
// TS 适配层: examples/inprocess-mcp-demo/demo.mjs  createSdkMcpServer
// -------------------------------------------------------------------------
// 和根 README 的自定义工具一样通过 mcp.Tool 传入 JSON Schema，处理器解码参数。
func createServer() (qoder.McpSdkServerConfigWithInstance, error) {
	weatherTool, err := qoder.Tool(&mcp.Tool{
		Name:        "get_weather",
		Description: "查询示例城市的模拟天气。",
		InputSchema: map[string]any{
			"type":       "object",
			"properties": map[string]any{"city": map[string]any{"type": "string"}},
			"required":   []string{"city"},
		},
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true},
	}, getWeather, nil)
	if err != nil {
		return qoder.McpSdkServerConfigWithInstance{}, err
	}
	unit := map[string]any{"enum": []string{"C", "F"}}
	// -------------------------------------------------------------------------
	// TS 适配层: examples/inprocess-mcp-demo/demo.mjs  convertTemperature
	// -------------------------------------------------------------------------
	// SDK 的 Schema 校验器把 json.Number 视为字符串，此处由处理器检查数值类型。
	temperatureTool, err := qoder.Tool(&mcp.Tool{
		Name:        "convert_temperature",
		Description: "在摄氏度与华氏度之间换算。",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"value": map[string]any{"description": "需要换算的数值温度"},
				"from":  unit,
				"to":    unit,
			},
			"required": []string{"value", "from", "to"},
		},
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true},
	}, convertTemperature, nil)
	if err != nil {
		return qoder.McpSdkServerConfigWithInstance{}, err
	}
	tools := []qoder.SdkMcpToolDefinition{weatherTool, temperatureTool}
	return qoder.CreateSdkMcpServer(qoder.CreateSdkMcpServerOptions{Name: serverName, Tools: &tools})
}

func main() {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	prompt := strings.Join(os.Args[1:], " ")
	if prompt == "" {
		prompt = "调用天气工具查询上海和旧金山，再把两地气温转换为华氏度，告诉我哪里更暖。"
	}
	if err := run(ctx, prompt); err != nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context, prompt string) (err error) {
	server, err := createServer()
	if err != nil {
		return err
	}
	names := []string{"mcp__" + serverName + "__get_weather", "mcp__" + serverName + "__convert_temperature"}
	defer func() { err = errors.Join(err, qoder.ShutdownDaemon()) }()
	q, err := qoder.Query(ctx, qoder.QueryParams{
		Prompt: qoder.TextPrompt(prompt),
		Options: qoder.Options{
			Auth:         qoder.QodercliAuth(),
			McpServers:   map[string]qoder.McpServerConfig{serverName: server},
			Tools:        qoder.ToolNames(names),
			AllowedTools: names,
		},
	})
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, q.Close()) }()
	for {
		msg, err := q.Next(ctx)
		if errors.Is(err, io.EOF) {
			return errors.New("查询流未返回轮次结果")
		}
		if err != nil {
			return err
		}
		switch msg := msg.(type) {
		case *qoder.SDKAssistantMessage:
			for _, block := range msg.Message.Content {
				if block.Type == "text" && block.Text != nil {
					fmt.Println(*block.Text)
				}
				if block.Type == "tool_use" && block.Name != nil {
					fmt.Println("[tool_use]", *block.Name, string(block.Input))
				}
			}
		case *qoder.SDKUserMessage:
			printToolResults(msg.Message.Content)
		case *qoder.SDKUserMessageReplay:
			printToolResults(msg.Message.Content)
		case *qoder.SDKResultSuccess:
			if msg.IsError {
				return fmt.Errorf("查询失败: %s", msg.Result)
			}
			fmt.Println("[result] success", msg.Result)
			return nil
		case *qoder.SDKResultError:
			return fmt.Errorf("查询失败 (%s): %v", msg.Subtype, msg.Errors)
		}
	}
}

func printToolResults(content protocol.MessageContent) {
	if blocks, ok := content.(protocol.BlocksContent); ok {
		for _, block := range blocks {
			if block.Type == "tool_result" {
				fmt.Println("[tool_result]", string(block.Content))
			}
		}
	}
}
