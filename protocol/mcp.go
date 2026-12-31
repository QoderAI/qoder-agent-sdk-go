// Copyright 2026 Google LLC
// SPDX-License-Identifier: Apache-2.0

package protocol

import (
	"context"
	"encoding/json"
	"fmt"
)

// -------------------------------------------------------------------------
// TS 适配层: src/protocol/mcp.ts  McpStdioServerConfig, McpSSEServerConfig, McpHttpServerConfig, McpSdkServerConfig
// -------------------------------------------------------------------------
// 每种配置的 Type 字段只能序列化为对应的传输名称。stdio 允许省略 Type。
type McpStdioType struct{}
type McpSSEType struct{}
type McpHttpType struct{}
type McpSdkType struct{}

func (McpStdioType) MarshalJSON() ([]byte, error) { return []byte(`"stdio"`), nil }
func (McpSSEType) MarshalJSON() ([]byte, error)   { return []byte(`"sse"`), nil }
func (McpHttpType) MarshalJSON() ([]byte, error)  { return []byte(`"http"`), nil }
func (McpSdkType) MarshalJSON() ([]byte, error)   { return []byte(`"sdk"`), nil }

func (*McpStdioType) UnmarshalJSON(data []byte) error { return validateMcpConfigType(data, "stdio") }
func (*McpSSEType) UnmarshalJSON(data []byte) error   { return validateMcpConfigType(data, "sse") }
func (*McpHttpType) UnmarshalJSON(data []byte) error  { return validateMcpConfigType(data, "http") }
func (*McpSdkType) UnmarshalJSON(data []byte) error   { return validateMcpConfigType(data, "sdk") }

func validateMcpConfigType(data []byte, expected string) error {
	var value string
	if err := json.Unmarshal(data, &value); err != nil {
		return err
	}
	if value != expected {
		return fmt.Errorf("MCP transport type must be %q, got %q", expected, value)
	}
	return nil
}

type McpStdioServerConfig struct {
	Type            *McpStdioType      `json:"type,omitempty"`
	Command         string             `json:"command"`
	Args            *[]string          `json:"args,omitempty"`
	Env             *map[string]string `json:"env,omitempty"`
	Timeout         *float64           `json:"timeout,omitempty"`         // Timeout 是工具调用的毫秒上限。小于 1000 时回退至 MCP_TOOL_TIMEOUT 或默认值。
	ProtocolVersion *string            `json:"protocolVersion,omitempty"` // ProtocolVersion 可固定 MCP 握手版本。省略时沿用传输的默认协商策略。
	Deferred        *bool              `json:"deferred,omitempty"`        // Deferred 使服务器工具通过按需发现使用。
}

type McpSSEServerConfig struct {
	Type            McpSSEType         `json:"type"`
	URL             string             `json:"url"`
	Headers         *map[string]string `json:"headers,omitempty"`
	Timeout         *float64           `json:"timeout,omitempty"`         // Timeout 是工具调用的毫秒上限。小于 1000 时回退至 MCP_TOOL_TIMEOUT 或默认值。
	ProtocolVersion *string            `json:"protocolVersion,omitempty"` // ProtocolVersion 可固定 MCP 握手版本。SSE 默认使用旧版握手。
	Deferred        *bool              `json:"deferred,omitempty"`        // Deferred 使服务器工具通过按需发现使用。
}

type McpHttpServerConfig struct {
	Type            McpHttpType        `json:"type"`
	URL             string             `json:"url"`
	Headers         *map[string]string `json:"headers,omitempty"`
	Timeout         *float64           `json:"timeout,omitempty"`         // Timeout 是工具调用的毫秒上限。小于 1000 时回退至 MCP_TOOL_TIMEOUT 或默认值。
	ProtocolVersion *string            `json:"protocolVersion,omitempty"` // ProtocolVersion 可固定 MCP 握手版本。HTTP 默认协商版本。
	Deferred        *bool              `json:"deferred,omitempty"`        // Deferred 使服务器工具通过按需发现使用。
}

