// Copyright 2026 Google LLC
// SPDX-License-Identifier: Apache-2.0

package daemon

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"

	"github.com/QoderAI/qoder-agent-sdk-go/cn/internal/types"
	"github.com/QoderAI/qoder-agent-sdk-go/cn/internal/utils"
	"github.com/QoderAI/qoder-agent-sdk-go/cn/protocol"
)

const DAEMON_PROTOCOL_VERSION = 2

// DAEMON_QUERIES_CAPABILITY 公告 daemon 账号查询和显式认证能力。
const DAEMON_QUERIES_CAPABILITY = "daemon_queries_v1"

// DAEMON_VALIDATE_PLUGINS_CAPABILITY 表示 daemon 可以在进程内静态校验插件，无需启动 Worker。
const DAEMON_VALIDATE_PLUGINS_CAPABILITY = "daemon_validate_plugins_v1"

// DAEMON_PROXY_CAPABILITY 表示 daemon 可以在握手和运行期间设置进程级代理。
const DAEMON_PROXY_CAPABILITY = "daemon_proxy_v1"

// DAEMON_PROXY_BYPASS_CAPABILITY 表示 daemon 支持配置代理绕过名单。旧 CLI 会忽略此字段。
const DAEMON_PROXY_BYPASS_CAPABILITY = "daemon_proxy_bypass_v1"

// DAEMON_ENTERPRISE_MCP_CAPABILITY 表示 daemon 支持企业 MCP 管理。
const DAEMON_ENTERPRISE_MCP_CAPABILITY = "daemon_enterprise_mcp_v1"

// DAEMON_MCP_CAPABILITY 表示 daemon 支持无需会话的服务器管理、配置和 OAuth。
const DAEMON_MCP_CAPABILITY = "daemon_mcp_v1"

// DAEMON_MCP_EVENTS_CAPABILITY 表示 daemon 会推送 MCP 服务器变更通知。
const DAEMON_MCP_EVENTS_CAPABILITY = "daemon_mcp_events_v1"

// -------------------------------------------------------------------------
// TS 适配层: src/daemon/protocol.ts  JsonObject, DaemonProtocolFrame
// -------------------------------------------------------------------------
// 动态请求体及会话扩展字段保留原始 JSON。已识别的帧信封和响应分支用具名类型表示。
type wireObject map[string]json.RawMessage

type daemonControlRequestFrame struct {
	Type      string     `json:"type"`
	RequestID string     `json:"request_id"`
	SessionID string     `json:"session_id,omitempty"`
	Request   wireObject `json:"request"`

	// Go 校验反向请求时保留原始键顺序。
	rawRequest json.RawMessage
}

type daemonControlSuccessResponse struct {
	Subtype   string     `json:"subtype"`
	RequestID string     `json:"request_id"`
	Response  wireObject `json:"response,omitempty"`

	// -------------------------------------------------------------------------
	// TS 适配层: src/daemon/protocol.ts  parseDaemonCommandResult
	// -------------------------------------------------------------------------
	// 连接获知请求方法后才校验结果；保留入站字段顺序以报告第一个未知字段。
	rawResponse json.RawMessage
}

type daemonControlErrorResponse struct {
	Subtype                   string          `json:"subtype"`
	RequestID                 string          `json:"request_id"`
	Error                     string          `json:"error"`
	Code                      *string         `json:"code,omitempty"`
	Retryable                 *bool           `json:"retryable,omitempty"`
	Details                   wireObject      `json:"details,omitempty"`
	PendingPermissionRequests json.RawMessage `json:"pending_permission_requests,omitempty"`
}

// -------------------------------------------------------------------------
// TS 适配层: src/daemon/protocol.ts  DaemonControlResponseFrame
// -------------------------------------------------------------------------
// 复用 type、session_id 外壳，内部按 subtype 选择成功或失败分支。
type daemonControlResponseBody interface {
	requestID() string
}

func (r daemonControlSuccessResponse) requestID() string { return r.RequestID }
func (r daemonControlErrorResponse) requestID() string   { return r.RequestID }

type daemonControlResponseFrame struct {
	Type      string                    `json:"type"`
	SessionID string                    `json:"session_id,omitempty"`
	Response  daemonControlResponseBody `json:"response"`
}

// daemonSessionUpdatedStatusEventFrame 将 daemon 私有的会话失败通知交给 SDK 传输层。
type daemonSessionUpdatedStatusEventFrame struct {
	Type   string `json:"type"`
	Status string `json:"status"`
	Data   struct {
		LocalSessionID string     `json:"local_session_id"`
		State          string     `json:"state"`
		Error          wireObject `json:"error"`
	} `json:"data"`
}

type daemonMcpServerUpdatedStatusEventFrame struct {
	Type   string `json:"type"`
	Status string `json:"status"`
	Data   struct {
		ServerID   string      `json:"server_id"`
		Change     string      `json:"change"`
		ToolsCount *float64    `json:"tools_count,omitempty"`
		Error      *wireObject `json:"error,omitempty"`
	} `json:"data"`
}

type daemonMcpResourceUpdatedStatusEventFrame struct {
	Type   string `json:"type"`
	Status string `json:"status"`
	Data   struct {
		ServerID string `json:"server_id"`
		URI      string `json:"uri"`
	} `json:"data"`
}

type daemonControlCancelRequestFrame struct {
	Type      string `json:"type"`
	RequestID string `json:"request_id"`
	SessionID string `json:"session_id,omitempty"`
}

type keepAliveFrame struct {
	Type string `json:"type"`
}

// daemonProtocolErrorFrame 表示 CLI 无法恢复 NDJSON 帧边界，连接须终止。诊断字段仅含元数据。
type daemonProtocolErrorFrame struct {
	Type               string  `json:"type"`
	Code               string  `json:"code"`
	Message            *string `json:"message,omitempty"`
	MalformedLines     *int64  `json:"malformed_lines,omitempty"`
	MalformedBytes     *int64  `json:"malformed_bytes,omitempty"`
	LastFrameType      *string `json:"last_frame_type,omitempty"`
	LastFrameSessionID *string `json:"last_frame_session_id,omitempty"`
}

// daemonWireSessionMessage 是可携带 daemon 本地会话路由的原始 Query 消息。
type daemonWireSessionMessage struct {
	Type      string
	SessionID string
	Fields    wireObject // 含 type、可选 session_id 及全部会话字段。
}

type daemonProtocolFrame interface{ isDaemonProtocolFrame() }

func (daemonControlRequestFrame) isDaemonProtocolFrame()                {}
func (daemonControlResponseFrame) isDaemonProtocolFrame()               {}
func (daemonControlCancelRequestFrame) isDaemonProtocolFrame()          {}
func (daemonSessionUpdatedStatusEventFrame) isDaemonProtocolFrame()     {}
func (daemonMcpServerUpdatedStatusEventFrame) isDaemonProtocolFrame()   {}
func (daemonMcpResourceUpdatedStatusEventFrame) isDaemonProtocolFrame() {}
func (keepAliveFrame) isDaemonProtocolFrame()                           {}
func (daemonProtocolErrorFrame) isDaemonProtocolFrame()                 {}
func (daemonWireSessionMessage) isDaemonProtocolFrame()                 {}

