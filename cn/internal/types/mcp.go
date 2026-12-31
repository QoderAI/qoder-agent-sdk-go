package types

import (
	"encoding/json"
	"fmt"

	"github.com/QoderAI/qoder-agent-sdk-go/cn/internal/utils"
	"github.com/QoderAI/qoder-agent-sdk-go/cn/protocol"
)

// McpHostPolicyHint 表示宿主提供的策略豁免提示。工具选择、权限和 OAuth 仍按各自配置处理。
type McpHostPolicyHint struct {
	PolicyExempt *bool `json:"policyExempt,omitempty"`
}

// -------------------------------------------------------------------------
// TS 适配层: src/types/mcp.ts  McpServerToolPolicy
// -------------------------------------------------------------------------
// 具名权限策略保留 TS 的三个字符串值。
type McpToolPermissionPolicy string

const (
	McpToolPermissionAlwaysAllow McpToolPermissionPolicy = "always_allow"
	McpToolPermissionAlwaysAsk   McpToolPermissionPolicy = "always_ask"
	McpToolPermissionAlwaysDeny  McpToolPermissionPolicy = "always_deny"
)

type McpServerToolPolicy struct {
	Name             string                   `json:"name"`
	PermissionPolicy *McpToolPermissionPolicy `json:"permission_policy,omitempty"` // PermissionPolicy 可为 always_allow、always_ask 或 always_deny。
	ExposedName      *string                  `json:"exposedName,omitempty"`
	AlwaysLoad       *bool                    `json:"alwaysLoad,omitempty"`
}

type McpStdioServerConfig struct {
	protocol.McpStdioServerConfig
	McpHostPolicyHint
	Tools *[]McpServerToolPolicy `json:"tools,omitempty"`
}

type McpSSEServerConfig struct {
	protocol.McpSSEServerConfig
	McpHostPolicyHint
	Tools *[]McpServerToolPolicy `json:"tools,omitempty"`
}

type McpHttpServerConfig struct {
	protocol.McpHttpServerConfig
	McpHostPolicyHint
	Tools *[]McpServerToolPolicy `json:"tools,omitempty"`
}

type McpSdkServerConfig struct {
	protocol.McpSdkServerConfig
	McpHostPolicyHint
	Tools *[]McpServerToolPolicy `json:"tools,omitempty"`
}

// -------------------------------------------------------------------------
// TS 适配层: src/types/mcp.ts  McpServerConfigForProcessTransport
// -------------------------------------------------------------------------
// 由四个分支通过包内标记方法实现联合接口。每个分支复用协议字段，并保留 SDK 的宿主和工具策略。
type McpServerConfigForProcessTransport interface {
	isMcpServerConfigForProcessTransport()
}

func (McpStdioServerConfig) isMcpServerConfigForProcessTransport() {}
func (McpSSEServerConfig) isMcpServerConfigForProcessTransport()   {}
func (McpHttpServerConfig) isMcpServerConfigForProcessTransport()  {}
func (McpSdkServerConfig) isMcpServerConfigForProcessTransport()   {}

type McpServerStatusConfig = McpServerConfigForProcessTransport

type McpCancelAuthorizationResult = protocol.McpCancelAuthorizationResult
type McpServerStatus = protocol.McpServerStatus
type McpSetServersResult = protocol.McpSetServersResult
type McpReloadResult = protocol.McpReloadResult
type McpRequestOptions = protocol.McpRequestOptions
type McpResourceUpdatedEvent = protocol.McpResourceUpdatedEvent
type McpServerUpdatedEvent = protocol.McpServerUpdatedEvent
type OAuthToken = protocol.OAuthToken

// -------------------------------------------------------------------------
// TS 适配层: src/types/mcp.ts  McpSdkServerConfigWithInstance, McpServerConfig
// -------------------------------------------------------------------------
// 工厂和查询将实例绑定为官方 MCP SDK 的 *mcp.Server，实例保留在进程内。
type McpSdkServerConfigWithInstance[Instance any] struct {
	McpSdkServerConfig
	Instance Instance `json:"-"`
}

