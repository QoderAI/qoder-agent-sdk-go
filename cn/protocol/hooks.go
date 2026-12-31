// Copyright 2026 Google LLC
// SPDX-License-Identifier: Apache-2.0

package protocol

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/QoderAI/qoder-agent-sdk-go/cn/internal/utils"
)

type BaseHookInput struct {
	SessionID      string  `json:"session_id"`
	TranscriptPath string  `json:"transcript_path"`
	CWD            string  `json:"cwd"`
	Model          *string `json:"model,omitempty"` // 触发事件的模型显示名。
	PermissionMode *string `json:"permission_mode,omitempty"`
	AgentID        *string `json:"agent_id,omitempty"`
	AgentType      *string `json:"agent_type,omitempty"`
}

// -------------------------------------------------------------------------
// TS 适配层: src/protocol/hooks.ts  HookInput
// -------------------------------------------------------------------------
// 输入使用 snake_case 判别字段，输出使用 camelCase。只有可由宿主注册的输入实现 SDKHookInputVariant。
type hookInputTag[T messageTag] struct {
	HookEventName utils.Literal[T] `json:"hook_event_name"`
}

func (hookInputTag[T]) isHookInput() {}
func (hookInputTag[T]) HookName() HookEvent {
	var t T
	return HookEvent(strings.Trim(t.JSONLiteral(), `"`))
}

type registeredHook struct{}

func (registeredHook) SDKHookInputVariant() {}

type PreToolUseHookInput struct {
	BaseHookInput
	hookInputTag[PreToolUseHookInput]
	registeredHook
	ToolName  string          `json:"tool_name"`
	ToolInput json.RawMessage `json:"tool_input"`
	ToolUseID string          `json:"tool_use_id"`
}

func (PreToolUseHookInput) JSONLiteral() string { return `"PreToolUse"` }

type PostToolUseHookInput struct {
	BaseHookInput
	hookInputTag[PostToolUseHookInput]
	registeredHook
	ToolName     string          `json:"tool_name"`
	ToolInput    json.RawMessage `json:"tool_input"`
	ToolResponse json.RawMessage `json:"tool_response"`
	ToolUseID    string          `json:"tool_use_id"`
}

func (PostToolUseHookInput) JSONLiteral() string { return `"PostToolUse"` }

type PostToolUseFailureHookInput struct {
	BaseHookInput
	hookInputTag[PostToolUseFailureHookInput]
	registeredHook
	ToolName    string          `json:"tool_name"`
	ToolInput   json.RawMessage `json:"tool_input"`
	ToolUseID   string          `json:"tool_use_id"`
	Error       string          `json:"error"`
	IsInterrupt *bool           `json:"is_interrupt,omitempty"`
}

func (PostToolUseFailureHookInput) JSONLiteral() string { return `"PostToolUseFailure"` }

type UserPromptSubmitHookInput struct {
	BaseHookInput
	hookInputTag[UserPromptSubmitHookInput]
	registeredHook
	Prompt    string    `json:"prompt"`
	ImageURLs *[]string `json:"image_urls,omitempty"` // 解析后的 HTTP(S) 图片链接，无可用链接时省略。
}

func (UserPromptSubmitHookInput) JSONLiteral() string { return `"UserPromptSubmit"` }

type SessionStartHookInput struct {
	BaseHookInput
	hookInputTag[SessionStartHookInput]
	registeredHook
	Source SessionStartHookSource `json:"source"` // startup、resume、clear 或 compact。
}

func (SessionStartHookInput) JSONLiteral() string { return `"SessionStart"` }

// -------------------------------------------------------------------------
// TS 适配层: src/protocol/hooks.ts  SessionStartHookInput.source
// -------------------------------------------------------------------------
// SessionStartHookSource 限定会话开始事件的触发来源。
type SessionStartHookSource = utils.StringEnum[sessionStartHookSourceValues]

type sessionStartHookSourceValues struct{}

func (sessionStartHookSourceValues) StringEnumValues() []string {
	return []string{"startup", "resume", "clear", "compact"}
}