type initializeDaemonResult struct {
	DaemonProtocolVersion float64  `json:"daemon_protocol_version"`
	DaemonVersion         string   `json:"daemon_version"`
	Capabilities          []string `json:"capabilities"`
}

type openSessionResult struct {
	SessionID string `json:"session_id"`
}

type daemonSessionInfo struct {
	LocalSessionID string              `json:"local_session_id"`
	Title          string              `json:"title"`
	CWD            *string             `json:"cwd,omitempty"`
	State          SessionRuntimeState `json:"state"`
	CreatedAt      string              `json:"created_at"`
	UpdatedAt      string              `json:"updated_at"`
}

type listSessionsResult struct {
	Sessions []daemonSessionInfo `json:"sessions"`
}

type renameSessionResult struct {
	Session daemonSessionInfo `json:"session"`
}

type daemonAuthenticateResult struct {
	Authenticated bool `json:"authenticated"`
}

type DaemonGetModelsParams struct {
	FetchStrategy  *string   `json:"fetchStrategy,omitempty"` // FetchStrategy 为 live 时实时获取，其余情况读取目录缓存。
	UID            *string   `json:"uid,omitempty"`           // UID 是账号级共享缓存的身份标识，匿名时为空。
	OuterProviders *[]string `json:"outerProviders,omitempty"`
}

type daemonGetModelsResult struct {
	Models []protocol.ModelInfo `json:"models"`
}

type daemonGetByokConfigResult struct {
	Providers []protocol.BYOKProviderInfo `json:"providers"`
}

// DaemonValidateByokModelParams 校验尚未保存的模型配置。
// 模型类型发在 model_type 中，provider_type 是兼容的旧字段。
type DaemonValidateByokModelParams struct {
	protocol.BYOKModelValidationInput
	ModelType    *string `json:"model_type,omitempty"`
	ProviderType *string `json:"provider_type,omitempty"`
}

type daemonValidateByokModelResult struct {
	Success bool `json:"success"`
}

type daemonListByokConfigsResult struct {
	protocol.SDKControlListByokConfigsResponse
}

type daemonCreateByokConfigResult struct {
	protocol.SDKControlCreateByokConfigResponse
}

type daemonCheckByokConfigResult struct{ protocol.ByokConfigCheckResult }

type daemonListPluginsResult struct {
	Plugins []types.PluginDetails `json:"plugins"`
}

// DaemonValidatePluginsParams 是无需打开会话的静态插件校验请求。
type DaemonValidatePluginsParams struct {
	Paths     []string `json:"paths"`
	ConfigDir *string  `json:"config_dir,omitempty"` // ConfigDir 是相对路径的基准，与 Worker 的 QODER_CONFIG_DIR 语义对应。
}

type daemonValidatePluginsResult struct {
	Reports []types.PluginValidationReport `json:"reports"`
}

// -------------------------------------------------------------------------
// TS 适配层: src/daemon/protocol.ts  DaemonSetProxyParams
// -------------------------------------------------------------------------
// 用 json.RawMessage 保留 NoProxy 的缺席、null 和字符串三态。
type DaemonSetProxyParams struct {
	Proxy   *string         `json:"proxy"`              // Proxy 为 nil 时清除 daemon 级代理。
	NoProxy json.RawMessage `json:"no_proxy,omitempty"` // NoProxy 缺省时保留原名单，null 恢复启动初值，空字符串清除两个绕过环境变量。
}

type daemonSetProxyResult struct {
	Proxy   *string         `json:"proxy"`
	NoProxy json.RawMessage `json:"no_proxy,omitempty"`
}

// -------------------------------------------------------------------------
// TS 适配层: src/daemon/protocol.ts  DaemonGetUsageInfoResult
// -------------------------------------------------------------------------
// 保留配额与积分的开放 JSON 供 core 逐字段归一化，避免丢弃其他有效字段。
type daemonGetUsageInfoResult struct {
	Usage      json.RawMessage
	Session    json.RawMessage
	UsageError *string
}

type daemonAccountInfoResult struct {
	Account protocol.AccountInfo `json:"account"`
}

// -------------------------------------------------------------------------
// TS 适配层: src/daemon/protocol.ts  DaemonMcpServerWire, DaemonMcpToolWire
// -------------------------------------------------------------------------
// 线载荷和公开类型的字段对应，只在 JSON 键的大小写和分隔符上有差异。
// 私有线类型保留独立的 JSON 标签。
type daemonMcpServerWire struct {
	ServerID       string                      `json:"server_id"`
	ConfigKey      string                      `json:"config_key"`
	Source         types.DaemonMcpServerSource `json:"source"`
	PluginID       *string                     `json:"plugin_id,omitempty"`
	PluginName     *string                     `json:"plugin_name,omitempty"`
	DisplayName    *string                     `json:"display_name,omitempty"`
	OriginalName   *string                     `json:"original_name,omitempty"`
	CanDisable     *bool                       `json:"can_disable,omitempty"`
	Writable       bool                        `json:"writable"`
	Transport      types.DaemonMcpTransport    `json:"transport"`
	AuthMethod     types.DaemonMcpAuthMethod   `json:"auth_method"`
	Config         map[string]any              `json:"config"`
	Enabled        bool                        `json:"enabled"`
	Status         types.DaemonMcpServerStatus `json:"status"`
	Error          *string                     `json:"error,omitempty"`
	HasCredentials bool                        `json:"has_credentials"`
}

type daemonMcpToolWire struct {
	Name        string          `json:"name"`
	Description *string         `json:"description,omitempty"`
	InputSchema map[string]any  `json:"input_schema"`
	Annotations *map[string]any `json:"annotations,omitempty"`
	Meta        *map[string]any `json:"_meta,omitempty"`
	Definition  *map[string]any `json:"definition,omitempty"`
}

// -------------------------------------------------------------------------
// TS 适配层: src/daemon/protocol.ts  DaemonMcpSessionReloadWire
// -------------------------------------------------------------------------
// 用指针保存成功分支可选字段的缺省和显式空值。
type daemonMcpSessionReloadWire struct {
	SessionID string    `json:"session_id"`
	OK        bool      `json:"ok"`
	Error     *string   `json:"error,omitempty"`
	Added     *[]string `json:"added,omitempty"`
	Removed   *[]string `json:"removed,omitempty"`
	Changed   *[]string `json:"changed,omitempty"`
	Pending   *[]string `json:"pending,omitempty"`
	Skipped   *string   `json:"skipped,omitempty"`
}

// -------------------------------------------------------------------------
// TS 适配层: src/daemon/protocol.ts  DaemonCommandResultMap, validateMcpResult
// -------------------------------------------------------------------------
// 先按方法校验必读字段，保留扩展及外部 MCP SDK 的原始 JSON，再由 daemon-mcp 转换公开模型。
type daemonMcpResult wireObject

// -------------------------------------------------------------------------
// TS 适配层: src/daemon/protocol.ts  DaemonCommandResultMap
// -------------------------------------------------------------------------
// 连接按请求方法取对应的结果类型，close_session 与 shutdown 成功时返回 nil。
type daemonCommandResult interface{ isDaemonCommandResult() }

