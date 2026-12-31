// Copyright 2026 Google LLC
// SPDX-License-Identifier: Apache-2.0

package protocol

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/QoderAI/qoder-agent-sdk-go/cn/internal/utils"
)

// -------------------------------------------------------------------------
// TS 适配层: src/protocol/messages.ts  SDKMessage
// -------------------------------------------------------------------------
// 每个具体消息的零值携带固定 JSON 判别值。仅两个入口共享的分支实现 SDKMessageVariant。
type messageTag interface{ JSONLiteral() string }
type wireEvent[T messageTag] struct {
	Type utils.Literal[T] `json:"type"`
}

func (wireEvent[T]) isProtocolMessage()  {}
func (wireEvent[T]) isStdoutMessage()    {}
func (wireEvent[T]) MessageType() string { var t T; return strings.Trim(t.JSONLiteral(), `"`) }

type systemTag struct{}

func (systemTag) JSONLiteral() string { return `"system"` }

type systemEvent[T messageTag] struct {
	wireEvent[systemTag]
	Subtype utils.Literal[T] `json:"subtype"`
}

func (systemEvent[T]) SystemSubtype() string { var t T; return strings.Trim(t.JSONLiteral(), `"`) }

type sharedSDKEvent struct{}

func (sharedSDKEvent) SDKMessageVariant() {}

// -------------------------------------------------------------------------
// TS 适配层: src/query/query-runner.ts  QueryRunner.notifyAuthExpiredIfNeeded
// -------------------------------------------------------------------------
// CLI 的 auth_status 不属于 TS 公开联合。保留原帧，供 SDK 通知宿主并交付该事件。
type authStatusMessage struct {
	wireEvent[authStatusMessage]
	sharedSDKEvent
	data json.RawMessage
}

func (authStatusMessage) JSONLiteral() string { return `"auth_status"` }

func (m *authStatusMessage) UnmarshalJSON(data []byte) error {
	m.data = append(m.data[:0], data...)
	return nil
}

func (m authStatusMessage) MarshalJSON() ([]byte, error) { return m.data, nil }

type SDKAssistantMessage struct {
	wireEvent[SDKAssistantMessage]
	sharedSDKEvent
	Message                   BetaMessage               `json:"message"`
	ParentToolUseID           *string                   `json:"parent_tool_use_id"`
	IsAPIErrorMessage         bool                      `json:"isApiErrorMessage,omitempty"`         // CLI 根据 API 故障合成此消息，结果帧也可能包含错误。
	IsVisibleInTranscriptOnly bool                      `json:"isVisibleInTranscriptOnly,omitempty"` // 仅用于重放压缩保留段，不写回历史。
	RequestID                 *string                   `json:"request_id,omitempty"`                // 显式启用时提供 Qoder 模型请求 ID。
	Error                     *SDKAssistantMessageError `json:"error,omitempty"`
	Aborted                   bool                      `json:"aborted,omitempty"` // 中断发生在结束原因到达前，最后一个内容块可能不完整。
	UUID                      UUID                      `json:"uuid"`
	SessionID                 string                    `json:"session_id"`
}

func (SDKAssistantMessage) JSONLiteral() string { return `"assistant"` }

// -------------------------------------------------------------------------
// TS 适配层: src/protocol/messages.ts  SDKAssistantMessage
// -------------------------------------------------------------------------
// 三个可选字面量标记只可能为 true，Go 的 false 编码为字段缺省。
func (m *SDKAssistantMessage) UnmarshalJSON(data []byte) error {
	type fields SDKAssistantMessage
	var wire struct {
		fields
		IsAPIErrorMessage         json.RawMessage `json:"isApiErrorMessage"`
		IsVisibleInTranscriptOnly json.RawMessage `json:"isVisibleInTranscriptOnly"`
		Aborted                   json.RawMessage `json:"aborted"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	for _, raw := range []json.RawMessage{wire.IsAPIErrorMessage, wire.IsVisibleInTranscriptOnly, wire.Aborted} {
		if raw != nil && string(raw) != "true" {
			return fmt.Errorf("assistant message flag must be true or absent, got %s", raw)
		}
	}
	wire.fields.IsAPIErrorMessage = wire.IsAPIErrorMessage != nil
	wire.fields.IsVisibleInTranscriptOnly = wire.IsVisibleInTranscriptOnly != nil
	wire.fields.Aborted = wire.Aborted != nil
	*m = SDKAssistantMessage(wire.fields)
	return nil
}

type trueTag struct{}

func (trueTag) JSONLiteral() string { return "true" }

type SDKToolNonExecutionKind string

const (
	SDKToolNonExecutionUserRejected         SDKToolNonExecutionKind = "user-rejected"
	SDKToolNonExecutionPermissionRule       SDKToolNonExecutionKind = "permission-rule"
	SDKToolNonExecutionAutomodeBlocked      SDKToolNonExecutionKind = "automode-blocked"
	SDKToolNonExecutionAutomodeUnavailable  SDKToolNonExecutionKind = "automode-unavailable"
	SDKToolNonExecutionAutomodeParsingError SDKToolNonExecutionKind = "automode-parsing-error"
	SDKToolNonExecutionInterrupted          SDKToolNonExecutionKind = "interrupted"
	SDKToolNonExecutionCancelled            SDKToolNonExecutionKind = "cancelled"
)

// SDKToolResultMeta 是工具未执行完毕时随结果交付的展示元数据，位于模型消息的外层。
type SDKToolResultMeta struct {
	ID               string                  `json:"id"`
	NonExecutionKind SDKToolNonExecutionKind `json:"non_execution_kind"`
	UserFeedback     *string                 `json:"user_feedback,omitempty"`
}

// SDKMessageOrigin 是产生消息的公开来源。内部协调元数据不在消息中。
type SDKMessageOrigin interface{ isMessageOrigin() }
type SDKTaskNotificationOrigin struct {
	Kind utils.Literal[SDKTaskNotificationOrigin] `json:"kind"`
}

func (SDKTaskNotificationOrigin) JSONLiteral() string { return `"task-notification"` }
func (SDKTaskNotificationOrigin) isMessageOrigin()    {}

type SDKPeerOrigin struct {
	Kind         utils.Literal[SDKPeerOrigin] `json:"kind"`
	From         *string                      `json:"from,omitempty"`
	SenderTaskID *string                      `json:"senderTaskId,omitempty"`
	Name         *string                      `json:"name,omitempty"`
	Body         *string                      `json:"body,omitempty"`
}

func (SDKPeerOrigin) JSONLiteral() string { return `"peer"` }
func (SDKPeerOrigin) isMessageOrigin()    {}

type SDKHumanOrigin struct {
	Kind utils.Literal[SDKHumanOrigin] `json:"kind"`
}

func (SDKHumanOrigin) JSONLiteral() string { return `"human"` }
func (SDKHumanOrigin) isMessageOrigin()    {}

type SDKBridgeOrigin struct {
	Kind      utils.Literal[SDKBridgeOrigin] `json:"kind"`
	SessionID *string                        `json:"sessionId,omitempty"` // bridge 上游会话。
}

func (SDKBridgeOrigin) JSONLiteral() string { return `"bridge"` }
func (SDKBridgeOrigin) isMessageOrigin()    {}

func DecodeSDKMessageOrigin(data []byte) (SDKMessageOrigin, error) {
	var tag struct {
		Kind string `json:"kind"`
	}
	if err := json.Unmarshal(data, &tag); err != nil {
		return nil, err
	}
	var origin SDKMessageOrigin
	switch tag.Kind {
	case "task-notification":
		origin = new(SDKTaskNotificationOrigin)
	case "peer":
		origin = new(SDKPeerOrigin)
	case "human":
		origin = new(SDKHumanOrigin)
	case "bridge":
		origin = new(SDKBridgeOrigin)
	default:
		return nil, fmt.Errorf("unknown SDK message origin %q", tag.Kind)
	}
	if err := json.Unmarshal(data, origin); err != nil {
		return nil, err
	}
	return origin, nil
}

// -------------------------------------------------------------------------
// TS 适配层: src/protocol/messages.ts  SDKMessageOrigin
// -------------------------------------------------------------------------
// 先按嵌套的 kind 选择来源，随后把具名消息字段直接解码到临时副本。
func decodeOriginMessage(data []byte, fields any, origin *SDKMessageOrigin, code *SDKResultErrorCode) error {
	var wire struct {
		Origin    json.RawMessage `json:"origin"`
		ErrorCode json.RawMessage `json:"error_code"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	if wire.Origin != nil {
		value, err := DecodeSDKMessageOrigin(wire.Origin)
		if err != nil {
			return err
		}
		*origin = value
	}
	if code != nil && len(wire.ErrorCode) > 0 {
		switch wire.ErrorCode[0] {
		case '"':
			*code = new(StringResultErrorCode)
		case '-', '0', '1', '2', '3', '4', '5', '6', '7', '8', '9':
			*code = new(NumericResultErrorCode)
		default:
			return fmt.Errorf("result error_code must be a string or number")
		}
	}
	return json.Unmarshal(data, fields)
}

type SDKSelectedSkill struct {
	Name      string  `json:"name"`
	Arguments *string `json:"arguments,omitempty"`
}

// -------------------------------------------------------------------------
// TS 适配层: src/protocol/messages.ts  SDKUserMessage.priority, SDKUserMessageReplay.priority
// -------------------------------------------------------------------------
// 消息优先级使用相同的字面量联合。
type SDKMessagePriority = utils.StringEnum[sdkMessagePriorityValues]

type sdkMessagePriorityValues struct{}

func (sdkMessagePriorityValues) StringEnumValues() []string {
	return []string{"now", "next", "later"}
}

type SDKUserMessage struct {
	wireEvent[userTag]
	Message         MessageParam         `json:"message"`
	ParentToolUseID *string              `json:"parent_tool_use_id"`
	CustomContext   *map[string]string   `json:"custom_context,omitempty"`
	ExtraHeaders    *map[string]string   `json:"extra_headers,omitempty"`   // 此输入的首次模型请求和重试使用相同的附加请求头。
	Extra           *map[string]any      `json:"extra,omitempty"`           // 遥测时间使用 Unix 毫秒。
	ClientComposed  *bool                `json:"client_composed,omitempty"` // true 表示客户端已解析斜杠命令，CLI 按字面文本处理开头的斜杠。
	SelectedSkills  *[]SDKSelectedSkill  `json:"selected_skills,omitempty"` // 处理输入前需激活的用户指定技能。
	FileAttachments *[]SDKFileAttachment `json:"file_attachments,omitempty"`
	IsSynthetic     *bool                `json:"isSynthetic,omitempty"`
	Origin          SDKMessageOrigin     `json:"origin,omitempty"`
	ToolUseResult   json.RawMessage      `json:"tool_use_result,omitempty"`
	ToolResultMeta  *[]SDKToolResultMeta `json:"tool_result_meta,omitempty"`
	Priority        *SDKMessagePriority  `json:"priority,omitempty"`    // next 默认在安全边界注入，now 中断当前轮，later 等待空闲。
	ShouldQuery     *bool                `json:"shouldQuery,omitempty"` // false 表示空闲时不启动助手轮次；仍按优先级交付。
	Timestamp       *string              `json:"timestamp,omitempty"`
	UUID            *UUID                `json:"uuid,omitempty"`
	SessionID       *string              `json:"session_id,omitempty"`
}
type userTag struct{}

func (userTag) JSONLiteral() string { return `"user"` }

// -------------------------------------------------------------------------
// TS 适配层: src/protocol/messages.ts  SDKUserMessage.extra
// -------------------------------------------------------------------------
// 扩展字段使用 json.Number 解码，保留大整数以及嵌套对象和数组中的数字。
type sdkUserMessageExtra map[string]any

func (extra *sdkUserMessageExtra) UnmarshalJSON(data []byte) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	return decoder.Decode((*map[string]any)(extra))
}

