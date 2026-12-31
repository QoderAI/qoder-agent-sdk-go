package types

import (
	"bytes"
	"encoding/json"
	"fmt"

	"github.com/QoderAI/qoder-agent-sdk-go/cn/internal/utils"
	"github.com/QoderAI/qoder-agent-sdk-go/cn/protocol"
)

type (
	SDKHostToolUseMessage             = protocol.SDKHostToolUseMessage
	SDKHostToolResultMessage          = protocol.SDKHostToolResultMessage
	SDKCodeModeHostResult             = protocol.SDKCodeModeHostResult
	SDKAssistantMessage               = protocol.SDKAssistantMessage
	SDKArtifactInfo                   = protocol.SDKArtifactInfo
	SDKArtifactUpdateMessage          = protocol.SDKArtifactUpdateMessage
	SDKPermissionPolicy               = protocol.SDKPermissionPolicy
	SDKPermissionPolicyMessage        = protocol.SDKPermissionPolicyMessage
	SDKAvailableModelsUpdateMessage   = protocol.SDKAvailableModelsUpdateMessage
	SDKCommandsChangedMessage         = protocol.SDKCommandsChangedMessage
	SDKUnknownSystemMessage           = protocol.SDKUnknownSystemMessage
	SDKResultSuccess                  = protocol.SDKResultSuccess
	SDKResultError                    = protocol.SDKResultError
	SDKResultMessage                  = protocol.SDKResultMessage
	SDKPartialAssistantMessage        = protocol.SDKPartialAssistantMessage
	SDKCompactBoundaryMessage         = protocol.SDKCompactBoundaryMessage
	SDKAPIRetryMessage                = protocol.SDKAPIRetryMessage
	SDKModelQueueStatusMessage        = protocol.SDKModelQueueStatusMessage
	SDKControlRequestProgressMessage  = protocol.SDKControlRequestProgressMessage
	SDKCommandLifecycleMessage        = protocol.SDKCommandLifecycleMessage
	SDKToolProgressMessage            = protocol.SDKToolProgressMessage
	SDKHookDiagnosticsMessage         = protocol.SDKHookDiagnosticsMessage
	SDKHookStartedMessage             = protocol.SDKHookStartedMessage
	SDKHookProgressMessage            = protocol.SDKHookProgressMessage
	SDKHookResponseMessage            = protocol.SDKHookResponseMessage
	SDKTaskNotificationMessage        = protocol.SDKTaskNotificationMessage
	SDKTaskStartedMessage             = protocol.SDKTaskStartedMessage
	SDKTaskProgressMessage            = protocol.SDKTaskProgressMessage
	SDKTaskUpdatedMessage             = protocol.SDKTaskUpdatedMessage
	SDKBackgroundTasksChangedMessage  = protocol.SDKBackgroundTasksChangedMessage
	SDKSessionStateChangedMessage     = protocol.SDKSessionStateChangedMessage
	SDKPlanModeChangedMessage         = protocol.SDKPlanModeChangedMessage
	SDKSessionTitleChangedMessage     = protocol.SDKSessionTitleChangedMessage
	SDKFilesPersistedEvent            = protocol.SDKFilesPersistedEvent
	SDKElicitationCompleteMessage     = protocol.SDKElicitationCompleteMessage
	SDKQueryMcpServerUpdatedMessage   = protocol.SDKQueryMcpServerUpdatedMessage
	SDKQueryMcpResourceUpdatedMessage = protocol.SDKQueryMcpResourceUpdatedMessage
	SDKPromptSuggestionMessage        = protocol.SDKPromptSuggestionMessage
	SDKCloudAgentEventMessage         = protocol.SDKCloudAgentEventMessage
	SDKMemoryGenerationMessage        = protocol.SDKMemoryGenerationMessage
	SDKMemoryConsumptionMessage       = protocol.SDKMemoryConsumptionMessage
	SDKSkillEvolutionMessage          = protocol.SDKSkillEvolutionMessage
	SDKAgentsMdSizeWarningMessage     = protocol.SDKAgentsMdSizeWarningMessage
	SDKPermissionDenial               = protocol.SDKPermissionDenial
	SDKMessageOrigin                  = protocol.SDKMessageOrigin
	SDKSelectedSkill                  = protocol.SDKSelectedSkill
	SDKToolNonExecutionKind           = protocol.SDKToolNonExecutionKind
	SDKToolResultMeta                 = protocol.SDKToolResultMeta
)