func (initializeDaemonResult) isDaemonCommandResult()        {}
func (openSessionResult) isDaemonCommandResult()             {}
func (listSessionsResult) isDaemonCommandResult()            {}
func (renameSessionResult) isDaemonCommandResult()           {}
func (daemonAuthenticateResult) isDaemonCommandResult()      {}
func (daemonGetModelsResult) isDaemonCommandResult()         {}
func (daemonGetByokConfigResult) isDaemonCommandResult()     {}
func (daemonValidateByokModelResult) isDaemonCommandResult() {}
func (daemonListByokConfigsResult) isDaemonCommandResult()   {}
func (daemonCreateByokConfigResult) isDaemonCommandResult()  {}
func (daemonCheckByokConfigResult) isDaemonCommandResult()   {}
func (daemonListPluginsResult) isDaemonCommandResult()       {}
func (daemonValidatePluginsResult) isDaemonCommandResult()   {}
func (daemonSetProxyResult) isDaemonCommandResult()          {}
func (daemonGetUsageInfoResult) isDaemonCommandResult()      {}
func (daemonAccountInfoResult) isDaemonCommandResult()       {}
func (daemonMcpResult) isDaemonCommandResult()               {}

type daemonProtocolError string

func (e daemonProtocolError) Error() string { return string(e) }
func (daemonProtocolError) Code() string    { return "DAEMON_PROTOCOL_ERROR" }

// -------------------------------------------------------------------------
// TS 适配层: src/daemon/protocol.ts  parseDaemonProtocolLine
// -------------------------------------------------------------------------
// TS 验证后窄化原始对象；Go 校验函数返回相应的具名分支，同一字段只在所属分支解读。
func parseDaemonProtocolLine(line []byte) (daemonProtocolFrame, error) {
	if len(bytes.Trim(line, utils.ECMAScriptWhitespace)) == 0 {
		return nil, daemonProtocolError("daemon protocol line must not be empty")
	}
	if !json.Valid(line) {
		return nil, daemonProtocolError("daemon protocol line must contain valid JSON")
	}
	frame, err := requireObject(line, "daemon protocol frame")
	if err != nil {
		return nil, err
	}
	if frame.wireObject["frame_type"] != nil || (frame.wireObject["protocol_version"] != nil && frame.wireObject["type"] == nil) {
		return nil, daemonProtocolError("daemon v1 frame envelopes are not supported on the v2 wire")
	}
	switch kind := frame.str("type"); kind {
	case "control_request":
		return validateControlRequestFrame(frame)
	case "control_response":
		return validateControlResponseFrame(frame)
	case "status_event":
		return validateStatusEventFrame(frame)
	case "keep_alive":
		if err := requireOnlyKeys(frame, []string{"type"}, "keep_alive frame"); err != nil {
			return nil, err
		}
		return keepAliveFrame{Type: kind}, nil
	case "protocol_error":
		return validateProtocolErrorFrame(frame)
	case
		"session_input",
		"session_output":
		return nil, daemonProtocolError(kind + " is not supported on the v2 wire")
	default:
		if _, err := requireNonEmptyString(frame, "type"); err != nil {
			return nil, err
		}
		if !isQueryWireType(kind) {
			return nil, daemonProtocolError("unknown daemon message type: " + kind)
		}
		if err := rejectReservedSessionOrderingFields(frame); err != nil {
			return nil, err
		}
		sessionID, err := validateOptionalSessionID(frame)
		if err != nil {
			return nil, err
		}
		return daemonWireSessionMessage{
			Type:      kind,
			SessionID: sessionID,
			Fields:    frame.wireObject,
		}, nil
	}
}

func serializeDaemonProtocolFrame(frame daemonProtocolFrame) ([]byte, error) {
	line, err := encodeDaemonJSON(frame)
	if err != nil {
		return nil, err
	}
	line = escapeJSONLineSeparators(line)
	if bytes.ContainsAny(line, "\n\r") {
		return nil, daemonProtocolError("daemon protocol frame must not contain raw line breaks")
	}
	if _, err := parseDaemonProtocolLine(line); err != nil {
		return nil, err
	}
	return line, nil
}

// -------------------------------------------------------------------------
// TS 适配层: src/daemon/protocol.ts  serializeDaemonProtocolFrame
// -------------------------------------------------------------------------
// JSON.stringify 不转义 HTML。会话的开放字段直接编码；响应体用指针区分缺席与空对象 {}。
func encodeDaemonJSON(value any) ([]byte, error) {
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buffer.Bytes(), []byte{'\n'}), nil
}

func (f daemonWireSessionMessage) MarshalJSON() ([]byte, error) {
	return encodeDaemonJSON(f.Fields)
}

func optionalWireObject(value wireObject) *wireObject {
	if value == nil {
		return nil
	}
	return &value
}

func (r daemonControlSuccessResponse) MarshalJSON() ([]byte, error) {
	type fields daemonControlSuccessResponse
	return encodeDaemonJSON(struct {
		fields
		Response *wireObject `json:"response,omitempty"`
	}{fields(r), optionalWireObject(r.Response)})
}

func (r daemonControlErrorResponse) MarshalJSON() ([]byte, error) {
	type fields daemonControlErrorResponse
	return encodeDaemonJSON(struct {
		fields
		Details                   *wireObject     `json:"details,omitempty"`
		PendingPermissionRequests json.RawMessage `json:"pending_permission_requests,omitempty"`
	}{fields(r), optionalWireObject(r.Details), r.PendingPermissionRequests})
}