func decodeSDKMessagePriority(data json.RawMessage) (*SDKMessagePriority, error) {
	if data == nil {
		return nil, nil
	}
	var priority SDKMessagePriority
	if err := json.Unmarshal(data, &priority); err != nil {
		return nil, err
	}
	return &priority, nil
}

func (m *SDKUserMessage) UnmarshalJSON(data []byte) error {
	type fields SDKUserMessage
	var wire struct {
		fields
		Extra    *sdkUserMessageExtra `json:"extra"`
		Priority json.RawMessage      `json:"priority"`
	}
	if err := decodeOriginMessage(data, &wire, &wire.fields.Origin, nil); err != nil {
		return err
	}
	priority, err := decodeSDKMessagePriority(wire.Priority)
	if err != nil {
		return err
	}
	wire.fields.Priority = priority
	wire.fields.Extra = (*map[string]any)(wire.Extra)
	*m = SDKUserMessage(wire.fields)
	return nil
}

type SDKUserMessageReplay struct {
	wireEvent[userTag]
	Message         MessageParam           `json:"message"`
	ParentToolUseID *string                `json:"parent_tool_use_id"`
	SelectedSkills  *[]SDKSelectedSkill    `json:"selected_skills,omitempty"`
	FileAttachments *[]SDKFileAttachment   `json:"file_attachments,omitempty"`
	IsSynthetic     *bool                  `json:"isSynthetic,omitempty"`
	Origin          SDKMessageOrigin       `json:"origin,omitempty"`
	ToolUseResult   json.RawMessage        `json:"tool_use_result,omitempty"`
	ToolResultMeta  *[]SDKToolResultMeta   `json:"tool_result_meta,omitempty"`
	Priority        *SDKMessagePriority    `json:"priority,omitempty"`
	ShouldQuery     *bool                  `json:"shouldQuery,omitempty"`
	Timestamp       *string                `json:"timestamp,omitempty"`
	UUID            UUID                   `json:"uuid"`
	SessionID       string                 `json:"session_id"`
	IsReplay        utils.Literal[trueTag] `json:"isReplay"`
}

type resultTag struct{}

func (m *SDKUserMessageReplay) UnmarshalJSON(data []byte) error {
	type fields SDKUserMessageReplay
	var wire struct {
		fields
		Priority json.RawMessage `json:"priority"`
	}
	if err := decodeOriginMessage(data, &wire, &wire.fields.Origin, nil); err != nil {
		return err
	}
	priority, err := decodeSDKMessagePriority(wire.Priority)
	if err != nil {
		return err
	}
	wire.fields.Priority = priority
	*m = SDKUserMessageReplay(wire.fields)
	return nil
}

func (resultTag) JSONLiteral() string { return `"result"` }

// SDKResultErrorCode 保留字符串和数值两种业务错误码，缺省时结果中的 ErrorCode 为 nil。
type SDKResultErrorCode interface{ isResultErrorCode() }
type NumericResultErrorCode float64
type StringResultErrorCode string

func (NumericResultErrorCode) isResultErrorCode() {}
func (StringResultErrorCode) isResultErrorCode()  {}

