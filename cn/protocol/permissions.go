// Copyright 2026 Google LLC
// SPDX-License-Identifier: Apache-2.0

package protocol

import (
	"encoding/json"
	"fmt"

	"github.com/QoderAI/qoder-agent-sdk-go/cn/internal/utils"
)

type PermissionMode string

const (
	PermissionModeDefault           PermissionMode = "default"
	PermissionModeAcceptEdits       PermissionMode = "acceptEdits"
	PermissionModeBypassPermissions PermissionMode = "bypassPermissions"
	PermissionModeYolo              PermissionMode = "yolo"
	PermissionModePlan              PermissionMode = "plan"
	PermissionModeDontAsk           PermissionMode = "dontAsk"
	PermissionModeAuto              PermissionMode = "auto"
)

type PermissionBehavior string

const (
	PermissionBehaviorAllow PermissionBehavior = "allow"
	PermissionBehaviorDeny  PermissionBehavior = "deny"
	PermissionBehaviorAsk   PermissionBehavior = "ask"
)

type PermissionScope string

const (
	PermissionScopeOnce    PermissionScope = "once"
	PermissionScopeSession PermissionScope = "session"
	PermissionScopePersist PermissionScope = "persist"
)

type CanUseToolPermissionKind string

const CanUseToolPermissionKindRepeatedToolCall CanUseToolPermissionKind = "repeated_tool_call"

type CanUseToolPermissionOutcome string

const (
	CanUseToolProceedOnce          CanUseToolPermissionOutcome = "proceed_once"
	CanUseToolProceedAlways        CanUseToolPermissionOutcome = "proceed_always"
	CanUseToolProceedAlwaysAndSave CanUseToolPermissionOutcome = "proceed_always_and_save"
	CanUseToolCancel               CanUseToolPermissionOutcome = "cancel"
)

type CanUseToolPermissionOption struct {
	Outcome CanUseToolPermissionOutcome `json:"outcome"`
	Name    string                      `json:"name"`
	Allowed bool                        `json:"allowed"`
}

// -------------------------------------------------------------------------
// TS 适配层: src/protocol/permissions.ts  CanUseToolPermissionDetails
// -------------------------------------------------------------------------
// 已知的重复调用详情与允许扩展的任意具名详情分别映射，扩展字段在原层级往返。
type CanUseToolPermissionDetails interface{ isCanUseToolPermissionDetails() }

type repeatedToolCall struct{}

func (repeatedToolCall) JSONLiteral() string { return `"repeated_tool_call"` }

type RepeatedToolCallPermissionDetails struct {
	Type         utils.Literal[repeatedToolCall] `json:"type"`
	Title        string                          `json:"title"`
	ToolName     string                          `json:"toolName"`
	RepeatCount  int                             `json:"repeatCount"`
	Threshold    int                             `json:"threshold"`
	InputPreview string                          `json:"inputPreview"`
}

type OtherPermissionDetails struct {
	Type  string                     `json:"type"`
	Extra map[string]json.RawMessage `json:"-"`
}

func (RepeatedToolCallPermissionDetails) isCanUseToolPermissionDetails() {}
func (OtherPermissionDetails) isCanUseToolPermissionDetails()            {}
func DecodeCanUseToolPermissionDetails(data []byte) (CanUseToolPermissionDetails, error) {
	var tag struct {
		Type *string `json:"type"`
	}
	if err := json.Unmarshal(data, &tag); err != nil {
		return nil, err
	}
	if tag.Type == nil {
		return nil, fmt.Errorf("permission details require type")
	}
	if *tag.Type == "repeated_tool_call" {
		var keys map[string]json.RawMessage
		if err := json.Unmarshal(data, &keys); err != nil {
			return nil, err
		}
		// 任意对象分支也允许复用已知 type；不完整或含扩展字段时按原对象保留。
		if len(keys) == 6 && hasPermissionFields(keys, "title", "toolName", "repeatCount", "threshold", "inputPreview") {
			var repeated RepeatedToolCallPermissionDetails
			if err := json.Unmarshal(data, &repeated); err == nil {
				return &repeated, nil
			}
		}
	}
	detail := new(OtherPermissionDetails)
	if err := json.Unmarshal(data, detail); err != nil {
		return nil, err
	}
	return detail, nil
}