// SDKUserMessage 承载发送给 SDK 会话的用户消息。
//
// ClientComposed 表示客户端已解析斜杠命令意图。CLI 将起始斜杠按普通模型输入处理，
// 同时保留附件。
type SDKUserMessage struct {
	Type            utils.Literal[userMessageTag] `json:"type"`
	Message         protocol.MessageParam         `json:"message"`
	ParentToolUseID *string                       `json:"parent_tool_use_id"`
	CustomContext   *map[string]string            `json:"custom_context,omitempty"`
	ExtraHeaders    *map[string]string            `json:"extra_headers,omitempty"` // ExtraHeaders 附加到此输入发起的首次主模型请求及其重试。
	Extra           *map[string]any               `json:"extra,omitempty"`         // Extra 保存 SDK 遥测元数据。started_at_ms 和 submitted_at_ms 使用 Unix 毫秒。
	ClientComposed  *bool                         `json:"client_composed,omitempty"`
	SelectedSkills  *[]SDKSelectedSkill           `json:"selected_skills,omitempty"` // SelectedSkills 是处理输入前 CLI 必须按用户明确意图激活的技能。
	IsSynthetic     *bool                         `json:"isSynthetic,omitempty"`
	Origin          SDKMessageOrigin              `json:"origin,omitempty"`
	ToolUseResult   json.RawMessage               `json:"tool_use_result,omitempty"`
	ToolResultMeta  *[]SDKToolResultMeta          `json:"tool_result_meta,omitempty"` // ToolResultMeta 是 CLI 为未实际执行的工具结果提供的展示元数据。
	Priority        *string                       `json:"priority,omitempty"`         // Priority 默认为 next，在安全边界注入。now 中断当前轮，later 等会话空闲。
	ShouldQuery     *bool                         `json:"shouldQuery,omitempty"`      // ShouldQuery 为 false 时，空闲会话不启动助手轮次。消息仍按 Priority 交付。
	Timestamp       *string                       `json:"timestamp,omitempty"`
	UUID            *string                       `json:"uuid,omitempty"`
	SessionID       *string                       `json:"session_id,omitempty"`
}
type userMessageTag struct{}

func (userMessageTag) JSONLiteral() string { return `"user"` }
func (SDKUserMessage) MessageType() string { return "user" }
func (SDKUserMessage) SDKMessageVariant()  {}