type SDKResultSuccess struct {
	wireEvent[resultTag]
	sharedSDKEvent
	Subtype           utils.Literal[SDKResultSuccess] `json:"subtype"`
	DurationMS        int64                           `json:"duration_ms"`
	DurationAPIMS     int64                           `json:"duration_api_ms"`
	IsError           bool                            `json:"is_error"`
	NumTurns          int                             `json:"num_turns"`
	Result            string                          `json:"result"`
	StopReason        *string                         `json:"stop_reason"` // 模型最后一次回复的结束原因。
	TotalCostUSD      float64                         `json:"total_cost_usd"`
	TotalCredits      *float64                        `json:"total_credits,omitempty"` // 会话累计 Qoder 积分。
	Usage             NonNullableUsage                `json:"usage"`
	ModelUsage        map[string]ModelUsage           `json:"modelUsage"`
	PermissionDenials []SDKPermissionDenial           `json:"permission_denials"`
	ErrorCode         SDKResultErrorCode              `json:"error_code,omitempty"` // 业务错误码可以是数值或字符串。
	DeferredToolUse   json.RawMessage                 `json:"deferred_tool_use,omitempty"`
	TerminalReason    json.RawMessage                 `json:"terminal_reason,omitempty"` // 字符串或 null。旧 CLI 可缺省。hook_stopped 表示钩子已终止本轮。
	FastModeState     *FastModeState                  `json:"fast_mode_state,omitempty"`
	Origin            SDKMessageOrigin                `json:"origin,omitempty"`
	UUID              UUID                            `json:"uuid"`
	SessionID         string                          `json:"session_id"`
}

func (SDKResultSuccess) JSONLiteral() string { return `"success"` }
func (SDKResultSuccess) isResultMessage()    {}
func (m *SDKResultSuccess) UnmarshalJSON(data []byte) error {
	type fields SDKResultSuccess
	var value fields
	if err := decodeOriginMessage(data, &value, &value.Origin, &value.ErrorCode); err != nil {
		return err
	}
	*m = SDKResultSuccess(value)
	return nil
}

type SDKResultError struct {
	wireEvent[resultTag]
	sharedSDKEvent
	Subtype           string                `json:"subtype"` // error_during_execution、error_max_turns 或 error_max_budget_usd。
	DurationMS        int64                 `json:"duration_ms"`
	DurationAPIMS     int64                 `json:"duration_api_ms"`
	IsError           bool                  `json:"is_error"`
	NumTurns          int                   `json:"num_turns"`
	StopReason        *string               `json:"stop_reason"`
	TotalCostUSD      float64               `json:"total_cost_usd"`
	TotalCredits      *float64              `json:"total_credits,omitempty"` // 会话累计 Qoder 积分。
	Usage             NonNullableUsage      `json:"usage"`
	ModelUsage        map[string]ModelUsage `json:"modelUsage"`
	PermissionDenials []SDKPermissionDenial `json:"permission_denials"`
	Errors            []string              `json:"errors"`
	ErrorMessage      *string               `json:"error_message,omitempty"` // 服务端业务说明，区别于 CLI 展示文案。
	ErrorCode         SDKResultErrorCode    `json:"error_code,omitempty"`
	TerminalReason    json.RawMessage       `json:"terminal_reason,omitempty"`
	FastModeState     *FastModeState        `json:"fast_mode_state,omitempty"`
	Origin            SDKMessageOrigin      `json:"origin,omitempty"`
	UUID              UUID                  `json:"uuid"`
	SessionID         string                `json:"session_id"`
}

func (SDKResultError) isResultMessage() {}
func (m *SDKResultError) UnmarshalJSON(data []byte) error {
	type fields SDKResultError
	var value fields
	if err := decodeOriginMessage(data, &value, &value.Origin, &value.ErrorCode); err != nil {
		return err
	}
	*m = SDKResultError(value)
	return nil
}

type SDKFileAttachment struct {
	FileID       string `json:"file_id"`
	RelativePath string `json:"relative_path"`
}
type SDKResultMessage interface {
	SDKMessage
	SDKMessageVariant()
	isResultMessage()
}

type SDKSystemMessage struct {
	systemEvent[SDKSystemMessage]
	Agents          *[]string    `json:"agents,omitempty"`
	APIKeySource    ApiKeySource `json:"apiKeySource"`
	QodercliVersion string       `json:"qodercli_version"`
	ProtocolVersion *string      `json:"protocol_version,omitempty"` // 旧 CLI 的握手可能缺少线协议版本。
	CWD             string       `json:"cwd"`
	Tools           []string     `json:"tools"`
	MCPServers      []struct {
		Name   string `json:"name"`
		Status string `json:"status"`
	} `json:"mcp_servers"`
	Model          string         `json:"model"`
	PermissionMode PermissionMode `json:"permissionMode"`
	SlashCommands  []string       `json:"slash_commands"`
	OutputStyle    string         `json:"output_style"`
	Skills         []string       `json:"skills"`
	Plugins        []PluginInfo   `json:"plugins"`
	Capabilities   *[]string      `json:"capabilities,omitempty"` // CLI 公告的开放能力集，忽略未知项。
	FastModeState  *FastModeState `json:"fast_mode_state,omitempty"`
	UUID           UUID           `json:"uuid"`
	SessionID      string         `json:"session_id"`
}

func (SDKSystemMessage) JSONLiteral() string { return `"init"` }

// SDKPermissionPolicy 记录当前全局禁止的模式，可为空，不改变会话已选模式。
type SDKPermissionPolicy struct {
	DisabledModes        []PermissionMode           `json:"disabledModes"`
	DisabledModeMessages *map[PermissionMode]string `json:"disabledModeMessages,omitempty"`
}
type SDKPermissionPolicyMessage struct {
	systemEvent[SDKPermissionPolicyMessage]
	sharedSDKEvent
	PermissionPolicy SDKPermissionPolicy `json:"permissionPolicy"` // 完整替换快照。
	UUID             UUID                `json:"uuid"`
	SessionID        string              `json:"session_id"`
}

func (SDKPermissionPolicyMessage) JSONLiteral() string { return `"permission_policy"` }

type SDKPartialAssistantMessage struct {
	wireEvent[SDKPartialAssistantMessage]
	sharedSDKEvent
	Event           BetaRawMessageStreamEvent `json:"event"`
	ParentToolUseID *string                   `json:"parent_tool_use_id"`
	UUID            UUID                      `json:"uuid"`
	SessionID       string                    `json:"session_id"`
}

func (SDKPartialAssistantMessage) JSONLiteral() string { return `"stream_event"` }

type compactUsage = struct {
	ContextUsageRatio *float64 `json:"context_usage_ratio,omitempty"`
	Credits           *float64 `json:"credits,omitempty"` // 缺省表示未知。
}
type SDKCompactBoundaryMessage struct {
	systemEvent[SDKCompactBoundaryMessage]
	sharedSDKEvent
	CompactMetadata struct {
		Trigger          string `json:"trigger"` // manual 或 auto。
		PreTokens        int    `json:"pre_tokens"`
		PreservedSegment *struct {
			HeadUUID   UUID `json:"head_uuid"`
			AnchorUUID UUID `json:"anchor_uuid"`
			TailUUID   UUID `json:"tail_uuid"`
		} `json:"preserved_segment,omitempty"`
	} `json:"compact_metadata"`
	Usage           *compactUsage `json:"usage,omitempty"`           // 包含压缩失败尝试和重试的累计用量。
	ModelRequestIDs *[]string     `json:"modelRequestIds,omitempty"` // 压缩请求的费用去重和归因标识。
	AgentID         *string       `json:"agent_id,omitempty"`
	UUID            UUID          `json:"uuid"`
	SessionID       string        `json:"session_id"`
}

func (SDKCompactBoundaryMessage) JSONLiteral() string { return `"compact_boundary"` }

