// Copyright 2026 Google LLC
// SPDX-License-Identifier: Apache-2.0

package protocol

import (
	"bytes"
	"encoding/json"
	"errors"

	"github.com/QoderAI/qoder-agent-sdk-go/cn/internal/utils"
)

type Base64ImageSource struct {
	Type      utils.Literal[Base64ImageSource] `json:"type"`
	MediaType string                           `json:"media_type"`
	Data      string                           `json:"data"`
}

func (Base64ImageSource) JSONLiteral() string { return `"base64"` }

type UrlImageSource struct {
	Type utils.Literal[UrlImageSource] `json:"type"`
	URL  string                        `json:"url"`
}

func (UrlImageSource) JSONLiteral() string { return `"url"` }

// URLImageSource 保留 Claude 兼容的拼写。
type URLImageSource = UrlImageSource

// -------------------------------------------------------------------------
// TS 适配层: src/protocol/common.ts  ImageSource, ImageContentBlock
// -------------------------------------------------------------------------
// 输入和回放消息均可使用 base64 本地图片或远程 URL。解码按 type 选择分支，
// 并原层级保留宿主或新版 CLI 附加的图像块字段。
type ImageSource interface{ isImageSource() }

func (Base64ImageSource) isImageSource() {}
func (UrlImageSource) isImageSource()    {}

type ImageContentBlock struct {
	Type   utils.Literal[ImageContentBlock] `json:"type"`
	Source ImageSource                      `json:"source"`
	Extra  map[string]json.RawMessage       `json:"-"`
}

func (ImageContentBlock) JSONLiteral() string { return `"image"` }

func (b ImageContentBlock) MarshalJSON() ([]byte, error) {
	type fields ImageContentBlock
	return utils.MarshalJSONObjectWithExtra(fields(b), b.Extra, "type", "source")
}

func (b *ImageContentBlock) UnmarshalJSON(data []byte) error {
	var fields struct {
		Type   utils.Literal[ImageContentBlock] `json:"type"`
		Source json.RawMessage                  `json:"source"`
	}
	extra, err := utils.UnmarshalJSONObjectWithExtra(data, &fields, "type", "source")
	if err != nil {
		return err
	}
	var tag struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(fields.Source, &tag); err != nil {
		return err
	}
	var source ImageSource
	switch tag.Type {
	case "base64":
		source = new(Base64ImageSource)
	case "url":
		source = new(UrlImageSource)
	default:
		return errors.New("unknown image source type: " + tag.Type)
	}
	if err := json.Unmarshal(fields.Source, source); err != nil {
		return err
	}
	*b = ImageContentBlock{
		Type:   fields.Type,
		Source: source,
		Extra:  extra,
	}
	return nil
}

type ImageBlockParam = ImageContentBlock

// ContentBlock 将类型化图片用于 MessageParam 的内容块列表。
// 图片扩展字段中属于 ContentBlock 已知的键转入对应字段，其余保留在顶层 Extra。
func (b ImageContentBlock) ContentBlock() (ContentBlock, error) {
	if b.Source == nil {
		return ContentBlock{}, errors.New("image content block requires a source")
	}
	wire, err := b.MarshalJSON()
	if err != nil {
		return ContentBlock{}, err
	}
	var block ContentBlock
	if err := json.Unmarshal(wire, &block); err != nil {
		return ContentBlock{}, err
	}
	if bytes.Equal(block.Source, []byte("null")) {
		return ContentBlock{}, errors.New("image content block requires a source")
	}
	return block, nil
}

type ContentBlock struct {
	Type      string                     `json:"type"`
	Text      *string                    `json:"text,omitempty"`
	ID        *string                    `json:"id,omitempty"`
	Name      *string                    `json:"name,omitempty"`
	Input     json.RawMessage            `json:"input,omitempty"`
	Content   json.RawMessage            `json:"content,omitempty"`
	Source    json.RawMessage            `json:"source,omitempty"`
	ToolUseID *string                    `json:"tool_use_id,omitempty"`
	IsError   *bool                      `json:"is_error,omitempty"`
	Extra     map[string]json.RawMessage `json:"-"` // Extra 保留协议版本新增的内容块字段。
}

// -------------------------------------------------------------------------
// TS 适配层: src/protocol/common.ts  ContentBlock
// -------------------------------------------------------------------------
// 在具名字段之外保存 TS 索引签名允许的扩展字段。缺省的具名字段也不由 Extra 补写。
var contentBlockKeys = []string{"type", "text", "id", "name", "input", "content", "source", "tool_use_id", "is_error"}

