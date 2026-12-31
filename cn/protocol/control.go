// Copyright 2026 Google LLC
// SPDX-License-Identifier: Apache-2.0

package protocol

import (
	"encoding/json"
	"fmt"

	"github.com/QoderAI/qoder-agent-sdk-go/cn/internal/utils"
)

// SDKControlRequest 包装带关联 ID 的请求，会话 ID 由 CLI 按需提供。
type SDKControlRequest struct {
	Type      utils.Literal[SDKControlRequest] `json:"type"`
	RequestID string                           `json:"request_id"`
	SessionID *string                          `json:"session_id,omitempty"`
	Request   SDKControlRequestInner           `json:"request"`
}

func (SDKControlRequest) JSONLiteral() string { return `"control_request"` }

// -------------------------------------------------------------------------
// TS 适配层: src/protocol/control.ts  ControlSuccessResponse, ControlErrorResponse
// -------------------------------------------------------------------------
// 公开两种分支，以便 Go 宿主可以构造并检查 SDKControlResponse.Response。
type ControlResponseBody interface{ isControlResponseBody() }

type ControlSuccessResponse struct {
	Subtype   utils.Literal[ControlSuccessResponse] `json:"subtype"`
	RequestID string                                `json:"request_id"`
	Response  *map[string]json.RawMessage           `json:"response,omitempty"`
}

type ControlErrorResponse struct {
	Subtype                   utils.Literal[ControlErrorResponse] `json:"subtype"`
	RequestID                 string                              `json:"request_id"`
	Error                     string                              `json:"error"`
	Code                      *string                             `json:"code,omitempty"`
	Retryable                 *bool                               `json:"retryable,omitempty"`
	Details                   *map[string]json.RawMessage         `json:"details,omitempty"`
	PendingPermissionRequests *[]SDKControlRequest                `json:"pending_permission_requests,omitempty"`
}

func (ControlSuccessResponse) isControlResponseBody() {}
func (ControlErrorResponse) isControlResponseBody()   {}
func (ControlSuccessResponse) JSONLiteral() string    { return `"success"` }
func (ControlErrorResponse) JSONLiteral() string      { return `"error"` }

type SDKControlResponse struct {
	Type      utils.Literal[SDKControlResponse] `json:"type"`
	SessionID *string                           `json:"session_id,omitempty"`
	Response  ControlResponseBody               `json:"response"`
}

func (SDKControlResponse) JSONLiteral() string { return `"control_response"` }