func (v *SessionStartHookInput) UnmarshalJSON(data []byte) error {
	type fields SessionStartHookInput
	var decoded fields
	if err := utils.UnmarshalJSONObjectWithRequiredFields(data, &decoded, "source"); err != nil {
		return err
	}
	*v = SessionStartHookInput(decoded)
	return nil
}

type SessionEndHookInput struct {
	BaseHookInput
	hookInputTag[SessionEndHookInput]
	registeredHook
	Reason ExitReason `json:"reason"`
}

func (SessionEndHookInput) JSONLiteral() string { return `"SessionEnd"` }

type StopHookInput struct {
	BaseHookInput
	hookInputTag[StopHookInput]
	registeredHook
	StopHookActive       bool    `json:"stop_hook_active"`
	LastAssistantMessage *string `json:"last_assistant_message,omitempty"`
}

func (StopHookInput) JSONLiteral() string { return `"Stop"` }

type StopFailureHookInput struct {
	BaseHookInput
	hookInputTag[StopFailureHookInput]
	Error                SDKAssistantMessageError `json:"error"`
	ErrorDetails         *string                  `json:"error_details,omitempty"`
	LastAssistantMessage *string                  `json:"last_assistant_message,omitempty"`
}

func (StopFailureHookInput) JSONLiteral() string { return `"StopFailure"` }

type SubagentStartHookInput struct {
	BaseHookInput
	hookInputTag[SubagentStartHookInput]
	registeredHook
	AgentID   string `json:"agent_id"`
	AgentType string `json:"agent_type"`
}

func (SubagentStartHookInput) JSONLiteral() string { return `"SubagentStart"` }

type SubagentStopHookInput struct {
	BaseHookInput
	hookInputTag[SubagentStopHookInput]
	registeredHook
	StopHookActive       bool    `json:"stop_hook_active"`
	AgentID              string  `json:"agent_id"`
	AgentTranscriptPath  string  `json:"agent_transcript_path"`
	AgentType            string  `json:"agent_type"`
	LastAssistantMessage *string `json:"last_assistant_message,omitempty"`
}

func (SubagentStopHookInput) JSONLiteral() string { return `"SubagentStop"` }

type PreCompactHookInput struct {
	BaseHookInput
	hookInputTag[PreCompactHookInput]
	registeredHook
	Trigger            string  `json:"trigger"` // manual 或 auto。
	CustomInstructions *string `json:"custom_instructions"`
}

func (PreCompactHookInput) JSONLiteral() string { return `"PreCompact"` }

type PostCompactHookInput struct {
	BaseHookInput
	hookInputTag[PostCompactHookInput]
	registeredHook
	Trigger        string `json:"trigger"` // manual 或 auto。
	CompactSummary string `json:"compact_summary"`
}

func (PostCompactHookInput) JSONLiteral() string { return `"PostCompact"` }

type PermissionRequestHookInput struct {
	BaseHookInput
	hookInputTag[PermissionRequestHookInput]
	registeredHook
	ToolName              string              `json:"tool_name"`
	ToolInput             json.RawMessage     `json:"tool_input"`
	PermissionSuggestions *[]PermissionUpdate `json:"permission_suggestions,omitempty"`
}