func (b *ContentBlock) UnmarshalJSON(data []byte) error {
	type fields ContentBlock
	var block fields
	extra, err := utils.UnmarshalJSONObjectWithExtra(data, &block, contentBlockKeys...)
	if err != nil {
		return err
	}
	block.Extra = extra
	*b = ContentBlock(block)
	return nil
}

func (b ContentBlock) MarshalJSON() ([]byte, error) {
	type fields ContentBlock
	return utils.MarshalJSONObjectWithExtra(fields(b), b.Extra, contentBlockKeys...)
}

type MessageParam struct {
	Role    MessageParamRole `json:"role"`
	Content MessageContent   `json:"content"`
}

// -------------------------------------------------------------------------
// TS 适配层: src/protocol/common.ts  MessageParam.role, MessageParam.content
// -------------------------------------------------------------------------
// 角色固定为 user。保留字符串字面量初始化和 JSON 校验。
type MessageParamRole = utils.StringEnum[messageParamRoleValues]

type messageParamRoleValues struct{}

func (messageParamRoleValues) StringEnumValues() []string { return []string{"user"} }

// 文本和内容块列表分开建模。解码根据 JSON 的外层形状选择分支。
type MessageContent interface {
	isMessageContent()
}

type TextContent string
type BlocksContent []ContentBlock

func (TextContent) isMessageContent()   {}
func (BlocksContent) isMessageContent() {}

func (c BlocksContent) MarshalJSON() ([]byte, error) {
	if c == nil {
		return []byte("[]"), nil
	}
	return json.Marshal([]ContentBlock(c))
}

func (m MessageParam) MarshalJSON() ([]byte, error) {
	switch value := m.Content.(type) {
	case TextContent, BlocksContent:
	case *TextContent:
		if value == nil {
			return nil, errors.New("message is missing content")
		}
	case *BlocksContent:
		if value == nil {
			return nil, errors.New("message is missing content")
		}
	default:
		return nil, errors.New("message content must be text or content blocks")
	}
	type fields MessageParam
	return json.Marshal(fields(m))
}

func (m *MessageParam) UnmarshalJSON(data []byte) error {
	var wire struct {
		Role    MessageParamRole `json:"role"`
		Content json.RawMessage  `json:"content"`
	}
	if err := utils.UnmarshalJSONObjectWithRequiredFields(data, &wire, "role"); err != nil {
		return err
	}
	content, err := decodeMessageContent(wire.Content)
	if err != nil {
		return err
	}
	*m = MessageParam{Role: wire.Role, Content: content}
	return nil
}

func decodeMessageContent(raw json.RawMessage) (MessageContent, error) {
	content := bytes.TrimSpace(raw)
	if len(content) == 0 {
		return nil, errors.New("message is missing content")
	}
	switch content[0] {
	case '"':
		var value TextContent
		if err := json.Unmarshal(content, &value); err != nil {
			return nil, err
		}
		return value, nil
	case '[':
		var value BlocksContent
		if err := json.Unmarshal(content, &value); err != nil {
			return nil, err
		}
		return value, nil
	default:
		return nil, errors.New("message content must be a string or an array of content blocks")
	}
}

type BetaStopReason string // CLI 可扩展 end_turn、max_tokens、stop_sequence、tool_use、pause_turn、refusal。

// -------------------------------------------------------------------------
// TS 适配层: src/protocol/common.ts  BetaUsage, BetaMessage, BetaRawMessageStreamEvent
// -------------------------------------------------------------------------
// 原始用量中的可空字段保留未提供、显式 null 和具体值。两个用量对象使用具名类型，
// 通过外层指针省略字段，内层 Value 指针保留显式 null。
type BetaUsage struct {
	CacheCreation            *BetaUsageValue[BetaCacheCreationUsage] `json:"cache_creation,omitempty"`
	CacheCreationInputTokens json.RawMessage                         `json:"cache_creation_input_tokens,omitempty"`
	CacheReadInputTokens     json.RawMessage                         `json:"cache_read_input_tokens,omitempty"`
	InferenceGeo             json.RawMessage                         `json:"inference_geo,omitempty"`
	InputTokens              json.RawMessage                         `json:"input_tokens,omitempty"`
	Iterations               json.RawMessage                         `json:"iterations,omitempty"`
	OutputTokens             json.RawMessage                         `json:"output_tokens,omitempty"`
	ServerToolUse            *BetaUsageValue[BetaServerToolUsage]    `json:"server_tool_use,omitempty"`
	ServiceTier              json.RawMessage                         `json:"service_tier,omitempty"`
	Speed                    json.RawMessage                         `json:"speed,omitempty"`
	RequestID                *string                                 `json:"request_id,omitempty"`       // 助手消息与流式用量共享的请求 ID。
	Credits                  *float64                                `json:"credits,omitempty"`          // 折后请求积分。
	OriginalCredits          *float64                                `json:"original_credits,omitempty"` // 折前请求积分。
	Billable                 *bool                                   `json:"billable,omitempty"`         // 此请求是否计入账单。
}