// McpServerConfig 是查询可接收的 MCP 配置，包括携带同进程实例的 sdk 分支。
type McpServerConfig interface {
	isMcpServerConfig()
}

func (McpStdioServerConfig) isMcpServerConfig()                     {}
func (McpSSEServerConfig) isMcpServerConfig()                       {}
func (McpHttpServerConfig) isMcpServerConfig()                      {}
func (McpSdkServerConfigWithInstance[Instance]) isMcpServerConfig() {}

type McpServerInfoSource string

const (
	McpServerInfoInitialize McpServerInfoSource = "initialize"
	McpServerInfoDiscover   McpServerInfoSource = "discover"
)

// McpServerInfo 保存当前查询中服务器报告的协议信息。
type McpServerInfo struct {
	Source       McpServerInfoSource `json:"source"` // 旧连接使用 initialize，2026-07-28 连接使用 discover。
	Capabilities map[string]any      `json:"capabilities"`
	Raw          map[string]any      `json:"raw"`
}
type McpServerToolDefinition struct {
	QualifiedName string         `json:"qualifiedName"`
	Definition    map[string]any `json:"definition"` // 保存 tools/list 返回的完整条目。
}

type McpServerListing struct {
	McpServerStatus
	ServerID   string `json:"serverId"` // session: 加上 URL 编码的服务器名。
	ServerName string `json:"serverName"`
}

// -------------------------------------------------------------------------
// TS 适配层: src/types/mcp.ts  McpServerListing
// -------------------------------------------------------------------------
// 单独读取扩展字段，避免嵌入状态的 UnmarshalJSON 忽略服务器标识。
func (l *McpServerListing) UnmarshalJSON(data []byte) error {
	var status McpServerStatus
	if err := json.Unmarshal(data, &status); err != nil {
		return err
	}
	var ids struct {
		ServerID   string `json:"serverId"`
		ServerName string `json:"serverName"`
	}
	if err := json.Unmarshal(data, &ids); err != nil {
		return err
	}
	*l = McpServerListing{
		McpServerStatus: status,
		ServerID:        ids.ServerID,
		ServerName:      ids.ServerName,
	}
	return nil
}

type McpServerDetail struct {
	ServerID   string                    `json:"serverId"`
	ServerName string                    `json:"serverName"`
	Server     *McpServerListing         `json:"server"`
	Info       *McpServerInfo            `json:"info"`
	Tools      []McpServerToolDefinition `json:"tools"`
}