// -------------------------------------------------------------------------
// TS 适配层: src/types/messages.ts  SDKUserMessage.extra
// -------------------------------------------------------------------------
// 与协议入口一致，开放的 SDK 遥测字段保留原始 JSON 数字，往返时不会舍入大整数。
func (m *SDKUserMessage) UnmarshalJSON(data []byte) error {
	type fields SDKUserMessage
	var wire struct {
		fields
		Origin json.RawMessage `json:"origin"`
		Extra  json.RawMessage `json:"extra"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	if wire.Origin != nil {
		origin, err := protocol.DecodeSDKMessageOrigin(wire.Origin)
		if err != nil {
			return err
		}
		wire.fields.Origin = origin
	}
	if wire.Extra != nil {
		decoder := json.NewDecoder(bytes.NewReader(wire.Extra))
		decoder.UseNumber()
		if err := decoder.Decode(&wire.fields.Extra); err != nil {
			return err
		}
	}
	*m = SDKUserMessage(wire.fields)
	return nil
}

type replayTag struct{}

func (replayTag) JSONLiteral() string { return "true" }

type SDKUserMessageReplay struct {
	SDKUserMessage
	UUID      UUID                     `json:"uuid"`
	SessionID string                   `json:"session_id"`
	IsReplay  utils.Literal[replayTag] `json:"isReplay"`
}

func (m *SDKUserMessageReplay) UnmarshalJSON(data []byte) error {
	var value SDKUserMessageReplay
	if err := json.Unmarshal(data, &value.SDKUserMessage); err != nil {
		return err
	}
	var replay struct {
		UUID      *UUID                     `json:"uuid"`
		SessionID *string                   `json:"session_id"`
		IsReplay  *utils.Literal[replayTag] `json:"isReplay"`
	}
	if err := json.Unmarshal(data, &replay); err != nil {
		return err
	}
	if replay.UUID == nil || replay.SessionID == nil || replay.IsReplay == nil {
		return fmt.Errorf("replayed user message requires uuid, session_id and isReplay")
	}
	value.UUID, value.SessionID, value.IsReplay = *replay.UUID, *replay.SessionID, *replay.IsReplay
	value.SDKUserMessage.UUID, value.SDKUserMessage.SessionID = nil, nil
	*m = value
	return nil
}

type sdkSystemTag struct{}

func (sdkSystemTag) JSONLiteral() string { return `"system"` }

type sdkSystemEvent[T interface{ JSONLiteral() string }] struct {
	Type    utils.Literal[sdkSystemTag] `json:"type"`
	Subtype utils.Literal[T]            `json:"subtype"`
}

func (sdkSystemEvent[T]) MessageType() string { return "system" }
func (sdkSystemEvent[T]) SDKMessageVariant()  {}
func (sdkSystemEvent[T]) SystemSubtype() string {
	var t T
	s := t.JSONLiteral()
	return s[1 : len(s)-1]
}

type SDKSystemInitMessage struct {
	sdkSystemEvent[SDKSystemInitMessage]
	Agents          *[]string    `json:"agents,omitempty"`
	APIKeySource    APIKeySource `json:"apiKeySource"`
	QodercliVersion string       `json:"qodercli_version"`
	ProtocolVersion *string      `json:"protocol_version,omitempty"` // 老版本 CLI 可能未公告协议版本。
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
	Capabilities   *[]string      `json:"capabilities,omitempty"` // CLI 公告的开放能力集合，忽略未知项。
	FastModeState  *FastModeState `json:"fast_mode_state,omitempty"`
	UUID           UUID           `json:"uuid"`
	SessionID      string         `json:"session_id"`
}

func (SDKSystemInitMessage) JSONLiteral() string { return `"init"` }

type SDKStatusMessage struct {
	sdkSystemEvent[SDKStatusMessage]
	Status         SDKStatus       `json:"status"`
	PermissionMode *PermissionMode `json:"permissionMode,omitempty"`
	Usage          *struct {
		ContextUsageRatio *float64 `json:"context_usage_ratio,omitempty"`
		Credits           *float64 `json:"credits,omitempty"` // 缺省表示未知。
	} `json:"usage,omitempty"` // 本次压缩的累计用量，包括失败尝试和重试。
	ModelRequestIDs *[]string `json:"modelRequestIds,omitempty"` // 压缩请求的费用归因与去重。
	AgentID         *string   `json:"agent_id,omitempty"`
	UUID            UUID      `json:"uuid"`
	SessionID       string    `json:"session_id"`
}

func (SDKStatusMessage) JSONLiteral() string { return `"status"` }

type SDKPermissionDeniedMessage struct {
	sdkSystemEvent[SDKPermissionDeniedMessage]
	ToolName           string  `json:"tool_name"`
	ToolUseID          string  `json:"tool_use_id"`
	AgentID            *string `json:"agent_id,omitempty"`
	DecisionReasonType *string `json:"decision_reason_type,omitempty"`
	DecisionReason     *string `json:"decision_reason,omitempty"`
	Message            string  `json:"message"`
	UUID               string  `json:"uuid"`
	SessionID          string  `json:"session_id"`
}

func (SDKPermissionDeniedMessage) JSONLiteral() string { return `"permission_denied"` }

type SDKMirrorErrorMessage struct {
	sdkSystemEvent[SDKMirrorErrorMessage]
	Error string `json:"error"`
	// -------------------------------------------------------------------------
	// TS 适配层: src/types/messages.ts  SDKMirrorErrorMessage.key
	// -------------------------------------------------------------------------
	// session 引用 types。匿名字段与 session.SessionKey 的底层类型完全相同，可直接相互赋值。
	Key struct {
		ProjectKey string  `json:"projectKey"`
		SessionID  string  `json:"sessionId"`
		Subpath    *string `json:"subpath,omitempty"`
	} `json:"key"`
	UUID      string `json:"uuid"`
	SessionID string `json:"session_id"`
}

func (SDKMirrorErrorMessage) JSONLiteral() string { return `"mirror_error"` }

// -------------------------------------------------------------------------
// TS 适配层: src/types/messages.ts  SDKMessage
// -------------------------------------------------------------------------
// 查询可交付协议共享分支及本地消息分支。跨包标记使协议的共享类型可以直接返回。
type SDKMessage interface {
	MessageType() string
	SDKMessageVariant()
}
type SDKSystemMessage interface {
	SDKMessage
	SystemSubtype() string
}
type SDKSystemMessageSubtype string

// -------------------------------------------------------------------------
// TS 适配层: src/types/messages.ts  SDKSystemMessageBySubtype
// -------------------------------------------------------------------------
// TS 的映射类型按 subtype 投影到确定的消息类型。Go 通过具名字段保留该约束。
type SDKSystemMessageBySubtype struct {
	PermissionPolicy        SDKPermissionPolicyMessage        `json:"permission_policy"`
	HostToolUse             SDKHostToolUseMessage             `json:"host_tool_use"`
	HostToolResult          SDKHostToolResultMessage          `json:"host_tool_result"`
	AgentsMdSizeWarning     SDKAgentsMdSizeWarningMessage     `json:"agents_md_size_warning"`
	Init                    SDKSystemInitMessage              `json:"init"`
	ArtifactsUpdate         SDKArtifactUpdateMessage          `json:"artifacts_update"`
	AvailableModelsUpdate   SDKAvailableModelsUpdateMessage   `json:"available_models_update"`
	CommandsChanged         SDKCommandsChangedMessage         `json:"commands_changed"`
	PermissionDenied        SDKPermissionDeniedMessage        `json:"permission_denied"`
	MirrorError             SDKMirrorErrorMessage             `json:"mirror_error"`
	CompactBoundary         SDKCompactBoundaryMessage         `json:"compact_boundary"`
	Status                  SDKStatusMessage                  `json:"status"`
	APIRetry                SDKAPIRetryMessage                `json:"api_retry"`
	ModelQueueStatus        SDKModelQueueStatusMessage        `json:"model_queue_status"`
	ControlRequestProgress  SDKControlRequestProgressMessage  `json:"control_request_progress"`
	HookDiagnostics         SDKHookDiagnosticsMessage         `json:"hook_diagnostics"`
	HookStarted             SDKHookStartedMessage             `json:"hook_started"`
	HookProgress            SDKHookProgressMessage            `json:"hook_progress"`
	HookResponse            SDKHookResponseMessage            `json:"hook_response"`
	TaskNotification        SDKTaskNotificationMessage        `json:"task_notification"`
	TaskStarted             SDKTaskStartedMessage             `json:"task_started"`
	TaskProgress            SDKTaskProgressMessage            `json:"task_progress"`
	TaskUpdated             SDKTaskUpdatedMessage             `json:"task_updated"`
	BackgroundTasksChanged  SDKBackgroundTasksChangedMessage  `json:"background_tasks_changed"`
	SessionStateChanged     SDKSessionStateChangedMessage     `json:"session_state_changed"`
	PlanModeChanged         SDKPlanModeChangedMessage         `json:"plan_mode_changed"`
	GoalUpdated             protocol.SDKGoalUpdatedMessage    `json:"goal_updated"`
	GoalCleared             protocol.SDKGoalClearedMessage    `json:"goal_cleared"`
	SessionTitleChanged     SDKSessionTitleChangedMessage     `json:"session_title_changed"`
	FilesPersisted          SDKFilesPersistedEvent            `json:"files_persisted"`
	ElicitationComplete     SDKElicitationCompleteMessage     `json:"elicitation_complete"`
	QueryMcpServerUpdated   SDKQueryMcpServerUpdatedMessage   `json:"query.mcp.server_updated"`
	QueryMcpResourceUpdated SDKQueryMcpResourceUpdatedMessage `json:"query.mcp.resource_updated"`
	MemoryGeneration        SDKMemoryGenerationMessage        `json:"memory_generation"`
	MemoryConsumption       SDKMemoryConsumptionMessage       `json:"memory_consumption"`
	SkillEvolution          SDKSkillEvolutionMessage          `json:"skill_evolution"`
}

// DecodeSDKMessage 根据宿主入口的判别值还原具体消息。
func DecodeSDKMessage(data []byte) (SDKMessage, error) {
	var tag struct {
		Type     string                  `json:"type"`
		Subtype  SDKSystemMessageSubtype `json:"subtype"`
		IsReplay bool                    `json:"isReplay"`
	}
	if err := json.Unmarshal(data, &tag); err != nil {
		return nil, err
	}
	var m SDKMessage
	switch tag.Type {
	case "user":
		if tag.IsReplay {
			m = new(SDKUserMessageReplay)
		} else {
			m = new(SDKUserMessage)
		}
	case "system":
		switch tag.Subtype {
		case "init":
			m = new(SDKSystemInitMessage)
		case "status":
			m = new(SDKStatusMessage)
		case "permission_denied":
			m = new(SDKPermissionDeniedMessage)
		case "mirror_error":
			m = new(SDKMirrorErrorMessage)
		}
	}
	if m != nil {
		if err := json.Unmarshal(data, m); err != nil {
			return nil, err
		}
		return m, nil
	}
	wire, err := protocol.DecodeSDKMessage(data)
	if err != nil {
		return nil, err
	}
	if shared, ok := wire.(SDKMessage); ok {
		return shared, nil
	}
	return nil, fmt.Errorf("unsupported SDK message %q/%q", tag.Type, tag.Subtype)
}
