package types

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/QoderAI/qoder-agent-sdk-go/cn/internal/utils"
	"github.com/QoderAI/qoder-agent-sdk-go/cn/protocol"
)

type (
	BaseHookInput                        = protocol.BaseHookInput
	PreToolUseHookInput                  = protocol.PreToolUseHookInput
	PostToolUseHookInput                 = protocol.PostToolUseHookInput
	PostToolUseFailureHookInput          = protocol.PostToolUseFailureHookInput
	UserPromptSubmitHookInput            = protocol.UserPromptSubmitHookInput
	SessionStartHookInput                = protocol.SessionStartHookInput
	SessionEndHookInput                  = protocol.SessionEndHookInput
	StopHookInput                        = protocol.StopHookInput
	SubagentStartHookInput               = protocol.SubagentStartHookInput
	SubagentStopHookInput                = protocol.SubagentStopHookInput
	PreCompactHookInput                  = protocol.PreCompactHookInput
	PostCompactHookInput                 = protocol.PostCompactHookInput
	PermissionRequestHookInput           = protocol.PermissionRequestHookInput
	PermissionDeniedHookInput            = protocol.PermissionDeniedHookInput
	InstructionsLoadedHookInput          = protocol.InstructionsLoadedHookInput
	WorktreeCreateHookInput              = protocol.WorktreeCreateHookInput
	WorktreeRemoveHookInput              = protocol.WorktreeRemoveHookInput
	CwdChangedHookInput                  = protocol.CwdChangedHookInput
	FileChangedHookInput                 = protocol.FileChangedHookInput
	PostToolUseFailureHookSpecificOutput = protocol.PostToolUseFailureHookSpecificOutput
	UserPromptSubmitHookSpecificOutput   = protocol.UserPromptSubmitHookSpecificOutput
	SessionStartHookSpecificOutput       = protocol.SessionStartHookSpecificOutput
	SubagentStartHookSpecificOutput      = protocol.SubagentStartHookSpecificOutput
	PermissionRequestHookSpecificOutput  = protocol.PermissionRequestHookSpecificOutput
	WorktreeCreateHookSpecificOutput     = protocol.WorktreeCreateHookSpecificOutput
	CwdChangedHookSpecificOutput         = protocol.CwdChangedHookSpecificOutput
	FileChangedHookSpecificOutput        = protocol.FileChangedHookSpecificOutput
)

// HookEvent 是宿主可以注册的事件。协议内部和实验事件仅在线格式中出现。
type HookEvent string

const (
	HookEventPreToolUse         HookEvent = "PreToolUse"
	HookEventPostToolUse        HookEvent = "PostToolUse"
	HookEventPostToolUseFailure HookEvent = "PostToolUseFailure"
	HookEventUserPromptSubmit   HookEvent = "UserPromptSubmit"
	HookEventSessionStart       HookEvent = "SessionStart"
	HookEventSessionEnd         HookEvent = "SessionEnd"
	HookEventStop               HookEvent = "Stop"
	HookEventSubagentStart      HookEvent = "SubagentStart"
	HookEventSubagentStop       HookEvent = "SubagentStop"
	HookEventPreCompact         HookEvent = "PreCompact"
	HookEventPostCompact        HookEvent = "PostCompact"
	HookEventCwdChanged         HookEvent = "CwdChanged"
	HookEventInstructionsLoaded HookEvent = "InstructionsLoaded"
	HookEventFileChanged        HookEvent = "FileChanged"
	HookEventPermissionRequest  HookEvent = "PermissionRequest"
	HookEventPermissionDenied   HookEvent = "PermissionDenied"
	HookEventWorktreeCreate     HookEvent = "WorktreeCreate"
	HookEventWorktreeRemove     HookEvent = "WorktreeRemove"
)

type HookInput interface {
	protocol.HookInput
	SDKHookInputVariant()
}
type HookPermissionDecision string

const (
	HookPermissionDecisionAllow HookPermissionDecision = "allow"
	HookPermissionDecisionDeny  HookPermissionDecision = "deny"
	HookPermissionDecisionAsk   HookPermissionDecision = "ask"
	HookPermissionDecisionDefer HookPermissionDecision = "defer"
)