// -------------------------------------------------------------------------
// TS 适配层: src/daemon/protocol.ts  parseDaemonCommandResult
// -------------------------------------------------------------------------
// TS 参数由类型限定为成功响应，Go 从外层响应的内部联合类型选取成功分支。
func parseDaemonCommandResult(method string, frame daemonControlResponseFrame) (daemonCommandResult, error) {
	body, ok := frame.Response.(daemonControlSuccessResponse)
	if !ok {
		return nil, daemonProtocolError("daemon command result requires a success control response")
	}
	result := body.Response
	raw := body.rawResponse
	if raw == nil && result != nil {
		// 直接构造的 Go 响应没有入站原文。
		var err error
		raw, err = encodeDaemonJSON(result)
		if err != nil {
			return nil, err
		}
	}
	switch method {
	case "initialize":
		if err := requireNoSessionID(frame, "initialize response"); err != nil {
			return nil, err
		}
		value, err := requireObject(raw, "initialize response")
		if err != nil {
			return nil, err
		}
		if err := requireOnlyKeys(value, []string{"daemon_protocol_version", "daemon_version", "capabilities"}, "initialize response"); err != nil {
			return nil, err
		}
		var version float64
		announcedVersion := value.wireObject["daemon_protocol_version"]
		if json.Unmarshal(announcedVersion, &version) != nil || version != DAEMON_PROTOCOL_VERSION {
			return nil, daemonProtocolError("unsupported daemon_protocol_version: " + daemonProtocolValueString(announcedVersion))
		}
		daemonVersion, err := requireNonEmptyString(value, "daemon_version")
		if err != nil {
			return nil, err
		}
		capabilities, err := requireStringArray(value, "capabilities")
		if err != nil {
			return nil, err
		}
		return initializeDaemonResult{
			DaemonProtocolVersion: version,
			DaemonVersion:         daemonVersion,
			Capabilities:          capabilities,
		}, nil
	case "open_session":
		id, err := requireSessionID(frame, "open_session response")
		if err != nil {
			return nil, err
		}
		if err := requireOmittedResult(result, "open_session"); err != nil {
			return nil, err
		}
		return openSessionResult{SessionID: id}, nil
	case "list_sessions":
		if err := requireNoSessionID(frame, "list_sessions response"); err != nil {
			return nil, err
		}
		value, err := requireObject(raw, "list_sessions response")
		if err != nil {
			return nil, err
		}
		if err := requireOnlyKeys(value, []string{"sessions"}, "list_sessions response"); err != nil {
			return nil, err
		}
		var entries []json.RawMessage
		if err := json.Unmarshal(value.wireObject["sessions"], &entries); err != nil || entries == nil {
			return nil, daemonProtocolError("sessions must be an array")
		}
		sessions := make([]daemonSessionInfo, len(entries))
		for i, entry := range entries {
			sessions[i], err = validateDaemonSessionInfo(entry, fmt.Sprintf("sessions[%d]", i))
			if err != nil {
				return nil, err
			}
		}
		return listSessionsResult{Sessions: sessions}, nil
	case "rename_session":
		if _, err := requireSessionID(frame, "rename_session response"); err != nil {
			return nil, err
		}
		value, err := requireObject(raw, "rename_session response")
		if err != nil {
			return nil, err
		}
		if err := requireOnlyKeys(value, []string{"session"}, "rename_session response"); err != nil {
			return nil, err
		}
		session, err := validateDaemonSessionInfo(value.wireObject["session"], "rename_session session")
		return renameSessionResult{Session: session}, err
	case "close_session":
		if _, err := requireSessionID(frame, method+" response"); err != nil {
			return nil, err
		}
		return nil, requireOmittedResult(result, method)
	case
		"delete_session",
		"shutdown":
		if err := requireNoSessionID(frame, method+" response"); err != nil {
			return nil, err
		}
		return nil, requireOmittedResult(result, method)
	case "authenticate":
		if err := requireNoSessionID(frame, "authenticate response"); err != nil {
			return nil, err
		}
		value, err := requireObject(raw, "authenticate response")
		if err != nil {
			return nil, err
		}
		if err := requireOnlyKeys(value, []string{"authenticated"}, "authenticate response"); err != nil {
			return nil, err
		}
		authenticated, err := requireBoolean(value, "authenticated")
		return daemonAuthenticateResult{Authenticated: authenticated}, err
	case
		"update_byok_config",
		"set_model_preferences",
		"delete_byok_config":
		if err := requireNoSessionID(frame, method+" response"); err != nil {
			return nil, err
		}
		return nil, requireOmittedResult(result, method)
	case
		"get_models",
		"get_byok_config",
		"list_byok_configs":
		if err := requireNoSessionID(frame, method+" response"); err != nil {
			return nil, err
		}
		switch method {
		case "get_models":
			return requireArrayResult[daemonGetModelsResult](raw, method, "models")
		case "get_byok_config":
			return requireArrayResult[daemonGetByokConfigResult](raw, method, "providers")
		default:
			return requireArrayResult[daemonListByokConfigsResult](raw, method, "configs")
		}
	case "list_plugins":
		if err := requireNoSessionID(frame, method+" response"); err != nil {
			return nil, err
		}
		return requireArrayResult[daemonListPluginsResult](raw, method, "plugins")
	case "validate_plugins":
		if err := requireNoSessionID(frame, method+" response"); err != nil {
			return nil, err
		}
		return parseValidatePluginsResult(raw, method)
	case
		"mcp.list_servers",
		"mcp.get_server",
		"mcp.edit_servers",
		"mcp.reconnect_server",
		"mcp.reload_servers",
		"mcp.call_tool",
		"mcp.list_resources",
		"mcp.read_resource",
		"mcp.subscribe_resource",
		"mcp.unsubscribe_resource",
		"mcp.auth":
		if err := requireNoSessionID(frame, method+" response"); err != nil {
			return nil, err
		}
		value, err := requireObject(raw, method+" response")
		if err != nil {
			return nil, err
		}
		if err := validateMcpResult(method, value); err != nil {
			return nil, err
		}
		return daemonMcpResult(value.wireObject), nil
	case "setproxy":
		if err := requireNoSessionID(frame, "setproxy response"); err != nil {
			return nil, err
		}
		value, err := requireObject(raw, "setproxy response")
		if err != nil {
			return nil, err
		}
		if err := requireOnlyKeys(value, []string{"proxy", "no_proxy"}, "setproxy response"); err != nil {
			return nil, err
		}
		proxy, err := decodeProxySettings(value.wireObject["proxy"], value.wireObject["no_proxy"], "setproxy response")
		return daemonSetProxyResult{Proxy: proxy, NoProxy: value.wireObject["no_proxy"]}, err
	case
		"validate_byok_model",
		"create_byok_config",
		"account_info",
		"check_byok_config",
		"get_usage_info":
		name := method + " response"
		if err := requireNoSessionID(frame, name); err != nil {
			return nil, err
		}
		value, err := requireObject(raw, name)
		if err != nil {
			return nil, err
		}
		switch method {
		case "validate_byok_model":
			if err := requireOnlyKeys(value, []string{"success"}, name); err != nil {
				return nil, err
			}
			success, err := requireBoolean(value, "success")
			return daemonValidateByokModelResult{Success: success}, err
		case "create_byok_config":
			if err := requireOnlyKeys(value, []string{"config"}, name); err != nil {
				return nil, err
			}
			if _, err := requireObject(value.wireObject["config"], name+" config"); err != nil {
				return nil, err
			}
			return decodeDaemonQueryResult[daemonCreateByokConfigResult](raw, name)
		case "account_info":
			if err := requireOnlyKeys(value, []string{"account"}, name); err != nil {
				return nil, err
			}
			if _, err := requireObject(value.wireObject["account"], name+" account"); err != nil {
				return nil, err
			}
			return decodeDaemonQueryResult[daemonAccountInfoResult](raw, name)
		case "check_byok_config":
			if err := requireOnlyKeys(value, []string{"success", "error", "code", "requestId", "details"}, name); err != nil {
				return nil, err
			}
			if _, err := requireBoolean(value, "success"); err != nil {
				return nil, err
			}
			if err := validateQueryOptionalStrings(value, "error", "code", "requestId"); err != nil {
				return nil, err
			}
			if details := value.wireObject["details"]; details != nil {
				if _, err := requireObject(details, name+" details"); err != nil {
					return nil, err
				}
			}
			return decodeDaemonQueryResult[daemonCheckByokConfigResult](raw, name)
		default:
			if err := requireOnlyKeys(value, []string{"usage", "session", "usage_error"}, name); err != nil {
				return nil, err
			}
			usage, session := value.wireObject["usage"], value.wireObject["session"]
			if !bytes.Equal(usage, []byte("null")) {
				if _, err := requireObject(usage, name+" usage"); err != nil {
					return nil, err
				}
			}
			if _, err := requireObject(session, name+" session"); err != nil {
				return nil, err
			}
			if err := validateQueryOptionalStrings(value, "usage_error"); err != nil {
				return nil, err
			}
			usageError := value.str("usage_error")
			result := daemonGetUsageInfoResult{Usage: usage, Session: session}
			if usageError != "" {
				result.UsageError = &usageError
			}
			return result, nil
		}
	default:
		return nil, daemonProtocolError("unknown daemon command result method: " + method)
	}
}