type SDKStatusMessage struct {
	systemEvent[SDKStatusMessage]
	Status          SDKStatus       `json:"status"`
	PermissionMode  *PermissionMode `json:"permissionMode,omitempty"`
	Usage           *compactUsage   `json:"usage,omitempty"`
	ModelRequestIDs *[]string       `json:"modelRequestIds,omitempty"`
	AgentID         *string         `json:"agent_id,omitempty"`
	UUID            UUID            `json:"uuid"`
	SessionID       string          `json:"session_id"`
}

func (SDKStatusMessage) JSONLiteral() string { return `"status"` }

// -------------------------------------------------------------------------
// TS 适配层: src/protocol/messages.ts  SDKStatusMessage.status
// -------------------------------------------------------------------------
// status 必须出现，null 表示当前没有压缩任务。
func (m *SDKStatusMessage) UnmarshalJSON(data []byte) error {
	type fields SDKStatusMessage
	var value fields
	if err := utils.UnmarshalJSONObjectWithRequiredFields(data, &value, "status"); err != nil {
		return err
	}
	*m = SDKStatusMessage(value)
	return nil
}

type SDKAPIRetryMessage struct {
	systemEvent[SDKAPIRetryMessage]
	sharedSDKEvent
	Attempt      int                      `json:"attempt"`
	MaxRetries   int                      `json:"max_retries"`
	RetryDelayMS int64                    `json:"retry_delay_ms"`
	ErrorStatus  *int                     `json:"error_status"`
	Error        SDKAssistantMessageError `json:"error"`
	UUID         UUID                     `json:"uuid"`
	SessionID    string                   `json:"session_id"`
}

func (SDKAPIRetryMessage) JSONLiteral() string { return `"api_retry"` }

// SDKModelQueueStatusMessage 描述 CLI 等待模型容量及其重试的进度。
type SDKModelQueueStatusMessage struct {
	systemEvent[SDKModelQueueStatusMessage]
	sharedSDKEvent
	Status       string  `json:"status"` // queued 或 ready。
	RequestID    string  `json:"request_id"`
	RequestSetID string  `json:"request_set_id"`
	ModelKey     string  `json:"model_key"`
	QueueType    *string `json:"queue_type,omitempty"`
	QueueCount   *int    `json:"queue_count,omitempty"`
	// TS 适配层: src/protocol/messages.ts  SDKModelQueueStatusMessage
	// 保留服务端等待时间和配置预算的毫秒小数。
	WaitTimeMS         *float64 `json:"wait_time_ms,omitempty"`
	QueueWaitElapsedMS *float64 `json:"queue_wait_elapsed_ms,omitempty"`
	QueueMaxWaitMS     *float64 `json:"queue_max_wait_ms,omitempty"`
	ServiceAvailable   *bool    `json:"service_available,omitempty"`
	UUID               UUID     `json:"uuid"`
	SessionID          string   `json:"session_id"`
}

func (SDKModelQueueStatusMessage) JSONLiteral() string { return `"model_queue_status"` }

type SDKControlRequestProgressMessage struct {
	systemEvent[SDKControlRequestProgressMessage]
	sharedSDKEvent
	RequestID    string          `json:"request_id"`
	Status       string          `json:"status"` // SDK 旁路提问的 started 或 api_retry 进度。
	Attempt      *int            `json:"attempt,omitempty"`
	MaxRetries   *int            `json:"max_retries,omitempty"`
	RetryDelayMS *int64          `json:"retry_delay_ms,omitempty"`
	ErrorStatus  json.RawMessage `json:"error_status,omitempty"` // 数字或 null。
	UUID         UUID            `json:"uuid"`
	SessionID    string          `json:"session_id"`
}

func (SDKControlRequestProgressMessage) JSONLiteral() string { return `"control_request_progress"` }

type SDKCommandLifecycleMessage struct {
	wireEvent[SDKCommandLifecycleMessage]
	sharedSDKEvent
	CommandUUID string `json:"command_uuid"`
	State       string `json:"state"` // queued、started、completed、cancelled 或 discarded。
	UUID        UUID   `json:"uuid"`
	SessionID   string `json:"session_id"`
}

func (SDKCommandLifecycleMessage) JSONLiteral() string { return `"command_lifecycle"` }

// SDKHookDiagnosticsMessage 在后台替换上一份静态配置诊断。complete 且无条目表示现有检查没有发现问题。
type SDKHookDiagnosticsMessage struct {
	systemEvent[SDKHookDiagnosticsMessage]
	sharedSDKEvent
	ReadStatus  string `json:"read_status"` // complete、partial 或 failed。
	CheckedAt   string `json:"checked_at"`
	Diagnostics []struct {
		Code    string  `json:"code"` // hook_validation_error、settings_load_error、plugin_hook_load_error 或 hook_reload_error。
		Message string  `json:"message"`
		Event   *string `json:"event,omitempty"`
		Field   *string `json:"field,omitempty"`
		HookRef *string `json:"hook_ref,omitempty"` // 随配置项变化的不透明引用。
	} `json:"diagnostics"`
	UUID      UUID   `json:"uuid"`
	SessionID string `json:"session_id"`
}

func (SDKHookDiagnosticsMessage) JSONLiteral() string { return `"hook_diagnostics"` }

type SDKHookStartedMessage struct {
	systemEvent[SDKHookStartedMessage]
	sharedSDKEvent
	HookID    string `json:"hook_id"`
	HookName  string `json:"hook_name"`
	HookEvent string `json:"hook_event"`
	UUID      UUID   `json:"uuid"`
	SessionID string `json:"session_id"`
}

func (SDKHookStartedMessage) JSONLiteral() string { return `"hook_started"` }

type SDKHookProgressMessage struct {
	systemEvent[SDKHookProgressMessage]
	sharedSDKEvent
	HookID    string `json:"hook_id"`
	HookName  string `json:"hook_name"`
	HookEvent string `json:"hook_event"`
	Stdout    string `json:"stdout"`
	Stderr    string `json:"stderr"`
	Output    string `json:"output"`
	UUID      UUID   `json:"uuid"`
	SessionID string `json:"session_id"`
}

func (SDKHookProgressMessage) JSONLiteral() string { return `"hook_progress"` }

type SDKHookResponseMessage struct {
	systemEvent[SDKHookResponseMessage]
	sharedSDKEvent
	HookID    string `json:"hook_id"`
	HookName  string `json:"hook_name"`
	HookEvent string `json:"hook_event"`
	Output    string `json:"output"`
	Stdout    string `json:"stdout"`
	Stderr    string `json:"stderr"`
	ExitCode  *int   `json:"exit_code,omitempty"`
	Outcome   string `json:"outcome"` // success、error 或 cancelled。
	UUID      UUID   `json:"uuid"`
	SessionID string `json:"session_id"`
}

func (SDKHookResponseMessage) JSONLiteral() string { return `"hook_response"` }

type taskUsage = struct {
	TotalTokens *int  `json:"total_tokens,omitempty"`
	ToolUses    int   `json:"tool_uses"`
	DurationMS  int64 `json:"duration_ms"`
}
type SDKTaskNotificationMessage struct {
	systemEvent[SDKTaskNotificationMessage]
	sharedSDKEvent
	TaskID     string     `json:"task_id"`
	ToolUseID  *string    `json:"tool_use_id,omitempty"`
	Status     string     `json:"status"` // completed、failed 或 stopped。
	OutputFile string     `json:"output_file"`
	Summary    string     `json:"summary"`
	Usage      *taskUsage `json:"usage,omitempty"`
	UUID       UUID       `json:"uuid"`
	SessionID  string     `json:"session_id"`
}