type McpSdkServerConfig struct {
	Type     McpSdkType `json:"type"`
	Name     string     `json:"name"`
	Deferred *bool      `json:"deferred,omitempty"` // Deferred 使服务器工具通过按需发现使用。
}

type McpToolRuntimeOverride struct {
	ExposedName *string `json:"exposedName,omitempty"`
	AlwaysLoad  *bool   `json:"alwaysLoad,omitempty"`
}

// -------------------------------------------------------------------------
// TS 适配层: src/protocol/mcp.ts  McpServerConfigForProcessTransport
// -------------------------------------------------------------------------
// 按传输标记解码配置，省略 type 时使用 stdio。
type McpServerConfigForProcessTransport interface{ isMcpServerConfigForProcessTransport() }

func (McpStdioServerConfig) isMcpServerConfigForProcessTransport() {}
func (McpSSEServerConfig) isMcpServerConfigForProcessTransport()   {}
func (McpHttpServerConfig) isMcpServerConfigForProcessTransport()  {}
func (McpSdkServerConfig) isMcpServerConfigForProcessTransport()   {}

func decodeMcpProcessConfig(data []byte) (McpServerConfigForProcessTransport, error) {
	return decodeMcpProcessConfigWithSdkName(data, "")
}

// -------------------------------------------------------------------------
// TS 适配层: src/protocol/mcp.ts  McpServerStatus.config
// -------------------------------------------------------------------------
// 固定 CLI 为进程内服务返回 {type:"sdk"} 和外层服务器名，用外层名称补齐公开配置。
func decodeMcpProcessConfigWithSdkName(data []byte, sdkName string) (McpServerConfigForProcessTransport, error) {
	var tag struct {
		Type    json.RawMessage `json:"type"`
		Command *string         `json:"command"`
		URL     *string         `json:"url"`
		Name    *string         `json:"name"`
	}
	if err := json.Unmarshal(data, &tag); err != nil {
		return nil, err
	}
	name := "stdio"
	if len(tag.Type) > 0 {
		if err := json.Unmarshal(tag.Type, &name); err != nil {
			return nil, err
		}
		if string(tag.Type) == "null" {
			return nil, fmt.Errorf("MCP transport type must be a string")
		}
	}
	var config McpServerConfigForProcessTransport
	switch name {
	case "stdio":
		if tag.Command == nil {
			return nil, fmt.Errorf("stdio MCP config requires command")
		}
		config = new(McpStdioServerConfig)
	case "sse":
		if tag.URL == nil {
			return nil, fmt.Errorf("sse MCP config requires url")
		}
		config = new(McpSSEServerConfig)
	case "http":
		if tag.URL == nil {
			return nil, fmt.Errorf("http MCP config requires url")
		}
		config = new(McpHttpServerConfig)
	case "sdk":
		if tag.Name == nil && sdkName == "" {
			return nil, fmt.Errorf("sdk MCP config requires name")
		}
		config = &McpSdkServerConfig{Name: sdkName}
	default:
		return nil, fmt.Errorf("unknown MCP transport %q", name)
	}
	if err := json.Unmarshal(data, config); err != nil {
		return nil, err
	}
	return config, nil
}

// -------------------------------------------------------------------------
// TS 适配层: src/protocol/mcp.ts  McpServerConfigForCliTransport
// -------------------------------------------------------------------------
// 将已规范化的工具覆盖值与进程传输分支编码在对象的同一层。公开控制类型使用 ControlMcpServerConfig。
type mcpServerConfigForCliTransport struct {
	Config        McpServerConfigForProcessTransport
	ToolOverrides *map[string]McpToolRuntimeOverride
}