// MCP 扩展保持向前兼容，仅校验 SDK 使用的字段。
func validateMcpResult(method string, value parsedObject) error {
	name := method + " response"
	switch method {
	case "mcp.list_servers":
		if err := requireMcpStrings(value, "config_path", "config_version"); err != nil {
			return err
		}
		if err := validateMcpArray(value, "servers", name, func(raw json.RawMessage) error {
			return validateMcpServerWire(raw, name+" server")
		}); err != nil {
			return err
		}
		return validateMcpArray(value, "invalid_entries", name, func(raw json.RawMessage) error {
			entry, err := requireObject(raw, name+" invalid entry")
			if err != nil {
				return err
			}
			if err := requireMcpStrings(entry, "config_key", "message"); err != nil {
				return err
			}
			if config := entry.wireObject["config"]; config != nil {
				if _, err := requireObject(config, name+" invalid entry config"); err != nil {
					return err
				}
			}
			return validateOptionalMcpStringArrays(entry, "issues")
		})
	case
		"mcp.call_tool",
		"mcp.list_resources",
		"mcp.read_resource":
		if err := requireMcpStrings(value, "server_id"); err != nil {
			return err
		}
		_, err := requireObject(value.wireObject["result"], name+" result")
		return err
	case
		"mcp.subscribe_resource",
		"mcp.unsubscribe_resource":
		return requireMcpStrings(value, "server_id", "uri")
	case "mcp.reconnect_server":
		return validateMcpServerWire(value.wireObject["server"], name+" server")
	case "mcp.get_server":
		if err := requireMcpStrings(value, "server_id"); err != nil {
			return err
		}
		if raw := value.wireObject["server"]; !bytes.Equal(raw, []byte("null")) {
			if err := validateMcpServerWire(raw, name+" server"); err != nil {
				return err
			}
		}
		if raw := value.wireObject["info"]; !bytes.Equal(raw, []byte("null")) {
			info, err := requireObject(raw, name+" info")
			if err != nil {
				return err
			}
			if err := requireMcpStrings(info, "source"); err != nil {
				return err
			}
			if _, err := requireObject(info.wireObject["raw"], name+" info raw"); err != nil {
				return err
			}
		}
		return validateMcpArray(value, "tools", name, func(raw json.RawMessage) error {
			tool, err := requireObject(raw, name+" tool")
			if err != nil {
				return err
			}
			if err := requireMcpStrings(tool, "name"); err != nil {
				return err
			}
			_, err = requireObject(tool.wireObject["input_schema"], name+" tool input_schema")
			return err
		})
	case "mcp.edit_servers":
		if value.wireObject["valid"] != nil {
			if _, err := requireBoolean(value, "valid"); err != nil {
				return err
			}
			if err := requireMcpStrings(value, "config_version"); err != nil {
				return err
			}
			if err := validateMcpArray(value, "items", name, func(raw json.RawMessage) error {
				item, err := requireObject(raw, name+" item")
				if err != nil {
					return err
				}
				if err := requireMcpStrings(item, "config_key"); err != nil {
					return err
				}
				if _, err := requireBoolean(item, "ok"); err != nil {
					return err
				}
				_, err = requireStringArray(item, "issues")
				return err
			}); err != nil {
				return err
			}
			return validateQueryOptionalStrings(value, "confirm_token")
		}
		if err := requireMcpWrite(value, name); err != nil {
			return err
		}
		return validateMcpArray(value, "results", name, func(raw json.RawMessage) error {
			_, err := requireObject(raw, name+" result item")
			return err
		})
	case "mcp.reload_servers":
		for _, key := range []string{"added", "removed", "changed", "unchanged"} {
			if _, err := requireStringArray(value, key); err != nil {
				return err
			}
		}
		return validateSessionSync(value, name)
	case "mcp.auth":
		if value.wireObject["requires_user_action"] != nil {
			if _, err := requireBoolean(value, "requires_user_action"); err != nil {
				return err
			}
			if err := validateQueryOptionalStrings(value, "auth_url"); err != nil {
				return err
			}
			if raw := value.wireObject["expires_at"]; raw != nil && (raw[0] != '-' && (raw[0] < '0' || raw[0] > '9')) {
				return daemonProtocolError(name + " expires_at must be a number")
			}
		}
		for _, key := range []string{"cancelled", "credentials_deleted"} {
			if value.wireObject[key] != nil {
				if _, err := requireBoolean(value, key); err != nil {
					return err
				}
			}
		}
		if raw := value.wireObject["server"]; raw != nil {
			if err := validateMcpServerWire(raw, name+" server"); err != nil {
				return err
			}
		}
		return validateQueryOptionalStrings(value, "reason")
	}
	return daemonProtocolError("unknown daemon MCP method: " + method)
}

func requireMcpWrite(value parsedObject, name string) error {
	if err := requireMcpStrings(value, "config_version", "sync"); err != nil {
		return err
	}
	if value.wireObject["sessions_settled"] != nil {
		return validateSessionSync(value, name)
	}
	return nil
}

func validateSessionSync(value parsedObject, name string) error {
	if _, err := requireBoolean(value, "sessions_settled"); err != nil {
		return err
	}
	return validateMcpArray(value, "sessions", name, func(raw json.RawMessage) error {
		session, err := requireObject(raw, name+" session")
		if err != nil {
			return err
		}
		if err := requireMcpStrings(session, "session_id"); err != nil {
			return err
		}
		if _, err := requireBoolean(session, "ok"); err != nil {
			return err
		}
		if err := validateQueryOptionalStrings(session, "error", "skipped"); err != nil {
			return err
		}
		return validateOptionalMcpStringArrays(session, "added", "removed", "changed", "pending")
	})
}

func validateMcpServerWire(raw json.RawMessage, name string) error {
	server, err := requireObject(raw, name)
	if err != nil {
		return err
	}
	if err := requireMcpStrings(server, "server_id", "config_key", "source", "transport", "auth_method", "status"); err != nil {
		return err
	}
	for _, key := range []string{"writable", "enabled", "has_credentials", "can_disable"} {
		if key == "can_disable" && server.wireObject[key] == nil {
			continue
		}
		if _, err := requireBoolean(server, key); err != nil {
			return err
		}
	}
	if _, err := requireObject(server.wireObject["config"], name+" config"); err != nil {
		return err
	}
	return validateQueryOptionalStrings(server, "plugin_id", "plugin_name", "display_name", "original_name", "error")
}

// -------------------------------------------------------------------------
// TS 适配层: src/daemon/protocol.ts  requireArray
// -------------------------------------------------------------------------
// Go 在同一函数内逐项验证，以带原始字段的错误返回首个失败。
func validateMcpArray(value parsedObject, key, name string, validate func(json.RawMessage) error) error {
	var entries []json.RawMessage
	if err := json.Unmarshal(value.wireObject[key], &entries); err != nil || entries == nil {
		return daemonProtocolError(name + " " + key + " must be an array")
	}
	for _, entry := range entries {
		if err := validate(entry); err != nil {
			return err
		}
	}
	return nil
}

// -------------------------------------------------------------------------
// TS 适配层: src/daemon/protocol.ts  validateMcpResult, validateSessionSync
// -------------------------------------------------------------------------
// 复用单字段校验，按顺序报告第一个不符合约定的值。
func requireMcpStrings(value parsedObject, keys ...string) error {
	for _, key := range keys {
		if _, err := requireNonEmptyString(value, key); err != nil {
			return err
		}
	}
	return nil
}