func (r *SDKControlResponse) UnmarshalJSON(data []byte) error {
	var wire struct {
		Type      utils.Literal[SDKControlResponse] `json:"type"`
		SessionID *string                           `json:"session_id"`
		Response  json.RawMessage                   `json:"response"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	var tag struct {
		Subtype string `json:"subtype"`
	}
	if err := json.Unmarshal(wire.Response, &tag); err != nil {
		return err
	}
	var body ControlResponseBody
	switch tag.Subtype {
	case "success":
		body = new(ControlSuccessResponse)
	case "error":
		body = new(ControlErrorResponse)
	default:
		return fmt.Errorf("unknown control response subtype %q", tag.Subtype)
	}
	if err := json.Unmarshal(wire.Response, body); err != nil {
		return err
	}
	*r = SDKControlResponse{
		Type:      wire.Type,
		SessionID: wire.SessionID,
		Response:  body,
	}
	return nil
}

type SDKControlCancelRequest struct {
	Type      SDKControlCancelRequestType `json:"type"`
	RequestID string                      `json:"request_id"`
	SessionID *string                     `json:"session_id,omitempty"`
}

// -------------------------------------------------------------------------
// TS 适配层: src/protocol/control.ts  SDKControlCancelRequest.type
// -------------------------------------------------------------------------
// 两个历史控制帧名称均可作为取消请求的判别值。
type SDKControlCancelRequestType = utils.StringEnum[controlCancelRequestType]

type controlCancelRequestType struct{}

func (controlCancelRequestType) StringEnumValues() []string {
	return []string{"control_cancel_request", "control_cancel"}
}

func (r *SDKControlCancelRequest) UnmarshalJSON(data []byte) error {
	type fields SDKControlCancelRequest
	return unmarshalRequiredControlFields(data, (*fields)(r), "type")
}

type SDKControlInterruptRequest struct {
	controlRequestBranch
	Type         utils.Literal[SDKControlInterruptRequest] `json:"type"`
	CancelQueued *bool                                     `json:"cancel_queued,omitempty"` // 同时取消排队中的主线程命令，要求 interrupt_cancel_queued_v1。
}

func (SDKControlInterruptRequest) JSONLiteral() string { return `"interrupt"` }

type SDKControlInterruptResponse struct {
	StillQueued []string  `json:"still_queued"`        // 中断后仍可执行的排队消息 UUID。
	Cancelled   *[]string `json:"cancelled,omitempty"` // 本次 cancel_queued 取消的消息 UUID。
}

type SDKControlPermissionDecisionReasonType string // rule、mode、subcommandResults、permissionPromptTool、hook、asyncAgent、workingDir、safetyCheck、classifier 或 other。

type SDKControlPermissionRequest struct {
	controlRequestBranch
	Subtype               utils.Literal[SDKControlPermissionRequest] `json:"subtype"`
	ToolName              string                                     `json:"tool_name"`
	Input                 map[string]json.RawMessage                 `json:"input"`
	PermissionSuggestions *[]PermissionUpdate                        `json:"permission_suggestions,omitempty"`
	BlockedPath           *string                                    `json:"blocked_path,omitempty"`
	DecisionReason        *string                                    `json:"decision_reason,omitempty"`
	DecisionReasonType    *SDKControlPermissionDecisionReasonType    `json:"decision_reason_type,omitempty"`
	ClassifierApprovable  *bool                                      `json:"classifier_approvable,omitempty"`
	Title                 *string                                    `json:"title,omitempty"`
	DisplayName           *string                                    `json:"display_name,omitempty"`
	Description           *string                                    `json:"description,omitempty"`
	ToolUseID             string                                     `json:"tool_use_id"`
	AgentID               *string                                    `json:"agent_id,omitempty"`
	PermissionKind        *CanUseToolPermissionKind                  `json:"permission_kind,omitempty"`
	Options               *[]CanUseToolPermissionOption              `json:"options,omitempty"`
	Details               CanUseToolPermissionDetails                `json:"details,omitempty"`
}

func (SDKControlPermissionRequest) JSONLiteral() string { return `"can_use_tool"` }
func (r *SDKControlPermissionRequest) UnmarshalJSON(data []byte) error {
	type fields SDKControlPermissionRequest
	var wire struct {
		fields
		Updates           []json.RawMessage `json:"permission_suggestions"`
		LegacySuggestions []json.RawMessage `json:"suggestions"`
		Details           json.RawMessage   `json:"details"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	// -------------------------------------------------------------------------
	// TS 适配层: src/query/query-runner.ts  QueryRunner.processControlRequest
	// -------------------------------------------------------------------------
	// 较早的 CLI 使用 suggestions。统一保存到协议中已有的权限建议字段。
	if wire.Updates == nil {
		wire.Updates = wire.LegacySuggestions
	}
	if wire.Updates != nil {
		updates := make([]PermissionUpdate, len(wire.Updates))
		for i, raw := range wire.Updates {
			value, err := DecodePermissionUpdate(raw)
			if err != nil {
				return err
			}
			updates[i] = value
		}
		wire.fields.PermissionSuggestions = &updates
	}
	if wire.Details != nil && string(wire.Details) != "null" {
		value, err := DecodeCanUseToolPermissionDetails(wire.Details)
		if err != nil {
			return err
		}
		wire.fields.Details = value
	}
	*r = SDKControlPermissionRequest(wire.fields)
	return nil
}

// ControlMcpServerConfig 是初始化和设置服务器时传给 CLI 的配置，宿主运行时实例留在本地。
// Config 指定进程传输分支。ToolOverrides 携带已规范化的工具覆盖选项。
type ControlMcpServerConfig = mcpServerConfigForCliTransport

type SDKControlInitializeRequest struct {
	controlRequestBranch
	Type                           utils.Literal[SDKControlInitializeRequest]    `json:"type"`
	Model                          *string                                       `json:"model,omitempty"`
	CWD                            *string                                       `json:"cwd,omitempty"`
	AllowedTools                   *[]string                                     `json:"allowedTools,omitempty"`
	DisallowedTools                *[]string                                     `json:"disallowedTools,omitempty"`
	McpServers                     *map[string]ControlMcpServerConfig            `json:"mcpServers,omitempty"`
	Agents                         *map[string]AgentDefinition                   `json:"agents,omitempty"`
	Skills                         *[]string                                     `json:"skills,omitempty"`
	Plugins                        *[]SdkPluginConfig                            `json:"plugins,omitempty"`
	SystemPrompt                   *string                                       `json:"systemPrompt,omitempty"`
	AppendSystemPrompt             *string                                       `json:"appendSystemPrompt,omitempty"`
	ModelRequestPatches            *ModelPromptPatches                           `json:"modelRequestPatches,omitempty"`
	ExcludeDynamicSections         *bool                                         `json:"excludeDynamicSections,omitempty"`
	PermissionMode                 *PermissionMode                               `json:"permissionMode,omitempty"`
	IndependentPlanModeControls    *bool                                         `json:"independentPlanModeControls,omitempty"` // 共享 daemon 的内部兼容标记。
	MaxThinkingTokens              *int                                          `json:"maxThinkingTokens,omitempty"`
	EnableFileCheckpointing        *bool                                         `json:"enableFileCheckpointing,omitempty"`
	SDKMcpServers                  *[]string                                     `json:"sdkMcpServers,omitempty"`
	SDKMcpToolOverrides            *map[string]map[string]McpToolRuntimeOverride `json:"sdkMcpToolOverrides,omitempty"`
	SDKMcpPolicyExempts            *[]string                                     `json:"sdkMcpPolicyExempts,omitempty"`   // 宿主豁免企业策略的进程内服务器。
	SDKMcpDeferredServers          *[]string                                     `json:"sdkMcpDeferredServers,omitempty"` // 工具延迟到顶层声明之后的进程内服务器。
	McpRequestMeta                 *map[string]json.RawMessage                   `json:"mcpRequestMeta,omitempty"`        // 合并进此会话的 MCP 请求。
	PromptSuggestions              *bool                                         `json:"promptSuggestions,omitempty"`
	AsyncUserInteraction           *bool                                         `json:"asyncUserInteraction,omitempty"`
	IncludeShellProgress           *bool                                         `json:"includeShellProgress,omitempty"`
	HostActions                    *struct{}                                     `json:"hostActions,omitempty"`
	GoalMaxTurns                   *int                                          `json:"goalMaxTurns,omitempty"`
	SupportsCatalogReadyInitialize *bool                                         `json:"supportsCatalogReadyInitialize,omitempty"`
	SupportsAvailableModelsUpdate  *bool                                         `json:"supportsAvailableModelsUpdate,omitempty"` // 订阅查询流中的完整模型快照。
	SupportsCommandsChanged        *bool                                         `json:"supportsCommandsChanged,omitempty"`       // 订阅查询流中的完整命令快照。
	ResolveSessionArtifacts        *bool                                         `json:"resolveSessionArtifacts,omitempty"`       // 公告此查询拥有应用产物解析器。
	InitializeTimeoutMs            *float64                                      `json:"initializeTimeoutMs,omitempty"`
	AgentProgressSummaries         *bool                                         `json:"agentProgressSummaries,omitempty"`
	Memory                         SerializableMemoryConfig                      `json:"memory,omitempty"`
	Evolution                      *SerializableEvolutionConfig                  `json:"evolution,omitempty"`
	Hooks                          *map[HookEvent][]struct {
		HookCallbackIDs []string `json:"hookCallbackIds"`
		Timeout         *float64 `json:"timeout,omitempty"`
		Matcher         *string  `json:"matcher,omitempty"`
	} `json:"hooks,omitempty"`
	Scene *string `json:"scene,omitempty"` // 仅用于旧版 SDK 兼容，当前由启动 CLI 时的 QODER_SCENE 决定。
}

func (SDKControlInitializeRequest) JSONLiteral() string { return `"initialize"` }
func (r *SDKControlInitializeRequest) UnmarshalJSON(data []byte) error {
	type fields SDKControlInitializeRequest
	var wire struct {
		fields
		Memory json.RawMessage `json:"memory"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	if wire.Memory != nil {
		var tag struct {
			Mode MemoryMode `json:"mode"`
		}
		if err := json.Unmarshal(wire.Memory, &tag); err != nil {
			return err
		}
		switch tag.Mode {
		case MemoryModeNative:
			wire.fields.Memory = new(SerializableNativeMemoryConfig)
		case MemoryModeCustom:
			wire.fields.Memory = new(SerializableCustomMemoryConfig)
		default:
			return fmt.Errorf("unknown memory mode %q", tag.Mode)
		}
		if err := json.Unmarshal(wire.Memory, wire.fields.Memory); err != nil {
			return err
		}
	}
	*r = SDKControlInitializeRequest(wire.fields)
	return nil
}

type SDKControlResolveSessionArtifactsRequest struct {
	controlRequestBranch
	Subtype        utils.Literal[SDKControlResolveSessionArtifactsRequest] `json:"subtype"`
	LocalSessionID string                                                  `json:"local_session_id"`
	CWD            string                                                  `json:"cwd"`
}

func (SDKControlResolveSessionArtifactsRequest) JSONLiteral() string {
	return `"resolve_session_artifacts"`
}

type SDKControlMemoryShouldGenerateRequest struct {
	controlRequestBranch
	Type       utils.Literal[SDKControlMemoryShouldGenerateRequest] `json:"type"`
	CallbackID string                                               `json:"callbackId"`
	Input      MemoryGenerationGateInput                            `json:"input"`
}

func (SDKControlMemoryShouldGenerateRequest) JSONLiteral() string { return `"memory_should_generate"` }

type SDKControlSkillEvolutionShouldReviewRequest struct {
	controlRequestBranch
	Subtype    utils.Literal[SDKControlSkillEvolutionShouldReviewRequest] `json:"subtype"`
	CallbackID string                                                     `json:"callbackId"`
	Input      SkillEvolutionGateInput                                    `json:"input"`
}

func (SDKControlSkillEvolutionShouldReviewRequest) JSONLiteral() string {
	return `"skill_evolution_should_review"`
}

type SDKControlFlushMemoryRequest struct {
	controlRequestBranch
	Type utils.Literal[SDKControlFlushMemoryRequest] `json:"type"`
}                                                        // flush_memory
func (SDKControlFlushMemoryRequest) JSONLiteral() string { return `"flush_memory"` }

type SDKControlFlushSkillEvolutionRequest struct {
	controlRequestBranch
	Type utils.Literal[SDKControlFlushSkillEvolutionRequest] `json:"type"`
}                                                                // flush_skill_evolution
func (SDKControlFlushSkillEvolutionRequest) JSONLiteral() string { return `"flush_skill_evolution"` }

type SDKControlRefreshMemoryRequest struct {
	controlRequestBranch
	Type utils.Literal[SDKControlRefreshMemoryRequest] `json:"type"`
}                                                          // refresh_memory
func (SDKControlRefreshMemoryRequest) JSONLiteral() string { return `"refresh_memory"` }

type SDKControlSetPermissionModeRequest struct {
	controlRequestBranch
	Type             utils.Literal[SDKControlSetPermissionModeRequest] `json:"type"`
	Mode             PermissionMode                                    `json:"mode"`
	PreservePlanMode *bool                                             `json:"preservePlanMode,omitempty"` // SDK 线协议兼容标记。
}

func (SDKControlSetPermissionModeRequest) JSONLiteral() string { return `"set_permission_mode"` }

type SDKControlSetModelRequest struct {
	controlRequestBranch
	Type  utils.Literal[SDKControlSetModelRequest] `json:"type"`
	Model string                                   `json:"model"`
}

func (SDKControlSetModelRequest) JSONLiteral() string { return `"set_model"` }

type SDKControlSetProxyRequest struct {
	controlRequestBranch
	Type  utils.Literal[SDKControlSetProxyRequest] `json:"type"`
	Proxy *string                                  `json:"proxy"`
}

func (SDKControlSetProxyRequest) JSONLiteral() string { return `"set_proxy"` }

// -------------------------------------------------------------------------
// TS 适配层: src/protocol/control.ts  SDKControlSetProxyRequest.proxy
// -------------------------------------------------------------------------
// 允许显式 null，同时拒绝省略必填字段。
func (r *SDKControlSetProxyRequest) UnmarshalJSON(data []byte) error {
	type fields SDKControlSetProxyRequest
	return unmarshalRequiredControlFields(data, (*fields)(r), "proxy")
}

type SDKControlGenerateSessionTitleRequest struct {
	controlRequestBranch
	SourceUserMessageID *string                                              `json:"source_user_message_id,omitempty"`
	Type                utils.Literal[SDKControlGenerateSessionTitleRequest] `json:"type"`
	Description         string                                               `json:"description"`
	Persist             *bool                                                `json:"persist,omitempty"`
	CustomContext       *map[string]string                                   `json:"custom_context,omitempty"` // 缺省时采用查询的 customContext。
}

func (SDKControlGenerateSessionTitleRequest) JSONLiteral() string { return `"generate_session_title"` }

type SDKControlGenerateSessionTitleResponse struct {
	Title *string `json:"title"`
}

// -------------------------------------------------------------------------
// TS 适配层: src/protocol/control.ts  SDKControlGenerateSessionTitleResponse.title
// -------------------------------------------------------------------------
// 缺少 title 的响应无效，显式 null 表示没有生成标题。
func (r *SDKControlGenerateSessionTitleResponse) UnmarshalJSON(data []byte) error {
	type fields SDKControlGenerateSessionTitleResponse
	return unmarshalRequiredControlFields(data, (*fields)(r), "title")
}

// SideQuestionHistoryEntry 记录可用作后续旁路提问上下文的一次问答。
type SideQuestionHistoryEntry struct {
	Question       string  `json:"question"`
	Response       string  `json:"response"`
	FallbackNotice *string `json:"fallback_notice,omitempty"` // 说明回答由回退模型生成。
}

// -------------------------------------------------------------------------
// TS 适配层: src/protocol/control.ts  AskSideQuestionOptions
// -------------------------------------------------------------------------
// signal 随 Query.AskSideQuestion 的请求 context 传递。取消仅结束这次提问，主会话继续。
type AskSideQuestionOptions struct {
	History       *[]SideQuestionHistoryEntry `json:"history,omitempty"`
	CustomContext *map[string]string          `json:"customContext,omitempty"` // 仅覆盖本请求的推理上下文。
}

type SideQuestionRefusalFallback struct {
	OriginalModel string `json:"originalModel"`
	FallbackModel string `json:"fallbackModel"`
	Content       string `json:"content"`
}

type SideQuestionResult struct {
	Response        string                       `json:"response"`
	Synthetic       bool                         `json:"synthetic"`
	RefusalFallback *SideQuestionRefusalFallback `json:"refusalFallback,omitempty"`
}

type SDKControlSideQuestionRequest struct {
	controlRequestBranch
	Subtype       utils.Literal[SDKControlSideQuestionRequest] `json:"subtype"`
	Question      string                                       `json:"question"`
	History       *[]SideQuestionHistoryEntry                  `json:"history,omitempty"`
	CustomContext *map[string]string                           `json:"custom_context,omitempty"`
}

func (SDKControlSideQuestionRequest) JSONLiteral() string { return `"side_question"` }

type SDKControlSideQuestionResponse struct {
	Response        *string `json:"response"`
	Synthetic       *bool   `json:"synthetic,omitempty"`
	RefusalFallback *struct {
		OriginalModel string `json:"original_model"`
		FallbackModel string `json:"fallback_model"`
		Content       string `json:"content"`
	} `json:"refusal_fallback,omitempty"`
}

// -------------------------------------------------------------------------
// TS 适配层: src/protocol/control.ts  SDKControlSideQuestionResponse.response
// -------------------------------------------------------------------------
// response 必填，CLI 可返回 null。
func (r *SDKControlSideQuestionResponse) UnmarshalJSON(data []byte) error {
	type fields SDKControlSideQuestionResponse
	return unmarshalRequiredControlFields(data, (*fields)(r), "response")
}

type SDKControlAddDirectoriesRequest struct {
	controlRequestBranch
	Type        utils.Literal[SDKControlAddDirectoriesRequest] `json:"type"`
	Directories []string                                       `json:"directories"`
}

func (SDKControlAddDirectoriesRequest) JSONLiteral() string { return `"add_directories"` }

type SDKControlAddDirectoriesResponse struct {
	Added  []string `json:"added"`
	Failed []struct {
		Path  string `json:"path"`
		Error string `json:"error"`
	} `json:"failed"`
	Directories []string `json:"directories"`
}

type QoderModelPurpose string

const (
	QoderModelPurposeMain        QoderModelPurpose = "main"    // 主对话。
	QoderModelPurposePlan        QoderModelPurpose = "plan"    // 规划。
	QoderModelPurposeTask        QoderModelPurpose = "task"    // 子任务。
	QoderModelPurposeCompact     QoderModelPurpose = "compact" // 上下文压缩或摘要。
	QoderModelPurposeTitle       QoderModelPurpose = "title"
	QoderModelPurposeSuggestion  QoderModelPurpose = "suggestion"
	QoderModelPurposeGenerate    QoderModelPurpose = "generate" // 独立生成。
	QoderModelPurposeHookPrompt  QoderModelPurpose = "hook_prompt"
	QoderModelPurposeSubagent    QoderModelPurpose = "subagent"
	QoderModelPurposeWebFetch    QoderModelPurpose = "web_fetch"
	QoderModelPurposeImageGen    QoderModelPurpose = "image_gen"
	QoderModelPurposeCompression QoderModelPurpose = "compression" // 压缩触发的 LLM 调用。
	QoderModelPurposeUtility     QoderModelPurpose = "utility"     // 辅助性调用。
)

type SDKControlGetModelPolicyRequest struct {
	controlRequestBranch
	Type                  utils.Literal[SDKControlGetModelPolicyRequest] `json:"type"`
	Purpose               QoderModelPurpose                              `json:"purpose"`
	SessionID             string                                         `json:"sessionId"`
	TurnIndex             int                                            `json:"turnIndex"`
	AgentID               *string                                        `json:"agentId,omitempty"`
	AgentType             *string                                        `json:"agentType,omitempty"`     // 子代理的稳定类型。
	ResolvedModel         *string                                        `json:"resolvedModel,omitempty"` // CLI 应用宿主策略前选定的模型。
	ContextUsage          *float64                                       `json:"contextUsage,omitempty"`  // 上下文占用比例，0 到 1。
	EstimatedInputTokens  *int                                           `json:"estimatedInputTokens,omitempty"`
	EstimatedOutputTokens *int                                           `json:"estimatedOutputTokens,omitempty"`
	Retry                 *struct {
		Attempt     int    `json:"attempt"`
		LastError   string `json:"lastError"`
		LastModelID string `json:"lastModelId"`
	} `json:"retry,omitempty"`
	Models *[]ModelInfo `json:"models,omitempty"` // CLI 在每次请求时提供的可用模型。
}

func (SDKControlGetModelPolicyRequest) JSONLiteral() string { return `"get_model_policy"` }

type SDKControlGetModelPolicyResponse struct {
	Type        utils.Literal[SDKControlGetModelPolicyRequest] `json:"type"`
	Model       *string                                        `json:"model,omitempty"`        // 缺省时保留 CLI 已选的模型。
	Parameters  *map[string]json.RawMessage                    `json:"parameters,omitempty"`   // 本次请求的策略参数，可包括 outerProvider。
	CustomModel *CustomModel                                   `json:"custom_model,omitempty"` // 本次推理的第三方凭证和路由。
	TaskID      *string                                        `json:"task_id,omitempty"`      // 下游推理请求的场景标签。
	SubTask     *string                                        `json:"sub_task,omitempty"`     // 推理请求的 business.sub_task，用于计费和分析。
}

type SDKControlSetMaxThinkingTokensRequest struct {
	controlRequestBranch
	Type              utils.Literal[SDKControlSetMaxThinkingTokensRequest] `json:"type"`
	MaxThinkingTokens *int                                                 `json:"max_thinking_tokens"`
}

func (SDKControlSetMaxThinkingTokensRequest) JSONLiteral() string { return `"set_max_thinking_tokens"` }

// -------------------------------------------------------------------------
// TS 适配层: src/protocol/control.ts  SDKControlSetMaxThinkingTokensRequest.max_thinking_tokens
// -------------------------------------------------------------------------
// max_thinking_tokens 缺失时拒绝解码，显式 null 保留为 nil。
func (r *SDKControlSetMaxThinkingTokensRequest) UnmarshalJSON(data []byte) error {
	type fields SDKControlSetMaxThinkingTokensRequest
	return unmarshalRequiredControlFields(data, (*fields)(r), "max_thinking_tokens")
}

type SDKControlMcpStatusRequest struct {
	controlRequestBranch
	Type utils.Literal[SDKControlMcpStatusRequest] `json:"type"`
}

func (SDKControlMcpStatusRequest) JSONLiteral() string { return `"mcp_status"` }

type SDKControlGetContextUsageRequest struct {
	controlRequestBranch
	Type utils.Literal[SDKControlGetContextUsageRequest] `json:"type"`
}

func (SDKControlGetContextUsageRequest) JSONLiteral() string { return `"get_context_usage"` }

type SDKControlGetUsageInfoRequest struct {
	controlRequestBranch
	Type utils.Literal[SDKControlGetUsageInfoRequest] `json:"type"`
}

func (SDKControlGetUsageInfoRequest) JSONLiteral() string { return `"get_usage_info"` }

type SDKControlGetUsageInfoResponse struct {
	Usage      *UsageInfo           `json:"usage"`                 // 账号配额不可用时为 null。
	Session    *SessionCreditsUsage `json:"session,omitempty"`     // 独立于账号配额的当前会话积分。
	UsageError *string              `json:"usage_error,omitempty"` // 账号配额查询失败信息，此时仍可能有会话积分。
}

// -------------------------------------------------------------------------
// TS 适配层: src/protocol/control.ts  SDKControlGetUsageInfoResponse.usage
// -------------------------------------------------------------------------
// 账号配额不可用时使用显式 null。
func (r *SDKControlGetUsageInfoResponse) UnmarshalJSON(data []byte) error {
	type fields SDKControlGetUsageInfoResponse
	return unmarshalRequiredControlFields(data, (*fields)(r), "usage")
}

type SDKControlAccountInfoRequest struct {
	controlRequestBranch
	Type utils.Literal[SDKControlAccountInfoRequest] `json:"type"`
}

func (SDKControlAccountInfoRequest) JSONLiteral() string { return `"account_info"` }

// 同一操作可有 type 和 subtype 两种历史线格式，分支保留各自必填字段。
type SDKHookCallbackRequest interface {
	SDKControlRequestInner
	isHookCallbackRequest()
}
type SDKHookCallbackByID struct {
	controlRequestBranch
	Subtype    utils.Literal[SDKHookCallbackByID] `json:"subtype"`
	CallbackID string                             `json:"callback_id"`
	Input      HookInput                          `json:"input"`
	ToolUseID  *string                            `json:"tool_use_id,omitempty"`
}

func (SDKHookCallbackByID) JSONLiteral() string { return `"hook_callback"` }

type SDKHookCallbackByEvent struct {
	controlRequestBranch
	Type      utils.Literal[SDKHookCallbackByID] `json:"type"`
	HookID    string                             `json:"hook_id"`
	HookEvent HookEvent                          `json:"hook_event"`
	Input     HookInput                          `json:"input"`
	ToolUseID *string                            `json:"tool_use_id,omitempty"`
}

func (SDKHookCallbackByID) isHookCallbackRequest()    {}
func (SDKHookCallbackByEvent) isHookCallbackRequest() {}

func (r *SDKHookCallbackByID) UnmarshalJSON(data []byte) error {
	type fields SDKHookCallbackByID
	var wire struct {
		fields
		Input json.RawMessage `json:"input"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	input, err := DecodeHookInput(wire.Input)
	if err != nil {
		return err
	}
	wire.fields.Input = input
	*r = SDKHookCallbackByID(wire.fields)
	return nil
}
func (r *SDKHookCallbackByEvent) UnmarshalJSON(data []byte) error {
	type fields SDKHookCallbackByEvent
	var wire struct {
		fields
		Input json.RawMessage `json:"input"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	input, err := DecodeHookInput(wire.Input)
	if err != nil {
		return err
	}
	wire.fields.Input = input
	*r = SDKHookCallbackByEvent(wire.fields)
	return nil
}

type SDKControlMcpMessageRequest interface {
	SDKControlRequestInner
	isMcpMessageRequest()
}
type SDKControlMcpMessageBySubtype struct {
	controlRequestBranch
	Subtype    utils.Literal[SDKControlMcpMessageBySubtype] `json:"subtype"`
	ServerName string                                       `json:"server_name"`
	Message    json.RawMessage                              `json:"message"` // MCP JSON-RPC 消息原样传递。
}

func (SDKControlMcpMessageBySubtype) JSONLiteral() string { return `"mcp_message"` }

type SDKControlMcpMessageByType struct {
	controlRequestBranch
	Type       utils.Literal[SDKControlMcpMessageBySubtype] `json:"type"`
	ServerName string                                       `json:"server_name"`
	Message    json.RawMessage                              `json:"message"`
}

func (SDKControlMcpMessageBySubtype) isMcpMessageRequest() {}
func (SDKControlMcpMessageByType) isMcpMessageRequest()    {}

type SDKControlRewindFilesRequest struct {
	controlRequestBranch
	Type          utils.Literal[SDKControlRewindFilesRequest] `json:"type"`
	UserMessageID string                                      `json:"user_message_id"`
	DryRun        *bool                                       `json:"dry_run,omitempty"`
}

func (SDKControlRewindFilesRequest) JSONLiteral() string { return `"rewind_files"` }

type SDKControlRewindRequest struct {
	controlRequestBranch
	Type          utils.Literal[SDKControlRewindRequest] `json:"type"`
	UserMessageID string                                 `json:"user_message_id"`
	Scope         *SDKControlRewindScope                 `json:"scope,omitempty"` // conversation、files 或 both。
	DryRun        *bool                                  `json:"dry_run,omitempty"`
}

func (SDKControlRewindRequest) JSONLiteral() string { return `"rewind"` }

// -------------------------------------------------------------------------
// TS 适配层: src/protocol/control.ts  SDKControlRewindRequest.scope
// -------------------------------------------------------------------------
// SDKControlRewindScope 表示控制请求允许的回退范围。
type SDKControlRewindScope = utils.StringEnum[controlRewindScope]

type controlRewindScope struct{}

func (controlRewindScope) StringEnumValues() []string {
	return []string{"conversation", "files", "both"}
}

type SDKControlCancelAsyncMessageRequest struct {
	controlRequestBranch
	Subtype     utils.Literal[SDKControlCancelAsyncMessageRequest] `json:"subtype"`
	MessageUUID string                                             `json:"message_uuid"`
}

func (SDKControlCancelAsyncMessageRequest) JSONLiteral() string { return `"cancel_async_message"` }

type SDKControlSeedReadStateRequest struct {
	controlRequestBranch
	Type  utils.Literal[SDKControlSeedReadStateRequest] `json:"type"`
	Path  string                                        `json:"path"`
	Mtime float64                                       `json:"mtime"`
}

func (SDKControlSeedReadStateRequest) JSONLiteral() string { return `"seed_read_state"` }

type SDKControlMcpSetServersRequest struct {
	controlRequestBranch
	Type    utils.Literal[SDKControlMcpSetServersRequest] `json:"type"`
	Servers map[string]ControlMcpServerConfig             `json:"servers"`
}

func (SDKControlMcpSetServersRequest) JSONLiteral() string { return `"mcp_set_servers"` }

type SDKControlReloadPluginsRequest struct {
	controlRequestBranch
	Type      utils.Literal[SDKControlReloadPluginsRequest] `json:"type"`
	PluginIDs *[]string                                     `json:"plugin_ids,omitempty"` // 省略时全量刷新。
}

func (SDKControlReloadPluginsRequest) JSONLiteral() string { return `"reload_plugins"` }

type SDKControlReloadSkillsRequest struct {
	controlRequestBranch
	Type utils.Literal[SDKControlReloadSkillsRequest] `json:"type"`
}

func (SDKControlReloadSkillsRequest) JSONLiteral() string { return `"reload_skills"` }

type SDKControlGetSkillsDialogRequest struct {
	controlRequestBranch
	Type utils.Literal[SDKControlGetSkillsDialogRequest] `json:"type"`
}

func (SDKControlGetSkillsDialogRequest) JSONLiteral() string { return `"get_skills_dialog"` }

type SDKControlMcpReconnectRequest struct {
	controlRequestBranch
	Type       utils.Literal[SDKControlMcpReconnectRequest] `json:"type"`
	ServerName string                                       `json:"serverName"`
}

func (SDKControlMcpReconnectRequest) JSONLiteral() string { return `"mcp_reconnect"` }

type SDKControlMcpToggleRequest struct {
	controlRequestBranch
	Type       utils.Literal[SDKControlMcpToggleRequest] `json:"type"`
	ServerName string                                    `json:"serverName"`
	Enabled    bool                                      `json:"enabled"`
}

func (SDKControlMcpToggleRequest) JSONLiteral() string { return `"mcp_toggle"` }

type SDKControlQueryMcpListServersRequest struct {
	controlRequestBranch
	Type utils.Literal[SDKControlQueryMcpListServersRequest] `json:"type"`
}

func (SDKControlQueryMcpListServersRequest) JSONLiteral() string { return `"query.mcp.list_servers"` }

type SDKControlQueryMcpGetServerRequest struct {
	controlRequestBranch
	Type     utils.Literal[SDKControlQueryMcpGetServerRequest] `json:"type"`
	ServerID string                                            `json:"server_id"`
}

func (SDKControlQueryMcpGetServerRequest) JSONLiteral() string { return `"query.mcp.get_server"` }

type SDKControlQueryMcpCallToolRequest struct {
	controlRequestBranch
	Type      utils.Literal[SDKControlQueryMcpCallToolRequest] `json:"type"`
	ServerID  string                                           `json:"server_id"`
	ToolName  string                                           `json:"tool_name"`
	Arguments *map[string]json.RawMessage                      `json:"arguments,omitempty"`
	Meta      *map[string]json.RawMessage                      `json:"_meta,omitempty"`
}

func (SDKControlQueryMcpCallToolRequest) JSONLiteral() string { return `"query.mcp.call_tool"` }

type SDKControlQueryMcpListResourcesRequest struct {
	controlRequestBranch
	Type     utils.Literal[SDKControlQueryMcpListResourcesRequest] `json:"type"`
	ServerID string                                                `json:"server_id"`
	Cursor   *string                                               `json:"cursor,omitempty"`
}

func (SDKControlQueryMcpListResourcesRequest) JSONLiteral() string {
	return `"query.mcp.list_resources"`
}

type SDKControlQueryMcpReadResourceRequest struct {
	controlRequestBranch
	Type     utils.Literal[SDKControlQueryMcpReadResourceRequest] `json:"type"`
	ServerID string                                               `json:"server_id"`
	URI      string                                               `json:"uri"`
}

func (SDKControlQueryMcpReadResourceRequest) JSONLiteral() string { return `"query.mcp.read_resource"` }

type SDKControlQueryMcpSubscribeResourceRequest struct {
	controlRequestBranch
	Type     utils.Literal[SDKControlQueryMcpSubscribeResourceRequest] `json:"type"`
	ServerID string                                                    `json:"server_id"`
	URI      string                                                    `json:"uri"`
}

func (SDKControlQueryMcpSubscribeResourceRequest) JSONLiteral() string {
	return `"query.mcp.subscribe_resource"`
}

type SDKControlQueryMcpUnsubscribeResourceRequest struct {
	controlRequestBranch
	Type     utils.Literal[SDKControlQueryMcpUnsubscribeResourceRequest] `json:"type"`
	ServerID string                                                      `json:"server_id"`
	URI      string                                                      `json:"uri"`
}

func (SDKControlQueryMcpUnsubscribeResourceRequest) JSONLiteral() string {
	return `"query.mcp.unsubscribe_resource"`
}

type SDKControlQueryMcpReconnectServerRequest struct {
	controlRequestBranch
	Type     utils.Literal[SDKControlQueryMcpReconnectServerRequest] `json:"type"`
	ServerID string                                                  `json:"server_id"`
}

func (SDKControlQueryMcpReconnectServerRequest) JSONLiteral() string {
	return `"query.mcp.reconnect_server"`
}

type SDKControlQueryMcpReloadServersRequest struct {
	controlRequestBranch
	Type      utils.Literal[SDKControlQueryMcpReloadServersRequest] `json:"type"`
	Plugins   *bool                                                 `json:"plugins,omitempty"`
	ServerIDs *[]string                                             `json:"server_ids,omitempty"` // 省略时全量刷新。
}

func (SDKControlQueryMcpReloadServersRequest) JSONLiteral() string {
	return `"query.mcp.reload_servers"`
}

type SDKControlQueryMcpConfigureServersRequest interface {
	SDKControlRequestInner
	isConfigureServersRequest()
}
type SDKControlQueryMcpReplaceServers struct {
	controlRequestBranch
	Type    utils.Literal[queryConfigureServersType]        `json:"type"`
	Op      utils.Literal[SDKControlQueryMcpReplaceServers] `json:"op"`
	Servers map[string]json.RawMessage                      `json:"servers"`
}

func (SDKControlQueryMcpReplaceServers) JSONLiteral() string { return `"replace"` }

type queryConfigureServersType struct{}

func (queryConfigureServersType) JSONLiteral() string { return `"query.mcp.configure_servers"` }

type SDKControlQueryMcpSetServerEnabled struct {
	controlRequestBranch
	Type     utils.Literal[queryConfigureServersType]          `json:"type"`
	Op       utils.Literal[SDKControlQueryMcpSetServerEnabled] `json:"op"`
	ServerID string                                            `json:"server_id"`
	Enabled  bool                                              `json:"enabled"`
}

func (SDKControlQueryMcpSetServerEnabled) JSONLiteral() string        { return `"set_enabled"` }
func (SDKControlQueryMcpReplaceServers) isConfigureServersRequest()   {}
func (SDKControlQueryMcpSetServerEnabled) isConfigureServersRequest() {}

type SDKControlQueryMcpAuthRequest struct {
	controlRequestBranch
	Type        utils.Literal[SDKControlQueryMcpAuthRequest] `json:"type"`
	Action      SDKControlMcpAuthAction                      `json:"action"` // start、complete、cancel、clear 或 inject。
	ServerID    string                                       `json:"server_id"`
	RedirectURI *string                                      `json:"redirect_uri,omitempty"`
	CallbackURL *string                                      `json:"callback_url,omitempty"`
	Token       *OAuthToken                                  `json:"token,omitempty"`
}

func (SDKControlQueryMcpAuthRequest) JSONLiteral() string { return `"query.mcp.auth"` }

// -------------------------------------------------------------------------
// TS 适配层: src/protocol/control.ts  SDKControlQueryMcpAuthRequest.action
// -------------------------------------------------------------------------
// SDKControlMcpAuthAction 表示 MCP 会话授权的五种操作。
type SDKControlMcpAuthAction = utils.StringEnum[controlMcpAuthAction]

type controlMcpAuthAction struct{}

func (controlMcpAuthAction) StringEnumValues() []string {
	return []string{"start", "complete", "cancel", "clear", "inject"}
}

func (r *SDKControlQueryMcpAuthRequest) UnmarshalJSON(data []byte) error {
	type fields SDKControlQueryMcpAuthRequest
	return unmarshalRequiredControlFields(data, (*fields)(r), "action")
}

type SDKControlApplyFlagSettingsRequest struct {
	controlRequestBranch
	Type     utils.Literal[SDKControlApplyFlagSettingsRequest] `json:"type"`
	Settings map[string]json.RawMessage                        `json:"settings"`
}

func (SDKControlApplyFlagSettingsRequest) JSONLiteral() string { return `"apply_flag_settings"` }

type SDKControlGetSettingsRequest struct {
	controlRequestBranch
	Type utils.Literal[SDKControlGetSettingsRequest] `json:"type"`
}

func (SDKControlGetSettingsRequest) JSONLiteral() string { return `"get_settings"` }

type SDKControlElicitationRequest interface {
	SDKControlRequestInner
	isElicitationRequest()
}
type SDKControlElicitationPrompt struct {
	controlRequestBranch
	Subtype         utils.Literal[SDKControlElicitationPrompt] `json:"subtype"`
	McpServerName   string                                     `json:"mcp_server_name"`
	Message         string                                     `json:"message"`
	Mode            *SDKControlElicitationMode                 `json:"mode,omitempty"` // form 或 url。
	URL             *string                                    `json:"url,omitempty"`
	ElicitationID   *string                                    `json:"elicitation_id,omitempty"`
	RequestedSchema *map[string]json.RawMessage                `json:"requested_schema,omitempty"`
	Title           *string                                    `json:"title,omitempty"`
	DisplayName     *string                                    `json:"display_name,omitempty"`
	Description     *string                                    `json:"description,omitempty"`
}

func (SDKControlElicitationPrompt) JSONLiteral() string { return `"elicitation"` }

// -------------------------------------------------------------------------
// TS 适配层: src/protocol/control.ts  SDKControlElicitationRequest.mode
// -------------------------------------------------------------------------
// SDKControlElicitationMode 区分表单和 URL 两种交互方式。
type SDKControlElicitationMode = utils.StringEnum[controlElicitationMode]

type controlElicitationMode struct{}

func (controlElicitationMode) StringEnumValues() []string {
	return []string{"form", "url"}
}

type SDKControlElicitationResponse struct {
	controlRequestBranch
	Type          utils.Literal[SDKControlElicitationResponse] `json:"type"`
	ElicitationID string                                       `json:"elicitation_id"`
	Prompt        string                                       `json:"prompt"`
	Options       *[]string                                    `json:"options,omitempty"`
	ToolUseID     *string                                      `json:"tool_use_id,omitempty"`
}

func (SDKControlElicitationPrompt) isElicitationRequest()   {}
func (SDKControlElicitationResponse) isElicitationRequest() {}

func (SDKControlElicitationResponse) JSONLiteral() string { return `"elicitation_response"` }

type SDKControlEndSessionRequest struct {
	controlRequestBranch
	Type   utils.Literal[SDKControlEndSessionRequest] `json:"type"`
	Reason *string                                    `json:"reason,omitempty"`
}

func (SDKControlEndSessionRequest) JSONLiteral() string { return `"end_session"` }

type SDKControlChannelEnableRequest struct {
	controlRequestBranch
	Type    utils.Literal[SDKControlChannelEnableRequest] `json:"type"`
	Channel string                                        `json:"channel"`
	Enabled bool                                          `json:"enabled"`
}

func (SDKControlChannelEnableRequest) JSONLiteral() string { return `"channel_enable"` }

type SDKControlEnableRemoteProjectionRequest struct {
	controlRequestBranch
	Type                           utils.Literal[SDKControlEnableRemoteProjectionRequest] `json:"type"`
	RemoteSessionID                string                                                 `json:"remote_session_id"`
	SuppressInitialIdleStateEvents *bool                                                  `json:"suppress_initial_idle_state_events,omitempty"`
	SkipInitialFlush               *bool                                                  `json:"skip_initial_flush,omitempty"`
	FromSequenceNum                *int                                                   `json:"from_sequence_num,omitempty"`
}

func (SDKControlEnableRemoteProjectionRequest) JSONLiteral() string {
	return `"enable_remote_projection"`
}

type SDKControlDisableRemoteProjectionRequest struct {
	controlRequestBranch
	Type utils.Literal[SDKControlDisableRemoteProjectionRequest] `json:"type"`
}

func (SDKControlDisableRemoteProjectionRequest) JSONLiteral() string {
	return `"disable_remote_projection"`
}

// SDKControlGetByokConfigRequest 请求服务端 BYOK 供应商目录。
type SDKControlGetByokConfigRequest struct {
	controlRequestBranch
	Type utils.Literal[SDKControlGetByokConfigRequest] `json:"type"`
}

func (SDKControlGetByokConfigRequest) JSONLiteral() string { return `"get_byok_config"` }

type SDKControlGetByokConfigResponse struct {
	Providers []BYOKProviderInfo `json:"providers"`
}

// BYOKModelValidationInput 是交给 CLI 校验的第三方模型凭证。
type BYOKModelValidationInput struct {
	Provider string  `json:"provider"`        // Provider 是 BYOK 供应商标识，例如 openai、deepseek 或 kimi。
	Model    string  `json:"model"`           // Model 是要校验的第三方模型标识。
	APIKey   string  `json:"api_key"`         // APIKey 是用户提供的第三方 API 密钥。
	URL      *string `json:"url,omitempty"`   // URL 可覆盖供应商的基准地址。
	Style    *string `json:"style,omitempty"` // Style 是供应商的协议格式，例如 openai。
}

type SDKControlValidateByokModelRequest struct {
	controlRequestBranch
	BYOKModelValidationInput
	Type utils.Literal[SDKControlValidateByokModelRequest] `json:"type"`
}

func (SDKControlValidateByokModelRequest) JSONLiteral() string { return `"validate_byok_model"` }

type SDKControlValidateByokModelResponse struct {
	Success bool `json:"success"`
}

type ByokProtocol string

const (
	ByokProtocolOpenAI          ByokProtocol = "openai"
	ByokProtocolOpenAIResponses ByokProtocol = "openai-responses"
	ByokProtocolAnthropic       ByokProtocol = "anthropic"
)

type ByokModelConfigInfo struct {
	Key                       string    `json:"key"`
	DisplayName               string    `json:"displayName"`
	Provider                  string    `json:"provider"`
	Model                     string    `json:"model"`
	Type                      *string   `json:"type,omitempty"`
	BaseURL                   *string   `json:"baseUrl,omitempty"`
	Style                     *string   `json:"style,omitempty"`
	Vision                    bool      `json:"vision"`
	Reasoning                 bool      `json:"reasoning"`
	MaxInputTokens            int       `json:"maxInputTokens"`
	ReasoningEfforts          *[]string `json:"reasoningEfforts,omitempty"`
	SupportsDisabledReasoning *bool     `json:"supportsDisabledReasoning,omitempty"`
	ReasoningEffort           *string   `json:"reasoningEffort,omitempty"`
	AvailableContextWindows   *[]int    `json:"availableContextWindows,omitempty"`
	ContextWindow             *int      `json:"contextWindow,omitempty"`
}

type CustomByokProviderConfigInfo struct {
	ProviderID     string                     `json:"providerId"`
	DisplayName    string                     `json:"displayName"`
	BaseURL        string                     `json:"baseUrl"`
	ProviderType   CustomByokProviderType     `json:"providerType"`
	Protocol       ByokProtocol               `json:"protocol"`
	AuthType       CustomByokProviderAuthType `json:"authType"`
	DefaultModelID string                     `json:"defaultModelId"`
	Models         []struct {
		ID               string    `json:"id"`
		DisplayName      string    `json:"displayName"`
		Vision           bool      `json:"vision"`
		Reasoning        bool      `json:"reasoning"`
		MaxInputTokens   int       `json:"maxInputTokens"`
		MaxOutputTokens  int       `json:"maxOutputTokens"`
		ReasoningEfforts *[]string `json:"reasoningEfforts,omitempty"`
	} `json:"models"`
}

// -------------------------------------------------------------------------
// TS 适配层: src/protocol/control.ts  CustomByokProviderConfigInfo.providerType, CustomByokProviderConfigInfo.authType
// -------------------------------------------------------------------------
// 配置读取结果只返回标准供应商类型和认证方式。
type CustomByokProviderType = utils.StringEnum[customByokProviderType]
type CustomByokProviderAuthType = utils.StringEnum[customByokProviderAuthType]

type customByokProviderType struct{}
type customByokProviderAuthType struct{}

func (customByokProviderType) StringEnumValues() []string {
	return []string{"openai-compatible", "alibaba"}
}

func (customByokProviderAuthType) StringEnumValues() []string {
	return []string{"bearer", "api-key"}
}

func (r *CustomByokProviderConfigInfo) UnmarshalJSON(data []byte) error {
	type fields CustomByokProviderConfigInfo
	return unmarshalRequiredControlFields(data, (*fields)(r), "providerType", "authType")
}

// ByokConfigInfo 是 CLI 返回的已保存配置，其中不包含密钥。
type ByokConfigInfo interface {
	isByokConfigInfo()
}

func (ByokModelConfigInfo) isByokConfigInfo()          {}
func (CustomByokProviderConfigInfo) isByokConfigInfo() {}

type ByokModelConfigInput struct {
	Provider        string            `json:"provider"`
	Model           string            `json:"model"`
	Parameters      map[string]string `json:"parameters"`
	Key             *string           `json:"key,omitempty"`
	DisplayName     *string           `json:"displayName,omitempty"`
	Type            *string           `json:"type,omitempty"`
	BaseURL         *string           `json:"baseUrl,omitempty"`
	Style           *string           `json:"style,omitempty"`
	ReasoningEffort *string           `json:"reasoningEffort,omitempty"`
	ContextWindow   *int              `json:"contextWindow,omitempty"`
}

type CustomByokProviderThinkingMode string

const (
	CustomByokProviderThinkingModeEnabled  CustomByokProviderThinkingMode = "enabled"
	CustomByokProviderThinkingModeAdaptive CustomByokProviderThinkingMode = "adaptive"
)

type CustomByokProviderReasoningEffortLevel string

const (
	CustomByokProviderReasoningEffortLevelLow    CustomByokProviderReasoningEffortLevel = "low"
	CustomByokProviderReasoningEffortLevelMedium CustomByokProviderReasoningEffortLevel = "medium"
	CustomByokProviderReasoningEffortLevelHigh   CustomByokProviderReasoningEffortLevel = "high"
	CustomByokProviderReasoningEffortLevelXHigh  CustomByokProviderReasoningEffortLevel = "xhigh"
	CustomByokProviderReasoningEffortLevelMax    CustomByokProviderReasoningEffortLevel = "max"
)

type CustomByokProviderThinkingCapabilitiesInput struct {
	Modes                    []CustomByokProviderThinkingMode          `json:"modes"`
	PreferredMode            *CustomByokProviderThinkingMode           `json:"preferredMode,omitempty"`
	RequiresBudgetForEnabled *bool                                     `json:"requiresBudgetForEnabled,omitempty"`
	SupportsEffort           *bool                                     `json:"supportsEffort,omitempty"`
	SupportedEffortLevels    *[]CustomByokProviderReasoningEffortLevel `json:"supportedEffortLevels,omitempty"`
	RequiredBetasForEffort   *[]string                                 `json:"requiredBetasForEffort,omitempty"`
}

type CustomByokProviderModelCapabilitiesInput struct {
	Tools        *bool                                        `json:"tools,omitempty"`
	Vision       *bool                                        `json:"vision,omitempty"`
	CacheControl *bool                                        `json:"cacheControl,omitempty"`
	Thinking     *CustomByokProviderThinkingCapabilitiesInput `json:"thinking,omitempty"`
}

type CustomByokProviderModelInput struct {
	Model           string                                    `json:"model"`
	DisplayName     *string                                   `json:"displayName,omitempty"`
	ContextWindow   *int                                      `json:"contextWindow,omitempty"`
	MaxOutputTokens *int                                      `json:"maxOutputTokens,omitempty"`
	Capabilities    *CustomByokProviderModelCapabilitiesInput `json:"capabilities,omitempty"`
}

type CustomByokProviderConfigInput struct {
	ProviderID  string                          `json:"providerId"`
	BaseURL     string                          `json:"baseUrl"`
	APIKey      string                          `json:"apiKey"`
	Type        *CustomByokProviderInputType    `json:"type,omitempty"`
	Protocol    *ByokProtocol                   `json:"protocol,omitempty"`
	AuthType    *CustomByokProviderAuthType     `json:"authType,omitempty"`
	DisplayName *string                         `json:"displayName,omitempty"`
	Model       *string                         `json:"model,omitempty"`
	Models      *[]CustomByokProviderModelInput `json:"models,omitempty"`
}

// -------------------------------------------------------------------------
// TS 适配层: src/protocol/control.ts  CustomByokProviderConfigInput.type, UpdateCustomByokProviderConfigInput.type
// -------------------------------------------------------------------------
// 自定义供应商的配置输入还支持 aliyun-bailian。
type CustomByokProviderInputType = utils.StringEnum[customByokProviderInputType]

type customByokProviderInputType struct{}

func (customByokProviderInputType) StringEnumValues() []string {
	return []string{"openai-compatible", "alibaba", "aliyun-bailian"}
}

type CreateByokConfigInput interface {
	isCreateByokConfigInput()
}

func (ByokModelConfigInput) isCreateByokConfigInput()          {}
func (CustomByokProviderConfigInput) isCreateByokConfigInput() {}

type UpdateByokModelConfigInput struct {
	Key             string             `json:"key"`
	Parameters      *map[string]string `json:"parameters,omitempty"`
	DisplayName     *string            `json:"displayName,omitempty"`
	BaseURL         *string            `json:"baseUrl,omitempty"`
	Style           *string            `json:"style,omitempty"`
	ReasoningEffort *string            `json:"reasoningEffort,omitempty"`
	ContextWindow   *int               `json:"contextWindow,omitempty"`
}

type UpdateCustomByokProviderConfigInput struct {
	ProviderID  string                          `json:"providerId"`
	BaseURL     *string                         `json:"baseUrl,omitempty"`
	APIKey      *string                         `json:"apiKey,omitempty"`
	Type        *CustomByokProviderInputType    `json:"type,omitempty"`
	Protocol    *ByokProtocol                   `json:"protocol,omitempty"`
	AuthType    *CustomByokProviderAuthType     `json:"authType,omitempty"`
	DisplayName *string                         `json:"displayName,omitempty"`
	Model       *string                         `json:"model,omitempty"`
	Models      *[]CustomByokProviderModelInput `json:"models,omitempty"`
}

type UpdateByokConfigInput interface {
	isUpdateByokConfigInput()
}

func (UpdateByokModelConfigInput) isUpdateByokConfigInput()          {}
func (UpdateCustomByokProviderConfigInput) isUpdateByokConfigInput() {}

// -------------------------------------------------------------------------
// TS 适配层: src/protocol/control.ts  DeleteByokConfigInput, ByokConfigReference
// -------------------------------------------------------------------------
// 已保存模型键和自定义供应商 ID 是互斥的分支，各自保留原始 JSON 键。
type DeleteByokConfigInput interface {
	isDeleteByokConfigInput()
}

type ByokConfigKey struct {
	Key string `json:"key"`
}

type ByokConfigProviderID struct {
	ProviderID string `json:"providerId"`
}

func (ByokConfigKey) isDeleteByokConfigInput()        {}
func (ByokConfigProviderID) isDeleteByokConfigInput() {}

// -------------------------------------------------------------------------
// TS 适配层: src/protocol/control.ts  SetModelPreferencesInput
// -------------------------------------------------------------------------
// SetModelPreferencesInput 以独立分支定位已保存的账号模型或自定义供应商模型。
type SetModelPreferencesInput interface {
	isSetModelPreferencesInput()
}

type ByokModelPreferencesInput struct {
	Key         string           `json:"key"` // Key 是创建或列出 BYOK 配置时返回的已保存配置键。
	Preferences ModelPreferences `json:"preferences"`
}

type CustomProviderModelPreferencesInput struct {
	ProviderID  string           `json:"providerId"`
	Model       string           `json:"model"` // Model 是供应商内的上游模型标识，不含 ProviderID 前缀。
	Preferences ModelPreferences `json:"preferences"`
}

type ModelPreferences struct {
	MaxTokens json.RawMessage `json:"maxTokens,omitempty"` // MaxTokens 使用正整数保存上限，null 清除，缺省时保留原值。业务覆盖值优先。
}

// -------------------------------------------------------------------------
// TS 适配层: src/protocol/control.ts  SetModelPreferencesInput.preferences.maxTokens
// -------------------------------------------------------------------------
// RawMessage 保留缺省、null 与数字的区别，编码和解码均校验数字类型。
func (p ModelPreferences) MarshalJSON() ([]byte, error) {
	if err := utils.ValidateOptionalJSONNumber(p.MaxTokens); err != nil {
		return nil, fmt.Errorf("maxTokens: %w", err)
	}
	type fields ModelPreferences
	return json.Marshal(fields(p))
}

func (p *ModelPreferences) UnmarshalJSON(data []byte) error {
	type fields ModelPreferences
	var decoded fields
	if err := json.Unmarshal(data, &decoded); err != nil {
		return err
	}
	if err := utils.ValidateOptionalJSONNumber(decoded.MaxTokens); err != nil {
		return fmt.Errorf("maxTokens: %w", err)
	}
	*p = ModelPreferences(decoded)
	return nil
}

func (ByokModelPreferencesInput) isSetModelPreferencesInput()           {}
func (CustomProviderModelPreferencesInput) isSetModelPreferencesInput() {}

type CheckByokConfigInput = CreateByokConfigInput

type ByokConfigReference interface {
	isByokConfigReference()
}

func (ByokConfigKey) isByokConfigReference()        {}
func (ByokConfigProviderID) isByokConfigReference() {}

type ByokConfigCheckResult struct {
	Success   bool    `json:"success"`
	Error     *string `json:"error,omitempty"`     // Error 是具体失败原因，其中的凭证用 [REDACTED] 替换。
	Code      *string `json:"code,omitempty"`      // Code 是校验或传输错误码。无法取得时使用 BYOK_CHECK_FAILED。
	RequestID *string `json:"requestId,omitempty"` // RequestID 是用于关联 CLI 日志的控制请求 ID。
	Details   *struct {
		Field        *string `json:"field,omitempty"`
		HTTPStatus   *int    `json:"httpStatus,omitempty"`
		UpstreamCode *string `json:"upstreamCode,omitempty"`
	} `json:"details,omitempty"`
}

type SDKControlListByokConfigsRequest struct {
	controlRequestBranch
	Type utils.Literal[SDKControlListByokConfigsRequest] `json:"type"`
	UID  *string                                         `json:"uid,omitempty"`
}

func (SDKControlListByokConfigsRequest) JSONLiteral() string { return `"list_byok_configs"` }

type SDKControlListByokConfigsResponse struct {
	Configs []ByokConfigInfo `json:"configs"`
}
type SDKControlCreateByokConfigRequest struct {
	controlRequestBranch
	Type   utils.Literal[SDKControlCreateByokConfigRequest] `json:"type"`
	Config CreateByokConfigInput                            `json:"config"`
}

func (SDKControlCreateByokConfigRequest) JSONLiteral() string { return `"create_byok_config"` }

type SDKControlCreateByokConfigResponse struct {
	Config ByokConfigReference `json:"config"`
}
type SDKControlUpdateByokConfigRequest struct {
	controlRequestBranch
	Type   utils.Literal[SDKControlUpdateByokConfigRequest] `json:"type"`
	Config UpdateByokConfigInput                            `json:"config"`
}

func (SDKControlUpdateByokConfigRequest) JSONLiteral() string { return `"update_byok_config"` }

type SDKControlDeleteByokConfigRequest struct {
	controlRequestBranch
	Type   utils.Literal[SDKControlDeleteByokConfigRequest] `json:"type"`
	Target DeleteByokConfigInput                            `json:"target"`
}

func (SDKControlDeleteByokConfigRequest) JSONLiteral() string { return `"delete_byok_config"` }

type SDKControlCheckByokConfigRequest struct {
	controlRequestBranch
	Type   utils.Literal[SDKControlCheckByokConfigRequest] `json:"type"`
	Config CheckByokConfigInput                            `json:"config"`
}

func (SDKControlCheckByokConfigRequest) JSONLiteral() string { return `"check_byok_config"` }

type SDKControlCheckByokConfigResponse = ByokConfigCheckResult

// -------------------------------------------------------------------------
// TS 适配层: src/protocol/control.ts  ByokConfigInfo, CreateByokConfigInput, UpdateByokConfigInput, ByokConfigReference
// -------------------------------------------------------------------------
// 这些联合没有公共 type 标签。providerId 标识自定义供应商，账号 BYOK 分支
// 在创建时用 provider，读取、更新和删除时用 key。
func decodeByokBranch[T any](data json.RawMessage, accountKey string, account, custom T) (T, error) {
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(data, &keys); err != nil {
		return account, err
	}
	branch := account
	if _, ok := keys["providerId"]; ok {
		branch = custom
	} else if _, ok := keys[accountKey]; !ok {
		return account, fmt.Errorf("BYOK configuration requires providerId or %s", accountKey)
	}
	return branch, json.Unmarshal(data, branch)
}

func (r *SDKControlListByokConfigsResponse) UnmarshalJSON(data []byte) error {
	var wire struct {
		Configs []json.RawMessage `json:"configs"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	result := make([]ByokConfigInfo, len(wire.Configs))
	for i, raw := range wire.Configs {
		config, err := decodeByokBranch[ByokConfigInfo](raw, "key", new(ByokModelConfigInfo), new(CustomByokProviderConfigInfo))
		if err != nil {
			return err
		}
		result[i] = config
	}
	r.Configs = result
	return nil
}

type byokRequestPayload[T interface{ JSONLiteral() string }] struct {
	Type   utils.Literal[T] `json:"type"`
	Config json.RawMessage  `json:"config"`
	Target json.RawMessage  `json:"target"`
}

func (r *SDKControlCreateByokConfigRequest) UnmarshalJSON(data []byte) error {
	var wire byokRequestPayload[SDKControlCreateByokConfigRequest]
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	config, err := decodeByokBranch[CreateByokConfigInput](wire.Config, "provider", new(ByokModelConfigInput), new(CustomByokProviderConfigInput))
	if err != nil {
		return err
	}
	*r = SDKControlCreateByokConfigRequest{Type: wire.Type, Config: config}
	return nil
}
func (r *SDKControlCreateByokConfigResponse) UnmarshalJSON(data []byte) error {
	var wire struct {
		Config json.RawMessage `json:"config"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	config, err := decodeByokBranch[ByokConfigReference](wire.Config, "key", new(ByokConfigKey), new(ByokConfigProviderID))
	if err != nil {
		return err
	}
	r.Config = config
	return nil
}
func (r *SDKControlUpdateByokConfigRequest) UnmarshalJSON(data []byte) error {
	var wire byokRequestPayload[SDKControlUpdateByokConfigRequest]
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	config, err := decodeByokBranch[UpdateByokConfigInput](wire.Config, "key", new(UpdateByokModelConfigInput), new(UpdateCustomByokProviderConfigInput))
	if err != nil {
		return err
	}
	*r = SDKControlUpdateByokConfigRequest{Type: wire.Type, Config: config}
	return nil
}
func (r *SDKControlDeleteByokConfigRequest) UnmarshalJSON(data []byte) error {
	var wire byokRequestPayload[SDKControlDeleteByokConfigRequest]
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	target, err := decodeByokBranch[DeleteByokConfigInput](wire.Target, "key", new(ByokConfigKey), new(ByokConfigProviderID))
	if err != nil {
		return err
	}
	*r = SDKControlDeleteByokConfigRequest{Type: wire.Type, Target: target}
	return nil
}
func (r *SDKControlCheckByokConfigRequest) UnmarshalJSON(data []byte) error {
	var wire byokRequestPayload[SDKControlCheckByokConfigRequest]
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	config, err := decodeByokBranch[CheckByokConfigInput](wire.Config, "provider", new(ByokModelConfigInput), new(CustomByokProviderConfigInput))
	if err != nil {
		return err
	}
	*r = SDKControlCheckByokConfigRequest{Type: wire.Type, Config: config}
	return nil
}

// BYOKLocalizedName 由服务端下发，供宿主按界面语言选择。空字符串表示该语言未提供名称。
type BYOKLocalizedName struct {
	EnUS string `json:"en_us"`
	CnZh string `json:"cn_zh"`
}

// BYOKProviderInfo 描述 BYOK 目录中的第三方模型供应商。
type BYOKProviderInfo struct {
	Key             string              `json:"key"`                         // Key 是供应商标识，例如 openai 或 deepseek。
	DisplayName     string              `json:"display_name"`                // DisplayName 保留 CLI 英文优先的回退规则，供旧宿主展示。
	DisplayNameI18n *BYOKLocalizedName  `json:"display_name_i18n,omitempty"` // DisplayNameI18n 是可选的双语名称。旧 CLI 或目录仅给字符串时缺省。
	Source          *string             `json:"source,omitempty"`            // Source 是服务端提供的来源元数据，例如 custom。
	APIKeyURL       string              `json:"api_key_url"`                 // APIKeyURL 指向获取密钥的页面。
	URL             string              `json:"url"`                         // URL 是推理请求的基准地址。
	Fields          []BYOKFieldInfo     `json:"fields"`                      // Fields 是需要用户填写的字段。
	Types           []BYOKModelTypeInfo `json:"types"`                       // Types 列出供应商提供的模型分组。
}

// BYOKFieldInfo 描述供应商的配置字段，例如 api_key。
type BYOKFieldInfo struct {
	Key             string             `json:"key"`
	DisplayName     string             `json:"display_name"`
	DisplayNameI18n *BYOKLocalizedName `json:"display_name_i18n,omitempty"` // DisplayNameI18n 由服务端提供，宿主可按界面语言选择。
	Type            string             `json:"type"`
	Mandatory       *bool              `json:"mandatory,omitempty"` // Mandatory 表示用户必须填写此字段。
}

// BYOKModelTypeInfo 是供应商的一组模型，例如 Chat 或 Reasoning。
type BYOKModelTypeInfo struct {
	Key             *string            `json:"key,omitempty"` // Key 是分组标识，例如 cp、tp 或 pg。
	DisplayName     string             `json:"display_name"`
	DisplayNameI18n *BYOKLocalizedName `json:"display_name_i18n,omitempty"` // DisplayNameI18n 由服务端提供，宿主可按界面语言选择。
	Models          []BYOKModelInfo    `json:"models"`
}

// BYOKModelInfo 描述供应商提供的一种模型。
type BYOKModelInfo struct {
	Key              string    `json:"key"`
	DisplayName      string    `json:"display_name"`
	IsVl             bool      `json:"is_vl"`
	IsReasoning      bool      `json:"is_reasoning"`
	Format           string    `json:"format"`
	MaxInputTokens   int       `json:"max_input_tokens"`
	Efforts          *[]string `json:"efforts,omitempty"`           // Efforts 列出支持的显式推理强度。
	SupportsDisabled *bool     `json:"supports_disabled,omitempty"` // SupportsDisabled 表示能否显式关闭推理。
}

// CustomModel 是本次推理使用的第三方配置。SDK 转发前将缺省的 Style 补为 openai。
type CustomModel struct {
	Provider string  `json:"provider"`
	APIKey   string  `json:"api_key"`
	Model    *string `json:"model,omitempty"` // 通常与外层的模型标识一致。
	URL      *string `json:"url,omitempty"`   // 自定义服务地址。
	Style    *string `json:"style,omitempty"`
	IsVl     *bool   `json:"isVl,omitempty"` // 模型是否接受视觉输入。
}

type SDKControlMcpInjectTokenRequest struct {
	controlRequestBranch
	Type       utils.Literal[SDKControlMcpInjectTokenRequest] `json:"type"`
	ServerName string                                         `json:"serverName"`
	Token      OAuthToken                                     `json:"token"`
}

func (SDKControlMcpInjectTokenRequest) JSONLiteral() string { return `"mcp_inject_token"` }

type SDKControlMcpAuthenticateRequest struct {
	controlRequestBranch
	Type        utils.Literal[SDKControlMcpAuthenticateRequest] `json:"type"`
	ServerName  string                                          `json:"serverName"`
	RedirectURI *string                                         `json:"redirectUri,omitempty"`
}

func (SDKControlMcpAuthenticateRequest) JSONLiteral() string { return `"mcp_authenticate"` }

type SDKControlMcpOAuthCallbackUrlRequest struct {
	controlRequestBranch
	Type        utils.Literal[SDKControlMcpOAuthCallbackUrlRequest] `json:"type"`
	ServerName  string                                              `json:"serverName"`
	CallbackURL string                                              `json:"callbackUrl"`
}

func (SDKControlMcpOAuthCallbackUrlRequest) JSONLiteral() string { return `"mcp_oauth_callback_url"` }

type SDKControlMcpClearAuthRequest struct {
	controlRequestBranch
	Type       utils.Literal[SDKControlMcpClearAuthRequest] `json:"type"`
	ServerName string                                       `json:"serverName"`
}

func (SDKControlMcpClearAuthRequest) JSONLiteral() string { return `"mcp_clear_auth"` }

type SDKControlListPluginsRequest struct {
	controlRequestBranch
	Type utils.Literal[SDKControlListPluginsRequest] `json:"type"`
}

func (SDKControlListPluginsRequest) JSONLiteral() string { return `"list_plugins"` }

// -------------------------------------------------------------------------
// TS 适配层: src/protocol/control.ts  SDKControlListPluginsResponse
// -------------------------------------------------------------------------
// PluginDetails 定义在 src/types/plugins.ts。直接导入会形成
// protocol → internal/types → protocol。响应使用自身的线结构描述插件明细。
type SDKControlListPluginsResponse struct {
	Plugins []ListPluginsResponsePlugin `json:"plugins"`
}

// ListPluginsResponsePlugin 是插件列表响应中的一项，字段与 SDK 插件明细的 JSON 对应。
type ListPluginsResponsePlugin struct {
	PluginInfo
	ID          string                       `json:"id"`
	Source      string                       `json:"source"`
	Version     string                       `json:"version"`
	Scope       string                       `json:"scope"`
	Enabled     bool                         `json:"enabled"`
	CanDisable  bool                         `json:"canDisable"`
	DisplayName *string                      `json:"displayName,omitempty"`
	Description *string                      `json:"description,omitempty"`
	InstalledAt *string                      `json:"installedAt,omitempty"`
	LastUpdated *string                      `json:"lastUpdated,omitempty"`
	ProjectPath *string                      `json:"projectPath,omitempty"` // ProjectPath 是项目或本地作用域条目的项目根目录。
	Resources   ListPluginsResponseResources `json:"resources"`
}

// ListPluginsResponseResources 列出该插件提供的资源。
type ListPluginsResponseResources struct {
	Skills []struct {
		Name         string  `json:"name"`
		Description  *string `json:"description,omitempty"`
		ArgumentHint *string `json:"argumentHint,omitempty"`
	} `json:"skills"`
	Agents []struct {
		Name        string  `json:"name"`
		Description *string `json:"description,omitempty"`
		Color       *string `json:"color,omitempty"`
	} `json:"agents"`
	McpServers []struct {
		Name        string  `json:"name"`
		Description *string `json:"description,omitempty"`
		Type        *string `json:"type,omitempty"`
	} `json:"mcpServers"`
	Commands []struct {
		Name         string  `json:"name"`
		Description  *string `json:"description,omitempty"`
		ArgumentHint *string `json:"argumentHint,omitempty"`
	} `json:"commands"`
	Hooks []struct {
		Event   string  `json:"event"`
		Matcher *string `json:"matcher,omitempty"`
		Type    string  `json:"type"`
	} `json:"hooks"`
}

// SDKControlStopTaskRequest 按稳定公开任务 ID 停止运行中的任务。
type SDKControlStopTaskRequest struct {
	controlRequestBranch
	Subtype utils.Literal[SDKControlStopTaskRequest] `json:"subtype"`
	TaskID  string                                   `json:"task_id"`
}

func (SDKControlStopTaskRequest) JSONLiteral() string { return `"stop_task"` }

// SDKControlBackgroundTasksRequest 将前台 Bash/Agent 执行转入后台。
type SDKControlBackgroundTasksRequest struct {
	controlRequestBranch
	Subtype   utils.Literal[SDKControlBackgroundTasksRequest] `json:"subtype"`
	ToolUseID *string                                         `json:"tool_use_id,omitempty"` // 缺省时处理所有符合条件的前台执行。
}

func (SDKControlBackgroundTasksRequest) JSONLiteral() string { return `"background_tasks"` }

type SDKControlBackgroundTasksResponse struct {
	Backgrounded *bool `json:"backgrounded,omitempty"` // 定向操作提供此值，批量操作可省略。
}

// SDKPlanModeSnapshot 记录主会话独立于工具权限的计划模式状态。
type SDKPlanModeSnapshot struct {
	Active bool `json:"active"`
}
type SDKControlSetPlanModeRequest struct {
	controlRequestBranch
	Subtype utils.Literal[SDKControlSetPlanModeRequest] `json:"subtype"`
	Active  bool                                        `json:"active"`
}

func (SDKControlSetPlanModeRequest) JSONLiteral() string { return `"set_plan_mode"` }

type SDKControlSetPlanModeResponse struct {
	PlanMode SDKPlanModeSnapshot `json:"plan_mode"`
}
type SDKControlGetPlanModeRequest struct {
	controlRequestBranch
	Subtype utils.Literal[SDKControlGetPlanModeRequest] `json:"subtype"`
}

func (SDKControlGetPlanModeRequest) JSONLiteral() string { return `"get_plan_mode"` }

type SDKControlGetPlanModeResponse struct {
	PlanMode SDKPlanModeSnapshot `json:"plan_mode"`
}

type SDKGoalStatus string

const (
	SDKGoalStatusActive        SDKGoalStatus = "active"
	SDKGoalStatusPaused        SDKGoalStatus = "paused"
	SDKGoalStatusBlocked       SDKGoalStatus = "blocked"
	SDKGoalStatusUsageLimited  SDKGoalStatus = "usage_limited"
	SDKGoalStatusBudgetLimited SDKGoalStatus = "budget_limited"
	SDKGoalStatusComplete      SDKGoalStatus = "complete"
)

type SDKGoalSnapshot struct {
	ID              string        `json:"id"`
	Objective       string        `json:"objective"`
	Status          SDKGoalStatus `json:"status"`
	TurnsUsed       int           `json:"turns_used"`
	MaxTurns        *int          `json:"max_turns,omitempty"`
	TimeUsedSeconds float64       `json:"time_used_seconds"`
	CreditsBudget   *float64      `json:"credits_budget,omitempty"`
	CreditsUsed     *float64      `json:"credits_used,omitempty"`
	CreatedAt       int64         `json:"created_at"`
	UpdatedAt       int64         `json:"updated_at"`
}

// SDKControlSetGoalRequest 缺省字段维持原值。会话空闲时将状态设为 active 会启动目标循环。
type SDKControlSetGoalRequest struct {
	controlRequestBranch
	Subtype       utils.Literal[SDKControlSetGoalRequest] `json:"subtype"`
	Objective     *string                                 `json:"objective,omitempty"`
	Status        *SDKGoalStatus                          `json:"status,omitempty"`
	CreditsBudget json.RawMessage                         `json:"credits_budget,omitempty"` // null 清除预算。
	CustomContext *map[string]string                      `json:"custom_context,omitempty"` // 启动目标时使用的推理身份。
}

func (SDKControlSetGoalRequest) JSONLiteral() string { return `"set_goal"` }

// -------------------------------------------------------------------------
// TS 适配层: src/protocol/control.ts  SDKControlSetGoalRequest.credits_budget
// -------------------------------------------------------------------------
// 缺省表示维持预算，null 清除预算，数字表示新的预算值。
func (r SDKControlSetGoalRequest) MarshalJSON() ([]byte, error) {
	if err := utils.ValidateOptionalJSONNumber(r.CreditsBudget); err != nil {
		return nil, fmt.Errorf("credits_budget: %w", err)
	}
	type fields SDKControlSetGoalRequest
	return json.Marshal(fields(r))
}

func (r *SDKControlSetGoalRequest) UnmarshalJSON(data []byte) error {
	type fields SDKControlSetGoalRequest
	var decoded fields
	if err := json.Unmarshal(data, &decoded); err != nil {
		return err
	}
	if err := utils.ValidateOptionalJSONNumber(decoded.CreditsBudget); err != nil {
		return fmt.Errorf("credits_budget: %w", err)
	}
	*r = SDKControlSetGoalRequest(decoded)
	return nil
}

type SDKControlSetGoalResponse struct {
	Goal *SDKGoalSnapshot `json:"goal"`
}

// -------------------------------------------------------------------------
// TS 适配层: src/protocol/control.ts  SDKControlSetGoalResponse.goal, SDKControlResumeGoalResponse.goal, SDKControlGetGoalResponse.goal
// -------------------------------------------------------------------------
// 目标快照是必填字段，没有快照时返回 null。
func (r *SDKControlSetGoalResponse) UnmarshalJSON(data []byte) error {
	type fields SDKControlSetGoalResponse
	return unmarshalRequiredControlFields(data, (*fields)(r), "goal")
}

type SDKControlSetGoalMaxTurnsRequest struct {
	controlRequestBranch
	Subtype  utils.Literal[SDKControlSetGoalMaxTurnsRequest] `json:"subtype"`
	MaxTurns *int                                            `json:"max_turns"` // 仅影响之后创建的目标。null 恢复 CLI 默认值，-1 移除轮数上限。
}

func (SDKControlSetGoalMaxTurnsRequest) JSONLiteral() string { return `"set_goal_max_turns"` }

// -------------------------------------------------------------------------
// TS 适配层: src/protocol/control.ts  SDKControlSetGoalMaxTurnsRequest.max_turns
// -------------------------------------------------------------------------
// max_turns 必填，显式 null 恢复 CLI 默认值。
func (r *SDKControlSetGoalMaxTurnsRequest) UnmarshalJSON(data []byte) error {
	type fields SDKControlSetGoalMaxTurnsRequest
	return unmarshalRequiredControlFields(data, (*fields)(r), "max_turns")
}

type SDKControlSetGoalMaxTurnsResponse struct {
	GoalMaxTurns int `json:"goal_max_turns"`
}
type SDKControlResumeGoalRequest struct {
	controlRequestBranch
	Subtype utils.Literal[SDKControlResumeGoalRequest] `json:"subtype"`
}

func (SDKControlResumeGoalRequest) JSONLiteral() string { return `"resume_goal"` }

type SDKControlResumeGoalResponse struct {
	Goal *SDKGoalSnapshot `json:"goal"`
}

func (r *SDKControlResumeGoalResponse) UnmarshalJSON(data []byte) error {
	type fields SDKControlResumeGoalResponse
	return unmarshalRequiredControlFields(data, (*fields)(r), "goal")
}

type SDKControlGetGoalRequest struct {
	controlRequestBranch
	Subtype utils.Literal[SDKControlGetGoalRequest] `json:"subtype"`
}

func (SDKControlGetGoalRequest) JSONLiteral() string { return `"get_goal"` }

type SDKControlGetGoalResponse struct {
	Goal *SDKGoalSnapshot `json:"goal"`
}

func (r *SDKControlGetGoalResponse) UnmarshalJSON(data []byte) error {
	type fields SDKControlGetGoalResponse
	return unmarshalRequiredControlFields(data, (*fields)(r), "goal")
}

type SDKControlClearGoalRequest struct {
	controlRequestBranch
	Subtype utils.Literal[SDKControlClearGoalRequest] `json:"subtype"`
}

func (SDKControlClearGoalRequest) JSONLiteral() string { return `"clear_goal"` }

type SDKControlClearGoalResponse struct {
	Cleared bool `json:"cleared"`
}

// -------------------------------------------------------------------------
// TS 适配层: src/protocol/control.ts  SDKControlRequestInner
// -------------------------------------------------------------------------
// 只有原联合成员可作为请求正文。CLI 的历史请求使用 type 或 subtype；
// hook_callback、mcp_message 和 configure_servers 按第二个判别值区分形状。
// 解码要求实际收到对应分支的判别键，即使固定值的 Go 零值可以直接编码。
type SDKControlRequestInner interface{ isControlRequestInner() }
type controlRequestBranch struct{}

func (controlRequestBranch) isControlRequestInner() {}

func unmarshalRequiredControlFields[T any](data []byte, target *T, keys ...string) error {
	var decoded T
	if err := utils.UnmarshalJSONObjectWithRequiredFields(data, &decoded, keys...); err != nil {
		return err
	}
	*target = decoded
	return nil
}

func (r *SDKControlRequest) UnmarshalJSON(data []byte) error {
	var wire struct {
		Type      utils.Literal[SDKControlRequest] `json:"type"`
		RequestID string                           `json:"request_id"`
		SessionID *string                          `json:"session_id"`
		Request   json.RawMessage                  `json:"request"`
	}
	if err := utils.UnmarshalJSONObjectWithRequiredFields(data, &wire, "type", "request"); err != nil {
		return err
	}
	req, err := decodeControlRequestInner(wire.Request)
	if err != nil {
		return err
	}
	*r = SDKControlRequest{
		Type:      wire.Type,
		RequestID: wire.RequestID,
		SessionID: wire.SessionID,
		Request:   req,
	}
	return nil
}

func decodeControlRequestInner(data json.RawMessage) (SDKControlRequestInner, error) {
	var tag struct {
		Type       string          `json:"type"`
		Subtype    string          `json:"subtype"`
		Op         string          `json:"op"`
		CallbackID json.RawMessage `json:"callback_id"`
	}
	if err := json.Unmarshal(data, &tag); err != nil {
		return nil, err
	}
	name := tag.Type
	if name == "" {
		name = tag.Subtype
	}
	var value SDKControlRequestInner
	requiredTag := "type"
	switch name {
	case "interrupt":
		value = new(SDKControlInterruptRequest)
	case "can_use_tool":
		value = new(SDKControlPermissionRequest)
		requiredTag = "subtype"
	case "fetch_job_token", "fetch_service_account_token":
		// -------------------------------------------------------------------------
		// TS 适配层: src/types/control.ts  FetchJobTokenWireRequest, FetchServiceAccountTokenWireRequest
		// -------------------------------------------------------------------------
		// 宿主凭据请求由 SDK 入口解释，协议传输仅保留正文以避免反向依赖。
		return authTokenRequest{data: data}, nil
	case "initialize":
		value = new(SDKControlInitializeRequest)
	case "resolve_session_artifacts":
		value = new(SDKControlResolveSessionArtifactsRequest)
		requiredTag = "subtype"
	case "set_permission_mode":
		value = new(SDKControlSetPermissionModeRequest)
	case "set_model":
		value = new(SDKControlSetModelRequest)
	case "set_proxy":
		value = new(SDKControlSetProxyRequest)
	case "generate_session_title":
		value = new(SDKControlGenerateSessionTitleRequest)
	case "side_question":
		value = new(SDKControlSideQuestionRequest)
		requiredTag = "subtype"
	case "add_directories":
		value = new(SDKControlAddDirectoriesRequest)
	case "set_max_thinking_tokens":
		value = new(SDKControlSetMaxThinkingTokensRequest)
	case "mcp_status":
		value = new(SDKControlMcpStatusRequest)
	case "get_context_usage":
		value = new(SDKControlGetContextUsageRequest)
	case "get_usage_info":
		value = new(SDKControlGetUsageInfoRequest)
	case "get_model_policy":
		value = new(SDKControlGetModelPolicyRequest)
	case "account_info":
		value = new(SDKControlAccountInfoRequest)
	case "hook_callback":
		// 同时存在两个判别值时，callback_id 区分按 ID 回调与按事件回调。
		hasCallbackID := tag.CallbackID != nil && string(tag.CallbackID) != "null"
		if (tag.Subtype == name && tag.Type != name) || hasCallbackID {
			value = new(SDKHookCallbackByID)
			if tag.Subtype == name {
				requiredTag = "subtype"
			}
		} else {
			value = new(SDKHookCallbackByEvent)
		}
	case "mcp_message":
		if tag.Subtype == name {
			value = new(SDKControlMcpMessageBySubtype)
			requiredTag = "subtype"
		} else {
			value = new(SDKControlMcpMessageByType)
		}
	case "rewind_files":
		value = new(SDKControlRewindFilesRequest)
	case "rewind":
		value = new(SDKControlRewindRequest)
	case "cancel_async_message":
		value = new(SDKControlCancelAsyncMessageRequest)
		requiredTag = "subtype"
	case "seed_read_state":
		value = new(SDKControlSeedReadStateRequest)
	case "mcp_set_servers":
		value = new(SDKControlMcpSetServersRequest)
	case "reload_plugins":
		value = new(SDKControlReloadPluginsRequest)
	case "reload_skills":
		value = new(SDKControlReloadSkillsRequest)
	case "get_skills_dialog":
		value = new(SDKControlGetSkillsDialogRequest)
	case "mcp_reconnect":
		value = new(SDKControlMcpReconnectRequest)
	case "mcp_toggle":
		value = new(SDKControlMcpToggleRequest)
	case "query.mcp.list_servers":
		value = new(SDKControlQueryMcpListServersRequest)
	case "query.mcp.get_server":
		value = new(SDKControlQueryMcpGetServerRequest)
	case "query.mcp.call_tool":
		value = new(SDKControlQueryMcpCallToolRequest)
	case "query.mcp.list_resources":
		value = new(SDKControlQueryMcpListResourcesRequest)
	case "query.mcp.read_resource":
		value = new(SDKControlQueryMcpReadResourceRequest)
	case "query.mcp.subscribe_resource":
		value = new(SDKControlQueryMcpSubscribeResourceRequest)
	case "query.mcp.unsubscribe_resource":
		value = new(SDKControlQueryMcpUnsubscribeResourceRequest)
	case "query.mcp.reconnect_server":
		value = new(SDKControlQueryMcpReconnectServerRequest)
	case "query.mcp.reload_servers":
		value = new(SDKControlQueryMcpReloadServersRequest)
	case "query.mcp.configure_servers":
		switch tag.Op {
		case "replace":
			value = new(SDKControlQueryMcpReplaceServers)
		case "set_enabled":
			value = new(SDKControlQueryMcpSetServerEnabled)
		default:
			return nil, fmt.Errorf("unknown configure_servers op %q", tag.Op)
		}
	case "query.mcp.auth":
		value = new(SDKControlQueryMcpAuthRequest)
	case "apply_flag_settings":
		value = new(SDKControlApplyFlagSettingsRequest)
	case "get_settings":
		value = new(SDKControlGetSettingsRequest)
	case "elicitation":
		value = new(SDKControlElicitationPrompt)
		requiredTag = "subtype"
	case "elicitation_response":
		value = new(SDKControlElicitationResponse)
	case "end_session":
		value = new(SDKControlEndSessionRequest)
	case "channel_enable":
		value = new(SDKControlChannelEnableRequest)
	case "enable_remote_projection":
		value = new(SDKControlEnableRemoteProjectionRequest)
	case "disable_remote_projection":
		value = new(SDKControlDisableRemoteProjectionRequest)
	case "mcp_inject_token":
		value = new(SDKControlMcpInjectTokenRequest)
	case "mcp_authenticate":
		value = new(SDKControlMcpAuthenticateRequest)
	case "mcp_oauth_callback_url":
		value = new(SDKControlMcpOAuthCallbackUrlRequest)
	case "mcp_clear_auth":
		value = new(SDKControlMcpClearAuthRequest)
	case "get_byok_config":
		value = new(SDKControlGetByokConfigRequest)
	case "validate_byok_model":
		value = new(SDKControlValidateByokModelRequest)
	case "list_byok_configs":
		value = new(SDKControlListByokConfigsRequest)
	case "create_byok_config":
		value = new(SDKControlCreateByokConfigRequest)
	case "update_byok_config":
		value = new(SDKControlUpdateByokConfigRequest)
	case "delete_byok_config":
		value = new(SDKControlDeleteByokConfigRequest)
	case "check_byok_config":
		value = new(SDKControlCheckByokConfigRequest)
	case "list_plugins":
		value = new(SDKControlListPluginsRequest)
	case "stop_task":
		value = new(SDKControlStopTaskRequest)
		requiredTag = "subtype"
	case "background_tasks":
		value = new(SDKControlBackgroundTasksRequest)
		requiredTag = "subtype"
	case "memory_should_generate":
		value = new(SDKControlMemoryShouldGenerateRequest)
		// -------------------------------------------------------------------------
		// TS 适配层: src/query/control-protocol.ts  getControlRequestSubtype
		// -------------------------------------------------------------------------
		// 固定 CLI 的宿主记忆请求使用 subtype。接受此线格式并保留公开分支的 Type 字段。
		if tag.Type == "" && tag.Subtype == name {
			requiredTag = "subtype"
		}
	case "flush_memory":
		value = new(SDKControlFlushMemoryRequest)
	case "skill_evolution_should_review":
		value = new(SDKControlSkillEvolutionShouldReviewRequest)
		requiredTag = "subtype"
	case "flush_skill_evolution":
		value = new(SDKControlFlushSkillEvolutionRequest)
	case "refresh_memory":
		value = new(SDKControlRefreshMemoryRequest)
	case "set_plan_mode":
		value = new(SDKControlSetPlanModeRequest)
		requiredTag = "subtype"
	case "get_plan_mode":
		value = new(SDKControlGetPlanModeRequest)
		requiredTag = "subtype"
	case "resume_goal":
		value = new(SDKControlResumeGoalRequest)
		requiredTag = "subtype"
	case "set_goal":
		value = new(SDKControlSetGoalRequest)
		requiredTag = "subtype"
	case "set_goal_max_turns":
		value = new(SDKControlSetGoalMaxTurnsRequest)
		requiredTag = "subtype"
	case "get_goal":
		value = new(SDKControlGetGoalRequest)
		requiredTag = "subtype"
	case "clear_goal":
		value = new(SDKControlClearGoalRequest)
		requiredTag = "subtype"
	default:
		return nil, fmt.Errorf("unknown control request %q", name)
	}
	actualTag := tag.Type
	if requiredTag == "subtype" {
		actualTag = tag.Subtype
	}
	if actualTag != name {
		return nil, fmt.Errorf("control request %q requires %s %q", name, requiredTag, name)
	}
	if err := json.Unmarshal(data, value); err != nil {
		return nil, err
	}
	// -------------------------------------------------------------------------
	// TS 适配层: src/query/query-runner.ts  QueryRunner.processControlRequest
	// -------------------------------------------------------------------------
	// 两种询问可携带同一组提示信息。对旧式 prompt 回填 Message，对带扩展字段的
	// elicitation_response 保留原始对象，普通请求继续交付既有协议分支。
	switch request := value.(type) {
	case *SDKControlElicitationPrompt:
		if request.Message == "" {
			var fields struct {
				Message *string `json:"message"`
				Prompt  *string `json:"prompt"`
			}
			if err := json.Unmarshal(data, &fields); err != nil {
				return nil, err
			}
			if fields.Message == nil && fields.Prompt != nil {
				request.Message = *fields.Prompt
			}
		}
	case *SDKControlElicitationResponse:
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(data, &fields); err != nil {
			return nil, err
		}
		for _, key := range []string{"message", "mcp_server_name", "mode", "url", "requested_schema", "title", "display_name", "description"} {
			if _, ok := fields[key]; ok {
				return extendedElicitationResponse{SDKControlElicitationResponse: *request, data: data}, nil
			}
		}
	}
	return value, nil
}

type authTokenRequest struct {
	controlRequestBranch
	data json.RawMessage
}

func (r authTokenRequest) MarshalJSON() ([]byte, error) { return r.data, nil }

type extendedElicitationResponse struct {
	SDKControlElicitationResponse
	data json.RawMessage
}

func (r extendedElicitationResponse) MarshalJSON() ([]byte, error) { return r.data, nil }

type SDKControlInitializeResponse struct {
	PermissionPolicy *SDKPermissionPolicy        `json:"permissionPolicy,omitempty"` // 未公告全局限制的 CLI 省略。
	Commands         []SlashCommand              `json:"commands"`
	Agents           []AgentInfo                 `json:"agents"`
	AgentsFailed     *[]AgentRegistrationFailure `json:"agents_failed,omitempty"` // 所有声明均生效时省略。
	Skills           *[]struct {
		Name        string  `json:"name"`
		Description *string `json:"description,omitempty"`
		Source      *string `json:"source,omitempty"`
	} `json:"skills,omitempty"`
	OutputStyle           string                    `json:"output_style"`
	AvailableOutputStyles []string                  `json:"available_output_styles"`
	Models                []ModelInfo               `json:"models"`
	Account               AccountInfo               `json:"account"`
	FastModeState         *FastModeState            `json:"fast_mode_state,omitempty"`
	Capabilities          *[]string                 `json:"capabilities,omitempty"`         // 已连接 CLI 控制通道实际公告的可选能力。
	AsyncUserInteraction  *bool                     `json:"asyncUserInteraction,omitempty"` // 实际启用状态，旧版 CLI 可省略。
	Memory                *EffectiveMemoryConfig    `json:"memory,omitempty"`
	Evolution             *EffectiveEvolutionConfig `json:"evolution,omitempty"`
	PermissionMode        *PermissionMode           `json:"permissionMode,omitempty"` // 初始化后生效的权限模式。
}

type SDKControlGetContextUsageResponse struct {
	Model         string `json:"model"`
	ContextWindow struct {
		UsedPercentage float64 `json:"usedPercentage"` // 上下文占比，0 到 100。
	} `json:"contextWindow"`
	Categories []struct {
		Type       ContextUsageCategoryType `json:"type"`
		Percentage float64                  `json:"percentage"`
	} `json:"categories"` // 本地估算值，分类及顺序与 /context 一致。
	AutoCompact struct {
		Enabled             bool    `json:"enabled"`
		ThresholdPercentage float64 `json:"thresholdPercentage"`
	} `json:"autoCompact"`
	Skills struct {
		Count               int     `json:"count"`
		PercentageOfContext float64 `json:"percentageOfContext"` // 所有技能 frontmatter 占完整上下文的百分比。
		Items               []struct {
			Name                string                  `json:"name"`
			Source              ContextUsageSkillSource `json:"source"`
			PercentageOfContext float64                 `json:"percentageOfContext"` // 该技能 frontmatter 占完整上下文的百分比。
		} `json:"items"`
	} `json:"skills"`
	DuplicateFileReads []struct {
		Path  string `json:"path"`
		Count int    `json:"count"`
	} `json:"duplicateFileReads"`
	Session struct {
		MessageCount int `json:"messageCount"`
		PromptCount  int `json:"promptCount"`
		ToolCalls    struct {
			Total     int `json:"total"`
			Succeeded int `json:"succeeded"`
			Failed    int `json:"failed"`
		} `json:"toolCalls"`
		LinesChanged struct {
			Added   int `json:"added"`
			Removed int `json:"removed"`
		} `json:"linesChanged"`
	} `json:"session"`
}

// -------------------------------------------------------------------------
// TS 适配层: src/protocol/control.ts  SDKControlGetContextUsageResponse.categories, SDKControlGetContextUsageResponse.skills.items
// -------------------------------------------------------------------------
// 上下文用量分类及技能来源遵循各自限定的字符串取值。
type ContextUsageCategoryType = utils.StringEnum[contextUsageCategoryType]
type ContextUsageSkillSource = utils.StringEnum[contextUsageSkillSource]

type contextUsageCategoryType struct{}
type contextUsageSkillSource struct{}

func (contextUsageCategoryType) StringEnumValues() []string {
	return []string{"system_prompt", "system_tools", "skills", "messages", "other", "free_space", "auto_compact"}
}

func (contextUsageSkillSource) StringEnumValues() []string {
	return []string{"project", "user", "built-in", "plugin"}
}

type SDKControlReloadPluginsResponse struct {
	Commands   []SlashCommand    `json:"commands"`
	Agents     []AgentInfo       `json:"agents"`
	Plugins    []PluginInfo      `json:"plugins"`
	McpServers []McpServerStatus `json:"mcpServers"`
	ErrorCount int               `json:"error_count"`
}
type SDKControlReloadSkillsResponse struct {
	Skills []SlashCommand `json:"skills"`
}

type SkillOverrideState string

const (
	SkillOverrideStateOn                SkillOverrideState = "on"
	SkillOverrideStateNameOnly          SkillOverrideState = "name-only"
	SkillOverrideStateUserInvocableOnly SkillOverrideState = "user-invocable-only"
	SkillOverrideStateOff               SkillOverrideState = "off"
)

type SDKSkillManagementRow struct {
	Name        string             `json:"name"`
	DisplayName string             `json:"display_name"`
	Description string             `json:"description"`
	Source      string             `json:"source"`
	Tokens      int                `json:"tokens"`
	State       SkillOverrideState `json:"state"` // CLI 应用设置和限制后的实际状态。
	Advertised  bool               `json:"advertised"`
	Handles     struct {
		UnqualifiedName  *string   `json:"unqualified_name,omitempty"`
		Aliases          *[]string `json:"aliases,omitempty"`
		BareNameReserved *bool     `json:"bare_name_reserved,omitempty"`
	} `json:"handles"`
	LockedBy *SkillLockSource `json:"locked_by,omitempty"`
}

// -------------------------------------------------------------------------
// TS 适配层: src/protocol/control.ts  SDKSkillManagementRow.locked_by
// -------------------------------------------------------------------------
// SkillLockSource 表示限制技能公开方式的来源。
type SkillLockSource = utils.StringEnum[skillLockSource]

type skillLockSource struct{}

func (skillLockSource) StringEnumValues() []string {
	return []string{"author", "plugin", "policy", "flag", "reserved-name"}
}

type SDKControlGetSkillsDialogResponse struct {
	Skills []SDKSkillManagementRow `json:"skills"`
}

type SDKControlMcpStatusResponse struct {
	Servers []McpServerStatus `json:"servers"`
}
type SDKControlMcpSetServersResponse = McpSetServersResult

// SDKControlMcpAuthenticateResponse 需要宿主交互时返回可供用户访问的授权地址。
type SDKControlMcpAuthenticateResponse struct {
	AuthURL            *string `json:"authUrl,omitempty"`
	RequiresUserAction bool    `json:"requiresUserAction"`
}

type SDKKeepAliveMessage struct {
	Type utils.Literal[SDKKeepAliveMessage] `json:"type"`
}

func (SDKKeepAliveMessage) JSONLiteral() string { return `"keep_alive"` }

// TranscriptMirrorMessage 是本地运行时提交转录后发送的 SDK 内部帧。
type TranscriptMirrorMessage struct {
	Type      utils.Literal[TranscriptMirrorMessage] `json:"type"`
	SessionID *string                                `json:"session_id,omitempty"`
	FilePath  string                                 `json:"filePath"`
	Entries   []map[string]json.RawMessage           `json:"entries"` // 每项包含 type 及附加转录字段。
}

func (TranscriptMirrorMessage) JSONLiteral() string { return `"transcript_mirror"` }

// StdoutMessage 交付 CLI 消息、控制信封、保活及本地转录镜像帧。
type StdoutMessage interface{ isStdoutMessage() }

func (SDKControlResponse) isStdoutMessage()      {}
func (SDKControlRequest) isStdoutMessage()       {}
func (SDKControlCancelRequest) isStdoutMessage() {}
func (SDKKeepAliveMessage) isStdoutMessage()     {}
func (TranscriptMirrorMessage) isStdoutMessage() {}

// DecodeStdoutMessage 在传输读取边界将一帧 JSON 转换为对应的控制或消息分支。
func DecodeStdoutMessage(data []byte) (StdoutMessage, error) {
	var tag struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(data, &tag); err != nil {
		return nil, err
	}
	var frame StdoutMessage
	switch tag.Type {
	case "control_response":
		frame = new(SDKControlResponse)
	case "control_request":
		frame = new(SDKControlRequest)
	case "control_cancel_request", "control_cancel":
		frame = new(SDKControlCancelRequest)
	case "keep_alive":
		frame = new(SDKKeepAliveMessage)
	case "transcript_mirror":
		frame = new(TranscriptMirrorMessage)
	default:
		return DecodeSDKMessage(data)
	}
	if err := json.Unmarshal(data, frame); err != nil {
		return nil, err
	}
	return frame, nil
}
