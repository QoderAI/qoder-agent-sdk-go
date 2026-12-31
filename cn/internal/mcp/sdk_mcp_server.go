package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strings"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/QoderAI/qoder-agent-sdk-go/cn/internal/types"
	"github.com/QoderAI/qoder-agent-sdk-go/cn/protocol"
)

// -------------------------------------------------------------------------
// TS 适配层: src/mcp/sdk-mcp-server.ts  SdkMcpToolDefinition
// -------------------------------------------------------------------------
// SdkMcpToolDefinition 是注册到同进程 MCP 服务器的工具定义。
// Tool 使用官方 SDK 类型承载名称、描述、输入 schema 和注解，替代 Zod 形状与推导类型。ReadOnlyHint
// 供 qodercli 并发调度使用，DestructiveHint 与 OpenWorldHint 提供展示元数据。
// Handler 接收官方 MCP 请求和本次请求的 context。
type SdkMcpToolDefinition struct {
	Tool             *mcp.Tool
	ExposedName      *string                        // ExposedName 是模型看到的名称，要求 AlwaysLoad 为 true。
	AlwaysLoad       *bool                          // AlwaysLoad 使工具在启用延迟加载时仍直接可用。
	PermissionPolicy *types.McpToolPermissionPolicy // PermissionPolicy 可为 always_allow、always_ask 或 always_deny。
	Handler          mcp.ToolHandler
}

// CreateSdkMcpServerOptions 配置同进程的 MCP 服务器。
type CreateSdkMcpServerOptions struct {
	Name     string                  // Name 是服务器的显示名称。
	Version  *string                 // Version 缺省时为 1.0.0。
	Tools    *[]SdkMcpToolDefinition // Tools 在创建时注册，名称在服务器内唯一。
	Deferred *bool                   // Deferred 为 true 时，工具通过 CodeMode 或延迟加载工具发现。
}

// -------------------------------------------------------------------------
// TS 适配层: src/mcp/sdk-mcp-server.ts  createSdkMcpServer
// -------------------------------------------------------------------------
// CreateSdkMcpServer 创建可传入查询 mcpServers 选项的同进程配置。
// 查询负责连接传输。初始工具名和描述必填，重复的初始工具名会返回错误。
func CreateSdkMcpServer(options CreateSdkMcpServerOptions) (types.McpSdkServerConfigWithInstance[*mcp.Server], error) {
	var empty types.McpSdkServerConfigWithInstance[*mcp.Server]
	if strings.TrimSpace(options.Name) == "" {
		return empty, fmt.Errorf("[createSdkMcpServer] Server name must be a non-empty string.")
	}
	version := "1.0.0"
	if options.Version != nil {
		version = *options.Version
	}
	server := mcp.NewServer(&mcp.Implementation{Name: options.Name, Version: version}, &mcp.ServerOptions{
		Capabilities: &mcp.ServerCapabilities{Tools: &mcp.ToolCapabilities{ListChanged: true}},
		// -------------------------------------------------------------------------
		// TS 适配层: src/mcp/sdk-mcp-server.ts  createSdkMcpServer
		// -------------------------------------------------------------------------
		// TS 服务器一次返回完整工具清单。Go SDK 的分页实现会读取 PageSize+1 项。
		PageSize: math.MaxInt - 1,
	})

	var toolPolicies []types.McpServerToolPolicy
	if options.Tools != nil {
		toolOrder := make(map[string]int, len(*options.Tools))
		for _, definition := range *options.Tools {
			tool := definition.Tool
			if tool == nil || strings.TrimSpace(tool.Name) == "" {
				return empty, fmt.Errorf("[createSdkMcpServer] Tool name must be a non-empty string in server %q.", options.Name)
			}
			if tool.Description == "" {
				return empty, fmt.Errorf("[createSdkMcpServer] Tool %q must have a non-empty description string.", tool.Name)
			}
			policy := types.McpServerToolPolicy{
				Name:             tool.Name,
				ExposedName:      definition.ExposedName,
				AlwaysLoad:       definition.AlwaysLoad,
				PermissionPolicy: definition.PermissionPolicy,
			}
			if err := ValidateMcpToolExtension(options.Name, policy); err != nil {
				return empty, err
			}
			if policy.ExposedName != nil || policy.AlwaysLoad != nil || policy.PermissionPolicy != nil {
				toolPolicies = append(toolPolicies, policy)
			}
			if _, duplicate := toolOrder[tool.Name]; duplicate {
				return empty, fmt.Errorf("[createSdkMcpServer] Duplicate tool name %q in server %q. Each tool name must be unique within a server.", tool.Name, options.Name)
			}
			if err := registerTool(server, tool, definition.Handler); err != nil {
				return empty, err
			}
			toolOrder[tool.Name] = len(toolOrder)
		}
		if len(toolOrder) > 0 {
			server.AddReceivingMiddleware(listToolsInRegistrationOrder(toolOrder))
		}
	}

	config := types.McpSdkServerConfigWithInstance[*mcp.Server]{
		McpSdkServerConfig: types.McpSdkServerConfig{McpSdkServerConfig: protocol.McpSdkServerConfig{Name: options.Name}},
		Instance:           server,
	}
	if options.Deferred != nil && *options.Deferred {
		config.Deferred = options.Deferred
	}
	if len(toolPolicies) > 0 {
		config.Tools = &toolPolicies
	}
	return config, nil
}