func validateOptionalMcpStringArrays(value parsedObject, keys ...string) error {
	for _, key := range keys {
		if value.wireObject[key] != nil {
			if _, err := requireStringArray(value, key); err != nil {
				return err
			}
		}
	}
	return nil
}

func validateQueryOptionalStrings(value parsedObject, keys ...string) error {
	for _, key := range keys {
		if value.wireObject[key] != nil {
			if _, err := requireNonEmptyString(value, key); err != nil {
				return err
			}
		}
	}
	return nil
}

// -------------------------------------------------------------------------
// TS 适配层: src/daemon/protocol.ts  DaemonValidatePluginsResult
// -------------------------------------------------------------------------
// Go 解码会把缺省或 null 的必填字段留为零值。在转换为具名报告时检查原始键，
// 保留 TS 全局插件入口对缺省字段的错误语义。
func parseValidatePluginsResult(raw json.RawMessage, method string) (daemonCommandResult, error) {
	items, err := requireArrayResultField(raw, method, "reports")
	if err != nil {
		return nil, err
	}
	malformed := &DaemonRpcError{
		Code:    "plugin_validation_protocol_error",
		Message: "qodercli returned a malformed plugin validation report.",
	}
	var reports []wireObject
	if err := json.Unmarshal(items, &reports); err != nil {
		return nil, malformed
	}
	for _, report := range reports {
		if !hasPluginReportFields(report, "schemaVersion", "valid", "diagnostics") ||
			!hasPluginReportFields(report.object("validator"), "name", "version") ||
			!hasPluginReportFields(report.object("target"), "inputPath", "resolvedPath") ||
			!hasPluginReportFields(report.object("summary"), "errorCount", "warningCount", "componentCount") {
			return nil, malformed
		}
		var diagnostics []wireObject
		if err := json.Unmarshal(report["diagnostics"], &diagnostics); err != nil {
			return nil, malformed
		}
		for _, diagnostic := range diagnostics {
			if !hasPluginReportFields(diagnostic, "severity", "phase", "code", "message") ||
				(diagnostic["location"] != nil && !hasPluginReportFields(diagnostic.object("location"), "path")) {
				return nil, malformed
			}
		}
	}
	var result daemonValidatePluginsResult
	if err := json.Unmarshal(items, &result.Reports); err != nil {
		return nil, malformed
	}
	return result, nil
}

func hasPluginReportFields(object wireObject, keys ...string) bool {
	for _, key := range keys {
		if raw := object[key]; len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
			return false
		}
	}
	return true
}

func decodeDaemonQueryResult[T daemonCommandResult](raw json.RawMessage, name string) (daemonCommandResult, error) {
	var result T
	if err := json.Unmarshal(raw, &result); err != nil {
		return nil, daemonProtocolError(name + ": " + err.Error())
	}
	return result, nil
}

// -------------------------------------------------------------------------
// TS 适配层: src/daemon/protocol.ts  parseDaemonCommandResult
// -------------------------------------------------------------------------
// proxy 必须出现，no_proxy 保留缺省、null 和字符串三态供上层回填缺省值。
func decodeProxySettings(proxy, noProxy json.RawMessage, name string) (*string, error) {
	var value, bypass *string
	if err := json.Unmarshal(proxy, &value); err != nil {
		return nil, daemonProtocolError(name + " proxy must be a string or null")
	}
	if noProxy != nil {
		if err := json.Unmarshal(noProxy, &bypass); err != nil {
			return nil, daemonProtocolError(name + " no_proxy must be a string or null")
		}
	}
	return value, nil
}

func validateStatusEventFrame(frame parsedObject) (daemonProtocolFrame, error) {
	if err := requireOnlyKeys(frame, []string{"type", "status", "data"}, "status_event frame"); err != nil {
		return nil, err
	}
	status := frame.str("status")
	switch status {
	case
		"daemon.mcp_server_updated",
		"daemon.mcp.server_updated":
		data, err := requireObject(frame.wireObject["data"], "status_event data")
		if err != nil {
			return nil, err
		}
		if err := requireOnlyKeys(data, []string{"server_id", "change", "tools_count", "error"}, "status_event data"); err != nil {
			return nil, err
		}
		result := daemonMcpServerUpdatedStatusEventFrame{Type: "status_event", Status: status}
		result.Data.ServerID, err = requireNonEmptyString(data, "server_id")
		if err != nil {
			return nil, err
		}
		result.Data.Change, err = requireNonEmptyString(data, "change")
		if err != nil {
			return nil, err
		}
		if raw := data.wireObject["tools_count"]; raw != nil {
			if err := json.Unmarshal(raw, &result.Data.ToolsCount); err != nil || result.Data.ToolsCount == nil {
				return nil, daemonProtocolError("status_event tools_count must be a finite number")
			}
		}
		if raw := data.wireObject["error"]; raw != nil {
			detail, err := requireObject(raw, "status_event error")
			if err != nil {
				return nil, err
			}
			result.Data.Error = &detail.wireObject
		}
		return result, nil
	case "daemon.mcp.resource_updated":
		data, err := requireObject(frame.wireObject["data"], "status_event data")
		if err != nil {
			return nil, err
		}
		if err := requireOnlyKeys(data, []string{"server_id", "uri"}, "status_event data"); err != nil {
			return nil, err
		}
		result := daemonMcpResourceUpdatedStatusEventFrame{Type: "status_event", Status: status}
		result.Data.ServerID, err = requireNonEmptyString(data, "server_id")
		if err != nil {
			return nil, err
		}
		result.Data.URI, err = requireNonEmptyString(data, "uri")
		if err != nil {
			return nil, err
		}
		return result, nil
	case "daemon.session_updated":
		data, err := requireObject(frame.wireObject["data"], "status_event data")
		if err != nil {
			return nil, err
		}
		if err := requireOnlyKeys(data, []string{"local_session_id", "state", "error"}, "status_event data"); err != nil {
			return nil, err
		}
		result := daemonSessionUpdatedStatusEventFrame{Type: "status_event", Status: status}
		result.Data.LocalSessionID, err = requireNonEmptyString(data, "local_session_id")
		if err != nil {
			return nil, err
		}
		result.Data.State = data.str("state")
		if result.Data.State != "failed" {
			return nil, daemonProtocolError("status_event state must be failed")
		}
		detail, err := requireObject(data.wireObject["error"], "status_event error")
		if err != nil {
			return nil, err
		}
		result.Data.Error = detail.wireObject
		return result, nil
	default:
		return nil, daemonProtocolError("unsupported status_event status")
	}
}

