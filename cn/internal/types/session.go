package types

import (
	"encoding/json"
	"fmt"

	"github.com/QoderAI/qoder-agent-sdk-go/cn/protocol"
)

// SDKSessionInfo 描述可列出或按 ID 查找的会话。
type SDKSessionInfo struct {
	SessionID    string  `json:"sessionId"`             // SessionID 是会话 UUID。
	Summary      string  `json:"summary"`               // Summary 是自定义标题、自动摘要或首条提示词。
	LastModified float64 `json:"lastModified"`          // LastModified 是最后修改的 Unix 毫秒，可带小数。
	FileSize     *int64  `json:"fileSize,omitempty"`    // FileSize 仅本地 JSONL 存储提供，单位为字节。
	CustomTitle  *string `json:"customTitle,omitempty"` // CustomTitle 是用户重命名或 AI 生成的标题。
	FirstPrompt  *string `json:"firstPrompt,omitempty"` // FirstPrompt 是首条有意义的用户提示。
	GitBranch    *string `json:"gitBranch,omitempty"`   // GitBranch 来自记录中的 Git 分支。
	CWD          *string `json:"cwd,omitempty"`         // CWD 是会话的工作目录。
	Tag          *string `json:"tag,omitempty"`         // Tag 由用户设置。
	CreatedAt    *int64  `json:"createdAt,omitempty"`   // CreatedAt 是首条记录的 Unix 毫秒。
}

// SessionMessage 是从主会话或子代理记录投影出的单条消息。
//
// ParentAgentID 对主会话、第一层子代理和缺少该元数据的旧记录为 null。
// ToolUseResult 保存 CLI 随用户 tool_result 写入的结构化结果。一个条目有多个
// tool_result 时，结果按索引对齐。
// Timestamp 是 JSONL 写入时间，采用 ISO 8601。旧记录和合成条目可能没有该字段。
// Subtype 用于系统条目，例如 compact_boundary，可用于显示分隔线或摘要卡片。
// CompactMetadata 映射压缩边界记录中的触发方式、计数及用于重建链的片段指针。
type SessionMessage struct {
	Type            SessionMessageType `json:"type"`
	UUID            string             `json:"uuid"`
	SessionID       string             `json:"session_id"`
	Message         json.RawMessage    `json:"message"`
	ParentToolUseID *string            `json:"parent_tool_use_id"`
	ParentAgentID   *string            `json:"parent_agent_id"`

	IsAPIErrorMessage *bool                         `json:"isApiErrorMessage,omitempty"` // IsAPIErrorMessage 为 true 时，表示 CLI 因 API 失败合成的助手消息。
	ToolResultMeta    *[]protocol.SDKToolResultMeta `json:"tool_result_meta,omitempty"`  // ToolResultMeta 来自 CLI，用于显示未执行的工具结果。
	ToolUseResult     json.RawMessage               `json:"tool_use_result,omitempty"`
	Timestamp         *string                       `json:"timestamp,omitempty"`
	Subtype           *string                       `json:"subtype,omitempty"`
	CompactMetadata   *struct {
		Trigger            *SessionCompactTrigger `json:"trigger,omitempty"`
		PreTokens          *int                   `json:"pre_tokens,omitempty"`
		PostTokens         *int                   `json:"post_tokens,omitempty"`
		MessagesSummarized *int                   `json:"messages_summarized,omitempty"`
		DurationMS         *float64               `json:"duration_ms,omitempty"` // DurationMS 是压缩耗时，单位为毫秒。
		PreservedSegment   *struct {
			HeadUUID   string `json:"head_uuid"`
			AnchorUUID string `json:"anchor_uuid"`
			TailUUID   string `json:"tail_uuid"`
		} `json:"preserved_segment,omitempty"`
	} `json:"compact_metadata,omitempty"`
}