type BetaUsageValue[T any] struct {
	Value *T // nil 表示显式 null。父字段的 nil 指针表示缺省。
}

func (v BetaUsageValue[T]) MarshalJSON() ([]byte, error) {
	return json.Marshal(v.Value)
}

func (v *BetaUsageValue[T]) UnmarshalJSON(data []byte) error {
	var value *T
	if err := json.Unmarshal(data, &value); err != nil {
		return err
	}
	v.Value = value
	return nil
}

type BetaCacheCreationUsage struct {
	Ephemeral1hInputTokens *BetaUsageValue[json.Number] `json:"ephemeral_1h_input_tokens,omitempty"`
	Ephemeral5mInputTokens *BetaUsageValue[json.Number] `json:"ephemeral_5m_input_tokens,omitempty"`
}

type BetaServerToolUsage struct {
	WebFetchRequests  *BetaUsageValue[json.Number] `json:"web_fetch_requests,omitempty"`
	WebSearchRequests *BetaUsageValue[json.Number] `json:"web_search_requests,omitempty"`
}

func decodeBetaUsageValue[T any](raw json.RawMessage, field **BetaUsageValue[T]) error {
	if raw == nil {
		return nil
	}
	var value BetaUsageValue[T]
	if err := json.Unmarshal(raw, &value); err != nil {
		return err
	}
	*field = &value
	return nil
}

func decodeBetaUsageNumber(raw json.RawMessage, field **BetaUsageValue[json.Number]) error {
	if err := utils.ValidateOptionalJSONNumber(raw); err != nil {
		return err
	}
	return decodeBetaUsageValue(raw, field)
}

