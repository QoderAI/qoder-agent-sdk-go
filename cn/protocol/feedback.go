package protocol

import (
	"encoding/json"
	"fmt"
)

// HOST_ACTIONS 是宿主可向 CLI 报告的固定 UI 动作，顺序与 TS 协议入口一致。
var HOST_ACTIONS = [...]HostAction{
	HostActionCopyText,
	HostActionHelpful,
	HostActionNotHelpful,
	HostActionCreateBranchTask,
	HostActionCopyMarkdown,
	HostActionAddReplyToTask,
}

type HostAction string

const (
	HostActionCopyText         HostAction = "copy_text"
	HostActionHelpful          HostAction = "helpful"
	HostActionNotHelpful       HostAction = "not_helpful"
	HostActionCreateBranchTask HostAction = "create_branch_task"
	HostActionCopyMarkdown     HostAction = "copy_markdown"
	HostActionAddReplyToTask   HostAction = "add_reply_to_task"
)

type HostActionEvent struct {
	Type             HostActionEventType    `json:"type"`
	Subtype          HostActionEventSubtype `json:"subtype"`
	UUID             string                 `json:"uuid"`
	Action           HostAction             `json:"action"`
	SessionID        string                 `json:"session_id"`
	ParentResultUUID string                 `json:"parent_result_uuid"`
}

// -------------------------------------------------------------------------
// TS 适配层: src/protocol/feedback.ts  HostActionEvent.type, HostActionEvent.subtype
// -------------------------------------------------------------------------
// Go 零值编码为固定的线上判别值，解码时校验收到的判别值。
type HostActionEventType struct{}
type HostActionEventSubtype struct{}

func (event *HostActionEvent) UnmarshalJSON(data []byte) error {
	type fields HostActionEvent
	var decoded struct {
		fields
		Type    *HostActionEventType    `json:"type"`
		Subtype *HostActionEventSubtype `json:"subtype"`
	}
	if err := json.Unmarshal(data, &decoded); err != nil {
		return err
	}
	if decoded.Type == nil || decoded.Subtype == nil {
		return fmt.Errorf("host action event requires type and subtype")
	}
	*event = HostActionEvent(decoded.fields)
	return nil
}

func (HostActionEventType) MarshalJSON() ([]byte, error)    { return []byte(`"feedback"`), nil }
func (HostActionEventSubtype) MarshalJSON() ([]byte, error) { return []byte(`"action"`), nil }

func (*HostActionEventType) UnmarshalJSON(data []byte) error {
	return validateHostActionEventTag(data, "feedback")
}

func (*HostActionEventSubtype) UnmarshalJSON(data []byte) error {
	return validateHostActionEventTag(data, "action")
}

func validateHostActionEventTag(data []byte, expected string) error {
	var tag string
	if err := json.Unmarshal(data, &tag); err != nil {
		return err
	}
	if tag != expected {
		return fmt.Errorf("host action event tag must be %q, got %q", expected, tag)
	}
	return nil
}
