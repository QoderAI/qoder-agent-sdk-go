package types

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/QoderAI/qoder-agent-sdk-go/cn/internal/utils"
	"github.com/QoderAI/qoder-agent-sdk-go/cn/protocol"
)

type PermissionBehavior = protocol.PermissionBehavior
type PermissionScope = protocol.PermissionScope
type CanUseToolPermissionKind = protocol.CanUseToolPermissionKind
type CanUseToolPermissionOption = protocol.CanUseToolPermissionOption
type CanUseToolPermissionDetails = protocol.CanUseToolPermissionDetails
type PermissionDecisionClassification = protocol.PermissionDecisionClassification
type PermissionUpdateDestination = protocol.PermissionUpdateDestination
type PermissionRuleValue = protocol.PermissionRuleValue

// PermissionMode 控制工具执行时使用的权限模式。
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

// -------------------------------------------------------------------------
// TS 适配层: src/types/permissions.ts  PermissionUpdate, PermissionResult
// -------------------------------------------------------------------------
// SDK 自行声明这两个联合。其 setMode 分支持有 SDK PermissionMode。
type PermissionUpdate interface{ isPermissionUpdate() }

type AddRulesPermissionUpdate protocol.AddRulesPermissionUpdate
type ReplaceRulesPermissionUpdate protocol.ReplaceRulesPermissionUpdate
type RemoveRulesPermissionUpdate protocol.RemoveRulesPermissionUpdate
type sdkSetMode struct{}

func (sdkSetMode) JSONLiteral() string { return `"setMode"` }

type SetModePermissionUpdate struct {
	Type        utils.Literal[sdkSetMode]   `json:"type"`
	Mode        PermissionMode              `json:"mode"`
	Destination PermissionUpdateDestination `json:"destination"`
}
type AddDirectoriesPermissionUpdate protocol.AddDirectoriesPermissionUpdate
type RemoveDirectoriesPermissionUpdate protocol.RemoveDirectoriesPermissionUpdate

func (AddRulesPermissionUpdate) isPermissionUpdate()          {}
func (ReplaceRulesPermissionUpdate) isPermissionUpdate()      {}
func (RemoveRulesPermissionUpdate) isPermissionUpdate()       {}
func (SetModePermissionUpdate) isPermissionUpdate()           {}
func (AddDirectoriesPermissionUpdate) isPermissionUpdate()    {}
func (RemoveDirectoriesPermissionUpdate) isPermissionUpdate() {}

func decodePermissionUpdate(data []byte) (PermissionUpdate, error) {
	update, err := protocol.DecodePermissionUpdate(data)
	if err != nil {
		return nil, err
	}
	return SDKPermissionUpdate(update)
}

// -------------------------------------------------------------------------
// TS 适配层: src/query/query-runner.ts  QueryRunner.processControlRequest
// -------------------------------------------------------------------------
// 协议入口先解码，SDK 入口将建议转成自己联合中的具名分支。
func SDKPermissionUpdate(update protocol.PermissionUpdate) (PermissionUpdate, error) {
	switch value := update.(type) {
	case protocol.AddRulesPermissionUpdate:
		return AddRulesPermissionUpdate(value), nil
	case *protocol.AddRulesPermissionUpdate:
		return AddRulesPermissionUpdate(*value), nil
	case protocol.ReplaceRulesPermissionUpdate:
		return ReplaceRulesPermissionUpdate(value), nil
	case *protocol.ReplaceRulesPermissionUpdate:
		return ReplaceRulesPermissionUpdate(*value), nil
	case protocol.RemoveRulesPermissionUpdate:
		return RemoveRulesPermissionUpdate(value), nil
	case *protocol.RemoveRulesPermissionUpdate:
		return RemoveRulesPermissionUpdate(*value), nil
	case protocol.SetModePermissionUpdate:
		return SetModePermissionUpdate{Mode: PermissionMode(value.Mode), Destination: value.Destination}, nil
	case *protocol.SetModePermissionUpdate:
		return SetModePermissionUpdate{Mode: PermissionMode(value.Mode), Destination: value.Destination}, nil
	case protocol.AddDirectoriesPermissionUpdate:
		return AddDirectoriesPermissionUpdate(value), nil
	case *protocol.AddDirectoriesPermissionUpdate:
		return AddDirectoriesPermissionUpdate(*value), nil
	case protocol.RemoveDirectoriesPermissionUpdate:
		return RemoveDirectoriesPermissionUpdate(value), nil
	case *protocol.RemoveDirectoriesPermissionUpdate:
		return RemoveDirectoriesPermissionUpdate(*value), nil
	default:
		return nil, fmt.Errorf("unsupported SDK permission update %T", value)
	}
}

type PermissionResult interface{ isPermissionResult() }

type sdkAllow struct{}

func (sdkAllow) JSONLiteral() string { return `"allow"` }

type AllowPermissionResult struct {
	Behavior               utils.Literal[sdkAllow]           `json:"behavior"`
	PermissionScope        *PermissionScope                  `json:"permissionScope,omitempty"`
	UpdatedInput           *map[string]any                   `json:"updatedInput,omitempty"`
	UpdatedPermissions     *[]PermissionUpdate               `json:"updatedPermissions,omitempty"`
	ToolUseID              *string                           `json:"toolUseID,omitempty"`
	DecisionClassification *PermissionDecisionClassification `json:"decisionClassification,omitempty"`
}
type DenyPermissionResult protocol.DenyPermissionResult

func (AllowPermissionResult) isPermissionResult() {}
func (DenyPermissionResult) isPermissionResult()  {}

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
		updates := make([]PermissionUpdate, 0, len(*wire.Updates))
		for _, raw := range *wire.Updates {
			update, err := decodePermissionUpdate(raw)
			if err != nil {
				return err
			}
			updates = append(updates, update)
		}
		wire.fields.UpdatedPermissions = &updates
	}
	*r = AllowPermissionResult(wire.fields)
	return nil
}

type CanUseToolOptions struct {
	Suggestions       []PermissionUpdate
	BlockedPath       *string
	DecisionReason    *string
	Title             *string
	DisplayName       *string
	Description       *string
	ToolUseID         string
	AgentID           *string
	PermissionKind    *CanUseToolPermissionKind
	PermissionOptions []CanUseToolPermissionOption
	Details           CanUseToolPermissionDetails
}

// -------------------------------------------------------------------------
// TS 适配层: src/types/permissions.ts  CanUseTool
// -------------------------------------------------------------------------
// ctx 对应 options.signal，取消本次工具授权请求。返回错误对应 Promise 拒绝。
type CanUseTool func(ctx context.Context, toolName string, input map[string]any, options CanUseToolOptions) (PermissionResult, error)