func (u *BetaUsage) UnmarshalJSON(data []byte) error {
	type fields BetaUsage
	var wire struct {
		fields
		CacheCreation json.RawMessage `json:"cache_creation"`
		ServerToolUse json.RawMessage `json:"server_tool_use"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	if err := decodeBetaUsageValue(wire.CacheCreation, &wire.fields.CacheCreation); err != nil {
		return err
	}
	if err := decodeBetaUsageValue(wire.ServerToolUse, &wire.fields.ServerToolUse); err != nil {
		return err
	}
	*u = BetaUsage(wire.fields)
	return nil
}

func (u *BetaCacheCreationUsage) UnmarshalJSON(data []byte) error {
	var wire struct {
		Ephemeral1hInputTokens json.RawMessage `json:"ephemeral_1h_input_tokens"`
		Ephemeral5mInputTokens json.RawMessage `json:"ephemeral_5m_input_tokens"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	var value BetaCacheCreationUsage
	if err := decodeBetaUsageNumber(wire.Ephemeral1hInputTokens, &value.Ephemeral1hInputTokens); err != nil {
		return err
	}
	if err := decodeBetaUsageNumber(wire.Ephemeral5mInputTokens, &value.Ephemeral5mInputTokens); err != nil {
		return err
	}
	*u = value
	return nil
}

func (u *BetaServerToolUsage) UnmarshalJSON(data []byte) error {
	var wire struct {
		WebFetchRequests  json.RawMessage `json:"web_fetch_requests"`
		WebSearchRequests json.RawMessage `json:"web_search_requests"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	var value BetaServerToolUsage
	if err := decodeBetaUsageNumber(wire.WebFetchRequests, &value.WebFetchRequests); err != nil {
		return err
	}
	if err := decodeBetaUsageNumber(wire.WebSearchRequests, &value.WebSearchRequests); err != nil {
		return err
	}
	*u = value
	return nil
}

type BetaMessage struct {
	ID           *string                    `json:"id,omitempty"`
	Type         *BetaMessageType           `json:"type,omitempty"` // message
	Role         BetaMessageRole            `json:"role"`           // assistant
	Content      []ContentBlock             `json:"content"`
	Model        *string                    `json:"model,omitempty"`
	StopReason   json.RawMessage            `json:"stop_reason,omitempty"` // BetaStopReason 或 null。
	StopSequence json.RawMessage            `json:"stop_sequence,omitempty"`
	Usage        *BetaUsage                 `json:"usage,omitempty"`
	Extra        map[string]json.RawMessage `json:"-"`
}

type BetaMessageType = utils.StringEnum[betaMessageTypeValues]
type BetaMessageRole = utils.StringEnum[betaMessageRoleValues]

type betaMessageTypeValues struct{}
type betaMessageRoleValues struct{}

func (betaMessageTypeValues) StringEnumValues() []string { return []string{"message"} }
func (betaMessageRoleValues) StringEnumValues() []string { return []string{"assistant"} }

func (m BetaMessage) MarshalJSON() ([]byte, error) {
	type fields BetaMessage
	return utils.MarshalJSONObjectWithExtra(fields(m), m.Extra, "id", "type", "role", "content", "model", "stop_reason", "stop_sequence", "usage")
}

func (m *BetaMessage) UnmarshalJSON(data []byte) error {
	type fields BetaMessage
	var wire struct {
		fields
		Type json.RawMessage  `json:"type"`
		Role *BetaMessageRole `json:"role"`
	}
	extra, err := utils.UnmarshalJSONObjectWithExtra(data, &wire, "id", "type", "role", "content", "model", "stop_reason", "stop_sequence", "usage")
	if err != nil {
		return err
	}
	if wire.Role == nil {
		return errors.New("beta message requires an assistant role")
	}
	wire.fields.Role = *wire.Role
	if wire.Type != nil {
		var typ BetaMessageType
		if err := json.Unmarshal(wire.Type, &typ); err != nil {
			return err
		}
		wire.fields.Type = &typ
	}
	wire.fields.Extra = extra
	*m = BetaMessage(wire.fields)
	return nil
}

type BetaRawMessageStreamEvent struct {
	Type         string                     `json:"type"`
	Index        *int                       `json:"index,omitempty"`
	Delta        json.RawMessage            `json:"delta,omitempty"`
	ContentBlock *ContentBlock              `json:"content_block,omitempty"`
	Message      *BetaMessage               `json:"message,omitempty"`
	Usage        *BetaUsage                 `json:"usage,omitempty"`
	Extra        map[string]json.RawMessage `json:"-"`
}

func (m BetaRawMessageStreamEvent) MarshalJSON() ([]byte, error) {
	type fields BetaRawMessageStreamEvent
	return utils.MarshalJSONObjectWithExtra(fields(m), m.Extra, "type", "index", "delta", "content_block", "message", "usage")
}

func (m *BetaRawMessageStreamEvent) UnmarshalJSON(data []byte) error {
	type fields BetaRawMessageStreamEvent
	var f fields
	extra, err := utils.UnmarshalJSONObjectWithExtra(data, &f, "type", "index", "delta", "content_block", "message", "usage")
	if err == nil {
		f.Extra = extra
		*m = BetaRawMessageStreamEvent(f)
	}
	return err
}

// UUID 是线上的字符串。宿主可自行施加更严格的格式限制。
type UUID = string

// NonNullableUsage 是运行时已补齐的用量，未取得的计数归零。
type NonNullableUsage struct {
	CacheCreation struct {
		Ephemeral1hInputTokens int `json:"ephemeral_1h_input_tokens"`
		Ephemeral5mInputTokens int `json:"ephemeral_5m_input_tokens"`
	} `json:"cache_creation"`
	CacheCreationInputTokens int               `json:"cache_creation_input_tokens"`
	CacheReadInputTokens     int               `json:"cache_read_input_tokens"`
	InferenceGeo             string            `json:"inference_geo"`
	InputTokens              int               `json:"input_tokens"`
	Iterations               []json.RawMessage `json:"iterations"`
	OutputTokens             int               `json:"output_tokens"`
	ServerToolUse            struct {
		WebFetchRequests  int `json:"web_fetch_requests"`
		WebSearchRequests int `json:"web_search_requests"`
	} `json:"server_tool_use"`
	ServiceTier       string   `json:"service_tier"`
	Speed             string   `json:"speed"`
	RequestID         *string  `json:"request_id,omitempty"`          // 用于跟踪持久化转录。
	ContextUsageRatio *float64 `json:"context_usage_ratio,omitempty"` // 已完成轮次的上下文占用比例，0 到 1。
	Credits           *float64 `json:"credits,omitempty"`             // 折后请求积分。
	OriginalCredits   *float64 `json:"original_credits,omitempty"`    // 折前请求积分。
	Billable          *bool    `json:"billable,omitempty"`            // 此请求是否计入账单。
}

type AccountInfo struct {
	UserID           *string             `json:"userId,omitempty"`
	Name             *string             `json:"name,omitempty"`
	Email            *string             `json:"email,omitempty"`
	Organization     *string             `json:"organization,omitempty"`
	OrganizationName *string             `json:"organizationName,omitempty"`
	SubscriptionType *string             `json:"subscriptionType,omitempty"`
	TokenSource      *string             `json:"tokenSource,omitempty"`
	APIKeySource     *string             `json:"apiKeySource,omitempty"`
	APIProvider      *AccountAPIProvider `json:"apiProvider,omitempty"`
}

// -------------------------------------------------------------------------
// TS 适配层: src/protocol/common.ts  AccountInfo.apiProvider
// -------------------------------------------------------------------------
// 用具名字符串校验供应商取值，nil 指针表示字段缺省。
type AccountAPIProvider = utils.StringEnum[accountAPIProviderValues]

type accountAPIProviderValues struct{}

func (accountAPIProviderValues) StringEnumValues() []string {
	return []string{"firstParty", "bedrock", "vertex", "foundry"}
}

func (a *AccountInfo) UnmarshalJSON(data []byte) error {
	type fields AccountInfo
	var wire struct {
		fields
		APIProvider json.RawMessage `json:"apiProvider"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	if wire.APIProvider != nil {
		var provider AccountAPIProvider
		if err := json.Unmarshal(wire.APIProvider, &provider); err != nil {
			return err
		}
		wire.fields.APIProvider = &provider
	}
	*a = AccountInfo(wire.fields)
	return nil
}

type UsageQuotaBucket struct {
	Total      *float64 `json:"total,omitempty"`
	Used       *float64 `json:"used,omitempty"`
	Remaining  *float64 `json:"remaining,omitempty"`
	Percentage *float64 `json:"percentage,omitempty"`
	Unit       *string  `json:"unit,omitempty"`
}

type UsageAddOnQuotaBucket struct {
	UsageQuotaBucket
	DetailURL *string `json:"detailUrl,omitempty"`
}

type UsageOrgResourcePackage struct {
	Used       *float64 `json:"used,omitempty"`
	Cap        *float64 `json:"cap,omitempty"`
	Remaining  *float64 `json:"remaining,omitempty"`
	Percentage *float64 `json:"percentage,omitempty"`
	Available  *bool    `json:"available,omitempty"`
	Unit       *string  `json:"unit,omitempty"`
}

type SessionCreditsUsage struct {
	TotalCredits float64 `json:"total_credits"`
	ModelUsage   map[string]struct {
		Credits float64 `json:"credits"`
	} `json:"model_usage"`
}

// UsageInfo 汇总账号配额与当前会话用量。
//
// Session 记录当前 CLI 会话消耗的积分，与账号配额独立。
// 即使无法查询账号配额，仍可能返回会话积分。
type UsageInfo struct {
	UserID               *string                  `json:"userId,omitempty"`
	UserType             *string                  `json:"userType,omitempty"`
	TotalUsagePercentage *float64                 `json:"totalUsagePercentage,omitempty"`
	IsHighestTier        *bool                    `json:"isHighestTier,omitempty"`
	ExpiresAt            *float64                 `json:"expiresAt,omitempty"` // 保留服务端时间戳的毫秒小数。
	UpgradeURL           *string                  `json:"upgradeUrl,omitempty"`
	UserQuota            *UsageQuotaBucket        `json:"userQuota,omitempty"`
	AddOnQuota           *UsageAddOnQuotaBucket   `json:"addOnQuota,omitempty"`
	IsQuotaExceeded      *bool                    `json:"isQuotaExceeded,omitempty"`
	IsPlanQuotaProrated  *bool                    `json:"isPlanQuotaProrated,omitempty"`
	OrgResourcePackage   *UsageOrgResourcePackage `json:"orgResourcePackage,omitempty"`
	Session              *SessionCreditsUsage     `json:"session,omitempty"`
}

// ApiKeySource 表示 API 密钥的来源。
type ApiKeySource string

const (
	APIKeySourceNone      ApiKeySource = "none"
	APIKeySourceUser      ApiKeySource = "user"
	APIKeySourceProject   ApiKeySource = "project"
	APIKeySourceOrg       ApiKeySource = "org"
	APIKeySourceTemporary ApiKeySource = "temporary"
	APIKeySourceOAuth     ApiKeySource = "oauth"
)

type ExitReason string

const (
	ExitReasonClear                     ExitReason = "clear"
	ExitReasonResume                    ExitReason = "resume"
	ExitReasonLogout                    ExitReason = "logout"
	ExitReasonPromptInputExit           ExitReason = "prompt_input_exit"
	ExitReasonOther                     ExitReason = "other"
	ExitReasonBypassPermissionsDisabled ExitReason = "bypass_permissions_disabled"
)

type FastModeState string

const (
	FastModeStateOff      FastModeState = "off"
	FastModeStateCooldown FastModeState = "cooldown"
	FastModeStateOn       FastModeState = "on"
)

type ConfigScope string

const (
	ConfigScopeLocal   ConfigScope = "local"
	ConfigScopeUser    ConfigScope = "user"
	ConfigScopeProject ConfigScope = "project"
)

type SettingSource string

const (
	SettingSourceUser    SettingSource = "user"
	SettingSourceProject SettingSource = "project"
	SettingSourceLocal   SettingSource = "local"
)

type SDKAssistantMessageError string

const (
	SDKAssistantMessageErrorAuthenticationFailed SDKAssistantMessageError = "authentication_failed"
	SDKAssistantMessageErrorBillingError         SDKAssistantMessageError = "billing_error"
	SDKAssistantMessageErrorRateLimit            SDKAssistantMessageError = "rate_limit"
	SDKAssistantMessageErrorInvalidRequest       SDKAssistantMessageError = "invalid_request"
	SDKAssistantMessageErrorServerError          SDKAssistantMessageError = "server_error"
	SDKAssistantMessageErrorUnknown              SDKAssistantMessageError = "unknown"
	SDKAssistantMessageErrorMaxOutputTokens      SDKAssistantMessageError = "max_output_tokens"
)

// -------------------------------------------------------------------------
// TS 适配层: src/protocol/common.ts  SDKStatus
// -------------------------------------------------------------------------
// nil 表示当前没有压缩任务，唯一的非空状态是 compacting。
type SDKStatus = *SDKStatusValue
type SDKStatusValue = utils.StringEnum[sdkStatusValues]

type sdkStatusValues struct{}

func (sdkStatusValues) StringEnumValues() []string { return []string{"compacting"} }

const SDKStatusCompacting SDKStatusValue = "compacting"

type EffortLevel string

const (
	EffortLevelLow    EffortLevel = "low"
	EffortLevelMedium EffortLevel = "medium"
	EffortLevelHigh   EffortLevel = "high"
	EffortLevelMax    EffortLevel = "max"
)

type ThinkingAdaptive struct {
	Type utils.Literal[ThinkingAdaptive] `json:"type"`
}

func (ThinkingAdaptive) JSONLiteral() string { return `"adaptive"` }

type ThinkingEnabled struct {
	Type         utils.Literal[ThinkingEnabled] `json:"type"`
	BudgetTokens *int                           `json:"budgetTokens,omitempty"`
}

func (ThinkingEnabled) JSONLiteral() string { return `"enabled"` }

type ThinkingDisabled struct {
	Type utils.Literal[ThinkingDisabled] `json:"type"`
}

func (ThinkingDisabled) JSONLiteral() string { return `"disabled"` }

// ThinkingConfig 在自适应、启用和禁用推理之间选择一个分支。
type ThinkingConfig interface{ isThinkingConfig() }

func (ThinkingAdaptive) isThinkingConfig() {}
func (ThinkingEnabled) isThinkingConfig()  {}
func (ThinkingDisabled) isThinkingConfig() {}

type ModelContextWindowEntry struct {
	TokenCount int   `json:"token_count"`
	IsDefault  *bool `json:"is_default,omitempty"`
}

// ModelContextConfig 对应服务端 context_config，按 200K、1M 等档位名称索引。
type ModelContextConfig map[string]ModelContextWindowEntry

type ModelEffortEntry struct {
	Description *string `json:"description,omitempty"`
	IsDefault   *bool   `json:"is_default,omitempty"`
}

type ModelThinkingDisabled struct {
	Description *string `json:"description,omitempty"`
}

type ModelThinkingEnabled struct {
	Description *string                      `json:"description,omitempty"`
	Efforts     *map[string]ModelEffortEntry `json:"efforts,omitempty"`
	IsDefault   *bool                        `json:"is_default,omitempty"`
}

// ModelThinkingConfig 保留服务端 thinking_config 的原始结构。
type ModelThinkingConfig struct {
	Disabled *ModelThinkingDisabled `json:"disabled,omitempty"`
	Enabled  *ModelThinkingEnabled  `json:"enabled,omitempty"`
}

// ModelStrategy 表示模型在带有特定安全标签（如 C4）的工作区中是否可用。
// DisabledMessageKey 是禁用原因的国际化消息键，JSON 键沿用服务端的 snake_case。
type ModelStrategy struct {
	Tag                string `json:"tag"`
	Enabled            bool   `json:"enabled"`
	DisabledMessageKey string `json:"disabled_message_key"`
}

type ModelSource string

const (
	ModelSourceSystem       ModelSource = "system"
	ModelSourceUser         ModelSource = "user"
	ModelSourceOrganization ModelSource = "organization"
	ModelSourceCustom       ModelSource = "custom"
)

// ServerModelJsonValue 是原始服务端模型条目中的 JSON 值。
type ServerModelJsonValue = json.RawMessage

// ServerModelJson 是 CLI 原样转发的模型目录条目，可用来读取 ModelInfo 尚未声明的字段。
type ServerModelJson map[string]ServerModelJsonValue

// LocalizedModelText 保存促销文案，en、zh 之外的其他语言键也保留。
type LocalizedModelText map[string]string

// ModelPromotion 是模型目录中的促销或折扣信息。JSON 键沿用服务端的 snake_case。
type ModelPromotion struct {
	Active                     bool                `json:"active"`                                  // Active 表示优惠当前生效。
	Badge                      *LocalizedModelText `json:"badge,omitempty"`                         // Badge 是简短的本地化活动文案。
	Description                *LocalizedModelText `json:"description,omitempty"`                   // Description 是更完整的本地化活动说明。
	DiscountFactor             *float64            `json:"discount_factor,omitempty"`               // DiscountFactor 是促销期间的折扣计价系数。
	BeforePromotionPriceFactor *float64            `json:"before_promotion_price_factor,omitempty"` // BeforePromotionPriceFactor 是折扣前的原始计价系数。
	Timezone                   *string             `json:"timezone,omitempty"`                      // Timezone 是计算生效窗口的 IANA 时区，例如 Asia/Shanghai。
	RuleID                     *string             `json:"rule_id,omitempty"`                       // RuleID 是服务端规则标识。
	WindowStart                *string             `json:"window_start,omitempty"`                  // WindowStart 和 WindowEnd 是 HH:mm 格式的每日活动起止时间。
	WindowEnd                  *string             `json:"window_end,omitempty"`
}

type ModelInfo struct {
	Value                   string               `json:"value"`
	ModelID                 *string              `json:"modelId,omitempty"` // ModelID 是规范模型标识，系统模型的 ModelID 与 Value 相同。
	DisplayName             string               `json:"displayName"`
	Description             string               `json:"description"`
	DescriptionEn           *string              `json:"descriptionEn,omitempty"` // DescriptionEn 是目录提供的英文描述。
	Source                  *ModelSource         `json:"source,omitempty"`        // Source 说明条目来自系统目录、用户 BYOK、组织或自定义供应商。
	IsDefault               *bool                `json:"isDefault,omitempty"`     // IsDefault 表示服务端将此模型设为当前用途的默认模型。
	IsEnabled               *bool                `json:"isEnabled,omitempty"`
	IsNew                   *bool                `json:"isNew,omitempty"`
	IsFree                  *bool                `json:"isFree,omitempty"`
	IsReasoning             *bool                `json:"isReasoning,omitempty"`         // IsReasoning 表示模型支持推理。
	IsVl                    *bool                `json:"isVl,omitempty"`                // IsVl 表示模型接受视觉或多模态输入。
	PriceFactor             *float64             `json:"priceFactor,omitempty"`         // PriceFactor 是积分消耗倍数，例如 1.6 表示 1.60 倍。
	OriginalPriceFactor     *float64             `json:"originalPriceFactor,omitempty"` // OriginalPriceFactor 是折扣前的积分倍数。
	MaxInputTokens          *int                 `json:"maxInputTokens,omitempty"`      // MaxInputTokens 和 MaxOutputTokens 分别是输入和输出的 token 上限。
	MaxOutputTokens         *int                 `json:"maxOutputTokens,omitempty"`
	Efforts                 *[]string            `json:"efforts,omitempty"`                 // Efforts 列出模型显式支持的推理强度。
	DefaultEffort           *string              `json:"defaultEffort,omitempty"`           // DefaultEffort 是服务端指定的默认推理强度。
	SupportsDisabled        *bool                `json:"supportsDisabled,omitempty"`        // SupportsDisabled 表示模型允许显式关闭推理。
	AvailableContextWindows *[]int               `json:"availableContextWindows,omitempty"` // AvailableContextWindows 列出可配置的上下文窗口大小，单位为 token。
	DefaultContextWindow    *int                 `json:"defaultContextWindow,omitempty"`    // DefaultContextWindow 是服务端从可选窗口中指定的默认档位。
	Tags                    *[]string            `json:"tags,omitempty"`                    // Tags 是自由形式的目录标签，例如 limited_time_free。
	Strategies              *[]ModelStrategy     `json:"strategies,omitempty"`              // Strategies 描述工作区安全标签的可用性限制，缺省表示无限制。
	Format                  *string              `json:"format,omitempty"`                  // Format 是输出协议格式，例如 openai 或 dashscope。
	Scene                   *string              `json:"scene,omitempty"`                   // Scene 是此条目的使用场景，例如 chat 或 assistant。
	ServerScene             *string              `json:"serverScene,omitempty"`             // ServerScene 是客户端合并前服务端模型列表中的原始顶级键。
	Icon                    *string              `json:"icon,omitempty"`                    // Icon 原样保留目录中的 URL、表情或供应商标识，由宿主决定如何展示。
	URL                     *string              `json:"url,omitempty"`                     // URL 是 BYOK 的自定义端点。
	Model                   *string              `json:"model,omitempty"`                   // Model 是供应商内不带前缀的 BYOK 模型标识。
	Provider                *string              `json:"provider,omitempty"`                // Provider 是 BYOK 供应商键，例如 openai 或 deepseek。
	OuterProvider           *string              `json:"outerProvider,omitempty"`           // OuterProvider 是外部模型供应商，例如 cmcc。
	ContextConfig           *ModelContextConfig  `json:"context_config,omitempty"`          // ContextConfig 是服务端详细的上下文窗口档位配置。
	ThinkingConfig          *ModelThinkingConfig `json:"thinking_config,omitempty"`         // ThinkingConfig 是服务端提供的推理强度及其说明。
	Promotion               *ModelPromotion      `json:"promotion,omitempty"`               // Promotion 是服务端为此模型配置的促销信息。缺省表示当前无配置。
	ServerModel             *ServerModelJson     `json:"serverModel,omitempty"`             // ServerModel 是 CLI 原样转发的目录条目，可读取新下发的字段。
}

type PluginInfo struct {
	Name   string  `json:"name"`
	Path   string  `json:"path"`
	Source *string `json:"source,omitempty"`
}

type ModelUsage struct {
	InputTokens              int      `json:"inputTokens"`
	OutputTokens             int      `json:"outputTokens"`
	CacheReadInputTokens     int      `json:"cacheReadInputTokens"`
	CacheCreationInputTokens int      `json:"cacheCreationInputTokens"`
	WebSearchRequests        int      `json:"webSearchRequests"`
	CostUSD                  float64  `json:"costUSD"`
	Credits                  *float64 `json:"credits,omitempty"` // 本会话归属于该模型的累计积分。
	ContextWindow            int      `json:"contextWindow"`
	MaxOutputTokens          int      `json:"maxOutputTokens"`
}

type SlashCommand struct {
	Name         string `json:"name"`
	Description  string `json:"description"`
	ArgumentHint string `json:"argumentHint"`
}

type ToolConfig struct {
	AskUserQuestion *struct {
		PreviewFormat *string `json:"previewFormat,omitempty"`
	} `json:"askUserQuestion,omitempty"`
}

type SdkPluginConfig struct {
	Type SdkPluginConfigType `json:"type"`
	Path string              `json:"path"`
}

// -------------------------------------------------------------------------
// TS 适配层: src/protocol/common.ts  SdkPluginConfig.type
// -------------------------------------------------------------------------
// 保留字符串字面量初始化，JSON 输入必须明确指定 local。
type SdkPluginConfigType = utils.StringEnum[sdkPluginConfigTypeValues]

type sdkPluginConfigTypeValues struct{}

func (sdkPluginConfigTypeValues) StringEnumValues() []string { return []string{"local"} }

func (c *SdkPluginConfig) UnmarshalJSON(data []byte) error {
	type fields SdkPluginConfig
	var value fields
	if err := utils.UnmarshalJSONObjectWithRequiredFields(data, &value, "type"); err != nil {
		return err
	}
	*c = SdkPluginConfig(value)
	return nil
}