func (SDKTaskNotificationMessage) JSONLiteral() string { return `"task_notification"` }

type SDKTaskStartedMessage struct {
	systemEvent[SDKTaskStartedMessage]
	sharedSDKEvent
	TaskID       string    `json:"task_id"`
	ToolUseID    *string   `json:"tool_use_id,omitempty"`
	Description  string    `json:"description"`
	SubagentType *string   `json:"subagent_type,omitempty"`
	TaskType     *string   `json:"task_type,omitempty"`
	WorkflowName *string   `json:"workflow_name,omitempty"`
	Prompt       *string   `json:"prompt,omitempty"`
	Tools        *[]string `json:"tools,omitempty"` // 策略过滤后子代理最终可使用的工具。
	UUID         UUID      `json:"uuid"`
	SessionID    string    `json:"session_id"`
}

func (SDKTaskStartedMessage) JSONLiteral() string { return `"task_started"` }

type SDKTaskProgressMessage struct {
	systemEvent[SDKTaskProgressMessage]
	sharedSDKEvent
	TaskID       string     `json:"task_id"`
	ToolUseID    *string    `json:"tool_use_id,omitempty"`
	Description  string     `json:"description"`
	Usage        *taskUsage `json:"usage,omitempty"`
	LastToolName *string    `json:"last_tool_name,omitempty"`
	SubagentType *string    `json:"subagent_type,omitempty"`
	Summary      *string    `json:"summary,omitempty"`
	UUID         UUID       `json:"uuid"`
	SessionID    string     `json:"session_id"`
}

func (SDKTaskProgressMessage) JSONLiteral() string { return `"task_progress"` }

type SDKTaskUpdatedMessage struct {
	systemEvent[SDKTaskUpdatedMessage]
	sharedSDKEvent
	TaskID string `json:"task_id"`
	Patch  struct {
		Status         *string `json:"status,omitempty"` // pending、running、completed、failed、killed 或 paused。
		Description    *string `json:"description,omitempty"`
		EndTime        *int64  `json:"end_time,omitempty"`
		TotalPausedMS  *int64  `json:"total_paused_ms,omitempty"`
		Error          *string `json:"error,omitempty"`
		IsBackgrounded *bool   `json:"is_backgrounded,omitempty"`
	} `json:"patch"` // 只合并本次变化的字段。
	UUID      UUID   `json:"uuid"`
	SessionID string `json:"session_id"`
}

func (SDKTaskUpdatedMessage) JSONLiteral() string { return `"task_updated"` }

type SDKBackgroundTasksChangedMessage struct {
	systemEvent[SDKBackgroundTasksChangedMessage]
	sharedSDKEvent
	Tasks []struct {
		TaskID      string `json:"task_id"`
		TaskType    string `json:"task_type"`
		Description string `json:"description"`
	} `json:"tasks"` // 完整替换当前后台任务集合。
	UUID      UUID   `json:"uuid"`
	SessionID string `json:"session_id"`
}

func (SDKBackgroundTasksChangedMessage) JSONLiteral() string { return `"background_tasks_changed"` }

// SDKPlanModeChangedMessage 宣告主会话进入或退出计划模式，需要 plan_mode_v1 能力。
type SDKPlanModeChangedMessage struct {
	systemEvent[SDKPlanModeChangedMessage]
	sharedSDKEvent
	PlanMode  SDKPlanModeSnapshot `json:"plan_mode"`
	UUID      UUID                `json:"uuid"`
	SessionID string              `json:"session_id"`
}

func (SDKPlanModeChangedMessage) JSONLiteral() string { return `"plan_mode_changed"` }

// SDKGoalUpdatedMessage 记录目标创建、转向、状态或预算变化，需要 goal_v1 能力。
type SDKGoalUpdatedMessage struct {
	systemEvent[SDKGoalUpdatedMessage]
	sharedSDKEvent
	Goal      SDKGoalSnapshot `json:"goal"`
	Reason    *string         `json:"reason,omitempty"` // 例如 safety-limit 或 blocked。
	UUID      UUID            `json:"uuid"`
	SessionID string          `json:"session_id"`
}

func (SDKGoalUpdatedMessage) JSONLiteral() string { return `"goal_updated"` }

// SDKGoalClearedMessage 记录目标清除，需要 goal_v1 能力。
type SDKGoalClearedMessage struct {
	systemEvent[SDKGoalClearedMessage]
	sharedSDKEvent
	GoalID    string  `json:"goal_id"`
	Reason    *string `json:"reason,omitempty"`
	UUID      UUID    `json:"uuid"`
	SessionID string  `json:"session_id"`
}

func (SDKGoalClearedMessage) JSONLiteral() string { return `"goal_cleared"` }

type SDKSessionStateChangedMessage struct {
	systemEvent[SDKSessionStateChangedMessage]
	sharedSDKEvent
	State     string `json:"state"` // idle、running 或 requires_action。
	UUID      UUID   `json:"uuid"`
	SessionID string `json:"session_id"`
}

func (SDKSessionStateChangedMessage) JSONLiteral() string { return `"session_state_changed"` }

// SDKSessionTitleChangedMessage 只在宿主协商了标题更新能力后交付。
type SDKSessionTitleChangedMessage struct {
	systemEvent[SDKSessionTitleChangedMessage]
	sharedSDKEvent
	Title     string `json:"title"`
	Source    string `json:"source"` // ai 或 custom。
	Revision  int    `json:"revision"`
	UUID      UUID   `json:"uuid"`
	SessionID string `json:"session_id"`
}

func (SDKSessionTitleChangedMessage) JSONLiteral() string { return `"session_title_changed"` }

type SDKFilesPersistedEvent struct {
	systemEvent[SDKFilesPersistedEvent]
	sharedSDKEvent
	Files []struct {
		Filename string `json:"filename"`
		FileID   string `json:"file_id"`
	} `json:"files"`
	Failed []struct {
		Filename string `json:"filename"`
		Error    string `json:"error"`
	} `json:"failed"`
	ProcessedAt string `json:"processed_at"`
	UUID        UUID   `json:"uuid"`
	SessionID   string `json:"session_id"`
}

func (SDKFilesPersistedEvent) JSONLiteral() string { return `"files_persisted"` }

type SDKElicitationCompleteMessage struct {
	systemEvent[SDKElicitationCompleteMessage]
	sharedSDKEvent
	MCPServerName string `json:"mcp_server_name"`
	ElicitationID string `json:"elicitation_id"`
	UUID          UUID   `json:"uuid"`
	SessionID     string `json:"session_id"`
}

func (SDKElicitationCompleteMessage) JSONLiteral() string { return `"elicitation_complete"` }

type SDKQueryMcpServerUpdatedMessage struct {
	systemEvent[SDKQueryMcpServerUpdatedMessage]
	sharedSDKEvent
	ServerID   string          `json:"server_id"`
	ServerName string          `json:"server_name"`
	Change     string          `json:"change"` // tools、resources、prompts 或 status。
	ToolsCount *int            `json:"tools_count,omitempty"`
	Error      *map[string]any `json:"error,omitempty"`
	UUID       UUID            `json:"uuid"`
	SessionID  string          `json:"session_id"`
}

func (SDKQueryMcpServerUpdatedMessage) JSONLiteral() string { return `"query.mcp.server_updated"` }

type SDKQueryMcpResourceUpdatedMessage struct {
	systemEvent[SDKQueryMcpResourceUpdatedMessage]
	sharedSDKEvent
	ServerID   string `json:"server_id"`
	ServerName string `json:"server_name"`
	URI        string `json:"uri"`
	UUID       UUID   `json:"uuid"`
	SessionID  string `json:"session_id"`
}