// -------------------------------------------------------------------------
// TS 适配层: src/mcp/sdk-mcp-server.ts  createSdkMcpServer, McpServer.registerTool
// -------------------------------------------------------------------------
// Go SDK 的低层注册要求工具声明对象 schema，并由调用方负责输入校验。
// 工厂补充 TS 注册路径的输入校验和工具错误转换，返回官方 SDK 的注册错误。
func registerTool(server *mcp.Server, tool *mcp.Tool, handler mcp.ToolHandler) (err error) {
	if handler == nil {
		return fmt.Errorf("MCP tool %q requires a handler", tool.Name)
	}
	wire, err := json.Marshal(tool.InputSchema)
	if err != nil {
		return fmt.Errorf("MCP tool %q input schema: %w", tool.Name, err)
	}
	if tool.InputSchema == nil {
		wire = []byte(`{"type":"object"}`)
	}
	var inputSchema jsonschema.Schema
	if err := json.Unmarshal(wire, &inputSchema); err != nil {
		return fmt.Errorf("MCP tool %q input schema: %w", tool.Name, err)
	}
	if inputSchema.Type != "object" {
		return fmt.Errorf("MCP tool %q input schema must have type object", tool.Name)
	}
	resolved, err := inputSchema.Resolve(nil)
	if err != nil {
		return fmt.Errorf("MCP tool %q input schema: %w", tool.Name, err)
	}
	// 注册时保存与已解析校验规则相同的 schema 快照。
	registeredTool := *tool
	registeredTool.InputSchema = json.RawMessage(wire)
	defer func() {
		if cause := recover(); cause != nil {
			err = fmt.Errorf("MCP tool %q registration: %v", tool.Name, cause)
		}
	}()
	server.AddTool(&registeredTool, func(ctx context.Context, request *mcp.CallToolRequest) (result *mcp.CallToolResult, err error) {
		defer func() {
			if cause := recover(); cause != nil {
				result, err = toolError(fmt.Errorf("%v", cause)), nil
			}
		}()
		arguments := request.Params.Arguments
		if len(arguments) == 0 {
			arguments = json.RawMessage(`{}`)
		}
		decoder := json.NewDecoder(bytes.NewReader(arguments))
		decoder.UseNumber()
		var args map[string]any
		if err := decoder.Decode(&args); err != nil {
			return toolError(err), nil
		}
		if args == nil {
			return toolError(fmt.Errorf("MCP tool %q arguments must be an object", registeredTool.Name)), nil
		}
		// -------------------------------------------------------------------------
		// TS 适配层: src/mcp/sdk-mcp-server.ts  createSdkMcpServer
		// -------------------------------------------------------------------------
		// Go 注册路径显式应用默认值，再执行 JSON schema 校验和工具回调。
		if err := resolved.ApplyDefaults(&args); err != nil {
			return toolError(err), nil
		}
		if err := resolved.Validate(args); err != nil {
			return toolError(err), nil
		}
		normalized, err := json.Marshal(args)
		if err != nil {
			return toolError(err), nil
		}
		params := *request.Params
		params.Arguments = normalized
		parsed := *request
		parsed.Params = &params
		result, err = handler(ctx, &parsed)
		if err != nil {
			return toolError(err), nil
		}
		return result, nil
	})
	return nil
}

func toolError(err error) *mcp.CallToolResult {
	result := new(mcp.CallToolResult)
	result.SetError(err)
	return result
}

// -------------------------------------------------------------------------
// TS 适配层: src/mcp/sdk-mcp-server.ts  createSdkMcpServer, McpServer.registerTool
// -------------------------------------------------------------------------
// Go SDK 按名称排列工具。中间件按传入工厂的顺序交付初始工具，后来通过
// Go SDK 注册的工具沿用 SDK 顺序。
func listToolsInRegistrationOrder(order map[string]int) mcp.Middleware {
	return func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, request mcp.Request) (mcp.Result, error) {
			result, err := next(ctx, method, request)
			list, ok := result.(*mcp.ListToolsResult)
			if method == "tools/list" && err == nil && ok {
				sort.SliceStable(list.Tools, func(i, j int) bool {
					first, firstInitial := order[list.Tools[i].Name]
					second, secondInitial := order[list.Tools[j].Name]
					return firstInitial && (!secondInitial || first < second)
				})
			}
			return result, err
		}
	}
}

// ToolExtras 配置工具的可选运行策略。
type ToolExtras struct {
	ExposedName      *string                        // ExposedName 是模型看到的名称，要求 AlwaysLoad 为 true。
	AlwaysLoad       *bool                          // AlwaysLoad 使工具在启用延迟加载时仍直接可用。
	PermissionPolicy *types.McpToolPermissionPolicy // PermissionPolicy 可为 always_allow、always_ask 或 always_deny。
}

// -------------------------------------------------------------------------
// TS 适配层: src/mcp/sdk-mcp-server.ts  tool, ToolExtras
// -------------------------------------------------------------------------
// Tool 将官方 SDK 的工具和 handler 与 Qoder 的运行策略绑定。原 TS 的名称、描述、
// schema 和注解由 tool 提供。handler 的 context 属于当前 MCP 请求。
func Tool(tool *mcp.Tool, handler mcp.ToolHandler, extras *ToolExtras) (SdkMcpToolDefinition, error) {
	if tool == nil {
		return SdkMcpToolDefinition{}, fmt.Errorf("MCP tool requires a definition")
	}
	if handler == nil {
		return SdkMcpToolDefinition{}, fmt.Errorf("MCP tool %q requires a handler", tool.Name)
	}
	definition := SdkMcpToolDefinition{Tool: tool, Handler: handler}
	if extras != nil {
		definition.ExposedName = extras.ExposedName
		definition.AlwaysLoad = extras.AlwaysLoad
		definition.PermissionPolicy = extras.PermissionPolicy
	}
	return definition, nil
}