// -------------------------------------------------------------------------
// TS 适配层: src/types/mcp.ts  McpServerDetail.server, McpServerDetail.info
// -------------------------------------------------------------------------
// 两个字段都必须出现在目录详情中，未取得状态或信息时用 null。
func (d *McpServerDetail) UnmarshalJSON(data []byte) error {
	type fields McpServerDetail
	var wire struct {
		fields
		Server json.RawMessage `json:"server"`
		Info   json.RawMessage `json:"info"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	if len(wire.Server) == 0 || len(wire.Info) == 0 {
		return fmt.Errorf("MCP detail requires server and info")
	}
	if err := json.Unmarshal(wire.Server, &wire.fields.Server); err != nil {
		return err
	}
	if err := json.Unmarshal(wire.Info, &wire.fields.Info); err != nil {
		return err
	}
	*d = McpServerDetail(wire.fields)
	return nil
}

// -------------------------------------------------------------------------
// TS 适配层: src/types/mcp.ts  McpConfigureServersInput, McpConfigureServersResult, McpAuthRequest
// -------------------------------------------------------------------------
// 各结构只携带自身操作的参数，固定的 op 或 action 由分支编码。
type McpConfigureServersInput interface{ isMcpConfigureServersInput() }
type replaceServers struct{}
type setEnabled struct{}

func (replaceServers) JSONLiteral() string { return `"replace"` }
func (setEnabled) JSONLiteral() string     { return `"set_enabled"` }

type McpReplaceServersInput struct {
	Op      utils.Literal[replaceServers] `json:"op"`
	Servers map[string]McpServerConfig    `json:"servers"`
}
type McpSetEnabledInput struct {
	Op       utils.Literal[setEnabled] `json:"op"`
	ServerID string                    `json:"serverId"`
	Enabled  bool                      `json:"enabled"`
}

func (McpReplaceServersInput) isMcpConfigureServersInput() {}
func (McpSetEnabledInput) isMcpConfigureServersInput()     {}

type McpConfigureServersResult interface{ isMcpConfigureServersResult() }

// McpReplaceServersResult 给协议 McpSetServersResult 添加 SDK 联合的标记方法，字段及 JSON 形状相同。
type McpReplaceServersResult McpSetServersResult
type McpSetEnabledResult struct {
	ServerID   string `json:"serverId"`
	ServerName string `json:"serverName"`
	Enabled    bool   `json:"enabled"`
}

func (McpReplaceServersResult) isMcpConfigureServersResult() {}
func (McpSetEnabledResult) isMcpConfigureServersResult()     {}

type McpAuthRequest interface{ isMcpAuthRequest() }
type startAuth struct{}
type completeAuth struct{}
type cancelAuth struct{}
type clearAuth struct{}
type injectAuth struct{}

func (startAuth) JSONLiteral() string    { return `"start"` }
func (completeAuth) JSONLiteral() string { return `"complete"` }
func (cancelAuth) JSONLiteral() string   { return `"cancel"` }
func (clearAuth) JSONLiteral() string    { return `"clear"` }
func (injectAuth) JSONLiteral() string   { return `"inject"` }

type McpStartAuthRequest struct {
	Action      utils.Literal[startAuth] `json:"action"`
	ServerID    string                   `json:"serverId"`
	RedirectURI *string                  `json:"redirectUri,omitempty"`
}
type McpCompleteAuthRequest struct {
	Action      utils.Literal[completeAuth] `json:"action"`
	ServerID    string                      `json:"serverId"`
	CallbackURL string                      `json:"callbackUrl"`
}
type McpCancelAuthRequest struct {
	Action   utils.Literal[cancelAuth] `json:"action"`
	ServerID string                    `json:"serverId"`
}
type McpClearAuthRequest struct {
	Action   utils.Literal[clearAuth] `json:"action"`
	ServerID string                   `json:"serverId"`
}
type McpInjectAuthRequest struct {
	Action   utils.Literal[injectAuth] `json:"action"`
	ServerID string                    `json:"serverId"`
	Token    OAuthToken                `json:"token"`
}

func (McpStartAuthRequest) isMcpAuthRequest()    {}
func (McpCompleteAuthRequest) isMcpAuthRequest() {}
func (McpCancelAuthRequest) isMcpAuthRequest()   {}
func (McpClearAuthRequest) isMcpAuthRequest()    {}
func (McpInjectAuthRequest) isMcpAuthRequest()   {}

type McpAuthResult struct {
	RequiresUserAction *bool              `json:"requiresUserAction,omitempty"`
	AuthURL            *string            `json:"authUrl,omitempty"`
	Cancelled          *bool              `json:"cancelled,omitempty"`
	Reason             *string            `json:"reason,omitempty"`
	CredentialsDeleted *bool              `json:"credentialsDeleted,omitempty"`
	Server             **McpServerListing `json:"server,omitempty"` // 外层 nil 表示缺席，内层 nil 表示显式 null。
}

func (r *McpAuthResult) UnmarshalJSON(data []byte) error {
	type fields McpAuthResult
	var wire struct {
		fields
		Server json.RawMessage `json:"server"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	if len(wire.Server) > 0 {
		var server *McpServerListing
		if err := json.Unmarshal(wire.Server, &server); err != nil {
			return err
		}
		wire.fields.Server = &server
	}
	*r = McpAuthResult(wire.fields)
	return nil
}

// McpClientCapabilities 是宿主合并到 MCP 初始化握手中的客户端能力。
type McpClientCapabilities struct {
	Extensions *map[string]any `json:"extensions,omitempty"` // Extensions 按扩展 ID 保存扩展专用的配置对象。
}