type PreToolUseHookSpecificOutput struct {
	HookEventName            utils.Literal[PreToolUseHookInput] `json:"hookEventName"`
	PermissionDecision       *HookPermissionDecision            `json:"permissionDecision,omitempty"`
	PermissionDecisionReason *string                            `json:"permissionDecisionReason,omitempty"`
	UpdatedInput             *map[string]any                    `json:"updatedInput,omitempty"`
	AdditionalContext        *string                            `json:"additionalContext,omitempty"`
}

func (PreToolUseHookSpecificOutput) SDKHookOutputVariant() {}
func (PreToolUseHookSpecificOutput) HookName() protocol.HookEvent {
	return protocol.HookEventPreToolUse
}

type PostToolUseHookSpecificOutput struct {
	HookEventName        utils.Literal[PostToolUseHookInput] `json:"hookEventName"`
	AdditionalContext    *string                             `json:"additionalContext,omitempty"`
	UpdatedToolOutput    *string                             `json:"updatedToolOutput,omitempty"`
	UpdatedMCPToolOutput *string                             `json:"updatedMCPToolOutput,omitempty"`
}

func (PostToolUseHookSpecificOutput) SDKHookOutputVariant() {}
func (PostToolUseHookSpecificOutput) HookName() protocol.HookEvent {
	return protocol.HookEventPostToolUse
}

type AsyncHookJSONOutput = protocol.AsyncHookJSONOutput
type HookSpecificOutput interface {
	SDKHookOutputVariant()
	HookName() protocol.HookEvent
}
type SyncHookJSONOutput struct {
	Continue           *bool              `json:"continue,omitempty"`
	SuppressOutput     *bool              `json:"suppressOutput,omitempty"`
	StopReason         *string            `json:"stopReason,omitempty"`
	Decision           *string            `json:"decision,omitempty"` // approve 或 block。
	SystemMessage      *string            `json:"systemMessage,omitempty"`
	Reason             *string            `json:"reason,omitempty"`
	HookSpecificOutput HookSpecificOutput `json:"hookSpecificOutput,omitempty"`
}

func (SyncHookJSONOutput) SDKHookJSONOutputVariant() {}

type HookJSONOutput interface{ SDKHookJSONOutputVariant() }

// -------------------------------------------------------------------------
// TS 适配层: src/types/hooks.ts  HookCallback
// -------------------------------------------------------------------------
// TS 的 options 仅携带 signal，由首位 ctx 取消本次钩子调用。ToolUseID 缺省时传 nil，返回错误对应 Promise 拒绝。
type HookCallback func(ctx context.Context, input HookInput, toolUseID *string) (HookJSONOutput, error)
type HookCallbackMatcher struct {
	Matcher *string
	Hooks   []HookCallback
	Timeout *float64
}

func DecodeHookInput(data []byte) (HookInput, error) {
	input, err := protocol.DecodeHookInput(data)
	if err != nil {
		return nil, err
	}
	if registered, ok := input.(HookInput); ok {
		return registered, nil
	}
	return nil, fmt.Errorf("unsupported SDK hook event %q", input.HookName())
}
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
		var tag struct {
			Name HookEvent `json:"hookEventName"`
		}
		if err := json.Unmarshal(wire.Output, &tag); err != nil {
			return err
		}
		switch tag.Name {
		case HookEventPreToolUse:
			wire.fields.HookSpecificOutput = new(PreToolUseHookSpecificOutput)
		case HookEventPostToolUse:
			wire.fields.HookSpecificOutput = new(PostToolUseHookSpecificOutput)
		default:
			shared, err := protocol.DecodeHookSpecificOutput(wire.Output)
			if err != nil {
				return err
			}
			output, ok := shared.(HookSpecificOutput)
			if !ok {
				return fmt.Errorf("unsupported SDK hook output %q", tag.Name)
			}
			wire.fields.HookSpecificOutput = output
			*v = SyncHookJSONOutput(wire.fields)
			return nil
		}
		if err := json.Unmarshal(wire.Output, wire.fields.HookSpecificOutput); err != nil {
			return err
		}
	}
	*v = SyncHookJSONOutput(wire.fields)
	return nil
}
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