// -------------------------------------------------------------------------
// TS 适配层: src/types/session.ts  SessionMessage.parent_tool_use_id, SessionMessage.parent_agent_id, SessionMessage.isApiErrorMessage
// -------------------------------------------------------------------------
// 父 ID 字段必须出现，显式 null 映射到 nil。API 错误标记只接受 true 或省略。
func (message *SessionMessage) UnmarshalJSON(data []byte) error {
	type fields SessionMessage
	var decoded struct {
		fields
		ParentToolUseID   json.RawMessage `json:"parent_tool_use_id"`
		ParentAgentID     json.RawMessage `json:"parent_agent_id"`
		IsAPIErrorMessage json.RawMessage `json:"isApiErrorMessage"`
	}
	if err := json.Unmarshal(data, &decoded); err != nil {
		return err
	}
	if len(decoded.ParentToolUseID) == 0 || len(decoded.ParentAgentID) == 0 {
		return fmt.Errorf("session message requires parent_tool_use_id and parent_agent_id")
	}
	if err := json.Unmarshal(decoded.ParentToolUseID, &decoded.fields.ParentToolUseID); err != nil {
		return err
	}
	if err := json.Unmarshal(decoded.ParentAgentID, &decoded.fields.ParentAgentID); err != nil {
		return err
	}
	if len(decoded.IsAPIErrorMessage) != 0 {
		if string(decoded.IsAPIErrorMessage) != "true" {
			return fmt.Errorf("isApiErrorMessage must be true when present")
		}
		value := true
		decoded.fields.IsAPIErrorMessage = &value
	}
	*message = SessionMessage(decoded.fields)
	return nil
}

func (message SessionMessage) MarshalJSON() ([]byte, error) {
	if message.IsAPIErrorMessage != nil && !*message.IsAPIErrorMessage {
		return nil, fmt.Errorf("isApiErrorMessage must be true when present")
	}
	type fields SessionMessage
	return json.Marshal(fields(message))
}

// -------------------------------------------------------------------------
// TS 适配层: src/types/session.ts  SessionMessage.type, SessionMessage.compact_metadata.trigger
// -------------------------------------------------------------------------
// 用具名字符串和常量表示内联字面量联合。
type SessionMessageType string

const (
	SessionMessageTypeUser      SessionMessageType = "user"
	SessionMessageTypeAssistant SessionMessageType = "assistant"
	SessionMessageTypeSystem    SessionMessageType = "system"
)

type SessionCompactTrigger string

const (
	SessionCompactTriggerManual SessionCompactTrigger = "manual"
	SessionCompactTriggerAuto   SessionCompactTrigger = "auto"
)

// -------------------------------------------------------------------------
// TS 适配层: src/types/session.ts  SessionStoreOptions
// -------------------------------------------------------------------------
// internal/session → internal/types → internal/session 会形成循环。选项用类型参数
// 持有存储，管理入口绑定为 session.SessionStore（Append、Load），可选方法由使用方断言。
// TS 的交叉类型字段在 Go 结构体中展开，调用方可直接用字段名初始化选项。
type ListSessionsOptions[Store any] struct {
	SessionStore     Store
	Dir              *string // Dir 将结果限制在指定工作目录。
	Limit            *int    // Limit 是最多返回的会话数。
	Offset           *int    // Offset 是分页时跳过的会话数。
	IncludeWorktrees *bool   // IncludeWorktrees 缺省为 true，包含 Git worktree 会话。
}

type GetSessionInfoOptions[Store any] struct {
	SessionStore Store
	Dir          *string // Dir 将查找限制在指定工作目录。
}

// SessionMessageView 选择会话消息的投影方式。
type SessionMessageView string

const (
	SessionMessageViewRuntime    SessionMessageView = "runtime"
	SessionMessageViewHistorical SessionMessageView = "historical"
)

type GetSessionMessagesOptions[Store any] struct {
	SessionStore Store
	Dir          *string // Dir 将查找限制在指定工作目录。
	Limit        *int    // Limit 是最多返回的消息数。
	Offset       *int    // Offset 是分页时跳过的消息数。

	View                  *SessionMessageView // View 缺省为 runtime，返回最新压缩摘要及其后消息。historical 跨压缩边界保留真实消息，隐藏压缩边界和内部摘要记录。
	IncludeSystemMessages *bool               // IncludeSystemMessages 缺省为 false，只返回用户和助手消息。
}