func validateProtocolErrorFrame(frame parsedObject) (daemonProtocolFrame, error) {
	if err := requireOnlyKeys(frame, []string{"type", "code", "message", "malformed_lines", "malformed_bytes", "last_frame_type", "last_frame_session_id"}, "protocol_error frame"); err != nil {
		return nil, err
	}
	code, err := requireNonEmptyString(frame, "code")
	if err != nil {
		return nil, err
	}
	result := daemonProtocolErrorFrame{Type: "protocol_error", Code: code}
	if raw := frame.wireObject["message"]; raw != nil {
		if err := json.Unmarshal(raw, &result.Message); err != nil || result.Message == nil {
			return nil, daemonProtocolError("message must be a string")
		}
	}
	for _, field := range []struct {
		key  string
		dest **int64
	}{
		{"malformed_lines", &result.MalformedLines},
		{"malformed_bytes", &result.MalformedBytes},
	} {
		if raw := frame.wireObject[field.key]; raw != nil {
			// JSON.parse 先得到 IEEE 754 number，Number.isSafeInteger 再校验数值，允许 1.0 或 2e2。
			var n *float64
			if err := json.Unmarshal(raw, &n); err != nil || n == nil || *n < 0 || *n > 1<<53-1 || math.Trunc(*n) != *n {
				return nil, daemonProtocolError(field.key + " must be a non-negative safe integer")
			}
			count := int64(*n)
			*field.dest = &count
		}
	}
	for _, field := range []struct {
		key  string
		dest **string
	}{
		{"last_frame_type", &result.LastFrameType},
		{"last_frame_session_id", &result.LastFrameSessionID},
	} {
		if frame.wireObject[field.key] != nil {
			s, err := requireNonEmptyString(frame, field.key)
			if err != nil {
				return nil, err
			}
			*field.dest = &s
		}
	}
	return result, nil
}

func validateControlRequestFrame(frame parsedObject) (daemonProtocolFrame, error) {
	if err := requireOnlyKeys(frame, []string{"type", "request_id", "session_id", "request"}, "control_request frame"); err != nil {
		return nil, err
	}
	id, err := requireNonEmptyString(frame, "request_id")
	if err != nil {
		return nil, err
	}
	sessionID, err := validateOptionalSessionID(frame)
	if err != nil {
		return nil, err
	}
	request, err := requireObject(frame.wireObject["request"], "control request")
	if err != nil {
		return nil, err
	}
	if request.str("type") == "" && request.str("subtype") == "" {
		return nil, daemonProtocolError("control request must have a non-empty string type or subtype")
	}
	return daemonControlRequestFrame{
		Type:       "control_request",
		RequestID:  id,
		SessionID:  sessionID,
		Request:    request.wireObject,
		rawRequest: request.raw,
	}, nil
}

func validateControlResponseFrame(frame parsedObject) (daemonProtocolFrame, error) {
	if err := requireOnlyKeys(frame, []string{"type", "session_id", "response"}, "control_response frame"); err != nil {
		return nil, err
	}
	sessionID, err := validateOptionalSessionID(frame)
	if err != nil {
		return nil, err
	}
	response, err := requireObject(frame.wireObject["response"], "control response")
	if err != nil {
		return nil, err
	}
	id, err := requireNonEmptyString(response, "request_id")
	if err != nil {
		return nil, err
	}
	subtype, err := requireNonEmptyString(response, "subtype")
	if err != nil {
		return nil, err
	}
	result := daemonControlResponseFrame{Type: "control_response", SessionID: sessionID}
	if subtype == "success" {
		for _, key := range []string{"error", "code", "retryable", "details"} {
			if response.wireObject[key] != nil {
				return nil, daemonProtocolError("success control response must not include error fields")
			}
		}
		if err := requireOnlyKeys(response, []string{"subtype", "request_id", "response"}, "success control response"); err != nil {
			return nil, err
		}
		body := daemonControlSuccessResponse{Subtype: subtype, RequestID: id}
		if raw := response.wireObject["response"]; raw != nil {
			value, err := requireObject(raw, "success response result")
			if err != nil {
				return nil, err
			}
			body.Response = value.wireObject
			body.rawResponse = value.raw
		}
		result.Response = body
		return result, nil
	}
	if subtype != "error" {
		return nil, daemonProtocolError("unknown control response subtype: " + subtype)
	}
	if response.wireObject["response"] != nil {
		return nil, daemonProtocolError("error control response must not include response")
	}
	if err := requireOnlyKeys(response, []string{"subtype", "request_id", "error", "code", "retryable", "details", "pending_permission_requests"}, "error control response"); err != nil {
		return nil, err
	}
	body := daemonControlErrorResponse{Subtype: subtype, RequestID: id}
	body.Error, err = requireNonEmptyString(response, "error")
	if err != nil {
		return nil, err
	}
	if response.wireObject["code"] != nil {
		code, err := requireNonEmptyString(response, "code")
		if err != nil {
			return nil, err
		}
		body.Code = &code
	}
	if response.wireObject["retryable"] != nil {
		retryable, err := requireBoolean(response, "retryable")
		if err != nil {
			return nil, err
		}
		body.Retryable = &retryable
	}
	if raw := response.wireObject["details"]; raw != nil {
		details, err := requireObject(raw, "control response details")
		if err != nil {
			return nil, err
		}
		body.Details = details.wireObject
	}
	if raw := response.wireObject["pending_permission_requests"]; raw != nil {
		if raw[0] != '[' {
			return nil, daemonProtocolError("pending_permission_requests must be an array")
		}
		body.PendingPermissionRequests = raw
	}
	result.Response = body
	return result, nil
}

// -------------------------------------------------------------------------
// TS 适配层: src/daemon/protocol.ts  requireArrayResult
// -------------------------------------------------------------------------
// 只在此校验信封字段。元素的具名结构由既有协议解码器负责。
func requireArrayResult[T daemonCommandResult](raw json.RawMessage, method, key string) (daemonCommandResult, error) {
	if _, err := requireArrayResultField(raw, method, key); err != nil {
		return nil, err
	}
	return decodeDaemonQueryResult[T](raw, method+" response")
}

func requireArrayResultField(raw json.RawMessage, method, key string) (json.RawMessage, error) {
	name := method + " response"
	value, err := requireObject(raw, name)
	if err != nil {
		return nil, err
	}
	if err := requireOnlyKeys(value, []string{key}, name); err != nil {
		return nil, err
	}
	item := value.wireObject[key]
	if len(item) == 0 || item[0] != '[' {
		return nil, daemonProtocolError(name + " " + key + " must be an array")
	}
	return item, nil
}

var businessLabelPattern = regexp.MustCompile(`^[a-zA-Z0-9_.-]{1,128}$`)

// -------------------------------------------------------------------------
// TS 适配层: src/daemon/protocol.ts  snapshotQueryBusiness
// -------------------------------------------------------------------------
// Go 的具名输入限制成员集合。返回快照以隔离创建后修改的调用方指针。
func SnapshotQueryBusiness(business *types.BusinessOptions) (map[string]any, error) {
	if business == nil {
		return nil, nil
	}
	snapshot := make(map[string]any, 2)
	if business.Type != nil || business.ModelKey == nil {
		if business.Type == nil || !businessLabelPattern.MatchString(*business.Type) {
			return nil, errors.New("invalid business.type")
		}
		snapshot["type"] = *business.Type
	}
	if business.ModelKey != nil {
		key := *business.ModelKey
		if key == "" || utf16Length(key) > 256 || strings.ContainsAny(key, utils.ECMAScriptWhitespace) {
			return nil, errors.New("invalid business.model_key")
		}
		snapshot["model_key"] = key
	}
	return snapshot, nil
}

func utf16Length(value string) int {
	length := 0
	for _, character := range value {
		length += utf16.RuneLen(character)
	}
	return length
}