func (SDKQueryMcpResourceUpdatedMessage) JSONLiteral() string { return `"query.mcp.resource_updated"` }

type SDKPromptSuggestionMessage struct {
	wireEvent[SDKPromptSuggestionMessage]
	sharedSDKEvent
	Suggestion string `json:"suggestion"`
	UUID       UUID   `json:"uuid"`
	SessionID  string `json:"session_id"`
}

func (SDKPromptSuggestionMessage) JSONLiteral() string { return `"prompt_suggestion"` }

type SDKCloudAgentEventMessage struct {
	wireEvent[SDKCloudAgentEventMessage]
	sharedSDKEvent
	Event     string          `json:"event"`
	ID        *string         `json:"id,omitempty"`
	Data      json.RawMessage `json:"data"`
	UUID      UUID            `json:"uuid"`
	SessionID string          `json:"session_id"`
}

func (SDKCloudAgentEventMessage) JSONLiteral() string { return `"cloud_agent_event"` }

type SDKMemoryGenerationMessage struct {
	systemEvent[SDKMemoryGenerationMessage]
	sharedSDKEvent
	Result    MemoryGenerationResult `json:"result"`
	UUID      UUID                   `json:"uuid"`
	SessionID string                 `json:"session_id"`
}

func (SDKMemoryGenerationMessage) JSONLiteral() string { return `"memory_generation"` }

type SDKMemoryConsumptionMessage struct {
	systemEvent[SDKMemoryConsumptionMessage]
	sharedSDKEvent
	Result    MemoryConsumptionResult `json:"result"`
	UUID      UUID                    `json:"uuid"`
	SessionID string                  `json:"session_id"`
}

func (SDKMemoryConsumptionMessage) JSONLiteral() string { return `"memory_consumption"` }

type SDKAgentsMdSizeWarningMessage struct {
	systemEvent[SDKAgentsMdSizeWarningMessage]
	sharedSDKEvent
	Code            utils.Literal[agentsMDSizeCode] `json:"code"`
	Severity        utils.Literal[warningTag]       `json:"severity"`
	TotalBytes      int64                           `json:"total_bytes"`
	ThresholdBytes  int64                           `json:"threshold_bytes"`
	ThresholdSource string                          `json:"threshold_source"` // qcs 或 default。
	Files           []struct {
		Path  string `json:"path"`
		Bytes int64  `json:"bytes"`
	} `json:"files"`
	LoadStatus string                  `json:"load_status"` // complete 或 partial。
	Truncated  utils.Literal[falseTag] `json:"truncated"`
	UUID       string                  `json:"uuid"`
	SessionID  string                  `json:"session_id"`
}

func (SDKAgentsMdSizeWarningMessage) JSONLiteral() string { return `"agents_md_size_warning"` }

type agentsMDSizeCode struct{}

func (agentsMDSizeCode) JSONLiteral() string { return `"AGENTS_MD_SIZE_THRESHOLD_REACHED"` }

type warningTag struct{}

func (warningTag) JSONLiteral() string { return `"warning"` }

type falseTag struct{}

func (falseTag) JSONLiteral() string { return "false" }

type SDKSkillEvolutionMessage struct {
	systemEvent[SDKSkillEvolutionMessage]
	sharedSDKEvent
	Result    SkillEvolutionResult `json:"result"`
	UUID      UUID                 `json:"uuid"`
	SessionID string               `json:"session_id"`
}

func (SDKSkillEvolutionMessage) JSONLiteral() string { return `"skill_evolution"` }

type SDKPermissionDenial struct {
	ToolName           string                         `json:"tool_name"`
	ToolUseID          string                         `json:"tool_use_id"`
	ToolInput          map[string]any                 `json:"tool_input"`
	Message            *string                        `json:"message,omitempty"`
	DecisionReasonType *SDKPermissionDeniedReasonType `json:"decision_reason_type,omitempty"`
	DecisionReason     *string                        `json:"decision_reason,omitempty"`
}
type SDKPermissionDeniedReasonType string

const (
	SDKPermissionDeniedRule                 SDKPermissionDeniedReasonType = "rule"
	SDKPermissionDeniedMode                 SDKPermissionDeniedReasonType = "mode"
	SDKPermissionDeniedSubcommandResults    SDKPermissionDeniedReasonType = "subcommandResults"
	SDKPermissionDeniedPermissionPromptTool SDKPermissionDeniedReasonType = "permissionPromptTool"
	SDKPermissionDeniedHook                 SDKPermissionDeniedReasonType = "hook"
	SDKPermissionDeniedAsyncAgent           SDKPermissionDeniedReasonType = "asyncAgent"
	SDKPermissionDeniedWorkingDir           SDKPermissionDeniedReasonType = "workingDir"
	SDKPermissionDeniedSafetyCheck          SDKPermissionDeniedReasonType = "safetyCheck"
	SDKPermissionDeniedClassifier           SDKPermissionDeniedReasonType = "classifier"
	SDKPermissionDeniedOther                SDKPermissionDeniedReasonType = "other"
)

type SDKPermissionDeniedMessage struct {
	systemEvent[SDKPermissionDeniedMessage]
	sharedSDKEvent
	ToolName           string                         `json:"tool_name"`
	ToolUseID          string                         `json:"tool_use_id"`
	Message            string                         `json:"message"`
	UUID               UUID                           `json:"uuid"`
	SessionID          string                         `json:"session_id"`
	AgentID            *string                        `json:"agent_id,omitempty"`
	DecisionReasonType *SDKPermissionDeniedReasonType `json:"decision_reason_type,omitempty"`
	DecisionReason     *string                        `json:"decision_reason,omitempty"`
}

func (SDKPermissionDeniedMessage) JSONLiteral() string { return `"permission_denied"` }

// -------------------------------------------------------------------------
// TS 适配层: src/protocol/messages.ts  SDKArtifactInfo
// -------------------------------------------------------------------------
// Go 用具名结构复用两个联合分支的公共字段，分支保留各自的 kind 和专属字段。
type SDKArtifactBase struct {
	Path        string `json:"path"`
	DisplayPath string `json:"display_path"`
	Name        string `json:"name"`
	Group       *struct {
		Key  string `json:"key"`
		Name string `json:"name"`
	} `json:"group,omitempty"`
	RelativePath *string `json:"relative_path,omitempty"`
	Size         *int64  `json:"size,omitempty"`
	MIME         *string `json:"mime,omitempty"`
	// TS 适配层: src/protocol/messages.ts  SDKArtifactInfo.mtime
	// CLI 的文件修改时间使用 Unix 毫秒，可能包含亚毫秒部分。
	Mtime *float64 `json:"mtime,omitempty"`
}
type SDKArtifactInfo interface{ isArtifactInfo() }
type SDKChangedArtifactInfo struct {
	SDKArtifactBase
	Kind      utils.Literal[SDKChangedArtifactInfo] `json:"kind"`
	Additions int                                   `json:"additions"`
	Deletions int                                   `json:"deletions"`
	IsNew     bool                                  `json:"is_new"`
}

func (SDKChangedArtifactInfo) JSONLiteral() string { return `"changed"` }
func (SDKChangedArtifactInfo) isArtifactInfo()     {}

type SDKPresentedArtifactInfo struct {
	SDKArtifactBase
	Kind utils.Literal[SDKPresentedArtifactInfo] `json:"kind"`
}

func (SDKPresentedArtifactInfo) JSONLiteral() string { return `"presented"` }
func (SDKPresentedArtifactInfo) isArtifactInfo()     {}