type GetSubagentMessagesOptions[Store any] struct {
	SessionStore Store
	Dir          *string // Dir 将查找限制在指定工作目录。
	Limit        *int    // Limit 是最多返回的消息数。
	Offset       *int    // Offset 是分页时跳过的消息数。
}

type ListSubagentsOptions[Store any] struct {
	SessionStore Store
	Dir          *string // Dir 将查找限制在指定工作目录。
}

type SessionMutationOptions[Store any] struct {
	SessionStore Store
	Dir          *string // Dir 将查找限制在指定工作目录。
}

type ForkSessionOptions[Store any] struct {
	SessionStore Store
	Dir          *string // Dir 将查找限制在指定工作目录。

	UpToMessageID *string // UpToMessageID 将记录截取到指定消息 UUID，包含该条消息。
	Title         *string // Title 是分支会话的自定义标题，缺省由源会话标题派生。
}

type ForkSessionResult struct {
	SessionID string `json:"sessionId"` // SessionID 是新会话的 UUID。
}

type RewindFilesResult struct {
	CanRewind    bool      `json:"canRewind"`
	Error        *string   `json:"error,omitempty"`
	FilesChanged *[]string `json:"filesChanged,omitempty"`
	Insertions   *int      `json:"insertions,omitempty"`
	Deletions    *int      `json:"deletions,omitempty"`
}

// RewindScope 选择本地 CLI 会话中需回退的部分。
type RewindScope string

const (
	RewindScopeConversation RewindScope = "conversation"
	RewindScopeFiles        RewindScope = "files"
	RewindScopeBoth         RewindScope = "both"
)

type RewindStatus string

const (
	RewindStatusReady    RewindStatus = "ready"
	RewindStatusSuccess  RewindStatus = "success"
	RewindStatusPartial  RewindStatus = "partial"
	RewindStatusRejected RewindStatus = "rejected"
)

type RewindFileFailure struct {
	Path  string `json:"path"`
	Error string `json:"error"`
}

// RewindResult 是 Query.rewind 的结果。ready 表示预演成功。partial 表示消息分支
// 已回退、部分文件恢复失败，调用方应在提交编辑过的输入之前展示失败详情。
type RewindResult struct {
	Status              RewindStatus         `json:"status"`
	TargetUserMessageID string               `json:"targetUserMessageId"`
	Scope               RewindScope          `json:"scope"`
	RetainedLeafID      **string             `json:"retainedLeafId,omitempty"` // 外层 nil 表示缺席，内层 nil 表示显式 null。
	RemovedMessageIDs   *[]string            `json:"removedMessageIds,omitempty"`
	FilesChanged        *[]string            `json:"filesChanged,omitempty"`
	Insertions          *int                 `json:"insertions,omitempty"`
	Deletions           *int                 `json:"deletions,omitempty"`
	FailedFiles         *[]RewindFileFailure `json:"failedFiles,omitempty"`
	Error               *string              `json:"error,omitempty"`
}

// -------------------------------------------------------------------------
// TS 适配层: src/types/session.ts  RewindResult.retainedLeafId
// -------------------------------------------------------------------------
// JSON 解码时区分缺席、显式 null 和字符串，编码直接使用两层指针。
func (r *RewindResult) UnmarshalJSON(data []byte) error {
	type fields RewindResult
	var wire struct {
		fields
		Leaf json.RawMessage `json:"retainedLeafId"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	if len(wire.Leaf) > 0 {
		var leaf *string
		if err := json.Unmarshal(wire.Leaf, &leaf); err != nil {
			return err
		}
		wire.fields.RetainedLeafID = &leaf
	}
	*r = RewindResult(wire.fields)
	return nil
}