// -------------------------------------------------------------------------
// TS 适配层: src/daemon/protocol.ts  validateDaemonSessionInfo
// -------------------------------------------------------------------------
// 校验原始对象后返回具名结果，避免调用方再次解码同一会话。
func validateDaemonSessionInfo(raw json.RawMessage, name string) (daemonSessionInfo, error) {
	var info daemonSessionInfo
	value, err := requireObject(raw, name)
	if err != nil {
		return info, err
	}
	if err := requireOnlyKeys(value, []string{"local_session_id", "title", "cwd", "state", "created_at", "updated_at"}, name); err != nil {
		return info, err
	}
	if info.LocalSessionID, err = requireNonEmptyString(value, "local_session_id"); err != nil {
		return info, err
	}
	if value.wireObject["cwd"] != nil {
		cwd, err := requireNonEmptyString(value, "cwd")
		if err != nil {
			return info, err
		}
		info.CWD = &cwd
	}
	if info.Title, err = requireNonEmptyString(value, "title"); err != nil {
		return info, err
	}
	state, err := requireNonEmptyString(value, "state")
	if err != nil {
		return info, err
	}
	info.State = SessionRuntimeState(state)
	switch info.State {
	case
		SessionRuntimeStatePending,
		SessionRuntimeStateReady,
		SessionRuntimeStateInactive,
		SessionRuntimeStateFailed:
	default:
		return info, daemonProtocolError(fmt.Sprintf("%s has invalid state: %s", name, state))
	}
	if info.CreatedAt, err = requireNonEmptyString(value, "created_at"); err != nil {
		return info, err
	}
	info.UpdatedAt, err = requireNonEmptyString(value, "updated_at")
	return info, err
}

func requireOmittedResult(result wireObject, method string) error {
	if result != nil {
		return daemonProtocolError(method + " success must omit response")
	}
	return nil
}

func requireSessionID(frame daemonControlResponseFrame, name string) (string, error) {
	if frame.SessionID == "" {
		return "", daemonProtocolError(name + " requires a valid session_id")
	}
	return frame.SessionID, nil
}

func requireNoSessionID(frame daemonControlResponseFrame, name string) error {
	if frame.SessionID != "" {
		return daemonProtocolError(name + " must not include session_id")
	}
	return nil
}

func validateOptionalSessionID(object parsedObject) (string, error) {
	if object.wireObject["session_id"] == nil {
		return "", nil
	}
	return requireNonEmptyString(object, "session_id")
}

func rejectReservedSessionOrderingFields(frame parsedObject) error {
	for _, field := range []string{"session_epoch", "sequence"} {
		if frame.wireObject[field] != nil {
			return daemonProtocolError(field + " is reserved for daemon-internal Session ordering")
		}
	}
	return nil
}

func isQueryWireType(kind string) bool {
	switch kind {
	case
		"user",
		"assistant",
		"stream_event",
		"tool_progress",
		"result",
		"system",
		"prompt_suggestion",
		"command_lifecycle",
		"control_cancel_request",
		"control_cancel",
		"transcript_mirror":
		return true
	}
	return false
}

// -------------------------------------------------------------------------
// TS 适配层: src/daemon/protocol.ts  requireObject, requireOnlyKeys
// -------------------------------------------------------------------------
// map 供校验器读取字段，原文用于按 Object.keys 的顺序报告第一个未知字段。
type parsedObject struct {
	wireObject
	raw json.RawMessage
}

func requireObject(value json.RawMessage, name string) (parsedObject, error) {
	var fields wireObject
	if err := json.Unmarshal(value, &fields); err != nil || fields == nil {
		return parsedObject{}, daemonProtocolError(name + " must be a JSON object")
	}
	return parsedObject{wireObject: fields, raw: value}, nil
}

func requireNonEmptyString(object parsedObject, key string) (string, error) {
	value := object.str(key)
	if value == "" {
		return "", daemonProtocolError(key + " must be a non-empty string")
	}
	return value, nil
}

func requireBoolean(object parsedObject, key string) (bool, error) {
	switch string(object.wireObject[key]) {
	case "true":
		return true, nil
	case "false":
		return false, nil
	default:
		return false, daemonProtocolError(key + " must be a boolean")
	}
}

func requireStringArray(object parsedObject, key string) ([]string, error) {
	var values []*string
	if err := json.Unmarshal(object.wireObject[key], &values); err != nil || values == nil {
		return nil, daemonProtocolError(key + " must be an array of strings")
	}
	result := make([]string, len(values))
	for i, value := range values {
		if value == nil {
			return nil, daemonProtocolError(key + " must be an array of strings")
		}
		result[i] = *value
	}
	return result, nil
}

func requireOnlyKeys(object parsedObject, allowedKeys []string, name string) error {
	if object.only(allowedKeys...) {
		return nil
	}
	// Object.keys 先枚举升序的数组下标，其余键按首次出现的顺序枚举。
	const maxIndex = 1<<32 - 1
	var smallestIndex uint64 = maxIndex
	var firstName string
	haveName := false
	reader := json.NewDecoder(bytes.NewReader(object.raw))
	_, _ = reader.Token() // requireObject 已确认 JSON 对象完整。
	for reader.More() {
		token, _ := reader.Token()
		key := token.(string)
		var value json.RawMessage
		_ = reader.Decode(&value)
		if slices.Contains(allowedKeys, key) {
			continue
		}
		n, err := strconv.ParseUint(key, 10, 32)
		if err == nil && n < maxIndex && strconv.FormatUint(n, 10) == key {
			smallestIndex = min(smallestIndex, n)
		} else if !haveName {
			firstName, haveName = key, true
		}
	}
	if smallestIndex < maxIndex {
		firstName = strconv.FormatUint(smallestIndex, 10)
	}
	return daemonProtocolError(fmt.Sprintf("%s contains unknown field: %s", name, firstName))
}

func (v wireObject) str(key string) string {
	var s string
	_ = json.Unmarshal(v[key], &s)
	return s
}

func (v wireObject) object(key string) wireObject {
	var o wireObject
	_ = json.Unmarshal(v[key], &o)
	return o
}

func (v wireObject) only(keys ...string) bool {
	for key := range v {
		if !slices.Contains(keys, key) {
			return false
		}
	}
	return true
}

// -------------------------------------------------------------------------
// TS 适配层: src/daemon/protocol.ts  parseDaemonCommandResult
// -------------------------------------------------------------------------
// 版本错误消息使用 JS String(value)，包括缺省字段、非数值和 IEEE 754 溢出的情形。
func daemonProtocolValueString(raw json.RawMessage) string {
	if len(raw) == 0 {
		return "undefined"
	}
	switch raw[0] {
	case '"':
		var value string
		_ = json.Unmarshal(raw, &value)
		return value
	case '{':
		return "[object Object]"
	case '[':
		var items []json.RawMessage
		_ = json.Unmarshal(raw, &items)
		values := make([]string, len(items))
		for i, item := range items {
			if string(item) != "null" {
				values[i] = daemonProtocolValueString(item)
			}
		}
		return strings.Join(values, ",")
	case
		'n',
		't',
		'f':
		return string(raw)
	default:
		value, _ := strconv.ParseFloat(string(raw), 64)
		switch {
		case math.IsInf(value, 1):
			return "Infinity"
		case math.IsInf(value, -1):
			return "-Infinity"
		case value == 0:
			return "0"
		}
		number, _ := json.Marshal(value)
		return string(number)
	}
}