func hasPermissionFields(object map[string]json.RawMessage, keys ...string) bool {
	for _, key := range keys {
		if raw := object[key]; len(raw) == 0 || string(raw) == "null" {
			return false
		}
	}
	return true
}
func (d OtherPermissionDetails) MarshalJSON() ([]byte, error) {
	type fields OtherPermissionDetails
	return utils.MarshalJSONObjectWithExtra(fields(d), d.Extra, "type")
}
func (d *OtherPermissionDetails) UnmarshalJSON(data []byte) error {
	type fields OtherPermissionDetails
	var v fields
	extra, err := utils.UnmarshalJSONObjectWithExtra(data, &v, "type")
	if err == nil {
		*d = OtherPermissionDetails(v)
		d.Extra = extra
	}
	return err
}

type PermissionDecisionClassification string

const (
	PermissionDecisionUserTemporary PermissionDecisionClassification = "user_temporary"
	PermissionDecisionUserPermanent PermissionDecisionClassification = "user_permanent"
	PermissionDecisionUserReject    PermissionDecisionClassification = "user_reject"
)

type PermissionUpdateDestination string

const (
	PermissionDestinationUserSettings    PermissionUpdateDestination = "userSettings"
	PermissionDestinationProjectSettings PermissionUpdateDestination = "projectSettings"
	PermissionDestinationLocalSettings   PermissionUpdateDestination = "localSettings"
	PermissionDestinationSession         PermissionUpdateDestination = "session"
	PermissionDestinationCLIArg          PermissionUpdateDestination = "cliArg"
)

type PermissionRuleValue struct {
	ToolName    string  `json:"toolName"`
	RuleContent *string `json:"ruleContent,omitempty"`
}

// -------------------------------------------------------------------------
// TS 适配层: src/protocol/permissions.ts  PermissionUpdate, PermissionResult
// -------------------------------------------------------------------------
// 标记接口保留各分支所需字段，编码时由分支提供固定判别值。
type PermissionUpdate interface{ isPermissionUpdate() }

type addRules struct{}
type replaceRules struct{}
type removeRules struct{}
type setMode struct{}
type addDirectories struct{}
type removeDirectories struct{}

func (addRules) JSONLiteral() string          { return `"addRules"` }
func (replaceRules) JSONLiteral() string      { return `"replaceRules"` }
func (removeRules) JSONLiteral() string       { return `"removeRules"` }
func (setMode) JSONLiteral() string           { return `"setMode"` }
func (addDirectories) JSONLiteral() string    { return `"addDirectories"` }
func (removeDirectories) JSONLiteral() string { return `"removeDirectories"` }

type ruleUpdate[T interface{ JSONLiteral() string }] struct {
	Type        utils.Literal[T]            `json:"type"`
	Rules       []PermissionRuleValue       `json:"rules"`
	Behavior    PermissionBehavior          `json:"behavior"`
	Destination PermissionUpdateDestination `json:"destination"`
}

type AddRulesPermissionUpdate ruleUpdate[addRules]
type ReplaceRulesPermissionUpdate ruleUpdate[replaceRules]
type RemoveRulesPermissionUpdate ruleUpdate[removeRules]
type SetModePermissionUpdate struct {
	Type        utils.Literal[setMode]      `json:"type"`
	Mode        PermissionMode              `json:"mode"`
	Destination PermissionUpdateDestination `json:"destination"`
}

type directoryUpdate[T interface{ JSONLiteral() string }] struct {
	Type        utils.Literal[T]            `json:"type"`
	Directories []string                    `json:"directories"`
	Destination PermissionUpdateDestination `json:"destination"`
}

type AddDirectoriesPermissionUpdate directoryUpdate[addDirectories]
type RemoveDirectoriesPermissionUpdate directoryUpdate[removeDirectories]