type SDKArtifactUpdateMessage struct {
	systemEvent[SDKArtifactUpdateMessage]
	sharedSDKEvent
	Artifacts []SDKArtifactInfo `json:"artifacts"`
	UUID      string            `json:"uuid"`
	SessionID string            `json:"session_id"`
}

func (SDKArtifactUpdateMessage) JSONLiteral() string { return `"artifacts_update"` }
func (m *SDKArtifactUpdateMessage) UnmarshalJSON(data []byte) error {
	type fields SDKArtifactUpdateMessage
	var wire struct {
		fields
		Artifacts []json.RawMessage `json:"artifacts"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	artifacts := make([]SDKArtifactInfo, 0, len(wire.Artifacts))
	for _, raw := range wire.Artifacts {
		var tag struct {
			Kind string `json:"kind"`
		}
		if err := json.Unmarshal(raw, &tag); err != nil {
			return err
		}
		var item SDKArtifactInfo
		switch tag.Kind {
		case "changed":
			item = new(SDKChangedArtifactInfo)
		case "presented":
			item = new(SDKPresentedArtifactInfo)
		default:
			return fmt.Errorf("unknown artifact kind %q", tag.Kind)
		}
		if err := json.Unmarshal(raw, item); err != nil {
			return err
		}
		artifacts = append(artifacts, item)
	}
	wire.fields.Artifacts = artifacts
	*m = SDKArtifactUpdateMessage(wire.fields)
	return nil
}

// SDKAvailableModelsUpdateMessage 是可用模型的完整快照，宿主重新附加时 daemon 可重放最新快照。
type SDKAvailableModelsUpdateMessage struct {
	systemEvent[SDKAvailableModelsUpdateMessage]
	sharedSDKEvent
	Models       []ModelInfo `json:"models"`
	CurrentModel string      `json:"currentModel"`
	UUID         UUID        `json:"uuid"`
	SessionID    string      `json:"session_id"`
}

func (SDKAvailableModelsUpdateMessage) JSONLiteral() string { return `"available_models_update"` }

// SDKCommandsChangedMessage 完整替换命令目录，已删除的命令会从快照中消失。
type SDKCommandsChangedMessage struct {
	systemEvent[SDKCommandsChangedMessage]
	sharedSDKEvent
	Commands  []SlashCommand `json:"commands"`
	UUID      UUID           `json:"uuid"`
	SessionID string         `json:"session_id"`
}

func (SDKCommandsChangedMessage) JSONLiteral() string { return `"commands_changed"` }

// SDKToolProgressMessage 可附带 shell 输出的有界替换快照。
type SDKToolProgressMessage struct {
	wireEvent[SDKToolProgressMessage]
	sharedSDKEvent
	UUID               string  `json:"uuid"`
	SessionID          string  `json:"session_id"`
	ToolUseID          string  `json:"tool_use_id"`
	ToolName           string  `json:"tool_name"`
	ParentToolUseID    *string `json:"parent_tool_use_id"`
	ElapsedTimeSeconds float64 `json:"elapsed_time_seconds"`
	TaskID             *string `json:"task_id,omitempty"`
	Heartbeat          *bool   `json:"heartbeat,omitempty"`
	ExecutionID        *string `json:"execution_id,omitempty"` // 只有快照通知携带快照身份和顺序。
	ProgressSequence   *int    `json:"progress_sequence,omitempty"`
	Phase              *string `json:"phase,omitempty"` // running 或 ended。
	StartedAtMS        *int64  `json:"started_at_ms,omitempty"`
	ElapsedMS          *int64  `json:"elapsed_ms,omitempty"`
	Output             *string `json:"output,omitempty"`      // UTF-8 预览上限 4096 字节。
	TotalBytes         *int64  `json:"total_bytes,omitempty"` // 总数描述完整输出。
	TotalLines         *int    `json:"total_lines,omitempty"` // 截断且只能估计时省略。
	PreviewTruncated   *bool   `json:"preview_truncated,omitempty"`
	MCP                *struct {
		ServerName string   `json:"server_name"`
		Progress   float64  `json:"progress"`
		Total      *float64 `json:"total,omitempty"`
		Message    *string  `json:"message,omitempty"`
	} `json:"mcp,omitempty"` // 此 tool_use_id 对应的原生 MCP 进度。
}

func (SDKToolProgressMessage) JSONLiteral() string { return `"tool_progress"` }

// SDKCodeModeHostResult 是交付给宿主的原生子工具结果，可保存在 CodeMode 调用增量中。
type SDKCodeModeHostResult struct {
	Content        MessageContent       `json:"content"`
	IsError        *bool                `json:"is_error,omitempty"`
	ToolUseResult  json.RawMessage      `json:"tool_use_result,omitempty"`
	ToolResultMeta *[]SDKToolResultMeta `json:"tool_result_meta,omitempty"`
}

func (r *SDKCodeModeHostResult) UnmarshalJSON(data []byte) error {
	type fields SDKCodeModeHostResult
	var wire struct {
		fields
		Content json.RawMessage `json:"content"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	content, err := decodeMessageContent(wire.Content)
	if err != nil {
		return err
	}
	wire.fields.Content = content
	*r = SDKCodeModeHostResult(wire.fields)
	return nil
}

// -------------------------------------------------------------------------
// TS 适配层: src/protocol/messages.ts  SDKHostToolEnvelope
// -------------------------------------------------------------------------
// 公共信封字段在 SDKHostToolUseMessage 和 SDKHostToolResultMessage 中展开，
// 调用方可以在具名结构体字面量中直接初始化这些字段。systemEvent 承接类型与子类型。
//
// SDKHostToolUseMessage 通知宿主子工具调用。模型用量与停止原因由助手消息报告。
type SDKHostToolUseMessage struct {
	systemEvent[SDKHostToolUseMessage]
	sharedSDKEvent
	CodeModeToolUseID string  `json:"code_mode_tool_use_id"`
	UUID              UUID    `json:"uuid"`
	SessionID         string  `json:"session_id"`
	ParentToolUseID   *string `json:"parent_tool_use_id"`
	Message           struct {
		Role    utils.Literal[SDKAssistantMessage] `json:"role"`
		Content [1]struct {
			Type  utils.Literal[toolUseTag] `json:"type"`
			ID    string                    `json:"id"`
			Name  string                    `json:"name"`
			Input map[string]any            `json:"input"`
		} `json:"content"`
	} `json:"message"`
}

func (SDKHostToolUseMessage) JSONLiteral() string { return `"host_tool_use"` }

func (m *SDKHostToolUseMessage) UnmarshalJSON(data []byte) error {
	type fields SDKHostToolUseMessage
	var value fields
	if err := unmarshalHostToolMessage(data, &value); err != nil {
		return err
	}
	*m = SDKHostToolUseMessage(value)
	return nil
}

type toolUseTag struct{}

func (toolUseTag) JSONLiteral() string { return `"tool_use"` }

type toolResultTag struct{}

func (toolResultTag) JSONLiteral() string { return `"tool_result"` }

// SDKHostToolResultMessage 仅作为子工具结果通知输出。
type SDKHostToolResultMessage struct {
	systemEvent[SDKHostToolResultMessage]
	sharedSDKEvent
	CodeModeToolUseID string               `json:"code_mode_tool_use_id"`
	UUID              UUID                 `json:"uuid"`
	SessionID         string               `json:"session_id"`
	ParentToolUseID   *string              `json:"parent_tool_use_id"`
	ToolUseResult     json.RawMessage      `json:"tool_use_result,omitempty"`
	ToolResultMeta    *[]SDKToolResultMeta `json:"tool_result_meta,omitempty"`
	Message           struct {
		Role    utils.Literal[userTag]    `json:"role"`
		Content [1]SDKHostToolResultBlock `json:"content"`
	} `json:"message"`
}

func (SDKHostToolResultMessage) JSONLiteral() string { return `"host_tool_result"` }

func (m *SDKHostToolResultMessage) UnmarshalJSON(data []byte) error {
	type fields SDKHostToolResultMessage
	var value fields
	if err := unmarshalHostToolMessage(data, &value); err != nil {
		return err
	}
	*m = SDKHostToolResultMessage(value)
	return nil
}

// -------------------------------------------------------------------------
// TS 适配层: src/protocol/messages.ts  SDKHostToolUseMessage.message.content, SDKHostToolResultMessage.message.content
// -------------------------------------------------------------------------
// Go 的 [1]T 解码会补齐空元素或截断多余元素。先检查外层数组恰有一个对象。
func unmarshalHostToolMessage(data []byte, value any) error {
	var wire struct {
		Message struct {
			Content []json.RawMessage `json:"content"`
		} `json:"message"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	content := wire.Message.Content
	if len(content) != 1 || bytes.Equal(content[0], []byte("null")) {
		return fmt.Errorf("host tool message content requires exactly one non-null block")
	}
	return json.Unmarshal(data, value)
}

type SDKHostToolResultBlock struct {
	Type      utils.Literal[toolResultTag] `json:"type"`
	ToolUseID string                       `json:"tool_use_id"`
	Content   MessageContent               `json:"content"`
	IsError   *bool                        `json:"is_error,omitempty"`
}

func (b *SDKHostToolResultBlock) UnmarshalJSON(data []byte) error {
	type fields SDKHostToolResultBlock
	var wire struct {
		fields
		Content json.RawMessage `json:"content"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	content, err := decodeMessageContent(wire.Content)
	if err != nil {
		return err
	}
	wire.fields.Content = content
	*b = SDKHostToolResultBlock(wire.fields)
	return nil
}

// -------------------------------------------------------------------------
// TS 适配层: src/protocol/messages.ts  SDKMessage
// -------------------------------------------------------------------------
// TS 查询流直接转发尚未声明的系统事件。Go 用具名分支携带原始帧，避免中断查询。
//
// SDKUnknownSystemMessage 是 stdout 上具有未知、非空子类型的系统事件。
type SDKUnknownSystemMessage struct {
	wireEvent[systemTag]
	sharedSDKEvent
	subtype string
	raw     json.RawMessage
}

func (m SDKUnknownSystemMessage) SystemSubtype() string { return m.subtype }

// RawJSON 返回完整事件 JSON 的副本。
func (m SDKUnknownSystemMessage) RawJSON() json.RawMessage { return bytes.Clone(m.raw) }

func (m SDKUnknownSystemMessage) MarshalJSON() ([]byte, error) { return m.RawJSON().MarshalJSON() }

// SDKMessage 是 CLI stdout 上的消息判别联合。SDK 对外入口另含宿主本地事件。
type SDKMessage interface {
	StdoutMessage
	isProtocolMessage()
	MessageType() string
}

// DecodeSDKMessage 先按 type 识别帧，再按 subtype 或 isReplay 识别具体消息。
// 未知的非空 system 子类型以 SDKUnknownSystemMessage 交付。
func DecodeSDKMessage(data []byte) (SDKMessage, error) {
	var tag struct {
		Type     string `json:"type"`
		Subtype  string `json:"subtype"`
		IsReplay bool   `json:"isReplay"`
	}
	if err := json.Unmarshal(data, &tag); err != nil {
		return nil, err
	}
	var m SDKMessage
	switch tag.Type {
	case "auth_status":
		m = new(authStatusMessage)
	case "assistant":
		m = new(SDKAssistantMessage)
	case "user":
		if tag.IsReplay {
			m = new(SDKUserMessageReplay)
		} else {
			m = new(SDKUserMessage)
		}
	case "result":
		switch tag.Subtype {
		case "success":
			m = new(SDKResultSuccess)
		case "error_during_execution", "error_max_turns", "error_max_budget_usd":
			m = new(SDKResultError)
		}
	case "stream_event":
		m = new(SDKPartialAssistantMessage)
	case "tool_progress":
		m = new(SDKToolProgressMessage)
	case "command_lifecycle":
		m = new(SDKCommandLifecycleMessage)
	case "prompt_suggestion":
		m = new(SDKPromptSuggestionMessage)
	case "cloud_agent_event":
		m = new(SDKCloudAgentEventMessage)
	case "system":
		switch tag.Subtype {
		case "init":
			m = new(SDKSystemMessage)
		case "status":
			m = new(SDKStatusMessage)
		case "permission_policy":
			m = new(SDKPermissionPolicyMessage)
		case "permission_denied":
			m = new(SDKPermissionDeniedMessage)
		case "artifacts_update":
			m = new(SDKArtifactUpdateMessage)
		case "available_models_update":
			m = new(SDKAvailableModelsUpdateMessage)
		case "commands_changed":
			m = new(SDKCommandsChangedMessage)
		case "compact_boundary":
			m = new(SDKCompactBoundaryMessage)
		case "api_retry":
			m = new(SDKAPIRetryMessage)
		case "model_queue_status":
			m = new(SDKModelQueueStatusMessage)
		case "control_request_progress":
			m = new(SDKControlRequestProgressMessage)
		case "hook_diagnostics":
			m = new(SDKHookDiagnosticsMessage)
		case "hook_started":
			m = new(SDKHookStartedMessage)
		case "hook_progress":
			m = new(SDKHookProgressMessage)
		case "hook_response":
			m = new(SDKHookResponseMessage)
		case "task_notification":
			m = new(SDKTaskNotificationMessage)
		case "task_started":
			m = new(SDKTaskStartedMessage)
		case "task_progress":
			m = new(SDKTaskProgressMessage)
		case "task_updated":
			m = new(SDKTaskUpdatedMessage)
		case "background_tasks_changed":
			m = new(SDKBackgroundTasksChangedMessage)
		case "session_state_changed":
			m = new(SDKSessionStateChangedMessage)
		case "plan_mode_changed":
			m = new(SDKPlanModeChangedMessage)
		case "goal_updated":
			m = new(SDKGoalUpdatedMessage)
		case "goal_cleared":
			m = new(SDKGoalClearedMessage)
		case "session_title_changed":
			m = new(SDKSessionTitleChangedMessage)
		case "files_persisted":
			m = new(SDKFilesPersistedEvent)
		case "elicitation_complete":
			m = new(SDKElicitationCompleteMessage)
		case "query.mcp.resource_updated":
			m = new(SDKQueryMcpResourceUpdatedMessage)
		case "query.mcp.server_updated":
			m = new(SDKQueryMcpServerUpdatedMessage)
		case "host_tool_use":
			m = new(SDKHostToolUseMessage)
		case "host_tool_result":
			m = new(SDKHostToolResultMessage)
		case "memory_generation":
			m = new(SDKMemoryGenerationMessage)
		case "memory_consumption":
			m = new(SDKMemoryConsumptionMessage)
		case "skill_evolution":
			m = new(SDKSkillEvolutionMessage)
		case "agents_md_size_warning":
			m = new(SDKAgentsMdSizeWarningMessage)
		default:
			if tag.Subtype != "" {
				return &SDKUnknownSystemMessage{subtype: tag.Subtype, raw: bytes.Clone(data)}, nil
			}
		}
	}
	if m == nil {
		return nil, fmt.Errorf("unknown SDK message %q/%q", tag.Type, tag.Subtype)
	}
	if err := json.Unmarshal(data, m); err != nil {
		return nil, err
	}
	return m, nil
}