func (c mcpServerConfigForCliTransport) MarshalJSON() ([]byte, error) {
	data, err := json.Marshal(c.Config)
	if err != nil {
		return nil, err
	}
	var object map[string]json.RawMessage
	if err := json.Unmarshal(data, &object); err != nil {
		return nil, err
	}
	if object == nil {
		return nil, fmt.Errorf("missing MCP transport config")
	}
	if c.ToolOverrides != nil {
		raw, err := json.Marshal(c.ToolOverrides)
		if err != nil {
			return nil, err
		}
		object["toolOverrides"] = raw
	}
	return json.Marshal(object)
}
func (c *mcpServerConfigForCliTransport) UnmarshalJSON(data []byte) error {
	config, err := decodeMcpProcessConfig(data)
	if err != nil {
		return err
	}
	var wire struct {
		ToolOverrides *map[string]McpToolRuntimeOverride `json:"toolOverrides"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	*c = mcpServerConfigForCliTransport{Config: config, ToolOverrides: wire.ToolOverrides}
	return nil
}

type McpConnectionStatus string

const (
	McpStatusConnected McpConnectionStatus = "connected"
	McpStatusFailed    McpConnectionStatus = "failed"
	McpStatusNeedsAuth McpConnectionStatus = "needs-auth"
	McpStatusPending   McpConnectionStatus = "pending"
	McpStatusDisabled  McpConnectionStatus = "disabled"
)

type McpAuthState string

const (
	McpAuthAwaitingConfirmation McpAuthState = "awaiting_confirmation"
	McpAuthOpeningBrowser       McpAuthState = "opening_browser"
	McpAuthPolling              McpAuthState = "polling"
	McpAuthReconnecting         McpAuthState = "reconnecting"
	McpAuthCompleted            McpAuthState = "completed"
	McpAuthDeclined             McpAuthState = "declined"
	McpAuthFailed               McpAuthState = "failed"
	McpAuthExpired              McpAuthState = "expired"
	McpAuthCancelled            McpAuthState = "cancelled"
)

type McpStatusTool struct {
	Name        string  `json:"name"`
	Description *string `json:"description,omitempty"`
	Annotations *struct {
		ReadOnly    *bool `json:"readOnly,omitempty"`
		Destructive *bool `json:"destructive,omitempty"`
		OpenWorld   *bool `json:"openWorld,omitempty"`
	} `json:"annotations,omitempty"`
	Meta *map[string]any `json:"_meta,omitempty"` // Meta 保留服务器工具的 ui.visibility、ui.resourceUri 等元数据。
}
type McpServerStatus struct {
	Name       string              `json:"name"`
	Status     McpConnectionStatus `json:"status"`
	ServerInfo *struct {
		Name    string `json:"name"`
		Version string `json:"version"`
	} `json:"serverInfo,omitempty"`
	Error       *string               `json:"error,omitempty"`
	Config      McpServerStatusConfig `json:"config,omitempty"`
	Scope       *string               `json:"scope,omitempty"`
	AuthState   *McpAuthState         `json:"authState,omitempty"` // AuthState 是会话报告的代理授权阶段。
	AuthFailure *struct {
		Kind    string  `json:"kind"`
		Message *string `json:"message,omitempty"`
	} `json:"authFailure,omitempty"`
	CanRetryAuthorization *bool            `json:"canRetryAuthorization,omitempty"`
	Tools                 *[]McpStatusTool `json:"tools,omitempty"`
}

func (s *McpServerStatus) UnmarshalJSON(data []byte) error {
	type fields McpServerStatus
	var wire struct {
		fields
		Config json.RawMessage `json:"config"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	if len(wire.Config) > 0 {
		config, err := decodeMcpStatusConfig(wire.Config, wire.Name)
		if err != nil {
			return err
		}
		wire.fields.Config = config
	}
	*s = McpServerStatus(wire.fields)
	return nil
}

// -------------------------------------------------------------------------
// TS 适配层: src/protocol/mcp.ts  McpServerStatus.config
// -------------------------------------------------------------------------
// 状态回包可能包含 CLI 已有配置的旧 HTTP 字段或 SDK 联合之外的传输类型。
// 旧 HTTP 配置归一为现有分支，其他传输保持原始 JSON 以保留整个服务器列表。
func decodeMcpStatusConfig(data json.RawMessage, serverName string) (McpServerStatusConfig, error) {
	var values map[string]json.RawMessage
	if err := json.Unmarshal(data, &values); err != nil {
		return nil, err
	}
	if values == nil {
		return nil, nil
	}
	transport := values["type"]
	if legacy := values["httpUrl"]; len(legacy) > 0 && string(legacy) != "null" && string(legacy) != `""` {
		values["type"] = json.RawMessage(`"http"`)
		values["url"] = legacy
	} else if len(transport) == 0 && len(values["url"]) > 0 {
		values["type"] = json.RawMessage(`"http"`)
	} else {
		switch string(transport) {
		case "", `"stdio"`, `"sdk"`, `"sse"`, `"http"`:
			return decodeMcpProcessConfigWithSdkName(data, serverName)
		default:
			return unrecognizedMcpStatusConfig(data), nil
		}
	}
	normalized, err := json.Marshal(values)
	if err != nil {
		return nil, err
	}
	return decodeMcpProcessConfigWithSdkName(normalized, serverName)
}

type unrecognizedMcpStatusConfig json.RawMessage

func (unrecognizedMcpStatusConfig) isMcpServerConfigForProcessTransport() {}

func (config unrecognizedMcpStatusConfig) MarshalJSON() ([]byte, error) {
	return json.RawMessage(config).MarshalJSON()
}

type McpCancelAuthorizationResult struct {
	Cancelled bool    `json:"cancelled"`
	Reason    *string `json:"reason,omitempty"` // Reason 表明没有待取消的授权，例如 not_in_progress。
}
type McpServerStatusConfig = McpServerConfigForProcessTransport
type McpSetServersResult struct {
	Added   []string          `json:"added"`
	Removed []string          `json:"removed"`
	Errors  map[string]string `json:"errors"`
}

// McpReloadResult 记录当前查询从配置重新读取的服务器名称。
type McpReloadResult struct {
	Added   *[]string `json:"added,omitempty"`
	Removed *[]string `json:"removed,omitempty"`
	Changed *[]string `json:"changed,omitempty"`
	Pending *[]string `json:"pending,omitempty"` // Pending 是尚待批准的项目服务器。
	Skipped *string   `json:"skipped,omitempty"` // Skipped 为 not_started 时，查询尚未加载服务器。
}

// OAuthToken 让宿主向 CLI 的 MCP OAuth 提供程序注入现有令牌。
type OAuthToken struct {
	AccessToken  string   `json:"accessToken"`
	RefreshToken *string  `json:"refreshToken,omitempty"`
	TokenType    *string  `json:"tokenType,omitempty"`
	ExpiresAt    *float64 `json:"expiresAt,omitempty"` // 令牌过期的 Unix 毫秒时间戳。
	Scope        *string  `json:"scope,omitempty"`
}

// -------------------------------------------------------------------------
// TS 适配层: src/protocol/mcp.ts  McpRequestOptions, McpCallToolOptions
// -------------------------------------------------------------------------
// 请求方法直接接收 Context 以对应 signal，取消在途请求时发送 notifications/cancelled。
// 调用工具的选项保留独立的元数据。
type McpRequestOptions = context.Context

type McpCallToolOptions struct {
	Meta *map[string]any `json:"_meta,omitempty"` // Meta 作为 tools/call.params._meta 转发，与 arguments 同级。
}

// McpResourceUpdatedEvent 通知订阅资源的内容发生变化。
type McpResourceUpdatedEvent struct {
	ServerID   string  `json:"serverId"`
	ServerName *string `json:"serverName,omitempty"`
	URI        string  `json:"uri"`
}
type McpServerChange string

const (
	McpServerChangeTools     McpServerChange = "tools"
	McpServerChangeResources McpServerChange = "resources"
	McpServerChangePrompts   McpServerChange = "prompts"
	McpServerChangeStatus    McpServerChange = "status"
)

// McpServerUpdatedEvent 通知服务器的目录或连接状态发生变化。
type McpServerUpdatedEvent struct {
	ServerID   string          `json:"serverId"`
	ServerName *string         `json:"serverName,omitempty"`
	Change     McpServerChange `json:"change"`
	ToolsCount *int            `json:"toolsCount,omitempty"`
	Error      *map[string]any `json:"error,omitempty"`
}