func (AddRulesPermissionUpdate) isPermissionUpdate()          {}
func (ReplaceRulesPermissionUpdate) isPermissionUpdate()      {}
func (RemoveRulesPermissionUpdate) isPermissionUpdate()       {}
func (SetModePermissionUpdate) isPermissionUpdate()           {}
func (AddDirectoriesPermissionUpdate) isPermissionUpdate()    {}
func (RemoveDirectoriesPermissionUpdate) isPermissionUpdate() {}

func DecodePermissionUpdate(data []byte) (PermissionUpdate, error) {
	var wire struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		return nil, err
	}
	var update PermissionUpdate
	var required []string
	switch wire.Type {
	case "addRules":
		update = new(AddRulesPermissionUpdate)
		required = []string{"rules", "behavior"}
	case "replaceRules":
		update = new(ReplaceRulesPermissionUpdate)
		required = []string{"rules", "behavior"}
	case "removeRules":
		update = new(RemoveRulesPermissionUpdate)
		required = []string{"rules", "behavior"}
	case "setMode":
		update = new(SetModePermissionUpdate)
		required = []string{"mode"}
	case "addDirectories":
		update = new(AddDirectoriesPermissionUpdate)
		required = []string{"directories"}
	case "removeDirectories":
		update = new(RemoveDirectoriesPermissionUpdate)
		required = []string{"directories"}
	default:
		return nil, fmt.Errorf("unknown permission update type %q", wire.Type)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return nil, err
	}
	if !hasPermissionFields(fields, append(required, "destination")...) {
		return nil, fmt.Errorf("permission update %q requires %v and destination", wire.Type, required)
	}
	if err := json.Unmarshal(data, update); err != nil {
		return nil, err
	}
	return update, nil
}

type PermissionResult interface{ isPermissionResult() }

type allow struct{}
type deny struct{}

func (allow) JSONLiteral() string { return `"allow"` }
func (deny) JSONLiteral() string  { return `"deny"` }

type AllowPermissionResult struct {
	Behavior               utils.Literal[allow]              `json:"behavior"`
	PermissionScope        *PermissionScope                  `json:"permissionScope,omitempty"`
	UpdatedInput           *map[string]any                   `json:"updatedInput,omitempty"`
	UpdatedPermissions     *[]PermissionUpdate               `json:"updatedPermissions,omitempty"`
	ToolUseID              *string                           `json:"toolUseID,omitempty"`
	DecisionClassification *PermissionDecisionClassification `json:"decisionClassification,omitempty"`
}

type DenyPermissionResult struct {
	Behavior               utils.Literal[deny]               `json:"behavior"`
	Message                string                            `json:"message"`
	Interrupt              *bool                             `json:"interrupt,omitempty"`
	ToolUseID              *string                           `json:"toolUseID,omitempty"`
	DecisionClassification *PermissionDecisionClassification `json:"decisionClassification,omitempty"`
}

func (AllowPermissionResult) isPermissionResult() {}
func (DenyPermissionResult) isPermissionResult()  {}

func DecodePermissionResult(data []byte) (PermissionResult, error) {
	var wire struct {
		Behavior string  `json:"behavior"`
		Message  *string `json:"message"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		return nil, err
	}
	var result PermissionResult
	switch wire.Behavior {
	case "allow":
		result = new(AllowPermissionResult)
	case "deny":
		if wire.Message == nil {
			return nil, fmt.Errorf("deny permission result requires message")
		}
		result = new(DenyPermissionResult)
	default:
		return nil, fmt.Errorf("unknown permission result behavior %q", wire.Behavior)
	}
	if err := json.Unmarshal(data, result); err != nil {
		return nil, err
	}
	return result, nil
}

func (r *AllowPermissionResult) UnmarshalJSON(data []byte) error {
	type fields AllowPermissionResult
	var wire struct {
		fields
		Updates *[]json.RawMessage `json:"updatedPermissions"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	if wire.Updates != nil {
		updates := make([]PermissionUpdate, len(*wire.Updates))
		for i, raw := range *wire.Updates {
			update, err := DecodePermissionUpdate(raw)
			if err != nil {
				return err
			}
			updates[i] = update
		}
		wire.fields.UpdatedPermissions = &updates
	}
	*r = AllowPermissionResult(wire.fields)
	return nil
}