func (PermissionRequestHookInput) JSONLiteral() string { return `"PermissionRequest"` }
func (v *PermissionRequestHookInput) UnmarshalJSON(data []byte) error {
	type fields PermissionRequestHookInput
	var wire struct {
		fields
		Suggestions []json.RawMessage `json:"permission_suggestions"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	suggestions, err := decodeHookPermissionUpdates(wire.Suggestions)
	if err != nil {
		return err
	}
	wire.fields.PermissionSuggestions = suggestions
	*v = PermissionRequestHookInput(wire.fields)
	return nil
}
func decodeHookPermissionUpdates(raw []json.RawMessage) (*[]PermissionUpdate, error) {
	if raw == nil {
		return nil, nil
	}
	items := make([]PermissionUpdate, len(raw))
	for i, data := range raw {
		update, err := DecodePermissionUpdate(data)
		if err != nil {
			return nil, err
		}
		items[i] = update
	}
	return &items, nil
}

type PermissionDeniedHookInput struct {
	BaseHookInput
	hookInputTag[PermissionDeniedHookInput]
	registeredHook
	ToolName     string          `json:"tool_name"`
	ToolInput    json.RawMessage `json:"tool_input"`
	ToolUseID    string          `json:"tool_use_id"`
	DenialReason *string         `json:"denial_reason,omitempty"`
}

func (PermissionDeniedHookInput) JSONLiteral() string { return `"PermissionDenied"` }

type SetupHookInput struct {
	BaseHookInput
	hookInputTag[SetupHookInput]
	Trigger string `json:"trigger"` // init 或 maintenance。
}

func (SetupHookInput) JSONLiteral() string { return `"Setup"` }

type TeammateIdleHookInput struct {
	BaseHookInput
	hookInputTag[TeammateIdleHookInput]
	TeammateName string `json:"teammate_name"`
	TeamName     string `json:"team_name"`
}

func (TeammateIdleHookInput) JSONLiteral() string { return `"TeammateIdle"` }

type TaskCreatedHookInput struct {
	BaseHookInput
	hookInputTag[TaskCreatedHookInput]
	TaskID          string  `json:"task_id"`
	TaskSubject     string  `json:"task_subject"`
	TaskDescription *string `json:"task_description,omitempty"`
	TeammateName    *string `json:"teammate_name,omitempty"`
	TeamName        *string `json:"team_name,omitempty"`
}

func (TaskCreatedHookInput) JSONLiteral() string { return `"TaskCreated"` }

type TaskCompletedHookInput struct {
	BaseHookInput
	hookInputTag[TaskCompletedHookInput]
	TaskID          string  `json:"task_id"`
	TaskSubject     string  `json:"task_subject"`
	TaskDescription *string `json:"task_description,omitempty"`
	TeammateName    *string `json:"teammate_name,omitempty"`
	TeamName        *string `json:"team_name,omitempty"`
}

func (TaskCompletedHookInput) JSONLiteral() string { return `"TaskCompleted"` }

type ElicitationHookInput struct {
	BaseHookInput
	hookInputTag[ElicitationHookInput]
	MCPServerName   string          `json:"mcp_server_name"`
	Message         string          `json:"message"`
	Mode            *string         `json:"mode,omitempty"` // form 或 url。
	URL             *string         `json:"url,omitempty"`
	ElicitationID   *string         `json:"elicitation_id,omitempty"`
	RequestedSchema *map[string]any `json:"requested_schema,omitempty"`
}

func (ElicitationHookInput) JSONLiteral() string { return `"Elicitation"` }

type ElicitationResultHookInput struct {
	BaseHookInput
	hookInputTag[ElicitationResultHookInput]
	MCPServerName string          `json:"mcp_server_name"`
	ElicitationID *string         `json:"elicitation_id,omitempty"`
	Mode          *string         `json:"mode,omitempty"` // form 或 url。
	Action        string          `json:"action"`         // accept、decline 或 cancel。
	Content       *map[string]any `json:"content,omitempty"`
}

func (ElicitationResultHookInput) JSONLiteral() string { return `"ElicitationResult"` }

type ConfigChangeHookInput struct {
	BaseHookInput
	hookInputTag[ConfigChangeHookInput]
	Source   string  `json:"source"` // user_settings、project_settings、local_settings、policy_settings 或 skills。
	FilePath *string `json:"file_path,omitempty"`
}

func (ConfigChangeHookInput) JSONLiteral() string { return `"ConfigChange"` }

type WorktreeCreateHookInput struct {
	BaseHookInput
	hookInputTag[WorktreeCreateHookInput]
	registeredHook
	Name string `json:"name"`
}

func (WorktreeCreateHookInput) JSONLiteral() string { return `"WorktreeCreate"` }

type WorktreeRemoveHookInput struct {
	BaseHookInput
	hookInputTag[WorktreeRemoveHookInput]
	registeredHook
	WorktreePath string `json:"worktree_path"`
}

func (WorktreeRemoveHookInput) JSONLiteral() string { return `"WorktreeRemove"` }

type InstructionsLoadedHookInput struct {
	BaseHookInput
	hookInputTag[InstructionsLoadedHookInput]
	registeredHook
	FilePath        string    `json:"file_path"`
	MemoryType      string    `json:"memory_type"` // User、Project、Local 或 Managed。
	LoadReason      string    `json:"load_reason"` // session_start、nested_traversal、path_glob_match、include 或 compact。
	Globs           *[]string `json:"globs,omitempty"`
	TriggerFilePath *string   `json:"trigger_file_path,omitempty"`
	ParentFilePath  *string   `json:"parent_file_path,omitempty"`
}

func (InstructionsLoadedHookInput) JSONLiteral() string { return `"InstructionsLoaded"` }

type CwdChangedHookInput struct {
	BaseHookInput
	hookInputTag[CwdChangedHookInput]
	registeredHook
	OldCWD string `json:"old_cwd"`
	NewCWD string `json:"new_cwd"`
}

func (CwdChangedHookInput) JSONLiteral() string { return `"CwdChanged"` }

type FileChangedHookInput struct {
	BaseHookInput
	hookInputTag[FileChangedHookInput]
	registeredHook
	FilePath string `json:"file_path"`
	Event    string `json:"event"` // change、add 或 unlink。
}

func (FileChangedHookInput) JSONLiteral() string { return `"FileChanged"` }

type HookInput interface {
	isHookInput()
	HookName() HookEvent
}

// DecodeHookInput 根据协议的 PascalCase 事件名还原输入。
func DecodeHookInput(data []byte) (HookInput, error) {
	var tag struct {
		Name HookEvent `json:"hook_event_name"`
	}
	if err := json.Unmarshal(data, &tag); err != nil {
		return nil, err
	}
	var input HookInput
	switch tag.Name {
	case "PreToolUse":
		input = new(PreToolUseHookInput)
	case "PostToolUse":
		input = new(PostToolUseHookInput)
	case "PostToolUseFailure":
		input = new(PostToolUseFailureHookInput)
	case "UserPromptSubmit":
		input = new(UserPromptSubmitHookInput)
	case "SessionStart":
		input = new(SessionStartHookInput)
	case "SessionEnd":
		input = new(SessionEndHookInput)
	case "Stop":
		input = new(StopHookInput)
	case "StopFailure":
		input = new(StopFailureHookInput)
	case "SubagentStart":
		input = new(SubagentStartHookInput)
	case "SubagentStop":
		input = new(SubagentStopHookInput)
	case "PreCompact":
		input = new(PreCompactHookInput)
	case "PostCompact":
		input = new(PostCompactHookInput)
	case "PermissionRequest":
		input = new(PermissionRequestHookInput)
	case "PermissionDenied":
		input = new(PermissionDeniedHookInput)
	case "Setup":
		input = new(SetupHookInput)
	case "TeammateIdle":
		input = new(TeammateIdleHookInput)
	case "TaskCreated":
		input = new(TaskCreatedHookInput)
	case "TaskCompleted":
		input = new(TaskCompletedHookInput)
	case "Elicitation":
		input = new(ElicitationHookInput)
	case "ElicitationResult":
		input = new(ElicitationResultHookInput)
	case "ConfigChange":
		input = new(ConfigChangeHookInput)
	case "InstructionsLoaded":
		input = new(InstructionsLoadedHookInput)
	case "WorktreeCreate":
		input = new(WorktreeCreateHookInput)
	case "WorktreeRemove":
		input = new(WorktreeRemoveHookInput)
	case "CwdChanged":
		input = new(CwdChangedHookInput)
	case "FileChanged":
		input = new(FileChangedHookInput)
	default:
		return nil, fmt.Errorf("unknown hook input %q", tag.Name)
	}
	if err := json.Unmarshal(data, input); err != nil {
		return nil, err
	}
	return input, nil
}

type hookOutputTag[T messageTag] struct {
	HookEventName utils.Literal[T] `json:"hookEventName"`
}

func (hookOutputTag[T]) isHookSpecificOutput() {}
func (hookOutputTag[T]) HookName() HookEvent {
	var t T
	return HookEvent(strings.Trim(t.JSONLiteral(), `"`))
}

type sharedHookOutput struct{}

func (sharedHookOutput) SDKHookOutputVariant() {}

type HookSpecificOutput interface {
	isHookSpecificOutput()
	HookName() HookEvent
}
type PreToolUseHookSpecificOutput struct {
	hookOutputTag[PreToolUseHookInput]
	PermissionDecision       *PermissionBehavior `json:"permissionDecision,omitempty"`
	PermissionDecisionReason *string             `json:"permissionDecisionReason,omitempty"`
	UpdatedInput             *map[string]any     `json:"updatedInput,omitempty"`
	AdditionalContext        *string             `json:"additionalContext,omitempty"`
}
type PostToolUseHookSpecificOutput struct {
	hookOutputTag[PostToolUseHookInput]
	AdditionalContext    *string         `json:"additionalContext,omitempty"`
	UpdatedMCPToolOutput json.RawMessage `json:"updatedMCPToolOutput,omitempty"`
}
type PostToolUseFailureHookSpecificOutput struct {
	hookOutputTag[PostToolUseFailureHookInput]
	sharedHookOutput
	AdditionalContext *string `json:"additionalContext,omitempty"`
}
type UserPromptSubmitHookSpecificOutput struct {
	hookOutputTag[UserPromptSubmitHookInput]
	sharedHookOutput
	AdditionalContext *string `json:"additionalContext,omitempty"`
}
type SessionStartHookSpecificOutput struct {
	hookOutputTag[SessionStartHookInput]
	sharedHookOutput
	AdditionalContext  *string   `json:"additionalContext,omitempty"`
	InitialUserMessage *string   `json:"initialUserMessage,omitempty"`
	WatchPaths         *[]string `json:"watchPaths,omitempty"`
}
type SetupHookSpecificOutput struct {
	hookOutputTag[SetupHookInput]
	AdditionalContext *string `json:"additionalContext,omitempty"`
}
type SubagentStartHookSpecificOutput struct {
	hookOutputTag[SubagentStartHookInput]
	sharedHookOutput
	AdditionalContext *string `json:"additionalContext,omitempty"`
}
type PermissionRequestHookSpecificOutput struct {
	hookOutputTag[PermissionRequestHookInput]
	sharedHookOutput
	Decision HookPermissionRequestDecision `json:"decision"`
}

// -------------------------------------------------------------------------
// TS 适配层: src/protocol/hooks.ts  PermissionRequestHookSpecificOutput.decision
// -------------------------------------------------------------------------
// 允许和拒绝按 behavior 解码，各自保持输入更新、权限更新或中断字段。
type HookPermissionRequestDecision interface{ isHookPermissionDecision() }
type AllowHookPermissionRequest struct {
	Behavior           utils.Literal[AllowHookPermissionRequest] `json:"behavior"`
	UpdatedInput       *map[string]any                           `json:"updatedInput,omitempty"`
	UpdatedPermissions *[]PermissionUpdate                       `json:"updatedPermissions,omitempty"`
}

func (AllowHookPermissionRequest) JSONLiteral() string       { return `"allow"` }
func (AllowHookPermissionRequest) isHookPermissionDecision() {}

type DenyHookPermissionRequest struct {
	Behavior  utils.Literal[DenyHookPermissionRequest] `json:"behavior"`
	Message   *string                                  `json:"message,omitempty"`
	Interrupt *bool                                    `json:"interrupt,omitempty"`
}

func (DenyHookPermissionRequest) JSONLiteral() string       { return `"deny"` }
func (DenyHookPermissionRequest) isHookPermissionDecision() {}
func (v *AllowHookPermissionRequest) UnmarshalJSON(data []byte) error {
	type fields AllowHookPermissionRequest
	var wire struct {
		fields
		Updates []json.RawMessage `json:"updatedPermissions"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	updates, err := decodeHookPermissionUpdates(wire.Updates)
	if err != nil {
		return err
	}
	wire.fields.UpdatedPermissions = updates
	*v = AllowHookPermissionRequest(wire.fields)
	return nil
}
func (v *PermissionRequestHookSpecificOutput) UnmarshalJSON(data []byte) error {
	type fields PermissionRequestHookSpecificOutput
	var wire struct {
		fields
		Decision json.RawMessage `json:"decision"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	var tag struct {
		Behavior string `json:"behavior"`
	}
	if err := json.Unmarshal(wire.Decision, &tag); err != nil {
		return err
	}
	switch tag.Behavior {
	case "allow":
		wire.fields.Decision = new(AllowHookPermissionRequest)
	case "deny":
		wire.fields.Decision = new(DenyHookPermissionRequest)
	default:
		return fmt.Errorf("unknown hook permission decision %q", tag.Behavior)
	}
	if err := json.Unmarshal(wire.Decision, wire.fields.Decision); err != nil {
		return err
	}
	*v = PermissionRequestHookSpecificOutput(wire.fields)
	return nil
}

type ElicitationHookSpecificOutput struct {
	hookOutputTag[ElicitationHookInput]
	Action  *string         `json:"action,omitempty"` // accept、decline 或 cancel。
	Content *map[string]any `json:"content,omitempty"`
}
type ElicitationResultHookSpecificOutput struct {
	hookOutputTag[ElicitationResultHookInput]
	Action  *string         `json:"action,omitempty"` // accept、decline 或 cancel。
	Content *map[string]any `json:"content,omitempty"`
}
type CwdChangedHookSpecificOutput struct {
	hookOutputTag[CwdChangedHookInput]
	sharedHookOutput
	WatchPaths *[]string `json:"watchPaths,omitempty"`
}
type FileChangedHookSpecificOutput struct {
	hookOutputTag[FileChangedHookInput]
	sharedHookOutput
	WatchPaths *[]string `json:"watchPaths,omitempty"`
}
type WorktreeCreateHookSpecificOutput struct {
	hookOutputTag[WorktreeCreateHookInput]
	sharedHookOutput
	WorktreePath string `json:"worktreePath"`
}

func DecodeHookSpecificOutput(data []byte) (HookSpecificOutput, error) {
	var tag struct {
		Name HookEvent `json:"hookEventName"`
	}
	if err := json.Unmarshal(data, &tag); err != nil {
		return nil, err
	}
	var output HookSpecificOutput
	switch tag.Name {
	case "PreToolUse":
		output = new(PreToolUseHookSpecificOutput)
	case "UserPromptSubmit":
		output = new(UserPromptSubmitHookSpecificOutput)
	case "SessionStart":
		output = new(SessionStartHookSpecificOutput)
	case "Setup":
		output = new(SetupHookSpecificOutput)
	case "SubagentStart":
		output = new(SubagentStartHookSpecificOutput)
	case "PostToolUse":
		output = new(PostToolUseHookSpecificOutput)
	case "PostToolUseFailure":
		output = new(PostToolUseFailureHookSpecificOutput)
	case "PermissionRequest":
		output = new(PermissionRequestHookSpecificOutput)
	case "Elicitation":
		output = new(ElicitationHookSpecificOutput)
	case "ElicitationResult":
		output = new(ElicitationResultHookSpecificOutput)
	case "CwdChanged":
		output = new(CwdChangedHookSpecificOutput)
	case "FileChanged":
		output = new(FileChangedHookSpecificOutput)
	case "WorktreeCreate":
		output = new(WorktreeCreateHookSpecificOutput)
	default:
		return nil, fmt.Errorf("unknown hook output %q", tag.Name)
	}
	if err := json.Unmarshal(data, output); err != nil {
		return nil, err
	}
	return output, nil
}

type SyncHookJSONOutput struct {
	Continue           *bool               `json:"continue,omitempty"`
	SuppressOutput     *bool               `json:"suppressOutput,omitempty"`
	StopReason         *string             `json:"stopReason,omitempty"`
	Decision           *HookOutputDecision `json:"decision,omitempty"` // approve 或 block。
	SystemMessage      *string             `json:"systemMessage,omitempty"`
	Reason             *string             `json:"reason,omitempty"`
	HookSpecificOutput HookSpecificOutput  `json:"hookSpecificOutput,omitempty"`
}

// -------------------------------------------------------------------------
// TS 适配层: src/protocol/hooks.ts  SyncHookJSONOutput.decision
// -------------------------------------------------------------------------
// HookOutputDecision 是同步钩子返回的允许或阻止决定。
type HookOutputDecision = utils.StringEnum[hookOutputDecisionValues]

type hookOutputDecisionValues struct{}

func (hookOutputDecisionValues) StringEnumValues() []string { return []string{"approve", "block"} }

func (SyncHookJSONOutput) isHookJSONOutput() {}
func (v *SyncHookJSONOutput) UnmarshalJSON(data []byte) error {
	type fields SyncHookJSONOutput
	var wire struct {
		fields
		Output json.RawMessage `json:"hookSpecificOutput"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	if wire.Output != nil {
		output, err := DecodeHookSpecificOutput(wire.Output)
		if err != nil {
			return err
		}
		wire.fields.HookSpecificOutput = output
	}
	*v = SyncHookJSONOutput(wire.fields)
	return nil
}

type AsyncHookJSONOutput struct {
	Async        utils.Literal[trueTag] `json:"async"`
	AsyncTimeout *float64               `json:"asyncTimeout,omitempty"`
}

func (AsyncHookJSONOutput) isHookJSONOutput()         {}
func (AsyncHookJSONOutput) SDKHookJSONOutputVariant() {}

type HookJSONOutput interface{ isHookJSONOutput() }

func DecodeHookJSONOutput(data []byte) (HookJSONOutput, error) {
	var tag struct {
		Async json.RawMessage `json:"async"`
	}
	if err := json.Unmarshal(data, &tag); err != nil {
		return nil, err
	}
	var output HookJSONOutput = new(SyncHookJSONOutput)
	if tag.Async != nil {
		output = new(AsyncHookJSONOutput)
	}
	if err := json.Unmarshal(data, output); err != nil {
		return nil, err
	}
	return output, nil
}

type HookEvent string

const (
	HookEventPreToolUse         HookEvent = "PreToolUse"
	HookEventPostToolUse        HookEvent = "PostToolUse"
	HookEventPostToolUseFailure HookEvent = "PostToolUseFailure"
	HookEventUserPromptSubmit   HookEvent = "UserPromptSubmit"
	HookEventSessionStart       HookEvent = "SessionStart"
	HookEventSessionEnd         HookEvent = "SessionEnd"
	HookEventStop               HookEvent = "Stop"
	HookEventStopFailure        HookEvent = "StopFailure"
	HookEventSubagentStart      HookEvent = "SubagentStart"
	HookEventSubagentStop       HookEvent = "SubagentStop"
	HookEventPreCompact         HookEvent = "PreCompact"
	HookEventPostCompact        HookEvent = "PostCompact"
	HookEventPermissionRequest  HookEvent = "PermissionRequest"
	HookEventPermissionDenied   HookEvent = "PermissionDenied"
	HookEventSetup              HookEvent = "Setup"
	HookEventTeammateIdle       HookEvent = "TeammateIdle"
	HookEventTaskCreated        HookEvent = "TaskCreated"
	HookEventTaskCompleted      HookEvent = "TaskCompleted"
	HookEventElicitation        HookEvent = "Elicitation"
	HookEventElicitationResult  HookEvent = "ElicitationResult"
	HookEventConfigChange       HookEvent = "ConfigChange"
	HookEventWorktreeCreate     HookEvent = "WorktreeCreate"
	HookEventWorktreeRemove     HookEvent = "WorktreeRemove"
	HookEventInstructionsLoaded HookEvent = "InstructionsLoaded"
	HookEventCwdChanged         HookEvent = "CwdChanged"
	HookEventFileChanged        HookEvent = "FileChanged"
)
