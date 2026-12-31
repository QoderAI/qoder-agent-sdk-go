package types

import (
	"errors"
	"regexp"
	"slices"
	"strings"

	"github.com/QoderAI/qoder-agent-sdk-go/cn/internal/utils"
	"github.com/QoderAI/qoder-agent-sdk-go/cn/protocol"
)

var uuidPattern = regexp.MustCompile(`(?i)^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// -------------------------------------------------------------------------
// TS 适配层: src/types/host-action.ts  HostActionOptions
// -------------------------------------------------------------------------
// HostActionOptions 对应 Record<string, never>，以显式空选项启用宿主动作。
type HostActionOptions struct{}

type HostActionParams struct {
	UUID             string // UUID 标识一次宿主 UI 操作，重试时重用。
	Action           protocol.HostAction
	SessionID        string // SessionID 是动作所属的会话，不能为空。
	ParentResultUUID string // ParentResultUUID 是产生此动作的结果 UUID。
}

// -------------------------------------------------------------------------
// TS 适配层: src/types/host-action.ts  createHostActionEvent
// -------------------------------------------------------------------------
// 协议字段的 Go 零值已编码为固定的 type 和 subtype。
func CreateHostActionEvent(params HostActionParams) (protocol.HostActionEvent, error) {
	if !uuidPattern.MatchString(params.UUID) {
		return protocol.HostActionEvent{}, errors.New("uuid must be a UUID")
	}
	if strings.Trim(params.SessionID, utils.ECMAScriptWhitespace) == "" {
		return protocol.HostActionEvent{}, errors.New("sessionId is required")
	}
	if !uuidPattern.MatchString(params.ParentResultUUID) {
		return protocol.HostActionEvent{}, errors.New("parentResultUuid must be a UUID")
	}
	if !slices.Contains(protocol.HOST_ACTIONS[:], params.Action) {
		return protocol.HostActionEvent{}, errors.New("action is not supported")
	}
	return protocol.HostActionEvent{
		UUID:             params.UUID,
		Action:           params.Action,
		SessionID:        params.SessionID,
		ParentResultUUID: params.ParentResultUUID,
	}, nil
}
